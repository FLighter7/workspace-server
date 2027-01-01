//go:build darwin

package autostart

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/FLighter7/workspace-server/internal/fsutil"
)

// Supported: the server can start at login here.
const Supported = true

// Install writes the LaunchAgent that runs binary on the server folder dir
// and loads it, replacing a loaded one so the current binary runs. If it
// cannot load the agent it removes the plist again, so that launchd does not
// load a half-installed agent at the next login.
func Install(binary, dir string, httpPort int) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("find the home directory: %w", err)
	}
	plist := launchdPlistPath(home)
	if err := os.MkdirAll(filepath.Dir(plist), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(plist, []byte(LaunchdPlist(binary, dir)), 0o644); err != nil {
		return err
	}
	if err := allowAgent(); err != nil {
		_ = os.Remove(plist)
		return err
	}
	domain := launchdDomain()
	// Unload what an earlier install loaded; it fails when nothing is loaded.
	unloaded := runCommand("launchctl", "bootout", launchdTarget(os.Getuid())) == nil
	// launchd finishes a bootout asynchronously, and a bootstrap right after
	// it can fail with an I/O error, so retry.
	attempts := 1
	if unloaded {
		attempts = 10
	}
	for i := 1; ; i++ {
		err = runCommand("launchctl", "bootstrap", domain, plist)
		if err == nil {
			break
		}
		if i >= attempts {
			_ = os.Remove(plist)
			return err
		}
		time.Sleep(300 * time.Millisecond)
	}
	fmt.Fprintf(Out, "Wrote %s and started the server; it starts at login, until you turn that off on its web page.\n", plist)
	return nil
}

func launchdDomain() string { return "gui/" + strconv.Itoa(os.Getuid()) }

// Read returns the LaunchAgent, or nil when there is none or launchd is told
// not to load it.
func Read() (*Entry, error) {
	e, err := readPlist()
	if err != nil || e == nil || disabledAgent() {
		return nil, err
	}
	return e, nil
}

func readPlist() (*Entry, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("find the home directory: %w", err)
	}
	return readEntry(launchdPlistPath(home), parsePlist)
}

// disabledAgent reports whether the user has disabled the agent, which
// launchd remembers apart from the plist. A launchctl that does not say
// leaves the plist to count.
func disabledAgent() bool {
	list, err := exec.Command("launchctl", "print-disabled", launchdDomain()).Output()
	return err == nil && agentDisabled(list)
}

// allowAgent lets launchd load an agent the user had disabled; it starts
// nothing.
func allowAgent() error {
	if !disabledAgent() {
		return nil
	}
	return runCommand("launchctl", "enable", launchdTarget(os.Getuid()))
}

// Enable writes the plist and loads nothing: launchd reads it at the next
// login. Until then it restarts a crashed server with the definition it has,
// which is what LoginDir is for.
func Enable(binary, dir string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("find the home directory: %w", err)
	}
	plist := launchdPlistPath(home)
	if err := os.MkdirAll(filepath.Dir(plist), 0o755); err != nil {
		return err
	}
	if err := fsutil.WriteFileAtomic(plist, []byte(LaunchdPlist(binary, dir)), 0o644); err != nil {
		return err
	}
	return allowAgent()
}

// Disable deletes the plist; an agent launchd has loaded, which may run the
// server that calls this, stays loaded until the user logs out.
func Disable() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("find the home directory: %w", err)
	}
	_, err = runSteps(disableSteps("darwin", home, os.Getuid()), runCommand)
	return err
}

// Stop unloads the agent, which ends the server it runs; the plist stays, and
// launchd loads it again at the next login.
func Stop() { _, _ = runSteps(stopSteps("darwin", os.Getuid()), runCommand) }

// LoginDir returns the folder a server that launchd started with dir opens:
// the plist's, since launchd may still run the definition it read at login,
// from before an Enable or a SetDir. A plist that cannot be read leaves dir.
func LoginDir(dir string) string {
	if e, err := readPlist(); err == nil && e != nil {
		return e.Dir
	}
	return dir
}

// Unregister deletes the plist and then unloads the agent, without stopping
// the calling process first; see unregisterSteps. Nothing registered is not
// an error.
func Unregister() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("find the home directory: %w", err)
	}
	_, err = runSteps(unregisterSteps("darwin", home, os.Getuid()), runCommand)
	return err
}

// Uninstall unloads the agent, which stops the server it runs, and deletes
// the plist. removed reports whether the agent was loaded or the plist was
// there. Nothing installed is not an error.
func Uninstall() (removed bool, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return false, fmt.Errorf("find the home directory: %w", err)
	}
	return runSteps(uninstallSteps("darwin", home, os.Getuid()), runCommand)
}

func browserCommand(url string) *exec.Cmd { return exec.Command("open", url) }

// openFolder opens path in Finder: open, like the browser's page.
func openFolder(path string) error { return startOpener(browserCommand(path)) }
