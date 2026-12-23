package chats

import (
	"encoding/json"
	"testing"
)

// The lists hear of a run's start and end without asking.
func TestRunTellsTheLists(t *testing.T) {
	m, _, bot := setup(t)
	c, err := m.Create(bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	var running []bool // at each call, which comes with the chat locked
	m.OnChange = func(id string) {
		if id == bot.ID {
			running = append(running, c.running)
		}
	}
	sub, _ := c.Subscribe(0, "")
	defer sub.Unsubscribe()
	if _, err := c.Prompt(t.Context(), "hi", nil, false); err != nil {
		t.Fatal(err)
	}
	next(t, sub, "agent_settled")
	c.mu.Lock() // the end is told under the lock that sent the event
	defer c.mu.Unlock()
	if len(running) < 2 || !running[0] || running[len(running)-1] {
		t.Errorf("told while running: %v", running)
	}
}

// A user's command is shown to everybody who has the chat open.
func TestShellReachesTheOtherClients(t *testing.T) {
	m, sp, bot := setup(t)
	_, finish, done := startShell(t, m, sp, bot.ID)
	var c *Chat
	m.mu.Lock()
	for _, one := range m.chats {
		c = one
	}
	m.mu.Unlock()
	sub, _ := c.Subscribe(0, "")
	defer sub.Unsubscribe()
	finish()
	wantShell(t, done)
	var ev struct {
		ClientID string `json:"client_id"`
		Message  struct{ Role, Command, Output string }
	}
	if err := json.Unmarshal(next(t, sub, "user_shell").Data, &ev); err != nil {
		t.Fatal(err)
	}
	if ev.ClientID != "me" || ev.Message.Role != "bashExecution" || ev.Message.Command != "hold" || ev.Message.Output != "done" {
		t.Errorf("got %+v", ev)
	}
}
