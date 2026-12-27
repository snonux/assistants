package direct

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/client"
)

// Thread is the part of a server chat that was said without the server.
type Thread struct {
	ID   string `json:"id"` // names its file
	Bot  string `json:"bot"`
	Chat string `json:"chat,omitempty"` // "" for a chat the server does not have yet
	// Base is the server's entry the next turn continues from, once an
	// import has told it. Seen is the newest answer of the server that
	// the user had before: Sync finds the base with it (sync.go).
	Base string `json:"base,omitempty"`
	Seen string `json:"seen,omitempty"`
	// History is what was said with the server before: the model's
	// context, and the screen's when the client starts without a server.
	History []client.Exchange `json:"history,omitempty"`
	// Turns are complete and not on the server yet.
	Turns []client.Exchange `json:"turns,omitempty"`
}

// Exchanges is the whole conversation as far as this machine knows it.
func (t *Thread) Exchanges() []client.Exchange {
	return append(append([]client.Exchange(nil), t.History...), t.Turns...)
}

// Store keeps threads in a directory of this machine, one private file
// per thread. Terminals sharing a thread merge turns by id. A file lock
// protects the merge only on Unix.
// The chat opened last has a file of its own, without turns, so that a start
// without the server can go on where the last session ended.
//
// A nil Store keeps nothing.
type Store struct{ Dir string }

const lastFile = "last"

// threadID also guards the file name: ids come out of files again.
var threadID = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

// Save adds new turns to the thread in the order terminals save them.
func (s *Store) Save(t *Thread) error {
	if s == nil {
		return nil
	}
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if now := s.read(t.ID); now != nil {
		// Another terminal may already have imported some of our turns.
		now.addTurns(t.Turns)
		*t = *now
	}
	return s.save(t)
}

// confirmed is Save after an import. The import takes a while, in which
// Direct mode, here or in another terminal, may have added turns to the
// file. They are not in t, and saving t alone would delete them.
func (s *Store) confirmed(t *Thread) error {
	if s == nil {
		return nil
	}
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if now := s.read(t.ID); now != nil {
		t.addTurns(now.Turns)
	}
	return s.save(t)
}

func (t *Thread) addTurns(turns []client.Exchange) {
	for _, x := range turns {
		if !hasTurn(t.Turns, x.ID) && !hasTurn(t.History, x.ID) {
			t.Turns = append(t.Turns, x)
		}
	}
}

func hasTurn(list []client.Exchange, id string) bool {
	return slices.ContainsFunc(list, func(x client.Exchange) bool { return x.ID == id })
}

// lock keeps other terminals from writing between a read and its write.
func (s *Store) lock() (unlock func(), err error) {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(s.Dir, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() { _ = f.Close() }, nil // closing the file ends the lock
}

func (s *Store) save(t *Thread) error {
	if t.ID == "" {
		t.ID = bots.NewID()
	}
	if len(t.Turns) == 0 {
		err := os.Remove(s.path(t.ID))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return s.write(t.ID, t)
}

// SaveLast remembers the open chat, and only its recent part.
func (s *Store) SaveLast(t Thread) error {
	if s == nil {
		return nil
	}
	t.ID, t.Turns = lastFile, nil
	t.History = t.History[max(0, len(t.History)-Remembered):]
	return s.write(lastFile, &t)
}

// Pending lists the threads with turns for the server.
func (s *Store) Pending() []*Thread {
	if s == nil {
		return nil
	}
	files, _ := os.ReadDir(s.Dir) // no directory: nothing was ever kept
	var list []*Thread
	for _, f := range files {
		id, ok := strings.CutSuffix(f.Name(), ".json")
		if !ok || id == lastFile {
			continue
		}
		if t := s.read(id); t != nil && len(t.Turns) > 0 {
			list = append(list, t)
		}
	}
	return list
}

// Find returns what is known about a chat: its unsynced thread, else the
// remembered end of it, else nil. A chat without an id is a new one, and
// only an unsynced thread can be meant by it.
func (s *Store) Find(bot, chat string) *Thread {
	for _, t := range s.Pending() {
		if t.Bot == bot && t.Chat == chat {
			return t
		}
	}
	if s == nil || chat == "" {
		return nil
	}
	if t := s.read(lastFile); t != nil && t.Bot == bot && t.Chat == chat {
		t.ID = ""
		return t
	}
	return nil
}

// Forget removes everything (logout).
func (s *Store) Forget() error { return os.RemoveAll(s.Dir) }

func (s *Store) path(id string) string { return filepath.Join(s.Dir, id+".json") }

func (s *Store) read(id string) *Thread {
	if !threadID.MatchString(id) {
		return nil
	}
	data, err := os.ReadFile(s.path(id))
	if err != nil {
		return nil
	}
	t := &Thread{}
	if json.Unmarshal(data, t) != nil || t.ID != id {
		return nil
	}
	return t
}

// write replaces the file in one step: a crash in between leaves the
// earlier turns.
func (s *Store) write(id string, t *Thread) error {
	if !threadID.MatchString(id) {
		return errors.New("invalid thread")
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(s.Dir, ".thread-*") // 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(t)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), s.path(id))
}
