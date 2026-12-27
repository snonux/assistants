package tui

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/direct"
)

// The way back from Direct mode (directmode.go) to the server.

// probeServer asks after a while whether the server is there again.
func (m *Model) probeServer(after time.Duration) tea.Cmd {
	session, be := m.direct.session, m.be
	return tea.Tick(after, func(time.Time) tea.Msg {
		_, err := be.Info()
		// One that refuses the password is there too: following its
		// stream then asks for the new one.
		return directProbed{session: session, ok: !unreachable(err)}
	})
}

func (m *Model) onDirectProbed(msg directProbed) tea.Cmd {
	d := &m.direct
	switch {
	case msg.session != d.session || !d.on || d.manual || d.syncing:
		return nil
	case !msg.ok:
		return m.probeServer(directProbe)
	case d.cancel != nil:
		d.back = true // the answer that is being written comes along
		return nil
	}
	return m.syncDirect()
}

// syncDirect brings the turns to the server and goes back to it. Without
// turns there is only the way back.
func (m *Model) syncDirect() tea.Cmd {
	d := &m.direct
	d.syncing, d.back = true, false
	session, store, be, t := d.session, m.opts.Direct.Store, m.be, copyThread(d.thread)
	if len(t.Turns) == 0 {
		return m.onDirectSynced(directSynced{session: session, thread: t})
	}
	return func() tea.Msg {
		moved, err := importThread(be, store, t)
		return directSynced{session: session, thread: t, moved: moved, err: err}
	}
}

// copyThread: the background work changes the thread it is given.
func copyThread(t *direct.Thread) *direct.Thread {
	c := *t
	c.Turns = append([]client.Exchange(nil), t.Turns...)
	c.History = append([]client.Exchange(nil), t.History...)
	return &c
}

type cannotImport struct{}

func (cannotImport) Error() string { return "this server is too old to take Direct mode's answers" }

func importThread(be Backend, store *direct.Store, t *direct.Thread) (moved bool, err error) {
	info, err := be.Info()
	if err != nil {
		return false, err
	}
	server, ok := be.(direct.Server)
	if !ok || !info.ChatImport {
		return false, cannotImport{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), syncTimeout)
	defer cancel()
	return direct.Sync(ctx, server, store, t)
}

func (m *Model) onDirectSynced(msg directSynced) tea.Cmd {
	d := &m.direct
	if msg.session != d.session {
		return nil // another chat is open; the store knows what is left
	}
	d.syncing = false
	if msg.err != nil {
		if _, old := msg.err.(cannotImport); !old {
			// Busy with an answer of its own, or gone again: the chat
			// stays usable as it is, and the next probe tries again.
			d.thread = msg.thread
			d.declined = false
			return tea.Batch(m.probeServer(directProbe), m.setNotify("Still in Direct mode: "+errText(msg.err), noticeTime))
		}
	}
	said := len(d.thread.Turns)
	declined := d.declined
	m.leaveDirect()
	m.direct.declined = declined
	return m.backOnServer(msg, said)
}

// backOnServer follows the server's chat again, with a fresh history: it
// has the turns now.
func (m *Model) backOnServer(msg directSynced, said int) tea.Cmd {
	m.gen++
	m.epoch, m.lastEv, m.attempt = "", 0, directAfter-1 // away again at once: no need to wait as long
	m.tr.RemoveNotice(directKey)
	if said == 0 {
		m.attempt = 0
	}
	delete(m.commands, m.botID) // asked for while nobody answered
	cmds := []tea.Cmd{m.loadBots(false), m.loadChats(m.botID), m.loadCommands(m.botID), m.loadModels(), m.loadInfo()}
	if msg.thread.Chat != m.chatID && msg.err == nil && said > 0 {
		m.chatID = msg.thread.Chat
		m.draftMoved(m.botID, m.chatID)
		if m.opts.SaveLast != nil {
			m.opts.SaveLast(m.botID, m.chatID)
		}
	}
	switch {
	case msg.err != nil:
		cmds = append(cmds, m.setNotify("Back on the server. "+errText(msg.err)+": they stay on this machine.", 2*noticeTime))
	case msg.moved:
		cmds = append(cmds, m.setNotify("Back on the server. This chat was deleted there: what was said in Direct mode is in this new one.", 2*noticeTime))
	case said > 0:
		cmds = append(cmds, m.setNotify("Back on the server. What was said in Direct mode is saved in this chat.", 2*noticeTime))
	}
	if m.chatID != "" {
		cmds = append(cmds, m.dial())
	} else if pending := m.tr.Outstanding(); len(pending) > 0 {
		// Direct mode left a draft's first message waiting if it had a file.
		cmds = append(cmds, m.createChatFor(pending[0].ClientID))
	}
	m.layout()
	m.refreshView(true)
	return tea.Batch(cmds...)
}

// directBacklog: turns of chats that are not open any more, or of an
// earlier run of the program.
type directBacklog struct {
	busy bool
	told string // the last problem said, so that it is said once
}

type directCaughtUp struct {
	saved int
	err   error
}

// catchUpDirect brings those to the server. It is asked often (each time a
// chat opens, and with the lists) and mostly finds an empty directory.
func (m *Model) catchUpDirect() tea.Cmd {
	if m.opts.Direct == nil || m.direct.on || m.unsynced.busy {
		return nil
	}
	store, be := m.opts.Direct.Store, m.be
	threads := store.Pending()
	if len(threads) == 0 {
		return nil
	}
	m.unsynced.busy = true
	return func() tea.Msg {
		var done directCaughtUp
		for _, t := range threads {
			before := len(t.History) // not Turns: some may be added meanwhile
			_, err := importThread(be, store, t)
			done.saved += len(t.History) - before
			if err != nil {
				done.err = err
			}
		}
		return done
	}
}

func (m *Model) onCaughtUp(msg directCaughtUp) tea.Cmd {
	m.unsynced.busy = false
	var cmds []tea.Cmd
	if msg.saved > 0 {
		// An open chat among them follows by itself: the server ends its
		// stream, and the next one brings the new history.
		cmds = append(cmds, m.loadChats(m.botID), m.setNotify("Earlier answers of Direct mode are saved on the server now ("+itoa(msg.saved)+").", noticeTime))
	}
	if msg.err != nil && !unreachable(msg.err) && errText(msg.err) != m.unsynced.told {
		m.unsynced.told = errText(msg.err)
		cmds = append(cmds, m.setNotify("Answers of Direct mode are not on the server yet: "+m.unsynced.told, noticeTime))
	}
	return tea.Batch(cmds...)
}

// rememberChat keeps the end of the open chat on this machine, for a
// start without the server. Only when Direct mode was set up: otherwise
// no chat text is written to the disk.
func (m *Model) rememberChat() {
	if m.opts.Direct == nil || !m.opts.Direct.Auto || m.temp != nil || m.chatID == "" || m.direct.on {
		return
	}
	t := direct.Thread{Bot: m.botID, Chat: m.chatID, History: exchangesOf(m.tr.Items)}
	if n := len(t.History); n > 0 {
		t.Seen = t.History[n-1].Answer
	}
	_ = m.opts.Direct.Store.SaveLast(t) // losing it costs only that convenience
}

// rememberBots keeps who there is, for the same start.
func (m *Model) rememberBots() {
	if d := m.opts.Direct; d != nil && d.Auto && !d.Offline && !m.direct.on && d.SaveBots != nil {
		d.SaveBots(m.bots)
	}
}
