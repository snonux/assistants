package tui

import (
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// Three small overlays that the commands share, so that the model
// picker, the bot form, the file browser and the rest behave alike:
// a list to pick from, a one-line question, and a yes/no question.

// pickItem is one row of a picker.
type pickItem struct {
	label, desc string
	value       string
	// disabled says why the row cannot be picked ("" when it can); it is
	// shown, so a model without a key is explained and not hidden.
	disabled string
	mark     bool // a check mark in front (skills that are on)
	// Searched but not shown (searchHelp): the row's other names, and
	// what the reason of a disabled row took the place of.
	names, about string
}

// picker is a list overlay. Enter picks; the caller decides what that
// does and whether the list stays open.
type picker struct {
	title, hint string
	items       []pickItem
	sel         int
	// filter: typing narrows the list. Without it single letters are
	// free for onKey (d delete, n new…).
	filter bool
	input  textinput.Model
	// search, when set, filters instead of the plain "contains".
	search func(items []pickItem, query string) []pickItem
	onPick func(it pickItem) tea.Cmd
	onKey  func(key string, it pickItem) (tea.Cmd, bool)
	// onEsc, when set, is where Esc leads instead of back to the chat
	// (a list opened from the bot form goes back to the form).
	onEsc func() tea.Cmd
	// detail, when set, is a line about the chosen row under the list:
	// what is too long for a row and must be read whole (a share's
	// link). It is wrapped, never cut. "" for a row that needs none.
	detail func(it pickItem) string
	// onMove, when set, hears of the row the cursor moved to: a theme
	// is tried on while moving through the list of them.
	onMove func(it pickItem)
	// rows, when set, is how many rows show at once instead of
	// maxPickRows: a form is seen whole, its last rows are actions.
	rows int
}

const maxPickRows = 10

// openPicker shows a picker and returns it for the caller to fill in.
func (m *Model) openPicker(p *picker) {
	if p.filter {
		p.input = newInput("type to filter")
	}
	p.sel = min(max(0, p.sel), max(0, len(p.items)-1))
	m.pick, m.mode = p, modePicker
	m.layout()
}

// closeOverlay returns to the chat.
func (m *Model) closeOverlay() {
	m.pick, m.ask, m.confirm, m.mode = nil, nil, nil, modeChat
	m.signingIn = false // Esc on the password question: later
	m.layout()
}

// visible are the rows that match the filter.
func (p *picker) visible() []pickItem {
	want := strings.ToLower(strings.TrimSpace(p.input.Value()))
	if !p.filter || want == "" {
		return p.items
	}
	if p.search != nil {
		return p.search(p.items, want)
	}
	var out []pickItem
	for _, it := range p.items {
		if strings.Contains(strings.ToLower(it.label+" "+it.desc+" "+it.value), want) {
			out = append(out, it)
		}
	}
	return out
}

func (m *Model) pickerKey(msg tea.KeyMsg) tea.Cmd {
	p := m.pick
	list := p.visible()
	p.sel = min(p.sel, max(0, len(list)-1))
	var cur pickItem
	if p.sel < len(list) {
		cur = list[p.sel]
	}
	switch msg.String() {
	case "esc", "ctrl+c":
		m.closeOverlay()
		if p.onEsc != nil && msg.String() == "esc" {
			return p.onEsc()
		}
		return nil
	case "up", "ctrl+p":
		p.sel = max(0, p.sel-1)
		p.moved(list)
		return nil
	case "down", "ctrl+n":
		p.sel = min(max(0, len(list)-1), p.sel+1)
		p.moved(list)
		return nil
	case "enter":
		if len(list) == 0 || p.onPick == nil {
			return nil
		}
		if cur.disabled != "" {
			return m.setNotify(cur.label+": "+cur.disabled, noticeTime)
		}
		return p.onPick(cur)
	}
	if p.onKey != nil {
		if cmd, handled := p.onKey(msg.String(), cur); handled {
			return cmd
		}
	}
	if !p.filter {
		return nil
	}
	var cmd tea.Cmd
	p.input, cmd = p.input.Update(msg)
	p.sel = 0
	return cmd
}

// moved tells onMove which row the cursor is on now.
func (p *picker) moved(list []pickItem) {
	if p.onMove != nil && p.sel < len(list) {
		p.onMove(list[p.sel])
	}
}

func (m *Model) pickerLines() []string {
	p := m.pick
	head := m.st.accent.Render(p.title)
	if p.filter {
		head += " " + p.input.View()
	}
	lines := []string{head}
	list := p.visible()
	sel := min(p.sel, max(0, len(list)-1))
	rows := maxPickRows
	if p.rows > 0 {
		rows = p.rows
	}
	start := min(max(0, sel-rows+1), max(0, len(list)-rows))
	for i := start; i < len(list) && i < start+rows; i++ {
		lines = append(lines, truncate(m.pickRow(list[i], i == sel), m.mainWidth()))
	}
	if len(list) == 0 {
		lines = append(lines, m.st.dim.Render("  nothing here"))
	}
	if p.detail != nil && len(list) > 0 {
		if text := p.detail(list[sel]); text != "" {
			for _, row := range strings.Split(ansi.Hardwrap(text, max(1, m.mainWidth()-2), true), "\n") {
				lines = append(lines, "  "+row)
			}
		}
	}
	if p.hint != "" {
		// Wrapped, not cut: on a narrow screen the last keys of a list
		// (and Esc) were the ones that fell off.
		for _, row := range wrapHanging(p.hint, max(20, m.mainWidth()-1)) {
			lines = append(lines, m.st.dim.Render(row))
		}
	}
	return lines
}

func (m *Model) pickRow(it pickItem, selected bool) string {
	label := it.label
	if it.mark {
		label = "✓ " + label
	}
	desc := it.desc
	if it.disabled != "" {
		desc = strings.TrimSpace(desc + "  unavailable: " + it.disabled)
	}
	if desc != "" {
		desc = "  " + m.st.dim.Render(desc)
	}
	switch {
	case selected:
		// One plain column first, so the label stays where the other
		// rows have it and the list does not jiggle under the cursor.
		return " " + m.st.sel.Render(" "+label+" ") + desc
	case it.disabled != "":
		return "  " + m.st.dim.Render(label) + desc
	}
	return "  " + label + desc
}

// asker is a one-line question: a chat's new name, a password.
type asker struct {
	title, hint string
	input       textinput.Model
	onSubmit    func(text string) tea.Cmd
	// onEditor, when set, is Ctrl-E: the text so far goes to $EDITOR,
	// for what needs more than a line (a scheduled task's prompt).
	onEditor func(text string) tea.Cmd
	// note, when set, is why the last answer was not taken (a rule
	// that cannot be read): shown with the question, where the eye is.
	note string
}

// openAsk asks for one line. secret hides what is typed.
func (m *Model) openAsk(title, hint, prefill string, secret bool, onSubmit func(string) tea.Cmd) {
	in := newInput("")
	in.Width = max(in.Width, m.mainWidth()-4) // a prompt or a rule is longer than a name
	in.SetValue(prefill)
	in.CursorEnd()
	if secret {
		in.EchoMode, in.EchoCharacter = textinput.EchoPassword, '•'
	}
	m.ask, m.mode = &asker{title: title, hint: hint, input: in, onSubmit: onSubmit}, modeAsk
	m.layout()
}

func (m *Model) askKey(msg tea.KeyMsg) tea.Cmd {
	a := m.ask
	switch msg.String() {
	case "esc", "ctrl+c":
		m.closeOverlay()
		return nil
	case "enter":
		text := a.input.Value()
		m.closeOverlay()
		return a.onSubmit(text)
	case "ctrl+e":
		if a.onEditor != nil {
			text := a.input.Value()
			m.closeOverlay()
			return a.onEditor(text)
		}
		return nil
	}
	var cmd tea.Cmd
	a.input, cmd = a.input.Update(msg)
	return cmd
}

func (m *Model) askLines() []string {
	lines := []string{m.st.accent.Render(m.ask.title)}
	if m.ask.note != "" {
		for _, row := range wrapHanging(m.ask.note, max(20, m.mainWidth()-1)) {
			lines = append(lines, m.st.errText.Render(row))
		}
	}
	lines = append(lines, m.ask.input.View())
	hint := "Enter confirms, Esc cancels"
	if m.ask.hint != "" {
		hint = m.ask.hint + " · " + hint
	}
	// Wrapped, not cut: the hint of a rule is its examples, and the
	// keys come after them.
	for _, row := range wrapHanging(hint, max(20, m.mainWidth()-1)) {
		lines = append(lines, m.st.dim.Render(row))
	}
	return lines
}

// confirmer is a yes/no question; y (or Enter) runs onYes, any other
// key lets go.
type confirmer struct {
	question, detail string
	onYes            func() tea.Cmd
	// strict: only y is yes. For what cannot be undone (ending a
	// temporary chat), Enter is not an answer.
	strict bool
}

// openConfirmStrict is openConfirm for a y/N question.
func (m *Model) openConfirmStrict(question, detail string, onYes func() tea.Cmd) {
	m.openConfirm(question, detail, onYes)
	m.confirm.strict = true
}

func (m *Model) openConfirm(question, detail string, onYes func() tea.Cmd) {
	m.confirm, m.mode = &confirmer{question: question, detail: detail, onYes: onYes}, modeConfirm
	m.layout()
}

func (m *Model) confirmKey(msg tea.KeyMsg) tea.Cmd {
	c := m.confirm
	m.closeOverlay()
	if k := strings.ToLower(msg.String()); k == "y" || (k == "enter" && !c.strict) {
		return c.onYes()
	}
	return nil
}

func (m *Model) confirmLines() []string {
	lines := []string{m.st.accent.Render(m.confirm.question) + m.st.dim.Render("  y yes · any other key no")}
	if m.confirm.detail != "" {
		for _, row := range strings.Split(ansi.Hardwrap(m.confirm.detail, max(1, m.mainWidth()-2), true), "\n") {
			lines = append(lines, m.st.dim.Render(row))
		}
	}
	return lines
}
