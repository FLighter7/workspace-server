package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FLighter7/workspace-server/internal/autostart"
	"github.com/FLighter7/workspace-server/internal/config"
	"github.com/FLighter7/workspace-server/internal/web"
)

// exitRecorder replaces the removals a stopping server makes and the login
// entry, records their order, and passes the folder's removal on to the real
// function.
type exitRecorder struct {
	mu    sync.Mutex
	calls []string
	fail  map[string]error
	entry *autostart.Entry // the login entry; nil for none
	// at each call, whether the server still existed in dir
	existed map[string]bool
	dir     string
}

func (r *exitRecorder) note(name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, name)
	r.existed[name] = hasServer(wssDir(r.dir))
	return r.fail[name]
}

// registered returns the login entry, register replaces it.
func (r *exitRecorder) registered() *autostart.Entry {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.entry
}

func (r *exitRecorder) register(e *autostart.Entry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entry = e
}

// failed returns the error name is to fail with, and setFail sets it.
func (r *exitRecorder) failed(name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fail[name]
}

func (r *exitRecorder) setFail(name string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fail[name] = err
}

func (r *exitRecorder) got() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.calls)
}

// TestMain keeps every test off this computer's own server: its login entry,
// its program file and its place in the list of installed programs. A test
// that reaches for them without recordExits fails.
func TestMain(m *testing.M) {
	if openedForTest() {
		return
	}
	refuse := func(what string) error { panic("a test reached for the computer's own server: " + what) }
	unregisterEntry = func() error { return refuse("unregisterEntry") }
	removeProgram = func(string) error { return refuse("removeProgram") }
	unregisterAutostart = func() error { return refuse("unregisterAutostart") }
	setAutostartDir = func(string) error { return refuse("setAutostartDir") }
	enableAutostart = func(string, string) error { return refuse("enableAutostart") }
	disableAutostart = func() error { return refuse("disableAutostart") }
	readAutostart = func() (*autostart.Entry, error) { return nil, nil }
	autostartSupported = true // on every system the tests run on
	resetSignals = func() {}
	os.Exit(m.Run())
}

// recordExits installs an exitRecorder for the server in the folder dir. main
// makes this a release build, as the computer's own server is; whether a run
// is that server is up to its options.
func recordExits(t *testing.T, dir string, main bool) *exitRecorder {
	t.Helper()
	r := &exitRecorder{dir: dir, fail: map[string]error{}, existed: map[string]bool{}}
	saved := []any{removeServerFn, unregisterEntry, removeProgram, unregisterAutostart, setAutostartDir, readAutostart, binaryPath, resetSignals, enableAutostart, disableAutostart}
	savedVersion := version
	if main {
		version = "1.0.0-test"
	}
	resetSignals = func() { r.note("signals") }
	removeServerFn = func(wss string) error {
		if err := r.note("server"); err != nil {
			return err
		}
		return removeServer(wss)
	}
	unregisterEntry = func() error { return r.note("entry") }
	removeProgram = func(path string) error {
		if path != "/opt/ws/workspace-server" {
			t.Errorf("removeProgram(%q), want the program file", path)
		}
		return r.note("program")
	}
	unregisterAutostart = func() error { return r.note("autostart") }
	setAutostartDir = func(dir string) error {
		if err := r.note("login " + dir); err != nil {
			return err
		}
		if e := r.registered(); e != nil {
			r.register(&autostart.Entry{Binary: e.Binary, Dir: dir})
		}
		return nil
	}
	enableAutostart = func(binary, dir string) error {
		if err := r.note("enable " + dir); err != nil {
			return err
		}
		r.register(&autostart.Entry{Binary: binary, Dir: dir})
		return nil
	}
	disableAutostart = func() error {
		if err := r.note("disable"); err != nil {
			return err
		}
		r.register(nil)
		return nil
	}
	readAutostart = func() (*autostart.Entry, error) { return r.registered(), r.failed("read") }
	binaryPath = func() (string, error) { return "/opt/ws/workspace-server", nil }
	t.Cleanup(func() {
		removeServerFn = saved[0].(func(string) error)
		unregisterEntry = saved[1].(func() error)
		removeProgram = saved[2].(func(string) error)
		unregisterAutostart = saved[3].(func() error)
		setAutostartDir = saved[4].(func(string) error)
		readAutostart = saved[5].(func() (*autostart.Entry, error))
		binaryPath = saved[6].(func() (string, error))
		resetSignals = saved[7].(func())
		enableAutostart = saved[8].(func(string, string) error)
		disableAutostart = saved[9].(func() error)
		version = savedVersion
	})
	return r
}

// startMain runs the computer's own server on dir, as autostart does: a
// release build with -login. The folder gets a server first, since -login
// makes none.
func startMain(t *testing.T, dir string, udp, port int) *testServer {
	t.Helper()
	if !hasServer(wssDir(dir)) {
		writeConfig(t, dir, config.Config{Name: "Desk", UDPPort: config.DefaultUDPPort, HTTPPort: config.DefaultHTTPPort})
	}
	return startWith(t, serverOptions{Dir: dir, UDPPort: udp, HTTPPort: port, Login: true}, port)
}

// exited waits for runServer to return by itself and returns its error.
func (ts *testServer) exited(t *testing.T) error {
	t.Helper()
	var err error
	ts.stopOnce.Do(func() {
		select {
		case err = <-ts.done:
		case <-time.After(2 * waitTime):
			t.Fatalf("runServer did not return\n%s", ts.logs)
		}
	})
	return err
}

// waitStatus polls the status until ok accepts it, across a restart.
func (ts *testServer) waitStatus(t *testing.T, ok func(web.Status) bool) web.Status {
	t.Helper()
	deadline := time.Now().Add(2 * waitTime)
	for time.Now().Before(deadline) {
		if code, data, err := ts.request(http.MethodGet, "/api/status", ""); err == nil && code == http.StatusOK {
			var st web.Status
			if json.Unmarshal(data, &st) == nil && ok(st) {
				return st
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("the status never matched\n%s", ts.logs)
	return web.Status{}
}

func TestStopRequestStopsTheServer(t *testing.T) {
	dir := t.TempDir()
	rec := recordExits(t, dir, true)
	udp, port := freePorts(t)
	ts := startMain(t, dir, udp, port)
	if code, body := ts.send(t, http.MethodPost, "/api/server/stop", `{}`); code != http.StatusAccepted {
		t.Fatalf("stop = %d %s", code, body)
	}
	if err := ts.exited(t); err != nil {
		t.Fatalf("runServer = %v", err)
	}
	if got := rec.got(); len(got) != 0 {
		t.Errorf("a plain stop removed %v", got)
	}
	if _, err := os.Stat(inSettings(dir, "identity.json")); err != nil {
		t.Errorf("the server folder changed: %v", err)
	}
	if log, _ := os.ReadFile(inSettings(dir, "server.log")); !strings.Contains(string(log), "stopped") {
		t.Errorf("the log does not say stopped:\n%s", log)
	}
}

// setAutostart asks what the page's switch does, and returns the answer.
func (ts *testServer) setAutostart(t *testing.T, on bool) (int, web.Autostart, string) {
	t.Helper()
	code, body := ts.send(t, http.MethodPut, "/api/autostart", fmt.Sprintf(`{"on":%v}`, on))
	var st web.Autostart
	if code == http.StatusOK {
		if err := json.Unmarshal([]byte(body), &st); err != nil {
			t.Fatalf("PUT /api/autostart: %v: %s", err, body)
		}
	}
	return code, st, body
}

// The page turns autostart on and off while the server runs on, and stopping
// the server leaves it as it is.
func TestAutostartOnThePage(t *testing.T) {
	dir := t.TempDir()
	rec := recordExits(t, dir, true)
	udp, port := freePorts(t)
	ts := startMain(t, dir, udp, port)
	if st := ts.status(t).Autostart; st != (web.Autostart{}) {
		t.Errorf("at first %+v, want it off and available", st)
	}
	on := web.Autostart{On: true}
	if code, st, body := ts.setAutostart(t, true); code != http.StatusOK || st != on {
		t.Fatalf("on = %d %s", code, body)
	}
	if st := ts.status(t).Autostart; st != on {
		t.Errorf("the status says %+v, want %+v", st, on)
	}
	if code, st, body := ts.setAutostart(t, false); code != http.StatusOK || st != (web.Autostart{}) {
		t.Fatalf("off = %d %s", code, body)
	}
	ts.setAutostart(t, true)
	ts.send(t, http.MethodPost, "/api/server/stop", "")
	if err := ts.exited(t); err != nil {
		t.Fatal(err)
	}
	if got, want := rec.got(), []string{"enable " + wssDir(dir), "disable", "enable " + wssDir(dir)}; !slices.Equal(got, want) {
		t.Errorf("calls %v, want %v", got, want)
	}
}

// What starts at login may be another file, after this one was moved, or
// another folder: the switch is off, and turning it on puts this server there.
// The entry may also be unreadable, or not writable.
func TestAutostartOfSomethingElse(t *testing.T) {
	dir := t.TempDir()
	rec := recordExits(t, dir, true)
	udp, port := freePorts(t)
	ts := startMain(t, dir, udp, port)
	for name, e := range map[string]autostart.Entry{
		"another file":   {Binary: "/downloads/workspace-server", Dir: wssDir(dir)},
		"another folder": {Binary: "/opt/ws/workspace-server", Dir: filepath.Join(t.TempDir(), "WSSData")},
		"no folder":      {Binary: "/opt/ws/workspace-server"},
	} {
		rec.register(&e)
		if st := ts.status(t).Autostart; st != (web.Autostart{}) {
			t.Errorf("%s: %+v, want it off", name, st)
		}
		if code, st, body := ts.setAutostart(t, true); code != http.StatusOK || !st.On {
			t.Errorf("%s: on = %d %s", name, code, body)
		}
		if got, want := *rec.registered(), (autostart.Entry{Binary: "/opt/ws/workspace-server", Dir: wssDir(dir)}); got != want {
			t.Errorf("%s: the entry is %+v, want %+v", name, got, want)
		}
	}
	rec.setFail("read", errors.New("the task file: access denied"))
	if st := ts.status(t).Autostart; st != (web.Autostart{}) {
		t.Errorf("an entry that cannot be read: %+v", st)
	}
	if code, _, body := ts.setAutostart(t, true); code != http.StatusInternalServerError || !strings.Contains(body, "access denied") {
		t.Errorf("a change that cannot be read back = %d %s", code, body)
	}
	rec.setFail("read", nil)
	rec.setFail("disable", errors.New("schtasks: boom"))
	if code, _, body := ts.setAutostart(t, false); code != http.StatusInternalServerError || !strings.Contains(body, "boom") {
		t.Errorf("a refused change = %d %s", code, body)
	}
}

// A server that never starts at login says why, and refuses the switch.
func TestAutostartIsTheMainServersOnly(t *testing.T) {
	for want, start := range map[string]func(t *testing.T, dir string, udp, port int) (*exitRecorder, *testServer){
		web.AutostartNamed: func(t *testing.T, dir string, udp, port int) (*exitRecorder, *testServer) {
			return recordExits(t, dir, true), startServer(t, dir, udp, port) // start -dir
		},
		web.AutostartDevelopment: func(t *testing.T, dir string, udp, port int) (*exitRecorder, *testServer) {
			return recordExits(t, dir, false), startServer(t, dir, udp, port)
		},
		web.AutostartSystem: func(t *testing.T, dir string, udp, port int) (*exitRecorder, *testServer) {
			autostartSupported = false
			t.Cleanup(func() { autostartSupported = true })
			return recordExits(t, dir, true), startMain(t, dir, udp, port)
		},
	} {
		t.Run(want, func(t *testing.T) {
			udp, port := freePorts(t)
			rec, ts := start(t, t.TempDir(), udp, port)
			if st := ts.status(t).Autostart; st != (web.Autostart{Unavailable: want}) {
				t.Errorf("status %+v, want unavailable: %s", st, want)
			}
			if code, _, body := ts.setAutostart(t, true); code != http.StatusConflict || !strings.Contains(body, "unsupported") {
				t.Errorf("on = %d %s", code, body)
			}
			ts.stop(t)
			if got := rec.got(); len(got) != 0 {
				t.Errorf("calls %v, want none", got)
			}
		})
	}
}

func TestDeleteServerRemovesEverythingInOrder(t *testing.T) {
	dir := t.TempDir()
	rec := recordExits(t, dir, true)
	rec.fail["program"] = errors.New("program file busy")
	udp, port := freePorts(t)
	putData(t, dir, "todo", `{"a":1}`, 1)
	writeFile(t, filepath.Join(dir, "mine.txt"), "the user's")
	ts := startMain(t, dir, udp, port)
	if code, body := ts.send(t, http.MethodDelete, "/api/server", ""); code != http.StatusAccepted {
		t.Fatalf("DELETE /api/server = %d %s", code, body)
	}
	if err := ts.exited(t); err != nil {
		t.Fatalf("runServer = %v", err)
	}
	// The signal handlers go before Unregister: launchctl bootout sends
	// this very process SIGTERM, which must end it rather than be ignored.
	if got, want := rec.got(), []string{"server", "entry", "program", "signals", "autostart"}; !slices.Equal(got, want) {
		t.Errorf("calls %v, want %v", got, want)
	}
	if rec.existed["entry"] {
		t.Error("the server still existed when the program entry was removed")
	}
	if !missing(filepath.Join(dir, "WSSData")) || missing(filepath.Join(dir, "mine.txt")) {
		t.Errorf("left: %v; want the user's file alone", tree(t, dir))
	}
	if !strings.Contains(ts.logs.String(), "program file busy") {
		t.Errorf("the failed step is not reported:\n%s", ts.logs)
	}
}

func TestDeleteSideServerKeepsTheMainServersThings(t *testing.T) {
	dir := t.TempDir()
	rec := recordExits(t, dir, true)
	udp, port := freePorts(t)
	ts := startServer(t, dir, udp, port)
	ts.send(t, http.MethodDelete, "/api/server", "")
	if err := ts.exited(t); err != nil {
		t.Fatal(err)
	}
	if got, want := rec.got(), []string{"server"}; !slices.Equal(got, want) {
		t.Errorf("calls %v, want %v", got, want)
	}
}

func TestResetStartsOverWithTheSameSettings(t *testing.T) {
	dir := t.TempDir()
	recordExits(t, dir, false)
	udp, port := freePorts(t)
	writeConfig(t, dir, config.Config{Name: "Attic", UDPPort: udp, HTTPPort: port})
	writeFile(t, inSettings(dir, "devices.json"), `{"devices":[{"id":"Q2xhdWRlUm9ja3Mx","app":"todo","name":"iPhone","tokenHash":"`+strings.Repeat("ab", 32)+`","pairedAt":"2026-11-08T10:00:00Z","lastSeen":"2026-11-08T10:00:00Z"}]}`)
	putData(t, dir, "todo", `{"a":1}`, 2)
	ts := startServer(t, dir, 0, port)
	before := ts.status(t)
	if code, _ := ts.send(t, http.MethodGet, "/api/devices", ""); code != http.StatusOK {
		t.Fatal("devices")
	}
	if code, body := ts.send(t, http.MethodDelete, "/api/data", ""); code != http.StatusAccepted || !strings.Contains(body, "restarting") {
		t.Fatalf("DELETE /api/data = %d %s", code, body)
	}
	after := ts.waitStatus(t, func(st web.Status) bool { return st.ServerID != before.ServerID })
	if after.Name != "Attic" || after.HTTPPort != port || after.UDPPort != udp {
		t.Errorf("after the reset: %+v, want the same name and ports", after)
	}
	if _, body := ts.send(t, http.MethodGet, "/api/devices", ""); strings.TrimSpace(body) != "[]" {
		t.Errorf("devices after the reset: %s", body)
	}
	var list []web.AppInfo
	_, body := ts.send(t, http.MethodGet, "/api/apps", "")
	if err := json.Unmarshal([]byte(body), &list); err != nil || len(list) != 1 || list[0].ID != "todo" || list[0].Size != 0 || list[0].Files != 0 {
		t.Errorf("apps after the reset: %s, want the default todo without data", body)
	}
	// The lock stayed taken across the restart.
	if !lockHeldElsewhere(t, dir) {
		t.Error("the server folder is not locked after the reset")
	}
	log, _ := os.ReadFile(inSettings(dir, "server.log"))
	if !strings.Contains(string(log), "resetting") || strings.Count(string(log), "the server folder is") != 1 {
		t.Errorf("the log after the reset:\n%s", log)
	}
	if readConfig(t, dir).Name != "Attic" {
		t.Error("config.json changed")
	}
}

func TestSecondRequestWhileStoppingIsHarmless(t *testing.T) {
	dir := t.TempDir()
	rec := recordExits(t, dir, false)
	udp, port := freePorts(t)
	ts := startServer(t, dir, udp, port)
	ts.send(t, http.MethodPost, "/api/server/stop", `{}`)
	// The page may already be gone; either answer is fine.
	_, _, _ = ts.request(http.MethodDelete, "/api/server", "")
	if err := ts.exited(t); err != nil {
		t.Fatal(err)
	}
	if got := rec.got(); len(got) != 0 {
		t.Errorf("the second request ran %v; the first one wins", got)
	}
}

func TestStatusNamesTheFolder(t *testing.T) {
	dir := t.TempDir()
	recordExits(t, dir, true)
	udp, port := freePorts(t)
	for _, main := range []bool{true, false} {
		start := startMain
		if !main {
			start = startServer
		}
		ts := start(t, dir, udp, port)
		st := ts.status(t)
		if st.DataDir != filepath.Join(dir, "WSSData") || st.Program != "/opt/ws/workspace-server" || st.MainServer != main || st.LastError != "" || st.Wanted != nil {
			t.Errorf("main %v: status %+v", main, st)
		}
		ts.stop(t)
	}
}

// A port changed on the page outlives a reset even where a flag set it.
func TestRestartKeepsThePortsChangedOnThePage(t *testing.T) {
	dir := t.TempDir()
	recordExits(t, dir, false)
	udp, port := freePorts(t)
	ts := startServer(t, dir, udp, port) // both ports given as flags
	nextUDP := freeUDPPort(t, udp, port)
	nextHTTP := freeTCPPort(t, udp, port, nextUDP)
	if code, body := ts.send(t, http.MethodPut, "/api/config", fmt.Sprintf(`{"udpPort":%d}`, nextUDP)); code != http.StatusNoContent {
		t.Fatalf("PUT udpPort = %d %s", code, body)
	}
	if code, body := ts.send(t, http.MethodPut, "/api/config", fmt.Sprintf(`{"httpPort":%d}`, nextHTTP)); code != http.StatusNoContent {
		t.Fatalf("PUT httpPort = %d %s", code, body)
	}
	ts.port = nextHTTP
	before := ts.status(t)
	if code, body := ts.send(t, http.MethodDelete, "/api/data", ""); code != http.StatusAccepted {
		t.Fatalf("DELETE /api/data = %d %s", code, body)
	}
	after := ts.waitStatus(t, func(st web.Status) bool { return st.ServerID != before.ServerID })
	if after.HTTPPort != nextHTTP || after.UDPPort != nextUDP {
		t.Errorf("after the reset: ports UDP %d, HTTP %d; want %d, %d", after.UDPPort, after.HTTPPort, nextUDP, nextHTTP)
	}
}

// holdPortOnRestart takes the web page's port in the gap of the next
// in-process restart, for d.
func holdPortOnRestart(t *testing.T, port int, d time.Duration) {
	t.Helper()
	saved := beforeRestart
	beforeRestart = func() {
		ln, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port))
		if err != nil {
			t.Errorf("hold port %d: %v", port, err)
			return
		}
		go func() { time.Sleep(d); ln.Close() }()
	}
	t.Cleanup(func() { beforeRestart = saved })
}

// A restart whose port is taken in the gap is retried, and comes back.
func TestRestartRetriesWhenItCannotStart(t *testing.T) {
	dir := t.TempDir()
	recordExits(t, dir, false)
	savedEvery := restartRetryEvery
	restartRetryEvery = 50 * time.Millisecond
	t.Cleanup(func() { restartRetryEvery = savedEvery })
	udp, port := freePorts(t)
	ts := startServer(t, dir, udp, port)
	holdPortOnRestart(t, port, 300*time.Millisecond)
	before := ts.status(t)
	if code, body := ts.send(t, http.MethodDelete, "/api/data", ""); code != http.StatusAccepted {
		t.Fatalf("DELETE /api/data = %d %s", code, body)
	}
	after := ts.waitStatus(t, func(st web.Status) bool { return st.ServerID != before.ServerID })
	if !strings.Contains(after.LastError, "could not start again") {
		t.Errorf("lastError %q, want why the first attempt failed", after.LastError)
	}
	if !strings.Contains(ts.logs.String(), "retrying every") {
		t.Errorf("the log does not say it retries\n%s", ts.logs)
	}
}

// A restart that never starts ends the run with the error.
func TestRestartGivesUp(t *testing.T) {
	dir := t.TempDir()
	recordExits(t, dir, false)
	savedEvery, savedFor := restartRetryEvery, restartRetryFor
	restartRetryEvery, restartRetryFor = 20*time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { restartRetryEvery, restartRetryFor = savedEvery, savedFor })
	udp, port := freePorts(t)
	ts := startServer(t, dir, udp, port)
	holdPortOnRestart(t, port, 2*time.Second)
	if code, body := ts.send(t, http.MethodDelete, "/api/data", ""); code != http.StatusAccepted {
		t.Fatalf("DELETE /api/data = %d %s", code, body)
	}
	if err := ts.exited(t); err == nil {
		t.Error("runServer returned no error for a restart that never started")
	}
}
