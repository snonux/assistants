package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/sessions"
)

// What a hands-on run against a real server found: each test here is
// one of its defects.

func branchOf(id string) *client.Fork {
	return &client.Fork{Chat: client.ChatInfo{Info: sessions.Info{ID: id}, ForkedFrom: "c1"}, Text: "hello there",
		Attachments: []sessions.Attachment{{ID: "up7", Name: "cat.png", Kind: "image"}}}
}

// The server takes a second over a fork: Up pressed twice in that
// time made two branches.
func TestSecondEditWhileForkingMakesOneBranch(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.level2()
	d.be.fork = branchOf("c9")
	first := d.m.editLast() // the request is on its way…
	d.wantView(textBranching)
	second := d.m.editLast() // …and Up is pressed again
	d.run(first)
	d.run(second)
	if got := d.be.forkedAt; len(got) != 1 {
		t.Fatalf("forked %d times: %v", len(got), got)
	}
	if d.m.chatID != "c9" || d.m.branching {
		t.Errorf("chat %q, branching %v", d.m.chatID, d.m.branching)
	}
}

func TestFailedForkLetsTheNextEditAsk(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.level2()
	d.be.fork, d.be.forkErr = nil, errors.New("boom")
	d.key("alt+e")
	d.wantView("branch: boom")
	d.be.fork, d.be.forkErr = branchOf("c9"), nil
	d.key("alt+e")
	if d.m.chatID != "c9" {
		t.Errorf("the second edit did not branch: chat %q, calls %v", d.m.chatID, d.be.calls)
	}
}

// The files of an edited message went along into whatever chat was
// opened next, and out with the next message written there.
func TestBranchFilesStayWithTheBranch(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.level2()
	d.be.fork = branchOf("c9")
	d.key("alt+e")
	d.wantView("[cat.png ✓]")
	d.key("ctrl+n")
	d.wantNotView("cat.png")
	d.typeText("something else")
	d.key("enter")
	if sent := d.be.conn; sent != nil && len(sent.prompts) > 0 && len(sent.prompts[0].atts) > 0 {
		t.Errorf("the branch's file went with another chat's message: %+v", sent.prompts)
	}
	d.run(d.m.openChat("b1", "c9"))
	d.wantView("[cat.png ✓]")
	if len(d.m.parked) != 0 {
		t.Errorf("still parked: %v", d.m.parked)
	}
}

// A file the user attached is not a branch's: it travels to the chat
// that is opened next, as it always did.
func TestAttachedFileStillTravels(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.m.atts = append(d.m.atts, &attachment{name: "notes.txt", id: "up1", state: attReady})
	d.key("ctrl+n")
	d.wantView("[notes.txt ✓]")
}

// /usage with the cost is wider than 80 columns: the reset time was
// cut off the status line.
func TestLongNoticeIsShownWhole(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	cost := 0.0003
	info := &client.Info{API: 2, ResetsAt: time.Unix(90000, 0)}
	info.Usage.Requests, info.Limits.Requests = 469, 3000
	info.Usage.Tokens, info.Limits.Tokens = 2_800_000, 30_000_000
	info.Usage.CostUSD, info.Limits.CostUSD = &cost, 5
	d.send(infoMsg{info: info})
	if w := len([]rune(usageText(info))); w <= 78 {
		t.Fatalf("the text fits (%d): the test tests nothing", w)
	}
	d.command("/usage")
	d.wantView("$0.0003 of $5.00", info.ResetsAt.Local().Format("15:04")+".")
	if d.m.notify != "" {
		t.Errorf("also in the status line, cut: %q", d.m.notify)
	}
	// A short one stays where it was, in the status line.
	d.command("/share bogus")
	if d.m.notify == "" {
		t.Error("a short notice left the status line")
	}
}

func TestHelpWrapsAtSpacesWithAHangingIndent(t *testing.T) {
	got := wrapHanging("/share [chat] [--days N] [--photos]: a public link", 30)
	want := []string{"/share [chat] [--days N]", "  [--photos]: a public link"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got %q", got)
	}
	if got := wrapHanging("  as the message box: Enter breaks", 22); strings.Join(got, "|") != "  as the message box:|    Enter breaks" {
		t.Errorf("indented line: %q", got)
	}
	d := newDriver(t, 80)
	d.open()
	d.key("?")
	for _, row := range d.m.helpRows() {
		if strings.HasSuffix(row, "[--") || strings.HasSuffix(row, "-") {
			t.Errorf("a row ends inside a word: %q", row)
		}
		if len([]rune(row)) > 79 {
			t.Errorf("a row is too wide: %q", row)
		}
	}
}

// The link was the end of the row and cut off; on 80 columns a long
// title left nothing of it.
func TestSharesListShowsTheChosenLinkWhole(t *testing.T) {
	d := newDriver(t, 80)
	d.m.opts.URL = "https://bots.example.org"
	d.open()
	d.level2()
	until := time.Unix(200000, 0)
	d.be.shares = []client.Share{
		{ID: "a", Path: "/s/8947f776f43aba6c9e1ddf008e32140d", Title: "Draw a red circle on a white background as an SVG picture", Messages: 2, Expires: &until},
		{ID: "b", Path: "/s/6bba2943455b6a445f047c3822a5eab1", Title: "Draw a red circle on a white background as an SVG picture", Messages: 2},
	}
	d.command("/shares")
	d.wantView("https://bots.example.org/s/8947f776f43aba6c9e1ddf008e32140d", "2 messages · until ")
	d.wantNotView("6bba2943455b6a445f047c3822a5eab1")
	d.key("down")
	d.wantView("https://bots.example.org/s/6bba2943455b6a445f047c3822a5eab1")
}

func TestSaveSaysThatTheFileIsThere(t *testing.T) {
	dir := t.TempDir()
	if _, err := saveNew(dir, "a.md", []byte("x")); err != nil {
		t.Fatal(err)
	}
	_, err := saveNew(dir, "a.md", []byte("y"))
	if err == nil || !strings.Contains(err.Error(), "a.md is there already") {
		t.Errorf("err = %v", err)
	}
}
