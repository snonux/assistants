package tui

import (
	"slices"
	"strings"
	"testing"

	"git.buetow.org/assistants/internal/client"
)

type deleteRecorder struct {
	*fakeBackend
	ids []string
}

func (b *deleteRecorder) DeleteMessages(bot, chat string, ids []string) error {
	b.ids = append(b.ids, ids...)
	return nil
}

func TestSelectDeleteOnlyTheConfirmedAnswer(t *testing.T) {
	d := threeQuestions(t)
	be := &deleteRecorder{fakeBackend: d.be}
	d.m.be = be
	d.key("ctrl+x")
	d.key("d")
	d.key("n")
	d.key("ctrl+x")
	d.key("up")
	d.key("up") // "two", between two other answers
	d.key("d")
	d.wantView("“two”", "tool results")
	if strings.Contains(d.m.confirm.detail, "both servers") {
		t.Errorf("unpaired server prompt: %q", d.m.confirm.detail)
	}
	if len(be.ids) != 0 {
		t.Fatalf("deleted %v before confirmation", be.ids)
	}
	d.key("y")
	if !slices.Equal(be.ids, []string{"4"}) {
		t.Errorf("deleted %v, want [4]", be.ids)
	}
}

func TestSelectDeleteAfterBranchNotice(t *testing.T) {
	d := threeQuestions(t)
	be := &deleteRecorder{fakeBackend: d.be}
	d.m.be = be
	d.key("ctrl+x") // "three"
	d.send(chatsMsg{bot: "b1", chats: []client.ChatInfo{d.be.fork.Chat}})
	d.key("d")
	d.wantView("“three”")
	d.key("y")
	if !slices.Equal(be.ids, []string{"6"}) {
		t.Errorf("deleted %v, want [6]", be.ids)
	}
}

func TestSelectDeleteAfterMessageGone(t *testing.T) {
	d := threeQuestions(t)
	be := &deleteRecorder{fakeBackend: d.be}
	d.m.be = be
	d.key("ctrl+x")
	d.key("up")
	d.key("up") // "two", entry 4
	d.feed(`{"type":"history","seq":6,"epoch":"e1","running":false,"entries":[
		{"id":"1","type":"message","message":{"role":"user","content":"first"}},
		{"id":"2","type":"message","message":{"role":"assistant","content":"one"}},
		{"id":"3","type":"message","message":{"role":"user","content":"second"}},
		{"id":"5","type":"message","message":{"role":"user","content":"third"}},
		{"id":"6","type":"message","message":{"role":"assistant","content":"three"}}]}`)
	d.key("d")
	if d.m.mode == modeConfirm {
		t.Error("asked to delete a message that is gone")
		d.key("y")
	}
	if len(be.ids) != 0 {
		t.Errorf("deleted %v, want no deletion", be.ids)
	}
}

func TestSelectEditAfterBranchNotice(t *testing.T) {
	for _, keys := range [][]string{{"ctrl+x", "up", "e"}, {"alt+e", "enter"}} {
		d := threeQuestions(t)
		for _, k := range keys[:len(keys)-1] {
			d.key(k)
		}
		d.send(chatsMsg{bot: "b1", chats: []client.ChatInfo{d.be.fork.Chat}})
		d.key(keys[len(keys)-1])
		if got := d.m.ta.Value(); got != "third" {
			t.Errorf("%v put %q in the composer, want third", keys, got)
		}
	}
}

// Two live answers need not have keys yet. A reload can put a saved
// answer at the same position, even one with identical text.
func TestSelectLiveAnswerAfterReload(t *testing.T) {
	d := threeQuestions(t)
	d.m.tr.Items[3].Key = ""
	d.m.tr.Items[5].Key = ""
	d.key("ctrl+x")
	if got := d.m.selectedItem(); got != 5 {
		t.Fatalf("marked item %d, want 5", got)
	}
	d.m.tr.Items[5].Key = "7"
	d.key("r")
	if len(d.be.conn.prompts) != 0 || d.be.called("fork") {
		t.Error("asked again using a different message")
	}
}
