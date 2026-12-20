package tui

import (
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/client"
)

// The editor of a scheduled task: a small form like the bot's, a list
// of rows that Enter changes. An existing task saves each change at
// once; a new one is filled in first (it needs a prompt and a rule)
// and made by its last row.

// defaultKeep is the server's default for the result chats kept.
const defaultKeep = 30

// textRuleHint is what may be typed for a rule, for the hint line.
const textRuleHint = "daily 07:30 · weekdays mon,wed 07:30 · every 6 hours · once 2026-12-24 18:00"

// schedForm is the task the form shows. id is "" for a new one.
type schedForm struct {
	bot, id       string
	title, prompt string
	deep          bool
	rule          string // as words ("daily 07:30"); the server gets the rule made from them
	summary       string // the server's words for the saved rule
	model         string // "provider/id"; "": the bot's model, as it is when a run starts
	thinking      string // "": the bot's level, as it is when a run starts; "off" is a level
	keep          int
	enabled       bool
	row           int // the row to come back to
}

func formOf(s client.Schedule) *schedForm {
	question, deep := client.SplitResearch(s.Prompt)
	return &schedForm{bot: s.Bot, id: s.ID, title: s.Title, prompt: question, deep: deep, rule: s.Rule.Words(), summary: s.Summary, model: s.Model, thinking: s.Thinking, keep: s.Keep, enabled: s.Enabled}
}

// schedule is the form's task as the list's actions take it.
func (f *schedForm) schedule() client.Schedule {
	return client.Schedule{ID: f.id, Bot: f.bot, Title: f.title, Prompt: client.ResearchPrompt(f.prompt, f.deep), Enabled: f.enabled}
}

// openSchedForm shows the form.
func (m *Model) openSchedForm(f *schedForm) {
	title, hint := "New task for "+m.nameOfBot(f.bot), "Enter changes a row · the last row makes the task · Esc back to the list"
	if f.id != "" {
		title, hint = "Edit the task "+schedName(f.schedule()), "Enter changes the row and saves · Esc back to the list"
	}
	when := orDefault(f.rule, "needed, for example: "+textRuleHint)
	if f.summary != "" {
		when += "  (" + oneLine(client.Printable(f.summary)) + ", " + m.schedZone() + ")"
	}
	p := &picker{title: title, hint: hint, sel: f.row, items: []pickItem{
		{label: "Title", desc: orDefault(oneLine(client.Printable(f.title)), "none: the chats of the runs are named after the prompt"), value: "title"},
		{label: "Prompt", desc: orDefault(promptLine(f.prompt), "needed: what the bot is asked each time"), value: "prompt"},
		{label: "When", desc: when, value: "rule"},
		{label: "Model", desc: m.schedModelDesc(f), value: "model"},
		{label: "Thinking", desc: m.schedThinkingDesc(f), value: "thinking"},
		{label: "Deep research", desc: map[bool]string{true: "on · report with sources", false: "off · requires web access"}[f.deep], value: "deepresearch"},
		{label: "Keep", desc: itoa(f.keep) + " result chats; older ones go to the trash", value: "keep"},
		{label: "Enabled", desc: map[bool]string{true: "on", false: "off: it does not run by itself"}[f.enabled], value: "enabled"},
	}}
	if f.id == "" {
		p.items = append(p.items, pickItem{label: "Create the task", value: "create"})
	} else {
		p.items = append(p.items, pickItem{label: "Run now", desc: "outside the plan; the result is a new chat", value: "run"},
			pickItem{label: "Delete", desc: "the chats its runs made stay", value: "delete"})
	}
	p.onPick = func(it pickItem) tea.Cmd {
		f.row = m.pick.sel
		return m.schedField(f, it.value)
	}
	p.onEsc = func() tea.Cmd { return m.loadSchedules(f.id) }
	m.openPicker(p)
}

// textNoTaskModel is the Model row on a server before level 5, which
// would take a model and drop it without a word.
const textNoTaskModel = "the bot's model: this server is too old to choose one for a task (it needs assistants 0.5.0 or newer)"

// schedBotModel is the model the task's bot has now.
func (m *Model) schedBotModel(f *schedForm) string {
	if b, ok := m.botByID(f.bot); ok {
		return b.Model
	}
	return ""
}

// schedModelDesc is the Model row: the task's own model, or that it
// takes the bot's, named with what the bot has now.
func (m *Model) schedModelDesc(f *schedForm) string {
	switch {
	case m.info != nil && !m.info.Supports(5):
		return textNoTaskModel
	case f.model == "":
		return client.DefaultModelLabel(m.models, m.schedBotModel(f)) + ": whatever the bot has when the task runs"
	}
	if _, known := m.modelByID(f.model); !known {
		return oneLine(client.Printable(f.model)) + " (no longer available: its runs will fail)"
	}
	return m.nameAndHost(f.model) + " · " + f.model
}

// textNoTaskThinking is the Thinking row on a server before level 7,
// which would take a level and drop it without a word.
const textNoTaskThinking = "the bot's level: this server is too old to choose a thinking level for a task (it needs API level 7 or newer)"
const textUnknownTaskThinking = "The server's API level must be known before choosing a thinking level for a task."

// schedBotThinking is the thinking level the task's bot has now.
func (m *Model) schedBotThinking(f *schedForm) string {
	if b, ok := m.botByID(f.bot); ok {
		return b.Thinking
	}
	return ""
}

// schedThinkingDesc is the Thinking row: the task's own level, or that
// it takes the bot's, named with what the bot has now.
func (m *Model) schedThinkingDesc(f *schedForm) string {
	switch {
	case m.info == nil:
		return textUnknownTaskThinking
	case !m.info.Supports(7):
		return textNoTaskThinking
	case f.thinking == "":
		return client.DefaultThinkingLabel(m.schedBotThinking(f)) + ": whatever the bot has when the task runs"
	}
	return thinkingLabel(f.thinking)
}

func (m *Model) schedThinkingRefusal() string {
	if m.info.Supports(7) {
		return ""
	}
	if m.info == nil {
		return textUnknownTaskThinking
	}
	return capital(client.ErrNoTaskThinking.Error()) + "."
}

// pickSchedThinking is Enter on the Thinking row: the levels with the
// bot's default as the first entry. "off" is a level of its own.
func (m *Model) pickSchedThinking(f *schedForm) tea.Cmd {
	if reason := m.schedThinkingRefusal(); reason != "" {
		return m.setNotify(reason, 2*noticeTime)
	}
	items := append([]pickItem{{label: client.DefaultThinkingLabel(m.schedBotThinking(f)), desc: "whatever thinking level the bot has when the task runs", value: ""}}, thinkingChoices()...)
	sel := 0
	for i, it := range items {
		if it.value == f.thinking {
			sel = i
		}
	}
	p := &picker{title: "Thinking of the task " + schedName(f.schedule()), items: items, sel: sel, hint: "Enter sets it · Esc"}
	p.onPick = func(it pickItem) tea.Cmd {
		if it.value == f.thinking {
			m.openSchedForm(f)
			return nil
		}
		return m.schedSet(f, "thinking", it.value, func() { f.thinking = it.value })
	}
	p.onEsc = func() tea.Cmd { m.openSchedForm(f); return nil }
	m.openPicker(p)
	return nil
}

// pickSchedModel is Enter on the Model row: the model list with the
// bot's default as its first entry.
func (m *Model) pickSchedModel(f *schedForm) tea.Cmd {
	if m.info != nil && !m.info.Supports(5) {
		return m.setNotify(capital(client.ErrNoTaskModel.Error())+".", 2*noticeTime)
	}
	p := m.modelPicker("Model of the task "+schedName(f.schedule()), f.model, func(id string) tea.Cmd {
		if id == f.model {
			m.openSchedForm(f)
			return nil
		}
		return m.schedSet(f, "model", id, func() { f.model = id })
	})
	// "" is the entry's value: the server reads it as "back to the bot's model".
	p.items = append([]pickItem{{label: client.DefaultModelLabel(m.models, m.schedBotModel(f)), desc: "whatever model the bot has when the task runs", mark: f.model == ""}}, p.items...)
	p.sel = 0
	for i, it := range p.items {
		if it.value == f.model {
			p.sel = i
		}
	}
	p.onEsc = func() tea.Cmd { m.openSchedForm(f); return nil }
	m.openPicker(p)
	return nil
}

// schedZone names the zone the clock times are meant in.
func (m *Model) schedZone() string {
	if m.sched != nil && m.sched.list != nil && m.sched.list.Timezone != "" {
		return oneLine(client.Printable(m.sched.list.Timezone))
	}
	if m.info != nil && m.info.Timezone != "" {
		return oneLine(client.Printable(m.info.Timezone))
	}
	return "the server's time zone"
}

// schedField is Enter on a row of the form.
func (m *Model) schedField(f *schedForm, field string) tea.Cmd {
	switch field {
	case "title":
		m.openAsk("Title (names the chats of the runs; may be empty)", "", f.title, false, func(text string) tea.Cmd {
			return m.schedSet(f, "title", strings.TrimSpace(text), func() { f.title = strings.TrimSpace(text) })
		})
	case "prompt":
		return m.askSchedPrompt(f)
	case "rule":
		m.askSchedRule(f, f.rule, "")
	case "model":
		return m.pickSchedModel(f)
	case "thinking":
		return m.pickSchedThinking(f)
	case "deepresearch":
		on := !f.deep
		return m.schedSet(f, "prompt", client.ResearchPrompt(f.prompt, on), func() { f.deep = on })
	case "keep":
		m.openAsk("Keep how many result chats? (1 to 500)", "", itoa(f.keep), false, func(text string) tea.Cmd {
			n, err := strconv.Atoi(strings.TrimSpace(text))
			if err != nil || n < 1 || n > 500 {
				m.openSchedForm(f)
				return m.setNotify("Keep is a number from 1 to 500.", noticeTime)
			}
			return m.schedSet(f, "keep", n, func() { f.keep = n })
		})
	case "enabled":
		on := !f.enabled
		return m.schedSet(f, "enabled", on, func() { f.enabled = on })
	case "create":
		return m.createSchedule(f)
	case "run":
		return m.runSchedule(f.schedule())
	case "delete":
		s := f.schedule()
		m.openConfirm("Delete the task "+schedName(s)+"?", "The chats its runs made stay.", func() tea.Cmd {
			return m.schedAction(s, "delete", func(be Backend) error { return be.DeleteSchedule(s.Bot, s.ID) })
		})
	}
	return nil
}

// askSchedPrompt asks for the prompt: a line here, or with Ctrl-E in
// $EDITOR, which is also where a prompt of several lines is edited (a
// one-line box would run them together).
func (m *Model) askSchedPrompt(f *schedForm) tea.Cmd {
	set := func(text string) tea.Cmd {
		text, command := client.SplitResearch(strings.TrimSpace(text))
		if text == "" {
			m.openSchedForm(f)
			return m.setNotify("The task needs a prompt.", noticeTime)
		}
		deep := f.deep || command
		return m.schedSet(f, "prompt", client.ResearchPrompt(text, deep), func() { f.prompt, f.deep = text, deep })
	}
	inEditor := func(text string) tea.Cmd { return m.editThen(text, set) }
	if strings.Contains(strings.TrimSpace(f.prompt), "\n") {
		return inEditor(f.prompt)
	}
	m.openAsk("Prompt: what the bot is asked each time (a slash command works too)", "Ctrl-E writes it in $EDITOR, for several lines", f.prompt, false, set)
	m.ask.onEditor = inEditor
	return nil
}

// askSchedRule asks when the task runs, in words. A rule that cannot
// be read is asked for again with what was typed and the reason.
func (m *Model) askSchedRule(f *schedForm, typed, why string) {
	m.openAsk("When does it run? Times are in "+m.schedZone(), textRuleHint, typed, false, func(text string) tea.Cmd {
		rule, err := client.ParseRule(text)
		if err != nil {
			m.askSchedRule(f, text, capital(err.Error())+".")
			return nil
		}
		// The words are kept as typed until the server answers with its
		// own spelling; its summary of the old rule no longer applies.
		return m.schedSet(f, "rule", rule, func() { f.rule, f.summary = rule.Words(), "" })
	})
	m.ask.note = why
}

// schedSet changes one field: in the form alone for a task that does
// not exist yet, else on the server too, at once. The form is shown
// again first, so a refusal (a once time that is past) leaves it open
// under the server's sentence.
func (m *Model) schedSet(f *schedForm, field string, value any, apply func()) tea.Cmd {
	if field == "thinking" {
		if reason := m.schedThinkingRefusal(); reason != "" {
			return m.setNotify(reason, 2*noticeTime)
		}
	}
	if f.id == "" {
		apply()
		m.openSchedForm(f)
		return nil
	}
	m.openSchedForm(f)
	be := m.be
	return m.do("save", func() (func() tea.Cmd, error) {
		saved, err := be.UpdateSchedule(f.bot, f.id, map[string]any{field: value})
		return func() tea.Cmd {
			row := f.row
			*f = *formOf(*saved)
			f.row = row
			if m.schedTitles != nil {
				m.schedTitles[saved.ID] = schedName(*saved)
			}
			m.openSchedForm(f)
			return m.setNotify("Saved.", noticeTime/2)
		}, err
	})
}

// createSchedule is the last row of a new task's form.
func (m *Model) createSchedule(f *schedForm) tea.Cmd {
	if f.thinking != "" {
		if reason := m.schedThinkingRefusal(); reason != "" {
			return m.setNotify(reason, 2*noticeTime)
		}
	}
	switch {
	case strings.TrimSpace(f.prompt) == "":
		return m.setNotify("The task needs a prompt: what the bot is asked each time.", noticeTime)
	case f.rule == "":
		return m.setNotify("The task needs a rule under When, for example: daily 07:30", noticeTime)
	}
	rule, err := client.ParseRule(f.rule)
	if err != nil {
		return m.setNotify(capital(err.Error())+".", 2*noticeTime)
	}
	req := client.NewSchedule{Title: f.title, Prompt: client.ResearchPrompt(f.prompt, f.deep), Rule: rule, Keep: f.keep, Enabled: &f.enabled, Model: f.model, Thinking: f.thinking}
	be := m.be
	return m.do("create the task", func() (func() tea.Cmd, error) {
		made, err := be.CreateSchedule(f.bot, req)
		return func() tea.Cmd {
			return tea.Batch(m.loadSchedules(made.ID), m.setNotify("Created: "+oneLine(client.Printable(made.Summary))+".", noticeTime))
		}, err
	})
}

// promptLine is a prompt in a row: its first line, and how many more
// there are.
func promptLine(prompt string) string {
	line := TitleFrom(prompt, 60)
	if n := strings.Count(strings.TrimSpace(prompt), "\n"); n > 0 && line != "" {
		line += "  (and " + itoa(n) + " more lines)"
	}
	return line
}
