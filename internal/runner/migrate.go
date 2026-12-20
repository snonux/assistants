package runner

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path"
	"strings"
	"syscall"
)

// Moving a home of the time before bot users to one user per bot.
//
// In such a home every file is the runner's (uid 1000), because every
// bot ran as that uid, and every bot could write every other bot's
// tree. The runner has no right to give a file away (no CAP_CHOWN) and
// wants none: a privileged walk over trees that hostile processes laid
// out is how files outside them change owners (symlinks, hard links,
// a rename in the middle). Instead each bot's tree is copied, and the
// copy is written as the bot: on a thread that is the bot's uid on the
// filesystem, so the kernel makes every new file the bot's, and a path
// that leads out of the tree could only reach what the bot could
// write anyway. The source is read as the runner, which owns it, never
// through a symlink.
//
// A bot's directory goes through these names in its parent, each step
// one rename, so that a start after a crash sees where it was:
//
//	<id>                 the old tree (the runner's)
//	<id>.new             the copy while it is written; thrown away if found
//	<id>.ready           the copy, complete
//	<id>.old             the old tree, out of the way; <id>.ready becomes <id>
//	<id>                 the bot's tree; <id>.old is removed
//
// No bot runs meanwhile: the runner takes no request before this is
// done. When every tree is the bot's, a marker is written and the
// next start does not look.

const (
	layoutFile = stateDir + "/layout"
	layoutNow  = "2\n" // 1 was one uid for all
	sufNew     = ".new"
	sufReady   = ".ready"
	sufOld     = ".old"
	// maxDepth bounds the copy of a tree a bot may have dug.
	maxDepth = 100
)

// migrate brings an older home to this layout. A tree that cannot be
// moved (a full disk) is left as it was and said so: its bot cannot be
// started until a later start succeeds, the others can.
func (s *Server) migrate() {
	if !s.sw.on {
		// A home that is used without bot users has trees of the
		// runner's again: the next start with them must look.
		_ = s.root.Remove(layoutFile)
		return
	}
	if data, err := s.root.ReadFile(layoutFile); err == nil && string(data) == layoutNow {
		return
	}
	failed := s.closeOld()
	for _, id := range s.treeIDs("bots", &failed) {
		if err := s.migrateTree("bots", id); err != nil {
			log.Printf("runner: MIGRATION of bot %s failed, it cannot be started: %v", id, err)
			failed++
		}
	}
	for _, id := range s.treeIDs("trash/chats", &failed) {
		if err := s.migrateTrashChats(id); err != nil {
			log.Printf("runner: MIGRATION of the deleted chats of bot %s failed: %v", id, err)
			failed++
		}
	}
	if failed > 0 {
		log.Printf("runner: the home is not fully migrated (%d failures); the next start tries again", failed)
		return
	}
	if err := s.root.WriteFile(layoutFile, []byte(layoutNow), 0o600); err != nil {
		log.Printf("runner: %v", err)
	}
}

// treeIDs lists the bot ids that have an entry in dir, in any of the
// stages above.
func (s *Server) treeIDs(dir string, failed *int) []string {
	entries := s.migrationEntries(dir, failed)
	seen := map[string]bool{}
	var ids []string
	for _, e := range entries {
		id := e.Name()
		for _, suf := range []string{sufNew, sufReady, sufOld} {
			id = strings.TrimSuffix(id, suf)
		}
		if idRE.MatchString(id) && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids
}

// migrationEntries treats a missing legacy directory as empty. A failed
// inspection leaves the home incomplete so the next start can retry.
func (s *Server) migrationEntries(dir string, failed *int) []fs.DirEntry {
	entries, err := fs.ReadDir(s.root.FS(), dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("runner: MIGRATION could not list %s: %v", dir, err)
		(*failed)++
	}
	return entries
}

// closeOld takes the access of "others" from what an older version
// left open in the home and has no bot to give it to: deleted bots in
// the trash and whatever lies at the top. Under one uid these modes
// kept nobody out; now "others" are the bots.
func (s *Server) closeOld() (failed int) {
	for _, dir := range []string{".", "trash", "trash/chats"} {
		entries := s.migrationEntries(dir, &failed)
		for _, e := range entries {
			name := path.Join(dir, e.Name())
			if name == "bots" || name == "trash" || name == "uploads" || name == "trash/chats" || name == stateDir {
				continue
			}
			if dir == "trash/chats" && s.isBot(e.Name()) {
				continue // migrated with its bot
			}
			if err := s.closeEntry(name); err != nil {
				log.Printf("runner: closing %s to the bots: %v", name, err)
				failed++
			}
		}
	}
	return failed
}

// closeEntry removes the rights of others from one file or directory
// of the runner's. A symlink has no mode, and is not followed.
func (s *Server) closeEntry(name string) error {
	fi, err := s.root.Lstat(name)
	if err != nil {
		return err
	}
	uid, _ := owner(fi)
	if uid != s.sw.self.uid || !(fi.IsDir() || fi.Mode().IsRegular()) || fi.Mode().Perm()&0o007 == 0 {
		return nil
	}
	return s.root.Chmod(name, fi.Mode().Perm()&^0o007)
}

// isBot reports whether id has a directory under bots, in any stage.
func (s *Server) isBot(id string) bool {
	for _, suf := range []string{"", sufNew, sufReady, sufOld} {
		if _, err := s.root.Lstat("bots/" + id + suf); err == nil {
			return true
		}
	}
	return false
}

// migrateTrashChats moves the deleted chats of a bot that still
// exists; those of a bot that is gone were closed by closeOld.
func (s *Server) migrateTrashChats(id string) error {
	if !s.isBot(id) {
		return nil
	}
	return s.migrateTree("trash/chats", id)
}

// migrateTree takes dir/id one step after the other to the bot's uid.
// Every step looks at what is there, so it can be repeated at any
// point.
func (s *Server) migrateTree(dir, id string) error {
	uid, err := s.reg.assign(id)
	if err != nil {
		return err
	}
	tree := path.Join(dir, id)
	who, kind := s.look(tree)
	switch {
	case kind == "other":
		// A symlink or a file a bot put in the directory's place. It is
		// nothing of this bot's and is not touched, now or at a later
		// start; the bot cannot be started on it (checkGate).
		log.Printf("runner: %s is not a directory: left as it is", tree)
		return nil
	case kind == "dir" && who == uid:
		_ = s.removeOwned(s.root, tree+sufNew)
		return s.removeOwned(s.root, tree+sufOld)
	case kind == "dir" && who != s.sw.self.uid:
		return fmt.Errorf("%s belongs to uid %d, which is neither the runner nor the bot", tree, who)
	case kind == "dir":
		if err := s.copyAside(tree, uid); err != nil {
			return err
		}
		if err := s.root.Rename(tree, tree+sufOld); err != nil {
			return err
		}
	}
	// The name is free: the copy takes it, and the old tree goes.
	if who, kind := s.look(tree + sufReady); kind != "dir" || who != uid {
		// Never seen in order: the old tree is moved away only after
		// the copy is complete. Put it back and let the next start copy.
		_ = s.root.Rename(tree+sufOld, tree)
		return fmt.Errorf("%s has no finished copy", tree)
	}
	if err := s.root.Rename(tree+sufReady, tree); err != nil {
		return err
	}
	log.Printf("runner: %s now belongs to its bot (uid %d)", tree, uid)
	return s.removeOwned(s.root, tree+sufOld)
}

// look says what is under a name: "dir" and its owner, "other" (a
// symlink, a file), or "" when nothing is.
func (s *Server) look(name string) (uid int, kind string) {
	fi, err := s.root.Lstat(name)
	switch {
	case err != nil:
		return 0, ""
	case !fi.IsDir():
		return 0, "other"
	}
	uid, _ = owner(fi)
	return uid, "dir"
}

// copyAside makes tree.ready: a complete copy of tree that belongs to
// the bot. A finished copy from an earlier start is kept, a half one
// is started again.
func (s *Server) copyAside(tree string, uid int) error {
	if who, kind := s.look(tree + sufReady); kind == "dir" && who == uid {
		return nil
	}
	if err := s.removeOwned(s.root, tree+sufNew); err != nil {
		return err
	}
	if err := s.ensureGate(s.root, tree+sufNew, uid); err != nil {
		return err
	}
	src, err := s.root.OpenRoot(tree)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := s.root.OpenRoot(tree + sufNew)
	if err != nil {
		return err
	}
	defer dst.Close()
	c := copier{s: s, src: src, dst: dst, who: s.bot(uid)}
	if err := c.dir(".", 0); err != nil {
		return err
	}
	if c.skipped > 0 {
		log.Printf("runner: %s: %d entries were not copied (not files, directories or links, or unreadable)", tree, c.skipped)
	}
	return s.root.Rename(tree+sufNew, tree+sufReady)
}

// copier copies a tree of the runner's into one of a bot's: src and
// dst are the two trees, each opened as a root, and a name means the
// same place in both. It reads as the runner and writes as who.
type copier struct {
	s        *Server
	src, dst *os.Root
	who      cred
	skipped  int
}

// dir copies the entries of the directory rel, which exists in dst.
func (c *copier) dir(rel string, depth int) error {
	if depth > maxDepth {
		c.skipped++
		return nil
	}
	entries, err := fs.ReadDir(c.src.FS(), rel)
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := path.Join(rel, e.Name())
		fi, err := c.src.Lstat(name)
		if err != nil {
			return err
		}
		switch {
		case fi.IsDir():
			err = c.subdir(name, fi, depth)
		case fi.Mode().IsRegular():
			err = c.file(name, fi)
		case fi.Mode()&fs.ModeSymlink != 0:
			err = c.link(name)
		default:
			c.skipped++ // a FIFO, a socket, a device
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (c *copier) subdir(name string, fi fs.FileInfo, depth int) error {
	// Writable for its owner while it is filled, its own mode after.
	if err := c.s.sw.as(c.who, func() error { return c.dst.Mkdir(name, 0o700) }); err != nil {
		return err
	}
	if err := c.dir(name, depth+1); err != nil {
		return err
	}
	return c.s.sw.as(c.who, func() error {
		if err := c.dst.Chmod(name, fi.Mode().Perm()); err != nil {
			return err
		}
		return c.dst.Chtimes(name, fi.ModTime(), fi.ModTime())
	})
}

// file copies one regular file. It is opened as the runner, without
// following a link and without waiting on a FIFO that took the name
// since it was looked at, and written as the bot.
func (c *copier) file(name string, fi fs.FileInfo) error {
	in, err := c.src.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.ELOOP) {
		c.skipped++
		return nil
	}
	if err != nil {
		return err
	}
	defer in.Close()
	if st, err := in.Stat(); err != nil || !st.Mode().IsRegular() {
		c.skipped++
		return nil
	}
	return c.s.sw.as(c.who, func() error {
		out, err := c.dst.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fi.Mode().Perm())
		if err != nil {
			return err
		}
		_, err = io.Copy(out, in)
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
		// The chats are listed by the time of their files.
		return c.dst.Chtimes(name, fi.ModTime(), fi.ModTime())
	})
}

// link copies a symlink as what it is: the same words, pointing
// wherever they point for the bot. It is never followed here.
func (c *copier) link(name string) error {
	target, err := c.src.Readlink(name)
	if err != nil {
		return err
	}
	return c.s.sw.as(c.who, func() error { return c.dst.Symlink(target, name) })
}
