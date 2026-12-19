package schedules

import (
	"os"
	"strings"
	"testing"
	"time"
)

// A schedule's own model is stored, handed to the run and can be taken
// away again; without one the run is told nothing, which leaves the
// choice to the bot's profile at that moment.
func TestModelOfARun(t *testing.T) {
	w := newWorld(t)
	w.botModel = "local/first"
	c := daily("news", "07:30")
	c.Model = ptr(" local/second ")
	sch := w.create(c)
	if sch.Model != "local/second" {
		t.Fatalf("stored model %q", sch.Model)
	}
	w.open() // it is on disk
	w.pass(2 * time.Hour)
	if _, err := w.s.Update("bot-1", sch.ID, Change{Title: ptr("News")}); err != nil {
		t.Fatal(err)
	}
	if got := w.get(sch.ID); got.Model != "local/second" || got.LastRun.Model != "local/second" || got.LastRun.Finished == nil {
		t.Errorf("an edit of the title: %+v %+v", got, got.LastRun)
	}
	if _, err := w.s.Update("bot-1", sch.ID, Change{Model: ptr("")}); err != nil {
		t.Fatal(err)
	}
	w.botModel = "local/third" // the bot was given another model meanwhile
	w.pass(24 * time.Hour)
	if len(w.models) != 2 || w.models[0] != "local/second" || w.models[1] != "" {
		t.Fatalf("models of the runs: %q", w.models)
	}
	if got := w.get(sch.ID); got.Model != "" || got.LastRun.Model != "local/third" {
		t.Errorf("back at the default: %+v %+v", got, got.LastRun)
	}
}

// A model that has gone fails the run with a sentence, without a chat,
// and three such runs switch the schedule off.
func TestRunWithAModelThatIsGone(t *testing.T) {
	w := newWorld(t)
	c := daily("news", "07:30")
	c.Model = ptr("local/second")
	sch := w.create(c)
	w.gone = map[string]string{"local/second": "The server has no model local/second."}
	w.pass(2 * time.Hour)
	got := w.get(sch.ID)
	if len(w.runs) != 0 || got.LastRun == nil || got.LastRun.Status != Failed || got.LastRun.Chat != "" || got.Failures != 1 ||
		!strings.Contains(got.LastRun.Error, "local/second") || !strings.Contains(got.LastRun.Error, "bot's default") {
		t.Fatalf("after the run: %q %+v %+v", w.runs, got, got.LastRun)
	}
	w.pass(24 * time.Hour)
	w.pass(24 * time.Hour)
	if got = w.get(sch.ID); got.Enabled || got.DisabledBy != "failures" || len(w.runs) != 0 {
		t.Errorf("after three: %+v", got)
	}
	// The model is back: switched on again, it runs.
	w.gone = nil
	if _, err := w.s.Update("bot-1", sch.ID, Change{Enabled: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	w.pass(24 * time.Hour)
	if got = w.get(sch.ID); len(w.runs) != 1 || got.LastRun.Status != OK || got.Failures != 0 {
		t.Errorf("with the model back: %q %+v", w.runs, got.LastRun)
	}
}

// The history holds every run, newest first, and is bounded.
func TestRunHistory(t *testing.T) {
	w := newWorld(t)
	sch := w.create(Change{Prompt: ptr("tick"), Rule: &Rule{Kind: Hours, Hours: 1}})
	if runs, err := w.s.Runs("bot-1", sch.ID); err != nil || len(runs) != 0 {
		t.Fatalf("before a run: %v %v", runs, err)
	}
	w.pass(time.Hour)
	w.budget = "the daily cap is reached"
	w.pass(time.Hour)
	w.budget = ""
	runs, _ := w.s.Runs("bot-1", sch.ID)
	if len(runs) != 2 || runs[0].Status != Skipped || runs[0].Finished != nil || runs[1].Status != OK || runs[1].Chat != "chat-1" || runs[1].Finished == nil {
		t.Fatalf("two runs: %+v", runs)
	}
	for i := 0; i < MaxRuns+5; i++ {
		w.pass(time.Hour)
	}
	w.open() // it is on disk
	runs, _ = w.s.Runs("bot-1", sch.ID)
	if len(runs) != MaxRuns || !runs[0].At.After(runs[1].At) || runs[0].At != w.get(sch.ID).LastRun.At {
		t.Errorf("%d runs, newest %v", len(runs), runs[0].At)
	}
	if _, err := w.s.Runs("bot-2", sch.ID); err != ErrNotFound {
		t.Errorf("another bot's: %v", err)
	}
}

// A file written before schedules had a model or a history still
// works: the bot's model, and the last run as the whole history.
func TestOldFile(t *testing.T) {
	w := newWorld(t)
	old := `{"schedules":[{"id":"aa","bot":"bot-1","title":"Old","prompt":"p","rule":{"kind":"daily","time":"07:30"},
	 "enabled":true,"keep":30,"created":"2026-12-01T00:00:00Z","next_run":"2026-12-19T06:30:00Z",
	 "last_run":{"at":"2026-12-18T06:30:00Z","status":"ok","chat":"c0"},"failures":0,"anchor":"2026-12-01T00:00:00Z"}],"chats":{}}`
	if err := os.WriteFile(w.path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	w.open()
	if runs, _ := w.s.Runs("bot-1", "aa"); len(runs) != 1 || runs[0].Chat != "c0" {
		t.Fatalf("history of an old file: %+v", runs)
	}
	w.pass(2 * time.Hour)
	if len(w.models) != 1 || w.models[0] != "" {
		t.Fatalf("models: %q", w.models)
	}
	// The run from before the history began stays in it.
	if runs, _ := w.s.Runs("bot-1", "aa"); len(runs) != 2 || runs[0].Chat != "chat-1" || runs[1].Chat != "c0" {
		t.Errorf("after a run: %+v", runs)
	}
}
