package runner

import (
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"syscall"
)

// Listen takes the runner from the state the container starts it in to
// a socket it can serve: it settles who it is, prepares the mount
// points and opens the socket.
//
// With bot users the container starts the runner as uid 0 with exactly
// CAP_SETUID and CAP_SETGID. It is uid 0 for a few system calls: the
// mount points that came as root's are given to the runner's group
// (root may do that with what it owns; it has no CAP_CHOWN), then the
// runner becomes its own account and never touches a file as uid 0
// again. What stays is the two capabilities.
func (s *Server) Listen(socket string) (net.Listener, error) {
	syscall.Umask(0o022)
	if err := noNewPrivs(); err != nil {
		return nil, err
	}
	dir := filepath.Dir(socket)
	if s.BotUsers {
		if err := s.becomeRunner(dir); err != nil {
			return nil, err
		}
	} else {
		log.Print("runner: WARNING: ASSISTANTS_BOT_USERS=off: ALL BOTS RUN AS ONE LINUX USER. " +
			"Every bot's shell can read every other bot's files, memory, chats, temporary chats and tool tickets.")
		if os.Geteuid() == 0 {
			return nil, errors.New("without bot users the runner must not be started as root: start it as uid 1000")
		}
	}
	s.Temp = usableDir(s.Temp)
	_ = os.Remove(socket)
	l, err := net.Listen("unix", socket)
	if err != nil {
		return nil, err
	}
	// The server connects as another uid, through the runner's group.
	// Not the bots: with a user of their own they could otherwise ask
	// here to be started as another bot.
	if err := os.Chmod(socket, 0o660); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

// becomeRunner leaves root and checks that what is left is what the
// rest of this package relies on.
func (s *Server) becomeRunner(socketDir string) error {
	s.sw = switcher{on: true, self: cred{uid: RunnerUID, gid: ReaderGID, groups: []int{ReaderGID}}}
	if os.Geteuid() != 0 || !canSwitch() {
		return fmt.Errorf("one user per bot needs the runner to start as uid 0 with the capabilities SETUID and SETGID "+
			"(it is uid %d, capabilities present: %v). Fix the container's securityContext, or set ASSISTANTS_BOT_USERS=off "+
			"to run all bots as one user, which lets them read each other's files", os.Geteuid(), canSwitch())
	}
	// The groups first: root may give a directory only to a group it
	// is in.
	if err := syscall.Setgroups(s.sw.self.groups); err != nil {
		return fmt.Errorf("setgroups: %w", err)
	}
	if err := s.mountPoints(socketDir); err != nil {
		return err
	}
	if err := dropRoot(s.sw.self); err != nil {
		return fmt.Errorf("leaving root: %w", err)
	}
	if os.Getuid() != RunnerUID || os.Geteuid() != RunnerUID || !canSwitch() {
		return errors.New("the runner did not become its own user with the two capabilities")
	}
	log.Printf("runner: one user per bot: the runner is uid %d with CAP_SETUID and CAP_SETGID, the bots are uids from %d", RunnerUID, BotUIDBase)
	return s.mountPoints(socketDir)
}

// usableDir returns dir if it is a directory, and "" otherwise: the
// scratch of the temporary chats is optional, and the runner must come
// up without it.
func usableDir(dir string) string {
	if dir == "" {
		return ""
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		log.Printf("runner: no scratch for temporary chats at %s", dir)
		return ""
	}
	return dir
}
