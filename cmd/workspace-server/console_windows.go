//go:build windows

package main

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32                  = windows.NewLazySystemDLL("kernel32.dll")
	procFreeConsole           = kernel32.NewProc("FreeConsole")
	procGetConsoleProcessList = kernel32.NewProc("GetConsoleProcessList")
	procGetConsoleWindow      = kernel32.NewProc("GetConsoleWindow")
	procShowWindow            = windows.NewLazySystemDLL("user32.dll").NewProc("ShowWindow")
)

// detachConsole releases the console window a logon task opened for this
// console program. The window may flash for an instant before this runs. A
// process without a console gets no console events, so Ctrl+C and the
// window's close button are gone with it; the web page's Stop button and
// "workspace-server stop" are what stop it. The call fails, harmlessly, when
// there is no console to release, as when "start -background" launched the
// process without one.
func detachConsole() {
	_, _, _ = procFreeConsole.Call()
}

// hideConsole hides the console window when it is this program's alone, which
// Windows opens when the program file is opened in Explorer, and returns what
// shows it again. In a terminal, or without a window, it does nothing and
// returns nil. The window may flash for an instant before this runs; Windows
// Terminal keeps showing its own until the program ends.
func hideConsole() (show func()) {
	const swHide, swShow = 0, 5
	var ids [2]uint32
	if n, _, _ := procGetConsoleProcessList.Call(uintptr(unsafe.Pointer(&ids[0])), uintptr(len(ids))); n != 1 {
		return nil
	}
	window, _, _ := procGetConsoleWindow.Call()
	if window == 0 {
		return nil
	}
	_, _, _ = procShowWindow.Call(window, swHide)
	return func() { _, _, _ = procShowWindow.Call(window, swShow) }
}

// stdinIsTerminal reports whether standard input is a console, where a
// person can answer a question. Go reports the null device (< NUL) as a
// character device too, so the console mode is what tells them apart.
func stdinIsTerminal() bool {
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(os.Stdin.Fd()), &mode) == nil
}
