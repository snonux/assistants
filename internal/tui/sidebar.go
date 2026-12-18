package tui

import (
	"strings"

	"github.com/snonux/assistants/internal/client"
)

// sidebarView lists the bots, and under the open bot its chats. A dot
// marks a bot or chat that is answering now.
func (m *Model) sidebarView() string {
	var lines []string
	lines = append(lines, m.st.accent.Render(" assistants"))
	for _, b := range m.bots {
		name := b.Name
		if b.Running > 0 {
			name += " ●"
		}
		if b.ID == m.botID {
			lines = append(lines, m.st.sel.Render(truncate(" "+name+" ", sidebarWidth-1)))
			lines = append(lines, m.chatRows(b.ID)...)
			continue
		}
		lines = append(lines, truncate(" "+name, sidebarWidth-1))
	}
	lines = append(lines, "", m.st.dim.Render(" Ctrl-K switch · ? keys"))
	return strings.Join(lines, "\n")
}

func (m *Model) chatRows(botID string) []string {
	var rows []string
	if m.chatID == "" {
		rows = append(rows, m.st.accent.Render(truncate("   + new chat", sidebarWidth-1)))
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
