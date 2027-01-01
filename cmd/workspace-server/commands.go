package main

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/FLighter7/workspace-server/internal/autostart"
)

// stopWait is how long start, stop and delete wait for a server to go after
// asking it to stop.
const stopWait = 10 * time.Second

// startPageWait is how long the program waits for the page of the server it
// has just started in the background. The first start of a new, unsigned
// program file can be slow while the system checks it (seen once on macOS:
// over 10 s).
const startPageWait = time.Minute

// showPage opens the page on port, waiting up to wait for it, and tells the
// user what happened. done prefixes the line when the browser opened it,
// open when it did not.
func showPage(d deps, port int, wait time.Duration, done, open string) {
	url := autostart.PageURL(port)
	switch answered, opened := d.openPage(port, wait); {
	case !answered:
		sayStarting(d, port)
	case opened:
		fmt.Fprintf(d.stdout, "%s%s\n", done, url)
	default:
		fmt.Fprintf(d.stdout, "%s%s\n", open, url)
	}
}

func sayStarting(d deps, port int) {
	fmt.Fprintf(d.stdout, "The server is still starting; open %s in a moment.\n", autostart.PageURL(port))
}

// target is the server a command means.
type target struct {
	wss  string // its WSSData folder; "" when it is not known
	main bool   // the computer's own server, which autostart and the program file belong to
	up   bool   // its page answers, on port
	port int
	// login: something is registered to start at login, which is the
	// computer's own server.
	login bool
	// other is a server that is not the computer's own but answers on the
	// default port, when the computer's own was meant and does not answer.
	other *running
}

// locate finds the server a command means: the one of the folder dir, or,
// when dir is "", the computer's own. That one's folder is in the autostart
// entry, the only place on the computer that keeps it; a server started by
// hand is found on the default port of the page.
func locate(d deps, dir string) target {
	entry := entryOf(d)
	entryWSS := ""
	if entry != nil && entry.Dir != "" {
		entryWSS = wssDir(entry.Dir)
	}
	t := target{main: dir == "", wss: entryWSS, login: entry != nil}
	if dir != "" {
		t.wss = wssDir(dir)
		t.main = sameFolder(t.wss, entryWSS)
	}
	if t.wss != "" {
		if r, ok := d.find(t.wss); ok {
			t.up, t.port, t.main = true, r.port, t.main || r.main
			return t
		}
	}
	if dir != "" {
		return t
	}
	if r, ok := d.find(""); ok && r.main {
		t.up, t.port = true, r.port
		if r.folder != "" {
			t.wss = r.folder
		}
	} else if ok {
		t.other = &r
	}
	return t
}

// openProgram is what opening the program file does: it opens the page of the
// server that runs, or starts one in the background first. Any server that
// answers counts: they run one at a time. The console window that Windows
// opens for the file stays hidden unless something goes wrong.
func openProgram(ctx context.Context, d deps) int {
	show := d.hideConsole()
	if port, ok := anyServer(d); ok {
		alreadyRunning(d, port)
		return 0
	}
	exe, err := d.binaryPath()
	port := 0
	if err == nil {
		port, err = d.launch(exe)
	}
	if err == nil {
		showPage(d, port, autostart.PageWait,
			"The server runs in the background; opened ", "The server runs in the background; open ")
		return 0
	}
	// It may have met a server that the search missed, one that was still
	// starting.
	if port, ok := anyServer(d); ok {
		alreadyRunning(d, port)
		return 0
	}
	if show != nil {
		show()
	}
	code := fail(d, err)
	if show != nil {
		pressEnter(ctx, d, bufio.NewReader(d.stdin))
	}
	return code
}

// anyServer finds the page of a server that runs: the computer's own, or
// another on the default port.
func anyServer(d deps) (port int, ok bool) {
	t := locate(d, "")
	if t.other != nil {
		return t.other.port, true
	}
	return t.port, t.up
}

func alreadyRunning(d deps, port int) {
	showPage(d, port, autostart.PageWait, "workspace-server is already running; opened ", "workspace-server is already running; open ")
}

// readyWord starts the line by which a server that launchOpened started says
// that its page answers, and on which port.
const readyWord = "ready "

// launchOpened starts exe in the background with start -opened and waits until
// it reports on its standard output that its page answers, or why it ended.
func launchOpened(exe string) (httpPort int, err error) {
	r, w, err := os.Pipe()
	if err != nil {
		return 0, err
	}
	err = autostart.StartDetached(exe, []string{"start", "-opened"}, w)
	_ = w.Close()
	if err != nil {
		_ = r.Close()
		return 0, err
	}
	type report struct {
		port int
		err  error
	}
	got := make(chan report, 1)
	go func() {
		port, err := readReport(r)
		_ = r.Close()
		got <- report{port, err}
	}()
	select {
	case rep := <-got:
		return rep.port, rep.err
	case <-time.After(startPageWait):
		return 0, fmt.Errorf("the server has not started within %s", startPageWait)
	}
}

// readReport reads what serveOpened writes: the line that the page answers, or
// the error it ended with.
func readReport(r io.Reader) (httpPort int, err error) {
	in := bufio.NewReader(r)
	line, _ := in.ReadString('\n')
	if port, ok := strings.CutPrefix(line, readyWord); ok {
		return strconv.Atoi(strings.TrimSpace(port))
	}
	rest, _ := io.ReadAll(in)
	if msg := strings.TrimSpace(line + string(rest)); msg != "" {
		return 0, errors.New(msg)
	}
	return 0, errors.New("the server ended as it started, without saying why")
}

// serveOpened runs the computer's own server for a program file that the user
// opened: on the folder that opens at login, or asking for one. It reports to
// launchOpened, which goes away then; so a write that finds nobody must not end
// this process, as SIGPIPE would.
func serveOpened(ctx context.Context, d deps) int {
	signal.Ignore(syscall.SIGPIPE)
	opts := serverOptions{OnReady: func(port int) { fmt.Fprintf(d.stdout, "%s%d\n", readyWord, port) }}
	// A development build has no entry of its own, and leaves the folder of the
	// user's server alone.
	if d.version != devVersion {
		if e := entryOf(d); e != nil && e.Dir != "" {
			opts.Dir, opts.Own = e.Dir, true
		}
	}
	if err := d.serve(ctx, opts, io.Discard); err != nil {
		fmt.Fprintln(d.stdout, err)
		return 1
	}
	return 0
}

// serveAtLogin runs the server that the system starts.
func serveAtLogin(ctx context.Context, d deps, o options) int {
	d.detachConsole()
	dir, err := absDir(d.loginDir(o.dir))
	if err != nil {
		return fail(d, err)
	}
	if err := d.serve(ctx, serverOptions{Dir: dir, Login: true}, d.stderr); err != nil {
		return fail(d, err)
	}
	return 0
}

// entryOf returns the autostart entry, nil for none. One that cannot be read
// is none, with a warning.
func entryOf(d deps) *autostart.Entry {
	e, err := d.readEntry()
	if err != nil {
		fmt.Fprintf(d.stderr, "workspace-server: warning: %v\n", err)
		return nil
	}
	return e
}

// startHere runs the server in this terminal: the one of the folder that -dir
// names, or the computer's own. When that one runs already, it is stopped
// first, so that this program file and these flags are what runs.
func startHere(ctx context.Context, d deps, o options) int {
	t, err := toStart(d, o.dir)
	if err != nil {
		return fail(d, err)
	}
	opts := serverOptions{Dir: o.dir, UDPPort: o.udp, HTTPPort: o.http}
	if t.main && t.wss != "" {
		opts.Dir, opts.Own = t.wss, true
	}
	if err := portTaken(t, cmp.Or(o.http, savedHTTPPort(t.wss, d.stderr))); err != nil {
		return fail(d, fmt.Errorf("%w; or start this one on other ports: -http <port> -udp <port>", err))
	}
	if t.up {
		if err := makeWay(d, t); err != nil {
			return fail(d, err)
		}
	}
	if o.open {
		opts.OnReady = func(port int) {
			showPage(d, port, autostart.PageWait, "Opened the web page: ", "Open the web page: ")
		}
	}
	if err := d.serve(ctx, opts, d.stderr); err != nil {
		return fail(d, err)
	}
	return 0
}

// toStart finds the server that start means, with any other server on the
// default port in other. A development build takes neither the computer's own
// server nor a folder that no development build made, so that start stops
// nothing of the user's.
func toStart(d deps, dir string) (target, error) {
	if d.version != devVersion {
		t := locate(d, dir)
		t.other = otherServer(d, t)
		return t, nil
	}
	t := target{}
	if dir != "" {
		t.wss = wssDir(dir)
		if err := checkDev(d.version, t.wss); err != nil {
			return t, err
		}
		if r, ok := d.find(t.wss); ok {
			t.up, t.port = true, r.port
		}
	}
	t.other = otherServer(d, t)
	return t, nil
}

// otherServer returns the server on the default port, unless it is t.
func otherServer(d deps, t target) *running {
	r, ok := d.find("")
	if !ok || t.up && r.port == t.port || sameFolder(r.folder, t.wss) || sameFolder(r.wanted, t.wss) {
		return nil
	}
	return &r
}

// portTaken refuses to start the server t with its page on port while another
// server has its own there. That one is left alone: only the user knows which
// of the two should run.
func portTaken(t target, port int) error {
	if t.other == nil || t.other.port != port {
		return nil
	}
	if t.other.folder == "" {
		return fmt.Errorf("another server has its web page on port %d; stop it there first", port)
	}
	return fmt.Errorf("another server, in %s, has its web page on port %d; stop it first: workspace-server stop -dir \"%s\"",
		t.other.folder, port, t.other.folder)
}

// makeWay stops the running server t for the one that start runs.
func makeWay(d deps, t target) error {
	fmt.Fprintln(d.stdout, "Stopping the running server…")
	if stopServer(d, t) {
		return errors.New("the running server did not stop; close its window, or run \"workspace-server stop\", and try again")
	}
	return nil
}

// startInBackground registers this program file to start at login on a server
// folder, runs it now (restarting a running server so that this file is the
// one that runs), and lists it among the installed programs on Windows. The
// folder is the one -dir names, where it makes a server when there is none, or
// else the one the computer's own server has now; with neither, the page asks
// for one.
func startInBackground(d deps, o options) int {
	// First: the installed server keeps running and autostart stays as it is.
	if d.version == devVersion {
		return fail(d, errDevStart)
	}
	binary, err := d.binaryPath()
	if err != nil {
		return fail(d, err)
	}
	own, wss := locate(d, ""), ""
	stop := []target{}
	if own.up {
		stop = append(stop, own) // the computer has one of these: it makes way
	}
	if o.dir == "" {
		wss = own.wss
	} else if wss, err = d.prepareFolder(o.dir); err != nil {
		return fail(d, err)
	}
	if wss != "" {
		if r, ok := d.find(wss); ok && !(own.up && r.port == own.port) {
			stop = append(stop, target{wss: wss, up: true, port: r.port}) // start -dir on that folder
		}
	}
	port := savedHTTPPort(wss, d.stderr)
	if own.other != nil && !sameFolder(own.other.folder, wss) {
		if err := portTaken(own, port); err != nil {
			return fail(d, err)
		}
	}
	for _, t := range stop {
		if err := makeWay(d, t); err != nil {
			return fail(d, err)
		}
	}
	if err := d.install(binary, wss, port); err != nil {
		return fail(d, err)
	}
	if err := d.registerEntry(binary, d.version); err != nil {
		fmt.Fprintf(d.stderr, "workspace-server: warning: %v\n", err)
	}
	// Not only on port: a server whose folder does not open shows why on the
	// default one.
	up := false
	for deadline := time.Now().Add(d.pageWait); ; time.Sleep(250 * time.Millisecond) {
		var r running
		if r, up = d.find(wss); up {
			port = r.port
			break
		}
		if time.Now().After(deadline) {
			break
		}
	}
	switch {
	case o.open:
		showPage(d, port, 0, "Opened the web page: ", "Open the web page: ")
	case !up:
		sayStarting(d, port)
	case wss == "":
		fmt.Fprintf(d.stdout, "Choose the server folder on the web page: %s\n", autostart.PageURL(port))
	default:
		fmt.Fprintf(d.stdout, "The web page: %s\n", autostart.PageURL(port))
	}
	return 0
}

// prepareFolder makes sure that the folder dir holds a server, a new one
// when there is none, and returns its WSSData folder. A server started at
// login makes none itself.
func prepareFolder(dir string) (string, error) {
	wss := wssDir(dir)
	if hasServer(wss) {
		return wss, nil
	}
	if err := os.MkdirAll(filepath.Dir(wss), 0o700); err != nil {
		return "", fmt.Errorf("create the server folder: %w", err)
	}
	if _, err := createServer(dir, wss, newConfig()); err != nil {
		return "", err
	}
	return wss, nil
}

// stopServer asks the server t to stop, and stops the computer's own through
// the OS when it does not answer. It reports whether a server still runs
// afterwards. The autostart entry stays.
func stopServer(d deps, t target) (stillRunning bool) {
	if t.up {
		if err := d.requestStop(t.port); err != nil {
			fmt.Fprintf(d.stderr, "workspace-server: %v\n", err)
		}
		if d.waitStopped(t.port, t.wss, stopWait) {
			return false
		}
	}
	if t.main {
		// Also for one the search did not find.
		d.osStop()
	}
	// The OS ends a server asynchronously: wait until the folder is free.
	return !d.waitStopped(t.port, t.wss, stopWait)
}

func stopCommand(d deps, dir string) int {
	t := locate(d, dir)
	if stopServer(d, t) {
		return fail(d, errors.New("the server is still running; close its window and try again"))
	}
	said := "Nothing to stop: the server is not running."
	if t.up {
		said = "Stopped the server."
	}
	if t.main && t.login {
		said += " It starts at the next login; its web page turns that off."
	}
	fmt.Fprintln(d.stdout, said)
	if !t.up && t.main {
		describeOther(d, t, "stop")
	}
	return 0
}

// describeOther says how to name a server that a command without -dir did
// not find: the one that answers on the default port but was started with
// -dir, or one that may run on another port.
func describeOther(d deps, t target, command string) {
	switch {
	case t.other != nil && t.other.folder != "":
		fmt.Fprintf(d.stdout, "Another server runs on %s; for that one: workspace-server %s -dir \"%s\"\n", t.other.folder, command, t.other.folder)
	case t.wss == "":
		fmt.Fprintf(d.stdout, "If a server runs on another port, name its folder: workspace-server %s -dir <folder>\n", command)
	}
}

// readLine reads one line of in, or gives up when ctx is done, as when the
// console window is closed under the question: a read would block on and
// keep the process alive until the system ends it.
func readLine(ctx context.Context, in *bufio.Reader) (string, bool) {
	got := make(chan string, 1)
	go func() {
		line, _ := in.ReadString('\n')
		got <- line
	}()
	select {
	case line := <-got:
		return line, true
	case <-ctx.Done():
		return "", false
	}
}

// pressEnter keeps a console window that closes with this program open until
// the user has read it.
func pressEnter(ctx context.Context, d deps, in *bufio.Reader) {
	if ctx.Err() != nil {
		return
	}
	fmt.Fprint(d.stdout, "Press Enter to close this window.")
	readLine(ctx, in)
}

func deleteCommand(ctx context.Context, d deps, o options) int {
	in := bufio.NewReader(d.stdin)
	if o.pause {
		// The Windows uninstaller's window closes when this exits; keep it
		// open on every outcome, a refusal or a failure most of all.
		defer pressEnter(ctx, d, in)
	}
	t := locate(d, o.dir)
	err := error(nil)
	if t.main && d.version == devVersion {
		err = errDevDelete
	} else if t.wss != "" {
		err = checkDev(d.version, t.wss)
	}
	if err != nil {
		fmt.Fprintln(d.stdout, "Nothing was deleted.")
		return fail(d, err)
	}
	if !o.yes && !d.isTerminal() {
		fmt.Fprintln(d.stderr, "workspace-server: delete asks for confirmation; run it in a terminal, or add -yes")
		return 2
	}
	exe := ""
	if t.main {
		if exe, err = d.binaryPath(); err != nil {
			fmt.Fprintf(d.stderr, "workspace-server: warning: %v\n", err)
		}
	}
	if !describeDeletion(d, t, exe) {
		return 0
	}
	if !o.yes {
		fmt.Fprint(d.stdout, "Delete all of this? [y/N] ")
		answer, ok := readLine(ctx, in)
		if !ok {
			fmt.Fprintln(d.stdout)
		}
		if a := strings.ToLower(strings.TrimSpace(answer)); !ok || a != "y" && a != "yes" {
			fmt.Fprintln(d.stdout, "Nothing was deleted.")
			return 1
		}
	}
	hasFiles := t.wss != "" && hasServer(t.wss)
	if stopServer(d, t) {
		return fail(d, errors.New("the server is still running; nothing was deleted. Close its window and try again"))
	}
	if t.main {
		if _, err := d.uninstall(); err != nil {
			return fail(d, fmt.Errorf("%w; nothing was deleted", err))
		}
	}

	failed := false
	step := func(what string, err error) {
		if err != nil {
			failed = true
			fmt.Fprintf(d.stderr, "workspace-server: %s: %v\n", what, err)
		}
	}
	if hasFiles {
		step("delete the server in "+t.wss, d.removeServer(t.wss))
	}
	if t.main {
		step("remove the program from the list of installed programs", d.unregisterEntry())
		if exe != "" {
			if err := d.removeProgram(exe); err != nil {
				step("could not delete the program file "+exe+"; delete it by hand", err)
			}
		}
	}
	if failed {
		fmt.Fprintln(d.stdout, "Some of it could not be deleted; see above.")
	} else {
		fmt.Fprintln(d.stdout, "Deleted.")
	}
	if failed {
		return 1
	}
	return 0
}

// describeDeletion prints what delete removes, and reports false when
// there is nothing at all: a folder without a server that is not the
// computer's own. The numbers are best effort.
func describeDeletion(d deps, t target, exe string) bool {
	found := t.wss != "" && hasServer(t.wss)
	switch {
	case t.wss == "":
		fmt.Fprintln(d.stdout, "The server's folder is not known, so its data stays where it is.")
		describeOther(d, t, "delete")
	case !found:
		fmt.Fprintf(d.stdout, "Nothing to delete in %s: it holds no server.\n", t.wss)
		if !t.main {
			return false
		}
	}
	fmt.Fprintln(d.stdout, "This deletes:")
	if found {
		fmt.Fprintf(d.stdout, "  the server folder: %s\n", t.wss)
		apps, _ := listAppData(t.wss)
		fmt.Fprintf(d.stdout, "  the apps' data: %s, %s in files\n",
			plural(len(apps), "app", "apps"), byteCount(treeSize(filepath.Join(t.wss, storeDir))))
		fmt.Fprintf(d.stdout, "  %s\n", plural(countDevices(t.wss), "paired device", "paired devices"))
	}
	if t.main {
		if exe != "" {
			fmt.Fprintf(d.stdout, "  the program file: %s\n", exe)
		}
		fmt.Fprintln(d.stdout, "  autostart at login")
	}
	if found {
		fmt.Fprintln(d.stdout, "Every device will have to pair again.")
	}
	return true
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func byteCount(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return plural(int(n), "byte", "bytes")
}

// treeSize sums the regular files below dir.
func treeSize(dir string) int64 {
	var total int64
	_ = filepath.WalkDir(dir, func(_ string, e fs.DirEntry, err error) error {
		if err == nil && e.Type().IsRegular() {
			if fi, err := e.Info(); err == nil {
				total += fi.Size()
			}
		}
		return nil
	})
	return total
}
