package tui

import (
	"context"
	"errors"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/client"
)

// backoff is the wait before each reconnect attempt: the first is at
// once, then it grows to 15 s and stays there (docs/API.md).
var backoff = []time.Duration{0, 1 * time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second}

// idleLimit is how long the stream may stay silent. The server pings
// every 25 s, so a minute of nothing means the link is dead (a phone
// back from sleep looks exactly like a slow model otherwise).
const idleLimit = 60 * time.Second

// Update handles one message and then makes the transcript fit what
// is open under it. A list that shrank while its filter was typed
// (switcher, pickers, search, the popup) once left the transcript at
// its old height: the frame was short and the screen's foot blank.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(frameTickMsg); ok {
		m.framePending = false
		return m, m.startAnimation()
	}
	model, cmd := m.update(msg)
	// The banner of a temporary chat wraps differently as its countdown
	// gets shorter.
	if len(m.overlayLines()) != m.overlayRows || len(m.bannerLines()) != m.bannerRows || len(m.confirmCardLines()) != m.cardRows {
		m.layout()
	}
	return model, tea.Batch(cmd, m.startAnimation())
}

// update handles one message.
func (m *Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case shellDone:
		m.finishShell(msg)
		return m, nil
	case directPiece, directProbed, directSynced, directCaughtUp:
		return m, m.onDirect(msg)
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.layout()
		return m, nil
	case tea.BlurMsg:
		m.blurred = true
		return m, nil
	case tea.FocusMsg:
		return m, m.focused()
	case tea.KeyMsg:
		model, cmd := m.handleKey(msg)
		return model, tea.Batch(cmd, m.draftChanged())
	// Every type onDone handles: one that is missing here is dropped.
	case actionMsg, timelineMsg, infoMsg, eventsMsg, signedInMsg, searchTickMsg, draftTickMsg, clearedMsg, restoredMsg,
		chatCreatedMsg, uploadedMsg, editResolvedMsg, editorDoneMsg, readMsg:
		return m, m.onDone(msg)
	case botsMsg, chatsMsg, commandsMsg, modelsMsg:
		return m, m.onData(cleanData(msg))
	case settingsMsg:
		m.onSettings(msg)
		return m, nil
	case keysSavedMsg:
		if msg.err != nil {
			return m, m.setNotify("editor keys: kept for this run only ("+client.Printable(msg.err.Error())+")", 6*time.Second)
		}
		return m, nil
	case confirmsMsg:
		return m, m.onConfirms(msg)
	case confirmAnsweredMsg:
		return m, m.onConfirmAnswered(msg)
	case vaultMsg:
		return m, m.onVault(msg)
	case openedMsg:
		return m, m.onOpened(msg)
	case recMsg:
		return m, m.onRecord(msg)
	case reconnectMsg:
		if msg.gen != m.gen {
			return m, nil
		}
		return m, m.dial()
	case searchMsg:
		m.onSearch(cleanData(msg).(searchMsg))
		return m, nil
	case tickMsg:
		return m, m.onTick()
	case refreshMsg:
		return m, tea.Batch(m.refreshLists(), m.catchUpDirect(), tea.Tick(20*time.Second, func(time.Time) tea.Msg { return refreshMsg{} }))
	case expireNotifyMsg:
		if msg.id == m.notifyID {
			m.notify = ""
		}
		return m, nil
	case disarmQuitMsg:
		m.quitArmed = false
		return m, nil
	}
	return m, nil
}

// onDone takes the results of work that ran in the background, and
// the timers that belong to it.
func (m *Model) onDone(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case actionMsg:
		return m.onAction(msg)
	case timelineMsg:
		if msg.err != nil {
			return m.setNotify(client.Printable(msg.err.Error()), noticeTime)
		}
		if m.mode == modeChat {
			m.openViewer("Sync and timeline.md", []byte(msg.body))
		}
		return nil
	case infoMsg:
		return tea.Batch(m.onInfo(msg), m.followChanges())
	case eventsMsg:
		return m.onChanges(msg)
	case signedInMsg:
		return m.onSignedIn(msg)
	case searchTickMsg:
		return m.onSearchTick(msg)
	case draftTickMsg:
		m.onDraftTick(msg)
	case clearedMsg:
		return m.onCleared(msg)
	case restoredMsg:
		return m.onRestored(msg)
	case chatCreatedMsg:
		return m.onChatCreated(msg)
	case uploadedMsg:
		return m.onUploaded(msg)
	case editResolvedMsg:
		msg.edit.ref.known = msg.id
		return nil
	case editorDoneMsg:
		return m.onEditorDone(msg)
	case readMsg:
		return m.onRead(msg)
	}
	return nil
}

// onData stores what the server listed (bots, chats, commands, models).
func (m *Model) onData(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case botsMsg:
		return m.onBots(msg)
	case chatsMsg:
		if msg.err == nil {
			m.chats[msg.bot] = msg.chats
			if msg.bot == m.botID {
				m.setBranchNote() // the name of the chat branched from is known now
				m.refreshView(false)
			}
			return m.checkWaiting(msg.bot) // does one of them wait for an answer?
		}
	case commandsMsg:
		m.commands[msg.bot] = msg.cmds
		m.updatePopup()
	case modelsMsg:
		m.models = msg.models
	}
	return nil
}

func (m *Model) refreshLists() tea.Cmd {
	cmds := []tea.Cmd{m.loadBots(false), m.loadInfo()}
	if m.botID != "" {
		cmds = append(cmds, m.loadChats(m.botID))
	}
	for _, b := range m.bots {
		// Another bot that is answering may be waiting for a yes: its
		// chats are looked at too, so that the list can say so.
		if b.ID != m.botID && b.Running > 0 && b.Browser && m.info.Supports(6) {
			cmds = append(cmds, m.loadChats(b.ID))
		}
	}
	return tea.Batch(cmds...)
}

// onBots stores the bot list and, the first time, opens a chat.
func (m *Model) onBots(msg botsMsg) tea.Cmd {
	// A list that was empty at start is still the start: the bot that
	// shows up later (the starter bot, one made elsewhere) is opened.
	first := msg.first || m.noBots
	if msg.err != nil {
		if first {
			m.err = client.Printable(msg.err.Error())
		}
		if client.IsAuth(msg.err) {
			return m.authLost()
		}
		return nil
	}
	m.bots = msg.bots
	sortBots(m.bots)
	m.rememberBots()
	if !first {
		return nil
	}
	if m.noBots = len(m.bots) == 0; m.noBots {
		return nil
	}
	botID, chatID, err := m.pickInitial()
	if err != nil {
		m.err = client.Printable(err.Error())
		return nil
	}
	cmd := m.openChat(botID, chatID) // clears the status line's message
	if m.offlineStart() {
		cmd = m.startDirect(false)
	}
	if m.signedNote != "" {
		cmd, m.signedNote = tea.Batch(cmd, m.setNotify(m.signedNote, noticeTime)), ""
	}
	return cmd
}

// pickInitial chooses the bot and chat to open: what the command line
// asked for, else where the last session ended, else the first bot.
func (m *Model) pickInitial() (botID, chatID string, err error) {
	var lastBot, lastChat string
	if m.opts.LoadLast != nil {
		lastBot, lastChat = m.opts.LoadLast()
	}
	sel := m.opts.Bot
	if sel == "" {
		sel = lastBot
	}
	var found *client.BotSummary
	for i := range m.bots {
		if sel != "" && (m.bots[i].ID == sel || strings.EqualFold(m.bots[i].Name, sel)) {
			found = &m.bots[i]
		}
	}
	if found == nil {
		if m.opts.Bot != "" {
			return "", "", errors.New("no bot named " + m.opts.Bot)
		}
		found = &m.bots[0]
	}
	switch {
	case m.opts.Chat != "":
		return found.ID, m.opts.Chat, nil
	case found.ID == lastBot && lastChat != "":
		return found.ID, lastChat, nil
	}
	return found.ID, m.continueChat(*found), nil
}

// openChat switches to a chat ("" for a draft) and connects to it.
func (m *Model) openChat(botID, chatID string) tea.Cmd { return m.open(botID, chatID, nil) }

// On leaving, only questions that never reached the server can safely
// become draft text: sending the draft will assign a new client id.
func (m *Model) restorePendingQuestions() {
	var texts []string
	var files []Attachment
	for _, it := range m.tr.Outstanding() {
		if out, ok := m.outbox[it.ClientID]; ok && !out.sent {
			if out.text != "" {
				texts = append(texts, out.text)
			}
			files = append(files, it.Attachments...)
		}
	}
	if d := &m.direct; d.cancel != nil {
		texts = append(texts, d.asking.Prompt)
		if strings.TrimSpace(d.asking.Answer) != "" {
			m.keepDirectTurn() // the cancelled request's final piece will be stale
		}
		for _, id := range d.waiting {
			if it := m.tr.local(id); it != nil {
				texts = append(texts, it.Text)
			}
		}
	}
	if len(texts) == 0 && len(files) == 0 {
		return
	}
	if len(texts) > 0 && strings.HasPrefix(strings.TrimSpace(m.ta.Value()), "!") {
		m.setComposer("") // saveDraftNow excludes shell commands, including any text appended to them
	}
	start := len(m.atts)
	m.restoreToComposer(texts, files)
	key := draftKeyOf(m.botID, m.chatID)
	for _, a := range m.atts[start:] {
		a.branch = key // a new chat has no id yet, but its files belong to this bot's draft
	}
}

// open is openChat, and with temp set the opening of that temporary
// chat: nothing of it goes into the saved state.
func (m *Model) open(botID, chatID string, temp *tempChat) tea.Cmd {
	m.leaveEdit()
	m.restorePendingQuestions()
	m.saveDraftNow() // the composer's text stays with the chat that is left
	if temp != nil {
		if known := m.tempByID(temp.chat); known != nil {
			temp = known // the parked chat keeps its draft and files
		}
	}
	parked := m.parkTemp(temp)
	direct := m.direct
	m.leaveDirect()
	m.temp = temp
	if temp != nil {
		m.rememberTemp(temp)
	}
	m.ta.Placeholder = textComposer // a temporary chat that ended had its own
	m.swapDraft(botID, chatID)
	m.swapBranchFiles(draftKeyOf(botID, chatID))
	m.shellNote = shellDone{} // said in the chat that is left
	m.stopShell(textShellLeft)
	m.closeConn()
	m.gen++
	m.undo, m.earlier, m.freshModel = nil, nil, ""
	m.leaveConfirms() // a question that waits here goes on waiting: the list marks the chat
	m.botID, m.chatID = botID, chatID
	m.rememberSaved()
	m.tr = NewTranscript()
	m.tr.Now = m.now
	m.drawShell()
	m.phase, m.thinking, m.unseen, m.forkedFrom, m.scheduledBy, m.scheduledTitle = "", "", false, "", "", ""
	m.outbox = map[string]outgoing{}
	m.lastEv, m.epoch, m.attempt, m.abortWanted = 0, "", 0, false
	m.runID, m.readLater = "", false
	m.running, m.starting, m.reconnecting, m.fatal = false, false, false, ""
	m.chatModel, m.draftSent, m.notify, m.reveal = "", false, "", ""
	m.statuses = map[string]string{}
	m.mode = modeChat
	if m.opts.SaveLast != nil && temp == nil {
		m.opts.SaveLast(botID, chatID)
	}
	m.layout()
	m.refreshView(true)
	cmds := []tea.Cmd{m.loadChats(botID), m.loadCommands(botID), m.rescopeFiles()}
	if chatID != "" {
		cmds = append(cmds, m.dial())
	}
	if dir := m.opts.Workspace; dir != "" {
		m.opts.Workspace = ""
		cmds = append(cmds, m.workspaceCommand(dir))
	}
	if direct.on && chatID == "" && temp == nil {
		cmds = append(cmds, m.startDirect(direct.manual)) // a new chat needs no history of the server
	}
	if parked {
		cmds = append(cmds, m.setNotify(textTempLeft, 2*noticeTime))
	}
	return tea.Batch(cmds...)
}

// closeConn drops the connection and what depends on it. Commands the
// user runs are not part of that: see stopShell and cutServerShell.
func (m *Model) closeConn() {
	m.revokeWorkspace()
	m.laptop.supported = false
	if m.conn != nil {
		c := m.conn
		m.conn, m.connected = nil, false
		go c.Close() // closing may block on the network; the screen must not wait
	}
}

// dial opens the stream, resuming after the last event seen.
func (m *Model) dial() tea.Cmd {
	gen, bot, chat, epoch := m.gen, m.botID, m.chatID, m.epoch
	since := m.lastEv // events move it; see onHistory for the opening
	if epoch == "" {
		since = 0
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		conn, err := m.be.Open(ctx, bot, chat, since, epoch)
		return openedMsg{gen: gen, conn: conn, err: err}
	}
}

func (m *Model) onOpened(msg openedMsg) tea.Cmd {
	if msg.gen != m.gen {
		if msg.conn != nil {
			go msg.conn.Close()
		}
		return nil
	}
	if msg.err != nil {
		return m.connLost(msg.err)
	}
	m.conn, m.connected = msg.conn, true
	return m.readCmd()
}

// readCmd waits for the next record of the current connection.
func (m *Model) readCmd() tea.Cmd {
	gen, conn := m.gen, m.conn
	return func() tea.Msg {
		rec, err := conn.NextIdle(idleLimit)
		return recMsg{gen: gen, rec: rec, err: err}
	}
}

// connLost schedules a reconnect, unless the failure is one that
// retrying cannot fix.
func (m *Model) connLost(err error) tea.Cmd {
	m.loseWorkspace()
	var apiErr *client.Error
	if errors.As(err, &apiErr) {
		switch apiErr.Status {
		case 401, 403:
			m.cutServerShell()
			return m.authLost()
		case 404:
			if !client.IsGone(err) {
				// A proxy's own 404: the server behind it is restarting.
				// The chat is not deleted, and leaving it would look as
				// if its history were.
				break
			}
			// A temporary chat that ended is shown as ended: no
			// reconnect, and not a new chat in its place.
			if cmd, was := m.tempGone(apiErr); was {
				return cmd
			}
			return m.chatGone(textChatGone)
		}
	}
	m.cutServerShell()
	if m.directInstead() && unreachable(err) {
		return m.startDirect(false)
	}
	m.reconnecting = true
	delay := backoff[min(m.attempt, len(backoff)-1)]
	m.attempt++
	gen := m.gen
	if delay == 0 {
		return m.dial()
	}
	return tea.Tick(delay, func(time.Time) tea.Msg { return reconnectMsg{gen: gen} })
}

// chatGone falls back to a draft when the open chat was deleted.
func (m *Model) chatGone(why string) tea.Cmd {
	bot := m.botID
	cmd := m.openChat(bot, "")
	m.tr.Notice("gone", why+" This is a new chat.")
	m.refreshView(true)
	return cmd
}

func (m *Model) onTick() tea.Cmd {
	m.ticking = false
	if !m.running && !m.starting && len(m.asks.queue) == 0 { // a question counts down too
		return nil
	}
	m.refreshView(false)
	return m.startTicker()
}

// startTicker runs the one-second clock of the status line while the
// bot is answering.
func (m *Model) startTicker() tea.Cmd {
	if m.ticking {
		return nil
	}
	m.ticking = true
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return tickMsg{} })
}

// AnimationInterval keeps full-screen and line-oriented clients in step.
const AnimationInterval = 100 * time.Millisecond

// Animation redraws the status line without refreshing the transcript.
func (m *Model) startAnimation() tea.Cmd {
	if m.framePending || !m.showAnimation() {
		return nil
	}
	m.framePending = true
	return tea.Tick(AnimationInterval, func(time.Time) tea.Msg { return frameTickMsg{} })
}
