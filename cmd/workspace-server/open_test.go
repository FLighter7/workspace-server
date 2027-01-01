package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/FLighter7/workspace-server/internal/autostart"
)

// openedEnv tells this test binary, started as launchOpened starts the program
// file, what to say on its standard output.
const openedEnv = "WS_TEST_OPENED"

// openedForTest plays the program file for TestLaunchOpened, when this test
// binary was started as one; TestMain asks it first.
func openedForTest() (yes bool) {
	if len(os.Args) != 3 || os.Args[1] != "start" || os.Args[2] != "-opened" {
		return false
	}
	if said := os.Getenv(openedEnv); said != "ready" {
		fmt.Println(said)
		os.Exit(1)
	}
	fmt.Printf("%s%d\n", readyWord, 5001)
	time.Sleep(2 * time.Second) // it runs on
	return true
}

// The program file started for real: what it reports comes back, and a server
// that runs on is not waited for.
func TestLaunchOpened(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(openedEnv, "ready")
	start := time.Now()
	if port, err := launchOpened(exe); err != nil || port != 5001 {
		t.Errorf("launchOpened = %d, %v; want 5001", port, err)
	}
	if d := time.Since(start); d > 1500*time.Millisecond {
		t.Logf("the report took %s", d)
	}
	t.Setenv(openedEnv, "the web page's port is taken")
	if _, err := launchOpened(exe); err == nil || err.Error() != "the web page's port is taken" {
		t.Errorf("launchOpened = %v, want the reason it ended", err)
	}
	if _, err := launchOpened(exe + "-missing"); err == nil {
		t.Error("launchOpened = nil for a program that does not exist")
	}
}

// realDepsHere are the commands' own ways to reach a server, without the
// computer's autostart entry, its windows and its browser.
func realDepsHere(out, errOut io.Writer) deps {
	d := realDeps()
	d.readEntry = func() (*autostart.Entry, error) { return nil, nil }
	d.hideConsole = func() func() { return nil }
	d.openPage = func(int, time.Duration) (bool, bool) { return true, false }
	d.stdout, d.stderr = out, errOut
	return d
}

// An opened file's server reports the port of its page, which asks for a
// folder; stop on that page ends it.
func TestServeOpenedForReal(t *testing.T) {
	onDefaultPort(t, freeTCPPort(t))
	r, w := io.Pipe()
	done := make(chan int, 1)
	go func() {
		done <- run(context.Background(), []string{"start", "-opened"}, realDepsHere(w, io.Discard))
		w.Close()
	}()
	port, err := readReport(r)
	if err != nil || port != defaultPagePort {
		t.Fatalf("the report: %d, %v; want %d", port, err, defaultPagePort)
	}
	if got, ok := askServer(port); !ok || got.folder != "" {
		t.Errorf("askServer = %+v %v, want a server without a folder", got, ok)
	}
	if err := requestStop(port); err != nil {
		t.Fatal(err)
	}
	if code := <-done; code != 0 {
		t.Errorf("exit code %d", code)
	}
	// One that cannot have the port says so.
	busy, err := listenHTTP(defaultPagePort)
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	var said bytes.Buffer
	if code := run(context.Background(), []string{"start", "-opened"}, realDepsHere(&said, io.Discard)); code != 1 {
		t.Errorf("the port is taken: exit code %d, want 1", code)
	}
	if _, err := readReport(&said); err == nil || !strings.Contains(err.Error(), errPageBusy.Error()) {
		t.Errorf("the port is taken: the report is %v", err)
	}
}

// start on a folder whose server runs, on ports that only flags name, takes
// its place, and stop -dir finds it there.
func TestStartTwiceAndStopForReal(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ws")
	udp, port := freePorts(t)
	onDefaultPort(t, freeTCPPort(t, udp, port))
	start := func() chan int {
		done := make(chan int, 1)
		args := []string{"start", "-dir", dir, "-http", strconv.Itoa(port), "-udp", strconv.Itoa(udp)}
		go func() { done <- run(context.Background(), args, realDepsHere(io.Discard, io.Discard)) }()
		return done
	}
	ends := func(what string, done chan int) {
		t.Helper()
		select {
		case code := <-done:
			if code != 0 {
				t.Errorf("%s: exit code %d", what, code)
			}
		case <-time.After(2 * stopWait):
			t.Fatalf("%s does not end", what)
		}
	}
	answers := func(what string) {
		t.Helper()
		for deadline := time.Now().Add(waitTime); ; time.Sleep(20 * time.Millisecond) {
			if r, ok := findServer(wssDir(dir)); ok && r.port == port {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s does not answer", what)
			}
		}
	}
	first := start()
	answers("the first server")
	second := start()
	ends("the first server", first)
	answers("the second server")
	select {
	case code := <-second:
		t.Fatalf("the second server ended with %d", code)
	default:
	}
	var out bytes.Buffer
	if code := run(context.Background(), []string{"stop", "-dir", dir}, realDepsHere(&out, &out)); code != 0 || out.String() != "Stopped the server.\n" {
		t.Errorf("stop -dir: exit code %d, %q", code, out.String())
	}
	ends("the second server", second)
}
