package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/FLighter7/workspace-server/internal/autostart"
	"github.com/FLighter7/workspace-server/internal/program"
)

// version is overridden at build time with -ldflags "-X main.version=<v>".
var version = "dev"

const usage = `usage: workspace-server
       workspace-server start [-dir <dir>] [-http <port>] [-udp <port>] [-open]
       workspace-server start -background [-dir <dir>] [-open]
       workspace-server stop [-dir <dir>]
       workspace-server delete [-dir <dir>] [-yes]
       workspace-server version

commands:
  (none)   run the server without a window and open its web page, as opening
           the program file does; if a server already runs, open its page
  start    run the server in this terminal, which ends with it; a server that
           already runs on the folder is stopped first
  stop     stop the server; nothing is deleted, and it still starts at the
           next login if it did (the web page turns that on and off)
  delete   stop the server, stop starting it at login, and delete its folder
           and the program file, after asking
  version  print the version

flags:
  -dir <dir>     the server folder: everything of the server is in its WSSData
                 folder. start makes a new server where there is none. Without
                 it, every command takes the server that runs or the one that
                 starts at login; with neither, the web page asks for the
                 folder. A server started with -dir is a separate one: it
                 never starts at login, unless -background makes it the one
                 that does.
  -http <port>   the port of the web page on 127.0.0.1, for this run only
  -udp <port>    the port devices connect to, for this run only
  -open          open the web page in the browser
  -background    run in the background, and start at every login
  -yes           delete without asking

The program also runs itself with start -login (at login), start -opened (when
its file is opened) and delete -pause (from Windows' list of programs).
`

func main() {
	// SIGHUP: closing a terminal window (macOS Terminal asks first) ends the
	// server gracefully instead of killing it. Windows never delivers it.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	// A second signal while the server stops ends the process at once.
	go func() {
		<-ctx.Done()
		stop()
	}()
	code := run(ctx, os.Args[1:], realDeps())
	stop()
	os.Exit(code)
}

// serveFunc runs the server until ctx is cancelled; runServer is the real
// one.
type serveFunc func(ctx context.Context, opts serverOptions, logw io.Writer) error

// deps is everything the commands touch outside the process, so that tests
// can stand in for it.
type deps struct {
	version string // the build's; devVersion for a development build

	serve       serveFunc
	find        func(wss string) (running, bool)
	requestStop func(port int) error
	waitStopped func(port int, wss string, timeout time.Duration) bool

	readEntry func() (*autostart.Entry, error)
	loginDir  func(dir string) string
	install   func(binary, dir string, httpPort int) error
	uninstall func() (removed bool, err error)
	osStop    func() // ends the server the system started; best effort
	// launch runs the program file exe in the background as opening it does,
	// and returns the port of its page once that answers; see launchOpened.
	launch   func(exe string) (httpPort int, err error)
	openPage func(httpPort int, wait time.Duration) (answered, opened bool)

	registerEntry   func(exe, version string) error
	unregisterEntry func() error
	removeProgram   func(path string) error
	prepareFolder   func(dir string) (wss string, err error)
	removeServer    func(wss string) error

	binaryPath    func() (string, error)
	detachConsole func()
	hideConsole   func() (show func()) // see hideConsole

	stdin          io.Reader
	isTerminal     func() bool
	stdout, stderr io.Writer

	// pageWait is how long start -background waits for the page of the server
	// it has just started.
	pageWait time.Duration
}

func realDeps() deps {
	return deps{
		version:         version,
		serve:           runServer,
		find:            findServer,
		requestStop:     requestStop,
		waitStopped:     waitStopped,
		readEntry:       autostart.Read,
		loginDir:        autostart.LoginDir,
		install:         autostart.Install,
		uninstall:       autostart.Uninstall,
		osStop:          autostart.Stop,
		launch:          launchOpened,
		openPage:        autostart.OpenPage,
		registerEntry:   program.Register,
		unregisterEntry: program.Unregister,
		removeProgram:   program.Remove,
		prepareFolder:   prepareFolder,
		removeServer:    removeServer,
		binaryPath:      autostart.BinaryPath,
		detachConsole:   detachConsole,
		hideConsole:     hideConsole,
		stdin:           os.Stdin,
		isTerminal:      stdinIsTerminal,
		stdout:          os.Stdout,
		stderr:          os.Stderr,
		pageWait:        startPageWait,
	}
}

// absDir makes the folder a -dir flag names absolute and clean, so that it
// compares equal to the paths the server and the page derive from it; ""
// stays "".
func absDir(dir string) (string, error) {
	if dir == "" {
		return "", nil
	}
	return filepath.Abs(dir)
}

// run dispatches a command and returns the process exit code: 0 success, 1
// failure, 2 a usage error.
func run(ctx context.Context, args []string, d deps) int {
	cmd := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	switch cmd {
	case "", "start", "stop", "delete":
		o, err := parseFlags(cmd, args, d.stderr)
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		if err != nil {
			return 2
		}
		if o.dir, err = absDir(o.dir); err != nil {
			return fail(d, err)
		}
		switch {
		case cmd == "":
			return openProgram(ctx, d)
		case cmd == "stop":
			return stopCommand(d, o.dir)
		case cmd == "delete":
			return deleteCommand(ctx, d, o)
		case o.login:
			return serveAtLogin(ctx, d, o)
		case o.opened:
			return serveOpened(ctx, d)
		case o.background:
			return startInBackground(d, o)
		}
		return startHere(ctx, d, o)
	case "version":
		fmt.Fprintf(d.stdout, "workspace-server %s\n", version)
		return 0
	default:
		fmt.Fprint(d.stderr, usage)
		return 2
	}
}

// fail prints err and returns exit code 1.
func fail(d deps, err error) int {
	fmt.Fprintf(d.stderr, "workspace-server: %v\n", err)
	return 1
}

// options are the flags of a command; "" and 0 mean that one was not given.
type options struct {
	dir        string
	http, udp  int
	open       bool
	background bool
	login      bool // the system starts the server, at login
	opened     bool // the program file was opened; see launchOpened
	yes, pause bool
}

// parseFlags parses the flags of cmd, of which the program without a command
// takes none. On an error it has printed the error and the usage to stderr;
// on -h the usage alone, and the error is flag.ErrHelp.
func parseFlags(cmd string, args []string, stderr io.Writer) (options, error) {
	var o options
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage) }
	if cmd != "" {
		fs.StringVar(&o.dir, "dir", "", "")
	}
	switch cmd {
	case "start":
		fs.IntVar(&o.http, "http", 0, "")
		fs.IntVar(&o.udp, "udp", 0, "")
		fs.BoolVar(&o.open, "open", false, "")
		fs.BoolVar(&o.background, "background", false, "")
		fs.BoolVar(&o.login, "login", false, "")
		fs.BoolVar(&o.opened, "opened", false, "")
	case "delete":
		fs.BoolVar(&o.yes, "yes", false, "")
		fs.BoolVar(&o.pause, "pause", false, "")
	}
	err := fs.Parse(args) // prints its own errors
	if err != nil {
		return options{}, err
	}
	switch {
	case fs.NArg() > 0:
		err = fmt.Errorf("unexpected argument %q", fs.Arg(0))
	case o.background && (o.http != 0 || o.udp != 0):
		err = errors.New("-http and -udp are for one run, and -background is for every login: change the ports on the web page instead")
	default:
		return o, nil
	}
	fmt.Fprintf(stderr, "%v\n", err)
	fs.Usage()
	return options{}, err
}
