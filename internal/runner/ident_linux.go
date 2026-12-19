//go:build linux && (amd64 || arm64)

package runner

import (
	"errors"
	"fmt"
	"log"
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

// The runner's privilege, all of it: it starts as uid 0 with the two
// capabilities CAP_SETUID and CAP_SETGID and nothing else in any set,
// leaves uid 0 at once for its own account, and keeps the two. With
// them it does three things and no fourth:
//
//   - it starts a bot's pi under the bot's uid (the kernel clears every
//     capability at that exec: the bots hold none and, with
//     no_new_privs, can never get one);
//   - it does the server's file operations on a thread whose
//     filesystem uid is the owner of the files (setfsuid), so that a
//     path a bot prepared is walked with that bot's rights and no
//     more: there is no root walking a hostile tree here, and no
//     CAP_CHOWN, CAP_DAC_OVERRIDE or CAP_FOWNER to walk it with;
//   - it signals a bot's processes on a thread whose effective uid is
//     the bot's, which needs no CAP_KILL.

const (
	capSetgid = 6
	capSetuid = 7
	twoCaps   = 1<<capSetgid | 1<<capSetuid

	prSetKeepCaps   = 8
	prSetNoNewPrivs = 38
	capVersion3     = 0x20080522
)

type capHeader struct {
	version uint32
	pid     int32
}

// capData is the kernel's struct; the inheritable word is never set
// (nothing is to survive an exec) and only holds the place.
type capData struct{ effective, permitted, _ uint32 }

// none is the "leave it as it is" argument of setresuid.
const none = ^uintptr(0)

// canSwitch reports whether this process holds the two capabilities.
func canSwitch() bool {
	h := capHeader{version: capVersion3}
	var d [2]capData
	if _, _, e := syscall.RawSyscall(syscall.SYS_CAPGET, uintptr(unsafe.Pointer(&h)), uintptr(unsafe.Pointer(&d)), 0); e != 0 {
		return false
	}
	return d[0].effective&twoCaps == twoCaps
}

// allThreads runs a system call on every thread of the process: the Go
// runtime has several by the time main runs, and a credential that
// differs between them is a bug waiting for a goroutine to move.
func allThreads(what string, trap, a1, a2 uintptr) error {
	if _, _, e := syscall.AllThreadsSyscall(trap, a1, a2, 0); e != 0 {
		return fmt.Errorf("%s: %w", what, e)
	}
	return nil
}

// noNewPrivs makes sure that nothing this process starts gains a
// privilege through a setuid bit or a file capability. The pod's
// allowPrivilegeEscalation: false sets it already; it is set again
// here because everything above rests on it, and it cannot be undone.
func noNewPrivs() error {
	return allThreads("no_new_privs", syscall.SYS_PRCTL, prSetNoNewPrivs, 1)
}

// dropRoot leaves uid 0 for the runner's own account and keeps
// CAP_SETUID and CAP_SETGID, in the permitted and effective sets of
// every thread and nowhere else (nothing inheritable, nothing ambient:
// a child that execs has none).
func dropRoot(self cred) error {
	if err := allThreads("keep capabilities", syscall.SYS_PRCTL, prSetKeepCaps, 1); err != nil {
		return err
	}
	if err := syscall.Setgroups(self.groups); err != nil {
		return fmt.Errorf("setgroups: %w", err)
	}
	if err := syscall.Setresgid(self.gid, self.gid, self.gid); err != nil {
		return fmt.Errorf("setresgid: %w", err)
	}
	if err := syscall.Setresuid(self.uid, self.uid, self.uid); err != nil {
		return fmt.Errorf("setresuid: %w", err)
	}
	h := capHeader{version: capVersion3}
	d := [2]capData{{effective: twoCaps, permitted: twoCaps}}
	if err := allThreads("capset", syscall.SYS_CAPSET, uintptr(unsafe.Pointer(&h)), uintptr(unsafe.Pointer(&d))); err != nil {
		return err
	}
	return allThreads("keep capabilities off", syscall.SYS_PRCTL, prSetKeepCaps, 0)
}

// setThread gives the calling thread a filesystem identity. The thread
// must be locked to its goroutine.
func setThread(c cred) error {
	gids := make([]uint32, len(c.groups)+1) // +1: never a nil pointer
	for i, g := range c.groups {
		gids[i] = uint32(g)
	}
	if _, _, e := syscall.RawSyscall(syscall.SYS_SETGROUPS, uintptr(len(c.groups)), uintptr(unsafe.Pointer(&gids[0])), 0); e != 0 {
		return fmt.Errorf("setgroups: %w", e)
	}
	// Neither call reports a failure; asking again with an id that
	// cannot be set returns what is in force.
	_, _, _ = syscall.RawSyscall(syscall.SYS_SETFSGID, uintptr(c.gid), 0, 0)
	_, _, _ = syscall.RawSyscall(syscall.SYS_SETFSUID, uintptr(c.uid), 0, 0)
	gid, _, _ := syscall.RawSyscall(syscall.SYS_SETFSGID, none, 0, 0)
	uid, _, _ := syscall.RawSyscall(syscall.SYS_SETFSUID, none, 0, 0)
	if int(uid) != c.uid || int(gid) != c.gid {
		return fmt.Errorf("the thread is %d:%d on the filesystem, not %d:%d", uid, gid, c.uid, c.gid)
	}
	return nil
}

// as runs fn with the filesystem identity c on this goroutine's
// thread. Files are created as c and permissions are checked as c;
// who may signal or trace the thread does not change, because the
// kernel decides that by the real and saved uid. fn must not start
// goroutines that touch files: they would run as the runner.
func (sw *switcher) as(c cred, fn func() error) error {
	if !sw.on {
		return fn()
	}
	runtime.LockOSThread()
	if err := setThread(c); err != nil {
		sw.restore()
		runtime.UnlockOSThread()
		return err
	}
	err := fn()
	sw.restore()
	runtime.UnlockOSThread()
	return err
}

// restore puts the thread back. A thread that cannot be put back must
// never run another goroutine: there is no way on from that, so the
// process ends and the container starts again.
func (sw *switcher) restore() {
	if err := setThread(sw.self); err != nil {
		log.Fatalf("runner: cannot return to its own user: %v", err)
	}
}

// signal sends sig to pid as uid: a process group (-pgid) or everything
// uid may signal (-1). Only the effective uid of this one thread is
// the bot's for the moment of the call. The real and saved uid stay
// the runner's, so no process of the bot can signal or trace the
// thread meanwhile, and kill(-1) never includes the caller's own
// process. It would include other processes of the runner's uid:
// there are none, the converters run under a uid of their own.
func (sw *switcher) signal(uid, pid int, sig syscall.Signal) error {
	if !sw.on {
		if pid == -1 {
			return nil // everything of the one shared uid: the runner's own chats
		}
		return syscall.Kill(pid, sig)
	}
	if uid == sw.self.uid || uid == 0 {
		return errors.New("not a bot's uid")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if _, _, e := syscall.RawSyscall(syscall.SYS_SETRESUID, none, uintptr(uid), none); e != 0 {
		return fmt.Errorf("seteuid: %w", e)
	}
	err := syscall.Kill(pid, sig)
	_, _, e := syscall.RawSyscall(syscall.SYS_SETRESUID, none, uintptr(sw.self.uid), none)
	if e != 0 || syscall.Geteuid() != sw.self.uid {
		log.Fatalf("runner: cannot return to its own user: %v", e)
	}
	// The effective uid took the filesystem uid along, both ways.
	sw.restore()
	return err
}

// claim prepares a mount point the runner works in. It is called
// twice: as uid 0, before the runner leaves it, and as the runner. A
// fresh volume belongs to root (an emptyDir is root's and open to
// everybody), and root has no CAP_CHOWN here, so such a directory
// stays root's: it is given to the runner's group, which root may do
// with what it owns, and the runner gets through the group what mode
// gives the owner. A directory that is the runner's is set to mode in
// the second call. Nothing below the mount point is touched.
func claim(dir string, mode uint32, self cred) error {
	fd, err := syscall.Open(dir, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("%s: %w", dir, err)
	}
	defer syscall.Close(fd)
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		return err
	}
	me := os.Geteuid()
	switch int(st.Uid) {
	case me:
		if me != self.uid {
			if err := syscall.Fchown(fd, -1, self.gid); err != nil {
				return fmt.Errorf("%s: giving it to group %d: %w", dir, self.gid, err)
			}
			mode |= mode & 0o700 >> 3
		}
		if err := syscall.Fchmod(fd, mode); err != nil {
			return fmt.Errorf("%s: %w", dir, err)
		}
	case self.uid, 0:
		// The other call's: the runner cannot change root's directory,
		// and root, without CAP_FOWNER, not the runner's.
	default:
		return fmt.Errorf("%s belongs to uid %d: it must be the runner's (%d) or root's", dir, st.Uid, self.uid)
	}
	return nil
}

// peerUID is the uid of the process at the other end of a unix socket.
func peerUID(conn syscall.Conn) (int, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return -1, err
	}
	uid, serr := -1, error(nil)
	err = raw.Control(func(fd uintptr) {
		var uc *syscall.Ucred
		if uc, serr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED); serr == nil {
			uid = int(uc.Uid)
		}
	})
	if err == nil {
		err = serr
	}
	return uid, err
}

// owner is the uid and gid a file belongs to.
func owner(fi os.FileInfo) (uid, gid int) {
	st := fi.Sys().(*syscall.Stat_t)
	return int(st.Uid), int(st.Gid)
}
