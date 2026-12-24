package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/sessions"
)

// The terminal as one of several clients of a chat.

func sentBy(id, text, client string) sessions.Entry {
	e := entry(id, `{"role":"user","content":[{"type":"text","text":"`+text+`"}]}`)
	e.ClientID = client
	return e
}

func TestHistoryThatNamesTheSendersSettlesOwnMessages(t *testing.T) {
	tr := NewTranscript()
	tr.AddLocalUser("c1", "arrived", nil)
	tr.Ack("c1", "queued")
	tr.AddLocalUser("c2", "yes", nil)
	tr.Ack("c2", "queued")
	tr.AddLocalUser("c3", "refused", nil)
	tr.FailSend("c3", "busy")
	tr.AddLocalUser("c4", "/reload", nil)
	tr.Ack("c4", "handled")
	tr.Reset([]sessions.Entry{sentBy("1", "yes", ""), sentBy("2", "arrived", "c1")}, true)
	if got := kinds(tr); got != "U:yes | U:arrived | U:yes | U:refused | U:/reload" {
		t.Errorf("got %s", got)
	}
	// Queued in a server that was restarted: it goes out again. The
	// command ran, and the refused message waits for the user.
	if out := tr.Outstanding(); len(out) != 1 || out[0].ClientID != "c2" {
		t.Errorf("to be sent again: %+v", out)
	}
	tr.Ack("c2", "started")
	if len(tr.Outstanding()) != 0 || tr.local("c2") == nil {
		t.Error("a new message that repeats an old one stays")
	}
}

func TestCrashFailsWhatWasTakenAndNotRead(t *testing.T) {
	tr := NewTranscript()
	tr.AddLocalUser("c1", "read", nil)
	tr.Ack("c1", "started")
	apply(t, tr, `{"type":"message_start","client_id":"c1","message":{"role":"user","content":[{"type":"text","text":"read"}]}}`)
	tr.AddLocalUser("c2", "queued", nil)
	tr.Ack("c2", "queued")
	tr.FailTaken("gone")
	if tr.local("c1").State != Sent || tr.local("c2").State != Failed {
		t.Errorf("%+v %+v", tr.local("c1"), tr.local("c2"))
	}
}

// A terminal nobody looks at must not take the unread dot off the phone.
func TestAnswersAreReadOnlyWhileTheTerminalHasTheFocus(t *testing.T) {
	d := newDriver(t, 100)
	d.level2()
	d.openWith("an answer")
	marks := func() int { return len(d.be.reads) }
	before := marks()
	d.send(tea.BlurMsg{})
	d.event(900, `{"type":"agent_start"}`)
	d.event(901, `{"type":"agent_settled"}`)
	if marks() != before {
		t.Fatal("marked as read with nobody there")
	}
	d.send(tea.FocusMsg{})
	if marks() != before+1 {
		t.Errorf("%d marks after the user came back, want %d", marks(), before+1)
	}
	d.send(tea.BlurMsg{})
	d.send(tea.FocusMsg{})
	if marks() != before+1 {
		t.Error("nothing new to mark")
	}
}
