package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/client"
)

// The tree of a chat's branches (/branches). A branch is a chat of its
// own, named much like the one it left, so the list of chats does not
// show which came from where. The tree does, and each row says the
// message with which that chat goes its own way.

const (
	treeAction      = "branches"
	textNoBranches  = "This chat has no branches · Alt-E on one of your earlier messages makes one, and this chat stays as it is"
	textTreeDraft   = "There is nothing to branch from yet."
	textTreeHint    = "↑/↓ · Enter opens the chat · Esc"
	textGoneChat    = "a deleted chat"
	textHereInATree = "you are here"
)

func (m *Model) branchesCommand() tea.Cmd {
	off := m.info.BranchTreeOff()
	switch {
	case off != "":
		return m.setNotify(off, 2*noticeTime)
	case m.temp != nil:
		return m.setNotify(textTempNoFork, 2*noticeTime)
	case m.chatID == "":
		return m.setNotify(textTreeDraft, noticeTime)
	}
	be, bot, chat := m.be, m.botID, m.chatID
	return m.do(treeAction, func() (func() tea.Cmd, error) {
		list, err := be.Tree(bot, chat)
		if err != nil {
			return nil, err
		}
		return func() tea.Cmd { return m.showTree(bot, chat, list) }, nil
	})
}

// showTree opens the picker over the tree, on the open chat.
func (m *Model) showTree(bot, chat string, list []client.TreeChat) tea.Cmd {
	if m.botID != bot || m.chatID != chat {
		return nil // the user moved on while the server was asked
	}
	if len(list) < 2 {
		return m.setNotify(textNoBranches, 2*noticeTime)
	}
	p := &picker{title: "branches of this chat", hint: textTreeHint}
	lines := treeLines(list)
	for i, c := range list {
		it := pickItem{label: lines[i] + treeLabel(c), desc: treeDesc(c), value: c.ID}
		if c.Gone {
			it.disabled = "deleted"
		}
		if c.ID == chat {
			it.desc, p.sel = textHereInATree+" · "+it.desc, i
		}
		p.items = append(p.items, it)
	}
	p.onPick = func(it pickItem) tea.Cmd {
		m.closeOverlay()
		if it.value == m.chatID {
			return nil
		}
		return m.openChat(bot, it.value)
	}
	m.openPicker(p)
	return nil
}

// treeLabel is what tells a chat from its siblings: its own message.
func treeLabel(c client.TreeChat) string {
	if c.Gone {
		return textGoneChat
	}
	return oneLine(client.Printable(first(c.Question, c.Name, "New chat")))
}

func treeDesc(c client.TreeChat) string {
	switch {
	case c.Gone:
		return ""
	case c.Depth == 0:
		return "the first chat"
	case c.At == 0:
		return "nothing said yet"
	}
	return "from your message " + itoa(c.At)
}

// treeLines is the lines in front of each row: "├─ ", "└─ ", and under a
// chat that has later siblings "│  ". list has every chat right before
// its branches.
func treeLines(list []client.TreeChat) []string {
	out := make([]string, len(list))
	open := map[int]bool{} // by depth: a sibling follows further down
	for i := len(list) - 1; i >= 0; i-- {
		depth := list[i].Depth
		if depth == 0 {
			continue
		}
		var b strings.Builder
		for d := 1; d < depth; d++ {
			if open[d] {
				b.WriteString("│  ")
			} else {
				b.WriteString("   ")
			}
		}
		if open[depth] {
			b.WriteString("├─ ")
		} else {
			b.WriteString("└─ ")
		}
		out[i] = b.String()
		open[depth] = true
		for d := range open {
			if d > depth {
				delete(open, d) // those rows belong to a chat further down
			}
		}
	}
	return out
}
