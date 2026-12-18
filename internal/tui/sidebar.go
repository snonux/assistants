package tui

import (
	"sort"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/snonux/assistants/internal/client"
)

// sortBots orders the bots by activity, newest first, like the web
// UI's side panel; a bot that never talked counts from its creation.
// Stable, so bots without any date keep the server's order.
func sortBots(list []client.BotSummary) {
	at := func(b client.BotSummary) int64 {
		if b.LastActive != nil {
			return b.LastActive.UnixNano()
		}
		if b.Created.IsZero() {
			return 0
		}
		return b.Created.UnixNano()
	}
	sort.SliceStable(list, func(i, j int) bool { return at(list[i]) > at(list[j]) })
}

// accentStyle tints text with a bot's colour. An accent that is not
// "#rrggbb" (it comes from the server) styles nothing.
func accentStyle(accent string) lipgloss.Style {
	if !client.ValidAccent(accent) {
		return lipgloss.NewStyle()
	}
	return lipgloss.NewStyle().Foreground(lipgloss.Color(accent))
}

// botPreview is the line under a bot's name: what it is doing, or where
// its last conversation stands.
func botPreview(b client.BotSummary) string {
	switch {
	case b.Running > 0:
		return "Answering"
	case b.LastPreview == "":
		return "No chats yet"
	case b.LastRole == "user":
		return "You: " + oneLine(b.LastPreview)
	}
	return oneLine(b.LastPreview)
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// sidebarView lists the bots by activity, each in its colour with a
// preview, and under the open bot its chats. A dot marks a bot or chat
// that is answering now.
func (m *Model) sidebarView() string {
	var lines []string
	lines = append(lines, m.st.accent.Render(" assistants"))
	for _, b := range m.bots {
		name := b.Name
		if b.Running > 0 {
			name += " ●"
		}
		preview := m.st.dim.Render(truncate("   "+botPreview(b), sidebarWidth-1))
		if b.ID == m.botID {
			lines = append(lines, m.st.sel.Render(truncate(" "+name+" ", sidebarWidth-1)))
			lines = append(lines, m.chatRows(b.ID)...)
			continue
		}
		lines = append(lines, accentStyle(b.Accent).Render(truncate(" "+name, sidebarWidth-1)), preview)
	}
	lines = append(lines, "")
	if budget := budgetLine(m.info); budget != "" {
		lines = append(lines, m.st.dim.Render(lipgloss.NewStyle().Width(sidebarWidth-2).Render(" "+budget)))
	}
	lines = append(lines, m.st.dim.Render(" Ctrl-K switch · ? keys"))
	return strings.Join(lines, "\n")
}

func (m *Model) chatRows(botID string) []string {
	var rows []string
	if m.chatID == "" {
		rows = append(rows, m.st.accent.Render(truncate("   + New chat", sidebarWidth-1)))
	}
	for i, c := range m.chats[botID] {
		if i >= 15 {
			rows = append(rows, m.st.dim.Render("   …"))
			break
		}
		rows = append(rows, chatRow(m, c))
	}
	return rows
}

func chatRow(m *Model, c client.ChatInfo) string {
	title := chatTitle(c)
	if c.Running {
		title += " ●"
	}
	row := truncate("   "+title, sidebarWidth-1)
	if c.ID == m.chatID {
		return m.st.accent.Render(row)
	}
	return m.st.dim.Render(row)
}
