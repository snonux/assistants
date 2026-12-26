package tui

import (
	"context"
	"errors"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/direct"
)

// Direct mode: while the server cannot be reached the open chat goes on
// with OpenRouter. It is no chat of its own. The messages are typed in
// the same box and appear in the same transcript, below a line that says
// where the server was left; "Direct" in the status line stays as long as
// that lasts. When the server is back the turns are added to the chat
// there, and the screen follows it again.

// DirectOptions is what the chat screen needs for it.
type DirectOptions struct {
	// Auto: the user has set Direct mode up, so a chat may go over to it
	// by itself. Without it only F6 starts it: a key that happens to be
	// in the environment is no consent to send the chat elsewhere.
	Auto  bool
	Model string // an OpenRouter model
	// Key fetches the key. It may run a command, and does so with the
	// first message only.
	Key func() (string, error)
	// Store keeps turns until the server has them, and the end of the
	// chat opened last.
	Store *direct.Store
	// Offline: the server did not answer at the start, which opens the
	// last chat in Direct mode. Bots are then the
	// remembered ones, and SaveBots is what remembers them.
	Offline  bool
	Bots     []client.BotSummary
	SaveBots func([]client.BotSummary)
	// Complete asks the model; nil means OpenRouter. For the tests.
	Complete func(context.Context, direct.Request, func(string)) error
}

const (
	directMark = "Direct mode"
	directKey  = "direct" // the notice that draws the line

	// directAfter is how many attempts to reconnect fail first, some
	// three seconds: a server that restarts its stream or a laptop that
	// changes its network should not make the chat go elsewhere.
	directAfter = 3
	// directProbe is how often the server is asked whether it is back.
	directProbe = 10 * time.Second
	syncTimeout = 60 * time.Second
)

type directState struct {
	on, manual bool // manual: F6, so only F6 ends it
	declined   bool // F6 ended it while the server was away: not again by itself
	// session tells the messages of this Direct mode from late ones of
	// an earlier one.
	session int
	thread  *direct.Thread
	cancel  context.CancelFunc // of the answer being written
	asking  client.Exchange    // the turn it will be
	client  string             // the client id of its message
	pieces  <-chan directPiece // it, as it is written
	waiting []string           // client ids of the messages behind it
	back    bool               // the server answered while an answer was being written
	syncing bool
}

// stop ends the answer in flight, if there is one.
func (d *directState) stop() bool {
	if d.cancel == nil {
		return false
	}
	d.cancel()
	return true
}

type (
	// directPiece is some text of the answer, or its end.
	directPiece struct {
		session int
		text    string
		done    bool
		err     error
		pieces  <-chan directPiece
	}
	directProbed struct {
		session int
		ok      bool
	}
	directSynced struct {
		session int
		thread  *direct.Thread
		moved   bool
		err     error
	}
)

// onDirect handles the results of Direct mode's background work.
func (m *Model) onDirect(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case directPiece:
		return m.onDirectPiece(msg)
	case directProbed:
		return m.onDirectProbed(msg)
	case directSynced:
		return m.onDirectSynced(msg)
	case directCaughtUp:
		return m.onCaughtUp(msg)
	}
	return nil
}

func (m *Model) directReady() bool {
	return m.opts.Direct != nil && m.opts.Direct.Auto && m.temp == nil && !m.direct.on && !m.direct.declined
}

// directInstead: enough attempts to reconnect have failed.
func (m *Model) directInstead() bool { return m.directReady() && m.attempt >= directAfter }

func (m *Model) offlineStart() bool {
	return m.opts.Direct != nil && m.opts.Direct.Offline && m.directReady()
}

// unreachable: nobody answered, or a proxy did in the server's place. A
// server that says no is there, and its reason is what helps.
func unreachable(err error) bool {
	var api *client.Error
	return err != nil && (!errors.As(err, &api) || client.ProxyDown(err))
}

// toggleDirect is F6.
func (m *Model) toggleDirect() tea.Cmd {
	switch {
	case m.opts.Direct == nil:
		return m.setNotify("Direct mode is not available here", noticeTime)
	case m.direct.syncing:
		return m.setNotify(textDirectSyncing, noticeTime)
	case m.shell.id != "":
		return m.setNotify("Wait for the command to finish", noticeTime)
	case m.temp != nil:
		return m.setNotify("A temporary chat stays on the server: no Direct mode here.", noticeTime)
	case m.direct.on && m.direct.cancel != nil:
		// Not refused: the last words of an answer look like its end, and
		// a key pressed then would be lost.
		m.direct.manual, m.direct.declined, m.direct.back = false, true, true
		return m.setNotify("Back to the server after this answer", noticeTime)
	case m.connected && (m.running || m.starting):
		return m.setNotify("Wait for the answer, or stop it with Esc", noticeTime)
	case m.direct.on:
		m.direct.manual = false
		m.direct.declined = true
		return m.syncDirect()
	}
	return m.startDirect(true)
}

// startDirect takes the open chat over from the server.
func (m *Model) startDirect(manual bool) tea.Cmd {
	m.loseWorkspace() // closes the connection; the folder is offered again
	m.gen++           // what the old connection still sends is stale
	m.reconnecting, m.starting, m.draftSent, m.abortWanted, m.fatal = false, false, false, false, ""
	m.tr.RemoveNotice("fatal")
	m.setRunning(false, "")
	m.tr.settle(false) // an answer cut off with the connection writes no more
	m.direct = directState{on: true, manual: manual, session: m.direct.session + 1, thread: m.directThread()}
	unsent := m.unsentMessages()
	why := "The server does not answer."
	if manual {
		why = "The server is not used until you press F6 again."
	}
	m.tr.noticeBefore(directKey, why+" "+m.directTerms(), unsent)
	m.noteLostWorkspace()
	for _, id := range unsent {
		m.queueDirect(id)
	}
	cmds := []tea.Cmd{m.nextDirect()}
	if !manual {
		cmds = append(cmds, m.probeServer(directProbe))
	}
	m.layout()
	m.refreshView(true)
	return tea.Batch(cmds...)
}

func (m *Model) directTerms() string {
	web := "The bot can search and read the web"
	if !m.directWeb() {
		web = "The bot has no web access"
	}
	return "Messages go to OpenRouter, " + m.opts.Direct.Model + ". " + web + ", but not use its files, memory and other tools."
}

func (m *Model) directWeb() bool { b := m.bot(); return b == nil || b.Web }

// directThread is where this chat's turns are collected: in what is still
// unsynced of it, if anything is. A screen that shows nothing yet (a start
// without the server) gets the part of the chat this machine remembers.
func (m *Model) directThread() *direct.Thread {
	t := m.opts.Direct.Store.Find(m.botID, m.chatID)
	if m.chatID == "" && !m.opts.Direct.Offline {
		t = nil // a new chat, not the one begun earlier and not synced yet
	}
	m.opts.Direct.Offline = false // the start is over
	known := exchangesOf(m.tr.Items)
	if t != nil && len(known) == 0 {
		for _, x := range t.Exchanges() {
			m.tr.addExchange(x)
		}
	}
	if t != nil && len(t.Turns) > 0 {
		return t
	}
	if len(known) == 0 && t != nil {
		return t
	}
	t = &direct.Thread{Bot: m.botID, Chat: m.chatID, History: known}
	if len(known) > 0 {
		t.Seen = known[len(known)-1].Answer
	}
	return t
}

// unsentMessages are those that never left this machine. One that did may
// have arrived, and would be answered twice: it waits for the server.
func (m *Model) unsentMessages() []string {
	var ids []string
	for _, it := range m.tr.Outstanding() {
		if out := m.outbox[it.ClientID]; !out.sent && len(out.atts) == 0 {
			ids = append(ids, it.ClientID)
			delete(m.outbox, it.ClientID)
		}
	}
	return ids
}

func (m *Model) markSent(id string) {
	if out, ok := m.outbox[id]; ok {
		out.sent = true
		m.outbox[id] = out
	}
}

// leaveDirect ends Direct mode without a word: another chat is opened, or
// the program ends. The turns are in the store.
func (m *Model) leaveDirect() {
	m.direct.stop()
	m.direct = directState{session: m.direct.session + 1}
}

const textDirectSyncing = "Bringing this chat back to the server…"

// directHold keeps in the box what cannot be sent in Direct mode.
func (m *Model) directHold() (cmd tea.Cmd, held bool) {
	switch {
	case !m.direct.on:
		return nil, false
	case m.direct.syncing:
		return m.setNotify(textDirectSyncing, noticeTime), true
	case len(m.atts) > 0:
		return m.setNotify("Direct mode sends text only. Backspace in the empty box removes the file.", noticeTime), true
	}
	return nil, false
}

// directRefusesCommand: the bot's own commands are the server's. As plain
// text the model would only guess what they mean.
func (m *Model) directRefusesCommand(text string) (tea.Cmd, bool) {
	word, _, _ := strings.Cut(text, " ")
	if !m.direct.on || !strings.HasPrefix(word, "/") || strings.Contains(word[1:], "/") {
		return nil, false // (a path is no command)
	}
	return m.setNotify(client.Printable(word)+" needs the server", noticeTime), true
}
