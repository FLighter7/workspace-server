package folderpick

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// The window opens at the folder given, or the nearest folder above it that
// exists; nowhere in particular for a relative path or a file's path all the
// way up.
func TestNearestFolder(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ start, want string }{
		{dir, dir},
		{filepath.Join(dir, "missing", "deeper"), dir},
		{file, dir},
		{filepath.Join(file, "below"), dir},
		{"relative", ""},
		{"", ""},
	} {
		if got := nearestFolder(tc.start); got != tc.want {
			t.Errorf("nearestFolder(%q) = %q, want %q", tc.start, got, tc.want)
		}
	}
}

// A Pick asked for after its context ended shows nothing.
func TestPickAfterTheContextEnded(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Pick(ctx, "x", ""); err != context.Canceled {
		t.Errorf("Pick = %v, want context.Canceled", err)
	}
}
