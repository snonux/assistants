package tui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/sessions"
)

// ev decodes a scripted event from JSON text.
func ev(t *testing.T, s string) Event {
	t.Helper()
	if !json.Valid([]byte(s)) {
		t.Fatalf("bad test JSON: %s", s)
	}
	return DecodeEvent(json.RawMessage(s))
}

func apply(t *testing.T, tr *Transcript, events ...string) []Result {
	var out []Result
	for _, e := range events {
		out = append(out, tr.Apply(ev(t, e)))
	}
	return out
}

func entry(id, msg string) sessions.Entry {
	return sessions.Entry{ID: id, Type: "message", Message: json.RawMessage(msg)}
}

// kinds summarises a transcript as "U:text A:text T:label".
func kinds(tr *Transcript) string {
	var parts []string
	for _, it := range tr.Items {
		switch it.Kind {
		case KindUser:
			parts = append(parts, "U:"+it.Text)
		case KindAssistant:
			parts = append(parts, "A:"+it.Text)
		case KindTool:
			parts = append(parts, "T:"+it.Label)
		case KindNotice:
			parts = append(parts, "N:"+it.Text)
		}
	}
	return strings.Join(parts, " | ")
}

// A run as the server streams it: user echo, text, a tool call, more text.
var liveRun = []string{
	`{"type":"agent_start"}`,
	`{"type":"message_start","message":{"role":"user","content":[{"type":"text","text":"find go news"}]}}`,
	`{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"find go news"}]}}`,
	`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
	`{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","delta":"hmm"}}`,
	`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"Searching"}}`,
	`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"…"}}`,
	`{"type":"message_end","message":{"role":"assistant","content":[{"type":"thinking","thinking":"hmm"},{"type":"text","text":"Searching…"},{"type":"toolCall","id":"c1","name":"web_search","arguments":{"query":"go news"}}],"stopReason":"toolUse"}}`,
	`{"type":"tool_execution_start","toolCallId":"c1","toolName":"web_search","args":{"query":"go news"}}`,
	`{"type":"tool_execution_end","toolCallId":"c1","toolName":"web_search","result":{"content":[{"type":"text","text":"3 results"}]},"isError":false}`,
	`{"type":"message_end","message":{"role":"toolResult","toolCallId":"c1","toolName":"web_search","content":[{"type":"text","text":"3 results"}]}}`,
	`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
	`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"Go 1.27 is out."}}`,
	`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"Go 1.27 is out."}],"stopReason":"stop"}}`,
	`{"type":"agent_settled","aborted":false}`,
}

// The same conversation as settled history entries.
func liveHistory() []sessions.Entry {
	return []sessions.Entry{
		entry("1", `{"role":"user","content":[{"type":"text","text":"find go news"}]}`),
		entry("2", `{"role":"assistant","content":[{"type":"thinking","thinking":"hmm"},{"type":"text","text":"Searching…"},{"type":"toolCall","id":"c1","name":"web_search","arguments":{"query":"go news"}}],"stopReason":"toolUse"}`),
		entry("3", `{"role":"toolResult","toolCallId":"c1","toolName":"web_search","content":[{"type":"text","text":"3 results"}]}`),
		entry("4", `{"role":"assistant","content":[{"type":"text","text":"Go 1.27 is out."}],"stopReason":"stop"}`),
	}
}

func TestReducerLiveAndHistoryAgree(t *testing.T) {
	live := NewTranscript()
	apply(t, live, liveRun...)
	loaded := NewTranscript()
	loaded.LoadEntries(liveHistory())
	want := "U:find go news | A:Searching… | T:Searched the web: go news | A:Go 1.27 is out."
	if got := kinds(live); got != want {
		t.Errorf("live    = %s", got)
	}
	if got := kinds(loaded); got != want {
		t.Errorf("history = %s", got)
	}
	if live.Running || !live.Items[0].Done {
		t.Errorf("run should be settled: running=%v", live.Running)
	}
	for _, tr := range []*Transcript{live, loaded} {
		tool := tr.Items[2]
		if tool.Output != "3 results" || !tool.Finished || tool.IsError {
			t.Errorf("tool = %+v", tool)
		}
		if tr.Items[1].Thinking != "hmm" {
			t.Errorf("thinking = %q", tr.Items[1].Thinking)
		}
	}
}

func TestReducerStreamsDeltasIntoOneItem(t *testing.T) {
	tr := NewTranscript()
	apply(t, tr, liveRun[:7]...) // up to the second text delta
	if got := kinds(tr); got != "U:find go news | A:Searching…" {
		t.Fatalf("mid-stream = %s", got)
	}
	if tr.Items[1].Done || !tr.Running {
		t.Error("the message is still streaming")
	}
}

func TestReducerToolPairingByCallID(t *testing.T) {
	tr := NewTranscript()
	apply(t, tr,
		`{"type":"tool_execution_start","toolCallId":"a","toolName":"bash","args":{"command":"ls"}}`,
		`{"type":"tool_execution_start","toolCallId":"b","toolName":"web_fetch","args":{"url":"https://example.org/x/?q=1"}}`,
		`{"type":"tool_execution_update","toolCallId":"a","toolName":"bash","partialResult":{"content":[{"type":"text","text":"partial"}]}}`,
		`{"type":"tool_execution_end","toolCallId":"b","toolName":"web_fetch","result":{"content":[{"type":"text","text":"page"}]},"isError":false}`,
		`{"type":"tool_execution_end","toolCallId":"a","toolName":"bash","result":{"content":[{"type":"text","text":"boom"}]},"isError":true}`,
	)
	if len(tr.Items) != 2 || tr.Items[0].Label != "Ran ls" || tr.Items[1].Label != "Read example.org/x" {
		t.Fatalf("items: %s", kinds(tr))
	}
	if a := tr.Items[0]; a.Output != "boom" || !a.IsError || !a.Finished {
		t.Errorf("a = %+v", a)
	}
	if b := tr.Items[1]; b.Output != "page" || b.IsError {
		t.Errorf("b = %+v", b)
	}
}

func TestReducerUnfinishedToolIsClosedBySettle(t *testing.T) {
	tr := NewTranscript()
	apply(t, tr, `{"type":"agent_start"}`, `{"type":"tool_execution_start","toolCallId":"a","toolName":"bash","args":{"command":"sleep"}}`)
	if tr.Items[0].Finished {
		t.Fatal("still running")
	}
	apply(t, tr, `{"type":"agent_settled","aborted":true}`)
	if !tr.Items[0].Finished || tr.Running {
		t.Error("settle closes open tools and the run")
	}
}

func TestReducerAssistantError(t *testing.T) {
	tr := NewTranscript()
	apply(t, tr,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		`{"type":"message_end","message":{"role":"assistant","content":[],"stopReason":"error","errorMessage":"daily budget used up"}}`)
	if tr.Items[0].Err != "daily budget used up" {
		t.Errorf("err = %q", tr.Items[0].Err)
	}
	h := NewTranscript()
	h.LoadEntries([]sessions.Entry{entry("1", `{"role":"assistant","content":[],"stopReason":"error"}`)})
	if h.Items[0].Err == "" {
		t.Error("an error without text still shows")
	}
}

// Two settled provider failures with the same sentence are two history
// entries: each keeps its id, text, tools and model.
func TestHistoryKeepsRepeatedOrdinaryAssistantErrors(t *testing.T) {
	tr := NewTranscript()
	tr.LoadEntries([]sessions.Entry{
		entry("u1", `{"role":"user","content":[{"type":"text","text":"try again"}]}`),
		entry("a1", `{"role":"assistant","provider":"ollama","model":"qwen","content":[{"type":"text","text":"Looking."},{"type":"toolCall","id":"c1","name":"web_search","arguments":{"query":"go"}}],"stopReason":"error","errorMessage":"The provider returned an error."}`),
		entry("t1", `{"role":"toolResult","toolCallId":"c1","toolName":"web_search","content":[{"type":"text","text":"3 results"}]}`),
		entry("a2", `{"role":"assistant","provider":"openrouter","model":"other","content":[{"type":"text","text":"Still looking."}],"stopReason":"error","errorMessage":"The provider returned an error."}`),
	})
	if kinds(tr) != "U:try again | A:Looking. | T:Searched the web: go | A:Still looking." {
		t.Fatalf("history = %s", kinds(tr))
	}
	if len(tr.Items) != 4 {
		t.Fatalf("items = %d", len(tr.Items))
	}
	first, second := tr.Items[1], tr.Items[3]
	if first.Key != "a1" || first.Err != "The provider returned an error." || first.Provider != "ollama" || first.Model != "qwen" || first.Text != "Looking." {
		t.Errorf("first = %+v", first)
	}
	if second.Key != "a2" || second.Err != "The provider returned an error." || second.Provider != "openrouter" || second.Model != "other" || second.Text != "Still looking." {
		t.Errorf("second = %+v", second)
	}
	if tr.Items[2].Key != "c1" || tr.Items[2].Output != "3 results" {
		t.Errorf("tool = %+v", tr.Items[2])
	}
}

func TestHistoryKeepsRepeatedOrdinaryErrorsWithoutTools(t *testing.T) {
	tr := NewTranscript()
	tr.LoadEntries([]sessions.Entry{
		entry("e1", `{"role":"assistant","provider":"ollama","model":"a","content":[],"stopReason":"error","errorMessage":"overloaded"}`),
		entry("e2", `{"role":"assistant","provider":"ollama","model":"b","content":[],"stopReason":"error","errorMessage":"overloaded"}`),
	})
	if len(tr.Items) != 2 || tr.Items[0].Key != "e1" || tr.Items[1].Key != "e2" {
		t.Fatalf("repeated ordinary errors: %s", kinds(tr))
	}
	if tr.Items[0].Model != "a" || tr.Items[1].Model != "b" || tr.Items[0].Err != "overloaded" || tr.Items[1].Err != "overloaded" {
		t.Errorf("entries = %+v %+v", tr.Items[0], tr.Items[1])
	}
}

func TestReducerLocalMessageLifecycle(t *testing.T) {
	tr := NewTranscript()
	tr.AddLocalUser("c1", "hello", []Attachment{{Name: "a.txt", Kind: "file"}})
	if tr.Items[0].State != Sending {
		t.Fatal("starts as sending")
	}
	tr.Ack("c1", "started")
	if tr.Items[0].State != Sent {
		t.Errorf("state = %v", tr.Items[0].State)
	}
	// the server's echo belongs to the local item: no duplicate
	apply(t, tr,
		`{"type":"message_start","message":{"role":"user","content":[{"type":"text","text":"hello"}],"attachments":[{"id":"u1","name":"a.txt","kind":"file"}]}}`,
		`{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"hello"}]}}`)
	if len(tr.Items) != 1 || tr.Items[0].Attachments[0].ID != "u1" {
		t.Errorf("echo duplicated: %s", kinds(tr))
	}
	// queued and failed states
	tr.AddLocalUser("c2", "second", nil)
	tr.Ack("c2", "queued")
	tr.AddLocalUser("c3", "third", nil)
	tr.FailSend("c3", "busy")
	if tr.Items[1].State != Queued || tr.Items[2].State != Failed || tr.Items[2].FailMsg != "busy" {
		t.Errorf("states: %+v %+v", tr.Items[1], tr.Items[2])
	}
	tr.Ack("c3", "started") // a late ack cannot revive a failed send
	if tr.Items[2].State != Failed {
		t.Error("failed stays failed")
	}
}

func TestReducerMessageOfAnotherClientAppears(t *testing.T) {
	tr := NewTranscript()
	apply(t, tr,
		`{"type":"message_start","message":{"role":"user","content":[{"type":"text","text":"from my phone"}]}}`,
		`{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"from my phone"}]}}`)
	if kinds(tr) != "U:from my phone" || tr.Items[0].ClientID != "" {
		t.Errorf("got %s", kinds(tr))
	}
}

func TestReducerQueueClearedReturnsOnlyOwnQueuedText(t *testing.T) {
	tr := NewTranscript()
	tr.AddLocalUser("c1", "first", nil)
	tr.Ack("c1", "started")
	tr.AddLocalUser("c2", "queued one", nil)
	tr.Ack("c2", "queued")
	res := apply(t, tr, `{"type":"queue_cleared","steering":["queued one"],"followUp":["someone else's"]}`)
	if len(res[0].Restored) != 1 || res[0].Restored[0] != "queued one" { // not "someone else's"
		t.Errorf("restored = %v", res[0].Restored)
	}
	if kinds(tr) != "U:first" {
		t.Errorf("the restored message leaves the transcript: %s", kinds(tr))
	}
}

// B-04: an unsent message that repeats a recent one is kept and sent
// again; only the server's ack of an already known message removes it.
func TestReducerResetKeepsEveryUnackedMessage(t *testing.T) {
	tr := NewTranscript()
	tr.AddLocalUser("c1", "never arrived", nil)
	tr.AddLocalUser("c2", "yes", nil)
	hist := []sessions.Entry{entry("9", `{"role":"user","content":[{"type":"text","text":"yes"}]}`)}
	tr.Reset(hist)
	if out := tr.Outstanding(); len(out) != 2 {
		t.Fatalf("both unacked messages stay: %+v", out)
	}
	tr.Ack("c2", "started") // no run in flight: the history already had it
	if kinds(tr) != "U:yes | U:never arrived" {
		t.Errorf("the duplicate leaves on its ack: %s", kinds(tr))
	}
}

func TestReducerResetKeepsRepeatedTextWhileRunning(t *testing.T) {
	tr := NewTranscript()
	tr.AddLocalUser("c2", "yes", nil)
	tr.Reset([]sessions.Entry{entry("9", `{"role":"user","content":[{"type":"text","text":"yes"}]}`)})
	tr.Running = true
	tr.Ack("c2", "queued")
	if len(tr.Outstanding()) != 0 || kinds(tr) != "U:yes | U:yes" {
		t.Errorf("a repeat sent during a run is a new message: %s", kinds(tr))
	}
}

// B-13: the event's texts belong to pi, and may be another client's.
func TestReducerQueueClearedIgnoresForeignTexts(t *testing.T) {
	tr := NewTranscript()
	res := apply(t, tr, `{"type":"queue_cleared","steering":["from the phone"],"followUp":[]}`)
	if len(res[0].Restored) != 0 {
		t.Errorf("restored %v for a message this client never queued", res[0].Restored)
	}
}

func TestReducerBashExecutionCompactionAndCustom(t *testing.T) {
	tr := NewTranscript()
	tr.LoadEntries([]sessions.Entry{
		entry("1", `{"role":"bashExecution","command":"git status","output":"clean","exitCode":1}`),
		{ID: "2", Type: "compaction", Summary: "s"},
		{ID: "3", Type: "custom_message", Message: json.RawMessage(`{"role":"custom","content":"note to self"}`)},
	})
	if kinds(tr) != "T:Ran git status | N:Earlier messages were summarised to make room. | N:note to self" {
		t.Errorf("got %s", kinds(tr))
	}
	if !tr.Items[0].IsError || tr.Items[0].Output != "clean" {
		t.Errorf("bash = %+v", tr.Items[0])
	}
}

func TestReducerCompactionAndRetryNotices(t *testing.T) {
	tr := NewTranscript()
	apply(t, tr, `{"type":"compaction_start"}`, `{"type":"compaction_end"}`, `{"type":"auto_retry_start","attempt":1}`, `{"type":"auto_retry_start","attempt":2}`)
	// A compaction leaves one line; that it runs, and a retry of the
	// provider, are states of the status line and leave none.
	if kinds(tr) != "N:"+textCompacted {
		t.Errorf("got %s", kinds(tr))
	}
	apply(t, tr, `{"type":"auto_retry_end"}`, `{"type":"compaction_end"}`, `{"type":"thinking_changed","thinking":"high"}`, `{"type":"thinking_changed","thinking":"off"}`)
	if kinds(tr) != "N:"+textCompacted+" | N:Thinking: Off (fastest)" {
		t.Errorf("one line each, the newest: %s", kinds(tr))
	}
}

func TestReducerLastAnswerAndUnknownEvents(t *testing.T) {
	tr := NewTranscript()
	apply(t, tr, liveRun...)
	apply(t, tr, `{"type":"something_new","x":1}`, `{}`)
	if tr.LastAnswer() != "Go 1.27 is out." {
		t.Errorf("last = %q", tr.LastAnswer())
	}
}

func TestDecodeEventShapes(t *testing.T) {
	e := ev(t, `{"type":"error","code":"process_died","fatal":true,"message":"it died","detail":"x"}`)
	if !e.Fatal || e.MessageText() != "it died" || e.Code != "process_died" {
		t.Errorf("%+v", e)
	}
	if got := queued([]json.RawMessage{json.RawMessage(`"a"`), json.RawMessage(`{"text":"b"}`)}); strings.Join(got, ",") != "a,b" {
		t.Errorf("queued = %v", got)
	}
	if ev(t, `{"type":"message_start","message":{"role":"user"}}`).MessageText() != "" {
		t.Error("an object message has no message text")
	}
}

func TestReducerMatchesEchoByClientIDWhenTextDiffers(t *testing.T) {
	tr := NewTranscript()
	tr.AddLocalUser("c1", "/remember milk", nil)
	// the ack may follow the echo: the item must not end up "sending" or "queued"
	apply(t, tr,
		`{"type":"message_start","client_id":"c1","message":{"role":"user","content":[{"type":"text","text":"Save this to memory: milk"}]}}`,
		`{"type":"message_end","client_id":"c1","message":{"role":"user","content":[{"type":"text","text":"Save this to memory: milk"}]}}`)
	tr.Ack("c1", "queued")
	if len(tr.Items) != 1 || tr.Items[0].Text != "/remember milk" || tr.Items[0].State != Sent || !tr.Items[0].Done {
		t.Errorf("items: %+v", tr.Items)
	}
	// an echo with another client's id is a new message even if the text matches
	tr.AddLocalUser("c2", "same", nil)
	apply(t, tr,
		`{"type":"message_start","client_id":"other","message":{"role":"user","content":[{"type":"text","text":"same"}]}}`,
		`{"type":"message_end","client_id":"other","message":{"role":"user","content":[{"type":"text","text":"same"}]}}`)
	if len(tr.Items) != 3 || tr.Items[1].ClientID != "c2" || tr.Items[1].State != Sending {
		t.Errorf("items: %+v", tr.Items)
	}
}

func TestBudgetErrorIsPlainAndNotRetried(t *testing.T) {
	tr := NewTranscript()
	raw := `{"type":"message_end","message":{"role":"assistant","content":[],"stopReason":"error","errorMessage":"429: {\"message\":\"the daily LLM budget of this server is used up\"}"}}`
	apply(t, tr,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		raw,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		raw)
	if len(tr.Items) != 1 {
		t.Fatalf("the same budget error is shown %d times", len(tr.Items))
	}
	if tr.Items[0].Err != textBudgetUsed {
		t.Errorf("error = %q", tr.Items[0].Err)
	}
	if !tr.HasBudgetError() {
		t.Error("the transcript does not know the daily budget is used up")
	}
	m := &Model{tr: tr}
	if phase := m.phaseAfter(ev(t, `{"type":"auto_retry_start","attempt":1,"maxAttempts":3,"delayMs":2000}`)); phase != "" {
		t.Errorf("a budget error is shown as a retry: %q", phase)
	}
	apply(t, tr, `{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"later"}],"stopReason":"stop"}}`)
	if tr.HasBudgetError() {
		t.Error("a later answer did not end the budget phase")
	}
	if got := budgetErrorText("the daily spending limit of this server is reached: models that are billed per request answer again tomorrow"); got != textSpendingLimit {
		t.Errorf("spending limit = %q", got)
	}
}

func TestHistoryBudgetErrorsStayDeduplicated(t *testing.T) {
	raw := `{"role":"assistant","provider":"ollama","model":"qwen","content":[],"stopReason":"error","errorMessage":"429: {\"message\":\"the daily LLM budget of this server is used up\"}"}`
	tr := NewTranscript()
	tr.LoadEntries([]sessions.Entry{entry("b1", raw), entry("b2", raw)})
	if len(tr.Items) != 1 {
		t.Fatalf("the same budget error is shown %d times", len(tr.Items))
	}
	if tr.Items[0].Key != "b1" || tr.Items[0].Err != textBudgetUsed || tr.Items[0].Model != "qwen" {
		t.Errorf("kept = %+v", tr.Items[0])
	}
	spend := `{"role":"assistant","content":[],"stopReason":"error","errorMessage":"429: {\"message\":\"the daily spending limit of this server is reached: models that are billed per request answer again tomorrow\"}"}`
	tr = NewTranscript()
	tr.LoadEntries([]sessions.Entry{entry("s1", spend), entry("s2", spend)})
	if len(tr.Items) != 1 || tr.Items[0].Err != textSpendingLimit {
		t.Errorf("spending-limit history = %+v", tr.Items)
	}
}

func TestBudgetErrorShowsReset(t *testing.T) {
	info := &client.Info{ResetsAt: time.Date(2026, 12, 20, 2, 0, 0, 0, time.Local)}
	info.Usage.Requests, info.Limits.Requests = 2999, 3000
	if got := budgetResetLine(info); got != "Today's budget is used up. It resets at 02:00." {
		t.Errorf("reset line = %q", got)
	}
	tr := NewTranscript()
	apply(t, tr, `{"type":"message_end","message":{"role":"assistant","content":[],"stopReason":"error","errorMessage":"429: {\"message\":\"the daily LLM budget of this server is used up\"}"}}`)
	m := &Model{tr: tr, info: info}
	if out := m.renderAssistant(tr.Items[0], 100); !strings.Contains(out, "It resets at 02:00.") {
		t.Errorf("the rendered error has no reset time:\n%s", out)
	}
}

func TestSpendingLimitShowsReset(t *testing.T) {
	info := &client.Info{ResetsAt: time.Date(2026, 12, 20, 2, 0, 0, 0, time.Local)}
	tr := NewTranscript()
	raw := `{"type":"message_end","message":{"role":"assistant","content":[],"stopReason":"error","errorMessage":"429: {\"message\":\"the daily spending limit of this server is reached: models that are billed per request answer again tomorrow\"}"}}`
	apply(t, tr,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		raw,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		raw)
	if len(tr.Items) != 1 {
		t.Fatalf("the same spending-limit error is shown %d times", len(tr.Items))
	}
	if tr.Items[0].Err != textSpendingLimit {
		t.Errorf("error = %q", tr.Items[0].Err)
	}
	if !tr.HasBudgetError() {
		t.Error("the transcript does not know the daily spending limit is reached")
	}
	m := &Model{tr: tr, info: info}
	if phase := m.phaseAfter(ev(t, `{"type":"auto_retry_start","attempt":1,"maxAttempts":3,"delayMs":2000}`)); phase != "" {
		t.Errorf("a spending-limit error is shown as a retry: %q", phase)
	}
	out := m.renderAssistant(tr.Items[0], 200)
	if !strings.Contains(out, textSpendingLimit) {
		t.Errorf("the rendered error lost the spending-limit sentence:\n%s", out)
	}
	if !strings.Contains(out, "It resets at 02:00.") {
		t.Errorf("the rendered spending-limit error has no reset time:\n%s", out)
	}
	if strings.Contains(out, "Today's budget is used up") {
		t.Errorf("the spending-limit error was rewritten as a budget error:\n%s", out)
	}
	absent := (&Model{tr: tr}).renderAssistant(tr.Items[0], 200)
	if !strings.Contains(absent, textSpendingLimit) || strings.Contains(absent, "It resets at") {
		t.Errorf("absent reset time changed the spending-limit sentence:\n%s", absent)
	}
	zero := (&Model{tr: tr, info: &client.Info{}}).renderAssistant(tr.Items[0], 200)
	if !strings.Contains(zero, textSpendingLimit) || strings.Contains(zero, "It resets at") {
		t.Errorf("invalid reset time changed the spending-limit sentence:\n%s", zero)
	}
}
