//go:build unix

package direct

import (
	"os"
	"syscall"
)

// lockFile waits for the lock on f. The kernel drops it with the file, so
// a program that was killed never leaves one behind.
func lockFile(f *os.File) error { return syscall.Flock(int(f.Fd()), syscall.LOCK_EX) }
