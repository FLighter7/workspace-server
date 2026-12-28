package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/FLighter7/workspace-server/internal/config"
	"github.com/FLighter7/workspace-server/internal/folderpick"
	"github.com/FLighter7/workspace-server/internal/web"
)

// requests is what the page may ask of the program with a folder open or
// without one: to stop, and to open another folder. A request ends the spell
// (see runner); the first one wins, and a later one while the spell ends is
// ignored. The server and the chooser embed it.
type requests struct {
	logger *log.Logger
	wss    string             // the open WSSData folder; "" without one
	cancel context.CancelFunc // ends this spell
	// fixedPort: -http-port keeps the page on one port, whatever the folder.
	fixedPort bool
	// freePort lets go of the port that sends the browser on (runner.stopRedirect).
	freePort func()

	// pickFolder shows the system's window to choose a folder in
	// (folderpick.Pick), and folderPicker says whether there is one
	// (folderpick.Available); tests replace both.
	pickFolder   func(ctx context.Context, title, start string) (string, error)
	folderPicker func() bool
	picking      atomic.Bool // the window is open

	asked   sync.Mutex    // guards pending and change; never held while calling out
	pending *action       // what ends the spell; the first request wins
	change  *folderChange // waits for Restart
}

func (q *requests) init(logger *log.Logger, wss string) {
	q.logger, q.wss = logger, wss
	q.cancel, q.freePort = func() {}, func() {}
	q.pickFolder, q.folderPicker = folderpick.Pick, folderpick.Available
}

func (q *requests) logf(format string, args ...any) { q.logger.Printf(format, args...) }

func (q *requests) request(a action) {
	q.asked.Lock()
	first := q.pending == nil
	if first {
		q.pending = &a
	}
	q.asked.Unlock()
	if first {
		q.cancel()
	}
}

// outcome returns the action that ended the spell: actStop when nothing was
// asked, as after a signal. A change that was recorded and did not come to it
// lets go of its port.
func (q *requests) outcome() action {
	q.asked.Lock()
	defer q.asked.Unlock()
	if q.pending == nil {
		q.pending = &action{kind: actStop}
	}
	if ch := q.change; ch != nil && q.pending.change != ch && ch.ln != nil {
		_ = ch.ln.Close()
	}
	return *q.pending
}

func (q *requests) Stop(removeAutostart bool) {
	q.request(action{kind: actStop, removeAutostart: removeAutostart})
}

// Restart applies the change SetDataDir recorded.
func (q *requests) Restart() {
	q.asked.Lock()
	ch := q.change
	q.asked.Unlock()
	if ch != nil {
		q.request(action{kind: actChangeFolder, change: ch})
	}
}

// PickFolder shows the system's window to choose a folder in, one at a
// time: a second window would only open over the first, whose answer the
// page that asked for it still waits for. A start that is not an absolute
// path opens the open folder, or the home folder without one.
func (q *requests) PickFolder(ctx context.Context, title, start string) (string, error) {
	if !q.picking.CompareAndSwap(false, true) {
		return "", web.ErrPickerOpen
	}
	defer q.picking.Store(false)
	if !filepath.IsAbs(start) {
		start = q.wss
		if start == "" {
			start = suggestedDir()
		}
	}
	path, err := q.pickFolder(ctx, title, start)
	if errors.Is(err, folderpick.ErrUnsupported) {
		return "", web.ErrNoPicker
	}
	return path, err
}

func (q *requests) CheckDataDir(path string) (web.DataDirCheck, error) {
	c, err := checkFolder(q.wss, path)
	if err != nil {
		return web.DataDirCheck{}, err
	}
	out := web.DataDirCheck{
		Path: c.Path, Folder: c.WSS, Verdict: string(c.Verdict), Message: c.Message,
		Current: webAppData(c.Current), Target: webAppData(c.Target),
	}
	if c.Server != nil {
		out.Server = &web.FoundServer{Name: c.Server.Name, Devices: c.Server.Devices, Copy: c.Server.Copy}
	}
	return out, nil
}

func webAppData(list []appData) []web.AppData {
	out := make([]web.AppData, 0, len(list))
	for _, a := range list {
		out = append(out, web.AppData{ID: a.ID, Size: a.Size})
	}
	return out
}

// allows reports whether how is something to do with a folder of verdict v;
// a move needs an open server.
func allows(v verdict, how folderAction, open bool) bool {
	switch how {
	case folderOpen:
		return v == verdictServer
	case folderNew:
		return v == verdictEmpty || v == verdictData
	case folderMove:
		return v == verdictEmpty && open
	}
	return false
}

// setFolder is SetDataDir for a page on port: it checks path again, since the
// folders may have changed since the page asked, refuses a verdict other than
// the one the page showed, binds the port the page moves to when the new
// server has another, and records the change for Restart. cfg is the settings
// of a new server. The open folder needs no restart. Only one change is
// recorded: a second one, or one while the program stops, is refused.
func (q *requests) setFolder(path, verdict, how string, port int, cfg config.Config) (web.DataDirChange, error) {
	none := web.DataDirChange{HTTPPort: port}
	c, err := checkFolder(q.wss, path)
	if err != nil {
		return none, err
	}
	switch {
	case c.Verdict == verdictSame:
		return none, nil
	case c.Verdict == verdictUnavailable:
		return none, fmt.Errorf("%w: %s", web.ErrDataInvalid, c.Message)
	case string(c.Verdict) != verdict:
		return none, fmt.Errorf("%w: it was %q when checked, it is %q now", web.ErrDataChanged, verdict, c.Verdict)
	case !allows(c.Verdict, folderAction(how), q.wss != ""):
		return none, fmt.Errorf("%w: %q is not something to do with a folder that is %q", web.ErrDataInvalid, how, c.Verdict)
	}
	q.asked.Lock()
	defer q.asked.Unlock()
	switch {
	case q.change != nil:
		return none, fmt.Errorf("%w: a change to %s is under way", web.ErrBusy, q.change.path)
	case q.pending != nil:
		return none, fmt.Errorf("%w: the server is stopping", web.ErrBusy)
	}
	next := port
	switch {
	case q.fixedPort:
	case how == string(folderOpen):
		next = c.Server.HTTPPort
	case how == string(folderNew):
		next = cfg.HTTPPort
	}
	var ln net.Listener
	if next != port {
		q.freePort()
		if ln, err = listenHTTP(next); err != nil {
			return none, fmt.Errorf("%w: the web page of that server is on port %d, which cannot be opened: %v", web.ErrDataInvalid, next, err)
		}
	}
	q.change = &folderChange{path: c.Path, verdict: c.Verdict, how: folderAction(how), cfg: cfg, ln: ln}
	q.logf("the server folder is to change to %s (%s, %s)", c.Path, c.Verdict, how)
	return web.DataDirChange{Restarting: true, HTTPPort: next}, nil
}

// suggestedDir is the folder the page offers first: the one the server opens
// at login, or else workspace-server in the home folder. "" when there is
// neither.
func suggestedDir() string {
	if version != devVersion {
		if e, err := readAutostart(); err == nil && e != nil && e.Dir != "" {
			return e.Dir
		}
	}
	home, err := homeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "workspace-server")
}
