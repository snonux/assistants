package tui

import (
	"os"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/snonux/assistants/internal/bots"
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
	{label: "/edit", desc: "Edit the message in $EDITOR (same as Ctrl-E)"},
	{label: "/keys", desc: "Editor keys: standard, vi or helix", insert: "/keys "},
	{label: "/clear", desc: "Delete this chat and start fresh (undo with /undo)"},
	{label: "/undo", desc: "Bring back the chat /clear deleted"},
	{label: "/attach", desc: "Attach a file", insert: "/attach "},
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
		if !md.Available || !strings.Contains(strings.ToLower(md.ID+" "+md.Name), want) {
			continue
		}
		desc := md.Name
		if md.Simulated {
			desc += " (simulated, slow)"
		}
		items = append(items, popupItem{label: md.ID, desc: desc, insert: "/model " + md.ID})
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
func tempFile(content string) (string, error) {
	f, err := os.CreateTemp("", "assistants-*.md")
	if err != nil {
		return "", err
	}
	defer f.Close()
	_, err = f.WriteString(content)
	return f.Name(), err
}
