//go:build e2e

package e2e

import (
	"strings"
	"testing"
	"time"
)

// otherModel is a model of the server that is not the bots' own: one
// with a key, not simulated (those are slow on purpose) and served by
// the same provider, so that the check costs what a chat costs.
func otherModel(t *testing.T) string {
	t.Helper()
	var out struct {
		Models []struct {
			ID, Provider         string
			Available, Simulated bool
		}
	}
	call(t, "GET", "/api/models", nil, &out)
	provider, _, _ := strings.Cut(model, "/")
	for _, m := range out.Models {
		if m.Available && !m.Simulated && m.ID != model && strings.HasPrefix(m.ID, provider+"/") {
			return m.ID
		}
	}
	t.Skip("the server has no second model of " + provider)
	return ""
}

// A schedule with a model of its own answers with that model, not the
// bot's; its history has the run, with the model and the chat; and a
// model the server does not have is refused in a sentence.
func TestScheduleWithItsOwnModel(t *testing.T) {
	c := connect(t)
	if info, err := c.Info(); err != nil || !info.Supports(5) {
		t.Skip("needs API level 5")
	}
	bot := newBot(t, c, "schedule model", false)
	second := otherModel(t)
	base := "/api/bots/" + bot.ID + "/schedules"
	rule := map[string]any{"kind": "once", "at": time.Now().Add(4 * time.Second).Format(time.RFC3339)}
	var fault struct{ Error string }
	if code, _ := call(t, "POST", base, map[string]any{"prompt": "x", "rule": rule, "model": "ollama-cloud/no-such-model"}, &fault); code != 400 ||
		!strings.Contains(fault.Error, "The server has no model ollama-cloud/no-such-model.") {
		t.Errorf("an unknown model: %d %q", code, fault.Error)
	}
	var made struct{ ID, Model string }
	if code, body := call(t, "POST", base, map[string]any{"title": "Ping", "prompt": "Reply with exactly: pong", "rule": rule, "model": second}, &made); code != 201 || made.Model != second {
		t.Fatalf("create: %d %s", code, body)
	}
	type run struct {
		Status, Chat, Model, Error string
		Finished                   *time.Time
	}
	var runs struct{ Runs []run }
	for deadline := time.Now().Add(3 * time.Minute); len(runs.Runs) == 0; time.Sleep(2 * time.Second) {
		if time.Now().After(deadline) {
			t.Fatal("the schedule did not run")
		}
		call(t, "GET", base+"/"+made.ID+"/runs", nil, &runs)
	}
	got := runs.Runs[0]
	if got.Status != "ok" || got.Chat == "" || got.Model != second || got.Finished == nil {
		t.Fatalf("the run: %+v", got)
	}
	var chat struct{ Model string }
	call(t, "GET", "/api/bots/"+bot.ID+"/chats/"+got.Chat, nil, &chat)
	if chat.Model != second {
		t.Errorf("the run's chat answered with %q, want the schedule's %q (the bot has %q)", chat.Model, second, model)
	}
	if code, _ := call(t, "DELETE", base+"/"+made.ID, nil, nil); code != 200 {
		t.Errorf("delete: %d", code)
	}
}
