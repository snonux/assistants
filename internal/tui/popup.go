package tui

import (
	"os"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/snonux/assistants/internal/bots"
	"github.com/snonux/assistants/internal/client"
)

// popupItem is one line of the autocomplete popup.
type popupItem struct {
	label, desc string
	insert      string // what the composer holds after Tab
}

const maxPopup = 6

// localCommands are the slash commands handled here or by the server
// that may be missing from the bot's list.
var localCommands = []popupItem{
	{label: "/new", desc: "Start a new chat (a draft until you send)"},
	{label: "/temp", desc: "A temporary chat: not saved on this server, in no list, gone when it ends (still sent to the model provider)"},
	{label: "/temp list", desc: "The temporary chats open on the server: open one again or end it (/temp end-all ends them all)"},
	{label: "/end", desc: "End this temporary chat now; nothing of it is kept"},
	{label: "/edit", desc: "Edit your last message in a branch (same as ↑ in an empty box)"},
	{label: "/editor", desc: "Write the message in $EDITOR (same as Ctrl-E)"},
	{label: "/speak", desc: "Read the last answer aloud; on|off for every new answer", insert: "/speak "},
	{label: "/open", desc: "Show a picture of this chat in the viewer: /open [n]", insert: "/open "},
	{label: "/save", desc: "Write a picture of this chat to a file: /save [n] [path]; a file the bot wrote: /save file [n] [path]", insert: "/save "},
	{label: "/view", desc: "Read a file an answer wrote (▤), Markdown rendered: /view [n]", insert: "/view "},
	{label: "/schedules", desc: "Tasks the bot gets at set times: list, new, edit, run now; /schedules all for every bot", insert: "/schedules "},
	{label: "/export", desc: "Save this chat as Markdown: /export [--tools] [path]", insert: "/export "},
	{label: "/share", desc: "A public link to the last answer, or /share chat [--days N] [--photos]", insert: "/share "},
	{label: "/shares", desc: "List the public links; revoke one"},
	{label: "/keys", desc: "Editor keys: standard, vi or helix (saved for all clients)", insert: "/keys "},
	{label: "/clear", desc: "Clear this conversation and start with a fresh context (undo with /undo)"},
	{label: "/undo", desc: "Bring back the chat that was cleared or deleted"},
	{label: "/attach", desc: "Attach a file", insert: "/attach "},
	{label: "/later", desc: "Send for after the answer in flight (same as Ctrl-L)", insert: "/later "},
	{label: "/retry", desc: "Send again what failed or got no answer (same as r)"},
	{label: "/discard", desc: "Drop the message that was not sent"},
	{label: "/copy", desc: "Choose a message, code block or link to copy (same as Ctrl-X)"},
	{label: "/model", desc: "Pick a model (Alt-M), or /model <id>", insert: "/model "},
	{label: "/thinking", desc: "How much the model reasons in this chat", insert: "/thinking "},
	{label: "/effort", desc: "Same as /thinking", insert: "/effort "},
	{label: "/bot", desc: "Edit this bot; new <name>, duplicate, delete, avatar <picture>", insert: "/bot "},
	{label: "/skills", desc: "List and edit the skills"},
	{label: "/prompts", desc: "List and edit the prompts (the slash commands)"},
	{label: "/mem", desc: "The bot's memory files: read, edit, new, delete", insert: "/mem "},
	{label: "/files", desc: "Browse what the bots have written", insert: "/files "},
	{label: "/usage", desc: "Today's requests, tokens, cost and pictures against the limits"},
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
	case name == "/bot":
		m.popup = wordItems(name, arg, []string{"edit", "new", "duplicate", "delete", "avatar"}, func(string) string { return "" })
	case name == "/attach":
		for _, p := range completePath(strings.TrimSpace(arg)) {
			m.popup = append(m.popup, popupItem{label: p, insert: "/attach " + p})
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
		add(c.label, c.desc, "")
	}
	sort.SliceStable(items, func(i, j int) bool {
		pi := strings.HasPrefix(strings.ToLower(items[i].label), "/"+want)
		pj := strings.HasPrefix(strings.ToLower(items[j].label), "/"+want)
		return pi && !pj
	})
	return items
}

// modelItems completes "/model " from the server's model list.
func (m *Model) modelItems(typed string) []popupItem {
	want := strings.ToLower(strings.TrimSpace(typed))
	var items []popupItem
	for _, md := range m.models {
		if !strings.Contains(strings.ToLower(md.ID+" "+md.Name), want) {
			continue
		}
		desc := md.Name + " · " + md.Flags()
		if why := unavailable(md); why != "" {
			// Listed with the reason, not hidden: "where is my model" has
			// an answer this way. Choosing it is refused by /model.
			desc += " · unavailable: " + why
		}
		items = append(items, popupItem{label: md.ID, desc: desc, insert: "/model " + md.ID})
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
		m.popupSel = (m.popupSel + len(m.popup) - 1) % len(m.popup)
		return nil, true
	case "down", "ctrl+n":
		m.popupSel = (m.popupSel + 1) % len(m.popup)
		return nil, true
	case "tab":
		m.acceptPopup()
		return nil, true
	case "enter":
		// A half-typed command name completes; a complete one (or an
		// argument line) is sent as it stands.
		if !m.exactCommand() {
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
