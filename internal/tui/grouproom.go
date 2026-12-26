package tui

import (
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/modal"
)

// /group: the one room with all bots, in the main column while it is
// open. It has a message box of its own with the composer's keys
// (keyset.go acts on this box meanwhile), so that a half-written
// message to a bot is not touched. The room has no stream: it is asked
// for again and again, quickly while bots answer. groupform.go is its
// settings; `assistants group` does the same from a shell.

const (
	groupBusyPoll = time.Second
	groupIdlePoll = 4 * time.Second
	// groupGap is how long one sender's messages stay under one name.
	groupGap = 5 * time.Minute
	maxGroup = 5 // rows of the message box

	textGroupWaiting = "Waiting for the bots…"
	textGroupHint    = "Enter sends · Tab @name · PgUp/PgDn scroll · Ctrl-S settings · Esc closes"
)

// groupPost outlives the room so a retry after reopening uses the same
// id, which the server takes only once.
type groupPost struct {
	id, text string
	sending  bool
}

// groupRoom is the room while it is open.
type groupRoom struct {
	room *client.GroupChat // nil until the first answer
	ta   textarea.Model
	keys keyState
	vp   viewport.Model
	// asked numbers the reads: only the answer to the newest counts, and
	// only it asks again, so there is ever one poll going.
	asked   int
	problem string
	// The settings that wait to be saved while a save is on its way.
	unsaved map[string]any
	saving  bool
}

// openGroup shows the room and starts asking for it.
func (m *Model) openGroup() tea.Cmd {
	m.closeOverlay()
	m.popup = nil
	ta := newMemBox(m.st)
	ta.Placeholder = "Message the group"
	ta.Prompt, ta.FocusedStyle.Prompt = "› ", m.st.accent
	ta.KeyMap.InsertNewline.SetKeys("alt+enter", "ctrl+j") // Enter sends, as in a chat
	g := &groupRoom{ta: ta, keys: keyState{set: m.keys.set, on: m.keys.on}, vp: viewport.New(1, 1)}
	g.ta.SetValue(m.groupDraft)
	if g.keys.on {
		g.keys.st = modal.NewText(g.keys.set, m.groupDraft)
	}
	m.group = g
	m.layout()
	g.vp.GotoBottom()
	return m.readGroup(g)
}

func (m *Model) closeGroup() tea.Cmd {
	m.groupDraft, m.group = m.group.ta.Value(), nil
	m.layout()
	return nil
}

// readGroup asks for the room, shows it, and asks again after a while.
func (m *Model) readGroup(g *groupRoom) tea.Cmd {
	g.asked++
	n, be := g.asked, m.be
	return func() tea.Msg {
		room, err := be.GroupChat()
		return actionMsg{then: func() tea.Cmd {
			if m.group != g || g.asked != n {
				return nil
			}
			wait := groupIdlePoll
			if err != nil {
				if client.IsAuth(err) {
					m.authLost()
				}
				g.problem = errText(err)
			} else {
				m.showGroup(g, room)
				if room.Running {
					wait = groupBusyPoll
				}
			}
			m.layout()
			return tea.Tick(wait, func(time.Time) tea.Msg {
				return actionMsg{then: func() tea.Cmd {
					if m.group != g || g.asked != n {
						return nil
					}
					return m.readGroup(g)
				}}
			})
		}}
	}
}

// showGroup takes over what the server said.
func (m *Model) showGroup(g *groupRoom, room *client.GroupChat) {
	if g.room != nil && (g.saving || len(g.unsaved) > 0) {
		room.Settings = g.room.Settings // the server's are older than what was chosen here
	}
	g.room = room
	if m.groupPost.id == "" {
		g.problem = ""
	} else {
		for _, msg := range room.Messages {
			if msg.ID == m.groupPost.id {
				m.acceptGroupPost()
				break
			}
		}
	}
	m.refreshGroupForm(g)
}

// acceptGroupPost clears the delivered text wherever the draft is now,
// keeping any edits made while waiting for the server.
func (m *Model) acceptGroupPost() {
	text := m.groupPost.text
	m.groupPost = groupPost{}
	if strings.TrimSpace(m.groupDraft) == text {
		m.groupDraft = ""
	}
	g := m.group
	if g == nil {
		return
	}
	g.problem = ""
	if strings.TrimSpace(g.ta.Value()) == text {
		g.ta.SetValue("")
		if g.keys.on {
			g.keys.st = g.keys.st.Reset()
		}
	}
}

// groupKey handles every key while the room is open.
func (m *Model) groupKey(typed tea.KeyMsg) tea.Cmd {
	g, msg := m.group, asText(typed)
	defer m.layout() // the box grows with its text
	switch msg.String() {
	case "ctrl+c", "ctrl+q":
		return m.closeGroup()
	case "ctrl+s":
		return m.openGroupForm("")
	case "ctrl+b":
		m.showSidebar, m.sidebarSet = !m.sidebarVisible(), true
		return nil
	case "pgup":
		g.vp.ScrollUp(max(1, g.vp.Height-1))
		return nil
	case "pgdown":
		g.vp.ScrollDown(max(1, g.vp.Height-1))
		return nil
	case "up", "down":
		if g.ta.Value() == "" { // with text they move in it
			if msg.String() == "up" {
				g.vp.ScrollUp(arrowLines)
			} else {
				g.vp.ScrollDown(arrowLines)
			}
			return nil
		}
	case "tab":
		g.completeHandle()
		return nil
	case "enter":
		return m.sendGroup(g)
	}
	if cmd, handled := m.modalKey(typed); handled {
		return cmd
	}
	if msg.Type == tea.KeyEsc {
		return m.closeGroup()
	}
	if m.modalNormal() {
		return nil // nothing types outside insert mode
	}
	var cmd tea.Cmd
	g.ta, cmd = g.ta.Update(msg)
	return cmd
}

// completeHandle is Tab: the word at the end becomes the first @handle
// it begins, and Tab again the next one.
func (g *groupRoom) completeHandle() {
	if g.room == nil || g.keys.on && g.keys.st.Mode != modal.Insert {
		return
	}
	text := g.ta.Value()
	at := strings.LastIndexAny(text, " \n") + 1
	word := strings.ToLower(strings.TrimPrefix(text[at:], "@"))
	var all []string
	for _, p := range g.room.Participants {
		if !p.Muted {
			all = append(all, client.Printable(p.Handle))
		}
	}
	for i, h := range all {
		if h == word {
			g.ta.SetValue(text[:at] + "@" + all[(i+1)%len(all)])
			return
		}
	}
	for _, h := range all {
		if strings.HasPrefix(h, word) {
			g.ta.SetValue(text[:at] + "@" + h)
			return
		}
	}
}

// sendGroup posts the message. The text stays in the box until the
// server has it.
func (m *Model) sendGroup(g *groupRoom) tea.Cmd {
	text := strings.TrimSpace(g.ta.Value())
	switch {
	case text == "" || m.groupPost.sending || g.room == nil:
		return nil
	case g.room.Off != "" || g.room.Running:
		return nil // the status line says which
	}
	if m.groupPost.text != text {
		m.groupPost = groupPost{id: bots.NewID(), text: text}
	}
	m.groupPost.sending, g.problem = true, ""
	id, be := m.groupPost.id, m.be
	return func() tea.Msg {
		err := be.SendGroupChat(id, text)
		return actionMsg{then: func() tea.Cmd {
			if m.groupPost.id != id { // a poll already confirmed delivery
				return nil
			}
			m.groupPost.sending = false
			if err == nil {
				m.acceptGroupPost()
			} else if m.group == nil {
				return m.setNotify("group: "+errText(err), noticeTime)
			} else {
				m.group.problem = errText(err)
			}
			if m.group == nil {
				return nil
			}
			return m.readGroup(m.group)
		}}
	}
}

// ---- drawing ----

// layoutGroup sizes the room and draws its messages. The view stays at
// the newest message unless the user scrolled up.
func (m *Model) layoutGroup() {
	g, width := m.group, m.mainWidth()
	bottom := g.vp.AtBottom()
	g.ta.SetWidth(width)
	g.ta.SetHeight(min(maxGroup, composerLines(g.ta.Value(), width-3)))
	const chrome = 4 // the head, the rule, the status and the keys
	g.vp.Width, g.vp.Height = width, max(3, m.height-chrome-g.ta.Height()-len(m.overlayLines()))
	if g.room != nil {
		g.vp.SetContent(strings.Join(m.groupLines(g.room.Messages, width), "\n"))
	}
	if bottom {
		g.vp.GotoBottom()
	}
}

// groupLines draws the messages close together, as chat apps for teams
// do: a name and a time, the text under it, and what the same sender
// adds within a few minutes under that without a name again.
func (m *Model) groupLines(list []client.GroupMessage, width int) []string {
	if len(list) == 0 {
		return []string{m.st.dim.Render("No messages yet.")}
	}
	var lines []string
	for i, msg := range list {
		if i == 0 || startsRun(list[i-1], msg) {
			style := m.st.user
			if msg.BotID != "" {
				style = m.groupStyle(msg.BotID)
			}
			head := style.Render(oneLine(client.Printable(msg.Name))) + " " + m.st.dim.Render(groupTime(msg.At, m.now()))
			lines = append(lines, truncate(head, width))
		}
		for _, row := range strings.Split(ansi.Wrap(client.Printable(msg.Text), max(10, width-3), ""), "\n") {
			lines = append(lines, "  "+row)
		}
	}
	return lines
}

func startsRun(before, msg client.GroupMessage) bool {
	return before.BotID != msg.BotID || before.Name != msg.Name || msg.At.Sub(before.At) > groupGap
}

// groupTime is the hour of a message, with the day for an older one.
func groupTime(at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	at = at.Local()
	if at.Format(time.DateOnly) == now.Local().Format(time.DateOnly) {
		return at.Format("15:04")
	}
	return at.Format("2 Jan 15:04")
}

// groupHead names the room and who can be addressed.
func (m *Model) groupHead(g *groupRoom, width int) string {
	head := m.st.accent.Bold(true).Render("Group chat")
	if g.room == nil {
		return head
	}
	var names []string
	for _, p := range g.room.Participants {
		if !p.Muted {
			names = append(names, "@"+client.Printable(p.Handle))
		}
	}
	return truncate(head+m.st.dim.Render(" · "+strings.Join(names, " ")), width)
}

// groupStatus is the one line on what the room is doing.
func (m *Model) groupStatus(g *groupRoom) string {
	switch {
	case m.notify != "":
		return m.notify
	case g.problem != "":
		return g.problem
	case g.room == nil:
		return "Loading…"
	case g.room.Off != "":
		return client.Printable(g.room.Off)
	case m.groupPost.sending || g.room.Running:
		return textGroupWaiting
	case g.room.Error != "":
		return client.Printable(g.room.Error)
	case len(g.room.Participants) == 0:
		return "Create a bot to start the conversation."
	}
	return itoa(len(g.room.Messages)) + " messages"
}

// groupView is the main column while the room is open.
func (m *Model) groupView() string {
	g, width := m.group, m.mainWidth()
	parts := []string{m.groupHead(g, width), g.vp.View()}
	parts = append(parts, m.overlayLines()...)
	parts = append(parts, m.st.rule.Render(strings.Repeat("─", max(1, width-1))))
	status := m.groupStatus(g)
	if m.modalNormal() {
		rows, cur := m.modalRows(max(4, width-3))
		start := max(0, cur-g.ta.Height()+1)
		for i := range g.ta.Height() {
			row := ""
			if start+i < len(rows) {
				row = rows[start+i]
			}
			parts = append(parts, m.st.accent.Render("› ")+row)
		}
	} else {
		parts = append(parts, g.ta.View())
	}
	if g.keys.on {
		status = g.keys.st.Indicator() + " · " + status
	}
	return strings.Join(append(parts,
		m.st.status.Width(width).Render(truncate(" "+status, width-1)),
		m.st.dim.Render(truncate(textGroupHint, width))), "\n")
}

// groupStyle is a bot's name in its own colour, or in the accent for a
// bot that was deleted since.
func (m *Model) groupStyle(id string) lipgloss.Style {
	for _, b := range m.bots {
		if b.ID == id && client.ValidAccent(b.Accent) {
			return accentStyle(b.Accent).Bold(true)
		}
	}
	return m.st.accent.Bold(true)
}
