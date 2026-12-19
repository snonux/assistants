package shares

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/snonux/assistants/internal/sessions"
)

// png is the smallest thing DetectContentType takes for a PNG.
var png = []byte("\x89PNG\r\n\x1a\n0000000000000000")

const (
	botID  = "11111111-1111-4111-8111-111111111111"
	chatID = "22222222-2222-4222-8222-222222222222"
	photo  = "0b1c2d3e-0000-4000-8000-000000000001"
)

// session is a chat with everything a share must not show: a thinking
// block, a tool call with a path, a tool result, an attachment note
// with a path and an upload id, a compaction summary, a system message
// and a custom one.
func session(t *testing.T) *sessions.Session {
	t.Helper()
	msg := func(id, role, content string) sessions.Entry {
		return sessions.Entry{ID: id, Type: "message",
			Message: sessions.Lean(json.RawMessage(`{"role":"` + role + `","provider":"p","model":"m1","content":` + content + `}`))}
	}
	note := `\n\n[Attached files:\n- /home/agent/uploads/` + photo + `/boat.png (image, attached inline)\n- /home/agent/uploads/0b1c2d3e-0000-4000-8000-000000000002/taxes.pdf (its text is in /home/agent/uploads/x/taxes.pdf.extracted.txt)\n]`
	return &sessions.Session{Info: sessions.Info{ID: chatID, Name: "Boats"}, Entries: []sessions.Entry{
		msg("u1", "user", `[{"type":"text","text":"What boat is this?`+note+`"},{"type":"image","data":"AAAA","mimeType":"image/png"}]`),
		msg("a1", "assistant", `[{"type":"thinking","thinking":"SECRET-THOUGHT"},{"type":"text","text":"Let me look."},{"type":"toolCall","id":"c1","name":"bash","arguments":{"command":"cat /home/agent/bots/`+botID+`/SECRET-PATH"}}]`),
		msg("t1", "toolResult", `[{"type":"text","text":"SECRET-TOOL-OUTPUT"}]`),
		msg("a2", "assistant", `[{"type":"text","text":"A **ketch**. I noted it in /home/agent/bots/`+botID+`/memory/boat.md of chat `+chatID+`."}]`),
		{ID: "c1", Type: "compaction", Summary: "SECRET-SUMMARY"},
		{ID: "x1", Type: "custom_message", Message: json.RawMessage(`{"role":"custom","content":"SECRET-CUSTOM"}`)},
		msg("u2", "user", `"thanks"`),
		msg("a3", "assistant", `[{"type":"toolCall","id":"c2","name":"write","arguments":{"path":"SECRET-PATH-2"}}]`),
	}}
}

func options(photos bool) Options {
	opt := Options{
		ModelName: func([]byte) string { return "Model One" },
		Redact:    map[string]string{botID: "…", chatID: "…"},
	}
	if photos {
		opt.Photo = func(id string) []byte {
			if id == photo {
				return png
			}
			return []byte("%PDF-1.7 not a picture")
		}
	}
	return opt
}

// What a snapshot holds is the public's: the two people's words and
// nothing of the machinery.
func TestBuildHoldsOnlyTheConversation(t *testing.T) {
	msgs, photos, err := Build(session(t), options(true))
	if err != nil {
		t.Fatal(err)
	}
	all, _ := json.Marshal(msgs)
	for _, secret := range []string{"SECRET", "/home/agent/uploads", "Attached files", photo, botID, chatID,
		"taxes.pdf", "boat.png", "toolCall", "thinking", "cat ", `"id"`, "u1", "a2"} {
		if strings.Contains(string(all), secret) {
			t.Errorf("the snapshot holds %q: %s", secret, all)
		}
	}
	if len(msgs) != 3 || len(photos) != 1 {
		t.Fatalf("messages: %d, photos: %d: %s", len(msgs), len(photos), all)
	}
	if m := msgs[0]; m.Role != "user" || m.Text != "What boat is this?" || len(m.Photos) != 1 || m.Photos[0] != 0 || m.Model != "" {
		t.Errorf("the question: %+v", m)
	}
	// The two parts of one answer, around its tool call, are one message.
	if m := msgs[1]; m.Role != "assistant" || m.Model != "Model One" || !strings.HasPrefix(m.Text, "Let me look.\n\nA **ketch**.") {
		t.Errorf("the answer: %+v", m)
	}
	if m := msgs[2]; m.Text != "thanks" {
		t.Errorf("the last message: %+v", m)
	}
}

func TestBuildWithoutPhotosAndWithASelection(t *testing.T) {
	msgs, photos, err := Build(session(t), options(false))
	if err != nil || len(photos) != 0 {
		t.Fatal(err, len(photos))
	}
	if msgs[0].Text != "What boat is this?\n\n[photo]" || len(msgs[0].Photos) != 0 {
		t.Errorf("a picture that is not copied: %+v", msgs[0])
	}
	// Named out of order: the chat's order holds. A tool result that is
	// named is still not shared.
	opt := options(false)
	opt.Entries = []string{"u2", "a2", "t1"}
	msgs, _, err = Build(session(t), opt)
	if err != nil || len(msgs) != 2 || msgs[0].Role != "assistant" || msgs[1].Text != "thanks" {
		t.Errorf("a selection: %+v %v", msgs, err)
	}
	opt.Entries = []string{"t1", "a3"}
	if _, _, err := Build(session(t), opt); !errors.Is(err, ErrEmpty) {
		t.Errorf("a selection without text: %v", err)
	}
	big := session(t)
	big.Entries[6].Message = json.RawMessage(`{"role":"user","content":"` + strings.Repeat("x", MaxText+1) + `"}`)
	if _, _, err := Build(big, options(false)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("over the size limit: %v", err)
	}
}

func TestStoreExpiryAndRevoke(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "shares")
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	week := now.AddDate(0, 0, 7)
	stays := &Share{Title: "stays", Messages: []Message{{Role: "user", Text: "hi"}}}
	ends := &Share{Title: "ends", Expires: &week, Messages: []Message{{Role: "user", Text: "hi"}}}
	if err := s.Create(stays, nil); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Second)
	if err := s.Create(ends, [][]byte{png, []byte("<html>not a picture")}); err != nil {
		t.Fatal(err)
	}
	if !ValidID(ends.ID) || len(ends.ID) != 32 || ends.ID == stays.ID {
		t.Errorf("ids: %q %q", ends.ID, stays.ID)
	}
	if st, _ := os.Stat(filepath.Join(dir, ends.ID+".json")); st == nil || st.Mode().Perm() != 0o600 {
		t.Errorf("the share's file is not the server's alone: %v", st)
	}
	if list := s.List(); len(list) != 2 || list[0].Title != "ends" {
		t.Errorf("list, newest first: %+v", list)
	}
	if _, kind, err := s.Photo(ends.ID, 0); err != nil || kind != "image/png" {
		t.Errorf("photo 0: %q %v", kind, err)
	}
	// What is not a picture by its bytes is not served, and neither is
	// a number the share does not have.
	for _, n := range []int{1, 2, -1} {
		if _, _, err := s.Photo(ends.ID, n); !errors.Is(err, ErrNotFound) {
			t.Errorf("photo %d: %v", n, err)
		}
	}
	for _, bad := range []string{"", "../" + ends.ID, ends.ID + "/../" + stays.ID, strings.ToUpper(ends.ID), ends.ID[:31], ends.ID + "0"} {
		if _, err := s.Get(bad); !errors.Is(err, ErrNotFound) {
			t.Errorf("id %q: %v", bad, err)
		}
	}
	// Expired: gone for every read at once, and off the disk after the sweep.
	now = week
	if _, err := s.Get(ends.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("an expired share: %v", err)
	}
	if _, _, err := s.Photo(ends.ID, 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("an expired share's photo: %v", err)
	}
	if list := s.List(); len(list) != 1 || list[0].ID != stays.ID {
		t.Errorf("list after the expiry: %+v", list)
	}
	s.Sweep()
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Errorf("after the sweep: %d files", len(left))
	}
	// Revoked.
	if err := s.Delete(stays.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(stays.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a revoked share: %v", err)
	}
	if err := s.Delete(stays.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("revoking twice: %v", err)
	}
}
