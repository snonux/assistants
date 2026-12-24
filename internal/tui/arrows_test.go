package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// longChat opens a chat that does not fit on the screen, at its end.
func longChat(t *testing.T) *driver {
	d := newDriver(t, 100)
	d.level2()
	d.openWith(strings.Repeat("line\\n\\n", 80))
	if !d.m.vp.AtBottom() || d.m.vp.YOffset < 40 {
		t.Fatalf("the chat is not long enough: offset %d", d.m.vp.YOffset)
	}
	return d
}

func TestArrowsScrollAFewLinesAndNeverBranch(t *testing.T) {
	d := longChat(t)
	end := d.m.vp.YOffset
	d.key("up")
	d.key("up")
	if got := end - d.m.vp.YOffset; got != 2*arrowLines {
		t.Errorf("Up twice scrolled %d lines", got)
	}
	d.key("down")
	if got := end - d.m.vp.YOffset; got != arrowLines {
		t.Errorf("%d lines from the end after Down", got)
	}
	d.key("pgup")
	if got := end - arrowLines - d.m.vp.YOffset; got <= arrowLines {
		t.Errorf("PgUp moved %d lines, no more than an arrow", got)
	}
	if d.be.called("fork") || d.m.chatID != "c1" {
		t.Errorf("an arrow opened a branch: %v", d.be.calls)
	}
}

func TestArrowsMoveInAMessageFirst(t *testing.T) {
	d := longChat(t)
	end := d.m.vp.YOffset
	d.typeText("one")
	d.key("up") // one line: nowhere to go in it
	if d.m.vp.YOffset != end-arrowLines {
		t.Error("Up did not scroll with one line in the box")
	}
	d.key("down")
	d.m.setComposer("one\ntwo") // the cursor is on the second line
	d.m.layout()                // the box is higher now, the view stays at the end
	at := d.m.vp.YOffset
	d.key("up")
	if d.m.vp.YOffset != at || d.m.ta.Line() != 0 {
		t.Errorf("Up should move the cursor: line %d, offset %d, was %d", d.m.ta.Line(), d.m.vp.YOffset, at)
	}
	d.key("up")
	if d.m.vp.YOffset != at-arrowLines {
		t.Error("from the first line on Up scrolls")
	}
}

func TestArrowsScrollInNormalMode(t *testing.T) {
	d := longChat(t)
	d.command("/keys vi")
	d.key("esc")
	if !d.m.modalNormal() {
		t.Fatal("not in normal mode")
	}
	at := d.m.vp.YOffset
	d.key("up")
	if d.m.vp.YOffset != at-arrowLines {
		t.Errorf("offset %d, was %d", d.m.vp.YOffset, at)
	}
}

func TestTheEndStaysInViewWhenTheScreenGetsLower(t *testing.T) {
	d := longChat(t)
	d.send(tea.WindowSizeMsg{Width: d.m.width, Height: 12})
	if !d.m.vp.AtBottom() {
		t.Error("a smaller window left the end of the chat")
	}
	d.send(tea.WindowSizeMsg{Width: d.m.width, Height: 40})
	d.key("up")
	d.send(tea.WindowSizeMsg{Width: d.m.width, Height: 12})
	if d.m.vp.AtBottom() {
		t.Error("someone reading older lines was taken to the end")
	}
}
