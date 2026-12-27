package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"git.buetow.org/assistants/internal/replica"
	"git.buetow.org/assistants/internal/safefile"
	"git.buetow.org/assistants/internal/sessions"
	"git.buetow.org/assistants/internal/uploads"
)

// ReplicaFiles projects only explicitly portable data. The peer never chooses
// a filesystem path. The temporary root is deliberately absent.
type ReplicaFiles struct{ Server *Server }

var uploadName = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,120}$`)
var sessionName = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,128}\.jsonl$`)

func homeEntries(root *os.Root, dir string) ([]os.DirEntry, error) {
	f, st, err := safefile.OpenOrDir(root, dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if !st.IsDir() {
		return nil, replica.ErrInvalid
	}
	return f.ReadDir(-1)
}

func (d ReplicaFiles) Inventory() (replica.Inventory, error) {
	chats := make(map[object]string)
	keys, err := d.keys(chats)
	return replica.Inventory{Keys: keys, Read: func(key string) ([]byte, error) {
		return d.readKey(key, chats)
	}}, err
}

func (d ReplicaFiles) keys(chats map[object]string) ([]string, error) {
	s := d.Server
	bs, err := s.Bots.List()
	if err != nil {
		return nil, err
	}
	var keys []string
	if d.Full() {
		keys, err = d.extraKeys()
		if err != nil {
			return nil, err
		}
	}
	for _, b := range bs {
		if d.Full() {
			receipts, err := s.receiptKeys(b.ID)
			if err != nil {
				return nil, err
			}
			keys = append(keys, receipts...)
			files, err := d.workspaceKeys(b.ID)
			if err != nil {
				files = []string{"file/" + b.ID} // see botKeys
			}
			keys = append(keys, files...)
			keys = append(keys, "access/"+b.ID, "avatar/"+b.ID)
		}
		keys = append(keys, "profile/"+b.ID, "memory/"+b.ID+"/MEMORY.md")
		keys = append(keys, d.botKeys(b.ID, chats)...)
	}
	dirs, err := homeEntries(s.HomeRoot, "uploads")
	if err != nil {
		return nil, err
	}
	for _, u := range dirs {
		if !u.IsDir() || !uuidPattern.MatchString(u.Name()) {
			continue
		}
		files, err := homeEntries(s.HomeRoot, "uploads/"+u.Name())
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			if file.Type().IsRegular() && validUpload(file.Name()) {
				keys = append(keys, "upload/"+u.Name()+"/"+file.Name())
			}
		}
	}
	return keys, nil
}

// botKeys lists a bot's chats and memory. The bot can close its own
// directories to the server. Then the key names only the directory, which
// is no valid object: it is counted as deferred, the files known from
// before are too (their Read fails), and the other bots go on.
func (d ReplicaFiles) botKeys(id string, chats map[object]string) []string {
	var keys []string
	entries, err := homeEntries(d.Server.HomeRoot, sessions.Dir(id))
	if err != nil {
		keys = append(keys, "chat/"+id)
	}
	for _, e := range entries {
		base, ok := strings.CutSuffix(e.Name(), ".jsonl")
		i := strings.LastIndexByte(base, '_')
		if !ok || i < 0 || !uuidPattern.MatchString(base[i+1:]) {
			continue
		}
		// Match Store.Find's first suffix match in lexical order, even
		// for a journal key whose file no longer qualifies for discovery.
		o := object{"chat", id, base[i+1:]}
		if old := chats[o]; old == "" || e.Name() < old {
			chats[o] = e.Name()
		}
		if e.Type().IsRegular() && sessionName.MatchString(e.Name()) && !strings.Contains(base[:i], "_") {
			keys = append(keys, "chat/"+id+"/"+o.name)
		}
	}
	entries, err = homeEntries(d.Server.HomeRoot, path.Join("bots", id, "memory"))
	if err != nil {
		keys = append(keys, "memory/"+id)
	}
	for _, e := range entries {
		if e.Type().IsRegular() && memoryNameRE.MatchString("memory/"+e.Name()) {
			keys = append(keys, "memory/"+id+"/memory/"+e.Name())
		}
	}
	return keys
}

// absent reports that there is no such file any more, also when something
// else is in its place: a directory, or a file where its directory was.
func absent(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || errors.Is(err, safefile.ErrNotRegular)
}

func validUpload(name string) bool {
	return uploadName.MatchString(name) && name != "." && name != ".." && !strings.Contains(name, ".tmp-")
}

type object struct{ kind, bot, name string }

func parseObject(key string) (object, error) {
	kind, tail, ok := strings.Cut(key, "/")
	bot, name, has := strings.Cut(tail, "/")
	if ok && uuidPattern.MatchString(bot) {
		switch {
		case kind == "profile" && !has, kind == "chat" && uuidPattern.MatchString(name),
			kind == "memory" && memoryNameRE.MatchString(name), kind == "upload" && validUpload(name):
			return object{kind, bot, name}, nil
		}
	}
	return object{}, replica.ErrInvalid
}

func (d ReplicaFiles) parse(key string) (object, error) {
	if d.Full() && strings.HasPrefix(key, "file/") {
		id, name, _ := strings.Cut(key[5:], "/")
		if uuidPattern.MatchString(id) && workspacePath(name) {
			return object{"file", id, name}, nil
		}
	}
	return parseObject(key)
}

func (d ReplicaFiles) file(o object) (string, int, error) {
	switch o.kind {
	case "file":
		return path.Join("bots", o.bot, o.name), replica.MaxObject, nil
	case "memory":
		return path.Join("bots", o.bot, o.name), memoryFileCap, nil
	case "upload":
		return path.Join("uploads", o.bot, o.name), uploads.MaxBytes, nil
	case "chat":
		file, err := d.Server.Sessions.Find(o.bot, o.name)
		if errors.Is(err, sessions.ErrNotFound) {
			return "", 0, nil
		}
		if err != nil {
			return "", 0, err
		}
		if !sessionName.MatchString(path.Base(file)) {
			return "", 0, replica.ErrInvalid
		}
		return file, replica.MaxObject, nil
	}
	return "", 0, replica.ErrInvalid
}

func (d ReplicaFiles) Read(key string) ([]byte, error) {
	return d.readKey(key, nil)
}

func (d ReplicaFiles) readKey(key string, chats map[object]string) ([]byte, error) {
	if d.Full() && extended(key) {
		return d.extra(key, nil, nil)
	}
	o, err := d.parse(key)
	if err != nil {
		return nil, err
	}
	if o.kind == "chat" && d.Server.Chats.Live(o.bot)[o.name].Running || (o.kind == "file" || o.kind == "memory") && len(d.Server.Chats.Live(o.bot)) > 0 {
		return nil, replica.ErrChanged
	}
	if name := chats[o]; name != "" && sessionName.MatchString(name) {
		data, err := d.readFile(o, path.Join(sessions.Dir(o.bot), name), replica.MaxObject)
		if err != nil || data != nil {
			return data, err
		}
	}
	// A missing entry or a rename since the listing needs a fresh lookup
	// before the journal can record a deletion.
	return d.read(o)
}

func (d ReplicaFiles) read(o object) ([]byte, error) {
	if o.kind == "profile" {
		return d.Server.Bots.Portable(o.bot)
	}
	file, limit, err := d.file(o)
	if err != nil || file == "" {
		return nil, err
	}
	return d.readFile(o, file, limit)
}

func (d ReplicaFiles) readFile(o object, file string, limit int) ([]byte, error) {
	// Confine each read to the owning bot or upload, including symlink resolution.
	base := path.Join("bots", o.bot)
	if o.kind == "upload" {
		base = path.Join("uploads", o.bot)
	}
	root, err := d.Server.HomeRoot.OpenRoot(base)
	if absent(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	rel, ok := strings.CutPrefix(file, base+"/")
	if !ok {
		return nil, replica.ErrInvalid
	}
	f, st, err := safefile.Open(root, rel)
	if absent(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st.Size() > int64(limit) {
		return nil, replica.ErrInvalid
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != st.Size() {
		return nil, replica.ErrChanged
	}
	if o.kind == "chat" {
		if _, err = checkChat(data, o.name); err != nil {
			return nil, err
		}
	}
	return data, nil
}

// Reject truncated writes and malformed trees. Pi can append new records
// between scans and the last record can be on its way to disk.
func checkChat(data []byte, id string) (time.Time, error) {
	var header struct {
		ID, Type  string
		Timestamp time.Time
	}
	first, rest, ok := bytes.Cut(data, []byte{'\n'})
	if !ok || json.Unmarshal(first, &header) != nil || header.ID != id || header.Type != "session" || header.Timestamp.IsZero() {
		return time.Time{}, replica.ErrInvalid
	}
	seen := map[string]bool{}
	for len(rest) > 0 {
		var line []byte
		line, rest, ok = bytes.Cut(rest, []byte{'\n'})
		var e struct{ ID, Type, ParentID string }
		if !ok || json.Unmarshal(line, &e) != nil || e.ID == "" || e.Type == "" || e.Type == "session" || seen[e.ID] || e.ParentID != "" && !seen[e.ParentID] {
			return time.Time{}, replica.ErrChanged
		}
		seen[e.ID] = true
	}
	return header.Timestamp, nil
}

func (d ReplicaFiles) Replace(key, expected string, data []byte) error {
	if d.Full() && extended(key) && data != nil {
		old, err := d.extra(key, nil, nil)
		if err != nil {
			return err
		}
		if replica.Hash(old) != expected {
			return replica.ErrChanged
		}
		_, err = d.extra(key, old, data)
		return err
	}
	o, err := d.parse(key)
	if err != nil || data == nil {
		return replica.ErrInvalid
	}
	s := d.Server
	if o.kind == "chat" {
		importLock.Lock()
		defer importLock.Unlock()
		err = s.Chats.WithIdleSession(o.bot, o.name, func() error { return d.write(o, expected, data) })
		if err == nil {
			s.Changes.Chats(o.bot)
		}
		return err
	}
	if o.kind == "memory" || o.kind == "file" {
		s.memoryMu.Lock()
		defer s.memoryMu.Unlock()
		if len(s.Chats.Live(o.bot)) > 0 {
			return replica.ErrChanged
		}
	}
	return d.write(o, expected, data)
}

func (d ReplicaFiles) write(o object, expected string, data []byte) error {
	s := d.Server
	prior, err := d.read(o)
	if err != nil {
		return err
	}
	if replica.Hash(prior) != expected {
		return replica.ErrChanged
	}
	if o.kind == "profile" {
		if err = s.Bots.ReplaceProfile(o.bot, prior, data); err != nil {
			return err
		}
		s.Chats.Invalidate(o.bot)
		s.Changes.Bots()
		return nil
	}
	if o.kind != "upload" {
		if _, err = s.Bots.Get(o.bot); err != nil {
			return err
		}
	}
	file, limit, err := d.file(o)
	if err != nil {
		return err
	}
	switch o.kind {
	case "chat":
		created, err := checkChat(data, o.name)
		if err != nil {
			return err
		}
		if file == "" {
			file = path.Join(sessions.Dir(o.bot), created.UTC().Format("2006-01-02T15-04-05.000Z")+"_"+o.name+".jsonl")
			limit = replica.MaxObject
		}
	case "memory":
		if !utf8.Valid(data) {
			return replica.ErrInvalid
		}
	case "upload":
		if prior != nil {
			return replica.ErrChanged
		}
	}
	if len(data) > limit {
		return replica.ErrInvalid
	}
	return s.Home.Write(file, data)
}
