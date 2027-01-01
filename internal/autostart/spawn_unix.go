//go:build !windows

package autostart

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// StartDetached starts binary with args in the background and lets go of it:
// its standard streams are the null device, but for the output when out is
// given, and it has a session of its own, so that neither a Ctrl+C in the
// terminal that ran this command nor the closing of its window reaches it. Its
// working folder is the root, so that it keeps no disk from being unmounted.
func StartDetached(binary string, args []string, out *os.File) error {
	cmd := exec.Command(binary, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Dir = "/"
	if out != nil {
		cmd.Stdout = out
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s in the background: %w", binary, err)
	}
	return cmd.Process.Release()
}
