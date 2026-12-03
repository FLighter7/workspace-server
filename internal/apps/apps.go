// Package apps keeps the list of apps this server serves, stored in
// apps.json: the family's list, which every server of a family holds whole
// (merge.go). The list decides which apps may pair and where their data
// lives.
package apps

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/FLighter7/workspace-server/internal/fsutil"
)

// Defaults and limits for an app's settings.
const (
	// DefaultQuota is an app's quota when apps.json gives none: 50 MiB.
	DefaultQuota = int64(50 << 20)
	// MinQuota and MaxQuota bound an app's quota: 1 MiB to 8 PiB. The top is no
	// limit of any disk: it is the most a JSON number holds exactly, which the web
	// page and the apps of a device read the quota as. What the disk has free is
	// for the page to show, and so is the least it offers (10 MB).
	MinQuota = int64(1 << 20)
	MaxQuota = int64(1 << 53)

	maxIDLen = 64
)

// Errors returned by the registry. They are wrapped with the reason, so test
// them with errors.Is.
var (
	ErrExists   = errors.New("app already exists")
	ErrNotFound = errors.New("app not found")
	ErrInvalid  = errors.New("invalid app")
)

// App is one served app. A zero Quota reads as the default and a blank Name
// as the id. Quota is the most bytes the app's files may take together.
// NameAt and QuotaAt are when the name and the quota last changed, and
// AddedAt when the app was last added: the family's servers compare them
// (Merge), and the later wins.
type App struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Quota   int64     `json:"quota"`
	NameAt  time.Time `json:"nameAt,omitzero"`
	QuotaAt time.Time `json:"quotaAt,omitzero"`
	AddedAt time.Time `json:"addedAt,omitzero"`
	// Excluded: this server removed the app only here, and serves it no
	// more; the family keeps it. It is this server's alone and never
	// travels: List and Get leave the app out, Entries keeps it.
	Excluded bool `json:"excluded,omitempty"`
}

// Removal is an app removed from the family: its id, when, and which
// addition of it (the AddedAt of the app removed). A removal removes that
// addition only: an app added again, or one another server added on its
// own before the two met, is another addition, and lives. So a removal
// never reaches past what the removing server held, and needs no clock.
type Removal struct {
	ID    string    `json:"id"`
	At    time.Time `json:"at"`
	Added time.Time `json:"added"`
}

// removalKey names the addition of app id made at added.
func removalKey(id string, added time.Time) string {
	return id + "@" + added.UTC().Format(time.RFC3339Nano)
}

func (rm Removal) key() string { return removalKey(rm.ID, rm.Added) }

type file struct {
	Apps    []App     `json:"apps"`
	Removed []Removal `json:"removed,omitempty"`
}

// ValidID reports whether id matches ^[a-z0-9-]{1,64}$ and is not one of
// Windows' reserved device names (con, nul, com1, ...). The id becomes a
// path segment, so this is an allowlist.
func ValidID(id string) bool {
	if len(id) < 1 || len(id) > maxIDLen {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return !fsutil.WindowsDevice(id)
}

// normalize applies the defaults and then validates the ranges.
func normalize(a App) (App, error) {
	if !ValidID(a.ID) {
		return App{}, fmt.Errorf("%w: id %q must match ^[a-z0-9-]{1,64}$", ErrInvalid, a.ID)
	}
	if a.Quota == 0 {
		a.Quota = DefaultQuota
	}
	a.Name = strings.TrimSpace(a.Name)
	if a.Name == "" {
		a.Name = a.ID
	}
	if a.Quota < MinQuota || a.Quota > MaxQuota {
		return App{}, fmt.Errorf("%w: quota %d is out of range %d-%d", ErrInvalid, a.Quota, MinQuota, MaxQuota)
	}
	return a, nil
}

// stamp identifies a version of the file on disk.
type stamp struct {
	modTime time.Time
	size    int64
}

func stampOf(fi os.FileInfo) stamp { return stamp{fi.ModTime(), fi.Size()} }

func (s stamp) equal(o stamp) bool { return s.size == o.size && s.modTime.Equal(o.modTime) }

// Registry is the list of apps backed by an apps.json file. It is safe for
// concurrent use.
type Registry struct {
	path string
	now  func() time.Time

	mu      sync.Mutex
	apps    map[string]App
	removed map[string]Removal // the family's removals, by removalKey
	seen    stamp              // the file as last read or written by this registry
	merged  bool               // Add or Remove took in a hand edit; ReloadIfChanged reports it
}

// Open loads the registry from path. When the file does not exist it is
// created with the default "todo" app. An invalid file is left untouched and
// reported with its path.
func Open(path string) (*Registry, error) {
	r := &Registry{path: path, now: time.Now, removed: map[string]Removal{}}
	list, removed, st, err := r.read()
	if errors.Is(err, os.ErrNotExist) {
		// The addition is stamped now: this server's todo is an addition of
		// its own, which a removal made elsewhere does not reach. Its name and
		// quota are no one's change, so any the family set win over them.
		def := []App{{ID: "todo", Name: "Todo", Quota: DefaultQuota, AddedAt: time.Now().UTC()}}
		r.apps = index(def)
		if err := r.write(); err != nil {
			return nil, err
		}
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	r.apps, r.removed = index(list), removed
	r.seen = st
	return r, nil
}

// SetClock sets the clock the registry stamps its changes with; tests use
// it.
func (r *Registry) SetClock(now func() time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.now = now
}

func index(list []App) map[string]App {
	m := make(map[string]App, len(list))
	for _, a := range list {
		m[a.ID] = a
	}
	return m
}

// read parses and validates the file. The stamp comes from the same open
// file as the bytes, so an edit made after the read is never mistaken for
// the content that was read. A missing file yields an error satisfying
// errors.Is(err, os.ErrNotExist).
func (r *Registry) read() ([]App, map[string]Removal, stamp, error) {
	f, err := os.Open(r.path)
	if err != nil {
		return nil, nil, stamp{}, fmt.Errorf("read %s: %w", r.path, err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, nil, stamp{}, fmt.Errorf("read %s: %w", r.path, err)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, nil, stamp{}, fmt.Errorf("read %s: %w", r.path, err)
	}
	var doc file
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, nil, stamp{}, fmt.Errorf("parse %s: %w", r.path, err)
	}
	r.logUnknownKeys(data)
	seen := make(map[string]bool, len(doc.Apps))
	list := make([]App, 0, len(doc.Apps))
	for i, a := range doc.Apps {
		n, err := normalize(a)
		if err != nil {
			return nil, nil, stamp{}, fmt.Errorf("%s: apps[%d]: %w", r.path, i, err)
		}
		if seen[n.ID] {
			return nil, nil, stamp{}, fmt.Errorf("%s: apps[%d]: %w: duplicate id %q", r.path, i, ErrInvalid, n.ID)
		}
		seen[n.ID] = true
		n.NameAt, n.QuotaAt, n.AddedAt = n.NameAt.UTC(), n.QuotaAt.UTC(), n.AddedAt.UTC()
		list = append(list, n)
	}
	removed := make(map[string]Removal, len(doc.Removed))
	for i, rm := range doc.Removed {
		if !ValidID(rm.ID) {
			return nil, nil, stamp{}, fmt.Errorf("%s: removed[%d]: %w: id %q", r.path, i, ErrInvalid, rm.ID)
		}
		rm.At, rm.Added = rm.At.UTC(), rm.Added.UTC()
		removed[rm.key()] = rm
	}
	return list, removed, stampOf(fi), nil
}

// knownKeys are the fields of the file and of an app. Unknown keys are
// logged, not refused: a file written by a later version must still load.
var knownKeys = map[string][]string{
	"":    {"apps", "removed"},
	"app": {"id", "name", "quota", "nameAt", "quotaAt", "addedAt"},
}

// logUnknownKeys logs every key of data that the registry does not read,
// such as a misspelt "qouta", which would otherwise give the default
// without a word. JSON field names match without regard to case, as
// encoding/json does.
func (r *Registry) logUnknownKeys(data []byte) {
	var top map[string]json.RawMessage
	if json.Unmarshal(data, &top) != nil {
		return
	}
	known := func(kind, key string) bool {
		for _, k := range knownKeys[kind] {
			if strings.EqualFold(k, key) {
				return true
			}
		}
		return false
	}
	for _, key := range sortedKeys(top) {
		if !known("", key) {
			log.Printf("%s: unknown key %q ignored", r.path, key)
		}
	}
	var doc struct {
		Apps []map[string]json.RawMessage `json:"apps"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return
	}
	for i, a := range doc.Apps {
		for _, key := range sortedKeys(a) {
			if !known("app", key) {
				log.Printf("%s: apps[%d]: unknown key %q ignored", r.path, i, key)
			}
		}
	}
}

func sortedKeys(m map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// catchUp takes in an edit of the file that the watcher has not read yet,
// so that a change made on the page applies to the file as it is now
// instead of writing back the list read before. A missing file is left to
// write, which recreates it. The caller holds r.mu.
func (r *Registry) catchUp() error {
	fi, err := os.Stat(r.path)
	if err != nil || stampOf(fi).equal(r.seen) {
		return nil
	}
	list, removed, st, err := r.read()
	if err != nil {
		return err
	}
	r.apps, r.removed, r.seen, r.merged = index(list), removed, st, true
	return nil
}

// sorted is every app of the family's list, the ones excluded here too,
// sorted by id. The caller holds r.mu.
func (r *Registry) sorted() []App {
	list := make([]App, 0, len(r.apps))
	for _, a := range r.apps {
		list = append(list, a)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return list
}

// removals is the family's removals, the newest MaxRemovals, sorted by time
// and id. The caller holds r.mu.
func (r *Registry) removals() []Removal {
	list := make([]Removal, 0, len(r.removed))
	for _, rm := range r.removed {
		list = append(list, rm)
	}
	sort.Slice(list, func(i, j int) bool {
		if !list[i].At.Equal(list[j].At) {
			return list[i].At.Before(list[j].At)
		}
		return list[i].key() < list[j].key()
	})
	if len(list) > MaxRemovals {
		list = list[len(list)-MaxRemovals:]
	}
	return list
}

// MaxRemovals bounds the removals the list keeps: the newest ones.
const MaxRemovals = 1000

// write saves the current list atomically and remembers the file's new
// stamp, so the registry's own writes do not later count as changes. The
// stamp is the new file's own, taken before the rename: an edit right after
// the write is still seen. The caller holds r.mu or has not yet shared r.
func (r *Registry) write() error {
	removed := r.removals()
	if len(removed) < len(r.removed) {
		kept := make(map[string]Removal, len(removed))
		for _, rm := range removed {
			kept[rm.key()] = rm
		}
		r.removed = kept
	}
	data, err := json.MarshalIndent(file{Apps: r.sorted(), Removed: removed}, "", "  ")
	if err != nil {
		return err
	}
	fi, err := fsutil.WriteFileAtomicStat(r.path, append(data, '\n'), 0o644)
	if err != nil {
		return fmt.Errorf("write %s: %w", r.path, err)
	}
	r.seen = stampOf(fi)
	return nil
}

// List returns the apps this server serves, sorted by id: the family's,
// less the ones excluded here.
func (r *Registry) List() []App {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []App
	for _, a := range r.sorted() {
		if !a.Excluded {
			out = append(out, a)
		}
	}
	return out
}

// Entries returns the family's app list as this server holds it, sorted by
// id: the apps excluded here too, which the family keeps.
func (r *Registry) Entries() []App {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.sorted()
}

// Removed returns the family's removals, oldest first.
func (r *Registry) Removed() []Removal {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.removals()
}

// Get returns the app with the given id, which this server serves: not one
// excluded here.
func (r *Registry) Get(id string) (App, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a, ok := r.apps[id]
	if a.Excluded {
		return App{}, false
	}
	return a, ok
}

// Exclude stops serving the app id here and keeps it in the family's list:
// the page's "only on this server". It returns ErrNotFound for an app this
// server does not serve. The app's documents are not touched.
func (r *Registry) Exclude(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.catchUp(); err != nil {
		return fmt.Errorf("%w: fix %s first: %v", ErrInvalid, filepath.Base(r.path), err)
	}
	old, ok := r.apps[id]
	if !ok || old.Excluded {
		return fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	a := old
	a.Excluded = true
	r.apps[id] = a
	if err := r.write(); err != nil {
		r.apps[id] = old
		return err
	}
	return nil
}

// IncludeAll serves again every app excluded here, and reports whether
// there was any: a server that becomes the main serves the whole family.
func (r *Registry) IncludeAll() (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	prev := r.apps
	apps := make(map[string]App, len(r.apps))
	changed := false
	for id, a := range r.apps {
		if a.Excluded {
			a.Excluded, changed = false, true
		}
		apps[id] = a
	}
	if !changed {
		return false, nil
	}
	r.apps = apps
	if err := r.write(); err != nil {
		r.apps = prev
		return false, err
	}
	return true, nil
}

// Add applies the defaults to a (zero Quota, blank Name),
// validates it and stores it, in the file as it is now: a hand edit not yet
// read is kept. Its name, quota and addition are stamped now: a new
// addition, which no removal known reaches. It returns
// ErrInvalid (an invalid hand edit included) or ErrExists.
func (r *Registry) Add(a App) error {
	n, err := normalize(a)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.catchUp(); err != nil {
		return fmt.Errorf("%w: fix %s first: %v", ErrInvalid, filepath.Base(r.path), err)
	}
	if old, ok := r.apps[n.ID]; ok && !old.Excluded {
		return fmt.Errorf("%w: %q", ErrExists, n.ID)
	} else if ok {
		// Excluded here: served again, as the family has it, with the name
		// and quota typed as changes of now.
		a, at := old, r.now().UTC()
		a.Excluded = false
		if a.Name != n.Name {
			a.Name, a.NameAt = n.Name, at
		}
		if a.Quota != n.Quota {
			a.Quota, a.QuotaAt = n.Quota, at
		}
		r.apps[n.ID] = a
		if err := r.write(); err != nil {
			r.apps[n.ID] = old
			return err
		}
		return nil
	}
	at := r.now().UTC()
	for {
		if _, removed := r.removed[removalKey(n.ID, at)]; !removed {
			break
		}
		at = at.Add(time.Nanosecond) // another addition than any removed one
	}
	n.NameAt, n.QuotaAt, n.AddedAt = at, at, at
	r.apps[n.ID] = n
	if err := r.write(); err != nil {
		delete(r.apps, n.ID)
		return err
	}
	return nil
}

// SetQuota sets the quota of the app id, in the file as it is now (a hand
// edit not yet read is kept), and reports whether it changed. A zero quota
// is the default. It returns ErrNotFound for an app the registry does not
// list, and ErrInvalid for a quota out of range or an invalid hand edit.
func (r *Registry) SetQuota(id string, quota int64) (bool, error) {
	if quota == 0 {
		quota = DefaultQuota
	}
	if quota < MinQuota || quota > MaxQuota {
		return false, fmt.Errorf("%w: quota %d is out of range %d-%d", ErrInvalid, quota, MinQuota, MaxQuota)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.catchUp(); err != nil {
		return false, fmt.Errorf("%w: fix %s first: %v", ErrInvalid, filepath.Base(r.path), err)
	}
	old, ok := r.apps[id]
	if !ok {
		return false, fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	if old.Quota == quota {
		return false, nil
	}
	a := old
	a.Quota, a.QuotaAt = quota, r.now().UTC()
	r.apps[id] = a
	if err := r.write(); err != nil {
		r.apps[id] = old
		return false, err
	}
	return true, nil
}

// Remove deletes the app with the given id, from the file as it is now: a
// hand edit not yet read is kept, and one that already removed the app
// leaves nothing to do. An invalid hand edit is replaced by the list known
// before, since the app's data may already be gone. The removal of this
// addition of the app is kept (Removed), so that it reaches the family. It returns ErrNotFound when the registry knows
// no such app. The app's documents are not touched.
func (r *Registry) Remove(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.apps[id]; !ok {
		return fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	if err := r.catchUp(); err != nil {
		log.Printf("%v; writing the list known before without %q", err, id)
	}
	old, ok := r.apps[id]
	if !ok {
		return nil // the hand edit removed it already
	}
	key := removalKey(id, old.AddedAt)
	_, had := r.removed[key]
	delete(r.apps, id)
	if !had {
		r.removed[key] = Removal{ID: id, At: r.now().UTC(), Added: old.AddedAt}
	}
	if err := r.write(); err != nil {
		r.apps[id] = old
		if !had {
			delete(r.removed, key)
		}
		return err
	}
	return nil
}

// ReloadIfChanged rereads the file when its modification time or size differs
// from what the registry last read or wrote, and reports whether the list was
// replaced, by this reread or by a hand edit Add or Remove took in. When the
// file cannot be read or is invalid it returns an error naming the file and
// keeps the previous list; the error is returned again on every call until
// the file is fixed.
func (r *Registry) ReloadIfChanged() (changed bool, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	merged := r.merged
	r.merged = false
	fi, err := os.Stat(r.path)
	if err != nil {
		return merged, fmt.Errorf("stat %s: %w", r.path, err)
	}
	if stampOf(fi).equal(r.seen) {
		return merged, nil
	}
	list, removed, st, err := r.read()
	if err != nil {
		return merged, err
	}
	r.apps, r.removed = index(list), removed
	r.seen = st
	return true, nil
}
