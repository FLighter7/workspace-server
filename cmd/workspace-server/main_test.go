package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FLighter7/workspace-server/internal/autostart"
)

// fakeDeps stands in for everything the commands touch: the running servers
// and their pages, autostart, the program file, the terminal. It records the
// calls that change something, in order.
type fakeDeps struct {
	mu    sync.Mutex
	calls []string

	out, errOut bytes.Buffer
	stdin       string
	stdinR      io.Reader // replaces stdin when set
	terminal    bool

	version string
	exe     string
	// wss is the WSSData folder of the computer's own server.
	wss string

	// serve
	served   []serverOptions
	serveErr error
	port     int // of the page of what serve and launch run

	launchErr error
	appears   *running // answers once launch has returned
	window    bool     // the console window is the program's alone

	// the servers whose pages answer
	servers     []running
	stopWorks   bool // requestStop makes the server go
	stopErr     error
	osStopFails bool // the OS-level stop leaves the server running
	installDead bool // the installed server's page never answers
	pageSlow    bool // the page does not answer within the wait
	pagePorts   []int

	// autostart
	entry        *autostart.Entry
	entryErr     error
	installErr   error
	uninstallErr error

	failRemove map[string]error
}

func newFakeDeps(t *testing.T) *fakeDeps {
	return &fakeDeps{
		version:    "1.0.0-test",
		wss:        filepath.Join(t.TempDir(), "WSSData"),
		exe:        "/opt/ws/workspace-server",
		port:       47800,
		stopWorks:  true,
		terminal:   true,
		failRemove: map[string]error{},
	}
}

// up makes the computer's own server run, and login makes it start at login.
func (f *fakeDeps) up() {
	f.servers = append(f.servers, running{port: 47800, folder: f.wss, main: true})
}
func (f *fakeDeps) login() { f.entry = &autostart.Entry{Binary: f.exe, Dir: f.wss} }

// side makes a server run that the user started with start -dir, on the
// WSSData folder wss.
func (f *fakeDeps) side(wss string, port int) {
	f.servers = append(f.servers, running{port: port, folder: wss})
}

func (f *fakeDeps) note(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
}

func (f *fakeDeps) got() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *fakeDeps) deps() deps {
	return deps{
		version: f.version,
		serve: func(_ context.Context, opts serverOptions, _ io.Writer) error {
			f.note("serve")
			f.served = append(f.served, opts)
			if opts.OnReady != nil && f.serveErr == nil {
				opts.OnReady(f.port)
			}
			return f.serveErr
		},
		launch: func(exe string) (int, error) {
			f.note("launch " + exe)
			if f.appears != nil {
				f.servers = append(f.servers, *f.appears)
			}
			return f.port, f.launchErr
		},
		find: func(wss string) (running, bool) {
			for _, r := range f.servers {
				if wss == "" && r.port == 47800 || sameFolder(r.folder, wss) || sameFolder(r.wanted, wss) {
					return r, true
				}
			}
			return running{}, false
		},
		requestStop: func(port int) error {
			f.note(fmt.Sprintf("requestStop %d", port))
			if f.stopErr != nil {
				return f.stopErr
			}
			if f.stopWorks {
				f.servers = slices.DeleteFunc(f.servers, func(r running) bool { return r.port == port })
			}
			return nil
		},
		waitStopped: func(port int, wss string, _ time.Duration) bool {
			f.note("waitStopped")
			return !slices.ContainsFunc(f.servers, func(r running) bool { return r.port == port || sameFolder(r.folder, wss) })
		},
		readEntry: func() (*autostart.Entry, error) { return f.entry, f.entryErr },
		loginDir:  func(dir string) string { f.note("loginDir " + dir); return dir },
		install: func(binary, dir string, port int) error {
			f.note(fmt.Sprintf("install %s %q %d", binary, dir, port))
			if f.installErr != nil {
				return f.installErr
			}
			f.entry = &autostart.Entry{Binary: binary, Dir: dir}
			if !f.installDead {
				f.servers = append(f.servers, running{port: port, folder: dir, main: true})
			}
			return nil
		},
		uninstall: func() (bool, error) {
			f.note("uninstall")
			if f.uninstallErr != nil {
				return false, f.uninstallErr
			}
			was := f.entry != nil
			f.entry = nil
			return was, nil
		},
		osStop: func() {
			f.note("osStop")
			if !f.osStopFails {
				f.servers = slices.DeleteFunc(f.servers, func(r running) bool { return r.main })
			}
		},
		openPage: func(port int, _ time.Duration) (bool, bool) {
			f.note("openPage")
			f.pagePorts = append(f.pagePorts, port)
			return !f.pageSlow, !f.pageSlow
		},
		registerEntry:   func(exe, version string) error { f.note("registerEntry " + exe); return nil },
		unregisterEntry: func() error { f.note("unregisterEntry"); return f.failRemove["unregisterEntry"] },
		removeProgram:   func(path string) error { f.note("removeProgram " + path); return f.failRemove["removeProgram"] },
		prepareFolder: func(dir string) (string, error) {
			f.note("prepareFolder " + dir)
			return wssDir(dir), f.failRemove["prepareFolder"]
		},
		removeServer:  func(wss string) error { f.note("removeServer " + wss); return f.failRemove["removeServer"] },
		binaryPath:    func() (string, error) { return f.exe, nil },
		detachConsole: func() { f.note("detachConsole") },
		hideConsole: func() func() {
			if !f.window {
				return nil
			}
			f.note("hide")
			return func() { f.note("show") }
		},
		stdin:      f.stdinReader(),
		isTerminal: func() bool { return f.terminal },
		stdout:     &f.out,
		stderr:     &f.errOut,
		pageWait:   200 * time.Millisecond,
	}
}

func (f *fakeDeps) stdinReader() io.Reader {
	if f.stdinR != nil {
		return f.stdinR
	}
	return strings.NewReader(f.stdin)
}

// runWith runs the command line with f's fakes and returns the exit code.
func (f *fakeDeps) run(args ...string) int {
	return f.runCtx(context.Background(), args...)
}

// runCtx is run with a context, as the signals cancel it.
func (f *fakeDeps) runCtx(ctx context.Context, args ...string) int {
	return run(ctx, args, f.deps())
}

func TestVersionCommand(t *testing.T) {
	f := newFakeDeps(t)
	if code := f.run("version"); code != 0 {
		t.Fatalf("exit code %d, stderr %q", code, f.errOut.String())
	}
	if got := f.out.String(); got != "workspace-server dev\n" {
		t.Fatalf("got %q", got)
	}
	if len(f.got()) != 0 {
		t.Fatalf("version did %v", f.got())
	}
}

func TestUnknownCommands(t *testing.T) {
	for _, cmd := range []string{"bogus", "install", "uninstall", "run"} {
		f := newFakeDeps(t)
		if code := f.run(cmd); code != 2 {
			t.Errorf("%s: exit code %d, want 2", cmd, code)
		}
		if len(f.got()) != 0 {
			t.Errorf("%s did %v", cmd, f.got())
		}
		if !strings.Contains(f.errOut.String(), "usage:") {
			t.Errorf("%s: stderr %q, want the usage", cmd, f.errOut.String())
		}
	}
}

func TestUsageListsTheCommands(t *testing.T) {
	for _, want := range []string{"workspace-server start", "workspace-server stop", "workspace-server delete", "-dir", "-http", "-udp", "-open", "-background", "-yes"} {
		if !strings.Contains(usage, want) {
			t.Errorf("usage lacks %q", want)
		}
	}
	for _, gone := range []string{"workspace-server install", "workspace-server uninstall", "workspace-server run", "-http-port", "-udp-port", "-data", "--"} {
		if strings.Contains(usage, gone) {
			t.Errorf("usage still names %q", gone)
		}
	}
}

// --- Opening the program file ----------------------------------------------

func TestOpeningTheFileStartsAServerInTheBackground(t *testing.T) {
	f := newFakeDeps(t)
	f.port = 5001
	if code := f.run(); code != 0 {
		t.Fatalf("exit code %d, stderr %q", code, f.errOut.String())
	}
	if got, want := f.got(), []string{"launch " + f.exe, "openPage"}; !slices.Equal(got, want) || f.pagePorts[0] != 5001 {
		t.Errorf("calls %v on %v, want %v on 5001", got, f.pagePorts, want)
	}
	if want := "The server runs in the background; opened http://localhost:5001/\n"; f.out.String() != want {
		t.Errorf("stdout %q, want %q", f.out.String(), want)
	}
}

// Opening the program file while a server runs opens that server's page,
// wherever its folder is: the servers run one at a time.
func TestOpeningTheFileOpensTheRunningServer(t *testing.T) {
	for name, setup := range map[string]func(f *fakeDeps){
		"the computer's own":                 func(f *fakeDeps) { f.up() },
		"its own, on the port of its folder": func(f *fakeDeps) { f.login(); f.servers = []running{{port: 5001, folder: f.wss, main: true}} },
		"its own, waiting for its disk":      func(f *fakeDeps) { f.login(); f.servers = []running{{port: 5001, wanted: f.wss, main: true}} },
		"without a folder yet":               func(f *fakeDeps) { f.servers = []running{{port: 47800, main: true}} },
		"one started with start -dir":        func(f *fakeDeps) { f.side(filepath.Join(filepath.Dir(f.wss), "side", "WSSData"), 47800) },
		"that one, not the one at login":     func(f *fakeDeps) { f.login(); f.side(filepath.Join(filepath.Dir(f.wss), "side", "WSSData"), 47800) },
	} {
		f := newFakeDeps(t)
		setup(f)
		port := f.servers[0].port
		if code := f.run(); code != 0 {
			t.Fatalf("%s: exit code %d", name, code)
		}
		if got := f.got(); !slices.Equal(got, []string{"openPage"}) || f.pagePorts[0] != port {
			t.Errorf("%s: calls %v on %v, want openPage only, on %d", name, got, f.pagePorts, port)
		}
		if want := fmt.Sprintf("workspace-server is already running; opened http://localhost:%d/\n", port); f.out.String() != want {
			t.Errorf("%s: stdout %q, want %q", name, f.out.String(), want)
		}
	}
}

// A file opened twice in a row starts two; the second finds the port or the
// folder taken and ends, and the page of the first opens.
func TestOpeningTheFileFindsAServerThatWasStarting(t *testing.T) {
	f := newFakeDeps(t)
	f.launchErr, f.appears = errors.New("the web page's port is taken"), &running{port: 47800, main: true}
	if code := f.run(); code != 0 {
		t.Fatalf("exit code %d, stderr %q", code, f.errOut.String())
	}
	if got, want := f.got(), []string{"launch " + f.exe, "openPage"}; !slices.Equal(got, want) {
		t.Errorf("calls %v, want %v", got, want)
	}
	if !strings.Contains(f.out.String(), "already running") {
		t.Errorf("stdout %q", f.out.String())
	}
}

// The window that Windows opens for the file stays hidden, except to say why
// the server did not start.
func TestOpeningTheFileHidesItsWindow(t *testing.T) {
	f := newFakeDeps(t)
	f.window = true
	if code := f.run(); code != 0 {
		t.Fatalf("exit code %d, stderr %q", code, f.errOut.String())
	}
	if got, want := f.got(), []string{"hide", "launch " + f.exe, "openPage"}; !slices.Equal(got, want) {
		t.Errorf("calls %v, want %v", got, want)
	}
	for _, window := range []bool{true, false} {
		f := newFakeDeps(t)
		f.window, f.launchErr, f.stdin = window, errors.New("the port is taken"), "\n"
		if code := f.run(); code != 1 {
			t.Fatalf("window %v: exit code %d, want 1", window, code)
		}
		if got := f.errOut.String(); got != "workspace-server: the port is taken\n" {
			t.Errorf("window %v: stderr %q", window, got)
		}
		if shown, asked := slices.Contains(f.got(), "show"), strings.Contains(f.out.String(), "Press Enter"); shown != window || asked != window {
			t.Errorf("window %v: shown %v, waited for Enter %v", window, shown, asked)
		}
	}
}

// What serveOpened writes, readReport reads.
func TestReadReport(t *testing.T) {
	for said, want := range map[string]struct {
		port int
		err  string
	}{
		"ready 5001\n":        {5001, ""},
		"ready 5001\nmore\n":  {5001, ""},
		"the port is taken\n": {0, "the port is taken"},
		"two\nlines\n":        {0, "two\nlines"},
		"":                    {0, "the server ended as it started, without saying why"},
	} {
		port, err := readReport(strings.NewReader(said))
		if got := fmt.Sprint(err); port != want.port || (err == nil) != (want.err == "") || err != nil && got != want.err {
			t.Errorf("%q: %d, %v; want %d, %q", said, port, err, want.port, want.err)
		}
	}
}

// The server of an opened file: on the folder that opens at login, or asking
// for one, never on one the user named.
func TestServeOpened(t *testing.T) {
	for name, tc := range map[string]struct {
		setup func(f *fakeDeps)
		want  func(f *fakeDeps) serverOptions
	}{
		"it starts at login":  {func(f *fakeDeps) { f.login() }, func(f *fakeDeps) serverOptions { return serverOptions{Dir: f.wss, Own: true} }},
		"no entry":            {func(f *fakeDeps) {}, func(f *fakeDeps) serverOptions { return serverOptions{} }},
		"no folder in it":     {func(f *fakeDeps) { f.login(); f.entry.Dir = "" }, func(f *fakeDeps) serverOptions { return serverOptions{} }},
		"not readable":        {func(f *fakeDeps) { f.entryErr = errors.New("access denied") }, func(f *fakeDeps) serverOptions { return serverOptions{} }},
		"a development build": {func(f *fakeDeps) { f.login(); f.version = devVersion }, func(f *fakeDeps) serverOptions { return serverOptions{} }},
	} {
		f := newFakeDeps(t)
		tc.setup(f)
		f.port = 5001
		if code := f.run("start", "-opened"); code != 0 || len(f.served) != 1 {
			t.Fatalf("%s: exit code %d, served %d times, stderr %q", name, code, len(f.served), f.errOut.String())
		}
		got, want := f.served[0], tc.want(f)
		if got.Dir != want.Dir || got.Own != want.Own || got.Login {
			t.Errorf("%s: served %+v, want %+v", name, got, want)
		}
		if f.out.String() != "ready 5001\n" || !slices.Equal(f.got(), []string{"serve"}) {
			t.Errorf("%s: reported %q, calls %v", name, f.out.String(), f.got())
		}
	}
	f := newFakeDeps(t)
	f.serveErr = errors.New("the port is taken")
	if code := f.run("start", "-opened"); code != 1 || f.out.String() != "the port is taken\n" {
		t.Errorf("a failure: exit code %d, reported %q", code, f.out.String())
	}
}

// --- start in the terminal -------------------------------------------------

func TestStartRunsTheServerHere(t *testing.T) {
	named := filepath.Join(t.TempDir(), "ws")
	for name, tc := range map[string]struct {
		args  []string
		setup func(f *fakeDeps)
		want  func(f *fakeDeps) serverOptions
		calls []string
	}{
		"nothing known": {nil, func(f *fakeDeps) {}, func(f *fakeDeps) serverOptions { return serverOptions{} }, []string{"serve"}},
		"the folder that opens at login": {nil, func(f *fakeDeps) { f.login() },
			func(f *fakeDeps) serverOptions { return serverOptions{Dir: f.wss, Own: true} }, []string{"serve"}},
		"the open folder": {nil, func(f *fakeDeps) { f.up() },
			func(f *fakeDeps) serverOptions { return serverOptions{Dir: f.wss, Own: true} }, []string{"requestStop 47800", "waitStopped", "serve"}},
		"still asking for a folder": {nil, func(f *fakeDeps) { f.servers = []running{{port: 47800, main: true}} },
			func(f *fakeDeps) serverOptions { return serverOptions{} }, []string{"requestStop 47800", "waitStopped", "serve"}},
		"a folder named": {[]string{"-dir", named}, func(f *fakeDeps) {},
			func(f *fakeDeps) serverOptions { return serverOptions{Dir: named} }, []string{"serve"}},
		"a folder named, its server up": {[]string{"-dir", named}, func(f *fakeDeps) { f.up(); f.side(wssDir(named), 5001) },
			func(f *fakeDeps) serverOptions { return serverOptions{Dir: named} }, nil},
		"its own folder named": {[]string{"-dir", "own"}, func(f *fakeDeps) { f.login() },
			func(f *fakeDeps) serverOptions { return serverOptions{Dir: f.wss, Own: true} }, []string{"serve"}},
		"the page too": {[]string{"-open"}, func(f *fakeDeps) {}, func(f *fakeDeps) serverOptions { return serverOptions{} }, []string{"serve", "openPage"}},
	} {
		f := newFakeDeps(t)
		tc.setup(f)
		args := append([]string{"start"}, tc.args...)
		if i := slices.Index(args, "own"); i > 0 {
			args[i] = filepath.Dir(f.wss)
		}
		if name == "a folder named, its server up" {
			// It restarts on the ports it is given, beside the other.
			args = append(args, "-http", "5002", "-udp", "5003")
			tc.calls = []string{"requestStop 5001", "waitStopped", "serve"}
		}
		if code := f.run(args...); code != 0 || len(f.served) != 1 {
			t.Fatalf("%s: exit code %d, served %d times, stderr %q", name, code, len(f.served), f.errOut.String())
		}
		got, want := f.served[0], tc.want(f)
		if got.Dir != want.Dir || got.Own != want.Own || got.Login || (got.OnReady != nil) != slices.Contains(args, "-open") {
			t.Errorf("%s: served %+v, want %+v", name, got, want)
		}
		if calls := f.got(); !slices.Equal(calls, tc.calls) {
			t.Errorf("%s: calls %v, want %v", name, calls, tc.calls)
		}
	}
}

// Only the server of the same folder makes way; another one that has the
// page's port is the user's to stop.
func TestStartHereLeavesAnotherServerAlone(t *testing.T) {
	named := filepath.Join(t.TempDir(), "ws")
	side := filepath.Join(t.TempDir(), "WSSData")
	for name, tc := range map[string]struct {
		args  []string
		setup func(f *fakeDeps)
		says  string
	}{
		"its own runs, another named": {[]string{"start", "-dir", named}, func(f *fakeDeps) { f.up() }, `workspace-server stop -dir "`},
		"another runs, its own meant": {[]string{"start"}, func(f *fakeDeps) { f.login(); f.side(side, 47800) }, `workspace-server stop -dir "` + side + `"`},
		"another runs, its own beside": {[]string{"start"}, func(f *fakeDeps) {
			f.login()
			f.side(side, 47800)
			f.servers = append(f.servers, running{port: 5001, folder: f.wss, main: true})
		}, side},
		"one without a folder": {[]string{"start", "-dir", named}, func(f *fakeDeps) { f.servers = []running{{port: 47800, main: true}} }, "stop it there first"},
		"the same port given":  {[]string{"start", "-dir", named, "-http", "47800"}, func(f *fakeDeps) { f.up() }, "-http <port>"},
	} {
		f := newFakeDeps(t)
		tc.setup(f)
		if code := f.run(tc.args...); code != 1 {
			t.Errorf("%s: exit code %d, want 1", name, code)
		}
		if got := f.got(); len(got) != 0 || !strings.Contains(f.errOut.String(), tc.says) {
			t.Errorf("%s: calls %v, stderr %q; want none, and %q", name, got, f.errOut.String(), tc.says)
		}
	}
	// On a port of its own it runs beside the other.
	f := newFakeDeps(t)
	f.up()
	if code := f.run("start", "-dir", named, "-http", "5001", "-udp", "5002"); code != 0 {
		t.Fatalf("exit code %d, stderr %q", code, f.errOut.String())
	}
	if got := f.got(); !slices.Equal(got, []string{"serve"}) || f.served[0].Dir != named {
		t.Errorf("calls %v, served %+v", got, f.served)
	}
}

func TestStartHereFailsWhenTheServerDoesNotStop(t *testing.T) {
	f := newFakeDeps(t)
	f.up()
	f.stopWorks, f.osStopFails = false, true
	if code := f.run("start"); code != 1 || slices.Contains(f.got(), "serve") {
		t.Fatalf("exit code %d, calls %v; want 1 and no second server", code, f.got())
	}
	if !strings.Contains(f.errOut.String(), "did not stop") {
		t.Errorf("stderr %q", f.errOut.String())
	}
}

// The folder of a server started at login is read again from the entry:
// launchd keeps the arguments it loaded at the last login. Its console goes
// first, and it stops nothing.
func TestStartAtLoginReadsTheEntrysFolder(t *testing.T) {
	f := newFakeDeps(t)
	f.up()
	ws := filepath.Join(t.TempDir(), "ws")
	d := f.deps()
	d.loginDir = func(dir string) string {
		if dir != ws {
			t.Errorf("loginDir(%q), want %q", dir, ws)
		}
		return f.wss
	}
	if code := run(context.Background(), []string{"start", "-login", "-dir", ws}, d); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	if o := f.served[0]; !o.Login || o.Dir != f.wss {
		t.Errorf("served %+v, want %s at login", o, f.wss)
	}
	if got := f.got(); !slices.Equal(got, []string{"detachConsole", "serve"}) {
		t.Errorf("calls %v", got)
	}
}

func TestStartFlags(t *testing.T) {
	ws := filepath.Join(t.TempDir(), "ws")
	for _, args := range [][]string{
		{"start", "-dir", ws, "-udp", "5000", "-http", "5001"},
		{"start", "-dir=" + ws, "-http=5001", "-udp=5000"},
	} {
		f := newFakeDeps(t)
		if code := f.run(args...); code != 0 {
			t.Fatalf("%q: exit code %d, stderr %q", args, code, f.errOut.String())
		}
		o := f.served[0]
		if o.Dir != ws || o.UDPPort != 5000 || o.HTTPPort != 5001 {
			t.Errorf("%q: options %+v", args, o)
		}
	}
}

// A relative -dir, or one with a trailing separator, is made absolute and
// clean, so that the computer's own server is still recognized by its folder.
func TestDirIsMadeAbsolute(t *testing.T) {
	base := t.TempDir()
	t.Chdir(base)
	f := newFakeDeps(t)
	if code := f.run("start", "-dir", "rel"+string(filepath.Separator)+"x"+string(filepath.Separator)); code != 0 {
		t.Fatalf("exit code %d, stderr %q", code, f.errOut.String())
	}
	if want := filepath.Join(base, "rel", "x"); f.served[0].Dir != want {
		t.Errorf("served %q, want %q", f.served[0].Dir, want)
	}

	f = newFakeDeps(t)
	f.wss = filepath.Join(base, "main", "WSSData")
	f.login()
	if code := f.run("stop", "-dir", "main"+string(filepath.Separator)); code != 0 {
		t.Fatalf("stop: exit code %d, stderr %q", code, f.errOut.String())
	}
	if !slices.Contains(f.got(), "osStop") {
		t.Errorf("calls %v: a relative -dir naming its folder is not the computer's own server", f.got())
	}
}

func TestBadArgumentsAreRefused(t *testing.T) {
	for _, args := range [][]string{
		{"-bogus"}, {"-dir", "/tmp/ws"}, {"-open"}, {"start", "-bogus"}, {"start", "-udp", "many"}, {"start", "extra"}, {"start", "-yes"},
		{"start", "-http-port", "5001"}, {"stop", "-login"}, {"stop", "-open"}, {"delete", "-background"},
		{"start", "-background", "-http", "5001"}, {"start", "-background", "-udp", "5000"},
	} {
		f := newFakeDeps(t)
		if code := f.run(args...); code != 2 {
			t.Errorf("%q: exit code %d, want 2", args, code)
		}
		if len(f.got()) != 0 {
			t.Errorf("%q did %v", args, f.got())
		}
		if !strings.Contains(f.errOut.String(), "usage:") {
			t.Errorf("%q: stderr %q, want the usage", args, f.errOut.String())
		}
	}
}

func TestHelp(t *testing.T) {
	for _, args := range [][]string{{"-h"}, {"start", "-h"}, {"stop", "-help"}} {
		f := newFakeDeps(t)
		if code := f.run(args...); code != 0 {
			t.Fatalf("%q: exit code %d, want 0", args, code)
		}
		if len(f.got()) != 0 || !strings.Contains(f.errOut.String(), "-background") {
			t.Fatalf("%q did %v, stderr %q; want the usage only", args, f.got(), f.errOut.String())
		}
	}
}

func TestStartReportsAServerThatCannotStart(t *testing.T) {
	f := newFakeDeps(t)
	f.serveErr = errors.New("port taken")
	if code := f.run("start", "-dir", t.TempDir()); code != 1 {
		t.Fatalf("exit code %d, want 1", code)
	}
	if got := f.errOut.String(); got != "workspace-server: port taken\n" {
		t.Fatalf("stderr %q", got)
	}
}

func TestSavedHTTPPort(t *testing.T) {
	cases := []struct {
		name, content string // an empty content means no file
		want          int
		warns         bool
	}{
		{"missing", "", 47800, false},
		{"custom", `{"name":"pc","udpPort":50000,"httpPort":50001}`, 50001, false},
		{"invalid json", `{`, 47800, true},
		{"invalid values", `{"name":"pc","udpPort":50000,"httpPort":0}`, 47800, true},
	}
	for _, c := range cases {
		dir := t.TempDir()
		if c.content != "" {
			writeFileAll(t, inSettings(dir, "config.json"), c.content)
		}
		before := tree(t, dir)
		var errOut bytes.Buffer
		if got := savedHTTPPort(wssDir(dir), &errOut); got != c.want {
			t.Errorf("%s: port %d, want %d", c.name, got, c.want)
		}
		if warned := errOut.Len() > 0; warned != c.warns {
			t.Errorf("%s: warning %q, want warning: %v", c.name, errOut.String(), c.warns)
		}
		if !sameTree(before, tree(t, dir)) {
			t.Errorf("%s: the folder changed: %v", c.name, tree(t, dir))
		}
	}
	// An unknown folder is not the current one.
	t.Chdir(t.TempDir())
	writeFileAll(t, filepath.Join("settings", "config.json"), `{"name":"pc","udpPort":50000,"httpPort":50001}`)
	if got := savedHTTPPort("", io.Discard); got != 47800 {
		t.Errorf("no folder: port %d, want the default", got)
	}
}
