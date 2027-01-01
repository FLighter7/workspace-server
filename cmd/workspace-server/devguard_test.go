package main

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/FLighter7/workspace-server/internal/config"
)

// installedServer makes a server in dir as a release build makes it, without
// the development mark.
func installedServer(t *testing.T, dir string) {
	t.Helper()
	putServer(t, dir, "AbCd", "Desk")
	c := config.Config{Name: "Desk", UDPPort: 1, HTTPPort: 2}
	if err := c.Save(inSettings(dir, "config.json")); err != nil {
		t.Fatal(err)
	}
}

func TestCheckDev(t *testing.T) {
	root := t.TempDir()
	at := func(name string) string { return filepath.Join(root, name) }
	installedServer(t, at("installed"))
	putServer(t, at("made by a development build"), "AbCd", "Dev")
	putData(t, at("a server's data"), "todo", `{"a":1}`, 0)
	writeFileAll(t, inSettings(at("no config.json"), "identity.json"), `{"serverId":"AbCd"}`)
	writeFileAll(t, filepath.Join(at("a folder of the user's"), "photo.jpg"), "x")
	for name, refused := range map[string]bool{
		"installed":                   true,
		"made by a development build": false,
		"a server's data":             true,
		"no config.json":              true,
		"a folder of the user's":      false,
		"missing":                     false,
	} {
		wss := wssDir(at(name))
		err := checkDev(devVersion, wss)
		if e := (devBuildError{}); errors.As(err, &e) != refused || refused && e.dir != wss {
			t.Errorf("checkDev(dev, %s) = %v, want a refusal: %v", name, err, refused)
		}
		if err := checkDev("1.0.0", wss); err != nil {
			t.Errorf("a release build refuses %s: %v", name, err)
		}
	}
	// Whose a server is cannot be told from a config.json that does not
	// read.
	writeFileAll(t, inSettings(at("broken"), "config.json"), "{")
	if err := checkDev(devVersion, wssDir(at("broken"))); err == nil {
		t.Error("a broken config.json passes")
	}
}

// A development build refuses the installed server's folder before anything
// is created, locked or logged in it, whichever way it is named.
func TestDevBuildDoesNotRunOnTheInstalledServer(t *testing.T) {
	dir := t.TempDir()
	installedServer(t, dir)
	before := tree(t, dir)
	for _, name := range []string{dir, wssDir(dir)} {
		err := runServer(context.Background(), serverOptions{Dir: name}, nil)
		if e := (devBuildError{}); !errors.As(err, &e) {
			t.Fatalf("runServer(%s) = %v, want a development build's refusal", name, err)
		}
	}
	if !sameTree(before, tree(t, dir)) {
		t.Errorf("the folder changed: %v", tree(t, dir))
	}
}

// Nor does its page offer to open it.
func TestDevBuildDoesNotOfferTheInstalledServer(t *testing.T) {
	dir := t.TempDir()
	installedServer(t, dir)
	c, err := checkFolder("", dir)
	if err != nil || c.Verdict != verdictUnavailable || !strings.Contains(c.Message, "development build") {
		t.Errorf("checkFolder = %s %q (%v), want a development build's refusal", c.Verdict, c.Message, err)
	}
	asRelease(t)
	if c, _ := checkFolder("", dir); c.Verdict != verdictServer {
		t.Errorf("a release build: verdict %s, want %s", c.Verdict, verdictServer)
	}
}

func TestDevBuildDoesNotStart(t *testing.T) {
	f := newFakeDeps(t)
	f.version = devVersion
	f.up()
	f.login()
	if code := f.run("start", "-background"); code != 1 {
		t.Fatalf("exit code %d, want 1", code)
	}
	if got := f.got(); len(got) != 0 {
		t.Errorf("calls %v, want none: the installed server keeps running", got)
	}
	if !strings.Contains(f.errOut.String(), "development build") {
		t.Errorf("stderr %q", f.errOut.String())
	}
}

// In the terminal it runs, and stops only what a development build made.
func TestDevBuildStartsHere(t *testing.T) {
	side := t.TempDir()
	putServer(t, side, "AbCd", "Dev")
	for name, tc := range map[string]struct {
		setup func(f *fakeDeps)
		args  []string
		calls []string // none: refused
	}{
		"nothing runs":               {func(f *fakeDeps) { f.login() }, nil, []string{"serve"}},
		"the installed server runs":  {func(f *fakeDeps) { f.up(); f.login() }, nil, nil},
		"its folder named":           {func(f *fakeDeps) { f.up(); f.login() }, []string{"-dir", "own"}, nil},
		"another folder, its ports":  {func(f *fakeDeps) { f.up() }, []string{"-dir", side, "-http", "5001"}, []string{"serve"}},
		"another folder, its server": {func(f *fakeDeps) { f.side(wssDir(side), 5001) }, []string{"-dir", side}, []string{"requestStop 5001", "waitStopped", "serve"}},
	} {
		f := newFakeDeps(t)
		f.version = devVersion
		installedServer(t, filepath.Dir(f.wss))
		tc.setup(f)
		args := append([]string{"start"}, tc.args...)
		if i := slices.Index(args, "own"); i > 0 {
			args[i] = filepath.Dir(f.wss)
		}
		code := f.run(args...)
		if got := f.got(); (code == 0) != (tc.calls != nil) || !slices.Equal(got, tc.calls) {
			t.Errorf("%s: exit code %d, calls %v, stderr %q; want %v", name, code, got, f.errOut.String(), tc.calls)
		}
		if len(f.served) == 1 && f.served[0].Own {
			t.Errorf("%s: a development build served the computer's own server", name)
		}
	}
}

func TestDevBuildDoesNotDeleteTheInstalledServer(t *testing.T) {
	f := newFakeDeps(t)
	f.version = devVersion
	installedServer(t, filepath.Dir(f.wss))
	for name, args := range map[string][]string{
		"without -dir":        {"delete", "-yes"},
		"by its folder":       {"delete", "-yes", "-dir", filepath.Dir(f.wss)},
		"by its folder, up":   {"delete", "-yes", "-dir", filepath.Dir(f.wss)},
		"a folder it is told": {"delete", "-yes", "-dir", f.wss},
	} {
		f.servers, f.entry = nil, nil
		if strings.Contains(name, "up") {
			f.up()
		} else {
			f.login()
		}
		if code := f.run(args...); code != 1 {
			t.Errorf("%s: exit code %d, want 1", name, code)
		}
		if got := f.got(); len(got) != 0 {
			t.Errorf("%s: calls %v, want none", name, got)
		}
	}
}

func TestDevBuildDeletesASideServerAndStops(t *testing.T) {
	f := newFakeDeps(t)
	f.version = devVersion
	side := t.TempDir()
	putServer(t, side, "AbCd", "Dev")
	if code := f.run("delete", "-yes", "-dir", side); code != 0 {
		t.Fatalf("delete: exit code %d, stderr %q", code, f.errOut.String())
	}
	f.up()
	f.login()
	if code := f.run("stop"); code != 0 {
		t.Fatalf("stop: exit code %d, stderr %q", code, f.errOut.String())
	}
}
