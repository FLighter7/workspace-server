package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/FLighter7/workspace-server/internal/autostart"
	"github.com/FLighter7/workspace-server/internal/config"
	"github.com/FLighter7/workspace-server/internal/program"
)

// errAlreadyRunning matches the error runServer returns when another server
// uses the folder.
var errAlreadyRunning = errors.New("another workspace-server is already running")

// alreadyRunningError says which folder is in use; errors.Is matches it to
// errAlreadyRunning.
type alreadyRunningError struct{ wss string }

func (e alreadyRunningError) Error() string {
	return "another workspace-server is already using " + e.wss
}

func (e alreadyRunningError) Is(target error) bool { return target == errAlreadyRunning }

// errPageBusy matches the error runServer returns when it has no folder and
// the port of the page that would ask for one is taken.
var errPageBusy = errors.New("the web page's port is taken")

// actionKind is what the program does when a spell (see runner) ends.
type actionKind int

const (
	actStop         actionKind = iota // exit; a signal or a stop request
	actReset                          // forget identity, apps, devices and data; serve again
	actChangeFolder                   // open, make or move to another folder; serve again
	actOpenWanted                     // the folder that could not be opened may open now
	actDeleteServer                   // exit and remove the server from the machine
	actAgain                          // go on with what the runner holds now
)

// action is the request that ended a spell.
type action struct {
	kind   actionKind
	change *folderChange // actChangeFolder
}

// folderAction is what the user chose to do with a folder.
type folderAction string

const (
	folderOpen folderAction = "open" // open the server it holds
	folderNew  folderAction = "new"  // make a new server there
	folderMove folderAction = "move" // move the open server there
)

// folderChange is a change of the server's folder the page asked for.
type folderChange struct {
	path    string  // the folder, as the user chose it
	verdict verdict // what the user was shown
	how     folderAction
	cfg     config.Config // folderNew: the new server's settings
	// ln is the port the page moves to, bound already, so that the browser
	// that goes there waits for an answer instead of failing. nil when the
	// page stays on its port.
	ln net.Listener
}

// The removals of a server that deletes itself, and what they and autostart
// need; tests replace them.
var (
	removeServerFn      = removeServer
	copyServerFn        = copyServer
	unregisterEntry     = program.Unregister
	removeProgram       = program.Remove
	unregisterAutostart = autostart.Unregister
	readAutostart       = autostart.Read
	setAutostartDir     = autostart.SetDir
	enableAutostart     = autostart.Enable
	disableAutostart    = autostart.Disable
	autostartSupported  = autostart.Supported
	binaryPath          = autostart.BinaryPath
	// resetSignals gives SIGINT, SIGTERM and SIGHUP back their default
	// action: launchctl bootout, in Unregister, ends the agent it unloads
	// with SIGTERM, and that may be this very process, which main's
	// signal.NotifyContext would otherwise catch and ignore until launchd
	// kills it.
	resetSignals = func() { signal.Reset(os.Interrupt, syscall.SIGTERM, syscall.SIGHUP) }
)

// The retries, variables for tests: of a restart that cannot start, of the
// first start on a folder just changed to, of the folder a server without one
// waits for, and of a folder another server holds as the program starts.
var (
	restartRetryEvery = 2 * time.Second
	restartRetryFor   = time.Minute
	changeRetryFor    = 6 * time.Second
	openRetryEvery    = 30 * time.Second
	lockRetryEvery    = 200 * time.Millisecond
	lockRetryFor      = stopWait
	// beforeRestart runs before each in-process restart.
	beforeRestart = func() {}
)

// redirectFor is how long a port the browser may be on, that a failed change
// took for the page or that the page left without the user's doing, sends it to
// where the page is.
const redirectFor = time.Minute

// heldFolder is a WSSData folder this process runs on: it holds the lock and
// writes the log.
type heldFolder struct {
	wss     string
	log     *logFile
	unlock  func()
	lockErr error // nothing keeps a second server off the folder; nil when locked
}

// holdFolder locks the WSSData folder wss, whose settings folder exists, and
// opens its log. A folder another process has locked is an
// alreadyRunningError; one on a file system without locks is held without
// one.
func holdFolder(wss string) (*heldFolder, error) {
	// Before anything in the folder is touched, the log included.
	unlock, lockErr := lockFolder(wss)
	if errors.Is(lockErr, errLocked) {
		return nil, alreadyRunningError{wss}
	}
	if lockErr != nil {
		unlock = func() {}
	}
	f, err := openLogFile(settingsPath(wss, logName), maxLogBytes, logKeepBytes)
	if err != nil {
		unlock()
		return nil, fmt.Errorf("open the log: %w", err)
	}
	return &heldFolder{wss: wss, log: f, unlock: unlock, lockErr: lockErr}, nil
}

func (h *heldFolder) release() {
	_ = h.log.Close()
	h.unlock()
}

// trial is a change of the folder whose server has not started yet. Until it
// has, the former folder stays held and whole, and the change can be undone.
type trial struct {
	prev  *heldFolder  // the former folder; nil when there was none
	undo  func()       // takes back what the change made in the new folder
	moved bool         // the server was copied from prev, which goes once the copy runs
	ln    net.Listener // see folderChange
}

// runner runs the program from start to exit, in spells: one of serveOnce on
// the open folder, or, without one, one of choose, the page that asks for a
// folder. What ends a spell decides on the next. The open folder's path is
// kept only here, in memory, and in the autostart entry of the computer's own
// server; without that entry a program started by hand asks again.
type runner struct {
	opts   serverOptions
	main   bool // see serverOptions.main
	logger *log.Logger
	sink   *logSink

	held      *heldFolder // the open folder; nil without one
	trial     *trial      // the change that led to held, until its server runs
	wanted    string      // without an open folder: the one to open once it can be
	wantedErr string      // why it does not open
	lastErr   string      // why the last change, reset or restart failed, for the page
	ready     func(httpPort int)
	pagePort  int                         // where the page was last; 0 before the first spell
	left      int                         // the port of the page that waited for the folder that opens now; 0 for none
	back      net.Listener                // the port of a failed change, to send the browser back from
	redirect  atomic.Pointer[http.Server] // serves back
}

// runServer runs the program until ctx is cancelled or the web page asks it
// to stop, and returns nil. With opts.Dir it opens that folder, and makes a
// server there when there is none; without, or when the folder of the
// autostart entry cannot be opened, the page asks for one. A reset or a
// change of the folder goes on in this process. It ends by removing the server
// if that was asked, once the files are closed. Logs go to logw and to
// server.log in the open folder. An error means that the server could not
// start; another server using the folder is errAlreadyRunning.
func runServer(ctx context.Context, opts serverOptions, logw io.Writer) error {
	if logw == nil {
		logw = io.Discard
	}
	sink := &logSink{out: logw}
	r := &runner{
		opts: opts, main: opts.main(), ready: opts.OnReady,
		sink: sink, logger: log.New(sink, "", log.LstdFlags),
	}
	// The registries report the few errors they cannot return through the
	// standard logger.
	prevOut, prevFlags, prevPrefix := log.Writer(), log.Flags(), log.Prefix()
	log.SetOutput(sink)
	log.SetFlags(log.LstdFlags)
	log.SetPrefix("")
	defer func() {
		log.SetOutput(prevOut)
		log.SetFlags(prevFlags)
		log.SetPrefix(prevPrefix)
	}()

	act, err := r.run(ctx)
	wss := r.wss()
	r.letGo()
	r.stopRedirect()
	if r.back != nil {
		_ = r.back.Close()
	}
	if err != nil {
		return err
	}
	exit(act, wss, r.main, logw)
	return nil
}

// wss returns the open WSSData folder, "" without one.
func (r *runner) wss() string {
	if r.held == nil {
		return ""
	}
	return r.held.wss
}

// hold makes h the open folder; the log goes there from now on.
func (r *runner) hold(h *heldFolder) {
	r.held = h
	r.sink.setFile(h.log)
	r.logger.Printf("workspace-server %s; the server folder is %s", version, h.wss)
	if h.lockErr != nil {
		r.logger.Printf("%v; nothing keeps a second server off the folder", h.lockErr)
	}
}

// letGo closes the open folder, if there is one.
func (r *runner) letGo() {
	if r.held == nil {
		return
	}
	r.sink.setFile(nil)
	r.held.release()
	r.held = nil
}

// run runs the spells until one ends with an action that is not the
// runner's, and returns it.
func (r *runner) run(ctx context.Context) (action, error) {
	if r.opts.Dir != "" {
		if err := r.openFirst(ctx, r.opts.Dir); err != nil {
			if !r.waits() {
				return action{}, err
			}
			r.waitFor(r.opts.Dir, err)
		}
	}
	for restart := false; ; restart = true {
		act, err := r.spell(ctx, restart)
		if err != nil {
			return action{}, err
		}
		if act.kind != actChangeFolder && act.change != nil && act.change.ln != nil {
			_ = act.change.ln.Close()
		}
		switch act.kind {
		case actReset:
			r.reset()
		case actChangeFolder:
			r.change(act.change)
		case actOpenWanted:
			if err := r.open(r.wanted); err != nil {
				r.waitFor(r.wanted, err)
			} else {
				r.left = r.pagePort
			}
		case actAgain:
		default:
			return act, nil
		}
		if ctx.Err() != nil { // a signal arrived in between
			if r.trial != nil {
				r.goBack(errors.New("the server was stopped"))
			}
			return action{kind: actStop}, nil
		}
	}
}

// waits reports whether the program stays up without a folder, its page
// asking for one, when a folder cannot be opened: every server but one whose
// folder the user named in the command.
func (r *runner) waits() bool { return !r.opts.named() }

// openFirst opens the folder dir the program starts with. One that another
// server holds is tried again for a few seconds, unless the user named it: a
// server just stopped closes its page first and lets go of its folder last,
// up to 5 s later while a browser still holds a connection, so a program
// started right after would find it taken.
func (r *runner) openFirst(ctx context.Context, dir string) error {
	err := r.open(dir)
	for end := time.Now().Add(lockRetryFor); r.waits() && errors.Is(err, errAlreadyRunning) && time.Now().Before(end); {
		select {
		case <-ctx.Done():
			return err
		case <-time.After(lockRetryEvery):
		}
		err = r.open(dir)
	}
	return err
}

// waitFor goes on without a folder, trying dir again until it opens.
func (r *runner) waitFor(dir string, err error) {
	r.letGo()
	r.wanted, r.wantedErr = dir, err.Error()
	r.logger.Printf("%v; the web page asks for a folder, and %s is tried again every %s", err, dir, openRetryEvery)
}

// open opens the folder dir: its server, or, when the user named the folder
// in the command, a new one when it holds none. A folder of the autostart
// entry without a server means a disk that is not there yet, or a server that
// is gone, and an empty one in its place would look like lost data.
func (r *runner) open(dir string) error {
	wss := wssDir(dir)
	if err := checkDev(version, wss); err != nil {
		return err
	}
	if !hasServer(wss) {
		if !r.opts.named() || dir == r.wanted {
			return noServerError(wss)
		}
		if err := os.MkdirAll(filepath.Dir(wss), 0o700); err != nil {
			return fmt.Errorf("create the server folder: %w", err)
		}
		if _, err := createServer(dir, wss, newConfig()); err != nil {
			return err
		}
	}
	// A settings folder is there: hasServer found a file in it.
	h, err := holdFolder(wss)
	if err != nil {
		return err
	}
	r.hold(h)
	return nil
}

// noServerError says why the WSSData folder wss, known to have held a
// server, has none to open.
func noServerError(wss string) error {
	if !exists(wss) {
		return fmt.Errorf("the server folder %s is not there: its disk may not be connected", wss)
	}
	return fmt.Errorf("the folder %s holds no server", wss)
}

// startable returns why the server in wss would not start now, or nil when
// nothing speaks against it; the start itself may still fail. It changes
// nothing. pagePort is the port this program's page has already, 0 for none.
func startable(wss string, opts serverOptions, pagePort int) error {
	if !hasServer(wss) {
		return noServerError(wss)
	}
	if !lockFree(wss) {
		return alreadyRunningError{wss}
	}
	cfg := newConfig()
	if c, err := config.Read(settingsPath(wss, configFile)); err == nil {
		cfg = *c
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	eff := cfg.WithOverrides(opts.UDPPort, opts.HTTPPort)
	if eff.HTTPPort != pagePort {
		ln, err := listenHTTP(eff.HTTPPort)
		if err != nil {
			return fmt.Errorf("web page: %w", err)
		}
		_ = ln.Close()
	}
	// Enough to find another server on the port; the start binds the other
	// addresses too.
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: eff.UDPPort})
	if err != nil {
		return err
	}
	return c.Close()
}

// spell runs the server on the open folder, or the page that asks for one,
// until something ends it. A server that cannot start ends the program when
// it is the first spell on a folder the user named; otherwise it is retried
// for a while, and then the runner goes back to the folder it came from, or
// waits without one.
func (r *runner) spell(ctx context.Context, restart bool) (action, error) {
	if r.held == nil {
		return r.choose(ctx)
	}
	if restart {
		beforeRestart()
	}
	act, err := r.serve(ctx, r.lastErr)
	if err == nil {
		return act, nil
	}
	first := err
	if restart {
		if act, err = r.retry(ctx, first); err == nil {
			return act, nil
		}
	}
	// The log keeps it for a server started at login, which has no terminal.
	log.New(r.held.log, "", log.LstdFlags).Printf("cannot start: %v", err)
	switch {
	case r.trial != nil:
		r.goBack(first)
	case r.waits():
		r.waitFor(r.held.wss, err)
	default:
		return action{}, err
	}
	return action{kind: actAgain}, nil
}

// retry retries a restart that failed with err: the process lives on with the
// lock and the log, and only autostart would bring back a server that exited
// here, while a port taken in the gap, say, is often free again a moment
// later. The page shows why the first attempt failed once it is back. The
// action is actStop when ctx ends first; the error is the last one when the
// server never starts.
func (r *runner) retry(ctx context.Context, err error) (action, error) {
	wait := restartRetryFor
	if r.trial != nil {
		wait = changeRetryFor
	}
	r.logger.Printf("cannot start: %v; retrying every %s for %s", err, restartRetryEvery, wait)
	shown := "the server could not start again at first: " + err.Error()
	if r.lastErr != "" {
		shown = r.lastErr + "; " + shown
	}
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return action{kind: actAgain}, nil
		case <-time.After(restartRetryEvery):
		}
		var act action
		if act, err = r.serve(ctx, shown); err == nil {
			return act, nil
		}
	}
	return action{}, err
}

// serve is one run of serveOnce on the open folder.
func (r *runner) serve(ctx context.Context, lastErr string) (action, error) {
	var ln net.Listener
	if r.trial != nil {
		ln = r.trial.ln
	}
	act, ports, err := serveOnce(ctx, r.held.wss, r.opts, r.logger, spellInput{
		ln: ln, main: r.main, lastErr: lastErr, freePort: r.stopRedirect,
		started: func(s *server) {
			r.lastErr = ""
			if r.trial != nil {
				r.commit(s)
			}
			r.started(s.httpPort())
		},
	})
	if err != nil {
		return action{}, err
	}
	r.pagePort = ports.http
	// A port changed on the page outlives the restart, even where a flag
	// set it: newServer would otherwise apply the flag again.
	if r.opts.UDPPort != 0 {
		r.opts.UDPPort = ports.udp
	}
	if r.opts.HTTPPort != 0 {
		r.opts.HTTPPort = ports.http
	}
	return act, nil
}

// started runs once the page of a spell answers on port. A browser on the port
// of a change that failed, or on the one where the page waited for the folder,
// is sent there.
func (r *runner) started(port int) {
	r.pagePort = port
	if r.ready != nil {
		go r.ready(port)
		r.ready = nil
	}
	if r.left != 0 && r.left != port && r.back == nil {
		r.back, _ = listenHTTP(r.left)
	}
	r.left = 0
	if r.back != nil {
		srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, ErrorLog: log.New(io.Discard, "", 0),
			Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				w.Header().Set("Cache-Control", "no-store")
				http.Redirect(w, req, autostart.PageURL(port), http.StatusTemporaryRedirect)
			})}
		go srv.Serve(r.back)
		time.AfterFunc(redirectFor, func() { _ = srv.Close() })
		r.back = nil
		r.redirect.Store(srv)
	}
}

// stopRedirect lets go of the port that sends the browser on, which the next
// change may want to bind.
func (r *runner) stopRedirect() {
	if srv := r.redirect.Swap(nil); srv != nil {
		_ = srv.Close()
	}
}

func (r *runner) reset() {
	r.logger.Printf("resetting: the identity, the apps, the devices and the data in %s go; the settings stay", r.held.wss)
	if err := resetServer(r.held.wss); err != nil {
		r.lastErr = "reset: " + err.Error()
		r.logger.Printf("the reset failed: %v", err)
	}
}

// change does what the page asked with another folder, now that the server
// has stopped, and leaves the new folder held on trial. A failure changes
// nothing: the runner goes on with what it had.
func (r *runner) change(ch *folderChange) {
	t, h, err := r.prepare(ch)
	if err != nil {
		r.lastErr = "change the server folder to " + ch.path + ": " + err.Error()
		r.logger.Print(r.lastErr)
		r.back = ch.ln
		return
	}
	r.logger.Printf("the server folder changes to %s", h.wss)
	r.trial = t
	r.hold(h)
}

func (r *runner) prepare(ch *folderChange) (*trial, *heldFolder, error) {
	// The server has stopped since the page's request was checked, and the
	// folders may have changed again.
	c, err := checkFolder(r.wss(), ch.path)
	if err != nil {
		return nil, nil, err
	}
	if c.Verdict != ch.verdict {
		return nil, nil, fmt.Errorf("the folder changed after the change was asked (it was %q, it is %q now); nothing was changed", ch.verdict, c.Verdict)
	}
	t := &trial{prev: r.held, undo: func() {}, ln: ch.ln}
	switch ch.how {
	case folderNew:
		r.logger.Printf("making a new server in %s", c.WSS)
		t.undo, err = createServer(c.Path, c.WSS, ch.cfg)
	case folderMove:
		r.logger.Printf("moving the server from %s to %s", r.held.wss, c.WSS)
		t.moved = true
		t.undo, err = copyServerFn(r.held.wss, c.Path, c.WSS)
	}
	if err != nil {
		return nil, nil, err
	}
	h, err := holdFolder(c.WSS)
	if err != nil {
		t.undo()
		return nil, nil, err
	}
	return t, h, nil
}

// goBack undoes the change on trial, whose server could not start for err,
// and goes on with the former folder, or without one.
func (r *runner) goBack(err error) {
	t, failed := r.trial, r.held.wss
	r.trial = nil
	r.letGo()
	t.undo()
	if t.prev != nil {
		r.hold(t.prev)
	}
	r.lastErr = "the server in " + failed + " could not start: " + err.Error()
	r.logger.Print(r.lastErr)
	r.back = t.ln
}

// commit makes the change on trial final, now that its server s runs: the
// autostart entry of the computer's own server names the new folder, the
// former one is let go, and a moved server's old copy is deleted. Only then:
// until here a crash leaves the former server as it was.
func (r *runner) commit(s *server) {
	t := r.trial
	r.trial, r.wanted, r.wantedErr = nil, "", ""
	defer s.logf("the server folder is now %s", r.held.wss)
	if r.main {
		if err := setAutostartDir(r.held.wss); err != nil {
			s.addLastErr(fmt.Sprintf("at the next login the server opens its former folder, not %s: %v", r.held.wss, err))
		}
	}
	if t.prev == nil {
		return
	}
	t.prev.release()
	if !t.moved {
		return
	}
	if err := removeServerFn(t.prev.wss); err != nil {
		s.addLastErr(fmt.Sprintf("the server is in %s now, but its old copy in %s stays; delete that by hand and never open it: %v", r.held.wss, t.prev.wss, err))
		return
	}
	s.logf("the server moved from %s to %s", t.prev.wss, r.held.wss)
}

// exit deletes the server if act asks for it, after the files are closed: its
// folder wss, then (the computer's own server only) the program entry, the
// program file and autostart, which comes last because on some systems it
// ends the calling process. Each step runs even if an earlier one failed;
// failures go to logw, since the log file may be gone. Any other stop leaves
// everything as it is, the autostart entry included.
func exit(act action, wss string, main bool, logw io.Writer) {
	report := func(what string, err error) {
		if err != nil {
			fmt.Fprintf(logw, "workspace-server: %s: %v\n", what, err)
		}
	}
	if act.kind != actDeleteServer {
		return
	}
	report("delete the server folder", removeServerFn(wss))
	if !main {
		return
	}
	report("remove the program from the list of installed programs", unregisterEntry())
	if exe, err := binaryPath(); err != nil {
		report("find the program file", err)
	} else if err := removeProgram(exe); err != nil {
		fmt.Fprintf(logw, "workspace-server: could not delete the program file %s; delete it by hand: %v\n", exe, err)
	}
	resetSignals()
	report("remove autostart", unregisterAutostart())
}

// newConfig is the settings of a new server: this computer's name and the
// default ports.
func newConfig() config.Config {
	host, _ := os.Hostname()
	return config.Config{
		Name: defaultName(host), UDPPort: config.DefaultUDPPort, HTTPPort: defaultPagePort,
		Dev: version == devVersion,
	}
}

// chooserPort is the port of the page that asks for a folder: where the page
// was before, or else the one the program always starts on.
func (r *runner) chooserPort() int {
	return cmp.Or(r.opts.HTTPPort, r.pagePort, defaultPagePort)
}
