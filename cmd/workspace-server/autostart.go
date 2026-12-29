package main

import (
	"errors"
	"fmt"

	"github.com/FLighter7/workspace-server/internal/web"
)

// autostartStatus tells the page whether the server with the WSSData folder
// wss open, "" for none, starts at login. main: it is the computer's own
// server; no other ever does. It reads the entry every time, since the user
// can delete it in the system's own settings.
func autostartStatus(main bool, wss string) web.Autostart {
	switch {
	case version == devVersion:
		return web.Autostart{Unavailable: web.AutostartDevelopment}
	case !autostartSupported:
		return web.Autostart{Unavailable: web.AutostartSystem}
	case !main:
		return web.Autostart{Unavailable: web.AutostartNamed}
	}
	e, err := readAutostart()
	if err != nil {
		return web.Autostart{Error: err.Error()}
	}
	if e == nil {
		return web.Autostart{}
	}
	st := web.Autostart{On: true, Program: e.Binary, Folder: e.Dir}
	exe, err := binaryPath()
	st.Other = err != nil || !samePath(e.Binary, exe) ||
		wss != "" && (e.Dir == "" || !sameFolder(wssDir(e.Dir), wss))
	return st
}

// SetAutostart makes this program file start at login with the open folder,
// or not start any more. The server runs on either way.
func (s *server) SetAutostart(on bool) (web.Autostart, error) {
	s.ctl.Lock()
	defer s.ctl.Unlock()
	if s.stopping {
		return web.Autostart{}, web.ErrBusy
	}
	if st := autostartStatus(s.main, s.wss); st.Unavailable != "" {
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
	st := autostartStatus(s.main, s.wss)
	if st.On != on {
		return st, errors.New("the system did not take the change")
	}
	return st, nil
}
