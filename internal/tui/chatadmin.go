package tui

import (
	"cmp"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/client"
)

// Rename and delete for a chat that is not open, from the switcher
// (Ctrl-K, then Ctrl-R or Ctrl-D on a chat's row). The web UI has the
// two as buttons on each row of its chat list.

// continueWithin: a bot's last chat is continued when it is this
// fresh; older than that, opening the bot starts a new one (the rule of
// all clients: chatToContinue in web/src/util.ts and the Android app).
const continueWithin = 6 * time.Hour

// continueChat is the chat that opening a bot leads to: one with an
// unread answer, however old, else its last one if that is recent, else
// "" (a new draft). Unread goes first because the list shows the count:
// an empty chat behind it looks as if the history were lost.
func (m *Model) continueChat(b client.BotSummary) string {
	if b.Unread > 0 {
		// A server that only counts: the last chat is the best guess.
		return cmp.Or(b.UnreadChat, b.LastChat)
	}
	if b.LastChat != "" && b.LastActive != nil && m.now().Sub(*b.LastActive) < continueWithin {
		return b.LastChat
	}
	return ""
}

// chatInfo finds a chat in the loaded lists.
func (m *Model) chatInfo(botID, chatID string) (client.ChatInfo, bool) {
	for _, c := range m.chats[botID] {
		if c.ID == chatID {
			return c, true
		}
	}
	return client.ChatInfo{}, false
}

// renameChat asks for a chat's new name.
func (m *Model) renameChat(botID, chatID string) tea.Cmd {
	info, _ := m.chatInfo(botID, chatID)
	m.openAsk("Name of this chat", "", info.Name, false, func(name string) tea.Cmd {
		if name = strings.TrimSpace(name); name == "" || name == info.Name {
			return nil
		}
		return m.do("rename", func() (func() tea.Cmd, error) {
			err := m.be.RenameChat(botID, chatID, name)
			return func() tea.Cmd { return m.loadChats(botID) }, err
		})
	})
	return nil
}

// deleteAction names the deletion of a chat for do and onAction.
const deleteAction = "delete the chat"

// deleteChat removes at once and offers to take it back: no question
// before, an undo after (as the web UI). The open chat becomes a draft.
func (m *Model) deleteChat(botID, chatID string) tea.Cmd {
	name := "chat"
	if info, ok := m.chatInfo(botID, chatID); ok {
		name = chatTitle(info) // as the lists show it: the name, else how it began
	}
	if botID == m.botID && chatID == m.chatID {
		m.deleting = chatID // the stream's "deleted" is expected: see onClosed
	}
	return m.do(deleteAction, func() (func() tea.Cmd, error) {
		err := m.be.DeleteChat(botID, chatID)
		return func() tea.Cmd {
			m.deleting = ""
			cmds := []tea.Cmd{m.loadChats(botID), m.loadBots(false)}
			open := botID == m.botID && chatID == m.chatID
			if open {
				cmds = append(cmds, m.openChat(botID, "")) // clears m.undo, so before it is set
			}
			m.undo = &undoable{bot: botID, chat: chatID, listOnly: !open}
			return tea.Batch(append(cmds, m.setNotify(`Deleted "`+name+`"`+textUndoHint, 15*time.Second))...)
		}, err
	})
}

// switcherAdmin handles the two keys on a chat's row; ok is false for
// any other key or row.
func (m *Model) switcherAdmin(key string, e switchEntry) (cmd tea.Cmd, ok bool) {
	if key != "ctrl+r" && key != "ctrl+d" {
		return nil, false
	}
	if e.isBot || e.newChat || e.chat == "" {
		return m.setNotify("pick a chat's row to rename or delete it", 4*time.Second), true
	}
	m.mode = modeChat
	m.layout()
	if key == "ctrl+r" {
		return m.renameChat(e.bot, e.chat), true
	}
	return m.deleteChat(e.bot, e.chat), true
}
