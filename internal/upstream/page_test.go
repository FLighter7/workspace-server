package upstream

import (
	"errors"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/FLighter7/workspace-server/internal/apps"
	"github.com/FLighter7/workspace-server/internal/devices"
	"github.com/FLighter7/workspace-server/internal/protocol"
	"github.com/FLighter7/workspace-server/internal/wsclient"
)

// What the subordinate's page does with the family, on real servers linked
// over WebRTC: pairing a device there, and unlinking.

// A subordinate pairs a device itself, on a machine of the family's, while
// the main is reachable and while it is not: the device's welcome lists the
// main, and the main admits the device once the registry reaches it.
func TestPairingOnASubordinate(t *testing.T) {
	main := startNode(t, "Desk")
	sub := startNode(t, "Laptop")
	sub.linkTo(main)
	waitFor(t, "the link", func() bool { return sub.link.Status().Connected })
	notes, _, err := main.devices.Pair("notes", "Windows Edge")
	if err != nil {
		t.Fatal(err)
	}
	if err := main.devices.RenameMachine(notes.Machine, "Laptop itself"); err != nil {
		t.Fatal(err)
	}
	main.hub.DevicesChanged()
	waitFor(t, "the subordinate to learn the family's machine", func() bool {
		list := sub.devices.Machines()
		return len(list) == 1 && list[0].ID == notes.Machine && list[0].Name == "Laptop itself"
	})

	secret, _ := sub.secrets.IssueFor(notes.Machine)
	d := sub.dial(ctx(t), "todo")
	t.Cleanup(d.cl.Close)
	p, w, err := d.cl.Pair(ctx(t), "", secret, "Browser")
	if err != nil {
		t.Fatalf("pair on the subordinate: %v", err)
	}
	if _, err := d.cl.Head(ctx(t)); err != nil { // confirms the pairing
		t.Fatal(err)
	}
	if got, want := w.Servers, []wsclient.Server{main.self()}; w.Role != RoleSubordinate || !reflect.DeepEqual(got, want) {
		t.Errorf("the subordinate's welcome lists %+v as %s, want its main", got, w.Role)
	}
	if got, _ := sub.devices.Get(p.Device); got.Machine != notes.Machine {
		t.Errorf("the browser is on machine %q, want the one chosen, %q", got.Machine, notes.Machine)
	}
	waitFor(t, "the main to admit the browser", func() bool {
		got, ok := main.devices.Get(p.Device)
		return ok && got.Machine == notes.Machine
	})
	main.connect("todo", p.Device, p.Token)

	// The main away: the subordinate pairs all the same, and the main
	// admits the device once the two meet.
	if err := main.l.Close(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the link to notice", func() bool { return !sub.link.Status().Connected })
	id, token := sub.pair("todo")
	sub.connect("todo", id, token)
	if _, ok := main.devices.Get(id); ok {
		t.Fatal("the main knows the device before the two met")
	}
	main.listen()
	waitFor(t, "the main to admit the device paired while it was away", func() bool { _, ok := main.devices.Get(id); return ok })
	main.connect("todo", id, token)
}

// Unlinking stops the link, deletes upstream.json, stops admitting the
// main's devices (closing their sessions) and makes the server a main
// again; the main forgets the server and stops handing it out. The data
// stays on both sides, and the server can link again.
func TestUnlink(t *testing.T) {
	main := startNode(t, "Desk")
	sub := startNode(t, "Laptop")
	if err := main.apps.Add(apps.App{ID: "notes", Name: "Notes"}); err != nil {
		t.Fatal(err)
	}
	main.hub.AppsChanged()
	v1 := main.write("todo", `{"v":1}`, nil)
	sub.linkTo(main)
	waitFor(t, "the pull", func() bool { return sub.etag("todo") == v1 })
	id, token := main.pair("todo")
	waitFor(t, "the subordinate to admit the device", func() bool { _, ok := sub.devices.Get(id); return ok })
	tab := sub.connect("todo", id, token)
	waitFor(t, "the link", func() bool { return sub.link.Status().Connected })

	forgotten, err := sub.link.Unlink(ctx(t))
	if err != nil || !forgotten {
		t.Fatalf("unlink: forgotten %v, %v; want the main told", forgotten, err)
	}
	if _, err := os.Stat(sub.linkDeps.Path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("upstream.json after unlinking: %v", err)
	}
	if role := sub.link.Role(); role != RoleMain {
		t.Errorf("the role after unlinking is %q", role)
	}
	if st := sub.link.Status(); st.Linked || st.Connected || st.Halted || st.Devices != 0 || len(st.Apps) != 0 {
		t.Errorf("the status after unlinking %+v", st)
	}
	if list := sub.devices.List(); len(list) != 0 {
		t.Errorf("the family's registry after unlinking %+v", list)
	}
	select {
	case <-tab.cl.Done():
	case <-ctx(t).Done():
		t.Fatal("the main's device kept its session on the unlinked server")
	}
	if _, err := sub.tryConnect("todo", id, token); !wsclient.HasCode(err, "badToken") {
		t.Errorf("the main's device on the unlinked server: %v, want badToken", err)
	}
	if slices.ContainsFunc(main.devices.List(), devices.Device.IsServer) {
		t.Errorf("the main still knows the server: %+v", main.devices.List())
	}
	if phone := main.device("todo"); phone.welcome.Servers == nil || len(phone.welcome.Servers) != 0 {
		t.Errorf("the main still hands out %+v", phone.welcome.Servers)
	}

	// The data stays, and nothing moves any more.
	if sub.etag("todo") != v1 {
		t.Errorf("the unlinked server's document %q, want %q", sub.etag("todo"), v1)
	}
	if _, ok := sub.apps.Get("notes"); !ok {
		t.Error("the app taken from the main left the unlinked server's list")
	}
	connects := sub.link.connectCount()
	v2 := main.write("todo", `{"v":2}`, &v1)
	time.Sleep(300 * time.Millisecond)
	if sub.etag("todo") != v1 || sub.link.connectCount() != connects {
		t.Errorf("the unlinked server still syncs: etag %q, connects %d → %d", sub.etag("todo"), connects, sub.link.connectCount())
	}
	if _, err := sub.link.Unlink(ctx(t)); !errors.Is(err, ErrNotLinked) {
		t.Errorf("a second unlink: %v, want ErrNotLinked", err)
	}

	// Linking again is a first link: the two sets differ, so they diverged,
	// and a device of the main keeps the main's.
	sub.linkTo(main)
	waitFor(t, "the main to know the divergence", func() bool { return len(main.hub.Divergences("todo")) == 1 })
	main.device("todo").resolve(t, sub.id.ServerID, protocol.KeepMain)
	waitFor(t, "the pull after linking again", func() bool { return sub.etag("todo") == v2 })
}

// A main out of reach is not told: the server unlinks all the same, and the
// main keeps the server-kind device until it is removed on its page. A
// server the main had removed already counts as forgotten.
func TestUnlinkWhileTheMainIsAway(t *testing.T) {
	main := startNode(t, "Desk")
	sub := startNode(t, "Laptop")
	sub.linkTo(main)
	waitFor(t, "the link", func() bool { return sub.link.Status().Connected })
	if err := main.l.Close(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the link to notice", func() bool { return !sub.link.Status().Connected })

	forgotten, err := sub.link.Unlink(ctx(t))
	if err != nil || forgotten {
		t.Fatalf("unlink: forgotten %v, %v; want unlinked, the main not told", forgotten, err)
	}
	if _, err := os.Stat(sub.linkDeps.Path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("upstream.json after unlinking: %v", err)
	}
	if !slices.ContainsFunc(main.devices.List(), devices.Device.IsServer) {
		t.Error("the main lost the server-kind device it was never told about")
	}

	main.listen()
	sub.linkTo(main)
	waitFor(t, "the link", func() bool { return sub.link.Status().Connected })
	for _, d := range main.devices.List() {
		if d.IsServer() {
			main.hub.RemoveDevice(d.ID)
		}
	}
	waitFor(t, "the link to halt", func() bool { return sub.link.Status().Halted })
	if forgotten, err := sub.link.Unlink(ctx(t)); err != nil || !forgotten {
		t.Errorf("unlinking a removed server: forgotten %v, %v; want forgotten", forgotten, err)
	}
}
