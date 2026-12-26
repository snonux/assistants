package tui

import (
	"os"
	"strconv"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"git.buetow.org/assistants/internal/client"
)

// Temporary chats (docs/API.md, level 4). A temporary chat is made on
// the server at once and is not kept there. This screen keeps it in
// memory only: it is in no list, not in the saved state (last chat,
// drafts) and the text in its message box is never written to a file.
// Every one opened in this session stays known while it lives, so quit
// can warn about all of them; /temp still goes back to the last one
// left for another chat. The others (of another device, of a client
// that died) are on the server's list: templist.go.

const (
	textTempBanner  = "Temporary chat · not saved on this server, still sent to the model provider"
	textTempHint    = "/temp for a new temporary chat, Ctrl-K for your chats"
	textTempNoShare = "A temporary chat cannot be shared: a share is a copy that is kept. Export it as Markdown to keep it yourself."
	textTempNoFork  = "A temporary chat cannot be branched: a branch would be a chat that is kept."
	textTempLeft    = "The temporary chat stays open until its time is up · /temp goes back to it"
	textKindSaved   = "● Saved · /temp: a temporary chat"
	textKindTemp    = "◌ Temporary, not saved · /saved: back to the saved chats"
	textKindOver    = "◌ Temporary, ended · /saved: back to the saved chats"
	textSavedHere   = "This chat is saved already · /temp goes to a temporary one"
	textTempOver    = "The temporary chat has ended: nothing of it is kept."
	textTempQuit    = "End the temporary chat? It is lost when you quit."
	textComposer    = "Message… (Enter sends, Alt-Enter new line, ? for keys)"
	tempEndedKey    = "temp-ended" // the transcript's line about the end
	endAction       = "end the temporary chat"
	tempAction      = "temporary chat"
	// tempMark is the status line's mark of a temporary chat.
	tempMark = "◌ Temporary"
)

// tempChat is a temporary chat this screen knows of.
type tempChat struct {
	bot, chat string
	expires   time.Time // when it ends unless something is said; zero: not told
	ended     string    // the sentence of its end; "" while it lives
	// draft is the message box's text while another chat is open. It
	// lives here and nowhere else. atts are the files that waited in
	// the tray then: uploaded for this chat, they go nowhere else.
	draft string
	atts  []*attachment
}

// tempByID is the live temporary chat this session opened with that
// id, or nil.
func (m *Model) tempByID(id string) *tempChat {
	for _, t := range m.temps {
		if t.chat == id && t.ended == "" {
			return t
		}
	}
	return nil
}

// rememberTemp keeps a temporary chat this session opened, so quit
// still knows it after another one has been left in its place.
func (m *Model) rememberTemp(t *tempChat) {
	if t == nil || t.chat == "" || t.ended != "" {
		return
	}
	if m.tempByID(t.chat) != nil {
		return
	}
	m.temps = append(m.temps, t)
}

// lastParked is the most recently remembered live temporary chat that
// is not the open one: the one /temp goes back to.
func (m *Model) lastParked() *tempChat {
	for i := len(m.temps) - 1; i >= 0; i-- {
		t := m.temps[i]
		if t.ended == "" && t != m.temp {
			return t
		}
	}
	return nil
}

// forgetTemp drops a temporary chat that has ended, and points /temp
// at another parked one if that was the chat it would have opened.
func (m *Model) forgetTemp(id string) {
	kept := m.temps[:0]
	for _, t := range m.temps {
		if t.chat != id {
			kept = append(kept, t)
		}
	}
	m.temps = kept
	if m.tempAway != nil && m.tempAway.chat == id {
		m.tempAway = m.lastParked()
	}
}

// liveTemps is every live temporary chat this session opened: the
// open one, the parked ones, and tempAway if a path left it out.
func (m *Model) liveTemps() []*tempChat {
	var live []*tempChat
	seen := map[string]bool{}
	add := func(t *tempChat) {
		if t == nil || t.ended != "" || t.chat == "" || seen[t.chat] {
			return
		}
		seen[t.chat] = true
		live = append(live, t)
	}
	if m.tempLive() {
		add(m.temp)
	}
	for _, t := range m.temps {
		add(t)
	}
	add(m.tempAway)
	return live
}

// tempLive reports that the open chat is a temporary one that lives.
func (m *Model) tempLive() bool { return m.temp != nil && m.temp.ended == "" }

// tempOver reports that the open chat is a temporary one that ended:
// it stays readable, and nothing can be sent in it.
func (m *Model) tempOver() bool { return m.temp != nil && m.temp.ended != "" }

// tempScope is the temporary chat a file attached now is uploaded
// for; "" for an ordinary upload.
func (m *Model) tempScope() string {
	if m.tempLive() {
		return m.temp.chat
	}
	return ""
}

// needLevel4 refuses what a server before temporary chats cannot do:
// it would make an ordinary chat, which is kept.
func (m *Model) needLevel4() tea.Cmd {
	if m.info != nil && !m.info.Supports(4) {
		return m.setNotify(capital(client.ErrTooOld4.Error())+".", 2*noticeTime)
	}
	return nil
}

// needLevel5 refuses what came with assistants 0.5.0: a picture from a
// prompt before the bot exists.
func (m *Model) needLevel5() tea.Cmd {
	if m.info != nil && !m.info.Supports(5) {
		return m.setNotify(capital(client.ErrTooOld5.Error())+".", 2*noticeTime)
	}
	return nil
}

// tempCommand is /temp (and Ctrl-T in the switcher): a new temporary
// chat with the bot, made on the server at once. With one still open
// behind another chat it goes back to that one instead: a second new
// one would only use up the server's few.
func (m *Model) tempCommand(botID string) tea.Cmd {
	if cmd := m.needLevel4(); cmd != nil {
		return cmd
	}
	if m.tempLive() {
		return m.setNotify("This is a temporary chat already · /clear starts it afresh, /end ends it", noticeTime)
	}
	if away := m.tempAway; away != nil {
		return tea.Batch(m.openTemp(away), m.setNotify("Back in the temporary chat · /end ends it", noticeTime))
	}
	if away := m.lastParked(); away != nil {
		return tea.Batch(m.openTemp(away), m.setNotify("Back in the temporary chat · /end ends it", noticeTime))
	}
	if off := m.info.TemporaryOff(); off != "" {
		// The server said so with its info: its sentence, and no
		// request that could only be refused with the same words.
		return m.setNotify(client.Printable(off), 2*noticeTime)
	}
	be := m.be
	return m.do(tempAction, func() (func() tea.Cmd, error) {
		info, err := be.CreateTemporaryChat(botID)
		if client.IsTemporaryLimit(err) {
			return func() tea.Cmd { return m.tempLimited(err) }, nil
		}
		if err != nil {
			return nil, err // 403 temporary_off: the server's sentence
		}
		return func() tea.Cmd { return m.openTemp(newTempChat(botID, info)) }, nil
	})
}

// kindText says which of the two kinds the open chat is, and how to get
// to the other. It stands in the rule above the message box, in every
// chat: a saved one used to say nothing. "" where there are no two kinds
// (Direct mode, a server without temporary chats).
func (m *Model) kindText() string {
	switch {
	case m.tempOver():
		return textKindOver
	case m.temp != nil:
		return textKindTemp
	case m.direct.on || m.info == nil || !m.info.Supports(4):
		return ""
	}
	return textKindSaved
}

// rememberSaved notes the open chat as the bot's last saved one. One
// that turns out to be temporary with its stream's opening is found out
// by savedCommand.
func (m *Model) rememberSaved() {
	if m.temp != nil || m.chatID == "" {
		return
	}
	if m.lastSaved == nil {
		m.lastSaved = map[string]string{}
	}
	m.lastSaved[m.botID] = m.chatID
}

// savedCommand is /saved: out of a temporary chat, back to the saved one
// that was open before it, or to a new one. The temporary chat is not
// ended by that (open says so).
func (m *Model) savedCommand() tea.Cmd {
	if m.temp == nil {
		return m.setNotify(textSavedHere, noticeTime)
	}
	chat := m.lastSaved[m.botID]
	if _, listed := m.chatInfo(m.botID, chat); !listed {
		chat = "" // deleted meanwhile, or no saved chat after all
	}
	return m.openChat(m.botID, chat)
}

func newTempChat(botID string, info *client.ChatInfo) *tempChat {
	t := &tempChat{bot: botID, chat: info.ID}
	if info.Expires != nil {
		t.expires = *info.Expires
	}
	return t
}

// openTemp opens a temporary chat. Unlike openChat it leaves no trace
// in the saved state.
func (m *Model) openTemp(t *tempChat) tea.Cmd { return m.open(t.bot, t.chat, t) }

// parkTemp runs when another chat opens over a temporary one. A live
// one is kept for /temp, with the text of its message box; one that
// ended is forgotten. Earlier parked chats stay in temps.
func (m *Model) parkTemp(next *tempChat) (parked bool) {
	if next != nil && (next == m.tempAway || (m.tempAway != nil && next.chat == m.tempAway.chat)) {
		m.tempAway = nil // going back to it
	}
	if !m.tempLive() || m.temp == next {
		return false
	}
	m.temp.draft = m.ta.Value()
	var rest []*attachment
	for _, a := range m.atts {
		if a.scope == m.temp.chat {
			m.temp.atts = append(m.temp.atts, a)
		} else {
			rest = append(rest, a)
		}
	}
	m.atts = rest
	m.rememberTemp(m.temp)
	m.tempAway = m.temp
	return true
}

// adoptTemp runs when the opening of a stream says the chat is a
// temporary one. Opened by /temp it is known already and only its end
// time is taken. Opened by its id (`assistants chat -c`), the id was
// written as the last chat a moment ago: that is taken back.
func (m *Model) adoptTemp(info client.ChatInfo) {
	if !info.Temporary {
		return
	}
	m.takeAsTemp()
	if info.Expires != nil {
		m.temp.expires = *info.Expires
	}
}

// takeAsTemp makes the open chat a temporary one of this screen when
// it was opened as an ordinary chat by its id: what was written to the
// saved state on the way (the last chat, a draft) is taken back.
func (m *Model) takeAsTemp() {
	if m.temp != nil {
		return
	}
	m.temp = &tempChat{bot: m.botID, chat: m.chatID}
	m.rememberTemp(m.temp)
	if m.opts.SaveLast != nil {
		m.opts.SaveLast(m.botID, "")
	}
	if m.opts.SaveDraft != nil && m.draftKey == m.chatID {
		m.opts.SaveDraft(m.draftKey, "")
	}
	m.draftKey, m.draftSaved = "", ""
	m.layout()
}

// tempGone answers a 404 on the open chat's stream, and reports
// whether the chat was a temporary one. One this screen knows as
// temporary has ended whatever the code says. One it opened by an id
// alone (`assistants chat -c`, the saved last chat of an older client)
// is known by the server's code temporary_ended: the end is shown, not
// "this chat no longer exists".
func (m *Model) tempGone(err *client.Error) (tea.Cmd, bool) {
	why := client.TemporaryEnded
	if client.IsTemporaryEnded(err) {
		m.takeAsTemp()
		why = first(err.Message, why)
	}
	if m.temp == nil {
		return nil, false
	}
	return m.tempEnded(why), true
}

// tempEnded shows the end of the open temporary chat: the server's
// sentence, what was said stays readable, nothing more can be sent,
// and nothing reconnects (the chat answers 404 from now on).
func (m *Model) tempEnded(why string) tea.Cmd {
	if m.temp == nil || m.temp.ended != "" {
		return nil
	}
	m.closeConn()
	m.gen++ // what is still on its way from the old connection is dropped
	m.temp.ended = client.Printable(first(why, client.TemporaryEnded))
	m.forgetTemp(m.temp.chat)
	m.starting, m.reconnecting, m.abortWanted, m.fatal = false, false, false, ""
	m.setRunning(false, "")
	for id := range m.outbox {
		m.tr.FailSend(id, m.temp.ended)
	}
	m.outbox = map[string]outgoing{}
	m.atts = nil // its files went with it
	if m.mode == modeDialog {
		m.dlg, m.mode = nil, modeChat
	}
	m.tr.Notice(tempEndedKey, m.temp.ended)
	m.ta.Placeholder = textTempHint
	m.layout()
	m.refreshView(true)
	return nil
}

// tempRefused answers a message typed into a temporary chat that has
// ended.
func (m *Model) tempRefused() tea.Cmd {
	return m.setNotify(m.temp.ended+" · "+textTempHint, 2*noticeTime)
}

// endCommand is /end: end the temporary chat, after a question whose
// default is no (there is no undo).
func (m *Model) endCommand() tea.Cmd {
	switch {
	case m.temp == nil:
		return m.setNotify("/end ends a temporary chat (/temp); this chat is kept, /clear deletes it", noticeTime)
	case m.tempOver():
		return m.tempRefused()
	}
	m.openConfirmStrict("End this temporary chat? Nothing of it is kept.", "", m.endTemp)
	return nil
}

// endTemp deletes the open temporary chat on the server and leaves an
// ordinary new chat on the screen.
func (m *Model) endTemp() tea.Cmd {
	t, be := m.temp, m.be
	if t == nil {
		return nil
	}
	m.deleting = t.chat // the stream's "deleted" is this client's own: see onClosed
	return m.do(endAction, func() (func() tea.Cmd, error) {
		if err := be.DeleteChat(t.bot, t.chat); err != nil && !client.IsNotFound(err) {
			return nil, err
		}
		return func() tea.Cmd {
			m.deleting = ""
			t.ended = textTempOver // not parked by the open that follows
			m.forgetTemp(t.chat)
			if m.temp != t {
				return m.setNotify(textTempOver, noticeTime)
			}
			return tea.Batch(m.openChat(t.bot, ""), m.setNotify(textTempOver, noticeTime))
		}, nil
	})
}

// clearTemp is /clear in a temporary chat: end it and open a new
// temporary chat. There is nothing to restore, so no undo is offered.
func (m *Model) clearTemp() tea.Cmd {
	t, be := m.temp, m.be
	if t.ended == "" {
		m.deleting = t.chat
	}
	return m.do(endAction, func() (func() tea.Cmd, error) {
		if t.ended == "" {
			if err := be.DeleteChat(t.bot, t.chat); err != nil && !client.IsNotFound(err) {
				return nil, err
			}
		}
		info, err := be.CreateTemporaryChat(t.bot)
		return func() tea.Cmd { return m.onTempCleared(t, info, err) }, nil
	})
}

// onTempCleared opens the new temporary chat; when the server made
// none, the old one is shown as ended with the server's reason.
func (m *Model) onTempCleared(old *tempChat, info *client.ChatInfo, err error) tea.Cmd {
	m.deleting = ""
	if m.temp != old {
		m.forgetTemp(old.chat) // the user moved on; the old one was ended
		return nil
	}
	if client.IsTemporaryLimit(err) {
		return tea.Batch(m.tempEnded(client.TemporaryEnded), m.tempLimited(err))
	}
	if err != nil {
		return tea.Batch(m.tempEnded(client.TemporaryEnded), m.setNotify(tempAction+": "+errText(err), 2*noticeTime))
	}
	old.ended = textTempOver
	m.forgetTemp(old.chat)
	return tea.Batch(m.openTemp(newTempChat(old.bot, info)), m.setNotify(textCleared, noticeTime))
}

// quit is Ctrl-C twice and /quit. Ask first when quitting would end
// any live temporary chats opened in this session.
func (m *Model) quit() tea.Cmd {
	live := m.liveTemps()
	if len(live) == 0 || m.quitting {
		m.shutdown()
		return tea.Quit
	}
	prompt := textTempQuit
	if len(live) > 1 {
		prompt = "End " + strconv.Itoa(len(live)) + " temporary chats? They are lost when you quit."
	}
	m.openConfirmStrict(prompt, "", func() tea.Cmd {
		m.quitting = true // a second Ctrl-C Ctrl-C does not wait for the server
		m.shutdown()
		be := m.be
		return tea.Batch(m.setNotify("ending the temporary chat…", noticeTime), func() tea.Msg {
			for _, t := range live {
				if err := be.DeleteChat(t.bot, t.chat); err != nil && !client.IsNotFound(err) {
					m.quitErr = err // read by Run once the program has ended
				}
			}
			return tea.Quit()
		})
	})
	return nil
}

// tempEnds is the banner's countdown, by the minute.
func (m *Model) tempEnds() string {
	if m.temp.expires.IsZero() {
		return ""
	}
	left := m.temp.expires.Sub(m.now())
	switch {
	case m.running || m.starting:
		return "" // it does not end while the bot answers; the moment moves with the answer
	case left <= 0:
		return " · ends any moment"
	case left < time.Minute:
		return " · ends in under a minute"
	}
	return " · ends in " + strconv.Itoa(int((left+time.Minute-1)/time.Minute)) + " min"
}

// Persistent warnings share layout space with the temporary chat notice.
// The latter stays under the head of a temporary chat, for as
// long as it is open: what "temporary" promises, and when it ends.
// After its end: why, and where to go.
func (m *Model) bannerLines() []string {
	rows := m.tempBannerLines()
	if m.info == nil || m.info.SyncConflicts <= 0 {
		return rows
	}
	text := " SYNC PAUSED for conflicting items (" + strconv.Itoa(m.info.SyncConflicts) + ") · F8 · Resolve on coordinator"
	style := lipgloss.NewStyle().Bold(true).Background(lipgloss.Color("160")).Foreground(lipgloss.Color("231"))
	warning := wrapHanging(text, max(20, m.mainWidth()-1))
	for i, line := range warning {
		warning[i] = style.Width(m.mainWidth() - 1).Render(line)
	}
	return append(warning, rows...)
}

func (m *Model) tempBannerLines() []string {
	if m.temp == nil {
		return nil
	}
	texts, style := []string{textTempBanner + m.tempEnds()}, m.st.accent
	if m.tempOver() {
		// The hint on a row of its own: wrapped behind the reason it was
		// easy to miss.
		texts, style = []string{m.temp.ended, textTempHint}, m.st.errText
	}
	var rows []string
	for _, text := range texts {
		for _, row := range wrapHanging(" "+text, max(20, m.mainWidth()-1)) {
			rows = append(rows, style.Render(row))
		}
	}
	return rows
}

// rescopeFiles runs when a chat opens with files waiting in the tray.
// A file is uploaded for one place: an ordinary chat does not find a
// temporary chat's upload, and a temporary chat takes only its own.
// Going into a temporary chat the files are sent again for it. Coming
// out of one they are dropped: what was attached to a chat that is not
// kept is not stored on the server behind the user's back.
func (m *Model) rescopeFiles() tea.Cmd {
	scope := m.tempScope()
	var keep []*attachment
	var again []string
	dropped := 0
	for _, a := range m.atts {
		switch {
		case a.scope == scope:
			keep = append(keep, a)
		case a.scope == "" && a.path != "" && scope != "":
			again = append(again, a.path)
		default:
			dropped++
		}
	}
	m.atts = keep
	if m.tempLive() {
		// Back in a temporary chat that was left: its files are back too.
		m.atts, m.temp.atts = append(m.atts, m.temp.atts...), nil
	}
	var cmds []tea.Cmd
	for _, path := range again {
		cmds = append(cmds, m.attach(path))
	}
	if dropped > 0 {
		cmds = append(cmds, m.setNotify("The files attached there were not taken along: attach them again here.", noticeTime))
	}
	m.layout()
	return tea.Batch(cmds...)
}

// tempFileDir is where the text for $EDITOR is written in a temporary
// chat: memory (/dev/shm) where the system has it, so that the text
// does not touch a disk on its way to the editor. "" is the usual
// temporary directory.
func (m *Model) tempFileDir() string {
	if m.temp == nil {
		return ""
	}
	if st, err := os.Stat("/dev/shm"); err == nil && st.IsDir() {
		return "/dev/shm"
	}
	return ""
}
