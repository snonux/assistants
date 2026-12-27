package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/sessions"
)

const threeQuestionsHistory = `{"type":"history","seq":5,"epoch":"e1","running":false,"entries":[
		{"id":"1","type":"message","message":{"role":"user","content":"first"}},
		{"id":"2","type":"message","message":{"role":"assistant","content":[{"type":"text","text":"one"}],"stopReason":"stop"}},
		{"id":"3","type":"message","message":{"role":"user","content":"second"}},
		{"id":"4","type":"message","message":{"role":"assistant","content":[{"type":"text","text":"two"}],"stopReason":"stop"}},
		{"id":"5","type":"message","message":{"role":"user","content":"third"}},
		{"id":"6","type":"message","message":{"role":"assistant","content":[{"type":"text","text":"three"}],"stopReason":"stop"}}]}`

// threeQuestions opens c1 with three questions and their answers.
func threeQuestions(t *testing.T) *driver {
	d := newDriver(t, 100)
	d.level2()
	d.send(botsMsg{bots: d.be.bots, first: true})
	d.feed(threeQuestionsHistory)
	d.be.fork = &client.Fork{Chat: client.ChatInfo{Info: sessions.Info{ID: "c9"}, ForkedFrom: "c1"}, Text: "second"}
	return d
}

// Alt-E walks through the user's messages, up and round again; the
// arrows walk too, and stop at the ends.
func TestPickAMessageToEdit(t *testing.T) {
	d := threeQuestions(t)
	d.key("alt+e")
	for _, step := range []struct{ key, want string }{
		{"", "3 of 3"}, {"alt+e", "2 of 3"}, {"alt+e", "1 of 3"}, {"alt+e", "3 of 3"},
		{"down", "3 of 3"}, {"up", "2 of 3"}, {"up", "1 of 3"}, {"up", "1 of 3"}, {"down", "2 of 3"},
	} {
		if step.key != "" {
			d.key(step.key)
		}
		d.wantView("Edit your message " + step.want)
	}
	d.wantView("▌")
	d.key("enter")
	if d.m.ta.Value() != "second" {
		t.Fatalf("composer %q", d.m.ta.Value())
	}
	d.wantView("Editing a sent message", "Esc cancels")
	if d.be.called("fork") || d.m.chatID != "c1" {
		t.Errorf("a branch before anything was sent: %v", d.be.calls)
	}
}

func TestEditedMessageGoesOutInABranch(t *testing.T) {
	d := threeQuestions(t)
	d.typeText("half a thought")
	d.key("alt+e")
	d.key("up")
	d.key("enter")
	d.typeText(" thoughts")
	d.key("enter")
	if got := d.be.forkedAt; len(got) != 1 || got[0] != "c1@3" {
		t.Fatalf("forked at %v", got)
	}
	d.feed(`{"type":"history","seq":0,"epoch":"e1","running":false,"chat":{"id":"c9","forked_from":"c1"},"entries":[]}`)
	d.wantView("Branched from Espresso talk")
	if sent := d.be.conn.prompts; len(sent) != 1 || sent[0].text != "second thoughts" {
		t.Errorf("sent %+v", sent)
	}
	if d.m.chatID != "c9" || d.m.editing != nil {
		t.Errorf("chat %q, editing %v", d.m.chatID, d.m.editing)
	}
}

func TestEditKeepsTheMessagesFiles(t *testing.T) {
	d := newDriver(t, 100)
	d.level2()
	d.openWithFile()
	d.be.fork = branchOf("c9")
	d.key("alt+e")
	d.key("enter")
	d.wantView("[cat.png ✓]")
	d.key("enter")
	d.feed(`{"type":"history","seq":0,"epoch":"e1","running":false,"entries":[]}`)
	if sent := d.be.conn.prompts; len(sent) != 1 || len(sent[0].atts) != 1 || sent[0].atts[0] != "up7" {
		t.Errorf("sent %+v", sent)
	}
	if d.wantNotView("[cat.png ✓]"); len(d.m.atts) != 0 {
		t.Errorf("tray %v", d.m.atts)
	}
}

// Esc gives back what was being written, and a run goes on.
func TestEscCancelsTheEdit(t *testing.T) {
	d := threeQuestions(t)
	d.typeText("half a thought")
	d.m.atts = []*attachment{{name: "notes.txt", id: "up9", state: attReady}}
	d.event(7, `{"type":"agent_start"}`)
	d.key("alt+e")
	d.key("enter")
	d.wantNotView("notes.txt")
	d.typeText("!!")
	d.key("esc")
	if d.m.ta.Value() != "half a thought" || len(d.m.atts) != 1 || d.m.editing != nil {
		t.Errorf("composer %q, %d files, editing %v", d.m.ta.Value(), len(d.m.atts), d.m.editing)
	}
	if !d.m.running || d.m.abortWanted {
		t.Error("the Esc that cancelled the edit stopped the run")
	}
	if d.be.called("fork") {
		t.Errorf("calls %v", d.be.calls)
	}
}

func TestQueueClearedDuringEditRestoresTheDraft(t *testing.T) {
	d := threeQuestions(t)
	d.event(6, `{"type":"agent_start"}`)
	d.typeText("queued words")
	d.m.atts = []*attachment{{name: "cat.png", id: "up7", kind: "image", state: attReady}}
	d.key("enter")
	id := d.be.conn.prompts[0].id
	d.feed(`{"type":"ack","client_id":"` + id + `","disposition":"queued"}`)

	d.typeText("my draft")
	d.m.atts = []*attachment{{name: "notes.txt", id: "up9", state: attReady}}
	d.key("alt+e")
	d.key("enter")
	d.typeText(" time")
	d.event(7, `{"type":"queue_cleared","steering":["queued words"],"followUp":[]}`)
	if d.m.ta.Value() != "third time" || len(d.m.atts) != 0 {
		t.Errorf("edit contains %q and %d files", d.m.ta.Value(), len(d.m.atts))
	}
	d.key("esc")
	if got := d.m.ta.Value(); got != "my draft\nqueued words" {
		t.Errorf("draft after Esc = %q", got)
	}
	if got := d.m.atts; len(got) != 2 || got[0].id != "up9" || got[1].id != "up7" || got[1].state != attReady {
		t.Errorf("files after Esc = %+v", got)
	}
}

// The draft on disk is the message being written, never the edit; the
// edit takes its place only where nothing was being written.
func TestDraftsAndEdits(t *testing.T) {
	for _, c := range []struct{ written, want string }{{"half a thought", "half a thought"}, {"", "third time"}} {
		d := threeQuestions(t)
		saved := map[string]string{}
		d.m.opts.SaveDraft = func(key, text string) { saved[key] = text }
		d.m.opts.LoadDraft = func(key string) string { return saved[key] }
		d.m.draftKey = "c1"
		d.typeText(c.written)
		d.key("alt+e")
		d.key("enter")
		d.typeText(" time")
		d.m.saveDraftNow()
		if saved["c1"] != c.written {
			t.Errorf("during the edit the draft is %q, want %q", saved["c1"], c.written)
		}
		d.key("ctrl+n")
		if saved["c1"] != c.want || d.m.ta.Value() != "" {
			t.Errorf("left with %q: draft %q, new chat's box %q", c.written, saved["c1"], d.m.ta.Value())
		}
	}
}

func TestCtrlXEditsInPlaceToo(t *testing.T) {
	d := threeQuestions(t)
	d.key("ctrl+x")
	d.key("up") // "third"
	d.key("e")
	d.wantView("Editing a sent message")
	if d.m.ta.Value() != "third" || d.be.called("fork") {
		t.Errorf("composer %q, calls %v", d.m.ta.Value(), d.be.calls)
	}
}

// The id is looked up when the edit begins: another device may write in
// the chat before the edit is sent.
func TestEditedLiveMessageIsFoundAtItsBegin(t *testing.T) {
	d := newDriver(t, 100)
	d.level2()
	d.open()
	say := func(id, role, text string) sessions.Entry {
		return sessions.Entry{ID: id, Type: "message", Message: []byte(`{"role":"` + role + `","content":"` + text + `"}`)}
	}
	d.typeText("second question")
	d.key("enter")
	d.event(6, `{"type":"agent_start"}`)
	d.event(7, `{"type":"message_start","message":{"role":"user","content":"second question"}}`)
	d.event(8, `{"type":"agent_settled"}`)
	d.be.history = []sessions.Entry{say("1", "user", "hello there"), say("2", "assistant", "Hi"), say("3", "user", "second question")}
	d.be.fork = branchOf("c9")
	d.key("alt+e")
	d.key("enter")
	d.be.history = append(d.be.history, say("4", "assistant", "yes"), say("5", "user", "from the phone"))
	d.typeText("!")
	d.key("enter")
	if got := d.be.forkedAt; len(got) != 1 || got[0] != "c1@3" {
		t.Errorf("forked at %v, want c1@3", got)
	}
}

func TestEditJustSentBeforeLookupReturns(t *testing.T) {
	d := threeQuestions(t)
	d.event(6, `{"type":"agent_start"}`)
	d.event(7, `{"type":"message_start","message":{"role":"user","content":"from the phone"}}`)
	d.event(8, `{"type":"agent_settled"}`)
	d.typeText("mine")
	d.key("enter")
	d.event(9, `{"type":"agent_start"}`)
	d.event(10, `{"type":"message_start","message":{"role":"user","content":"mine"}}`)
	d.event(11, `{"type":"agent_settled"}`)
	d.be.history = []sessions.Entry{userEntry("7", "from the phone"), sentBy("9", "mine", d.be.conn.prompts[0].id)}
	d.key("alt+e")
	d.m.Update(keyMsg("enter")) // leave the entry id lookup unanswered
	if got := d.m.ta.Value(); got != "mine" {
		t.Fatalf("composer %q, want mine", got)
	}
	if got, want := d.m.editedItem(), lastQuestion(d.m.tr.Items); got != want {
		t.Errorf("dimming from item %d, want %d", got, want)
	}
	d.typeText("!")
	d.key("enter")
	if got := d.be.forkedAt; len(got) != 1 || got[0] != "c1@9" {
		t.Errorf("forked at %v, want c1@9", got)
	}
}

func TestEditPhoneEchoBeforeIdenticalLocalEcho(t *testing.T) {
	d := threeQuestions(t)
	d.typeText("same")
	d.key("enter")
	id := d.be.conn.prompts[0].id
	d.event(6, `{"type":"agent_start"}`)
	d.event(7, `{"type":"message_start","client_id":"phone","message":{"role":"user","content":"same"}}`)
	d.event(8, `{"type":"message_end","client_id":"phone","message":{"role":"user","content":"same"}}`)
	d.event(9, `{"type":"message_start","client_id":"`+id+`","message":{"role":"user","content":"same"}}`)
	d.event(10, `{"type":"message_end","client_id":"`+id+`","message":{"role":"user","content":"same"}}`)
	d.event(11, `{"type":"agent_settled"}`)
	d.be.history = []sessions.Entry{
		userEntry("1", "first"), userEntry("3", "second"), userEntry("5", "third"),
		sentBy("7", "same", "phone"), sentBy("9", "same", id),
	}
	d.key("alt+e")
	d.key("enter")
	if i := d.m.editedItem(); i < 0 || d.m.tr.Items[i].ClientID != "" {
		t.Fatal("wanted the phone message")
	}
	d.typeText("!")
	d.key("enter")
	if got := d.be.forkedAt; len(got) != 1 || got[0] != "c1@7" {
		t.Errorf("forked at %v, want the phone message at c1@7", got)
	}
}

func TestEditChecksEveryLiveEcho(t *testing.T) {
	for name, history := range map[string][]sessions.Entry{
		"wrong earlier sender": {sentBy("7", "same", "other"), sentBy("9", "same", "tablet")},
		"wrong earlier text":   {userEntry("7", "different"), userEntry("9", "same")},
		"duplicate prompt id":  {sentBy("7", "same", "tablet"), sentBy("9", "same", "tablet")},
		"reordered senders":    {sentBy("7", "same", "tablet"), sentBy("9", "same", "phone")},
		"wrong target sender":  {sentBy("7", "same", "phone"), sentBy("9", "same", "other")},
	} {
		t.Run(name, func(t *testing.T) {
			d := threeQuestions(t)
			d.event(6, `{"type":"agent_start"}`)
			d.event(7, `{"type":"message_end","client_id":"phone","message":{"role":"user","content":"same"}}`)
			d.event(8, `{"type":"message_start","client_id":"tablet","message":{"role":"user","content":"same"}}`)
			d.event(9, `{"type":"message_end","client_id":"tablet","message":{"role":"user","content":"same"}}`)
			d.event(10, `{"type":"agent_settled"}`)
			d.be.history = history
			d.key("alt+e")
			d.key("enter")
			d.typeText("!")
			d.key("enter")
			if d.be.called("fork") || d.m.editing == nil || d.m.ta.Value() != "same!" || d.m.branching {
				t.Fatalf("forked at %v, composer %q, branching %v", d.be.forkedAt, d.m.ta.Value(), d.m.branching)
			}
			d.wantView("Could not identify the message")
		})
	}
}

func TestEditRejectsRepeatedLivePromptID(t *testing.T) {
	d := threeQuestions(t)
	d.event(6, `{"type":"agent_start"}`)
	d.event(7, `{"type":"message_end","client_id":"phone","message":{"role":"user","content":"same"}}`)
	d.event(8, `{"type":"message_end","client_id":"phone","message":{"role":"user","content":"same"}}`)
	d.event(9, `{"type":"agent_settled"}`)
	d.be.history = []sessions.Entry{sentBy("7", "same", "phone"), sentBy("9", "same", "phone")}
	d.key("alt+e")
	d.key("enter")
	d.typeText("!")
	d.key("enter")
	if d.be.called("fork") || d.m.ta.Value() != "same!" {
		t.Errorf("forked at %v, composer %q", d.be.forkedAt, d.m.ta.Value())
	}
	d.wantView("Could not identify the message")
}

func editFromPhone(t *testing.T) (*driver, tea.Cmd) {
	d := threeQuestions(t)
	d.event(6, `{"type":"agent_start"}`)
	d.event(7, `{"type":"message_start","message":{"role":"user","content":"from the phone"}}`)
	d.event(8, `{"type":"agent_settled"}`)
	d.key("alt+e")
	_, pending := d.m.Update(keyMsg("enter"))
	return d, pending
}

func TestEditFromPhoneBeforeLookupReturns(t *testing.T) {
	d, pending := editFromPhone(t)
	d.event(9, `{"type":"agent_start"}`)
	d.event(10, `{"type":"message_start","message":{"role":"user","content":"another message"}}`)
	d.event(11, `{"type":"agent_settled"}`)
	d.be.history = []sessions.Entry{userEntry("7", "from the phone"), userEntry("9", "another message")}
	d.run(pending)
	if got := d.m.editedItem(); got != 6 {
		t.Errorf("dimming from item %d, want 6", got)
	}
	d.typeText("!")
	d.key("enter")
	if got := d.be.forkedAt; len(got) != 1 || got[0] != "c1@7" {
		t.Errorf("forked at %v, want c1@7", got)
	}
}

func TestEditFromPhoneAfterCancellingAnIdenticalMessage(t *testing.T) {
	d, pending := editFromPhone(t)
	d.be.history = []sessions.Entry{userEntry("7", "from the phone")}
	late := pending()
	d.key("esc")
	d.event(9, `{"type":"agent_start"}`)
	d.event(10, `{"type":"message_start","message":{"role":"user","content":"from the phone"}}`)
	d.event(11, `{"type":"agent_settled"}`)
	d.be.history = []sessions.Entry{userEntry("7", "from the phone"), userEntry("9", "from the phone")}
	d.key("alt+e")
	d.m.Update(keyMsg("enter"))
	d.send(late)
	if got := d.m.editedItem(); got != 7 {
		t.Errorf("dimming from item %d, want 7", got)
	}
	d.typeText("!")
	d.key("enter")
	if got := d.be.forkedAt; len(got) != 1 || got[0] != "c1@9" {
		t.Errorf("forked at %v, want c1@9", got)
	}
}

func TestEditFromPhoneDuringSendLookup(t *testing.T) {
	d, _ := editFromPhone(t)
	d.typeText("!")
	_, send := d.m.Update(keyMsg("enter"))
	d.event(9, `{"type":"agent_start"}`)
	d.event(10, `{"type":"message_start","message":{"role":"user","content":"from the phone"}}`)
	d.event(11, `{"type":"agent_settled"}`)
	d.be.history = []sessions.Entry{userEntry("7", "from the phone"), userEntry("9", "from the phone")}
	d.run(send)
	if got := d.be.forkedAt; len(got) != 1 || got[0] != "c1@7" {
		t.Errorf("forked at %v, want c1@7", got)
	}
}

func TestEditCancelledDuringSendLookup(t *testing.T) {
	d, _ := editFromPhone(t)
	d.typeText("!")
	_, send := d.m.Update(keyMsg("enter"))
	d.key("esc")
	d.be.history = []sessions.Entry{userEntry("7", "from the phone")}
	d.run(send)
	if d.be.called("fork") || d.m.branching || d.m.editing != nil {
		t.Errorf("forked at %v, branching %v, editing %v", d.be.forkedAt, d.m.branching, d.m.editing)
	}
}

func TestEditFromPhoneRejectsUnverifiedHistory(t *testing.T) {
	for name, history := range map[string][]sessions.Entry{
		"unseen sender":    {sentBy("7", "from the phone", "other")},
		"unseen duplicate": {userEntry("7", "from the phone"), userEntry("9", "from the phone")},
		"wrong message":    {userEntry("9", "another message")},
		"previous entry":   {userEntry("5", "from the phone")},
	} {
		t.Run(name, func(t *testing.T) {
			d, pending := editFromPhone(t)
			d.be.history = history
			d.run(pending)
			d.typeText("!")
			d.key("enter")
			if d.be.called("fork") || d.m.ta.Value() != "from the phone!" || d.m.branching {
				t.Errorf("forked at %v, composer %q, branching %v", d.be.forkedAt, d.m.ta.Value(), d.m.branching)
			}
		})
	}
}

func TestEditFromPhoneDoesNotFollowAReplacement(t *testing.T) {
	d, pending := editFromPhone(t)
	// A reload and replay can put identical text at the same position.
	d.feed(threeQuestionsHistory)
	d.event(9, `{"type":"agent_start"}`)
	d.event(10, `{"type":"message_start","message":{"role":"user","content":"from the phone"}}`)
	d.event(11, `{"type":"agent_settled"}`)
	d.be.history = []sessions.Entry{userEntry("9", "from the phone")}
	d.run(pending)
	if got := d.m.editedItem(); got != -1 {
		t.Errorf("matched replacement item %d", got)
	}
	d.typeText("!")
	d.key("enter")
	d.wantView("Chat reloaded.")
	if d.be.called("fork") || d.m.ta.Value() != "from the phone!" {
		t.Errorf("forked at %v, composer %q", d.be.forkedAt, d.m.ta.Value())
	}
}

// Esc while the server makes the branch: "Edit cancelled" must be true.
func TestCancelledEditIsNotSentByALateBranch(t *testing.T) {
	d := threeQuestions(t)
	d.typeText("my draft")
	d.key("alt+e")
	d.key("enter")
	d.typeText(" WRONG")
	_, cmd := d.m.Update(keyMsg("enter")) // the fork is on its way
	d.key("esc")
	d.run(cmd)
	if d.m.chatID != "c1" || len(d.be.conn.prompts) != 0 || d.m.ta.Value() != "my draft" {
		t.Errorf("chat %q, sent %+v, box %q", d.m.chatID, d.be.conn.prompts, d.m.ta.Value())
	}
	d.wantView("nothing was sent")
}
