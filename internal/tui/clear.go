package tui

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// undoable is the chat that /clear moved to the trash, kept until the
// user opens or sends anything else.
type undoable struct {
	bot, chat string
	// listOnly: the chat was not the open one (deleted from the
	// switcher); undo puts it back into the list and opens nothing.
	listOnly bool
}

type (
	clearedMsg struct {
		bot, chat string
		err       error
	}
	restoredMsg struct {
		bot, chat string
		listOnly  bool
		err       error
	}
)

// clearChat is /clear: delete the open chat (it goes to the trash) and
// start a draft with the same bot, so the bot's next answer has no
// earlier context. The bot's memory files are not touched. A draft has
// nothing to delete: it only resets.
func (m *Model) clearChat() tea.Cmd {
	if m.temp != nil {
		return m.clearTemp() // ends it and opens a new temporary chat; no undo
	}
	if m.chatID == "" {
		// Nothing on the server to delete. What a "start fresh" left on
		// screen goes, silently, as in the web UI.
		return m.openChat(m.botID, "")
	}
	bot, chat := m.botID, m.chatID
	m.deleting = chat // the stream's "deleted" is expected: see onClosed
	return func() tea.Msg {
		return clearedMsg{bot: bot, chat: chat, err: m.be.DeleteChat(bot, chat)}
	}
}

// onCleared opens the draft, then tells how to take the chat back. The
// hint is set after openChat, which clears the notice line.
func (m *Model) onCleared(msg clearedMsg) tea.Cmd {
	m.deleting = ""
	if msg.err != nil {
		return m.setNotify("could not clear the chat: "+msg.err.Error(), 8*time.Second)
	}
	if msg.bot != m.botID || msg.chat != m.chatID {
		return nil // the user moved on while the server was working
	}
	cmd := m.openChat(msg.bot, "")
	m.undo = &undoable{bot: msg.bot, chat: msg.chat}
	return tea.Batch(cmd, m.setNotify(textCleared+textUndoHint, 15*time.Second))
}

// undoClear is /undo and Ctrl-Z: take the cleared chat out of the
// trash and reopen it.
func (m *Model) undoClear() tea.Cmd {
	u := m.undo
	if u == nil {
		return m.setNotify("nothing to undo", 3*time.Second)
	}
	return func() tea.Msg {
		return restoredMsg{bot: u.bot, chat: u.chat, listOnly: u.listOnly, err: m.be.RestoreChat(u.bot, u.chat)}
	}
}

func (m *Model) onRestored(msg restoredMsg) tea.Cmd {
	if msg.err != nil {
		return m.setNotify("could not restore the chat: "+msg.err.Error(), 8*time.Second)
	}
	if msg.listOnly {
		m.undo = nil
		return tea.Batch(m.loadChats(msg.bot), m.loadBots(false), m.setNotify("The chat is back in the list.", noticeTime))
	}
	return m.openChat(msg.bot, msg.chat) // clears m.undo
}
