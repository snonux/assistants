package uploads

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// scratchHome plays the runner for one temporary chat: it writes into
// that chat's directory of the scratch.
type scratchHome struct {
	dirHome
	removed *[]string
}

func (s *scratchHome) Remove() error {
	*s.removed = append(*s.removed, filepath.Base(s.dir))
	return os.RemoveAll(s.dir)
}

func setupScratch(t *testing.T) (*Scratch, string, *[]string) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	removed := &[]string{}
	home := func(chatID string) ScratchHome {
		return &scratchHome{dirHome{dir: filepath.Join(dir, chatID)}, removed}
	}
	return NewScratch(root, home, "/run/assistants-temp"), dir, removed
}

const (
	chatA = "aaaaaaaa-0000-4000-8000-000000000001"
	chatB = "bbbbbbbb-0000-4000-8000-000000000002"
)

// An upload of a temporary chat lives in that chat's directory, is
// named to the bot by its path there, and belongs to no other chat.
func TestScratchKeepsUploadsWithTheirChat(t *testing.T) {
	s, dir, _ := setupScratch(t)
	if _, err := s.Save(chatA, "a.txt", []byte("x")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("an upload for a chat that was never begun: %v", err)
	}
	s.Begin(chatA)
	s.Begin(chatB)
	up, err := s.Save(chatA, "notes.txt", []byte("plain text"))
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, chatA, "uploads", up.ID, "notes.txt")); string(data) != "plain text" {
		t.Fatalf("stored: %q", data)
	}
	got, data, err := s.Open(up.ID)
	if err != nil || got.Name != "notes.txt" || string(data) != "plain text" {
		t.Fatalf("open: %v %+v %q", err, got, data)
	}
	text, _, err := s.Attach(chatA)("look", []string{up.ID}, true)
	if err != nil || !strings.Contains(text, "/run/assistants-temp/"+chatA+"/uploads/"+up.ID+"/notes.txt") {
		t.Fatalf("attach: %v %q", err, text)
	}
	// Not another temporary chat's, and no file of the home's.
	if _, _, err := s.Attach(chatB)("look", []string{up.ID}, true); err == nil {
		t.Error("a chat attached another chat's file")
	}
	if _, _, err := s.Attach(chatA)("look", []string{"cccccccc-0000-4000-8000-000000000003"}, true); err == nil {
		t.Error("a temporary chat attached a file that is not in its scratch")
	}
}

// The uploads of one chat are capped together, and a chat that ended
// takes no more and gives none back.
func TestScratchCapAndForget(t *testing.T) {
	s, _, removed := setupScratch(t)
	s.Begin(chatA)
	big := make([]byte, 15<<20)
	copy(big, "text ")
	up, err := s.Save(chatA, "one.bin", big)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save(chatA, "two.bin", big); !errors.Is(err, ErrScratchFull) {
		t.Fatalf("over the cap: %v", err)
	}
	if _, err := s.Save(chatA, "small.txt", []byte("fits")); err != nil {
		t.Fatalf("under the cap after a refusal: %v", err)
	}
	s.Forget(chatA)
	if _, _, err := s.Open(up.ID); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("open after the chat ended: %v", err)
	}
	if _, err := s.Save(chatA, "late.txt", []byte("x")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("an upload after the chat ended: %v", err)
	}
	if len(*removed) != 0 {
		t.Errorf("removed: %v", *removed)
	}
}
