//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package dispatch

import (
	"os"

	"golang.org/x/sys/unix"
)

// lockFile takes an exclusive lock on f. The kernel drops the lock when the
// process dies, so a crashed worker never leaves the store locked.
func lockFile(f *os.File) error {
	for {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX)
		if err != unix.EINTR {
			return err
		}
	}
}

func unlockFile(f *os.File) error {
	return unix.Flock(int(f.Fd()), unix.LOCK_UN)
}
