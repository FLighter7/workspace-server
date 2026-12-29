package web

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/FLighter7/workspace-server/internal/apps"
	"github.com/FLighter7/workspace-server/internal/devices"
	"github.com/FLighter7/workspace-server/internal/pairing"
	"github.com/FLighter7/workspace-server/internal/upstream"
)

const testPort = 47801

var testNow = time.Date(2026, 11, 9, 15, 4, 5, 0, time.Local)

type configCall struct {
	name      *string
	udp, http *int
}

// fakeBackend records what the handler asks of it. Its errors mirror the real
// registries': AddApp and DeleteApp wrap the apps package's errors.
type fakeBackend struct {
	status    Status
	apps      []AppInfo
	devices   []DeviceInfo
	refusals  []pairing.Refusal
	configErr error
	deleteErr error

	configCalls []configCall
	added       []apps.App
	deleted     []string
	removed     []string
	issued      int

	autostarts   []bool // per SetAutostart
	autostartErr error

	// The server controls. calls lists them in order ("stop", "reset",
	// "delete", "restart"); onCall runs at each, so that a test can look at
	// the response written so far.
	calls      []string
	onCall     func(string)
	check      DataDirCheck
	checkErr   error
	checked    []string
	addErr     error    // AddApp fails with it
	dataDirs   []string // "<path> <verdict> <action>", per SetDataDir
	dataDirErr error
	change     DataDirChange // what SetDataDir answers

	upstream  UpstreamStatus
	linkErr   error
	linkCodes []string
	pairErr   error    // IssuePairing fails with it
	pairedFor []string // the machine of each IssuePairing

	machines  []MachineInfo
	moved     map[string]string // device id -> machine, per MoveDevice
	renameErr error
	// subordinate: the family's servers are left to the main's page.
	subordinate bool

	unlinks   int
	unlinkErr error
	forgotten bool

	promotes    []bool // force, per call
	promoteErr  error
	followed    bool
	handOvers   []string
	handOverErr error
	handedOver  bool

	resumed   []string // the apps resumed, per call
	resumeErr error

	quotas   []string // "<app>=<quota>", per call
	quotaErr error
	opened   []string // the apps whose folder was opened, per call
	openErr  error

	picks    []string // "<title>|<start>", per PickFolder
	picked   string   // the folder PickFolder returns
	pickErr  error
	pickWait bool // PickFolder waits for its context to end
}

func (f *fakeBackend) record(call string) {
	f.calls = append(f.calls, call)
	if f.onCall != nil {
		f.onCall(call)
	}
}

func (f *fakeBackend) Stop() { f.record("stop") }

func (f *fakeBackend) SetAutostart(on bool) (Autostart, error) {
	f.autostarts = append(f.autostarts, on)
	if f.autostartErr != nil {
		return Autostart{}, f.autostartErr
	}
	f.status.Autostart = Autostart{On: on}
	if on {
		f.status.Autostart.Program, f.status.Autostart.Folder = f.status.Program, f.status.DataDir
	}
	return f.status.Autostart, nil
}

func (f *fakeBackend) Upstream() UpstreamStatus { return f.upstream }

func (f *fakeBackend) UnlinkUpstream(ctx context.Context) (bool, error) {
	f.unlinks++
	if _, ok := ctx.Deadline(); !ok {
		return false, errors.New("no deadline")
	}
	return f.forgotten, f.unlinkErr
}

func (f *fakeBackend) PromoteUpstream(ctx context.Context, force bool) (bool, error) {
	f.promotes = append(f.promotes, force)
	if _, ok := ctx.Deadline(); !ok {
		return false, errors.New("no deadline")
	}
	return f.followed, f.promoteErr
}

func (f *fakeBackend) HandOver(ctx context.Context, serverID string) (bool, error) {
	f.handOvers = append(f.handOvers, serverID)
	if _, ok := ctx.Deadline(); !ok {
		return false, errors.New("no deadline")
	}
	return f.handedOver, f.handOverErr
}

// ResumeUpstream takes app out of the stopped list and lists it as synced,
// as the link's status then does.
func (f *fakeBackend) ResumeUpstream(app string) error {
	f.resumed = append(f.resumed, app)
	if f.resumeErr != nil {
		return f.resumeErr
	}
	f.upstream.Stopped = slices.DeleteFunc(f.upstream.Stopped, func(id string) bool { return id == app })
	f.upstream.Apps = append(f.upstream.Apps, app)
	return nil
}

func (f *fakeBackend) LinkUpstream(ctx context.Context, code string) error {
	f.linkCodes = append(f.linkCodes, code)
	if _, ok := ctx.Deadline(); !ok {
		return errors.New("no deadline")
	}
	if f.linkErr == nil {
		f.upstream = UpstreamStatus{Status: upstream.Status{Linked: true, ServerID: "MainServer01", Name: "Desk", Apps: []string{}}}
	}
	return f.linkErr
}

func (f *fakeBackend) Reset()        { f.record("reset") }
func (f *fakeBackend) DeleteServer() { f.record("delete") }
func (f *fakeBackend) Restart()      { f.record("restart") }

func (f *fakeBackend) CheckDataDir(path string) (DataDirCheck, error) {
	f.checked = append(f.checked, path)
	return f.check, f.checkErr
}

func (f *fakeBackend) SetDataDir(path, verdict, action string) (DataDirChange, error) {
	f.dataDirs = append(f.dataDirs, path+" "+verdict+" "+action)
	return f.change, f.dataDirErr
}

func newFake() *fakeBackend {
	at := time.Date(2026, 11, 8, 10, 0, 0, 0, time.UTC)
	return &fakeBackend{
		status: Status{
			Name: "Studio", ServerID: "AbCdEfGhIjKl",
			MDNSName: "0b7c2f1e-8d4a-4c7b-9a51-3f2e6d8c9b10.local", MDNSRunning: true,
			Addresses: []string{"192.168.1.20"}, UDPPort: 47800, HTTPPort: testPort,
			Program: "/Applications/ws/workspace-server",
			DataDir: "/Users/a/Data/WSSData", MainServer: true, Role: "main",
		},
		apps: []AppInfo{{
			App:   apps.App{ID: "todo", Name: "Todo", Quota: apps.DefaultQuota},
			Files: 1, Size: 12, Modified: &at, Devices: 1,
		}},
		devices: []DeviceInfo{{
			ID: "Q2xhdWRlUm9ja3Mx", App: "todo", Name: "iPhone",
			PairedAt: at, LastSeen: at, Connected: true,
		}},
	}
}

func (f *fakeBackend) Status() Status { return f.status }

func (f *fakeBackend) SetConfig(name *string, udp, http *int) error {
	f.configCalls = append(f.configCalls, configCall{name, udp, http})
	return f.configErr
}

func (f *fakeBackend) Apps() []AppInfo { return f.apps }

func (f *fakeBackend) AddApp(a apps.App) error {
	if f.addErr != nil {
		return f.addErr
	}
	if !apps.ValidID(a.ID) {
		return fmt.Errorf("%w: id %q", apps.ErrInvalid, a.ID)
	}
	if a.Quota != 0 && (a.Quota < apps.MinQuota || a.Quota > apps.MaxQuota) {
		return fmt.Errorf("%w: quota %d is out of range", apps.ErrInvalid, a.Quota)
	}
	for _, x := range f.apps {
		if x.ID == a.ID {
			return fmt.Errorf("%w: %q", apps.ErrExists, a.ID)
		}
	}
	f.added = append(f.added, a)
	f.apps = append(f.apps, AppInfo{App: a})
	return nil
}

func (f *fakeBackend) DeleteApp(id string, here bool) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	if here && !f.subordinate {
		return ErrOnMain
	}
	if here {
		id += " here"
	}
	for i, x := range f.apps {
		if x.ID == strings.TrimSuffix(id, " here") {
			f.apps = slices.Delete(f.apps, i, i+1)
			f.deleted = append(f.deleted, id)
			return nil
		}
	}
	return fmt.Errorf("%w: %q", apps.ErrNotFound, id)
}

func (f *fakeBackend) SetQuota(id string, quota int64) error {
	if f.quotaErr != nil {
		return f.quotaErr
	}
	for i, x := range f.apps {
		if x.ID != id {
			continue
		}
		if quota != 0 && (quota < apps.MinQuota || quota > apps.MaxQuota) {
			return fmt.Errorf("%w: quota %d is out of range", apps.ErrInvalid, quota)
		}
		f.apps[i].Quota = quota
		f.quotas = append(f.quotas, fmt.Sprintf("%s=%d", id, quota))
		return nil
	}
	return fmt.Errorf("%w: %q", apps.ErrNotFound, id)
}

func (f *fakeBackend) PickFolder(ctx context.Context, title, start string) (string, error) {
	f.picks = append(f.picks, title+"|"+start)
	if f.pickWait {
		<-ctx.Done()
		return "", ctx.Err()
	}
	return f.picked, f.pickErr
}

func (f *fakeBackend) OpenFolder(id string) error {
	if f.openErr != nil {
		return f.openErr
	}
	for _, x := range f.apps {
		if x.ID == id {
			f.opened = append(f.opened, id)
			return nil
		}
	}
	return fmt.Errorf("%w: %q", apps.ErrNotFound, id)
}

func (f *fakeBackend) Devices() []DeviceInfo { return f.devices }

func (f *fakeBackend) RenameServer(id, name string) error {
	if f.renameErr != nil {
		return f.renameErr
	}
	if f.subordinate {
		return ErrFamilyServer
	}
	for i, d := range f.devices {
		if d.ID == id && d.Kind == devices.KindServer {
			f.devices[i].Name = name
			return nil
		}
	}
	return devices.ErrNoDevice
}

func (f *fakeBackend) Machines() []MachineInfo { return f.machines }

func (f *fakeBackend) RenameMachine(id, name string) error {
	if f.renameErr != nil {
		return f.renameErr
	}
	for i, m := range f.machines {
		if m.ID == id {
			f.machines[i].Name = name
			return nil
		}
	}
	return devices.ErrNoMachine
}

func (f *fakeBackend) MoveDevice(id, machine string) (string, error) {
	if !slices.ContainsFunc(f.devices, func(d DeviceInfo) bool { return d.ID == id }) {
		return "", devices.ErrNoDevice
	}
	if machine != "" && !slices.ContainsFunc(f.machines, func(m MachineInfo) bool { return m.ID == machine }) {
		return "", devices.ErrNoMachine
	}
	if machine == "" {
		machine = "NewMachine"
	}
	if f.moved == nil {
		f.moved = map[string]string{}
	}
	f.moved[id] = machine
	return machine, nil
}

func (f *fakeBackend) RemoveMachine(id string, here bool) error {
	if here && !f.subordinate {
		return ErrOnMain
	}
	found := false
	f.devices = slices.DeleteFunc(f.devices, func(d DeviceInfo) bool {
		if d.Machine == id {
			found = true
			f.removed = append(f.removed, d.ID+map[bool]string{true: " here"}[here])
			return true
		}
		return false
	})
	if !found {
		return devices.ErrNoMachine
	}
	return nil
}

func (f *fakeBackend) RemoveDevice(id string, here bool) error {
	for i, d := range f.devices {
		if d.ID == id {
			if f.subordinate && d.Kind == devices.KindServer {
				return ErrFamilyServer
			}
			if here && !f.subordinate {
				return ErrOnMain
			}
			f.devices = slices.Delete(f.devices, i, i+1)
			f.removed = append(f.removed, id+map[bool]string{true: " here"}[here])
			return nil
		}
	}
	return devices.ErrNoDevice
}

// A deletion's scope: everywhere by default or by name, only here on a
// subordinate; only here on a main is 409 onMain, another scope 400.
func TestDeletionScope(t *testing.T) {
	f := newFake()
	f.devices = []DeviceInfo{
		{ID: "D1", App: "todo", Name: "iPhone Safari", Machine: "M1"},
		{ID: "D2", App: "todo", Name: "Windows Edge", Machine: "M2"},
		{ID: "D3", App: "notes", Name: "Windows Edge", Machine: "M2"},
	}
	h := newTestHandler(f)
	wantError(t, serve(h, request(http.MethodDelete, "/api/devices/D1?scope=here", "")), http.StatusConflict, "onMain")
	wantError(t, serve(h, request(http.MethodDelete, "/api/machines/M2?scope=here", "")), http.StatusConflict, "onMain")
	wantError(t, serve(h, request(http.MethodDelete, "/api/devices/D1?scope=nowhere", "")), http.StatusBadRequest, "invalid")
	if len(f.removed) != 0 {
		t.Fatalf("refused deletions reached the backend: %v", f.removed)
	}
	f.subordinate = true
	wantStatus(t, serve(h, request(http.MethodDelete, "/api/devices/D1?scope=here", "")), http.StatusNoContent)
	wantStatus(t, serve(h, request(http.MethodDelete, "/api/machines/M2?scope=here", "")), http.StatusNoContent)
	if want := []string{"D1 here", "D2 here", "D3 here"}; !reflect.DeepEqual(f.removed, want) {
		t.Errorf("removed %v, want %v", f.removed, want)
	}
	wantError(t, serve(h, request(http.MethodDelete, "/api/machines/M9?scope=family", "")), http.StatusNotFound, "notFound")

	f.subordinate = false
	wantError(t, serve(h, request(http.MethodDelete, "/api/apps/todo?scope=here", `{"confirm":"todo"}`)), http.StatusConflict, "onMain")
	f.subordinate = true
	wantStatus(t, serve(h, request(http.MethodDelete, "/api/apps/todo?scope=here", `{"confirm":"todo"}`)), http.StatusNoContent)
	if !reflect.DeepEqual(f.deleted, []string{"todo here"}) {
		t.Errorf("deleted %v, want todo only here", f.deleted)
	}
}

func (f *fakeBackend) IssuePairing(machine string) (string, time.Time, error) {
	f.pairedFor = append(f.pairedFor, machine)
	if f.pairErr != nil {
		return "", time.Time{}, f.pairErr
	}
	f.issued++
	code := pairing.EncodeCode(pairing.Code{
		V: 1, ID: f.status.ServerID, N: f.status.Name, P: "abcdefghijklmnopqrstuvwx",
		F: "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8", O: f.status.UDPPort,
		H: []string{f.status.MDNSName, "192.168.1.20"}, S: "c2VjcmV0c2VjcmV0c2VjcmV0",
	})
	return code, testNow.Add(10 * time.Minute), nil
}

func (f *fakeBackend) Refusals() []pairing.Refusal { return f.refusals }

func newTestHandler(f *fakeBackend) http.Handler {
	return newHandler(f, func() int { return testPort }, testUI)
}

// request builds a request the way the page sends it: to 127.0.0.1 on the
// page's port, with the marker header on every method but GET and HEAD.
func request(method, target, body string) *http.Request {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.Host = fmt.Sprintf("127.0.0.1:%d", testPort)
	if method != http.MethodGet && method != http.MethodHead {
		r.Header.Set("X-Workspace-Server", "1")
	}
	return r
}

func serve(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// wantError checks that w is a JSON error with the given status and code.
func wantError(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status = %d, want %d; body %q", w.Code, status, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	var e struct{ Error, Message string }
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
		t.Fatalf("error body %q is not JSON: %v", w.Body.String(), err)
	}
	if e.Error != code {
		t.Errorf("error = %q, want %q (message %q)", e.Error, code, e.Message)
	}
	if e.Message == "" {
		t.Errorf("error %q has no message", e.Error)
	}
}

func wantStatus(t *testing.T, w *httptest.ResponseRecorder, status int) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status = %d, want %d; body %q", w.Code, status, w.Body.String())
	}
}

// keysOf returns the sorted keys of a JSON object.
func keysOf(t *testing.T, obj map[string]any) []string {
	t.Helper()
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// --- The guard -------------------------------------------------------------

func TestGuardHost(t *testing.T) {
	h := newTestHandler(newFake())
	cases := []struct {
		host string
		want int
	}{
		{"evil.example", http.StatusForbidden},
		{"evil.example:47801", http.StatusForbidden},
		{"127.0.0.1:47801", http.StatusOK},
		{"localhost:47801", http.StatusOK},
		{"127.0.0.1", http.StatusForbidden},
		{"localhost", http.StatusForbidden},
		{"127.0.0.1:47802", http.StatusForbidden},
		{"[::1]:47801", http.StatusForbidden},
		{"192.168.1.20:47801", http.StatusForbidden},
		{"", http.StatusForbidden},
	}
	// The page and its assets are guarded too: DNS rebinding reads them.
	for _, path := range []string{"/", "/assets/index-abc123.js", "/api/status"} {
		for _, tc := range cases {
			r := request(http.MethodGet, path, "")
			r.Host = tc.host
			w := serve(h, r)
			if tc.want == http.StatusForbidden {
				wantError(t, w, http.StatusForbidden, "forbidden")
			} else if w.Code != tc.want {
				t.Errorf("GET %s with Host %q: status %d, want %d", path, tc.host, w.Code, tc.want)
			}
		}
	}
}

func TestGuardReadsThePortOnEveryRequest(t *testing.T) {
	port := testPort
	h := newHandler(newFake(), func() int { return port }, testUI)
	get := func(host string) int {
		r := request(http.MethodGet, "/api/status", "")
		r.Host = host
		return serve(h, r).Code
	}
	if c := get("127.0.0.1:47801"); c != http.StatusOK {
		t.Fatalf("before the change: status %d", c)
	}
	port = 50123
	if c := get("127.0.0.1:47801"); c != http.StatusForbidden {
		t.Errorf("old port after the change: status %d, want 403", c)
	}
	if c := get("localhost:50123"); c != http.StatusOK {
		t.Errorf("new port after the change: status %d, want 200", c)
	}
}

func TestGuardMutatingNeedsHeader(t *testing.T) {
	f := newFake()
	h := newTestHandler(f)

	r := request(http.MethodPost, "/api/pairing", "")
	r.Header.Del("X-Workspace-Server")
	wantError(t, serve(h, r), http.StatusForbidden, "forbidden")

	r = request(http.MethodPost, "/api/pairing", "")
	r.Header.Set("X-Workspace-Server", "0")
	wantError(t, serve(h, r), http.StatusForbidden, "forbidden")
	if f.issued != 0 {
		t.Fatalf("a refused request issued %d secrets", f.issued)
	}

	wantStatus(t, serve(h, request(http.MethodPost, "/api/pairing", "")), http.StatusOK)
	if f.issued != 1 {
		t.Errorf("issued = %d, want 1", f.issued)
	}

	// Every mutating route, and a CORS preflight, is refused without it and
	// never reaches the backend.
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPut, "/api/config", `{"udpPort":1}`},
		{http.MethodPut, "/api/autostart", `{"on":true}`},
		{http.MethodPost, "/api/apps", `{"id":"notes"}`},
		{http.MethodDelete, "/api/apps/todo", `{"confirm":"todo"}`},
		{http.MethodPut, "/api/apps/todo", `{"quota":2097152}`},
		{http.MethodPost, "/api/apps/todo/open", ""},
		{http.MethodPost, "/api/data-dir/pick", `{"title":"x"}`},
		{http.MethodDelete, "/api/devices/Q2xhdWRlUm9ja3Mx", ""},
		{http.MethodPost, "/api/devices/Q2xhdWRlUm9ja3Mx/move", `{"machine":""}`},
		{http.MethodPut, "/api/machines/M1", `{"name":"x"}`},
		{http.MethodDelete, "/api/machines/M1", ""},
		{http.MethodOptions, "/api/pairing", ""},
		{http.MethodPost, "/api/server/stop", ""},
		{http.MethodDelete, "/api/data", ""},
		{http.MethodDelete, "/api/server", ""},
		{http.MethodPut, "/api/data-dir", `{"path":"/x","verdict":"empty","action":"new"}`},
		{http.MethodPost, "/api/upstream", `{"code":"wsrv1.x"}`},
		{http.MethodDelete, "/api/upstream", ""},
		{http.MethodPost, "/api/upstream/resume", `{"app":"todo"}`},
	} {
		r := request(tc.method, tc.path, tc.body)
		r.Header.Del("X-Workspace-Server")
		w := serve(h, r)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s %s without the header: status %d, want 403", tc.method, tc.path, w.Code)
		}
	}
	if len(f.configCalls)+len(f.autostarts)+len(f.added)+len(f.deleted)+len(f.removed)+len(f.calls)+len(f.dataDirs)+len(f.linkCodes)+f.unlinks+len(f.resumed)+len(f.quotas)+len(f.opened)+len(f.moved) != 0 || f.issued != 1 {
		t.Errorf("refused requests reached the backend: %+v", f)
	}
}

func TestGuardOrigin(t *testing.T) {
	f := newFake()
	h := newTestHandler(f)
	for _, tc := range []struct {
		origin string
		want   int
	}{
		{"https://evil.example", http.StatusForbidden},
		{"http://127.0.0.1:47801", http.StatusOK},
		{"http://localhost:47801", http.StatusOK},
		{"null", http.StatusForbidden},
		{"", http.StatusForbidden},
		{"http://127.0.0.1:47802", http.StatusForbidden},
		{"https://127.0.0.1:47801", http.StatusForbidden},
		{"http://127.0.0.1:47801.evil.example", http.StatusForbidden},
	} {
		r := request(http.MethodGet, "/api/status", "")
		r.Header["Origin"] = []string{tc.origin}
		w := serve(h, r)
		if tc.want == http.StatusForbidden {
			wantError(t, w, http.StatusForbidden, "forbidden")
		} else if w.Code != tc.want {
			t.Errorf("Origin %q: status %d, want %d", tc.origin, w.Code, tc.want)
		}
	}

	// A foreign Origin is refused even with the marker header.
	r := request(http.MethodPost, "/api/pairing", "")
	r.Header.Set("Origin", "https://evil.example")
	wantError(t, serve(h, r), http.StatusForbidden, "forbidden")
	if f.issued != 0 {
		t.Errorf("a foreign Origin issued %d secrets", f.issued)
	}
	r = request(http.MethodPost, "/api/pairing", "")
	r.Header.Set("Origin", "http://localhost:47801")
	wantStatus(t, serve(h, r), http.StatusOK)

	// The server controls refuse a foreign Origin and a foreign Host.
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPut, "/api/autostart", `{"on":true}`},
		{http.MethodPost, "/api/server/stop", ""},
		{http.MethodDelete, "/api/data", ""},
		{http.MethodDelete, "/api/server", ""},
		{http.MethodPut, "/api/data-dir", `{"path":"/x","verdict":"empty","action":"new"}`},
		{http.MethodPost, "/api/upstream", `{"code":"wsrv1.x"}`},
		{http.MethodPost, "/api/upstream/resume", `{"app":"todo"}`},
	} {
		r := request(tc.method, tc.path, tc.body)
		r.Header.Set("Origin", "https://evil.example")
		wantError(t, serve(h, r), http.StatusForbidden, "forbidden")
		r = request(tc.method, tc.path, tc.body)
		r.Host = "evil.example:47801"
		wantError(t, serve(h, r), http.StatusForbidden, "forbidden")
	}
	if len(f.calls)+len(f.autostarts)+len(f.dataDirs)+len(f.resumed) != 0 {
		t.Errorf("refused requests reached the backend: %v %v %v", f.calls, f.dataDirs, f.resumed)
	}
}

// --- The server controls ---------------------------------------------------

// controlCall sends a request and reports the backend's calls, and whether
// the answer had been written and flushed when each call was made.
func controlCall(t *testing.T, f *fakeBackend, method, path, body string) (*httptest.ResponseRecorder, []bool) {
	t.Helper()
	h := newTestHandler(f)
	w := httptest.NewRecorder()
	var answered []bool
	f.onCall = func(string) { answered = append(answered, w.Code == http.StatusAccepted && w.Flushed) }
	h.ServeHTTP(w, request(method, path, body))
	return w, answered
}

func wantJSONBody(t *testing.T, w *httptest.ResponseRecorder, want string) {
	t.Helper()
	if got := strings.TrimSpace(w.Body.String()); got != want {
		t.Errorf("body %s, want %s", got, want)
	}
}

// The body is not read: the commands send {}, the page nothing.
func TestStopServer(t *testing.T) {
	for _, body := range []string{"", `{}`} {
		f := newFake()
		w, answered := controlCall(t, f, http.MethodPost, "/api/server/stop", body)
		wantStatus(t, w, http.StatusAccepted)
		wantJSONBody(t, w, `{"stopping":true}`)
		if !slices.Equal(f.calls, []string{"stop"}) || !slices.Equal(answered, []bool{true}) || len(f.autostarts) != 0 {
			t.Errorf("%q: calls %v (answered first %v), autostart %v; want [stop] after the answer", body, f.calls, answered, f.autostarts)
		}
	}
}

func TestSetAutostart(t *testing.T) {
	f := newFake()
	h := newTestHandler(f)
	for _, tc := range []struct{ body, want string }{
		{`{"on":true}`, `{"unavailable":"","on":true,"program":"/Applications/ws/workspace-server","folder":"/Users/a/Data/WSSData","other":false,"error":""}`},
		{`{"on":false}`, `{"unavailable":"","on":false,"program":"","folder":"","other":false,"error":""}`},
	} {
		w := serve(h, request(http.MethodPut, "/api/autostart", tc.body))
		wantStatus(t, w, http.StatusOK)
		wantJSONBody(t, w, tc.want)
	}
	if !slices.Equal(f.autostarts, []bool{true, false}) {
		t.Errorf("SetAutostart got %v", f.autostarts)
	}

	for _, body := range []string{``, `{}`, `{"on":"yes"}`, `{"on":true,"path":"/x"}`} {
		wantError(t, serve(h, request(http.MethodPut, "/api/autostart", body)), http.StatusBadRequest, "invalid")
	}
	if len(f.autostarts) != 2 {
		t.Errorf("a refused body reached the backend: %v", f.autostarts)
	}
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{ErrNoAutostart, http.StatusConflict, "unsupported"},
		{ErrBusy, http.StatusConflict, "busy"},
		{errors.New("schtasks: access denied"), http.StatusInternalServerError, "internal"},
	} {
		f.autostartErr = tc.err
		wantError(t, serve(h, request(http.MethodPut, "/api/autostart", `{"on":true}`)), tc.status, tc.code)
	}
}

func TestResetAndDeleteServer(t *testing.T) {
	for _, tc := range []struct{ path, call, body string }{
		{"/api/data", "reset", `{"restarting":true}`},
		{"/api/server", "delete", `{"stopping":true}`},
	} {
		f := newFake()
		w, answered := controlCall(t, f, http.MethodDelete, tc.path, "")
		wantStatus(t, w, http.StatusAccepted)
		wantJSONBody(t, w, tc.body)
		if !slices.Equal(f.calls, []string{tc.call}) || !slices.Equal(answered, []bool{true}) {
			t.Errorf("DELETE %s: calls %v (answered first %v), want [%s] after the answer", tc.path, f.calls, answered, tc.call)
		}
	}
	// The other methods on these paths are not routes.
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/data"}, {http.MethodGet, "/api/server"}, {http.MethodGet, "/api/server/stop"},
	} {
		f := newFake()
		if w, _ := controlCall(t, f, tc.method, tc.path, "{}"); w.Code != http.StatusMethodNotAllowed && w.Code != http.StatusNotFound {
			t.Errorf("%s %s = %d, want 405 or 404", tc.method, tc.path, w.Code)
		}
		if len(f.calls) != 0 {
			t.Errorf("%s %s reached the backend", tc.method, tc.path)
		}
	}
}

func TestCheckDataDir(t *testing.T) {
	f := newFake()
	f.check = DataDirCheck{
		Path: "/Users/a/New", Folder: "/Users/a/New/WSSData", Verdict: "server",
		Current: []AppData{{ID: "todo", Size: 12}}, Target: []AppData{},
		Server: &FoundServer{Name: "Attic", Devices: 3, Copy: true},
	}
	h := newTestHandler(f)
	w := serve(h, withMarker(request(http.MethodGet, "/api/data-dir?path=%2FUsers%2Fa%2FNew", "")))
	wantStatus(t, w, http.StatusOK)
	wantJSONBody(t, w, `{"path":"/Users/a/New","folder":"/Users/a/New/WSSData","verdict":"server","message":"","current":[{"id":"todo","size":12}],"target":[],"server":{"name":"Attic","devices":3,"copy":true}}`)
	if !slices.Equal(f.checked, []string{"/Users/a/New"}) {
		t.Errorf("checked %v", f.checked)
	}

	wantError(t, serve(h, withMarker(request(http.MethodGet, "/api/data-dir", ""))), http.StatusBadRequest, "invalid")

	// It touches the file system (a probe file) and reveals what exists, so
	// a GET from another site, which an <img> can send without Origin, must
	// not reach it: it needs the marker header like the mutating routes.
	r := request(http.MethodGet, "/api/data-dir?path=%2Fx", "")
	f.checked = nil
	wantError(t, serve(h, r), http.StatusForbidden, "forbidden")
	if len(f.checked) != 0 {
		t.Errorf("a GET without the header reached the backend")
	}
	f.checkErr = errors.New("cannot read the current data")
	wantError(t, serve(h, withMarker(request(http.MethodGet, "/api/data-dir?path=%2Fx", ""))), http.StatusInternalServerError, "internal")

	// Nil lists are [] in JSON.
	f.check, f.checkErr = DataDirCheck{Path: "/x", Verdict: "empty"}, nil
	w = serve(h, withMarker(request(http.MethodGet, "/api/data-dir?path=%2Fx", "")))
	wantJSONBody(t, w, `{"path":"/x","folder":"","verdict":"empty","message":"","current":[],"target":[],"server":null}`)
}

func TestSetDataDir(t *testing.T) {
	f := newFake()
	f.change = DataDirChange{Restarting: true, HTTPPort: 5000}
	w, answered := controlCall(t, f, http.MethodPut, "/api/data-dir", `{"path":"/Users/a/New","verdict":"server","action":"open"}`)
	wantStatus(t, w, http.StatusAccepted)
	wantJSONBody(t, w, `{"restarting":true,"httpPort":5000}`)
	if !slices.Equal(f.dataDirs, []string{"/Users/a/New server open"}) || !slices.Equal(f.calls, []string{"restart"}) || !slices.Equal(answered, []bool{true}) {
		t.Errorf("dataDirs %v, calls %v (answered first %v); want the change, then the restart after the answer", f.dataDirs, f.calls, answered)
	}

	// The open folder: nothing to do, no restart.
	f = newFake()
	f.change = DataDirChange{HTTPPort: testPort}
	w, _ = controlCall(t, f, http.MethodPut, "/api/data-dir", `{"path":"/Users/a/Data","verdict":"same","action":"open"}`)
	wantStatus(t, w, http.StatusOK)
	wantJSONBody(t, w, `{"restarting":false,"httpPort":47801}`)
	if len(f.calls) != 0 {
		t.Errorf("calls %v, want none", f.calls)
	}

	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{fmt.Errorf("%w: it now holds data", ErrDataChanged), http.StatusConflict, "changed"},
		{fmt.Errorf("%w: not absolute", ErrDataInvalid), http.StatusBadRequest, "invalid"},
		{fmt.Errorf("%w: a change is under way", ErrBusy), http.StatusConflict, "busy"},
		{errors.New("disk on fire"), http.StatusInternalServerError, "internal"},
	} {
		f := newFake()
		f.dataDirErr = tc.err
		w, _ := controlCall(t, f, http.MethodPut, "/api/data-dir", `{"path":"/x","verdict":"empty","action":"new"}`)
		wantError(t, w, tc.status, tc.code)
		if len(f.calls) != 0 {
			t.Errorf("%v: calls %v, want no restart", tc.err, f.calls)
		}
	}

	// The page names the folder, what it saw there, and what to do with it.
	for _, body := range []string{
		`{"path":"/x","verdict":"empty"}`,
		`{"path":"/x","action":"new"}`,
		`{"verdict":"empty","action":"new"}`,
		`{"path":"/x","verdict":"empty","action":"new","name":"Attic"}`,
		``,
	} {
		f = newFake()
		w, _ = controlCall(t, f, http.MethodPut, "/api/data-dir", body)
		wantError(t, w, http.StatusBadRequest, "invalid")
		if len(f.dataDirs)+len(f.calls) != 0 {
			t.Errorf("%s reached the backend", body)
		}
	}
}

// Without a server folder the page and the choice of one work, behind the
// same guard; everything about a server says that there is none.
func TestFolderHandler(t *testing.T) {
	f := newFake()
	f.status = Status{HTTPPort: testPort, Wanted: &WantedFolder{Path: "/x/WSSData", Reason: "not there"}, Suggested: "/Users/a/workspace-server"}
	f.change = DataDirChange{Restarting: true, HTTPPort: testPort}
	h := newFolderHandler(f, func() int { return testPort }, testUI)

	wantStatus(t, serve(h, request(http.MethodGet, "/", "")), http.StatusOK)
	w := serve(h, request(http.MethodGet, "/api/status", ""))
	wantStatus(t, w, http.StatusOK)
	var st map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if want := map[string]any{"path": "/x/WSSData", "reason": "not there"}; st["dataDir"] != "" || !reflect.DeepEqual(st["wanted"], want) {
		t.Errorf("status %v, want no dataDir and the wanted folder", st)
	}
	wantStatus(t, serve(h, withMarker(request(http.MethodGet, "/api/data-dir?path=%2Fx", ""))), http.StatusOK)
	wantStatus(t, serve(h, request(http.MethodPost, "/api/data-dir/pick", `{"title":"x"}`)), http.StatusOK)
	wantStatus(t, serve(h, request(http.MethodPut, "/api/data-dir", `{"path":"/x","verdict":"empty","action":"new"}`)), http.StatusAccepted)
	wantStatus(t, serve(h, request(http.MethodPost, "/api/server/stop", `{}`)), http.StatusAccepted)
	if !slices.Equal(f.calls, []string{"restart", "stop"}) {
		t.Errorf("calls %v", f.calls)
	}

	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/apps"}, {http.MethodGet, "/api/devices"}, {http.MethodPost, "/api/pairing"},
		{http.MethodPut, "/api/config"}, {http.MethodDelete, "/api/server"}, {http.MethodDelete, "/api/data"},
	} {
		wantError(t, serve(h, request(tc.method, tc.path, "{}")), http.StatusConflict, "noFolder")
	}
	r := request(http.MethodPut, "/api/data-dir", `{"path":"/x","verdict":"empty","action":"new"}`)
	r.Header.Set("Origin", "https://evil.example")
	wantError(t, serve(h, r), http.StatusForbidden, "forbidden")
	wantError(t, serve(h, request(http.MethodGet, "/nope", "")), http.StatusNotFound, "notFound")
	if len(f.dataDirs) != 1 {
		t.Errorf("changes %v, want the one from the page", f.dataDirs)
	}
}

func TestSecurityHeaders(t *testing.T) {
	h := newTestHandler(newFake())
	foreign := request(http.MethodGet, "/", "")
	foreign.Host = "evil.example"
	for name, r := range map[string]*http.Request{
		"page":      request(http.MethodGet, "/", ""),
		"asset":     request(http.MethodGet, "/assets/index-abc123.css", ""),
		"api":       request(http.MethodGet, "/api/apps", ""),
		"not found": request(http.MethodGet, "/nope", ""),
		"forbidden": foreign,
	} {
		w := serve(h, r)
		hd := w.Header()
		if got := hd.Get("X-Frame-Options"); got != "DENY" {
			t.Errorf("%s: X-Frame-Options = %q", name, got)
		}
		csp := hd.Get("Content-Security-Policy")
		for _, want := range []string{"default-src 'self'", "frame-ancestors 'none'", "img-src 'self' data:"} {
			if !strings.Contains(csp, want) {
				t.Errorf("%s: Content-Security-Policy %q lacks %q", name, csp, want)
			}
		}
		if got := hd.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s: X-Content-Type-Options = %q", name, got)
		}
		if got := hd.Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s: Cache-Control = %q", name, got)
		}
		// no-referrer could make the page's own writes carry Origin: null,
		// which the guard refuses.
		if got := hd.Get("Referrer-Policy"); got != "same-origin" {
			t.Errorf("%s: Referrer-Policy = %q, want same-origin", name, got)
		}
		for k := range hd {
			if strings.HasPrefix(strings.ToLower(k), "access-control-") {
				t.Errorf("%s: sent CORS header %s", name, k)
			}
		}
	}
}

// --- The API ---------------------------------------------------------------

func TestPairingResponse(t *testing.T) {
	h := newTestHandler(newFake())
	w := serve(h, request(http.MethodPost, "/api/pairing", ""))
	wantStatus(t, w, http.StatusOK)
	var resp struct {
		Code      string    `json:"code"`
		ExpiresAt time.Time `json:"expiresAt"`
		QR        string    `json:"qr"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(resp.Code, "wsrv1.") {
		t.Errorf("code = %q, want the wsrv1. prefix", resp.Code)
	}
	if _, err := pairing.DecodeCode(resp.Code); err != nil {
		t.Errorf("code does not decode: %v", err)
	}
	if !resp.ExpiresAt.Equal(testNow.Add(10 * time.Minute)) {
		t.Errorf("expiresAt = %v, want %v", resp.ExpiresAt, testNow.Add(10*time.Minute))
	}
	const prefix = "data:image/png;base64,"
	if !strings.HasPrefix(resp.QR, prefix) {
		t.Fatalf("qr = %.40q..., want the %s prefix", resp.QR, prefix)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(resp.QR, prefix))
	if err != nil {
		t.Fatalf("qr is not base64: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("qr is not a PNG: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 512 || b.Dy() != 512 {
		t.Errorf("qr is %dx%d, want 512x512", b.Dx(), b.Dy())
	}
}

func TestAddAppValidation(t *testing.T) {
	f := newFake()
	h := newTestHandler(f)
	post := func(body string) *httptest.ResponseRecorder {
		return serve(h, request(http.MethodPost, "/api/apps", body))
	}

	wantError(t, post(`{"id":"Bad"}`), http.StatusBadRequest, "invalid")
	wantError(t, post(`{"id":"todo"}`), http.StatusBadRequest, "exists")
	// A range the backend refuses maps to invalid too.
	wantError(t, post(`{"id":"notes","quota":1}`), http.StatusBadRequest, "invalid")
	// The fields of the store before the files plan are unknown now.
	wantError(t, post(`{"id":"notes","maxBytes":2097152}`), http.StatusBadRequest, "invalid")
	wantError(t, post(`{"id":"notes","history":5}`), http.StatusBadRequest, "invalid")
	wantError(t, post(`{"id":`), http.StatusBadRequest, "invalid")
	wantError(t, post(`{"id":"notes","colour":"red"}`), http.StatusBadRequest, "invalid")
	wantError(t, post(`{"id":"notes"} {"id":"more"}`), http.StatusBadRequest, "invalid")
	wantError(t, post(""), http.StatusBadRequest, "invalid")
	if len(f.added) != 0 {
		t.Fatalf("refused adds reached the backend: %+v", f.added)
	}

	wantStatus(t, post(`{"id":"notes","name":"Notes","quota":2097152}`), http.StatusCreated)
	wantStatus(t, post(`{"id":"files","quota":3145728}`), http.StatusCreated)
	// "Add it?" posts only the id; the registry fills in the defaults.
	wantStatus(t, post(`{"id":"from-phone"}`), http.StatusCreated)
	want := []apps.App{{ID: "notes", Name: "Notes", Quota: 2 << 20}, {ID: "files", Quota: 3 << 20}, {ID: "from-phone"}}
	if !reflect.DeepEqual(f.added, want) {
		t.Errorf("added = %+v, want %+v", f.added, want)
	}

	// Any other failure, such as a disk that refuses apps.json, is internal.
	f.addErr = errors.New("write apps.json: disk full")
	wantError(t, post(`{"id":"more"}`), http.StatusInternalServerError, "internal")
}

func TestDeleteAppNeedsConfirm(t *testing.T) {
	f := newFake()
	h := newTestHandler(f)
	del := func(path, body string) *httptest.ResponseRecorder {
		return serve(h, request(http.MethodDelete, path, body))
	}

	wantError(t, del("/api/apps/todo", `{"confirm":"tod"}`), http.StatusBadRequest, "confirmMismatch")
	wantError(t, del("/api/apps/todo", `{"confirm":"TODO"}`), http.StatusBadRequest, "confirmMismatch")
	wantError(t, del("/api/apps/todo", `{}`), http.StatusBadRequest, "confirmMismatch")
	wantError(t, del("/api/apps/todo", ""), http.StatusBadRequest, "invalid")
	if len(f.deleted) != 0 {
		t.Fatalf("DeleteApp called without a matching confirm: %v", f.deleted)
	}

	wantStatus(t, del("/api/apps/todo", `{"confirm":"todo"}`), http.StatusNoContent)
	if !reflect.DeepEqual(f.deleted, []string{"todo"}) {
		t.Errorf("deleted = %v, want [todo]", f.deleted)
	}

	// The backend's ErrNotFound is 404; an id that cannot exist never reaches it.
	wantError(t, del("/api/apps/todo", `{"confirm":"todo"}`), http.StatusNotFound, "notFound")
	wantError(t, del("/api/apps/Bad", `{"confirm":"Bad"}`), http.StatusNotFound, "notFound")
	wantError(t, del("/api/apps/a%2Fb", `{"confirm":"a/b"}`), http.StatusNotFound, "notFound")

	f.deleteErr = errors.New("remove apps/notes: permission denied")
	wantError(t, del("/api/apps/notes", `{"confirm":"notes"}`), http.StatusInternalServerError, "internal")
}

// PUT /api/apps/{id} changes the quota, and nothing else: the backend's
// refusals map to their codes.
func TestSetAppQuota(t *testing.T) {
	f := newFake()
	h := newTestHandler(f)
	put := func(path, body string) *httptest.ResponseRecorder {
		return serve(h, request(http.MethodPut, path, body))
	}

	wantStatus(t, put("/api/apps/todo", `{"quota":2097152}`), http.StatusNoContent)
	wantStatus(t, put("/api/apps/todo", `{"quota":0}`), http.StatusNoContent)
	if want := []string{"todo=2097152", "todo=0"}; !slices.Equal(f.quotas, want) {
		t.Errorf("quotas = %v, want %v", f.quotas, want)
	}

	f.quotas = nil
	wantError(t, put("/api/apps/todo", `{}`), http.StatusBadRequest, "invalid")
	wantError(t, put("/api/apps/todo", `{"quota":"big"}`), http.StatusBadRequest, "invalid")
	wantError(t, put("/api/apps/todo", `{"quota":1,"name":"x"}`), http.StatusBadRequest, "invalid")
	wantError(t, put("/api/apps/todo", ""), http.StatusBadRequest, "invalid")
	wantError(t, put("/api/apps/todo", `{"quota":1}`), http.StatusBadRequest, "invalid")
	wantError(t, put("/api/apps/none", `{"quota":2097152}`), http.StatusNotFound, "notFound")
	wantError(t, put("/api/apps/Bad", `{"quota":2097152}`), http.StatusNotFound, "notFound")
	if len(f.quotas) != 0 {
		t.Errorf("refused changes reached the backend: %v", f.quotas)
	}

	f.quotaErr = errors.New("write apps.json: disk full")
	wantError(t, put("/api/apps/todo", `{"quota":2097152}`), http.StatusInternalServerError, "internal")
}

// POST /api/apps/{id}/open asks the backend to open the app's folder; an
// app it does not serve is 404, a failure to open is internal.
func TestOpenAppFolder(t *testing.T) {
	f := newFake()
	h := newTestHandler(f)
	open := func(path string) *httptest.ResponseRecorder {
		return serve(h, request(http.MethodPost, path, ""))
	}

	wantStatus(t, open("/api/apps/todo/open"), http.StatusNoContent)
	if !slices.Equal(f.opened, []string{"todo"}) {
		t.Errorf("opened = %v, want [todo]", f.opened)
	}
	wantError(t, open("/api/apps/none/open"), http.StatusNotFound, "notFound")
	wantError(t, open("/api/apps/Bad/open"), http.StatusNotFound, "notFound")
	wantError(t, open("/api/apps/..%2F..%2Fx/open"), http.StatusNotFound, "notFound")
	if w := serve(h, request(http.MethodGet, "/api/apps/todo/open", "")); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET .../open = %d, want 405", w.Code)
	}
	// The download of the store before the files plan is gone.
	wantError(t, serve(h, request(http.MethodGet, "/api/apps/todo/document", "")), http.StatusNotFound, "notFound")
	if !slices.Equal(f.opened, []string{"todo"}) {
		t.Errorf("opened = %v after the refusals, want [todo]", f.opened)
	}

	f.openErr = errors.New("opening a folder is not supported on plan9")
	wantError(t, open("/api/apps/todo/open"), http.StatusInternalServerError, "internal")
}

// POST /api/data-dir/pick shows the folder window with the page's title,
// cut to titleRunes, and answers the folder chosen, or null without a
// choice; a window open already is 409, none on this system 501.
func TestPickFolder(t *testing.T) {
	f := newFake()
	h := newTestHandler(f)
	pick := func(body string) *httptest.ResponseRecorder {
		return serve(h, request(http.MethodPost, "/api/data-dir/pick", body))
	}
	path := func(w *httptest.ResponseRecorder) *string {
		t.Helper()
		wantStatus(t, w, http.StatusOK)
		var got struct{ Path *string }
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("body %q: %v", w.Body.String(), err)
		}
		return got.Path
	}

	f.picked = `D:\Data`
	if got := path(pick(`{"title":"Choose the server folder","start":"C:\\ws"}`)); got == nil || *got != `D:\Data` {
		t.Errorf("path = %v, want D:\\Data", got)
	}
	f.picked = ""
	if got := path(pick(`{"title":"Choose"}`)); got != nil {
		t.Errorf("path = %q without a choice, want null", *got)
	}
	long := strings.Repeat("я", titleRunes+5)
	path(pick(`{"title":"` + long + `"}`))
	want := []string{`Choose the server folder|C:\ws`, "Choose|", strings.Repeat("я", titleRunes) + "|"}
	if !slices.Equal(f.picks, want) {
		t.Errorf("picks = %q, want %q", f.picks, want)
	}

	wantError(t, pick(`{"title":1}`), http.StatusBadRequest, "invalid")
	wantError(t, pick(`{"folder":"x"}`), http.StatusBadRequest, "invalid")
	f.pickErr = ErrPickerOpen
	wantError(t, pick(`{}`), http.StatusConflict, "pickerOpen")
	f.pickErr = ErrNoPicker
	wantError(t, pick(`{}`), http.StatusNotImplemented, "unsupported")
	f.pickErr = errors.New("choose a folder: show the window: Access is denied.")
	wantError(t, pick(`{}`), http.StatusInternalServerError, "internal")
}

// A page that gives up on the folder window ends the backend's wait, which
// closes the window, and gets no answer.
func TestPickFolderGivenUp(t *testing.T) {
	f := newFake()
	f.pickWait = true
	h := newTestHandler(f)
	ctx, cancel := context.WithCancel(context.Background())
	r := request(http.MethodPost, "/api/data-dir/pick", `{"title":"x"}`).WithContext(ctx)
	done := make(chan *httptest.ResponseRecorder)
	go func() { done <- serve(h, r) }()
	cancel()
	select {
	case w := <-done:
		if w.Body.Len() != 0 {
			t.Errorf("answered %d %q to a page that is gone", w.Code, w.Body.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the request did not end with its context")
	}
}

func TestConfig(t *testing.T) {
	f := newFake()
	h := newTestHandler(f)
	put := func(body string) *httptest.ResponseRecorder {
		return serve(h, request(http.MethodPut, "/api/config", body))
	}

	wantStatus(t, put(`{"name":"Attic","udpPort":47900}`), http.StatusNoContent)
	wantStatus(t, put(`{"httpPort":8080}`), http.StatusNoContent)
	wantStatus(t, put(`{}`), http.StatusNoContent)
	if len(f.configCalls) != 3 {
		t.Fatalf("SetConfig called %d times, want 3", len(f.configCalls))
	}
	c := f.configCalls[0]
	if c.name == nil || *c.name != "Attic" || c.udp == nil || *c.udp != 47900 || c.http != nil {
		t.Errorf("first call = %s", describe(c))
	}
	c = f.configCalls[1]
	if c.name != nil || c.udp != nil || c.http == nil || *c.http != 8080 {
		t.Errorf("second call = %s", describe(c))
	}
	c = f.configCalls[2]
	if c.name != nil || c.udp != nil || c.http != nil {
		t.Errorf("third call = %s", describe(c))
	}

	f.configErr = errors.New("udpPort and httpPort must differ, both are 47801")
	w := put(`{"udpPort":47801}`)
	wantError(t, w, http.StatusBadRequest, "invalid")
	if !strings.Contains(w.Body.String(), "must differ") {
		t.Errorf("the backend's reason is missing: %s", w.Body.String())
	}

	f.configCalls = nil
	wantError(t, put(`{"udpPort":"x"}`), http.StatusBadRequest, "invalid")
	wantError(t, put(`{"port":1}`), http.StatusBadRequest, "invalid")
	big := `{"name":"` + strings.Repeat("a", 70<<10) + `"}`
	wantError(t, put(big), http.StatusBadRequest, "invalid")
	if len(f.configCalls) != 0 {
		t.Errorf("malformed bodies reached the backend: %d calls", len(f.configCalls))
	}
}

func describe(c configCall) string {
	s := func(p *string) string {
		if p == nil {
			return "nil"
		}
		return fmt.Sprintf("%q", *p)
	}
	i := func(p *int) string {
		if p == nil {
			return "nil"
		}
		return fmt.Sprint(*p)
	}
	return fmt.Sprintf("{name %s udp %s http %s}", s(c.name), i(c.udp), i(c.http))
}

func TestRemoveDevice(t *testing.T) {
	f := newFake()
	h := newTestHandler(f)
	wantError(t, serve(h, request(http.MethodDelete, "/api/devices/nope", "")), http.StatusNotFound, "notFound")
	wantStatus(t, serve(h, request(http.MethodDelete, "/api/devices/Q2xhdWRlUm9ja3Mx", "")), http.StatusNoContent)
	if !reflect.DeepEqual(f.removed, []string{"Q2xhdWRlUm9ja3Mx"}) {
		t.Errorf("removed = %v", f.removed)
	}
}

// The machines devices of apps are paired on: listed, renamed, removed with
// their devices, and joined or left by moving a device.
func TestMachines(t *testing.T) {
	f := newFake()
	f.machines = []MachineInfo{{ID: "M1", Name: "iPhone"}, {ID: "M2", Name: "Windows"}}
	f.devices = []DeviceInfo{
		{ID: "D1", App: "todo", Name: "iPhone Safari", Machine: "M1"},
		{ID: "D2", App: "notes", Name: "iPhone Safari", Machine: "M1"},
		{ID: "D3", App: "todo", Name: "Windows Edge", Machine: "M2"},
	}
	h := newTestHandler(f)

	w := serve(h, request(http.MethodGet, "/api/machines", ""))
	wantStatus(t, w, http.StatusOK)
	var list []MachineInfo
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || !reflect.DeepEqual(list, f.machines) {
		t.Errorf("GET /api/machines = %s (%v)", w.Body, err)
	}
	if empty := serve(newTestHandler(newFake()), request(http.MethodGet, "/api/machines", "")); strings.TrimSpace(empty.Body.String()) != "[]" {
		t.Errorf("no machines = %s, want []", empty.Body)
	}

	wantStatus(t, serve(h, request(http.MethodPut, "/api/machines/M1", `{"name":"Alex's phone"}`)), http.StatusNoContent)
	if f.machines[0].Name != "Alex's phone" {
		t.Errorf("rename: machines = %+v", f.machines)
	}
	wantError(t, serve(h, request(http.MethodPut, "/api/machines/nope", `{"name":"x"}`)), http.StatusNotFound, "notFound")
	wantError(t, serve(h, request(http.MethodPut, "/api/machines/M1", `{}`)), http.StatusBadRequest, "invalid")
	f.renameErr = devices.ErrInvalidName
	wantError(t, serve(h, request(http.MethodPut, "/api/machines/M1", `{"name":" "}`)), http.StatusBadRequest, "invalid")
	f.renameErr = nil

	w = serve(h, request(http.MethodPost, "/api/devices/D3/move", `{"machine":"M1"}`))
	wantStatus(t, w, http.StatusOK)
	if strings.TrimSpace(w.Body.String()) != `{"machine":"M1"}` || f.moved["D3"] != "M1" {
		t.Errorf("move to M1 = %s, moved %v", w.Body, f.moved)
	}
	w = serve(h, request(http.MethodPost, "/api/devices/D2/move", `{"machine":""}`))
	if strings.TrimSpace(w.Body.String()) != `{"machine":"NewMachine"}` {
		t.Errorf("move to a new machine = %s", w.Body)
	}
	wantError(t, serve(h, request(http.MethodPost, "/api/devices/nope/move", `{"machine":"M1"}`)), http.StatusNotFound, "notFound")
	wantError(t, serve(h, request(http.MethodPost, "/api/devices/D1/move", `{"machine":"nope"}`)), http.StatusNotFound, "notFound")
	wantError(t, serve(h, request(http.MethodPost, "/api/devices/D1/move", `{}`)), http.StatusBadRequest, "invalid")

	wantStatus(t, serve(h, request(http.MethodDelete, "/api/machines/M1", "")), http.StatusNoContent)
	if !reflect.DeepEqual(f.removed, []string{"D1", "D2"}) {
		t.Errorf("removing M1 removed %v, want its devices", f.removed)
	}
	wantError(t, serve(h, request(http.MethodDelete, "/api/machines/M1", "")), http.StatusNotFound, "notFound")
}

// A linked server takes a name of the user's; a device of an app takes none.
func TestRenameServer(t *testing.T) {
	f := newFake()
	f.devices = []DeviceInfo{
		{ID: "S1", Kind: devices.KindServer, Name: "Laptop"},
		{ID: "D1", App: "todo", Name: "iPhone Safari", Machine: "M1"},
	}
	h := newTestHandler(f)

	wantStatus(t, serve(h, request(http.MethodPut, "/api/devices/S1", `{"name":"Work laptop"}`)), http.StatusNoContent)
	if f.devices[0].Name != "Work laptop" {
		t.Errorf("rename: devices = %+v", f.devices)
	}
	wantError(t, serve(h, request(http.MethodPut, "/api/devices/D1", `{"name":"x"}`)), http.StatusNotFound, "notFound")
	wantError(t, serve(h, request(http.MethodPut, "/api/devices/nope", `{"name":"x"}`)), http.StatusNotFound, "notFound")
	wantError(t, serve(h, request(http.MethodPut, "/api/devices/S1", `{}`)), http.StatusBadRequest, "invalid")
	f.renameErr = devices.ErrInvalidName
	wantError(t, serve(h, request(http.MethodPut, "/api/devices/S1", `{"name":" "}`)), http.StatusBadRequest, "invalid")
	f.renameErr = nil

	// A subordinate shows the family's servers, and leaves them to the
	// main's page.
	f.subordinate = true
	wantError(t, serve(h, request(http.MethodPut, "/api/devices/S1", `{"name":"x"}`)), http.StatusConflict, "notMain")
	wantError(t, serve(h, request(http.MethodDelete, "/api/devices/S1", "")), http.StatusConflict, "notMain")
	wantStatus(t, serve(h, request(http.MethodDelete, "/api/devices/D1", "")), http.StatusNoContent)
}

// A pairing code is issued for the machine the body names, or for a new one
// when there is no body.
func TestPairingForAMachine(t *testing.T) {
	f := newFake()
	h := newTestHandler(f)
	wantStatus(t, serve(h, request(http.MethodPost, "/api/pairing", "")), http.StatusOK)
	wantStatus(t, serve(h, request(http.MethodPost, "/api/pairing", `{"machine":"M1"}`)), http.StatusOK)
	if want := []string{"", "M1"}; !reflect.DeepEqual(f.pairedFor, want) {
		t.Errorf("codes issued for %q, want %q", f.pairedFor, want)
	}
	wantError(t, serve(h, request(http.MethodPost, "/api/pairing", `{"machine":1}`)), http.StatusBadRequest, "invalid")
}

func TestJSONShape(t *testing.T) {
	f := newFake()
	f.refusals = []pairing.Refusal{{App: "notes", Device: "Pixel", At: testNow}}
	h := newTestHandler(f)

	getObject := func(path string) map[string]any {
		w := serve(h, request(http.MethodGet, path, ""))
		wantStatus(t, w, http.StatusOK)
		var v map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		return v
	}
	getList := func(path string) []map[string]any {
		w := serve(h, request(http.MethodGet, path, ""))
		wantStatus(t, w, http.StatusOK)
		var v []map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		if len(v) != 1 {
			t.Fatalf("GET %s: %d items, want 1", path, len(v))
		}
		return v
	}

	for path, want := range map[string][]string{
		"/api/status":   {"addresses", "autostart", "dataDir", "dataFree", "folderPicker", "httpPort", "lastError", "listening", "mainServer", "mdnsName", "mdnsRunning", "name", "program", "role", "serverId", "suggested", "term", "udpPort", "wanted"},
		"/api/upstream": {"apps", "connected", "halted", "linked", "subordinates", "term"},
	} {
		if got := keysOf(t, getObject(path)); !reflect.DeepEqual(got, want) {
			t.Errorf("GET %s keys = %v, want %v", path, got, want)
		}
	}
	for path, want := range map[string][]string{
		"/api/apps":             {"devices", "diverged", "files", "folder", "id", "modified", "name", "quota", "size"},
		"/api/devices":          {"app", "connected", "id", "lastSeen", "name", "pairedAt"},
		"/api/pairing/refusals": {"app", "at", "device"},
	} {
		if got := keysOf(t, getList(path)[0]); !reflect.DeepEqual(got, want) {
			t.Errorf("GET %s keys = %v, want %v", path, got, want)
		}
	}
	// A server-kind device: its kind, and what it announced, without its
	// password and fingerprint.
	f.devices = []DeviceInfo{{
		ID: "SrvDevice0000001", Kind: "server", Name: "Laptop", PairedAt: testNow, LastSeen: testNow,
		Server: &LinkedServer{ServerID: "Lp7tOp0123ab", Name: "Laptop", Port: 47801, Hosts: []string{"x.local", "192.168.1.30"}},
	}}
	server := getList("/api/devices")[0]
	if got, want := keysOf(t, server), []string{"app", "connected", "id", "kind", "lastSeen", "name", "pairedAt", "server"}; !reflect.DeepEqual(got, want) {
		t.Errorf("a server-kind device's keys = %v, want %v", got, want)
	}
	if got, want := keysOf(t, server["server"].(map[string]any)), []string{"hosts", "name", "port", "serverId"}; !reflect.DeepEqual(got, want) {
		t.Errorf("what it announced has keys %v, want %v", got, want)
	}
	if got := getList("/api/apps")[0]["modified"]; got != "2026-11-08T10:00:00Z" {
		t.Errorf("modified = %v, want RFC 3339", got)
	}
	if got, ok := getList("/api/apps")[0]["diverged"].([]any); !ok || len(got) != 0 {
		t.Errorf("diverged with none = %#v, want []", got)
	}
	// A divergence names the other server; a sync the quota holds says so.
	f.apps[0].Diverged = []Divergence{{ServerID: "Lp7tOp0123ab", Name: "Laptop", Since: "2026-11-08T10:00:00Z"}}
	f.apps[0].Failing = "quota"
	app := getList("/api/apps")[0]
	if got, want := keysOf(t, app["diverged"].([]any)[0].(map[string]any)), []string{"name", "serverId", "since"}; !reflect.DeepEqual(got, want) {
		t.Errorf("a divergence's keys = %v, want %v", got, want)
	}
	if app["failing"] != "quota" {
		t.Errorf("failing = %v, want quota", app["failing"])
	}

	// Empty lists are [] rather than null, and so are missing addresses.
	empty := &fakeBackend{}
	h = newTestHandler(empty)
	for _, path := range []string{"/api/apps", "/api/devices", "/api/pairing/refusals"} {
		w := serve(h, request(http.MethodGet, path, ""))
		if got := strings.TrimSpace(w.Body.String()); got != "[]" {
			t.Errorf("GET %s with nothing = %s, want []", path, got)
		}
	}
	w := serve(h, request(http.MethodGet, "/api/status", ""))
	if !strings.Contains(w.Body.String(), `"addresses":[]`) {
		t.Errorf("status without addresses = %s", w.Body.String())
	}
}

func TestRefusalsAreShortenedForDisplay(t *testing.T) {
	f := newFake()
	long := strings.Repeat("я", 100)
	f.refusals = []pairing.Refusal{
		{App: "notes", Device: "  Pixel 8  ", At: testNow},
		{App: strings.Repeat("a", 80), Device: long, At: testNow},
		{App: "<b>Todo</b>", Device: "", At: testNow},
	}
	h := newTestHandler(f)
	w := serve(h, request(http.MethodGet, "/api/pairing/refusals", ""))
	wantStatus(t, w, http.StatusOK)
	var got []struct{ App, Device string }
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := []struct{ App, Device string }{
		{"notes", "Pixel 8"},
		{strings.Repeat("a", 64) + "…", strings.Repeat("я", 64) + "…"},
		{"<b>Todo</b>", ""},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("refusals = %q, want %q", got, want)
	}
	if bytes.Contains(w.Body.Bytes(), []byte("<b>")) {
		t.Errorf("JSON carries a raw <: %s", w.Body.String())
	}
}

// The page offers "Add it?" when the shown id matches the pattern, so
// shortening must never turn an invalid id into a valid one.
func TestShortenKeepsIDValidity(t *testing.T) {
	for _, id := range []string{
		"", "todo", strings.Repeat("a", 64), strings.Repeat("a", 65), strings.Repeat("a", 200),
		"Todo", " todo", "todo ", "to\x00do", strings.Repeat("a", 70) + "B", "тудо",
	} {
		if got := shorten(id); apps.ValidID(got) != apps.ValidID(id) {
			t.Errorf("shorten(%q) = %q: valid %v, was %v", id, got, apps.ValidID(got), apps.ValidID(id))
		}
	}
}

// --- The page --------------------------------------------------------------

// testIndex stands in for client-wss's built index.html: the boot block, a
// module script and a stylesheet, as Vite writes them.
const testIndex = `<!doctype html>
<html lang="en">
<head>
<script type="application/json" id="boot">{{.Boot}}</script>
<script type="module" crossorigin src="/assets/index-abc123.js"></script>
<link rel="stylesheet" crossorigin href="/assets/index-abc123.css">
</head>
<body><div id="app"></div></body>
</html>
`

// testUI is the built page the tests serve, so that they need no Node.
var testUI = fstest.MapFS{
	"index.html":              {Data: []byte(testIndex)},
	"assets/index-abc123.js":  {Data: []byte("console.log('page')")},
	"assets/index-abc123.css": {Data: []byte("body{}")},
	"assets/flag-xyz.svg":     {Data: []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")},
	"assets/notes.txt":        {Data: []byte("not served")},
}

func getPage(t *testing.T, h http.Handler) (page, csp string) {
	t.Helper()
	w := serve(h, request(http.MethodGet, "/", ""))
	wantStatus(t, w, http.StatusOK)
	if ct := w.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	return w.Body.String(), w.Header().Get("Content-Security-Policy")
}

var bootBlock = regexp.MustCompile(`(?s)<script type="application/json" id="boot">(.*?)</script>`)

func readBoot(t *testing.T, page string) pageBoot {
	t.Helper()
	m := bootBlock.FindStringSubmatch(page)
	if m == nil {
		t.Fatal("no boot block in the page")
	}
	var boot pageBoot
	if err := json.Unmarshal([]byte(m[1]), &boot); err != nil {
		t.Fatalf("the boot block is not JSON: %v\n%s", err, m[1])
	}
	return boot
}

// The boot block carries the app defaults and the nonce the CSP lets in.
func TestPageBoot(t *testing.T) {
	page, csp := getPage(t, newTestHandler(newFake()))
	boot := readBoot(t, page)
	if boot.Quota != apps.DefaultQuota {
		t.Errorf("boot default quota = %d; want %d", boot.Quota, apps.DefaultQuota)
	}
	if len(boot.Nonce) < 16 {
		t.Fatalf("nonce %q is too short", boot.Nonce)
	}
	if want := "style-src 'self' 'nonce-" + boot.Nonce + "'"; !strings.Contains(csp, want) {
		t.Errorf("CSP %q lacks %q", csp, want)
	}
}

// Only the stylesheet with this response's nonce gets in: no unsafe-inline,
// scripts from the page's own files only, and a new nonce on every request.
func TestPageCSP(t *testing.T) {
	h := newTestHandler(newFake())
	page1, csp1 := getPage(t, h)
	page2, csp2 := getPage(t, h)
	if readBoot(t, page1).Nonce == readBoot(t, page2).Nonce || csp1 == csp2 {
		t.Error("two requests got the same nonce")
	}
	for _, want := range []string{
		"default-src 'self'", "img-src 'self' data:", "frame-ancestors 'none'", "base-uri 'none'", "form-action 'none'",
	} {
		if !strings.Contains(csp1, want) {
			t.Errorf("CSP %q lacks %q", csp1, want)
		}
	}
	for _, bad := range []string{"unsafe-inline", "unsafe-eval", "script-src"} {
		if strings.Contains(csp1, bad) {
			t.Errorf("CSP %q has %q", csp1, bad)
		}
	}
	// Everything else keeps the guard's policy, with no nonce.
	w := serve(h, request(http.MethodGet, "/api/status", ""))
	if got := w.Header().Get("Content-Security-Policy"); got != csp {
		t.Errorf("API CSP = %q, want %q", got, csp)
	}
}

// client-wss's index.html is the template the server fills: its source is
// read here, so that a change to it is checked without Node.
func TestClientIndexIsThePageTemplate(t *testing.T) {
	src, err := os.ReadFile("../../client-wss/index.html")
	if err != nil {
		t.Fatal(err)
	}
	scripts := regexp.MustCompile(`<script[^>]*>`).FindAllString(string(src), -1)
	want := []string{`<script type="application/json" id="boot">`, `<script type="module" src="/src/main.ts">`}
	if !reflect.DeepEqual(scripts, want) {
		t.Errorf("script tags = %q, want %q", scripts, want)
	}
	if bytes.Contains(src, []byte(" style=")) || bytes.Contains(src, []byte("<style")) {
		t.Error("index.html has inline styles, which the CSP blocks")
	}
	h := newHandler(newFake(), func() int { return testPort }, fstest.MapFS{"index.html": {Data: src}})
	page, _ := getPage(t, h)
	readBoot(t, page)
}

// A binary built without the page still serves its API, and says how to
// build the page.
func TestPageNotBuilt(t *testing.T) {
	h := newHandler(newFake(), func() int { return testPort }, fstest.MapFS{})
	w := serve(h, request(http.MethodGet, "/", ""))
	wantStatus(t, w, http.StatusServiceUnavailable)
	if !strings.Contains(w.Body.String(), "pnpm --dir client-wss build") {
		t.Errorf("the answer does not say how to build the page:\n%s", w.Body.String())
	}
	wantStatus(t, serve(h, request(http.MethodGet, "/api/status", "")), http.StatusOK)
	wantError(t, serve(h, request(http.MethodGet, "/assets/index-abc123.js", "")), http.StatusNotFound, "notFound")
}

// The embedded page is client-wss's build or nothing: the package compiles
// either way, and a built index.html parses as a template.
func TestEmbeddedPage(t *testing.T) {
	if _, err := fs.Stat(builtPage(), "index.html"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	newPage(builtPage())
}

func TestAssets(t *testing.T) {
	h := newTestHandler(newFake())
	for path, ctype := range map[string]string{
		"/assets/index-abc123.js":  "text/javascript; charset=utf-8",
		"/assets/index-abc123.css": "text/css; charset=utf-8",
		"/assets/flag-xyz.svg":     "image/svg+xml",
	} {
		w := serve(h, request(http.MethodGet, path, ""))
		wantStatus(t, w, http.StatusOK)
		if got := w.Header().Get("Content-Type"); got != ctype {
			t.Errorf("%s: Content-Type = %q, want %q", path, got, ctype)
		}
		if w.Body.Len() == 0 {
			t.Errorf("%s is empty", path)
		}
	}
	for _, path := range []string{
		"/assets/index.html", "/assets/nope.js", "/assets/notes.txt", "/assets/..%2findex.html",
		"/index.html", "/nope", "/api/nope", "/api/apps/todo/nope",
	} {
		t.Run(path, func(t *testing.T) {
			wantError(t, serve(h, request(http.MethodGet, path, "")), http.StatusNotFound, "notFound")
		})
	}
}

// A route asked with a method it does not take answers JSON too, with the
// methods it takes.
func TestWrongMethodIsJSON(t *testing.T) {
	h := newTestHandler(newFake())
	w := serve(h, request(http.MethodPost, "/api/status", ""))
	wantError(t, w, http.StatusMethodNotAllowed, "invalid")
	if allow := w.Header().Get("Allow"); !strings.Contains(allow, "GET") {
		t.Errorf("Allow = %q, want GET in it", allow)
	}
	w = serve(h, request(http.MethodDelete, "/api/apps", ""))
	wantError(t, w, http.StatusMethodNotAllowed, "invalid")
}

func withMarker(r *http.Request) *http.Request {
	r.Header.Set("X-Workspace-Server", "1")
	return r
}

// POST /api/upstream links with the code given and answers with the link's
// status; its refusals map to codes the page can tell apart, and the main's
// refusal carries its reason.
func TestLinkUpstream(t *testing.T) {
	f := newFake()
	h := newTestHandler(f)

	w := serve(h, request(http.MethodGet, "/api/upstream", ""))
	wantStatus(t, w, http.StatusOK)
	if got := strings.TrimSpace(w.Body.String()); got != `{"linked":false,"connected":false,"halted":false,"apps":[],"term":0,"subordinates":0}` {
		t.Errorf("GET /api/upstream before a link = %s", got)
	}

	w = serve(h, request(http.MethodPost, "/api/upstream", `{"code":"wsrv1.abc"}`))
	wantStatus(t, w, http.StatusOK)
	var st upstream.Status
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil || !st.Linked || st.ServerID != "MainServer01" {
		t.Errorf("POST /api/upstream = %s, %v; want the linked status", w.Body.String(), err)
	}
	if !slices.Equal(f.linkCodes, []string{"wsrv1.abc"}) {
		t.Errorf("codes linked with: %v", f.linkCodes)
	}

	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{upstream.ErrBadCode, http.StatusBadRequest, "invalid"},
		{upstream.ErrOwnCode, http.StatusBadRequest, "invalid"},
		{upstream.ErrLinked, http.StatusConflict, "exists"},
		{upstream.ErrBusy, http.StatusConflict, "busy"},
		{ErrHasSubordinates, http.StatusConflict, "hasSubordinates"},
		{errors.New("disk"), http.StatusInternalServerError, "internal"},
	} {
		f.linkErr = tc.err
		wantError(t, serve(h, request(http.MethodPost, "/api/upstream", `{"code":"x"}`)), tc.status, tc.code)
	}

	f.linkErr = &upstream.RefusedError{Reason: upstream.ReasonNotMain, Err: errors.New("not a main")}
	w = serve(h, request(http.MethodPost, "/api/upstream", `{"code":"x"}`))
	wantError(t, w, http.StatusBadGateway, "upstream")
	var body struct{ Reason string }
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Reason != "notMain" {
		t.Errorf("refusal %s, want reason notMain", w.Body.String())
	}

	wantError(t, serve(h, request(http.MethodPost, "/api/upstream", `{"secret":"x"}`)), http.StatusBadRequest, "invalid")
}

// DELETE /api/upstream unlinks and says whether the main forgot this server.
func TestUnlink(t *testing.T) {
	f := newFake()
	h := newTestHandler(f)

	f.forgotten = true
	w := serve(h, request(http.MethodDelete, "/api/upstream", ""))
	wantStatus(t, w, http.StatusOK)
	if got := strings.TrimSpace(w.Body.String()); got != `{"forgotten":true}` {
		t.Errorf("DELETE /api/upstream = %s", got)
	}
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{upstream.ErrNotLinked, http.StatusConflict, "notLinked"},
		{upstream.ErrBusy, http.StatusConflict, "busy"},
		{errors.New("disk"), http.StatusInternalServerError, "internal"},
	} {
		f.unlinkErr = tc.err
		wantError(t, serve(h, request(http.MethodDelete, "/api/upstream", "")), tc.status, tc.code)
	}

}

// Switching the main from the page: "Make this server the main", planned or
// forced, and "Hand the role to…" on a main.
func TestPromoteAndHandOver(t *testing.T) {
	f := newFake()
	h := newTestHandler(f)

	f.followed = true
	w := serve(h, request(http.MethodPost, "/api/upstream/promote", `{}`))
	wantStatus(t, w, http.StatusOK)
	if got := strings.TrimSpace(w.Body.String()); got != `{"followed":true}` {
		t.Errorf("POST /api/upstream/promote = %s", got)
	}
	f.followed = false
	w = serve(h, request(http.MethodPost, "/api/upstream/promote", `{"force":true}`))
	wantStatus(t, w, http.StatusOK)
	if got := strings.TrimSpace(w.Body.String()); got != `{"followed":false}` {
		t.Errorf("POST /api/upstream/promote (forced) = %s", got)
	}
	if !slices.Equal(f.promotes, []bool{false, true}) {
		t.Errorf("promotes %v, want planned then forced", f.promotes)
	}
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{upstream.ErrNotLinked, http.StatusConflict, "notLinked"},
		{upstream.ErrBusy, http.StatusConflict, "busy"},
		{upstream.ErrNotInStep, http.StatusConflict, "notInStep"},
		{upstream.ErrDiverged, http.StatusConflict, "diverged"},
		{&upstream.RefusedError{Reason: upstream.ReasonUnreachable, Err: errors.New("away")}, http.StatusBadGateway, "upstream"},
		{errors.New("disk"), http.StatusInternalServerError, "internal"},
	} {
		f.promoteErr = tc.err
		wantError(t, serve(h, request(http.MethodPost, "/api/upstream/promote", `{}`)), tc.status, tc.code)
	}

	f.handedOver = true
	w = serve(h, request(http.MethodPost, "/api/upstream/hand-over", `{"serverId":"Lp7tOp0123ab"}`))
	wantStatus(t, w, http.StatusOK)
	if got := strings.TrimSpace(w.Body.String()); got != `{"done":true}` || !slices.Equal(f.handOvers, []string{"Lp7tOp0123ab"}) {
		t.Errorf("POST /api/upstream/hand-over = %s, calls %v", got, f.handOvers)
	}
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{ErrNotMain, http.StatusConflict, "notMain"},
		{ErrNoSuchServer, http.StatusNotFound, "notFound"},
		{ErrNotConnected, http.StatusConflict, "notConnected"},
		{upstream.ErrDiverged, http.StatusConflict, "diverged"},
		{errors.New("disk"), http.StatusInternalServerError, "internal"},
	} {
		f.handOverErr = tc.err
		wantError(t, serve(h, request(http.MethodPost, "/api/upstream/hand-over", `{"serverId":"Lp7tOp0123ab"}`)), tc.status, tc.code)
	}
}

// POST /api/upstream/resume resumes an app the write guard stopped and
// answers with the link's status, the app synced again; its refusals map to
// codes the page tells apart, and a halted link names why it halted.
func TestResumeUpstream(t *testing.T) {
	f := newFake()
	f.upstream = UpstreamStatus{Status: upstream.Status{
		Linked: true, ServerID: "MainServer01", Name: "Desk", Connected: true,
		Apps: []string{"notes"}, Stopped: []string{"todo"},
	}}
	h := newTestHandler(f)

	w := serve(h, request(http.MethodPost, "/api/upstream/resume", `{"app":"todo"}`))
	wantStatus(t, w, http.StatusOK)
	var st upstream.Status
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil || !slices.Equal(st.Apps, []string{"notes", "todo"}) || len(st.Stopped) != 0 {
		t.Errorf("POST /api/upstream/resume = %s, %v; want todo synced and nothing stopped", w.Body.String(), err)
	}
	if !slices.Equal(f.resumed, []string{"todo"}) {
		t.Errorf("resumed %v, want todo", f.resumed)
	}

	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{upstream.ErrNotLinked, http.StatusConflict, "notLinked"},
		{upstream.ErrNotStopped, http.StatusConflict, "notStopped"},
		{fmt.Errorf("%w: %q", apps.ErrNotFound, "todo"), http.StatusNotFound, "notFound"},
		{errors.New("disk"), http.StatusInternalServerError, "internal"},
	} {
		f.resumeErr = tc.err
		wantError(t, serve(h, request(http.MethodPost, "/api/upstream/resume", `{"app":"todo"}`)), tc.status, tc.code)
	}

	f.resumeErr = &upstream.RefusedError{Reason: "badToken", Err: errors.New("removed")}
	w = serve(h, request(http.MethodPost, "/api/upstream/resume", `{"app":"todo"}`))
	wantError(t, w, http.StatusBadGateway, "upstream")
	var body struct{ Reason string }
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Reason != "badToken" {
		t.Errorf("refusal %s, want reason badToken", w.Body.String())
	}

	// A body that names no valid app id never reaches the backend.
	calls := len(f.resumed)
	for _, body := range []string{``, `{}`, `{"app":""}`, `{"app":"To Do"}`, `{"app":"todo","force":true}`} {
		wantError(t, serve(h, request(http.MethodPost, "/api/upstream/resume", body)), http.StatusBadRequest, "invalid")
	}
	if len(f.resumed) != calls {
		t.Errorf("invalid bodies reached the backend: %v", f.resumed[calls:])
	}
}
