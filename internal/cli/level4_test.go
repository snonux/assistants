package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Tests of `ask --temp` (API level 4): one question in a temporary
// chat that is deleted afterwards, however the command ends.

// stateText is everything the client wrote under its state and config
// directories.
func stateText(t *testing.T) string {
	t.Helper()
	var all strings.Builder
	for _, dir := range []string{os.Getenv("XDG_STATE_HOME"), os.Getenv("XDG_CONFIG_HOME")} {
		_ = filepath.Walk(dir, func(p string, st os.FileInfo, err error) error {
			if err == nil && st.Mode().IsRegular() {
				data, _ := os.ReadFile(p)
				all.Write(data)
			}
			return nil
		})
	}
	return all.String()
}

func TestAskTempDeletesTheChatAndLeavesNoTrace(t *testing.T) {
	f := newFakeServer(t)
	f.onPrompt = answer("forty-", "two")
	file := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runAskArgs(t, "piped", "--temp", "-a", file, "the zebra question")
	if code != exitOK || out != "forty-two\n" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if f.temps != 1 || f.creates != 0 || len(f.deleted) != 1 || f.deleted[0] != "temp-1" {
		t.Errorf("temps %d, ordinary %d, deleted %v", f.temps, f.creates, f.deleted)
	}
	// Both files went up for the chat.
	if len(f.uploadChats) != 2 || f.uploadChats[0] != "temp-1" || f.uploadChats[1] != "temp-1" {
		t.Errorf("uploads for %v", f.uploadChats)
	}
	if !strings.Contains(errOut, "temporary chat: not saved on this server") || strings.Contains(errOut, "temp-1") {
		t.Errorf("stderr = %q", errOut)
	}
	if st := stateText(t); strings.Contains(st, "temp-1") || strings.Contains(st, "zebra") {
		t.Errorf("the state knows of it: %s", st)
	}
}

func TestAskTempJSONMarksIt(t *testing.T) {
	f := newFakeServer(t)
	f.onPrompt = answer("ok")
	code, out, _ := runAskArgs(t, "", "--temp", "--json", "q")
	var res map[string]any
	if err := json.Unmarshal([]byte(out), &res); err != nil || code != exitOK {
		t.Fatalf("exit %d, %q: %v", code, out, err)
	}
	if res["temporary"] != true || res["text"] != "ok" {
		t.Errorf("result = %v", res)
	}
	// An ordinary ask has no such field.
	_, out, _ = runAskArgs(t, "", "--json", "q")
	if strings.Contains(out, "temporary") {
		t.Errorf("ordinary result = %s", out)
	}
}

func TestAskTempWithChatIsUsage(t *testing.T) {
	f := newFakeServer(t)
	for _, args := range [][]string{{"--temp", "-c", "last", "q"}, {"-c", "chat-1", "q", "--temp"}} {
		code, _, errOut := runAskArgs(t, "", args...)
		if code != exitUsage || !strings.Contains(errOut, "--temp and -c cannot be combined") {
			t.Errorf("%v: exit %d, %q", args, code, errOut)
		}
	}
	if f.temps != 0 || f.creates != 0 {
		t.Error("the server was asked")
	}
}

func TestAskTempDeletesOnErrorAndOnInterrupt(t *testing.T) {
	f := newFakeServer(t)
	f.onPrompt = func(c *fakeConn, p map[string]any) {
		c.ack(p, "started")
		c.event(map[string]any{"type": "error", "fatal": true, "code": "process_died", "message": "The assistant stopped."})
	}
	code, _, errOut := runAskArgs(t, "", "--temp", "q")
	if code != exitError || len(f.deleted) != 1 {
		t.Errorf("error: exit %d, deleted %v, %q", code, f.deleted, errOut)
	}
	// Ctrl-C: the run is stopped, and the chat is deleted on the way out.
	f = newFakeServer(t)
	f.onPrompt = func(c *fakeConn, p map[string]any) {
		c.ack(p, "started")
		<-f.aborts
		c.event(map[string]any{"type": "agent_settled", "aborted": true})
	}
	o := &askOptions{prompt: "q", temp: true, quiet: true}
	c, err := connect()
	if err != nil {
		t.Fatal(err)
	}
	var out, errb strings.Builder
	r := newAskRun(o, c, &out, &errb)
	sig := make(chan os.Signal, 2)
	r.sig = sig
	go func() {
		for f.promptCount() == 0 {
			time.Sleep(5 * time.Millisecond)
		}
		sig <- os.Interrupt
	}()
	if err := r.run(); exitCode(err) != exitInterrupted {
		t.Errorf("interrupt: %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.deleted) != 1 || f.deleted[0] != "temp-1" {
		t.Errorf("interrupt: deleted %v", f.deleted)
	}
}

func TestAskTempRefusalsAndOldServer(t *testing.T) {
	f := newFakeServer(t)
	f.tempRefuse, f.tempError = 429, `{"error":"There are already 5 temporary chats. Close one of them first.","code":"temporary_limit"}`
	code, _, errOut := runAskArgs(t, "", "--temp", "q")
	if code != exitError || !strings.Contains(errOut, "There are already 5 temporary chats. Close one of them first.") ||
		!strings.Contains(errOut, "/temp list shows them and /temp end-all ends them") {
		t.Errorf("limit: exit %d, %q", code, errOut)
	}
	// 403 temporary_off is not an authentication failure.
	f.tempRefuse, f.tempError = 403, `{"error":"Temporary chats are off: the server has no memory-only scratch space.","code":"temporary_off"}`
	code, _, errOut = runAskArgs(t, "", "--temp", "q")
	if code != exitError || !strings.Contains(errOut, "Temporary chats are off") {
		t.Errorf("off: exit %d, %q", code, errOut)
	}
	// A server whose info says why it makes none is not asked for one.
	f.tempRefuse, f.tempError, f.tempOff = 500, `{"error":"the server was asked"}`, "This server has no scratch space for temporary chats."
	code, _, errOut = runAskArgs(t, "", "--temp", "q")
	if code != exitError || !strings.Contains(errOut, f.tempOff) || strings.Contains(errOut, "was asked") {
		t.Errorf("off by the info: exit %d, %q", code, errOut)
	}
	f.tempRefuse, f.tempOff, f.api = 0, "", 3
	code, _, errOut = runAskArgs(t, "", "--temp", "q")
	if code != exitError || !strings.Contains(errOut, "the server is too old for this (it needs assistants 0.4.2 or newer)") {
		t.Errorf("old: exit %d, %q", code, errOut)
	}
	if f.temps != 0 || f.creates != 0 || len(f.deleted) != 0 {
		t.Errorf("temps %d, creates %d, deleted %v", f.temps, f.creates, f.deleted)
	}
}

func TestAskTempThatCannotBeDeletedFails(t *testing.T) {
	f := newFakeServer(t)
	f.onPrompt = answer("ok")
	f.deleteFail = 500
	code, out, errOut := runAskArgs(t, "", "--temp", "q")
	if code != exitError || out != "ok\n" || !strings.Contains(errOut, "the temporary chat could not be ended on the server") {
		t.Errorf("exit %d, %q, %q", code, out, errOut)
	}
	// Gone already (it ended by itself) is what was wanted.
	f.deleteFail = 404
	if code, _, errOut := runAskArgs(t, "", "--temp", "q"); code != exitOK {
		t.Errorf("404: exit %d, %q", code, errOut)
	}
}
