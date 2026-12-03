package apps

import (
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// plain is a without when its labels changed.
func plain(a App) App { return App{ID: a.ID, Name: a.Name, Quota: a.Quota} }

// clock is a settable clock for a registry.
type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

// server is one server's list, opened afresh with its own clock.
func server(t *testing.T) (*Registry, *clock) {
	t.Helper()
	r, err := Open(filepath.Join(t.TempDir(), "apps.json"))
	if err != nil {
		t.Fatal(err)
	}
	c := &clock{t: time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)}
	r.SetClock(c.now)
	return r, c
}

// tell merges from's list into to's, as a server hears another's.
func tell(t *testing.T, to, from *Registry, theirsWinTies bool) MergeResult {
	t.Helper()
	res, err := to.Merge(from.List(), from.Removed(), theirsWinTies)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// An app added on either side reaches the other; one removed on either side
// goes from both, with the removal kept; and added again later, it comes
// back.
func TestMergeAddsAndRemoves(t *testing.T) {
	desk, deskClock := server(t)
	lap, lapClock := server(t)
	lapClock.advance(time.Minute)
	if err := lap.Add(App{ID: "notes", Name: "Notes"}); err != nil {
		t.Fatal(err)
	}
	if res := tell(t, lap, desk, true); !res.Ahead || res.Changed {
		t.Errorf("the laptop hearing the desk = %+v, want it ahead and unchanged", res)
	}
	if res := tell(t, desk, lap, false); !res.Changed || len(res.Gone) != 0 {
		t.Errorf("the desk hearing the laptop = %+v", res)
	}
	if got := ids(desk.List()); !reflect.DeepEqual(got, []string{"notes", "todo"}) {
		t.Fatalf("the desk lists %v", got)
	}

	// Removed on the laptop: the desk is told to remove it, and keeps the
	// removal once it does.
	lapClock.advance(time.Minute)
	if err := lap.Remove("notes"); err != nil {
		t.Fatal(err)
	}
	res := tell(t, desk, lap, false)
	if !reflect.DeepEqual(res.Gone, []string{"notes"}) {
		t.Fatalf("the desk hearing the removal = %+v, want notes gone", res)
	}
	if err := desk.Remove("notes"); err != nil {
		t.Fatal(err)
	}
	if got := desk.Removed(); len(got) != 1 || got[0].ID != "notes" || !got[0].At.Equal(lapClock.now()) {
		t.Errorf("the desk keeps the removal %+v, want the laptop's own", got)
	}
	if res := tell(t, lap, desk, true); res.Ahead || res.Changed || len(res.Gone) != 0 {
		t.Errorf("the two after the removal = %+v, want nothing to do", res)
	}

	// An old list that still has it does not bring it back.
	stale := []App{{ID: "notes", Name: "Notes", AddedAt: time.Date(2026, 12, 3, 10, 1, 0, 0, time.UTC)}}
	if res, err := desk.Merge(stale, nil, true); err != nil || res.Changed || !res.Ahead {
		t.Errorf("a list from before the removal = %+v, %v; want it ignored, and the desk ahead", res, err)
	}

	// Added again on the desk, later: it lives again on both.
	deskClock.advance(time.Hour)
	if err := desk.Add(App{ID: "notes", Name: "Notes again"}); err != nil {
		t.Fatal(err)
	}
	if res := tell(t, lap, desk, true); !res.Changed {
		t.Errorf("the laptop hearing the app again = %+v", res)
	}
	if a, ok := lap.Get("notes"); !ok || a.Name != "Notes again" {
		t.Errorf("the laptop has %+v, %v; want the app added again", a, ok)
	}
}

// A name or a quota takes the later of two changes, and on equal times the
// main's; a quota out of range is not taken.
func TestMergeLabels(t *testing.T) {
	desk, deskClock := server(t)
	lap, lapClock := server(t)
	deskClock.advance(time.Minute)
	if _, err := desk.SetQuota("todo", 20<<20); err != nil {
		t.Fatal(err)
	}
	lapClock.advance(2 * time.Minute)
	if _, err := lap.SetQuota("todo", 30<<20); err != nil {
		t.Fatal(err)
	}
	tell(t, desk, lap, false)
	tell(t, lap, desk, true)
	for name, r := range map[string]*Registry{"desk": desk, "laptop": lap} {
		if a, _ := r.Get("todo"); a.Quota != 30<<20 {
			t.Errorf("%s: quota %d, want the later 30 MiB", name, a.Quota)
		}
	}

	// The same moment on both: the main's.
	deskClock.t, lapClock.t = time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	if _, err := desk.SetQuota("todo", 40<<20); err != nil {
		t.Fatal(err)
	}
	if _, err := lap.SetQuota("todo", 60<<20); err != nil {
		t.Fatal(err)
	}
	if res := tell(t, desk, lap, false); res.Changed {
		t.Errorf("the main hearing a tie = %+v, want its own kept", res)
	}
	if res := tell(t, lap, desk, true); !res.Changed || res.Ahead {
		t.Errorf("the subordinate hearing a tie = %+v, want the main's taken", res)
	}
	if a, _ := lap.Get("todo"); a.Quota != 40<<20 {
		t.Errorf("the subordinate's quota %d, want the main's", a.Quota)
	}

	big := []App{{ID: "todo", Name: "Todo", Quota: MaxQuota + 1, QuotaAt: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}}
	if res, err := lap.Merge(big, nil, true); err != nil || res.Changed {
		t.Errorf("a quota out of range = %+v, %v; want it not taken", res, err)
	}
}

// Removals are kept newest first up to MaxRemovals, and survive a reopen.
func TestRemovalsKept(t *testing.T) {
	r, c := server(t)
	var removed []Removal
	for i := range MaxRemovals + 3 {
		removed = append(removed, Removal{ID: fmt.Sprintf("app-%04d", i), At: c.now().Add(time.Duration(i) * time.Second)})
	}
	if _, err := r.Merge(nil, removed, true); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(r.path)
	if err != nil {
		t.Fatal(err)
	}
	got := reopened.Removed()
	if len(got) != MaxRemovals || got[0].ID != removed[3].ID || got[len(got)-1].ID != removed[len(removed)-1].ID {
		t.Errorf("%d removals kept, the first %s; want the newest %d", len(got), got[0].ID, MaxRemovals)
	}
}

// A removal reaches only the addition it names: a server that removed its
// own app before it joined the family does not remove the family's app of
// that id, nor its data, and a later removal in the family reaches every
// copy of the family's addition.
func TestRemovalReachesOnlyItsAddition(t *testing.T) {
	desk, _ := server(t)
	lap, lapClock := server(t)
	lapClock.advance(time.Hour)
	if err := lap.Remove("todo"); err != nil {
		t.Fatal(err)
	}
	res := tell(t, desk, lap, false)
	if len(res.Gone) != 0 {
		t.Fatalf("the desk hearing the laptop's own old removal = %+v, want nothing gone", res)
	}
	if res := tell(t, lap, desk, true); !res.Changed || len(res.Gone) != 0 {
		t.Errorf("the laptop hearing the desk = %+v, want the desk's todo taken", res)
	}
	if _, ok := lap.Get("todo"); !ok {
		t.Fatal("the laptop does not list the family's todo")
	}

	// Removed now, in the family: the same addition on both goes.
	if err := lap.Remove("todo"); err != nil {
		t.Fatal(err)
	}
	if res := tell(t, desk, lap, false); !reflect.DeepEqual(res.Gone, []string{"todo"}) {
		t.Errorf("the desk hearing the family's removal = %+v, want todo gone", res)
	}
}

// A new server's default todo changes no quota the family set: its name and
// quota are no one's change.
func TestDefaultAppTakesTheFamilysQuota(t *testing.T) {
	desk, deskClock := server(t)
	deskClock.advance(-24 * time.Hour)
	if _, err := desk.SetQuota("todo", 200<<20); err != nil {
		t.Fatal(err)
	}
	lap, _ := server(t) // made later, with its own default todo
	tell(t, desk, lap, false)
	tell(t, lap, desk, true)
	for name, r := range map[string]*Registry{"desk": desk, "laptop": lap} {
		if a, _ := r.Get("todo"); a.Quota != 200<<20 {
			t.Errorf("%s: todo's quota %d, want the family's 200 MiB", name, a.Quota)
		}
	}
}

// An app removed only here: not served (List, Get), kept in the family's
// list (Entries) and in its merges, never removed by a merge of a list
// that still has it; added again, it is served again with the family's
// labels and the typed ones; IncludeAll serves every one again.
func TestExclude(t *testing.T) {
	desk, _ := server(t)
	lap, lapClock := server(t)
	if err := lap.Add(App{ID: "notes", Name: "Notes"}); err != nil {
		t.Fatal(err)
	}
	tell(t, desk, lap, false)
	if err := lap.Exclude("notes"); err != nil {
		t.Fatal(err)
	}
	if _, ok := lap.Get("notes"); ok || len(lap.List()) != 1 || len(lap.Entries()) != 2 {
		t.Errorf("after the exclusion: Get %v, List %v, Entries %v", ok, lap.List(), lap.Entries())
	}
	if err := lap.Exclude("notes"); err == nil {
		t.Error("an app excluded twice")
	}
	if res := tell(t, lap, desk, true); res.Changed || res.Ahead || len(res.Gone) != 0 {
		t.Errorf("the laptop hearing the desk's list with notes = %+v, want nothing to do", res)
	}
	if _, ok := lap.Get("notes"); ok {
		t.Error("a merge served the excluded app again")
	}
	if res := tell(t, desk, lap, false); len(res.Gone) != 0 {
		t.Errorf("the desk hearing the laptop = %+v, want notes kept", res)
	}

	lapClock.advance(time.Minute)
	if err := lap.Add(App{ID: "notes", Name: "Notes", Quota: 20 << 20}); err != nil {
		t.Fatal(err)
	}
	if a, ok := lap.Get("notes"); !ok || a.Quota != 20<<20 {
		t.Errorf("added again: %+v, %v; want it served with the quota typed", a, ok)
	}

	if err := lap.Exclude("todo"); err != nil {
		t.Fatal(err)
	}
	if back, err := lap.IncludeAll(); err != nil || !back {
		t.Fatalf("IncludeAll = %v, %v", back, err)
	}
	if _, ok := lap.Get("todo"); !ok {
		t.Error("IncludeAll did not serve todo again")
	}

	// Removed in the family while excluded here: nothing of it here to
	// remove, and it goes from the list.
	if err := lap.Exclude("todo"); err != nil {
		t.Fatal(err)
	}
	if err := desk.Remove("todo"); err != nil {
		t.Fatal(err)
	}
	if res := tell(t, lap, desk, true); len(res.Gone) != 0 {
		t.Errorf("a family removal of an excluded app = %+v, want nothing gone here", res)
	}
	for _, a := range lap.Entries() {
		if a.ID == "todo" {
			t.Error("the excluded app the family removed is still in the list")
		}
	}
}
