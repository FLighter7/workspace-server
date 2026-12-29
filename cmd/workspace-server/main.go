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

const usage = `usage: workspace-server [-dir <dir>] [-udp-port <n>] [-http-port <n>]
       workspace-server run [-dir <dir>] [-udp-port <n>] [-http-port <n>] [-background] [-login]
       workspace-server start [-dir <dir>]
       workspace-server stop [-dir <dir>]
       workspace-server delete [-dir <dir>] [--yes] [--pause]
       workspace-server version

commands:
  (none)   run the server here and open its web page, which asks for the
           server folder unless the server starts at login; if a server
           already runs, open its page (this is what opening the program
           file does)
  run      run the server here, without opening the page (for scripts)
  start    run the server in the background, start it at every login, and
           open its web page; a running server is restarted
  stop     stop the server; nothing is deleted, and it still starts at the
           next login if it did (the web page turns that on and off)
  delete   stop the server, stop starting it at login, and delete its folder
           and the program file, after asking
  version  print the version

flags:
  -dir <dir>        the server folder: everything of the server is in its
                    WSSData folder. run and start make a new server where
                    there is none. Without it, every command takes the server
                    that starts at login or, for start, stop and delete, that
                    runs; with none, the web page asks for the folder.
  -udp-port <n>     the UDP port devices connect to, for this run only
  -http-port <n>    the port of the web page on 127.0.0.1, for this run only
  -background       release the console window at start (Windows; for
                    autostart)
  -login            the folder is the one of this computer's own server: wait
                    for it when it cannot be opened, and never make a new one
                    (for autostart)
  --yes             delete without asking
  --pause           wait for Enter at the end (for the Windows uninstaller)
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
	openPage  func(httpPort int, wait time.Duration) (answered, opened bool)

	registerEntry   func(exe, version string) error
	unregisterEntry func() error
	removeProgram   func(path string) error
	prepareFolder   func(dir string) (wss string, err error)
	removeServer    func(wss string) error

	binaryPath    func() (string, error)
	detachConsole func()

	stdin          io.Reader
	isTerminal     func() bool
	stdout, stderr io.Writer

	// retryFor is how long interactive mode waits for a server that holds
	// the folder's lock to answer.
	retryFor time.Duration
	// pageWait is how long start waits for the page of the server it has
	// just started.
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
		openPage:        autostart.OpenPage,
		registerEntry:   program.Register,
		unregisterEntry: program.Unregister,
		removeProgram:   program.Remove,
		prepareFolder:   prepareFolder,
		removeServer:    removeServer,
		binaryPath:      autostart.BinaryPath,
		detachConsole:   detachConsole,
		stdin:           os.Stdin,
		isTerminal:      stdinIsTerminal,
		stdout:          os.Stdout,
		stderr:          os.Stderr,
		retryFor:        3 * time.Second,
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
	case "", "run":
		opts, err := parseRunFlags(args, d.stderr)
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		if err != nil {
			return 2
		}
		if opts.Background {
			d.detachConsole()
		}
		if opts.Login {
			opts.Dir = d.loginDir(opts.Dir)
		}
		if opts.Dir, err = absDir(opts.Dir); err != nil {
			return fail(d, err)
		}
		// A development build has no entry of its own, and leaves the folder
		// of the user's server alone.
		if opts.Dir == "" && !opts.Login && d.version != devVersion {
			if e, err := d.readEntry(); err != nil {
				fmt.Fprintf(d.stderr, "workspace-server: warning: %v\n", err)
			} else if e != nil && e.Dir != "" {
				opts.Dir, opts.FromEntry = e.Dir, true
			}
		}
		if cmd == "run" {
			if err := d.serve(ctx, opts, d.stderr); err != nil {
				return fail(d, err)
			}
			return 0
		}
		return interactive(ctx, d, opts)
	case "start", "stop", "delete":
		o, err := parseControlFlags(cmd, args, d.stderr)
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		if err != nil {
			return 2
		}
		if o.dir, err = absDir(o.dir); err != nil {
			return fail(d, err)
		}
		switch cmd {
		case "start":
			return start(d, o.dir)
		case "stop":
			return stopCommand(d, o.dir)
		}
		return deleteCommand(ctx, d, o)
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

// parseRunFlags parses the flags of run and of interactive mode. An empty
// Dir means none was named. On an error it has printed the error
// and the usage to stderr; on -h the usage alone, and the error is
// flag.ErrHelp.
func parseRunFlags(args []string, stderr io.Writer) (serverOptions, error) {
	var opts serverOptions
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage) }
	fs.StringVar(&opts.Dir, "dir", "", "")
	fs.IntVar(&opts.UDPPort, "udp-port", 0, "")
	fs.IntVar(&opts.HTTPPort, "http-port", 0, "")
	fs.BoolVar(&opts.Background, "background", false, "")
	fs.BoolVar(&opts.Login, "login", false, "")
	if err := fs.Parse(args); err != nil {
		return serverOptions{}, err
	}
	if fs.NArg() > 0 {
		err := fmt.Errorf("unexpected argument %q", fs.Arg(0))
		fmt.Fprintf(stderr, "%v\n", err)
		fs.Usage()
		return serverOptions{}, err
	}
	return opts, nil
}

// controlOptions are the flags of start, stop and delete.
type controlOptions struct {
	dir        string
	yes, pause bool
}

func parseControlFlags(cmd string, args []string, stderr io.Writer) (controlOptions, error) {
	var o controlOptions
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage) }
	fs.StringVar(&o.dir, "dir", "", "")
	if cmd == "delete" {
		fs.BoolVar(&o.yes, "yes", false, "")
		fs.BoolVar(&o.pause, "pause", false, "")
	}
	if err := fs.Parse(args); err != nil {
		return controlOptions{}, err
	}
	if fs.NArg() > 0 {
		err := fmt.Errorf("unexpected argument %q", fs.Arg(0))
		fmt.Fprintf(stderr, "%v\n", err)
		fs.Usage()
		return controlOptions{}, err
	}
	return o, nil
}
