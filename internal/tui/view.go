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

	"git.buetow.org/assistants/internal/client"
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
	if m.mem != nil {
		m.layoutMem() // the editor has the main column; the chat keeps its sizes under it
	}
	if m.viewer != nil {
		m.layoutViewer() // and so has a file being read
	}
	if m.group != nil {
		m.layoutGroup()
	}
	m.ta.SetWidth(w)
	m.ta.SetHeight(min(maxComposer, composerLines(m.ta.Value(), w-3)))
	chrome := m.ta.Height() + 2 // status line and the rule above the composer
	m.overlayRows = len(m.overlayLines())
	chrome += m.overlayRows
	m.bannerRows = len(m.bannerLines()) // a temporary chat's line at the top
	chrome += m.bannerRows
	m.cardRows = len(m.confirmCardLines()) // the browser's question, pinned above the composer
	chrome += m.cardRows
	if len(m.atts) > 0 {
		chrome++
	}
	if m.editing != nil {
		chrome++ // editLine
	}
	// Asked before the height changes: a view that gets lower (a smaller
	// window, a list over the box) would say it is not at the end, and
	// stay on older lines while the answer comes in below.
	atBottom := m.vp.AtBottom()
	m.vp.Width, m.vp.Height = w, max(3, m.height-chrome)
	if m.rend == nil || m.rendWidth != w {
		m.rend, m.rendWidth = NewRenderer(w-2, m.glamourStyle()), w
	}
	m.refreshView(atBottom)
}

// glamourStyle is the Markdown style for this terminal.
func (m *Model) glamourStyle() string {
	return GlamourStyle(os.Getenv("NO_COLOR") != "", m.opts.Dark)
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
		// The model's name, not its id: the question is the web UI's.
		name := m.nameOf(m.switchTo)
		return []string{m.st.accent.Render(textSwitchTitle(name)),
			truncate("  c  Continue this conversation"+m.st.dim.Render("  "+name+" takes over and reads everything said so far."), m.mainWidth()),
			truncate("  f  Start fresh"+m.st.dim.Render("  "+name+" starts with an empty context in a new chat. The messages so far stay on screen."), m.mainWidth()),
			m.st.dim.Render("  Esc cancels")}
	case modePicker:
		return m.pickerLines()
	case modeAsk:
		return m.askLines()
	case modeConfirm:
		return m.confirmLines()
	case modeSelect:
		return m.selectLines()
	case modeOffer:
		return []string{m.st.accent.Render("Attach "+m.offer+"?") + m.st.dim.Render("  y attach · any other key pastes the path · Esc cancels")}
	}
	return m.popupLines()
}

// refreshView rebuilds the transcript. It keeps the view at the bottom
// when it was there (or when force is set), so reading older text is
// not interrupted by new tokens.
func (m *Model) refreshView(force bool) {
	if m.mode == modeSelect {
		m.showSelected() // the view stays on what is being chosen
		return
	}
	atBottom := m.vp.AtBottom() || force
	content := m.renderTranscript(m.vp.Width)
	grew := len(content) > m.contentLen
	m.contentLen = len(content)
	m.vp.SetContent(content)
	if m.revealEntry() {
		return
	}
	if atBottom {
		m.vp.GotoBottom()
	}
	// Reading older text is not interrupted; that there is more below is said.
	m.unseen = !m.vp.AtBottom() && (m.unseen || grew)
}

// revealEntry scrolls to the entry a search hit named, once the
// history holding it has loaded. It reports whether it scrolled.
func (m *Model) revealEntry() bool {
	if m.reveal == "" {
		return false
	}
	for i, it := range m.tr.Items {
		if it.Key == m.reveal {
			m.vp.SetYOffset(m.lineOfItem(len(m.earlier) + i))
			m.reveal = ""
			return true
		}
	}
	return false
}

// View draws the screen.
// View is the screen: its content, painted with the theme's background
// and text colour where a theme is chosen (theme.go).
func (m *Model) View() string {
	return paint(m.content(), m.paintFg, m.paintBg, m.width, m.height)
}

// content is the screen without the theme's paint.
func (m *Model) content() string {
	if m.mode == modeAsk && m.signingIn && (m.err != "" || m.noBots || len(m.bots) == 0) {
		return strings.Join(m.askLines(), "\n") // signing in before there is a chat to show
	}
	if (m.err != "" || m.noBots) && m.mode == modeConfirm {
		return strings.Join(m.confirmLines(), "\n")
	}
	if m.err != "" {
		return m.st.errText.Render("assistants: "+m.err) + "\n\n" + m.st.dim.Render("press q to quit; run `assistants login` to set up the server")
	}
	if m.noBots {
		if m.info != nil && m.info.Starting() {
			return textSettingUp + "\n\n" + m.st.dim.Render("this takes a few seconds · press q to quit")
		}
		return "There are no bots yet.\n\nCreate one with `assistants bots create <name>` or in the web UI" + m.webHint() + "; it shows up here.\n\n" + m.st.dim.Render("press q to quit")
	}
	parts := append(m.bannerLines(), m.vp.View())
	parts = append(parts, m.overlayLines()...)
	// Under every overlay and right above the message box: nothing
	// that opens can cover the browser's question.
	parts = append(parts, m.confirmCardLines()...)
	if len(m.atts) > 0 {
		parts = append(parts, m.chipsLine())
	}
	if m.editing != nil {
		parts = append(parts, m.editLine())
	}
	parts = append(parts, m.ruleLine(), m.composerView(), m.statusLine())
	col := strings.Join(parts, "\n")
	if m.mem != nil {
		col = m.memView()
	}
	if m.group != nil {
		col = m.groupView()
	}
	if m.viewer != nil {
		col = m.viewerView()
	}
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

// statusLine is one line: bot · model · state · how full the context
// is, and passing messages.
func (m *Model) statusLine() string {
	lead := m.statusLead()
	parts := []string{m.modelName()}
	phase, folded := m.phaseText()
	switch {
	case phase != "":
		parts = append(parts, phase)
	case m.fatal != "":
		parts = append(parts, "Stopped: press r to retry")
	case m.chatID == "" && !m.direct.on:
		parts = append(parts, "New chat")
	}
	if m.reconnecting {
		// (The web's banner adds that the answer keeps being written on
		// the server; one status row has no room for the sentence.)
		parts = append(parts, "Reconnecting…")
		if m.temp == nil && m.opts.Direct != nil {
			parts = append(parts, "F6 Direct mode")
		}
	}
	if m.thinking != "" {
		parts = append(parts, thinkingNote(m.thinking))
	}
	// (The size is the server's figure of its own model's context.)
	if ctx := contextText(m.tr.Context, m.contextWindow()); ctx != "" && !m.direct.on {
		parts = append(parts, ctx)
	}
	for _, key := range sortedKeys(m.statuses) {
		if !(folded && key == simStatusKey) && !(phase != "" && key == toolStatusKey) {
			parts = append(parts, m.statuses[key])
		}
	}
	if q := m.queuedCount(); q > 0 {
		parts = append(parts, itoa(q)+" queued")
	}
	if state := m.serverState(); state != "" {
		parts = append(parts, state)
	}
	rest := " · " + strings.Join(parts, " · ")
	if m.notify != "" {
		return m.statusWithNotice(lead, rest)
	}
	// On a small terminal preserve the live phase before the model or role.
	if phase != "" && lipgloss.Width(lead+m.botTitle()+" · "+parts[0]+" · "+phase) > m.mainWidth()-2 {
		if lipgloss.Width(lead+m.botName()+" · "+phase) <= m.mainWidth()-2 {
			return m.statusRender(lead, m.botName(), " · "+phase)
		}
		return m.statusRender(lead, "", phase)
	}
	return m.statusRender(lead, m.botTitle(), rest)
}

// statusLead is what stands before the bot's name: the modal editing
// mode, and the mark of a temporary chat.
func (m *Model) statusLead() string {
	lead := m.workspaceLead()
	if ind := m.modeIndicator(); ind != "" {
		lead += ind + " · "
	}
	if m.direct.on {
		lead += directMark + " · "
	}
	switch {
	case m.tempOver():
		lead += tempMark + " (ended) · "
	case m.temp != nil:
		lead += tempMark + " · "
	}
	return lead
}

// statusWithNotice adds the passing message. It must be readable
// whole: when the row has no room for it beside the rest, it takes
// the row until it expires, and without the bot's name when even that
// is too long. What would not fit even then never gets here: setNotify
// writes it into the transcript instead (/usage with the cost on 80
// columns, an error with a long path).
func (m *Model) statusWithNotice(lead, rest string) string {
	fits := func(name, rest string) bool { return lipgloss.Width(lead+name+rest) <= m.mainWidth()-2 }
	switch {
	case fits(m.botTitle(), rest+" · "+m.notify):
		return m.statusRender(lead, m.botTitle(), rest+" · "+m.notify)
	case fits(m.botName(), rest+" · "+m.notify): // without the role: the notice matters more
		return m.statusRender(lead, m.botName(), rest+" · "+m.notify)
	case fits(m.botName(), " · "+m.notify):
		return m.statusRender(lead, m.botName(), " · "+m.notify)
	}
	return m.statusRender(lead, "", m.notify)
}

// longNoticeKey is the transcript line of a message too long for the
// status line.
const longNoticeKey = "notice"

// tooLongForStatus reports a message that the status line could not
// show whole even with the row to itself (see statusWithNotice).
// Before the first layout nothing is known about the width.
func (m *Model) tooLongForStatus(text string) bool {
	if m.width <= 0 || m.tr == nil {
		return false
	}
	return lipgloss.Width(m.statusLead()+text) > m.mainWidth()-2
}

// statusRender draws the line with the bot's name in its colour. The
// name is cut out of the already truncated line, so a narrow screen
// that has no room for it simply shows none tinted.
func (m *Model) statusRender(lead, name, rest string) string {
	width := m.mainWidth()
	line := truncate(lead+name+rest, width-2)
	accent := ""
	if b := m.bot(); b != nil {
		accent = b.Accent
	}
	if !client.ValidAccent(accent) || !strings.HasPrefix(line, lead+name) {
		return m.st.status.Width(width).Render(" " + line)
	}
	head := m.st.status.Render(" " + lead)
	tinted := m.st.status.Foreground(lipgloss.Color(accent)).Bold(true).Render(name)
	used := lipgloss.Width(head) + lipgloss.Width(tinted)
	return head + tinted + m.st.status.Width(max(0, width-used)).Render(line[len(lead+name):])
}

// simStatusKey is the status key of the simulated models' pacing.
const simStatusKey = "mac-studio-sim"

// toolStatusKey is the status key of the bots' own tools: "Making a
// picture…", and the progress of a deep research run ("Reading source
// 7 of 25: example.org").
const toolStatusKey = "assistants"

var animationFrames = []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")

// ActivityText draws the same spinner and elapsed time in all terminal modes.
func ActivityText(phase string, waited time.Duration) string {
	frame := max(0, waited) / AnimationInterval
	return string(animationFrames[frame%time.Duration(len(animationFrames))]) + " " + phase + " " + elapsed(waited)
}

func (m *Model) showAnimation() bool {
	return m.shell.id != "" || !m.reconnecting && (m.phase == textSending || (m.running || m.starting) && (m.phase != "" || m.statuses[toolStatusKey] != ""))
}

// phaseText is what the bot is doing, with the run's clock: "Waking
// up… 0:03", "Searching the web… 0:12", "Answering 0:42" while the
// text streams. folded reports that a simulated model's "prefill ~24s"
// went into the wording, so it is not shown a second time raw.
func (m *Model) phaseText() (text string, folded bool) {
	if m.shell.id != "" {
		return ActivityText("Running command…", m.now().Sub(m.runStarted)), false
	}
	busy := m.running || m.starting
	if !busy && m.phase == "" {
		return "", false
	}
	text = m.phase
	if sim := prefillRE.FindStringSubmatch(m.statuses[simStatusKey]); sim != nil && text == textThinking {
		text, folded = textReadingConversation(sim[1]), true
	}
	if !busy {
		if m.showAnimation() {
			text = ActivityText(text, m.now().Sub(m.runStarted))
		}
		return text, folded
	}
	if st := m.statuses[toolStatusKey]; st != "" {
		// What the tool says of itself is more than the name of the tool
		// tells ("Searching the web…"): it takes that place, with the clock.
		text = st
	}
	if text == "" {
		text = "Answering"
	}
	waited := m.now().Sub(m.runStarted)
	if m.showAnimation() {
		text = ActivityText(text, waited)
	} else {
		text += " " + elapsed(waited)
	}
	if md, ok := m.modelByID(m.currentModelID()); ok && md.Simulated && waited >= 30*time.Second {
		text += " · " + textSimHint
	}
	return text, folded
}

// ruleLine is the rule above the composer. It says whether the chat is a
// saved or a temporary one (kindText); scrolled up while the transcript
// grows, that there is more below.
func (m *Model) ruleLine() string {
	width := m.mainWidth()
	if !m.unseen || m.vp.AtBottom() {
		return m.kindRule(width)
	}
	note := " ↓ New messages below · PgDn "
	side := max(0, width-lipgloss.Width(note)) / 2
	return m.st.rule.Render(strings.Repeat("─", side)) + m.st.accent.Render(note) + m.st.rule.Render(strings.Repeat("─", max(0, width-side-lipgloss.Width(note))))
}

// kindRule is the rule with the kind of the chat in it. Where the line
// is too short for the way to the other kind, the kind alone.
func (m *Model) kindRule(width int) string {
	kind, style := m.kindText(), m.st.dim
	if m.temp != nil {
		style = m.st.accent
	}
	if lipgloss.Width(kind)+4 > width {
		kind, _, _ = strings.Cut(kind, " · ")
	}
	rest := width - lipgloss.Width(kind) - 3
	if kind == "" || rest < 1 {
		return m.st.rule.Render(strings.Repeat("─", width))
	}
	return m.st.rule.Render("─") + style.Render(" "+kind+" ") + m.st.rule.Render(strings.Repeat("─", rest))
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
