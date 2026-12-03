//go:build darwin

package folderpick

import (
	"context"
	"strings"
)

func available() bool { return true }

// pick asks AppleScript's choose folder, through osascript. The title and
// the folder reach the script as arguments, never as its text. activate
// brings osascript forward first: a server started at login has no window
// of its own, and the window would open behind the browser. Cancel (error
// -128) prints nothing; any other error of the script exits with status 1.
func pick(ctx context.Context, title, start string) (string, error) {
	choose := "set chosen to choose folder with prompt (item 1 of argv)"
	if start != "" {
		choose += " default location (POSIX file (item 2 of argv))"
	}
	args := []string{
		"-e", "on run argv",
		"-e", "activate",
		"-e", "try",
		"-e", choose,
		"-e", "on error number -128",
		"-e", "return \"\"",
		"-e", "end try",
		"-e", "return POSIX path of chosen",
		"-e", "end run",
		title,
	}
	if start != "" {
		args = append(args, start)
	}
	path, err := run(ctx, false, "osascript", args...)
	if err != nil || path == "/" {
		return path, err
	}
	// A folder's POSIX path ends with a slash.
	return strings.TrimSuffix(path, "/"), nil
}
