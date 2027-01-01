//go:build linux

package autostart

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/FLighter7/workspace-server/internal/fsutil"
)

// Supported: the server can start at login here.
const Supported = true

// Install writes the systemd user unit that runs binary on the server folder
// dir, enables and starts it, and restarts it so the current binary runs. If
// a systemctl step fails it disables the unit and removes the file again.
func Install(binary, dir string, httpPort int) error {
	if err := checkSystemdBinary(binary); err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("find the home directory: %w", err)
	}
	unit := systemdUnitPath(home)
	if err := os.MkdirAll(filepath.Dir(unit), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(unit, []byte(SystemdUnit(binary, dir)), 0o644); err != nil {
		return err
	}
	for _, args := range [][]string{
		{"--user", "daemon-reload"},
		{"--user", "enable", "--now", systemdUnitName},
		// enable --now leaves a running service alone, which would keep an
		// older binary running after a second start.
		{"--user", "restart", systemdUnitName},
	} {
		if err := runCommand("systemctl", args...); err != nil {
			_, _ = runSteps(uninstallSteps("linux", home, os.Getuid()), runCommand)
			return err
		}
	}
	fmt.Fprintf(Out, "Wrote %s and started the server; it starts at login, until you turn that off on its web page.\n", unit)
	return nil
}

// Read returns the unit, or nil when there is none or it is not enabled.
func Read() (*Entry, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("find the home directory: %w", err)
	}
	return readUnit(home)
}

// Enable writes the unit, has systemd read it and enables it, which starts
// nothing and leaves a running service alone. If a step fails, a unit that was
// not there before goes again.
func Enable(binary, dir string) error {
	if err := checkSystemdBinary(binary); err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("find the home directory: %w", err)
	}
	unit := systemdUnitPath(home)
	_, statErr := os.Stat(unit)
	if err := os.MkdirAll(filepath.Dir(unit), 0o755); err != nil {
		return err
	}
	if err := fsutil.WriteFileAtomic(unit, []byte(SystemdUnit(binary, dir)), 0o644); err != nil {
		return err
	}
	for _, args := range [][]string{{"--user", "daemon-reload"}, {"--user", "enable", systemdUnitName}} {
		if err := runCommand("systemctl", args...); err != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				_, _ = runSteps(disableSteps("linux", home, os.Getuid()), runCommand)
			}
			return err
		}
	}
	return nil
}

// Disable is Unregister on Linux, which leaves the running service alone.
func Disable() error { return Unregister() }

// Stop stops the service; the unit stays enabled.
func Stop() { _, _ = runSteps(stopSteps("linux", os.Getuid()), runCommand) }

// LoginDir is dir on Linux: systemd runs the unit as Enable left it.
func LoginDir(dir string) string { return dir }

// Unregister disables the unit and deletes its file without stopping the
// calling process; see unregisterSteps. Nothing registered is not an error.
func Unregister() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("find the home directory: %w", err)
	}
	_, err = runSteps(unregisterSteps("linux", home, os.Getuid()), runCommand)
	return err
}

// Uninstall stops and disables the unit and deletes its file, the file even
// when stopping fails, so that a retry reports nothing installed. removed
// reports whether the unit file was there. Nothing installed is not an
// error.
func Uninstall() (removed bool, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return false, fmt.Errorf("find the home directory: %w", err)
	}
	unit := systemdUnitPath(home)
	if _, err := os.Stat(unit); errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if _, err := runSteps(uninstallSteps("linux", home, os.Getuid()), runCommand); err != nil {
		return true, fmt.Errorf("removed %s, but the server may still be enabled or running: %w", unit, err)
	}
	return true, nil
}

func browserCommand(url string) *exec.Cmd { return exec.Command("xdg-open", url) }

// openFolder opens path in the file manager: xdg-open, like the browser's
// page.
func openFolder(path string) error { return startOpener(browserCommand(path)) }
