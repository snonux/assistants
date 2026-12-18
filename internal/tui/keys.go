package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/snonux/assistants/internal/client"
)

// handleKey routes a key press: an open overlay gets it first, then the
// global shortcuts, then the autocomplete popup, then the composer.
func (m *Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.err != "" || m.noBots {
		if msg.String() == "ctrl+c" || msg.String() == "q" || msg.String() == "esc" {
			return m, tea.Quit
		}
		return m, nil
	}
	switch m.mode {
	case modeSwitcher:
		return m, m.switcherKey(msg)
	case modeSearch:
		return m, m.searchKey(msg)
	case modeHelp:
		m.mode = modeChat
		m.layout()
		return m, nil
	case modeDialog:
		return m, m.dialogKey(msg)
	case modeOffer:
		return m, m.offerKey(msg)
	case modeModelAsk:
		return m, m.modelAskKey(msg)
	}
	if cmd, handled := m.modalKey(msg); handled {
		return m, cmd
	}
	if cmd, handled := m.globalKey(msg); handled {
		return m, cmd
	}
	if len(m.popup) > 0 {
		if cmd, handled := m.popupKey(msg); handled {
			return m, cmd
		}
	}
	return m.composerKey(msg)
}

// globalKey handles the shortcuts that work whatever the composer holds.
func (m *Model) globalKey(msg tea.KeyMsg) (tea.Cmd, bool) {
	empty := m.ta.Value() == ""
	switch msg.String() {
	case "ctrl+c":
		return m.ctrlC(), true
	case "esc":
		return m.escape(), true
	case "ctrl+b":
		m.showSidebar, m.sidebarSet = !m.sidebarVisible(), true
		m.layout()
		return nil, true
	case "ctrl+n":
		return m.openChat(m.botID, ""), true
	case "ctrl+k":
		return m.openSwitcher(), true
	case "ctrl+r":
		m.openSearch()
		return nil, true
	case "ctrl+e":
		return m.editComposer(), true
	case "ctrl+y":
		return m.copyAnswer(), true
	case "ctrl+z":
		if m.undo != nil { // only right after /clear; otherwise the key is not ours
			return m.undoClear(), true
		}
	case "ctrl+o":
		m.showTools = !m.showTools
		m.refreshView(false)
		return nil, true
	case "ctrl+t":
		m.showThinking = !m.showThinking
		m.refreshView(false)
		return nil, true
	case "pgup", "pgdown", "home", "end":
		return nil, m.scrollKey(msg.String(), empty)
	case "alt+up":
		return m.stepChat(-1), true
	case "alt+down":
		return m.stepChat(1), true
	case "?":
		if empty {
			m.mode = modeHelp
			m.layout()
			return nil, true
		}
	case "r":
		if empty && m.fatal != "" && m.lastPrompt != "" {
			return m.retry(), true
		}
	}
	return nil, false
}

// scrollKey scrolls the transcript and reports whether it took the key.
// Home and End move the cursor when the composer holds text, so only an
// empty composer gives them to the transcript.
func (m *Model) scrollKey(key string, composerEmpty bool) bool {
	switch key {
	case "pgup":
		m.vp.ScrollUp(max(1, m.vp.Height-1))
	case "pgdown":
		m.vp.ScrollDown(max(1, m.vp.Height-1))
	case "home", "end":
		if !composerEmpty {
			return false
		}
		if key == "home" {
			m.vp.GotoTop()
		} else {
			m.vp.GotoBottom()
		}
	}
	return true
}

// ctrlC quits on the second press within two seconds. It never stops
// a run: that is Esc, so a habit of hitting Ctrl-C does not lose an
// answer.
func (m *Model) ctrlC() tea.Cmd {
	if m.quitArmed {
		m.closeConn()
		return tea.Quit
	}
	m.quitArmed = true
	return tea.Batch(m.setNotify("press Ctrl-C again to quit", 2*time.Second),
		tea.Tick(2*time.Second, func(time.Time) tea.Msg { return disarmQuitMsg{} }))
}

// escape closes a popup, else stops the run in flight.
func (m *Model) escape() tea.Cmd {
	if len(m.popup) > 0 {
		m.popup = nil
		m.layout()
		return nil
	}
	if (m.running || m.starting) && (m.conn == nil || !m.connected) {
		// Disconnected: remember the Stop and send it after the next
		// opening that shows the run still going.
		m.abortWanted = true
		return m.setNotify("stopping when reconnected", 5*time.Second)
	}
	if (m.running || m.starting) && m.conn != nil {
		conn := m.conn
		return tea.Batch(func() tea.Msg { return sentMsg{err: conn.Abort()} }, m.setNotify("stopping…", 3*time.Second))
	}
	return nil
}

// composerKey handles Enter and passes everything else to the textarea.
func (m *Model) composerKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Type == tea.KeyEnter && !msg.Alt {
		return m, m.submit()
	}
	if m.modalNormal() {
		return m, nil // the textarea only stores the text outside insert mode
	}
	if msg.Type == tea.KeyBackspace && m.ta.Value() == "" && len(m.atts) > 0 {
		m.atts = m.atts[:len(m.atts)-1]
		m.layout()
		return m, nil
	}
	if msg.Paste && msg.Type == tea.KeyRunes {
		if path := pastedFile(string(msg.Runes)); path != "" {
			m.offer, m.mode = path, modeOffer
			m.layout()
			return m, nil
		}
	}
	var cmd tea.Cmd
	m.ta, cmd = m.ta.Update(msg)
	m.updatePopup()
	m.layout()
	return m, cmd
}

// pastedFile returns the path when a paste is exactly one existing file.
func pastedFile(text string) string {
	text = strings.TrimSpace(text)
	text = strings.Trim(text, "'\"")
	text = strings.TrimPrefix(text, "file://")
	if text == "" || strings.ContainsAny(text, "\n\r") {
		return ""
	}
	p := expandHome(text)
	if !filepath.IsAbs(p) {
		return ""
	}
	if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
		return p
	}
	return ""
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[1:])
		}
	}
	return p
}

// submit sends the composer's text, or runs a local slash command.
func (m *Model) submit() tea.Cmd {
	text := strings.TrimSpace(m.ta.Value())
	if text == "" && len(m.atts) == 0 {
		return nil
	}
	if cmd, local := m.localCommand(text); local {
		m.ta.Reset()
		m.resetKeys()
		m.popup = nil
		m.layout()
		return cmd
	}
	for _, a := range m.atts {
		if a.state == attUploading {
			return m.setNotify("an upload is still running", 3*time.Second)
		}
	}
	m.ta.Reset()
	m.resetKeys()
	m.popup = nil
	cmd := m.sendText(text)
	m.layout()
	return cmd
}

// localCommand handles the slash commands that never reach the server.
func (m *Model) localCommand(text string) (tea.Cmd, bool) {
	name, arg, _ := strings.Cut(text, " ")
	arg = strings.TrimSpace(arg)
	switch name {
	case "/new":
		return m.openChat(m.botID, ""), true
	case "/model":
		if arg != "" {
			return m.modelCommand(arg)
		}
	case "/keys":
		return m.keysCommand(arg), true
	case "/edit":
		return m.editComposer(), true
	case "/clear":
		return m.clearChat(), true
	case "/undo":
		return m.undoClear(), true
	case "/quit", "/exit":
		m.closeConn()
		return tea.Quit, true
	case "/attach":
		if arg == "" {
			return m.setNotify("usage: /attach <path>", 4*time.Second), true
		}
		return m.attach(expandHome(arg)), true
	}
	return nil, false
}

// sendText puts the message on screen as "sending" and sends it; a
// draft creates its chat first.
func (m *Model) sendText(text string) tea.Cmd {
	var ids []string
	var shown []Attachment
	for _, a := range m.atts {
		if a.state == attReady {
			ids = append(ids, a.id)
			shown = append(shown, Attachment{ID: a.id, Name: a.name, Kind: a.kind})
		}
	}
	m.atts = nil
	clientID := newClientID()
	m.fatal, m.lastPrompt = "", text
	m.tr.AddLocalUser(clientID, text, shown)
	m.outbox[clientID] = outgoing{text: text, atts: ids}
	m.refreshView(true)
	if m.chatID == "" {
		return m.createChatFor(clientID)
	}
	return m.sendPrompt(clientID, m.outbox[clientID])
}

// createChatFor makes the server chat of a draft; the prompt follows
// when the stream has opened (the outbox is flushed by the opening).
func (m *Model) createChatFor(string) tea.Cmd {
	if m.draftSent {
		return nil
	}
	m.draftSent = true
	gen, bot, model := m.gen, m.botID, m.freshModel
	return func() tea.Msg {
		info, err := m.be.CreateChat(bot)
		if err == nil && model != "" {
			// "start fresh": the new chat gets the model before the
			// first prompt, so that prompt already runs on it.
			err = m.be.SetModel(bot, info.ID, model)
		}
		return chatCreatedMsg{gen: gen, bot: bot, info: info, err: err}
	}
}

func (m *Model) onChatCreated(msg chatCreatedMsg) tea.Cmd {
	if msg.gen != m.gen {
		return nil
	}
	if msg.err != nil {
		m.draftSent = false
		for id := range m.outbox {
			m.tr.FailSend(id, msg.err.Error())
		}
		m.outbox = map[string]outgoing{}
		m.refreshView(true)
		return m.setNotify("could not create the chat: "+msg.err.Error(), 8*time.Second)
	}
	m.chatID = msg.info.ID
	if m.opts.SaveLast != nil {
		m.opts.SaveLast(m.botID, m.chatID)
	}
	m.chats[m.botID] = append([]client.ChatInfo{{Info: *msg.info}}, m.chats[m.botID]...)
	return m.dial()
}

// retry sends the last message again after a fatal error.
func (m *Model) retry() tea.Cmd {
	text := m.lastPrompt
	m.tr.RemoveNotice("fatal")
	m.fatal = ""
	return m.sendText(text)
}

// editComposer opens $EDITOR on the composer's text.
func (m *Model) editComposer() tea.Cmd {
	name, err := tempFile(m.ta.Value())
	if err != nil {
		return m.setNotify(err.Error(), 5*time.Second)
	}
	return m.runEditor(name, "")
}

// runEditor suspends the TUI and runs the editor on a file.
func (m *Model) runEditor(file, dialogID string) tea.Cmd {
	editor := strings.Fields(m.opts.Editor)
	if len(editor) == 0 {
		editor = []string{"vi"}
	}
	cmd := exec.Command(editor[0], append(editor[1:], file)...)
	return tea.ExecProcess(cmd, func(err error) tea.Msg {
		data, rerr := os.ReadFile(file)
		_ = os.Remove(file)
		if err == nil {
			err = rerr
		}
		return editorDoneMsg{text: strings.TrimRight(string(data), "\n"), err: err, id: dialogID}
	})
}

func (m *Model) onEditorDone(msg editorDoneMsg) tea.Cmd {
	if msg.id != "" {
		return m.answerDialog(msg.id, msg.err, map[string]any{"value": msg.text})
	}
	if msg.err != nil {
		return m.setNotify("editor: "+msg.err.Error(), 5*time.Second)
	}
	m.ta.SetValue(msg.text)
	if m.keys.on {
		m.keys.st = m.keys.st.SetText(msg.text)
	}
	m.layout()
	return nil
}

// stepChat opens the previous (-1) or next (+1) chat of the open bot in
// the sidebar's order.
func (m *Model) stepChat(d int) tea.Cmd {
	list := m.chats[m.botID]
	if len(list) == 0 {
		return nil
	}
	idx := -1
	for i, c := range list {
		if c.ID == m.chatID {
			idx = i
		}
	}
	idx += d
	if idx < 0 || idx >= len(list) {
		return nil
	}
	return m.openChat(m.botID, list[idx].ID)
}
