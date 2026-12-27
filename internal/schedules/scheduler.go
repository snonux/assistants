package schedules

import (
	"context"
	"errors"
	"log"
	"sort"
	"strings"
	"sync"
	"time"
)

// Catch-up after the server was away: a run whose time passed less
// than this long ago is still made, once; an older one is skipped.
const catchUp = 24 * time.Hour

// DefaultTimeout is how long one run may take before it is stopped.
const DefaultTimeout = 15 * time.Minute

// Deps is what the scheduler needs done by the rest of the server.
type Deps struct {
	// Run makes a new chat of the bot with the given name, sends the
	// prompt and waits for the answer. It returns the chat's id (also
	// with an error, once there is a chat) and stops the run when ctx
	// ends first. It calls made with the chat's id as soon as the chat
	// exists. model is the schedule's own ("provider/id"), or "" for
	// the bot's model as its profile names it at that moment. thinking
	// is the schedule's own level, or "" for the bot's level at that
	// moment; "off" is a level, not that default.
	Run func(ctx context.Context, bot, name, prompt, model, thinking string, made func(chat string)) (chat string, err error)
	// BotModel is the model the bot's profile names now, for the record
	// of a run whose schedule names none. Nil: the record names none.
	BotModel func(bot string) string
	// Model says why a schedule's own model cannot be used now (the
	// server no longer has it, or the key for it), or "". Nil: every
	// model can.
	Model func(model string) string
	// Budget says why a run for the bot must not start now (a daily cap
	// is reached), or "".
	Budget func(bot string) string
	// Trash moves a result chat to the trash (retention).
	Trash func(bot, chat string) error
	// Continued reports whether the person wrote in a result chat. Such
	// a chat is theirs: retention leaves it alone.
	Continued func(bot, chat string) bool
	// AskMissed publishes an approval question in the bot's chat. Retries
	// receive the same chat ID so an interrupted publication can be retried.
	AskMissed func(sch Schedule, chat string, missed, asked time.Time) error
	// MissedStarted hears that the run approved in the chat question is
	// made in chat now. Nil: nobody is told.
	MissedStarted func(bot, question, chat string)
}

// Scheduler starts the runs. One at a time: a run is a pi process and a
// model request like any chat's, and tasks that fall on the same minute
// must not start five of them at once.
type Scheduler struct {
	*Store
	deps    Deps
	timeout time.Duration

	queue chan job

	qmu          sync.Mutex
	pending      map[string]bool   // schedule ids that wait for the worker or are running
	inChat       map[string]string // schedule id to the chat of its run in flight
	missedBefore time.Time         // startup cutoff, cleared after the missed slots are saved
}

// job is one run to make. manual: asked for with "run now", outside the
// plan.
type job struct {
	id      string
	manual  bool
	missed  string
	matches func(Schedule) bool
}

// NewScheduler wires a scheduler on a store. timeout 0 is the default.
func NewScheduler(store *Store, deps Deps, timeout time.Duration) *Scheduler {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	return &Scheduler{Store: store, deps: deps, timeout: timeout, queue: make(chan job, 256), pending: map[string]bool{}, inChat: map[string]string{}}
}

// Location is the zone the rules' clock times are in.
func (s *Scheduler) Location() *time.Location { return s.loc }

// Start runs the scheduler until ctx ends: it settles what a previous
// server left in flight, then looks for due schedules every interval
// and works through them one by one.
func (s *Scheduler) Start(ctx context.Context, interval time.Duration) {
	s.Recover()
	go func() {
		for {
			select {
			case j := <-s.queue:
				s.run(ctx, j)
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		tick := time.NewTicker(interval)
		defer tick.Stop()
		for {
			s.Tick()
			select {
			case <-tick.C:
			case <-ctx.Done():
				return
			}
		}
	}()
}

// Recover records the runs a previous server died in as failed. They
// are not made again: the prompt had been sent, and a server that
// crashes in a loop must not ask the model the same thing every time it
// comes up.
func (s *Scheduler) Recover() {
	s.recoverInFlight()
	s.mu.Lock()
	s.missedBefore = s.now()
	s.mu.Unlock()
	s.saveMissedSlots()
}

func (s *Scheduler) recoverInFlight() {
	s.mu.Lock()
	defer s.mu.Unlock()
	recoveredAt := s.now().UTC()
	found := false
	for _, e := range s.data.Schedules {
		if !e.InFlight {
			continue
		}
		found = true
		at := recoveredAt
		if e.LastStarted != nil {
			at = *e.LastStarted
		}
		s.endLocked(e, Run{At: at, Finished: &recoveredAt, Status: Failed, Error: "the server restarted during this run"})
	}
	if found {
		if err := s.saveLocked(); err != nil {
			log.Printf("schedules: %v", err)
		}
	}
}

// Tick queues the schedules whose time has come. A time missed by a day
// or more (the server was off) is not made up for: it is recorded as
// skipped and the schedule goes on with its next time.
func (s *Scheduler) Tick() {
	if !s.saveMissedSlots() {
		return // a failed startup write must not become an automatic run
	}
	s.deliverMissed()
	now := s.now()
	s.mu.Lock()
	var due []string
	missed := false
	for _, e := range s.data.Schedules {
		if !e.Enabled || e.NextRun == nil || e.NextRun.After(now) {
			continue
		}
		if now.Sub(*e.NextRun) >= catchUp {
			s.advanceLocked(e, now)
			e.recordLocked(Run{At: now, Status: Skipped, Error: "missed: the server was not running at that time"})
			missed = true
			continue
		}
		due = append(due, e.ID)
	}
	if missed {
		if err := s.saveLocked(); err != nil {
			log.Printf("schedules: %v", err)
		}
	}
	s.mu.Unlock()
	for _, id := range due {
		_ = s.enqueue(job{id: id})
	}
}

// enqueue hands a run to the worker unless the schedule already waits
// or runs.
func (s *Scheduler) enqueue(j job) error {
	s.qmu.Lock()
	defer s.qmu.Unlock()
	if s.pending[j.id] {
		return ErrBusy
	}
	select {
	case s.queue <- j:
		s.pending[j.id] = true
		return nil
	default:
		return ErrBusy // more waiting runs than there are schedules: not in practice
	}
}

// RunNow queues a run of a schedule outside its plan, on or off.
func (s *Scheduler) RunNow(bot, id string) error {
	return s.RunNowIf(bot, id, nil)
}

// RunNowIf checks the peer's revision under the store lock. A previous
// run cannot finish between the check and reserving the queue slot.
func (s *Scheduler) RunNowIf(bot, id string, matches func(Schedule) bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.findLocked(bot, id)
	if e == nil || matches != nil && !matches(e.Schedule) {
		return ErrNotFound
	}
	return s.enqueue(job{id: id, manual: true, matches: matches})
}

// Shown returns schedules as the API shows them: with Running and
// RunningChat set.
func (s *Scheduler) Shown(list ...Schedule) []Schedule {
	s.qmu.Lock()
	defer s.qmu.Unlock()
	for i := range list {
		list[i].Running, list[i].RunningChat = s.pending[list[i].ID], s.inChat[list[i].ID]
	}
	return list
}

// advanceLocked plans the run after now. A once rule has none: it is
// done and switches itself off.
func (s *Store) advanceLocked(e *entry, now time.Time) {
	next := e.Rule.next(e.Anchor, now, s.loc)
	if next.IsZero() {
		e.NextRun, e.Enabled, e.DisabledBy = nil, false, "done"
		return
	}
	e.NextRun = &next
}

// endLocked records how a run went. Three failures in a row switch the
// schedule off: a prompt that cannot work would otherwise spend the
// day's budget failing.
func (s *Store) endLocked(e *entry, r Run) {
	e.InFlight = false
	e.recordLocked(r)
	switch r.Status {
	case OK:
		e.Failures = 0
	case Failed, Timeout:
		e.Failures++
		if e.Failures >= MaxFailures && e.Enabled {
			e.Enabled, e.NextRun, e.DisabledBy = false, nil, "failures"
		}
	}
}

// begin marks a run as started and plans the one after it, on disk,
// before anything is sent. It returns the schedule to run, or false
// when there is nothing to do any more (deleted, switched off or
// re-planned since it was queued) or the mark could not be written:
// a run that is not on record is not made.
func (s *Store) begin(j job, skip string) (Schedule, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	e := s.findLocked("", j.id)
	if e == nil || (!j.manual && (!e.Enabled || e.NextRun == nil || e.NextRun.After(now))) {
		return Schedule{}, false
	}
	before := *e
	if j.missed != "" {
		if e.Missed == nil || e.Missed.Chat != j.missed || e.Missed.Decision != missedApproved {
			return Schedule{}, false
		}
		consumed := *e.Missed
		consumed.Decision = missedConsumed
		e.Missed = &consumed
	}
	if !j.manual {
		s.advanceLocked(e, now)
	}
	// Another job may have kept this one waiting through an edit.
	if j.matches != nil && !j.matches(e.Schedule) {
		skip = "The task changed while waiting to run. Check it and try again."
	}
	if skip != "" {
		e.recordLocked(Run{At: now, Status: Skipped, Error: skip})
	} else {
		started := now.UTC()
		e.LastStarted, e.InFlight = &started, true
	}
	if err := s.saveLocked(); err != nil {
		log.Printf("schedules: %v", err)
		*e = before
		return Schedule{}, false
	}
	return e.Schedule, skip == ""
}

// NoteChat records which schedule a chat belongs to, while its run is
// still in flight: the chat is in the lists from its first message, and
// should say what it is from then on.
func (s *Store) NoteChat(sch Schedule, chat string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Chats[chat] = chatRef{Schedule: sch.ID, Title: sch.Title, Bot: sch.Bot, At: at.UTC()}
	if err := s.saveLocked(); err != nil {
		log.Printf("schedules: %v", err)
	}
}

// finish records the end of a run and the chat it made, and returns the
// chats of the schedule that are over its Keep, oldest first.
func (s *Store) finish(id string, r Run) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.findLocked("", id)
	if e == nil {
		return nil // deleted while it ran; its chat stays an ordinary chat
	}
	s.endLocked(e, r)
	if r.Chat != "" {
		// The title is the one the run started with (NoteChat), not
		// one the schedule was given while it ran.
		title := e.Title
		if ref, noted := s.data.Chats[r.Chat]; noted {
			title = ref.Title
		}
		s.data.Chats[r.Chat] = chatRef{Schedule: id, Title: title, Bot: e.Bot, At: r.At.UTC()}
	}
	if err := s.saveLocked(); err != nil {
		log.Printf("schedules: %v", err)
	}
	var chats []string
	for chat, ref := range s.data.Chats {
		if ref.Schedule == id {
			chats = append(chats, chat)
		}
	}
	sort.Slice(chats, func(i, j int) bool { return s.data.Chats[chats[i]].At.Before(s.data.Chats[chats[j]].At) })
	if len(chats) <= e.Keep {
		return nil
	}
	return chats[:len(chats)-e.Keep]
}

// run makes one run, start to end.
func (s *Scheduler) run(ctx context.Context, j job) {
	defer func() {
		s.qmu.Lock()
		delete(s.pending, j.id)
		delete(s.inChat, j.id)
		s.qmu.Unlock()
	}()
	current, err := s.Store.Get("", j.id)
	if err != nil {
		return
	}
	skip := ""
	if s.deps.Budget != nil {
		skip = s.deps.Budget(current.Bot)
	}
	sch, ok := s.begin(j, skip)
	if !ok {
		return
	}
	started := s.now()
	r := Run{At: started, Status: OK, Model: s.modelOf(sch)}
	if why := s.modelGone(sch); why != "" {
		r.Status, r.Error = Failed, why
		s.finish(sch.ID, s.ended(r))
		return
	}
	runCtx, cancel := context.WithTimeout(ctx, s.timeout)
	chat, err := s.deps.Run(runCtx, sch.Bot, chatName(sch, started.In(s.loc)), sch.Prompt, sch.Model, sch.Thinking,
		func(chat string) { s.chatMade(sch, j, chat, started) })
	cancel()
	r.Chat = chat
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		r.Status, r.Error = Timeout, "stopped after "+s.timeout.Round(time.Second).String()+" without an answer"
	case err != nil:
		r.Status, r.Error = Failed, clip(err.Error(), 300)
	}
	s.retain(sch.Bot, s.finish(sch.ID, s.ended(r)))
}

// chatMade notes the chat of a run that is about to work in it: which
// schedule it belongs to, and where the run can be watched from now on.
// It comes before the prompt, so nobody has to wait for the result to
// find it.
func (s *Scheduler) chatMade(sch Schedule, j job, chat string, started time.Time) {
	s.NoteChat(sch, chat, started)
	s.qmu.Lock()
	s.inChat[sch.ID] = chat
	s.qmu.Unlock()
	if j.missed != "" && s.deps.MissedStarted != nil {
		s.deps.MissedStarted(sch.Bot, j.missed, chat)
	}
}

// ended stamps a run with the time it ended.
func (s *Scheduler) ended(r Run) Run {
	at := s.now().UTC()
	r.Finished = &at
	return r
}

// modelOf is the model a run of the schedule starts with, for its
// record: the schedule's own, or the bot's as it is now.
func (s *Scheduler) modelOf(sch Schedule) string {
	if sch.Model != "" || s.deps.BotModel == nil {
		return sch.Model
	}
	return s.deps.BotModel(sch.Bot)
}

// modelGone says, in a sentence for the person, that a schedule's own
// model cannot be used any more, or "". Such a run fails without a chat
// and without a model request: the person chose that model, and an
// answer from another one under the task's name would pass for it. As
// a failure it counts towards switching the schedule off, so a task
// nobody looks at does not fail forever.
func (s *Scheduler) modelGone(sch Schedule) string {
	if sch.Model == "" || s.deps.Model == nil {
		return ""
	}
	why := s.deps.Model(sch.Model)
	if why == "" {
		return ""
	}
	return clip("The model "+sch.Model+" this task is set to cannot be used: "+why+
		" Choose another model for the task, or the bot's default.", 300)
}

// retain moves the result chats that are over a schedule's Keep to the
// trash. One the person wrote in is no longer a result but their
// conversation: it stays, and is not counted from then on.
func (s *Scheduler) retain(bot string, excess []string) {
	for _, chat := range excess {
		if s.deps.Continued == nil || !s.deps.Continued(bot, chat) {
			if err := s.deps.Trash(bot, chat); err != nil {
				log.Printf("schedules: retention of chat %s: %v", chat, err)
				continue
			}
		}
		s.ForgetChats(chat)
	}
}

// chatName names the chat of a run: the schedule's title, or the start
// of its prompt, and when it ran.
func chatName(sch Schedule, at time.Time) string {
	name := sch.Title
	if name == "" {
		name = clip(strings.Join(strings.Fields(sch.Prompt), " "), 40)
	}
	return name + " · " + at.Format("2 Jan 15:04")
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n])) + "…"
	}
	return s
}

// RunTimeout bounds a single run, including one requested from a peer.
func (s *Scheduler) RunTimeout() time.Duration { return s.timeout }
