package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/FLighter7/workspace-server/internal/config"
)

// The commands' client of a running server: they find it through its web
// page and ask it to stop there, since a server in the background has no
// console to close.

const (
	probeTimeout = time.Second
	stopTimeout  = 5 * time.Second
)

// defaultPagePort is where the page of a program without an open folder is, and
// where the commands look for a server they know nothing else of; tests replace
// it.
var defaultPagePort = config.DefaultHTTPPort

var controlClient = &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}

// running is a server whose web page answers.
type running struct {
	port   int
	folder string // its WSSData folder; "" while none is open
	wanted string // the folder it waits for, while none is open
	main   bool   // the computer's own; see serverOptions.main
}

// askServer asks the page on port which server it is. ok is false when
// nothing, or something else, answers there.
func askServer(port int) (r running, ok bool) {
	req, err := http.NewRequest(http.MethodGet, pageBase(port)+"/api/status", nil)
	if err != nil {
		return running{}, false
	}
	client := *controlClient
	client.Timeout = probeTimeout
	resp, err := client.Do(req)
	if err != nil {
		return running{}, false
	}
	defer resp.Body.Close()
	var st struct {
		Program    string `json:"program"`
		DataDir    string `json:"dataDir"`
		MainServer bool   `json:"mainServer"`
		Wanted     *struct {
			Path string `json:"path"`
		} `json:"wanted"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&st) != nil || st.Program == "" {
		return running{}, false
	}
	r = running{port: port, folder: st.DataDir, main: st.MainServer}
	if st.Wanted != nil {
		r.wanted = st.Wanted.Path
	}
	return r, true
}

// findServer finds the running server of the WSSData folder wss: the one that
// has it open, on the port it noted there (see notePort) or the one
// config.json names, or the one that waits for it, on the default port.
// Another server there is not taken for it. For "" it is whichever server
// answers on the default port. It creates nothing.
func findServer(wss string) (running, bool) {
	if wss == "" {
		return askServer(defaultPagePort)
	}
	ports := []int{savedHTTPPort(wss, io.Discard), defaultPagePort}
	if noted := notedPort(wss); noted != 0 {
		ports = append([]int{noted}, ports...)
	}
	for i, port := range ports {
		if slices.Contains(ports[:i], port) {
			continue
		}
		if r, ok := askServer(port); ok && (sameFolder(r.folder, wss) || sameFolder(r.wanted, wss)) {
			return r, true
		}
	}
	return running{}, false
}

// sameFolder reports whether a and b, "" for none, are one folder.
func sameFolder(a, b string) bool {
	return a != "" && b != "" && (samePath(a, b) || os.SameFile(statOrNil(a), statOrNil(b)))
}

// requestStop asks the server on port to stop, without removing anything:
// the command that asks does its own removals once the server is gone, so
// that it never races the dying server's.
func requestStop(port int) error {
	req, err := http.NewRequest(http.MethodPost, pageBase(port)+"/api/server/stop", strings.NewReader("{}"))
	if err != nil {
		return err
	}
	req.Header.Set("X-Workspace-Server", "1")
	req.Header.Set("Content-Type", "application/json")
	client := *controlClient
	client.Timeout = stopTimeout
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("ask the server to stop: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<10))
		return fmt.Errorf("ask the server to stop: %s %s", resp.Status, strings.TrimSpace(string(body)))
	}
	return nil
}

// waitStopped waits up to timeout for a server to be gone: no server answers
// on port, 0 when none did, and the lock of its WSSData folder wss, "" when
// unknown, is free. A folder without a lock file has no server, and is not
// created.
func waitStopped(port int, wss string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		up := false
		if port != 0 {
			_, up = askServer(port)
		}
		if !up && (wss == "" || lockFree(wss)) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// notedPort reads the port that the server running on the WSSData folder wss
// noted there, 0 for none.
func notedPort(wss string) int {
	data, err := os.ReadFile(settingsPath(wss, portFile))
	if err != nil {
		return 0
	}
	port, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || port < 1 || port > 65535 {
		return 0
	}
	return port
}

// savedHTTPPort reads the page's port from the config.json of the server in
// wss, without creating it. No folder or a missing file means the default port; an
// unreadable or invalid one means the default port and a warning.
func savedHTTPPort(wss string, stderr io.Writer) int {
	if wss == "" {
		return defaultPagePort
	}
	c, err := config.Read(settingsPath(wss, configFile))
	if errors.Is(err, os.ErrNotExist) {
		return config.DefaultHTTPPort
	}
	if err != nil {
		fmt.Fprintf(stderr, "workspace-server: warning: %v; opening the page on the default port %d\n", err, config.DefaultHTTPPort)
		return config.DefaultHTTPPort
	}
	return c.HTTPPort
}

// pageBase is the web page's origin on port.
func pageBase(port int) string { return "http://127.0.0.1:" + strconv.Itoa(port) }
