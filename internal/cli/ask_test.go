package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// runAskArgs runs `ask` with the given stdin text (empty for none).
func runAskArgs(t *testing.T, stdin string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errb bytes.Buffer
	code = runAsk(args, strings.NewReader(stdin), &out, &errb)
	return code, out.String(), errb.String()
}

func TestAskStreamsOnlyTheAnswerToStdout(t *testing.T) {
	f := newFakeServer(t)
	f.onPrompt = answer("Hel", "lo **you**", "!")
	code, out, errOut := runAskArgs(t, "", "say hi")
	if code != exitOK {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	if out != "Hello **you**!\n" { // raw Markdown on a pipe, one final newline
		t.Errorf("stdout = %q", out)
	}
	if !strings.Contains(errOut, "chat chat-1") {
		t.Errorf("stderr should carry the chat id: %q", errOut)
	}
	if got := loadState().Ask["bot-1"]; got != "chat-1" {
		t.Errorf("last ask chat = %q", got)
	}
	if f.prompts[0]["text"] != "say hi" || f.prompts[0]["client_id"] == "" {
		t.Errorf("prompt = %v", f.prompts[0])
	}
}

func TestAskSeparatesMessagesAndReportsTools(t *testing.T) {
	f := newFakeServer(t)
	f.onPrompt = func(c *fakeConn, p map[string]any) {
		c.ack(p, "started")
		c.assistantStart()
		c.delta("Let me look.")
		c.event(map[string]any{"type": "tool_execution_start", "toolCallId": "t1", "toolName": "web_search", "args": map[string]any{"query": "go 1.27"}})
		c.event(map[string]any{"type": "tool_execution_end", "toolCallId": "t1", "toolName": "web_search", "isError": true})
		c.assistantStart()
		c.delta("Done.")
		c.event(map[string]any{"type": "agent_settled"})
	}
	code, out, _ := runAskArgs(t, "", "--json", "--quiet", "q")
	if code != exitOK {
		t.Fatalf("exit %d", code)
	}
	var res askResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("not one JSON object: %q: %v", out, err)
	}
	if res.Text != "Let me look.\n\nDone." || res.Bot != "Ada" || res.ChatID != "chat-1" || res.Error != "" || res.Aborted {
		t.Errorf("result = %+v", res)
	}
	if len(res.Tools) != 1 || res.Tools[0].Label != "Searched the web: go 1.27" || !res.Tools[0].IsError {
		t.Errorf("tools = %+v", res.Tools)
	}
}

func TestAskFatalErrorAndProviderError(t *testing.T) {
	f := newFakeServer(t)
	f.onPrompt = func(c *fakeConn, p map[string]any) {
		c.ack(p, "started")
		c.event(map[string]any{"type": "error", "code": "process_died", "fatal": true, "message": "the assistant's process died"})
	}
	code, out, errOut := runAskArgs(t, "", "q")
	if code != exitError || out != "" || !strings.Contains(errOut, "process died") {
		t.Errorf("fatal: code %d out %q err %q", code, out, errOut)
	}
	f.onPrompt = func(c *fakeConn, p map[string]any) {
		c.ack(p, "started")
		c.assistantStart()
		c.event(map[string]any{"type": "message_end", "message": map[string]any{"role": "assistant", "stopReason": "error", "errorMessage": "daily budget used up"}})
		c.event(map[string]any{"type": "agent_settled"})
	}
	code, _, errOut = runAskArgs(t, "", "q")
	if code != exitError || !strings.Contains(errOut, "daily budget used up") {
		t.Errorf("provider error: code %d err %q", code, errOut)
	}
}

func TestAskHandledCommandPrintsNotifyAndExitsZero(t *testing.T) {
	f := newFakeServer(t)
	f.onPrompt = func(c *fakeConn, p map[string]any) {
		c.event(map[string]any{"type": "extension_ui_request", "method": "notify", "message": "simulation is on"})
		c.ack(p, "handled")
	}
	start := time.Now()
	code, out, _ := runAskArgs(t, "", "/macsim on")
	if code != exitOK || out != "simulation is on\n" {
		t.Errorf("code %d out %q", code, out)
	}
	if time.Since(start) > 3*time.Second {
		t.Error("a handled command must not wait for a run")
	}
}

func TestAskDialogIsCancelled(t *testing.T) {
	f := newFakeServer(t)
	f.onPrompt = func(c *fakeConn, p map[string]any) {
		c.ack(p, "started")
		c.event(map[string]any{"type": "extension_ui_request", "id": "d1", "method": "confirm", "title": "sure?"})
		<-f.dialogs // a run waits on its dialog until it is answered
		c.event(map[string]any{"type": "agent_settled"})
	}
	if code, _, errOut := runAskArgs(t, "", "q"); code != exitOK {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	ans := f.lastDialog
	if ans["type"] != "dialog" || ans["id"] != "d1" || ans["cancelled"] != true {
		t.Errorf("answer = %v", ans)
	}
}

func TestAskStdinAsPromptOrAttachment(t *testing.T) {
	f := newFakeServer(t)
	f.onPrompt = answer("ok")
	if code, _, e := runAskArgs(t, "what is 2+2?\n"); code != exitOK {
		t.Fatalf("exit %d %s", code, e)
	}
	if f.prompts[0]["text"] != "what is 2+2?" || len(f.uploads) != 0 {
		t.Errorf("stdin alone is the prompt: %v uploads %v", f.prompts[0], f.uploads)
	}
	if code, _, e := runAskArgs(t, "diff --git a b\n", "explain"); code != exitOK {
		t.Fatalf("exit %d %s", code, e)
	}
	if f.prompts[1]["text"] != "explain" || len(f.uploads) != 1 || f.uploads[0] != "stdin.txt=diff --git a b\n" {
		t.Errorf("prompt %v uploads %v", f.prompts[1], f.uploads)
	}
	if att, _ := f.prompts[1]["attachments"].([]any); len(att) != 1 {
		t.Errorf("attachments = %v", f.prompts[1]["attachments"])
	}
}

func TestAskModelNameAndFileFlags(t *testing.T) {
	f := newFakeServer(t)
	f.onPrompt = answer("ok")
	file := t.TempDir() + "/notes.txt"
	if err := os.WriteFile(file, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	// flags after the prompt work too
	code, _, e := runAskArgs(t, "", "q", "-m", "ollama-cloud/x", "--name", "My chat", "-a", file, "--quiet")
	if code != exitOK {
		t.Fatalf("exit %d %s", code, e)
	}
	if len(f.models) != 1 || f.models[0] != "ollama-cloud/x" || len(f.names) != 1 || f.names[0] != "My chat" {
		t.Errorf("models %v names %v", f.models, f.names)
	}
	if len(f.uploads) != 1 || f.uploads[0] != "notes.txt=hello" {
		t.Errorf("uploads %v", f.uploads)
	}
}

func TestAskContinueLast(t *testing.T) {
	f := newFakeServer(t)
	f.onPrompt = answer("ok")
	runAskArgs(t, "", "one") // creates chat-1 and remembers it
	updateState(func(s *lastState) { s.Ask["bot-1"] = "chat-77" })
	creates := f.creates
	if code, _, e := runAskArgs(t, "", "-c", "last", "two"); code != exitOK {
		t.Fatalf("exit %d %s", code, e)
	}
	if f.creates != creates {
		t.Error("-c last must not create a chat when there is one")
	}
}

func TestAskJSONLPrintsRecords(t *testing.T) {
	f := newFakeServer(t)
	f.onPrompt = answer("hi")
	code, out, _ := runAskArgs(t, "", "--jsonl", "--quiet", "q")
	if code != exitOK {
		t.Fatalf("exit %d", code)
	}
	ls := lines(out)
	if len(ls) < 5 || !strings.Contains(ls[0], `"type":"history"`) || !strings.Contains(out, `"agent_settled"`) {
		t.Errorf("records: %q", out)
	}
	for _, l := range ls {
		if !json.Valid([]byte(l)) {
			t.Errorf("not JSON: %q", l)
		}
	}
}

func TestAskInterruptAbortsThenExits130(t *testing.T) {
	f := newFakeServer(t)
	f.onPrompt = func(c *fakeConn, p map[string]any) {
		c.ack(p, "started")
		c.assistantStart()
		c.delta("partial")
		<-f.aborts // a run stops only when it is told to
		c.event(map[string]any{"type": "agent_settled", "aborted": true})
	}
	sig := make(chan os.Signal, 2)
	var out, errb bytes.Buffer
	o := &askOptions{prompt: "long", asJSON: true, quiet: true}
	c, _ := connect()
	r := newAskRun(o, c, &out, &errb)
	r.sig = sig
	done := make(chan error, 1)
	go func() { done <- r.run() }()
	for f.promptCount() == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	sig <- os.Interrupt
	select {
	case err := <-done:
		if exitCode(err) != exitInterrupted {
			t.Errorf("err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the run did not end after the abort settled")
	}
	var res askResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil || !res.Aborted || res.Text != "partial" {
		t.Errorf("result %q %v", out.String(), err)
	}
}

func TestAskSecondInterruptExitsAtOnce(t *testing.T) {
	f := newFakeServer(t)
	f.onPrompt = func(c *fakeConn, p map[string]any) { c.ack(p, "started") } // never settles
	sig := make(chan os.Signal, 2)
	var out, errb bytes.Buffer
	c, _ := connect()
	r := newAskRun(&askOptions{prompt: "x", quiet: true}, c, &out, &errb)
	r.sig = sig
	done := make(chan error, 1)
	go func() { done <- r.run() }()
	for f.promptCount() == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	sig <- os.Interrupt
	sig <- os.Interrupt
	select {
	case err := <-done:
		if exitCode(err) != exitInterrupted {
			t.Errorf("err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the second Ctrl-C did not exit")
	}
}

func TestAskTimeoutAborts(t *testing.T) {
	f := newFakeServer(t)
	f.onPrompt = func(c *fakeConn, p map[string]any) {
		c.ack(p, "started")
		<-f.aborts
		c.event(map[string]any{"type": "agent_settled", "aborted": true})
	}
	code, _, _ := runAskArgs(t, "", "--timeout", "1s", "--quiet", "q")
	if code != exitTimeout {
		t.Errorf("exit %d, want 124", code)
	}
}

func TestAskExitCodesForAuthAndUnreachable(t *testing.T) {
	f := newFakeServer(t)
	f.authFail = 401
	if code, _, _ := runAskArgs(t, "", "q"); code != exitAuth {
		t.Errorf("auth: exit %d", code)
	}
	f.authFail = 0
	t.Setenv("ASSISTANTS_URL", "http://127.0.0.1:1")
	if code, _, _ := runAskArgs(t, "", "q"); code != exitUnreachable {
		t.Errorf("unreachable: exit %d", code)
	}
	if code, _, _ := runAskArgs(t, ""); code != exitUsage {
		t.Errorf("no prompt: exit %d", code)
	}
	if code, _, _ := runAskArgs(t, "", "--json", "--jsonl", "q"); code != exitUsage {
		t.Errorf("json+jsonl: exit %d", code)
	}
	if code, _, _ := runAskArgs(t, "", "--timeout", "soon", "q"); code != exitUsage {
		t.Errorf("bad timeout: exit %d", code)
	}
}

func TestAskQueuedAckStillWaitsForSettle(t *testing.T) {
	f := newFakeServer(t)
	f.opening = map[string]any{"type": "history", "entries": []any{}, "running": true, "seq": 9, "epoch": "e1"}
	f.onPrompt = func(c *fakeConn, p map[string]any) {
		// an older run settles before our message is acked: not ours
		c.event(map[string]any{"type": "agent_settled"})
		c.ack(p, "queued")
		c.assistantStart()
		c.delta("mine")
		c.event(map[string]any{"type": "agent_settled"})
	}
	code, out, _ := runAskArgs(t, "", "--quiet", "q")
	if code != exitOK || out != "mine\n" {
		t.Errorf("code %d out %q", code, out)
	}
}
