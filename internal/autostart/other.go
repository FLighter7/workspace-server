//go:build !darwin && !linux && !windows

package autostart

import (
	"fmt"
	"os/exec"
	"runtime"
)

// Supported: nothing starts the server at login here.
const Supported = false

// Install is not available on this operating system.
func Install(binary, dir string, httpPort int) error { return errUnsupported() }

// Read finds nothing: Install never registers anything here.
func Read() (*Entry, error) { return nil, nil }

// Enable is not available on this operating system.
func Enable(binary, dir string) error { return errUnsupported() }

// Disable does nothing: there is no registration to remove.
func Disable() error { return nil }

// Stop does nothing: the system starts no server here.
func Stop() {}

// LoginDir is dir: nothing starts the server at login here.
func LoginDir(dir string) string { return dir }

// Unregister does nothing: Install never registers anything here.
func Unregister() error { return nil }

// Uninstall reports that nothing was registered: Install never registers
// anything here, so stop and delete have nothing to remove.
func Uninstall() (bool, error) { return false, nil }

func errUnsupported() error {
	return fmt.Errorf("autostart is not supported on %s", runtime.GOOS)
}

func browserCommand(url string) *exec.Cmd { return nil }

func openFolder(path string) error {
	return fmt.Errorf("opening a folder is not supported on %s", runtime.GOOS)
}
