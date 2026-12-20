package chats

import (
	"encoding/json"
	"errors"
	"testing"

	"git.buetow.org/assistants/internal/sessions"
)

func TestGroupReplyUsesHiddenScratch(t *testing.T) {
	e := setupTemp(t)
	begin := e.m.Temp.Begin
	e.m.Temp.Begin = func(id string) {
		begin(id)
		e.sessionFile(t, id)
	}
	answer, err := e.m.GroupReply(t.Context(), e.bot.ID, "A question for the group")
	if err != nil || answer != "The answer" {
		t.Fatalf("group reply = %q, %v", answer, err)
	}
	if len(e.sp.spawns) != 1 {
		t.Fatalf("spawns: %+v", e.sp.spawns)
	}
	sp := e.sp.spawns[0]
	if !sp.Group || !sp.Temp || sp.Ticket != "" || !e.wasRemoved(sp.SessionID) {
		t.Fatalf("unexpected spawn or missing cleanup: %+v", sp)
	}
}

func TestGroupReplyCleansScratchWithoutAnAnswer(t *testing.T) {
	e := setupTemp(t)
	answer, err := e.m.GroupReply(t.Context(), e.bot.ID, "A question for the group")
	if err == nil || answer != "" {
		t.Fatalf("group reply = %q, %v", answer, err)
	}
	if len(e.sp.spawns) != 1 || !e.wasRemoved(e.sp.spawns[0].SessionID) {
		t.Fatalf("scratch not removed after an unsuccessful reply: %+v", e.sp.spawns)
	}
}

func TestGroupChatIsHiddenWhileLive(t *testing.T) {
	e := setupTemp(t)
	c, err := e.m.createTemp(e.bot.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	defer e.m.Close(c.ID)
	if _, err := e.m.Open(e.bot.ID, c.ID); !errors.Is(err, sessions.ErrNotFound) {
		t.Fatalf("group reply subchat was exposed: %v", err)
	}
	if len(e.m.Temps()) != 0 || e.m.TemporaryByID(c.ID) != nil || e.m.Temporary(e.bot.ID, c.ID) != nil {
		t.Fatal("group reply subchat appeared as an ordinary temporary chat")
	}
}

func TestGroupAnswerSharesOnlyText(t *testing.T) {
	s := &sessions.Session{Entries: []sessions.Entry{
		{Type: "message", Message: json.RawMessage(`{"role":"assistant","content":[{"type":"text","text":"old answer"}]}`)},
		{Type: "message", Message: json.RawMessage(`{"role":"assistant","stopReason":"stop","content":[{"type":"thinking","thinking":"private"},{"type":"toolCall","name":"read"},{"type":"text","text":"shared"}]}`)},
		{Type: "message", Message: json.RawMessage(`{"role":"toolResult","content":"private tool output"}`)},
	}}
	if got, err := groupAnswer(s); err != nil || got != "shared" {
		t.Fatalf("group answer = %q, %v", got, err)
	}
	s.Entries[1].Message = json.RawMessage(`{"role":"assistant","stopReason":"aborted","content":"partial"}`)
	if got, err := groupAnswer(s); err == nil || got != "" {
		t.Fatalf("an aborted answer was shared: %q, %v", got, err)
	}
}
