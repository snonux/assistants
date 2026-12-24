package tui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/sessions"
	"git.buetow.org/assistants/internal/speech"
)

// fakeLevel2 is the fake server's side of fork, read marks, export,
// pictures and shares. Embedded in fakeBackend; it shares its mutex
// through call().
type fakeLevel2 struct {
	history  []sessions.Entry // GET …/messages
	fork     *client.Fork
	forkErr  error
	forkedAt []string // "chat@entry"
	reads    []string
	shareReq []client.ShareRequest
	shares   []client.Share
	image    []byte
}

func (b *fakeBackend) Messages(bot, chat string) (*sessions.Session, error) {
	return &sessions.Session{Entries: b.history}, b.call("messages " + chat)
}

func (b *fakeBackend) Fork(bot, chat, entry string) (*client.Fork, error) {
	if err := b.call("fork " + chat + "@" + entry); err != nil {
		return nil, err
	}
	b.forkedAt = append(b.forkedAt, chat+"@"+entry)
	return b.fork, b.forkErr
}

func (b *fakeBackend) MarkRead(bot, chat string, _ time.Time) (*client.ChatInfo, error) {
	b.mu.Lock()
	b.reads = append(b.reads, chat)
	b.mu.Unlock()
	return &client.ChatInfo{}, nil
}

func (b *fakeBackend) ExportFormat(bot, chat, format string, tools bool) (string, []byte, error) {
	name := "Espresso talk." + format
	if tools {
		name = "Espresso talk (tools)." + format
	}
	return name, []byte("# Espresso talk\n"), b.call("export " + chat)
}

func (b *fakeBackend) InlineImage(path string) ([]byte, string, error) {
	return b.image, ".png", b.call("image " + path)
}

func (b *fakeBackend) CreateShare(req client.ShareRequest) (*client.Share, error) {
	if err := b.call("share " + req.Chat + " " + strings.Join(req.Entries, ",")); err != nil {
		return nil, err
	}
	b.shareReq = append(b.shareReq, req)
	return &client.Share{ID: "s1", Path: "/s/s1", Title: "Espresso talk", Messages: len(req.Entries)}, nil
}

func (b *fakeBackend) Shares() ([]client.Share, error) { return b.shares, b.call("shares") }

func (b *fakeBackend) RevokeShare(id string) error {
	b.shares = nil
	return b.call("revoke " + id)
}

// level2 makes the fake server one of level 2 with shares on.
func (d *driver) level2() {
	d.send(infoMsg{info: &client.Info{API: 2, Shares: true}})
}

func userEntry(id, text string) sessions.Entry {
	return sessions.Entry{ID: id, Type: "message", Message: []byte(`{"role":"user","content":"` + text + `"}`)}
}

func assistantEntry(id, text string) sessions.Entry {
	return sessions.Entry{ID: id, Type: "message", Message: []byte(`{"role":"assistant","content":[{"type":"text","text":"` + text + `"}]}`)}
}

const svgAnswer = "Here:\\n\\n```svg\\n<svg width=\\\"240\\\" height=\\\"160\\\"><circle r=\\\"4\\\"/></svg>\\n```\\n\\nDone."

// openWith opens c1 with one question and the given answer text (JSON-escaped).
func (d *driver) openWith(answer string) {
	d.t.Helper()
	d.send(botsMsg{bots: d.be.bots, first: true})
	d.feed(`{"type":"history","seq":5,"epoch":"e1","running":false,"entries":[
		{"id":"1","type":"message","message":{"role":"user","content":"draw"}},
		{"id":"2","type":"message","message":{"role":"assistant","content":[{"type":"text","text":"` + answer + `"}],"stopReason":"stop"}}]}`)
}

func TestSVGBlockIsOneLineAndCtrlOShowsTheSource(t *testing.T) {
	d := newDriver(t, 100)
	d.openWith(svgAnswer)
	d.wantView("▣ SVG picture 240×160 (", "/save · /open · Ctrl-O source", "Done.")
	d.wantNotView("<circle")
	d.key("ctrl+o")
	d.wantView("▣ SVG picture 240×160", "<circle")
}

func TestSVGDetection(t *testing.T) {
	big := "<svg>" + strings.Repeat("<g/>", maxSVGElements+1) + "</svg>"
	for _, c := range []struct {
		name, lang, body string
		want             bool
	}{
		{"svg fence", "svg", `<svg viewBox="0 0 10 20"></svg>`, true},
		{"xml fence with prolog", "xml", "<?xml version=\"1.0\"?>\n<svg></svg>", true},
		{"no language", "", "  <svg></svg>\n", true},
		{"other xml", "xml", "<note/>", false},
		{"go code", "go", "<svg></svg>", false},
		{"doctype", "svg", `<!DOCTYPE svg [<!ENTITY a "b">]><svg></svg>`, false},
		{"entity", "svg", `<svg><!entity x "y"></svg>`, false},
		{"too many elements", "svg", big, false},
		{"too many uses", "svg", "<svg>" + strings.Repeat("<use/>", maxSVGUses+1) + "</svg>", false},
		{"too large", "svg", "<svg>" + strings.Repeat(" ", maxSVGBytes) + "</svg>", false},
	} {
		if got := isPicture(fenced{lang: c.lang, body: c.body}); got != c.want {
			t.Errorf("%s: picture = %v, want %v", c.name, got, c.want)
		}
	}
	if got := svgSize(`<svg xmlns="x" viewBox="0 0 10.4 20">`); got != "10×20" {
		t.Errorf("viewBox size = %q", got)
	}
	if got := svgSize(`<svg width="1e9" height="\x1b[31m">`); got != "" {
		t.Errorf("a size that is no number got out: %q", got)
	}
	// An open block (an answer being written) is not replaced.
	if md := "```svg\n<svg></svg>"; pictureMarkdown(md, false) != md {
		t.Error("an unclosed block was taken for a picture")
	}
}

func TestSaveWritesTheSVG(t *testing.T) {
	d := newDriver(t, 100)
	d.openWith(svgAnswer)
	dir := t.TempDir()
	t.Chdir(dir)
	d.command("/save")
	data, err := os.ReadFile(filepath.Join(dir, "picture-1.svg"))
	if err != nil || !strings.HasPrefix(string(data), "<svg width") {
		t.Fatalf("saved %q, %v", data, err)
	}
	d.wantView("Saved ./picture-1.svg")
	d.command("/save 1") // never over a file that is there
	d.wantView("not saved, ./picture-1.svg is there already")
	d.command("/save 2")
	d.wantView("This chat has one picture, number 1.")
}

func TestOpenConvertsAnSVGAndNeverOpensItRaw(t *testing.T) {
	d := newDriver(t, 100)
	d.openWith(svgAnswer)
	oldLook, oldView, oldConv := lookPath, startViewer, svgToPNG
	defer func() { lookPath, startViewer, svgToPNG = oldLook, oldView, oldConv }()
	var viewed, converted string
	startViewer = func(file string) error { viewed = file; return nil }
	svgToPNG = func(_, src, png string) error { converted = src; return nil }
	lookPath = func(string) (string, error) { return "", errors.New("not found") }
	d.command("/open")
	d.wantView("rsvg-convert", "/save")
	if viewed != "" {
		t.Fatalf("opened %q without a converter", viewed)
	}
	lookPath = func(string) (string, error) { return "/usr/bin/rsvg-convert", nil }
	d.command("/open")
	if !strings.HasSuffix(viewed, ".png") || !strings.HasPrefix(converted, "<svg") {
		t.Errorf("viewed %q, converted %q", viewed, converted)
	}
	d.m.shutdown()
	if _, err := os.Stat(filepath.Dir(viewed)); err == nil {
		t.Error("the picture directory survived the end")
	}
}

func TestToolPictureIsListedAndOpened(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.level2()
	d.be.image = []byte("\x89PNG")
	d.event(6, `{"type":"tool_execution_start","toolCallId":"t1","toolName":"draw","args":{}}`)
	d.event(7, `{"type":"tool_execution_end","toolCallId":"t1","toolName":"draw","result":{"content":[{"type":"text","text":"ok"}],"details":{"images":[{"path":"bots/b1/out/cat.svg","name":"cat\u001b[31m.svg"}]}}}`)
	d.wantView("▣ cat[31m.svg · /open")
	oldView := startViewer
	defer func() { startViewer = oldView }()
	var viewed string
	startViewer = func(file string) error { viewed = file; return nil }
	d.command("/open")
	if !d.be.called("image bots/b1/out/cat.svg") || !strings.HasSuffix(viewed, ".png") {
		t.Errorf("viewed %q (the extension must be the declared type's)", viewed)
	}
	d.m.shutdown()
}

func TestOldServerIsSaidSo(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.send(infoMsg{info: &client.Info{API: 1}})
	for _, line := range []string{"/edit", "/export"} {
		d.command(line)
		d.wantView("server is too old")
	}
	d.command("/share")
	d.wantView("makes no public links")
	if d.be.called("fork") || d.be.called("export") || d.be.called("share") || len(d.be.reads) > 0 {
		t.Errorf("an old server was asked: %v", d.be.calls)
	}
}

func TestEditBranchesAtTheLastMessage(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.level2()
	d.be.fork = &client.Fork{Chat: client.ChatInfo{Info: sessions.Info{ID: "c9"}, ForkedFrom: "c1"}, Text: "hello there",
		Attachments: []sessions.Attachment{{ID: "up7", Name: "cat.png", Kind: "image"}}}
	d.key("alt+e")
	if got := d.be.forkedAt; len(got) != 1 || got[0] != "c1@1" {
		t.Fatalf("forked at %v", got)
	}
	if d.be.called("messages") {
		t.Error("the history was loaded although the entry id was known")
	}
	if d.m.chatID != "c9" || d.m.ta.Value() != "hello there" {
		t.Fatalf("chat %q, composer %q", d.m.chatID, d.m.ta.Value())
	}
	d.wantView("[cat.png ✓]")
	d.feed(`{"type":"history","seq":0,"epoch":"e1","running":false,"chat":{"id":"c9","forked_from":"c1"},"entries":[]}`)
	d.wantView("Branched from Espresso talk")
	d.key("enter")
	sent := d.be.conn.prompts
	if len(sent) != 1 || sent[0].text != "hello there" || len(sent[0].atts) != 1 || sent[0].atts[0] != "up7" {
		t.Errorf("sent %+v", sent)
	}
}

func TestEditOfALiveMessageLoadsTheHistoryForItsID(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.level2()
	d.typeText("second question")
	d.key("enter")
	id := d.be.conn.prompts[0].id
	d.feed(`{"type":"ack","client_id":"` + id + `","disposition":"started"}`)
	d.event(6, `{"type":"agent_start"}`)
	d.event(7, `{"type":"message_start","client_id":"`+id+`","message":{"role":"user","content":"second question"}}`)
	d.event(8, `{"type":"message_end","message":{"role":"user","content":"second question"}}`)
	d.command("/edit")
	d.wantView(textWaitAnswer)
	d.event(9, `{"type":"agent_settled"}`)
	d.be.history = []sessions.Entry{userEntry("1", "hello there"), assistantEntry("2", "Hi"), userEntry("77", "second question")}
	d.be.fork = &client.Fork{Chat: client.ChatInfo{Info: sessions.Info{ID: "c9"}}, Text: "second question"}
	d.command("/edit")
	if got := d.be.forkedAt; len(got) != 1 || got[0] != "c1@77" {
		t.Fatalf("forked at %v", got)
	}
	if len(d.be.reads) == 0 {
		t.Error("the answer that arrived on screen was not marked read")
	}
}

func TestBusyForkIsTheUsualNotice(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.level2()
	d.be.forkErr = &client.Error{Status: 409, Code: "busy", Message: "a run is in flight"}
	d.command("/edit")
	d.wantView(textWaitAnswer)
	if d.m.chatID != "c1" {
		t.Error("left the chat")
	}
}

func TestSelectModeEditAndAskAgain(t *testing.T) {
	d := newDriver(t, 100)
	d.send(botsMsg{bots: d.be.bots, first: true})
	d.level2()
	d.feed(`{"type":"history","seq":5,"epoch":"e1","running":false,"entries":[
		{"id":"1","type":"message","message":{"role":"user","content":"first"}},
		{"id":"2","type":"message","message":{"role":"assistant","content":[{"type":"text","text":"one"}]}},
		{"id":"3","type":"message","message":{"role":"user","content":"second"}},
		{"id":"4","type":"message","message":{"role":"assistant","content":[{"type":"text","text":"two"}]}}]}`)
	d.be.fork = &client.Fork{Chat: client.ChatInfo{Info: sessions.Info{ID: "c9"}}, Text: "first"}
	d.key("ctrl+x")
	d.key("up")
	d.key("up") // the answer "one"
	d.wantView("r ask again")
	d.key("r") // an older answer: a branch at its question, sent at once
	if got := d.be.forkedAt; len(got) != 1 || got[0] != "c1@1" {
		t.Fatalf("forked at %v", got)
	}
	if d.m.chatID != "c9" || d.m.ta.Value() != "" {
		t.Fatalf("chat %q, composer %q", d.m.chatID, d.m.ta.Value())
	}
	d.feed(`{"type":"history","seq":0,"epoch":"e1","running":false,"entries":[]}`)
	if sent := d.be.conn.prompts; len(sent) != 1 || sent[0].text != "first" {
		t.Errorf("sent %+v", sent)
	}
}

func TestExportSavesUnderTheServersName(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.level2()
	dir := t.TempDir()
	t.Chdir(dir)
	d.command("/export --tools")
	if _, err := os.Stat(filepath.Join(dir, "Espresso talk (tools).md")); err != nil {
		t.Fatal(err)
	}
	d.wantView("Saved ./Espresso talk (tools).md")
	d.command("/export --html")
	if _, err := os.Stat(filepath.Join(dir, "Espresso talk.html")); err != nil {
		t.Fatal(err)
	}
}

func TestUnreadMarksAndReadOnOpen(t *testing.T) {
	d := newDriver(t, 120)
	d.be.bots[1].Unread = 2
	d.be.chats["b1"][1].Unread = true
	d.send(infoMsg{info: &client.Info{API: 2}})
	d.send(botsMsg{bots: d.be.bots, first: true})
	d.send(chatsMsg{bot: "b1", chats: d.be.chats["b1"]})
	d.wantView("Grace •2", " • tax questions")
	d.feed(`{"type":"history","seq":5,"epoch":"e1","running":false,"chat":{"id":"c1","unread":true},"entries":[]}`)
	if len(d.be.reads) != 1 || d.be.reads[0] != "c1" {
		t.Errorf("reads = %v", d.be.reads)
	}
	d.key("ctrl+k")
	d.wantView("• Grace", "• Ada / tax questions")
}

func TestUsageShowsTheCost(t *testing.T) {
	cost := 0.41
	info := &client.Info{}
	info.Usage.Requests, info.Limits.Requests = 212, 3000
	if got := budgetLine(info); strings.Contains(got, "$") {
		t.Errorf("a server that reports no cost got one: %q", got)
	}
	info.Usage.CostUSD, info.Limits.CostUSD = &cost, 5
	if got := budgetLine(info); got != "Today: 212 of 3000 requests · $0.41" {
		t.Errorf("budget line = %q", got)
	}
	if got := usageText(info); !strings.Contains(got, "$0.41 of $5.00") {
		t.Errorf("usage = %q", got)
	}
	cost = 6
	if got := budgetLine(info); !strings.Contains(got, "used up") {
		t.Errorf("over the money cap: %q", got)
	}
}

func TestSpeakReadsTheLastAnswerAndEscStops(t *testing.T) {
	d := newDriver(t, 100)
	out := filepath.Join(t.TempDir(), "said")
	script := filepath.Join(t.TempDir(), "speak.sh")
	// The fake engine writes what it was given, then "speaks" for a while.
	if err := os.WriteFile(script, []byte("#!/bin/sh\ncat > \"$1\"\nsleep 30\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	d.m.speaker = &speech.Speaker{Argv: []string{script, out}}
	d.openWith("**Hi!** See [the docs](https://example.org).\\n\\n```go\\nx := 1\\n```")
	d.command("/speak")
	var said string
	for i := 0; i < 200 && said == ""; i++ {
		time.Sleep(10 * time.Millisecond)
		data, _ := os.ReadFile(out)
		said = string(data)
	}
	if said != "Hi!\nSee the docs.\ncode block\n" {
		t.Fatalf("said %q", said)
	}
	d.key("esc")
	d.wantView("Stopped reading.")
	if d.m.speaker.Speaking() {
		t.Error("still speaking after Esc")
	}
	d.command("/speak on")
	if !d.m.autoSpeak {
		t.Error("/speak on did not switch it on")
	}
}

func TestShareTheLastAnswerAndRevoke(t *testing.T) {
	d := newDriver(t, 110)
	var out strings.Builder
	d.m.opts.Out, d.m.opts.URL = &out, "https://bots.example.org/"
	d.open()
	d.level2()
	// The answer went around a tool call: both its messages are shared,
	// the tool's result is not.
	d.be.history = []sessions.Entry{userEntry("0", "before"), assistantEntry("00", "x"), userEntry("1", "hello there"),
		assistantEntry("2", "Hi"), {ID: "5", Type: "message", Message: []byte(`{"role":"toolResult"}`)}, assistantEntry("6", "b")}
	d.command("/share --days 7 --photos")
	req := d.be.shareReq
	if len(req) != 1 || strings.Join(req[0].Entries, ",") != "1,2,6" || req[0].ExpiresDays != 7 || !req[0].Photos {
		t.Fatalf("share request %+v", req)
	}
	d.wantView("https://bots.example.org/s/s1", textShareWarning)
	if !strings.Contains(out.String(), "\x1b]52;c;") {
		t.Error("the link was not copied")
	}
	d.command("/share chat")
	if req := d.be.shareReq; len(req) != 2 || len(req[1].Entries) != 0 {
		t.Fatalf("whole-chat request %+v", req)
	}
	d.be.shares = []client.Share{{ID: "s1", Path: "/s/s1", Title: "Espresso talk", Messages: 3}}
	d.command("/shares")
	d.wantView("Shared links", "Espresso talk", "3 messages")
	d.key("d")
	d.wantView("Revoke the link to Espresso talk?")
	d.key("y")
	if !d.be.called("revoke s1") {
		t.Errorf("calls: %v", d.be.calls)
	}
	d.wantView("Nothing is shared")
}

func TestShareNeedsTheServerToAllowIt(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.send(infoMsg{info: &client.Info{API: 2}})
	d.command("/shares")
	d.wantView("makes no public links")
	if d.be.called("shares") {
		t.Error("asked anyway")
	}
}

func TestSelectModeSharesAndReadsTheChosenAnswer(t *testing.T) {
	d := newDriver(t, 110)
	said := filepath.Join(t.TempDir(), "said")
	script := filepath.Join(t.TempDir(), "speak.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ncat > \"$1\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	d.m.speaker = &speech.Speaker{Argv: []string{script, said}}
	d.m.opts.URL = "https://bots.example.org"
	d.send(botsMsg{bots: d.be.bots, first: true})
	d.level2()
	d.feed(`{"type":"history","seq":5,"epoch":"e1","running":false,"entries":[
		{"id":"1","type":"message","message":{"role":"user","content":"first"}},
		{"id":"2","type":"message","message":{"role":"assistant","content":[{"type":"text","text":"Answer one."}]}},
		{"id":"3","type":"message","message":{"role":"user","content":"second"}},
		{"id":"4","type":"message","message":{"role":"assistant","content":[{"type":"text","text":"two"}]}}]}`)
	d.be.history = []sessions.Entry{userEntry("1", "first"), assistantEntry("2", "Answer one."), userEntry("3", "second"), assistantEntry("4", "two")}
	d.key("ctrl+x")
	d.key("up")
	d.key("up") // "Answer one."
	d.key("s")
	if req := d.be.shareReq; len(req) != 1 || strings.Join(req[0].Entries, ",") != "1,2" {
		t.Fatalf("share request %+v", req)
	}
	d.wantView("https://bots.example.org/s/s1")
	d.key("ctrl+x")
	for range 3 { // the share's line is not a unit; up from "two": second, Answer one.
		d.key("up")
	}
	d.wantView("e edit in a branch") // on "first"
	d.key("down")
	d.key("v")
	d.m.speaker.Wait()
	if data, _ := os.ReadFile(said); string(data) != "Answer one.\n" {
		t.Errorf("said %q", data)
	}
}

func TestSpeakWithoutAnEngineSaysWhatToInstall(t *testing.T) {
	d := newDriver(t, 100)
	t.Setenv("PATH", t.TempDir())
	d.open()
	d.command("/speak on")
	d.command("/speak")
	d.wantView("espeak-ng", "speak_command")
	if d.m.autoSpeak {
		t.Error("reading every answer stayed on without an engine")
	}
}
