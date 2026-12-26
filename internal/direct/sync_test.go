package direct

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/sessions"
)

// server keeps chats by the rules of the import route (docs/API.md).
type server struct {
	chats    map[string][]sessions.Entry
	imports  []client.Exchange
	fail     error // the next import fails with it
	onImport func()
}

func entry(id, role, text string) sessions.Entry {
	raw, _ := json.Marshal(map[string]any{"role": role, "content": []map[string]string{{"type": "text", "text": text}}})
	return sessions.Entry{ID: id, Type: "message", Message: raw}
}

func (s *server) MessagesContext(_ context.Context, _, chat string) (*sessions.Session, error) {
	entries, ok := s.chats[chat]
	if !ok {
		return nil, &client.Error{Status: 404, Code: "not_found"}
	}
	return &sessions.Session{Entries: entries}, nil
}

func (s *server) Import(_ context.Context, _ string, x client.Exchange) (client.ImportReceipt, error) {
	if s.onImport != nil {
		s.onImport()
	}
	if err := s.fail; err != nil {
		s.fail = nil
		return client.ImportReceipt{}, err
	}
	chat := x.Chat
	if chat == "" {
		chat = "new-chat"
	} else {
		entries, ok := s.chats[chat]
		if !ok {
			return client.ImportReceipt{}, &client.Error{Status: 404, Code: "not_found"}
		}
		head := entries[len(entries)-1].ID
		if head != x.Base && (x.Resolution != "merge" || head != x.Expected) {
			return client.ImportReceipt{}, &client.Error{Status: 409, Code: "conflict"}
		}
	}
	s.imports = append(s.imports, x)
	s.chats[chat] = append(s.chats[chat], entry("u"+x.ID, "user", x.Prompt), entry(x.ID, "assistant", x.Answer))
	return client.ImportReceipt{Chat: chat, Revision: x.ID}, nil
}

func thread(chat, seen string) *Thread {
	return &Thread{Bot: "b", Chat: chat, Seen: seen, Turns: []client.Exchange{{ID: "t1", Prompt: "one", Answer: "eins"}, {ID: "t2", Prompt: "two", Answer: "zwei"}}}
}

func TestSyncContinuesTheChat(t *testing.T) {
	s := &server{chats: map[string][]sessions.Entry{"c": {entry("a", "user", "hi"), entry("b", "assistant", "Hello\nthere")}}}
	store := &Store{Dir: t.TempDir()}
	th := thread("c", "Hello there")
	if err := store.Save(th); err != nil {
		t.Fatal(err)
	}
	if moved, err := Sync(t.Context(), s, store, th); err != nil || moved {
		t.Fatal(moved, err)
	}
	if len(s.imports) != 2 || s.imports[0].Base != "b" || s.imports[0].Resolution != "" || s.imports[1].Base != "t1" {
		t.Errorf("imports %+v", s.imports)
	}
	if left := store.Pending(); len(left) != 0 {
		t.Errorf("still pending: %+v", left)
	}
}

func TestSyncMergesWhenTheChatWentOn(t *testing.T) {
	s := &server{chats: map[string][]sessions.Entry{"c": {entry("a", "user", "hi"), entry("b", "assistant", "hello"), entry("c", "user", "from the phone"), entry("d", "assistant", "yes")}}}
	// It goes on a second time between the look and the import.
	s.onImport = func() {
		s.onImport = nil
		s.chats["c"] = append(s.chats["c"], entry("e", "user", "again"))
	}
	th := thread("c", "hello")
	if moved, err := Sync(t.Context(), s, nil, th); err != nil || moved {
		t.Fatal(moved, err)
	}
	if x := s.imports[0]; x.Resolution != "merge" || x.Base != "b" || x.Expected != "e" || len(s.imports) != 2 {
		t.Errorf("imports %+v", s.imports)
	}
}

func TestSyncMakesANewChat(t *testing.T) {
	for name, c := range map[string]struct {
		chats map[string][]sessions.Entry
		chat  string
		moved bool
	}{
		"deleted":   {map[string][]sessions.Entry{}, "gone", true},
		"empty":     {map[string][]sessions.Entry{"c": {}}, "c", false},
		"never was": {map[string][]sessions.Entry{}, "", false},
	} {
		s := &server{chats: c.chats}
		th := thread(c.chat, "")
		moved, err := Sync(t.Context(), s, nil, th)
		if err != nil || moved != c.moved || th.Chat != "new-chat" || len(s.chats["new-chat"]) != 4 {
			t.Errorf("%s: %v, %v, %+v", name, moved, err, th)
		}
	}
}

func TestSyncKeepsWhatWasNotConfirmed(t *testing.T) {
	s := &server{chats: map[string][]sessions.Entry{}}
	store := &Store{Dir: t.TempDir()}
	th := thread("", "")
	calls := 0
	s.onImport = func() {
		if calls++; calls == 2 {
			s.fail = errors.New("connection lost")
		}
	}
	if _, err := Sync(t.Context(), s, store, th); err == nil {
		t.Fatal("no error")
	}
	left := store.Pending()
	if len(left) != 1 || len(left[0].Turns) != 1 || left[0].Turns[0].ID != "t2" || left[0].Chat != "new-chat" {
		t.Fatalf("pending %+v", left)
	}
	if _, err := Sync(t.Context(), s, store, left[0]); err != nil || len(s.imports) != 2 || len(store.Pending()) != 0 {
		t.Fatalf("second time: %v, %+v", err, s.imports)
	}
}

func TestStore(t *testing.T) {
	s := &Store{Dir: t.TempDir() + "/state"}
	if s.Find("b", "c") != nil || s.Pending() != nil {
		t.Fatal("not empty")
	}
	last := Thread{Bot: "b", Chat: "c", Seen: "x"}
	for i := range Remembered + 5 {
		last.History = append(last.History, client.Exchange{Prompt: fmt.Sprint(i)})
	}
	if err := s.SaveLast(last); err != nil {
		t.Fatal(err)
	}
	found := s.Find("b", "c")
	if found == nil || len(found.History) != Remembered || found.History[0].Prompt != "5" || found.ID != "" {
		t.Fatalf("last chat: %+v", found)
	}
	if s.Find("b", "") != nil || s.Find("other", "c") != nil || len(s.Pending()) != 0 {
		t.Error("the last chat is taken for another one")
	}
	th := thread("c", "")
	if err := s.Save(th); err != nil {
		t.Fatal(err)
	}
	if found := s.Find("b", "c"); found == nil || !slices.Equal([]string{found.ID}, []string{th.ID}) || len(found.Turns) != 2 {
		t.Errorf("the unsynced thread is not preferred: %+v", found)
	}
	files, _ := os.ReadDir(s.Dir)
	for _, f := range files {
		if info, _ := f.Info(); info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v", f.Name(), info.Mode())
		}
	}
	if err := s.Forget(); err != nil || s.Find("b", "c") != nil {
		t.Error("not forgotten", err)
	}
}

func TestStoreKeepsTurnsFromBothTerminals(t *testing.T) {
	store := &Store{Dir: t.TempDir()}
	a := &Thread{Bot: "b", Chat: "c", Turns: []client.Exchange{{ID: "t1"}}}
	if err := store.Save(a); err != nil {
		t.Fatal(err)
	}
	b := store.Find("b", "c")
	a.Turns = append(a.Turns, client.Exchange{ID: "A2"})
	if err := store.Save(a); err != nil {
		t.Fatal(err)
	}
	b.Turns = append(b.Turns, client.Exchange{ID: "B2"})
	if err := store.Save(b); err != nil {
		t.Fatal(err)
	}
	got := store.Find("b", "c").Turns
	if len(got) != 3 || got[0].ID != "t1" || got[1].ID != "A2" || got[2].ID != "B2" {
		t.Fatalf("want t1, A2, B2, got %+v", got)
	}
}

func TestStoreStaleSaveKeepsImportProgress(t *testing.T) {
	store := &Store{Dir: t.TempDir()}
	a := thread("", "")
	if err := store.Save(a); err != nil {
		t.Fatal(err)
	}
	b := store.Find("b", "")
	a.History, a.Turns = a.Turns[:1], a.Turns[1:]
	a.Chat, a.Base = "new-chat", "t1"
	if err := store.confirmed(a); err != nil {
		t.Fatal(err)
	}
	b.Turns = append(b.Turns, client.Exchange{ID: "t3"})
	if err := store.Save(b); err != nil {
		t.Fatal(err)
	}
	got := store.Pending()[0]
	if got.Chat != "new-chat" || got.Base != "t1" || len(got.Turns) != 2 || got.Turns[0].ID != "t2" || got.Turns[1].ID != "t3" {
		t.Fatalf("stale save undid import: %+v", got)
	}
}

// The chat is deleted after its first turn was imported: the rest begins
// a new one, however late that is noticed.
func TestSyncAfterAPartialImportIntoADeletedChat(t *testing.T) {
	s := &server{chats: map[string][]sessions.Entry{"c": {entry("a", "user", "hi"), entry("b", "assistant", "Hello")}}}
	store := &Store{Dir: t.TempDir()}
	calls := 0
	s.onImport = func() {
		if calls++; calls == 2 {
			s.fail = errors.New("connection lost")
		}
	}
	if _, err := Sync(t.Context(), s, store, thread("c", "Hello")); err == nil {
		t.Fatal("no error")
	}
	delete(s.chats, "c")
	left := store.Pending()[0]
	moved, err := Sync(t.Context(), s, store, left)
	if err != nil || !moved || left.Chat != "new-chat" || len(s.chats["new-chat"]) != 2 || len(store.Pending()) != 0 {
		t.Errorf("moved %v, %v, %+v", moved, err, left)
	}
}

// A turn said while the import runs is in the file, not in the copy that
// is being imported.
func TestSyncKeepsATurnAddedMeanwhile(t *testing.T) {
	s := &server{chats: map[string][]sessions.Entry{}}
	store := &Store{Dir: t.TempDir()}
	th := thread("", "")
	if err := store.Save(th); err != nil {
		t.Fatal(err)
	}
	s.onImport = func() {
		s.onImport = nil
		now := store.Pending()[0]
		now.Turns = append(now.Turns, client.Exchange{ID: "t3", Prompt: "three", Answer: "drei"})
		if err := store.Save(now); err != nil {
			t.Error(err)
		}
	}
	if _, err := Sync(t.Context(), s, store, th); err != nil {
		t.Fatal(err)
	}
	if len(s.imports) != 3 || s.imports[2].ID != "t3" || len(store.Pending()) != 0 {
		t.Errorf("imports %+v, pending %+v", s.imports, store.Pending())
	}
}
