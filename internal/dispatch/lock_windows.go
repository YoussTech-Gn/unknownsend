//go:build windows

package dispatch

import (
	"os"

	"golang.org/x/sys/windows"
)

// lockFile takes an exclusive lock on f. Windows drops the lock when the
// process dies, so a crashed worker never leaves the store locked.
func lockFile(f *os.File) error {
	var overlapped windows.Overlapped
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &overlapped)
}

func unlockFile(f *os.File) error {
	var overlapped windows.Overlapped
	return windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &overlapped)
}
