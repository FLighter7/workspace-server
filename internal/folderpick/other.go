//go:build !darwin && !linux && !windows

package folderpick

import "context"

func available() bool { return false }

func pick(ctx context.Context, title, start string) (string, error) { return "", ErrUnsupported }
