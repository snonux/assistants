package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/bots"
)

// A schedule's thinking level is one of the supported levels, or none.
// Absent is the bot's; "off" is stored as an override.
func TestScheduleThinkingIsChecked(t *testing.T) {
	e := newEnv(t)
	b := e.bot("News")
	base := "/api/bots/" + b.ID + "/schedules"
	rule := map[string]any{"kind": "daily", "time": "07:30"}
	var fault struct{ Error, Code string }
	if code := e.do("POST", base, map[string]any{"prompt": "x", "rule": rule, "thinking": "enormous"}, &fault); code != 400 || fault.Code != "bad_request" || !strings.Contains(fault.Error, "thinking level") {
		t.Errorf("unknown level: %d %+v", code, fault)
	}
	var made struct{ ID, Thinking, Title string }
	if code := e.do("POST", base, map[string]any{"prompt": "x", "rule": rule, "thinking": "off"}, &made); code != 201 || made.Thinking != "off" {
		t.Fatalf("create with off: %d %+v", code, made)
	}
	if code := e.do("PUT", base+"/"+made.ID, map[string]any{"thinking": "max"}, &fault); code != 400 {
		t.Errorf("an unknown level on an edit: %d", code)
	}
	if code := e.do("PUT", base+"/"+made.ID, map[string]any{"title": "T", "thinking": "off"}, &made); code != 200 || made.Title != "T" || made.Thinking != "off" {
		t.Errorf("the stored level sent back: %d %+v", code, made)
	}
	var raw map[string]any
	if code := e.do("PUT", base+"/"+made.ID, map[string]any{"thinking": ""}, &raw); code != 200 {
		t.Fatalf("back to the default: %d", code)
	}
	if _, has := raw["thinking"]; has {
		t.Errorf("a schedule on the default names a thinking level: %v", raw["thinking"])
	}
	if code := e.do("POST", base, map[string]any{"prompt": "y", "rule": rule}, &raw); code != 201 {
		t.Fatalf("create without thinking: %d", code)
	}
	if _, has := raw["thinking"]; has {
		t.Errorf("a new schedule on the default names a thinking level: %v", raw["thinking"])
	}
}

// What the scheduler has the server do: a run starts its chat with the
// schedule's thinking level, or with the bot's as it is when the run
// starts. "off" stays "off" even when the bot thinks.
func TestScheduledRunThinking(t *testing.T) {
	e := newEnv(t)
	b := e.bot("News")
	if _, err := e.server.Bots.Update(b.ID, func(p *bots.Bot) { p.Thinking = "high" }); err != nil {
		t.Fatal(err)
	}
	deps := e.server.ScheduleDeps(nil)
	thinking := func(name, own string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = deps.Run(ctx, b.ID, name, "hello", "", own, func(string) {})
		select {
		case sp := <-e.spawns:
			return sp.Thinking
		case <-time.After(2 * time.Second):
			t.Fatal("no spawn")
			return ""
		}
	}
	if got := thinking("Default", ""); got != "high" {
		t.Errorf("without a level of its own: %q", got)
	}
	if got := thinking("Off", "off"); got != "off" {
		t.Errorf("with off: %q", got)
	}
	if got := thinking("Low", "low"); got != "low" {
		t.Errorf("with its own level: %q", got)
	}
}
