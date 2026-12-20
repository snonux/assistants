package api

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/bots"
)

// twoModels gives the server a second model and one without a key.
func (e *env) twoModels() {
	e.t.Helper()
	dir := filepath.Join(e.config, "pi")
	_ = os.MkdirAll(dir, 0o755)
	cfg := `{"providers":{
	 "ollama-cloud":{"models":[{"id":"first","name":"First","input":["text"]},{"id":"second","name":"Second","input":["text"]}]},
	 "openrouter":{"models":[{"id":"paid","name":"Paid","input":["text"]}]}}}`
	if err := os.WriteFile(filepath.Join(dir, "models.json"), []byte(cfg), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

// A schedule's model is one of the server's models, or none.
func TestScheduleModelIsChecked(t *testing.T) {
	e := newEnv(t)
	e.twoModels()
	b := e.bot("News")
	base := "/api/bots/" + b.ID + "/schedules"
	rule := map[string]any{"kind": "daily", "time": "07:30"}
	var fault struct{ Error, Code string }
	for name, c := range map[string]struct{ model, says string }{
		"unknown": {"ollama-cloud/third", "The server has no model ollama-cloud/third."},
		"no key":  {"openrouter/paid", "The server has no API key for openrouter."},
	} {
		code := e.do("POST", base, map[string]any{"prompt": "x", "rule": rule, "model": c.model}, &fault)
		if code != 400 || fault.Code != "bad_request" || !strings.HasPrefix(fault.Error, c.says) || !strings.HasSuffix(fault.Error, "bot's default.") {
			t.Errorf("%s: %d %+v", name, code, fault)
		}
	}
	var made struct{ ID, Model, Title string }
	if code := e.do("POST", base, map[string]any{"prompt": "x", "rule": rule, "model": "ollama-cloud/second"}, &made); code != 201 || made.Model != "ollama-cloud/second" {
		t.Fatalf("create: %d %+v", code, made)
	}
	if code := e.do("PUT", base+"/"+made.ID, map[string]any{"model": "ollama-cloud/third"}, &fault); code != 400 {
		t.Errorf("an unknown model on an edit: %d", code)
	}
	// The model leaves the server. The task can still be edited by a
	// client that sends the whole form back, and be put on the default.
	_ = os.Remove(filepath.Join(e.config, "pi", "models.json"))
	if code := e.do("PUT", base+"/"+made.ID, map[string]any{"title": "T", "model": "ollama-cloud/second"}, &made); code != 200 || made.Title != "T" {
		t.Errorf("the stored model sent back: %d %+v", code, made)
	}
	var raw map[string]any
	if code := e.do("PUT", base+"/"+made.ID, map[string]any{"model": ""}, &raw); code != 200 {
		t.Fatalf("back to the default: %d", code)
	}
	if _, has := raw["model"]; has {
		t.Errorf("a schedule on the default names a model: %v", raw["model"])
	}
}

// What the scheduler has the server do: a run starts its chat with the
// schedule's model, or with the bot's as it is when the run starts, and
// a model that left the server is said to be gone.
func TestScheduledRunModel(t *testing.T) {
	e := newEnv(t)
	e.twoModels()
	b := e.bot("News")
	deps := e.server.ScheduleDeps(nil)
	model := func(name, own string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var id string
		_, _ = deps.Run(ctx, b.ID, name, "hello", own, "", func(chat string) { id = chat })
		c, err := e.server.Chats.Open(b.ID, id)
		if err != nil {
			t.Fatal(err)
		}
		sub, snap := c.Subscribe(0, "")
		sub.Unsubscribe()
		return snap.Model
	}
	// The bot is given another model after its tasks were made.
	if _, err := e.server.Bots.Update(b.ID, func(p *bots.Bot) { p.Model = "ollama-cloud/first" }); err != nil {
		t.Fatal(err)
	}
	if got := model("Default", ""); got != "ollama-cloud/first" {
		t.Errorf("without a model of its own: %q", got)
	}
	if got := model("Own", "ollama-cloud/second"); got != "ollama-cloud/second" {
		t.Errorf("with its own model: %q", got)
	}
	if got := deps.BotModel(b.ID); got != "ollama-cloud/first" {
		t.Errorf("BotModel = %q", got)
	}
	if deps.Model("ollama-cloud/second") != "" || deps.Model("ollama-cloud/gone") == "" || deps.Model("openrouter/paid") == "" {
		t.Error("Model: want second usable, gone and paid not")
	}
}

// The history of a schedule: newest first, and a run whose chat is not
// there any more says so instead of naming it.
func TestScheduleRuns(t *testing.T) {
	e := newEnv(t)
	b := e.bot("News")
	base := "/api/bots/" + b.ID + "/schedules"
	var made struct{ ID string }
	e.do("POST", base, map[string]any{"prompt": "hello", "rule": map[string]any{"kind": "hours", "hours": 1}}, &made)
	var out struct {
		Runs []struct {
			Status, Chat, Model, Error string
			ChatDeleted                bool `json:"chat_deleted"`
			At                         time.Time
			Finished                   *time.Time
		}
		Max int
	}
	if code := e.do("GET", base+"/"+made.ID+"/runs", nil, &out); code != 200 || len(out.Runs) != 0 || out.Max != 50 {
		t.Fatalf("before a run: %d %+v", code, out)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.server.Schedules.Start(ctx, time.Hour)
	e.do("POST", base+"/"+made.ID+"/run", nil, nil)
	deadline := time.Now().Add(5 * time.Second)
	for len(out.Runs) == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		e.do("GET", base+"/"+made.ID+"/runs", nil, &out)
	}
	// The fake pi writes no session file: the run failed for want of an
	// answer, and its chat cannot be opened.
	if len(out.Runs) != 1 || out.Runs[0].Status != "failed" || out.Runs[0].Chat != "" || !out.Runs[0].ChatDeleted ||
		out.Runs[0].Model != b.Model || out.Runs[0].Finished == nil || out.Runs[0].Error == "" {
		t.Fatalf("after a run: %+v", out.Runs)
	}
	var fault struct{ Code string }
	if code := e.do("GET", base+"/nope/runs", nil, &fault); code != 404 || fault.Code != "not_found" {
		t.Errorf("unknown schedule: %d %+v", code, fault)
	}
}
