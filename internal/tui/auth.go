package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// authLost is what every 401 leads to: the password was changed on the
// server, or this source was throttled. The chat screen asks for the
// password and goes on, with the composer's text and the open chat as
// they were; quitting to run `assistants login` would lose both.
func (m *Model) authLost() tea.Cmd {
	if m.signingIn {
		return nil // several requests fail at once; one question is enough
	}
	m.reconnecting = false
	if m.opts.SignIn == nil {
		m.tr.Notice("conn", "run `assistants login`: the server refused the password, or there were too many wrong tries (wait a minute)")
		m.refreshView(true)
		return nil
	}
	m.askPassword("The server refused the password. Sign in again:")
	return nil
}

// askPassword opens the password question. Esc leaves it for later:
// the screen stays, and the next refused request asks again.
func (m *Model) askPassword(title string) {
	m.openAsk(title, "Enter signs in · Esc later", "", true, func(password string) tea.Cmd {
		if password = strings.TrimSpace(password); password == "" {
			return nil
		}
		m.signingIn = true // closed, but the answer is still to come
		signIn := m.opts.SignIn
		return func() tea.Msg {
			note, err := signIn(password)
			return signedInMsg{note: note, err: err}
		}
	})
	m.signingIn = true
}

// onSignedIn goes on where the refusal interrupted: the lists are
// loaded again and the open chat is reconnected. A refused password
// asks again with the server's own words (it knows whether the password
// was wrong or too many wrong ones came before it).
func (m *Model) onSignedIn(msg signedInMsg) tea.Cmd {
	m.signingIn = false
	if msg.err != nil {
		m.askPassword(strings.TrimSuffix(errText(msg.err), ".") + ". Try again:")
		return nil
	}
	m.err = ""
	m.tr.RemoveNotice("conn")
	note := strings.TrimSpace("Signed in. " + msg.note)
	cmds := []tea.Cmd{m.loadModels(), m.loadInfo()}
	if len(m.bots) == 0 {
		// Refused at start: nothing is open yet. The note is shown once
		// the first chat is (opening a chat clears the status line).
		m.signedNote = note
		return tea.Batch(append(cmds, m.loadBots(true))...)
	}
	cmds = append(cmds, m.setNotify(note, noticeTime), m.refreshLists())
	if m.chatID != "" && m.conn == nil {
		m.attempt = 0
		cmds = append(cmds, m.dial())
	}
	return tea.Batch(cmds...)
}
