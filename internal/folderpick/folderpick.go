// Package folderpick shows the system's own window for choosing a folder on
// the computer the server runs on, which is the one its page is open on: a
// page in a browser never learns the path of a folder chosen there.
package folderpick

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

// ErrUnsupported: this system has no window to choose a folder in that the
// server knows how to show.
var ErrUnsupported = errors.New("choosing a folder in a window is not supported on " + runtime.GOOS)

// Available reports whether Pick can show a window here.
func Available() bool { return available() }

// Pick shows the window, titled title, open at start, or at the nearest
// folder above it that exists, and waits for it. It returns the path of the
// folder chosen, or "" when the window was closed without a choice.
// Cancelling ctx closes the window and returns ctx's error.
func Pick(ctx context.Context, title, start string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return pick(ctx, title, nearestFolder(start))
}

// nearestFolder returns start, or the nearest folder above it, that exists;
// "" when start is not an absolute path or no folder on its way up exists.
func nearestFolder(start string) string {
	if start == "" || !filepath.IsAbs(start) {
		return ""
	}
	for dir := filepath.Clean(start); ; {
		if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}
