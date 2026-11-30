package store

import (
	"errors"
	"os"
	"path/filepath"
	"time"
)

// LockWait is how long a bm process waits for another one to finish writing.
// Writes take milliseconds, so this only runs out if something is stuck.
var LockWait = 10 * time.Second

// errBusy is what tryLock returns while someone else holds the lock.
var errBusy = errors.New("busy")

// withLock lets one bm process at a time write the notes (the cli, the
// hooks and the vscode extension all do). It's an OS file lock, not a lock
// file: the OS drops it when the process exits, even after a kill -9, so
// there's never a leftover lock to wait out.
func (r *Repo) withLock(fn func() error) error {
	if err := os.MkdirAll(r.Base, 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(r.Base, "lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	deadline := time.Now().Add(LockWait)
	for {
		err := tryLock(f)
		if err == nil {
			break
		}
		if !errors.Is(err, errBusy) {
			return err
		}
		if time.Now().After(deadline) {
			return errors.New("another bm process has been writing the notes for 10 seconds, try again in a moment")
		}
		time.Sleep(20 * time.Millisecond)
	}
	defer unlock(f)
	return fn()
}
