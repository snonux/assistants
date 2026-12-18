package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/snonux/assistants/internal/client"
	"github.com/snonux/assistants/internal/sessions"
)

var modelList = []client.Model{
	{ID: "ollama-cloud/gemma4:31b-cloud", Name: "gemma4 31B", ContextWindow: 128000},
	{ID: "ollama-cloud/kimi-k3:cloud", Name: "kimi k3 2.8T"},
}

const (
	gemmaTool = `{"role":"assistant","provider":"ollama-cloud","model":"gemma4:31b-cloud","content":[{"type":"text","text":"Looking."},{"type":"toolCall","id":"c1","name":"bash","arguments":{"command":"ls"}}],` +
		`"stats":{"ttft_ms":800,"duration_ms":2800,"output_tokens":80,"tokens_per_second":40,"prefill_tokens_per_second":1900,"context_tokens":1600}}`
	gemmaDone = `{"role":"assistant","provider":"ollama-cloud","model":"gemma4:31b-cloud","content":[{"type":"text","text":"Here."}],` +
		`"stats":{"ttft_ms":300,"duration_ms":1300,"output_tokens":20,"tokens_per_second":20,"context_tokens":1700}}`
	kimiOld = `{"role":"assistant","provider":"ollama-cloud","model":"kimi-k3:cloud","content":[{"type":"text","text":"Me too."}],` +
		`"stats":{"duration_ms":4000,"output_tokens":120,"tokens_per_second":30,"context_tokens":12345}}`
)

// metas lists the meta line of every item, "" for those without one.
func metas(tr *Transcript, running bool) []string {
	out := make([]string, len(tr.Items))
	for i := range tr.Items {
		out[i] = answerMeta(tr.Items, i, running, modelList)
	}
	return out
}

func TestAnswerMetaOneLinePerAnswer(t *testing.T) {
	tr := NewTranscript()
	tr.LoadEntries(entries(
		`{"role":"user","content":"find it"}`, gemmaTool,
		`{"role":"toolResult","toolCallId":"c1","toolName":"bash","content":[{"type":"text","text":"x"}]}`, gemmaDone,
		`{"role":"user","content":"and you?"}`, kimiOld))
	got := metas(tr, false)
	want := []string{"", "", "", "gemma4 31B · 33 tok/s · first token 0.8 s · prefill 1.9k tok/s", "", "kimi k3 2.8T · 30 tok/s"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if tr.Context != 12345 {
		t.Errorf("context %d", tr.Context)
	}
}

func TestAnswerMetaWaitsForTheRunAndIgnoresQueuedMessages(t *testing.T) {
	tr := NewTranscript()
	tr.LoadEntries(entries(`{"role":"user","content":"find it"}`, gemmaTool))
	tr.AddLocalUser("q1", "queued meanwhile", nil)
	if got := strings.Join(metas(tr, true), ""); got != "" {
		t.Errorf("a line while the run may go on: %q", got)
	}
	// The run goes on past the queued message: still one answer.
	apply(t, tr, `{"type":"message_start","message":{"role":"assistant"}}`, `{"type":"message_end","message":`+gemmaDone+`}`)
	if got := metas(tr, false); got[1] != "" || !strings.HasPrefix(got[len(got)-1], "gemma4 31B · 33 tok/s") {
		t.Errorf("%q", got)
	}
}

func TestModelLabelAndCounts(t *testing.T) {
	for _, c := range []struct{ provider, model, want string }{
		{"ollama-cloud", "gemma4:31b-cloud", "gemma4 31B"},
		{"ollama", "gemma4:31b-cloud", "gemma4 31B"}, // another provider name: found by the id
		{"ollama-cloud", "gone:1b", "gone:1b"},
		{"", "", ""},
	} {
		if got := modelLabel(Item{Provider: c.provider, Model: c.model}, modelList); got != c.want {
			t.Errorf("%s/%s: %q, want %q", c.provider, c.model, got, c.want)
		}
	}
	for n, want := range map[float64]string{950: "950", 1000: "1k", 1940: "1.9k", 12345: "12.3k", 128000: "128k", 1048576: "1M"} {
		if got := shortCount(n); got != want {
			t.Errorf("shortCount(%v) = %q, want %q", n, got, want)
		}
	}
	if got := contextText(12345, 128000); got != "12.3k / 128k (10%)" {
		t.Error(got)
	}
	if contextText(0, 128000) != "" || contextText(500, 0) != "500 tokens" {
		t.Error("contextText edge cases")
	}
}

func TestContextIsUnknownAfterACompaction(t *testing.T) {
	tr := NewTranscript()
	tr.LoadEntries(entries(`{"role":"user","content":"a"}`, kimiOld))
	apply(t, tr, `{"type":"compaction_start"}`, `{"type":"compaction_end"}`)
	if tr.Context != 0 {
		t.Errorf("context %d after a compaction", tr.Context)
	}
	apply(t, tr, `{"type":"message_start","message":{"role":"assistant"}}`, `{"type":"message_end","message":`+gemmaDone+`}`)
	if tr.Context != 1700 {
		t.Errorf("context %d after the next answer", tr.Context)
	}
}

// The screen: the line under the answer and the context in the status line.
func TestViewShowsModelSpeedAndContext(t *testing.T) {
	d := newDriver(t, 100)
	d.send(modelsMsg{models: modelList})
	d.send(botsMsg{bots: d.be.bots, first: true})
	d.feed(`{"type":"history","seq":5,"epoch":"e1","running":false,"model":"ollama-cloud/gemma4:31b-cloud","entries":[
		{"id":"1","type":"message","message":{"role":"user","content":"hello"}},
		{"id":"2","type":"message","message":` + kimiOld + `}]}`)
	d.wantView("kimi k3 2.8T · 30 tok/s", "12.3k / 128k (10%)")
}

func TestServerKeysAtStartAndKeysCommandSavesThem(t *testing.T) {
	// The server's setting applies when the config file names none.
	d := newDriver(t, 80)
	d.be.settings = client.Settings{EditorKeys: "vi"}
	d.run(d.m.loadSettings())
	d.open()
	d.wantView("INSERT")
	d.typeText("/keys helix")
	d.key("enter")
	if len(d.be.puts) != 1 || d.be.puts[0].EditorKeys != "helix" {
		t.Errorf("not saved on the server: %+v", d.be.puts)
	}
	// The file's own choice stands: the server is not even asked.
	own := New(Options{Backend: d.be, EditorKeys: "standard"})
	if own.loadSettings() != nil {
		t.Error("config.toml set the keys, yet the server is asked")
	}
	// A /keys typed before the server answered is newer than its answer.
	d.m.onSettings(settingsMsg{keys: "vi"})
	if d.m.keysName() != "helix" {
		t.Errorf("the late answer replaced /keys: %s", d.m.keysName())
	}
}

func TestKeysCommandSurvivesAServerThatCannotSave(t *testing.T) {
	d := newDriver(t, 100)
	d.be.settingsErr = errors.New("server unreachable")
	d.open()
	d.typeText("/keys vi")
	d.key("enter")
	d.wantView("INSERT", "kept for this run only")
}

// entries makes history entries of messages, with ids 0, 1, 2, …
func entries(msgs ...string) []sessions.Entry {
	out := make([]sessions.Entry, len(msgs))
	for i, m := range msgs {
		out[i] = entry(itoa(i), m)
	}
	return out
}
