package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FLighter7/workspace-server/internal/autostart"
	"github.com/FLighter7/workspace-server/internal/config"
)

// --- start -background -----------------------------------------------------------------

func (f *fakeDeps) installCall(wss string, port int) string {
	return fmt.Sprintf("install %s %q %d", f.exe, wss, port)
}

// Without a folder to go by, the server starts without one, and its page asks.
func TestStartRegistersAndOpensThePage(t *testing.T) {
	f := newFakeDeps(t)
	if code := f.run("start", "-background", "-open"); code != 0 {
		t.Fatalf("exit code %d, stderr %q", code, f.errOut.String())
	}
	want := []string{f.installCall("", 47800), "registerEntry /opt/ws/workspace-server", "openPage"}
	if got := f.got(); !slices.Equal(got, want) {
		t.Errorf("calls %v, want %v", got, want)
	}
}

// start keeps the folder the computer's own server has: the open one, or
// else the one in the autostart entry.
func TestStartKeepsTheFolder(t *testing.T) {
	entry := filepath.Join(t.TempDir(), "WSSData")
	for name, tc := range map[string]struct {
		setup func(f *fakeDeps)
		want  func(f *fakeDeps) string
		stops bool
	}{
		"in the entry": {func(f *fakeDeps) { f.login() }, func(f *fakeDeps) string { return f.wss }, false},
		"open":         {func(f *fakeDeps) { f.up() }, func(f *fakeDeps) string { return f.wss }, true},
		"open, and another in the entry": {func(f *fakeDeps) {
			f.up()
			f.entry = &autostart.Entry{Binary: f.exe, Dir: entry}
		}, func(f *fakeDeps) string { return f.wss }, true},
		"waited for": {func(f *fakeDeps) {
			f.login()
			f.servers = []running{{port: 47800, wanted: f.wss, main: true}}
		}, func(f *fakeDeps) string { return f.wss }, true},
	} {
		f := newFakeDeps(t)
		tc.setup(f)
		if code := f.run("start", "-background", "-open"); code != 0 {
			t.Fatalf("%s: exit code %d, stderr %q", name, code, f.errOut.String())
		}
		want := []string{f.installCall(tc.want(f), 47800), "registerEntry /opt/ws/workspace-server", "openPage"}
		if tc.stops {
			want = append([]string{"requestStop 47800", "waitStopped"}, want...)
		}
		if got := f.got(); !slices.Equal(got, want) {
			t.Errorf("%s: calls %v, want %v", name, got, want)
		}
	}
}

// The page opens on the port of the folder's own settings.
func TestStartOnAFolder(t *testing.T) {
	f := newFakeDeps(t)
	f.up() // on another folder; it makes way
	dir := filepath.Join(t.TempDir(), "ws")
	wss := filepath.Join(dir, "WSSData")
	writeConfig(t, dir, config.Config{Name: "x", UDPPort: 5000, HTTPPort: 5001})
	if code := f.run("start", "-background", "-open", "-dir", dir); code != 0 {
		t.Fatalf("exit code %d, stderr %q", code, f.errOut.String())
	}
	want := []string{"prepareFolder " + dir, "requestStop 47800", "waitStopped", f.installCall(wss, 5001), "registerEntry /opt/ws/workspace-server", "openPage"}
	if got := f.got(); !slices.Equal(got, want) || f.pagePorts[0] != 5001 {
		t.Errorf("calls %v on %v, want %v on 5001", got, f.pagePorts, want)
	}
}

// A server started with start -dir on the folder makes way for the one that
// starts at login; one on another folder does so only when it has the port.
func TestStartAndAServerStartedByHand(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ws")
	wss := filepath.Join(dir, "WSSData")
	f := newFakeDeps(t)
	f.side(wss, 47800)
	if code := f.run("start", "-background", "-open", "-dir", dir); code != 0 {
		t.Fatalf("exit code %d, stderr %q", code, f.errOut.String())
	}
	want := []string{"prepareFolder " + dir, "requestStop 47800", "waitStopped", f.installCall(wss, 47800), "registerEntry /opt/ws/workspace-server", "openPage"}
	if got := f.got(); !slices.Equal(got, want) {
		t.Errorf("calls %v, want %v", got, want)
	}

	f = newFakeDeps(t)
	f.login()
	f.side(wss, 47800)
	if code := f.run("start", "-background", "-open"); code != 1 {
		t.Fatalf("the port is taken: exit code %d, want 1", code)
	}
	if got := f.got(); len(got) != 0 {
		t.Errorf("the port is taken: calls %v, want none", got)
	}
	if want := `workspace-server stop -dir "` + wss + `"`; !strings.Contains(f.errOut.String(), want) {
		t.Errorf("stderr %q, want %q in it", f.errOut.String(), want)
	}
}

func TestStartFailsOnABadFolder(t *testing.T) {
	f := newFakeDeps(t)
	f.up()
	f.failRemove["prepareFolder"] = errors.New("the disk is full")
	if code := f.run("start", "-background", "-open", "-dir", filepath.Join(t.TempDir(), "ws")); code != 1 {
		t.Fatalf("exit code %d, want 1", code)
	}
	if got := f.got(); len(got) != 1 || !strings.Contains(f.errOut.String(), "disk is full") {
		t.Errorf("calls %v, stderr %q; want the running server left alone", got, f.errOut.String())
	}
}

// start -dir makes a server where there is none; one that is there stays.
func TestPrepareFolder(t *testing.T) {
	asRelease(t)
	dir := filepath.Join(t.TempDir(), "a", "ws")
	wss, err := prepareFolder(dir)
	if err != nil || wss != wssDir(dir) || !hasServer(wss) {
		t.Fatalf("prepareFolder = %q, %v; want a server in %s", wss, err, wssDir(dir))
	}
	putData(t, dir, "todo", `{"a":1}`, 0)
	before := tree(t, dir)
	if again, err := prepareFolder(dir); err != nil || again != wss || !sameTree(before, tree(t, dir)) {
		t.Errorf("on a server: %q, %v, and the folder is %v", again, err, tree(t, dir))
	}
	inside := filepath.Join(wss, "apps", "todo")
	if _, err := prepareFolder(inside); err == nil || !sameTree(before, tree(t, dir)) {
		t.Errorf("inside a server's folder: %v, want a refusal", err)
	}
}

func TestStartStopsTheRunningServerFirst(t *testing.T) {
	f := newFakeDeps(t)
	f.up()
	if code := f.run("start", "-background", "-open"); code != 0 {
		t.Fatalf("exit code %d, stderr %q", code, f.errOut.String())
	}
	got := f.got()
	if len(got) < 3 || got[0] != "requestStop 47800" || got[1] != "waitStopped" || !strings.HasPrefix(got[2], "install ") {
		t.Errorf("calls %v, want the stop before the install", got)
	}
}

// A running server that does not answer the stop request is stopped through
// the OS, as stop does.
func TestStartFallsBackToTheOS(t *testing.T) {
	f := newFakeDeps(t)
	f.up()
	f.login()
	f.stopWorks = false
	if code := f.run("start", "-background", "-open"); code != 0 {
		t.Fatalf("exit code %d, stderr %q", code, f.errOut.String())
	}
	want := []string{"requestStop 47800", "waitStopped", "osStop", "waitStopped",
		f.installCall(f.wss, 47800), "registerEntry /opt/ws/workspace-server", "openPage"}
	if got := f.got(); !slices.Equal(got, want) {
		t.Errorf("calls %v, want %v", got, want)
	}
}

// Without -open it says where the page is, and with a folder to choose that it
// is there to be chosen.
func TestStartInTheBackgroundSaysWhereThePageIs(t *testing.T) {
	for want, setup := range map[string]func(f *fakeDeps){
		"The web page: http://localhost:47800/\n":                                   func(f *fakeDeps) { f.login() },
		"Choose the server folder on the web page: http://localhost:47800/\n":       func(f *fakeDeps) {},
		"The server is still starting; open http://localhost:47800/ in a moment.\n": func(f *fakeDeps) { f.login(); f.installDead = true },
	} {
		f := newFakeDeps(t)
		setup(f)
		if code := f.run("start", "-background"); code != 0 {
			t.Fatalf("%s: exit code %d, stderr %q", want, code, f.errOut.String())
		}
		if f.out.String() != want || slices.Contains(f.got(), "openPage") {
			t.Errorf("stdout %q, calls %v; want %q and no browser", f.out.String(), f.got(), want)
		}
	}
}

// start waits for the page of the server it has just started, and
// says so when the page is not up yet instead of opening an error.
func TestStartSaysTheServerIsStillStarting(t *testing.T) {
	f := newFakeDeps(t)
	f.pageSlow, f.installDead = true, true
	if code := f.run("start", "-background", "-open"); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	if !strings.Contains(f.out.String(), "The server is still starting; open http://localhost:47800/ in a moment.") {
		t.Errorf("stdout %q", f.out.String())
	}
	if strings.Contains(f.out.String(), "Opened") {
		t.Errorf("stdout %q claims the page opened", f.out.String())
	}
	if startPageWait < 30*time.Second {
		t.Errorf("start waits %s for the page, want at least 30 s", startPageWait)
	}
}

func TestStartFailsWhenTheServerDoesNotStop(t *testing.T) {
	f := newFakeDeps(t)
	f.up()
	f.stopWorks, f.osStopFails = false, true
	if code := f.run("start", "-background", "-open"); code != 1 {
		t.Fatalf("exit code %d, want 1", code)
	}
	for _, c := range f.got() {
		if strings.HasPrefix(c, "install") {
			t.Errorf("start installed although the server kept running: %v", f.got())
		}
	}
	if !strings.Contains(f.errOut.String(), "did not stop") {
		t.Errorf("stderr %q", f.errOut.String())
	}
}

func TestStartReportsAFailedInstall(t *testing.T) {
	f := newFakeDeps(t)
	f.installErr = errors.New("launchctl: boom")
	if code := f.run("start", "-background", "-open"); code != 1 {
		t.Fatalf("exit code %d, want 1", code)
	}
	if !strings.Contains(f.errOut.String(), "boom") {
		t.Errorf("stderr %q", f.errOut.String())
	}
}

// --- stop ------------------------------------------------------------------

func TestStopMessages(t *testing.T) {
	const (
		hint  = "If a server runs on another port, name its folder: workspace-server stop -dir <folder>\n"
		login = " It starts at the next login; its web page turns that off.\n"
	)
	for _, tc := range []struct {
		up, login bool
		want      string
	}{
		{true, true, "Stopped the server." + login},
		{true, false, "Stopped the server.\n"},
		{false, true, "Nothing to stop: the server is not running." + login},
		{false, false, "Nothing to stop: the server is not running.\n" + hint},
	} {
		f := newFakeDeps(t)
		if tc.up {
			f.up()
		}
		if tc.login {
			f.login()
		}
		if code := f.run("stop"); code != 0 {
			t.Fatalf("%+v: exit code %d, stderr %q", tc, code, f.errOut.String())
		}
		if f.out.String() != tc.want {
			t.Errorf("%+v: stdout %q, want %q", tc, f.out.String(), tc.want)
		}
		for _, c := range f.got() {
			if strings.HasPrefix(c, "un") || strings.HasPrefix(c, "remove") {
				t.Errorf("%+v: stop removed something: %v", tc, f.got())
			}
		}
	}
}

// stop leaves autostart, and the folder it names, for the next login.
func TestStopAsksTheServerAndKeepsAutostart(t *testing.T) {
	f := newFakeDeps(t)
	f.up()
	f.login()
	f.run("stop")
	if got, want := f.got(), []string{"requestStop 47800", "waitStopped"}; !slices.Equal(got, want) {
		t.Errorf("calls %v, want %v", got, want)
	}
	if f.entry == nil || f.entry.Dir != f.wss {
		t.Errorf("the entry is %+v, want it kept", f.entry)
	}
}

// Its folder names the computer's own server too, whether that starts at
// login or was opened by hand.
func TestStopByTheFolderOfTheComputersOwnServer(t *testing.T) {
	for name, setup := range map[string]func(f *fakeDeps){
		"at login": func(f *fakeDeps) { f.login() },
		"by hand":  func(f *fakeDeps) { f.up() },
	} {
		f := newFakeDeps(t)
		setup(f)
		if code := f.run("stop", "-dir", filepath.Dir(f.wss)); code != 0 {
			t.Fatalf("%s: exit code %d", name, code)
		}
		// Only the computer's own is ever stopped through the OS.
		want := []string{"osStop", "waitStopped"}
		if name == "by hand" {
			want = []string{"requestStop 47800", "waitStopped"}
		}
		if got := f.got(); !slices.Equal(got, want) {
			t.Errorf("%s: calls %v, want %v", name, got, want)
		}
	}
}

// A server that does not answer the request is stopped by the OS.
func TestStopFallsBackToTheOS(t *testing.T) {
	f := newFakeDeps(t)
	f.up()
	f.login()
	f.stopWorks = false
	if code := f.run("stop"); code != 0 {
		t.Fatalf("exit code %d, stderr %q", code, f.errOut.String())
	}
	if got, want := f.got(), []string{"requestStop 47800", "waitStopped", "osStop", "waitStopped"}; !slices.Equal(got, want) {
		t.Errorf("calls %v, want %v", got, want)
	}
	if f.entry == nil {
		t.Error("autostart is gone")
	}
}

func TestStopFailsWhenTheServerStillAnswers(t *testing.T) {
	f := newFakeDeps(t)
	side := filepath.Join(t.TempDir(), "side") // no autostart to fall back on
	f.side(filepath.Join(side, "WSSData"), 5001)
	f.stopWorks = false
	if code := f.run("stop", "-dir", side); code != 1 {
		t.Fatalf("exit code %d, want 1", code)
	}
}

func TestStopSideServerKeepsAutostart(t *testing.T) {
	f := newFakeDeps(t)
	f.up()
	f.login()
	side := filepath.Join(t.TempDir(), "side")
	f.side(filepath.Join(side, "WSSData"), 5001)
	if code := f.run("stop", "-dir", side); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	if got, want := f.got(), []string{"requestStop 5001", "waitStopped"}; !slices.Equal(got, want) {
		t.Errorf("calls %v, want %v", got, want)
	}
	if f.out.String() != "Stopped the server.\n" {
		t.Errorf("stdout %q", f.out.String())
	}
	f.out.Reset()
	if code := f.run("stop", "-dir", side); code != 0 || f.out.String() != "Nothing to stop: the server is not running.\n" {
		t.Errorf("again: exit code %d, stdout %q", code, f.out.String())
	}
}

// stop without -dir leaves a server started with start -dir running, and says
// how to stop it.
func TestStopNamesAServerStartedByHand(t *testing.T) {
	f := newFakeDeps(t)
	side := filepath.Join(t.TempDir(), "WSSData")
	f.side(side, 47800)
	if code := f.run("stop"); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	if got := f.got(); slices.ContainsFunc(got, func(c string) bool { return strings.HasPrefix(c, "requestStop") }) {
		t.Errorf("calls %v, want the other server left alone", got)
	}
	if want := `workspace-server stop -dir "` + side + `"`; !strings.Contains(f.out.String(), want) {
		t.Errorf("stdout %q, want %q in it", f.out.String(), want)
	}
}

// An entry that cannot be read is said, and the server that runs is found all
// the same.
func TestStopWithAnUnreadableEntry(t *testing.T) {
	f := newFakeDeps(t)
	f.up()
	f.entryErr = errors.New("the task file: access denied")
	if code := f.run("stop"); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	if !strings.Contains(f.errOut.String(), "access denied") || !slices.Contains(f.got(), "requestStop 47800") {
		t.Errorf("stderr %q, calls %v", f.errOut.String(), f.got())
	}
}

// --- delete ----------------------------------------------------------------

// ownFolder makes f.wss hold a server that starts at login.
func ownFolder(t *testing.T, f *fakeDeps) {
	t.Helper()
	putServer(t, filepath.Dir(f.wss), "AbCd", "Desk")
	f.login()
}

func TestDeleteNeedsATerminalOrYes(t *testing.T) {
	f := newFakeDeps(t)
	f.terminal = false
	f.up()
	ownFolder(t, f)
	if code := f.run("delete"); code != 2 {
		t.Fatalf("exit code %d, want 2", code)
	}
	if len(f.got()) != 0 {
		t.Errorf("delete without a terminal did %v", f.got())
	}
	if !strings.Contains(f.errOut.String(), "-yes") {
		t.Errorf("stderr %q", f.errOut.String())
	}
}

func TestDeleteShowsWhatGoes(t *testing.T) {
	f := newFakeDeps(t)
	ownFolder(t, f)
	f.stdin = "n\n"
	f.run("delete")
	out := f.out.String()
	for _, want := range []string{f.wss, "/opt/ws/workspace-server", "Delete all of this? [y/N] ", "pair again", "1 app,", "2 paired devices", "autostart at login"} {
		if !strings.Contains(out, want) {
			t.Errorf("the question lacks %q:\n%s", want, out)
		}
	}
}

func TestDeleteDoesNothingWithoutYes(t *testing.T) {
	for _, answer := range []string{"\n", "n\n", "N\n", "no\n", "delete\n", ""} {
		f := newFakeDeps(t)
		f.up()
		ownFolder(t, f)
		f.stdin = answer
		if code := f.run("delete"); code != 1 {
			t.Errorf("answer %q: exit code %d, want 1", answer, code)
		}
		if len(f.got()) != 0 {
			t.Errorf("answer %q did %v", answer, f.got())
		}
	}
}

func TestDeleteRemovesEverythingInOrder(t *testing.T) {
	for _, answer := range []string{"y\n", "Y\n", "yes\n", " YES \n"} {
		f := newFakeDeps(t)
		f.up()
		ownFolder(t, f)
		f.stdin = answer
		if code := f.run("delete"); code != 0 {
			t.Fatalf("answer %q: exit code %d, stderr %q", answer, code, f.errOut.String())
		}
		want := []string{
			"requestStop 47800", "waitStopped", "uninstall",
			"removeServer " + f.wss, "unregisterEntry", "removeProgram /opt/ws/workspace-server",
		}
		if got := f.got(); !slices.Equal(got, want) {
			t.Errorf("answer %q: calls\n%v\nwant\n%v", answer, got, want)
		}
	}
}

// The folder of the server that runs goes, not the one an older entry names.
func TestDeleteTakesTheOpenFolder(t *testing.T) {
	f := newFakeDeps(t)
	ownFolder(t, f)
	old := t.TempDir()
	putServer(t, old, "XyZw", "Old")
	f.up()
	f.entry.Dir = wssDir(old)
	if code := f.run("delete", "-yes"); code != 0 {
		t.Fatalf("exit code %d, stderr %q", code, f.errOut.String())
	}
	if got := f.got(); !slices.Contains(got, "removeServer "+f.wss) || slices.Contains(got, "removeServer "+wssDir(old)) {
		t.Errorf("calls %v, want the open folder %s deleted", got, f.wss)
	}
}

func TestDeleteYesSkipsTheQuestion(t *testing.T) {
	f := newFakeDeps(t)
	f.terminal = false
	ownFolder(t, f)
	if code := f.run("delete", "-yes"); code != 0 {
		t.Fatalf("exit code %d, stderr %q", code, f.errOut.String())
	}
	if strings.Contains(f.out.String(), "[y/N]") {
		t.Error("-yes still asked")
	}
}

func TestDeleteAbortsWhenTheServerKeepsRunning(t *testing.T) {
	f := newFakeDeps(t)
	side := t.TempDir()
	putServer(t, side, "XyZw", "Side")
	f.side(wssDir(side), 5001) // no autostart to stop it through
	f.stopWorks = false
	if code := f.run("delete", "-yes", "-dir", side); code != 1 {
		t.Fatalf("exit code %d, want 1", code)
	}
	for _, c := range f.got() {
		if strings.HasPrefix(c, "remove") || strings.HasPrefix(c, "unregister") {
			t.Errorf("deleted although the server runs: %v", f.got())
		}
	}
}

// The program goes even when the server's folder is gone, or not known: then
// delete says that the data stays.
func TestDeleteWithoutAFolder(t *testing.T) {
	for name, tc := range map[string]struct {
		setup func(f *fakeDeps)
		says  string
	}{
		"gone":    {func(f *fakeDeps) { f.login() }, "it holds no server"},
		"unknown": {func(f *fakeDeps) {}, "The server's folder is not known, so its data stays where it is."},
	} {
		f := newFakeDeps(t)
		tc.setup(f)
		if code := f.run("delete", "-yes"); code != 0 {
			t.Fatalf("%s: exit code %d, stderr %q", name, code, f.errOut.String())
		}
		out := f.out.String()
		if !strings.Contains(out, tc.says) || !strings.Contains(out, "autostart at login") {
			t.Errorf("%s: stdout %q", name, out)
		}
		if strings.Contains(out, "the server folder:") || strings.Contains(out, "pair again") {
			t.Errorf("%s: stdout %q lists a folder that does not exist", name, out)
		}
		want := []string{"osStop", "waitStopped", "uninstall", "unregisterEntry", "removeProgram /opt/ws/workspace-server"}
		if got := f.got(); !slices.Equal(got, want) {
			t.Errorf("%s: calls %v, want %v", name, got, want)
		}
	}

	// A side server whose folder does not exist: nothing at all.
	f := newFakeDeps(t)
	if code := f.run("delete", "-dir", filepath.Join(t.TempDir(), "gone")); code != 0 {
		t.Fatalf("side: exit code %d, stderr %q", code, f.errOut.String())
	}
	if out := f.out.String(); strings.Contains(out, "This deletes") || strings.Contains(out, "[y/N]") {
		t.Errorf("side: stdout %q", out)
	}
	if got := f.got(); len(got) != 0 {
		t.Errorf("side: calls %v, want none", got)
	}
}

// A console window closed under the question ends delete at once, with
// nothing deleted, instead of a read that keeps the process alive.
func TestDeleteStopsWhenTheConsoleCloses(t *testing.T) {
	for _, pause := range []bool{false, true} {
		f := newFakeDeps(t)
		r, w := io.Pipe()
		defer w.Close()
		f.stdinR = r
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(50*time.Millisecond, cancel)
		args := []string{"delete"}
		if pause {
			args = append(args, "-pause")
		}
		done := make(chan int, 1)
		go func() { done <- f.runCtx(ctx, args...) }()
		select {
		case code := <-done:
			if code != 1 {
				t.Errorf("pause %v: exit code %d, want 1", pause, code)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("pause %v: delete kept waiting after the console closed", pause)
		}
		if got := f.got(); len(got) != 0 {
			t.Errorf("pause %v: calls %v, want nothing done", pause, got)
		}
		if !strings.Contains(f.out.String(), "Nothing was deleted") {
			t.Errorf("pause %v: stdout %q", pause, f.out.String())
		}
	}
}

func TestDeleteCommandOnASideServer(t *testing.T) {
	f := newFakeDeps(t)
	f.login()
	side := t.TempDir()
	putServer(t, side, "XyZw", "Side")
	if code := f.run("delete", "-yes", "-dir", side); code != 0 {
		t.Fatalf("exit code %d, stderr %q", code, f.errOut.String())
	}
	if got, want := f.got(), []string{"waitStopped", "removeServer " + wssDir(side)}; !slices.Equal(got, want) {
		t.Errorf("calls %v, want %v", got, want)
	}
	if strings.Contains(f.out.String(), "/opt/ws/workspace-server") {
		t.Errorf("a side server's question names the program file:\n%s", f.out.String())
	}
}

func TestDeleteReportsAFailedStepAndGoesOn(t *testing.T) {
	f := newFakeDeps(t)
	ownFolder(t, f)
	f.failRemove["removeServer"] = errors.New("busy")
	if code := f.run("delete", "-yes"); code != 1 {
		t.Fatalf("exit code %d, want 1", code)
	}
	if got := f.got(); !slices.Contains(got, "removeProgram /opt/ws/workspace-server") {
		t.Errorf("calls %v, want the later steps too", got)
	}
	if !strings.Contains(f.errOut.String(), "busy") {
		t.Errorf("stderr %q", f.errOut.String())
	}
}

func TestDeletePauseWaitsForEnter(t *testing.T) {
	f := newFakeDeps(t)
	ownFolder(t, f)
	f.stdin = "y\n\n"
	if code := f.run("delete", "-pause"); code != 0 {
		t.Fatalf("exit code %d, stderr %q", code, f.errOut.String())
	}
	if !strings.Contains(f.out.String(), "Press Enter") {
		t.Errorf("stdout %q", f.out.String())
	}
}

// The Windows uninstaller's window must stay open on every outcome, the
// refusals included, since that is when there is something to read.
func TestDeletePauseWaitsOnEveryOutcome(t *testing.T) {
	side := t.TempDir()
	putServer(t, side, "XyZw", "Side")
	for _, tc := range []struct {
		name  string
		setup func(f *fakeDeps)
		args  []string
	}{
		{"no terminal", func(f *fakeDeps) { f.terminal = false; f.stdin = "\n" }, []string{"delete", "-pause"}},
		{"answered no", func(f *fakeDeps) { f.stdin = "n\n\n" }, []string{"delete", "-pause"}},
		{"server keeps running", func(f *fakeDeps) {
			f.side(wssDir(side), 5001)
			f.stopWorks = false
			f.stdin = "\n"
		}, []string{"delete", "-pause", "-yes", "-dir", side}},
	} {
		f := newFakeDeps(t)
		tc.setup(f)
		if code := f.run(tc.args...); code == 0 {
			t.Errorf("%s: exit code 0, want a failure", tc.name)
		}
		if !strings.Contains(f.out.String(), "Press Enter") {
			t.Errorf("%s: no pause; stdout %q", tc.name, f.out.String())
		}
	}
}
