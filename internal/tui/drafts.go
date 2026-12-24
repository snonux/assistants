package tui

import (
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// The composer's text belongs to the chat it was written in, as in the
// web UI: switching chats swaps it, and it survives a restart. Without
// the two options (tests, an embedding that does not want it) nothing
// is swapped and the text simply stays in the composer.

// draftKeyOf names a chat's draft: the chat id, or "new:<bot>" for a
// chat that has not begun.
func draftKeyOf(botID, chatID string) string {
	if chatID != "" {
		return chatID
	}
	return "new:" + botID
}

// saveDraftNow writes the composer's text under the key it belongs to,
// if it changed since the last write.
func (m *Model) saveDraftNow() {
	if m.opts.SaveDraft == nil || m.draftKey == "" || m.draftText() == m.draftSaved {
		return
	}
	m.draftSaved = m.draftText()
	if strings.HasPrefix(strings.TrimSpace(m.draftSaved), "!") {
		m.draftSaved = ""
	}
	m.opts.SaveDraft(m.draftKey, m.draftSaved)
}

// swapDraft is called when another chat opens: the text of the chat
// that is left was saved by the caller; this loads the new chat's.
func (m *Model) swapDraft(botID, chatID string) {
	if m.temp != nil {
		// A temporary chat's text is kept in memory only: without a key
		// nothing here writes it.
		m.draftKey, m.draftSaved = "", ""
		m.setComposer(m.temp.draft)
		return
	}
	m.draftKey = draftKeyOf(botID, chatID)
	if m.opts.LoadDraft == nil {
		return
	}
	m.draftSaved = m.opts.LoadDraft(m.draftKey)
	m.ta.SetValue(m.draftSaved)
	if m.keys.on {
		m.keys.st = m.keys.st.SetText(m.draftSaved)
	}
}

// draftMoved renames the draft when a new chat got its id: what was
// "new:<bot>" is now that chat's, and the bot's next new chat starts
// empty.
func (m *Model) draftMoved(botID, chatID string) {
	if m.opts.SaveDraft != nil {
		m.opts.SaveDraft(draftKeyOf(botID, ""), "")
	}
	m.draftKey, m.draftSaved = chatID, ""
}

// draftChanged runs after every key: a second after the last change
// the text is written. Not per key: the state file is rewritten whole.
func (m *Model) draftChanged() tea.Cmd {
	if m.opts.SaveDraft == nil || m.draftKey == "" || m.draftText() == m.draftSaved {
		return nil
	}
	m.draftID++
	id := m.draftID
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return draftTickMsg{id: id} })
}

func (m *Model) onDraftTick(msg draftTickMsg) {
	if msg.id == m.draftID {
		m.saveDraftNow()
	}
}
