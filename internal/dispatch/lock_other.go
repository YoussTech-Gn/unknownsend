//go:build !(darwin || dragonfly || freebsd || linux || netbsd || openbsd || windows)

package dispatch

import (
	"errors"
	"os"
)

// Without a file lock two workers could overwrite each other's attempts, so
// the store refuses to run rather than risk a duplicate send.
func lockFile(*os.File) error {
	return errors.New("dispatch store needs file locking, which this platform does not provide")
}

func unlockFile(*os.File) error {
	return nil
}
