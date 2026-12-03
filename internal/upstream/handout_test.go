package upstream

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/FLighter7/workspace-server/internal/wsclient"
)

// Handing subordinates out to devices, on real servers linked over WebRTC:
// the subordinate announces itself with its registry of the family, the
// main lists it in every welcome and sends it the merged registry, and the
// subordinate admits the family's devices, also while the main is away and
// after a restart.

// The subordinate announces itself at every link session, and again when
// how devices reach it changes; the main lists it in every welcome, and the
// subordinate's own welcome lists its main. A subordinate links no server:
// a server-kind pairing there is notMain.
func TestAnnounceAndWelcomeList(t *testing.T) {
	main := startNode(t, "Desk")
	sub := startNode(t, "Laptop")
	sub.linkTo(main)
	waitFor(t, "the link", func() bool { return sub.link.Status().Connected })

	phone := main.device("todo")
	if got, want := phone.welcome.Servers, []wsclient.Server{sub.self()}; !reflect.DeepEqual(got, want) {
		t.Errorf("the main's welcome lists %+v, want %+v", got, want)
	}
	if phone.welcome.Role != RoleMain {
		t.Errorf("the main's role %q", phone.welcome.Role)
	}
	tab := sub.device("todo")
	if want := []wsclient.Server{main.self()}; !reflect.DeepEqual(tab.welcome.Servers, want) || tab.welcome.Role != RoleSubordinate {
		t.Errorf("the subordinate's welcome %+v, want role subordinate and its main, %+v", tab.welcome, want)
	}

	ctx, cancel := context.WithTimeout(context.Background(), testDeadline)
	defer cancel()
	secret, _ := sub.secrets.Issue()
	cl := sub.dial(ctx, "todo").cl
	if _, _, err := cl.Pair(ctx, "server", secret, "Tablet"); !wsclient.HasCode(err, "notMain") {
		t.Errorf("a server-kind pair on the subordinate: %v, want notMain", err)
	}
	if !sub.secrets.Check(secret) {
		t.Error("the refused pairing used the secret up")
	}

	sub.selfName.Store("Laptop 2")
	sub.selfPort.Store(47999)
	sub.link.SelfChanged()
	waitFor(t, "the main to keep the new announce", func() bool {
		list := main.devices.Subordinates()
		return len(list) == 1 && list[0].Name == "Laptop 2" && list[0].Port == 47999
	})
	if phone := main.device("todo"); len(phone.welcome.Servers) != 1 || phone.welcome.Servers[0].Port != 47999 {
		t.Errorf("the main's welcome after the change lists %+v", phone.welcome.Servers)
	}

	for _, d := range main.devices.List() {
		if d.IsServer() {
			main.hub.RemoveDevice(d.ID)
		}
	}
	if phone := main.device("todo"); phone.welcome.Servers == nil || len(phone.welcome.Servers) != 0 {
		t.Errorf("after the subordinate's removal the main lists %+v, want []", phone.welcome.Servers)
	}
}

// The family's registry travels both ways: a device paired on the main is
// admitted on the subordinate, which keeps it in its devices.json (the
// token's hash, never the token); a machine renamed on the subordinate is
// renamed on the main; and a device removed on either is refused on both,
// its sessions closed.
func TestRegistryReplication(t *testing.T) {
	main := startNode(t, "Desk")
	sub := startNode(t, "Laptop")
	sub.linkTo(main)
	waitFor(t, "the link", func() bool { return sub.link.Status().Connected })

	id, token := main.pair("todo")
	waitFor(t, "the subordinate to admit the device", func() bool { _, ok := sub.devices.Get(id); return ok })
	tab := sub.connect("todo", id, token)
	if st := sub.link.Status(); st.Devices != 1 {
		t.Errorf("status %+v, want 1 device admitted", st)
	}
	raw, err := os.ReadFile(filepath.Join(sub.dir, "devices.json"))
	if err != nil {
		t.Fatal(err)
	}
	d, _ := main.devices.Get(id)
	if !strings.Contains(string(raw), d.TokenHash) || strings.Contains(string(raw), token) {
		t.Errorf("devices.json %s: want the token's hash and never the token", raw)
	}

	// Renamed on the subordinate, later than on the main: the main takes it.
	if err := sub.devices.RenameMachine(d.Machine, "Laptop's name"); err != nil {
		t.Fatal(err)
	}
	sub.hub.DevicesChanged()
	waitFor(t, "the main to take the name given on the subordinate", func() bool {
		for _, m := range main.devices.Machines() {
			if m.ID == d.Machine {
				return m.Name == "Laptop's name"
			}
		}
		return false
	})

	// Removed on the subordinate: the main removes it too.
	other, otherToken := main.pair("todo")
	waitFor(t, "the subordinate to admit the second device", func() bool { _, ok := sub.devices.Get(other); return ok })
	onMain := main.connect("todo", other, otherToken)
	sub.hub.RemoveDevice(other)
	waitFor(t, "the main to drop the device removed on the subordinate", func() bool { _, ok := main.devices.Get(other); return !ok })
	select {
	case <-onMain.cl.Done():
	case <-ctx(t).Done():
		t.Fatal("the removed device's session on the main stayed open")
	}

	main.hub.RemoveDevice(id)
	waitFor(t, "the subordinate to drop the device", func() bool { _, ok := sub.devices.Get(id); return !ok })
	select {
	case <-tab.cl.Done():
	case <-ctx(t).Done():
		t.Fatal("the removed device's session on the subordinate stayed open")
	}
	if _, err := sub.tryConnect("todo", id, token); !wsclient.HasCode(err, "badToken") {
		t.Errorf("hello after the removal: %v, want badToken", err)
	}
}

// With the main out of reach, the subordinate still admits the main's
// devices, after its own restart too. A device removed on the main
// meanwhile is still admitted, until the next link brings the registry.
func TestReplicaWhileTheMainIsAway(t *testing.T) {
	main := startNode(t, "Desk")
	sub := startNode(t, "Laptop")
	v1 := main.write("todo", `{"v":1}`, nil)
	sub.linkTo(main)
	waitFor(t, "the first pull", func() bool { return sub.etag("todo") == v1 })
	id, token := main.pair("todo")
	kept, keptToken := main.pair("todo")
	waitFor(t, "the subordinate to admit both", func() bool {
		_, ok1 := sub.devices.Get(id)
		_, ok2 := sub.devices.Get(kept)
		return ok1 && ok2
	})

	if err := main.l.Close(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the link to notice", func() bool { return !sub.link.Status().Connected })
	tab := sub.connect("todo", id, token)
	away := tab.put(t, &v1, `{"v":"away"}`)

	sub.restart()
	if sub.link.Role() != RoleSubordinate {
		t.Fatal("the restarted server is not a subordinate")
	}
	tab = sub.connect("todo", id, token)
	if tab.welcome.Revision == nil || *tab.welcome.Revision != revOne(away) {
		t.Errorf("after the restart the device sees %v, want the revision of %s", tab.welcome.Revision, away)
	}

	main.hub.RemoveDevice(id)
	if _, err := sub.tryConnect("todo", id, token); err != nil {
		t.Errorf("until the next link the removed device is admitted; hello: %v", err)
	}

	main.listen()
	waitFor(t, "the push after the main came back", func() bool { return main.etag("todo") == away })
	waitFor(t, "the subordinate to drop the device", func() bool { _, ok := sub.devices.Get(id); return !ok })
	if _, err := sub.tryConnect("todo", id, token); !wsclient.HasCode(err, "badToken") {
		t.Errorf("hello after the next link: %v, want badToken", err)
	}
	sub.connect("todo", kept, keptToken)
}

// Presence across the family: a device connected to one subordinate is
// connected through it on the main and on the other subordinate, and goes
// when the device leaves, or when that subordinate's link goes.
func TestPresenceAcrossTheFamily(t *testing.T) {
	main := startNode(t, "Desk")
	laptop := startNode(t, "Laptop")
	tablet := startNode(t, "Tablet")
	laptop.linkTo(main)
	tablet.linkTo(main)
	id, token := main.pair("todo")
	waitFor(t, "the laptop to admit the device", func() bool { _, ok := laptop.devices.Get(id); return ok })

	through := func(n *node, want ...string) func() bool {
		return func() bool { return slices.Equal(n.hub.FamilyPresence()[id].Via, want) }
	}
	phone := laptop.connect("todo", id, token)
	waitFor(t, "the main to see the phone through the laptop", through(main, laptop.id.ServerID))
	waitFor(t, "the tablet to see the phone through the laptop", through(tablet, laptop.id.ServerID))

	phone.cl.Close()
	waitFor(t, "the main to see the phone gone", through(main))
	waitFor(t, "the tablet to see the phone gone", through(tablet))
	if main.hub.FamilyPresence()[id].LastSeen.IsZero() {
		t.Error("the main does not know when the phone was last seen")
	}

	laptop.connect("todo", id, token)
	waitFor(t, "the main to see the phone again", through(main, laptop.id.ServerID))
	laptop.cutOff(main, true)
	laptop.link.NetworkChanged()
	waitFor(t, "the main to drop the laptop's devices", through(main))
	waitFor(t, "the laptop to forget the main's view", func() bool {
		return slices.Equal(laptop.hub.FamilyPresence()[id].Via, []string{laptop.id.ServerID})
	})
}

// A subordinate the main removed is no longer of the family: it forgets the
// family's registry, and the family's devices are no longer admitted there.
func TestRemovedSubordinateForgetsTheRegistry(t *testing.T) {
	main := startNode(t, "Desk")
	sub := startNode(t, "Laptop")
	sub.linkTo(main)
	id, _ := main.pair("todo")
	waitFor(t, "the subordinate to admit the device", func() bool { _, ok := sub.devices.Get(id); return ok })

	for _, d := range main.devices.List() {
		if d.IsServer() {
			main.hub.RemoveDevice(d.ID)
		}
	}
	waitFor(t, "the link to halt", func() bool { return sub.link.Status().Halted })
	if _, ok := sub.devices.Get(id); ok {
		t.Error("the main's device is still admitted")
	}
	if list := sub.devices.List(); len(list) != 0 {
		t.Errorf("the registry still holds %+v", list)
	}
}

// ctx is a context that ends at the test's deadline for the network.
func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), testDeadline)
	t.Cleanup(cancel)
	return c
}
