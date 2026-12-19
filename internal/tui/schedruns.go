package tui

import (
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/snonux/assistants/internal/client"
)

// The past runs of a scheduled task (h in /tasks): what the server
// remembers of them, newest first, each with when, how it went, the
// model and how long it took. Enter opens the chat a run made. It
// needs API level 5; an older server keeps the last run only, which
// the list of tasks shows.

const (
	textRunsHint  = "Enter opens the chat of the run · Esc back to the tasks"
	textRunsEmpty = "This task has not run yet. · Esc back to the tasks"
	textRunsOld   = "This server keeps only the last run of a task, shown in the list (past runs need assistants 0.5.0 or newer)."
)

// openScheduleRuns fetches the runs of a task and lists them.
func (m *Model) openScheduleRuns(s client.Schedule) tea.Cmd {
	if m.info != nil && !m.info.Supports(5) {
		return m.setNotify(textRunsOld, 2*noticeTime)
	}
	be := m.be
	return m.do("past runs", func() (func() tea.Cmd, error) {
		runs, err := be.ScheduleRuns(s.Bot, s.ID)
		return func() tea.Cmd { m.showScheduleRuns(s, runs); return nil }, err
	})
}

// showScheduleRuns draws the list of runs. A row's value is the chat
// of the run; a run without one (not started, or its chat deleted)
// says so when it is picked.
func (m *Model) showScheduleRuns(s client.Schedule, runs []client.ScheduleRun) {
	zone := time.UTC
	if m.sched != nil && m.sched.list != nil {
		zone = m.sched.list.Zone()
	}
	p := &picker{title: "Past runs of " + schedName(s) + " · times in " + m.schedZone(), hint: textRunsHint}
	errs := map[string]string{}
	for i, r := range runs {
		key := itoa(i)
		errs[key] = oneLine(client.Printable(r.Error))
		p.items = append(p.items, pickItem{label: schedTime(r.At, zone), desc: m.runDesc(r), value: key})
	}
	if len(runs) == 0 {
		p.hint = textRunsEmpty
	}
	// The failure sentence is too long for a row: it is read whole under the list.
	p.detail = func(it pickItem) string { return errs[it.value] }
	p.onPick = func(it pickItem) tea.Cmd {
		for i, r := range runs {
			if itoa(i) == it.value {
				return m.openRunChat(s, r)
			}
		}
		return nil
	}
	p.onEsc = func() tea.Cmd { return m.loadSchedules(s.ID) }
	m.openPicker(p)
}

// runDesc is a run in a row: how it went, the model, how long it took,
// and whether it left a chat.
func (m *Model) runDesc(r client.ScheduleRun) string {
	status := map[string]string{"ok": "worked", "failed": "failed", "timeout": "timed out", "skipped": "skipped"}[r.Status]
	parts := []string{first(status, oneLine(client.Printable(r.Status)))}
	if r.Model != "" {
		parts = append(parts, m.nameOf(oneLine(client.Printable(r.Model))))
	}
	if took := r.Took(); took != "" {
		parts = append(parts, took)
	}
	switch {
	case r.ChatDeleted:
		parts = append(parts, "chat deleted")
	case r.Chat == "":
		parts = append(parts, "no chat")
	}
	return strings.Join(parts, " · ")
}

// openRunChat is Enter on a run: the chat it made, if it is there.
func (m *Model) openRunChat(s client.Schedule, r client.ScheduleRun) tea.Cmd {
	switch {
	case r.ChatDeleted:
		return m.setNotify("The chat of this run was deleted.", noticeTime)
	case r.Chat == "":
		return m.setNotify("This run made no chat.", noticeTime)
	}
	if _, known := m.botByID(s.Bot); !known {
		return m.setNotify("The bot of this task is not in the list (yet).", noticeTime)
	}
	m.closeOverlay()
	return m.openChat(s.Bot, r.Chat)
}
