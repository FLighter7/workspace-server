package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/FLighter7/workspace-server/internal/autostart"
)

// stopWait is how long start, stop and delete wait for a server to go after
// asking it to stop.
const stopWait = 10 * time.Second

// startPageWait is how long start waits for the page of the server it has
// just started. The first start of a new, unsigned program file can be slow
// while the system checks it (seen once on macOS: over 10 s).
const startPageWait = time.Minute

// showPage opens the page on port, waiting up to wait for it, and tells the
// user what happened. done prefixes the line when the browser opened it,
// open when it did not.
func showPage(d deps, port int, wait time.Duration, done, open string) {
	url := autostart.PageURL(port)
	switch answered, opened := d.openPage(port, wait); {
	case !answered:
		fmt.Fprintf(d.stdout, "The server is still starting; open %s in a moment.\n", url)
	case opened:
		fmt.Fprintf(d.stdout, "%s%s\n", done, url)
	default:
		fmt.Fprintf(d.stdout, "%s%s\n", open, url)
	}
}

// target is the server a command means.
type target struct {
	wss  string // its WSSData folder; "" when it is not known
	main bool   // the computer's own server, which autostart and the program file belong to
	up   bool   // its page answers, on port
	port int
	// other is a server that is not the computer's own but answers on the
	// default port, when the computer's own was meant and does not answer.
	other *running
}

// locate finds the server a command means: the one of the folder dir, or,
// when dir is "", the computer's own. That one's folder is in the autostart
// entry, the only place on the computer that keeps it; a server started by
// hand is found on the default port of the page.
func locate(d deps, dir string) target {
	entry, err := d.readEntry()
	if err != nil {
		fmt.Fprintf(d.stderr, "workspace-server: warning: %v\n", err)
	}
	entryWSS := ""
	if entry != nil && entry.Dir != "" {
		entryWSS = wssDir(entry.Dir)
	}
	t := target{main: dir == "", wss: entryWSS}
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

// interactive is what opening the program file does: it runs the server in
// this console and opens its page, or, when a server already runs, opens
// that one's page and exits. Without -dir any server that answers counts:
// they run one at a time.
func interactive(ctx context.Context, d deps, opts serverOptions) int {
	runs := func() (int, bool) {
		t := locate(d, opts.Dir)
		if t.other != nil {
			return t.other.port, true
		}
		return t.port, t.up
	}
	if port, ok := runs(); ok {
		alreadyRunning(d, port)
		return 0
	}
	opts.OnReady = func(port int) {
		showPage(d, port, autostart.PageWait, "Opened the web page: ", "Open the web page: ")
	}
	err := d.serve(ctx, opts, d.stderr)
	if errors.Is(err, errAlreadyRunning) || errors.Is(err, errPageBusy) {
		// A server the search missed holds the folder or the port: one that
		// was still starting, or one on a port config.json does not name.
		deadline := time.Now().Add(d.retryFor)
		for {
			if port, ok := runs(); ok {
				alreadyRunning(d, port)
				return 0
			}
			if time.Now().After(deadline) {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	if err != nil {
		return fail(d, err)
	}
	return 0
}

func alreadyRunning(d deps, port int) {
	showPage(d, port, autostart.PageWait, "workspace-server is already running; opened ", "workspace-server is already running; open ")
}

// start registers this program file to start at login on a server folder,
// runs it now (restarting a running server so that this file is the one that
// runs), lists it among the installed programs on Windows, and opens the
// page. The folder is dir, where it makes a server when there is none, or
// else the one the computer's own server has now; with neither, the page
// asks for one.
func start(d deps, dir string) int {
	// First: the installed server keeps running and autostart stays as it is.
	if d.version == devVersion {
		return fail(d, errDevStart)
	}
	binary, err := d.binaryPath()
	if err != nil {
		return fail(d, err)
	}
	t := locate(d, "")
	wss := t.wss
	if dir != "" {
		if wss, err = d.prepareFolder(dir); err != nil {
			return fail(d, err)
		}
	}
	port := savedHTTPPort(wss, d.stderr)
	if t.other != nil && t.other.port == port && !sameFolder(t.other.folder, wss) {
		return fail(d, fmt.Errorf("another server, in %s, has its web page on port %d; stop it first: workspace-server stop -dir \"%s\"",
			t.other.folder, port, t.other.folder))
	}
	stop := []target{}
	if t.up {
		stop = append(stop, t)
	}
	if wss != "" {
		if side, ok := d.find(wss); ok && !(t.up && side.port == t.port) {
			stop = append(stop, target{wss: wss, up: true, port: side.port}) // run -dir on that folder
		}
	}
	for _, old := range stop {
		fmt.Fprintln(d.stdout, "Stopping the running server…")
		if err := d.requestStop(old.port); err != nil {
			fmt.Fprintf(d.stderr, "workspace-server: %v\n", err)
		}
		if d.waitStopped(old.port, old.wss, stopWait) {
			continue
		}
		if old.main {
			// As stop does: through the OS, for a server that does not answer.
			if _, err := d.uninstall(); err != nil {
				fmt.Fprintf(d.stderr, "workspace-server: %v\n", err)
			}
		}
		if !d.waitStopped(old.port, old.wss, stopWait) {
			return fail(d, errors.New("the running server did not stop; close its window, or run \"workspace-server stop\", and try again"))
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
	for deadline := time.Now().Add(d.pageWait); ; time.Sleep(250 * time.Millisecond) {
		if r, ok := d.find(wss); ok {
			port = r.port
			break
		}
		if time.Now().After(deadline) {
			break
		}
	}
	showPage(d, port, 0, "Opened the web page: ", "Open the web page: ")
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

// stopServer asks the server t to stop and, for the computer's own, removes
// autostart, which also stops through the OS a server that did not answer. It
// reports whether autostart was there, and whether a server still runs
// afterwards.
func stopServer(d deps, t target) (wasRegistered, stillRunning bool, err error) {
	if t.up {
		if err := d.requestStop(t.port); err != nil {
			fmt.Fprintf(d.stderr, "workspace-server: %v\n", err)
		}
		d.waitStopped(t.port, t.wss, stopWait)
	}
	if t.main {
		if wasRegistered, err = d.uninstall(); err != nil {
			return wasRegistered, false, err
		}
	}
	// The OS-level stop of Uninstall ends a server asynchronously, and it
	// may stop one the search did not find: wait until the folder is free.
	return wasRegistered, !d.waitStopped(t.port, t.wss, stopWait), nil
}

func stopCommand(d deps, dir string) int {
	t := locate(d, dir)
	registered, still, err := stopServer(d, t)
	if err != nil {
		return fail(d, err)
	}
	if still {
		return fail(d, errors.New("the server is still running; close its window and try again"))
	}
	switch {
	case !t.main && t.up:
		fmt.Fprintln(d.stdout, "Stopped the server.")
	case !t.main:
		fmt.Fprintln(d.stdout, "Nothing to stop: the server is not running.")
	case t.up && registered:
		fmt.Fprintln(d.stdout, "Stopped the server and removed autostart.")
	case t.up:
		fmt.Fprintln(d.stdout, "Stopped the server; autostart was not installed.")
	case registered:
		fmt.Fprintln(d.stdout, "Removed autostart; the server was not running.")
	default:
		fmt.Fprintln(d.stdout, "Nothing to stop: the server is not running and autostart is not installed.")
	}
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

func deleteCommand(ctx context.Context, d deps, o controlOptions) int {
	in := bufio.NewReader(d.stdin)
	if o.pause {
		// The Windows uninstaller's window closes when this exits; keep it
		// open on every outcome, a refusal or a failure most of all.
		defer func() {
			if ctx.Err() != nil {
				return
			}
			fmt.Fprint(d.stdout, "Press Enter to close this window.")
			readLine(ctx, in)
		}()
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
		fmt.Fprintln(d.stderr, "workspace-server: delete asks for confirmation; run it in a terminal, or add --yes")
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
	_, still, err := stopServer(d, t)
	if err != nil {
		return fail(d, fmt.Errorf("%w; nothing was deleted", err))
	}
	if still {
		return fail(d, errors.New("the server is still running; nothing was deleted. Close its window and try again"))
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
