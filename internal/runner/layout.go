package runner

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
)

// Every path the runner writes, with its owner and mode on purpose.
// "bot" is the bot's own uid; 1000 is the runner (as owner) and the
// group through which the server reads.
//
//	<home>                         1000:1000 0751  the bots pass, and cannot list
//	<home>/.assistants             1000:1000 0700  the registry of bot users
//	<home>/bots                    1000:1000 0771
//	<home>/bots/<bot>              bot:1000  0750  the bot's directory; all below is the bot's
//	<home>/uploads                 1000:1000 0750  what people attach, as it was sent; no bot
//	<home>/trash                   1000:1000 0771
//	<home>/trash/<stamp>-<bot>     bot:1000  0750  a deleted bot, under a uid nobody gets again
//	<home>/trash/chats             1000:1000 0771
//	<home>/trash/chats/<bot>       bot:1000  0750  the bot's deleted chats
//	<temp>                         1000:1000 0771  memory-only
//	<temp>/<chat>                  bot:1000  0750  a temporary chat of that bot
//	<scratch>                      1000:1000 0771  /run/assistants-scratch/bots
//	<scratch>/<bot>                bot:bot   0700  pi's agent directory, TMPDIR, XDG_RUNTIME_DIR
//	<socket dir>                   1000:1000 0750  the socket itself 0660
//
// On a volume that came as root's (an emptyDir), a top directory stays
// root's with group 1000 and the group gets the owner's bits (claim).
// The 0771 directories are where the runner makes a bot's directory:
// on a thread that is the bot on the filesystem and holds group 1000,
// so that the new directory is the bot's from its first moment and no
// chown is ever needed.
const (
	modeHome   = 0o751
	modeParent = 0o771
	modeGate   = 0o750
	modeClosed = 0o750
)

// bot is the identity for work inside a bot's own tree: the bot and no
// group but its own. What a planted symlink can reach from there is
// what the bot could reach itself.
func (s *Server) bot(uid int) cred { return cred{uid: uid, gid: s.gidOf(uid)} }

// maker is the bot with the runner's group: for the one step that
// needs both, an entry of the bot's in a directory of the runner's.
func (s *Server) maker(uid int) cred {
	return cred{uid: uid, gid: s.sw.self.gid, groups: []int{s.sw.self.gid}}
}

// gidOf is a bot's own group: the same number as its uid.
func (s *Server) gidOf(uid int) int {
	if !s.sw.on {
		return s.sw.self.gid
	}
	return uid
}

// uidOf returns the uid of a bot. With assign a bot that has none gets
// one; without, an unknown bot is an error.
func (s *Server) uidOf(bot string, assign bool) (int, error) {
	if !s.sw.on {
		return s.sw.self.uid, nil
	}
	if assign {
		return s.reg.assign(bot)
	}
	if uid, ok := s.reg.lookup(bot); ok {
		return uid, nil
	}
	return 0, fmt.Errorf("bot %s has no directory here", bot)
}

// prepare makes the top of the home. Everything here is the runner's
// own; the modes are set every start, so that a home from an older
// version is closed where it was open. The home itself was seen to by
// claim where it is a mount point.
func (s *Server) prepare() error {
	if fi, err := s.root.Stat("."); err != nil {
		return err
	} else if uid, _ := owner(fi); uid == os.Geteuid() {
		if err := s.root.Chmod(".", modeHome); err != nil {
			return fmt.Errorf("the home: %w", err)
		}
	}
	dirs := []struct {
		name string
		mode os.FileMode
	}{{stateDir, 0o700}, {"bots", modeParent}, {"uploads", modeClosed}, {"trash", modeParent}, {"trash/chats", modeParent}}
	for _, d := range dirs {
		if err := s.root.MkdirAll(d.name, d.mode); err != nil {
			return err
		}
		if err := s.root.Chmod(d.name, d.mode); err != nil {
			return fmt.Errorf("%s in the home: %w", d.name, err)
		}
	}
	return nil
}

// ensureGate makes name under root the directory of the bot uid, or
// finds it so. The parent is the runner's and only the runner's group
// can write there, so what is found under the name was put there by
// this program.
func (s *Server) ensureGate(root *os.Root, name string, uid int) error {
	err := s.sw.as(s.maker(uid), func() error {
		err := root.Mkdir(name, modeGate)
		if errors.Is(err, fs.ErrExist) {
			return nil
		}
		if err != nil {
			return err
		}
		return root.Chmod(name, modeGate) // whatever the umask is
	})
	if err != nil {
		return fmt.Errorf("making %s: %w", name, err)
	}
	return s.checkGate(root, name, uid)
}

// checkGate refuses a bot's directory that is not a directory of that
// bot: a symlink, somebody else's, or one of a home that was not
// migrated. A mode the bot changed is put back: the bot owns the
// directory and could open it to the others.
func (s *Server) checkGate(root *os.Root, name string, uid int) error {
	fi, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not a directory", name)
	}
	if !s.sw.on {
		return nil
	}
	if have, _ := owner(fi); have != uid {
		return fmt.Errorf("%s belongs to uid %d, not to its bot's (%d)", name, have, uid)
	}
	if fi.Mode().Perm() != modeGate {
		// With the runner's group, to pass the directories above it.
		return s.sw.as(s.maker(uid), func() error { return root.Chmod(name, modeGate) })
	}
	return nil
}

// openGate opens a bot's directory as a root of its own, after
// checking (or, with make, making) it. The runner opens it, reading
// through its group; what is then done in it is done as the bot, and
// cannot leave it: not through a symlink, and not through "..".
func (s *Server) openGate(parent *os.Root, name string, uid int, make bool) (*os.Root, error) {
	var err error
	if make {
		err = s.ensureGate(parent, name, uid)
	} else {
		err = s.checkGate(parent, name, uid)
	}
	if err != nil {
		return nil, err
	}
	return parent.OpenRoot(name)
}

// removeOwned removes an entry of a directory of the runner's, as the
// entry's owner: the runner has no right to empty a bot's directory,
// and needs none. The entry's parent is opened by the runner, so that
// the owner need not be able to read the way there.
func (s *Server) removeOwned(root *os.Root, name string) error {
	fi, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	c := s.sw.self
	if uid, _ := owner(fi); s.sw.on && uid != c.uid {
		if uid != ConvertUID && !s.reg.known(uid) {
			return fmt.Errorf("%s belongs to uid %d, which is no bot's", name, uid)
		}
		c = cred{uid: uid, gid: uid, groups: []int{s.sw.self.gid}}
	}
	if dir := path.Dir(name); dir != "." {
		parent, err := root.OpenRoot(dir)
		if err != nil {
			return err
		}
		defer parent.Close()
		root, name = parent, path.Base(name)
	}
	return s.sw.as(c, func() error { return root.RemoveAll(name) })
}

// empty removes everything in dir, each entry as its owner. The
// directory itself stays: it is a mount point, or the runner's.
func (s *Server) empty(dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	var first error
	for _, e := range entries {
		if err := s.removeOwned(root, e.Name()); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// botScratch makes the bot's own corner of the scratch: closed to
// everybody else, the server included, which has no business there.
func (s *Server) botScratch(bot string, uid int) (string, error) {
	c := cred{uid: uid, gid: s.gidOf(uid), groups: []int{s.sw.self.gid}}
	err := s.sw.as(c, func() error {
		err := s.scratchRoot.Mkdir(bot, 0o700)
		if err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	fi, err := s.scratchRoot.Lstat(bot)
	if err != nil || !fi.IsDir() {
		return "", fmt.Errorf("the scratch of bot %s is not a directory", bot)
	}
	if have, _ := owner(fi); s.sw.on && have != uid {
		return "", fmt.Errorf("the scratch of bot %s belongs to uid %d", bot, have)
	}
	err = s.sw.as(s.bot(uid), func() error {
		for _, d := range []string{"tmp", "run"} {
			if err := s.scratchRoot.MkdirAll(bot+"/"+d, 0o700); err != nil {
				return err
			}
		}
		return s.scratchRoot.Chmod(bot, 0o700)
	})
	return filepath.Join(s.Scratch, bot), err
}

// mountPoints prepares the directories that come with the pod: see
// claim. It runs once as root and once as the runner. A missing
// optional one is left out.
func (s *Server) mountPoints(socketDir string) error {
	self := s.sw.self
	if err := claim(s.Home, modeHome, self); err != nil {
		return err
	}
	if err := claim(socketDir, modeClosed, self); err != nil {
		return err
	}
	if s.Temp != "" {
		if err := claim(s.Temp, modeParent, self); err != nil {
			log.Printf("runner: no scratch for temporary chats: %v", err)
			s.Temp = ""
		}
	}
	// Bots traverse the mount to reach their own scratch. Only the
	// runner can list or create entries there.
	err := claim(filepath.Dir(s.Scratch), modeHome, self)
	if errors.Is(err, fs.ErrNotExist) {
		// openScratch creates a nested custom path as the runner.
		return nil
	}
	return err
}
