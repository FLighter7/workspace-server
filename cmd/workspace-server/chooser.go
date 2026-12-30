package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/FLighter7/workspace-server/internal/web"
)

// homeDir finds the user's home folder; tests replace it.
var homeDir = os.UserHomeDir

// chooser is the program without an open folder: a web page that asks for
// one, and nothing else. Devices cannot connect: the keys and the port they
// know are in the folder.
type chooser struct {
	requests
	main   bool
	port   int    // the page's
	wanted string // the WSSData folder that opens by itself once it can; "" for none

	mu        sync.Mutex
	lastErr   string // why the folder chosen last did not open; "" again once another is chosen
	wantedErr string // why wanted does not open
}

var _ web.FolderBackend = (*chooser)(nil)

// choose serves the page that asks for a folder until the user has chosen
// one, the wanted one looks as if it would open, or the program is to stop.
// A server started at login goes on without the page while its port is
// taken; any other ends with errPageBusy.
func (r *runner) choose(ctx context.Context) (action, error) {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	c := &chooser{main: r.main, port: r.chooserPort(), lastErr: r.lastErr, wantedErr: r.wantedErr}
	c.init(r.logger, "")
	c.cancel, c.freePort, c.fixedPort = cancel, r.stopRedirect, r.opts.HTTPPort != 0
	if r.wanted != "" {
		c.wanted = wssDir(r.wanted)
	}

	var serving sync.WaitGroup
	var page *http.Server
	pageErr := ""
	open := func() error {
		ln, err := listenHTTP(c.port)
		if err != nil {
			return err
		}
		page = servePage(&serving, ln, web.NewFolderHandler(c, func() int { return c.port }), r.logger)
		r.logger.Printf("no server folder is open; the web page at http://localhost:%d/ asks for one", c.port)
		r.started(c.port)
		return nil
	}
	if err := open(); err != nil {
		if !r.opts.Login {
			return action{}, fmt.Errorf("%w: %w", errPageBusy, err)
		}
		pageErr = err.Error()
		r.logger.Printf("web page: %v; trying again every %s", err, openRetryEvery)
	}
	every(runCtx, openRetryEvery, func() {
		if page == nil {
			if err := open(); err != nil && err.Error() != pageErr {
				pageErr = err.Error()
				r.logger.Printf("web page: %v", err)
			}
		}
		if c.wanted == "" {
			return
		}
		port := 0
		if page != nil {
			port = c.port
		}
		err := startable(c.wanted, r.opts, port)
		if err == nil {
			c.request(action{kind: actOpenWanted})
			return
		}
		c.failed(err)
	})
	r.lastErr = ""
	if page != nil {
		stopPage(page)
	}
	serving.Wait()
	return c.outcome(), nil
}

// failed shows why the wanted folder does not open, and logs it when that
// changed.
func (c *chooser) failed(err error) {
	c.mu.Lock()
	changed := c.wantedErr != err.Error()
	c.wantedErr = err.Error()
	c.mu.Unlock()
	if changed {
		c.logf("%v", err)
	}
}

func (c *chooser) Status() web.Status {
	program, _ := binaryPath()
	login, _ := autostartStatus(c.main, c.wanted)
	c.mu.Lock()
	defer c.mu.Unlock()
	st := web.Status{
		HTTPPort: c.port, Program: program, MainServer: c.main, LastError: c.lastErr,
		Suggested: suggestedDir(), FolderPicker: c.folderPicker(), Autostart: login,
	}
	if c.wanted != "" {
		st.Wanted = &web.WantedFolder{Path: c.wanted, Reason: c.wantedErr}
	}
	return st
}

func (c *chooser) SetDataDir(path, verdict, how string) (web.DataDirChange, error) {
	ch, err := c.setFolder(path, verdict, how, c.port, newConfig())
	if ch.Restarting {
		c.mu.Lock()
		c.lastErr = ""
		c.mu.Unlock()
	}
	return ch, err
}

// every calls f every d until ctx is cancelled.
func every(ctx context.Context, d time.Duration, f func()) {
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			f()
		}
	}
}
