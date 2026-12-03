package apps

import (
	"errors"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func newPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "sub", "apps.json")
}

func openFresh(t *testing.T) (*Registry, string) {
	t.Helper()
	path := newPath(t)
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return r, path
}

// The default app is an addition of this server's own, stamped when it was
// made, which a removal made elsewhere does not reach.
func TestOpenWritesDefault(t *testing.T) {
	r, path := openFresh(t)
	want := []App{{ID: "todo", Name: "Todo", Quota: 52428800}}
	if got := r.List(); len(got) != 1 || got[0].AddedAt.IsZero() || !reflect.DeepEqual([]App{plain(got[0])}, want) {
		t.Errorf("List() = %+v, want %+v", got, want)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("apps.json not created: %v", err)
	}
	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.List(); len(got) != 1 || !reflect.DeepEqual([]App{plain(got[0])}, want) || !got[0].AddedAt.Equal(r.List()[0].AddedAt) {
		t.Errorf("reopened List() = %+v, want %+v", got, want)
	}
}

func TestValidID(t *testing.T) {
	valid := []string{"todo", "a", "my-app-2", strings.Repeat("a", 64), "conf", "com10", "lpt", "nul-1", "auxiliary"}
	invalid := []string{"", "Todo", "../x", "a/b", "a.b", "a b", "é", "a\n", strings.Repeat("a", 65),
		// Windows' reserved device names: the id names a folder.
		"con", "prn", "aux", "nul", "com1", "com9", "lpt1", "com0", "lpt0"}
	for _, id := range valid {
		if !ValidID(id) {
			t.Errorf("ValidID(%q) = false, want true", id)
		}
	}
	for _, id := range invalid {
		if ValidID(id) {
			t.Errorf("ValidID(%q) = true, want false", id)
		}
	}
}

func TestAddValidates(t *testing.T) {
	r, path := openFresh(t)

	invalid := map[string]App{
		"empty id":     {ID: ""},
		"uppercase id": {ID: "Notes"},
		"traversal id": {ID: "../x"},
		"quota low":    {ID: "n", Quota: 1<<20 - 1},
		"quota high":   {ID: "n", Quota: MaxQuota + 1},
		"quota neg":    {ID: "n", Quota: -5},
		"id and quota": {ID: "N", Quota: 1},
	}
	for name, a := range invalid {
		if err := r.Add(a); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: Add(%+v) = %v, want ErrInvalid", name, a, err)
		}
	}
	if err := r.Add(App{ID: "todo"}); !errors.Is(err, ErrExists) {
		t.Errorf("duplicate: got %v, want ErrExists", err)
	}
	if got := r.List(); len(got) != 1 {
		t.Fatalf("failed adds changed the list: %+v", got)
	}

	// Range edges are accepted.
	for _, a := range []App{
		{ID: "lo", Quota: 1 << 20},
		{ID: "hi", Quota: MaxQuota},
	} {
		if err := r.Add(a); err != nil {
			t.Errorf("Add(%+v) = %v, want nil", a, err)
		}
	}

	if err := r.Add(App{ID: "notes", Name: "Notes", Quota: 2 << 20}); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := reopened.Get("notes")
	want := App{ID: "notes", Name: "Notes", Quota: 2 << 20}
	if !ok || plain(got) != want {
		t.Errorf("Get(notes) after reopen = %+v, %v; want %+v", got, ok, want)
	}
}

func TestAddAppliesDefaults(t *testing.T) {
	r, path := openFresh(t)
	if err := r.Add(App{ID: "notes"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Add(App{ID: "blank", Name: "  \t "}); err != nil {
		t.Fatal(err)
	}
	if err := r.Add(App{ID: "padded", Name: "  Padded  "}); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []App{
		{ID: "notes", Name: "notes", Quota: 52428800},
		{ID: "blank", Name: "blank", Quota: 52428800},
		{ID: "padded", Name: "Padded", Quota: 52428800},
	} {
		if got, ok := reopened.Get(want.ID); !ok || plain(got) != want {
			t.Errorf("Get(%s) = %+v, %v; want %+v", want.ID, got, ok, want)
		}
	}
}

func TestListSortedAndCopied(t *testing.T) {
	r, _ := openFresh(t)
	for _, id := range []string{"zeta", "alpha", "mid"} {
		if err := r.Add(App{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	var ids []string
	for _, a := range r.List() {
		ids = append(ids, a.ID)
	}
	if want := []string{"alpha", "mid", "todo", "zeta"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("ids %v, want %v", ids, want)
	}
	list := r.List()
	list[0].Name = "changed"
	if a, _ := r.Get("alpha"); a.Name == "changed" {
		t.Error("List returned the registry's own slice")
	}
	if _, ok := r.Get("missing"); ok {
		t.Error("Get(missing) = true")
	}
}

func TestRemove(t *testing.T) {
	r, path := openFresh(t)
	if err := r.Remove("todo"); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Get("todo"); ok {
		t.Error("todo still present")
	}
	if err := r.Remove("todo"); !errors.Is(err, ErrNotFound) {
		t.Errorf("second Remove = %v, want ErrNotFound", err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.List(); len(got) != 0 {
		t.Errorf("removal did not persist (an empty list must not be replaced by the default): %+v", got)
	}
}

// SetQuota changes one app's quota on disk, reports whether it changed,
// reads 0 as the default, and refuses an unknown app or a quota out of
// range.
func TestSetQuota(t *testing.T) {
	r, path := openFresh(t)
	if changed, err := r.SetQuota("todo", 2*MinQuota); err != nil || !changed {
		t.Fatalf("SetQuota = %v, %v; want a change", changed, err)
	}
	if changed, err := r.SetQuota("todo", 2*MinQuota); err != nil || changed {
		t.Errorf("SetQuota of the same quota = %v, %v; want no change", changed, err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if a, _ := reopened.Get("todo"); a.Quota != 2*MinQuota || a.Name != "Todo" {
		t.Errorf("after a reopen: %+v, want the new quota and the name kept", a)
	}
	if _, err := r.SetQuota("todo", 0); err != nil {
		t.Fatal(err)
	}
	if a, _ := r.Get("todo"); a.Quota != DefaultQuota {
		t.Errorf("a zero quota gave %d, want the default", a.Quota)
	}
	if _, err := r.SetQuota("missing", MinQuota); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetQuota of an unknown app = %v, want ErrNotFound", err)
	}
	if _, err := r.SetQuota("todo", MinQuota-1); !errors.Is(err, ErrInvalid) {
		t.Errorf("SetQuota under the minimum = %v, want ErrInvalid", err)
	}
}

func TestReloadIfChanged(t *testing.T) {
	r, path := openFresh(t)

	changed, err := r.ReloadIfChanged()
	if changed || err != nil {
		t.Fatalf("untouched file: changed=%v err=%v", changed, err)
	}

	hand := `{"apps":[{"id":"todo","name":"Todo","quota":52428800},{"id":"extra","name":"Extra","quota":3145728}]}`
	if err := os.WriteFile(path, []byte(hand), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err = r.ReloadIfChanged()
	if !changed || err != nil {
		t.Fatalf("hand edit: changed=%v err=%v", changed, err)
	}
	if got, ok := r.Get("extra"); !ok || got != (App{ID: "extra", Name: "Extra", Quota: 3 << 20}) {
		t.Errorf("Get(extra) = %+v, %v", got, ok)
	}
	if changed, err = r.ReloadIfChanged(); changed || err != nil {
		t.Errorf("second call: changed=%v err=%v", changed, err)
	}

	if err := os.WriteFile(path, []byte(`{"apps": [`), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err = r.ReloadIfChanged()
	if changed || err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("invalid JSON: changed=%v err=%v, want an error naming %s", changed, err, path)
	}
	if len(r.List()) != 2 {
		t.Errorf("invalid file replaced the list: %+v", r.List())
	}
	if _, ok := r.Get("extra"); !ok {
		t.Error("last good list lost")
	}

	// Fixing the file is picked up.
	if err := os.WriteFile(path, []byte(`{"apps":[{"id":"only"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if changed, err = r.ReloadIfChanged(); !changed || err != nil {
		t.Fatalf("fixed file: changed=%v err=%v", changed, err)
	}
	want := []App{{ID: "only", Name: "only", Quota: 52428800}}
	if got := r.List(); !reflect.DeepEqual(got, want) {
		t.Errorf("List() = %+v, want %+v (zero means default)", got, want)
	}
}

func TestReloadRejectsInvalidEntries(t *testing.T) {
	cases := map[string]string{
		"bad id":     `{"apps":[{"id":"Bad"}]}`,
		"duplicate":  `{"apps":[{"id":"a"},{"id":"a"}]}`,
		"quota high": `{"apps":[{"id":"a","quota":9007199254740993}]}`,
		"negative":   `{"apps":[{"id":"a","quota":-1}]}`,
		"quota low":  `{"apps":[{"id":"a","quota":10}]}`,
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			r, path := openFresh(t)
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			changed, err := r.ReloadIfChanged()
			if changed || !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), path) {
				t.Errorf("changed=%v err=%v, want ErrInvalid naming the file", changed, err)
			}
			if _, ok := r.Get("todo"); !ok || len(r.List()) != 1 {
				t.Errorf("previous list not kept: %+v", r.List())
			}
			if _, err := Open(path); !errors.Is(err, ErrInvalid) {
				t.Errorf("Open: %v, want ErrInvalid", err)
			}
		})
	}
}

func TestOwnWritesAreNotChanges(t *testing.T) {
	r, _ := openFresh(t)
	if err := r.Add(App{ID: "notes"}); err != nil {
		t.Fatal(err)
	}
	if changed, err := r.ReloadIfChanged(); changed || err != nil {
		t.Errorf("after Add: changed=%v err=%v", changed, err)
	}
	if err := r.Remove("notes"); err != nil {
		t.Fatal(err)
	}
	if changed, err := r.ReloadIfChanged(); changed || err != nil {
		t.Errorf("after Remove: changed=%v err=%v", changed, err)
	}
}

func TestReloadMissingFileKeepsList(t *testing.T) {
	r, path := openFresh(t)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	changed, err := r.ReloadIfChanged()
	if changed || err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("changed=%v err=%v, want an error naming the file", changed, err)
	}
	if _, ok := r.Get("todo"); !ok {
		t.Error("list lost")
	}
}

func TestReloadSeesSameSizeEditWithNewTime(t *testing.T) {
	r, path := openFresh(t)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(data), `"Todo"`, `"Tada"`, 1)
	if len(edited) != len(data) {
		t.Fatal("test edit changed the size")
	}
	if err := os.WriteFile(path, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	if changed, err := r.ReloadIfChanged(); !changed || err != nil {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if a, _ := r.Get("todo"); a.Name != "Tada" {
		t.Errorf("name %q, want Tada", a.Name)
	}
}

// handEdit writes content as a person would, with a time the registry
// cannot have seen.
func handEdit(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
}

func ids(list []App) []string {
	var out []string
	for _, a := range list {
		out = append(out, a.ID)
	}
	return out
}

func TestAddKeepsAHandEdit(t *testing.T) {
	r, path := openFresh(t)
	handEdit(t, path, `{"apps":[{"id":"todo"},{"id":"extra"}]}`)
	if err := r.Add(App{ID: "notes"}); err != nil {
		t.Fatal(err)
	}
	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(again.List()); !reflect.DeepEqual(got, []string{"extra", "notes", "todo"}) {
		t.Errorf("the file lists %v, want the hand edit and the page's app", got)
	}
	if changed, err := r.ReloadIfChanged(); !changed || err != nil {
		t.Errorf("first reload after the merge: changed %v, %v; want true", changed, err)
	}
	if changed, err := r.ReloadIfChanged(); changed || err != nil {
		t.Errorf("second reload: changed %v, %v; want false", changed, err)
	}
}

func TestRemoveKeepsAHandEdit(t *testing.T) {
	r, path := openFresh(t)
	handEdit(t, path, `{"apps":[{"id":"todo"},{"id":"extra"}]}`)
	if err := r.Remove("todo"); err != nil {
		t.Fatal(err)
	}
	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(again.List()); !reflect.DeepEqual(got, []string{"extra"}) {
		t.Errorf("the file lists %v, want only the hand edit's extra", got)
	}

	// A hand edit that removed the app already leaves nothing to do.
	handEdit(t, path, `{"apps":[]}`)
	if err := r.Remove("extra"); err != nil {
		t.Errorf("Remove of an app the hand edit removed: %v", err)
	}
}

func TestAddRefusesAnInvalidHandEdit(t *testing.T) {
	r, path := openFresh(t)
	handEdit(t, path, "{")
	if err := r.Add(App{ID: "notes"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Add = %v, want ErrInvalid", err)
	}
	if data, _ := os.ReadFile(path); string(data) != "{" {
		t.Errorf("the hand edit was overwritten: %q", data)
	}
}

func TestUnknownKeysAreLogged(t *testing.T) {
	r, path := openFresh(t)
	var buf strings.Builder
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	handEdit(t, path, `{"apps":[{"id":"todo","Name":"Todo","qouta":3}],"extra":1}`)
	if changed, err := r.ReloadIfChanged(); !changed || err != nil {
		t.Fatalf("changed %v, %v", changed, err)
	}
	if a, _ := r.Get("todo"); a.Quota != DefaultQuota {
		t.Errorf("quota %d, want the default", a.Quota)
	}
	out := buf.String()
	for _, want := range []string{path, `apps[0]: unknown key "qouta"`, `unknown key "extra"`} {
		if !strings.Contains(out, want) {
			t.Errorf("log %q lacks %q", out, want)
		}
	}
	if strings.Contains(out, `"Name"`) {
		t.Errorf("log %q names a key that is read (JSON keys ignore case)", out)
	}
}

func TestOpenRejectsInvalidFile(t *testing.T) {
	path := newPath(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	const junk = "{not json"
	if err := os.WriteFile(path, []byte(junk), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := Open(path)
	if err == nil || r != nil {
		t.Fatalf("Open = %v, %v; want an error", r, err)
	}
	if !strings.Contains(err.Error(), path) {
		t.Errorf("error %q does not name %s", err, path)
	}
	if data, _ := os.ReadFile(path); string(data) != junk {
		t.Errorf("invalid file was modified: %q", data)
	}
}
