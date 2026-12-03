package devices

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/FLighter7/workspace-server/internal/apps"
)

// Server is how a device reaches another workspace-server: what a
// subordinate announced to this server, its main, about itself. It is a
// pairing code without the secret. Fingerprint is uppercase colon hex.
type Server struct {
	ServerID    string   `json:"serverId"`
	Name        string   `json:"name"`
	Password    string   `json:"password"`
	Fingerprint string   `json:"fingerprint"`
	Port        int      `json:"port"`
	Hosts       []string `json:"hosts"`
}

// MaxServerHosts bounds the hosts of an announced server.
const MaxServerHosts = 16

var (
	serverIDPattern    = regexp.MustCompile(`^[A-Za-z0-9]{12}$`)
	icePwdPattern      = regexp.MustCompile(`^[A-Za-z0-9+/]{22,256}$`)
	fingerprintPattern = regexp.MustCompile(`^([0-9A-F]{2}:){31}[0-9A-F]{2}$`)
	// A host goes into a device's SDP answer as is: a .local name or an IPv4
	// address, and nothing that could end the line.
	hostPattern     = regexp.MustCompile(`^[A-Za-z0-9.:-]{1,253}$`)
	deviceIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// Validate reports what is wrong with s, nil when nothing is.
func (s Server) Validate() error {
	switch {
	case !serverIDPattern.MatchString(s.ServerID):
		return errors.New("serverId must be 12 characters of [A-Za-z0-9]")
	case strings.TrimSpace(s.Name) == "" || utf8.RuneCountInString(s.Name) > maxNameRunes:
		return fmt.Errorf("name must be 1 to %d characters", maxNameRunes)
	case !icePwdPattern.MatchString(s.Password):
		return errors.New("password must be 22 to 256 ICE characters")
	case !fingerprintPattern.MatchString(s.Fingerprint):
		return errors.New("fingerprint must be 32 bytes in uppercase colon hex")
	case s.Port < 1 || s.Port > 65535:
		return fmt.Errorf("port %d is out of range", s.Port)
	case len(s.Hosts) == 0 || len(s.Hosts) > MaxServerHosts:
		return fmt.Errorf("hosts must hold 1 to %d entries", MaxServerHosts)
	}
	for _, h := range s.Hosts {
		if !hostPattern.MatchString(h) {
			return fmt.Errorf("host %q is not a name or an address", h)
		}
	}
	return nil
}

func (s Server) equal(o Server) bool {
	return s.ServerID == o.ServerID && s.Name == o.Name && s.Password == o.Password &&
		s.Fingerprint == o.Fingerprint && s.Port == o.Port && slices.Equal(s.Hosts, o.Hosts)
}

// Entry is a device as the servers of a family tell one another their
// registries: never its token, only the token's hash, with which every
// server admits the device. A server-kind entry (another server of the
// family) has no app, and its Server once it announced itself. Name and
// PairedAt label the device and never change. The labels that do change
// travel with when they last changed, and the later one wins (see Merge):
// Server (ServerAt), what a server-kind device announced; Machine
// (MachineAt), the machine a device of an app is paired on; MachineName
// (MachineNameAt), the name of that machine, so that the family shows one
// phone the same way on every server; and ServerName (ServerNameAt), the
// name the user gave a server-kind entry's server, "" while it goes by the
// one it announced.
type Entry struct {
	ID            string    `json:"id"`
	App           string    `json:"app"`
	Kind          string    `json:"kind,omitempty"`
	Name          string    `json:"name,omitempty"`
	TokenHash     string    `json:"tokenHash"`
	PairedAt      time.Time `json:"pairedAt,omitzero"`
	Server        *Server   `json:"server,omitempty"`
	ServerAt      time.Time `json:"serverAt,omitzero"`
	Machine       string    `json:"machine,omitempty"`
	MachineAt     time.Time `json:"machineAt,omitzero"`
	MachineName   string    `json:"machineName,omitempty"`
	MachineNameAt time.Time `json:"machineNameAt,omitzero"`
	ServerName    string    `json:"serverName,omitempty"`
	ServerNameAt  time.Time `json:"serverNameAt,omitzero"`
}

// IsServer reports whether e is a server-kind device.
func (e Entry) IsServer() bool { return e.Kind == KindServer }

// Validate reports what is wrong with e, nil when nothing is.
func (e Entry) Validate() error {
	switch {
	case !deviceIDPattern.MatchString(e.ID):
		return fmt.Errorf("device id %q is not valid", e.ID)
	case e.Kind != "" && e.Kind != KindServer:
		return fmt.Errorf("unknown kind %q", e.Kind)
	case e.IsServer() && e.App != "":
		return fmt.Errorf("a server-kind device has no app, not %q", e.App)
	case !e.IsServer() && !apps.ValidID(e.App):
		return fmt.Errorf("app %q must match ^[a-z0-9-]{1,64}$", e.App)
	case !tokenHashPattern.MatchString(e.TokenHash):
		return errors.New("tokenHash must be 64 lowercase hex digits")
	case utf8.RuneCountInString(e.Name) > maxNameRunes:
		return fmt.Errorf("name must be at most %d characters", maxNameRunes)
	case e.Server != nil && !e.IsServer():
		return errors.New("only a server-kind device has a server")
	case e.Server != nil && e.Server.Validate() != nil:
		return fmt.Errorf("server: %v", e.Server.Validate())
	case e.Machine != "" && (e.IsServer() || !deviceIDPattern.MatchString(e.Machine)):
		return fmt.Errorf("machine %q is not valid, or belongs to a server", e.Machine)
	case utf8.RuneCountInString(e.MachineName) > maxNameRunes:
		return fmt.Errorf("machineName must be at most %d characters", maxNameRunes)
	case e.ServerName != "" && !e.IsServer():
		return errors.New("only a server-kind device has a serverName")
	case utf8.RuneCountInString(e.ServerName) > maxNameRunes:
		return fmt.Errorf("serverName must be at most %d characters", maxNameRunes)
	}
	return nil
}

// entryOf is device d as it travels, on machine m, with the name the user
// gave its server, if any.
func entryOf(d Device, m Machine, name ServerName) Entry {
	e := Entry{
		ID: d.ID, App: d.App, Kind: d.Kind, Name: d.Name, TokenHash: d.TokenHash, PairedAt: d.PairedAt,
		Machine: m.ID, MachineAt: d.MachineAt, MachineName: m.Name, MachineNameAt: m.NameAt,
		ServerName: name.Name, ServerNameAt: name.At,
	}
	if d.Server != nil {
		s := *d.Server
		s.Hosts = slices.Clone(s.Hosts)
		e.Server, e.ServerAt = &s, d.ServerAt
	}
	return e
}

// RenameServer gives the server of the server-kind device id a name of the
// user's, shown in place of the one it announced: to this server's page, to
// the devices that learn of it (Subordinates) and to the rest of the family
// (Entries), where the later name wins. The server itself keeps its own. The
// name is trimmed and cut to 64 runes; an empty one is ErrInvalidName, and
// the name it announced takes the user's away, so that it goes by its own
// again. A device that is unknown, not a server-kind one, or not announced
// yet is ErrNoDevice.
//
// The name is kept by server id, not with the device: a server that takes
// the role of main over gets a new device here when this one is the main
// again (MintServer), under the name the user gave it. It goes when the user
// removes the server.
func (r *Registry) RenameServer(id, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return ErrInvalidName
	}
	name = cleanName(name)

	r.mu.Lock()
	defer r.mu.Unlock()
	i := r.indexOf(id)
	if i < 0 || !r.devices[i].IsServer() || r.devices[i].Server == nil {
		return ErrNoDevice
	}
	s := r.devices[i].Server
	if name == s.Name {
		name = ""
	}
	if r.serverNames[s.ServerID].Name == name {
		return nil
	}
	prev := r.serverNames
	r.nameServerLocked(s.ServerID, ServerName{Name: name, At: r.now().UTC()})
	if err := r.write(); err != nil {
		r.serverNames = prev
		return fmt.Errorf("write %s: %w", r.path, err)
	}
	return nil
}

// nameServerLocked keeps n for the server id in a new map, so that the
// caller can put the one before back. The caller holds r.mu.
func (r *Registry) nameServerLocked(id string, n ServerName) {
	names := map[string]ServerName{}
	maps.Copy(names, r.serverNames)
	names[id] = n
	r.serverNames = names
}

// forgetServerNameLocked drops the name the user gave gone's server, once no
// other device here is that server. The caller holds r.mu, and has removed
// gone.
func (r *Registry) forgetServerNameLocked(gone Device) {
	if gone.Server == nil || slices.ContainsFunc(r.devices, func(d Device) bool {
		return d.Server != nil && d.Server.ServerID == gone.Server.ServerID
	}) {
		return
	}
	if _, ok := r.serverNames[gone.Server.ServerID]; !ok {
		return
	}
	names := maps.Clone(r.serverNames)
	delete(names, gone.Server.ServerID)
	r.serverNames = names
}

// namedLocked is d with the name the user gave its server. The caller holds
// r.mu.
func (r *Registry) namedLocked(d Device) Device {
	if d.IsServer() && d.Server != nil {
		d.ServerName = r.serverNames[d.Server.ServerID].Name
	}
	return d
}

// Tombstone is a device removed from the family: by its id, which no device
// ever gets again, and when. A registry merged in later never brings it
// back.
type Tombstone struct {
	ID string    `json:"id"`
	At time.Time `json:"at"`
}

// Validate reports what is wrong with t, nil when nothing is.
func (t Tombstone) Validate() error {
	if !deviceIDPattern.MatchString(t.ID) {
		return fmt.Errorf("removed device id %q is not valid", t.ID)
	}
	return nil
}

// MaxTombstones bounds the removed devices a registry keeps: the newest
// ones. A single user removes few devices; one removed before the newest
// MaxTombstones could come back with a registry merged in from a server
// that still held it.
const MaxTombstones = 1000

// buryLocked records id as removed now. The caller holds r.mu.
func (r *Registry) buryLocked(id string) {
	list := slices.DeleteFunc(slices.Clone(r.removed), func(t Tombstone) bool { return t.ID == id })
	r.removed = capTombstones(append(list, Tombstone{ID: id, At: r.now().UTC()}))
}

// capTombstones keeps the newest MaxTombstones of list, sorted by time and
// id.
func capTombstones(list []Tombstone) []Tombstone {
	slices.SortFunc(list, func(a, b Tombstone) int {
		if c := a.At.Compare(b.At); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	if len(list) > MaxTombstones {
		list = slices.Clone(list[len(list)-MaxTombstones:])
	}
	return list
}

// Entries returns the family's registry as it travels between its servers:
// devices of apps and server-kind devices alike, with their labels and when
// each last changed, sorted by app and id (server-kind devices, which have
// no app, first).
func (r *Registry) Entries() []Entry {
	r.mu.Lock()
	out := make([]Entry, 0, len(r.devices))
	for _, d := range r.devices {
		var name ServerName
		if d.Server != nil {
			name = r.serverNames[d.Server.ServerID]
		}
		out = append(out, entryOf(d, r.machineOf(d), name))
	}
	r.mu.Unlock()
	slices.SortFunc(out, func(a, b Entry) int {
		if c := strings.Compare(a.App, b.App); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// Removed returns the devices removed in the family, oldest first.
func (r *Registry) Removed() []Tombstone {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.removed)
}

// Self names this server when a registry is merged in: its server id and,
// when it is a subordinate, its own server-kind device on its main. An
// entry for either is not taken.
type Self struct {
	ServerID string
	Device   string
}

func (s Self) is(e Entry) bool {
	return (s.Device != "" && e.ID == s.Device) || (e.IsServer() && e.Server != nil && e.Server.ServerID == s.ServerID)
}

// MergeOptions say how a registry of the family is merged into this one.
type MergeOptions struct {
	// Self is this server: an entry for it is not taken.
	Self Self
	// Peer is the server id of the server whose registry it is. It takes no
	// entry for itself either, so an entry of this registry for Peer is no
	// news to it, and does not make this registry Ahead.
	Peer string
	// TheirsWinTies: of two labels changed at the same moment, the one
	// merged in wins. A subordinate merging its main's registry sets it, and
	// the main merging a subordinate's does not: on equal times the main's
	// value wins (the user's decision, 2026-12-03).
	TheirsWinTies bool
}

// MergeResult is what Merge did.
type MergeResult struct {
	// Dropped are the devices of this registry that the removals merged in
	// took away, whose sessions the caller closes.
	Dropped []Device
	// Changed reports whether this registry changed.
	Changed bool
	// Ahead reports whether this registry holds something the one merged in
	// lacks: a device, a removal, or a label changed later. Its server
	// should then tell Peer its registry, so that the two meet.
	Ahead bool
}

// takeTheirs reports whether a label changed at theirs wins over one
// changed at ours.
func takeTheirs(theirs, ours time.Time, tiesTheirs bool) bool {
	c := theirs.Compare(ours)
	return c > 0 || (c == 0 && tiesTheirs)
}

// Merge takes list and removed, the registry of another server of the
// family, into this one, so that every server of a family holds the same
// registry once they have told one another theirs:
//
//   - a device paired on either side is kept, and one removed on either side
//     stays removed: device ids are random and never reused, so a removal is
//     final, with no clock;
//   - a label (what a server announced, the machine a device is on, a
//     machine's name, the name the user gave a server) takes the later of the
//     two changes, and on equal times the main's (see MergeOptions);
//   - a server this registry holds under another device id is taken once;
//   - an entry for this server itself (Self) is not taken, and one that is
//     not valid is left out.
//
// A device taken in starts with LastSeen at its pairing: it was never seen
// here. Merge is commutative and idempotent on what it compares, so servers
// that merge each other's registries in any order agree.
func (r *Registry) Merge(list []Entry, removed []Tombstone, o MergeOptions) (MergeResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var res MergeResult

	// Removals: the union, the newest MaxTombstones of it.
	gone := map[string]bool{}
	for _, t := range r.removed {
		gone[t.ID] = true
	}
	theirGone := map[string]bool{}
	all := slices.Clone(r.removed)
	for _, t := range removed {
		if t.Validate() != nil {
			continue
		}
		theirGone[t.ID] = true
		if !gone[t.ID] {
			gone[t.ID] = true
			all = append(all, Tombstone{ID: t.ID, At: t.At.UTC()})
			res.Changed = true
		}
	}
	all = capTombstones(all)
	for _, t := range all {
		if !theirGone[t.ID] {
			res.Ahead = true
		}
	}

	theirs := map[string]Entry{}
	theirServers := map[string]Entry{} // by server id
	var incoming []Entry
	for _, e := range list {
		if e.Validate() != nil || o.Self.is(e) {
			continue
		}
		theirs[e.ID] = e
		if e.IsServer() && e.Server != nil {
			theirServers[e.Server.ServerID] = e
		}
		incoming = append(incoming, e)
	}

	// The devices this registry holds: dropped, or their labels merged.
	kept := make([]Device, 0, len(r.devices)+len(incoming))
	for _, d := range r.devices {
		if gone[d.ID] {
			res.Dropped = append(res.Dropped, d)
			continue
		}
		e, ok := theirs[d.ID]
		if !ok && d.Server != nil {
			e, ok = theirServers[d.Server.ServerID]
		}
		switch {
		case !ok:
			if d.Server == nil || d.Server.ServerID != o.Peer {
				res.Ahead = true
			}
		case d.IsServer():
			switch {
			case e.Server == nil:
				if d.Server != nil {
					res.Ahead = true
				}
			case d.Server == nil || takeTheirs(e.ServerAt, d.ServerAt, o.TheirsWinTies):
				if d.Server == nil || !d.Server.equal(*e.Server) || !d.ServerAt.Equal(e.ServerAt) {
					s := *e.Server
					s.Hosts = slices.Clone(s.Hosts)
					d.Server, d.ServerAt, res.Changed = &s, e.ServerAt.UTC(), true
				}
			case !d.Server.equal(*e.Server) || !d.ServerAt.Equal(e.ServerAt):
				res.Ahead = true
			}
		case e.Machine != "":
			if takeTheirs(e.MachineAt, d.MachineAt, o.TheirsWinTies) {
				if d.Machine != e.Machine || !d.MachineAt.Equal(e.MachineAt) {
					d.Machine, d.MachineAt, res.Changed = e.Machine, e.MachineAt.UTC(), true
				}
			} else if d.Machine != e.Machine || !d.MachineAt.Equal(e.MachineAt) {
				res.Ahead = true
			}
		}
		kept = append(kept, d)
	}

	// The devices only the registry merged in holds.
	has := func(e Entry) bool {
		return slices.ContainsFunc(kept, func(d Device) bool {
			return d.ID == e.ID || (e.IsServer() && e.Server != nil && d.IsServer() && d.Server != nil && d.Server.ServerID == e.Server.ServerID)
		})
	}
	for _, e := range incoming {
		if gone[e.ID] || has(e) {
			continue
		}
		d := Device{
			ID: e.ID, App: e.App, Kind: e.Kind, Name: cleanName(e.Name), TokenHash: e.TokenHash,
			PairedAt: e.PairedAt.UTC(), LastSeen: e.PairedAt.UTC(), Machine: e.Machine, MachineAt: e.MachineAt.UTC(),
		}
		if e.Server != nil {
			s := *e.Server
			s.Hosts = slices.Clone(s.Hosts)
			d.Server, d.ServerAt = &s, e.ServerAt.UTC()
		}
		kept = append(kept, d)
		res.Changed = true
	}

	// Machines: their names, as the entries merged in carry them.
	prevMachines, prevNames := r.machines, r.serverNames
	theirMachines := map[string]Machine{}
	for _, e := range incoming {
		if e.IsServer() || e.Machine == "" || gone[e.ID] {
			continue
		}
		m := entryMachine(e)
		if cur, ok := theirMachines[m.ID]; !ok || m.NameAt.After(cur.NameAt) {
			theirMachines[m.ID] = m
		}
	}
	machines := slices.Clone(r.machines)
	for id, m := range theirMachines {
		i := slices.IndexFunc(machines, func(x Machine) bool { return x.ID == id })
		switch {
		case i < 0:
			machines = append(machines, m)
			res.Changed = true
		case takeTheirs(m.NameAt, machines[i].NameAt, o.TheirsWinTies):
			if machines[i].Name != m.Name || !machines[i].NameAt.Equal(m.NameAt) {
				machines[i], res.Changed = m, true
			}
		case machines[i].Name != m.Name || !machines[i].NameAt.Equal(m.NameAt):
			res.Ahead = true
		}
	}

	// The names the user gave servers.
	names := maps.Clone(r.serverNames)
	if names == nil {
		names = map[string]ServerName{}
	}
	for id, e := range theirServers {
		if e.ServerNameAt.IsZero() || !has(e) {
			continue
		}
		cur, ok := names[id]
		if !ok || takeTheirs(e.ServerNameAt, cur.At, o.TheirsWinTies) {
			if !ok || cur.Name != e.ServerName || !cur.At.Equal(e.ServerNameAt) {
				names[id] = ServerName{Name: cleanNameOrNone(e.ServerName), At: e.ServerNameAt.UTC()}
				res.Changed = true
			}
		} else if cur.Name != e.ServerName || !cur.At.Equal(e.ServerNameAt) {
			res.Ahead = true
		}
	}
	for _, d := range kept {
		if d.Server == nil || d.Server.ServerID == o.Peer {
			continue
		}
		if n, ok := names[d.Server.ServerID]; ok && !n.At.IsZero() {
			if e, theirsToo := theirServers[d.Server.ServerID]; !theirsToo || e.ServerNameAt.IsZero() {
				res.Ahead = true
			}
		}
	}

	if !res.Changed && len(res.Dropped) == 0 {
		return res, nil
	}
	prevDevices, prevRemoved := r.devices, r.removed
	r.devices, r.removed, r.machines, r.serverNames = kept, all, machines, names
	for _, d := range res.Dropped {
		r.forgetServerNameLocked(d)
	}
	if err := r.write(); err != nil {
		r.devices, r.removed, r.machines, r.serverNames = prevDevices, prevRemoved, prevMachines, prevNames
		return MergeResult{}, fmt.Errorf("write %s: %w", r.path, err)
	}
	res.Changed = true
	for _, d := range res.Dropped {
		delete(r.touched, d.ID)
	}
	return res, nil
}

// cleanNameOrNone is name trimmed and cut to 64 runes, "" for a name that is
// only spaces: the user gave the server its own name back.
func cleanNameOrNone(name string) string {
	if strings.TrimSpace(name) == "" {
		return ""
	}
	return cleanName(name)
}

// Clear forgets every device, removal, machine and server name: this server
// left its family (its main removed it, or it unlinked), and admits none of
// the family's devices any more.
func (r *Registry) Clear() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.devices) == 0 && len(r.removed) == 0 && len(r.serverNames) == 0 {
		return nil
	}
	prevDevices, prevRemoved, prevMachines, prevNames := r.devices, r.removed, r.machines, r.serverNames
	r.devices, r.removed, r.machines, r.serverNames = nil, nil, nil, nil
	if err := r.write(); err != nil {
		r.devices, r.removed, r.machines, r.serverNames = prevDevices, prevRemoved, prevMachines, prevNames
		return fmt.Errorf("write %s: %w", r.path, err)
	}
	clear(r.touched)
	return nil
}

// MintServer gives the server s a server-kind device here, with s as what it
// announced, and returns the device and its new token: the credential a new
// main hands to the main it replaces, which has none, so that it can link
// here. A server-kind device for s.ServerID already here gets a new token
// instead, so minting again never makes a second one.
func (r *Registry) MintServer(s Server) (Device, string, error) {
	if err := s.Validate(); err != nil {
		return Device{}, "", err
	}
	s.Hosts = slices.Clone(s.Hosts)
	token, err := newToken()
	if err != nil {
		return Device{}, "", err
	}
	at := r.now().UTC()

	r.mu.Lock()
	defer r.mu.Unlock()
	i := slices.IndexFunc(r.devices, func(d Device) bool {
		return d.IsServer() && d.Server != nil && d.Server.ServerID == s.ServerID
	})
	prevDevices := r.devices
	if i < 0 {
		r.devices = append(slices.Clone(r.devices), Device{
			ID: r.newID(), Kind: KindServer, Name: cleanName(s.Name), PairedAt: at, LastSeen: at,
		})
		i = len(r.devices) - 1
	} else {
		r.devices = slices.Clone(r.devices)
	}
	r.devices[i].TokenHash, r.devices[i].Server, r.devices[i].ServerAt = hashToken(token), &s, at
	if err := r.write(); err != nil {
		r.devices = prevDevices
		return Device{}, "", fmt.Errorf("write %s: %w", r.path, err)
	}
	delete(r.touched, r.devices[i].ID)
	return r.devices[i], token, nil
}

// SetServer keeps s, which the server-kind device id announced, with the
// device, and writes the file when it changed. It reports whether it did.
func (r *Registry) SetServer(id string, s Server) (bool, error) {
	if err := s.Validate(); err != nil {
		return false, err
	}
	s.Hosts = slices.Clone(s.Hosts)

	r.mu.Lock()
	defer r.mu.Unlock()
	i := r.indexOf(id)
	switch {
	case i < 0:
		return false, fmt.Errorf("no device %q", id)
	case !r.devices[i].IsServer():
		return false, fmt.Errorf("device %q is not a server", id)
	case r.devices[i].Server != nil && r.devices[i].Server.equal(s):
		return false, nil
	}
	prev, prevAt := r.devices[i].Server, r.devices[i].ServerAt
	r.devices[i].Server, r.devices[i].ServerAt = &s, r.now().UTC()
	if err := r.write(); err != nil {
		r.devices[i].Server, r.devices[i].ServerAt = prev, prevAt
		return false, fmt.Errorf("write %s: %w", r.path, err)
	}
	return true, nil
}

// Subordinates returns what the server-kind devices announced, each under
// the name the user gave it when they did, sorted by name and server id: on
// a main, the servers it lists in every welcome. A server-kind device that
// has not announced itself yet is left out.
func (r *Registry) Subordinates() []Server {
	r.mu.Lock()
	out := []Server{}
	for _, d := range r.devices {
		if d.IsServer() && d.Server != nil {
			s := *d.Server
			s.Hosts = slices.Clone(s.Hosts)
			s.Name = r.namedLocked(d).ShownName()
			out = append(out, s)
		}
	}
	r.mu.Unlock()
	slices.SortFunc(out, func(a, b Server) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.ServerID, b.ServerID)
	})
	return out
}

// Block stops admitting the devices of apps ids here, and keeps them in the
// family's registry: the page's "only on this server". It returns
// ErrNoDevice when one of them is not a device of an app this registry
// holds; nothing is blocked then.
func (r *Registry) Block(ids ...string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range ids {
		if i := r.indexOf(id); i < 0 || r.devices[i].IsServer() {
			return ErrNoDevice
		}
	}
	prev := r.blocked
	blocked := maps.Clone(r.blocked)
	if blocked == nil {
		blocked = map[string]bool{}
	}
	for _, id := range ids {
		blocked[id] = true
	}
	r.blocked = blocked
	if err := r.write(); err != nil {
		r.blocked = prev
		return fmt.Errorf("write %s: %w", r.path, err)
	}
	return nil
}

// UnblockAll admits again every device removed only here, and reports
// whether there was any: a server that becomes the main serves the whole
// family.
func (r *Registry) UnblockAll() (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.blocked) == 0 {
		return false, nil
	}
	prev := r.blocked
	r.blocked = nil
	if err := r.write(); err != nil {
		r.blocked = prev
		return false, fmt.Errorf("write %s: %w", r.path, err)
	}
	return true, nil
}
