package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"

	"github.com/FLighter7/workspace-server/internal/apps"
	"github.com/FLighter7/workspace-server/internal/autostart"
	"github.com/FLighter7/workspace-server/internal/config"
	"github.com/FLighter7/workspace-server/internal/devices"
	"github.com/FLighter7/workspace-server/internal/fsutil"
	"github.com/FLighter7/workspace-server/internal/hub"
	"github.com/FLighter7/workspace-server/internal/identity"
	"github.com/FLighter7/workspace-server/internal/mdns"
	"github.com/FLighter7/workspace-server/internal/netaddr"
	"github.com/FLighter7/workspace-server/internal/pairing"
	"github.com/FLighter7/workspace-server/internal/protocol"
	"github.com/FLighter7/workspace-server/internal/rtc"
	"github.com/FLighter7/workspace-server/internal/store"
	"github.com/FLighter7/workspace-server/internal/upstream"
	"github.com/FLighter7/workspace-server/internal/web"
	"github.com/FLighter7/workspace-server/internal/wsclient"
)

// A server lives in one folder, WSSData (wssDirName): settingsDir holds the
// server's own files, storeDir the apps' data, and readmeFile says what it is.
// A server moves to another computer with that folder.
const (
	wssDirName  = "WSSData"
	settingsDir = "settings"
	storeDir    = "apps"
	wssFolder   = ".wss" // the store's own folder in each app folder
	readmeFile  = "README.txt"

	// In settingsDir:
	identityFile = "identity.json"
	configFile   = "config.json"
	appsFile     = "apps.json"
	devicesFile  = "devices.json"
	upstreamFile = "upstream.json"
	familyFile   = "family.json"
	logName      = "server.log"
	lockFile     = "server.lock"
	portFile     = "server.port" // the page's port while a server runs on the folder; see notePort
)

const (
	appsCheckEvery    = 2 * time.Second
	addressCheckEvery = 30 * time.Second
	// stagingSweepEvery is how often the transactions left open longer than
	// store.StagingTTL are removed.
	stagingSweepEvery = time.Hour
	// maxLogBytes is the most server.log ever holds; when a line would take
	// it past this, its oldest lines are cut until logKeepBytes are left.
	maxLogBytes  = 1 << 20
	logKeepBytes = maxLogBytes / 2
	// httpStopTimeout bounds how long a web server that stops waits for the
	// requests in flight.
	httpStopTimeout = 5 * time.Second
	// fallbackName names the server when the host name gives nothing usable.
	fallbackName = "workspace-server"
	// maxNameRunes is config's limit on the name.
	maxNameRunes = 64
)

// serverOptions say how to run the server. A zero port means the one in
// config.json.
type serverOptions struct {
	Dir      string // the server folder; "": the page asks for one
	UDPPort  int
	HTTPPort int
	Login    bool // started by autostart
	// Own: Dir is the folder of the computer's own server, which the command
	// found: the autostart entry's, or the one that server had open.
	Own bool
	// OnReady, if set, is called once in a goroutine with the HTTP port, when
	// the page first answers.
	OnReady func(httpPort int)
}

// named reports whether the user named the folder in the command.
func (o serverOptions) named() bool { return o.Dir != "" && !o.Login && !o.Own }

// main reports whether this is the computer's own server, the one that
// autostart, the program file and the Windows program entry belong to: every
// one but a development build's, and one whose folder the user named in the
// command.
func (o serverOptions) main() bool { return version != devVersion && !o.named() }

// servedPorts are the ports a run ended with, the page's changes included.
type servedPorts struct{ udp, http int }

// spellInput is what serveOnce needs to know from its runner.
type spellInput struct {
	ln       net.Listener  // the page's port, bound already, taken over once the server starts; nil: bind it
	main     bool          // the computer's own server
	lastErr  string        // shown on the page: why the last restart or change failed
	freePort func()        // see requests
	started  func(*server) // called once the server serves
}

// serveOnce loads the server in the WSSData folder wss and serves until ctx
// is cancelled or a request ends the spell. It returns the request (actStop
// for a cancelled ctx) and the ports in effect at the end.
func serveOnce(ctx context.Context, wss string, opts serverOptions, logger *log.Logger, in spellInput) (action, servedPorts, error) {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	s, err := newServer(wss, opts, logger)
	if err != nil {
		return action{}, servedPorts{}, err
	}
	s.cancel, s.freePort, s.main, s.lastErr = cancel, in.freePort, in.main, in.lastErr
	if err := s.start(in.ln); err != nil {
		return action{}, servedPorts{}, err
	}
	if in.started != nil {
		in.started(s)
	}
	s.watch(runCtx)
	<-runCtx.Done()
	s.logf("stopping")
	s.stop()
	s.logf("stopped")
	s.mu.Lock()
	ports := servedPorts{udp: s.cfg.UDPPort, http: s.cfg.HTTPPort}
	s.mu.Unlock()
	return s.outcome(), ports, nil
}

// server is the running server: the registries and the hub, which last
// for the whole run, and the UDP listener, the mDNS responder and the web
// server, which are replaced when the addresses or the ports change.
//
// Locking: ctl serializes everything that opens or closes a listener, the
// responder or a web server (start, the address check, SetConfig, stop).
// mu guards the live settings that the hub and the web page read; it is
// never held while calling out. Lock order: ctl, then mu.
type server struct {
	requests
	id             *identity.Identity
	cert           webrtc.Certificate
	fingerprint    string // base64url of the certificate's SHA-256, for pairing codes
	fingerprintHex string // uppercase colon hex of the same, as a subordinate announces it
	cfgPath        string
	apps           *apps.Registry
	devices        *devices.Registry
	store          *store.Store
	secrets        *pairing.Secrets
	refusals       *pairing.Refusals
	hub            *hub.Hub
	link           *upstream.Link // the link to an upstream server; idle on a main
	handler        http.Handler

	appsErr string // the apps.json failure last logged; only the apps watcher uses it

	main bool // the computer's own server; see serverOptions.main

	bg     sync.WaitGroup // the watchers
	httpWG sync.WaitGroup // web servers serving or stopping

	ctl       sync.Mutex
	fileCfg   config.Config // config.json as saved
	listener  *rtc.Listener // nil while it cannot be reopened after an address change
	listenErr string        // the listener failure last logged
	addrsErr  string        // the address-scan failure last logged
	responder *mdns.Responder
	mdnsErr   string       // the responder failure last logged
	page      *http.Server // serves the web page
	stopping  bool

	// lanAddrs and lanIfaces list the LAN addresses and interfaces; tests
	// replace them.
	lanAddrs  func() ([]net.IP, error)
	lanIfaces func() ([]netaddr.Interface, error)
	// openFolder shows a folder in the system's file manager
	// (autostart.OpenFolder); tests replace it.
	openFolder func(path string) error

	mu          sync.Mutex
	cfg         config.Config // in effect: fileCfg with the flags' ports
	addrs       []net.IP      // the LAN IPv4 addresses
	mdnsRunning bool
	listening   bool   // the UDP listener is open: devices can connect
	lastErr     string // why the last restart or change failed, for the page
}

var _ web.Backend = (*server)(nil)

// newServer loads the server in the WSSData folder wss and builds the
// registries and the hub. It opens no socket.
func newServer(wss string, opts serverOptions, logger *log.Logger) (*server, error) {
	if err := ensureWSS(wss); err != nil {
		return nil, fmt.Errorf("the server folder %s is not available: %w", wss, err)
	}
	s := &server{
		cfgPath:    settingsPath(wss, configFile),
		lanAddrs:   netaddr.LANIPv4,
		lanIfaces:  netaddr.LANInterfaces,
		openFolder: autostart.OpenFolder,
	}
	s.init(logger, wss)
	s.fixedPort = opts.HTTPPort != 0

	id, err := identity.LoadOrCreate(settingsPath(wss, identityFile))
	if err != nil {
		return nil, err
	}
	cert, err := id.Certificate()
	if err != nil {
		return nil, err
	}
	fp, err := id.Fingerprint()
	if err != nil {
		return nil, err
	}
	s.id, s.cert, s.fingerprint = id, cert, base64.RawURLEncoding.EncodeToString(fp[:])
	if s.fingerprintHex, err = id.FingerprintHex(); err != nil {
		return nil, err
	}

	fileCfg, err := loadConfig(s.cfgPath)
	if err != nil {
		return nil, err
	}
	eff := fileCfg.WithOverrides(opts.UDPPort, opts.HTTPPort)
	if err := eff.Validate(); err != nil {
		return nil, fmt.Errorf("the ports of %s with -udp and -http: %w", s.cfgPath, err)
	}
	s.fileCfg, s.cfg = *fileCfg, eff

	appsPath := settingsPath(wss, appsFile)
	newList := !exists(appsPath)
	if s.apps, err = apps.Open(appsPath); err != nil {
		return nil, err
	}
	if newList {
		s.addFoundApps()
	}
	if s.devices, err = devices.Open(settingsPath(wss, devicesFile), time.Now); err != nil {
		return nil, err
	}
	s.store = store.New(filepath.Join(wss, storeDir), time.Now, func(app string) int64 {
		a, _ := s.apps.Get(app)
		return a.Quota
	})
	s.store.SetLogf(func(format string, args ...any) { s.logf("store: "+format, args...) })
	// A commit cut short is carried through, hand edits taken in, expired
	// transactions removed. An app that fails is tried again at its next
	// operation, which reports the error to its devices.
	if err := s.store.Recover(); err != nil {
		logger.Printf("the apps' data: %v", err)
	}
	s.secrets = pairing.NewSecrets(time.Now)
	s.refusals = pairing.NewRefusals(time.Now)
	s.hub = hub.New(hub.Deps{
		ServerID: id.ServerID,
		Name:     s.name,
		Hosts:    s.hosts,
		Apps:     s.apps,
		Devices:  s.devices,
		Store:    s.store,
		Secrets:  s.secrets,
		Refusals: s.refusals,
		Now:      time.Now,
		Role:     func() string { return s.link.Role() },
		Logf:     func(format string, args ...any) { s.logf("hub: "+format, args...) },
		// Every new revision of an app here wakes the link, which pushes
		// it on to the main when this server is a subordinate (and finds
		// its own writes already in step).
		Changed: func(app string, _ *string) { s.link.LocalWrite(app) },
		// A subordinate lists its main first among the family's servers.
		Main: func() *protocol.ServerInfo {
			if m := s.link.MainServer(); m != nil {
				si := protocol.ServerInfo(*m)
				return &si
			}
			return nil
		},
		// Switching the main: the family's term in every welcome, and a
		// term another server of the family tells.
		Term: func() int { return s.link.Term() },
		Follow: func(sender string, term int, si protocol.ServerInfo, device, token string) (protocol.TermAnswer, error) {
			t, main, err := s.link.Follow(sender, term, wsclient.Server(si), device, token)
			return protocol.TermAnswer{Term: t, Main: main}, err
		},
		// A subordinate's own divergence from its main, which its devices
		// are asked to settle.
		OwnDiverged: func(app string) *protocol.DivergedServer { return s.link.OwnDiverged(app) },
		ChooseOwn:   func(app, keep string) bool { return s.link.ChooseOwn(app, keep) },
		// An app removed here stops its sync with the main first.
		RemovingApp: func(app string) func() { return s.link.AppRemoving(app) },
		// A change this server makes to the family's registry goes to the
		// main when this server is a subordinate.
		RegistryChanged: func() { s.link.RegistryChanged() },
		// Who is connected here goes to the main the same way.
		PresenceChanged: func() { s.link.PresenceChanged() },
		// So does a change of the family's app list made here.
		AppListChanged: func() { s.link.AppListChanged() },
	})
	s.link, err = upstream.Open(upstream.Deps{
		Path:       settingsPath(wss, upstreamFile),
		FamilyPath: settingsPath(wss, familyFile),
		Devices:    s.devices,
		ServerID:   id.ServerID,
		Name:       s.name,
		Apps:       s.apps,
		Store:      s.store,
		Writer:     s.hub,
		Dial:       s.dialUpstream,
		// What the link announces to the main, which hands it out to its
		// devices, with the family's registry.
		Self: s.self,
		Logf: func(format string, args ...any) { s.logf("upstream: "+format, args...) },
	})
	if err != nil {
		return nil, err
	}
	s.handler = web.NewHandler(s, s.httpPort)
	return s, nil
}

// loadConfig reads the settings at path, and writes a new server's there when
// the file is missing.
func loadConfig(path string) (*config.Config, error) {
	c, err := config.Read(path)
	if errors.Is(err, os.ErrNotExist) {
		cfg := newConfig()
		return &cfg, cfg.Save(path)
	}
	return c, err
}

// addFoundApps lists the apps whose data the folder of a server without an
// app list holds: a new server made around it takes it in.
func (s *server) addFoundApps() {
	for _, id := range adoptableApps(s.wss) {
		if _, ok := s.apps.Get(id); ok {
			continue
		}
		if err := s.apps.Add(apps.App{ID: id}); err != nil {
			s.logf("add the app %q found in the server folder: %v", id, err)
		} else {
			s.logf("app %q found in the server folder; added", id)
		}
	}
}

// dialUpstream opens a session to the upstream server, resolving its .local
// name over mDNS on the LAN interfaces.
func (s *server) dialUpstream(ctx context.Context, t wsclient.Target, app string) (*wsclient.Client, error) {
	return wsclient.Dial(ctx, t, app, wsclient.DialOptions{
		Resolve: func(ctx context.Context, name string) ([]net.IP, error) {
			return mdns.Resolve(ctx, name, s.lanIfaces)
		},
	})
}

// addLastErr shows msg on the page, after what it shows already, and logs it.
func (s *server) addLastErr(msg string) {
	s.logf("%s", msg)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lastErr != "" {
		msg = s.lastErr + "; " + msg
	}
	s.lastErr = msg
}

// start opens the UDP listener, the mDNS responder and the web page, on ln
// when it is given. Only the responder may fail to start: the server then
// works by IP alone. After a failure ln is still the caller's.
func (s *server) start(ln net.Listener) error {
	s.ctl.Lock()
	defer s.ctl.Unlock()
	addrs, err := s.lanAddrs()
	if err != nil {
		s.addrsErr = err.Error()
		s.logf("%v; listening on 127.0.0.1 only until the next address check", err)
	}
	s.mu.Lock()
	s.addrs = addrs
	udpPort, httpPort := s.cfg.UDPPort, s.cfg.HTTPPort
	s.mu.Unlock()

	l, err := s.listen(addrs, udpPort)
	if err != nil {
		return err
	}
	if ln == nil {
		if ln, err = listenHTTP(httpPort); err != nil {
			_ = l.Close()
			return fmt.Errorf("web page: %w", err)
		}
	}
	s.listener = l
	s.setListening(true)
	s.logf("devices connect on UDP port %d at %s", udpPort, formatAddrs(withLoopback(addrs)))
	s.startResponder()
	s.notePort(httpPort) // before the page answers, so that whoever sees it finds the note
	s.page = s.serveHTTP(ln)
	s.logf("the web page is at http://localhost:%d/", httpPort)
	s.link.Start()
	return nil
}

// notePort writes the page's port into the folder, where the commands look for
// the server: -http sets one that config.json does not name. A file that a
// crash left behind misleads nobody: whoever answers on the port says which
// folder it has open.
func (s *server) notePort(port int) {
	if err := fsutil.WriteFileAtomic(settingsPath(s.wss, portFile), []byte(strconv.Itoa(port)+"\n"), 0o600); err != nil {
		s.logf("the commands find this server only on the port of its settings: %v", err)
	}
}

// watch starts the watchers, which run until ctx is cancelled.
func (s *server) watch(ctx context.Context) {
	s.bg.Go(func() { every(ctx, appsCheckEvery, s.reloadApps) })
	s.bg.Go(func() { every(ctx, addressCheckEvery, s.checkNetwork) })
	s.bg.Go(func() { every(ctx, stagingSweepEvery, s.sweepStaging) })
}

// sweepStaging removes the transactions that devices left open longer than
// store.StagingTTL.
func (s *server) sweepStaging() {
	if err := s.store.Sweep(time.Now()); err != nil {
		s.logf("remove expired transactions: %v", err)
	}
}

// stop waits for the watchers, whose context the caller has cancelled, and
// then closes the web page, the listener and the responder. It returns once
// all of them have stopped.
func (s *server) stop() {
	s.bg.Wait()
	// First: the link writes through the hub.
	s.link.Close()
	s.ctl.Lock()
	s.stopping = true // SetConfig opens nothing from now on
	srv, l, r := s.page, s.listener, s.responder
	s.page, s.listener, s.responder = nil, nil, nil
	s.ctl.Unlock()

	// Not under ctl: a SetConfig in flight waits for it, and the web server
	// waits for that request.
	if srv != nil {
		stopPage(srv)
	}
	s.httpWG.Wait()
	_ = os.Remove(settingsPath(s.wss, portFile))
	if l != nil {
		if err := l.Close(); err != nil {
			s.logf("close the UDP listener: %v", err)
		}
	}
	if r != nil {
		if err := r.Close(); err != nil {
			s.logf("close the mDNS responder: %v", err)
		}
	}
	s.setMDNSRunning(false)
	s.setListening(false)
}

// reloadApps rereads apps.json when it has changed on disk and closes the
// sessions of the apps it no longer lists. A file that cannot be read keeps
// the last good list; its error is logged when it first appears or changes,
// and the recovery once. Only the apps watcher calls it.
func (s *server) reloadApps() {
	before := s.apps.List()
	changed, err := s.apps.ReloadIfChanged()
	if err != nil {
		if msg := err.Error(); msg != s.appsErr {
			s.appsErr = msg
			s.logf("%v; still serving the apps read before", err)
		}
		return
	}
	if s.appsErr != "" {
		s.appsErr = ""
		s.logf("%s is valid again", appsFile)
	}
	if !changed {
		return
	}
	after := s.apps.List()
	ids := make([]string, 0, len(after))
	for _, a := range after {
		ids = append(ids, a.ID)
	}
	s.logf("%s changed; serving %s", appsFile, strings.Join(ids, ", "))
	s.hub.AppsChanged()
	// The apps with sessions too: a page edit may have taken in the hand
	// edit already, so before can lack an app that still has sessions.
	var gone []string
	for _, a := range before {
		gone = append(gone, a.ID)
	}
	for _, si := range s.hub.Sessions() {
		if si.App != "" { // a link session has no app
			gone = append(gone, si.App)
		}
	}
	slices.Sort(gone)
	for _, id := range slices.Compact(gone) {
		if !slices.Contains(ids, id) {
			s.logf("app %q is no longer listed; closing its sessions", id)
			s.hub.CloseApp(id)
		}
	}
}

// checkNetwork runs every 30 s. When the LAN addresses have changed it
// reopens the UDP sockets and the responder on the new ones; it also
// retries either of them that is down. When the addresses cannot be listed,
// it keeps the previous ones: a passing failure must not look like every
// address gone, which would end every session twice. The failure is logged
// when it first appears or changes, and the recovery once.
func (s *server) checkNetwork() {
	now, err := s.lanAddrs()
	s.ctl.Lock()
	defer s.ctl.Unlock()
	switch {
	case err != nil:
		if msg := err.Error(); msg != s.addrsErr {
			s.addrsErr = msg
			s.logf("%v; keeping the addresses known before", err)
		}
	case s.addrsErr != "":
		s.addrsErr = ""
		s.logf("the LAN addresses can be listed again")
	}
	s.mu.Lock()
	if err != nil {
		now = s.addrs
	}
	changed := !sameAddrs(s.addrs, now)
	if changed {
		s.addrs = now
	}
	port := s.cfg.UDPPort
	s.mu.Unlock()

	if changed {
		s.logf("the LAN addresses are now %s; reopening the UDP sockets and the mDNS responder", formatAddrs(now))
		if s.listener != nil {
			// Close before listening again: the new sockets take the same
			// port on the addresses that stay.
			if err := s.listener.Close(); err != nil {
				s.logf("close the UDP listener: %v", err)
			}
			s.listener = nil
		}
		s.stopResponder()
		s.link.NetworkChanged()
	}
	if s.listener == nil {
		s.reopenListener(now, port)
	}
	s.setListening(s.listener != nil)
	if s.responder == nil {
		s.startResponder()
	}
}

// reopenListener opens the UDP sockets again after an address change. A
// failure leaves them closed until the next check and is logged unless it
// repeats the last one. The caller holds ctl.
func (s *server) reopenListener(addrs []net.IP, port int) {
	l, err := s.listen(addrs, port)
	if err != nil {
		if msg := err.Error(); msg != s.listenErr {
			s.listenErr = msg
			s.logf("devices cannot connect: %v; retrying every %s", err, addressCheckEvery)
		}
		return
	}
	s.listener, s.listenErr = l, ""
	s.logf("devices connect on UDP port %d at %s", port, formatAddrs(withLoopback(addrs)))
}

// listen opens the UDP sockets for devices on port, at addrs and at
// 127.0.0.1.
func (s *server) listen(addrs []net.IP, port int) (*rtc.Listener, error) {
	return rtc.Listen(rtc.Config{
		Addresses:   withLoopback(addrs),
		Port:        port,
		ICEPwd:      s.id.ICEPwd,
		Certificate: s.cert,
		Backend:     s.hub,
		Logf:        func(format string, args ...any) { s.logf("rtc: "+format, args...) },
	})
}

// startResponder starts the mDNS responder. On failure it stays down until
// the next address check retries it; the failure is logged, with what the
// responder logged while starting, unless it repeats the last one. The
// caller holds ctl.
func (s *server) startResponder() {
	hl := &heldLog{logf: s.logf}
	r, err := startMDNS(s.id.MDNSName, s.lanIfaces, hl.printf)
	if err != nil {
		lines := hl.held()
		if key := strings.Join(append(lines, err.Error()), "\n"); key != s.mdnsErr {
			s.mdnsErr = key
			for _, line := range lines {
				s.logf("%s", line)
			}
			s.logf("the mDNS responder is down: %v; devices reach the server by IP until it runs", err)
		}
		return
	}
	hl.release()
	s.responder, s.mdnsErr = r, ""
	s.setMDNSRunning(true)
	s.logf("the mDNS responder publishes %s", s.id.MDNSName)
}

// stopResponder closes the responder if it runs. The caller holds ctl.
func (s *server) stopResponder() {
	if s.responder == nil {
		return
	}
	if err := s.responder.Close(); err != nil {
		s.logf("close the mDNS responder: %v", err)
	}
	s.responder = nil
	s.setMDNSRunning(false)
}

func (s *server) setMDNSRunning(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mdnsRunning = on
}

func (s *server) setListening(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listening = on
}

// startMDNS starts the responder; a test replaces it.
var startMDNS = mdns.Start

// listenHTTP binds the web page's port on 127.0.0.1 only.
func listenHTTP(port int) (net.Listener, error) {
	return net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
}

// servePage serves handler on ln until the returned web server stops; wg
// counts it. Its errors go to logger.
func servePage(wg *sync.WaitGroup, ln net.Listener, handler http.Handler, logger *log.Logger) *http.Server {
	srv := &http.Server{
		Handler: handler, ReadHeaderTimeout: 10 * time.Second,
		ErrorLog: log.New(logger.Writer(), "web: ", logger.Flags()|log.Lmsgprefix),
	}
	wg.Go(func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Printf("the web page on %s stopped: %v", ln.Addr(), err)
		}
	})
	return srv
}

// stopPage stops srv, letting the requests in flight finish for a while.
func stopPage(srv *http.Server) {
	ctx, cancel := context.WithTimeout(context.Background(), httpStopTimeout)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		_ = srv.Close()
	}
}

// serveHTTP serves the web page on ln until the returned server stops.
func (s *server) serveHTTP(ln net.Listener) *http.Server {
	return servePage(&s.httpWG, ln, s.handler, s.logger)
}

// name, hosts and httpPort are the live settings the hub and the web page
// read.

func (s *server) name() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Name
}

func (s *server) hosts() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hostsLocked()
}

// hostsLocked returns the .local name and the LAN addresses. The caller
// holds mu.
func (s *server) hostsLocked() []string {
	return append([]string{s.id.MDNSName}, addrStrings(s.addrs)...)
}

// self is how devices reach this server: its pairing code without the
// secret, which a subordinate announces to its main.
func (s *server) self() wsclient.Server {
	s.mu.Lock()
	defer s.mu.Unlock()
	hosts := s.hostsLocked()
	if len(hosts) > devices.MaxServerHosts { // the .local name stays first
		hosts = hosts[:devices.MaxServerHosts]
	}
	return wsclient.Server{
		ServerID: s.id.ServerID, Name: s.cfg.Name, Password: s.id.ICEPwd,
		Fingerprint: s.fingerprintHex, Port: s.cfg.UDPPort, Hosts: hosts,
	}
}

func (s *server) httpPort() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.HTTPPort
}

// defaultName turns the computer's host name into the server's first name:
// trimmed, without the ".local" macOS adds, at most 64 characters, and
// "workspace-server" when nothing is left.
func defaultName(host string) string {
	const suffix = ".local"
	n := strings.TrimSpace(host)
	if len(n) >= len(suffix) && strings.EqualFold(n[len(n)-len(suffix):], suffix) {
		n = strings.TrimSpace(n[:len(n)-len(suffix)])
	}
	if r := []rune(n); len(r) > maxNameRunes {
		n = strings.TrimSpace(string(r[:maxNameRunes]))
	}
	if n == "" {
		return fallbackName
	}
	return n
}

// logSink copies every log line to out and to the open folder's log. A
// writer that fails, such as a closed terminal, does not keep the line from
// the other.
type logSink struct {
	out io.Writer

	mu   sync.Mutex
	file *logFile // nil without an open folder
}

func (l *logSink) setFile(f *logFile) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.file = f
}

func (l *logSink) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		_, _ = l.file.Write(p)
	}
	_, _ = l.out.Write(p)
	return len(p), nil
}

// heldLog holds the lines the responder logs while it starts, so that a
// start failing the same way at every check logs once. After release, lines
// go straight to logf.
type heldLog struct {
	logf func(string, ...any)

	mu       sync.Mutex
	lines    []string
	released bool
}

func (h *heldLog) printf(format string, args ...any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.released {
		h.logf(format, args...)
		return
	}
	h.lines = append(h.lines, fmt.Sprintf(format, args...))
}

// held returns the lines held so far.
func (h *heldLog) held() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.lines)
}

// release logs the held lines and passes every later one straight on.
func (h *heldLog) release() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.released = true
	for _, line := range h.lines {
		h.logf("%s", line)
	}
	h.lines = nil
}

// sameAddrs reports whether a and b hold the same addresses, in any order.
func sameAddrs(a, b []net.IP) bool {
	x, y := addrStrings(a), addrStrings(b)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(slices.Compact(x), slices.Compact(y))
}

func addrStrings(ips []net.IP) []string {
	out := make([]string, len(ips))
	for i, ip := range ips {
		out[i] = ip.String()
	}
	return out
}

// withLoopback returns addrs and 127.0.0.1, the addresses the listener binds.
func withLoopback(addrs []net.IP) []net.IP {
	return append(slices.Clone(addrs), net.IPv4(127, 0, 0, 1))
}

func formatAddrs(ips []net.IP) string {
	if len(ips) == 0 {
		return "no address"
	}
	return strings.Join(addrStrings(ips), ", ")
}
