package tui

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// Unread marks. The server keeps one read mark per chat; a chat whose
// newest answer is later than the mark is unread, in every client. The
// lists show a dot; showing a chat's newest answer here tells the
// server so (docs/API.md, "Unread").

// readMsg is the server's answer to a read mark.
type readMsg struct{ err error }

// markRead tells the server that the open chat has been seen up to
// now, and clears the dot here without waiting for the next list.
func (m *Model) markRead() tea.Cmd {
	if !m.info.Supports(2) || m.chatID == "" || m.temp != nil {
		// An older server has no marks: nothing to say, and no error to
		// show. A temporary chat is never unread.
		return nil
	}
	bot, chat, be := m.botID, m.chatID, m.be
	for i := range m.chats[bot] {
		if m.chats[bot][i].ID == chat {
			m.chats[bot][i].Unread = false
		}
	}
	return func() tea.Msg {
		_, err := be.MarkRead(bot, chat, time.Time{})
		return readMsg{err: err}
	}
}

// onRead fetches the bots again: their unread counts changed. A mark
// that failed is tried again with the next answer; it is not worth a
// message.
func (m *Model) onRead(msg readMsg) tea.Cmd {
	if msg.err != nil {
		return nil
	}
	return m.loadBots(false)
}

// unreadDot marks a row of a list.
func unreadDot(unread bool) string {
	if unread {
		return "• "
	}
	return ""
}
