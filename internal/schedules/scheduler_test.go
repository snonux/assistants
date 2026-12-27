package schedules

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// world is a scheduler on a clock the test moves, with a bot side that
// records the runs and answers what the test says.
type world struct {
	t    *testing.T
	s    *Scheduler
	path string
	now  time.Time
	loc  *time.Location
	runs []string // "name|prompt" of every run made
	// models are the models the runs were asked to use ("" for the
	// bot's own); thinkings the thinking levels ("" for the bot's);
	// gone and botModel answer the Model and BotModel deps.
	models    []string
	thinkings []string
	gone      map[string]string
	botModel  string
	err       error  // what the next runs end with
	inRun     func() // called while a run is in flight
	// The other side of the dependencies.
	budget    string
	trashed   []string
	continued map[string]bool
}

func newWorld(t *testing.T) *world {
	w := &world{t: t, loc: zone(t, "Europe/Berlin"), continued: map[string]bool{}}
	w.now = at(t, w.loc, "2026-12-19 06:00") // a Saturday
	w.path = filepath.Join(t.TempDir(), "schedules.json")
	w.open()
	return w
}

// open starts a scheduler on the file as it is: a server start.
func (w *world) open() {
	store, err := Open(w.path, w.loc)
	if err != nil {
		w.t.Fatal(err)
	}
	store.now = func() time.Time { return w.now }
	w.s = NewScheduler(store, Deps{
		Run: func(ctx context.Context, bot, name, prompt, model, thinking string, made func(string)) (string, error) {
			w.runs = append(w.runs, name+"|"+prompt)
			w.models = append(w.models, model)
			w.thinkings = append(w.thinkings, thinking)
			made(fmt.Sprintf("chat-%d", len(w.runs)))
			if w.inRun != nil {
				w.inRun()
			}
			return fmt.Sprintf("chat-%d", len(w.runs)), w.err
		},
		Budget:    func(string) string { return w.budget },
		Model:     func(model string) string { return w.gone[model] },
		BotModel:  func(string) string { return w.botModel },
		Trash:     func(_, chat string) error { w.trashed = append(w.trashed, chat); return nil },
		Continued: func(_, chat string) bool { return w.continued[chat] },
	}, time.Minute)
}

// pass moves the clock and lets the scheduler do what is due.
func (w *world) pass(d time.Duration) {
	w.now = w.now.Add(d)
	w.s.Tick()
	for {
		select {
		case j := <-w.s.queue:
			w.s.run(context.Background(), j)
		default:
			return
		}
	}
}

func (w *world) create(c Change) Schedule {
	w.t.Helper()
	sch, err := w.s.Create("bot-1", c)
	if err != nil {
		w.t.Fatal(err)
	}
	return sch
}

func (w *world) get(id string) Schedule {
	w.t.Helper()
	sch, err := w.s.Get("bot-1", id)
	if err != nil {
		w.t.Fatal(err)
	}
	return sch
}

func ptr[T any](v T) *T { return &v }

func daily(prompt, clock string) Change {
	return Change{Prompt: ptr(prompt), Rule: &Rule{Kind: Daily, Time: clock}}
}

func TestRunWhenDue(t *testing.T) {
	w := newWorld(t)
	sch := w.create(Change{Title: ptr("Morning news"), Prompt: ptr("What is new?"), Rule: &Rule{Kind: Daily, Time: "07:30"}})
	if !sch.Enabled || sch.Keep != DefaultKeep || sch.Summary != "Daily at 07:30" || !sch.NextRun.Equal(at(t, w.loc, "2026-12-19 07:30")) {
		t.Fatalf("created: %+v", sch)
	}
	w.pass(89 * time.Minute)
	if len(w.runs) != 0 {
		t.Fatal("ran before its time")
	}
	w.pass(time.Minute)
	w.pass(time.Minute) // a second look in the same minute starts nothing
	if len(w.runs) != 1 || w.runs[0] != "Morning news · 19 Dec 07:30|What is new?" {
		t.Fatalf("runs: %q", w.runs)
	}
	got := w.get(sch.ID)
	if got.LastRun == nil || got.LastRun.Status != OK || got.LastRun.Chat != "chat-1" || got.Failures != 0 ||
		!got.NextRun.Equal(at(t, w.loc, "2026-12-20 07:30")) || got.Running {
		t.Errorf("after the run: %+v %+v", got, got.LastRun)
	}
	if by := w.s.ScheduledBy("chat-1"); by != sch.ID {
		t.Errorf("scheduled_by = %q", by)
	}
	// The chat keeps the title the run had: through a rename, a
	// restart and the schedule's deletion.
	if _, err := w.s.Update("bot-1", sch.ID, Change{Title: ptr("Evening news")}); err != nil {
		t.Fatal(err)
	}
	_ = w.s.Delete("bot-1", sch.ID)
	w.open()
	if id, title := w.s.Scheduled("chat-1"); id != sch.ID || title != "Morning news" {
		t.Errorf("scheduled = %q %q", id, title)
	}
	// A schedule without a title names its chats after the prompt.
	if name := chatName(Schedule{Prompt: "Tell me   the weather for tomorrow in every city of the country"}, w.now); name != "Tell me the weather for tomorrow in ever… · 19 Dec 07:31" {
		t.Errorf("name = %q", name)
	}
}

// The start of a run is on disk before the prompt is sent, and a server
// that died during a run does not make it again.
func TestCrashDuringARunDoesNotFireAgain(t *testing.T) {
	w := newWorld(t)
	sch := w.create(daily("ask", "07:30"))
	var during []byte
	w.inRun = func() { during, _ = os.ReadFile(w.path) }
	w.pass(2 * time.Hour)
	if !strings.Contains(string(during), `"in_flight": true`) || !strings.Contains(string(during), `"last_started"`) ||
		!strings.Contains(string(during), `"next_run": "2026-12-20T07:30:00+01:00"`) {
		t.Fatalf("the file while the run was in flight:\n%s", during)
	}
	// The crash: the file is as it was during the run, and the server
	// comes up again, several times.
	for i := 0; i < 3; i++ {
		if err := os.WriteFile(w.path, during, 0o600); err != nil {
			t.Fatal(err)
		}
		w.open()
		w.s.Recover()
		w.pass(time.Minute)
	}
	if len(w.runs) != 1 {
		t.Fatalf("%d runs, want the one that was started", len(w.runs))
	}
	got := w.get(sch.ID)
	if got.LastRun.Status != Failed || !strings.Contains(got.LastRun.Error, "restarted") || got.Failures != 1 || !got.Enabled {
		t.Errorf("after the crash: %+v %+v", got, got.LastRun)
	}
	recoveredAt := w.now.Add(-time.Minute).UTC()
	if got.LastRun.Finished == nil || !got.LastRun.Finished.Equal(recoveredAt) {
		t.Fatalf("interrupted run's finish = %v, want %s", got.LastRun.Finished, recoveredAt)
	}

	w.open()
	w.s.Recover()
	runs, err := w.s.Runs("bot-1", sch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].Finished == nil || !runs[0].Finished.Equal(recoveredAt) {
		t.Fatalf("history after a second startup: %+v", runs)
	}
}

// After the server was away: one run for what was missed, however many
// times passed, and none for what is a day old.
func TestCatchUp(t *testing.T) {
	w := newWorld(t)
	hourly := w.create(Change{Prompt: ptr("hourly"), Rule: &Rule{Kind: Hours, Hours: 1}})
	w.pass(5*time.Hour + 10*time.Minute) // the server was off for five hours
	if len(w.runs) != 1 {
		t.Fatalf("%d runs for five missed hours, want 1", len(w.runs))
	}
	if next := w.get(hourly.ID).NextRun; !next.Equal(at(t, w.loc, "2026-12-19 12:00")) {
		t.Errorf("next = %s, want the next full step", next)
	}
	w.pass(30 * time.Hour) // off for more than a day
	got := w.get(hourly.ID)
	if len(w.runs) != 1 || got.LastRun.Status != Skipped || !strings.Contains(got.LastRun.Error, "missed") || got.Failures != 0 {
		t.Fatalf("after a day off: %d runs, %+v", len(w.runs), got.LastRun)
	}
	if !got.Enabled || !got.NextRun.After(w.now) {
		t.Errorf("the schedule does not go on: %+v", got)
	}
	w.pass(time.Hour)
	if len(w.runs) != 2 {
		t.Errorf("%d runs, want it to run again at its next time", len(w.runs))
	}
}

func TestMissedRunDoesNotStartAfterRestart(t *testing.T) {
	w := newWorld(t)
	hourly := w.create(Change{Prompt: ptr("hourly"), Rule: &Rule{Kind: Hours, Hours: 1}})
	w.now = w.now.Add(5*time.Hour + 10*time.Minute)
	w.open()
	w.s.Recover()
	w.pass(0)
	if len(w.runs) != 0 {
		t.Fatal("sent a missed prompt without asking the owner")
	}
	if next := w.get(hourly.ID).NextRun; !next.Equal(at(t, w.loc, "2026-12-19 12:00")) {
		t.Errorf("next = %s, want the next full step", next)
	}
}

func TestMissedRunApprovalSurvivesRestartAndRunsOnce(t *testing.T) {
	w := newWorld(t)
	w.create(daily("morning", "07:00"))
	w.now = w.now.Add(26 * time.Hour)
	w.open()
	w.s.Recover()
	var chat string
	w.s.deps.AskMissed = func(_ Schedule, id string, missed, asked time.Time) error {
		chat = id
		if !missed.Equal(at(t, w.loc, "2026-12-19 07:00")) || !asked.Equal(w.now) {
			t.Fatalf("question times = %s, %s", missed, asked)
		}
		return nil
	}
	w.pass(0)
	if chat == "" || len(w.runs) != 0 {
		t.Fatal("expected a question without a run")
	}
	if _, handled, _ := w.s.AnswerMissed("another-bot", chat, "run missed"); handled {
		t.Fatal("another bot's chat approved the missed run")
	}
	if _, handled, err := w.s.AnswerMissed("bot-1", chat, "run missed"); !handled || err != nil {
		t.Fatalf("approve = %v, %v", handled, err)
	}
	// Lose the in-memory queue before its worker claims the job.
	w.open()
	w.s.Recover()
	w.pass(0)
	if _, handled, err := w.s.AnswerMissed("bot-1", chat, "run missed"); !handled || err != nil {
		t.Fatalf("retry = %v, %v", handled, err)
	}
	w.pass(0)
	if len(w.runs) != 1 {
		t.Fatalf("after restart and retry, got %d runs", len(w.runs))
	}
}

// A run says where it works from its start on, and one that was approved
// in a question's chat says so there, before the model is asked.
func TestRunInFlightNamesItsChat(t *testing.T) {
	w := newWorld(t)
	sch := w.create(daily("morning", "07:00"))
	w.now = w.now.Add(26 * time.Hour)
	w.open()
	w.s.Recover()
	var question string
	var told []string
	w.s.deps.AskMissed = func(_ Schedule, id string, _, _ time.Time) error { question = id; return nil }
	w.s.deps.MissedStarted = func(bot, from, chat string) { told = append(told, bot+" "+from+" "+chat) }
	shown := func() Schedule { return w.s.Shown(w.get(sch.ID))[0] }
	w.inRun = func() {
		if got := shown(); !got.Running || got.RunningChat != fmt.Sprintf("chat-%d", len(w.runs)) {
			t.Errorf("during run %d: running %v in %q", len(w.runs), got.Running, got.RunningChat)
		}
		if want := "bot-1 " + question + " chat-1"; len(told) != 1 || told[0] != want {
			t.Errorf("told %q, want %q", told, want)
		}
	}
	w.pass(0)
	if _, _, err := w.s.AnswerMissed("bot-1", question, "run missed"); err != nil {
		t.Fatal(err)
	}
	if got := shown(); got.RunningChat != "" {
		t.Errorf("a waiting run names the chat %q", got.RunningChat)
	}
	w.pass(0)
	if err := w.s.RunNow("bot-1", sch.ID); err != nil { // nobody was asked about this one
		t.Fatal(err)
	}
	w.pass(0)
	if got := shown(); len(w.runs) != 2 || got.Running || got.RunningChat != "" {
		t.Errorf("after %d runs: running %v in %q", len(w.runs), got.Running, got.RunningChat)
	}
}

func TestDeletingMissedRunQuestionDismissesItAcrossRestart(t *testing.T) {
	w := newWorld(t)
	w.create(daily("morning", "07:00"))
	w.now = w.now.Add(2 * time.Hour)
	w.s.Recover()
	var chat string
	w.s.deps.AskMissed = func(_ Schedule, id string, _, _ time.Time) error {
		chat = id
		return nil
	}
	w.pass(0)
	if chat == "" {
		t.Fatal("no question to delete")
	}
	w.s.ForgetChats(chat)
	w.open()
	w.s.Recover()
	notice, handled, err := w.s.AnswerMissed("bot-1", chat, "run missed")
	w.pass(0)
	if err != nil || !handled || !strings.Contains(notice, "already been answered") || len(w.runs) != 0 {
		t.Fatalf("deleted question could still queue work: %q, %v, %v, %v", notice, handled, err, w.runs)
	}
}

func TestOnce(t *testing.T) {
	w := newWorld(t)
	if _, err := w.s.Create("bot-1", Change{Prompt: ptr("x"), Rule: &Rule{Kind: Once, At: "2026-12-19 05:00"}}); !errors.Is(err, ErrInvalid) {
		t.Errorf("a time in the past: %v", err)
	}
	sch := w.create(Change{Prompt: ptr("x"), Rule: &Rule{Kind: Once, At: "2026-12-19 06:10"}})
	w.pass(11 * time.Minute)
	w.pass(48 * time.Hour)
	got := w.get(sch.ID)
	if len(w.runs) != 1 || got.Enabled || got.DisabledBy != "done" || got.NextRun != nil || got.LastRun.Status != OK {
		t.Errorf("%d runs, %+v", len(w.runs), got)
	}
	// Missed by more than a day, a once rule is over without a run.
	late := w.create(Change{Prompt: ptr("late"), Rule: &Rule{Kind: Once, At: w.now.Add(time.Hour).Format(time.RFC3339)}})
	w.pass(26 * time.Hour)
	got = w.get(late.ID)
	if len(w.runs) != 1 || got.Enabled || got.LastRun.Status != Skipped {
		t.Errorf("missed once: %d runs, %+v", len(w.runs), got)
	}
}

func TestFailuresSwitchOff(t *testing.T) {
	w := newWorld(t)
	sch := w.create(Change{Prompt: ptr("x"), Rule: &Rule{Kind: Hours, Hours: 1}})
	w.err = errors.New("the model answered 500")
	w.pass(61 * time.Minute)
	// Saving the schedule with the rule it has keeps the count and the plan.
	failed := w.get(sch.ID)
	if same, err := w.s.Update("bot-1", sch.ID, Change{Title: ptr("T"), Rule: &Rule{Kind: Hours, Hours: 1}}); err != nil || same.Failures != 1 || !same.NextRun.Equal(*failed.NextRun) {
		t.Fatalf("the same rule again: %+v %v", same, err)
	}
	w.err = nil
	w.pass(time.Hour) // a good run in between starts the count again
	if got := w.get(sch.ID); got.Failures != 0 || got.LastRun.Status != OK {
		t.Fatalf("after a good run: %+v", got)
	}
	w.err = fmt.Errorf("waiting: %w", context.DeadlineExceeded)
	w.pass(time.Hour)
	if got := w.get(sch.ID); got.LastRun.Status != Timeout || got.LastRun.Chat == "" || !strings.Contains(got.LastRun.Error, "1m0s") {
		t.Fatalf("a run that took too long: %+v", got.LastRun)
	}
	w.err = errors.New("the model answered 500")
	w.pass(time.Hour)
	w.pass(time.Hour)
	got := w.get(sch.ID)
	if got.Enabled || got.DisabledBy != "failures" || got.Failures != 3 || got.NextRun != nil || got.LastRun.Status != Failed {
		t.Fatalf("after three failures: %+v", got)
	}
	runs := len(w.runs)
	w.pass(5 * time.Hour)
	if len(w.runs) != runs {
		t.Error("a schedule that was switched off ran")
	}
	// Switching it on again starts with a clean count.
	on, err := w.s.Update("bot-1", sch.ID, Change{Enabled: ptr(true)})
	if err != nil || !on.Enabled || on.Failures != 0 || on.DisabledBy != "" || on.NextRun == nil {
		t.Errorf("switched on again: %+v, %v", on, err)
	}
}

// At a daily cap a run is skipped: not started, not a failure.
func TestSkippedAtTheCap(t *testing.T) {
	w := newWorld(t)
	sch := w.create(Change{Prompt: ptr("x"), Rule: &Rule{Kind: Hours, Hours: 1}})
	w.budget = "the daily LLM budget of this server is used up"
	for i := 0; i < 4; i++ {
		w.pass(time.Hour + time.Minute)
	}
	got := w.get(sch.ID)
	if len(w.runs) != 0 || got.LastRun.Status != Skipped || got.Failures != 0 || !got.Enabled || !strings.Contains(got.LastRun.Error, "budget") {
		t.Fatalf("%d runs, %+v %+v", len(w.runs), got, got.LastRun)
	}
	w.budget = ""
	w.pass(time.Hour)
	if len(w.runs) != 1 {
		t.Error("it did not run again when the cap was gone")
	}
}

func TestRetention(t *testing.T) {
	w := newWorld(t)
	sch := w.create(Change{Prompt: ptr("x"), Rule: &Rule{Kind: Hours, Hours: 1}, Keep: ptr(2)})
	w.continued["chat-2"] = true // the person wrote in the second result
	for i := 0; i < 5; i++ {
		w.pass(time.Hour + time.Second)
	}
	if got := strings.Join(w.trashed, " "); got != "chat-1 chat-3" {
		t.Errorf("trashed %q, want the oldest results but not the continued chat", got)
	}
	if w.s.ScheduledBy("chat-1") != "" || w.s.ScheduledBy("chat-5") != sch.ID {
		t.Error("the chats on record are not the kept ones")
	}
}

func TestRunNow(t *testing.T) {
	w := newWorld(t)
	sch := w.create(Change{Prompt: ptr("x"), Rule: &Rule{Kind: Daily, Time: "23:00"}, Enabled: ptr(false)})
	if sch.Enabled || sch.NextRun != nil {
		t.Fatalf("created off: %+v", sch)
	}
	if err := w.s.RunNow("bot-1", sch.ID); err != nil {
		t.Fatal(err)
	}
	if err := w.s.RunNow("bot-1", sch.ID); !errors.Is(err, ErrBusy) {
		t.Errorf("asked twice: %v", err)
	}
	if shown := w.s.Shown(w.get(sch.ID)); !shown[0].Running {
		t.Error("not shown as running while it waits")
	}
	w.pass(0)
	got := w.get(sch.ID)
	if len(w.runs) != 1 || got.LastRun.Status != OK || got.Enabled || got.NextRun != nil {
		t.Errorf("%d runs, %+v", len(w.runs), got)
	}
	if err := w.s.RunNow("bot-2", sch.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("another bot's schedule: %v", err)
	}
}

func TestStoreRules(t *testing.T) {
	w := newWorld(t)
	for i := 0; i < MaxPerBot; i++ {
		w.create(daily("x", "07:30"))
	}
	if _, err := w.s.Create("bot-1", daily("x", "07:30")); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "20 schedules") {
		t.Errorf("over the cap: %v", err)
	}
	other, err := w.s.Create("bot-2", daily("y", "08:00"))
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]Change{
		"no prompt": {Rule: &Rule{Kind: Daily, Time: "07:30"}},
		"no rule":   {Prompt: ptr("x")},
		"bad rule":  {Prompt: ptr("x"), Rule: &Rule{Kind: "cron"}},
		"bad keep":  {Prompt: ptr("x"), Rule: &Rule{Kind: Daily, Time: "07:30"}, Keep: ptr(-1)},
	} {
		if _, err := w.s.Create("bot-2", c); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// An edit that is refused leaves the schedule as it was.
	if _, err := w.s.Update("bot-2", other.ID, Change{Prompt: ptr(" "), Title: ptr("New")}); !errors.Is(err, ErrInvalid) {
		t.Errorf("an empty prompt: %v", err)
	}
	if got, _ := w.s.Get("bot-2", other.ID); got.Title != "" || got.Prompt != "y" {
		t.Errorf("a refused edit changed the schedule: %+v", got)
	}
	// Editing the text keeps the plan; a new rule makes a new one.
	edited, _ := w.s.Update("bot-2", other.ID, Change{Title: ptr("  Morning   news ")})
	if edited.Title != "Morning news" || !edited.NextRun.Equal(*other.NextRun) {
		t.Errorf("edited: %+v", edited)
	}
	// So does the same rule sent again, in another spelling too: an
	// editor that saves the whole form must not reset anything.
	same, _ := w.s.Update("bot-2", other.ID, Change{Rule: &Rule{Kind: "Daily", Time: "8.00"}, Enabled: ptr(true)})
	if !same.NextRun.Equal(*other.NextRun) {
		t.Errorf("the same rule again made a new plan: %+v", same.NextRun)
	}
	moved, _ := w.s.Update("bot-2", other.ID, Change{Rule: &Rule{Kind: Daily, Time: "09:15"}})
	if !moved.NextRun.Equal(at(t, w.loc, "2026-12-19 09:15")) {
		t.Errorf("moved: %+v", moved.NextRun)
	}
	if err := w.s.DeleteBot("bot-1"); err != nil || len(w.s.List("bot-1")) != 0 || len(w.s.List("")) != 1 {
		t.Errorf("after deleting the bot: %v, %d left", err, len(w.s.List("")))
	}
	if err := w.s.Delete("bot-1", other.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting through another bot: %v", err)
	}
	// What is stored survives a restart.
	w.open()
	if got := w.s.List(""); len(got) != 1 || got[0].ID != other.ID || got[0].Rule.Time != "09:15" {
		t.Errorf("after a restart: %+v", got)
	}
}

func TestForwardedRunSkipsAnEditWhileQueued(t *testing.T) {
	w := newWorld(t)
	sch := w.create(daily("original", "07:30"))
	if err := w.s.RunNowIf(sch.Bot, sch.ID, func(s Schedule) bool { return s.Prompt == sch.Prompt }); err != nil {
		t.Fatal(err)
	}
	if _, err := w.s.Update(sch.Bot, sch.ID, Change{Prompt: ptr("edited")}); err != nil {
		t.Fatal(err)
	}
	w.pass(0)
	got := w.get(sch.ID)
	if len(w.runs) != 0 || got.LastRun == nil || got.LastRun.Status != Skipped || !got.NextRun.Equal(*sch.NextRun) {
		t.Fatalf("edited task ran or changed its plan: %+v", got)
	}
}
