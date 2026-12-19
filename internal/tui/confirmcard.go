package tui

import (
	"encoding/json"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/snonux/assistants/internal/client"
)

// What the bot's browser asks before it sends something (docs/API.md,
// "Browser and vault"): a card pinned above the message box for as
// long as the question waits. It is not a passing notice and not one
// of the overlays: nothing covers it, and it goes only with an answer
// (here or on another client), at its deadline, or when the run stops.
//
// The card takes the keyboard of the chat while it waits: y is yes, n
// or Esc is no, Enter is no answer at all. A question can arrive in
// the middle of a word, so for confirmGrace after it appeared a y or
// an n is not taken as one.

// confirmGrace is how long a question must have been on screen before
// a typed letter answers it.
const confirmGrace = time.Second

// confirmState is the questions of the open chat.
type confirmState struct {
	queue []client.Confirmation // oldest first; the first one is shown
	since time.Time             // when the first one came on screen
	busy  bool                  // its answer is on its way
	// closed are the ids that are over: the list route may still name
	// one whose closing event has already arrived.
	closed map[string]bool
}

type (
	// confirmsMsg is the answer of the list route for a chat: the
	// open one (its questions are shown) or another (it is marked).
	confirmsMsg struct {
		bot, chat string
		list      []client.Confirmation
		err       error
	}
	confirmAnsweredMsg struct {
		chat, id string
		yes      bool
		err      error
	}
)

// confirmEvent takes the two stream events of a question; ours is
// false for every other event.
func (m *Model) confirmEvent(kind string, raw json.RawMessage) (cmd tea.Cmd, ours bool) {
	switch kind {
	case "browser_confirm":
		var c client.Confirmation
		if json.Unmarshal(raw, &c) != nil || c.ID == "" {
			return nil, true
		}
		return m.addConfirm(c.Clean()), true
	case "browser_confirm_closed":
		var closed struct {
			ID     string `json:"id"`
			Answer string `json:"answer"`
		}
		_ = json.Unmarshal(raw, &closed)
		for _, c := range m.asks.queue {
			if c.ID == closed.ID {
				m.closeConfirm(c.ID, c.Outcome(closed.Answer))
			}
		}
		m.markClosed(closed.ID) // also one this screen never showed
		return nil, true
	}
	return nil, false
}

func (m *Model) markClosed(id string) {
	if m.asks.closed == nil {
		m.asks.closed = map[string]bool{}
	}
	m.asks.closed[id] = true
}

// addConfirm queues a question, once. Several of one tool call are
// asked one after the other.
func (m *Model) addConfirm(c client.Confirmation) tea.Cmd {
	if m.asks.closed[c.ID] {
		return nil
	}
	for _, have := range m.asks.queue {
		if have.ID == c.ID {
			return nil
		}
	}
	if len(m.asks.queue) == 0 {
		m.asks.since = m.now()
	}
	m.asks.queue = append(m.asks.queue, c)
	delete(m.waiting, m.chatID) // it is on screen now, not waiting elsewhere
	m.layout()
	return m.startTicker() // the countdown
}

// closeConfirm takes a question off the screen and leaves one line
// about how it ended.
func (m *Model) closeConfirm(id, note string) {
	m.markClosed(id)
	for i, c := range m.asks.queue {
		if c.ID != id {
			continue
		}
		m.asks.queue = append(m.asks.queue[:i:i], m.asks.queue[i+1:]...)
		if i == 0 {
			m.asks.since, m.asks.busy = m.now(), false // the next one starts its own grace
		}
		m.tr.Notice("confirm:"+id, note)
		m.layout()
		m.refreshView(true)
		return
	}
}

// loadConfirms asks what waits in a chat. For the open chat it is how
// a question reaches a screen that was not there when it was asked.
func (m *Model) loadConfirms(bot, chat string) tea.Cmd {
	if chat == "" || !m.info.Supports(6) {
		return nil
	}
	return func() tea.Msg {
		list, err := m.be.Confirmations(bot, chat)
		return confirmsMsg{bot: bot, chat: chat, list: list, err: err}
	}
}

func (m *Model) onConfirms(msg confirmsMsg) tea.Cmd {
	if msg.err != nil {
		return nil // the stream brings the question too; nothing to say
	}
	if msg.chat != m.chatID {
		if len(msg.list) > 0 {
			m.waiting[msg.chat] = true
		} else {
			delete(m.waiting, msg.chat)
		}
		return nil
	}
	var cmds []tea.Cmd
	for _, c := range msg.list {
		cmds = append(cmds, m.addConfirm(c))
	}
	return tea.Batch(cmds...)
}

// checkWaiting asks, for the chats of a bot that are answering right
// now and are not on screen, whether one of them waits for the person.
// Only those can: a question lives inside a run.
func (m *Model) checkWaiting(bot string) tea.Cmd {
	if !m.info.Supports(6) {
		return nil
	}
	var cmds []tea.Cmd
	for _, c := range m.chats[bot] {
		switch {
		case c.ID == m.chatID:
		case !c.Running:
			delete(m.waiting, c.ID)
		case len(cmds) < 4: // more chats than that answering at once: the next refresh
			cmds = append(cmds, m.loadConfirms(bot, c.ID))
		}
	}
	return tea.Batch(cmds...)
}

// botWaiting reports that a chat of the bot, other than the open one,
// waits for an answer.
func (m *Model) botWaiting(bot string) bool {
	for _, c := range m.chats[bot] {
		if m.waiting[c.ID] && c.ID != m.chatID {
			return true
		}
	}
	return false
}

// leaveConfirms is called when another chat opens: what waited here
// still waits, and the list says so.
func (m *Model) leaveConfirms() {
	if len(m.asks.queue) > 0 && m.chatID != "" {
		m.waiting[m.chatID] = true
	}
	m.asks = confirmState{}
}

// confirmCardKey gives a key to the card. Keys with Ctrl or Alt and
// the keys that move the view pass on: reading the page of the chat
// while deciding must work. Everything that would type is held back,
// so that a sentence in the making cannot answer.
func (m *Model) confirmCardKey(msg tea.KeyMsg) (tea.Cmd, bool) {
	if len(m.asks.queue) == 0 || m.mode != modeChat {
		return nil, false
	}
	c := m.asks.queue[0]
	hint := "y: " + c.YesLabel() + " · n: " + c.NoLabel()
	key := strings.ToLower(msg.String())
	switch {
	case msg.Type == tea.KeyEsc:
		return m.answerConfirm(false), true
	case msg.Paste:
		return m.setNotify("A question is waiting. "+hint, noticeTime), true
	case key == "y" || key == "n":
		if m.now().Sub(m.asks.since) < confirmGrace {
			return m.setNotify("Read the question first, then "+hint, noticeTime), true
		}
		return m.answerConfirm(key == "y"), true
	case msg.Type == tea.KeyEnter:
		return m.setNotify("Enter does not answer. "+hint, noticeTime), true
	case msg.Type == tea.KeyRunes && !msg.Alt, msg.Type == tea.KeySpace, msg.Type == tea.KeyBackspace, msg.Type == tea.KeyTab:
		return m.setNotify("A question is waiting. "+hint, noticeTime), true
	}
	return nil, false
}

// answerConfirm sends the answer for the question on screen.
func (m *Model) answerConfirm(yes bool) tea.Cmd {
	if m.asks.busy {
		return nil
	}
	m.asks.busy = true
	bot, chat, id := m.botID, m.chatID, m.asks.queue[0].ID
	return func() tea.Msg {
		return confirmAnsweredMsg{chat: chat, id: id, yes: yes, err: m.be.AnswerConfirmation(bot, chat, id, yes)}
	}
}

func (m *Model) onConfirmAnswered(msg confirmAnsweredMsg) tea.Cmd {
	if msg.chat != m.chatID {
		return nil
	}
	answer := map[bool]string{true: "yes", false: "no"}[msg.yes]
	switch {
	case msg.err == nil:
		for _, c := range m.asks.queue {
			if c.ID == msg.id {
				m.closeConfirm(c.ID, c.Outcome(answer))
			}
		}
		return nil
	case client.IsConfirmationGone(msg.err):
		m.closeConfirm(msg.id, client.ConfirmGone)
		return nil
	case client.IsAuth(msg.err):
		m.asks.busy = false
		return m.authLost()
	}
	m.asks.busy = false // the question still stands: answer again
	return m.setNotify("The answer was not sent: "+errText(msg.err), 8*time.Second)
}

// confirmClock is the time left to answer.
func confirmClock(c client.Confirmation, now time.Time) string {
	if c.ExpiresAt.IsZero() {
		return ""
	}
	left := c.ExpiresAt.Sub(now)
	if left <= 0 {
		return "time is up"
	}
	return elapsed(left+time.Second-1) + " left"
}

// confirmCardLines draws the card. Nothing of it is cut at the right
// edge: the origin and the values wrap, because a cut line would hide
// exactly what the person is asked to agree to.
func (m *Model) confirmCardLines() []string {
	if len(m.asks.queue) == 0 {
		return nil
	}
	c := m.asks.queue[0]
	width := max(10, m.mainWidth()-4)
	bar := m.st.errText.Render("▌ ")
	head := m.st.errText.Bold(true).Render(c.Title())
	if clock := confirmClock(c, m.now()); clock != "" {
		head += m.st.dim.Render("  " + clock)
	}
	if more := len(m.asks.queue) - 1; more > 0 {
		head += m.st.dim.Render("  · " + itoa(more) + " more waiting")
	}
	lines := []string{bar + head}
	for _, row := range strings.Split(ansi.Hardwrap("To: "+c.Origin(), width, true), "\n") {
		lines = append(lines, bar+m.st.accent.Bold(true).Render(row))
	}
	lines = append(lines, m.confirmBodyRows(c, bar, width)...)
	keys := "y " + c.YesLabel() + " · n or Esc " + c.NoLabel() + " · Enter does not answer"
	if m.asks.busy {
		keys = "Sending your answer…"
	}
	for _, row := range wrapHanging(keys, width) {
		lines = append(lines, bar+m.st.dim.Render(row))
	}
	return lines
}

// confirmBodyRows wraps the body and keeps the card on the screen: a
// request with more lines than there is room for says how many are
// not shown rather than pushing the keys out of sight.
func (m *Model) confirmBodyRows(c client.Confirmation, bar string, width int) []string {
	var rows []string
	for _, line := range c.Body() {
		for _, row := range wrapHanging(line, width) {
			// A value without a space (a token, an address) is broken
			// at the edge rather than cut by the terminal.
			for _, part := range strings.Split(ansi.Hardwrap(row, width, true), "\n") {
				rows = append(rows, bar+part)
			}
		}
	}
	room := max(4, m.height-14)
	if len(rows) > room {
		hidden := len(rows) - room + 1
		rows = append(rows[:room-1], bar+m.st.errText.Render("… "+itoa(hidden)+" more lines do not fit: enlarge the window to read all of it before you answer"))
	}
	return rows
}
