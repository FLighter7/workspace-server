package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/FLighter7/workspace-server/internal/config"
)

// asRelease makes this a release build for the test: a development one opens
// only the servers it made.
func asRelease(t *testing.T) {
	t.Helper()
	saved := version
	version = "1.0.0-test"
	t.Cleanup(func() { version = saved })
}

// putData makes an app folder in the WSSData folder of dir: the store's .wss
// folder with an index, data.json holding doc unless it is empty, and n more
// documents f<i>.json of 7 bytes each.
func putData(t *testing.T, dir, id, doc string, n int) {
	t.Helper()
	app := filepath.Join(wssDir(dir), "apps", id)
	writeFileAll(t, filepath.Join(app, ".wss", "index.json"), "{}")
	if doc != "" {
		writeFile(t, filepath.Join(app, "data.json"), doc)
	}
	for i := range n {
		writeFileAll(t, filepath.Join(app, "f", "f"+string(rune('0'+i))+".json"), `{"v":1}`)
	}
}

// inSettings is the path of the server's own file name in the folder dir.
func inSettings(dir, name string) string { return settingsPath(wssDir(dir), name) }

// putServer makes a stopped server in dir, with every file a server writes
// and todo's data. It cannot start: its identity holds an id only.
func putServer(t *testing.T, dir, id, name string) {
	t.Helper()
	wss := wssDir(dir)
	writeFileAll(t, settingsPath(wss, identityFile), `{"serverId":"`+id+`"}`)
	writeConfig(t, dir, config.Config{Name: name, UDPPort: 1, HTTPPort: 2})
	writeFile(t, settingsPath(wss, devicesFile), `{"devices":[{"id":"a"},{"id":"b"}]}`)
	for _, file := range []string{appsFile, upstreamFile, familyFile, logName, lockFile} {
		writeFile(t, settingsPath(wss, file), "{}")
	}
	writeFile(t, filepath.Join(wss, readmeFile), readmeText)
	putData(t, dir, "todo", `{"a":1}`, 1)
}

// tree lists the files and folders below dir with the files' contents, but
// server.lock's, which on Windows does not read while a server runs.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		if d.IsDir() {
			out[filepath.ToSlash(rel)+"/"] = ""
			return nil
		}
		if d.Name() == lockFile {
			out[filepath.ToSlash(rel)] = "a lock"
			return nil
		}
		b, err := os.ReadFile(path)
		out[filepath.ToSlash(rel)] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func sameTree(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

func missing(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, os.ErrNotExist)
}

func TestCheckFolderVerdicts(t *testing.T) {
	asRelease(t)
	type setup func(t *testing.T, open, target string) string // returns the path to check
	cases := []struct {
		name  string
		setup setup
		want  verdict
	}{
		{"same folder", func(t *testing.T, open, _ string) string { return open }, verdictSame},
		{"same folder, not clean", func(t *testing.T, open, _ string) string { return open + string(filepath.Separator) + "." }, verdictSame},
		{"the open WSSData itself", func(t *testing.T, open, _ string) string { return filepath.Join(open, "WSSData") }, verdictSame},
		{"missing, parent exists", func(t *testing.T, _, tgt string) string { return filepath.Join(tgt, "new") }, verdictEmpty},
		{"missing parent", func(t *testing.T, _, tgt string) string { return filepath.Join(tgt, "gone", "new") }, verdictUnavailable},
		{"relative path", func(t *testing.T, _, _ string) string { return "rel/data" }, verdictUnavailable},
		{"a file, not a folder", func(t *testing.T, _, tgt string) string {
			p := filepath.Join(tgt, "file")
			writeFile(t, p, "x")
			return p
		}, verdictUnavailable},
		{"inside the open apps folder", func(t *testing.T, open, _ string) string {
			return filepath.Join(open, "WSSData", "apps", "todo")
		}, verdictUnavailable},
		{"inside another server's folder", func(t *testing.T, _, tgt string) string {
			putServer(t, tgt, "Other", "Attic")
			return filepath.Join(tgt, "WSSData", "settings")
		}, verdictUnavailable},
		{"WSSData is a file there", func(t *testing.T, _, tgt string) string {
			writeFile(t, filepath.Join(tgt, "WSSData"), "x")
			return tgt
		}, verdictUnavailable},
		{"settings is a file there", func(t *testing.T, _, tgt string) string {
			writeFileAll(t, filepath.Join(tgt, "WSSData", "settings"), "x")
			return tgt
		}, verdictUnavailable},
		{"an empty folder", func(t *testing.T, _, tgt string) string { return tgt }, verdictEmpty},
		{"a folder of the user's", func(t *testing.T, _, tgt string) string {
			writeFile(t, filepath.Join(tgt, "photo.jpg"), "x")
			return tgt
		}, verdictEmpty},
		{"apps outside WSSData are not data", func(t *testing.T, _, tgt string) string {
			writeFileAll(t, filepath.Join(tgt, "apps", "notes", "data.json"), `{"n":1}`)
			return tgt
		}, verdictEmpty},
		{"an app folder without .wss is not the server's", func(t *testing.T, _, tgt string) string {
			writeFileAll(t, filepath.Join(tgt, "WSSData", "apps", "notes", "data.json"), `{"n":1}`)
			return tgt
		}, verdictEmpty},
		{"the store's own files alone are not data", func(t *testing.T, _, tgt string) string {
			putData(t, tgt, "notes", "", 0)
			writeFileAll(t, filepath.Join(wssDir(tgt), "apps", "notes", ".wss", "staging", "tx-0123456789abcdef", "b0"), "body")
			return tgt
		}, verdictEmpty},
		{"data without a server", func(t *testing.T, _, tgt string) string {
			putData(t, tgt, "notes", `{"n":1}`, 0)
			return tgt
		}, verdictData},
		{"data in a WSSData folder chosen itself", func(t *testing.T, _, tgt string) string {
			putData(t, tgt, "notes", "", 1)
			return filepath.Join(tgt, "WSSData")
		}, verdictData},
		{"a server", func(t *testing.T, _, tgt string) string {
			putServer(t, tgt, "Other", "Attic")
			return tgt
		}, verdictServer},
		{"a server after a reset, without an identity", func(t *testing.T, _, tgt string) string {
			writeConfig(t, tgt, config.Config{Name: "Attic", UDPPort: 1, HTTPPort: 2})
			return tgt
		}, verdictServer},
		{"a server whose settings do not parse", func(t *testing.T, _, tgt string) string {
			putServer(t, tgt, "Other", "Attic")
			writeFile(t, inSettings(tgt, configFile), "{")
			return tgt
		}, verdictUnavailable},
		{"a server whose identity does not parse", func(t *testing.T, _, tgt string) string {
			putServer(t, tgt, "Other", "Attic")
			writeFile(t, inSettings(tgt, identityFile), "{")
			return tgt
		}, verdictUnavailable},
		{"a move cut short before its settings were whole", func(t *testing.T, _, tgt string) string {
			putServer(t, tgt, "Other", "Attic")
			writeFileAll(t, filepath.Join(tgt, "WSSData", "settings.partial", devicesFile), "{}")
			return tgt
		}, verdictData},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			open, tgt := t.TempDir(), t.TempDir()
			putServer(t, open, "Open", "Desk")
			path := c.setup(t, open, tgt)
			got, err := checkFolder(wssDir(open), path)
			if err != nil {
				t.Fatalf("checkFolder = %v", err)
			}
			if got.Verdict != c.want {
				t.Errorf("verdict %q (%s), want %q", got.Verdict, got.Message, c.want)
			}
			if got.Verdict == verdictUnavailable && got.Message == "" {
				t.Error("no reason")
			}
			// Without an open server the target alone decides; "same" is then
			// a server like any other.
			want := c.want
			if want == verdictSame {
				want = verdictServer
			}
			if alone, err := checkFolder("", path); err != nil || alone.Verdict != want || alone.Current != nil {
				t.Errorf("without an open server: %q (%s), current %v, %v; want %q", alone.Verdict, alone.Message, alone.Current, err, want)
			}
		})
	}
}

func TestCheckFolderDescribesWhatIsThere(t *testing.T) {
	asRelease(t)
	open, tgt := t.TempDir(), t.TempDir()
	putServer(t, open, "Open", "Desk")
	putServer(t, tgt, "Other", "Attic")
	putData(t, tgt, "notes", `{"nn":12}`, 1)
	if err := os.MkdirAll(filepath.Join(tgt, "WSSData", "apps", "Bad_ID"), 0o700); err != nil {
		t.Fatal(err)
	}
	before := tree(t, tgt)
	c, err := checkFolder(wssDir(open), tgt)
	if err != nil {
		t.Fatal(err)
	}
	if want := []appData{{ID: "todo", Size: 7 + 7}}; !slices.Equal(c.Current, want) {
		t.Errorf("current %+v, want %+v", c.Current, want)
	}
	if want := []appData{{ID: "notes", Size: 9 + 7}, {ID: "todo", Size: 7 + 7}}; !slices.Equal(c.Target, want) {
		t.Errorf("target %+v, want %+v", c.Target, want)
	}
	if c.Path != tgt || c.WSS != filepath.Join(tgt, "WSSData") {
		t.Errorf("path %q, WSSData %q", c.Path, c.WSS)
	}
	if want := (serverInfo{Name: "Attic", Devices: 2, HTTPPort: 2}); c.Server == nil || *c.Server != want {
		t.Errorf("server %+v, want %+v", c.Server, want)
	}
	if !sameTree(before, tree(t, tgt)) {
		t.Error("the check changed the folder")
	}

	// A copy of the open server is told from another one.
	writeFile(t, inSettings(tgt, identityFile), `{"serverId":"Open"}`)
	if c, _ := checkFolder(wssDir(open), tgt); c.Server == nil || !c.Server.Copy {
		t.Errorf("server %+v, want a copy of the open one", c.Server)
	}
}

func TestCheckFolderRefusesAServerInUse(t *testing.T) {
	asRelease(t)
	tgt := t.TempDir()
	putServer(t, tgt, "Other", "Attic")
	unlock, err := lockFolder(wssDir(tgt))
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if !lockHeldElsewhere(t, tgt) {
		t.Skip("this system's locks do not exclude the same process")
	}
	if c, _ := checkFolder("", tgt); c.Verdict != verdictUnavailable || !strings.Contains(c.Message, "another workspace-server is running") {
		t.Errorf("verdict %q (%s), want unavailable: a server runs there", c.Verdict, c.Message)
	}
}

// --- A new server, and a moved one -----------------------------------------

func TestCreateServer(t *testing.T) {
	asRelease(t)
	cfg := config.Config{Name: "Attic", UDPPort: 1, HTTPPort: 2}
	dir := filepath.Join(t.TempDir(), "new")
	undo, err := createServer(dir, wssDir(dir), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := readConfig(t, dir); got != cfg {
		t.Errorf("config.json %+v, want %+v", got, cfg)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "WSSData", "README.txt")); string(b) != readmeText {
		t.Errorf("README.txt %q", b)
	}
	if _, err := createServer(dir, wssDir(dir), cfg); err == nil {
		t.Error("a second server was made over the first")
	}
	undo()
	if !missing(dir) {
		t.Errorf("undo left %v", tree(t, dir))
	}
}

// Undoing takes back what was made and nothing else: neither the user's
// files, nor their empty WSSData folder, nor the data the new server was made
// around.
func TestCreateServerUndoKeepsWhatWasThere(t *testing.T) {
	asRelease(t)
	for name, setup := range map[string]func(dir string){
		"the user's files": func(dir string) { writeFile(t, filepath.Join(dir, "photo.jpg"), "x") },
		"an empty WSSData": func(dir string) {
			if err := os.Mkdir(filepath.Join(dir, "WSSData"), 0o700); err != nil {
				t.Fatal(err)
			}
		},
		"data": func(dir string) { putData(t, dir, "todo", `{"a":1}`, 2) },
	} {
		dir := t.TempDir()
		setup(dir)
		before := tree(t, dir)
		undo, err := createServer(dir, wssDir(dir), newConfig())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		undo()
		if after := tree(t, dir); !sameTree(before, after) {
			t.Errorf("%s: before %v, after the undo %v", name, before, after)
		}
	}
}

func TestCreateServerInAMissingPlaceMakesNothing(t *testing.T) {
	gone := filepath.Join(t.TempDir(), "gone")
	if _, err := createServer(filepath.Join(gone, "new"), filepath.Join(gone, "new", "WSSData"), newConfig()); err == nil {
		t.Error("a server was made in a folder whose parent is missing")
	}
	if !missing(gone) {
		t.Error("the missing parent was created")
	}
}

func TestCopyServerCopiesEverything(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	putServer(t, from, "Open", "Desk")
	putData(t, from, "notes", `{"n":2}`, 0)
	writeFileAll(t, filepath.Join(from, "WSSData", "apps", "MyTool", "mine.txt"), "the user's")
	source := tree(t, from)
	if _, err := copyServer(wssDir(from), to, wssDir(to)); err != nil {
		t.Fatalf("copyServer = %v", err)
	}
	if !sameTree(source, tree(t, from)) {
		t.Error("the source changed")
	}
	// Everything but the lock, which belongs to a place, and the user's.
	want := map[string]string{}
	for k, v := range source {
		if k != "WSSData/settings/server.lock" && !strings.HasPrefix(k, "WSSData/apps/MyTool") {
			want[k] = v
		}
	}
	if got := tree(t, to); !sameTree(got, want) {
		t.Errorf("the copy holds\n%v\nwant\n%v", got, want)
	}
	if !hasServer(wssDir(to)) {
		t.Error("the copy is no server")
	}
}

// What is in the target already stays: files of the user's, and a leftover
// of an app folder without data is replaced.
func TestCopyServerIntoAFolderInUse(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	putServer(t, from, "Open", "Desk")
	writeFileAll(t, filepath.Join(to, "WSSData", "apps", "MyTool", "notes.txt"), "the user's")
	writeFileAll(t, filepath.Join(to, "WSSData", "settings", "mine.txt"), "the user's too")
	putData(t, to, "todo", "", 0)
	before := tree(t, to)
	undo, err := copyServer(wssDir(from), to, wssDir(to))
	if err != nil {
		t.Fatalf("copyServer = %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(to, "WSSData", "apps", "todo", "data.json")); string(b) != `{"a":1}` {
		t.Errorf("the copied document: %q", b)
	}
	undo()
	after := tree(t, to)
	delete(before, "WSSData/apps/todo/")
	delete(before, "WSSData/apps/todo/.wss/")
	delete(before, "WSSData/apps/todo/.wss/index.json")
	if !sameTree(before, after) {
		t.Errorf("before %v, after the undo %v", before, after)
	}
}

// What a copy cut short left is cleared by the next one.
func TestCopyServerClearsAnUnfinishedCopy(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	putServer(t, from, "Open", "Desk")
	writeFileAll(t, filepath.Join(to, "WSSData", "settings.partial", identityFile), `{"serverId":"Old"}`)
	writeFileAll(t, filepath.Join(to, "WSSData", "settings", devicesFile), `{"devices":[{"id":"stale"}]}`)
	writeFileAll(t, filepath.Join(to, "WSSData", "apps.partial", "old", "data.json"), "x")
	if _, err := copyServer(wssDir(from), to, wssDir(to)); err != nil {
		t.Fatalf("copyServer = %v", err)
	}
	for _, name := range []string{"settings.partial", "apps.partial"} {
		if !missing(filepath.Join(to, "WSSData", name)) {
			t.Errorf("%s is left", name)
		}
	}
	if n := countDevices(wssDir(to)); n != 2 {
		t.Errorf("%d devices, want the moved server's 2", n)
	}
}

// A copy that fails anywhere leaves the target as it was, and the source
// alone.
func TestCopyServerFailureAddsNothing(t *testing.T) {
	for _, unreadable := range []string{"apps/todo/data.json", "settings/devices.json", "settings/server.log"} {
		from := t.TempDir()
		putServer(t, from, "Open", "Desk")
		makeUnreadable(t, filepath.Join(from, "WSSData", filepath.FromSlash(unreadable)))
		for _, existing := range []bool{true, false} {
			to := t.TempDir()
			if !existing {
				to = filepath.Join(to, "new")
			}
			if _, err := copyServer(wssDir(from), to, wssDir(to)); err == nil {
				t.Fatalf("%s: copyServer = nil, want the read error", unreadable)
			}
			if existing {
				if entries, _ := os.ReadDir(to); len(entries) != 0 {
					t.Errorf("%s: the target holds %v", unreadable, entries)
				}
			} else if !missing(to) {
				t.Errorf("%s: the folder made for the copy stays", unreadable)
			}
		}
		if !hasServer(wssDir(from)) {
			t.Errorf("%s: the source is no server any more", unreadable)
		}
	}
}

func TestCopyServerRefusesATakenOrOverlappingFolder(t *testing.T) {
	from := t.TempDir()
	putServer(t, from, "Open", "Desk")
	server, data := t.TempDir(), t.TempDir()
	putServer(t, server, "Other", "Attic")
	putData(t, data, "notes", `{"n":1}`, 0)
	for _, to := range []string{server, data} {
		before := tree(t, to)
		if _, err := copyServer(wssDir(from), to, wssDir(to)); err == nil {
			t.Errorf("copied over %s", to)
		}
		if !sameTree(before, tree(t, to)) {
			t.Errorf("%s changed", to)
		}
	}
	inner := filepath.Join(from, "WSSData", "inner")
	if _, err := copyServer(wssDir(from), inner, wssDir(inner)); err == nil {
		t.Error("copied into itself")
	}
}

// --- Reset and removal -----------------------------------------------------

func TestResetServerKeepsTheSettings(t *testing.T) {
	dir := t.TempDir()
	putServer(t, dir, "Open", "Desk")
	writeFile(t, inSettings(dir, identityFile+".tmp-123"), "a key") // a write cut short
	writeFileAll(t, filepath.Join(dir, "WSSData", "apps", "MyTool", "notes.txt"), "the user's")
	if err := resetServer(wssDir(dir)); err != nil {
		t.Fatalf("resetServer = %v", err)
	}
	for _, name := range []string{"settings/config.json", "settings/server.log", "settings/server.lock", "README.txt", "apps/MyTool/notes.txt"} {
		if missing(filepath.Join(dir, "WSSData", name)) {
			t.Errorf("%s was removed", name)
		}
	}
	for _, name := range []string{
		"settings/identity.json", "settings/identity.json.tmp-123", "settings/apps.json", "settings/devices.json",
		"settings/upstream.json", "settings/family.json", "apps/todo",
	} {
		if !missing(filepath.Join(dir, "WSSData", name)) {
			t.Errorf("%s is still there", name)
		}
	}
}

func TestRemoveServer(t *testing.T) {
	dir := t.TempDir()
	putServer(t, dir, "Open", "Desk")
	for _, name := range systemFiles {
		writeFile(t, filepath.Join(dir, "WSSData", name), "x")
		writeFile(t, inSettings(dir, name), "x")
	}
	if err := removeServer(wssDir(dir)); err != nil {
		t.Fatalf("removeServer = %v", err)
	}
	if !missing(filepath.Join(dir, "WSSData")) {
		t.Errorf("left: %v", tree(t, dir))
	}
	if missing(dir) {
		t.Error("the folder the user chose went too")
	}
	if err := removeServer(filepath.Join(dir, "WSSData")); err != nil {
		t.Errorf("a missing folder: %v", err)
	}
}

// Whatever is not the server's stays: beside WSSData, in it, among the apps
// and in settings. So does another server next to it.
func TestRemoveServerKeepsEverythingElse(t *testing.T) {
	root := t.TempDir()
	dir, neighbour := filepath.Join(root, "a"), filepath.Join(root, "b")
	putServer(t, dir, "Open", "Desk")
	putServer(t, neighbour, "Other", "Attic")
	keep := []string{
		"mine.txt", "WSSData/notes.txt", "WSSData/README.txt",
		"WSSData/apps/MyTool/notes.txt", "WSSData/apps/notes/random.txt", "WSSData/settings/mine.txt",
	}
	for _, name := range keep {
		if name != "WSSData/README.txt" {
			writeFileAll(t, filepath.Join(dir, name), "the user's")
		}
	}
	before := tree(t, neighbour)
	if err := removeServer(wssDir(dir)); err != nil {
		t.Fatalf("removeServer = %v", err)
	}
	var got []string
	for name := range tree(t, dir) {
		if !strings.HasSuffix(name, "/") {
			got = append(got, name)
		}
	}
	slices.Sort(got)
	slices.Sort(keep)
	if !slices.Equal(got, keep) {
		t.Errorf("left %v, want %v", got, keep)
	}
	if !sameTree(before, tree(t, neighbour)) {
		t.Error("the neighbour changed")
	}
}

func TestRemoveServerRefusesAForeignFolder(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "notes.txt"), "the user's")
	putData(t, dir, "todo", `{"a":1}`, 0) // data without a server is not a server
	before := tree(t, dir)
	for _, path := range []string{dir, wssDir(dir)} {
		if err := removeServer(path); err == nil || !strings.Contains(err.Error(), "holds no workspace-server") {
			t.Errorf("removeServer(%s) = %v, want a refusal", path, err)
		}
	}
	if !sameTree(before, tree(t, dir)) {
		t.Error("the refusal changed the folder")
	}
}

func TestRemoveServerRefusesALockedFolder(t *testing.T) {
	dir := t.TempDir()
	putServer(t, dir, "Open", "Desk")
	unlock, err := lockFolder(wssDir(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	// The lock is per process on some systems, so a second lock in this
	// process may succeed; the test needs one held by another process.
	if !lockHeldElsewhere(t, dir) {
		t.Skip("this system's locks do not exclude the same process")
	}
	if err := removeServer(wssDir(dir)); !errors.Is(err, errLocked) {
		t.Errorf("removeServer = %v, want errLocked", err)
	}
	if missing(inSettings(dir, identityFile)) || missing(filepath.Join(dir, "WSSData", "apps", "todo", "data.json")) {
		t.Error("a file went while the folder was locked")
	}
}

// lockHeldElsewhere reports whether a second lock on the server folder dir
// fails with errLocked while the test holds the first.
func lockHeldElsewhere(t *testing.T, dir string) bool {
	t.Helper()
	unlock, err := lockFolder(wssDir(dir))
	if err == nil {
		unlock()
		return false
	}
	return errors.Is(err, errLocked)
}

func TestAdoptableApps(t *testing.T) {
	dir := t.TempDir()
	putData(t, dir, "todo", `{}`, 0)
	putData(t, dir, "notes", "", 1)
	if err := os.MkdirAll(filepath.Join(dir, "WSSData", "apps", "Bad_ID"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "WSSData", "apps", "stray.json"), "{}")
	if got, want := adoptableApps(wssDir(dir)), []string{"notes", "todo"}; !slices.Equal(got, want) {
		t.Errorf("adoptableApps = %v, want %v", got, want)
	}
	if got := adoptableApps(wssDir(filepath.Join(dir, "missing"))); len(got) != 0 {
		t.Errorf("a missing folder gives %v", got)
	}
}

// A folder named apps that is not ours (a common name) is neither data nor
// deleted: only app folders with a valid id that hold the store's .wss
// folder are ours.
func TestForeignAppsFolderIsNotData(t *testing.T) {
	dir := t.TempDir()
	writeFileAll(t, filepath.Join(dir, "WSSData", "apps", "MyTool", "notes.txt"), "the user's")
	writeFileAll(t, filepath.Join(dir, "WSSData", "apps", "notes", "random.txt"), "the user's too")
	if has, err := hasData(wssDir(dir)); err != nil || has {
		t.Errorf("hasData = %v, %v; a foreign apps folder is not data", has, err)
	}
	putData(t, dir, "todo", `{"a":1}`, 0)
	if has, _ := hasData(wssDir(dir)); !has {
		t.Error("hasData = false with a document")
	}
}

func writeFileAll(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, content)
}

func TestWSSDir(t *testing.T) {
	root := t.TempDir()
	mk := func(rel string, files ...string) string {
		dir := filepath.Join(root, rel)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			writeFileAll(t, filepath.Join(dir, f), "x")
		}
		return dir
	}
	nested := func(dir string) string { return filepath.Join(dir, "WSSData") }
	cases := []struct {
		name, dir, want string
	}{
		{"a plain folder", mk("plain"), nested(filepath.Join(root, "plain"))},
		{"a plain folder holding apps", mk("withapps", "apps/todo/data.json"), nested(filepath.Join(root, "withapps"))},
		{"WSSData with README.txt", mk("a/WSSData", "README.txt"), filepath.Join(root, "a", "WSSData")},
		{"WSSData with apps", mk("b/WSSData", "apps/todo/data.json"), filepath.Join(root, "b", "WSSData")},
		{"an empty WSSData", mk("c/WSSData"), filepath.Join(root, "c", "WSSData")},
		{"WSSData with settings", mk("h/WSSData", "settings/config.json"), filepath.Join(root, "h", "WSSData")},
		{"a missing WSSData", filepath.Join(root, "d", "WSSData"), filepath.Join(root, "d", "WSSData")},
		{"WSSData holding other files only", mk("e/WSSData", "photo.jpg"), nested(filepath.Join(root, "e", "WSSData"))},
		{"WSSData holding only the system's files", mk("g/WSSData", ".DS_Store", "desktop.ini", "Thumbs.db"), filepath.Join(root, "g", "WSSData")},
	}
	// The name in another case is WSSData where the file system ignores
	// case.
	otherCase := mk("f/wssdata", "README.txt")
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		cases = append(cases, struct{ name, dir, want string }{"another case", otherCase, otherCase})
	} else {
		cases = append(cases, struct{ name, dir, want string }{"another case", otherCase, nested(otherCase)})
	}
	for _, c := range cases {
		if got := wssDir(c.dir); got != c.want {
			t.Errorf("%s: wssDir = %s, want %s", c.name, got, c.want)
		}
	}
}

// README.txt is written with WSSData, written again when it is gone, and
// never written over.
func TestEnsureWSSWritesTheReadme(t *testing.T) {
	wss := filepath.Join(t.TempDir(), "WSSData")
	readme := filepath.Join(wss, "README.txt")
	for range 2 {
		if err := ensureWSS(wss); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(readme); err != nil || string(b) != readmeText {
			t.Fatalf("README.txt %q, %v", b, err)
		}
		if err := os.Remove(readme); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, readme, "the user's words")
	if err := ensureWSS(wss); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(readme); string(b) != "the user's words" {
		t.Errorf("README.txt was written over: %q", b)
	}
	if err := ensureWSS(filepath.Join(wss, "gone", "WSSData")); err == nil || !missing(filepath.Join(wss, "gone")) {
		t.Errorf("ensureWSS in a missing folder = %v", err)
	}
}

// Where the file system ignores case, the open WSSData named in another case
// is the same folder, not one inside it.
func TestCheckFolderSameWSSDataInAnotherCase(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		t.Skip("the file system tells case apart")
	}
	open := t.TempDir()
	putServer(t, open, "Open", "Desk")
	for _, target := range []string{filepath.Join(open, "wssdata"), strings.ToUpper(open)} {
		if c, _ := checkFolder(wssDir(open), target); c.Verdict != verdictSame {
			t.Errorf("checkFolder(%s) = %s %q, want same", target, c.Verdict, c.Message)
		}
	}
}

// linkDir makes link a symbolic link to the folder target, or a junction on
// Windows, where a symbolic link needs a privilege.
func linkDir(t *testing.T, target, link string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Skipf("mklink /J: %v %s", err, out)
		}
		return
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink: %v", err)
	}
}

// A WSSData that is a link to the user's folder keeps the link when the
// server goes; only the server's files go from it.
func TestRemoveServerKeepsALinkedWSSData(t *testing.T) {
	real, dir := t.TempDir(), t.TempDir()
	link := filepath.Join(dir, "WSSData")
	linkDir(t, real, link)
	putServer(t, dir, "Open", "Desk")
	if missing(filepath.Join(real, "settings", "config.json")) {
		t.Fatal("the server is not behind the link")
	}
	if err := removeServer(wssDir(dir)); err != nil {
		t.Fatalf("removeServer = %v", err)
	}
	if !isLink(link) {
		t.Errorf("the link is gone or is a folder now")
	}
	if entries, err := os.ReadDir(real); err != nil || len(entries) != 0 {
		t.Errorf("the linked folder holds %v (%v), want nothing", entries, err)
	}
}

// Where the file system ignores case (Windows, and macOS, whose path is
// forced here), a target inside the open WSSData named in another case is
// refused as overlapping.
func TestOverlapIgnoresCaseWhereTheSystemDoes(t *testing.T) {
	if want := runtime.GOOS == "windows" || runtime.GOOS == "darwin"; foldCase != want {
		t.Errorf("foldCase = %v on %s, want %v", foldCase, runtime.GOOS, want)
	}
	saved := foldCase
	foldCase = true
	t.Cleanup(func() { foldCase = saved })
	root := string(filepath.Separator) + "x"
	if !within(filepath.Join(root, "WSSData"), filepath.Join(root, "wssdata", "foo")) {
		t.Error("within ignores no case")
	}
	if !samePath(filepath.Join(root, "WSSData"), filepath.Join(root, "wssdata")) {
		t.Error("samePath ignores no case")
	}
	open := t.TempDir()
	putServer(t, open, "Open", "Desk")
	target := filepath.Join(open, "wssdata", "foo")
	if c, _ := checkFolder(wssDir(open), target); c.Verdict != verdictUnavailable {
		t.Errorf("checkFolder(%s) = %s %q, want unavailable", target, c.Verdict, c.Message)
	}
}
