package tui

import (
	"errors"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/sessions"
)

// Branches. A sent message is never rewritten: sending it changed
// (edit.go), or an older one again, asks the server for a fork at that
// message, a new chat with the history before it, and sends it there.
// The chat that was left stays as it was (docs/API.md, "Branching").

const (
	textWaitAnswer = "Wait until the answer is finished."
	textBranching  = "Opening a branch…"
	textEditGone   = "Edit cancelled: nothing was sent. The empty branch is in the chat list."
	textDirectOnly = "The server does not have this conversation yet. Leave Direct mode first (F6)."
	forkedKey      = "forked" // the notice at the top of a branch
	branchAction   = "branch" // the fork request in flight (onAction ends it)
)

// entryID is the history's id of an item, "" for one that arrived
// live: events carry no entry ids.
func entryID(it Item) string {
	if it.ClientID != "" || (it.Kind != KindUser && it.Kind != KindAssistant) {
		return ""
	}
	return it.Key
}

// questionIndex is the index of the user's message that item i
// belongs to: itself, or the one the answer at i answers. -1: none.
func questionIndex(items []Item, i int) int {
	for ; i >= 0 && i < len(items); i-- {
		if delivered(items[i]) {
			return i
		}
	}
	return -1
}

// lastQuestion is the index of the user's last delivered message.
func lastQuestion(items []Item) int { return questionIndex(items, len(items)-1) }

// usersAfter counts the user's messages after item q. A message is
// found in a freshly loaded history by this count from the end, which
// holds even when the history's start has been summarised away.
func usersAfter(items []Item, q int) int {
	n := 0
	for _, it := range items[q+1:] {
		if delivered(it) {
			n++
		}
	}
	return n
}

// questionRef names a user message so that work off the UI goroutine
// can find its entry id.
type questionRef struct {
	bot, chat string
	known     string // the entry id, when the item came from the history
	after     int    // else: how many user messages follow it
}

func (m *Model) refTo(q int) questionRef {
	return questionRef{bot: m.botID, chat: m.chatID, known: entryID(m.tr.Items[q]), after: usersAfter(m.tr.Items, q)}
}

// resolve returns the entry id, loading the history when the message
// arrived live. entries is that history (nil when it was not needed).
func (r questionRef) resolve(be Backend, alwaysLoad bool) (id string, entries []sessions.Entry, err error) {
	if r.known != "" && !alwaysLoad {
		return r.known, nil, nil
	}
	sess, err := be.Messages(r.bot, r.chat)
	if err != nil {
		return "", nil, err
	}
	if r.known != "" {
		return r.known, sess.Entries, nil
	}
	users := client.UserEntries(sess.Entries)
	if i := len(users) - 1 - r.after; i >= 0 {
		return users[i], sess.Entries, nil
	}
	return "", nil, errors.New("the message is not in the chat's history yet")
}

// trIndex turns an index into allItems into one into the open chat's
// items; ok is false for what a "start fresh" left above the divider,
// which belongs to another chat.
func (m *Model) trIndex(all int) (int, bool) {
	i := all - len(m.earlier)
	return i, i >= 0 && i < len(m.tr.Items)
}

// rewrite is what a branch begins with instead of the old message: the
// edited one.
type rewrite struct {
	text string
	atts []Attachment
	edit *editState // the edit it comes from: once cancelled, it is not sent
}

// cannotBranch says why the open chat has no branches; nil: it can.
func (m *Model) cannotBranch() tea.Cmd {
	if m.temp != nil {
		// The server would answer 409 with this sentence; it is said
		// here without asking.
		return m.setNotify(textTempNoFork, 2*noticeTime)
	}
	if m.direct.on {
		// The turns of Direct mode have no entry ids and are not in the
		// server's history: the count from the end would find an older
		// message there.
		return m.setNotify(textDirectOnly, 2*noticeTime)
	}
	return m.needLevel2()
}

// branchAt forks the chat at one of the user's messages, opens the
// branch and sends the message there: as edited, or (say nil) once
// more as it was.
func (m *Model) branchAt(ref questionRef, say *rewrite) tea.Cmd {
	if cmd := m.cannotBranch(); cmd != nil {
		return cmd
	}
	if m.running || m.starting {
		return m.setNotify(textWaitAnswer, noticeTime)
	}
	if m.branching {
		// The server takes about a second over a fork. Enter pressed
		// twice in that time would make two branches, one of them an
		// orphan in the list: the second press only says that the first
		// is at work.
		return m.setNotify(textBranching, noticeTime/2)
	}
	m.branching = true
	return tea.Batch(m.setNotify(textBranching, noticeTime), m.forkAt(ref, m.be, say))
}

// forkAt asks the server for the branch and opens it. onAction clears
// m.branching, whatever the answer.
func (m *Model) forkAt(ref questionRef, be Backend, say *rewrite) tea.Cmd {
	return m.do(branchAction, func() (func() tea.Cmd, error) {
		entry, _, err := ref.resolve(be, false)
		if err != nil {
			return nil, err
		}
		fork, err := be.Fork(ref.bot, ref.chat, entry)
		if client.IsBusy(err) {
			return func() tea.Cmd { return m.setNotify(textWaitAnswer, noticeTime) }, nil
		}
		return func() tea.Cmd { return m.openBranch(ref, fork, say) }, err
	})
}

// openBranch opens the new chat and sends the message in it.
func (m *Model) openBranch(ref questionRef, fork *client.Fork, say *rewrite) tea.Cmd {
	if m.botID != ref.bot || m.chatID != ref.chat {
		// The user went elsewhere while the server worked: nothing is
		// opened under them. The branch is in the list.
		return tea.Batch(m.loadChats(ref.bot), m.setNotify("The branch is in the chat list.", noticeTime))
	}
	if say != nil && say.edit != m.editing {
		// Esc while the server worked: the person was told that the edit
		// is cancelled, so its text must not go out.
		return tea.Batch(m.loadChats(ref.bot), m.setNotify(textEditGone, 2*noticeTime))
	}
	if say == nil {
		say = &rewrite{text: client.Printable(fork.Text), atts: printable(fork.Attachments)}
	} else {
		m.endEdit() // the draft that was put aside stays with this chat
		for _, a := range m.atts {
			a.branch = ref.chat // and so do its files
		}
	}
	// A branch is a new chat. Revoke the old grant and let the user
	// approve the folder again before the question leaves the composer.
	folder := m.laptop.offer // lost with the connection, and not asked for yet
	if m.laptop.files != nil {
		folder = m.laptop.files.Name()
	}
	cmd := m.openChat(ref.bot, fork.Chat.ID)
	m.forkedFrom = first(fork.Chat.ForkedFrom, ref.chat)
	m.setBranchNote()
	if folder == "" {
		return tea.Batch(cmd, m.sendWith(say.text, say.atts, false))
	}
	m.setComposer(say.text)
	// The files wait in the tray by their upload ids. They are marked as
	// this branch's, so that they stay with it (and its text) when
	// another chat is opened before the message is sent.
	for _, a := range say.atts {
		m.atts = append(m.atts, &attachment{name: a.Name, id: a.ID, kind: a.Kind, state: attReady, branch: fork.Chat.ID})
	}
	m.layout()
	m.refreshView(true)
	return tea.Batch(cmd, m.confirmWorkspace(folder, "Enable laptop tools in this branch?"))
}

// swapBranchFiles runs when the chat `to` opens. Files marked with a
// chat (openBranch) belong to the message being written there, like the
// text in the composer: they are put aside when another chat opens
// (where they would have gone out with the next message written there)
// and are back in the tray when theirs is opened again. Files
// the user attached by hand travel on, as before: attaching first and
// choosing the chat second is a way of working.
func (m *Model) swapBranchFiles(to string) {
	var keep []*attachment
	for _, a := range m.atts {
		if a.branch == "" || a.branch == to {
			keep = append(keep, a)
			continue
		}
		if m.parked == nil {
			m.parked = map[string][]*attachment{}
		}
		m.parked[a.branch] = append(m.parked[a.branch], a)
	}
	m.atts = append(keep, m.parked[to]...)
	delete(m.parked, to)
}

// setComposer replaces the composer's text, in the modal core too.
func (m *Model) setComposer(text string) {
	m.ta.SetValue(text)
	if m.keys.on {
		m.keys.st = m.keys.st.SetText(text)
	}
}

// setBranchNote writes the quiet line at the top of a branch, and of a
// chat that has branches: nothing else there says so. It is
// called again when the chat list arrives: the name of the chat that
// was branched from is only known from there.
func (m *Model) setBranchNote() {
	var parts []string
	if m.forkedFrom != "" {
		name := "another chat"
		if c, ok := m.chatInfo(m.botID, m.forkedFrom); ok {
			name = strings.TrimSpace(chatTitle(c))
		}
		parts = append(parts, "Branched from "+name)
	}
	if n := m.branchesOf(m.chatID); n == 1 {
		parts = append(parts, "1 branch")
	} else if n > 1 {
		parts = append(parts, itoa(n)+" branches")
	}
	if len(parts) == 0 {
		return
	}
	if m.info != nil && m.info.BranchTree {
		parts = append(parts, "/branches shows the tree")
	}
	m.tr.NoticeFirst(forkedKey, strings.Join(parts, " · "))
}

// branchesOf counts the chats that were branched off a chat.
func (m *Model) branchesOf(chat string) int {
	n := 0
	for _, c := range m.chats[m.botID] {
		if chat != "" && c.ForkedFrom == chat {
			n++
		}
	}
	return n
}

// askAgainAt is r on a chosen message: ask its question again. The
// last question is simply sent again; an older one gets a branch that
// ends before it, so that the chat here keeps what followed.
func (m *Model) askAgainAt(i int) tea.Cmd {
	q := questionIndex(m.tr.Items, i)
	if q < 0 {
		return m.setNotify("There is no question to ask again.", noticeTime/2)
	}
	if m.running || m.starting {
		return m.setNotify(textWaitAnswer, noticeTime)
	}
	if q == lastQuestion(m.tr.Items) {
		it := m.tr.Items[q]
		return m.sendWith(it.Text, it.Attachments, false)
	}
	return m.branchAt(m.refTo(q), nil)
}
