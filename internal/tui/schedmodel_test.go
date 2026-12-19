package tui

import (
	"testing"
	"time"

	"github.com/snonux/assistants/internal/client"
)

// Tests of what 0.5.0 added to the scheduled tasks in the terminal:
// /tasks and its other names, the switch between this bot's tasks and
// all, the model of a task, and its past runs.

// tasks5 opens the driver on a server of level 5 with the two tasks.
func tasks5(t *testing.T) *driver {
	d := newDriver(t, 150)
	d.open()
	d.send(infoMsg{info: &client.Info{API: 5, Shares: true, Timezone: "Europe/Sofia"}})
	own := morningNews()
	own.Model = "mac-studio-sim/gemma4-31b"
	d.be.schedules = []client.Schedule{own, {ID: "s2", Bot: "b2", BotName: "Grace", Prompt: "Tidy up", Summary: "Every 6 hours", Enabled: true}}
	return d
}

func TestTasksCommandAndItsOtherNames(t *testing.T) {
	d := tasks5(t)
	for _, cmd := range []string{"/tasks", "/scheduled", "/cron", "/schedules"} {
		d.command(cmd)
		d.wantView("Scheduled tasks of Ada", "Morning news")
		d.wantNotView("Tidy up")
		d.key("esc")
	}
	d.command("/tasks all")
	d.wantView("Scheduled tasks of all bots", "Grace / Tidy up")
	d.key("esc")
	d.command("/cron nonsense")
	d.wantView("usage: /cron [all]")
	if d.be.called("prompt") {
		t.Errorf("a tasks command went to the bot: %v", d.be.calls)
	}
	found := false
	for _, c := range localCommands {
		found = found || c.label == "/tasks"
	}
	if !found {
		t.Error("/tasks is not in the completion")
	}
}

// a switches between the open bot's tasks and those of all bots.
func TestTasksScopeSwitch(t *testing.T) {
	d := tasks5(t)
	d.command("/tasks")
	d.wantView("a all bots/this bot")
	d.key("a")
	d.wantView("Scheduled tasks of all bots", "Grace / Tidy up")
	d.key("a")
	d.wantView("Scheduled tasks of Ada")
	d.wantNotView("Tidy up")
}

// The list names a model only where a task has its own; the form's
// Model row offers the bot's default first and saves a choice at once.
func TestTaskModelInListAndForm(t *testing.T) {
	d := tasks5(t)
	d.command("/tasks all")
	d.wantView("Daily at 07:30 · model mac-studio-sim/gemma4-31b")
	d.wantNotView("Every 6 hours · model")
	d.key("enter")
	d.wantView("Model", "gemma4 31B (sim) · simulated Mac · mac-studio-sim/gemma4-31b")
	for range 3 {
		d.key("down")
	}
	d.key("enter") // Model
	d.wantView("Model of the task Morning news", "Bot's default (currently gemma4 31B)", "no key for other")
	for d.m.pick.sel > 0 {
		d.key("up")
	}
	d.key("enter") // the bot's default
	last := d.be.schedUpdates[len(d.be.schedUpdates)-1]
	if got, has := last["model"]; !has || got != "" || len(last) != 1 {
		t.Fatalf("back to the default sent %v", last)
	}
	d.wantView("Bot's default (currently gemma4 31B): whatever the bot has when the task runs", "Saved.")
	d.key("enter") // Model again: pick the model of the first row after the default
	d.key("down")
	d.key("enter")
	if got := d.be.schedUpdates[len(d.be.schedUpdates)-1]["model"]; got != "ollama-cloud/gemma4:31b-cloud" {
		t.Errorf("a model picked sent %v", got)
	}
}

// A new task takes the model chosen in its form, and none when the
// row was left at the bot's default.
func TestNewTaskModel(t *testing.T) {
	d := tasks5(t)
	d.command("/tasks")
	d.key("n")
	d.wantView("Bot's default (currently gemma4 31B)")
	f := &schedForm{bot: "b1", prompt: "p", rule: "daily 07:30", keep: 30, enabled: true, model: "mac-studio-sim/gemma4-31b"}
	d.run(d.m.createSchedule(f))
	f.model = ""
	d.run(d.m.createSchedule(f))
	if len(d.be.schedMade) != 2 || d.be.schedMade[0].Model != "mac-studio-sim/gemma4-31b" || d.be.schedMade[1].Model != "" {
		t.Errorf("made: %+v", d.be.schedMade)
	}
}

// On a server before level 5 the Model row says why there is nothing
// to choose, nothing is sent, and the past runs are not asked for.
func TestTaskModelAndRunsNeedLevel5(t *testing.T) {
	d := tasks5(t)
	d.send(infoMsg{info: &client.Info{API: 4, Timezone: "Europe/Sofia"}})
	d.command("/tasks")
	d.key("h")
	d.wantView("This server keeps only the last run of a task")
	d.key("enter")
	d.wantView("this server is too old to choose one for a task")
	for range 3 {
		d.key("down")
	}
	d.key("enter")
	d.wantView("The server is too old to choose a model for a task")
	if len(d.be.schedUpdates) != 0 || d.be.called("schedule runs") {
		t.Errorf("an old server was asked: %v %v", d.be.schedUpdates, d.be.calls)
	}
}

func TestTaskPastRuns(t *testing.T) {
	d := tasks5(t)
	at := time.Date(2026, 12, 19, 5, 30, 2, 0, time.UTC)
	end := at.Add(41 * time.Second)
	d.be.schedRuns = []client.ScheduleRun{
		{At: at, Finished: &end, Status: "ok", Model: "ollama-cloud/gemma4:31b-cloud", Chat: "c2"},
		{At: at.Add(-24 * time.Hour), Status: "failed", Model: "gone/model", Error: "The model gone/model this task is set to cannot be used."},
		{At: at.Add(-48 * time.Hour), Status: "ok", ChatDeleted: true},
	}
	d.command("/tasks")
	d.key("h")
	d.wantView("Past runs of Morning news · times in Europe/Sofia", "Sat 19 Dec 07:30", "worked · gemma4 31B · 41s",
		"failed · model · no chat", "worked · chat deleted")
	d.key("down")
	d.wantView("The model gone/model this task is set to cannot be used.")
	d.key("enter")
	d.wantView("This run made no chat.")
	d.key("down")
	d.key("enter")
	d.wantView("The chat of this run was deleted.")
	d.key("esc") // back to the tasks, not to the chat
	d.wantView("Scheduled tasks of Ada")
	d.key("h")
	d.key("enter") // the newest run: its chat
	if d.m.chatID != "c2" || d.m.mode != modeChat {
		t.Errorf("Enter opens the chat of the run: chat %q mode %v", d.m.chatID, d.m.mode)
	}
}
