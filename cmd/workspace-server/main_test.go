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
	port     int      // of the page of what serve runs
	appears  *running // answers once serve has returned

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

// side makes a server run that the user started with run -dir, on the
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
			if f.appears != nil {
				f.servers = append(f.servers, *f.appears)
			}
			return f.serveErr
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
		stdin:         f.stdinReader(),
		isTerminal:    func() bool { return f.terminal },
		stdout:        &f.out,
		stderr:        &f.errOut,
		retryFor:      200 * time.Millisecond,
		pageWait:      200 * time.Millisecond,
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
	for _, cmd := range []string{"bogus", "install", "uninstall"} {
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
	for _, want := range []string{"workspace-server start", "workspace-server stop", "workspace-server delete", "workspace-server run", "-background", "-login", "-dir", "--yes", "--pause"} {
		if !strings.Contains(usage, want) {
			t.Errorf("usage lacks %q", want)
		}
	}
	for _, gone := range []string{"workspace-server install", "workspace-server uninstall", "-data"} {
		if strings.Contains(usage, gone) {
			t.Errorf("usage still names %q", gone)
		}
	}
}

// --- Interactive and run ---------------------------------------------------

func TestInteractiveRunsTheServerAndOpensThePage(t *testing.T) {
	ws := filepath.Join(t.TempDir(), "ws")
	for _, tc := range []struct {
		args []string
		dir  string
	}{{nil, ""}, {[]string{"-http-port", "5001"}, ""}, {[]string{"-dir", ws}, ws}} {
		f := newFakeDeps(t)
		if code := f.run(tc.args...); code != 0 {
			t.Fatalf("%v: exit code %d, stderr %q", tc.args, code, f.errOut.String())
		}
		if len(f.served) != 1 || f.served[0].Dir != tc.dir || f.served[0].OnReady == nil || f.served[0].Login {
			t.Fatalf("%v: served %+v, want the folder %q with OnReady", tc.args, f.served, tc.dir)
		}
		if got := f.got(); !slices.Equal(got, []string{"serve", "openPage"}) {
			t.Errorf("%v: calls %v, want serve then openPage (from OnReady)", tc.args, got)
		}
	}
}

// A server that starts at login but does not run opens its folder without
// asking when the user starts it by hand; one that has none asks.
func TestByHandTheEntrysFolderOpens(t *testing.T) {
	named := filepath.Join(t.TempDir(), "ws")
	for _, tc := range []struct {
		name  string
		args  []string
		setup func(f *fakeDeps)
		want  func(f *fakeDeps) serverOptions
	}{
		{"opened", nil, func(f *fakeDeps) { f.login() }, func(f *fakeDeps) serverOptions { return serverOptions{Dir: f.wss, FromEntry: true} }},
		{"run", []string{"run"}, func(f *fakeDeps) { f.login() }, func(f *fakeDeps) serverOptions { return serverOptions{Dir: f.wss, FromEntry: true} }},
		{"another folder named", []string{"run", "-dir", named}, func(f *fakeDeps) { f.login() }, func(f *fakeDeps) serverOptions { return serverOptions{Dir: named} }},
		{"no entry", nil, func(f *fakeDeps) {}, func(f *fakeDeps) serverOptions { return serverOptions{} }},
		{"no folder in it", nil, func(f *fakeDeps) { f.login(); f.entry.Dir = "" }, func(f *fakeDeps) serverOptions { return serverOptions{} }},
		{"not readable", nil, func(f *fakeDeps) { f.entryErr = errors.New("access denied") }, func(f *fakeDeps) serverOptions { return serverOptions{} }},
		{"a development build", nil, func(f *fakeDeps) { f.login(); f.version = devVersion }, func(f *fakeDeps) serverOptions { return serverOptions{} }},
	} {
		f := newFakeDeps(t)
		tc.setup(f)
		if code := f.run(tc.args...); code != 0 || len(f.served) != 1 {
			t.Fatalf("%s: exit code %d, served %d times, stderr %q", tc.name, code, len(f.served), f.errOut.String())
		}
		got, want := f.served[0], tc.want(f)
		if got.Dir != want.Dir || got.FromEntry != want.FromEntry || got.Login {
			t.Errorf("%s: served %+v, want %+v", tc.name, got, want)
		}
	}
}

// Opening the program file while a server runs opens that server's page,
// wherever its folder is: the servers run one at a time.
func TestInteractiveOpensTheRunningServer(t *testing.T) {
	for name, setup := range map[string]func(f *fakeDeps){
		"the computer's own":                 func(f *fakeDeps) { f.up() },
		"its own, on the port of its folder": func(f *fakeDeps) { f.login(); f.servers = []running{{port: 5001, folder: f.wss, main: true}} },
		"its own, waiting for its disk":      func(f *fakeDeps) { f.login(); f.servers = []running{{port: 5001, wanted: f.wss, main: true}} },
		"without a folder yet":               func(f *fakeDeps) { f.servers = []running{{port: 47800, main: true}} },
		"one started with run -dir":          func(f *fakeDeps) { f.side(filepath.Join(filepath.Dir(f.wss), "side", "WSSData"), 47800) },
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

// A folder named in the command is another server than the one that runs.
func TestInteractiveOnAnotherFolderRunsIt(t *testing.T) {
	f := newFakeDeps(t)
	f.up()
	ws := filepath.Join(t.TempDir(), "ws")
	if code := f.run("-dir", ws, "-http-port", "5001"); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	if len(f.served) != 1 || f.served[0].Dir != ws {
		t.Errorf("served %+v, want %s", f.served, ws)
	}
}

// A server the search did not find holds the page's port or the folder; once
// it answers, its page opens.
func TestInteractiveRetriesTheSearch(t *testing.T) {
	ws := filepath.Join(t.TempDir(), "WSSData")
	for _, tc := range []struct {
		err     error
		args    []string
		appears running
	}{
		{fmt.Errorf("%w: in use", errPageBusy), nil, running{port: 47800, main: true}},
		{alreadyRunningError{ws}, []string{"-dir", ws}, running{port: 5001, folder: ws}},
	} {
		f := newFakeDeps(t)
		f.serveErr, f.appears = tc.err, &tc.appears
		if code := f.run(tc.args...); code != 0 {
			t.Fatalf("%v: exit code %d, stderr %q", tc.err, code, f.errOut.String())
		}
		if got := f.got(); !slices.Equal(got, []string{"serve", "openPage"}) || f.pagePorts[0] != tc.appears.port {
			t.Errorf("%v: calls %v on %v", tc.err, got, f.pagePorts)
		}
		if !strings.Contains(f.out.String(), "already running") {
			t.Errorf("%v: stdout %q", tc.err, f.out.String())
		}
	}
}

func TestInteractiveGivesUpWhenTheServerNeverAnswers(t *testing.T) {
	f := newFakeDeps(t)
	f.serveErr = alreadyRunningError{f.wss}
	if code := f.run(); code != 1 {
		t.Fatalf("exit code %d, want 1", code)
	}
	if !strings.Contains(f.errOut.String(), "another workspace-server is already using") {
		t.Errorf("stderr %q", f.errOut.String())
	}
}

func TestRunNeitherSearchesNorOpensThePage(t *testing.T) {
	f := newFakeDeps(t)
	f.up() // even with a server answering
	if code := f.run("run"); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	if got := f.got(); !slices.Equal(got, []string{"serve"}) {
		t.Errorf("calls %v, want serve only", got)
	}
	if f.served[0].OnReady != nil || f.served[0].Dir != "" {
		t.Errorf("served %+v", f.served[0])
	}
}

// The folder of a server started at login is read again from the entry:
// launchd keeps the arguments it loaded at the last login.
func TestRunAtLoginReadsTheEntrysFolder(t *testing.T) {
	f := newFakeDeps(t)
	ws := filepath.Join(t.TempDir(), "ws")
	d := f.deps()
	d.loginDir = func(dir string) string {
		if dir != ws {
			t.Errorf("loginDir(%q), want %q", dir, ws)
		}
		return f.wss
	}
	if code := run(context.Background(), []string{"run", "-login", "-dir", ws}, d); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	if o := f.served[0]; !o.Login || o.Dir != f.wss {
		t.Errorf("served %+v, want %s at login", o, f.wss)
	}
}

func TestRunBackgroundReleasesTheConsoleFirst(t *testing.T) {
	f := newFakeDeps(t)
	ws := filepath.Join(t.TempDir(), "ws")
	if code := f.run("run", "-background", "-dir", ws); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	if got := f.got(); !slices.Equal(got, []string{"detachConsole", "serve"}) {
		t.Errorf("calls %v", got)
	}
	if !f.served[0].Background || f.served[0].Dir != ws {
		t.Errorf("served %+v", f.served[0])
	}
}

func TestRunFlags(t *testing.T) {
	ws := filepath.Join(t.TempDir(), "ws")
	for _, args := range [][]string{
		{"run", "-dir", ws, "-udp-port", "5000", "-http-port", "5001"},
		{"run", "-dir=" + ws, "-http-port=5001", "-udp-port=5000"},
	} {
		f := newFakeDeps(t)
		if code := f.run(args...); code != 0 {
			t.Fatalf("%q: exit code %d, stderr %q", args, code, f.errOut.String())
		}
		o := f.served[0]
		if o.Dir != ws || o.UDPPort != 5000 || o.HTTPPort != 5001 || o.Background {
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
	if code := f.run("run", "-dir", "rel"+string(filepath.Separator)+"x"+string(filepath.Separator)); code != 0 {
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

func TestRunRefusesBadArguments(t *testing.T) {
	for _, args := range [][]string{
		{"-bogus"}, {"run", "-bogus"}, {"-udp-port", "many"}, {"run", "extra"}, {"-data", "/tmp/ws"}, {"start", "extra"}, {"start", "--yes"}, {"stop", "-login"},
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

func TestRunHelp(t *testing.T) {
	f := newFakeDeps(t)
	if code := f.run("-h"); code != 0 {
		t.Fatalf("exit code %d, want 0", code)
	}
	if len(f.got()) != 0 || !strings.Contains(f.errOut.String(), "-udp-port") {
		t.Fatalf("did %v, stderr %q; want the usage only", f.got(), f.errOut.String())
	}
}

func TestRunReportsAServerThatCannotStart(t *testing.T) {
	f := newFakeDeps(t)
	f.serveErr = errors.New("port taken")
	if code := f.run("run", "-dir", t.TempDir()); code != 1 {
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
