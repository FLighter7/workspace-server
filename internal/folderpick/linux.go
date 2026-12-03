//go:build linux

package folderpick

import (
	"context"
	"os"
	"os/exec"
)

// available: zenity (GNOME and most others) or kdialog (KDE) is installed.
// Whether it can reach the desktop, from a server the user's service
// manager started, shows only when it runs.
func available() bool {
	_, zenity := exec.LookPath("zenity")
	_, kdialog := exec.LookPath("kdialog")
	return zenity == nil || kdialog == nil
}

func pick(ctx context.Context, title, start string) (string, error) {
	if zenity, err := exec.LookPath("zenity"); err == nil {
		args := []string{"--file-selection", "--directory", "--title=" + title}
		if start != "" {
			// The slash makes zenity open the folder itself rather than
			// its parent with the folder selected.
			args = append(args, "--filename="+start+"/")
		}
		return run(ctx, true, zenity, args...)
	}
	if kdialog, err := exec.LookPath("kdialog"); err == nil {
		if start == "" {
			if home, err := os.UserHomeDir(); err == nil {
				start = home
			} else {
				start = "/"
			}
		}
		return run(ctx, true, kdialog, "--getexistingdirectory", start, "--title", title)
	}
	return "", ErrUnsupported
}
