package uploads

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"sync"

	"git.buetow.org/assistants/internal/pirpc"
	"git.buetow.org/assistants/internal/safefile"
)

// MaxScratchBytes caps the uploads of one temporary chat together. The
// scratch is memory: the chats' files and pi's session files, which
// hold every photo once more, must fit a volume of a few hundred MB.
const MaxScratchBytes = 25 << 20

// ErrScratchFull says a temporary chat has no room for another upload.
var ErrScratchFull = errors.New("this temporary chat has no room for another file (25 MB together)")

// Scratch keeps the files attached in temporary chats. They go to the
// chat's own directory on the memory-only scratch volume, next to its
// session file, and are removed with it: never to the home, where an
// upload stays for good. Which upload belongs to which chat is known
// only here, in memory, like the chats themselves.
type Scratch struct {
	root      *os.Root                        // the scratch volume, read-only here
	home      func(chatID string) ScratchHome // the runner's writer for one chat
	agentTemp string                          // the scratch's path as the bot sees it

	mu    sync.Mutex
	owner map[string]string // upload id → chat id
	used  map[string]int64  // chat id → bytes uploaded
}

// ScratchHome is the runner's part for one temporary chat: writing and
// converting inside the chat's directory, and removing it.
type ScratchHome interface {
	Home
	Remove() error
}

// NewScratch reads through root and writes through home.
func NewScratch(root *os.Root, home func(chatID string) ScratchHome, agentTemp string) *Scratch {
	return &Scratch{root: root, home: home, agentTemp: agentTemp, owner: map[string]string{}, used: map[string]int64{}}
}

// store is the upload store of one chat's directory.
func (s *Scratch) store(chatID string) *Store {
	return &Store{root: s.root, home: s.home(chatID), agentHome: path.Join(s.agentTemp, chatID), prefix: chatID}
}

// Save stores one upload of a temporary chat. The room is taken before
// the file is written and given back if that fails, so that two uploads
// at once cannot both squeeze under the cap.
func (s *Scratch) Save(chatID, name string, data []byte) (*Upload, error) {
	size := int64(len(data))
	s.mu.Lock()
	used, live := s.used[chatID]
	if !live || used+size > MaxScratchBytes {
		s.mu.Unlock()
		if !live {
			return nil, fs.ErrNotExist
		}
		return nil, ErrScratchFull
	}
	s.used[chatID] += size
	s.mu.Unlock()
	up, err := s.store(chatID).Save(name, data)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, live := s.used[chatID]; !live {
		// The chat ended while the file was written, and its directory
		// may have been removed before the write made it again.
		_ = s.home(chatID).Remove()
		return nil, fs.ErrNotExist
	}
	if err != nil {
		s.used[chatID] -= size
		return nil, err
	}
	s.owner[up.ID] = chatID
	return up, nil
}

// Open returns an upload of a temporary chat that still lives.
func (s *Scratch) Open(id string) (*Upload, []byte, error) {
	s.mu.Lock()
	chatID, ok := s.owner[id]
	s.mu.Unlock()
	if !ok {
		return nil, nil, fs.ErrNotExist
	}
	return s.store(chatID).Open(id)
}

// OpenWorkspace serves files from a living chat's workspace, through a
// root scoped to that chat. Uploads and session files use separate routes.
func (s *Scratch) OpenWorkspace(chatID, name string) (*os.File, fs.FileInfo, error) {
	s.mu.Lock()
	_, live := s.used[chatID]
	s.mu.Unlock()
	if !live {
		return nil, nil, fs.ErrNotExist
	}
	chat, err := s.root.OpenRoot(chatID)
	if err != nil {
		return nil, nil, err
	}
	defer chat.Close()
	work, err := chat.OpenRoot("workspace")
	if err != nil {
		return nil, nil, err
	}
	defer work.Close()
	return safefile.Open(work, name)
}

// Attach is Store.Attach for one temporary chat. Only that chat's own
// uploads are taken: a file from the home would tie the chat to
// something that is kept, and one of another temporary chat is not
// this chat's to show.
func (s *Scratch) Attach(chatID string) func(text string, ids []string, vision bool) (string, []pirpc.Image, error) {
	return func(text string, ids []string, vision bool) (string, []pirpc.Image, error) {
		s.mu.Lock()
		for _, id := range ids {
			if s.owner[id] != chatID {
				s.mu.Unlock()
				return "", nil, fmt.Errorf("attachment %s is not a file of this temporary chat: upload it with ?chat=%s", id, chatID)
			}
		}
		s.mu.Unlock()
		return s.store(chatID).Attach(text, ids, vision)
	}
}

// Begin opens the books of a new temporary chat. Only a chat that was
// begun takes uploads: one that has ended must not get a directory
// again through a late upload.
func (s *Scratch) Begin(chatID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.used[chatID] = 0
}

// Forget drops what is known of a chat's uploads. The files go with the
// chat's directory, which the caller has the runner remove.
func (s *Scratch) Forget(chatID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.used, chatID)
	for id, owner := range s.owner {
		if owner == chatID {
			delete(s.owner, id)
		}
	}
}
