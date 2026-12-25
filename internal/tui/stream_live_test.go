package tui

import (
	"strings"
	"testing"

	"git.buetow.org/assistants/internal/client"
)

// What the terminal shows of work that is going on, and what it does
// while the server is away.

// A server that restarts leaves its reverse proxy answering 404 for a
// moment. The chat on the screen is not deleted: it stays, and the
// stream is opened again.
func TestProxy404KeepsTheChat(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	bot, chat := d.m.botID, d.m.chatID
	d.send(recMsg{gen: d.m.gen, err: &client.Error{Status: 404, Message: "websocket refused"}})
	if d.m.botID != bot || d.m.chatID != chat || chat == "" {
		t.Fatalf("left %q for %q", chat, d.m.chatID)
	}
	d.send(recMsg{gen: d.m.gen, err: &client.Error{Status: 404, Message: "no such chat", Code: "not_found"}})
	if d.m.chatID != "" {
		t.Errorf("a deleted chat is still open: %q", d.m.chatID)
	}
}

func TestPhaseWhileACallIsWritten(t *testing.T) {
	m := &Model{running: true}
	delta := `{"type":"message_update","assistantMessageEvent":{"type":"toolcall_delta","delta":"` + strings.Repeat("x", 250) + `"}}`
	for i, want := range []string{"Writing…", "Writing…", "Writing… 500 characters", "Writing… 700 characters"} {
		e := delta
		if i == 0 {
			e = `{"type":"message_update","assistantMessageEvent":{"type":"toolcall_start","id":"c1","toolName":"write"}}`
		}
		if got := m.phaseAfter(ev(t, e)); got != want {
			t.Errorf("step %d: %q, want %q", i, got, want)
		}
	}
	// The next call starts from nothing.
	if got := m.phaseAfter(ev(t, `{"type":"message_update","assistantMessageEvent":{"type":"toolcall_start","toolName":"research_note"}}`)); got != "Taking a note…" {
		t.Errorf("next call: %q", got)
	}
}

func TestMissedRunOpensItsChat(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.event(1000, `{"type":"run_chat","chat":"run-1"}`)
	if d.m.chatID != "run-1" {
		t.Errorf("the screen shows %q", d.m.chatID)
	}
}

func TestRunningTaskOpensTheChatItWorksIn(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.level3()
	s := morningNews()
	s.Running, s.RunningChat = true, "run-1"
	d.be.schedules = []client.Schedule{s}
	d.command("/schedules")
	d.wantView("running… (o watches it)")
	d.key("o")
	if d.m.chatID != "run-1" {
		t.Errorf("o opened %q", d.m.chatID)
	}
}

// The notes of a research are its findings: they stand in full while it
// goes on, and are one line each when it is over.
func TestResearchNotesUnfoldDuringTheRun(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.event(1000, `{"type":"agent_start"}`)
	d.event(1001, `{"type":"tool_execution_start","toolCallId":"n1","toolName":"research_note","args":{"text":"Tides follow the moon.\nHigh water at noon."}}`)
	d.wantView("Took a note", "Tides follow the moon.", "    High water at noon.")
	d.event(1002, `{"type":"agent_settled"}`)
	d.wantView("Took a note: Tides follow the moon.")
	if strings.Contains(d.m.View(), "High water at noon.") {
		t.Error("the note is still unfolded after the run")
	}
}
