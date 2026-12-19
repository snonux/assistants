package tui

import (
	"strings"

	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/snonux/assistants/internal/client"
	"github.com/snonux/assistants/internal/modal"
)

// The memory editor: a memory file of the bot, edited on the whole
// screen with the composer's keys (standard, vi or helix; the binding
// in keyset.go acts on this box while it is open). It is a file and
// not a message, so Enter is a line break here and nothing is ever
// sent to the bot. Ctrl-S saves, naming the version that was loaded:
// the bot writes these files too. Ctrl-E hands the text to $EDITOR and
// takes it back.

// The words of a refused save, as the web UI's memory page has them.
const (
	textMemChanged = "This file changed while you were editing."
	textMemDeleted = "This file was deleted while you were editing."
	textMemGoneFix = "Nothing was saved. Your text is still in the editor below: Ctrl-S writes it as a new file."
)

func textMemChangedFix(bot string) string {
	return "Nothing was saved. " + bot + " (or another window) wrote to it meanwhile. Its text now is shown here, yours is still in the editor below: bring over what you want to keep, then save again. Ctrl-S then replaces the text shown here; Ctrl-T uses it instead of yours."
}

// maxTheirs is how many rows of the bot's text a conflict shows: the
// user's own text needs the rest of the screen.
const maxTheirs = 8

// memEditor is one open memory file.
type memEditor struct {
	bot, name string
	version   string // what the next save names as "if"
	loaded    string // the text as loaded or as last saved
	ta        textarea.Model
	keys      keyState
	top       int // the first row drawn outside insert mode
	// A refused save: the file as the server has it now. gone: it was
	// deleted meanwhile and has no text to show.
	conflict bool
	gone     bool
	theirs   string
	asking   bool   // "drop the changes?" waits for an answer
	note     string // what the last key did: "Saved", "no changes", an error
}

func (e *memEditor) dirty() bool { return e.ta.Value() != e.loaded }

// newMemBox is the editor's text field: the composer's without the
// prompt, the placeholder and the limit of rows, and with Enter as the
// line break it is in a file.
func newMemBox(st styles) textarea.Model {
	ta := textarea.New()
	ta.ShowLineNumbers = false
	ta.Prompt = ""
	ta.CharLimit = 0
	ta.MaxHeight = 0 // a file may have more lines than the default 99
	ta.FocusedStyle.CursorLine = ta.FocusedStyle.Base
	ta.FocusedStyle.Placeholder = st.dim
	ta.Placeholder = "Empty so far."
	ta.Focus()
	return ta
}

// openMemEditor shows a file in the editor. With modal keys it starts
// in normal mode at the top, as an editor opens a file; with the
// standard keys the cursor is at the top too.
func (m *Model) openMemEditor(f client.MemoryFile) tea.Cmd {
	m.closeOverlay()
	e := &memEditor{bot: m.botID, name: f.Name, version: orDefault(f.Version, client.NewMemoryFile), loaded: f.Content,
		ta: newMemBox(m.st), keys: keyState{set: m.keys.set, on: m.keys.on}}
	e.ta.SetValue(f.Content)
	m.mem, m.mode = e, modeMemEdit
	if e.keys.on {
		st, _ := modal.Handle(modal.NewText(e.keys.set, f.Content), modal.Esc)
		st.Cursor, st.Anchor = 0, 0
		e.keys.st = st
	}
	m.layout() // sizes the box, so the cursor can be placed in it
	m.placeCursor([]rune(f.Content), 0)
	return nil
}

// closeMemEditor leaves the editor and shows the list of files again.
func (m *Model) closeMemEditor() tea.Cmd {
	m.mem, m.mode = nil, modeChat
	m.layout()
	return m.openMemory("")
}

// memEditKey handles every key while the editor is open.
func (m *Model) memEditKey(typed tea.KeyMsg) tea.Cmd {
	e := m.mem
	if e.asking {
		e.asking = false
		if s := typed.String(); s == "y" || s == "Y" {
			return m.closeMemEditor()
		}
		return nil
	}
	if cmd, ok := m.memCommandKey(asText(typed).String()); ok {
		return cmd
	}
	e.note = ""
	if e.keys.on {
		if cmd, handled := m.modalKey(typed); handled {
			return cmd
		}
		if e.keys.st.Mode != modal.Insert {
			return m.memNormalKey(typed)
		}
	} else if typed.Type == tea.KeyEsc {
		return m.memLeave()
	}
	var cmd tea.Cmd
	e.ta, cmd = e.ta.Update(asText(typed))
	return cmd
}

// memCommandKey handles the chords that mean the same in every mode.
func (m *Model) memCommandKey(key string) (tea.Cmd, bool) {
	switch key {
	case "ctrl+s":
		return m.memSave(), true
	case "ctrl+e":
		return m.memExternal(), true
	case "ctrl+q", "ctrl+c":
		return m.memLeave(), true
	case "ctrl+t":
		if m.mem.conflict && !m.mem.gone {
			m.memSetText(m.mem.theirs)
			m.mem.note = "This is the text shown above now."
		}
		return nil, true
	}
	return nil, false
}

// memNormalKey is what the modal core left over in normal mode: Esc
// with nothing pending leaves (as it stops a run in the chat), Enter
// goes down a line as in vi, and nothing else types.
func (m *Model) memNormalKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.Type {
	case tea.KeyEsc:
		return m.memLeave()
	case tea.KeyEnter:
		cmd, _ := m.feed(modal.R('j'))
		return cmd
	}
	return nil
}

// memLeave closes the editor, asking first when there is text that was
// not saved.
func (m *Model) memLeave() tea.Cmd {
	if m.mem.dirty() {
		m.mem.asking = true
		return nil
	}
	return m.closeMemEditor()
}

// memSetText replaces the editor's text from outside the keys ($EDITOR
// came back, the bot's text was taken over).
func (m *Model) memSetText(text string) {
	e := m.mem
	e.ta.SetValue(text)
	if e.keys.on {
		e.keys.st = e.keys.st.SetText(text)
	}
	m.layout()
}

// memExternal is Ctrl-E: the text goes to $EDITOR and what was saved
// there comes back into this editor, not to the server.
func (m *Model) memExternal() tea.Cmd {
	e := m.mem
	return m.editThen(e.ta.Value(), func(text string) tea.Cmd {
		if m.mem == e {
			m.memSetText(text)
			e.note = "Back from the editor. Ctrl-S saves."
		}
		return nil
	})
}

// memSave is Ctrl-S. The save names the version this text began with;
// when the file has changed since, nothing is written and the file as
// it is now is fetched to be shown above the user's text.
func (m *Model) memSave() tea.Cmd {
	e := m.mem
	text := e.ta.Value()
	if !e.dirty() && !e.conflict {
		e.note = "no changes"
		return nil
	}
	e.note = "Saving…"
	return func() tea.Msg {
		version, err := m.be.PutMemoryIf(e.bot, e.name, text, e.version)
		if !client.IsConflict(err) {
			return actionMsg{then: func() tea.Cmd { return m.memSaved(e, text, version, err) }}
		}
		files, ferr := m.be.Memory(e.bot)
		return actionMsg{then: func() tea.Cmd { return m.memConflict(e, files, ferr) }}
	}
}

// memSaved records a save that the server answered (or failed).
func (m *Model) memSaved(e *memEditor, text, version string, err error) tea.Cmd {
	switch {
	case client.IsAuth(err):
		return m.authLost()
	case err != nil:
		e.note = "Not saved: " + errText(err)
		return nil
	}
	e.loaded, e.version = text, orDefault(version, client.NewMemoryFile)
	e.conflict, e.gone, e.theirs = false, false, ""
	e.note = "Saved"
	if text == "" && e.name != client.MemoryIndex {
		e.version, e.note = client.NewMemoryFile, "Saved: an empty topic file is deleted"
	}
	m.layout()
	return nil
}

// memConflict shows the file as it is on the server now. The next
// Ctrl-S names that version, so it replaces exactly what is shown.
func (m *Model) memConflict(e *memEditor, files []client.MemoryFile, err error) tea.Cmd {
	if err != nil {
		e.note = "Not saved: the file changed, and it could not be read again: " + errText(err)
		return nil
	}
	e.conflict, e.gone, e.theirs, e.version, e.note = true, true, "", client.NewMemoryFile, ""
	for _, f := range files {
		if f.Name == e.name {
			e.gone, e.theirs, e.version = false, f.Content, orDefault(f.Version, client.NewMemoryFile)
		}
	}
	m.layout()
	return nil
}

// ---- drawing ----

// memConflictLines is the notice of a refused save with the bot's text.
func (m *Model) memConflictLines(width int) []string {
	e := m.mem
	if !e.conflict {
		return nil
	}
	head, fix := textMemChanged, textMemChangedFix(m.botName())
	if e.gone {
		head, fix = textMemDeleted, textMemGoneFix
	}
	lines := []string{m.st.errText.Bold(true).Render(head)}
	lines = append(lines, strings.Split(m.st.dim.Render(ansi.Wrap(fix, width-1, "")), "\n")...)
	if e.gone {
		return lines
	}
	theirs := strings.Split(strings.TrimRight(e.theirs, "\n"), "\n")
	if len(theirs) > maxTheirs {
		theirs = append(theirs[:maxTheirs], "… "+itoa(len(theirs)-maxTheirs)+" more lines (Ctrl-T takes the whole text)")
	}
	for _, l := range theirs {
		lines = append(lines, m.st.chip.Render("│ ")+truncate(l, width-3))
	}
	return append(lines, m.st.dim.Render(divider("your text", width-1)))
}

// memHead is the first line: whose memory, which file, and for the
// index how much of the 16 KB the bot reads is used.
func (m *Model) memHead(width int) string {
	e := m.mem
	head := "What " + m.botName() + " remembers · " + e.name
	if e.name == client.MemoryIndex {
		warn := client.MemoryWarnings([]client.MemoryFile{{Name: e.name, Content: e.ta.Value()}}, m.botName())
		head += " · " + warn[0]
	}
	return m.st.accent.Render(truncate(head, width))
}

// memFoot is the last two lines: the mode and the state of the text,
// then the keys (or the question before unsaved text is dropped).
func (m *Model) memFoot(width int) []string {
	e := m.mem
	parts := []string{}
	if e.keys.on {
		parts = append(parts, e.keys.st.Indicator())
	}
	if e.dirty() {
		parts = append(parts, "modified")
	}
	if e.note != "" {
		parts = append(parts, e.note)
	}
	state := m.st.status.Width(width).Render(truncate(" "+strings.Join(append(parts, e.name), " · "), width-1))
	if e.asking {
		return []string{state, m.st.errText.Render(truncate("Drop the changes to "+e.name+"?  y drops them · any other key keeps editing", width))}
	}
	leave := "Esc closes"
	if e.keys.on {
		leave = "Esc in normal mode (or Ctrl-Q) closes"
	}
	return []string{state, m.st.dim.Render(truncate("Ctrl-S saves · Ctrl-E $EDITOR · Enter is a line break · "+leave, width))}
}

// memBodyHeight is the rows left for the text.
func (m *Model) memBodyHeight() int {
	return max(3, m.height-1-len(m.memConflictLines(m.mainWidth()))-2)
}

// layoutMem sizes the editor's box to the screen.
func (m *Model) layoutMem() {
	m.mem.ta.SetWidth(m.mainWidth())
	m.mem.ta.SetHeight(m.memBodyHeight())
}

// memView is the main column while the editor is open.
func (m *Model) memView() string {
	width := m.mainWidth()
	lines := []string{m.memHead(width)}
	lines = append(lines, m.memConflictLines(width)...)
	if m.modalNormal() {
		lines = append(lines, m.memModalRows(width, m.memBodyHeight())...)
	} else {
		lines = append(lines, m.mem.ta.View())
	}
	if m.mode == modeAsk && m.signingIn {
		lines = append(lines, m.askLines()...) // the password question must be seen
	}
	return strings.Join(append(lines, m.memFoot(width)...), "\n")
}

// memModalRows draws the text outside insert mode, with the cursor and
// the selection, scrolled just far enough to keep the cursor in view.
func (m *Model) memModalRows(width, height int) []string {
	e := m.mem
	rows, cur := m.modalRows(max(4, width-1))
	if cur < e.top {
		e.top = cur
	}
	if cur >= e.top+height {
		e.top = cur - height + 1
	}
	e.top = max(0, min(e.top, len(rows)-1))
	out := make([]string, height)
	for i := range out {
		if e.top+i < len(rows) {
			out[i] = rows[e.top+i]
		}
	}
	return out
}
