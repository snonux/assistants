package tui

import (
	"testing"

	"git.buetow.org/assistants/internal/client"
)

func tasks7(t *testing.T) *driver {
	d := newDriver(t, 150)
	d.open()
	d.send(infoMsg{info: &client.Info{API: 7, Shares: true, Timezone: "Europe/Sofia"}})
	own := morningNews()
	own.Thinking = "off"
	d.be.schedules = []client.Schedule{own, {ID: "s2", Bot: "b2", BotName: "Grace", Prompt: "Tidy up", Summary: "Every 6 hours", Enabled: true}}
	return d
}

// The list names a thinking level only where a task has its own; the
// form's Thinking row offers the bot's default first and saves a choice
// at once. "off" is shown, because it is a level.
func TestTaskThinkingInListAndForm(t *testing.T) {
	d := tasks7(t)
	d.command("/tasks all")
	d.wantView("Daily at 07:30 · thinking off")
	d.wantNotView("Every 6 hours · thinking")
	d.key("enter")
	d.wantView("Thinking", "Off (fastest)")
	for range 4 {
		d.key("down")
	}
	d.key("enter") // Thinking
	d.wantView("Thinking of the task Morning news", "Bot's default")
	for d.m.pick.sel > 0 {
		d.key("up")
	}
	d.key("enter") // the bot's default
	last := d.be.schedUpdates[len(d.be.schedUpdates)-1]
	if got, has := last["thinking"]; !has || got != "" || len(last) != 1 {
		t.Fatalf("back to the default sent %v", last)
	}
	d.wantView("Saved.")
	d.key("enter") // Thinking again: pick off
	d.key("down")
	d.key("enter")
	if got := d.be.schedUpdates[len(d.be.schedUpdates)-1]["thinking"]; got != "off" {
		t.Errorf("off picked sent %v", got)
	}
}

func TestNewTaskThinking(t *testing.T) {
	d := tasks7(t)
	d.command("/tasks")
	d.key("n")
	d.wantView("Bot's default")
	f := &schedForm{bot: "b1", prompt: "p", rule: "daily 07:30", keep: 30, enabled: true, thinking: "off"}
	d.run(d.m.createSchedule(f))
	f.thinking = ""
	d.run(d.m.createSchedule(f))
	if len(d.be.schedMade) != 2 || d.be.schedMade[0].Thinking != "off" || d.be.schedMade[1].Thinking != "" {
		t.Errorf("made: %+v", d.be.schedMade)
	}
}

func TestTaskThinkingNeedsLevel7(t *testing.T) {
	d := tasks7(t)
	d.send(infoMsg{info: &client.Info{API: 6, Timezone: "Europe/Sofia"}})
	d.command("/tasks")
	d.key("enter")
	d.wantView("this server is too old to choose a thinking level for a task")
	for range 4 {
		d.key("down")
	}
	d.key("enter")
	d.wantView("The server is too old to choose a thinking level for a task")
	f := &schedForm{id: "s1", bot: "b1", thinking: "off"}
	d.run(d.m.schedSet(f, "thinking", "low", func() {}))
	if len(d.be.schedUpdates) != 0 {
		t.Errorf("an old server was asked: %v", d.be.schedUpdates)
	}
}

func TestTaskThinkingNeedsKnownServerLevel(t *testing.T) {
	d := tasks7(t)
	d.m.info = nil
	d.command("/tasks")
	d.key("enter")
	for range 4 {
		d.key("down")
	}
	d.key("enter")
	d.wantNotView("Thinking of the task")
	d.wantView("The server's API level must be known")
	f := &schedForm{bot: "b1", prompt: "p", rule: "daily 07:30", keep: 30, enabled: true, thinking: "off"}
	d.run(d.m.createSchedule(f))
	if len(d.be.schedMade) != 0 || len(d.be.schedUpdates) != 0 {
		t.Fatal("sent a thinking override before the server's API level was known")
	}
	f.thinking = ""
	d.run(d.m.createSchedule(f))
	if len(d.be.schedMade) != 1 {
		t.Fatal("a task using its bot's level should still be creatable")
	}
}

func TestTaskResearchToggle(t *testing.T) {
	d := tasks7(t)
	d.command("/tasks")
	d.key("enter")
	d.wantView("Deep research")
	for range 5 {
		d.key("down")
	}
	d.key("enter")
	if got := d.be.schedUpdates[0]; len(got) != 1 || got["prompt"] != "/deepresearch "+morningNews().Prompt {
		t.Fatal(got)
	}
	d.key("enter")
	if got := d.be.schedUpdates[1]; len(got) != 1 || got["prompt"] != morningNews().Prompt {
		t.Fatal(got)
	}
}
