package tui

import (
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// dividerKey marks the notice item that separates the earlier
// conversation from the new one.
const dividerKey = "divider"

// hasMessages reports whether the open chat holds a conversation.
func (m *Model) hasMessages() bool {
	for _, it := range m.tr.Items {
		if it.Kind == KindUser || it.Kind == KindAssistant {
			return true
		}
	}
	return false
}

// modelCommand is "/model <id>". On a chat with messages the model
// change is a choice: the server keeps the context when it switches
// (pi continues the conversation on the new model), which may not be
// wanted, so ask. Without messages it just switches.
func (m *Model) modelCommand(id string) (tea.Cmd, bool) {
	if md, ok := m.modelByID(id); ok && unavailable(md) != "" {
		return m.setNotify(m.nameOf(id)+" is unavailable: "+unavailable(md), noticeTime), true
	}
	if !m.hasMessages() {
		return m.switchWithoutAsking(id)
	}
	m.switchTo, m.mode = id, modeModelAsk
	m.layout()
	return nil, true
}

// switchWithoutAsking changes the model of a chat or draft that has no
// conversation. A draft has no server chat yet: the model is kept and
// applied when the chat is created.
func (m *Model) switchWithoutAsking(id string) (tea.Cmd, bool) {
	if m.chatID == "" {
		m.freshModel, m.chatModel = id, id
		return m.setNotify("Model: "+m.nameAndHost(id), 4*time.Second), true
	}
	return nil, false // an empty existing chat: the server's /model command
}

// modelAskKey answers "continue or start fresh".
func (m *Model) modelAskKey(msg tea.KeyMsg) tea.Cmd {
	id := m.switchTo
	m.mode, m.switchTo = modeChat, ""
	m.layout()
	switch strings.ToLower(msg.String()) {
	case "c":
		return m.sendText("/model " + id) // the server switches and keeps the context
	case "f":
		return m.startFresh(id)
	}
	return nil // Esc or any other key cancels
}

// startFresh opens a draft chat of the same bot that will use the new
// model with an empty context. The old messages stay on screen above a
// divider, so they can still be read and copied; they are display-only
// and are gone when the TUI is left or another chat is opened.
func (m *Model) startFresh(id string) tea.Cmd {
	old := m.modelName()
	kept := append(append([]Item(nil), m.earlier...), m.tr.Items...)
	kept = append(kept, Item{Kind: KindNotice, Key: dividerKey, Done: true,
		Text: textEarlierConversation(old)})
	cmd := m.openChat(m.botID, "")
	m.earlier, m.freshModel, m.chatModel = kept, id, id
	m.refreshView(true)
	return tea.Batch(cmd, m.setNotify("New chat with "+m.nameAndHost(id), 4*time.Second))
}
