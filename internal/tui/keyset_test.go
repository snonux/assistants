package tui

import (
	"strings"
	"sync"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func modalDriver(t *testing.T, keys string) *driver {
	t.Helper()
	d := newDriver(t, 80)
	d.m.setKeys(keys)
	d.open()
	return d
}

func (d *driver) esc() { d.key("esc") }

func TestViStartsInInsertAndEscLeavesItWithoutStoppingTheRun(t *testing.T) {
	d := modalDriver(t, "vi")
	d.wantView("INSERT")
	d.event(6, `{"type":"agent_start"}`)
	d.typeText("hello")
	d.esc()
	d.wantView("NORMAL")
	if d.be.conn.abortCount() != 0 {
		t.Error("the first Esc only leaves insert mode")
	}
	d.esc() // normal mode: Esc keeps its old meaning
	if !waitFor(func() bool { return d.be.conn.abortCount() == 1 }) {
		t.Error("Esc in normal mode stops the run")
	}
}

func TestViEditsTheComposerAndEnterSendsFromNormalMode(t *testing.T) {
	d := modalDriver(t, "vi")
	d.typeText("hello world")
	d.esc()
	d.typeText("bdw") // back one word, delete it
	if got := d.m.ta.Value(); got != "hello " {
		t.Fatalf("composer = %q", got)
	}
	d.typeText("ix") // insert mode types through the textarea
	d.wantView("INSERT")
	d.esc()
	d.typeText("u")
	d.key("enter")
	if got := d.be.conn.prompts; len(got) != 1 || got[0].text != "hello" {
		t.Fatalf("prompts = %+v", got)
	}
	d.wantView("INSERT") // back to insert mode after a send
	if d.m.ta.Value() != "" || d.m.keys.st.String() != "" {
		t.Error("the composer is empty after the send")
	}
}

func TestHelixSelectsAndDeletes(t *testing.T) {
	d := modalDriver(t, "helix")
	d.wantView("INS")
	d.typeText("one two three")
	d.esc()
	d.wantView("NOR")
	d.typeText("bd")
	if got := d.m.ta.Value(); got != "one two " {
		t.Errorf("composer = %q", got)
	}
	d.typeText("v")
	d.wantView("SEL")
}

type lockedBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

// A yank fills the core's register and, through OSC 52, the clipboard.
func TestModalRegisterGoesToTheClipboardWhenPossible(t *testing.T) {
	t.Setenv("TMUX", "")
	d := modalDriver(t, "vi")
	out := &lockedBuf{}
	d.m.opts.Out = out
	d.typeText("abc")
	d.esc()
	d.typeText("yl")
	if string(d.m.keys.st.Register) != "c" {
		t.Errorf("register %q", string(d.m.keys.st.Register))
	}
	if !waitFor(func() bool { return strings.Contains(out.String(), "\x1b]52;c;Yw==") }) { // "c"
		t.Errorf("clipboard sequence missing: %q", out.String())
	}
}

func TestKeysCommandSwitchesAtRunTime(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.wantNotView("INSERT", "INS")
	d.typeText("/keys vi")
	d.key("enter")
	d.wantView("INSERT")
	d.typeText("/keys")
	d.key("enter")
	d.wantView("Editor keys", "editor keys: vi", "✓ vi") // the list of them, the one in use marked
	d.key("esc")
	d.typeText("/keys standard")
	d.key("enter")
	d.wantNotView("INSERT")
	d.typeText("/keys nonsense")
	d.key("enter")
	d.wantView("usage: /keys")
}

func TestModalChordsStayGlobalAndQuestionMarkWorksWhenEmpty(t *testing.T) {
	d := modalDriver(t, "vi")
	d.esc()
	d.key("?") // empty composer: the help screen as before
	if d.m.mode != modeHelp {
		t.Error("? opens help with an empty composer")
	}
	d.key("x")
	d.typeText("ihi")
	d.esc()
	d.key("ctrl+o") // a chord is global even in normal mode
	if !d.m.showTools {
		t.Error("Ctrl-O toggles tool output in normal mode")
	}
	d.key("?") // composer has text: the vi core gets it, nothing opens
	if d.m.mode == modeHelp {
		t.Error("? must not open help over text")
	}
}

func TestViUAliasRedoes(t *testing.T) {
	d := modalDriver(t, "vi")
	d.typeText("abc")
	d.esc()
	d.typeText("xu")
	if d.m.ta.Value() != "abc" {
		t.Fatalf("after undo: %q", d.m.ta.Value())
	}
	d.typeText("U")
	if d.m.ta.Value() != "ab" {
		t.Errorf("after redo: %q", d.m.ta.Value())
	}
}

func TestSlashPopupKeepsEscInInsertMode(t *testing.T) {
	d := modalDriver(t, "vi")
	d.typeText("/ne")
	if len(d.m.popup) == 0 {
		t.Fatal("popup expected")
	}
	d.esc()
	if len(d.m.popup) != 0 {
		t.Error("Esc closes the popup first")
	}
	d.wantView("INSERT") // still insert mode
}

func TestEditCommandRunsTheEditorAndNormalModeSeesTheResult(t *testing.T) {
	d := modalDriver(t, "vi")
	d.typeText("draft")
	d.esc()
	d.send(editorDoneMsg{text: "from the editor"})
	if d.m.ta.Value() != "from the editor" || d.m.keys.st.String() != "from the editor" {
		t.Errorf("composer %q core %q", d.m.ta.Value(), d.m.keys.st.String())
	}
	d.typeText("0dw")
	if d.m.ta.Value() != "the editor" {
		t.Errorf("edit after the editor: %q", d.m.ta.Value())
	}
}

func TestModalViewShowsCursorAndSelection(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	d := modalDriver(t, "vi")
	d.typeText("ab")
	d.esc()
	d.typeText("v")
	v := d.view()
	if !strings.Contains(v, "VISUAL") || !strings.Contains(v, "ab") {
		t.Errorf("view:\n%s", v)
	}
}

// Fast typing and pasted commands reach the model as one multi-rune
// message; in normal mode each rune is a key.
func TestNormalModeTakesBatchedRunes(t *testing.T) {
	d := modalDriver(t, "vi")
	d.typeText("hello big world")
	d.esc()
	d.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("bdw")})
	if got := d.m.ta.Value(); got != "hello big " {
		t.Errorf("composer = %q", got)
	}
}

// In insert mode an IME commit (several runes) is typed as is.
func TestInsertModeKeepsMultiRuneInput(t *testing.T) {
	d := modalDriver(t, "vi")
	d.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("日本語")})
	if d.m.ta.Value() != "日本語" {
		t.Errorf("composer = %q", d.m.ta.Value())
	}
}
