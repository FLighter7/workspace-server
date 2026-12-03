package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/FLighter7/workspace-server/internal/apps"
	"github.com/FLighter7/workspace-server/internal/folderpick"
	"github.com/FLighter7/workspace-server/internal/web"
)

// The Apps tab's facts: each app's folder under the apps root, none while
// it has no folder yet, no divergence and no failing sync on a main.
func TestAppsListTheFolderAndNoDivergence(t *testing.T) {
	s, dir := newTestServer(t, io.Discard)
	list := s.Apps()
	if len(list) != 1 || list[0].ID != "todo" {
		t.Fatalf("Apps() = %+v, want todo alone", list)
	}
	if list[0].Folder != "" {
		t.Errorf("folder = %q with no folder on disk, want none", list[0].Folder)
	}
	want := filepath.Join(dir, "WSS-Data", "apps", "todo")
	if err := os.MkdirAll(want, 0o755); err != nil {
		t.Fatal(err)
	}
	todo := s.Apps()[0]
	if todo.Folder != want {
		t.Errorf("folder = %q, want %q", todo.Folder, want)
	}
	if todo.Diverged == nil || len(todo.Diverged) != 0 || todo.Failing != "" {
		t.Errorf("diverged %#v, failing %q; want [] and none", todo.Diverged, todo.Failing)
	}
	if todo.Quota != apps.DefaultQuota {
		t.Errorf("quota = %d, want the default", todo.Quota)
	}
}

// A main sets an app's quota in apps.json; the registry's refusals pass
// through, and an unchanged quota writes nothing.
func TestSetQuotaOnAMain(t *testing.T) {
	s, dir := newTestServer(t, io.Discard)
	if err := s.SetQuota("todo", 3<<20); err != nil {
		t.Fatal(err)
	}
	if a, _ := s.apps.Get("todo"); a.Quota != 3<<20 {
		t.Errorf("quota = %d, want 3 MiB", a.Quota)
	}
	reg, err := apps.Open(filepath.Join(dir, "apps.json"))
	if err != nil {
		t.Fatal(err)
	}
	if a, _ := reg.Get("todo"); a.Quota != 3<<20 {
		t.Errorf("apps.json holds quota %d, want 3 MiB", a.Quota)
	}
	if err := s.SetQuota("todo", 0); err != nil {
		t.Fatal(err)
	}
	if a, _ := s.apps.Get("todo"); a.Quota != apps.DefaultQuota {
		t.Errorf("a zero quota left %d, want the default", a.Quota)
	}
	if err := s.SetQuota("todo", 1024); !errors.Is(err, apps.ErrInvalid) {
		t.Errorf("a quota under 1 MiB: %v, want ErrInvalid", err)
	}
	if err := s.SetQuota("notes", 2<<20); !errors.Is(err, apps.ErrNotFound) {
		t.Errorf("an unknown app: %v, want ErrNotFound", err)
	}
}

// A quota under what the app's files take is refused, and the quota stays;
// one as large as they are is taken.
func TestSetQuotaUnderTheFilesIsRefused(t *testing.T) {
	s, _ := newTestServer(t, io.Discard)
	folder := s.appFolder("todo")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "data.json"), make([]byte, 3<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.store.Reconcile("todo"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetQuota("todo", 2<<20); !errors.Is(err, apps.ErrInvalid) {
		t.Errorf("a quota under the files: %v, want ErrInvalid", err)
	}
	if a, _ := s.apps.Get("todo"); a.Quota != apps.DefaultQuota {
		t.Errorf("quota = %d after a refusal, want the default", a.Quota)
	}
	if err := s.SetQuota("todo", 3<<20); err != nil {
		t.Errorf("a quota as large as the files: %v", err)
	}
}

// OpenFolder opens the app's folder, or while it has none the nearest
// folder above it that exists, up to WSS-Data, and creates nothing; nothing
// for an app the server does not serve.
func TestOpenFolderOpensTheAppsFolder(t *testing.T) {
	s, dir := newTestServer(t, io.Discard)
	var opened []string
	s.openFolder = func(path string) error {
		opened = append(opened, path)
		return nil
	}
	appDir := filepath.Join(dir, "WSS-Data", "apps", "todo")
	if err := os.RemoveAll(appDir); err != nil {
		t.Fatal(err)
	}
	if err := s.OpenFolder("todo"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(appDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the app's folder after opening: %v; want it not made", err)
	}
	if err := os.MkdirAll(filepath.Dir(appDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.OpenFolder("todo"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(appDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.OpenFolder("todo"); err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(dir, "WSS-Data"), filepath.Join(dir, "WSS-Data", "apps"), appDir}
	if !slices.Equal(opened, want) {
		t.Errorf("opened %v, want %v", opened, want)
	}
	if err := s.OpenFolder("notes"); !errors.Is(err, apps.ErrNotFound) {
		t.Errorf("an unknown app: %v, want ErrNotFound", err)
	}
	if err := s.OpenFolder("../todo"); !errors.Is(err, apps.ErrNotFound) {
		t.Errorf("a path for an id: %v, want ErrNotFound", err)
	}
	if len(opened) != 3 {
		t.Errorf("opened %v after the refusals", opened)
	}
	s.openFolder = func(string) error { return errors.New("no file manager") }
	if err := s.OpenFolder("todo"); err == nil {
		t.Error("a failing opener reported success")
	}
}

// PickFolder shows one folder window at a time, opens it at the folder the
// page gave or else the data folder, and tells a system without one; the
// Status says whether there is one.
func TestPickFolderOneAtATime(t *testing.T) {
	s, dir := newTestServer(t, io.Discard)
	type call struct{ title, start string }
	var calls []call
	entered, release := make(chan struct{}), make(chan struct{})
	s.pickFolder = func(ctx context.Context, title, start string) (string, error) {
		calls = append(calls, call{title, start})
		if title == "wait" {
			close(entered)
			<-release
		}
		return filepath.Join(dir, "chosen"), nil
	}

	given := filepath.Join(dir, "elsewhere")
	if got, err := s.PickFolder(context.Background(), "Choose", given); err != nil || got != filepath.Join(dir, "chosen") {
		t.Fatalf("PickFolder = %q, %v", got, err)
	}
	if _, err := s.PickFolder(context.Background(), "Choose", "relative"); err != nil {
		t.Fatal(err)
	}
	want := []call{{"Choose", given}, {"Choose", filepath.Join(dir, "WSS-Data")}}
	if !slices.Equal(calls, want) {
		t.Errorf("calls = %v, want %v", calls, want)
	}

	done := make(chan error)
	go func() {
		_, err := s.PickFolder(context.Background(), "wait", "")
		done <- err
	}()
	<-entered
	if _, err := s.PickFolder(context.Background(), "second", ""); !errors.Is(err, web.ErrPickerOpen) {
		t.Errorf("a second window while one is open: %v, want ErrPickerOpen", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := s.PickFolder(context.Background(), "again", ""); err != nil {
		t.Errorf("a window after the first closed: %v", err)
	}

	s.pickFolder = func(context.Context, string, string) (string, error) { return "", folderpick.ErrUnsupported }
	if _, err := s.PickFolder(context.Background(), "x", ""); !errors.Is(err, web.ErrNoPicker) {
		t.Errorf("no window on this system: %v, want ErrNoPicker", err)
	}

	s.folderPicker = func() bool { return false }
	if s.Status().FolderPicker {
		t.Error("Status says there is a folder window where there is none")
	}
	s.folderPicker = func() bool { return true }
	if !s.Status().FolderPicker {
		t.Error("Status says there is no folder window where there is one")
	}
}
