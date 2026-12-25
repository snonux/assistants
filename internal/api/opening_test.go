package api

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/chats"
	"git.buetow.org/assistants/internal/sessions"
)

// What the opening's history holds when a run is in flight, and whose
// messages it says they are.

func entryAt(id, role string, at time.Time) sessions.Entry {
	return sessions.Entry{ID: id, Type: "message", Timestamp: at.Format(time.RFC3339Nano),
		Message: json.RawMessage(fmt.Sprintf(`{"role":%q,"content":"x","timestamp":%d}`, role, at.UnixMilli()))}
}

func ids(entries []sessions.Entry) (out string) {
	for _, e := range entries {
		out += e.ID
	}
	return out
}

func TestHistoryEndsWhereTheReplayBegins(t *testing.T) {
	start := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	change := sessions.Entry{ID: "-", Type: "model_change", Timestamp: start.Add(2 * time.Second).Format(time.RFC3339Nano)}
	all := []sessions.Entry{
		entryAt("a", "user", start.Add(-time.Minute)), entryAt("b", "assistant", start.Add(-time.Second)),
		entryAt("c", "user", start.Add(time.Second)), change, entryAt("d", "assistant", start.Add(3*time.Second)),
		entryAt("e", "toolResult", start.Add(4*time.Second)),
	}
	for trimmed, want := range map[int]string{0: "ab", 1: "abc", 2: "abc-d", 9: "abc-de"} {
		if got := ids(before(all, start, trimmed)); got != want {
			t.Errorf("%d messages gone from the replay: history %q, want %q", trimmed, got, want)
		}
	}
	if got := ids(before(all, start.Add(time.Hour), 0)); got != "abc-de" {
		t.Errorf("a run that has written nothing yet: %q", got)
	}
}

func TestHistoryNamesTheSenders(t *testing.T) {
	at := time.UnixMilli(1766570400123)
	// a and c were queued together: pi gives both the same millisecond.
	entries := []sessions.Entry{entryAt("a", "user", at), entryAt("b", "assistant", at), entryAt("c", "user", at), entryAt("d", "user", at.Add(time.Second))}
	ms := at.UnixMilli()
	nameSenders(entries, map[chats.Stamp]string{{Ms: ms}: "phone-1", {Ms: ms, Nth: 1}: "web-1"})
	if entries[0].ClientID != "phone-1" || entries[1].ClientID != "" || entries[2].ClientID != "web-1" || entries[3].ClientID != "" {
		t.Errorf("%q %q %q %q", entries[0].ClientID, entries[1].ClientID, entries[2].ClientID, entries[3].ClientID)
	}
}

// A session directory that cannot be read is not a chat without a
// history: the stream ends without an opening, and the client tries again.
func TestUnreadableHistoryIsNotAnEmptyOne(t *testing.T) {
	e := newEnv(t)
	b := e.bot("Ada")
	chat, err := e.server.Chats.Create(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rec, err := e.server.opening(chat, chats.Snapshot{}); err != nil || rec["type"] != "history" {
		t.Fatalf("a chat without a file: %v, %v", rec, err)
	}
	// A file where the directory of the sessions should be: an error that
	// is not "does not exist", also for a test that runs as root.
	dir := filepath.Join(e.home, sessions.Dir(b.ID))
	_ = os.RemoveAll(dir)
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if rec, err := e.server.opening(chat, chats.Snapshot{}); err == nil {
		t.Fatalf("an unreadable history opened as %v", rec)
	}
}
