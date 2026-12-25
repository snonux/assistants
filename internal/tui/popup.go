package tui

import (
	"os"
	"sort"
	"strings"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

// popupItem is one line of the autocomplete popup.
type popupItem struct {
	label, desc string
	insert      string // what the composer holds after Tab
}

const maxPopup = 6

// commandNotes is what this client says about a command where the
// shared line (commandSpecs) is not enough: its keys, its arguments
// here. A command without a note shows the shared line.
var commandNotes = map[string]string{
	"new":     "Start a new chat (a draft until you send)",
	"temp":    "A temporary chat: not saved on this server, in no list, gone when it ends (still sent to the model provider)",
	"saved":   "Out of a temporary chat, back to the saved one that was open before",
	"end":     "End this temporary chat now; nothing of it is kept",
	"edit":    "Pick one of your messages and edit it (same as Alt-E)",
	"editor":  "Write the message in $EDITOR (same as Ctrl-E)",
	"speak":   "Read the last answer aloud; on|off for every new answer",
	"open":    "Show a picture of this chat in the viewer: /open [n]",
	"save":    "Write a picture of this chat to a file: /save [n] [path]; a file the bot wrote: /save file [n] [path]",
	"view":    "Read a file an answer wrote (▤), Markdown rendered: /view [n]",
	"tasks":   "Tasks the bot gets at set times: list, new, edit, run now, past runs; /tasks all for every bot",
	"export":  "Save this chat: /export [--html] [--tools] [path]",
	"share":   "A public link to the last answer, or /share chat [--days N] [--photos]",
	"shares":  "List the public links; revoke one",
	"keys":    "Editor keys: standard, vi or helix (saved for all clients)",
	"clear":   "Clear this conversation and start with a fresh context (undo with /undo)",
	"undo":    "Bring back the chat that was cleared or deleted",
	"later":   "Send for after the answer in flight (same as Ctrl-L)",
	"retry":   "Send again what failed or got no answer (same as r)",
	"copy":    "Choose a message, code block or link to copy (same as Ctrl-X)",
	"model":   "Pick a model (Alt-M), or /model <id>",
	"bot":     "Switch to another bot (a name, or the list); edit, new [name], duplicate, delete, avatar <picture>",
	"skills":  "List and edit the skills",
	"prompts": "List and edit the prompts (the slash commands)",
	"mem":     "The bot's memory files: read, edit, new, delete",
	"files":   "Browse what the bots have written",
	"search":  "Search the chats of this bot (same as Ctrl-R)",
	"sidebar": "Hide or show the list of bots and chats (same as Ctrl-B)",
	"theme":   "The colours of this client: a theme's name, system, or the list with a preview (kept in config.toml)",
	"logout":  "Forget the stored password and quit",
}

// extraCommands are entries of the completion beside the shared list:
// a second word that is a command of its own here, and the name most
// people type for /effort.
var extraCommands = map[string][]popupItem{
	"temp":   {{label: "/temp list", desc: "The temporary chats open on the server: open one again or end it (/temp end-all ends them all)"}},
	"effort": {{label: "/thinking", desc: "Same as /effort", insert: "/thinking "}},
}

// localCommands are the commands this client runs itself (and the two
// the server runs that may be missing from the bot's list), as the
// completion lists them: the shared list in its order.
var localCommands = buildLocalCommands()

func buildLocalCommands() []popupItem {
	var items []popupItem
	for _, c := range commandSpecs {
		it := popupItem{label: "/" + c.name, desc: c.does}
		if note := commandNotes[c.name]; note != "" {
			it.desc = note
		}
		if c.args != "" {
			it.insert = it.label + " "
		}
		items = append(items, it)
		items = append(items, extraCommands[c.name]...)
	}
	return items
}

// updatePopup recomputes the autocomplete lines from the composer.
func (m *Model) updatePopup() {
	text := m.ta.Value()
	m.popup, m.popupSel = nil, 0
	if !strings.HasPrefix(text, "/") || strings.Contains(text, "\n") {
		return
	}
	name, arg, hasArg := strings.Cut(text, " ")
	switch {
	case !hasArg:
		m.popup = m.commandItems(name)
	case name == "/model":
		m.popup = m.modelItems(arg)
	case name == "/thinking" || name == "/effort":
		m.popup = wordItems(name, arg, client.ThinkingLevels, thinkingLabel)
	case name == "/browser":
		m.popup = wordItems(name, arg, []string{"on", "off"}, func(string) string { return "" })
	case name == "/bot":
		m.popup = m.botItems(arg)
	case name == "/attach" || name == "/lcd":
		root := m.localDir.current
		if name == "/lcd" {
			root = m.localDir.ShellDir(m.laptop.files)
		}
		for _, p := range completePath(strings.TrimSpace(arg), root, name == "/lcd") {
			m.popup = append(m.popup, popupItem{label: p, insert: name + " " + p})
		}
	}
	if len(m.popup) > 50 {
		m.popup = m.popup[:50]
	}
}

// commandItems lists the commands whose name contains what was typed,
// the ones that start with it first.
func (m *Model) commandItems(typed string) []popupItem {
	want := strings.ToLower(strings.TrimPrefix(typed, "/"))
	seen := map[string]bool{}
	var items []popupItem
	add := func(name, desc, hint string) {
		label := "/" + strings.TrimPrefix(name, "/")
		if seen[label] || !strings.Contains(strings.ToLower(label), want) {
			return
		}
		seen[label] = true
		if hint != "" {
			desc += "  (" + hint + ")"
		}
		items = append(items, popupItem{label: label, desc: desc, insert: label + " "})
	}
	for _, c := range m.commands[m.botID] {
		add(c.Name, c.Description, c.Hint)
	}
	for _, c := range localCommands {
		add(c.label, m.localDesc(c), "")
	}
	sort.SliceStable(items, func(i, j int) bool {
		pi := strings.HasPrefix(strings.ToLower(items[i].label), "/"+want)
		pj := strings.HasPrefix(strings.ToLower(items[j].label), "/"+want)
		return pi && !pj
	})
	return items
}

// localDesc is the line of one of this client's commands; one the
// server cannot serve says why instead.
func (m *Model) localDesc(c popupItem) string {
	word, _, _ := strings.Cut(strings.TrimPrefix(c.label, "/"), " ")
	if spec, ok := findCommand(word); ok {
		if why := m.unavailable(spec); why != "" {
			return "unavailable: " + why
		}
	}
	return c.desc
}

// modelItems completes "/model " from the server's model list.
func (m *Model) modelItems(typed string) []popupItem {
	want := strings.ToLower(strings.TrimSpace(typed))
	var items []popupItem
	for _, md := range m.models {
		if !strings.Contains(strings.ToLower(md.ID+" "+md.Name), want) {
			continue
		}
		desc := md.NameAndHost() + " · " + md.Flags()
		if why := unavailable(md); why != "" {
			// Listed with the reason, not hidden: "where is my model" has
			// an answer this way. Choosing it is refused by /model.
			desc += " · unavailable: " + why
		}
		items = append(items, popupItem{label: md.ID, desc: desc, insert: "/model " + md.ID})
	}
	return items
}

// botItems completes "/bot ": the bots, by name or role (the same
// words switchBot takes), then the subcommands, on what is typed.
func (m *Model) botItems(typed string) []popupItem {
	want := strings.ToLower(strings.TrimSpace(typed))
	var items []popupItem
	for _, b := range m.bots {
		name := client.Printable(b.Name)
		if strings.EqualFold(name, strings.TrimSpace(typed)) {
			continue // the one already chosen is not a choice
		}
		if want != "" && !strings.Contains(strings.ToLower(name+" "+b.Role), want) {
			continue
		}
		items = append(items, popupItem{label: name, desc: client.Printable(b.Role), insert: "/bot " + name})
	}
	subs := map[string]string{
		"edit": "Edit this bot's settings", "new": "Create a bot", "duplicate": "Make a copy of this bot",
		"delete": "Delete this bot", "avatar": "Change this bot's picture",
	}
	for _, w := range []string{"edit", "new", "duplicate", "delete", "avatar"} {
		if strings.HasPrefix(w, want) && w != want {
			items = append(items, popupItem{label: w, desc: subs[w], insert: "/bot " + w})
		}
	}
	return items
}

// wordItems completes a command's one argument from a fixed list.
func wordItems(cmd, typed string, words []string, describe func(string) string) []popupItem {
	typed = strings.ToLower(strings.TrimSpace(typed))
	var items []popupItem
	for _, w := range words {
		if strings.HasPrefix(w, typed) && w != typed {
			items = append(items, popupItem{label: w, desc: describe(w), insert: cmd + " " + w})
		}
	}
	return items
}

// popupKey handles the keys the popup takes: it reports whether it
// consumed the key.
func (m *Model) popupKey(msg tea.KeyMsg) (tea.Cmd, bool) {
	switch msg.String() {
	case "up", "ctrl+p":
		// Tab can leave the cycle active after the list has gone empty
		// (a completed command with an argument). Moving then would
		// divide by zero.
		if n := len(m.popup); n > 0 {
			m.popupSel = (m.popupSel + n - 1) % n
		}
		return nil, true
	case "down", "ctrl+n":
		if n := len(m.popup); n > 0 {
			m.popupSel = (m.popupSel + 1) % n
		}
		return nil, true
	case "tab":
		if m.cycle != nil && m.ta.Value() != m.cycleAfter {
			m.cycle = nil // typed on since the last Tab: the cycle is over
		}
		m.tabComplete()
		return nil, true
	case "enter":
		m.cycle = nil
		// A half-typed command name completes; a complete one (or an
		// argument line) is sent as it stands.
		if len(m.popup) > 0 && !m.exactCommand() {
			m.acceptPopup()
			return nil, true
		}
	}
	return nil, false
}

func (m *Model) exactCommand() bool {
	text := strings.TrimSpace(m.ta.Value())
	if strings.Contains(text, " ") {
		return true
	}
	for _, it := range m.popup {
		if it.label == text {
			return true
		}
	}
	return false
}

func (m *Model) acceptPopup() {
	it := m.popup[m.popupSel]
	m.ta.SetValue(it.insert)
	m.updatePopup()
	m.layout()
}

// tabComplete is Tab: the line the popup is on is inserted, and each
// further Tab (while the box holds what the last one inserted) cycles
// through the same lines, as in a shell, wrapping round. Typing any
// other key ends the cycle.
func (m *Model) tabComplete() {
	var it popupItem
	if m.cycle == nil {
		if len(m.popup) == 0 {
			return
		}
		m.cycle = make([]popupItem, len(m.popup))
		copy(m.cycle, m.popup)
		it = m.popup[m.popupSel] // the first Tab is as it was: the chosen line
		m.cycleSel = (m.popupSel + 1) % len(m.cycle)
	} else {
		if len(m.cycle) == 0 {
			return // an empty cycle has no line to insert
		}
		it = m.cycle[m.cycleSel]
		m.cycleSel = (m.cycleSel + 1) % len(m.cycle)
	}
	m.ta.SetValue(it.insert)
	m.cycleAfter = it.insert
	m.updatePopup()
	m.layout()
}

// popupLines renders the popup above the composer.
func (m *Model) popupLines() []string {
	n := min(len(m.popup), maxPopup)
	start := min(max(0, m.popupSel-maxPopup+1), len(m.popup)-n)
	var lines []string
	for i := start; i < start+n; i++ {
		it := m.popup[i]
		line := it.label
		if it.desc != "" {
			line += "  " + m.st.dim.Render(it.desc)
		}
		if i == m.popupSel {
			line = m.st.sel.Render(" "+it.label+" ") + "  " + m.st.dim.Render(it.desc)
		}
		lines = append(lines, truncate(line, m.mainWidth()))
	}
	return lines
}

func newClientID() string { return bots.NewID() }

// tempFile writes content to a new temporary file and returns its name.
func tempFile(content string) (string, error) { return tempFileIn("", content) }

// tempFileIn is tempFile in a directory of the caller's choice ("":
// the system's): a temporary chat's text goes to memory, see
// tempFileDir.
func tempFileIn(dir, content string) (string, error) {
	f, err := os.CreateTemp(dir, "assistants-*.md")
	if err != nil {
		return "", err
	}
	defer f.Close()
	_, err = f.WriteString(content)
	return f.Name(), err
}
