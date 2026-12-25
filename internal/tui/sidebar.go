package tui

import (
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/client"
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

// botLabel is how a bot is named in one line, everywhere in this
// client: the name, and its role after it when it has one
// ("Dr. Lagos · Nutritionist"). Both come from the server and are
// made printable here.
func botLabel(name, role string) string {
	return bots.Label(client.Printable(name), oneLine(client.Printable(role)))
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
		if b.Unread > 0 {
			name += " •" + itoa(b.Unread) // chats with an answer nobody has seen
		}
		name = botLabel(name, b.Role) // the name first: a row that is cut keeps it
		preview := m.st.dim.Render(truncate("   "+botPreview(b), sidebarWidth-1))
		if b.ID == m.botID {
			lines = append(lines, m.st.sel.Render(truncate(" "+name+" ", sidebarWidth-1)))
			lines = append(lines, m.chatRows(b.ID)...)
			continue
		}
		if m.botWaiting(b.ID) {
			// Its browser asks something in one of its chats: that
			// matters more than the last thing it said.
			preview = m.waitingRow()
		}
		lines = append(lines, accentStyle(b.Accent).Render(truncate(" "+name, sidebarWidth-1)), preview)
	}
	lines = append(lines, "")
	if budget := budgetLine(m.info); budget != "" {
		lines = append(lines, m.budgetRows(budget)...)
	}
	if pics := m.info.PicturesText(); pics != "" {
		lines = append(lines, m.st.dim.Render(truncate(" "+pics+" today", sidebarWidth-1)))
	}
	lines = append(lines, m.st.dim.Render(" Ctrl-K switch · ? keys"))
	return strings.Join(lines, "\n")
}

// budgetRows fits the budget line into the panel: with the limit
// written short ("3k") when the full number has no room, and wrapped
// with every row indented when it is a sentence (the used-up notice).
// A plain lipgloss width wrapped "requests" to column 0, onto the rule.
func (m *Model) budgetRows(budget string) []string {
	room := sidebarWidth - 2
	if lipgloss.Width(budget) > room && m.info != nil {
		if used, ok := m.info.Used(); ok && used < 1 {
			budget = "Today: " + itoa(int(m.info.Usage.Requests)) + " of " + shortCount(float64(m.info.Limits.Requests)) + " requests" + costPart(m.info)
		}
	}
	var rows []string
	for _, row := range strings.Split(ansi.Wrap(budget, room, ""), "\n") {
		rows = append(rows, m.st.dim.Render(" "+row))
	}
	return rows
}

func (m *Model) chatRows(botID string) []string {
	var rows []string
	if m.chatID == "" {
		rows = append(rows, m.st.accent.Render(truncate("   + New chat", sidebarWidth-1)))
	}
	for _, t := range m.liveTemps() {
		if t.bot == botID {
			rows = append(rows, m.tempRow(t))
		}
	}
	for i, c := range m.chats[botID] {
		if i >= 15 {
			rows = append(rows, m.st.dim.Render("   …"))
			break
		}
		rows = append(rows, chatRow(m, c))
		if m.waiting[c.ID] && c.ID != m.chatID {
			rows = append(rows, m.waitingRow())
		}
	}
	return rows
}

// tempRow is an open temporary chat of this session above the saved
// chats: with the mark it has everywhere, and when it ends. The server
// lists it nowhere, so without this it could not be seen that it is open.
func (m *Model) tempRow(t *tempChat) string {
	row := truncate("   "+m.tempTitle(t), sidebarWidth-1)
	if t.chat == m.chatID {
		return m.st.accent.Render(row)
	}
	return m.st.dim.Render(row)
}

// tempTitle is "◌ Temporary · 58 min".
func (m *Model) tempTitle(t *tempChat) string {
	if t.expires.IsZero() {
		return tempMark
	}
	left := max(0, int((t.expires.Sub(m.now())+time.Minute-1)/time.Minute))
	return tempMark + " · " + itoa(left) + " min"
}

// waitingRow is the line under a bot or a chat whose browser has asked
// something nobody answered yet.
func (m *Model) waitingRow() string {
	return m.st.errText.Render(truncate("   ! "+client.WaitingForYou, sidebarWidth-1))
}

func chatRow(m *Model, c client.ChatInfo) string {
	title := clockMark(c) + chatTitle(c) // a clock: a scheduled task made this chat
	if c.Running {
		title += " ●"
	}
	row := truncate("   "+title, sidebarWidth-1)
	if c.Unread && c.ID != m.chatID {
		// The dot takes the place of the indent; unread rows are not dim.
		return truncate(" • "+title, sidebarWidth-1)
	}
	if c.ID == m.chatID {
		return m.st.accent.Render(row)
	}
	return m.st.dim.Render(row)
}
