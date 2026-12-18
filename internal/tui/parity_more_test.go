package tui

import (
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/snonux/assistants/internal/client"
	"github.com/snonux/assistants/internal/sessions"
)

// The second half of the web UI's features in the terminal:
// attachments, the model picker, the library, files, memory, copying,
// links, the run's phases, retrying and the shared wording.

// ---- 6: attachments ----

func TestAttachmentOver25MBIsRefusedBeforeUploading(t *testing.T) {
	big := filepath.Join(t.TempDir(), "film.bin")
	if err := os.WriteFile(big, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(big, client.MaxUpload+1); err != nil { // sparse: no 25 MB are written
		t.Fatal(err)
	}
	d := newDriver(t, 100)
	d.open()
	d.command("/attach " + big)
	d.wantView("film.bin", "Larger than 25 MB")
	if len(d.be.uploads) != 0 {
		t.Errorf("nothing travels: %v", d.be.uploads)
	}
}

func attachFile(t *testing.T, d *driver, name string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	d.command("/attach " + file)
}

func TestDocumentWithoutTextSaysSo(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	no := false
	d.be.upload = &client.Upload{ID: "u1", Name: "scan.pdf", Kind: "document", Extracted: &no}
	attachFile(t, d, "scan.pdf")
	d.wantView("scan.pdf ✓ (no text found)")
}

func TestPictureForABlindModelWarnsAndOffersOneThatSees(t *testing.T) {
	d := newDriver(t, 120)
	// The simulated model sees too, but is never the one offered.
	d.be.models = append(d.be.models,
		client.Model{ID: "mac-studio-sim/eye", Name: "Slow eye", Vision: true, Available: true, Simulated: true},
		client.Model{ID: "v/seer", Name: "Seer", Vision: true, Available: true})
	d.send(modelsMsg{models: d.be.models})
	d.open()
	d.be.upload = &client.Upload{ID: "u1", Name: "cat.png", Kind: "image"}
	attachFile(t, d, "cat.png")
	d.wantView("gemma4 31B cannot see images. Use Seer?")
	d.key("n")
	d.wantView("cat.png ✓", "gemma4 31B cannot see images.") // the warning stays in the tray
	attachFile(t, d, "dog.png")
	d.key("y")
	d.wantView("Switch to Seer?") // the chat has messages: the usual question
	// A model that sees gets no warning.
	d.key("esc")
	d.event(6, `{"type":"model_changed","model":"v/seer"}`)
	d.wantNotView("cannot see images")
}

// ---- 7: the model picker ----

func TestModelPickerListsNamesFlagsAndAvailability(t *testing.T) {
	d := newDriver(t, 120)
	d.open()
	d.key("alt+m")
	d.wantView("Model of this chat", "✓ gemma4 31B", "text only", "nope", "unavailable: no key for other", "gemma4 31B (sim)", "simulated")
	d.key("down")
	d.key("enter") // no key for it: explained, not picked
	if d.m.mode != modePicker || !strings.Contains(d.m.notify, "no key for other") {
		t.Errorf("mode %v notify %q", d.m.mode, d.m.notify)
	}
	d.key("down")
	d.key("enter")
	d.wantView("Switch to gemma4 31B (sim)?", "Continue this conversation", "Start fresh")
	d.key("c")
	// Continue: the server's own command, so every client sees the change.
	if !waitFor(func() bool { return d.be.conn.promptCount() == 1 }) || d.be.conn.prompts[0].text != "/model mac-studio-sim/gemma4-31b" {
		t.Errorf("prompts: %+v", d.be.conn.prompts)
	}
	// /model without an id opens the same list; typing filters it.
	d.command("/model")
	d.typeText("nope")
	d.wantView("Model of this chat", "nope")
	d.wantNotView("gemma4 31B (sim)")
	d.key("esc")
	if d.m.mode != modeChat {
		t.Error("Esc closes")
	}
}

// ---- 8: skills and prompts ----

func TestLibraryListsEditsCreatesAndDeletes(t *testing.T) {
	d := newDriver(t, 110)
	d.open()
	d.be.skills["cook"] = "---\ndescription: How to cook\n---\nBoil water.\n"
	d.fakeEditor(func(old string) string { return old + "Add salt.\n" })
	d.command("/skills")
	d.wantView("Skills", "+ New skill", "cook", "How to cook")
	d.key("down")
	d.key("enter")
	if !strings.HasSuffix(d.be.skills["cook"], "Boil water.\nAdd salt.\n") {
		t.Fatalf("saved: %q", d.be.skills["cook"])
	}
	d.wantView("Saved cook.")

	d.command("/prompts")
	d.wantView("Prompts", "+ New prompt")
	d.key("enter")
	d.typeText("Not Valid")
	d.key("enter")
	d.wantView("Use letters, digits and dashes.")
	d.command("/prompts")
	d.key("enter")
	d.typeText("standup")
	d.key("enter")
	if d.be.prompts["standup"] != "Add salt.\n" {
		t.Errorf("a new prompt: %q", d.be.prompts)
	}

	d.fakeEditor(func(old string) string { return old }) // closed without a change
	d.command("/skills")
	d.key("down")
	d.key("enter")
	d.wantView("no changes")
	d.command("/skills")
	d.key("down")
	d.key("ctrl+d")
	d.wantView("Delete cook?")
	d.key("y")
	if _, ok := d.be.skills["cook"]; ok || !d.be.called("rm skills/cook") {
		t.Errorf("deleted: %v", d.be.calls)
	}
	d.wantNotView("How to cook") // the list is shown again, without it
}

// ---- 9: files ----

func TestFilesBrowsesShowsAndDownloads(t *testing.T) {
	t.Chdir(t.TempDir())
	d := newDriver(t, 110)
	d.open()
	d.be.dirs["bots/b1"] = []client.FileEntry{{Name: "notes.md", Size: 2048}, {Name: "memory", Dir: true}}
	d.be.dirs["bots/b1/memory"] = nil
	d.be.dirs["bots"] = []client.FileEntry{{Name: "b1", Dir: true}}
	d.be.homeFiles["bots/b1/notes.md"] = "what the bot wrote"
	var shown string
	d.m.execProcess = func(c *exec.Cmd, done func(error) tea.Msg) tea.Cmd {
		data, _ := os.ReadFile(c.Args[len(c.Args)-1])
		shown = string(data)
		return func() tea.Msg { return done(nil) }
	}
	d.command("/files")
	d.wantView("Files: /bots/b1", "memory/", "notes.md", "2 KB")
	v := d.view()
	if strings.Index(v, "memory/") > strings.Index(v, "notes.md") {
		t.Error("directories first")
	}
	d.key("down")
	d.key("down")
	d.key("enter") // a file: shown in the editor, from a copy
	if shown != "what the bot wrote" {
		t.Errorf("shown %q", shown)
	}
	d.key("ctrl+s")
	if got, _ := os.ReadFile("notes.md"); string(got) != "what the bot wrote" {
		t.Errorf("downloaded %q", got)
	}
	d.wantView("Saved ./notes.md")
	d.key("ctrl+s") // never over a file that is there
	d.wantView("not saved")
	d.key("up")
	d.key("enter") // memory/
	d.wantView("Files: /bots/b1/memory", "Nothing here yet.")
	d.key("enter") // ..
	d.wantView("Files: /bots/b1")
	d.command("/files /")
	if !d.be.called("browse ") {
		t.Errorf("/ is the top of the home: %v", d.be.calls)
	}
	d.command("/files nowhere")
	d.wantView("files: not found")
}

// ---- 10: memory ----

func memoryDriver(t *testing.T) *driver {
	d := newDriver(t, 130)
	d.open()
	d.be.memory[client.MemoryIndex] = "# Memory\n\n- [family](memory/family.md): who is who\n"
	d.be.memory["memory/family.md"] = "# family\n\nAnna is the sister.\n"
	d.be.memory["memory/orphan.md"] = "nobody links here\n"
	return d
}

func TestMemoryListWarnsAndAddsATopicWithItsIndexLine(t *testing.T) {
	d := memoryDriver(t)
	d.command("/mem")
	d.wantView("What Ada remembers", "The index:", "of 16 KB", "family.md", "orphan.md", "Not in the index: Ada will not find this file.")
	d.key("n")
	d.typeText("Bad Name")
	d.key("enter")
	d.wantView("Use letters, digits and dashes.")
	d.command("/mem")
	d.key("n")
	d.typeText("trips")
	d.key("enter")
	d.typeText("where we went")
	d.key("enter")
	if _, ok := d.be.memory["memory/trips.md"]; !ok {
		t.Fatalf("the file: %v", d.be.calls)
	}
	if !strings.Contains(d.be.memory[client.MemoryIndex], "- [trips](memory/trips.md): where we went") {
		t.Errorf("the index: %q", d.be.memory[client.MemoryIndex])
	}
	d.wantView("trips.md") // the list again
	d.key("esc")
	d.command("/mem")
	d.key("n")
	d.typeText("family")
	d.key("enter")
	d.typeText("x")
	d.key("enter")
	d.wantView("There is a file family.md already.")
}

func TestMemoryDeleteRemovesTheFileAndItsLine(t *testing.T) {
	d := memoryDriver(t)
	d.command("/mem")
	d.key("d") // on the index: nothing to delete
	if d.m.mode != modePicker {
		t.Fatal("the index is not deleted")
	}
	d.key("down")
	d.key("d")
	d.wantView("Delete family.md?", "Ada forgets what is in it.")
	d.key("y")
	if _, ok := d.be.memory["memory/family.md"]; ok {
		t.Error("the file is still there")
	}
	if strings.Contains(d.be.memory[client.MemoryIndex], "family") {
		t.Errorf("the line is still there: %q", d.be.memory[client.MemoryIndex])
	}
}

func TestMemoryEditSavesWithTheVersionAndKeepsTextOnAConflict(t *testing.T) {
	d := memoryDriver(t)
	d.fakeEditor(func(old string) string { return old + "Ben is the brother.\n" })
	d.command("/mem family")
	if !strings.HasSuffix(d.be.memory["memory/family.md"], "Ben is the brother.\n") {
		t.Fatalf("saved: %q, calls %v", d.be.memory["memory/family.md"], d.be.calls)
	}
	if !d.be.called("put-memory memory/family.md if=v# family") {
		t.Errorf("the save names the version that was read: %v", d.be.calls)
	}
	d.wantView("Saved memory/family.md")
	d.be.conflict = true // the bot wrote meanwhile
	d.command("/mem MEMORY.md")
	d.wantView("MEMORY.md changed while you were editing")
	last := d.m.tr.Items[len(d.m.tr.Items)-1].Text
	if !strings.Contains(last, "Nothing was saved; your text is in ") || strings.Contains(d.be.memory[client.MemoryIndex], "Ben") {
		t.Errorf("the bot's text stays and the user's is kept in a file: %q", last)
	}
	_ = os.Remove(strings.TrimSuffix(strings.Fields(last[strings.Index(last, "your text is in ")+16:])[0], "."))
	d.command("/mem nothing")
	d.wantView("Ada has no memory file memory/nothing.md")
}

// ---- 11 and 12: copying, links, tool time ----

const codeHistory = `{"type":"history","seq":5,"epoch":"e1","running":false,"entries":[
	{"id":"1","type":"message","message":{"role":"user","content":[{"type":"text","text":"show me"}]}},
	{"id":"2","type":"message","message":{"role":"assistant","content":[{"type":"text","text":"Here:\n\n` + "```go\\nfmt.Println(1)\\n```" + `\n\nDone."}],"stopReason":"stop"}}]}`

func TestSelectModeCopiesAMessageOrACodeBlock(t *testing.T) {
	var out strings.Builder
	d := newDriver(t, 100)
	d.m.opts.Out = &out
	d.send(botsMsg{bots: d.be.bots, first: true})
	d.feed(codeHistory)
	d.key("ctrl+x")
	d.wantView("Copy 3/3: code (go)", "fmt.Println(1)", "Enter copies")
	d.key("enter")
	if want := base64.StdEncoding.EncodeToString([]byte("fmt.Println(1)")); !strings.Contains(out.String(), "\x1b]52;c;"+want+"\x07") {
		t.Errorf("the code block alone: %q", out.String())
	}
	if d.m.mode != modeChat || !strings.Contains(d.m.notify, "Copied: code (go)") {
		t.Errorf("mode %v notify %q", d.m.mode, d.m.notify)
	}
	out.Reset()
	d.command("/copy")
	d.key("up")
	d.key("up")
	d.wantView("Copy 1/3: your message", "▌")
	d.key("y")
	if want := base64.StdEncoding.EncodeToString([]byte("show me")); !strings.Contains(out.String(), want) {
		t.Errorf("the message: %q", out.String())
	}
	d.key("ctrl+x")
	d.key("esc")
	if d.m.mode != modeChat {
		t.Error("Esc leaves")
	}
	d.wantNotView("▌")
}

func TestSelectModeWithNothingToCopy(t *testing.T) {
	d := newDriver(t, 80)
	d.send(botsMsg{bots: d.be.bots, first: true})
	d.feed(`{"type":"history","seq":0,"epoch":"e1","entries":[]}`)
	d.key("ctrl+x")
	if d.m.mode != modeChat || !strings.Contains(d.m.notify, "nothing to copy") {
		t.Errorf("mode %v notify %q", d.m.mode, d.m.notify)
	}
}

func TestSafeURL(t *testing.T) {
	for raw, want := range map[string]string{
		"https://example.org/a?b=1":                          "https://example.org/a?b=1",
		" http://example.org ":                               "http://example.org",
		"javascript:alert(1)":                                "",
		"file:///etc/passwd":                                 "",
		"https://":                                           "",
		"https://example.org/\x1b]8;;evil":                   "",
		"https://example.org/a b":                            "https://example.org/a%20b",
		"https://example.org/\x07":                           "",
		"https://example.org/" + strings.Repeat("a", maxURL): "",
	} {
		got := safeURL(raw)
		if got != want {
			t.Errorf("safeURL(%q) = %q, want %q", raw, got, want)
		}
		if strings.ContainsAny(got, "\x1b\x07 \n") {
			t.Errorf("safeURL(%q) lets a control character through: %q", raw, got)
		}
	}
}

func fetchAndRemember(d *driver) {
	d.event(6, `{"type":"agent_start"}`)
	d.event(7, `{"type":"tool_execution_start","toolCallId":"a","toolName":"web_fetch","args":{"url":"https://example.org/docs/page?x=1"}}`)
	d.event(8, `{"type":"tool_execution_end","toolCallId":"a","toolName":"web_fetch","result":{"content":[{"type":"text","text":"page"}]}}`)
	d.event(9, `{"type":"tool_execution_start","toolCallId":"b","toolName":"write","args":{"path":"memory/family.md","content":"x"}}`)
	d.event(10, `{"type":"tool_execution_end","toolCallId":"b","toolName":"write","result":{"content":[]}}`)
}

func TestWebSourcesAreHyperlinksAndCtrlOShowsTheAddress(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	fetchAndRemember(d)
	d.wantView("Read example.org/docs/page")
	d.wantNotView("\x1b]8;;") // not without the option: a dumb terminal would print it
	d.m.opts.Links = true
	d.m.refreshView(true)
	d.wantView("\x1b]8;;https://example.org/docs/page?x=1\x1b\\", "\x1b]8;;\x1b\\")
	d.wantNotView("https://example.org/docs/page?x=1 ") // the address itself is not printed…
	d.m.opts.Links = false
	d.key("ctrl+o")
	d.wantView("https://example.org/docs/page?x=1") // …until the tool output is asked for
}

func TestRememberedLineOpensItsMemoryFileAndALinkIsCopied(t *testing.T) {
	var out strings.Builder
	d := memoryDriver(t)
	d.m.opts.Out = &out
	var opened string
	d.m.execProcess = func(c *exec.Cmd, done func(error) tea.Msg) tea.Cmd {
		data, _ := os.ReadFile(c.Args[len(c.Args)-1])
		opened = string(data)
		return func() tea.Msg { return done(nil) }
	}
	fetchAndRemember(d)
	d.wantView("Remembered → memory/family.md")
	d.key("ctrl+x")
	d.wantView("memory file", "Enter opens it")
	d.key("enter")
	if !strings.Contains(opened, "Anna is the sister.") {
		t.Errorf("the file in the editor: %q", opened)
	}
	d.key("ctrl+x")
	d.key("up")
	d.wantView("link", "https://example.org/docs/page?x=1")
	d.key("enter")
	if want := base64.StdEncoding.EncodeToString([]byte("https://example.org/docs/page?x=1")); !strings.Contains(out.String(), want) {
		t.Errorf("the address: %q", out.String())
	}
}

func TestToolLineShowsHowLongItTook(t *testing.T) {
	now := time.Unix(1000, 0)
	tr := NewTranscript()
	tr.Now = func() time.Time { return now }
	apply(t, tr, `{"type":"tool_execution_start","toolCallId":"a","toolName":"bash","args":{"command":"make"}}`)
	now = now.Add(12400 * time.Millisecond)
	apply(t, tr, `{"type":"tool_execution_end","toolCallId":"a","toolName":"bash","result":{"content":[]}}`)
	if got := tr.Items[0].Took; got != 12400*time.Millisecond {
		t.Fatalf("took %v", got)
	}
	d := newDriver(t, 80)
	d.open()
	d.m.tr.Items = append(d.m.tr.Items, tr.Items...)
	d.m.refreshView(true)
	d.wantView("Ran make · 12 s")
}

// ---- 13: the run's phases ----

func TestStatusFollowsThePhasesOfARun(t *testing.T) {
	d := newDriver(t, 120)
	d.open()
	now := time.Unix(1000, 0)
	d.m.now = func() time.Time { return now }
	status := func(want string) {
		t.Helper()
		if !strings.Contains(d.m.statusLine(), want) {
			t.Errorf("status lacks %q: %q", want, d.m.statusLine())
		}
	}
	d.event(6, `{"type":"starting"}`)
	status("Waking up… 0:00")
	d.event(7, `{"type":"agent_start"}`)
	status("Thinking… 0:00")
	d.event(8, `{"type":"tool_execution_start","toolCallId":"a","toolName":"web_search","args":{"query":"q"}}`)
	status("Searching the web…")
	d.event(9, `{"type":"tool_execution_end","toolCallId":"a","toolName":"web_search","result":{"content":[]}}`)
	status("Thinking…")
	d.event(10, `{"type":"tool_execution_start","toolCallId":"b","toolName":"bash","args":{"command":"ls"}}`)
	status("Running a command…")
	d.event(11, `{"type":"auto_retry_start","attempt":2,"maxAttempts":3,"delayMs":4000}`)
	status("The provider is busy. Retry 2 of 3 in 4 s…")
	d.event(12, `{"type":"auto_retry_end"}`)
	status("Thinking…")
	d.event(13, `{"type":"compaction_start"}`)
	status("Summarising earlier messages…")
	d.event(14, `{"type":"compaction_end"}`)
	d.wantView(textCompacted)
	d.event(15, `{"type":"message_start","message":{"role":"assistant"}}`)
	d.event(16, `{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","delta":"hm"}}`)
	status("Thinking…")
	d.event(17, `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"so"}}`)
	now = now.Add(65 * time.Second)
	status("Answering 1:05")
	d.event(18, `{"type":"agent_settled","aborted":false}`)
	if s := d.m.statusLine(); strings.Contains(s, "Answering") || strings.Contains(s, "Thinking…") {
		t.Errorf("the run is over: %q", s)
	}
}

func TestSimulatedModelSaysWhatItIsWaitingFor(t *testing.T) {
	d := newDriver(t, 150)
	d.open()
	now := time.Unix(1000, 0)
	d.m.now = func() time.Time { return now }
	d.event(6, `{"type":"model_changed","model":"mac-studio-sim/gemma4-31b"}`)
	d.event(7, `{"type":"agent_start"}`)
	d.event(8, `{"type":"extension_ui_request","id":"s","method":"setStatus","statusKey":"mac-studio-sim","statusText":"prefill ~24s"}`)
	s := d.m.statusLine()
	if !strings.Contains(s, "Reading the conversation, about 24 s…") || strings.Contains(s, "prefill") {
		t.Errorf("the pacing in words, once: %q", s)
	}
	if strings.Contains(s, textSimHint) {
		t.Error("the hint comes after half a minute")
	}
	now = now.Add(31 * time.Second)
	if s := d.m.statusLine(); !strings.Contains(s, textSimHint[:40]) {
		t.Errorf("after 30 s: %q", s)
	}
}

func TestNewMessagesBelowWhileScrolledUp(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.event(6, `{"type":"agent_start"}`)
	d.event(7, `{"type":"message_start","message":{"role":"assistant"}}`)
	long := strings.Repeat(`line\n\n`, 60)
	d.event(8, `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"`+long+`"}}`)
	d.wantNotView("New messages below") // at the bottom the view follows
	d.key("pgup")
	d.wantNotView("New messages below") // nothing new yet
	d.event(9, `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"`+long+`"}}`)
	d.wantView("↓ New messages below")
	for !d.m.vp.AtBottom() {
		d.key("pgdown")
	}
	d.wantNotView("New messages below")
}

// ---- 14: retrying ----

func TestQuestionWithoutAnAnswerOffersToAskAgain(t *testing.T) {
	d := newDriver(t, 100)
	d.send(botsMsg{bots: d.be.bots, first: true})
	d.feed(`{"type":"history","seq":5,"epoch":"e1","running":false,"entries":[
		{"id":"1","type":"message","message":{"role":"user","content":[{"type":"text","text":"are you there?"}]}}]}`)
	d.wantView("No answer: it was interrupted. Press r to ask again.")
	d.key("r")
	if !waitFor(func() bool { return d.be.conn.promptCount() == 1 }) || d.be.conn.prompts[0].text != "are you there?" {
		t.Fatalf("prompts = %+v", d.be.conn.prompts)
	}
	d.wantNotView("No answer")
	if d.m.ta.Value() != "" {
		t.Errorf("r is not typed: %q", d.m.ta.Value())
	}
}

func TestRunningChatIsNotCalledUnanswered(t *testing.T) {
	d := newDriver(t, 100)
	d.send(botsMsg{bots: d.be.bots, first: true})
	d.feed(`{"type":"history","seq":5,"epoch":"e1","running":true,"entries":[
		{"id":"1","type":"message","message":{"role":"user","content":[{"type":"text","text":"are you there?"}]}}]}`)
	d.wantNotView("No answer")
	d.key("r")
	if d.m.ta.Value() != "r" {
		t.Errorf("with nothing to retry r is a letter: %q", d.m.ta.Value())
	}
}

func TestPromptStoppedBeforeDeliveryComesBackToTheComposer(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.typeText("never mind this")
	d.key("enter")
	if !waitFor(func() bool { return d.be.conn.promptCount() == 1 }) {
		t.Fatal("not sent")
	}
	id := d.be.conn.prompts[0].id
	d.feed(`{"type":"error","client_id":"` + id + `","code":"stopped","message":"stopped"}`)
	if d.m.ta.Value() != "never mind this" {
		t.Errorf("composer = %q", d.m.ta.Value())
	}
	if strings.Contains(d.m.vp.View(), "never mind this") {
		t.Errorf("the bubble goes:\n%s", d.m.vp.View())
	}
	d.wantNotView("Not sent")
}

func TestDiscardDropsAFailedMessage(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.typeText("too late")
	d.key("enter")
	if !waitFor(func() bool { return d.be.conn.promptCount() == 1 }) {
		t.Fatal("not sent")
	}
	d.feed(`{"type":"error","client_id":"` + d.be.conn.prompts[0].id + `","code":"busy"}`)
	d.wantView("› too late", "Not sent: "+textSendFailed)
	d.command("/discard")
	d.wantNotView("too late")
	d.command("/discard")
	d.wantView("nothing to discard")
	d.command("/retry")
	d.wantView("nothing to retry")
}

// ---- 15: the same words and ways as the web UI ----

func TestTextsMatchTheWebUI(t *testing.T) {
	// web/src/texts.ts: change both together.
	for got, want := range map[string]string{
		textSending:                           "Sending…",
		textQueued:                            "Queued: read after the current step",
		textWaking:                            "Waking up…",
		textThinking:                          "Thinking…",
		textSummarising:                       "Summarising earlier messages…",
		textCompacted:                         "Earlier messages were summarised to make room.",
		textNoAnswer:                          "No answer: it was interrupted. ",
		textCleared:                           "Conversation cleared",
		textProviderBusy(1, 3, 5):             "The provider is busy. Retry 1 of 3 in 5 s…",
		textReadingConversation("24"):         "Reading the conversation, about 24 s…",
		textSwitchTitle("gemma4 31B"):         "Switch to gemma4 31B?",
		textEarlierConversation("gemma4 31B"): "Earlier conversation with gemma4 31B, not in the context",
		thinkingNote("high"):                  "Thinking: high",
		thinkingNote("off"):                   "Thinking: Off (fastest)",
		toolPhase("web_search"):               "Searching the web…",
		toolPhase("web_fetch"):                "Reading a page…",
		toolPhase("bash"):                     "Running a command…",
		toolPhase("edit"):                     "Writing…",
		toolPhase("read"):                     "Reading a file…",
		toolPhase("anything"):                 "Working…",
		prefillRE.FindStringSubmatch("prefill ~24s")[1]: "24",
	} {
		if got != want {
			t.Errorf("%q, the web UI says %q", got, want)
		}
	}
}

func TestModelChangedAddsNoLineToTheConversation(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	before := len(d.m.tr.Items)
	d.event(6, `{"type":"model_changed","model":"mac-studio-sim/gemma4-31b"}`)
	if len(d.m.tr.Items) != before {
		t.Errorf("items: %+v", d.m.tr.Items[before:])
	}
	if !strings.Contains(d.m.statusLine(), "gemma4 31B (sim)") {
		t.Errorf("the status line shows the model: %q", d.m.statusLine())
	}
}

func TestSearchRunsWhenTheTypingPauses(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.be.hits = []sessions.Hit{{ChatID: "c2", ChatName: "Taxes", EntryID: "9", Role: "user", Snippet: "tea is deductible"}}
	d.key("ctrl+r")
	d.typeText("te")
	stale := d.m.searchID
	d.typeText("a")
	if len(d.be.searches) != 0 {
		t.Fatalf("not per letter: %v", d.be.searches)
	}
	d.send(searchTickMsg{id: stale}) // more was typed since
	if len(d.be.searches) != 0 {
		t.Fatalf("a stale tick searches nothing: %v", d.be.searches)
	}
	d.send(searchTickMsg{id: d.m.searchID})
	if len(d.be.searches) != 1 || d.be.searches[0] != "tea" {
		t.Fatalf("searches = %v", d.be.searches)
	}
	d.wantView("tea is deductible")
	d.key("enter") // on the hits: opens the chat, searches nothing again
	if len(d.be.searches) != 1 || d.m.chatID != "c2" {
		t.Errorf("searches %v chat %q", d.be.searches, d.m.chatID)
	}
	// An answer to an older question is dropped.
	d.key("ctrl+r")
	d.typeText("x")
	d.send(searchMsg{hits: d.be.hits, query: "older"})
	d.wantNotView("tea is deductible")
}

// ---- /thinking and /effort ----

func TestThinkingLevelsCompleteAndTheChangeIsShown(t *testing.T) {
	d := newDriver(t, 110)
	d.open()
	d.typeText("/thinking ")
	d.wantView("Off (fastest)", "minimal", "low", "medium", "high")
	d.typeText("me")
	d.wantView("medium")
	d.wantNotView("minimal")
	d.key("tab")
	if d.m.ta.Value() != "/thinking medium" {
		t.Errorf("completed: %q", d.m.ta.Value())
	}
	d.key("enter") // the server's command: it goes over the wire
	if !waitFor(func() bool { return d.be.conn.promptCount() == 1 }) || d.be.conn.prompts[0].text != "/thinking medium" {
		t.Fatalf("prompts = %+v", d.be.conn.prompts)
	}
	d.feed(`{"type":"ack","client_id":"` + d.be.conn.prompts[0].id + `","disposition":"builtin"}`)
	d.event(6, `{"type":"thinking_changed","thinking":"medium"}`)
	d.wantView("— Thinking: medium")
	if s := d.m.statusLine(); !strings.Contains(s, "Thinking: medium") || strings.Contains(s, textSending) {
		t.Errorf("status = %q", s)
	}
	d.typeText("/effort h")
	d.wantView("high")
	d.key("esc")
	d.m.ta.Reset()
	d.key("?")
	d.wantView("/thinking <off|minimal|low|medium|high> (or /effort)")
}
