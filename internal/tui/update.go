package tui

import (
	"context"
	"errors"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/snonux/assistants/internal/client"
)

// backoff is the wait before each reconnect attempt: the first is at
// once, then it grows to 15 s and stays there (docs/API.md).
var backoff = []time.Duration{0, 1 * time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second}

// idleLimit is how long the stream may stay silent. The server pings
// every 25 s, so a minute of nothing means the link is dead (a phone
// back from sleep looks exactly like a slow model otherwise).
const idleLimit = 60 * time.Second

// Update handles one message.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.layout()
		return m, nil
	case tea.KeyMsg:
		return m.handleKey(msg)
	case botsMsg, chatsMsg, commandsMsg, modelsMsg:
		return m, m.onData(cleanData(msg))
	case openedMsg:
		return m, m.onOpened(msg)
	case recMsg:
		return m, m.onRecord(msg)
	case reconnectMsg:
		if msg.gen != m.gen {
			return m, nil
		}
		return m, m.dial()
	case clearedMsg:
		return m, m.onCleared(msg)
	case restoredMsg:
		return m, m.onRestored(msg)
	case chatCreatedMsg:
		return m, m.onChatCreated(msg)
	case uploadedMsg:
		m.onUploaded(msg)
		return m, nil
	case searchMsg:
		m.onSearch(cleanData(msg).(searchMsg))
		return m, nil
	case editorDoneMsg:
		return m, m.onEditorDone(msg)
	case tickMsg:
		return m, m.onTick()
	case refreshMsg:
		return m, tea.Batch(m.refreshLists(), tea.Tick(20*time.Second, func(time.Time) tea.Msg { return refreshMsg{} }))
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

// onData stores what the server listed (bots, chats, commands, models).
func (m *Model) onData(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case botsMsg:
		return m.onBots(msg)
	case chatsMsg:
		if msg.err == nil {
			m.chats[msg.bot] = msg.chats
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
	cmds := []tea.Cmd{m.loadBots(false)}
	if m.botID != "" {
		cmds = append(cmds, m.loadChats(m.botID))
	}
	return tea.Batch(cmds...)
}

// onBots stores the bot list and, the first time, opens a chat.
func (m *Model) onBots(msg botsMsg) tea.Cmd {
	if msg.err != nil {
		if msg.first {
			m.err = client.Printable(msg.err.Error())
		}
		return nil
	}
	m.bots = msg.bots
	if !msg.first {
		return nil
	}
	if len(m.bots) == 0 {
		m.noBots = true
		return nil
	}
	botID, chatID, err := m.pickInitial()
	if err != nil {
		m.err = client.Printable(err.Error())
		return nil
	}
	return m.openChat(botID, chatID)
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
	return found.ID, found.LastChat, nil
}

// openChat switches to a chat ("" for a draft) and connects to it.
func (m *Model) openChat(botID, chatID string) tea.Cmd {
	m.closeConn()
	m.gen++
	m.undo, m.earlier, m.freshModel = nil, nil, ""
	m.botID, m.chatID = botID, chatID
	m.tr = NewTranscript()
	m.outbox = map[string]outgoing{}
	m.lastEv, m.epoch, m.attempt, m.abortWanted = 0, "", 0, false
	m.running, m.starting, m.reconnecting, m.fatal = false, false, false, ""
	m.chatModel, m.draftSent, m.notify, m.reveal = "", false, "", ""
	m.statuses = map[string]string{}
	m.mode = modeChat
	if m.opts.SaveLast != nil {
		m.opts.SaveLast(botID, chatID)
	}
	m.layout()
	m.refreshView(true)
	cmds := []tea.Cmd{m.loadChats(botID), m.loadCommands(botID)}
	if chatID != "" {
		cmds = append(cmds, m.dial())
	}
	return tea.Batch(cmds...)
}

func (m *Model) closeConn() {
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
	m.closeConn()
	var apiErr *client.Error
	if errors.As(err, &apiErr) {
		switch apiErr.Status {
		case 401, 403:
			m.tr.Notice("conn", "run `assistants login`: the server refused the password, or there were too many wrong tries (wait a minute)")
			m.reconnecting = false
			m.refreshView(true)
			return nil
		case 404:
			return m.chatGone("this chat no longer exists")
		}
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
	m.tr.Notice("gone", why+"; this is a new chat")
	m.refreshView(true)
	return cmd
}

func (m *Model) onTick() tea.Cmd {
	m.ticking = false
	if !m.running && !m.starting {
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
