package tui

import (
	tea "github.com/charmbracelet/bubbletea"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/sessions"
)

func TestStartupOpensLastChatAndShowsHistory(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	if d.m.botID != "b1" || d.m.chatID != "c1" {
		t.Fatalf("opened %s/%s", d.m.botID, d.m.chatID)
	}
	d.wantView("› hello there", "Hi! How can I help?", "Ada", "gemma4 31B", "Message…")
	if len(d.be.opens) != 1 || d.be.opens[0].since != 0 {
		t.Errorf("opens = %+v", d.be.opens)
	}
	d.wantNotView("Espresso talk") // 80 columns: no sidebar by default
}

func TestRememberedChatAndBotSelection(t *testing.T) {
	be := newBackend()
	m := New(Options{Backend: be, Bot: "grace"})
	d := &driver{t: t, m: m, be: be}
	d.send(botsMsg{bots: be.bots, first: true})
	if m.botID != "b2" || m.chatID != "" { // Grace has no last chat: a draft
		t.Errorf("-b grace → %s/%q", m.botID, m.chatID)
	}
	m = New(Options{Backend: be, LoadLast: func() (string, string) { return "b2", "g1" }})
	d = &driver{t: t, m: m, be: be}
	d.send(botsMsg{bots: be.bots, first: true})
	if m.botID != "b2" || m.chatID != "g1" {
		t.Errorf("remembered → %s/%s", m.botID, m.chatID)
	}
	m = New(Options{Backend: be, Bot: "nobody"})
	(&driver{t: t, m: m, be: be}).send(botsMsg{bots: be.bots, first: true})
	if !strings.Contains(m.View(), "no bot named nobody") {
		t.Errorf("view: %s", m.View())
	}
}

func TestNoBotsSaysHowToCreateOne(t *testing.T) {
	m := New(Options{Backend: newBackend(), URL: "https://a.example"})
	m.Update(botsMsg{first: true})
	if v := m.View(); !strings.Contains(v, "no bots yet") || !strings.Contains(v, "https://a.example") {
		t.Errorf("view: %s", v)
	}
}

func TestSendShowsSendingThenSentAndRendersTheAnswer(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.typeText("what is 2+2?")
	d.key("enter")
	d.wantView("› what is 2+2?", "Sending…")
	if got := d.be.conn.prompts; len(got) != 1 || got[0].text != "what is 2+2?" || got[0].id == "" {
		t.Fatalf("prompts = %+v", got)
	}
	id := d.be.conn.prompts[0].id
	d.feed(`{"type":"ack","client_id":"` + id + `","disposition":"started"}`)
	d.wantNotView("› what is 2+2?  Sending…")
	d.event(6, `{"type":"agent_start"}`)
	d.event(7, `{"type":"message_start","message":{"role":"user","content":[{"type":"text","text":"what is 2+2?"}]}}`)
	d.event(8, `{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"what is 2+2?"}]}}`)
	d.event(9, `{"type":"message_start","message":{"role":"assistant","content":[]}}`)
	d.wantView("Thinking… 0:00")
	d.event(10, `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"- four"}}`)
	d.wantView("- four") // while streaming the open block is raw text
	d.event(11, `{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"- four"}],"stopReason":"stop"}}`)
	d.event(12, `{"type":"agent_settled","aborted":false}`)
	d.wantView("• four")
	d.wantNotView("- four", "Answering", "Thinking…") // rendered as Markdown once finished
	if strings.Count(d.view(), "what is 2+2?") != 1 {
		t.Errorf("the echo must not duplicate the message:\n%s", d.view())
	}
}

func TestMessageDuringRunIsShownQueued(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.event(6, `{"type":"agent_start"}`)
	d.typeText("and one more thing")
	d.key("enter")
	id := d.be.conn.prompts[0].id
	d.feed(`{"type":"ack","client_id":"` + id + `","disposition":"queued"}`)
	d.wantView("and one more thing", textQueued, "1 queued")
}

func TestFailedSendKeepsTheTextInTheComposer(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.typeText("hello?")
	d.key("enter")
	id := d.be.conn.prompts[0].id
	d.feed(`{"type":"error","client_id":"` + id + `","code":"busy","message":"a run is in flight"}`)
	// The words stay in the bubble with the reason; r sends them again
	// (as a new message: the old id may have reached the server).
	d.wantView("› hello?", "Not sent: a run is in flight", "r retries")
	d.key("r")
	if got := d.be.conn.prompts; len(got) != 2 || got[1].text != "hello?" || got[1].id == id {
		t.Fatalf("prompts = %+v", got)
	}
	d.wantNotView("Not sent")
	if strings.Count(d.view(), "› hello?") != 1 {
		t.Errorf("the failed bubble is replaced, not kept beside the new one:\n%s", d.view())
	}
}

func TestQueueClearedPutsTextBack(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.event(6, `{"type":"agent_start"}`)
	d.typeText("steer left")
	d.key("enter")
	id := d.be.conn.prompts[0].id
	d.feed(`{"type":"ack","client_id":"` + id + `","disposition":"queued"}`)
	d.event(7, `{"type":"queue_cleared","steering":["steer left"],"followUp":[]}`)
	if d.m.ta.Value() != "steer left" {
		t.Errorf("composer = %q", d.m.ta.Value())
	}
	d.wantNotView("queued")
}

func TestEscStopsTheRunOnlyWhileRunning(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.key("esc")
	if d.be.conn.aborts != 0 {
		t.Error("nothing to stop")
	}
	d.event(6, `{"type":"agent_start"}`)
	d.key("esc")
	if d.be.conn.aborts != 1 {
		t.Errorf("aborts = %d", d.be.conn.aborts)
	}
}

func TestCtrlCTwiceQuits(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.key("ctrl+c")
	if d.quitted() {
		t.Fatal("one Ctrl-C only arms the quit")
	}
	d.wantView("press Ctrl-C again to quit")
	d.key("ctrl+c")
	if !d.quitted() {
		t.Error("second Ctrl-C quits")
	}
}

func TestReconnectBacksOffAndResumes(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.event(6, `{"type":"agent_start"}`)
	d.event(7, `{"type":"message_start","message":{"role":"assistant","content":[]}}`)
	d.typeText("pending")
	d.key("enter")
	first := d.be.conn
	// the link drops: reconnecting shows quietly, the first retry is immediate
	d.send(recMsg{gen: d.m.gen, err: errClosed})
	if len(d.be.opens) != 2 || d.be.opens[1].since != 7 || d.be.opens[1].epoch != "e1" {
		t.Fatalf("resume call: %+v", d.be.opens)
	}
	if !first.isClosed() {
		t.Error("the dead connection is closed")
	}
	d.wantView("Thinking…") // still shown; no modal
	// the second failure waits (1 s): no dial until the tick
	d.send(recMsg{gen: d.m.gen, err: errClosed})
	if len(d.be.opens) != 2 || !d.m.reconnecting {
		t.Errorf("should be waiting: %d opens", len(d.be.opens))
	}
	d.wantView("Reconnecting…")
	d.send(reconnectMsg{gen: d.m.gen})
	if len(d.be.opens) != 3 {
		t.Fatalf("opens = %d", len(d.be.opens))
	}
	// resumed: nothing is lost, the unacked prompt goes out again with the same id
	d.feed(`{"type":"resumed","running":true,"seq":7,"epoch":"e1"}`)
	d.wantNotView("reconnecting…")
	if d.be.conn.promptCount() != 1 || d.be.conn.prompts[0].id != first.prompts[0].id {
		t.Errorf("resend: %+v vs %+v", d.be.conn.prompts, first.prompts)
	}
	if d.m.attempt != 0 {
		t.Error("a good opening resets the backoff")
	}
}

func TestBackoffSchedule(t *testing.T) {
	want := []string{"0s", "1s", "2s", "4s", "8s", "15s"}
	for i, w := range want {
		if backoff[i].String() != w {
			t.Errorf("backoff[%d] = %v, want %s", i, backoff[i], w)
		}
	}
}

func TestSeqDedupeAndHistoryReplay(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.event(6, `{"type":"message_start","message":{"role":"assistant","content":[]}}`)
	d.event(7, `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"ab"}}`)
	d.event(7, `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"ab"}}`) // a repeat
	d.wantView("ab")
	d.wantNotView("abab")
	// A run in flight is replayed after "history" with seqs below the
	// opening's own: they must not be dropped as old.
	d.feed(`{"type":"history","seq":3,"epoch":"e2","running":true,"entries":[]}`)
	d.event(1, `{"type":"agent_start"}`)
	d.event(2, `{"type":"message_start","message":{"role":"assistant","content":[]}}`)
	d.event(3, `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"replayed"}}`)
	d.wantView("replayed")
	d.wantNotView("ab")
}

func TestFatalErrorShowsRetryHintAndRetrySends(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.typeText("do it")
	d.key("enter")
	d.event(6, `{"type":"agent_start"}`)
	d.event(7, `{"type":"error","code":"process_died","fatal":true,"message":"the assistant's process died"}`)
	d.wantView("The assistant stopped: the assistant's process died", "press r to retry")
	d.wantNotView("Thinking…")
	d.key("r")
	if d.be.conn.promptCount() != 2 || d.be.conn.prompts[1].text != "do it" {
		t.Errorf("prompts = %+v", d.be.conn.prompts)
	}
	d.wantNotView("press r to retry")
}

func TestStartingShowsWaking(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.event(6, `{"type":"starting"}`)
	d.wantView("Waking up… 0:00")
	d.event(7, `{"type":"agent_start"}`)
	d.wantNotView("Waking")
}

func TestModelChangedStatusAndNotify(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.event(6, `{"type":"model_changed","model":"mac-studio-sim/gemma4-31b"}`)
	d.wantView("gemma4 31B (sim)")
	d.event(7, `{"type":"extension_ui_request","id":"s","method":"setStatus","statusKey":"mac-studio-sim","statusText":"prefill ~24s"}`)
	d.wantView("prefill ~24s")
	d.event(8, `{"type":"extension_ui_request","id":"s","method":"setStatus","statusKey":"mac-studio-sim","statusText":""}`)
	d.wantNotView("prefill")
	d.event(9, `{"type":"extension_ui_request","id":"n","method":"notify","message":"simulation on"}`)
	d.wantView("simulation on")
}

func TestToolLinesAreQuietAndCtrlOShowsOutput(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.event(6, `{"type":"tool_execution_start","toolCallId":"c","toolName":"web_search","args":{"query":"go 1.27"}}`)
	d.event(7, `{"type":"tool_execution_end","toolCallId":"c","toolName":"web_search","result":{"content":[{"type":"text","text":"RESULT BODY"}]},"isError":false}`)
	d.wantView("Searched the web: go 1.27")
	d.wantNotView("RESULT BODY")
	d.key("ctrl+o")
	d.wantView("RESULT BODY")
	d.key("ctrl+o")
	d.wantNotView("RESULT BODY")
}

func TestCtrlTTogglesThinking(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.event(6, `{"type":"message_start","message":{"role":"assistant","content":[]}}`)
	d.event(7, `{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","delta":"pondering"}}`)
	d.event(8, `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"answer"}}`)
	d.wantNotView("pondering")
	d.key("ctrl+t")
	d.wantView("pondering")
}

func TestAttachmentChipsOnUserMessages(t *testing.T) {
	d := newDriver(t, 80)
	d.send(botsMsg{bots: d.be.bots, first: true})
	d.feed(`{"type":"history","seq":0,"epoch":"e","entries":[{"id":"1","type":"message","message":{"role":"user","content":[{"type":"text","text":"see file"}],"attachments":[{"id":"u","name":"report.pdf","kind":"document"}]}}]}`)
	d.wantView("see file", "[report.pdf]")
}

func TestDraftChatIsCreatedOnFirstSend(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.key("ctrl+n")
	if d.m.chatID != "" || d.be.created != 0 {
		t.Fatal("a new chat is a local draft")
	}
	d.wantView("New chat")
	d.typeText("first words")
	d.key("enter")
	if d.be.created != 1 || d.m.chatID != "new-chat" {
		t.Fatalf("created %d chatID %q", d.be.created, d.m.chatID)
	}
	d.feed(`{"type":"history","seq":0,"epoch":"e9","entries":[]}`)
	if d.be.conn.promptCount() != 1 || d.be.conn.prompts[0].text != "first words" {
		t.Errorf("the prompt follows the opening: %+v", d.be.conn.prompts)
	}
	d.wantView("first words") // kept through the history reset
}

func TestNewSlashCommandIsLocal(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	before := d.be.created
	d.typeText("/new")
	d.key("enter")
	if d.m.chatID != "" || d.be.created != before || d.be.conn.promptCount() != 0 {
		t.Errorf("chat %q created %d prompts %d", d.m.chatID, d.be.created, d.be.conn.promptCount())
	}
}

type commandsBackend struct {
	*fakeBackend
	calls int
	err   error
}

func (b *commandsBackend) Commands(bot string) ([]client.Command, error) {
	b.calls++
	if b.err != nil {
		return nil, b.err
	}
	return b.fakeBackend.Commands(bot)
}

func TestBotCommandsRetryAfterFailure(t *testing.T) {
	d := newDriver(t, 80)
	be := &commandsBackend{fakeBackend: d.be, err: os.ErrDeadlineExceeded}
	d.m.be = be
	d.open()
	be.err = nil
	d.run(d.m.openChat("b1", "c2"))
	if be.calls != 2 {
		t.Fatalf("command requests = %d, want 2 after reopening the bot", be.calls)
	}
	d.typeText("/rem")
	d.wantView("/remember", "Save a note")
}

func TestBotCommandsCacheEmptySuccess(t *testing.T) {
	d := newDriver(t, 80)
	be := &commandsBackend{fakeBackend: d.be}
	be.cmds = nil
	d.m.be = be
	d.open()
	d.run(d.m.openChat("b1", "c2"))
	if be.calls != 1 {
		t.Fatalf("command requests = %d, want 1 after an empty result", be.calls)
	}
}

func TestSlashPopupCompletesWithTab(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.typeText("/me")
	d.wantView("/memory", "Show what this bot remembers", "[topic]")
	if v := d.view(); strings.Index(v, "/memory") > strings.Index(v, "/remember") {
		t.Error("commands that start with the typed text come first")
	}
	d.key("tab")
	if d.m.ta.Value() != "/memory " {
		t.Errorf("composer = %q", d.m.ta.Value())
	}
	d.key("ctrl+a") // not special: must not break anything
}

func TestEnterCompletesAHalfTypedCommandButSendsAFullOne(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.typeText("/rem")
	d.key("enter")
	if d.m.ta.Value() != "/remember " || d.be.conn.promptCount() != 0 {
		t.Fatalf("composer %q prompts %d", d.m.ta.Value(), d.be.conn.promptCount())
	}
	d.typeText("milk is white")
	d.key("enter")
	if d.be.conn.promptCount() != 1 || d.be.conn.prompts[0].text != "/remember milk is white" {
		t.Errorf("prompts = %+v", d.be.conn.prompts)
	}
}

func TestModelCompletionUsesAvailableModels(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.typeText("/model ")
	// A model without a key is listed with the reason, not hidden.
	d.wantView("ollama-cloud/gemma4:31b-cloud", "mac-studio-sim/gemma4-31b", "simulated", "other/unavailable", "unavailable: no key for other")
	d.typeText("mac")
	d.key("tab")
	if d.m.ta.Value() != "/model mac-studio-sim/gemma4-31b" {
		t.Errorf("composer = %q", d.m.ta.Value())
	}
	d.key("enter")
	d.key("c") // the chat has messages: continue the conversation
	if d.be.conn.promptCount() != 1 || d.be.conn.prompts[0].text != "/model mac-studio-sim/gemma4-31b" {
		t.Errorf("the server runs /model: %+v", d.be.conn.prompts)
	}
}

func TestSidebarDefaultsAndToggle(t *testing.T) {
	narrow := newDriver(t, 80)
	narrow.open()
	narrow.wantNotView("Espresso talk")
	narrow.key("ctrl+b")
	narrow.wantView("Espresso talk", "tax questions", "Grace")
	narrow.key("ctrl+b")
	narrow.wantNotView("Espresso talk")
	wide := newDriver(t, 120)
	wide.open()
	wide.send(chatsMsg{bot: "b1", chats: wide.be.chats["b1"]})
	wide.wantView("Espresso talk")
	wide.key("ctrl+b")
	wide.wantNotView("Espresso talk")
	for _, line := range strings.Split(wide.view(), "\n") {
		if w := len([]rune(line)); w > 400 { // a sanity bound; exact width needs ansi stripping
			t.Errorf("line too long: %d", w)
		}
	}
}

func TestSwitcherFuzzyFilterOpensChat(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.key("ctrl+k")
	d.send(chatsMsg{bot: "b1", chats: d.be.chats["b1"]})
	d.send(chatsMsg{bot: "b2", chats: d.be.chats["b2"]})
	d.wantView("Grace / Compilers", "Ada / Espresso talk")
	d.typeText("grcomp")
	d.wantView("Grace / Compilers")
	d.wantNotView("Ada / Espresso talk")
	d.key("enter")
	if d.m.botID != "b2" || d.m.chatID != "g1" {
		t.Errorf("switched to %s/%s", d.m.botID, d.m.chatID)
	}
	if d.m.mode != modeChat {
		t.Error("the switcher closes")
	}
}

func TestFuzzyScore(t *testing.T) {
	if fuzzyScore("xyz", "Ada / Espresso") != 0 {
		t.Error("no match")
	}
	if fuzzyScore("esp", "Ada / Espresso talk") <= fuzzyScore("esp", "Ada / Edit something plain") {
		t.Error("word-start and consecutive matches rank higher")
	}
	if fuzzyScore("", "anything") == 0 {
		t.Error("an empty query matches all")
	}
}

func TestSearchOpensTheHitsChat(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.be.hits = []sessions.Hit{{ChatID: "c2", ChatName: "tax questions", Snippet: "the **deadline** is in April"}}
	d.key("ctrl+r")
	d.typeText("deadline")
	d.key("enter")
	d.wantView("tax questions", "deadline")
	d.key("enter")
	if d.m.chatID != "c2" {
		t.Errorf("chat = %q", d.m.chatID)
	}
}

func TestExtensionDialogSelect(t *testing.T) {
	for _, tt := range []struct {
		name    string
		options string
		initial int
		keys    []string
		value   string
	}{
		{"next option", `["red","green","blue"]`, 0, []string{"down", "enter"}, "green"},
		{"first option", `["red","green","blue"]`, 0, []string{"up", "k", "enter"}, "red"},
		{"last option", `["red","green","blue"]`, 0, []string{"down", "j", "down", "enter"}, "blue"},
		{"empty enter", `[]`, 0, []string{"down", "enter"}, ""},
		{"empty escape", `[]`, 0, []string{"up", "j", "k", "esc"}, ""},
		{"stale negative enter", `["red","green","blue"]`, -1, []string{"enter"}, ""},
		{"stale positive enter", `["red","green","blue"]`, 3, []string{"enter"}, ""},
		{"stale negative moves", `["red","green","blue"]`, -3, []string{"j", "enter"}, "red"},
		{"stale positive moves", `["red","green","blue"]`, 5, []string{"k", "enter"}, "blue"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := newDriver(t, 80)
			d.open()
			d.event(6, `{"type":"extension_ui_request","id":"d1","method":"select","title":"Pick a colour","options":`+tt.options+`}`)
			d.wantView("Pick a colour")
			if tt.options == `[]` {
				d.wantView("No choices available")
			} else {
				d.wantView("red", "green", "blue")
			}
			d.m.dlg.sel = tt.initial
			for _, key := range tt.keys {
				d.key(key)
			}
			if len(d.be.conn.answers) != 1 || d.be.conn.answers[0]["id"] != "d1" {
				t.Fatalf("answers = %+v", d.be.conn.answers)
			}
			a := d.be.conn.answers[0]["answer"].(map[string]any)
			if tt.value == "" {
				if len(a) != 1 || a["cancelled"] != true {
					t.Errorf("answer = %v, want cancellation", a)
				}
			} else if len(a) != 1 || a["value"] != tt.value {
				t.Errorf("answer = %v, want %q", a, tt.value)
			}
			d.wantNotView("Pick a colour")
		})
	}
}

func TestExtensionDialogConfirmCancelAndClosedByAnotherClient(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.event(6, `{"type":"extension_ui_request","id":"d2","method":"confirm","title":"Delete it?"}`)
	d.key("n")
	if a := d.be.conn.answers[0]["answer"].(map[string]any); a["confirmed"] != false {
		t.Errorf("answer = %v", a)
	}
	d.event(7, `{"type":"extension_ui_request","id":"d3","method":"input","title":"Name?"}`)
	d.key("esc")
	if a := d.be.conn.answers[1]["answer"].(map[string]any); a["cancelled"] != true {
		t.Errorf("answer = %v", a)
	}
	d.event(8, `{"type":"extension_ui_request","id":"d4","method":"confirm","title":"Again?"}`)
	d.event(9, `{"type":"dialog_closed","id":"d4"}`)
	d.wantNotView("Again?")
}

func TestOverlappingExtensionDialogsKeepTheFirst(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.event(6, `{"type":"extension_ui_request","id":"first","method":"confirm","title":"Keep this prompt?"}`)
	d.event(7, `{"type":"extension_ui_request","id":"first","method":"confirm","title":"Keep this prompt?"}`)
	if len(d.be.conn.answers) != 0 {
		t.Fatal("a repeated request should leave the visible prompt pending")
	}
	d.event(8, `{"type":"extension_ui_request","id":"second","method":"confirm","title":"Decline this prompt?"}`)
	d.wantView("Keep this prompt?")
	d.wantNotView("Decline this prompt?")
	if got := d.be.conn.answers; len(got) != 1 || got[0]["id"] != "second" ||
		got[0]["answer"].(map[string]any)["cancelled"] != true {
		t.Fatalf("decline of the overlapping dialog = %v", got)
	}
	d.event(9, `{"type":"dialog_closed","id":"second"}`)
	d.wantView("Keep this prompt?")
	d.key("y")
	if got := d.be.conn.answers; len(got) != 2 || got[1]["id"] != "first" ||
		got[1]["answer"].(map[string]any)["confirmed"] != true {
		t.Fatalf("answer to the original dialog = %v", got)
	}
	d.wantNotView("Keep this prompt?")
}

func TestHelpWithEmptyComposer(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.key("?")
	d.wantView("for the rest", "Ctrl-K") // 30 rows: the help scrolls
	d.key("esc")
	d.send(tea.WindowSizeMsg{Width: 140, Height: 50})
	d.key("?")
	d.wantView("type to search all help · Esc closes", "Ctrl-K")
	d.wantNotView("for the rest")
	d.key("?") // the key that opened it closes it too
	d.wantNotView("type to search all help")
	d.key("x")
	d.key("?") // with text in the composer a question mark is just text
	if d.m.ta.Value() != "x?" {
		t.Errorf("composer = %q", d.m.ta.Value())
	}
}

func TestComposerGrowsToEightLinesAndAltEnterAddsLines(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	for i := 0; i < 12; i++ {
		d.typeText("line")
		d.key("alt+enter")
	}
	if h := d.m.ta.Height(); h != 8 {
		t.Errorf("composer height = %d", h)
	}
	if d.be.conn.promptCount() != 0 {
		t.Error("Alt-Enter must not send")
	}
	if !strings.Contains(d.m.ta.Value(), "line\nline") {
		t.Errorf("value = %q", d.m.ta.Value())
	}
}

func TestPastedFilePathOffersAttachAndUploads(t *testing.T) {
	file := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := newDriver(t, 80)
	d.open()
	d.send(pasteMsg(file))
	d.wantView("Attach " + file)
	d.key("y")
	if len(d.be.uploads) != 1 {
		t.Fatalf("uploads = %v", d.be.uploads)
	}
	d.wantView("[notes.txt ✓]")
	d.typeText("look")
	d.key("enter")
	if p := d.be.conn.prompts[0]; len(p.atts) != 1 || p.atts[0] != "up1" {
		t.Errorf("prompt = %+v", p)
	}
	d.wantView("[notes.txt]")
	d.wantNotView("[notes.txt ✓]") // the chip above the composer is gone after sending
}

func TestPastePathAfterAttach(t *testing.T) {
	file := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(file, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, prefix := range []string{"/attach ", "review "} {
		d := newDriver(t, 100)
		d.open()
		d.typeText(prefix)
		d.send(pasteMsg(file))
		d.key("enter")
		if len(d.be.uploads) != 1 || d.m.ta.Value() != strings.TrimPrefix(prefix, "/attach ") {
			t.Errorf("prefix %q: uploads %v composer %q", prefix, d.be.uploads, d.m.ta.Value())
		}
	}
}

func TestAttachCommandAndPathCompletion(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "alpha.txt"), []byte("a"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "beta.txt"), []byte("b"), 0o600)
	_ = os.Mkdir(filepath.Join(dir, "adir"), 0o700)
	got := completePath(filepath.Join(dir, "a"), "", false)
	if len(got) != 2 || !strings.HasSuffix(got[0], "adir/") && !strings.HasSuffix(got[1], "adir/") {
		t.Errorf("completions = %v", got)
	}
	d := newDriver(t, 80)
	d.open()
	d.typeText("/attach " + filepath.Join(dir, "be"))
	d.key("tab")
	if d.m.ta.Value() != "/attach "+filepath.Join(dir, "beta.txt") {
		t.Errorf("composer = %q", d.m.ta.Value())
	}
	d.key("enter")
	if len(d.be.uploads) != 1 || d.m.ta.Value() != "" {
		t.Errorf("uploads %v composer %q", d.be.uploads, d.m.ta.Value())
	}
}

func TestChatDeletedAndGoneFallBackToDraft(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.send(recMsg{gen: d.m.gen, rec: rec(t, `{"type":"closed","reason":"deleted"}`), err: errClosed})
	if d.m.chatID != "" {
		t.Errorf("chat = %q", d.m.chatID)
	}
	d.wantView(textChatDeleted)
	d.send(recMsg{gen: d.m.gen, err: &client.Error{Status: 401}})
	d.wantView("run `assistants login`")
}

func TestStaleMessagesFromAnOldConnectionAreDropped(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	old := d.m.gen
	d.key("ctrl+n")
	d.send(recMsg{gen: old, rec: rec(t, `{"seq":99,"event":{"type":"message_start","message":{"role":"assistant"}}}`)})
	d.wantNotView("answering")
}

func TestCopyLastAnswerWritesOSC52(t *testing.T) {
	var out strings.Builder
	d := newDriver(t, 80)
	d.m.opts.Out = &out
	d.open()
	d.key("ctrl+y")
	if !strings.Contains(out.String(), "\x1b]52;c;") || !strings.Contains(out.String(), "SGkhIEhvdyBjYW4gSSBoZWxwPw==") {
		t.Errorf("osc52 = %q", out.String())
	}
}

func TestStatusLineFormat(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.event(6, `{"type":"agent_start"}`)
	d.m.now = func() time.Time { return time.Unix(1042, 0) }
	if line := d.m.statusLine(); !strings.Contains(line, "Ada · gemma4 31B · ") || !strings.Contains(line, "Thinking… 0:42") {
		t.Errorf("status = %q", line)
	}
}

func TestThinkingStatusAnimatesUntilTheAnswerStreams(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.event(6, `{"type":"agent_start"}`)
	first := d.m.statusLine()
	d.m.now = func() time.Time { return time.Unix(1000, 100_000_000) }
	second := d.m.statusLine()
	if first == second {
		t.Fatalf("thinking status stayed still: %q", first)
	}
	if !d.m.framePending {
		t.Fatal("no tick scheduled to redraw the thinking status")
	}
	if _, cmd := d.m.Update(frameTickMsg{}); cmd == nil {
		t.Fatal("animation tick stopped while the bot was thinking")
	}

	d.event(7, `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"Hi"}}`)
	streaming := d.m.statusLine()
	d.m.now = func() time.Time { return time.Unix(1000, 200_000_000) }
	if got := d.m.statusLine(); got != streaming {
		t.Fatalf("status still animates while text streams: %q -> %q", streaming, got)
	}
	if _, cmd := d.m.Update(frameTickMsg{}); cmd != nil {
		t.Fatal("animation tick rescheduled while text streams")
	}
}

// pasteMsg is a bracketed paste of text.
func pasteMsg(text string) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(text), Paste: true}
}

func TestExpandedTemplateEchoDoesNotDuplicateBubble(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.typeText("/remember milk")
	d.key("enter")
	id := d.be.conn.prompts[0].id
	d.event(6, `{"type":"message_start","client_id":"`+id+`","message":{"role":"user","content":[{"type":"text","text":"Please save to memory: milk"}]}}`)
	d.event(7, `{"type":"message_end","client_id":"`+id+`","message":{"role":"user","content":[{"type":"text","text":"Please save to memory: milk"}]}}`)
	d.feed(`{"type":"ack","client_id":"` + id + `","disposition":"started"}`)
	d.wantView("› /remember milk")
	d.wantNotView("Please save", "sending…", "queued")
}

func TestSearchHitScrollsToEntry(t *testing.T) {
	d := newDriver(t, 80)
	d.m.height = 12
	d.send(tea.WindowSizeMsg{Width: 80, Height: 12})
	d.open()
	d.be.hits = []sessions.Hit{{ChatID: "c2", ChatName: "long", EntryID: "e2", Snippet: "needle"}}
	d.key("ctrl+r")
	d.typeText("needle")
	d.key("enter")
	d.key("enter")
	var entries []string
	for i := 0; i < 30; i++ {
		id := "e" + itoa(i)
		entries = append(entries, `{"id":"`+id+`","type":"message","message":{"role":"user","content":[{"type":"text","text":"msg `+id+`"}]}}`)
	}
	entries[2] = `{"id":"e2","type":"message","message":{"role":"user","content":[{"type":"text","text":"TARGET"}]}}`
	d.feed(`{"type":"history","seq":0,"epoch":"x","entries":[` + strings.Join(entries, ",") + `]}`)
	d.wantView("TARGET")
}

// /clear deletes the open chat, opens a draft with the same bot and can
// be undone right after.
func TestClearDeletesChatAndUndoRestoresIt(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.typeText("/clear")
	d.key("enter")
	if len(d.be.deleted) != 1 || d.be.deleted[0] != "b1/c1" {
		t.Fatalf("deleted = %v", d.be.deleted)
	}
	if d.m.botID != "b1" || d.m.chatID != "" {
		t.Errorf("a draft with the same bot: %s/%q", d.m.botID, d.m.chatID)
	}
	d.wantView(textCleared, "/undo")
	d.key("ctrl+z")
	if len(d.be.restored) != 1 || d.be.restored[0] != "b1/c1" || d.m.chatID != "c1" {
		t.Errorf("restored = %v, chat %q", d.be.restored, d.m.chatID)
	}
}

func TestClearInADraftDoesNothingAndUndoNeedsAClear(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.key("ctrl+n")
	d.typeText("/clear")
	d.key("enter")
	if len(d.be.deleted) != 0 {
		t.Errorf("a draft has nothing to delete: %v", d.be.deleted)
	}
	// It resets without a word, as in the web UI.
	if d.m.notify != "" || d.m.chatID != "" {
		t.Errorf("notify %q, chat %q", d.m.notify, d.m.chatID)
	}
	d.typeText("/undo")
	d.key("enter")
	d.wantView("nothing to undo")
	if len(d.be.restored) != 0 {
		t.Error("nothing to restore")
	}
}

func TestUndoIsGoneOnceAnotherChatIsOpened(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.typeText("/clear")
	d.key("enter")
	d.key("ctrl+n")
	d.typeText("/undo")
	d.key("enter")
	d.wantView("nothing to undo")
}

// /model on a chat with messages asks; "start fresh" opens a draft that
// gets the model when it is created, with the old messages above a
// divider.
func TestModelSwitchAsksAndStartFreshKeepsEarlierMessagesOnScreen(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.typeText("/model ollama-cloud/gemma4:31b-cloud")
	d.key("enter")
	d.wantView("Switch to gemma4 31B?", "Continue this conversation", "Start fresh")
	if d.be.conn.promptCount() != 0 {
		t.Fatal("nothing is sent before the answer")
	}
	d.key("f")
	if d.m.chatID != "" || d.m.freshModel != "ollama-cloud/gemma4:31b-cloud" {
		t.Fatalf("draft expected: chat %q model %q", d.m.chatID, d.m.freshModel)
	}
	d.wantView("hello there", "Hi! How can I help?", "Earlier conversation with gemma4 31B, not in the context")
	d.typeText("new question")
	d.key("enter")
	waitFor(func() bool { d.be.mu.Lock(); defer d.be.mu.Unlock(); return len(d.be.models_set) == 1 })
	d.be.mu.Lock()
	got := append([]string(nil), d.be.models_set...)
	d.be.mu.Unlock()
	if len(got) != 1 || got[0] != "b1/new-chat=ollama-cloud/gemma4:31b-cloud" {
		t.Errorf("the new chat gets the model before the first prompt: %v", got)
	}
	d.key("ctrl+n") // another chat: the earlier text is gone
	d.wantNotView("Earlier conversation")
}

func TestModelSwitchContinueSendsTheServerCommand(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.typeText("/model other/m")
	d.key("enter")
	d.key("c")
	if got := d.be.conn.prompts; len(got) != 1 || got[0].text != "/model other/m" {
		t.Errorf("prompts = %+v", got)
	}
}

func TestModelSwitchEscCancelsAndEmptyDraftJustSwitches(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.typeText("/model other/m")
	d.key("enter")
	d.key("esc")
	if d.m.mode != modeChat || d.be.conn.promptCount() != 0 || d.m.chatID != "c1" {
		t.Error("Esc cancels the switch")
	}
	d.key("ctrl+n")
	d.typeText("/model other/m")
	d.key("enter")
	if d.m.mode != modeChat || d.m.freshModel != "other/m" {
		t.Errorf("a draft switches without asking: mode %v model %q", d.m.mode, d.m.freshModel)
	}
}

func TestNarrowStatusAnimatesFromSend(t *testing.T) {
	d := newDriver(t, 30)
	d.open()
	d.m.sendText("hi")
	if line := d.m.statusLine(); !strings.Contains(line, "⠋ Sending… 0:00") {
		t.Fatalf("sending status = %q", line)
	}
	d.m.now = func() time.Time { return time.Unix(1000, 100_000_000) }
	if line := d.m.statusLine(); !strings.Contains(line, "⠙ Sending… 0:00") {
		t.Fatalf("next frame = %q", line)
	}
	d.event(6, `{"type":"agent_start"}`)
	d.wantView("Thinking…")
}

func TestQueueClearedPutsFilesBack(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.event(6, `{"type":"agent_start"}`)
	d.m.atts = []*attachment{{name: "cat.png", id: "up7", kind: "image", state: attReady}}
	d.key("enter") // a photo without a word
	id := d.be.conn.prompts[0].id
	d.feed(`{"type":"ack","client_id":"` + id + `","disposition":"queued"}`)
	d.event(7, `{"type":"queue_cleared","steering":[""],"followUp":[]}`)
	if len(d.m.atts) != 1 || d.m.atts[0].id != "up7" || d.m.ta.Value() != "" {
		t.Errorf("tray %+v, box %q", d.m.atts, d.m.ta.Value())
	}
}
