package api

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/chats"
	"git.buetow.org/assistants/internal/schedules"
	"git.buetow.org/assistants/internal/sessions"
)

func TestMissedScheduleAsksInBotChat(t *testing.T) {
	e := newEnv(t)
	b := e.bot("Ada")
	due := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	raw := fmt.Sprintf(`{"schedules":[{"id":"job","bot":%q,"title":"Nightly report","prompt":"Compile the report","rule":{"kind":"once","at":%q},"enabled":true,"next_run":%q}]}`, b.ID, due, due)
	file := filepath.Join(e.config, "schedules.json")
	if err := os.WriteFile(file, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := schedules.Open(file, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	s := e.server
	s.LoadReadMarks()
	s.Schedules = schedules.NewScheduler(store, s.ScheduleDeps(nil), 0)
	s.Schedules.Recover()
	s.Schedules.Tick()
	var list struct{ Chats []chatInfo }
	e.do("GET", "/api/bots/"+b.ID+"/chats", nil, &list)
	if len(list.Chats) != 1 || !list.Chats[0].Unread {
		t.Fatalf("expected one unread question, got %+v", list.Chats)
	}
	id := list.Chats[0].ID
	history, err := s.history(b.ID, id)
	if err != nil || len(history.Entries) != 1 || !strings.Contains(sessions.Text(history.Entries[0].Message), "Nightly report") {
		t.Fatalf("question history = %+v, %v", history, err)
	}
	chat, err := s.Chats.Open(b.ID, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"skip missed", "run missed"} {
		if got, err := s.prompt(t.Context(), chat, &clientMessage{Text: text}); got != chats.Builtin || err != nil {
			t.Fatalf("reply %q = %s, %v", text, got, err)
		}
	}
	if got := s.Schedules.Shown(s.Schedules.List(b.ID)...)[0]; got.Enabled || got.Running {
		t.Fatalf("a declined once job was scheduled: %+v", got)
	}
	select {
	case <-e.spawns:
		t.Fatal("publishing or answering the question started Pi")
	default:
	}
}

// Whoever approved a missed run in its question's chat is led to the
// chat of the run while it works, and sees its steps as they come.
func TestApprovedMissedRunCanBeWatched(t *testing.T) {
	e := newEnv(t)
	b := e.bot("Ada")
	question := "11111111-2222-4333-8444-555555555555"
	if err := e.server.askMissedRun(schedules.Schedule{Bot: b.ID, Title: "Nightly"}, question, time.Now(), time.Now()); err != nil {
		t.Fatal(err)
	}
	asking := e.stream(b.ID, question, "")
	asking.until("the opening", isType("history"))
	var work *stream
	var watched string
	made := func(chat string) {
		e.server.missedRunStarted(b.ID, question, chat)
		rec := asking.until("where the run works", event("run_chat"))
		if !strings.Contains(string(rec.Event), chat) {
			t.Errorf("run_chat: %s", rec.Event)
		}
		watched = chat
		work = e.stream(b.ID, chat, "") // opened before the run has a session file
		work.until("the opening of the run's chat", isType("history"))
	}
	// The error is the fake assistant's, which leaves no finished answer.
	chat, _ := e.server.Chats.RunOnce(t.Context(), b.ID, "Nightly", "look around", "", "", made)
	if chat == "" || chat != watched {
		t.Fatalf("run in %q, watched %q", chat, watched)
	}
	work.untilAll("the steps of the run", event("agent_start"), event("message_update"), event("agent_settled"))
}
