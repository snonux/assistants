//go:build !(linux && (amd64 || arm64))

package runner

import (
	"errors"
	"os"
	"syscall"
)

// Where the runner cannot switch users (it is built for the Linux of
// the image; this file is for everything else the package compiles
// on), every bot runs as the runner itself: ASSISTANTS_BOT_USERS=off.

var errNoUsers = errors.New("one user per bot needs Linux on amd64 or arm64")

func canSwitch() bool                                 { return false }
func noNewPrivs() error                               { return nil }
func dropRoot(cred) error                             { return errNoUsers }
func claim(string, uint32, cred) error                { return errNoUsers }
func peerUID(syscall.Conn) (int, error)               { return -1, errNoUsers }
func owner(os.FileInfo) (uid, gid int)                { return os.Getuid(), os.Getgid() }
func (sw *switcher) as(_ cred, fn func() error) error { return fn() }

func (sw *switcher) signal(_, pid int, sig syscall.Signal) error {
	if pid == -1 {
		return nil
	}
	return syscall.Kill(pid, sig)
}
