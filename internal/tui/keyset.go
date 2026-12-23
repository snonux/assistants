package tui

import (
	"encoding/base64"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-runewidth"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/modal"
)

// Modal editing of the composer (vi and helix key sets).
//
// The editing rules live in internal/modal, which knows nothing of
// Bubble Tea. Here is the binding:
//
//   - Insert mode: the textarea types, as ever. That keeps IME
//     composition, paste and Alt-Enter exactly as in the standard key
//     set; the core is told the text only when Esc leaves insert mode.
//   - Normal, visual and select modes: runes go to the core, and the
//     textarea is only a store for the text (so Enter sends it). The
//     composer is drawn by composerNormalView, since the textarea's
//     cursor cannot show a selection.
//
// Who wins a key. Ctrl and Alt chords stay global in every mode (Ctrl-R
// search, Ctrl-E editor, Ctrl-K, Ctrl-N …): they are how the screen is
// driven and they mean the same in all key sets. Therefore vi's redo
// (Ctrl-R) is reached with U in normal mode. For single keys the modal
// keys win in normal mode, except that ? (help) and r (retry) keep
// their meaning while the composer is empty, where the modal keys have
// nothing to act on. Esc in insert mode only leaves insert mode; in
// normal mode, with nothing pending, it keeps its old meaning (close the
// popup, stop the run), so stopping a run from insert mode takes two.

// keyState is the composer's modal state.
type keyState struct {
	set modal.Keyset
	on  bool
	st  modal.State
}

func parseKeyset(name string) (modal.Keyset, bool) {
	switch name {
	case "vi":
		return modal.Vi, true
	case "helix":
		return modal.Helix, true
	}
	return 0, false
}

// box is the text field the modal keys act on: the composer, or the
// memory editor (memedit.go) or the group's message box (grouproom.go)
// while that is open. The binding below is the same for all, so they
// have the composer's keys exactly.
func (m *Model) box() *textarea.Model {
	if m.mem != nil {
		return &m.mem.ta
	}
	if m.group != nil {
		return &m.group.ta
	}
	return &m.ta
}

// boxKeys is the modal state that belongs to box.
func (m *Model) boxKeys() *keyState {
	if m.mem != nil {
		return &m.mem.keys
	}
	if m.group != nil {
		return &m.group.keys
	}
	return &m.keys
}

// modalNormal reports whether the composer is in a non-insert mode.
func (m *Model) modalNormal() bool { return m.boxKeys().on && m.boxKeys().st.Mode != modal.Insert }

// setKeys switches the key set at run time; the text stays.
func (m *Model) setKeys(name string) {
	set, on := parseKeyset(name)
	m.keys = keyState{set: set, on: on}
	if on {
		m.boxKeys().st = modal.NewText(set, m.box().Value())
		m.boxKeys().st = m.boxKeys().st.SyncText([]rune(m.box().Value()), len([]rune(m.box().Value())))
	}
	m.layout()
}

// keysName is the name of the active key set.
func (m *Model) keysName() string {
	switch {
	case !m.keys.on:
		return "standard"
	case m.keys.set == modal.Vi:
		return "vi"
	}
	return "helix"
}

// modalKey gives the modal core the keys it owns; the bool says it took
// the key. Everything else goes on to the global shortcuts.
func (m *Model) modalKey(msg tea.KeyMsg) (tea.Cmd, bool) {
	if !m.boxKeys().on {
		return nil, false
	}
	if m.boxKeys().st.Mode == modal.Insert {
		return m.insertModeKey(msg)
	}
	if msg.Type == tea.KeyRunes && !msg.Alt && !msg.Paste && len(msg.Runes) > 1 {
		return m.feedRunes(msg.Runes) // fast typing arrives as one message
	}
	k, ok := m.coreKey(msg)
	if !ok {
		return nil, false
	}
	return m.feed(k)
}

// insertModeKey handles the one key the core wants in insert mode: Esc.
// With a popup open Esc closes the popup first, as before.
func (m *Model) insertModeKey(msg tea.KeyMsg) (tea.Cmd, bool) {
	if msg.Type != tea.KeyEsc || len(m.popup) > 0 {
		return nil, false
	}
	m.syncFromComposer()
	return m.feed(modal.Esc)
}

// feedRunes runs the runes of one message as separate keys. Only normal
// mode gets here; insert mode never goes through the core, so an IME
// commit is typed by the textarea untouched.
func (m *Model) feedRunes(rs []rune) (tea.Cmd, bool) {
	var cmds []tea.Cmd
	for _, r := range rs {
		if k, ok := m.runeKey(r); ok {
			c, _ := m.feed(k)
			cmds = append(cmds, c)
		}
	}
	return tea.Batch(cmds...), true
}

// coreKey translates a single key press for the core.
func (m *Model) coreKey(msg tea.KeyMsg) (modal.Key, bool) {
	switch {
	case msg.Type == tea.KeyEsc && !msg.Alt:
		return modal.Esc, true
	case msg.Type == tea.KeyRunes && msg.Alt && len(msg.Runes) == 1 && msg.Runes[0] == ';':
		return modal.Key{R: ';', Alt: true}, m.boxKeys().set == modal.Helix
	case msg.Type == tea.KeyRunes && !msg.Alt && !msg.Paste && len(msg.Runes) == 1:
		return m.runeKey(msg.Runes[0])
	case msg.Alt || msg.Type == tea.KeyEnter:
		return modal.Key{}, false
	}
	arrows := map[tea.KeyType]rune{tea.KeyLeft: 'h', tea.KeyRight: 'l', tea.KeyUp: 'k', tea.KeyDown: 'j', tea.KeyBackspace: 'h'}
	if r, ok := arrows[msg.Type]; ok {
		return modal.R(r), true
	}
	return modal.Key{}, false
}

// runeKey maps a typed rune. A few rune keys keep their old meaning
// while the composer is empty (see the policy above).
func (m *Model) runeKey(r rune) (modal.Key, bool) {
	// (The memory editor and the group have no help or retry key: there
	// every rune is the core's.)
	empty := m.mem == nil && m.group == nil && m.ta.Value() == ""
	if empty && (r == '?' || (r == 'r' && m.fatal != "" && m.lastPrompt != "")) {
		return modal.Key{}, false
	}
	if r == 'U' && m.boxKeys().set == modal.Vi {
		return modal.Key{R: 'r', Ctrl: true}, true // Ctrl-R is the global search
	}
	return modal.R(r), true
}

// feed runs a key through the core and applies the result.
func (m *Model) feed(k modal.Key) (tea.Cmd, bool) {
	if m.boxKeys().st.Mode != modal.Insert && m.box().Value() != m.boxKeys().st.String() {
		// Text arrived from outside (the editor, a restored message).
		m.boxKeys().st = m.boxKeys().st.SetText(m.box().Value())
	}
	old := m.boxKeys().st
	next, used := modal.Handle(old, k)
	if !used {
		return nil, false
	}
	m.boxKeys().st = next
	m.popup = nil
	return m.applyCore(old, next), true
}

// applyCore writes the core's text back to the textarea, puts the
// textarea cursor where insert mode will start typing, and copies a new
// register content to the system clipboard.
func (m *Model) applyCore(old, next modal.State) tea.Cmd {
	changed := next.String() != m.box().Value()
	if changed {
		m.box().SetValue(next.String())
	}
	// Also when the core itself typed in insert mode: "Ohello" arriving
	// as one burst is fed to it rune by rune, and SetValue left the
	// box's cursor at the end of the text, where the rest then went.
	if next.Mode == modal.Insert && (old.Mode != modal.Insert || changed) {
		m.placeCursor(next.Text, next.Cursor)
	}
	m.layout()
	if string(next.Register) != string(old.Register) && len(next.Register) > 0 {
		return m.copyToClipboard(string(next.Register))
	}
	return nil
}

// syncFromComposer tells the core what insert mode typed. The textarea
// owns the text and the cursor while in insert mode.
func (m *Model) syncFromComposer() {
	text := m.box().Value()
	m.boxKeys().st = m.boxKeys().st.SyncText([]rune(text), m.composerCursor(text))
}

// composerCursor is the textarea cursor as an index into the text.
func (m *Model) composerCursor(text string) int {
	lines := strings.Split(text, "\n")
	row := min(m.box().Line(), len(lines)-1)
	idx := 0
	for i := 0; i < row; i++ {
		idx += len([]rune(lines[i])) + 1
	}
	li := m.box().LineInfo()
	return idx + min(li.StartColumn+li.CharOffset, len([]rune(lines[row])))
}

// placeCursor moves the textarea cursor to a text index. SetValue leaves
// it at the end; CursorUp walks to the line, SetCursor picks the column.
func (m *Model) placeCursor(text []rune, at int) {
	row, col := 0, 0
	for i := 0; i < at && i < len(text); i++ {
		if text[i] == '\n' {
			row, col = row+1, 0
		} else {
			col++
		}
	}
	for guard := 0; m.box().Line() > row && guard < 10000; guard++ {
		m.box().CursorUp()
	}
	m.box().SetCursor(col)
}

// resetKeys is called after a message was sent: back to insert mode with
// an empty text, keeping the register.
func (m *Model) resetKeys() {
	if m.keys.on {
		m.keys.st = m.keys.st.Reset()
	}
}

// copyToClipboard sets the system clipboard with OSC 52 when the
// terminal allows it. A program cannot read the clipboard back, so
// pasting inside the composer uses the core's own register.
func (m *Model) copyToClipboard(text string) tea.Cmd {
	out := m.opts.Out
	if out == nil {
		return nil
	}
	seq := "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(text)) + "\x07"
	if os.Getenv("TMUX") != "" {
		seq = "\x1bPtmux;" + strings.ReplaceAll(seq, "\x1b", "\x1b\x1b") + "\x1b\\"
	}
	return func() tea.Msg { _, _ = out.Write([]byte(seq)); return nil }
}

// loadSettings asks the server for the editor keys, unless this
// machine's config file names its own: then the file wins here. A
// server that does not answer (or has no settings yet) leaves the
// standard keys, without a word: nothing the user asked for failed.
func (m *Model) loadSettings() tea.Cmd {
	if m.opts.EditorKeys != "" {
		return nil
	}
	return func() tea.Msg {
		set, err := m.be.Settings()
		if err != nil {
			return settingsMsg{}
		}
		return settingsMsg{keys: set.EditorKeys}
	}
}

// onSettings applies the server's keys. A /keys typed before the
// answer came is newer and stays.
func (m *Model) onSettings(msg settingsMsg) {
	if _, ok := parseKeysetName(msg.keys); ok && !m.keysChosen {
		m.setKeys(msg.keys)
	}
}

// parseKeysetName reports whether name is one of the three key sets.
func parseKeysetName(name string) (string, bool) {
	switch name {
	case "standard", "vi", "helix":
		return name, true
	}
	return "", false
}

// saveKeys sends the choice to the server, so that it is there at the
// next start and in the other clients.
func (m *Model) saveKeys(name string) tea.Cmd {
	return func() tea.Msg {
		_, err := m.be.PutSettings(client.Settings{EditorKeys: name})
		return keysSavedMsg{err: err}
	}
}

// keysCommand is /keys [standard|vi|helix]; without a word, the list
// of them. The choice applies at once
// and is saved on the server; if that fails it still holds for this
// run, and a notice says so.
func (m *Model) keysCommand(arg string) tea.Cmd {
	switch arg {
	case "":
		m.pickKeys()
		return nil
	case "standard", "vi", "helix":
		m.setKeys(arg)
		m.keysChosen = true
		return tea.Batch(m.setNotify("editor keys: "+arg, 4*time.Second), m.saveKeys(arg))
	}
	return m.setNotify("usage: /keys standard|vi|helix", 4*time.Second)
}

// pickKeys is /keys without a word: the three key sets, the one in use
// marked.
func (m *Model) pickKeys() {
	items := []pickItem{
		{label: "standard", desc: "the keys of the message box as they are"},
		{label: "vi", desc: "normal and insert mode, as in Vim"},
		{label: "helix", desc: "selection first, as in Helix"},
	}
	sel := 0
	for i := range items {
		items[i].value = items[i].label
		if items[i].label == m.keysName() {
			items[i].mark, sel = true, i
		}
	}
	m.openPicker(&picker{title: "Editor keys", items: items, sel: sel,
		hint: "editor keys: " + m.keysName() + " · Enter sets them, for all your clients · Esc",
		onPick: func(it pickItem) tea.Cmd {
			m.closeOverlay()
			return m.keysCommand(it.value)
		}})
}

// modeIndicator is the status line's mode text, empty for standard keys.
func (m *Model) modeIndicator() string {
	if !m.keys.on {
		return ""
	}
	return m.keys.st.Indicator()
}

// ---- drawing the composer outside insert mode ----

// composerModalView draws the text with the cursor and the selection.
// It has as many rows as the textarea would, so the layout holds.
func (m *Model) composerModalView() string {
	width := max(4, m.mainWidth()-2)
	rows, cur := m.modalRows(width)
	h := m.ta.Height()
	start := max(0, min(cur-h/2, len(rows)-h))
	var out []string
	for i := 0; i < h; i++ {
		prompt := "  "
		if start+i == 0 {
			prompt = m.st.accent.Render("› ")
		}
		line := ""
		if start+i < len(rows) {
			line = rows[start+i]
		}
		out = append(out, prompt+line)
	}
	return strings.Join(out, "\n")
}

// modalRows wraps the text to the width, styling the selection and the
// cursor cell; it returns the row holding the cursor too.
func (m *Model) modalRows(width int) (rows []string, cursorRow int) {
	st := m.boxKeys().st
	lo, hi := st.Selection()
	selecting := st.Mode == modal.Visual || st.Mode == modal.VisualLine || st.Mode == modal.Select
	var row strings.Builder
	w := 0
	flush := func() { rows = append(rows, row.String()); row.Reset(); w = 0 }
	cell := func(i int, r rune) {
		s, rw := string(r), runewidth.RuneWidth(r)
		if r == '\n' || r == 0 {
			s, rw = " ", 1
		}
		if w+rw > width {
			flush()
		}
		switch {
		case i == st.Cursor:
			s = m.st.sel.Render(s)
			cursorRow = len(rows)
		case selecting && i >= lo && i <= hi:
			s = m.st.chip.Render(s)
		}
		row.WriteString(s)
		w += rw
	}
	for i, r := range st.Text {
		if r == '\n' {
			if i == st.Cursor || (selecting && i >= lo && i <= hi) {
				cell(i, r)
			}
			flush()
			continue
		}
		cell(i, r)
	}
	if st.Cursor >= len(st.Text) {
		cell(len(st.Text), 0)
	}
	flush()
	return rows, cursorRow
}
