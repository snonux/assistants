package tui

import (
	"fmt"
	"strconv"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/client"
)

// The open temporary chats (docs/API.md, "The open ones"): /temp list
// and /temp end-all. A temporary chat is in no list of chats; this
// screen remembers the ones it opened this session, and a client that
// died has lost its ids, while the chats live on and count against the
// server's limit. The server's list is the way back. It is asked for
// each time it is shown and never written down.

const (
	tempListAction = "temporary chats"
	textTempNone   = "No temporary chats are open."
	// textTempLimitHint follows the server's sentence when it has too
	// many: where the others are.
	textTempLimitHint = "/temp list shows them (Enter opens, d ends one), /temp end-all ends them"
	textTempListHint  = "Enter opens · d ends it · D ends all · Esc"
	textTempUsage     = "usage: /temp · /temp list · /temp end-all"
)

// tempArg is /temp with a word behind it.
func (m *Model) tempArg(arg string) tea.Cmd {
	switch arg {
	case "":
		return m.tempCommand(m.botID)
	case "list", "ls":
		return m.tempList("")
	case "end-all", "endall":
		return m.tempEndAllCommand()
	}
	return m.setNotify(textTempUsage, noticeTime)
}

// tempLimited answers a create the server refused because too many
// temporary chats are open: its sentence, and the way to the others.
func (m *Model) tempLimited(err error) tea.Cmd {
	return m.setNotify(errText(err)+" · "+textTempLimitHint, 3*noticeTime)
}

// tempList asks the server for the open temporary chats and shows
// them. note is said when there are none left (after one was ended).
func (m *Model) tempList(note string) tea.Cmd {
	if cmd := m.needLevel4(); cmd != nil {
		return cmd
	}
	be := m.be
	return m.do(tempListAction, func() (func() tea.Cmd, error) {
		list, err := be.TemporaryChats()
		if err != nil {
			return nil, err
		}
		return func() tea.Cmd { return m.showTempList(list, note) }, nil
	})
}

// showTempList opens the picker over the open temporary chats.
func (m *Model) showTempList(list *client.TemporaryList, note string) tea.Cmd {
	if len(list.Chats) == 0 {
		if m.mode == modePicker {
			m.closeOverlay()
		}
		return m.setNotify(first(note, textTempNone), noticeTime)
	}
	byID := map[string]client.TemporaryChat{}
	p := &picker{title: fmt.Sprintf("temporary chats (%d of %d)", len(list.Chats), list.Limit), hint: textTempListHint}
	for _, c := range list.Chats {
		byID[c.ID] = c
		p.items = append(p.items, pickItem{label: m.tempRowLabel(c), desc: tempRowEnds(c, m.now()), value: c.ID})
	}
	p.onPick = func(it pickItem) tea.Cmd { return m.openListed(byID[it.value]) }
	p.onKey = func(key string, it pickItem) (tea.Cmd, bool) {
		switch key {
		case "d":
			return m.endListed(byID[it.value]), true
		case "D":
			return m.tempEndAllCommand(), true
		}
		return nil, false
	}
	m.openPicker(p)
	return nil
}

// tempRowLabel is a row of the list: the bot, the chat's name (which is
// "Temporary chat" unless it was renamed: the server makes no title
// from what was said), and whether it is the one on screen.
func (m *Model) tempRowLabel(c client.TemporaryChat) string {
	label := first(botLabel(c.BotName, c.BotRole), c.Bot) + " / " + client.Printable(first(c.Name, "Temporary chat"))
	if m.tempLive() && m.temp.chat == c.ID {
		label += " (open here)"
	}
	return label
}

// tempRowEnds is when a listed chat ends, by the minute.
func tempRowEnds(c client.TemporaryChat, now time.Time) string {
	left := c.Expires.Sub(now)
	switch {
	case c.Running:
		return "answering"
	case left < time.Minute:
		return "ends in under a minute"
	}
	return "ends in " + strconv.Itoa(int((left+time.Minute-1)/time.Minute)) + " min"
}

// openListed opens a chat of the list. The server serves its history
// while it lives, so one that another process left behind opens like
// the one made here. One this screen parked comes back with its text.
func (m *Model) openListed(c client.TemporaryChat) tea.Cmd {
	m.closeOverlay()
	switch {
	case c.ID == "":
		return nil
	case m.tempLive() && m.temp.chat == c.ID:
		return m.setNotify("This temporary chat is open already.", noticeTime)
	}
	if t := m.tempByID(c.ID); t != nil {
		return m.openTemp(t)
	}
	if m.tempAway != nil && m.tempAway.chat == c.ID {
		return m.openTemp(m.tempAway)
	}
	return m.openTemp(&tempChat{bot: c.Bot, chat: c.ID, expires: c.Expires})
}

// endListed ends one chat of the list, after the question /end asks,
// and shows the list again.
func (m *Model) endListed(c client.TemporaryChat) tea.Cmd {
	if c.ID == "" {
		return nil
	}
	if m.tempLive() && m.temp.chat == c.ID {
		m.closeOverlay()
		return m.endCommand() // the open one: as /end, which leaves a new chat on screen
	}
	be := m.be
	m.openConfirmStrict("End the temporary chat with "+first(c.BotName, c.Bot)+"? Nothing of it is kept.", "", func() tea.Cmd {
		return m.do(endAction, func() (func() tea.Cmd, error) {
			if err := be.DeleteChat(c.Bot, c.ID); err != nil && !client.IsNotFound(err) {
				return nil, err
			}
			return func() tea.Cmd {
				m.forgetTemp(c.ID)
				return m.tempList(textTempOver)
			}, nil
		})
	})
	return nil
}

// tempEndAllCommand is /temp end-all (and D in the list): end every
// open temporary chat, those of other devices and of clients that died
// included. The question's default is no: there is no undo.
func (m *Model) tempEndAllCommand() tea.Cmd {
	if cmd := m.needLevel4(); cmd != nil {
		return cmd
	}
	m.openConfirmStrict("End all temporary chats, on every device? Nothing of them is kept.", "", m.tempEndAll)
	return nil
}

func (m *Model) tempEndAll() tea.Cmd {
	be := m.be
	tracked := m.liveTemps()
	return m.do(endAction, func() (func() tea.Cmd, error) {
		n, err := be.EndTemporaryChats()
		if err != nil {
			return nil, err
		}
		return func() tea.Cmd {
			// The open chat hears its own close on the stream. Forget
			// the chats tracked at dispatch, since a chat opened while
			// waiting for the reply may still be live on the server.
			for _, t := range tracked {
				m.forgetTemp(t.chat)
			}
			return m.setNotify(tempEndedCount(n), noticeTime)
		}, nil
	})
}

func tempEndedCount(n int) string {
	switch n {
	case 0:
		return textTempNone
	case 1:
		return "Ended 1 temporary chat: nothing of it is kept."
	}
	return "Ended " + strconv.Itoa(n) + " temporary chats: nothing of them is kept."
}
