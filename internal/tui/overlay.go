package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/snonux/assistants/internal/client"
	"github.com/snonux/assistants/internal/sessions"
)

// ---- Ctrl-K: the fuzzy switcher over bots and chats ----

type switchEntry struct {
	label     string
	bot, chat string
	newChat   bool
	running   bool
}

type switcherState struct {
	sel int
}

func (m *Model) openSwitcher() tea.Cmd {
	m.mode = modeSwitcher
	m.input = newInput("switch to: type to filter")
	m.switcher.sel = 0
	var cmds []tea.Cmd
	for _, b := range m.bots {
		cmds = append(cmds, m.loadChats(b.ID))
	}
	m.layout()
	return tea.Batch(append(cmds, textinput.Blink)...)
}

func newInput(placeholder string) textinput.Model {
	in := textinput.New()
	in.Prompt = "› "
	in.Placeholder = placeholder
	in.Width = 40 // without a width the placeholder shows only its first letter
	in.Focus()
	return in
}

// switchEntries lists every bot, its "new chat" and its chats.
func (m *Model) switchEntries() []switchEntry {
	var out []switchEntry
	for _, b := range m.bots {
		out = append(out, switchEntry{label: b.Name, bot: b.ID, chat: b.LastChat, running: b.Running > 0})
		out = append(out, switchEntry{label: b.Name + " / new chat", bot: b.ID, newChat: true})
		for _, c := range m.chats[b.ID] {
			out = append(out, switchEntry{label: b.Name + " / " + chatTitle(c), bot: b.ID, chat: c.ID, running: c.Running})
		}
	}
	return out
}

// fuzzyScore scores how well query matches s as a subsequence; 0 means
// no match. Consecutive and word-start matches score higher.
func fuzzyScore(query, s string) int {
	if query == "" {
		return 1
	}
	q, t := []rune(strings.ToLower(query)), []rune(strings.ToLower(s))
	score, qi, prev := 1, 0, -2
	for i, r := range t {
		if qi < len(q) && r == q[qi] {
			score += 2
			if i == prev+1 {
				score += 3
			}
			if i == 0 || t[i-1] == ' ' || t[i-1] == '/' {
				score += 2
			}
			prev = i
			qi++
		}
	}
	if qi < len(q) {
		return 0
	}
	return score - len(t)/20
}

// filtered returns the switcher entries that match, best first.
func (m *Model) filtered() []switchEntry {
	type scored struct {
		e switchEntry
		s int
	}
	var all []scored
	for _, e := range m.switchEntries() {
		if s := fuzzyScore(m.input.Value(), e.label); s > 0 {
			all = append(all, scored{e, s})
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].s > all[j].s })
	out := make([]switchEntry, len(all))
	for i, s := range all {
		out[i] = s.e
	}
	return out
}

func (m *Model) switcherKey(msg tea.KeyMsg) tea.Cmd {
	list := m.filtered()
	switch msg.String() {
	case "esc", "ctrl+c", "ctrl+k":
		m.mode = modeChat
		m.layout()
		return nil
	case "up", "ctrl+p":
		m.switcher.sel = max(0, m.switcher.sel-1)
		return nil
	case "down", "ctrl+n":
		m.switcher.sel = min(len(list)-1, m.switcher.sel+1)
		return nil
	case "enter":
		if m.switcher.sel < len(list) {
			e := list[m.switcher.sel]
			chat := e.chat
			if e.newChat {
				chat = ""
			}
			return m.openChat(e.bot, chat)
		}
		return nil
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	m.switcher.sel = 0
	return cmd
}

func (m *Model) switcherLines() []string {
	list := m.filtered()
	lines := []string{m.st.accent.Render("switch ") + m.input.View()}
	start := min(max(0, m.switcher.sel-7), max(0, len(list)-8))
	for i := start; i < len(list) && i < start+8; i++ {
		e := list[i]
		label := e.label
		if e.running {
			label += " ●"
		}
		if i == m.switcher.sel {
			label = m.st.sel.Render(" " + label + " ")
		} else {
			label = "  " + label
		}
		lines = append(lines, truncate(label, m.mainWidth()))
	}
	if len(list) == 0 {
		lines = append(lines, m.st.dim.Render("  nothing matches"))
	}
	return lines
}

// ---- Ctrl-R: search in the bot's chats ----

type searchState struct {
	hits    []sessions.Hit
	sel     int
	showing bool // results are on screen (Enter now opens one)
	busy    bool
	err     string
}

func (m *Model) openSearch() {
	m.mode = modeSearch
	m.input = newInput("search " + m.botName() + "'s chats")
	m.search = searchState{}
	m.layout()
}

func (m *Model) searchKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "ctrl+c", "ctrl+r":
		m.mode = modeChat
		m.layout()
		return nil
	case "up":
		m.search.sel = max(0, m.search.sel-1)
		return nil
	case "down":
		m.search.sel = min(len(m.search.hits)-1, m.search.sel+1)
		return nil
	case "enter":
		if m.search.showing && m.search.sel < len(m.search.hits) {
			h := m.search.hits[m.search.sel]
			cmd := m.openChat(m.botID, h.ChatID)
			m.reveal = h.EntryID // set after openChat, which clears it
			return cmd
		}
		q := strings.TrimSpace(m.input.Value())
		if q == "" {
			return nil
		}
		m.search.busy, m.search.err = true, ""
		be, bot := m.be, m.botID
		return func() tea.Msg {
			hits, err := be.Search(bot, q)
			return searchMsg{hits: hits, err: err}
		}
	}
	m.search.showing = false
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return cmd
}

func (m *Model) onSearch(msg searchMsg) {
	m.search.busy = false
	if msg.err != nil {
		m.search.err = client.Printable(msg.err.Error())
		return
	}
	m.search.hits, m.search.sel, m.search.showing = msg.hits, 0, true
}

func (m *Model) searchLines() []string {
	lines := []string{m.st.accent.Render("search ") + m.input.View()}
	switch {
	case m.search.busy:
		lines = append(lines, m.st.dim.Render("  searching…"))
	case m.search.err != "":
		lines = append(lines, m.st.errText.Render("  "+m.search.err))
	case m.search.showing && len(m.search.hits) == 0:
		lines = append(lines, m.st.dim.Render("  nothing found"))
	}
	start := min(max(0, m.search.sel-5), max(0, len(m.search.hits)-6))
	for i := start; i < len(m.search.hits) && i < start+6; i++ {
		h := m.search.hits[i]
		text := fmt.Sprintf("%s: %s", h.ChatName, strings.Join(strings.Fields(h.Snippet), " "))
		if i == m.search.sel {
			text = m.st.sel.Render(" " + truncate(text, m.mainWidth()-4) + " ")
		} else {
			text = "  " + truncate(text, m.mainWidth()-4)
		}
		lines = append(lines, text)
	}
	return lines
}

// ---- extension dialogs ----

type dialogState struct {
	id, method, title string
	options           []string
	sel               int
	input             textinput.Model
	prefill           string
}

// onExtensionUI handles extension_ui_request events: a dialog opens
// inline, a notification is a passing message, a status goes into the
// status line.
func (m *Model) onExtensionUI(ev Event) tea.Cmd {
	switch ev.Method {
	case "select", "confirm", "input", "editor":
		if m.dlg != nil || m.conn == nil {
			return m.answerDialog(ev.ID, nil, map[string]any{"cancelled": true})
		}
		d := &dialogState{id: ev.ID, method: ev.Method, title: ev.Title, options: ev.Options, prefill: ev.Prefill}
		if ev.Method == "input" {
			d.input = newInput("")
			d.input.SetValue(ev.Prefill)
		}
		m.dlg, m.mode = d, modeDialog
		m.layout()
	case "notify":
		return m.setNotify(ev.MessageText(), 8*time.Second)
	case "setStatus":
		if ev.StatusText == "" {
			delete(m.statuses, ev.StatusKey)
		} else {
			m.statuses[ev.StatusKey] = ev.StatusText
		}
	}
	return nil
}

func (m *Model) answerDialog(id string, err error, answer map[string]any) tea.Cmd {
	m.dlg, m.mode = nil, modeChat
	m.layout()
	if err != nil {
		answer = map[string]any{"cancelled": true}
	}
	conn := m.conn
	if conn == nil {
		return nil
	}
	return func() tea.Msg { return sentMsg{err: conn.AnswerDialog(id, answer)} }
}

func (m *Model) dialogKey(msg tea.KeyMsg) tea.Cmd {
	d := m.dlg
	key := msg.String()
	if key == "esc" || key == "ctrl+c" {
		return m.answerDialog(d.id, nil, map[string]any{"cancelled": true})
	}
	switch d.method {
	case "select":
		switch key {
		case "up", "k":
			d.sel = max(0, d.sel-1)
		case "down", "j":
			d.sel = min(len(d.options)-1, d.sel+1)
		case "enter":
			if d.sel < len(d.options) {
				return m.answerDialog(d.id, nil, map[string]any{"value": d.options[d.sel]})
			}
		}
	case "confirm":
		switch strings.ToLower(key) {
		case "y", "enter":
			return m.answerDialog(d.id, nil, map[string]any{"confirmed": true})
		case "n":
			return m.answerDialog(d.id, nil, map[string]any{"confirmed": false})
		}
	case "input":
		if key == "enter" {
			return m.answerDialog(d.id, nil, map[string]any{"value": d.input.Value()})
		}
		var cmd tea.Cmd
		d.input, cmd = d.input.Update(msg)
		return cmd
	case "editor":
		if key == "enter" {
			return m.editorDialog(d)
		}
	}
	return nil
}

// editorDialog hands an extension's editor request to $EDITOR.
func (m *Model) editorDialog(d *dialogState) tea.Cmd {
	f, err := tempFile(d.prefill)
	if err != nil {
		return m.answerDialog(d.id, err, nil)
	}
	return m.runEditor(f, d.id)
}

func (m *Model) dialogLines() []string {
	d := m.dlg
	lines := []string{m.st.accent.Render(d.title)}
	switch d.method {
	case "select":
		for i, o := range d.options {
			if i == d.sel {
				lines = append(lines, m.st.sel.Render(" "+o+" "))
			} else {
				lines = append(lines, "  "+o)
			}
		}
		lines = append(lines, m.st.dim.Render("↑/↓ choose, Enter confirms, Esc cancels"))
	case "confirm":
		lines = append(lines, m.st.dim.Render("y yes · n no · Esc cancels"))
	case "input":
		lines = append(lines, d.input.View(), m.st.dim.Render("Enter sends, Esc cancels"))
	case "editor":
		lines = append(lines, m.st.dim.Render("Enter opens your editor, Esc cancels"))
	}
	return lines
}

// ---- help ----

var helpLines = []string{
	"Enter send · Alt-Enter or Ctrl-J new line · Esc stop the run",
	"Ctrl-N new chat · Ctrl-K switch bot or chat · Ctrl-R search chats",
	"Ctrl-B sidebar · Alt-↑/↓ previous/next chat",
	"Ctrl-O tool output · Ctrl-T thinking · Ctrl-Y copy last answer",
	"Ctrl-E or /edit: write the message in $EDITOR · PgUp/PgDn/Home/End scroll",
	"/keys vi|helix|standard: modal editing of the message (Esc leaves insert mode;",
	"  in normal mode Enter sends, Esc stops the run, U redoes in vi, ? and r as usual when empty)",
	"/ commands (Tab completes) · /attach <path> · /new · /model <id>",
	"/clear deletes this chat and starts fresh · /undo or Ctrl-Z brings it back",
	"Ctrl-C twice quits · ? shows this (with an empty composer)",
}

func (m *Model) helpOverlay() []string {
	lines := []string{m.st.accent.Render("keys (any key closes)")}
	return append(lines, helpLines...)
}
