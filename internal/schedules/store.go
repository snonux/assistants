package schedules

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	// MaxPerBot is how many schedules one bot may have.
	MaxPerBot = 20
	// DefaultKeep is how many result chats of a schedule are kept.
	DefaultKeep = 30
	// MaxKeep bounds Keep.
	MaxKeep = 500
	// MaxPrompt bounds a schedule's prompt, in characters.
	MaxPrompt = 8000
	// MaxFailures is how many runs in a row may fail before a schedule
	// is switched off.
	MaxFailures = 3
	// MaxRuns is how many past runs of a schedule are remembered.
	MaxRuns = 50
)

// ThinkingLevels are the levels a schedule may name, the same as a
// bot's profile. Empty is not among them: that is the bot's level.
var ThinkingLevels = []string{"off", "minimal", "low", "medium", "high"}

// Statuses of a run.
const (
	OK      = "ok"
	Failed  = "failed"
	Timeout = "timeout"
	Skipped = "skipped" // not started: a daily cap was reached, or the time was missed
)

var (
	// ErrNotFound is an unknown schedule.
	ErrNotFound = errors.New("schedules: not found")
	// ErrBusy is "run now" for a schedule that is running or waiting.
	ErrBusy = errors.New("this schedule is already running or about to")
	// ErrInvalid marks a schedule that cannot be stored as sent.
	ErrInvalid = errors.New("bad schedule")
)

// The text after ErrInvalid goes to the person as it is (failSchedule
// in package api): a whole sentence that names the fix.
func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// Run is how a schedule's last run went.
type Run struct {
	At     time.Time `json:"at"`
	Status string    `json:"status"`          // ok, failed, timeout, skipped
	Chat   string    `json:"chat,omitempty"`  // the chat it made, if it got that far
	Error  string    `json:"error,omitempty"` // why it is not ok, for a person
	// Finished is when the run ended, or when startup recovered it
	// after a crash. Skipped runs and older records may omit it.
	Finished *time.Time `json:"finished,omitempty"`
	// Model is the model the run's chat was started with: the
	// schedule's own, or the bot's at that moment. Absent for a run
	// that was not started and for runs recorded before the field.
	Model string `json:"model,omitempty"`
}

// Schedule is one task, as the API shows it.
type Schedule struct {
	ID     string `json:"id"`
	Bot    string `json:"bot"`
	Title  string `json:"title"` // optional; names the chats of the runs
	Prompt string `json:"prompt"`
	Rule   Rule   `json:"rule"`
	// Model is the model ("provider/id") the runs' chats use. Empty,
	// as in every schedule stored before the field existed: the bot's
	// own model, as its profile names it when a run starts.
	Model string `json:"model,omitempty"`
	// Thinking is the thinking level the runs' chats use. Empty, as in
	// every schedule stored before the field existed: the bot's own
	// level, as its profile names it when a run starts. "off" is a
	// level of its own, not that default.
	Thinking string     `json:"thinking,omitempty"`
	Enabled  bool       `json:"enabled"`
	Keep     int        `json:"keep"` // result chats kept; older ones go to the trash
	Created  time.Time  `json:"created"`
	NextRun  *time.Time `json:"next_run,omitempty"` // absent: none is planned
	LastRun  *Run       `json:"last_run,omitempty"`
	// Failures counts the failed runs in a row.
	Failures int `json:"failures"`
	// DisabledBy says why the server switched the schedule off itself:
	// "failures" (three in a row) or "done" (a once rule has run).
	DisabledBy string `json:"disabled_by,omitempty"`
	// Summary is the rule in words; Running is true while a run of the
	// schedule is in flight or waiting for its turn. RunningChat is the
	// chat of the run in flight, where its work can be watched; empty
	// while the run waits. All are filled in for the API and not stored.
	Summary     string `json:"summary"`
	Running     bool   `json:"running"`
	RunningChat string `json:"running_chat,omitempty"`
}

// entry is a schedule as it is stored: with what only the server needs.
type entry struct {
	Schedule
	Missed *missedRun `json:"missed,omitempty"`
	// Anchor is where "every N hours" counts from.
	Anchor time.Time `json:"anchor"`
	// LastStarted is written before a run's prompt is sent, and
	// InFlight stays set until the run has ended. A server that comes
	// up and finds InFlight knows the run began and that it died with
	// it: the run is recorded as failed and not started again.
	LastStarted *time.Time `json:"last_started,omitempty"`
	InFlight    bool       `json:"in_flight,omitempty"`
	// Runs are the last MaxRuns runs, oldest first: the history a
	// person reads to see whether a task has been working. It is kept
	// here and not in Schedule, so that the lists stay small.
	Runs []Run `json:"runs,omitempty"`
}

// recordLocked makes r the schedule's last run and adds it to its
// history, which drops its oldest entry when it is full.
func (e *entry) recordLocked(r Run) {
	r.At = r.At.UTC()
	if len(e.Runs) == 0 && e.LastRun != nil {
		// A schedule from before the history was kept: what is known
		// of its past is its last run, and it stays known.
		e.Runs = []Run{*e.LastRun}
	}
	e.LastRun = &r
	e.Runs = append(e.Runs, r)
	if over := len(e.Runs) - MaxRuns; over > 0 {
		e.Runs = append([]Run(nil), e.Runs[over:]...)
	}
}

// chatRef says which schedule made a chat. Title is the schedule's
// title when the run started: the chat can still say what it was made
// by after the schedule was renamed or deleted.
type chatRef struct {
	Schedule string    `json:"schedule"`
	Title    string    `json:"title,omitempty"`
	Bot      string    `json:"bot"`
	At       time.Time `json:"at"`
}

// file is the whole store on disk.
type file struct {
	Schedules []*entry           `json:"schedules"`
	Chats     map[string]chatRef `json:"chats"` // by chat id
}

// Store keeps the schedules in one file on the config volume.
type Store struct {
	path string
	loc  *time.Location
	now  func() time.Time

	mu   sync.Mutex
	data file
}

// Open reads the store, or starts an empty one. loc is the zone clock
// times are meant in.
func Open(path string, loc *time.Location) (*Store, error) {
	s := &Store{path: path, loc: loc, now: time.Now, data: file{Chats: map[string]chatRef{}}}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &s.data); err != nil {
		return nil, fmt.Errorf("schedules: %s: %w", path, err)
	}
	if s.data.Chats == nil {
		s.data.Chats = map[string]chatRef{}
	}
	return s, nil
}

// saveLocked writes the file through a rename, readable by the server
// only: the prompts are the owner's, and the bots have no use for them.
func (s *Store) saveLocked() error {
	raw, err := json.MarshalIndent(s.data, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func newID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (s *Store) findLocked(bot, id string) *entry {
	for _, e := range s.data.Schedules {
		if e.ID == id && (bot == "" || e.Bot == bot) {
			return e
		}
	}
	return nil
}

// view is a schedule as the API shows it.
func (s *Store) view(e *entry) Schedule {
	v := e.Schedule
	v.Summary = v.Rule.Summary(s.loc)
	return v
}

// List returns the schedules of a bot, or of all bots for "", oldest
// first.
func (s *Store) List(bot string) []Schedule {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Schedule{}
	for _, e := range s.data.Schedules {
		if bot == "" || e.Bot == bot {
			out = append(out, s.view(e))
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Created.Before(out[j].Created) })
	return out
}

// Get returns one schedule of a bot.
func (s *Store) Get(bot, id string) (Schedule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.findLocked(bot, id)
	if e == nil {
		return Schedule{}, ErrNotFound
	}
	return s.view(e), nil
}

// Runs returns the remembered runs of a schedule, newest first. A
// schedule from before the history was kept has at most its last run.
func (s *Store) Runs(bot, id string) ([]Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.findLocked(bot, id)
	if e == nil {
		return nil, ErrNotFound
	}
	runs := e.Runs
	if len(runs) == 0 && e.LastRun != nil {
		runs = []Run{*e.LastRun}
	}
	out := make([]Run, 0, len(runs))
	for i := len(runs) - 1; i >= 0; i-- {
		out = append(out, runs[i])
	}
	return out, nil
}

// Change is what a create or an update sets; nil leaves a field as it is
// (on create: at its default).
type Change struct {
	Title   *string `json:"title"`
	Prompt  *string `json:"prompt"`
	Rule    *Rule   `json:"rule"`
	Enabled *bool   `json:"enabled"`
	Keep    *int    `json:"keep"`
	// Model "" goes back to the bot's default. Whether the server has
	// the model is the caller's to check (package api knows the list).
	Model *string `json:"model"`
	// Thinking "" goes back to the bot's default. "off" is a level.
	Thinking *string `json:"thinking"`
}

// apply puts a change into a schedule and checks the result. It reports
// whether the timing changed (the rule, or off to on): the plan is then
// made anew.
func (c Change) apply(e *entry, loc *time.Location) (retime bool, err error) {
	if c.Title != nil {
		e.Title = strings.Join(strings.Fields(*c.Title), " ")
	}
	if c.Prompt != nil {
		e.Prompt = strings.TrimSpace(*c.Prompt)
	}
	if c.Keep != nil {
		e.Keep = *c.Keep
	}
	if e.Keep == 0 {
		e.Keep = DefaultKeep
	}
	if c.Model != nil {
		e.Model = strings.TrimSpace(*c.Model)
	}
	if err := applyThinking(e, c.Thinking); err != nil {
		return false, err
	}
	switch {
	case e.Prompt == "":
		return false, invalid("A schedule needs a prompt: what the bot is asked each time.")
	case utf8.RuneCountInString(e.Prompt) > MaxPrompt:
		return false, invalid("The prompt is longer than %d characters.", MaxPrompt)
	case utf8.RuneCountInString(e.Title) > 80:
		return false, invalid("The title is longer than 80 characters.")
	case e.Keep < 1 || e.Keep > MaxKeep:
		return false, invalid("Keep is a number from 1 to %d.", MaxKeep)
	}
	if c.Rule != nil {
		rule := *c.Rule
		if err := rule.normalize(loc); err != nil {
			return false, invalid("%s", err)
		}
		retime = fmt.Sprint(rule) != fmt.Sprint(e.Rule)
		e.Rule = rule
	}
	if c.Enabled != nil {
		retime = retime || (*c.Enabled && !e.Enabled)
		e.Enabled = *c.Enabled
	}
	return retime, nil
}

// applyThinking stores a thinking level, or clears it. Empty is the
// bot's level when a run starts; any other word must be one the bots
// themselves offer.
func applyThinking(e *entry, thinking *string) error {
	if thinking == nil {
		return nil
	}
	level := strings.ToLower(strings.TrimSpace(*thinking))
	if level != "" && !slices.Contains(ThinkingLevels, level) {
		return invalid("The thinking level is one of %s.", strings.Join(ThinkingLevels, ", "))
	}
	e.Thinking = level
	return nil
}

// planLocked sets the next run of a schedule whose timing is new.
func (s *Store) planLocked(e *entry, now time.Time) error {
	e.NextRun = nil
	if !e.Enabled {
		return nil
	}
	e.Anchor, e.Failures, e.DisabledBy = now, 0, ""
	next := e.Rule.next(e.Anchor, now, s.loc)
	if next.IsZero() {
		return invalid("That time is already past: pick a later one.")
	}
	e.NextRun = &next
	return nil
}

// Create stores a new schedule of a bot. It is on unless the change
// says otherwise.
func (s *Store) Create(bot string, c Change) (Schedule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, e := range s.data.Schedules {
		if e.Bot == bot {
			n++
		}
	}
	if n >= MaxPerBot {
		return Schedule{}, invalid("A bot can have %d schedules: delete one first.", MaxPerBot)
	}
	if c.Rule == nil {
		return Schedule{}, invalid(`A schedule needs a rule, for example {"kind":"daily","time":"07:30"}.`)
	}
	now := s.now()
	e := &entry{Schedule: Schedule{ID: newID(), Bot: bot, Created: now.UTC()}}
	if _, err := c.apply(e, s.loc); err != nil {
		return Schedule{}, err
	}
	e.Enabled = c.Enabled == nil || *c.Enabled
	if err := s.planLocked(e, now); err != nil {
		return Schedule{}, err
	}
	s.data.Schedules = append(s.data.Schedules, e)
	if err := s.saveLocked(); err != nil {
		s.data.Schedules = s.data.Schedules[:len(s.data.Schedules)-1]
		return Schedule{}, err
	}
	return s.view(e), nil
}

// Update changes a schedule. A new rule, or switching it on, plans it
// anew from now and clears its failures; other edits leave the plan.
func (s *Store) Update(bot, id string, c Change) (Schedule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.findLocked(bot, id)
	if e == nil {
		return Schedule{}, ErrNotFound
	}
	before := *e
	retime, err := c.apply(e, s.loc)
	if err == nil && (retime || !e.Enabled) {
		err = s.planLocked(e, s.now())
	}
	if err == nil {
		err = s.saveLocked()
	}
	if err != nil {
		*e = before
		return Schedule{}, err
	}
	return s.view(e), nil
}

// Delete removes a schedule. The chats its runs made stay, and keep
// saying which schedule made them.
func (s *Store) Delete(bot, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.findLocked(bot, id)
	if e == nil {
		return ErrNotFound
	}
	s.dropLocked(func(x *entry) bool { return x == e })
	return s.saveLocked()
}

// DeleteBot removes the schedules of a bot that was deleted, and what
// was known of its chats.
func (s *Store) DeleteBot(bot string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropLocked(func(x *entry) bool { return x.Bot == bot })
	for id, ref := range s.data.Chats {
		if ref.Bot == bot {
			delete(s.data.Chats, id)
		}
	}
	return s.saveLocked()
}

func (s *Store) dropLocked(drop func(*entry) bool) {
	kept := s.data.Schedules[:0]
	for _, e := range s.data.Schedules {
		if !drop(e) {
			kept = append(kept, e)
		}
	}
	s.data.Schedules = kept
}

// ScheduledBy returns the id of the schedule that made a chat, or "".
func (s *Store) ScheduledBy(chatID string) string {
	id, _ := s.Scheduled(chatID)
	return id
}

// Scheduled returns the id of the schedule that made a chat and the
// title that schedule had at the time of the run ("" for a chat no
// schedule made, and for a schedule without a title).
func (s *Store) Scheduled(chatID string) (id, title string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ref := s.data.Chats[chatID]
	return ref.Schedule, ref.Title
}

// ForgetChats drops what is known of chats that were deleted.
func (s *Store) ForgetChats(chatIDs ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dropped := false
	for _, id := range chatIDs {
		if _, ok := s.data.Chats[id]; ok {
			delete(s.data.Chats, id)
			dropped = true
		}
		for _, e := range s.data.Schedules {
			if e.Missed != nil && e.Missed.Chat == id && e.Missed.Decision == "" {
				e.Missed.Decision = missedDeclined
				dropped = true
			}
		}
	}
	if dropped {
		_ = s.saveLocked()
	}
}
