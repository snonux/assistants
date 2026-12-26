package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/modal"
)

// handleKey routes a key press: an open overlay gets it first, then the
// global shortcuts, then the autocomplete popup, then the composer.
func (m *Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.mode == modeAsk && m.signingIn {
		return m, m.askKey(msg) // the password question works without a chat, too
	}
	if m.err != "" || m.noBots {
		if m.mode == modeConfirm {
			return m, m.confirmKey(msg)
		}
		if msg.Type == tea.KeyF7 && m.opts.OtherServer != "" {
			return m, m.offerServerSwitch()
		}
		if msg.String() == "ctrl+c" || msg.String() == "q" || msg.String() == "esc" {
			return m, tea.Quit
		}
		return m, nil
	}
	if msg.Type == tea.KeyEsc {
		if cmd, stopped := m.stopSpeech(); stopped {
			return m, cmd // Esc during a reading stops the reading, wherever the screen is
		}
	}
	if m.mem != nil {
		return m, m.memEditKey(msg) // the memory editor has the whole keyboard
	}
	if m.viewer != nil && !(m.mode == modeAsk && m.signingIn) {
		return m, m.viewerKey(asText(msg)) // and so has a file being read
	}
	if m.group != nil && m.mode == modeChat {
		return m, m.groupKey(msg) // the group chat too; its settings are an ordinary list
	}
	typed := msg // the modal core takes a burst apart into its keys
	msg = asText(msg)
	if cmd, open := m.overlayKey(msg); open {
		return m, cmd
	}
	if cmd, handled := m.confirmCardKey(msg); handled {
		return m, cmd // the browser's question has the keyboard until it is answered
	}
	if m.arrowKey(msg.String()) {
		return m, nil
	}
	if cmd, handled := m.modalKey(typed); handled {
		return m, cmd
	}
	if cmd, handled := m.globalKey(msg); handled {
		return m, cmd
	}
	if len(m.popup) > 0 || m.cycle != nil {
		if cmd, handled := m.popupKey(msg); handled {
			return m, cmd
		}
	}
	return m.composerKey(msg)
}

// overlayKey gives the key to the overlay that is open; open is false
// when there is none.
func (m *Model) overlayKey(msg tea.KeyMsg) (cmd tea.Cmd, open bool) {
	switch m.mode {
	case modeSwitcher:
		return m.switcherKey(msg), true
	case modeSearch:
		return m.searchKey(msg), true
	case modeHelp:
		m.helpKey(msg)
		return nil, true
	case modeDialog:
		return m.dialogKey(msg), true
	case modeOffer:
		return m.offerKey(msg), true
	case modeModelAsk:
		return m.modelAskKey(msg), true
	case modePicker:
		return m.pickerKey(msg), true
	case modeAsk:
		return m.askKey(msg), true
	case modeConfirm:
		return m.confirmKey(msg), true
	case modeSelect:
		return m.selectKey(msg), true
	}
	return nil, false
}

// asText marks several characters that arrived as one key message
// (fast typing, a paste the terminal did not bracket, an input method)
// as pasted text. Bubble Tea names such a message by its characters,
// so the typed word "delete" was taken for the Delete key by the text
// box, and "end", "home" or "esc" for those keys here. A paste is
// written as "[delete]" and matches no key.
func asText(msg tea.KeyMsg) tea.KeyMsg {
	if msg.Type == tea.KeyRunes && len(msg.Runes) > 1 && !msg.Alt {
		msg.Paste = true
	}
	return msg
}

func (m *Model) offerServerSwitch() tea.Cmd {
	if m.opts.OtherServer == "" {
		return m.setNotify("Add a secondary server with assistants login --secondary-url URL and unset ASSISTANTS_URL", 2*noticeTime)
	}
	if len(m.liveTemps()) != 0 {
		return m.setNotify("End temporary chats before switching servers", 2*noticeTime)
	}
	m.openConfirmStrict("Switch server?", client.Printable(m.opts.OtherServer), func() tea.Cmd {
		m.switchServer = true
		m.shutdown()
		return tea.Quit
	})
	return nil
}

// globalKey handles the shortcuts that work whatever the composer holds.
func (m *Model) globalKey(msg tea.KeyMsg) (tea.Cmd, bool) {
	empty := m.ta.Value() == ""
	switch msg.String() {
	case "f8":
		return m.timeline(), true
	case "f7":
		return m.offerServerSwitch(), true
	case "f6":
		return m.toggleDirect(), true
	case "ctrl+c", "esc":
		if m.shell.cancel != nil {
			m.shell.cancel()
			return nil, true
		}
		if msg.String() == "esc" {
			return m.escape(), true
		}
		return m.ctrlC(), true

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
	case "ctrl+e", "ctrl+y", "ctrl+x", "ctrl+l", "alt+m", "ctrl+z", "alt+e":
		return m.messageKey(msg.String())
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
		if empty {
			return m.retryKey()
		}
	}
	return nil, false
}

// messageKey handles the shortcuts about a message: writing it,
// copying one, sending it for later, choosing who answers it, taking
// the last one back.
func (m *Model) messageKey(key string) (tea.Cmd, bool) {
	switch key {
	case "ctrl+e":
		return m.editComposer(), true
	case "ctrl+y":
		return m.copyAnswer(), true
	case "ctrl+x":
		return m.enterSelect(), true
	case "ctrl+l":
		return m.submit(true), true // "later": after the run, not into it
	case "alt+m":
		return m.pickChatModel(), true
	case "ctrl+z":
		if m.undo != nil { // only right after a delete; otherwise the key is not ours
			return m.undoClear(), true
		}
	case "alt+e":
		// Not a plain arrow: Up is what a hand (and the mouse wheel, in
		// most terminals) uses to scroll.
		return m.pickEdit(), true
	}
	return nil, false
}

// arrowLines is how far an arrow key scrolls: a few lines, where PgUp
// and PgDn move a screen. (Most terminals also send arrows for the mouse
// wheel, since the program does not take the mouse.)
const arrowLines = 3

// arrowKey gives Up and Down to the conversation, unless they have
// something to do in the message box: a completion to choose, or a line
// of the text to go to.
func (m *Model) arrowKey(key string) bool {
	if len(m.popup) > 0 || m.cursorCanMove(key) {
		return false
	}
	switch key {
	case "up":
		m.vp.ScrollUp(arrowLines)
	case "down":
		m.vp.ScrollDown(arrowLines)
		m.unseen = m.unseen && !m.vp.AtBottom()
	default:
		return false
	}
	return true
}

// cursorCanMove reports whether the text has a row above (up) or below
// (down) the cursor. A long line that is wrapped is several rows.
func (m *Model) cursorCanMove(key string) bool {
	if st := m.keys.st; m.modalNormal() {
		// The core has the cursor then. A half-typed command ("2") and a
		// selection are its business altogether.
		if st.Mode != modal.Normal || st.Pending != "" {
			return true
		}
		cursor := min(st.Cursor, len(st.Text))
		return key == "up" && slices.Contains(st.Text[:cursor], '\n') ||
			key == "down" && slices.Contains(st.Text[cursor:], '\n')
	}
	at := m.ta.LineInfo()
	switch key {
	case "up":
		return m.ta.Line() > 0 || at.RowOffset > 0
	case "down":
		return m.ta.Line() < m.ta.LineCount()-1 || at.RowOffset < at.Height-1
	}
	return false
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
		m.unseen = m.unseen && !m.vp.AtBottom()
	case "home", "end":
		if !composerEmpty {
			return false
		}
		if key == "home" {
			m.vp.GotoTop()
		} else {
			m.vp.GotoBottom()
			m.unseen = false
		}
	}
	return true
}

// ctrlC quits on the second press within two seconds. It never stops
// a run: that is Esc, so a habit of hitting Ctrl-C does not lose an
// answer.
func (m *Model) ctrlC() tea.Cmd {
	if m.quitArmed {
		return m.quit() // asks first when a temporary chat would be lost
	}
	m.quitArmed = true
	return tea.Batch(m.setNotify("press Ctrl-C again to quit", 2*time.Second),
		tea.Tick(2*time.Second, func(time.Time) tea.Msg { return disarmQuitMsg{} }))
}

// escape closes a popup, else cancels an edit, else stops the run in
// flight.
func (m *Model) escape() tea.Cmd {
	if len(m.popup) > 0 {
		m.popup = nil
		m.layout()
		return nil
	}
	if m.editing != nil {
		return m.cancelEdit() // before the run: the edit is what is in front
	}
	if m.direct.stop() {
		return nil
	}
	if (m.running || m.starting) && (m.conn == nil || !m.connected) {
		// Disconnected: remember the Stop and send it after the next
		// opening that shows the run still going.
		m.abortWanted = true
		return m.setNotify(textStopPending, 5*time.Second)
	}
	if (m.running || m.starting) && m.conn != nil {
		conn := m.conn
		m.resetLaptopRun()
		// Kept until the run ends: a connection that died unnoticed
		// swallows the command, and the next opening sends it again.
		m.abortWanted = m.running
		return tea.Batch(func() tea.Msg { return sentMsg{err: conn.Abort()} }, m.setNotify("stopping…", 3*time.Second))
	}
	return nil
}

// composerKey handles Enter and passes everything else to the textarea.
func (m *Model) composerKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Type == tea.KeyEnter && !msg.Alt {
		return m, m.submit(false)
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
// followUp (Ctrl-L) makes a message sent during a run wait for the
// run's end instead of steering it.
func (m *Model) submit(followUp bool) tea.Cmd {
	raw := m.ta.Value()
	text := strings.TrimSpace(raw)
	if strings.HasPrefix(text, "!") {
		return m.shellCommand(text)
	}
	if (m.shell.id != "" || m.shell.waiting != "") && !strings.HasPrefix(text, "/") {
		return m.setNotify("Wait for the command to finish", noticeTime)
	}
	if text == "" && len(m.atts) == 0 {
		return nil
	}
	for _, a := range m.atts {
		if a.state == attUploading && !strings.HasPrefix(text, "/") {
			return m.setNotify("Still uploading…", 3*time.Second)
		}
	}
	// The composer is emptied first: a command that opens another chat
	// files what the composer holds as this chat's draft, and that must
	// not be the command itself.
	if !strings.HasPrefix(text, "/") {
		if cmd, held := m.laptopHold(); held {
			return cmd
		}
	}
	if m.editing != nil && !m.isLocal(text) {
		return m.sendEdit(text) // the box is emptied when the branch is there
	}
	m.ta.Reset()
	m.resetKeys()
	m.popup = nil
	cmd, local := m.localCommand(text)
	if !local && m.tempOver() {
		// Nothing can be said in a temporary chat that has ended: the
		// words stay in the box, the commands still work.
		m.setComposer(raw)
		m.layout()
		return m.tempRefused()
	}
	if !local {
		// A command the client does not run itself is a message as well.
		if cmd, refused := m.directRefusesCommand(text); refused {
			m.setComposer(raw)
			m.layout()
			return cmd
		}
		if hold, held := m.holdMessage(); held {
			m.setComposer(raw)
			m.layout()
			return hold
		}
		cmd = m.sendWith(text, m.takeAttachments(), followUp)
	}
	m.layout()
	return cmd
}

// holdMessage is laptopHold for a bot command. It also waits for a shell
// command, as plain messages do: one that is still waiting for its chat
// would be refused behind the message, and be gone.
func (m *Model) holdMessage() (cmd tea.Cmd, held bool) {
	if m.shell.id != "" || m.shell.waiting != "" {
		return m.setNotify("Wait for the command to finish", noticeTime), true
	}
	return m.laptopHold()
}

// isLocal reports whether the text is a command of this client.
func (m *Model) isLocal(text string) bool {
	name, _, _ := strings.Cut(text, " ")
	_, ok := findCommand(strings.TrimPrefix(name, "/"))
	return ok && strings.HasPrefix(name, "/")
}

// localCommand handles the slash commands that never reach the server.
func (m *Model) localCommand(text string) (tea.Cmd, bool) {
	typed, arg, _ := strings.Cut(text, " ")
	arg = strings.TrimSpace(arg)

	spec, ok := findCommand(strings.TrimPrefix(typed, "/"))
	if !ok || !strings.HasPrefix(typed, "/") {
		return nil, false
	}
	// The command's own name from here on: "/delete" is "/clear". Only
	// the tasks keep the word that was typed, for their usage line.
	name := "/" + spec.name
	switch name {
	case "/lcd":
		return m.setNotify(m.localDir.Change(arg, m.laptop.files), noticeTime), true
	case "/workspace":
		return m.workspaceCommand(arg), true
	case "/new":
		return m.openChat(m.botID, ""), true
	case "/model":
		if arg == "" {
			return m.pickChatModel(), true
		}
		return m.modelCommand(arg)
	case "/later", "/retry", "/discard", "/copy":
		return m.messageCommand(name, arg), true
	case "/usage":
		return m.setNotify(usageText(m.info), 2*noticeTime), true
	case "/bot":
		return m.botCommand(arg), true
	case "/skills", "/prompts":
		return m.openLibrary(name[1:]), true
	case "/files":
		return m.openFiles(arg), true
	case "/mem":
		return m.openMemory(arg), true
	case "/keys":
		return m.keysCommand(arg), true
	case "/edit":
		return m.pickEdit(), true
	case "/editor":
		return m.editComposer(), true
	case "/save", "/open", "/view", "/speak", "/export", "/share", "/shares":
		return m.outputCommand(name, arg), true
	case "/tasks":
		return m.schedulesCommand(typed, arg), true
	case "/temp", "/end", "/clear", "/undo":
		return m.lifeCommand(name, arg), true
	case "/quit":
		return m.quit(), true
	case "/attach":
		if arg == "" {
			return m.setNotify("usage: /attach <path>", 4*time.Second), true
		}
		return m.attach(m.localDir.Path(arg)), true
	}
	return m.appCommand(spec.name, arg)
}

// lifeCommand is the commands that begin or end a chat: a temporary
// chat and its end, the fresh start, taking that back.
func (m *Model) lifeCommand(name, arg string) tea.Cmd {
	switch name {
	case "/temp":
		return m.tempArg(arg) // also /temp list and /temp end-all
	case "/end":
		return m.endCommand()
	case "/clear":
		return m.clearChat()
	}
	return m.undoClear()
}

// outputCommand is the commands that take something out of the chat:
// a picture, a file the bot wrote, the spoken answer, the chat as a
// file or as a link.
func (m *Model) outputCommand(name, arg string) tea.Cmd {
	switch name {
	case "/save":
		return m.savePicture(arg)
	case "/open":
		return m.openPicture(arg)
	case "/view":
		return m.viewCommand(arg)
	case "/speak":
		return m.speakCommand(arg)
	case "/export":
		return m.exportCommand(arg)
	case "/share":
		return m.shareCommand(arg)
	}
	return m.openShares()
}

// messageCommand is the commands about one message: send it later,
// send it again, drop it, copy it.
func (m *Model) messageCommand(name, arg string) tea.Cmd {
	if name == "/later" && arg != "" || name == "/retry" {
		if cmd, held := m.laptopHold(); held {
			m.setComposer(strings.TrimSpace(name + " " + arg)) // to be sent afterwards
			return cmd
		}
	}
	switch name {
	case "/later":
		if arg == "" {
			return m.setNotify("usage: /later <text>  (sent after the answer in flight; Ctrl-L does the same for the composer)", noticeTime)
		}
		return m.sendWith(arg, m.takeAttachments(), true)
	case "/retry":
		if cmd, ok := m.retryKey(); ok {
			return cmd
		}
		return m.setNotify("nothing to retry", 3*time.Second)
	case "/discard":
		return m.discardFailed()
	}
	return m.enterSelect() // /copy
}

// takeAttachments empties the tray: the uploaded files go with the
// message that is being sent.
func (m *Model) takeAttachments() []Attachment {
	var shown []Attachment
	for _, a := range m.atts {
		if a.state == attReady {
			shown = append(shown, Attachment{ID: a.id, Name: a.name, Kind: a.kind})
		}
	}
	m.atts = nil
	return shown
}

// sendText sends a message without attachments.
func (m *Model) sendText(text string) tea.Cmd { return m.sendWith(text, nil, false) }

// sendWith puts the message on screen as "sending" and sends it; a
// draft creates its chat first.
func (m *Model) sendWith(text string, shown []Attachment, followUp bool) tea.Cmd {
	var ids []string
	for _, a := range shown {
		ids = append(ids, a.ID)
	}
	if m.tempOver() {
		return m.tempRefused() // r on a message that was not sent, say
	}
	if cmd, held := m.laptopHold(); held {
		return cmd // a choice from a list, say: the model, a message to ask again
	}
	if m.direct.on {
		return m.sendDirect(text, shown)
	}
	clientID := newClientID()
	m.fatal, m.lastPrompt = "", text
	m.tr.RemoveNotice("fatal")
	m.tr.AddLocalUser(clientID, text, shown)
	m.shellNote = shellDone{} // this message follows it
	if followUp {
		m.tr.MarkFollowUp(clientID)
	}
	m.outbox[clientID] = outgoing{files: m.laptop.files, text: text, atts: ids, followUp: followUp}
	if !m.running {
		m.runStarted = m.now()
		m.phase = textSending
	}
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
		// The bubbles stay, marked as not sent: r sends them again, and
		// with them creates the chat.
		m.shell.waiting = ""
		m.draftSent, m.phase = false, ""
		if m.directReady() && unreachable(msg.err) {
			return m.startDirect(false) // and answers what is waiting to be sent
		}
		for id := range m.outbox {
			m.tr.FailSend(id, errText(msg.err))
		}
		m.outbox = map[string]outgoing{}
		m.refreshView(true)
		if client.IsAuth(msg.err) {
			return m.authLost()
		}
		return m.setNotify("could not create the chat: "+errText(msg.err), 8*time.Second)
	}
	m.chatID = msg.info.ID
	m.draftMoved(m.botID, m.chatID)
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

// retryKey is r with an empty composer (and /retry): whatever on screen
// asks to be tried again. ok is false when nothing does, and the key
// is typed.
func (m *Model) retryKey() (cmd tea.Cmd, ok bool) {
	failed := m.fatal != "" && m.lastPrompt != ""
	switch {
	case !failed && m.tr.LastFailed() == nil && m.unanswered() == nil:
		return nil, false
	}
	if cmd, held := m.laptopHold(); held {
		return cmd, true // before the failed message is taken off the screen
	}
	switch {
	case failed && m.tr.LastFailed() == nil:
		return m.retry(), true
	case m.tr.LastFailed() != nil: // first: after a crash the last message itself may be one
		// A new message with the same words: the old id may have reached
		// the server, which would only ack it again without running it.
		it := *m.tr.LastFailed()
		m.tr.RemoveLocal(it.ClientID)
		return m.sendWith(it.Text, it.Attachments, it.FollowUp), true
	}
	it := *m.unanswered()
	return m.sendWith(it.Text, it.Attachments, false), true
}

// discardFailed is /discard: drop the newest message that was not sent.
func (m *Model) discardFailed() tea.Cmd {
	it := m.tr.LastFailed()
	if it == nil {
		return m.setNotify("nothing to discard", 3*time.Second)
	}
	m.tr.RemoveLocal(it.ClientID)
	m.refreshView(false)
	return nil
}

// unanswered is the question at the end of the chat that nothing
// answered, when the screen can be sure of it: connected, nothing
// running or on its way, and no other error already saying what to do.
func (m *Model) unanswered() *Item {
	if m.running || m.starting || !m.connected || m.phase != "" || m.fatal != "" || m.chatID == "" {
		return nil
	}
	return m.tr.Unanswered()
}

// editComposer opens $EDITOR on the composer's text.
func (m *Model) editComposer() tea.Cmd {
	name, err := tempFileIn(m.tempFileDir(), m.ta.Value())
	if err != nil {
		return m.setNotify(err.Error(), 5*time.Second)
	}
	return m.runEditor(name, "")
}

// editorCmd is the editor's command line for a file.
func (m *Model) editorCmd(file string) *exec.Cmd {
	editor := strings.Fields(m.opts.Editor)
	if len(editor) == 0 {
		editor = []string{"vi"}
	}
	return exec.Command(editor[0], append(editor[1:], file)...)
}

// runEditor suspends the TUI and runs the editor on a file.
func (m *Model) runEditor(file, dialogID string) tea.Cmd {
	return tea.ExecProcess(m.editorCmd(file), func(err error) tea.Msg {
		data, rerr := os.ReadFile(file)
		_ = os.Remove(file)
		if err == nil {
			err = rerr
		}
		return editorDoneMsg{text: strings.TrimRight(string(data), "\n"), err: err, id: dialogID}
	})
}

func (m *Model) onEditorDone(msg editorDoneMsg) tea.Cmd {
	if msg.then != nil {
		return msg.then(msg.text, msg.err)
	}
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
