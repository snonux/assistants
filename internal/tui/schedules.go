package tui

import (
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/client"
)

// /tasks (also /schedules, /scheduled, /cron): the scheduled tasks
// (docs/API.md, "Schedules"). A task sends a bot a prompt at set times;
// each run is a new chat, which turns up in the lists as unread, with a
// clock in front. The list shows the open bot's tasks, or all bots'
// with "all" (a switches between the two); schedform.go edits one and
// schedruns.go lists its past runs. `assistants schedules` does the
// same from a shell.

// schedView is the list while it is open, and what this client is
// waiting for after "run now" (that goes on when the list is closed:
// the result is worth a line either way).
type schedView struct {
	all  bool   // the tasks of all bots
	bot  string // else: of this one
	list *client.ScheduleList
	pick *picker // the list on screen, to tell it from other pickers
	// watching are the tasks whose run this client started, by id.
	watching map[string]bool
	polling  bool
}

// schedPollEvery is how often a started run is asked after. Tests
// shorten nothing: they send the poll's message themselves.
const schedPollEvery = 2 * time.Second

const (
	textSchedHint  = "Enter edit · n new · Space on/off · r run now · h past runs · d delete · o open its chat · a all bots/this bot · Esc"
	textSchedEmpty = "Nothing is scheduled. n makes a task: a prompt the bot gets at set times. · Esc"
	scheduledKey   = "scheduled" // the transcript line of a chat a task made
	schedulesWork  = "schedules"
)

// schedulesCommand is /tasks [all], under the name it was typed with
// (the usage line answers in the same word). Without an open bot there
// is no "this bot": the tasks of all are shown.
func (m *Model) schedulesCommand(name, arg string) tea.Cmd {
	if cmd := m.needLevel3(); cmd != nil {
		return cmd
	}
	if arg != "" && arg != "all" {
		return m.setNotify("usage: "+name+" [all]", noticeTime)
	}
	return m.openSchedules(arg == "all" || m.botID == "")
}

// openSchedules shows the tasks of the open bot, or of all bots.
func (m *Model) openSchedules(all bool) tea.Cmd {
	watching := map[string]bool{}
	if m.sched != nil {
		watching = m.sched.watching // a run started before is still waited for
	}
	// A new view: the poll of the old one ends by itself (pollSchedules)
	// and the first list of this one starts its own.
	m.sched = &schedView{all: all, bot: m.botID, watching: watching}
	return m.loadSchedules("")
}

// loadSchedules fetches the list and shows it, with the row of the
// task sel chosen (the first row for "").
func (m *Model) loadSchedules(sel string) tea.Cmd {
	v, be := m.sched, m.be
	return m.do(schedulesWork, func() (func() tea.Cmd, error) {
		list, err := fetchSchedules(be, v)
		return func() tea.Cmd { return m.showSchedules(v, list, sel) }, err
	})
}

func fetchSchedules(be Backend, v *schedView) (*client.ScheduleList, error) {
	if v.all {
		return be.AllSchedules()
	}
	return be.Schedules(v.bot)
}

// schedule finds a task of the list by its id.
func (v *schedView) schedule(id string) (client.Schedule, bool) {
	if v.list != nil {
		for _, s := range v.list.Schedules {
			if s.ID == id {
				return s, true
			}
		}
	}
	return client.Schedule{}, false
}

// schedOpen reports whether the list is what the screen shows now.
func (m *Model) schedOpen() bool {
	return m.sched != nil && m.sched.pick != nil && m.mode == modePicker && m.pick == m.sched.pick
}

// showSchedules draws the list.
func (m *Model) showSchedules(v *schedView, list *client.ScheduleList, sel string) tea.Cmd {
	if m.sched != v {
		return nil // another list was asked for meanwhile
	}
	v.list = list
	m.rememberTitles(list)
	title := "Scheduled tasks of " + m.nameOfBot(v.bot)
	if v.all {
		title = "Scheduled tasks of all bots"
	}
	p := &picker{title: title + " · times in " + zoneName(list), hint: textSchedHint}
	zone := list.Zone()
	for i, s := range list.Schedules {
		label := truncate(first(oneLine(client.Printable(s.Title)), TitleFrom(s.Prompt, 40), "(no prompt)"), 40)
		if v.all {
			label = truncate(botLabel(s.BotName, s.BotRole), 28) + " / " + label
		}
		p.items = append(p.items, pickItem{label: label, desc: scheduleDesc(s, zone), value: s.ID, mark: s.Enabled})
		if s.ID == sel {
			p.sel = i
		}
	}
	if len(list.Schedules) == 0 {
		p.hint = textSchedEmpty
	}
	p.detail = func(it pickItem) string { return scheduleDetail(v, it.value) }
	p.onPick = func(it pickItem) tea.Cmd {
		if s, ok := v.schedule(it.value); ok {
			m.openSchedForm(formOf(s))
		}
		return nil
	}
	p.onKey = func(key string, it pickItem) (tea.Cmd, bool) { return m.schedKey(v, key, it.value) }
	v.pick = p
	m.openPicker(p)
	return m.watchRuns(v)
}

// zoneName is the server's time zone as the list's head names it.
func zoneName(list *client.ScheduleList) string {
	return first(oneLine(client.Printable(list.Timezone)), "the server's time zone")
}

// schedTime writes a moment of the list in the server's zone, short:
// "Sat 20 Dec 07:30".
func schedTime(t time.Time, zone *time.Location) string {
	return t.In(zone).Format("Mon 2 Jan 15:04")
}

// scheduleDesc is a row's second half: the rule in the server's words,
// the model when the task has its own, the next run, and how the last
// one went.
func scheduleDesc(s client.Schedule, zone *time.Location) string {
	parts := []string{oneLine(client.Printable(s.Summary))}
	if s.Model != "" {
		parts = append(parts, "model "+oneLine(client.Printable(s.Model)))
	}
	if _, deep := client.SplitResearch(s.Prompt); deep {
		parts = append(parts, "deep research")
	}
	if s.Thinking != "" {
		parts = append(parts, "thinking "+oneLine(client.Printable(s.Thinking)))
	}
	switch {
	case s.RunningChat != "":
		parts = append(parts, "running… (o watches it)")
	case s.Running:
		parts = append(parts, "running…")
	case !s.Enabled && s.DisabledBy == "failures":
		parts = append(parts, "off after "+itoa(s.Failures)+" failed runs")
	case !s.Enabled && s.DisabledBy == "done":
		parts = append(parts, "off: done")
	case !s.Enabled:
		parts = append(parts, "off")
	case s.NextRun != nil:
		parts = append(parts, "next "+schedTime(*s.NextRun, zone))
	}
	if r := s.LastRun; r != nil {
		parts = append(parts, "last "+oneLine(client.Printable(r.Status))+" "+schedTime(r.At, zone))
	}
	return strings.Join(parts, " · ")
}

// scheduleDetail is the line under the list about the chosen task:
// what is asked, and why the last run was not ok. Too long for a row.
func scheduleDetail(v *schedView, id string) string {
	s, ok := v.schedule(id)
	if !ok {
		return ""
	}
	text := "Asks: " + TitleFrom(s.Prompt, 160)
	if s.LastRun != nil && s.LastRun.Error != "" {
		text += " · Last run: " + oneLine(client.Printable(s.LastRun.Error))
	}
	return text
}

// schedKey is the keys of the list beyond Enter.
func (m *Model) schedKey(v *schedView, key string, id string) (tea.Cmd, bool) {
	if key == "n" {
		bot := v.bot
		if s, ok := v.schedule(id); ok && v.all {
			bot = s.Bot // in the list of all bots: a task for the chosen row's bot
		}
		if bot == "" {
			bot = m.botID
		}
		m.openSchedForm(&schedForm{bot: bot, enabled: true, keep: defaultKeep})
		return nil, true
	}
	if key == "a" {
		if v.bot == "" && v.all {
			return m.setNotify("No bot is open: these are the tasks of all bots.", noticeTime), true
		}
		return m.openSchedules(!v.all), true
	}
	s, ok := v.schedule(id)
	if !ok {
		return nil, false
	}
	switch key {
	case "h":
		return m.openScheduleRuns(s), true
	case " ":
		return m.schedAction(s, "switch", func(be Backend) error {
			_, err := be.UpdateSchedule(s.Bot, s.ID, map[string]any{"enabled": !s.Enabled})
			return err
		}), true
	case "r":
		return m.runSchedule(s), true
	case "d":
		m.openConfirm("Delete the task "+schedName(s)+"?", "The chats its runs made stay.", func() tea.Cmd {
			return m.schedAction(s, "delete", func(be Backend) error { return be.DeleteSchedule(s.Bot, s.ID) })
		})
		return nil, true
	case "o":
		return m.openScheduleResult(s), true
	}
	return nil, false
}

// schedName names a task in a question or a notice.
func schedName(s client.Schedule) string {
	return first(oneLine(client.Printable(s.Title)), TitleFrom(s.Prompt, 40), "without a prompt")
}

// schedAction changes a task and shows the list again with it chosen.
func (m *Model) schedAction(s client.Schedule, what string, work func(Backend) error) tea.Cmd {
	be := m.be
	return m.do(what, func() (func() tea.Cmd, error) {
		err := work(be)
		return func() tea.Cmd { return m.loadSchedules(s.ID) }, err
	})
}

// runSchedule is r: run the task now, outside its plan, and watch it
// until it is over.
func (m *Model) runSchedule(s client.Schedule) tea.Cmd {
	v, be := m.sched, m.be
	return m.do("run", func() (func() tea.Cmd, error) {
		_, err := be.RunSchedule(s.Bot, s.ID)
		if client.IsBusy(err) {
			return func() tea.Cmd {
				return m.setNotify(schedName(s)+" is already running or waiting for its turn.", noticeTime)
			}, nil
		}
		return func() tea.Cmd {
			v.watching[s.ID] = true
			return tea.Batch(m.loadSchedules(s.ID), m.setNotify("Started "+schedName(s)+". o opens its chat while it works.", noticeTime))
		}, err
	})
}

// watchRuns keeps asking while a run this client started is going.
func (m *Model) watchRuns(v *schedView) tea.Cmd {
	var cmds []tea.Cmd
	for id := range v.watching {
		s, ok := v.schedule(id)
		if ok && s.Running {
			continue
		}
		delete(v.watching, id)
		if ok {
			cmds = append(cmds, m.runFinished(s))
		}
	}
	if len(v.watching) > 0 && !v.polling {
		v.polling = true
		cmds = append(cmds, tea.Tick(schedPollEvery, func(time.Time) tea.Msg {
			return actionMsg{what: schedulesWork, then: func() tea.Cmd { return m.pollSchedules(v) }}
		}))
	}
	return tea.Batch(cmds...)
}

// pollSchedules asks again. With the list on screen it is drawn anew;
// behind another overlay, or closed, only the answer is looked at.
func (m *Model) pollSchedules(v *schedView) tea.Cmd {
	v.polling = false
	if m.sched != v || len(v.watching) == 0 {
		return nil
	}
	be := m.be
	sel := ""
	if m.schedOpen() {
		if list := m.pick.visible(); m.pick.sel < len(list) {
			sel = list[m.pick.sel].value
		}
	}
	return m.do(schedulesWork, func() (func() tea.Cmd, error) {
		list, err := fetchSchedules(be, v)
		if err != nil {
			return func() tea.Cmd { return m.watchRuns(v) }, nil // a lost request: ask again next time
		}
		return func() tea.Cmd {
			if m.schedOpen() {
				return m.showSchedules(v, list, sel)
			}
			v.list = list
			return m.watchRuns(v)
		}, nil
	})
}

// runFinished says how a run this client started went, and fetches
// the chat lists: the result is a new, unread chat.
func (m *Model) runFinished(s client.Schedule) tea.Cmd {
	note := schedName(s) + ": the run left no result."
	if r := s.LastRun; r != nil {
		switch {
		case r.Status == "ok" && m.schedOpen():
			note = schedName(s) + " is done. o opens the result."
		case r.Status == "ok":
			note = schedName(s) + " is done: its result is a new chat (Ctrl-K)."
		default:
			note = schedName(s) + " " + map[string]string{"failed": "failed", "timeout": "timed out", "skipped": "was skipped"}[r.Status] + ": " + first(oneLine(client.Printable(r.Error)), "the server gave no reason")
		}
	}
	return tea.Batch(m.setNotify(note, 2*noticeTime), m.refreshLists())
}

// openScheduleResult is o: the chat of the run in flight, to watch it
// work, else the one the last run made.
func (m *Model) openScheduleResult(s client.Schedule) tea.Cmd {
	chat := s.RunningChat
	if chat == "" && s.LastRun != nil {
		chat = s.LastRun.Chat
	}
	if chat == "" {
		return m.setNotify(schedName(s)+" has no result yet: r runs it now.", noticeTime)
	}
	m.closeOverlay()
	if _, known := m.botByID(s.Bot); !known {
		return m.setNotify("The bot of this task is not in the list (yet).", noticeTime)
	}
	return m.openChat(s.Bot, chat)
}

// ---- chats a task made ----

// rememberTitles keeps the tasks' titles: the line at the top of a
// chat a task made names the task.
func (m *Model) rememberTitles(list *client.ScheduleList) {
	if m.schedTitles == nil {
		m.schedTitles = map[string]string{}
	}
	for _, s := range list.Schedules {
		m.schedTitles[s.ID] = schedName(s)
	}
}

// setScheduleNote writes the quiet line at the top of a chat that a
// scheduled task made. The task's title is asked for once; a task
// that is gone leaves the line without a name.
func (m *Model) setScheduleNote() tea.Cmd {
	if m.scheduledBy == "" {
		return nil
	}
	if m.scheduledTitle != "" {
		// The chat's own info names the task as it was called when the
		// run started: no list is needed, and a deleted task has a name.
		m.tr.NoticeFirst(scheduledKey, "From the scheduled task "+m.scheduledTitle)
		return nil
	}
	title, known := m.schedTitles[m.scheduledBy]
	if known {
		m.tr.NoticeFirst(scheduledKey, "From the scheduled task "+title)
		return nil
	}
	m.tr.NoticeFirst(scheduledKey, "From a scheduled task")
	if m.schedAsked[m.botID] || !m.info.Supports(3) {
		return nil
	}
	if m.schedAsked == nil {
		m.schedAsked = map[string]bool{}
	}
	m.schedAsked[m.botID] = true
	be, bot, gen := m.be, m.botID, m.gen
	return m.do(schedulesWork, func() (func() tea.Cmd, error) {
		list, err := be.Schedules(bot)
		if err != nil {
			return nil, nil // the line stays without a name; not worth a message
		}
		return func() tea.Cmd {
			m.rememberTitles(list)
			if gen == m.gen && m.scheduledTitle == "" && m.schedTitles[m.scheduledBy] != "" {
				m.tr.NoticeFirst(scheduledKey, "From the scheduled task "+m.schedTitles[m.scheduledBy])
				m.refreshView(false)
			}
			return nil
		}, nil
	})
}

// clockMark marks a chat that a scheduled task made, in the lists.
func clockMark(c client.ChatInfo) string {
	if c.ScheduledBy != "" {
		return "◷ "
	}
	return ""
}

// botByID finds a bot of the list.
func (m *Model) botByID(id string) (client.BotSummary, bool) {
	for _, b := range m.bots {
		if b.ID == id {
			return b, true
		}
	}
	return client.BotSummary{}, false
}

// nameOfBot is a bot's name for a title.
func (m *Model) nameOfBot(id string) string {
	if b, ok := m.botByID(id); ok {
		return b.Name
	}
	return "this bot"
}
