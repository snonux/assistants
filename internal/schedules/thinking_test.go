package schedules

import (
	"os"
	"strings"
	"testing"
	"time"
)

// A schedule's own thinking level is stored, handed to the run and can
// be taken away again; without one the run is told nothing, which
// leaves the choice to the bot's profile at that moment. "off" is a
// level of its own, not the default.
func TestThinkingOfARun(t *testing.T) {
	w := newWorld(t)
	c := daily("news", "07:30")
	c.Thinking = ptr(" High ")
	sch := w.create(c)
	if sch.Thinking != "high" {
		t.Fatalf("stored thinking %q", sch.Thinking)
	}
	w.open() // it is on disk
	w.pass(2 * time.Hour)
	if _, err := w.s.Update("bot-1", sch.ID, Change{Title: ptr("News")}); err != nil {
		t.Fatal(err)
	}
	if got := w.get(sch.ID); got.Thinking != "high" {
		t.Errorf("an edit of the title: %+v", got)
	}
	if _, err := w.s.Update("bot-1", sch.ID, Change{Thinking: ptr("off")}); err != nil {
		t.Fatal(err)
	}
	w.pass(24 * time.Hour)
	if _, err := w.s.Update("bot-1", sch.ID, Change{Thinking: ptr("")}); err != nil {
		t.Fatal(err)
	}
	w.pass(24 * time.Hour)
	if len(w.thinkings) != 3 || w.thinkings[0] != "high" || w.thinkings[1] != "off" || w.thinkings[2] != "" {
		t.Fatalf("thinking of the runs: %q", w.thinkings)
	}
	if got := w.get(sch.ID); got.Thinking != "" {
		t.Errorf("back at the default: %+v", got)
	}
}

// A thinking level the server does not offer cannot be stored.
func TestThinkingMustBeAKnownLevel(t *testing.T) {
	w := newWorld(t)
	c := daily("news", "07:30")
	c.Thinking = ptr("enormous")
	if _, err := w.s.Create("bot-1", c); err == nil || !strings.Contains(err.Error(), "thinking level") {
		t.Fatalf("create: %v", err)
	}
	sch := w.create(daily("news", "07:30"))
	if _, err := w.s.Update("bot-1", sch.ID, Change{Thinking: ptr("max")}); err == nil || !strings.Contains(err.Error(), "thinking level") {
		t.Fatalf("update: %v", err)
	}
	if got := w.get(sch.ID); got.Thinking != "" {
		t.Errorf("a refused level was stored: %+v", got)
	}
}

// A file written before schedules had a thinking level still works:
// the bot's level, as it is when a run starts.
func TestOldFileHasNoThinking(t *testing.T) {
	w := newWorld(t)
	old := `{"schedules":[{"id":"aa","bot":"bot-1","title":"Old","prompt":"p","rule":{"kind":"daily","time":"07:30"},
	 "enabled":true,"keep":30,"created":"2026-12-01T00:00:00Z","next_run":"2026-12-19T06:30:00Z",
	 "failures":0,"anchor":"2026-12-01T00:00:00Z"}],"chats":{}}`
	if err := os.WriteFile(w.path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	w.open()
	w.pass(2 * time.Hour)
	if len(w.thinkings) != 1 || w.thinkings[0] != "" {
		t.Fatalf("thinking: %q", w.thinkings)
	}
	if got := w.get("aa"); got.Thinking != "" {
		t.Errorf("old file named a thinking level: %+v", got)
	}
}
