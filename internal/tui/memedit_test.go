package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/snonux/assistants/internal/client"
)

// The memory editor (memedit.go) with the fake backend.

const familyText = "# family\n\nAnna is the sister.\n"

// openFamily opens memory/family.md in the editor with a key set.
func openFamily(t *testing.T, keys string) *driver {
	t.Helper()
	d := memoryDriver(t)
	if keys != "standard" {
		d.command("/keys " + keys)
	}
	d.command("/mem")
	d.key("down") // the index, then family.md
	d.key("enter")
	if d.m.mem == nil || d.m.mem.name != "memory/family.md" {
		t.Fatalf("the editor is not open (mode %v)", d.m.mode)
	}
	return d
}

func TestMemEditorTypesLinesAndSavesWithTheVersion(t *testing.T) {
	d := openFamily(t, "standard")
	d.wantView("What Ada remembers · memory/family.md", "Anna is the sister.", "Ctrl-S saves", "Enter is a line break")
	if got := lipgloss.Height(d.view()); got != d.m.height {
		t.Errorf("the editor fills the screen: %d rows of %d", got, d.m.height)
	}
	d.typeText("Ben")
	d.key("enter") // a line break, never a message
	d.wantView("modified")
	if got := d.m.mem.ta.Value(); got != "Ben\n"+familyText {
		t.Fatalf("text = %q", got)
	}
	d.key("ctrl+s")
	if d.be.memory["memory/family.md"] != "Ben\n"+familyText || !d.be.called("put-memory memory/family.md if=v"+familyText) {
		t.Errorf("saved %q, calls %v", d.be.memory["memory/family.md"], d.be.calls)
	}
	d.wantView("Saved")
	d.wantNotView("modified")
	if d.be.conn != nil && d.be.conn.promptCount() != 0 {
		t.Error("the editor sent a message to the bot")
	}
	d.key("ctrl+s")
	d.wantView("no changes")
	d.key("esc") // nothing unsaved: back to the list
	if d.m.mem != nil || d.m.mode != modePicker {
		t.Errorf("open %v, mode %v", d.m.mem != nil, d.m.mode)
	}
	d.wantView("What Ada remembers", "family.md")
}

func TestMemEditorLeavesTheComposerAlone(t *testing.T) {
	d := memoryDriver(t)
	d.typeText("a half-written message")
	draft := d.m.ta.Value()
	d.m.ta.SetValue("/mem family")
	d.m.popup = nil
	d.key("enter")
	d.typeText("xyz")
	d.key("ctrl+s")
	d.key("esc")
	d.key("esc")
	if got := d.m.ta.Value(); got != "" && got != draft {
		t.Errorf("the composer holds %q", got)
	}
	if strings.Contains(d.m.ta.Value(), "xyz") {
		t.Error("the editor typed into the composer")
	}
}

func TestMemEditorAsksBeforeUnsavedTextIsDropped(t *testing.T) {
	d := openFamily(t, "standard")
	d.typeText("x")
	d.key("esc")
	d.wantView("Drop the changes to memory/family.md?")
	d.key("n")
	if d.m.mem == nil || d.m.mem.ta.Value() != "x"+familyText {
		t.Fatal("any other key keeps editing, and is not typed")
	}
	d.key("esc")
	d.key("y")
	if d.m.mem != nil || d.be.memory["memory/family.md"] != familyText {
		t.Errorf("closed without saving: open %v, file %q", d.m.mem != nil, d.be.memory["memory/family.md"])
	}
}

func TestMemEditorConflictKeepsBothTextsAndSavesAgain(t *testing.T) {
	d := openFamily(t, "standard")
	d.typeText("mine ")
	d.be.memory["memory/family.md"] = "# family\n\nThe bot wrote this.\n" // meanwhile
	d.key("ctrl+s")
	d.wantView(textMemChanged, "The bot wrote this.", "mine # family", "Ada (or another window) wrote to it meanwhile")
	if d.be.memory["memory/family.md"] != "# family\n\nThe bot wrote this.\n" {
		t.Fatal("a refused save wrote nothing")
	}
	d.key("ctrl+s") // again: replaces the text shown
	if d.be.memory["memory/family.md"] != "mine "+familyText {
		t.Errorf("saved %q", d.be.memory["memory/family.md"])
	}
	if !d.be.called("put-memory memory/family.md if=v# family\n\nThe bot wrote this.\n") {
		t.Errorf("the second save names the version shown: %v", d.be.calls)
	}
	d.wantNotView(textMemChanged)
	d.wantView("Saved")
}

func TestMemEditorConflictCanTakeTheBotsText(t *testing.T) {
	d := openFamily(t, "standard")
	d.typeText("mine ")
	d.be.memory["memory/family.md"] = "theirs\n"
	d.key("ctrl+s")
	d.key("ctrl+t")
	if got := d.m.mem.ta.Value(); got != "theirs\n" {
		t.Errorf("text = %q", got)
	}
}

func TestMemEditorConflictWithADeletedFile(t *testing.T) {
	d := openFamily(t, "standard")
	d.typeText("mine ")
	delete(d.be.memory, "memory/family.md")
	d.be.memory["memory/x.md"] = "x"
	d.be.conflict = true
	d.key("ctrl+s")
	d.wantView(textMemDeleted, "Ctrl-S writes it as a new file")
	d.be.conflict = false
	d.key("ctrl+s")
	if d.be.memory["memory/family.md"] != "mine "+familyText || !d.be.called("put-memory memory/family.md if="+client.NewMemoryFile) {
		t.Errorf("saved %q, calls %v", d.be.memory["memory/family.md"], d.be.calls)
	}
}

func TestMemEditorViKeys(t *testing.T) {
	d := openFamily(t, "vi")
	d.wantView("NORMAL", "Esc in normal mode")
	d.typeText("dd") // the first line goes
	if got := d.m.mem.ta.Value(); got != "\nAnna is the sister.\n" {
		t.Fatalf("after dd: %q", got)
	}
	d.typeText("iBen")
	d.wantView("INSERT")
	d.key("enter") // insert mode: a line break
	d.key("esc")
	d.wantView("NORMAL", "modified")
	if got := d.m.mem.ta.Value(); got != "Ben\n\nAnna is the sister.\n" {
		t.Fatalf("after insert: %q", got)
	}
	before := d.m.mem.keys.st.Cursor
	d.key("enter") // normal mode: down a line, no text
	if d.m.mem.ta.Value() != "Ben\n\nAnna is the sister.\n" || d.m.mem.keys.st.Cursor == before {
		t.Errorf("Enter in normal mode: %q, cursor %d", d.m.mem.ta.Value(), d.m.mem.keys.st.Cursor)
	}
	d.typeText("u") // undo is the core's own
	d.key("ctrl+s")
	if got := d.be.memory["memory/family.md"]; got != d.m.mem.ta.Value() {
		t.Errorf("saved %q, editor %q", got, d.m.mem.ta.Value())
	}
	d.key("esc") // normal mode, saved: closes
	if d.m.mem != nil {
		t.Error("Esc in normal mode closes")
	}
	if d.m.keys.st.String() != d.m.ta.Value() {
		t.Error("the composer's own modal state is as it was")
	}
}

func TestMemEditorHelixKeys(t *testing.T) {
	d := openFamily(t, "helix")
	d.wantView("NOR")
	d.typeText("xd") // select the line, delete it
	if got := d.m.mem.ta.Value(); got != "\nAnna is the sister.\n" {
		t.Fatalf("after xd: %q", got)
	}
	d.typeText("iBen")
	d.wantView("INS")
	d.key("esc")
	d.key("ctrl+s")
	if got := d.be.memory["memory/family.md"]; got != "Ben\nAnna is the sister.\n" {
		t.Errorf("saved %q", got)
	}
}

func TestMemEditorHandsTheTextToTheExternalEditorAndBack(t *testing.T) {
	d := openFamily(t, "vi")
	d.fakeEditor(func(old string) string { return old + "Ben is the brother.\n" })
	d.key("ctrl+e")
	if d.m.mem == nil || d.m.mem.ta.Value() != familyText+"Ben is the brother.\n" {
		t.Fatalf("the text did not come back into the editor: %q", d.m.mem.ta.Value())
	}
	if d.be.memory["memory/family.md"] != familyText {
		t.Error("$EDITOR must not save to the server by itself")
	}
	d.wantView("Back from the editor", "modified", "Ben is the brother.")
	d.key("ctrl+s")
	if d.be.memory["memory/family.md"] != familyText+"Ben is the brother.\n" {
		t.Errorf("saved %q", d.be.memory["memory/family.md"])
	}
}

func TestMemEditorOpensAnIndexThatDoesNotExistYet(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.command("/mem")
	d.key("enter")
	d.typeText("# Index")
	d.key("ctrl+s")
	if d.be.memory[client.MemoryIndex] != "# Index" || !d.be.called("put-memory MEMORY.md if="+client.NewMemoryFile) {
		t.Errorf("saved %q, calls %v", d.be.memory[client.MemoryIndex], d.be.calls)
	}
	d.wantView("The index:", "of 16 KB")
}

// Found live: "Ohello vi" typed fast arrives as bursts. The first
// ("Ohello") is fed to the core rune by rune and changes the mode on
// its way; the box's cursor must follow, or what is typed next lands
// at the end of the file.
func TestMemEditorBurstAcrossAModeChangeKeepsTheCursor(t *testing.T) {
	d := openFamily(t, "vi")
	d.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("Ohello")})
	d.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(" vi")})
	d.key("enter")
	d.typeText("second")
	d.key("esc")
	if got, want := d.m.mem.ta.Value(), "hello vi\nsecond\n"+familyText; got != want {
		t.Errorf("text = %q, want %q", got, want)
	}
}
