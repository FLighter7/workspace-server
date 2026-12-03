// Package web serves the page on 127.0.0.1 that manages the server: its name
// and ports, the apps it serves, the paired devices, and pairing. The page and
// its JSON API answer only requests that come from the page itself. The page
// is built from client-wss into ui/dist and embedded; its strings and language
// choice live there, not here.
package web

import (
	"bytes"
	"context"
	"crypto/rand"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"net/http"
	"path"
	"time"

	"github.com/FLighter7/workspace-server/internal/apps"
	"github.com/FLighter7/workspace-server/internal/pairing"
	"github.com/FLighter7/workspace-server/internal/upstream"
)

// Status is what the Server section shows.
type Status struct {
	Name        string   `json:"name"`
	ServerID    string   `json:"serverId"`
	MDNSName    string   `json:"mdnsName"`
	MDNSRunning bool     `json:"mdnsRunning"`
	Listening   bool     `json:"listening"` // the UDP port is open; false: devices cannot connect
	Addresses   []string `json:"addresses"`
	UDPPort     int      `json:"udpPort"`
	HTTPPort    int      `json:"httpPort"`
	Program     string   `json:"program"`    // the program file
	ServerDir   string   `json:"serverDir"`  // settings, identity, devices, log
	DataDir     string   `json:"dataDir"`    // the WSS-Data folder that holds the apps' data; never empty
	DataFree    *int64   `json:"dataFree"`   // bytes still free for the data folder on its volume; nil when unknown
	MainServer  bool     `json:"mainServer"` // the default server folder: owns autostart and the program file
	LastError   string   `json:"lastError"`  // why the last reset or data move failed; "" when none did
	Role        string   `json:"role"`       // "main", or "subordinate" while linked to an upstream server
	Term        int      `json:"term"`       // the family's term (see docs/architecture.md, "Switching the main")
	// FolderPicker: the server can show the system's window to choose a
	// folder in (PickFolder), on this computer.
	FolderPicker bool `json:"folderPicker"`
}

// DataDirCheck is what changing the data folder to Path would do. Verdict is
// one of same, create, move, switch, adopt, conflict, unavailable.
type DataDirCheck struct {
	Path    string    `json:"path"`
	Verdict string    `json:"verdict"`
	Message string    `json:"message"`
	Current []AppData `json:"current"` // the apps' data in the current folder
	Target  []AppData `json:"target"`  // the apps' data already in Path
}

// AppData is an app's data in a data folder: the bytes of its files.
type AppData struct {
	ID   string `json:"id"`
	Size int64  `json:"size"`
}

// SetDataDir's errors, which the page shows differently.
var (
	// ErrDataConflict: both the current and the new folder hold data.
	ErrDataConflict = errors.New("the folder already holds data of a workspace-server")
	// ErrDataChanged: the new folder changed since the page checked it.
	ErrDataChanged = errors.New("the folder changed since it was checked")
	// ErrDataInvalid: the folder cannot be used.
	ErrDataInvalid = errors.New("the folder cannot be used")
	// ErrBusy: the server is already changing its data folder or stopping.
	ErrBusy = errors.New("the server is already being changed or stopped")
	// ErrPickerOpen: the window to choose a folder in is open already.
	ErrPickerOpen = errors.New("the window to choose a folder in is open already")
	// ErrNoPicker: this computer has no window to choose a folder in that
	// the server can show.
	ErrNoPicker = errors.New("this computer has no window to choose a folder in that the server can show")
	// ErrNotMain: a subordinate issues no pairing codes; devices pair with
	// its main.
	ErrNotMain = errors.New("this server is linked to a main server, and devices pair with the main")
	// ErrFamilyServer: on a subordinate, the family's servers are shown
	// only; they are renamed and removed on the main's page.
	ErrFamilyServer = errors.New("the servers of the family are renamed and removed on the main server's page")
	// ErrHasSubordinates: other servers are linked to this one, so it does
	// not link to another main.
	ErrHasSubordinates = errors.New("other servers are linked to this one; remove them before linking it to another main")
	// ErrNoSuchServer: no server of that id is linked to this one.
	ErrNoSuchServer = errors.New("no server of that id is linked to this one")
	// ErrNotConnected: the server is linked to this one but not connected
	// now.
	ErrNotConnected = errors.New("that server is not connected to this one now")
	// ErrFollowsMain: a subordinate takes the quota of the apps its main
	// lists from the main, so it is changed on the main's page.
	ErrFollowsMain = errors.New("this server is linked to a main server, which sets this app's quota: change it on the main's page")
)

// AppInfo is a served app and the state of its data.
type AppInfo struct {
	apps.App
	Files    int        `json:"files"`    // the app's documents
	Size     int64      `json:"size"`     // bytes of the app's documents, against its quota
	Modified *time.Time `json:"modified"` // the last change; nil when there was none
	Devices  int        `json:"devices"`  // devices paired with the app
	Folder   string     `json:"folder"`   // the app's folder, which POST /api/apps/{id}/open opens; "" while there is none
	// Diverged lists the other server of each divergence of the app that
	// waits for a device's choice: on a main, each subordinate whose copy
	// diverged from this one's; on a subordinate, its main. Never nil.
	Diverged []Divergence `json:"diverged"`
	// Failing says why the app's sync with the main keeps failing, on a
	// subordinate: "quota" when its files would take this server or the
	// main past the app's quota. "" when it does not.
	Failing string `json:"failing,omitempty"`
	// FollowsMain: on a subordinate, the main lists the app, and sets its
	// quota; SetQuota refuses it with ErrFollowsMain. An app only the
	// subordinate serves is its own.
	FollowsMain bool `json:"followsMain"`
}

// Divergence names the other server of a divergence, as the page shows it:
// since is when it began (RFC 3339 UTC, as the protocol carries it).
type Divergence struct {
	ServerID string `json:"serverId"`
	Name     string `json:"name"`
	Since    string `json:"since"`
}

// DeviceInfo is one paired device. A server-kind device (a subordinate
// linked to this server) has Kind "server" and no App; Server is what it
// announced, nil until it has, and Name what the user calls it, or else the
// name it announced, or paired with. Machine is the machine a device of an app is
// paired on.
type DeviceInfo struct {
	ID        string    `json:"id"`
	App       string    `json:"app"`
	Kind      string    `json:"kind,omitempty"`
	Name      string    `json:"name"`
	Machine   string    `json:"machine,omitempty"`
	PairedAt  time.Time `json:"pairedAt"`
	LastSeen  time.Time `json:"lastSeen"`  // by any server of the family
	Connected bool      `json:"connected"` // to any server of the family now
	// Via names the other servers of the family the device is connected to
	// now, while it is not connected to this one.
	Via    []string      `json:"via,omitempty"`
	Server *LinkedServer `json:"server,omitempty"`
}

// MachineInfo is a physical device of the user's, a phone or a laptop, which
// devices of apps are paired on (devices.Machine).
type MachineInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// LinkedServer is what a subordinate announced about itself: how devices
// reach it, without its password and fingerprint, which the page has no use
// for.
type LinkedServer struct {
	ServerID string   `json:"serverId"`
	Name     string   `json:"name"`
	Port     int      `json:"port"`
	Hosts    []string `json:"hosts"`
}

// UpstreamStatus is the link to an upstream server, and how many servers are
// linked to this one: a main with subordinates of its own does not link to
// another main.
type UpstreamStatus struct {
	upstream.Status
	Subordinates int `json:"subordinates"`
}

// Backend is the server as the page manages it.
type Backend interface {
	Status() Status
	// SetConfig changes the fields that are not nil. Its error is shown to
	// the user as the reason the values were refused.
	SetConfig(name *string, udpPort, httpPort *int) error
	Apps() []AppInfo
	// AddApp applies the defaults to zero fields and adds the app. Its
	// errors wrap apps.ErrInvalid or apps.ErrExists.
	AddApp(a apps.App) error
	// DeleteApp removes the app, its folder and its devices, closing their
	// sessions. An unknown app is an error wrapping apps.ErrNotFound.
	DeleteApp(id string) error
	// SetQuota sets the app's quota; zero is the default. Its errors wrap
	// apps.ErrNotFound, apps.ErrInvalid (out of range, or under what the
	// app's files take) or ErrFollowsMain
	// (an app a subordinate follows its main for, which sets the quota), or
	// are internal.
	SetQuota(id string, quota int64) error
	// OpenFolder shows the app's folder in the system's file manager, or,
	// when it has none yet, the nearest folder above it that exists, up to
	// WSS-Data; it creates nothing and runs nothing else. An unknown app is
	// an error wrapping apps.ErrNotFound; any other error is internal.
	OpenFolder(id string) error
	Devices() []DeviceInfo
	// RenameServer gives the server of the server-kind device id a name of
	// the user's. Its errors wrap devices.ErrNoDevice,
	// devices.ErrInvalidName or ErrFamilyServer (on a subordinate), or are
	// internal.
	RenameServer(id, name string) error
	// RemoveDevice removes the device from the family and closes its
	// sessions. Its errors wrap devices.ErrNoDevice or ErrFamilyServer (a
	// server-kind device, on a subordinate), or are internal.
	RemoveDevice(id string) error
	// Machines returns the machines the family's devices of apps are paired
	// on.
	Machines() []MachineInfo
	// RenameMachine names a machine. Its errors wrap devices.ErrNoMachine or
	// devices.ErrInvalidName, or are internal.
	RenameMachine(id, name string) error
	// MoveDevice puts a device of an app on machine, or on a new machine for
	// "", and returns the machine it is on now. Its errors wrap
	// devices.ErrNoDevice or devices.ErrNoMachine, or are internal.
	MoveDevice(id, machine string) (string, error)
	// RemoveMachine removes every device paired on the machine and closes
	// their sessions. It reports false when there is no such machine.
	RemoveMachine(id string) bool
	// IssuePairing creates a pairing code with a new secret, revoking the
	// previous one; the device that pairs with it joins machine, or a new
	// machine for "" or one that is gone by then. A subordinate refuses with
	// ErrNotMain.
	IssuePairing(machine string) (code string, expires time.Time, err error)
	// Refusals returns the recent pairings refused for an unknown app,
	// newest first.
	Refusals() []pairing.Refusal

	// The server controls. The handlers answer first and call these after:
	// each makes the server stop or restart once the answer is out. A call
	// while one is pending is ignored.

	// Stop stops the server; removeAutostart also removes it from the login
	// items as it exits.
	Stop(removeAutostart bool)
	// Reset restarts the server as if new, keeping its settings.
	Reset()
	// DeleteServer stops the server and removes it from the machine.
	DeleteServer()
	// CheckDataDir tells what changing the data folder to path would do. Its
	// error is a failure to read the current data.
	CheckDataDir(path string) (DataDirCheck, error)
	// SetDataDir checks path again and records the change; restart reports
	// whether Restart must follow (false: path is the current folder).
	// verdict is the one the page saw from CheckDataDir; a different one now
	// is ErrDataChanged, so that the user never gets a move they did not
	// see. Its errors wrap ErrDataConflict, ErrDataChanged, ErrDataInvalid
	// or ErrBusy, or are internal.
	SetDataDir(path, verdict string) (restart bool, err error)
	// PickFolder shows the system's window to choose a folder in, on this
	// computer, titled title and open at start (or the nearest folder above
	// it that exists; the data folder when start is not an absolute path),
	// and waits for it. It returns the folder chosen, or "" when the window
	// was closed without a choice; cancelling ctx closes the window. Its
	// errors wrap ErrPickerOpen or ErrNoPicker, or ctx's, or are internal.
	PickFolder(ctx context.Context, title, start string) (string, error)
	// Restart restarts the server to apply what SetDataDir recorded.
	Restart()

	// Upstream reports the link to an upstream server.
	Upstream() UpstreamStatus
	// LinkUpstream links this server, as a subordinate, to the main whose
	// pairing code is code, and returns once the link is made. Its errors
	// wrap upstream.ErrBadCode, ErrOwnCode, ErrLinked or ErrBusy, or
	// ErrHasSubordinates, or are an *upstream.RefusedError, or are internal.
	LinkUpstream(ctx context.Context, code string) error
	// UnlinkUpstream ends the link; this server's data stays. forgotten
	// reports whether the main no longer knows this server. Its errors wrap
	// upstream.ErrNotLinked or ErrBusy, or are internal.
	UnlinkUpstream(ctx context.Context) (forgotten bool, err error)
	// InviteUpstream asks the main, over the link, for a pairing code of its
	// own, for a browser on this computer, which joins the main's machine,
	// or a new machine for "". Its errors wrap upstream.ErrNotLinked, or are
	// an *upstream.RefusedError, or are internal.
	InviteUpstream(ctx context.Context, machine string) (code string, expires time.Time, err error)
	// PromoteUpstream makes this server, a subordinate, the main of its
	// family. planned (force false) needs the main reachable and the
	// documents the same on both, and reports whether the former main
	// followed; forced changes this server alone. Its errors wrap
	// upstream.ErrNotLinked, ErrBusy, ErrNotInStep or ErrDiverged, or are an
	// *upstream.RefusedError, or are internal.
	PromoteUpstream(ctx context.Context, force bool) (followed bool, err error)
	// HandOver asks the subordinate serverID to take the role of main over,
	// and reports whether this server stepped down to it in time. Its
	// errors wrap ErrNotMain, ErrNoSuchServer, ErrNotConnected or
	// upstream.ErrDiverged, or are internal.
	HandOver(ctx context.Context, serverID string) (done bool, err error)
	// ResumeUpstream resumes an app the write guard stopped: its count of
	// pushes starts again, and it syncs with the main at once, or once the
	// main is reachable. It does not wait for the main. Its errors wrap
	// upstream.ErrNotLinked, ErrNotStopped or apps.ErrNotFound, or are an
	// *upstream.RefusedError (a halted link), or are internal.
	ResumeUpstream(app string) error
}

//go:embed all:ui
var embedded embed.FS

// builtPage is the page client-wss builds into ui/dist. The folder is never
// committed: ui/ holds a placeholder, so the package compiles without it, and
// the page then answers 503 with how to build it.
func builtPage() fs.FS {
	page, err := fs.Sub(embedded, "ui/dist")
	if err != nil {
		panic(fmt.Sprintf("web: the embedded page: %v", err))
	}
	return page
}

// NewHandler returns the page and its API. port reports the HTTP port the
// page is served on; it is read on every request, since the port can change
// while the server runs.
func NewHandler(b Backend, port func() int) http.Handler {
	return newHandler(b, port, builtPage())
}

// newHandler serves the page from ui: index.html at its root, the files it
// loads under assets/.
func newHandler(b Backend, port func() int, ui fs.FS) http.Handler {
	a := &api{b: b}
	p := newPage(ui)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", p.serve)
	mux.HandleFunc("GET /assets/{file}", p.serveAsset)
	mux.HandleFunc("GET /api/status", a.status)
	mux.HandleFunc("PUT /api/config", a.setConfig)
	mux.HandleFunc("GET /api/apps", a.listApps)
	mux.HandleFunc("POST /api/apps", a.addApp)
	mux.HandleFunc("PUT /api/apps/{id}", a.setApp)
	mux.HandleFunc("DELETE /api/apps/{id}", a.deleteApp)
	mux.HandleFunc("POST /api/apps/{id}/open", a.openApp)
	mux.HandleFunc("GET /api/devices", a.listDevices)
	mux.HandleFunc("PUT /api/devices/{id}", a.renameServer)
	mux.HandleFunc("DELETE /api/devices/{id}", a.removeDevice)
	mux.HandleFunc("POST /api/devices/{id}/move", a.moveDevice)
	mux.HandleFunc("GET /api/machines", a.listMachines)
	mux.HandleFunc("PUT /api/machines/{id}", a.renameMachine)
	mux.HandleFunc("DELETE /api/machines/{id}", a.removeMachine)
	mux.HandleFunc("POST /api/pairing", a.issuePairing)
	mux.HandleFunc("GET /api/pairing/refusals", a.refusals)
	mux.HandleFunc("POST /api/server/stop", a.stopServer)
	mux.HandleFunc("DELETE /api/server", a.deleteServer)
	mux.HandleFunc("DELETE /api/data", a.resetData)
	mux.HandleFunc("GET /api/data-dir", a.checkDataDir)
	mux.HandleFunc("POST /api/data-dir/pick", a.pickFolder)
	mux.HandleFunc("GET /api/upstream", a.upstreamStatus)
	mux.HandleFunc("POST /api/upstream", a.linkUpstream)
	mux.HandleFunc("DELETE /api/upstream", a.unlinkUpstream)
	mux.HandleFunc("POST /api/upstream/invite", a.inviteUpstream)
	mux.HandleFunc("POST /api/upstream/promote", a.promoteUpstream)
	mux.HandleFunc("POST /api/upstream/hand-over", a.handOver)
	mux.HandleFunc("POST /api/upstream/resume", a.resumeUpstream)
	return guard(port, jsonErrors(mux))
}

// jsonErrors answers what the mux itself would answer in plain text, a path
// with no route or a route for other methods, with the API's JSON error
// instead, keeping the mux's Allow header.
func jsonErrors(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h, pattern := mux.Handler(r)
		if pattern != "" {
			// Through the mux, which sets the path values the handlers read.
			mux.ServeHTTP(w, r)
			return
		}
		rec := &statusRecorder{header: http.Header{}}
		h.ServeHTTP(rec, r)
		if rec.status == http.StatusMethodNotAllowed {
			allow := rec.header.Get("Allow")
			w.Header().Set("Allow", allow)
			writeError(w, http.StatusMethodNotAllowed, codeInvalid, fmt.Sprintf("method %s is not allowed here; allowed: %s", r.Method, allow))
			return
		}
		notFound(w, "path "+r.URL.Path)
	})
}

// statusRecorder takes what the mux's own error handler writes, to learn
// its status and Allow header.
type statusRecorder struct {
	header http.Header
	status int
}

func (s *statusRecorder) Header() http.Header         { return s.header }
func (s *statusRecorder) Write(b []byte) (int, error) { return len(b), nil }
func (s *statusRecorder) WriteHeader(status int)      { s.status = status }

// assetTypes lists the extensions served under /assets/ with their types.
// Anything else there is not found, index.html included.
var assetTypes = map[string]string{
	".js":    "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".woff2": "font/woff2",
}

// notBuilt is what the page answers when the binary was built without it.
const notBuilt = "The web page of this workspace-server was not built into it.\n\n" +
	"Build the page, then the server again:\n\n" +
	"    pnpm --dir client-wss install\n" +
	"    pnpm --dir client-wss build\n" +
	"    go build ./cmd/workspace-server\n\n" +
	"The API under /api/ works without it.\n"

// page serves the built page: index.html as a template, the rest as files.
type page struct {
	assets fs.FS
	tmpl   *template.Template // nil: the page was not built
}

// pageBoot is what the page reads from its boot block before it starts.
type pageBoot struct {
	// Nonce lets Vuetify's theme stylesheet past the CSP; a new one on every
	// request.
	Nonce string `json:"nonce"`
	// Quota is the add form's default quota, apps.DefaultQuota.
	Quota int64 `json:"quota"`
}

// pageData is what index.html's template reads: {{.Boot}} in a
// <script type="application/json">, which html/template writes as escaped JSON.
type pageData struct {
	Boot pageBoot
}

func newPage(ui fs.FS) *page {
	p := &page{assets: ui}
	src, err := fs.ReadFile(ui, "index.html")
	if errors.Is(err, fs.ErrNotExist) {
		return p
	}
	if err == nil {
		p.tmpl, err = template.New("index.html").Option("missingkey=error").Parse(string(src))
	}
	if err != nil {
		panic(fmt.Sprintf("web: the built page's index.html: %v", err))
	}
	return p
}

// pageCSP is the page's own policy: the guard's, plus the one inline
// stylesheet that carries nonce. Scripts still come from the page's own files
// only.
func pageCSP(nonce string) string {
	return "default-src 'self'; style-src 'self' 'nonce-" + nonce + "'; img-src 'self' data:; " +
		"frame-ancestors 'none'; base-uri 'none'; form-action 'none'"
}

func newNonce() (string, error) {
	b := make([]byte, 18)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(b), nil
}

func (p *page) serve(w http.ResponseWriter, r *http.Request) {
	if p.tmpl == nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		io.WriteString(w, notBuilt)
		return
	}
	nonce, err := newNonce()
	if err != nil {
		writeError(w, http.StatusInternalServerError, codeInternal, "nonce: "+err.Error())
		return
	}
	var buf bytes.Buffer
	err = p.tmpl.Execute(&buf, pageData{Boot: pageBoot{
		Nonce: nonce, Quota: apps.DefaultQuota,
	}})
	if err != nil {
		writeError(w, http.StatusInternalServerError, codeInternal, "page: "+err.Error())
		return
	}
	w.Header().Set("Content-Security-Policy", pageCSP(nonce))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(buf.Bytes())
}

func (p *page) serveAsset(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	ctype, ok := assetTypes[path.Ext(name)]
	if !ok {
		notFound(w, "asset "+name)
		return
	}
	data, err := fs.ReadFile(p.assets, "assets/"+name)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrInvalid) {
		notFound(w, "asset "+name)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, codeInternal, err.Error())
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Write(data)
}
