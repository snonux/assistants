package sessions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"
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

// What a hostile agent container can leave in a bot's sessions
// directory must not hang or bloat the server.
func TestHostileSessionFiles(t *testing.T) {
	dir := t.TempDir()
	const hostileBot = "11111111-2222-3333-4444-555555555555"
	sdir := filepath.Join(dir, "bots", hostileBot, "sessions")
	if err := os.MkdirAll(sdir, 0o755); err != nil {
		t.Fatal(err)
	}
	good := `{"type":"session","version":3,"id":"aaaaaaaa-0000-0000-0000-000000000001","timestamp":"2026-12-18T10:00:00.000Z"}` + "\n" +
		`{"type":"message","id":"m1","parentId":null,"timestamp":"2026-12-18T10:00:01.000Z","message":{"role":"user","content":[{"type":"text","text":"hello"}]}}` + "\n"
	_ = os.WriteFile(filepath.Join(sdir, "a_aaaaaaaa-0000-0000-0000-000000000001.jsonl"), []byte(good), 0o644)
	if err := syscall.Mkfifo(filepath.Join(sdir, "b_fifo.jsonl"), 0o644); err != nil {
		t.Skip("no FIFOs here:", err)
	}
	// A sparse file: huge for Stat, no data on disk.
	sparse, _ := os.Create(filepath.Join(sdir, "c_sparse.jsonl"))
	_ = sparse.Truncate(MaxFile + 1)
	sparse.Close()

	root, _ := os.OpenRoot(dir)
	defer root.Close()
	store := NewStore(root)
	done := make(chan []Info, 1)
	go func() { infos, _ := store.List(hostileBot); done <- infos }()
	select {
	case infos := <-done:
		if len(infos) != 1 || infos[0].Messages != 1 {
			t.Errorf("list: %+v", infos)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("List hangs on a FIFO")
	}
}

func TestOverlongLineIsSkipped(t *testing.T) {
	long := `{"type":"message","id":"big","message":{"role":"user","content":"` + strings.Repeat("x", maxLine) + `"}}`
	in := `{"type":"session","id":"s"}` + "\n" + long + "\n" + `{"type":"message","id":"m2"}` + "\n"
	entries, header, err := readEntries(strings.NewReader(in))
	if err != nil || header.ID != "s" || len(entries) != 1 || entries[0].ID != "m2" {
		t.Errorf("entries %d, header %q, err %v", len(entries), header.ID, err)
	}
}

// Lowering "İ" makes it longer; the snippet must still be cut from the
// right place of the original and must not panic.
func TestSearchOffsetsSurviveLowering(t *testing.T) {
	msg, _ := json.Marshal(map[string]any{"role": "user", "content": strings.Repeat("İ", 200) + " the needle is here"})
	sess := &Session{Info: Info{ID: "c"}}
	hit, ok := match(sess, Entry{Type: "message", Message: msg}, "needle")
	if !ok || !strings.Contains(hit.Snippet, "needle is here") || !utf8.ValidString(hit.Snippet) {
		t.Errorf("hit: %v %q", ok, hit.Snippet)
	}
}

// The scratch of the temporary chats: a chat is found by its id in a
// directory of its own, and is never listed or searched.
func TestScratchStoreFindsAndNeverLists(t *testing.T) {
	dir := t.TempDir()
	sdir := filepath.Join(dir, chat, "session")
	if err := os.MkdirAll(sdir, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("testdata/session.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sdir, "2026-12-18T18-24-10-313Z_"+chat+".jsonl"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	s := NewScratchStore(root)
	sess, err := s.Read(bot, chat)
	if err != nil || sess.ID != chat || len(sess.Entries) == 0 {
		t.Fatalf("read: %v %+v", err, sess)
	}
	if list, err := s.List(bot); err != nil || len(list) != 0 {
		t.Errorf("list: %v %v", list, err)
	}
	if hits, err := s.Search(bot, "e", 10); err != nil || len(hits) != 0 {
		t.Errorf("search: %v %v", hits, err)
	}
	if len(s.cache) != 0 {
		t.Errorf("the scratch store kept %d chats in memory", len(s.cache))
	}
	if _, err := s.Read(bot, "99999999-9999-4999-8999-999999999999"); err != ErrNotFound {
		t.Errorf("another chat: %v", err)
	}
	// The home's layout means nothing here.
	if _, err := NewStore(root).Read(bot, chat); err != ErrNotFound {
		t.Errorf("an ordinary store read the scratch: %v", err)
	}
}
