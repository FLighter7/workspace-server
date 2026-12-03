// Package devices keeps the registry of paired devices, stored in
// devices.json. A device holds a token; the registry keeps only its SHA-256
// hash, so a copy of the file cannot be used to connect.
package devices

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/FLighter7/workspace-server/internal/apps"
	"github.com/FLighter7/workspace-server/internal/fsutil"
	"github.com/FLighter7/workspace-server/internal/identity"
)

const (
	idLen         = 16
	tokenBytes    = 32
	maxNameRunes  = 64
	defaultName   = "Device"
	touchInterval = time.Minute
)

// KindServer is the kind of a device that is another workspace-server: a
// subordinate linked to this one. It is admitted to every app this server
// lists, and its App is empty. A device of any other kind (Kind empty) is
// admitted to its App only.
const KindServer = "server"

// Device is one paired device of the family. TokenHash is the lowercase hex
// SHA-256 of the device's token. A server-kind device (Kind KindServer) has
// no App; Server is what it announced about itself, once it has, and
// ServerAt when its main heard that. Machine is the physical device a device
// of an app is paired on (see Machine), and MachineAt when it was put there;
// a server-kind device has none. ServerName is what the user calls a
// server-kind device's server, "" while it goes by the name it announced
// (see RenameServer); it is kept by server id, beside the devices, and
// filled in by List and Get. LastSeen is this server's own: when the device
// last connected here.
type Device struct {
	ID        string    `json:"id"`
	App       string    `json:"app"`
	Kind      string    `json:"kind,omitempty"`
	Name      string    `json:"name"`
	Machine   string    `json:"machine,omitempty"`
	MachineAt time.Time `json:"machineAt,omitzero"`
	TokenHash string    `json:"tokenHash"`
	PairedAt  time.Time `json:"pairedAt"`
	LastSeen  time.Time `json:"lastSeen"`
	Server    *Server   `json:"server,omitempty"`
	ServerAt  time.Time `json:"serverAt,omitzero"`

	ServerName string `json:"-"`
}

// IsServer reports whether d is a server-kind device.
func (d Device) IsServer() bool { return d.Kind == KindServer }

// ShownName is what d is called: for a server the name the user gave it, or
// else the one it announced; the name it paired with for any other device,
// and for a server that has not announced itself.
func (d Device) ShownName() string {
	switch {
	case d.ServerName != "":
		return d.ServerName
	case d.Server != nil:
		return d.Server.Name
	}
	return d.Name
}

var tokenHashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

type file struct {
	Devices  []Device    `json:"devices"`
	Machines []Machine   `json:"machines,omitempty"`
	Removed  []Tombstone `json:"removed,omitempty"`
	// ServerNames are the names the user gave servers, by server id.
	ServerNames map[string]ServerName `json:"serverNames,omitempty"`
	// Blocked are the devices this server removed only here: the family
	// keeps them, and this server admits and shows them no more. It is this
	// server's alone and never travels.
	Blocked []string `json:"blocked,omitempty"`
}

// ServerName is the name the user gave a server of the family, and when: ""
// when the user gave it its own name back. Like every label the family
// shares, the later one wins (see Merge).
type ServerName struct {
	Name string    `json:"name"`
	At   time.Time `json:"at"`
}

// Registry is the family's registry of paired devices, which every server of
// a family holds whole (see Merge). It is safe for concurrent use.
type Registry struct {
	path string
	now  func() time.Time

	mu       sync.Mutex
	devices  []Device
	machines []Machine   // the machines of devices, each holding at least one
	removed  []Tombstone // the devices removed anywhere in the family; see Merge
	// serverNames are the names the user gave the servers of the family, by
	// server id; see RenameServer.
	serverNames map[string]ServerName
	// blocked are the devices removed only here; see Block.
	blocked map[string]bool
	// touched records when Touch last wrote the file for a device. Writes made
	// by other operations are not recorded here.
	touched map[string]time.Time
}

// Open reads the registry at path. A missing file is an empty registry (the
// file is created on the first change); an unreadable or invalid file is an
// error and is left untouched: an entry with an empty or repeated id, an
// unknown kind, an invalid app id (a server-kind entry has none), a
// tokenHash that is not 64 lowercase hex digits, or a server that is not
// valid or not a server-kind device's, or a removed entry with an id that is
// not valid, or a machine with an id that is not valid or repeated, or a
// name of a server whose id is not valid. Times are read into UTC. A device of an app on no machine, or on one the file
// does not hold, gets one, and a machine with no devices is dropped; the
// file is written then. now supplies the clock for PairedAt, LastSeen and
// write throttling.
func Open(path string, now func() time.Time) (*Registry, error) {
	r := &Registry{path: path, now: now, touched: map[string]time.Time{}}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	var f file
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	seen := map[string]bool{}
	for i := range f.Devices {
		d := &f.Devices[i]
		switch {
		case d.ID == "":
			return nil, fmt.Errorf("%s: devices[%d]: empty id", path, i)
		case seen[d.ID]:
			return nil, fmt.Errorf("%s: devices[%d]: id %q is used twice", path, i, d.ID)
		case d.Kind != "" && d.Kind != KindServer:
			return nil, fmt.Errorf("%s: devices[%d]: unknown kind %q", path, i, d.Kind)
		case d.IsServer() && d.App != "":
			return nil, fmt.Errorf("%s: devices[%d]: a server-kind device has no app, not %q", path, i, d.App)
		case !d.IsServer() && !apps.ValidID(d.App):
			return nil, fmt.Errorf("%s: devices[%d]: app %q must match ^[a-z0-9-]{1,64}$", path, i, d.App)
		case !tokenHashPattern.MatchString(d.TokenHash):
			return nil, fmt.Errorf("%s: devices[%d]: tokenHash must be 64 lowercase hex digits", path, i)
		case d.Server != nil && !d.IsServer():
			return nil, fmt.Errorf("%s: devices[%d]: only a server-kind device has a server", path, i)
		case d.Server != nil && d.Server.Validate() != nil:
			return nil, fmt.Errorf("%s: devices[%d]: server: %v", path, i, d.Server.Validate())
		case d.Machine != "" && !deviceIDPattern.MatchString(d.Machine):
			return nil, fmt.Errorf("%s: devices[%d]: machine %q is not valid", path, i, d.Machine)
		}
		seen[d.ID] = true
		d.PairedAt, d.LastSeen = d.PairedAt.UTC(), d.LastSeen.UTC()
		d.MachineAt, d.ServerAt = d.MachineAt.UTC(), d.ServerAt.UTC()
	}
	for i := range f.Removed {
		t := &f.Removed[i]
		if !deviceIDPattern.MatchString(t.ID) {
			return nil, fmt.Errorf("%s: removed[%d]: id %q is not valid", path, i, t.ID)
		}
		t.At = t.At.UTC()
	}
	machines := map[string]bool{}
	for i := range f.Machines {
		m := &f.Machines[i]
		switch {
		case !deviceIDPattern.MatchString(m.ID):
			return nil, fmt.Errorf("%s: machines[%d]: id %q is not valid", path, i, m.ID)
		case machines[m.ID]:
			return nil, fmt.Errorf("%s: machines[%d]: id %q is used twice", path, i, m.ID)
		}
		machines[m.ID] = true
		m.Name, m.NameAt = cleanName(m.Name), m.NameAt.UTC()
	}
	for id, n := range f.ServerNames {
		if !serverIDPattern.MatchString(id) {
			return nil, fmt.Errorf("%s: serverNames: server id %q is not valid", path, id)
		}
		if strings.TrimSpace(n.Name) != "" {
			n.Name = cleanName(n.Name)
		} else {
			n.Name = ""
		}
		n.At = n.At.UTC()
		f.ServerNames[id] = n
	}
	r.devices, r.machines, r.removed, r.serverNames = f.Devices, f.Machines, f.Removed, f.ServerNames
	for _, id := range f.Blocked {
		if r.blocked == nil {
			r.blocked = map[string]bool{}
		}
		r.blocked[id] = true
	}
	if r.tidyMachinesLocked() {
		if err := r.write(); err != nil {
			log.Printf("devices: write %s after giving its devices machines: %v", path, err)
		}
	}

	return r, nil
}

// Pair registers a new device for app and returns it with its token. The
// token is returned only here; it cannot be recovered later. The name is
// trimmed and cut to 64 runes, and an empty name becomes "Device".
func (r *Registry) Pair(app, name string) (Device, string, error) {
	return r.pair("", app, name, "")
}

// PairTo registers a new device for app as Pair does, on machine: another
// app paired on a device the user already has. A machine "" or one the
// registry no longer holds gives the device a new machine, named after it.
func (r *Registry) PairTo(app, name, machine string) (Device, string, error) {
	return r.pair("", app, name, machine)
}

// PairServer registers a new server-kind device, admitted to every app, and
// returns it with its token, as Pair does.
func (r *Registry) PairServer(name string) (Device, string, error) {
	return r.pair(KindServer, "", name, "")
}

func (r *Registry) pair(kind, app, name, machine string) (Device, string, error) {
	token, err := newToken()
	if err != nil {
		return Device{}, "", err
	}
	at := r.now().UTC()

	r.mu.Lock()
	defer r.mu.Unlock()
	d := Device{
		ID:        r.newID(),
		App:       app,
		Kind:      kind,
		Name:      cleanName(name),
		TokenHash: hashToken(token),
		PairedAt:  at,
		LastSeen:  at,
	}
	prevMachines := r.machines
	if kind != KindServer {
		if machine == "" || r.machineIndex(machine) < 0 {
			machine = r.newMachineLocked(d.Name, at)
		}
		d.Machine, d.MachineAt = machine, at
	}
	r.devices = append(r.devices, d)
	if err := r.write(); err != nil {
		r.devices = r.devices[:len(r.devices)-1]
		r.machines = prevMachines
		return Device{}, "", fmt.Errorf("write %s: %w", r.path, err)
	}
	delete(r.touched, d.ID)

	return d, token, nil
}

// Authenticate reports whether token belongs to device id of app. A
// server-kind device matches any app, and app "" too. The token is 32 random
// bytes, so its SHA-256 alone proves it, with no salt: every server of the
// family admits a device by the hash the family's registry holds, whichever
// server it paired on. Which sessions a server-kind device may open depends
// on this server's role, which the hub checks. It does not update LastSeen;
// call Touch for that.
func (r *Registry) Authenticate(app, id, token string) (Device, bool) {
	got := hashToken(token)

	r.mu.Lock()
	defer r.mu.Unlock()
	d, ok := r.getLocked(id)
	if !ok || (d.App != app && !d.IsServer()) || r.blocked[id] {
		return Device{}, false
	}
	if subtle.ConstantTimeCompare([]byte(d.TokenHash), []byte(got)) != 1 {
		return Device{}, false
	}
	return d, true
}

// Touch sets LastSeen of device id to now. The file is written only if Touch
// has not tried to write it for this device within the last minute, so a
// write that fails is retried, and logged, at most once a minute; an
// unwritten LastSeen is saved with the next write of any kind. An unknown id
// is ignored.
func (r *Registry) Touch(id string) {
	now := r.now().UTC()

	r.mu.Lock()
	defer r.mu.Unlock()
	i := r.indexOf(id)
	if i < 0 {
		return
	}
	r.devices[i].LastSeen = now
	if last, ok := r.touched[id]; ok && now.Sub(last) < touchInterval {
		return
	}
	r.touched[id] = now
	if err := r.write(); err != nil {
		log.Printf("devices: save last-seen time: %v", err)
	}
}

// Remove deletes device id and reports whether it existed. The device's token
// stops working at once even if the file cannot be written. The id is kept
// as removed (see Merge), so that the removal reaches the whole family and a
// registry merged in later does not bring the device back.
func (r *Registry) Remove(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	i := r.indexOf(id)
	if i < 0 {
		return false
	}
	gone := r.devices[i]
	r.devices = append(r.devices[:i:i], r.devices[i+1:]...)
	r.buryLocked(id)
	r.forgetServerNameLocked(gone)
	delete(r.touched, id)
	if err := r.write(); err != nil {
		log.Printf("devices: write %s after removing a device: %v", r.path, err)
	}

	return true
}

// RemoveApp deletes every device of app and returns them, so the caller can
// close their sessions.
func (r *Registry) RemoveApp(app string) []Device {
	r.mu.Lock()
	defer r.mu.Unlock()
	var removed, kept []Device
	for _, d := range r.devices {
		if d.App == app {
			removed = append(removed, d)
			r.buryLocked(d.ID)
			delete(r.touched, d.ID)
		} else {
			kept = append(kept, d)
		}
	}
	if len(removed) == 0 {
		return nil
	}
	r.devices = kept
	if err := r.write(); err != nil {
		log.Printf("devices: write %s after removing app %q: %v", r.path, app, err)
	}

	return removed
}

// Get returns device id.
func (r *Registry) Get(id string) (Device, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.getLocked(id)
}

// getLocked returns device id. The caller holds r.mu.
func (r *Registry) getLocked(id string) (Device, bool) {
	if i := r.indexOf(id); i >= 0 {
		return r.namedLocked(r.devices[i]), true
	}
	return Device{}, false
}

// List returns a copy of the family's devices this server admits (not
// those removed only here), sorted by app, then name, then id. Server-kind
// devices, which have no app, come first.
func (r *Registry) List() []Device {
	r.mu.Lock()
	out := make([]Device, 0, len(r.devices))
	for _, d := range r.devices {
		if !r.blocked[d.ID] {
			out = append(out, r.namedLocked(d))
		}
	}
	r.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.App != b.App {
			return a.App < b.App
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.ID < b.ID
	})

	return out
}

func (r *Registry) indexOf(id string) int {
	for i, d := range r.devices {
		if d.ID == id {
			return i
		}
	}
	return -1
}

// newID returns an id not used by any device. The caller holds r.mu.
func (r *Registry) newID() string {
	for {
		id := identity.RandomString(idLen)
		if r.indexOf(id) < 0 {
			return id
		}
	}
}

// write saves the current devices, once every device of an app is on a
// machine and every machine holds one. The caller holds r.mu.
func (r *Registry) write() error {
	r.tidyMachinesLocked()
	list := r.devices
	if list == nil {
		list = []Device{}
	}
	var blocked []string
	for _, d := range r.devices {
		if r.blocked[d.ID] {
			blocked = append(blocked, d.ID)
		}
	}
	sort.Strings(blocked)
	data, err := json.MarshalIndent(file{Devices: list, Machines: r.machines, Removed: r.removed, ServerNames: r.serverNames, Blocked: blocked}, "", "  ")
	if err != nil {
		return err
	}

	return fsutil.WriteFileAtomic(r.path, append(data, '\n'), 0o600)
}

func newToken() (string, error) {
	b := make([]byte, tokenBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}

	return base64.RawURLEncoding.EncodeToString(b), nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))

	return hex.EncodeToString(sum[:])
}

func cleanName(name string) string {
	name = strings.TrimSpace(name)
	if runes := []rune(name); len(runes) > maxNameRunes {
		name = string(runes[:maxNameRunes])
	}
	if name == "" {
		return defaultName
	}

	return name
}
