package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// The help: "?" shows the keys as a page to read, /help the commands as
// a list. Typing in either searches all of it, keys and commands: who
// looks for something does not know which of the two it is.

// helpLines is the page of the keys; keyTopics reads it for the search.
var helpLines = []string{
	"Enter send · Alt-Enter or Ctrl-J new line · Esc stop the run · F7 switch server · F8 sync and timeline",
	"Ctrl-L or /later <text>: send for after the answer in flight (Enter during a run steers it)",
	"Ctrl-N new chat · Ctrl-K switch bot or chat (there: Ctrl-R rename, Ctrl-D delete) · Ctrl-R search",
	"Ctrl-B sidebar · Alt-↑/↓ previous/next chat · ↑/↓ scroll a few lines, PgUp/PgDn a screen, Home/End to the ends",
	"!command runs on the server · !!command runs locally · /workspace offers laptop files",
	"Ctrl-O tool output and links · Ctrl-T thinking · Ctrl-Y copy last answer · F6 Direct mode on or off",
	"Ctrl-X or /copy: choose a message, code block or link to copy; opens a remembered file",
	"r (empty composer) or /retry: send again what failed or got no answer · /discard drops it",
	"Ctrl-E or /editor: write the message in $EDITOR · /attach <path>",
	// One entry each, however long: helpRows wraps them to the screen.
	"Alt-E or /edit: edit a message you sent. Alt-E again or ↑/↓ goes to earlier ones, Enter takes it into the message box; sent, it goes on in a new branch and the old chat stays · /branches: their tree",
	"in Ctrl-X: e edits any of your messages, r asks again (an older question in a branch), s shares, v reads aloud",
	"/speak reads the last answer aloud · /speak on|off: every new answer · Esc stops the reading (speak_command in config.toml, else spd-say or espeak-ng)",
	"▣ pictures (a bot with Pictures on makes them when asked): /open [n] shows one (an SVG needs rsvg-convert) · /save [n] [path] writes it; n counts from the top, default the last · Ctrl-O shows an SVG's source",
	"▤ files an answer wrote (a /deepresearch report): /view [n] reads one here, Markdown rendered (there: s saves, e $EDITOR, Esc closes) · /save file [n] [path] writes it",
	"/tasks [all] (or /schedules, /cron): tasks a bot gets at set times (Enter edit, n new, Space on/off, r run now, h past runs, d delete, o last result, a all bots); each run is a new chat, ◷ in the lists",
	"  when: daily 07:30 · weekdays mon,wed 07:30 · every 6 hours · once 2026-12-24 18:00, in the server's time zone",
	"/export [--html] [--tools] [path]: save the chat · /share [chat] [--days N] [--photos]: a public link to the last answer and its question, or the whole chat · /shares lists and revokes",
	"• in the lists: an answer you have not seen",
	"/temp (in Ctrl-K: Ctrl-T) · /saved: to a temporary chat and back; the line above the message box says which it is. A temporary one is not saved (still sent to the model provider) and ends with /end, after a silent hour, or when you quit",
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
	"Ctrl-C twice quits · ? shows this (with an empty composer) · /help lists every command",
}

// helpOverlay is the page of the keys, or the part of it that fits.
func (m *Model) helpOverlay() []string {
	rows, room := m.helpRows(), m.helpRoom()
	if len(rows) <= room {
		m.helpTop = 0
		return append([]string{m.st.accent.Render("Keys") + m.st.dim.Render(" · type to search all help · Esc closes")}, rows...)
	}
	m.helpTop = max(0, min(m.helpTop, len(rows)-room))
	head := m.st.accent.Render("Keys") + m.st.dim.Render(" · type to search all help · ↑/↓ or PgUp/PgDn for the rest · Esc closes")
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

// helpRoom is how many rows of help fit above the composer while the
// transcript keeps its minimum of three.
func (m *Model) helpRoom() int {
	return max(3, m.height-m.ta.Height()-2-3-1-m.bannerRows)
}

// helpKey scrolls the page of the keys and closes it; anything typed
// goes into the search.
func (m *Model) helpKey(msg tea.KeyMsg) {
	step := map[string]int{"up": -1, "down": 1, "pgup": -m.helpRoom(), "pgdown": m.helpRoom(), " ": m.helpRoom()}[msg.String()]
	if step != 0 {
		m.helpTop = max(0, m.helpTop+step)
		return
	}
	m.mode, m.helpTop = modeChat, 0
	if msg.Type == tea.KeyRunes && !msg.Alt && msg.String() != "?" {
		m.openHelp(string(msg.Runes))
		return
	}
	m.layout()
}

// helpItems is all the help there is: this client's commands (one the
// server cannot serve says why), the bot's, and the keys.
func (m *Model) helpItems() []pickItem {
	var items []pickItem
	for _, c := range commandSpecs {
		it := pickItem{label: c.usage(), desc: c.does, value: "/" + c.name, disabled: m.unavailable(c)}
		if len(c.aliases) > 0 {
			it.names = "/" + strings.Join(c.aliases, ", /")
			it.desc += " (also " + it.names + ")"
		}
		if it.disabled != "" {
			// The reason has the row: both do not fit, and it matters more.
			it.desc, it.about = "", it.desc
		}
		items = append(items, it)
	}
	for _, c := range m.commands[m.botID] {
		if _, ours := findCommand(c.Name); ours {
			continue
		}
		label := "/" + c.Name
		if c.Hint != "" {
			label += " " + c.Hint
		}
		items = append(items, pickItem{label: label, desc: oneLine(c.Description), value: "/" + c.Name})
	}
	return append(items, keyTopics()...)
}

// keyTopics takes the page of the keys apart into rows for the search.
// A line "Alt-E or /edit: what it does" is one, together with the lines
// indented under it; a line without such a colon is a row of short
// entries, each a topic of its own.
func keyTopics() []pickItem {
	var out []pickItem
	for _, line := range helpLines {
		if strings.HasPrefix(line, "  ") {
			out[len(out)-1].desc += " " + strings.TrimSpace(line)
			continue
		}
		if at := colonOutside(line); at > 0 {
			out = append(out, pickItem{label: line[:at], desc: line[at+2:]})
			continue
		}
		for _, part := range strings.Split(line, " · ") {
			name, _, _ := strings.Cut(strings.TrimPrefix(part, "/"), " ")
			if _, listed := findCommand(name); listed && part[0] == '/' && !strings.Contains(part, "Ctrl-") {
				continue // it is among the commands, with its line
			}
			out = append(out, pickItem{label: part})
		}
	}
	return out
}

// colonOutside is where the first ": " outside parentheses is, or -1.
func colonOutside(line string) int {
	depth := 0
	for i, r := range line {
		switch {
		case r == '(':
			depth++
		case r == ')':
			depth--
		case r == ':' && depth == 0 && strings.HasPrefix(line[i:], ": "):
			return i
		}
	}
	return -1
}

// openHelp is /help: all of the help as a list, narrowed by what is
// typed. Enter puts a chosen command into the message box; a key is
// there to be read.
func (m *Model) openHelp(word string) {
	m.openPicker(&picker{title: "Help", items: m.helpItems(), filter: true, search: searchHelp,
		hint: "type to search commands and keys · Enter puts a command into the message box · Esc",
		detail: func(it pickItem) string {
			whole := strings.TrimSpace(it.label + "  " + it.desc)
			if it.disabled != "" || ansi.StringWidth(whole)+3 <= m.mainWidth() {
				return "" // the row says it all
			}
			return strings.Join(wrapHanging(whole, max(20, m.mainWidth()-3)), "\n")
		},
		onPick: func(it pickItem) tea.Cmd {
			if it.value == "" {
				return nil
			}
			m.closeOverlay()
			m.ta.SetValue(it.value + " ")
			m.ta.CursorEnd()
			m.updatePopup()
			return nil
		}})
	m.pick.input.Placeholder = "type to search"
	if word != "" {
		m.pick.input.SetValue(word)
		m.pick.input.CursorEnd()
	}
	m.layout()
}
