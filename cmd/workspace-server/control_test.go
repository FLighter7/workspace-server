package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/FLighter7/workspace-server/internal/config"
	"github.com/FLighter7/workspace-server/internal/web"
)

// fakeServer serves the status st on 127.0.0.1 and records the stop
// requests.
type fakeServer struct {
	*httptest.Server
	st    web.Status
	port  int
	stops chan *http.Request
	code  int // the stop answer
}

func newFakeServer(t *testing.T, st web.Status) *fakeServer {
	t.Helper()
	f := &fakeServer{st: st, stops: make(chan *http.Request, 4), code: http.StatusAccepted}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(f.st)
	})
	mux.HandleFunc("POST /api/server/stop", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Header.Set("X-Test-Body", string(body))
		f.stops <- r
		w.WriteHeader(f.code)
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	f.port = f.Listener.Addr().(*net.TCPAddr).Port
	return f
}

// onDefaultPort makes port the one a program without a folder has its page
// on, for the test.
func onDefaultPort(t *testing.T, port int) {
	t.Helper()
	saved := defaultPagePort
	defaultPagePort = port
	t.Cleanup(func() { defaultPagePort = saved })
}

func TestFindServer(t *testing.T) {
	onDefaultPort(t, freeTCPPort(t))
	dir := t.TempDir()
	wss := wssDir(dir)
	f := newFakeServer(t, web.Status{Program: "/opt/ws", DataDir: wss, MainServer: true})
	if r, ok := findServer(wss); ok {
		t.Errorf("a folder without config.json: found %+v", r)
	}
	writeConfig(t, dir, config.Config{Name: "x", UDPPort: freeUDPPort(t, f.port), HTTPPort: f.port})
	want := running{port: f.port, folder: wss, main: true}
	if r, ok := findServer(wss); !ok || r != want {
		t.Errorf("on the port of its settings: %+v %v, want %+v", r, ok, want)
	}

	// -http puts the page on a port that only the server knows, and notes.
	noted := newFakeServer(t, web.Status{Program: "/opt/ws", DataDir: wss})
	writeFileAll(t, inSettings(dir, "server.port"), strconv.Itoa(noted.port)+"\n")
	if r, ok := findServer(wss); !ok || r.port != noted.port {
		t.Errorf("on the noted port: %+v %v, want port %d", r, ok, noted.port)
	}
	for _, left := range []string{strconv.Itoa(freeTCPPort(t, f.port, noted.port)), "x", "", "70000"} {
		writeFileAll(t, inSettings(dir, "server.port"), left)
		if r, ok := findServer(wss); !ok || r != want {
			t.Errorf("a note %q left by a crash: %+v %v, want %+v", left, r, ok, want)
		}
	}

	// Another server on that port is not this folder's.
	other := wssDir(t.TempDir())
	f.st.DataDir = other
	if r, ok := findServer(wss); ok {
		t.Errorf("another server was taken for the folder's: %+v", r)
	}

	// A program that waits for the folder is on the default port.
	f.st = web.Status{Program: "/opt/ws", MainServer: true, Wanted: &web.WantedFolder{Path: other, Reason: "not there"}}
	onDefaultPort(t, f.port)
	want = running{port: f.port, wanted: other, main: true}
	if r, ok := findServer(other); !ok || r != want {
		t.Errorf("waiting for the folder: %+v %v, want %+v", r, ok, want)
	}
	if r, ok := findServer(""); !ok || r != want {
		t.Errorf("any server: %+v %v, want %+v", r, ok, want)
	}
}

func TestFindServerCreatesNothing(t *testing.T) {
	onDefaultPort(t, freeTCPPort(t))
	dir := t.TempDir()
	if _, ok := findServer(wssDir(filepath.Join(dir, "missing"))); ok {
		t.Error("found a server for a missing folder")
	}
	if left := tree(t, dir); len(left) != 1 {
		t.Errorf("findServer created %v", left)
	}
}

func TestFindServerNothingListening(t *testing.T) {
	onDefaultPort(t, freeTCPPort(t))
	dir := t.TempDir()
	writeConfig(t, dir, config.Config{Name: "x", UDPPort: 1, HTTPPort: freeTCPPort(t, 1)})
	start := time.Now()
	if _, ok := findServer(wssDir(dir)); ok {
		t.Error("found a server where nothing listens")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("findServer took %s", d)
	}
}

// Something else on the port is no server of ours.
func TestAskServerIgnoresOtherPages(t *testing.T) {
	for _, body := range []string{"<!doctype html>", `{"status":"ok"}`, "[]", ""} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, body) }))
		if r, ok := askServer(srv.Listener.Addr().(*net.TCPAddr).Port); ok {
			t.Errorf("%q was taken for a server: %+v", body, r)
		}
		srv.Close()
	}
}

func TestRequestStop(t *testing.T) {
	f := newFakeServer(t, web.Status{Program: "/opt/ws"})
	if err := requestStop(f.port); err != nil {
		t.Fatalf("requestStop = %v", err)
	}
	r := <-f.stops
	if r.Header.Get("X-Workspace-Server") != "1" || r.Header.Get("X-Test-Body") != "{}" {
		t.Errorf("request header %q, body %q", r.Header.Get("X-Workspace-Server"), r.Header.Get("X-Test-Body"))
	}
	f.code = http.StatusForbidden
	if err := requestStop(f.port); err == nil {
		t.Error("requestStop accepted a 403")
	}
}

func TestWaitStoppedSeesTheServerGo(t *testing.T) {
	f := newFakeServer(t, web.Status{Program: "/opt/ws"})
	if waitStopped(f.port, "", 200*time.Millisecond) {
		t.Error("waitStopped = true while the server answers")
	}
	go func() {
		time.Sleep(200 * time.Millisecond)
		f.Close()
	}()
	if !waitStopped(f.port, "", 5*time.Second) {
		t.Error("waitStopped = false after the server closed")
	}
}

func TestWaitStoppedWaitsForTheLock(t *testing.T) {
	dir := t.TempDir()
	putServer(t, dir, "AbCd", "Desk")
	unlock, err := lockFolder(wssDir(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if !lockHeldElsewhere(t, dir) {
		t.Skip("this system's locks do not exclude the same process")
	}
	if waitStopped(0, wssDir(dir), 300*time.Millisecond) {
		t.Error("waitStopped = true while the folder is locked")
	}
}

func TestWaitStoppedMissingFolderCreatesNothing(t *testing.T) {
	dir := t.TempDir()
	if !waitStopped(0, wssDir(filepath.Join(dir, "missing")), time.Second) {
		t.Error("waitStopped = false for a folder without a server")
	}
	if left := tree(t, dir); len(left) != 1 {
		t.Errorf("waitStopped created %v", left)
	}
}

// A server on a port that a flag gave it is found by its folder, also once the
// page has moved it, and leaves no note behind.
func TestCommandsFindAServerOnAFlagsPort(t *testing.T) {
	dir := t.TempDir()
	udp, port := freePorts(t)
	onDefaultPort(t, freeTCPPort(t, udp, port))
	writeConfig(t, dir, config.Config{Name: "Desk", UDPPort: udp, HTTPPort: freeTCPPort(t, udp, port, defaultPagePort)})
	ts := startServer(t, dir, udp, port)
	if r, ok := findServer(wssDir(dir)); !ok || r.port != port {
		t.Fatalf("findServer = %+v %v, want port %d", r, ok, port)
	}
	moved := freeTCPPort(t, udp, port, defaultPagePort)
	if code, body := ts.send(t, http.MethodPut, "/api/config", fmt.Sprintf(`{"httpPort":%d}`, moved)); code != http.StatusNoContent {
		t.Fatalf("PUT /api/config = %d %s", code, body)
	}
	if got := notedPort(wssDir(dir)); got != moved {
		t.Errorf("the note names port %d, want %d", got, moved)
	}
	ts.stop(t)
	if exists(settingsPath(wssDir(dir), portFile)) {
		t.Error("the note stays after the server has stopped")
	}
}

// The commands and a real server understand each other.
func TestCommandsFindARealServer(t *testing.T) {
	dir := t.TempDir()
	recordExits(t, dir, true)
	udp, port := freePorts(t)
	onDefaultPort(t, freeTCPPort(t, udp, port))
	writeConfig(t, dir, config.Config{Name: "Desk", UDPPort: udp, HTTPPort: port})
	ts := startWith(t, serverOptions{Dir: dir, Login: true}, port)
	r, ok := findServer(wssDir(dir))
	if want := (running{port: port, folder: wssDir(dir), main: true}); !ok || r != want {
		t.Fatalf("findServer = %+v %v, want %+v", r, ok, want)
	}
	if err := requestStop(r.port); err != nil {
		t.Fatal(err)
	}
	if !waitStopped(r.port, r.folder, 2*waitTime) {
		t.Error("waitStopped = false after a stop")
	}
	if err := ts.exited(t); err != nil {
		t.Errorf("runServer = %v", err)
	}
	if strings.Contains(ts.logs.String(), "panic") {
		t.Error(ts.logs)
	}
}
