//go:build windows

package filelock

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// Lock acquires an exclusive lock on path and returns a function that releases it.
func Lock(path string) (func() error, error) {
	return lock(path, windows.LOCKFILE_EXCLUSIVE_LOCK)
}

// TryLock acquires an exclusive lock without waiting. It returns an error matching
// ErrContended when another process already holds the lock.
func TryLock(path string) (func() error, error) {
	return lock(path, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY)
}

// TryLockShared takes a shared lock without waiting. It returns an error
// matching ErrContended if an exclusive lock is held.
func TryLockShared(path string) (func() error, error) {
	return lock(path, windows.LOCKFILE_FAIL_IMMEDIATELY)
}

func lock(path string, flags uint32) (func() error, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lock file: %w", err)
	}
	var overlapped windows.Overlapped
	if err := windows.LockFileEx(windows.Handle(file.Fd()), flags, 0, 1, 0, &overlapped); err != nil {
		_ = file.Close()
		if flags&windows.LOCKFILE_FAIL_IMMEDIATELY != 0 && err == windows.ERROR_LOCK_VIOLATION {
			err = errors.Join(ErrContended, err)
		}
		return nil, fmt.Errorf("acquire file lock: %w", err)
	}
	return func() error {
		unlockErr := windows.UnlockFileEx(windows.Handle(file.Fd()), 0, 1, 0, &overlapped)
		closeErr := file.Close()
		if unlockErr != nil {
			if closeErr != nil {
				return fmt.Errorf("unlock file lock: %v; close lock file: %w", unlockErr, closeErr)
			}
			return fmt.Errorf("unlock file lock: %w", unlockErr)
		}
		if closeErr != nil {
			return fmt.Errorf("close lock file: %w", closeErr)
		}
		return nil
	}, nil
}
