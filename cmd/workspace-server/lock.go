package main

import (
	"errors"
	"fmt"
	"os"
)

// errLocked is tryLock's error when another process holds the lock.
var errLocked = errors.New("locked by another process")

// lockFolder locks server.lock in the settings of the WSSData folder wss, so
// that a second server cannot use the folder: the two would overwrite each
// other's files. The lock lasts until unlock is called or the process ends.
// The file stays on disk: removing it would let a server that still holds the
// lock on the removed file and one that locks a new file run together.
//
// The error wraps errLocked when another process holds the lock. Any other
// error means the lock cannot be taken here, as on a file system without
// locks.
func lockFolder(wss string) (unlock func(), err error) {
	path := settingsPath(wss, lockFile)
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := tryLock(f); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	return func() {
		_ = releaseLock(f)
		_ = f.Close()
	}, nil
}

// lockFree reports whether no process holds the lock of the WSSData folder
// wss. It takes and releases the lock, and creates nothing.
func lockFree(wss string) bool {
	if !exists(settingsPath(wss, lockFile)) {
		return true
	}
	unlock, err := lockFolder(wss)
	if err != nil {
		return !errors.Is(err, errLocked)
	}
	unlock()
	return true
}
