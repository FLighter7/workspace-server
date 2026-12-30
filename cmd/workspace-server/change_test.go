package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/FLighter7/workspace-server/internal/autostart"
	"github.com/FLighter7/workspace-server/internal/config"
	"github.com/FLighter7/workspace-server/internal/web"
)

// startWithoutFolder opens the program as its file does, without a folder. Its
// page is on a port of the test's.
func startWithoutFolder(t *testing.T, udp int) *testServer {
	t.Helper()
	onDefaultPort(t, freeTCPPort(t, udp))
	return startWith(t, serverOptions{UDPPort: udp}, defaultPagePort)
}

// check asks what is in the folder dir, as the page does.
func (ts *testServer) check(t *testing.T, dir string) web.DataDirCheck {
	t.Helper()
	code, body := ts.send(t, http.MethodGet, "/api/data-dir?path="+url.QueryEscape(dir), "")
	var c web.DataDirCheck
	if err := json.Unmarshal([]byte(body), &c); code != http.StatusOK || err != nil {
		t.Fatalf("GET /api/data-dir = %d %s", code, body)
	}
	return c
}

// ask asks for action on the folder dir, of which the page showed verdict.
func (ts *testServer) ask(t *testing.T, dir, verdict, action string) (int, string) {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"path": dir, "verdict": verdict, "action": action})
	return ts.send(t, http.MethodPut, "/api/data-dir", string(b))
}

// changeTo does action with the folder dir, goes to the port the answer
// names, as the page does, and waits until the server there is on dir. The
// page answers a moment before the change is final: see changed.
func (ts *testServer) changeTo(t *testing.T, dir, action string) web.Status {
	t.Helper()
	ts.askChange(t, dir, action)
	return ts.waitStatus(t, func(st web.Status) bool { return st.DataDir == wssDir(dir) })
}

// changed is changeTo that also waits until the former folder is let go, and
// deleted after a move.
func (ts *testServer) changed(t *testing.T, dir, action string) web.Status {
	t.Helper()
	const final = "the server folder is now "
	before := strings.Count(ts.logs.String(), final)
	st := ts.changeTo(t, dir, action)
	for deadline := time.Now().Add(waitTime); strings.Count(ts.logs.String(), final) == before; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the change never became final\n%s", ts.logs)
		}
	}
	return st
}

func (ts *testServer) askChange(t *testing.T, dir, action string) {
	t.Helper()
	c := ts.check(t, dir)
	code, body := ts.ask(t, dir, c.Verdict, action)
	var ch web.DataDirChange
	if err := json.Unmarshal([]byte(body), &ch); code != http.StatusAccepted || err != nil || !ch.Restarting {
		t.Fatalf("%s in %s (%s) = %d %s", action, dir, c.Verdict, code, body)
	}
	ts.port = ch.HTTPPort
}

// sendsTo returns an error unless a browser on port is sent to the page on
// the port to.
func sendsTo(port, to int) error {
	noFollow := &http.Client{
		Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 2 * waitTime,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := noFollow.Get(fmt.Sprintf("http://localhost:%d/", port))
	if err != nil {
		return err
	}
	resp.Body.Close()
	if want := fmt.Sprintf("http://localhost:%d/", to); resp.StatusCode != http.StatusTemporaryRedirect || resp.Header.Get("Location") != want {
		return fmt.Errorf("it answers %d %q, want a redirect to %s", resp.StatusCode, resp.Header.Get("Location"), want)
	}
	return nil
}

// quick makes the retries short for the test.
func quick(t *testing.T) {
	t.Helper()
	every, for_, change, open, lock := restartRetryEvery, restartRetryFor, changeRetryFor, openRetryEvery, lockRetryFor
	restartRetryEvery, restartRetryFor, changeRetryFor, openRetryEvery, lockRetryFor = 20*time.Millisecond, 5*time.Second, 100*time.Millisecond, 50*time.Millisecond, 0
	t.Cleanup(func() {
		restartRetryEvery, restartRetryFor, changeRetryFor, openRetryEvery, lockRetryFor = every, for_, change, open, lock
	})
}

// putRunnable makes a stopped server in dir that can start, with a document
// that says its name.
func putRunnable(t *testing.T, dir, name string, udp, port int) {
	t.Helper()
	writeConfig(t, dir, config.Config{Name: name, UDPPort: udp, HTTPPort: port})
	putData(t, dir, "todo", `{"of":"`+name+`"}`, 1)
}

// withoutLog is a server's folder without its log, which every start and
// refusal adds to.
func withoutLog(files map[string]string) map[string]string {
	out := maps.Clone(files)
	delete(out, "WSSData/settings/server.log")
	return out
}

// Opened by hand, the program asks for its folder every time: it is kept in
// memory only.
func TestTheFolderIsChosenOnThePage(t *testing.T) {
	savedHome := homeDir
	homeDir = func() (string, error) { return filepath.FromSlash("/home/me"), nil }
	t.Cleanup(func() { homeDir = savedHome })
	udp := freeUDPPort(t)
	ts := startWithoutFolder(t, udp)
	st := ts.status(t)
	if st.DataDir != "" || st.ServerID != "" || st.Wanted != nil || st.HTTPPort != ts.port || st.Suggested != filepath.FromSlash("/home/me/workspace-server") {
		t.Errorf("without a folder: %+v", st)
	}
	if code, body := ts.send(t, http.MethodGet, "/api/apps", ""); code != http.StatusConflict || !strings.Contains(body, "noFolder") {
		t.Errorf("GET /api/apps without a folder = %d %s", code, body)
	}

	dir := filepath.Join(t.TempDir(), "ws")
	if c := ts.check(t, dir); c.Verdict != "empty" {
		t.Fatalf("check of a new folder: %+v", c)
	}
	if !missing(dir) {
		t.Fatal("the check made the folder")
	}
	made := ts.changeTo(t, dir, "new")
	if made.ServerID == "" || made.HTTPPort != defaultPagePort || made.Wanted != nil || made.LastError != "" {
		t.Errorf("the new server: %+v", made)
	}
	ts.stop(t)

	again := startWith(t, serverOptions{UDPPort: udp}, defaultPagePort)
	if st := again.status(t); st.DataDir != "" {
		t.Fatalf("the next start remembers the folder: %+v", st)
	}
	if c := again.check(t, dir); c.Verdict != "server" || c.Server == nil || c.Server.Name != made.Name || c.Server.Copy {
		t.Errorf("check of the server's folder: %+v", c)
	}
	if st := again.changeTo(t, dir, "open"); st.ServerID != made.ServerID {
		t.Errorf("opened %+v, want the server %s", st, made.ServerID)
	}
}

func TestStopWithoutAFolder(t *testing.T) {
	rec := recordExits(t, t.TempDir(), true)
	ts := startWithoutFolder(t, freeUDPPort(t))
	if code, body := ts.send(t, http.MethodPost, "/api/server/stop", ""); code != http.StatusAccepted {
		t.Fatalf("stop = %d %s", code, body)
	}
	if err := ts.exited(t); err != nil {
		t.Errorf("runServer = %v", err)
	}
	if got := rec.got(); len(got) != 0 {
		t.Errorf("stopping removed %v", got)
	}
}

// Without a folder and with the page's port taken there is nothing to show.
func TestWithoutAFolderThePagesPortIsNeeded(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	onDefaultPort(t, ln.Addr().(*net.TCPAddr).Port)
	if err := runServer(context.Background(), serverOptions{}, io.Discard); !errors.Is(err, errPageBusy) {
		t.Errorf("runServer = %v, want errPageBusy", err)
	}
}

// Opening another server leaves the former folder as it is, and returning
// finds it so. Each has its own port, and the page goes along.
func TestOpenAnotherServerAndReturn(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	udp, portA := freePorts(t)
	portB := freeTCPPort(t, udp, portA)
	putRunnable(t, a, "A", udp, portA)
	putRunnable(t, b, "B", udp, portB)
	ts := startWith(t, serverOptions{Dir: a}, portA)
	first := ts.status(t)

	onB := ts.changed(t, b, "open")
	if onB.Name != "B" || onB.HTTPPort != portB || ts.port != portB || onB.ServerID == first.ServerID || onB.LastError != "" {
		t.Errorf("on B: %+v", onB)
	}
	if body, _ := ts.document(t, "todo"); body != `{"of":"B"}` {
		t.Errorf("B's document: %s", body)
	}
	if !lockFree(wssDir(a)) {
		t.Error("A is still locked")
	}
	before := tree(t, a)
	if code, body := ts.send(t, http.MethodPut, "/api/config", `{"name":"B2"}`); code != http.StatusNoContent {
		t.Fatalf("rename B = %d %s", code, body)
	}
	ts.send(t, http.MethodPost, "/api/apps", `{"id":"notes"}`)
	if !sameTree(before, tree(t, a)) {
		t.Errorf("work in B changed A: %v", tree(t, a))
	}

	back := ts.changed(t, a, "open")
	if back.ServerID != first.ServerID || back.Name != "A" || back.HTTPPort != portA {
		t.Errorf("back on A: %+v, want %+v", back, first)
	}
	if readConfig(t, b).Name != "B2" || !lockFree(wssDir(b)) {
		t.Error("B was not left as it was")
	}
}

// -http-port keeps the page on its port, whatever the folder.
func TestAFixedPagePortStays(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	udp, port := freePorts(t)
	putRunnable(t, a, "A", udp, 2)
	putRunnable(t, b, "B", udp, 3)
	ts := startServer(t, a, 0, port)
	if st := ts.changeTo(t, b, "open"); st.HTTPPort != port || ts.port != port {
		t.Errorf("on B: port %d, want %d", st.HTTPPort, port)
	}
	if c := readConfig(t, b); c.HTTPPort != 3 {
		t.Errorf("B's config.json: port %d, want 3", c.HTTPPort)
	}
}

// A new server beside the open one takes its ports, and nothing else of it.
func TestANewServerBesideTheOpenOne(t *testing.T) {
	a := t.TempDir()
	udp, port := freePorts(t)
	putRunnable(t, a, "A", udp, port)
	ts := startWith(t, serverOptions{Dir: a}, port)
	first := ts.status(t)
	b := filepath.Join(t.TempDir(), "new")
	st := ts.changeTo(t, b, "new")
	if st.ServerID == first.ServerID || st.Name == "A" || st.HTTPPort != port || st.UDPPort != udp {
		t.Errorf("the new server: %+v", st)
	}
	if _, ok := ts.document(t, "todo"); ok {
		t.Error("the new server has A's document")
	}
	if missing(inSettings(a, "identity.json")) {
		t.Error("A is gone")
	}
}

// Data without settings, as from an older program, becomes a new server's.
func TestANewServerWithTheDataThatIsThere(t *testing.T) {
	asRelease(t)
	dir := t.TempDir()
	putData(t, dir, "notes", `{"n":1}`, 0)
	recordExits(t, dir, true)
	ts := startWithoutFolder(t, freeUDPPort(t))
	if c := ts.check(t, dir); c.Verdict != "data" || len(c.Target) != 1 || c.Target[0].ID != "notes" {
		t.Fatalf("check = %+v", c)
	}
	ts.changeTo(t, dir, "new")
	if body, ok := ts.document(t, "notes"); !ok || body != `{"n":1}` {
		t.Errorf("the document: %v %s", ok, body)
	}
	if _, list := ts.send(t, http.MethodGet, "/api/apps", ""); !strings.Contains(list, `"notes"`) {
		t.Errorf("the apps: %s, want notes among them", list)
	}
}

// A move takes the whole server along, updates the autostart entry, and only
// then deletes the old folder's server.
func TestMoveTheServer(t *testing.T) {
	from, to := t.TempDir(), filepath.Join(t.TempDir(), "disk")
	udp, port := freePorts(t)
	rec := recordExits(t, from, true)
	rec.entry = &autostart.Entry{Binary: "/opt/ws/workspace-server", Dir: wssDir(from)}
	putRunnable(t, from, "Desk", udp, port)
	writeFile(t, filepath.Join(from, "mine.txt"), "the user's")
	ts := startWith(t, serverOptions{Dir: from, Login: true}, port)
	first := ts.status(t)
	code := ts.pairingCode(t)

	st := ts.changed(t, to, "move")
	if st.ServerID != first.ServerID || st.Name != "Desk" || st.HTTPPort != port || st.LastError != "" {
		t.Errorf("after the move: %+v, want %+v", st, first)
	}
	if after := ts.pairingCode(t); after.P != code.P || after.F != code.F || after.ID != code.ID {
		t.Error("devices would not know the server after the move")
	}
	if body, _ := ts.document(t, "todo"); body != `{"of":"Desk"}` {
		t.Errorf("the document after the move: %s", body)
	}
	if left := tree(t, from); len(left) != 2 || left["mine.txt"] == "" {
		t.Errorf("the old folder holds %v, want the user's file alone", left)
	}
	if got, want := rec.got(), []string{"login " + wssDir(to), "server"}; !slices.Equal(got, want) {
		t.Errorf("calls %v, want %v", got, want)
	}
	if !lockHeldElsewhere(t, to) {
		t.Error("the new folder is not locked")
	}
	if log, _ := os.ReadFile(inSettings(to, "server.log")); !strings.Contains(string(log), "the server moved from") {
		t.Errorf("the log does not say it moved:\n%s", log)
	}
}

// Opening another server at login changes the entry too, and a server run
// with -dir never touches it.
func TestOnlyTheComputersOwnServerChangesTheEntry(t *testing.T) {
	for _, main := range []bool{true, false} {
		a, b := t.TempDir(), t.TempDir()
		udp, port := freePorts(t)
		putRunnable(t, a, "A", udp, port)
		putRunnable(t, b, "B", udp, port)
		rec := recordExits(t, a, true)
		rec.entry = &autostart.Entry{Dir: wssDir(a)}
		ts := startWith(t, serverOptions{Dir: a, Login: main}, port)
		ts.changed(t, b, "open")
		want := []string{"login " + wssDir(b)}
		if !main {
			want = nil
		}
		if got := rec.got(); !slices.Equal(got, want) {
			t.Errorf("main %v: calls %v, want %v", main, got, want)
		}
		ts.stop(t)
	}
}

// The steps after the start of the changed server only add to what the page
// shows when they fail: the server runs.
func TestAChangeWhoseLastStepsFail(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	udp, port := freePorts(t)
	rec := recordExits(t, from, true)
	rec.entry = &autostart.Entry{Dir: wssDir(from)}
	rec.fail["login "+wssDir(to)] = errors.New("schtasks: denied")
	rec.fail["server"] = errors.New("a file is busy")
	putRunnable(t, from, "Desk", udp, port)
	ts := startWith(t, serverOptions{Dir: from, Login: true}, port)
	ts.changeTo(t, to, "move")
	st := ts.waitStatus(t, func(st web.Status) bool { return strings.Contains(st.LastError, "a file is busy") })
	if !strings.Contains(st.LastError, "schtasks: denied") || !strings.Contains(st.LastError, wssDir(from)) {
		t.Errorf("lastError %q", st.LastError)
	}
}

// Wherever a move fails, one working server is left, in the old folder, and
// the new folder is as it was.
func TestAMoveThatFailsLeavesTheServer(t *testing.T) {
	quick(t)
	for name, sabotage := range map[string]func(t *testing.T, ts *testServer, to string){
		"the copy": func(t *testing.T, _ *testServer, _ string) {
			copyServerFn = func(string, string, string) (func(), error) { return nil, errors.New("sabotage: the disk is full") }
		},
		"the lock of the new folder": func(t *testing.T, _ *testServer, _ string) {
			copyServerFn = func(from, dir, to string) (func(), error) {
				undo, err := copyServer(from, dir, to)
				if err != nil {
					return nil, err
				}
				unlock, err := lockFolder(to) // another server was faster
				if err != nil {
					t.Error(err)
				}
				return func() { unlock(); undo() }, nil
			}
		},
		"the start": func(t *testing.T, ts *testServer, _ string) {
			held := false
			beforeRestart = func() {
				if held {
					return // the way back finds the port taken at first too
				}
				held = true
				ln, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(ts.port))
				if err != nil {
					t.Error(err)
					return
				}
				time.AfterFunc(400*time.Millisecond, func() { ln.Close() })
			}
		},
		"a copied file": func(t *testing.T, _ *testServer, _ string) {
			copyServerFn = func(from, dir, to string) (func(), error) {
				undo, err := copyServer(from, dir, to)
				if err == nil {
					writeFile(t, settingsPath(to, identityFile), "{")
				}
				return undo, err
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			savedCopy, savedBefore := copyServerFn, beforeRestart
			t.Cleanup(func() { copyServerFn, beforeRestart = savedCopy, savedBefore })
			from, to := t.TempDir(), t.TempDir()
			udp, port := freePorts(t)
			rec := recordExits(t, from, true)
			rec.entry = &autostart.Entry{Dir: wssDir(from)}
			putRunnable(t, from, "Desk", udp, port)
			writeFile(t, filepath.Join(to, "mine.txt"), "the user's")
			ts := startWith(t, serverOptions{Dir: from, Login: true}, port)
			first := ts.status(t)
			before := withoutLog(tree(t, from))
			sabotage(t, ts, to)
			ts.askChange(t, to, "move")
			st := ts.waitStatus(t, func(st web.Status) bool { return st.LastError != "" })
			if st.ServerID != first.ServerID || st.DataDir != wssDir(from) || !strings.Contains(st.LastError, to) {
				t.Errorf("after the failure: %+v, want the server on %s and why", st, from)
			}
			if after := withoutLog(tree(t, from)); !sameTree(before, after) {
				t.Errorf("the old folder changed:\n%v\nwas\n%v", after, before)
			}
			if left := tree(t, to); len(left) != 2 {
				t.Errorf("the new folder holds %v, want the user's file alone", left)
			}
			if got := rec.got(); len(got) != 0 {
				t.Errorf("calls %v, want none", got)
			}
			if !lockHeldElsewhere(t, from) {
				t.Error("the server's folder is not locked")
			}
		})
	}
}

// A signal in the middle of a move stops the program with the server where it
// was.
func TestASignalDuringAMove(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	udp, port := freePorts(t)
	recordExits(t, from, false)
	putRunnable(t, from, "Desk", udp, port)
	ts := startWith(t, serverOptions{Dir: from}, port)
	saved := copyServerFn
	copyServerFn = func(from, dir, to string) (func(), error) {
		defer ts.cancel()
		return copyServer(from, dir, to)
	}
	t.Cleanup(func() { copyServerFn = saved })
	ts.askChange(t, to, "move")
	if err := ts.exited(t); err != nil {
		t.Errorf("runServer = %v", err)
	}
	if !hasServer(wssDir(from)) || len(tree(t, to)) != 1 {
		t.Errorf("the server is not where it was: from %v, to %v", tree(t, from), tree(t, to))
	}
	if !lockFree(wssDir(from)) {
		t.Error("the folder stays locked")
	}
}

// A server that cannot start gives way to the former one. The page, which
// went to the new port, is sent back, and the port can be asked for again.
func TestAFailedOpenSendsThePageBack(t *testing.T) {
	quick(t)
	a, b := t.TempDir(), t.TempDir()
	udpA, portA := freePorts(t)
	portB := freeTCPPort(t, udpA, portA)
	busy, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	putRunnable(t, a, "A", udpA, portA)
	putRunnable(t, b, "B", busy.LocalAddr().(*net.UDPAddr).Port, portB)
	before := withoutLog(tree(t, b))
	ts := startWith(t, serverOptions{Dir: a}, portA)
	first := ts.status(t)
	ts.askChange(t, b, "open")
	if ts.port != portB {
		t.Fatalf("the page is sent to %d, want %d", ts.port, portB)
	}
	if err := sendsTo(portB, portA); err != nil {
		t.Errorf("the new port: %v\n%s", err, ts.logs)
	}
	ts.port = portA
	if st := ts.status(t); st.ServerID != first.ServerID || !strings.Contains(st.LastError, wssDir(b)) {
		t.Errorf("back on A: %+v, want why B did not start", st)
	}
	// A start adds the identity and brings the store's own index up to date;
	// nothing else of B changes.
	after := tree(t, b)
	for name, content := range before {
		if after[name] != content && !strings.Contains(name, "/.wss/") {
			t.Errorf("B's %s changed", name)
		}
	}

	ts.askChange(t, b, "open") // again in vain: the old reason is not shown for the new one
	ts.port = portA
	ts.waitStatus(t, func(st web.Status) bool { return st.LastError == "" || strings.Contains(st.LastError, wssDir(b)) })
	ts.waitStatus(t, func(st web.Status) bool { return st.LastError != "" })

	busy.Close()
	if st := ts.changeTo(t, b, "open"); st.Name != "B" || st.HTTPPort != portB || st.LastError != "" {
		t.Errorf("asked again: %+v", st)
	}
}

// What the page showed must still hold, and only one change goes at a time.
func TestAChangeIsRefusedWhenTheFolderChanged(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	udp, port := freePorts(t)
	putRunnable(t, a, "A", udp, port)
	ts := startWith(t, serverOptions{Dir: a}, port)
	first := ts.status(t)
	if code, body := ts.ask(t, a, "same", "open"); code != http.StatusOK || strings.Contains(body, "true") {
		t.Errorf("the open folder: %d %s, want nothing to do", code, body)
	}
	if v := ts.check(t, b).Verdict; v != "empty" {
		t.Fatalf("verdict %s", v)
	}
	putServer(t, b, "XyZw", "B")
	for _, action := range []string{"new", "move"} {
		if code, body := ts.ask(t, b, "empty", action); code != http.StatusConflict || !strings.Contains(body, "changed") {
			t.Errorf("%s in a folder that got a server: %d %s", action, code, body)
		}
	}
	for _, action := range []string{"new", "move", "wipe"} {
		if code, body := ts.ask(t, b, "server", action); code != http.StatusBadRequest {
			t.Errorf("%s in a server's folder: %d %s", action, code, body)
		}
	}
	if st := ts.status(t); st.ServerID != first.ServerID || st.LastError != "" {
		t.Errorf("after the refusals: %+v", st)
	}
}

// A server started at login whose folder is not there shows why, makes
// nothing in its place, and opens it once it is back.
func TestAtLoginAMissingFolderIsWaitedFor(t *testing.T) {
	quick(t)
	recordExits(t, t.TempDir(), true)
	root := t.TempDir()
	dir := filepath.Join(root, "disk", "ws")
	udp, port := freePorts(t)
	onDefaultPort(t, freeTCPPort(t, udp, port))
	ts := startWith(t, serverOptions{Dir: dir, Login: true}, defaultPagePort)
	waitsForItsFolder(t, ts, root, dir, udp, port)
}

// A program opened by hand while the server starts at login treats the
// entry's folder the same way.
func TestByHandTheEntrysMissingFolderIsWaitedFor(t *testing.T) {
	quick(t)
	recordExits(t, t.TempDir(), true)
	root := t.TempDir()
	dir := filepath.Join(root, "disk", "ws")
	udp, port := freePorts(t)
	onDefaultPort(t, freeTCPPort(t, udp, port))
	ts := startWith(t, serverOptions{Dir: dir, FromEntry: true}, defaultPagePort)
	waitsForItsFolder(t, ts, root, dir, udp, port)
}

// waitsForItsFolder checks that the program, whose folder dir under root is
// missing, says why, makes nothing in its place, and opens it once it is there.
func waitsForItsFolder(t *testing.T, ts *testServer, root, dir string, udp, port int) {
	t.Helper()
	st := ts.status(t)
	if st.DataDir != "" || st.Wanted == nil || st.Wanted.Path != wssDir(dir) || !strings.Contains(st.Wanted.Reason, "its disk may not be connected") {
		t.Fatalf("status %+v, want the folder waited for", st)
	}
	time.Sleep(3 * openRetryEvery)
	if left := tree(t, root); len(left) != 1 {
		t.Fatalf("something was made in its place: %v", left)
	}
	// An empty folder there is not the server either.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * openRetryEvery)
	if left := tree(t, dir); len(left) != 1 {
		t.Fatalf("something was made in the empty folder: %v", left)
	}
	putRunnable(t, dir, "Desk", udp, port)
	ts.port = port
	if st := ts.waitStatus(t, func(st web.Status) bool { return st.DataDir != "" }); st.Name != "Desk" || st.Wanted != nil || !st.MainServer {
		t.Errorf("once it is back: %+v", st)
	}
	// The page that waited is sent along.
	if err := sendsTo(defaultPagePort, port); err != nil {
		t.Error(err)
	}
	if body, _ := ts.document(t, "todo"); body != `{"of":"Desk"}` {
		t.Errorf("the document: %s", body)
	}
}

// The file opened right after a stop finds the folder still held by the server
// that is on its way out, and waits for it rather than for openRetryEvery.
func TestAFolderJustLetGoOfOpensSoon(t *testing.T) {
	recordExits(t, t.TempDir(), true)
	dir := t.TempDir()
	udp, port := freePorts(t)
	onDefaultPort(t, freeTCPPort(t, udp, port))
	putRunnable(t, dir, "Desk", udp, port)
	unlock, err := lockFolder(wssDir(dir))
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(500*time.Millisecond, unlock)
	ts := startWith(t, serverOptions{Dir: dir, FromEntry: true}, port)
	if st := ts.status(t); st.DataDir != wssDir(dir) {
		t.Errorf("opened %q (%+v), want %s", st.DataDir, st.Wanted, wssDir(dir))
	}
}

// A server whose files do not read, or whose port is taken, is waited for as
// one whose folder is missing.
func TestAtLoginAServerThatCannotStartIsWaitedFor(t *testing.T) {
	quick(t)
	recordExits(t, t.TempDir(), true)
	dir := t.TempDir()
	udp, port := freePorts(t)
	onDefaultPort(t, freeTCPPort(t, udp, port))
	putRunnable(t, dir, "Desk", udp, port)
	writeFile(t, inSettings(dir, "config.json"), "{")
	ts := startWith(t, serverOptions{Dir: dir, Login: true}, defaultPagePort)
	ts.waitStatus(t, func(st web.Status) bool { return st.Wanted != nil && strings.Contains(st.Wanted.Reason, "config.json") })
	busy, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	writeConfig(t, dir, config.Config{Name: "Desk", UDPPort: udp, HTTPPort: port})
	ts.waitStatus(t, func(st web.Status) bool { return st.Wanted != nil && strings.Contains(st.Wanted.Reason, "web page") })
	busy.Close()
	ts.port = port
	ts.waitStatus(t, func(st web.Status) bool { return st.DataDir == wssDir(dir) })
}

// While it waits, the page offers any other folder, and the entry follows.
func TestAtLoginAnotherFolderCanBeChosenInstead(t *testing.T) {
	rec := recordExits(t, t.TempDir(), true)
	gone, dir := filepath.Join(t.TempDir(), "gone", "ws"), t.TempDir()
	rec.entry = &autostart.Entry{Dir: wssDir(gone)}
	udp, port := freePorts(t)
	onDefaultPort(t, freeTCPPort(t, udp, port))
	putRunnable(t, dir, "Desk", udp, port)
	ts := startWith(t, serverOptions{Dir: gone, Login: true}, defaultPagePort)
	if st := ts.status(t); st.Suggested != wssDir(gone) {
		t.Errorf("suggested %q, want the entry's folder", st.Suggested)
	}
	if st := ts.changed(t, dir, "open"); st.Name != "Desk" || st.Wanted != nil {
		t.Errorf("opened %+v", st)
	}
	if e := rec.registered(); e.Dir != wssDir(dir) {
		t.Errorf("the entry names %s, want %s", e.Dir, wssDir(dir))
	}
}

// At login the page's port may be taken for a while: the program stays, and
// its page comes once the port is free.
func TestAtLoginThePagesPortIsWaitedFor(t *testing.T) {
	quick(t)
	recordExits(t, t.TempDir(), true)
	busy, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	onDefaultPort(t, busy.Addr().(*net.TCPAddr).Port)
	time.AfterFunc(200*time.Millisecond, func() { busy.Close() })
	ts := startWith(t, serverOptions{Login: true}, defaultPagePort)
	if st := ts.status(t); st.DataDir != "" || st.Wanted != nil {
		t.Errorf("status %+v", st)
	}
}
