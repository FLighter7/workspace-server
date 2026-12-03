//go:build darwin || linux

package folderpick

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// run runs a program that shows the window and prints the folder chosen;
// nothing printed is the window closed without a choice. exitOneCancels
// says that exit status 1 is that too, as with zenity and kdialog.
func run(ctx context.Context, exitOneCancels bool, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return "", ctxErr
	}
	var exit *exec.ExitError
	if exitOneCancels && errors.As(err, &exit) && exit.ExitCode() == 1 {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("choose a folder: %s: %w: %s", name, err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSuffix(string(out), "\n"), nil
}
