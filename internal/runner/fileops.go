package runner

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path"
	"strconv"
	"strings"
	"syscall"
)

// The server's file operations. The server mounts the home read-only,
// so the files keep their owners and the server holds no write access
// a planted symlink could abuse. Each operation is done as the owner
// of the place it is for, on a thread that is that owner on the
// filesystem: a path that a bot has bent (a symlink, a directory moved
// away) is then followed with that bot's rights, which is what the bot
// could do itself, and os.Root keeps it inside the home besides.

// place is where a file operation happens and as whom: a bot's
// directory (in the home, or a temporary chat's in the scratch), opened
// as a root of its own, or the home itself for what is the runner's.
// The paths given to its methods are relative to root.
type place struct {
	s    *Server
	root *os.Root
	who  cred
	bot  string // whose directory it is; "" for the runner's own
}

// close closes a root that was opened for this place.
func (p place) close() {
	if p.root != nil && p.bot != "" {
		p.root.Close()
	}
}

// whose says which bot a path in the home belongs to, and where that
// bot's directory ends in the path: "bots/<id>" or "trash/chats/<id>".
// bot is "" for the runner's own (the uploads as they were sent). A
// path that is neither is not written: the list of what the server may
// ask for is short on purpose.
func whose(p string) (bot, gate, rel string, err error) {
	parts := strings.Split(p, "/")
	n := 0
	switch {
	case len(parts) >= 2 && parts[0] == "bots" && idRE.MatchString(parts[1]):
		bot, n = parts[1], 2
	case len(parts) >= 3 && parts[0] == "trash" && parts[1] == "chats" && idRE.MatchString(parts[2]):
		bot, n = parts[2], 3
	case len(parts) >= 2 && parts[0] == "uploads" && idRE.MatchString(parts[1]):
		return "", "", p, nil
	default:
		return "", "", "", fmt.Errorf("%q is not a place the runner writes", p)
	}
	rel = "." // the directory itself
	if len(parts) > n {
		rel = path.Join(parts[n:]...)
	}
	return bot, path.Join(parts[:n]...), rel, nil
}

// homePlace returns where and as whom a path in the home is worked on,
// and the path inside that place. With make the bot's directory is
// made if it is missing (and the bot given a uid if it has none): for
// the operations that create.
func (s *Server) homePlace(p string, make bool) (place, string, error) {
	if err := validPath(p); err != nil {
		return place{}, "", err
	}
	bot, gate, rel, err := whose(p)
	if err != nil {
		return place{}, "", err
	}
	if bot == "" {
		return place{s: s, root: s.root, who: s.sw.self}, rel, nil
	}
	uid, err := s.uidOf(bot, make)
	if err != nil {
		return place{}, "", err
	}
	root, err := s.openGate(s.root, gate, uid, make)
	return place{s: s, root: root, who: s.bot(uid), bot: bot}, rel, err
}

// fileOp changes the home, or a temporary chat's scratch, on the
// server's behalf.
func (s *Server) fileOp(req *Request, body io.Reader) error {
	switch {
	case req.Op == "temp_wipe":
		return s.WipeTemp()
	case req.Temp != "":
		return s.tempOp(req, body)
	case req.Op == "rename":
		return s.rename(req.Path, req.To)
	}
	p, rel, err := s.homePlace(req.Path, req.Op == "mkdir" || req.Op == "write")
	defer p.close()
	if err != nil {
		return err
	}
	switch req.Op {
	case "mkdir":
		return s.sw.as(p.who, func() error { return p.root.MkdirAll(rel, 0o755) })
	case "remove":
		if rel == "." {
			return errors.New("a bot's directory is not removed, it is moved to the trash")
		}
		return s.sw.as(p.who, func() error { return p.root.RemoveAll(rel) })
	case "write":
		return p.write(rel, io.LimitReader(body, req.Size), req.Size)
	case "convert":
		return s.convertInHome(p, req.Path, req.To)
	}
	return fmt.Errorf("unknown op %q", req.Op)
}

// convertInHome converts a document to a file in the same directory of
// the same owner.
func (s *Server) convertInHome(p place, from, to string) error {
	if err := validPath(to); err != nil {
		return err
	}
	_, gate, rel, err := whose(from)
	if err != nil {
		return err
	}
	_, toGate, toRel, err := whose(to)
	if err != nil || toGate != gate {
		return fmt.Errorf("bad target %q", to)
	}
	return p.convert(rel, toRel)
}

// rename moves a file inside one bot's directories (a chat to the
// trash and back), or a whole bot to the trash: the deletion of a bot.
// Nothing moves from one bot to another.
func (s *Server) rename(from, to string) error {
	if err := validPath(to); err != nil {
		return err
	}
	if bot, ok := deletion(from, to); ok {
		return s.deleteBot(bot, to)
	}
	src, relFrom, err := s.homePlace(from, false)
	defer src.close()
	if err != nil {
		return err
	}
	dst, relTo, err := s.homePlace(to, true)
	defer dst.close()
	if err != nil {
		return err
	}
	if src.bot == "" || src.bot != dst.bot || relFrom == "." || relTo == "." {
		return fmt.Errorf("a move from %q to %q is not offered", from, to)
	}
	return s.sw.as(src.who, func() error { return move(src.root, relFrom, dst.root, relTo) })
}

// move renames a file from one directory of a bot to another of the
// same bot. The two parents are opened inside their roots; the names
// in them are single elements, which rename takes as they are, link or
// not.
func move(src *os.Root, from string, dst *os.Root, to string) error {
	if err := dst.MkdirAll(path.Dir(to), 0o755); err != nil {
		return err
	}
	a, err := src.OpenFile(path.Dir(from), os.O_RDONLY|syscall.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	defer a.Close()
	b, err := dst.OpenFile(path.Dir(to), os.O_RDONLY|syscall.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	defer b.Close()
	return syscall.Renameat(int(a.Fd()), path.Base(from), int(b.Fd()), path.Base(to))
}

// deletion recognises the move that deletes a bot: its directory, to a
// name directly in the trash.
func deletion(from, to string) (bot string, ok bool) {
	f, t := strings.Split(from, "/"), strings.Split(to, "/")
	if len(f) == 2 && f[0] == "bots" && idRE.MatchString(f[1]) && len(t) == 2 && t[0] == "trash" && t[1] != "chats" {
		return f[1], true
	}
	return "", false
}

// deleteBot ends a bot: every process of its uid is killed, its
// directory goes to the trash, its scratch is removed. The uid stays
// the bot's in the registry and is never given to another bot: the
// files in the trash are owned by it, and a delete that was a mistake
// is undone by moving the directory back.
func (s *Server) deleteBot(bot, to string) error {
	uid, err := s.uidOf(bot, false)
	if err != nil {
		return err
	}
	if err := s.checkGate(s.root, "bots/"+bot, uid); err != nil {
		return err
	}
	if _, kind := s.look(to); kind != "" {
		return fmt.Errorf("%s exists", to)
	}
	st := s.state(bot)
	st.mu.Lock()
	defer st.mu.Unlock()
	if s.sw.on {
		// One call, and the kernel signals all of them at once: none is
		// left to start another.
		if err := s.sw.signal(uid, -1, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			return fmt.Errorf("stopping the bot's processes: %w", err)
		}
	}
	// As the bot, with the runner's group: moving a directory to
	// another parent needs the right to write the directory itself.
	if err := s.sw.as(s.maker(uid), func() error { return s.root.Rename("bots/"+bot, to) }); err != nil {
		return err
	}
	if s.scratchRoot != nil {
		_ = s.removeOwned(s.scratchRoot, bot)
	}
	return nil
}

// tempOp is a file operation in the scratch of a temporary chat: the
// chat's directory is made for its bot, its uploads are written and
// converted there, and the whole directory is removed when the chat
// ends. Nothing else is offered: no rename out of the scratch, and no
// path the server could aim elsewhere.
func (s *Server) tempOp(req *Request, body io.Reader) error {
	if s.tempRoot == nil {
		return errNoTemp
	}
	if !idRE.MatchString(req.Temp) {
		return errors.New("bad temporary chat id")
	}
	switch req.Op {
	case "temp_remove":
		return s.removeOwned(s.tempRoot, req.Temp)
	case "temp_begin":
		_, err := s.tempGate(req.Bot, req.Temp)
		return err
	}
	if err := validPath(req.Path); err != nil {
		return err
	}
	chat, err := s.tempPlace(req.Temp)
	defer chat.close()
	if err != nil {
		return err
	}
	switch req.Op {
	case "write":
		return chat.write(req.Path, io.LimitReader(body, req.Size), req.Size)
	case "convert":
		if err := validPath(req.To); err != nil {
			return err
		}
		return chat.convert(req.Path, req.To)
	}
	return fmt.Errorf("unknown op %q for a temporary chat", req.Op)
}

// tempGate makes the directory of a temporary chat, as its bot's: no
// other bot can read the chat while it lives.
func (s *Server) tempGate(bot, chat string) (int, error) {
	if s.tempRoot == nil {
		return 0, errNoTemp
	}
	if !idRE.MatchString(bot) {
		return 0, errors.New("bad bot id")
	}
	uid, err := s.uidOf(bot, false)
	if err != nil {
		return 0, err
	}
	return uid, s.ensureGate(s.tempRoot, chat, uid)
}

// tempPlace is the directory of a temporary chat that was begun. Whose
// it is, is read from the directory: only the runner makes entries in
// the scratch, each as the bot of its chat.
func (s *Server) tempPlace(chat string) (place, error) {
	fi, err := s.tempRoot.Lstat(chat)
	if errors.Is(err, fs.ErrNotExist) {
		return place{}, errors.New("this temporary chat has no directory: it has ended, or was never begun")
	}
	if err != nil {
		return place{}, err
	}
	uid, _ := owner(fi)
	if !fi.IsDir() || (s.sw.on && !s.reg.known(uid)) {
		return place{}, fmt.Errorf("the scratch entry %s is no bot's directory", chat)
	}
	root, err := s.openGate(s.tempRoot, chat, uid, false)
	return place{s: s, root: root, who: s.bot(uid), bot: "temporary"}, err
}

// write stores a file through a temporary name, so a reader never sees
// half of an upload or of a memory file.
func (p place) write(name string, body io.Reader, size int64) error {
	return p.s.sw.as(p.who, func() error {
		if err := p.root.MkdirAll(path.Dir(name), 0o755); err != nil {
			return err
		}
		// A name of its own for every request: two writes to one path at
		// the same time must not share a temporary file.
		tmp := name + ".tmp-" + strconv.FormatUint(rand.Uint64(), 36)
		f, err := p.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return err
		}
		n, err := io.Copy(f, body)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil && n != size {
			err = fmt.Errorf("short write: %d of %d bytes", n, size)
		}
		if err != nil {
			_ = p.root.Remove(tmp)
			return err
		}
		return p.root.Rename(tmp, name)
	})
}
