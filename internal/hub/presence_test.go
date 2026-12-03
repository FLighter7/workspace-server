package hub

import (
	"slices"
	"testing"
	"time"

	"github.com/FLighter7/workspace-server/internal/protocol"
)

// lastPresence is the device id's entry in the last presence frame fc got.
func lastPresence(t *testing.T, fc *fakeChannel, id string) (obj, bool) {
	t.Helper()
	frames := framesOf(fc, "presence")
	if len(frames) == 0 {
		return nil, false
	}
	for _, e := range frames[len(frames)-1]["seen"].([]any) {
		if e.(obj)["id"] == id {
			return e.(obj), true
		}
	}
	return nil, false
}

func via(e obj) []string {
	var out []string
	for _, s := range e["via"].([]any) {
		out = append(out, s.(string))
	}
	return out
}

// On a main: a device with a session here is connected through it, one a
// subordinate says is connected to it through that subordinate; the
// subordinate hears the family's presence, and what it said goes once its
// link session closes.
func TestPresenceOnAMain(t *testing.T) {
	e := newEnv(t)
	phone, phoneToken := e.device(t, "todo")
	tablet, _ := e.device(t, "todo")
	srv, srvToken := e.serverDevice(t)
	link, linkFc := e.linkSession(t, "192.168.1.30:5000", srv, srvToken)
	link.HandleText(announceFrame(laptopInfo()))
	waitFrames(t, linkFc, "devices", 1)

	e.login(t, "192.168.1.9:5000", "todo", phone, phoneToken)
	link.HandleText(frame(obj{"t": "presence", "seen": []any{
		obj{"id": tablet, "via": []any{"Lp7tOp0123ab"}, "lastSeen": "2026-12-03T10:00:00.5Z"},
		// What it says of another server is not taken.
		obj{"id": phone, "via": []any{"Other0000001"}},
	}}))
	waitFor(t, "the family's presence", func() bool {
		p := e.hub.FamilyPresence()
		return slices.Equal(p[phone].Via, []string{"srv-1"}) && slices.Equal(p[tablet].Via, []string{"Lp7tOp0123ab"})
	})
	if p := e.hub.FamilyPresence()[tablet]; !p.LastSeen.Equal(time.Date(2026, 12, 3, 10, 0, 0, 5e8, time.UTC)) {
		t.Errorf("the tablet was last seen %v, want what the subordinate told", p.LastSeen)
	}
	waitFor(t, "the subordinate to hear it", func() bool {
		p, ok := lastPresence(t, linkFc, tablet)
		q, ok2 := lastPresence(t, linkFc, phone)
		return ok && ok2 && slices.Equal(via(p), []string{"Lp7tOp0123ab"}) && slices.Equal(via(q), []string{"srv-1"})
	})

	link.Close()
	waitFor(t, "the subordinate's devices to go", func() bool {
		return len(e.hub.FamilyPresence()[tablet].Via) == 0
	})
	if p := e.hub.FamilyPresence()[tablet]; p.LastSeen.IsZero() {
		t.Error("when the subordinate last saw the tablet went with its link session")
	}
}

// Only a subordinate's link session that announced itself tells presence.
func TestPresenceRefusals(t *testing.T) {
	e := newEnv(t)
	srv, srvToken := e.serverDevice(t)
	silent, fs := e.linkSession(t, "192.168.1.30:5000", srv, srvToken)
	silent.HandleText(frame(obj{"t": "presence", "seen": []any{}}))
	expectClosedWithError(t, fs, protocol.CodeProtocol)

	link, linkFc := e.linkSession(t, "192.168.1.30:5001", srv, srvToken)
	link.HandleText(announceFrame(laptopInfo()))
	waitFrames(t, linkFc, "devices", 1)
	link.HandleText(frame(obj{"t": "presence", "seen": []any{obj{"id": "x", "via": []any{}, "lastSeen": "yesterday"}}}))
	expectClosedWithError(t, linkFc, protocol.CodeProtocol)
}

// On a subordinate: the main's view gives the rest of the family, and this
// server's own part is what its sessions say now; without the main's view,
// only its own.
func TestPresenceOnASubordinate(t *testing.T) {
	e := newEnv(t)
	e.hub.d.Role = func() string { return protocol.RoleSubordinate }
	phone, phoneToken := e.device(t, "todo")
	tablet, _ := e.device(t, "todo")
	e.hub.SetMainPresence(map[string]Seen{
		phone:  {Via: []string{"Desk00000001", "srv-1"}}, // srv-1: stale, the phone is gone from here
		tablet: {Via: []string{"Desk00000001"}, LastSeen: time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)},
	})
	p := e.hub.FamilyPresence()
	if !slices.Equal(p[phone].Via, []string{"Desk00000001"}) || !slices.Equal(p[tablet].Via, []string{"Desk00000001"}) {
		t.Errorf("presence %+v, want both through the main only", p)
	}
	e.login(t, "192.168.1.9:5000", "todo", phone, phoneToken)
	if got := e.hub.FamilyPresence()[phone].Via; !slices.Equal(got, []string{"Desk00000001", "srv-1"}) {
		t.Errorf("the phone connected here too is through %v", got)
	}
	e.hub.SetMainPresence(nil)
	if got := e.hub.FamilyPresence()[tablet].Via; len(got) != 0 {
		t.Errorf("with the main out of reach the tablet is through %v", got)
	}
	if got := e.hub.OwnPresence()[phone].Via; !slices.Equal(got, []string{"srv-1"}) {
		t.Errorf("this server's own view of the phone: %v", got)
	}
}
