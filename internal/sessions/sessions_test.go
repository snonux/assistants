package sessions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	bot  = "11111111-1111-4111-8111-111111111111"
	chat = "01a28a65-b247-768f-9567-fd5ebd4c6a2c" // the id in testdata/session.jsonl
)

// home builds a home directory holding the recorded spike session.
func home(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	sdir := filepath.Join(dir, Dir(bot))
	if err := os.MkdirAll(sdir, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("testdata/session.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(sdir, "2026-12-18T18-24-10-313Z_"+chat+".jsonl")
	if err := os.WriteFile(file, data, 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return NewStore(root), file
}

func TestListAndRead(t *testing.T) {
	s, _ := home(t)
	infos, err := s.List(bot)
	if err != nil || len(infos) != 1 {
		t.Fatalf("list: %v %v", infos, err)
	}
	in := infos[0]
	if in.ID != chat || in.Name != "spike chat" || in.Preview != "Say hello in five words." {
		t.Errorf("info: %+v", in)
	}
	if in.Model != "ollama/gpt-oss:20b-cloud" {
		t.Errorf("model: %s", in.Model)
	}
	sess, err := s.Read(bot, chat)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range sess.Entries {
		if Role(e.Message) == "system" {
			t.Error("system message in history")
		}
	}
	if Role(sess.Entries[0].Message) != "user" || Text(sess.Entries[1].Message) != "Hello, I am Ada. PINEAPPLE" {
		t.Errorf("first entries: %s", sess.Entries[1].Message)
	}
}

func TestSearch(t *testing.T) {
	s, _ := home(t)
	hits, err := s.Search(bot, "pineapple", 10)
	if err != nil || len(hits) < 2 {
		t.Fatalf("hits: %v %v", hits, err)
	}
	if hits[0].Role != "assistant" || !strings.Contains(hits[0].Snippet, "PINEAPPLE") {
		t.Errorf("hit: %+v", hits[0])
	}
	if hits, _ := s.Search(bot, "no such text", 10); len(hits) != 0 {
		t.Errorf("unexpected hits: %v", hits)
	}
}

// An abandoned branch is not part of the history, and a line cut off by
// a killed pi does not make the chat unreadable.
func TestBranchAndTruncatedLine(t *testing.T) {
	s, file := home(t)
	lines := `{"type":"session","version":3,"id":"` + chat + `","timestamp":"2026-01-01T00:00:00.000Z","cwd":"/x"}
{"type":"message","id":"a","parentId":null,"timestamp":"t","message":{"role":"user","content":"one"}}
{"type":"message","id":"b","parentId":"a","timestamp":"t","message":{"role":"assistant","content":[{"type":"text","text":"abandoned"}]}}
{"type":"message","id":"c","parentId":"a","timestamp":"t","message":{"role":"assistant","content":[{"type":"text","text":"kept"}]}}
{"type":"message","id":"d","parentId":"c","timesta`
	if err := os.WriteFile(file, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	sess, err := s.Read(bot, chat)
	if err != nil {
		t.Fatal(err)
	}
	if len(sess.Entries) != 2 || Text(sess.Entries[1].Message) != "kept" {
		t.Fatalf("entries: %+v", sess.Entries)
	}
}

// The agent owns the session directory. A symlink there must not make
// the server read a file outside the home.
func TestSymlinkEscape(t *testing.T) {
	s, file := home(t)
	secret := filepath.Join(t.TempDir(), "secret.jsonl")
	if err := os.WriteFile(secret, []byte(`{"type":"session","id":"x"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, file); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read(bot, chat); err == nil {
		t.Fatal("read through an escaping symlink")
	}
	if _, err := s.Read("../../etc", chat); err != ErrNotFound {
		t.Fatalf("bad bot id: %v", err)
	}
}
