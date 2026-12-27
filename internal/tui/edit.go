package tui

import (
	"slices"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/sessions"
)

// Editing a sent message, in two steps. First one of the user's
// messages is picked in the conversation itself (Alt-E, then Alt-E or
// the arrows, Enter). Then its text and files are in the message box,
// what came after it is dimmed, and a line says what Enter and Esc do.
//
// Wait until send to make the branch (branch.go). Making it when the
// edit began left an unwanted chat behind after a change of mind.

const textPickNone = "There is no message to edit yet."

// editState is the edit in progress; Model.editing is nil without one.
type editState struct {
	ref questionRef
	key string // the item's key when the edit began
	// What was in the message box, given back when the edit ends.
	draft string
	atts  []*attachment
}

// ---- picking ----

// ownMessages lists the messages that can be edited: the user's own of
// the open chat, not what "Start fresh" left above the divider.
func (m *Model) ownMessages() []selUnit {
	var units []selUnit
	for i, it := range m.tr.Items {
		if delivered(it) && (strings.TrimSpace(it.Text) != "" || len(it.Attachments) > 0) {
			units = append(units, selUnit{len(m.earlier) + i, it.Key, it.Kind, "message", "your message", it.Text})
		}
	}
	return units
}

// pickEdit is Alt-E and /edit: the last message is marked, and the
// keys of pickKey go on from there.
func (m *Model) pickEdit() tea.Cmd {
	if cmd := m.cannotBranch(); cmd != nil {
		return cmd
	}
	units := m.ownMessages()
	if len(units) == 0 || m.chatID == "" {
		return m.setNotify(textPickNone, noticeTime/2)
	}
	m.sel = selectState{units: units, idx: len(units) - 1, edit: true}
	m.mode = modeSelect
	m.layout()
	m.showSelected()
	return nil
}

// pickKey moves between the messages. Alt-E again goes one up, so that
// one key is enough to get anywhere; from the first it starts over.
func (m *Model) pickKey(key string) tea.Cmd {
	s := &m.sel
	last := len(s.units) - 1
	switch key {
	case "esc", "q", "ctrl+c":
		return m.leaveSelect()
	case "alt+e":
		s.idx = (s.idx + last) % (last + 1)
	case "up", "k":
		s.idx = max(0, s.idx-1)
	case "down", "j":
		s.idx = min(last, s.idx+1)
	case "home", "g":
		s.idx = 0
	case "end", "G":
		s.idx = last
	case "enter", "e":
		i, ok := m.trIndex(m.selectedItem())
		leave := m.leaveSelect()
		if !ok || !delivered(m.tr.Items[i]) {
			return leave // the history was reloaded under the choice
		}
		return tea.Batch(leave, m.beginEdit(i))
	default:
		return nil
	}
	m.showSelected()
	return nil
}

// pickLines is the overlay under the conversation while picking.
func (m *Model) pickLines() []string {
	head := m.st.accent.Render("Edit your message "+strconv.Itoa(m.sel.idx+1)+" of "+strconv.Itoa(len(m.sel.units))) +
		m.st.dim.Render("  Alt-E or ↑/↓ choose · Enter edits it · Esc")
	return []string{truncate(head, m.mainWidth())}
}

// ---- editing ----

// beginEdit puts the message at index i into the box. An edit that was
// going on gives way to it; what was typed before the first one stays
// put aside.
func (m *Model) beginEdit(i int) tea.Cmd {
	if cmd := m.cannotBranch(); cmd != nil {
		return cmd
	}
	if m.editing != nil {
		m.endEdit()
	}
	it := &m.tr.Items[i]
	it.editing = it.Key == ""
	m.editing = &editState{ref: m.refTo(i), key: it.Key, draft: m.ta.Value(), atts: m.atts}
	m.atts = nil
	for _, a := range it.Attachments {
		// On the server already: they go along by their upload ids.
		m.atts = append(m.atts, &attachment{name: a.Name, id: a.ID, kind: a.Kind, state: attReady})
	}
	m.setComposer(it.Text)
	m.updatePopup()
	m.layout()
	m.vp.SetYOffset(max(0, m.lineOfItem(len(m.earlier)+i)-m.vp.Height/3))
	if m.editing.ref.known != "" {
		return nil
	}
	return m.resolveEdit(m.editing, nil)
}

// resolveEdit tries to pin the entry id when editing begins and retries
// on send. Compare the history on the UI goroutine: another device may
// have written while Messages was in flight.
func (m *Model) resolveEdit(e *editState, say *rewrite) tea.Cmd {
	ref, be := e.ref, m.be
	action := "edit"
	if say != nil {
		action = branchAction
	}
	return m.do(action, func() (func() tea.Cmd, error) {
		sess, err := be.Messages(ref.bot, ref.chat)
		if err != nil {
			if say == nil {
				return nil, nil // sending will ask again
			}
			return nil, err
		}
		var users []sessions.Entry
		for _, entry := range sess.Entries {
			if entry.Type == "message" && sessions.Role(entry.Message) == "user" {
				users = append(users, entry)
			}
		}
		return func() tea.Cmd {
			if m.editing != e {
				return nil
			}
			if e.ref.known == "" {
				e.ref.known = m.liveEditID(users)
			}
			if say == nil {
				return nil
			}
			if e.ref.known == "" {
				return m.setNotify("Could not identify the message. Reload the chat and choose it again.", noticeTime)
			}
			return m.branchAt(e.ref, say)
		}, nil
	})
}

// liveEditID aligns the live questions with the end of the history.
// The last loaded question must be immediately before them, unless the
// history starts with the live questions themselves. Text alone cannot
// distinguish repeated messages. Check every pair in echo order, since
// a local message may be on screen ahead of an earlier phone message.
func (m *Model) liveEditID(users []sessions.Entry) string {
	q := m.editedItem()
	if q < 0 {
		return ""
	}
	var anchor string
	seen := map[string]bool{}
	var live []int
	for i, it := range m.tr.Items {
		if !delivered(it) {
			continue
		}
		if id := entryID(it); id != "" {
			anchor = id
			seen[id] = true
			continue
		}
		live = append(live, i)
	}
	start := len(users) - len(live)
	if start < 0 || start > 0 && users[start-1].ID != anchor {
		return ""
	}
	slices.SortStableFunc(live, func(a, b int) int {
		return m.tr.Items[a].echoOrder - m.tr.Items[b].echoOrder
	})
	seenPrompts := map[string]bool{}
	var target string
	for j, i := range live {
		it, entry := m.tr.Items[i], users[start+j]
		id := it.promptID()
		if entry.ID == "" || seen[entry.ID] || seenPrompts[id] || !matchesEdit(it, entry) {
			return ""
		}
		seen[entry.ID] = true
		seenPrompts[id] = id != ""
		if i == q {
			target = entry.ID
		}
	}
	return target
}

// A prompt template can expand on the server. Prefer the sender's id
// when available, since its text may differ from the original.
func matchesEdit(it Item, entry sessions.Entry) bool {
	if entry.ClientID != "" {
		return it.promptID() == entry.ClientID
	}
	msg := parseMessage(entry.Message)
	text, _ := msg.text()
	return text == it.Text && slices.Equal(msg.Attachments, it.Attachments)
}

// editedItem is the index in tr.Items of the message being edited, -1
// without one. A reloaded history shows it under its entry id.
func (m *Model) editedItem() int {
	if m.editing == nil {
		return -1
	}
	for i, it := range m.tr.Items {
		if it.Kind != KindUser {
			continue
		}
		if it.editing || it.Key != "" && (it.Key == m.editing.key || it.Key == m.editing.ref.known) {
			return i
		}
	}
	return -1
}

// endEdit gives the message box back what it held before.
func (m *Model) endEdit() {
	e := m.editing
	if e == nil {
		return
	}
	if i := m.editedItem(); i >= 0 {
		m.tr.Items[i].editing = false
	}
	m.editing = nil
	m.setComposer(e.draft)
	m.atts = e.atts
	m.popup = nil
}

// cancelEdit is Esc during an edit.
func (m *Model) cancelEdit() tea.Cmd {
	m.endEdit()
	m.layout()
	m.refreshView(true)
	return m.setNotify("Edit cancelled.", noticeTime/2)
}

// leaveEdit runs when another chat opens during an edit. The changed
// text becomes the draft of the chat that is left, unless one waited
// there: words that were typed are not thrown away.
func (m *Model) leaveEdit() {
	if m.editing == nil {
		return
	}
	if i := m.editedItem(); m.editing.draft == "" && i >= 0 && m.ta.Value() != m.tr.Items[i].Text {
		m.editing.draft = m.ta.Value()
	}
	m.endEdit()
}

// draftText is what of the message box belongs to the chat as its
// draft: during an edit, what was put aside.
func (m *Model) draftText() string {
	if m.editing != nil {
		return m.editing.draft
	}
	return m.ta.Value()
}

// sendEdit sends the edited message, in a branch that ends before the
// original. The box keeps the text until the branch is there: when it
// cannot be made, nothing is lost.
func (m *Model) sendEdit(text string) tea.Cmd {
	e := m.editing
	if e.ref.known == "" && m.editedItem() < 0 {
		return m.setNotify("Chat reloaded. Cancel the edit and choose the message again.", noticeTime)
	}
	var atts []Attachment
	for _, a := range m.atts {
		if a.state == attReady {
			atts = append(atts, Attachment{ID: a.id, Name: a.name, Kind: a.kind})
		}
	}
	return m.branchAt(e.ref, &rewrite{text: text, atts: atts, edit: e})
}

// editLine stands above the message box during an edit.
func (m *Model) editLine() string {
	return truncate(m.st.accent.Render("✎ Editing a sent message")+
		m.st.dim.Render(" · Enter sends it in a branch · Esc cancels"), m.mainWidth())
}

// afterEdit draws an item that the branch will not have: dimmed, in
// one tone whatever colours it had.
func (m *Model) afterEdit(text string) string {
	lines := strings.Split(ansi.Strip(text), "\n")
	for i, l := range lines {
		lines[i] = m.st.dim.Render(strings.TrimRight(l, " "))
	}
	return strings.Join(lines, "\n")
}

// printable makes the files of a fork safe to show.
func printable(atts []Attachment) []Attachment {
	out := append([]Attachment(nil), atts...)
	for i := range out {
		out[i].Name = client.Printable(out[i].Name)
	}
	return out
}
