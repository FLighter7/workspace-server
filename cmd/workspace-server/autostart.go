package main

import (
	"errors"
	"fmt"

	"github.com/FLighter7/workspace-server/internal/web"
)

// autostartStatus tells the page whether the server with the WSSData folder
// wss open, "" for none, starts at login. main: it is the computer's own
// server; no other ever does. It reads the entry every time, since the user
// can delete or disable it in the system's own settings. An entry that cannot
// be read is off, and the error says why.
func autostartStatus(main bool, wss string) (web.Autostart, error) {
	switch {
	case version == devVersion:
		return web.Autostart{Unavailable: web.AutostartDevelopment}, nil
	case !autostartSupported:
		return web.Autostart{Unavailable: web.AutostartSystem}, nil
	case !main:
		return web.Autostart{Unavailable: web.AutostartNamed}, nil
	}
	e, err := readAutostart()
	if err != nil || e == nil {
		return web.Autostart{}, err
	}
	exe, err := binaryPath()
	if err != nil {
		return web.Autostart{}, err
	}
	// Without an open folder, whatever this file starts with will do.
	on := samePath(e.Binary, exe) && (wss == "" || e.Dir != "" && sameFolder(wssDir(e.Dir), wss))
	return web.Autostart{On: on}, nil
}

// SetAutostart makes this program file start at login with the open folder,
// or not start any more. The server runs on either way.
func (s *server) SetAutostart(on bool) (web.Autostart, error) {
	s.ctl.Lock()
	defer s.ctl.Unlock()
	if s.stopping {
		return web.Autostart{}, web.ErrBusy
	}
	if st, _ := autostartStatus(s.main, s.wss); st.Unavailable != "" {
		return st, web.ErrNoAutostart
	}
	if on {
		exe, err := binaryPath()
		if err == nil {
			err = enableAutostart(exe, s.wss)
		}
		if err != nil {
			return web.Autostart{}, fmt.Errorf("make the server start at login: %w", err)
		}
		s.logf("the server starts at login now: %s", exe)
	} else {
		if err := disableAutostart(); err != nil {
			return web.Autostart{}, fmt.Errorf("remove the server from what starts at login: %w", err)
		}
		s.logf("the server does not start at login any more")
	}
	st, err := autostartStatus(s.main, s.wss)
	if err != nil {
		return st, fmt.Errorf("read the change back: %w", err)
	}
	if st.On != on {
		return st, errors.New("the system did not take the change")
	}
	return st, nil
}
