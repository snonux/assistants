package chats

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/sessions"
)

// Wait follows a run without being a subscriber.
func TestWait(t *testing.T) {
	m, _, bot := setup(t)
	c, _ := m.Create(bot.ID)
	if err := c.Wait(context.Background()); err != nil {
		t.Fatalf("an idle chat: %v", err)
	}
	if _, err := c.Prompt(context.Background(), "hold", nil, false); err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := c.Wait(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a run in flight: %v", err)
	}
	if n := len(c.subs); n != 0 {
		t.Fatalf("Wait left %d subscribers: dialogs would wait for them", n)
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait(context.Background()) }()
	if _, err := c.Prompt(context.Background(), "release", nil, false); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("after the run settled: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Wait did not return when the run settled")
	}
}

func TestWaitSeesADeadProcess(t *testing.T) {
	m, _, bot := setup(t)
	c, _ := m.Create(bot.ID)
	if _, err := c.Prompt(context.Background(), "die", nil, false); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := c.Wait(ctx); err == nil || !strings.Contains(err.Error(), "stopped unexpectedly") {
		t.Errorf("err = %v", err)
	}
}

// A run that takes too long is stopped, and the chat's id is known.
func TestRunOnceStopsAtTheDeadline(t *testing.T) {
	m, sp, bot := setup(t)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	var early string
	id, err := m.RunOnce(ctx, bot.ID, "Morning news", "hold", "", "", func(chat string) { early = chat })
	if !errors.Is(err, context.DeadlineExceeded) || id == "" || early != id {
		t.Fatalf("id %q, err %v", id, err)
	}
	c, _ := m.Open(bot.ID, id)
	if running, _ := c.Running(); running {
		t.Error("the run was not stopped")
	}
	if pending := m.Pending(bot.ID, nil); len(pending) != 1 || pending[0].Name != "Morning news" {
		t.Errorf("the chat is not listed under the run's name: %+v", pending)
	}
	_ = sp.procs[0].Close()
	<-sp.procs[0].exited
	if !slices.Contains(sp.procs[0].seen, "abort") {
		t.Errorf("no abort reached pi: %v", sp.procs[0].seen)
	}
}

func TestAnswerError(t *testing.T) {
	entry := func(msg string) sessions.Entry {
		return sessions.Entry{Type: "message", Message: json.RawMessage(msg)}
	}
	user := entry(`{"role":"user","content":"hi"}`)
	good := entry(`{"role":"assistant","stopReason":"stop","content":[]}`)
	bad := entry(`{"role":"assistant","stopReason":"error","errorMessage":"429: {\"message\":\"the daily LLM budget of this server is used up\"}"}`)
	for name, c := range map[string]struct {
		entries []sessions.Entry
		want    string
	}{
		"answered":        {[]sessions.Entry{user, good}, ""},
		"no answer":       {[]sessions.Entry{user}, "the assistant gave no answer"},
		"failed":          {[]sessions.Entry{user, bad}, "The daily LLM budget of this server is used up."},
		"spend cap":       {[]sessions.Entry{user, entry(`{"role":"assistant","stopReason":"error","errorMessage":"429: {\"message\":\"the daily spending limit of this server is reached: models that are billed per request answer again tomorrow\"}"}`)}, "The daily spending limit of this server is reached: models that are billed per request answer again tomorrow."},
		"failed, retried": {[]sessions.Entry{user, bad, good}, ""},
	} {
		err := AnswerError(&sessions.Session{Entries: c.entries})
		if (c.want == "") != (err == nil) || (err != nil && err.Error() != c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}

// A bot gets the picture tool only when its profile allows it and the
// server can make pictures.
func TestSpawnCarriesTheImageSwitch(t *testing.T) {
	m, _, bot := setup(t)
	m.ResearchSources = 6
	for _, c := range []struct{ profile, server, want bool }{
		{false, false, false}, {true, false, false}, {false, true, false}, {true, true, true},
	} {
		bot.Images, m.Images = c.profile, c.server
		if sp := m.profileSpawn(bot); sp.Images != c.want || sp.ResearchSources != 6 {
			t.Errorf("profile %v, server %v: %+v", c.profile, c.server, sp)
		}
	}
}

// A run without a model of its own starts with the model the bot's
// profile names when it runs, not one from an earlier day; a run with
// one starts with that.
func TestRunOnceModel(t *testing.T) {
	m, sp, bot := setup(t)
	if _, err := m.bots.Update(bot.ID, func(b *bots.Bot) { b.Model = "local/changed-since" }); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, _ = m.RunOnce(ctx, bot.ID, "Default", "hold", "", "", nil)
	ctx2, cancel2 := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel2()
	_, _ = m.RunOnce(ctx2, bot.ID, "Own", "hold", "local/own", "", nil)
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if len(sp.spawns) != 2 || sp.spawns[0].Model != "local/changed-since" || sp.spawns[1].Model != "local/own" {
		t.Fatalf("spawned with: %+v", sp.spawns)
	}
}

// A run without a thinking level of its own starts with the level the
// bot's profile names when it runs; a run with one starts with that.
// "off" is a level, not the absence of one.
func TestRunOnceThinking(t *testing.T) {
	m, sp, bot := setup(t)
	if _, err := m.bots.Update(bot.ID, func(b *bots.Bot) { b.Thinking = "high" }); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, _ = m.RunOnce(ctx, bot.ID, "Default", "hold", "", "", nil)
	ctx2, cancel2 := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel2()
	_, _ = m.RunOnce(ctx2, bot.ID, "Off", "hold", "", "off", nil)
	ctx3, cancel3 := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel3()
	_, _ = m.RunOnce(ctx3, bot.ID, "Low", "hold", "", "low", nil)
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if len(sp.spawns) != 3 || sp.spawns[0].Thinking != "high" || sp.spawns[1].Thinking != "off" || sp.spawns[2].Thinking != "low" {
		t.Fatalf("spawned with: %+v", sp.spawns)
	}
}

func TestRunOncePresetsApplyBeforeMadeCallback(t *testing.T) {
	m, sp, bot := setup(t)
	if _, err := m.bots.Update(bot.ID, func(b *bots.Bot) { b.Thinking = "high" }); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	_, _ = m.RunOnce(ctx, bot.ID, "Morning news", "hello", "local/scheduled", "off", func(id string) {
		c, err := m.Open(bot.ID, id)
		if err != nil {
			t.Fatal(err)
		}
		if c.presetName != "Morning news" || !c.Unattended() {
			t.Error("the published chat did not have its scheduled name and unattended state")
		}
		if _, err := c.ensure(ctx); err != nil {
			t.Fatal(err)
		}
	})
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if len(sp.spawns) != 1 {
		t.Fatalf("started %d processes, want one", len(sp.spawns))
	}
	if sp.spawns[0].Model != "local/scheduled" || sp.spawns[0].Thinking != "off" {
		t.Fatalf("started with model %q and thinking %q", sp.spawns[0].Model, sp.spawns[0].Thinking)
	}
}
