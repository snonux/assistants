package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Found against a real server: it closes the stream ("deleted") before
// it answers the DELETE of /clear. The chat must not be taken for one
// deleted elsewhere, or the undo is lost.
func TestClearKeepsUndoWhenTheStreamClosesFirst(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	cmd := d.m.clearChat() // the request is in flight
	d.send(recMsg{gen: d.m.gen, rec: rec(t, `{"type":"closed","reason":"deleted"}`), err: errClosed})
	d.wantNotView(textChatDeleted)
	d.run(cmd) // the request returns
	d.wantView(textCleared, "/undo")
	d.key("ctrl+z")
	if len(d.be.restored) != 1 || d.m.chatID != "c1" {
		t.Errorf("restored = %v, chat %q", d.be.restored, d.m.chatID)
	}
}

// The same from the switcher's Ctrl-D on the open chat: the undo must
// reopen the chat, not only put it back into the list.
func TestDeleteOpenChatKeepsUndoWhenTheStreamClosesFirst(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	cmd := d.m.deleteChat("b1", "c1")
	d.send(recMsg{gen: d.m.gen, rec: rec(t, `{"type":"closed","reason":"deleted"}`), err: errClosed})
	d.run(cmd)
	if d.m.undo == nil || d.m.undo.listOnly || d.m.deleting != "" {
		t.Fatalf("undo = %+v, deleting %q", d.m.undo, d.m.deleting)
	}
	d.key("ctrl+z")
	if d.m.chatID != "c1" {
		t.Errorf("chat %q", d.m.chatID)
	}
}

// A chat deleted by another client still falls back to a draft.
func TestForeignDeleteStillFallsBack(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.send(recMsg{gen: d.m.gen, rec: rec(t, `{"type":"closed","reason":"deleted"}`), err: errClosed})
	d.wantView(textChatDeleted)
}

// A sentence too long for the side panel wraps with every row
// indented; "requests" once landed in column 0.
func TestBudgetRowsStayInsideThePanel(t *testing.T) {
	d := newDriver(t, 120)
	d.m.info = usage(3000, 3000, 0, 0) // used up: a sentence
	rows := d.m.budgetRows(budgetLine(d.m.info))
	if len(rows) < 2 {
		t.Fatalf("rows = %q", rows)
	}
	for _, row := range rows {
		if plain := ansi.Strip(row); !strings.HasPrefix(plain, " ") || lipgloss.Width(plain) > sidebarWidth-1 {
			t.Errorf("row %q", plain)
		}
	}
}

// The block still streaming has the margin of the finished Markdown.
func TestStreamingTailIsIndentedLikeTheRest(t *testing.T) {
	got := indentTail("one\ntwo words that wrap", 12)
	for _, line := range strings.Split(got, "\n") {
		if !strings.HasPrefix(line, tailMargin) || lipgloss.Width(line) > 11 {
			t.Errorf("line %q in %q", line, got)
		}
	}
}

// The cursor row of a picker keeps its label in the column of the others.
func TestPickerRowsAlign(t *testing.T) {
	d := newDriver(t, 80)
	it := pickItem{label: "gemma"}
	sel, plain := ansi.Strip(d.m.pickRow(it, true)), ansi.Strip(d.m.pickRow(it, false))
	if strings.Index(sel, "gemma") != strings.Index(plain, "gemma") {
		t.Errorf("selected %q, other %q", sel, plain)
	}
}

// Two messages queued during a run are read one after the other, each
// with its own answer. On screen the second moves below the answer to
// the first when the server delivers it, where the history shows it
// after a restart; it once stayed above that answer.
func TestQueuedMessageMovesBelowTheAnswersBeforeIt(t *testing.T) {
	tr := NewTranscript()
	tr.AddLocalUser("c1", "first", nil)
	tr.Items = append(tr.Items, Item{Kind: KindAssistant, Text: "long answer", Done: true})
	tr.AddLocalUser("c2", "alpha", nil)
	tr.AddLocalUser("c3", "beta", nil)
	tr.userEcho(message{Role: "user"}, "c2") // nothing after it yet: stays
	tr.messageStart(message{Role: "assistant"}, "")
	tr.Items[tr.cur].Text = "answer to alpha"
	open := tr.cur
	tr.userEcho(message{Role: "user"}, "c3")
	var got []string
	for _, it := range tr.Items {
		got = append(got, it.Text)
	}
	if want := "first|long answer|alpha|answer to alpha|beta"; strings.Join(got, "|") != want {
		t.Errorf("order = %v, want %s", got, want)
	}
	if tr.cur != open-1 || tr.Items[tr.cur].Text != "answer to alpha" {
		t.Errorf("the open answer is item %d", tr.cur)
	}
}

// The frame is always as tall as the screen: a switcher list that got
// shorter while its filter was typed left blank rows at the foot.
func TestFrameKeepsItsHeightWhenAnOverlayShrinks(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	want := d.m.height
	d.key("ctrl+k")
	if got := lipgloss.Height(d.view()); got != want {
		t.Fatalf("switcher open: %d rows, want %d", got, want)
	}
	d.typeText("zzzz") // nothing fits: the list is empty now
	if got := lipgloss.Height(d.view()); got != want {
		t.Errorf("filtered: %d rows, want %d", got, want)
	}
	d.key("esc")
	d.key("alt+m")
	d.typeText("zzzz")
	if got := lipgloss.Height(d.view()); got != want {
		t.Errorf("model picker filtered: %d rows, want %d", got, want)
	}
}

// Characters typed fast arrive as one key message, which Bubble Tea
// names by its text: the word "delete" was the Delete key to the text
// box and vanished; "end" scrolled, "esc" stopped the run.
func TestAWordThatNamesAKeyIsTypedAsText(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	for _, word := range []string{"delete", " me ", "end", "home", "esc", "enter", "tab", "up"} {
		d.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(word)})
	}
	if got := d.m.ta.Value(); got != "delete me endhomeescentertabup" {
		t.Errorf("composer = %q", got)
	}
	// The search box and the other one-line inputs, too.
	d.m.ta.SetValue("")
	d.key("ctrl+k")
	d.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("delete")})
	d.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("end")})
	if got := d.m.input.Value(); got != "deleteend" {
		t.Errorf("switcher filter = %q", got)
	}
}

// In normal mode a burst is still a sequence of keys: "dd" deletes.
func TestABurstInNormalModeIsKeys(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.command("/keys vi")
	d.typeText("some text")
	d.esc()
	d.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("dd")})
	if got := d.m.ta.Value(); got != "" {
		t.Errorf("composer = %q", got)
	}
}

// On an 80x24 terminal the help is wrapped, not cut off at the edge,
// and what does not fit is reached by scrolling.
func TestHelpWrapsAndScrollsOnASmallScreen(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	d.key("?")
	if got := lipgloss.Height(d.view()); got != 24 {
		t.Fatalf("the frame has %d rows", got)
	}
	for _, line := range strings.Split(d.view(), "\n") {
		if lipgloss.Width(line) > 80 {
			t.Errorf("a line is wider than the screen: %q", ansi.Strip(line))
		}
	}
	d.wantView("for the rest")
	d.wantNotView("Ctrl-C twice quits")
	// As many pages as the help has grown to; its end is reached.
	for i := 0; i < 5 && !strings.Contains(d.view(), "Ctrl-C twice quits"); i++ {
		d.key("pgdown")
	}
	d.wantView("Ctrl-C twice quits")
	d.key("x")
	if d.m.mode != modeChat {
		t.Error("any other key closes the help")
	}
}
