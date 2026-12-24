package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/sessions"
)

// ---- Ctrl-K: the fuzzy switcher over bots and chats ----

type switchEntry struct {
	label     string
	bot, chat string
	newChat   bool
	isBot     bool // the bot's own row: opens its recent chat, or a new one
	running   bool
	unread    bool // an answer nobody has seen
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
		// With its role, which the filter then matches too.
		out = append(out, switchEntry{label: botLabel(b.Name, b.Role), bot: b.ID, chat: m.continueChat(b), isBot: true, running: b.Running > 0, unread: b.Unread > 0})
		out = append(out, switchEntry{label: b.Name + " / New chat", bot: b.ID, newChat: true})
		for _, c := range m.chats[b.ID] {
			label := b.Name + " / " + clockMark(c) + chatTitle(c)
			if m.waiting[c.ID] && c.ID != m.chatID {
				label += " (" + client.WaitingForYou + ")"
			}
			out = append(out, switchEntry{label: label, bot: b.ID, chat: c.ID, running: c.Running, unread: c.Unread && c.ID != m.chatID})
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
	case "ctrl+t":
		// A new temporary chat with the bot of the chosen row.
		bot := m.botID
		if m.switcher.sel < len(list) {
			bot = list[m.switcher.sel].bot
		}
		m.mode = modeChat
		m.layout()
		return m.tempCommand(bot)
	case "ctrl+r", "ctrl+d":
		if m.switcher.sel < len(list) {
			cmd, _ := m.switcherAdmin(msg.String(), list[m.switcher.sel])
			return cmd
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
		label := unreadDot(e.unread) + e.label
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
	// Wrapped, not cut: on 80 columns the end of the row was lost.
	for _, row := range wrapHanging("Enter opens · Ctrl-T new temporary chat · on a chat: Ctrl-R renames, Ctrl-D deletes · Esc", max(20, m.mainWidth()-1)) {
		lines = append(lines, m.st.dim.Render(row))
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
	query   string // what the hits on screen (or on their way) answer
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
		return m.runSearch() // Enter does not wait for the pause
	}
	before := m.input.Value()
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	if m.input.Value() == before {
		return cmd // a cursor key: the hits stay
	}
	// The search runs by itself once the typing pauses, as in the web
	// UI: not per letter, which would send a request for every prefix.
	m.search.showing = false
	m.searchID++
	id := m.searchID
	return tea.Batch(cmd, tea.Tick(searchPause, func(time.Time) tea.Msg { return searchTickMsg{id: id} }))
}

// searchPause is how long the typing must rest before the search runs.
const searchPause = 300 * time.Millisecond

func (m *Model) onSearchTick(msg searchTickMsg) tea.Cmd {
	if msg.id != m.searchID || m.mode != modeSearch {
		return nil // more was typed meanwhile, or the search was closed
	}
	return m.runSearch()
}

// runSearch asks the server for what the input holds now.
func (m *Model) runSearch() tea.Cmd {
	q := strings.TrimSpace(m.input.Value())
	if q == "" {
		m.search.hits, m.search.showing, m.search.query = nil, false, ""
		return nil
	}
	if q == m.search.query && (m.search.busy || m.search.showing) {
		return nil // already asked
	}
	m.search.busy, m.search.err, m.search.query = true, "", q
	be, bot := m.be, m.botID
	return func() tea.Msg {
		hits, err := be.Search(bot, q)
		return searchMsg{hits: hits, err: err, query: q}
	}
}

func (m *Model) onSearch(msg searchMsg) {
	if msg.query != m.search.query {
		return // the answer to an older question
	}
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
		if m.conn == nil || (m.dlg != nil && m.dlg.id == ev.ID) {
			return nil
		}
		if m.dlg != nil {
			return m.sendDialogAnswer(ev.ID, map[string]any{"cancelled": true})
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
	return m.sendDialogAnswer(id, answer)
}

func (m *Model) sendDialogAnswer(id string, answer map[string]any) tea.Cmd {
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
		return m.dialogSelectKey(d, key)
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

func (m *Model) dialogSelectKey(d *dialogState, key string) tea.Cmd {
	last := len(d.options) - 1
	switch key {
	case "up", "k":
		d.sel = max(0, min(last, d.sel-1))
	case "down", "j":
		d.sel = max(0, min(last, d.sel+1))
	case "enter":
		if d.sel < 0 || d.sel > last {
			return m.answerDialog(d.id, nil, map[string]any{"cancelled": true})
		}
		return m.answerDialog(d.id, nil, map[string]any{"value": d.options[d.sel]})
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
		if len(d.options) == 0 {
			return append(lines, m.st.dim.Render("No choices available · Enter or Esc closes"))
		}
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
	"Ctrl-L or /later <text>: send for after the answer in flight (Enter during a run steers it)",
	"Ctrl-N new chat · Ctrl-K switch bot or chat (there: Ctrl-R rename, Ctrl-D delete) · Ctrl-R search",
	"Ctrl-B sidebar · Alt-↑/↓ previous/next chat · ↑/↓ scroll a few lines, PgUp/PgDn a screen, Home/End to the ends",
	"!command runs on the server · !!command runs locally · /workspace offers laptop files",
	"Ctrl-O tool output and links · Ctrl-T thinking · Ctrl-Y copy last answer · F6 Direct mode on or off",
	"Ctrl-X or /copy: choose a message, code block or link to copy; opens a remembered file",
	"r (empty composer) or /retry: send again what failed or got no answer · /discard drops it",
	"Ctrl-E or /editor: write the message in $EDITOR · /attach <path>",
	// One entry each, however long: helpRows wraps them to the screen.
	"Alt-E or /edit: edit a message you sent. Alt-E again or ↑/↓ goes to earlier ones, Enter takes it into the message box; sent, it goes on in a new branch and the old chat stays",
	"in Ctrl-X: e edits any of your messages, r asks again (an older question in a branch), s shares, v reads aloud",
	"/speak reads the last answer aloud · /speak on|off: every new answer · Esc stops the reading (speak_command in config.toml, else spd-say or espeak-ng)",
	"▣ pictures (a bot with Pictures on makes them when asked): /open [n] shows one (an SVG needs rsvg-convert) · /save [n] [path] writes it; n counts from the top, default the last · Ctrl-O shows an SVG's source",
	"▤ files an answer wrote (a /deepresearch report): /view [n] reads one here, Markdown rendered (there: s saves, e $EDITOR, Esc closes) · /save file [n] [path] writes it",
	"/tasks [all] (or /schedules, /cron): tasks a bot gets at set times (Enter edit, n new, Space on/off, r run now, h past runs, d delete, o last result, a all bots); each run is a new chat, ◷ in the lists",
	"  when: daily 07:30 · weekdays mon,wed 07:30 · every 6 hours · once 2026-12-24 18:00, in the server's time zone",
	"/export [--html] [--tools] [path]: save the chat · /share [chat] [--days N] [--photos]: a public link to the last answer and its question, or the whole chat · /shares lists and revokes",
	"• in the lists: an answer you have not seen",
	"/temp (in Ctrl-K: Ctrl-T): a temporary chat, not saved on this server (still sent to the model provider), in no list here or anywhere, not in this client's saved state; it ends with /end, after an hour in which nothing is said, or when you quit",
	"  /temp list: the temporary chats that are open on the server, also those of another device or of a client that died (Enter opens, d ends one, D all) · /temp end-all ends them all",
	"  in it: /export works, /clear ends it and opens another (no undo); no /share, no editing in a branch (Alt-E, /edit, e); files are attached for it alone",
	"Alt-M or /model: pick a model · /model <id> · /thinking <off|minimal|low|medium|high> (or /effort)",
	"/bot [name] switches bots (by name or role; none: the list) · /settings (or /bot edit): this bot's role, Pictures, Generate picture · /bot new [name] | duplicate | delete | avatar <picture>",
	"/skills · /prompts · /files [path] · /usage (requests, tokens, cost, pictures) · /theme [name]",
	"/mem [topic]: the bot's memory files (n new topic, d delete); Enter edits one here with the same keys",
	"  as the message box: Enter is a line break, Ctrl-S saves, Ctrl-E $EDITOR, Esc closes (in normal mode)",
	"/keys vi|helix|standard: modal editing of the message (Esc leaves insert mode;",
	"  in normal mode Enter sends, Esc stops the run, U redoes in vi, ? and r as usual when empty);",
	"  the choice is saved on the server for all your clients (editor_keys in config.toml wins here)",
	"/ commands (Tab completes) · /new · /clear deletes this chat and starts fresh · /undo or Ctrl-Z",
	// The rest (/rename, /search, /about, /logout, …) is in /help: this
	// list must fit a screen of 50 rows without scrolling.
	"Ctrl-C twice quits · ? shows this (with an empty composer) · /help: every command",
}

func (m *Model) helpOverlay() []string {
	rows, room := m.helpRows(), m.helpRoom()
	if len(rows) <= room {
		return append([]string{m.st.accent.Render("Keys (any key closes)")}, rows...)
	}
	m.helpTop = max(0, min(m.helpTop, len(rows)-room))
	head := m.st.accent.Render("Keys") + m.st.dim.Render(" · ↑/↓ or PgUp/PgDn for the rest · any other key closes")
	return append([]string{head}, rows[m.helpTop:m.helpTop+room]...)
}

// helpRows is the help wrapped to the main column: on a narrow screen
// the ends of its lines were cut off, and with them half the keys.
func (m *Model) helpRows() []string {
	var rows []string
	for _, line := range helpLines {
		rows = append(rows, wrapHanging(line, max(20, m.mainWidth()-1))...)
	}
	return rows
}

// wrapHanging wraps a line at its spaces only and indents what runs
// over by two columns more than the line itself, so that an entry of
// a list still reads as one. (The library's wrap also broke inside
// words: "[--" at the end of a row and "photos]" on the next.) A word
// longer than the width stays whole and is cut by the screen.
func wrapHanging(line string, width int) []string {
	body := strings.TrimLeft(line, " ")
	indent := line[:len(line)-len(body)]
	var rows []string
	cur := indent
	for _, word := range strings.Fields(body) {
		switch {
		case strings.TrimSpace(cur) == "":
			cur += word
		case ansi.StringWidth(cur+" "+word) <= width:
			cur += " " + word
		default:
			rows = append(rows, cur)
			cur = indent + "  " + word
		}
	}
	return append(rows, cur)
}

// helpRoom is how many rows of help fit above the composer while the
// transcript keeps its minimum of three.
func (m *Model) helpRoom() int {
	return max(3, m.height-m.ta.Height()-2-3-1-m.bannerRows)
}

// helpKey scrolls a help that does not fit; any other key closes it.
func (m *Model) helpKey(msg tea.KeyMsg) {
	step := map[string]int{"up": -1, "k": -1, "down": 1, "j": 1, "pgup": -m.helpRoom(), "pgdown": m.helpRoom(), " ": m.helpRoom()}[msg.String()]
	if step == 0 || len(m.helpRows()) <= m.helpRoom() {
		m.mode, m.helpTop = modeChat, 0
		m.layout()
		return
	}
	m.helpTop = max(0, m.helpTop+step)
}
