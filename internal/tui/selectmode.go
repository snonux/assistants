package tui

import (
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// Ctrl-X: choose what to copy. The terminal's own selection copies
// what is on screen, wrapped and padded as it is drawn; this copies
// the text itself: any message, any code block of an answer, the
// address of a page a bot read. A "Remembered → file" line is in the
// list too: Enter on it opens that memory file.

// selUnit is one thing that can be chosen.
type selUnit struct {
	item int    // index into allItems
	kind string // message, code, link, memory
	what string // "your message", "answer", "code (go)", …
	text string // what is copied; for memory, the file's name
}

type selectState struct {
	units []selUnit
	idx   int
	edit  bool // picking a message to edit (edit.go), not something to copy
}

// codeBlocks returns the fenced code blocks of a Markdown text with
// their languages.
func codeBlocks(md string) (blocks, langs []string) {
	var cur []string
	in, lang := false, ""
	for _, line := range strings.Split(md, "\n") {
		trimmed := strings.TrimSpace(line)
		fence := strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")
		switch {
		case fence && !in:
			in, lang, cur = true, strings.TrimSpace(strings.TrimLeft(trimmed, "`~")), nil
		case fence:
			in = false
			blocks, langs = append(blocks, strings.Join(cur, "\n")), append(langs, lang)
		case in:
			cur = append(cur, line)
		}
	}
	return blocks, langs
}

// selectUnits lists everything on screen that can be chosen, in order.
func selectUnits(items []Item) []selUnit {
	var out []selUnit
	for i, it := range items {
		switch it.Kind {
		case KindUser:
			if strings.TrimSpace(it.Text) != "" {
				out = append(out, selUnit{i, "message", "your message", it.Text})
			}
		case KindAssistant:
			if strings.TrimSpace(it.Text) == "" {
				continue
			}
			out = append(out, selUnit{i, "message", "answer", it.Text})
			blocks, langs := codeBlocks(it.Text)
			for n, b := range blocks {
				what := "code"
				if langs[n] != "" {
					what += " (" + langs[n] + ")"
				}
				out = append(out, selUnit{i, "code", what, b})
			}
		case KindTool:
			if u := toolURL(it); u != "" {
				out = append(out, selUnit{i, "link", "link", u})
			}
			if mem := toolMemory(it); mem != "" {
				out = append(out, selUnit{i, "memory", "memory file", mem})
			}
		}
	}
	return out
}

// enterSelect opens the mode on the newest unit.
func (m *Model) enterSelect() tea.Cmd {
	units := selectUnits(m.allItems())
	if len(units) == 0 {
		return m.setNotify("nothing to copy yet", noticeTime/2)
	}
	m.sel = selectState{units: units, idx: len(units) - 1}
	m.mode = modeSelect
	m.layout()
	m.showSelected()
	return nil
}

// showSelected redraws with the chosen item marked and scrolls to it.
func (m *Model) showSelected() {
	m.vp.SetContent(m.renderTranscript(m.vp.Width))
	line := m.lineOfItem(m.sel.units[m.sel.idx].item)
	m.vp.SetYOffset(max(0, line-m.vp.Height/3))
}

func (m *Model) selectKey(msg tea.KeyMsg) tea.Cmd {
	s := &m.sel
	if s.edit {
		return m.pickKey(msg.String())
	}
	switch msg.String() {
	case "esc", "q", "ctrl+c", "ctrl+x":
		return m.leaveSelect()
	case "up", "k":
		s.idx = max(0, s.idx-1)
	case "down", "j":
		s.idx = min(len(s.units)-1, s.idx+1)
	case "home", "g":
		s.idx = 0
	case "end", "G":
		s.idx = len(s.units) - 1
	case "enter", "y":
		u := s.units[s.idx]
		leave := m.leaveSelect()
		if u.kind == "memory" {
			return tea.Batch(leave, m.openMemory(u.text))
		}
		return tea.Batch(leave, m.copyToClipboard(u.text), m.setNotify(textCopied+": "+u.what, noticeTime/2))
	case "e", "r", "s", "v", "d":
		return m.selectAction(msg.String(), s.units[s.idx])
	default:
		return nil
	}
	m.showSelected()
	return nil
}

// selectAction is what can be done with a chosen message besides
// copying it: e edits one of the user's own (edit.go), r asks its
// question again, s shares the answer with its question, v reads it
// aloud. A key that does not fit what is chosen does nothing.
func (m *Model) selectAction(key string, u selUnit) tea.Cmd {
	if u.kind != "message" {
		return nil
	}
	if key == "v" {
		return tea.Batch(m.leaveSelect(), m.speak(answerText(m.allItems(), u.item)))
	}
	i, own := m.trIndex(u.item)
	if !own {
		return m.setNotify("That message is of the earlier conversation.", noticeTime/2)
	}
	switch isUser := m.tr.Items[i].Kind == KindUser; {
	case key == "e" && isUser && delivered(m.tr.Items[i]):
		return tea.Batch(m.leaveSelect(), m.beginEdit(i))
	case key == "d":
		return m.confirmDeleteMessage(m.tr.Items[i])
	case key == "r":
		return tea.Batch(m.leaveSelect(), m.askAgainAt(i))
	case key == "s":
		return tea.Batch(m.leaveSelect(), m.share(questionIndex(m.tr.Items, i), shareOptions{}))
	}
	return nil
}

func (m *Model) leaveSelect() tea.Cmd {
	m.mode, m.sel = modeChat, selectState{}
	m.layout()
	m.refreshView(true)
	return nil
}

// selectedItem is the index of the marked item, -1 outside the mode.
func (m *Model) selectedItem() int {
	if m.mode != modeSelect || m.sel.idx >= len(m.sel.units) {
		return -1
	}
	return m.sel.units[m.sel.idx].item
}

// selectLines is the overlay: what is chosen, and the start of it.
func (m *Model) selectLines() []string {
	if m.sel.edit {
		return m.pickLines()
	}
	u := m.sel.units[m.sel.idx]
	verb := "Enter copies"
	if u.kind == "memory" {
		verb = "Enter opens it"
	}
	head := m.st.accent.Render("Copy "+strconv.Itoa(m.sel.idx+1)+"/"+strconv.Itoa(len(m.sel.units))+": "+u.what) +
		m.st.dim.Render("  ↑/↓ choose · "+verb+" · Esc")
	lines := []string{truncate(head, m.mainWidth())}
	if u.kind == "message" {
		keys := "  d delete · r ask again · s share · v read aloud"
		if u.what == "your message" {
			keys = "  e edit ·" + keys[1:]
		}
		if m.temp != nil {
			// No branch and no share of a chat that is not kept: the
			// keys are not offered (pressed anyway, they say why). r
			// asks the last question again, which needs no branch.
			keys = "  r ask the last question again · v read aloud"
		}
		lines = append(lines, m.st.dim.Render(truncate(keys, m.mainWidth())))
	}
	preview := strings.Split(strings.TrimSpace(u.text), "\n")
	for i, l := range preview {
		if i == 3 {
			lines = append(lines, m.st.dim.Render("  … "+strconv.Itoa(len(preview)-3)+" more lines"))
			break
		}
		lines = append(lines, truncate("  "+l, m.mainWidth()))
	}
	return lines
}

func (m *Model) confirmDeleteMessage(it Item) tea.Cmd {
	be, ok := m.be.(interface {
		DeleteMessages(string, string, []string) error
	})
	id, bot, chat := entryID(it), m.botID, m.chatID
	if !ok || id == "" || m.running || m.temp != nil || chat == "" {
		return m.setNotify("Reopen a saved chat and select a finished message.", noticeTime)
	}
	leave := m.leaveSelect()
	m.openConfirm("Delete message?", "Remove this message and its tool results from this chat on both servers. Other replies and shared copies stay.", func() tea.Cmd {
		return m.do("delete message", func() (func() tea.Cmd, error) {
			err := be.DeleteMessages(bot, chat, []string{id})
			return func() tea.Cmd { return m.setNotify("Message deleted.", noticeTime) }, err
		})
	})
	return leave
}
