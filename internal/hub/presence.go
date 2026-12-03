package hub

import (
	"slices"
	"sync"
	"time"

	"github.com/FLighter7/workspace-server/internal/protocol"
)

// Presence across the family (docs/architecture.md, "Presence across the
// family"): which devices are connected to which server of the family now,
// and when one of them last saw each. Each server knows its own sessions; a
// subordinate tells its main its own view over its link session (presence),
// and the main pushes the family's to every subordinate that announced. It
// lives in memory only, and is told again at every link session.

// Seen is a device's presence: the servers of the family it is connected to
// now, by server id, sorted, and when one of them last saw it (zero when
// none has).
type Seen struct {
	Via      []string
	LastSeen time.Time
}

// presenceDelay is how long the hub gathers changes of presence before it
// tells them: a device that opens several sessions at once is told once.
const presenceDelay = 500 * time.Millisecond

// presenceState is what the hub keeps of the family's presence.
type presenceState struct {
	mu sync.Mutex
	// subs is, on a main, what each subordinate (by server id) last told of
	// its own view.
	subs map[string]map[string]Seen
	// main is, on a subordinate, the family's presence as its main last
	// pushed it; nil while the main is out of reach.
	main map[string]Seen
	// pending: a telling is scheduled.
	pending bool
}

// connectedHere is the set of devices with a session here now.
func (h *Hub) connectedHere() map[string]bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make(map[string]bool, len(h.sessions))
	for _, m := range h.sessions {
		out[m.device] = true
	}
	return out
}

// OwnPresence is this server's own view of the family's devices: this
// server's id in Via while a device has a session here, and when it was
// last seen here.
func (h *Hub) OwnPresence() map[string]Seen {
	here := h.connectedHere()
	out := map[string]Seen{}
	for _, d := range h.d.Devices.List() {
		s := Seen{LastSeen: d.LastSeen}
		if here[d.ID] {
			s.Via = []string{h.d.ServerID}
		}
		out[d.ID] = s
	}
	return out
}

// Presence takes a subordinate's own view, told over its link session s: a
// device it lists with its own server id in Via is connected to it now. Only
// the link session of a subordinate that announced itself may tell it; any
// other, or a time that does not read, is a protocol error, which closes the
// session.
func (h *Hub) Presence(s *protocol.Session, seen []protocol.PresenceEntry) *protocol.Error {
	h.mu.Lock()
	m, ok := h.sessions[s]
	h.mu.Unlock()
	if !ok || !m.server || m.app != "" || m.family || !m.registry {
		return &protocol.Error{Code: protocol.CodeProtocol, Message: "only the link session of a subordinate that announced itself may tell presence"}
	}
	d, ok := h.d.Devices.Get(m.device)
	if !ok || d.Server == nil {
		return &protocol.Error{Code: protocol.CodeProtocol, Message: "presence from a server that has not announced itself"}
	}
	view, err := presenceFromWire(seen)
	if err != nil {
		return &protocol.Error{Code: protocol.CodeProtocol, Message: "presence: " + err.Error()}
	}
	// Only what it says of itself counts: the rest of the family is this
	// server's to tell.
	sub := d.Server.ServerID
	for id, v := range view {
		if slices.Contains(v.Via, sub) {
			v.Via = []string{sub}
		} else {
			v.Via = nil
		}
		view[id] = v
	}
	h.pres.mu.Lock()
	if h.pres.subs == nil {
		h.pres.subs = map[string]map[string]Seen{}
	}
	h.pres.subs[sub] = view
	h.pres.mu.Unlock()
	h.presenceChanged()
	return nil
}

// subordinateLeft forgets which devices are connected to the subordinate
// whose link session closed, and keeps when it saw them; nothing is
// connected through a server the main cannot hear.
func (h *Hub) subordinateLeft(device string) {
	d, ok := h.d.Devices.Get(device)
	if !ok || d.Server == nil {
		return
	}
	h.pres.mu.Lock()
	view := h.pres.subs[d.Server.ServerID]
	changed := false
	for id, v := range view {
		if len(v.Via) > 0 {
			v.Via = nil
			view[id] = v
			changed = true
		}
	}
	h.pres.mu.Unlock()
	if changed {
		h.presenceChanged()
	}
}

// SetMainPresence keeps the family's presence as the main pushed it, on a
// subordinate; nil forgets it, while the main is out of reach.
func (h *Hub) SetMainPresence(view map[string]Seen) {
	h.pres.mu.Lock()
	h.pres.main = view
	h.pres.mu.Unlock()
}

// FamilyPresence is the family's presence as this server knows it: on a
// main, its own view and every subordinate's; on a subordinate, the main's,
// with this server's own part taken from its sessions now.
func (h *Hub) FamilyPresence() map[string]Seen {
	out := h.OwnPresence()
	add := func(id string, s Seen) {
		cur := out[id]
		for _, sid := range s.Via {
			if !slices.Contains(cur.Via, sid) {
				cur.Via = append(slices.Clip(cur.Via), sid)
			}
		}
		if s.LastSeen.After(cur.LastSeen) {
			cur.LastSeen = s.LastSeen
		}
		out[id] = cur
	}
	h.pres.mu.Lock()
	if h.role() == protocol.RoleMain {
		for _, view := range h.pres.subs {
			for id, s := range view {
				add(id, s)
			}
		}
	} else {
		for id, s := range h.pres.main {
			s.Via = slices.DeleteFunc(slices.Clone(s.Via), func(sid string) bool { return sid == h.d.ServerID })
			add(id, s)
		}
	}
	h.pres.mu.Unlock()
	for id, s := range out {
		slices.Sort(s.Via)
		out[id] = s
	}
	return out
}

// presenceChanged schedules telling the family's presence, presenceDelay
// from now, unless a telling is scheduled already.
func (h *Hub) presenceChanged() {
	h.pres.mu.Lock()
	if h.pres.pending {
		h.pres.mu.Unlock()
		return
	}
	h.pres.pending = true
	h.pres.mu.Unlock()
	time.AfterFunc(presenceDelay, h.tellPresence)
}

// tellPresence pushes the family's presence to every subordinate that
// announced itself, on a main, and tells Deps.PresenceChanged, whose link,
// on a subordinate, tells the main this server's own view.
func (h *Hub) tellPresence() {
	h.pres.mu.Lock()
	h.pres.pending = false
	h.pres.mu.Unlock()
	if h.role() == protocol.RoleMain {
		list := PresenceToWire(h.FamilyPresence())
		for _, s := range h.registered(func(m member) bool { return m.registry }) {
			s.PushPresence(list)
		}
	}
	if h.d.PresenceChanged != nil {
		h.d.PresenceChanged()
	}
}

// PresenceToWire is a view of presence as it travels, sorted by device id.
func PresenceToWire(view map[string]Seen) []protocol.PresenceEntry {
	out := make([]protocol.PresenceEntry, 0, len(view))
	for id, s := range view {
		via := slices.Clone(s.Via)
		if via == nil {
			via = []string{}
		}
		out = append(out, protocol.PresenceEntry{ID: id, Via: via, LastSeen: wireTime(s.LastSeen)})
	}
	slices.SortFunc(out, func(a, b protocol.PresenceEntry) int {
		switch {
		case a.ID < b.ID:
			return -1
		case a.ID > b.ID:
			return 1
		}
		return 0
	})
	return out
}

// presenceFromWire reads presence as it travels.
func presenceFromWire(seen []protocol.PresenceEntry) (map[string]Seen, error) {
	out := make(map[string]Seen, len(seen))
	for _, e := range seen {
		var at time.Time
		if e.LastSeen != "" {
			t, err := time.Parse(time.RFC3339Nano, e.LastSeen)
			if err != nil {
				return nil, err
			}
			at = t.UTC()
		}
		via := slices.Clone(e.Via)
		slices.Sort(via)
		out[e.ID] = Seen{Via: via, LastSeen: at}
	}
	return out, nil
}
