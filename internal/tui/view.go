package tui

import (
	"encoding/base64"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"
)

const (
	sidebarWidth = 28
	// wideScreen is the width from which the sidebar shows by default.
	// The client is used in tmux on a phone, where it would eat the chat.
	wideScreen  = 100
	maxComposer = 8
)

func (m *Model) sidebarVisible() bool {
	if m.sidebarSet {
		return m.showSidebar
	}
	return m.width >= wideScreen
}

// mainWidth is the width of the chat column.
func (m *Model) mainWidth() int {
	if m.sidebarVisible() {
		return max(20, m.width-sidebarWidth-1)
	}
	return max(20, m.width)
}

// composerLines counts the screen lines the composer text needs.
func composerLines(text string, width int) int {
	n := 0
	for _, line := range strings.Split(text, "\n") {
		n += max(1, (runewidth.StringWidth(line)+max(1, width)-1)/max(1, width))
	}
	return n
}

// layout sizes the viewport and the composer for the screen and for
// what is open above the composer.
func (m *Model) layout() {
	w := m.mainWidth()
	m.ta.SetWidth(w)
	m.ta.SetHeight(min(maxComposer, composerLines(m.ta.Value(), w-3)))
	chrome := m.ta.Height() + 2 // status line and the rule above the composer
	chrome += len(m.overlayLines())
	if len(m.atts) > 0 {
		chrome++
	}
	m.vp.Width, m.vp.Height = w, max(3, m.height-chrome)
	if m.rend == nil || m.rendWidth != w {
		m.rend, m.rendWidth = NewRenderer(w-2, GlamourStyle(os.Getenv("NO_COLOR") != "", m.opts.Dark)), w
	}
	m.refreshView(false)
}

// overlayLines is whatever is open between the transcript and the
// composer: a dialog, the switcher, search, help, an attach offer, or
// the autocomplete popup.
func (m *Model) overlayLines() []string {
	switch m.mode {
	case modeSwitcher:
		return m.switcherLines()
	case modeSearch:
		return m.searchLines()
	case modeHelp:
		return m.helpOverlay()
	case modeDialog:
		return m.dialogLines()
	case modeModelAsk:
		return []string{m.st.accent.Render("switch to "+m.switchTo+"?") + m.st.dim.Render("  c continue this conversation · f start fresh (empty context) · Esc cancels")}
	case modeOffer:
		return []string{m.st.accent.Render("attach "+m.offer+"?") + m.st.dim.Render("  y attach · any other key pastes the path · Esc cancels")}
	}
	return m.popupLines()
}

// refreshView rebuilds the transcript. It keeps the view at the bottom
// when it was there (or when force is set), so reading older text is
// not interrupted by new tokens.
func (m *Model) refreshView(force bool) {
	atBottom := m.vp.AtBottom() || force
	m.vp.SetContent(m.renderTranscript(m.vp.Width))
	if m.revealEntry() {
		return
	}
	if atBottom {
		m.vp.GotoBottom()
	}
}

// revealEntry scrolls to the entry a search hit named, once the
// history holding it has loaded. It reports whether it scrolled.
func (m *Model) revealEntry() bool {
	if m.reveal == "" {
		return false
	}
	for i, it := range m.tr.Items {
		if it.Key == m.reveal {
			before := &Transcript{Items: m.tr.Items[:i]}
			saved := m.tr
			m.tr = before
			text := m.renderTranscript(m.vp.Width)
			m.tr = saved
			line := strings.Count(text, "\n") + 2 // the blank line between items
			if i == 0 {
				line = 0
			}
			m.vp.SetYOffset(line)
			m.reveal = ""
			return true
		}
	}
	return false
}

// View draws the screen.
func (m *Model) View() string {
	if m.err != "" {
		return m.st.errText.Render("assistants: "+m.err) + "\n\n" + m.st.dim.Render("press q to quit; run `assistants login` to set up the server")
	}
	if m.noBots {
		return "There are no bots yet.\n\nCreate one in the web UI" + m.webHint() + ", then run assistants again.\n\n" + m.st.dim.Render("press q to quit")
	}
	parts := []string{m.vp.View()}
	parts = append(parts, m.overlayLines()...)
	if len(m.atts) > 0 {
		parts = append(parts, m.chipsLine())
	}
	parts = append(parts, m.st.rule.Render(strings.Repeat("─", m.mainWidth())), m.composerView(), m.statusLine())
	col := strings.Join(parts, "\n")
	if !m.sidebarVisible() {
		return col
	}
	bar := lipgloss.NewStyle().Width(sidebarWidth).Height(m.height).MaxHeight(m.height).Render(m.sidebarView())
	return lipgloss.JoinHorizontal(lipgloss.Top, bar, m.st.dim.Render(strings.TrimRight(strings.Repeat("│\n", m.height), "\n")), col)
}

func (m *Model) webHint() string {
	if m.opts.URL != "" {
		return " at " + m.opts.URL
	}
	return ""
}

// statusLine is one line: bot · model · state, and passing messages.
func (m *Model) statusLine() string {
	parts := []string{m.botName(), m.modelName()}
	if ind := m.modeIndicator(); ind != "" {
		parts = append([]string{ind}, parts...)
	}
	switch {
	case m.starting:
		parts = append(parts, "waking "+m.botName()+"… "+elapsed(m.now().Sub(m.runStarted)))
	case m.running:
		parts = append(parts, "answering "+elapsed(m.now().Sub(m.runStarted)))
	case m.fatal != "":
		parts = append(parts, "stopped: press r to retry")
	case m.chatID == "":
		parts = append(parts, "new chat")
	}
	if m.reconnecting {
		parts = append(parts, "reconnecting…")
	}
	for _, key := range sortedKeys(m.statuses) {
		parts = append(parts, m.statuses[key])
	}
	if q := m.queuedCount(); q > 0 {
		parts = append(parts, itoa(q)+" queued")
	}
	if m.notify != "" {
		parts = append(parts, m.notify)
	}
	line := truncate(strings.Join(parts, " · "), m.mainWidth()-2)
	return m.st.status.Width(m.mainWidth()).Render(" " + line)
}

func (m *Model) queuedCount() int {
	n := 0
	for _, it := range m.tr.Items {
		if it.Kind == KindUser && it.State == Queued {
			n++
		}
	}
	return n
}

// truncate cuts a styled string to width columns.
func truncate(s string, width int) string {
	if width <= 0 {
		return ""
	}
	return ansi.Truncate(s, width, "…")
}

// copyAnswer puts the last answer on the clipboard with OSC 52, which
// works through ssh and tmux without a clipboard tool.
func (m *Model) copyAnswer() tea.Cmd {
	text := m.tr.LastAnswer()
	if text == "" {
		return m.setNotify("no answer to copy", 3*time.Second)
	}
	seq := "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(text)) + "\x07"
	if os.Getenv("TMUX") != "" { // tmux forwards it only when wrapped in its passthrough
		seq = "\x1bPtmux;" + strings.ReplaceAll(seq, "\x1b", "\x1b\x1b") + "\x1b\\"
	}
	out := m.opts.Out
	note := m.setNotify("copied the last answer", 3*time.Second)
	if out == nil {
		return note
	}
	return tea.Batch(note, func() tea.Msg { _, _ = out.Write([]byte(seq)); return nil })
}

// composerView is the textarea, or the modal drawing outside insert mode.
func (m *Model) composerView() string {
	if m.modalNormal() {
		return m.composerModalView()
	}
	return m.ta.View()
}
