// Package shares keeps the public, read-only copies of chats.
//
// A share is a snapshot: the text of the user's and the assistant's
// messages, copied out of the session when the share is made, and
// optionally the pictures of those messages. It is the one thing this
// server shows without a password, so it is built to hold nothing else:
// no tool calls or results, no thinking, no attachment paths, no ids
// (see Build). Nothing is read from the agent's home when a share is
// looked at.
//
// The store is a directory on the config volume, which only the server
// writes; the files are the server's alone (0600), so the bots cannot
// read the links either.
package shares

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ErrNotFound is what an unknown, revoked or expired share answers.
var ErrNotFound = errors.New("shares: not found")

// Message is one message of a share, as the public page gets it.
type Message struct {
	Role   string `json:"role"`            // user or assistant
	Text   string `json:"text"`            // Markdown
	Model  string `json:"model,omitempty"` // the display name of the model that answered
	Photos []int  `json:"photos"`          // numbers for /s/{id}/photo/{n}
}

// Share is a stored snapshot.
type Share struct {
	ID       string     `json:"id"`
	Title    string     `json:"title"`
	Created  time.Time  `json:"created"`
	Expires  *time.Time `json:"expires,omitempty"`
	Bot      string     `json:"bot"`  // ids, for the owner's list; never sent to the public side
	Chat     string     `json:"chat"` //
	BotName  string     `json:"bot_name"`
	BotRole  string     `json:"bot_role,omitempty"` // the bot's role when the share was made
	Messages []Message  `json:"messages"`
	Photos   int        `json:"photos"` // how many pictures were copied
}

// Store is the directory of shares: <id>.json, and <id>.photos/<n> for
// the pictures.
type Store struct {
	replicate bool
	dir       string
	now       func() time.Time
	mu        sync.Mutex // serialises writes and deletes
}

// New opens the store, making its directory.
func New(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Store{dir: dir, now: time.Now}, nil
}

// idRE is the shape of an id: 128 random bits in hex. An id is checked
// against it before it becomes part of a path.
var idRE = regexp.MustCompile(`^[0-9a-f]{32}$`)

// ValidID reports whether s can be a share's id.
func ValidID(s string) bool { return idRE.MatchString(s) }

// newID makes an id nobody can guess: it is the only thing between the
// internet and the share.
func newID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func (s *Store) file(id string) string     { return filepath.Join(s.dir, id+".json") }
func (s *Store) photoDir(id string) string { return filepath.Join(s.dir, id+".photos") }
func (s *Store) expired(sh *Share) bool    { return sh.Expires != nil && !s.now().Before(*sh.Expires) }
func photoName(dir string, n int) string   { return filepath.Join(dir, strconv.Itoa(n)) }
func isShareFile(name string) (string, bool) {
	id, ok := strings.CutSuffix(name, ".json")
	return id, ok && ValidID(id)
}

// Create stores a snapshot with its pictures and gives it its id and
// creation time. The pictures are written first and the JSON last, by
// rename: a share exists once it is whole.
func (s *Store) Create(sh *Share, photos [][]byte) error {
	id, err := newID()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sh.ID, sh.Created, sh.Photos = id, s.now().UTC(), len(photos)
	return s.installLocked(sh, photos)
}
func (s *Store) installLocked(sh *Share, photos [][]byte) error {
	id := sh.ID
	if len(photos) > 0 {
		// A copy from the other server keeps its id. If the server ended in
		// the middle of the last try, that one's pictures are still there.
		if err := os.RemoveAll(s.photoDir(id)); err != nil {
			return err
		}
		if err := os.Mkdir(s.photoDir(id), 0o700); err != nil {
			return err
		}
	}
	for n, data := range photos {
		if err := os.WriteFile(photoName(s.photoDir(id), n), data, 0o600); err != nil {
			s.removeLocked(id)
			return err
		}
	}
	data, _ := json.Marshal(sh)
	tmp := s.file(id) + ".tmp"
	err := os.WriteFile(tmp, data, 0o600)
	if err == nil {
		err = os.Rename(tmp, s.file(id))
	}
	if err != nil {
		s.removeLocked(id)
	}
	return err
}

func (s *Store) removeLocked(id string) {
	_ = os.Remove(s.file(id) + ".tmp")
	_ = os.Remove(s.file(id))
	_ = os.RemoveAll(s.photoDir(id))
}

// Get returns a share. One that has expired is not found, whether or
// not the sweep has removed it yet.
func (s *Store) Get(id string) (*Share, error) {
	if !ValidID(id) {
		return nil, ErrNotFound
	}
	data, err := os.ReadFile(s.file(id))
	if err != nil {
		return nil, ErrNotFound
	}
	var sh Share
	if json.Unmarshal(data, &sh) != nil || sh.ID != id || s.expired(&sh) {
		return nil, ErrNotFound
	}
	return &sh, nil
}

// Photo returns picture n of a share and its type. The type is taken
// from the bytes again on the way out: only a picture leaves here as
// one, whatever was stored.
func (s *Store) Photo(id string, n int) ([]byte, string, error) {
	sh, err := s.Get(id)
	if err != nil || n < 0 || n >= sh.Photos {
		return nil, "", ErrNotFound
	}
	data, err := os.ReadFile(photoName(s.photoDir(id), n))
	if err != nil {
		return nil, "", ErrNotFound
	}
	kind := ImageType(data)
	if kind == "" {
		return nil, "", ErrNotFound
	}
	return data, kind, nil
}

// ImageType names the picture format of data by its first bytes, or ""
// for anything that is not a PNG, JPEG, GIF or WebP.
func ImageType(data []byte) string {
	switch kind := http.DetectContentType(data); kind {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return kind
	}
	return ""
}

// List returns the shares that are in force, newest first.
func (s *Store) List() []*Share {
	list := []*Share{}
	entries, _ := os.ReadDir(s.dir)
	for _, e := range entries {
		if id, ok := isShareFile(e.Name()); ok {
			if sh, err := s.Get(id); err == nil {
				list = append(list, sh)
			}
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Created.After(list[j].Created) })
	return list
}

// Delete revokes a share: its link answers 404 from now on.
func (s *Store) Delete(id string) error {
	if _, err := s.Get(id); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revoke(fingerprint(id), id)
}

// Sweep removes what has expired. Get refuses an expired share anyway;
// this is what takes its text and pictures off the disk.
func (s *Store) Sweep() {
	entries, _ := os.ReadDir(s.dir)
	for _, e := range entries {
		id, ok := isShareFile(e.Name())
		if !ok {
			continue
		}
		data, err := os.ReadFile(s.file(id))
		var sh Share
		if err != nil || json.Unmarshal(data, &sh) != nil || !s.expired(&sh) {
			continue
		}
		s.mu.Lock()
		_ = s.revoke(fingerprint(id), id)
		s.mu.Unlock()
	}
}
