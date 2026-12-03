package devices

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func entry(id, app string) Entry {
	return Entry{ID: id, App: app, Name: "Phone", TokenHash: strings.Repeat("a", 64), PairedAt: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)}
}

func ids(list []Device) map[string]bool {
	out := map[string]bool{}
	for _, d := range list {
		out[d.ID] = true
	}
	return out
}

// Merge takes the union of both registries less every device removed on
// either side, never takes this server itself, and takes a server it
// already has under another id once. What it drops is returned, and the
// result survives a reopen.
func TestMerge(t *testing.T) {
	r, path, _ := openFresh(t)
	own, _, _ := r.Pair("todo", "Desk phone")
	gone, _, _ := r.Pair("todo", "Old phone")
	lost, _, _ := r.Pair("todo", "Lost phone")
	r.Remove(lost.ID) // removed here; the other side still has it
	srv, _, _ := r.PairServer("Laptop")
	if _, err := r.SetServer(srv.ID, laptop()); err != nil {
		t.Fatal(err)
	}

	self := laptop()
	self.ServerID, self.Name = "SelfServer01", "Self"
	other := laptop()
	other.ServerID = "Lp7tOp0123ab" // the laptop again, under another id
	list := []Entry{
		{ID: own.ID, App: "todo", Name: "Renamed", TokenHash: own.TokenHash},
		entry("NewPhone000001", "todo"),
		{ID: lost.ID, App: "todo", Name: "Lost phone", TokenHash: lost.TokenHash},
		{ID: "SelfDevice0001", Kind: KindServer, TokenHash: strings.Repeat("b", 64), Server: &self},
		{ID: "MyCredential01", Kind: KindServer, TokenHash: strings.Repeat("c", 64)},
		{ID: "LaptopAgain001", Kind: KindServer, TokenHash: strings.Repeat("d", 64), Server: &other},
		{ID: "Broken", App: "", TokenHash: "nope"},
	}
	o := MergeOptions{Self: Self{ServerID: "SelfServer01", Device: "MyCredential01"}}
	res, err := r.Merge(list, []Tombstone{{ID: gone.ID, At: time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)}}, o)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Dropped) != 1 || res.Dropped[0].ID != gone.ID || !res.Changed {
		t.Errorf("Merge = %+v, want the device removed on the other side dropped", res)
	}
	if !res.Ahead {
		t.Error("a removal only this side holds did not make it ahead")
	}
	want := map[string]bool{own.ID: true, srv.ID: true, "NewPhone000001": true}
	reopened, err := Open(path, newClock().now)
	if err != nil {
		t.Fatal(err)
	}
	for _, reg := range []*Registry{r, reopened} {
		if got := ids(reg.List()); !reflect.DeepEqual(got, want) {
			t.Errorf("devices %v, want %v", got, want)
		}
		removed := map[string]bool{}
		for _, tomb := range reg.Removed() {
			removed[tomb.ID] = true
		}
		if !removed[gone.ID] || !removed[lost.ID] {
			t.Errorf("removed %+v, want both removals", reg.Removed())
		}
	}
	if d, _ := r.Get(own.ID); d.Name != "Desk phone" {
		t.Errorf("a device's pairing name changed to %q: it never does", d.Name)
	}
	if d, ok := r.Get("NewPhone000001"); !ok || d.Name != "Phone" || d.LastSeen.IsZero() {
		t.Errorf("a merged device %+v, want its name and a time", d)
	}

	// Nothing new: nothing written, nothing dropped.
	if res, err := r.Merge(list, nil, o); err != nil || res.Changed || len(res.Dropped) != 0 {
		t.Errorf("Merge again = %+v, %v", res, err)
	}
}

// A label takes the later of two changes, whichever side made it; on equal
// times the side that is the main wins.
func TestMergeLabels(t *testing.T) {
	desk, _, deskClock := openFresh(t)
	phone, _ := mustPair(t, desk, "todo", "iPhone Safari")
	srv, _, _ := desk.PairServer("NAS")
	nas := laptop()
	nas.ServerID, nas.Name = "Nas0Nas0Nas0", "NAS"
	if _, err := desk.SetServer(srv.ID, nas); err != nil {
		t.Fatal(err)
	}
	lap, _, lapClock := openFresh(t)
	toLaptop := MergeOptions{Self: Self{ServerID: laptop().ServerID}, Peer: "Desk00000001", TheirsWinTies: true}
	toDesk := MergeOptions{Self: Self{ServerID: "Desk00000001"}, Peer: laptop().ServerID}
	if _, err := lap.Merge(desk.Entries(), desk.Removed(), toLaptop); err != nil {
		t.Fatal(err)
	}

	// Later on the laptop: the desk takes it.
	lapClock.advance(time.Minute)
	if err := lap.RenameMachine(phone.Machine, "Alice"); err != nil {
		t.Fatal(err)
	}
	if err := lap.RenameServer(srv.ID, "Cellar"); err != nil {
		t.Fatal(err)
	}
	res, err := lap.Merge(desk.Entries(), desk.Removed(), toLaptop)
	if err != nil || !res.Ahead || res.Changed {
		t.Fatalf("the laptop merging the desk's older labels = %+v, %v; want it ahead and unchanged", res, err)
	}
	if res, err := desk.Merge(lap.Entries(), lap.Removed(), toDesk); err != nil || !res.Changed {
		t.Fatalf("the desk merging the laptop's = %+v, %v", res, err)
	}
	if got := machineNameOf(desk, phone.Machine); got != "Alice" {
		t.Errorf("the desk names the phone %q, want the later Alice", got)
	}
	if got := shownName(t, desk, srv.ID); got != "Cellar" {
		t.Errorf("the desk names the NAS %q, want the later Cellar", got)
	}

	// Later still on the desk, the phone grouped with another app's
	// pairing: the laptop takes it.
	deskClock.advance(2 * time.Minute)
	moved, err := desk.MoveDevice(phone.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if moved != phone.Machine {
		t.Fatalf("a device alone on its machine moved to %q", moved)
	}
	notes, _ := mustPair(t, desk, "notes", "iPhone Safari")
	if _, err := desk.MoveDevice(phone.ID, notes.Machine); err != nil {
		t.Fatal(err)
	}
	if res, err := lap.Merge(desk.Entries(), desk.Removed(), toLaptop); err != nil || !res.Changed || res.Ahead {
		t.Fatalf("the laptop merging the desk's later labels = %+v, %v; want it changed, and nothing to tell", res, err)
	}
	if d, _ := lap.Get(phone.ID); d.Machine != notes.Machine {
		t.Errorf("the laptop has the phone on %q, want %q", d.Machine, notes.Machine)
	}
	if !reflect.DeepEqual(entriesOf(lap), entriesOf(desk)) {
		t.Errorf("the two differ:\nlaptop %+v\ndesk   %+v", entriesOf(lap), entriesOf(desk))
	}
}

// Changed at the same moment on both sides, the main's label wins on both.
func TestMergeTieGoesToTheMain(t *testing.T) {
	desk, _, _ := openFresh(t)
	phone, _ := mustPair(t, desk, "todo", "iPhone Safari")
	lap, _, _ := openFresh(t)
	toLaptop := MergeOptions{Peer: "Desk00000001", TheirsWinTies: true}
	toDesk := MergeOptions{Self: Self{ServerID: "Desk00000001"}}
	if _, err := lap.Merge(desk.Entries(), desk.Removed(), toLaptop); err != nil {
		t.Fatal(err)
	}
	// Both clocks read the same.
	if err := desk.RenameMachine(phone.Machine, "Desk's name"); err != nil {
		t.Fatal(err)
	}
	if err := lap.RenameMachine(phone.Machine, "Laptop's name"); err != nil {
		t.Fatal(err)
	}
	if res, err := desk.Merge(lap.Entries(), lap.Removed(), toDesk); err != nil || res.Changed {
		t.Fatalf("the main merging a tie = %+v, %v; want its own kept", res, err)
	}
	res, err := lap.Merge(desk.Entries(), desk.Removed(), toLaptop)
	if err != nil || !res.Changed || res.Ahead {
		t.Fatalf("the subordinate merging a tie = %+v, %v; want the main's taken", res, err)
	}
	for name, r := range map[string]*Registry{"desk": desk, "laptop": lap} {
		if got := machineNameOf(r, phone.Machine); got != "Desk's name" {
			t.Errorf("%s names the phone %q, want the main's", name, got)
		}
	}
}

// A subordinate is ahead of its main while it holds a device, a removal or a
// later label the main lacks; an entry for the main itself is no news to it.
func TestMergeAhead(t *testing.T) {
	desk, _, _ := openFresh(t)
	lap, _, _ := openFresh(t)
	o := MergeOptions{Peer: "Desk00000001", TheirsWinTies: true}
	if res, _ := lap.Merge(desk.Entries(), desk.Removed(), o); res.Ahead || res.Changed {
		t.Errorf("two empty registries: %+v", res)
	}
	main := laptop()
	main.ServerID, main.Name = "Desk00000001", "Desk"
	if _, _, err := lap.MintServer(main); err != nil {
		t.Fatal(err)
	}
	if res, _ := lap.Merge(desk.Entries(), desk.Removed(), o); res.Ahead {
		t.Error("an entry for the main made the subordinate ahead of it")
	}
	phone, _ := mustPair(t, lap, "todo", "Phone")
	if res, _ := lap.Merge(desk.Entries(), desk.Removed(), o); !res.Ahead {
		t.Error("a device only the subordinate holds did not make it ahead")
	}
	if _, err := desk.Merge(lap.Entries(), lap.Removed(), MergeOptions{Self: Self{ServerID: "Desk00000001"}}); err != nil {
		t.Fatal(err)
	}
	if res, _ := lap.Merge(desk.Entries(), desk.Removed(), o); res.Ahead {
		t.Error("ahead after the main took its registry")
	}
	lap.Remove(phone.ID)
	if res, _ := lap.Merge(desk.Entries(), desk.Removed(), o); !res.Ahead {
		t.Error("a removal only the subordinate holds did not make it ahead")
	}
}

// A main and two subordinates that change the registry apart, each telling
// the main and taking its answer, end up holding the same registry.
func TestFamilyConverges(t *testing.T) {
	const deskID = "Desk00000001"
	desk, _, deskClock := openFresh(t)
	subs := map[string]*Registry{}
	clocks := map[string]*clock{}
	opts := map[string]MergeOptions{}
	for _, id := range []string{"Lap000000001", "Lap000000002"} {
		cred, _, _ := desk.PairServer(id)
		s := laptop()
		s.ServerID, s.Name = id, id
		if _, err := desk.SetServer(cred.ID, s); err != nil {
			t.Fatal(err)
		}
		r, _, clk := openFresh(t)
		subs[id], clocks[id] = r, clk
		opts[id] = MergeOptions{Self: Self{ServerID: id, Device: cred.ID}, Peer: deskID, TheirsWinTies: true}
	}
	exchange := func() {
		t.Helper()
		for round := 0; ; round++ {
			if round > 5 {
				t.Fatal("the family does not settle")
			}
			told := false
			for id, sub := range subs {
				res, err := sub.Merge(desk.Entries(), desk.Removed(), opts[id])
				if err != nil {
					t.Fatal(err)
				}
				if res.Ahead {
					told = true
					if _, err := desk.Merge(sub.Entries(), sub.Removed(), MergeOptions{Self: Self{ServerID: deskID}, Peer: id}); err != nil {
						t.Fatal(err)
					}
				}
			}
			if !told {
				return
			}
		}
	}
	phone, _ := mustPair(t, desk, "todo", "iPhone Safari")
	tablet, _ := mustPair(t, subs["Lap000000001"], "todo", "iPad Safari")
	exchange()

	deskClock.advance(time.Minute)
	clocks["Lap000000001"].advance(2 * time.Minute)
	clocks["Lap000000002"].advance(3 * time.Minute)
	if err := desk.RenameMachine(phone.Machine, "First"); err != nil {
		t.Fatal(err)
	}
	if err := subs["Lap000000001"].RenameMachine(phone.Machine, "Second"); err != nil {
		t.Fatal(err)
	}
	if err := subs["Lap000000002"].RenameMachine(phone.Machine, "Third"); err != nil {
		t.Fatal(err)
	}
	subs["Lap000000002"].Remove(tablet.ID)
	exchange()

	want := entriesOf(desk)
	for id, sub := range subs {
		if got := entriesOf(sub); !reflect.DeepEqual(got, want) {
			t.Errorf("%s holds\n%+v\nthe main\n%+v", id, got, want)
		}
	}
	if got := machineNameOf(desk, phone.Machine); got != "Third" {
		t.Errorf("the phone is %q, want the latest name", got)
	}
	if _, ok := desk.Get(tablet.ID); ok {
		t.Error("the tablet removed on a subordinate is still on the main")
	}
}

// entriesOf is r's registry of apps' devices, as it travels.
func entriesOf(r *Registry) []Entry {
	var out []Entry
	for _, e := range r.Entries() {
		if !e.IsServer() {
			out = append(out, e)
		}
	}
	return out
}

func machineNameOf(r *Registry, id string) string {
	for _, m := range r.Machines() {
		if m.ID == id {
			return m.Name
		}
	}
	return ""
}

// Removals are kept newest first up to MaxTombstones.
func TestTombstonesAreCapped(t *testing.T) {
	r, _, clk := openFresh(t)
	var removed []Tombstone
	for i := range MaxTombstones + 5 {
		removed = append(removed, Tombstone{ID: "Gone" + strings.Repeat("x", 3) + string(rune('a'+i%26)) + strings.Repeat("y", i/26%10) + "z" + itoa(i), At: clk.now().Add(time.Duration(i) * time.Second)})
	}
	if _, err := r.Merge(nil, removed, MergeOptions{}); err != nil {
		t.Fatal(err)
	}
	got := r.Removed()
	if len(got) != MaxTombstones || got[0].ID != removed[5].ID || got[len(got)-1].ID != removed[len(removed)-1].ID {
		t.Errorf("%d removals kept, first %s; want the newest %d", len(got), got[0].ID, MaxTombstones)
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	s := ""
	for ; i > 0; i /= 10 {
		s = string(rune('0'+i%10)) + s
	}
	return s
}

// MintServer makes one server-kind device for a server, and a new token for
// it when minted again.
func TestMintServer(t *testing.T) {
	r, _, _ := openFresh(t)
	d1, token1, err := r.MintServer(laptop())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Authenticate("todo", d1.ID, token1); !ok || !d1.IsServer() || d1.Server == nil || d1.Name != "Laptop" {
		t.Fatalf("the minted device %+v is not a server admitted with its token", d1)
	}
	d2, token2, err := r.MintServer(laptop())
	if err != nil {
		t.Fatal(err)
	}
	if d2.ID != d1.ID || token2 == token1 || len(r.List()) != 1 {
		t.Errorf("minted again: %+v (%d devices), want the same device with a new token", d2, len(r.List()))
	}
	if _, ok := r.Authenticate("", d1.ID, token1); ok {
		t.Error("the old token still works")
	}
	if _, _, err := r.MintServer(Server{ServerID: "bad"}); err == nil {
		t.Error("minted for a server that is not valid")
	}
}

// Clear forgets the devices, the removals and the servers' names: the server
// left its family.
func TestClear(t *testing.T) {
	r, path, _ := openFresh(t)
	d, _, _ := r.Pair("todo", "Phone")
	r.Remove(d.ID)
	r.Pair("todo", "Tablet")
	srv := linkedLaptop(t, r)
	if err := r.RenameServer(srv.ID, "Work"); err != nil {
		t.Fatal(err)
	}
	if err := r.Clear(); err != nil {
		t.Fatal(err)
	}
	if len(r.List()) != 0 || len(r.Removed()) != 0 || len(r.Machines()) != 0 {
		t.Errorf("after Clear: %+v, removed %+v", r.List(), r.Removed())
	}
	if again, err := Open(path, newClock().now); err != nil || len(again.List()) != 0 {
		t.Errorf("reopened after Clear: %v, %v", again, err)
	}
	if strings.Contains(string(readFile(t, path)), "Work") {
		t.Error("a server's name is still on disk after Clear")
	}
}

// Entries that break the rules are refused by Validate.
func TestEntryValidate(t *testing.T) {
	s := laptop()
	for name, e := range map[string]Entry{
		"a server with an app":      {ID: "Laptop00000001", App: "todo", Kind: KindServer, TokenHash: strings.Repeat("a", 64)},
		"a device without an app":   {ID: "Phone000000001", TokenHash: strings.Repeat("a", 64)},
		"an unknown kind":           {ID: "Phone000000001", App: "todo", Kind: "robot", TokenHash: strings.Repeat("a", 64)},
		"a device with a server":    {ID: "Phone000000001", App: "todo", TokenHash: strings.Repeat("a", 64), Server: &s},
		"a long name":               {ID: "Phone000000001", App: "todo", Name: strings.Repeat("я", 65), TokenHash: strings.Repeat("a", 64)},
		"a server that is not one":  {ID: "Laptop00000001", Kind: KindServer, TokenHash: strings.Repeat("a", 64), Server: &Server{ServerID: "x"}},
		"a hash that is not a hash": {ID: "Phone000000001", App: "todo", TokenHash: "abc"},
	} {
		if e.Validate() == nil {
			t.Errorf("%s: valid", name)
		}
	}
	if err := (Entry{ID: "Laptop00000001", Kind: KindServer, TokenHash: strings.Repeat("a", 64), Server: &s}).Validate(); err != nil {
		t.Errorf("a server-kind entry: %v", err)
	}
}
