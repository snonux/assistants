package chats

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/pirpc"
	"git.buetow.org/assistants/internal/runner"
	"git.buetow.org/assistants/internal/sessions"
)

// fakePi answers the commands the manager sends. A prompt starts a run
// of three events; it settles at once unless the text is "hold", which
// leaves the run in flight until "release" or abort. "/cmd" is handled
// without a run, like an extension command. "die" kills the process
// mid-run.
type fakePi struct {
	in        *io.PipeReader
	inW       *io.PipeWriter
	out       *io.PipeReader
	outW      *io.PipeWriter
	closed    chan struct{}
	exited    chan struct{} // closed when the process has ended
	closeOnce sync.Once
	running   bool     // a run is in flight, as pi sees it
	queued    []string // steering messages not delivered yet, as pi holds them
	steering  []string // the same queue by kind, for the order of delivery
	followUps []string
	// fork plays pi's fork command: it gets the entry id and returns the
	// id of the session it "made" (get_state reports it from then on).
	fork    func(entryID string) string
	session string
	// holdCompact leaves a compaction to the test, like a shell command.
	holdCompact bool
	seen        []string    // the commands received, by type; read after exited
	bash        chan string // ids of the user's shell commands, which the test answers
}

func newFakePi() *fakePi { return newForkingPi(nil) }

func newForkingPi(fork func(string) string) *fakePi {
	f := &fakePi{closed: make(chan struct{}), exited: make(chan struct{}), fork: fork, bash: make(chan string, 1)}
	f.in, f.inW = io.Pipe()
	f.out, f.outW = io.Pipe()
	go f.run()
	return f
}

func (f *fakePi) Read(p []byte) (int, error)  { return f.out.Read(p) }
func (f *fakePi) Write(p []byte) (int, error) { return f.inW.Write(p) }
func (f *fakePi) Kill() error                 { return f.Close() }
func (f *fakePi) Close() error {
	f.closeOnce.Do(func() { close(f.closed); f.inW.Close() })
	return nil
}

func (f *fakePi) emit(v string) { _, _ = f.outW.Write([]byte(v + "\n")) }

// user shows a prompt as pi does: as a user message whose text is not
// what was sent (templates are expanded).
func (f *fakePi) user(text string) {
	msg := `"message":{"role":"user","content":[{"type":"text","text":"expanded: ` + text + `"}]}}`
	f.emit(`{"type":"message_start",` + msg)
	f.emit(`{"type":"message_end",` + msg)
}

func (f *fakePi) run() {
	defer close(f.exited)
	defer f.outW.Close()
	br := bufio.NewReader(f.in)
	for {
		line, err := br.ReadBytes('\n')
		if err != nil {
			return
		}
		var cmd struct{ ID, Type, Message, StreamingBehavior, EntryID string }
		_ = json.Unmarshal(line, &cmd)
		f.seen = append(f.seen, cmd.Type)
		ok := func(data string) {
			f.emit(`{"id":"` + cmd.ID + `","type":"response","command":"` + cmd.Type + `","success":true,"data":` + data + `}`)
		}
		switch {
		case cmd.Type == "fork" && f.fork != nil:
			f.session = f.fork(cmd.EntryID)
			ok(`{"text":"pi's own idea of the text","cancelled":false}`)
		case cmd.Type == "get_state":
			ok(`{"sessionId":"` + f.session + `"}`)
		case cmd.Type == "clear_queue":
			queued, _ := json.Marshal(f.queued)
			f.queued = nil
			ok(`{"steering":` + string(queued) + `,"followUp":[]}`)
		case cmd.Type == "abort":
			f.running = false
			f.emit(`{"type":"agent_settled","aborted":true}`)
			ok(`{}`)
		case cmd.Type == "bash", cmd.Type == "compact" && f.holdCompact:
			f.bash <- cmd.ID
		case cmd.Type != "prompt":
			ok(`{}`)
		case strings.HasPrefix(cmd.Message, "/cmd"):
			ok(`{"disposition":"handled"}`)
		case cmd.StreamingBehavior == "" && f.running:
			f.emit(`{"id":"` + cmd.ID + `","type":"response","command":"prompt","success":false,"error":"Agent is already processing."}`)
		case f.running && cmd.Message == "late":
			// It arrives as the run ends: pi starts the next one with it.
			f.emit(`{"type":"agent_settled","aborted":false}`)
			ok(`{"disposition":"started"}`)
			f.emit(`{"type":"agent_start"}`)
			f.user("late")
		case f.running:
			f.queued = append(f.queued, cmd.Message)
			if cmd.StreamingBehavior == "followUp" {
				f.followUps = append(f.followUps, cmd.Message)
			} else {
				f.steering = append(f.steering, cmd.Message)
			}
			ok(`{"disposition":"queued"}`)
			if cmd.Message == "flush" {
				// As pi delivers its queue: steering first, then follow-ups.
				for _, text := range append(f.steering, f.followUps...) {
					f.user(text)
				}
				f.steering, f.followUps = nil, nil
			}
			if cmd.Message == "release" {
				f.running = false
				f.emit(`{"type":"agent_settled","aborted":false}`)
			}
		default:
			f.running = true
			ok(`{"disposition":"started"}`)
			f.emit(`{"type":"agent_start"}`)
			f.emit(`{"type":"message_end","message":{"role":"system","content":"big prompt"}}`)
			f.user(cmd.Message)
			f.emit(`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"re: ` + cmd.Message + `"}]}}`)
			if cmd.Message == "die" {
				f.emit(`{"type":"runner_exit","code":137,"stderr":"killed\n"}`)
				return
			}
			if cmd.Message != "hold" {
				f.running = false
				f.emit(`{"type":"agent_settled","aborted":false}`)
			}
		}
	}
}

type fakeSpawner struct {
	mu     sync.Mutex
	spawns []*runner.Spawn
	procs  []*fakePi
	fork   func(entryID string) string // what the processes do on a fork command
}

func (s *fakeSpawner) Spawn(sp *runner.Spawn) (Proc, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := newForkingPi(s.fork)
	s.spawns, s.procs = append(s.spawns, sp), append(s.procs, p)
	return p, nil
}

func (s *fakeSpawner) alive() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, p := range s.procs {
		select {
		case <-p.closed:
		default:
			n++
		}
	}
	return n
}

type noHome struct{}

func (noHome) Mkdir(string) error          { return nil }
func (noHome) Write(string, []byte) error  { return nil }
func (noHome) Rename(string, string) error { return nil }

func setup(t *testing.T) (*Manager, *fakeSpawner, *bots.Bot) {
	t.Helper()
	m, sp, bot, _ := setupIn(t)
	return m, sp, bot
}

// setupIn is setup that also says where the home is.
func setupIn(t *testing.T) (*Manager, *fakeSpawner, *bots.Bot, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := bots.NewStore(dir, noHome{})
	if err != nil {
		t.Fatal(err)
	}
	bot, err := store.Create(bots.Bot{Name: "Ada", Skills: []string{"bots"}})
	if err != nil {
		t.Fatal(err)
	}
	root, _ := os.OpenRoot(dir)
	t.Cleanup(func() { root.Close() })
	sp := &fakeSpawner{}
	return NewManager(sp, store, sessions.NewStore(root), nil), sp, bot, dir
}

// next reads events until one of the wanted type arrives.
func next(t *testing.T, sub *Sub, want string) Event {
	t.Helper()
	for {
		select {
		case ev, ok := <-sub.C:
			if !ok {
				t.Fatalf("subscription closed while waiting for %s", want)
			}
			if strings.Contains(string(ev.Data), `"type":"`+want+`"`) {
				return ev
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("timeout waiting for %s", want)
		}
	}
}

func TestFanOutAndSettle(t *testing.T) {
	m, sp, bot := setup(t)
	c, err := m.Create(bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := c.Subscribe(0, "")
	b, _ := c.Subscribe(0, "")
	if _, err := c.Prompt(context.Background(), "hello", nil, false); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []*Sub{a, b} {
		got := next(t, sub, "message_end")
		if strings.Contains(string(got.Data), "big prompt") {
			t.Error("the system prompt reached a client")
		}
		next(t, sub, "agent_settled")
	}
	if running, _ := c.Running(); running {
		t.Error("still running after agent_settled")
	}
	// The spawn carried the profile, and a new chat's id, not a file.
	s0 := sp.spawns[0]
	if s0.SessionID != c.ID || s0.SessionFile != "" || s0.Model != bots.DefaultModel || len(s0.Skills) != 1 {
		t.Errorf("spawn: %+v", s0)
	}
	// A chat without a session file is still listed.
	if p := m.Pending(bot.ID, nil); len(p) != 1 || p[0].Name != "hello" {
		t.Errorf("pending: %+v", p)
	}
}

// A client that reconnects during a run gets the run's events again,
// from where it left off or from the start.
func TestReconnectDuringRun(t *testing.T) {
	m, _, bot := setup(t)
	c, _ := m.Create(bot.ID)
	a, first := c.Subscribe(0, "")
	if _, err := c.Prompt(context.Background(), "hold", nil, false); err != nil {
		t.Fatal(err)
	}
	seen := next(t, a, "agent_start")
	next(t, a, "message_end") // the user's message
	next(t, a, "message_end") // the answer
	a.Unsubscribe()

	// After agent_start came the user message (start and end) and the answer.
	_, snap := c.Subscribe(seen.Seq, first.Epoch)
	if !snap.Running || !snap.Resumed || len(snap.Replay) != 3 {
		t.Fatalf("resume: %+v", snap)
	}
	fresh, snap := c.Subscribe(0, "")
	if snap.Resumed || len(snap.Replay) != 4 {
		t.Fatalf("fresh view: %+v", snap)
	}
	// A steering message during the run, then the run ends.
	if _, err := c.Prompt(context.Background(), "release", nil, false); err != nil {
		t.Fatal(err)
	}
	next(t, fresh, "agent_settled")
	if _, snap := c.Subscribe(seen.Seq, first.Epoch); snap.Resumed {
		t.Error("resumed although the run's events have left the ring")
	}
}

// A handled prompt (an extension command) starts no run, so nothing may
// wait for agent_settled.
func TestHandledPromptDoesNotLeaveChatRunning(t *testing.T) {
	m, _, bot := setup(t)
	c, _ := m.Create(bot.ID)
	if _, err := c.Prompt(context.Background(), "/cmd", nil, false); err != nil {
		t.Fatal(err)
	}
	if running, _ := c.Running(); running {
		t.Fatal("running after a handled prompt")
	}
}

// pi killed mid-run: the client gets an error event and the next prompt
// starts a new process on the same chat.
func TestCrashAndResume(t *testing.T) {
	m, sp, bot := setup(t)
	c, _ := m.Create(bot.ID)
	sub, _ := c.Subscribe(0, "")
	_, _ = c.Prompt(context.Background(), "die", nil, false)
	ev := next(t, sub, "error")
	if !strings.Contains(string(ev.Data), "killed") {
		t.Errorf("error event: %s", ev.Data)
	}
	if _, err := c.Prompt(context.Background(), "again", nil, false); err != nil {
		t.Fatal(err)
	}
	next(t, sub, "agent_settled")
	if len(sp.spawns) != 2 {
		t.Errorf("spawns: %d", len(sp.spawns))
	}
}

// At most MaxProcs idle processes; one with a run in flight is never
// evicted.
func TestEviction(t *testing.T) {
	m, sp, bot := setup(t)
	m.MaxProcs = 2
	busy, _ := m.Create(bot.ID)
	_, _ = busy.Prompt(context.Background(), "hold", nil, false)
	for i := 0; i < 4; i++ {
		c, _ := m.Create(bot.ID)
		sub, _ := c.Subscribe(0, "")
		_, _ = c.Prompt(context.Background(), "hi", nil, false)
		next(t, sub, "agent_settled")
	}
	// A stopped process ends on its own time (the manager does not wait for
	// it), so on a busy machine one may still be listed here for a moment.
	// It has to reach the limit, and stay there.
	for until := time.Now().Add(5 * time.Second); sp.alive() != 2; {
		if time.Now().After(until) {
			t.Errorf("alive processes: %d, want 2", sp.alive())
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if running, _ := busy.Running(); !running {
		t.Error("the running chat was touched")
	}
	select {
	case <-sp.procs[0].closed:
		t.Error("the running chat's process was stopped")
	default:
	}
}

// An edited profile reaches idle chats at once and a running chat when
// its run settles.
func TestInvalidate(t *testing.T) {
	m, sp, bot := setup(t)
	c, _ := m.Create(bot.ID)
	sub, _ := c.Subscribe(0, "")
	_, _ = c.Prompt(context.Background(), "hold", nil, false)
	next(t, sub, "message_end")
	m.Invalidate(bot.ID)
	if sp.alive() != 1 {
		t.Fatal("a running chat was stopped by a profile edit")
	}
	_ = c.Abort(context.Background())
	next(t, sub, "agent_settled")
	if sp.alive() != 0 {
		t.Error("the stale process survived its run")
	}
}

// A dialog nobody can answer is cancelled instead of blocking pi.
func TestDialogWithoutClientIsCancelled(t *testing.T) {
	m, sp, bot := setup(t)
	c, _ := m.Create(bot.ID)
	if _, err := c.Query(context.Background(), "get_commands"); err != nil {
		t.Fatal(err)
	}
	p := sp.procs[0]
	got := make(chan string, 1)
	go func() {
		// The fake answers unknown commands; read what the manager sends.
		p.emit(`{"type":"extension_ui_request","id":"d1","method":"confirm","title":"x"}`)
		got <- "sent"
	}()
	<-got
	time.Sleep(50 * time.Millisecond)
	c.mu.Lock()
	pending := len(c.dialogs)
	c.mu.Unlock()
	if pending != 0 {
		t.Error("a dialog without a client was left pending")
	}
}

// Stop must stop: the messages queued behind the run are cleared, or pi
// would go on with them, and their text goes back to the clients.
func TestAbortClearsTheQueue(t *testing.T) {
	m, _, bot := setup(t)
	c, _ := m.Create(bot.ID)
	sub, _ := c.Subscribe(0, "")
	_, _ = c.Prompt(context.Background(), "hold", nil, false)
	if d, err := c.Prompt(context.Background(), "also this", nil, false); err != nil || d != "queued" {
		t.Fatalf("queued prompt: %q %v", d, err)
	}
	if err := c.Abort(context.Background()); err != nil {
		t.Fatal(err)
	}
	ev := next(t, sub, "queue_cleared")
	if !strings.Contains(string(ev.Data), "also this") {
		t.Errorf("the cleared text is missing: %s", ev.Data)
	}
	next(t, sub, "agent_settled")
	if running, _ := c.Running(); running {
		t.Error("still running after stop")
	}
}

// A stop pressed while the prompt is still on its way (pi starting,
// attachments being read) cancels the prompt.
func TestAbortBeforeDelivery(t *testing.T) {
	m, _, bot := setup(t)
	c, _ := m.Create(bot.ID)
	m.attach = func(text string, _ []string, _ bool) (string, []pirpc.Image, error) {
		_ = c.Abort(context.Background()) // the user presses stop right now
		return text, nil, nil
	}
	if _, err := c.Prompt(context.Background(), "hello", nil, false); !ErrStopped(err) {
		t.Fatalf("want a stopped error, got %v", err)
	}
	if running, _ := c.Running(); running {
		t.Error("the stopped prompt left the chat running")
	}
}

// seq numbers of another incarnation of the stream do not resume.
func TestEpoch(t *testing.T) {
	m, _, bot := setup(t)
	c, _ := m.Create(bot.ID)
	a, first := c.Subscribe(0, "")
	_, _ = c.Prompt(context.Background(), "hold", nil, false)
	seen := next(t, a, "agent_start")
	if _, snap := c.Subscribe(seen.Seq, first.Epoch); !snap.Resumed {
		t.Error("the same epoch must resume")
	}
	if _, snap := c.Subscribe(seen.Seq, "another"); snap.Resumed {
		t.Error("a seq of another epoch resumed")
	}
	if _, snap := c.Subscribe(seen.Seq, ""); snap.Resumed {
		t.Error("a seq without an epoch resumed")
	}
}

// A draft (a chat nobody wrote in) is not listed; a prompted one is.
func TestPendingLeavesDraftsOut(t *testing.T) {
	m, _, bot := setup(t)
	draft, _ := m.Create(bot.ID)
	used, _ := m.Create(bot.ID)
	_, _ = used.Prompt(context.Background(), "/remember buy milk", nil, false)
	list := m.Pending(bot.ID, nil)
	if len(list) != 1 || list[0].ID != used.ID || list[0].ID == draft.ID {
		t.Fatalf("pending: %+v", list)
	}
	if list[0].Name != "buy milk" {
		t.Errorf("name %q: the slash command belongs to no title", list[0].Name)
	}
}

func TestTitle(t *testing.T) {
	for in, want := range map[string]string{
		"hello   there":                     "hello there",
		"/remember my sister was born 1990": "my sister was born 1990",
		"/compact":                          "/compact",
		"":                                  "Attachment",
		"https://example.org/a/b/?q=1":      "example.org/a/b",
		strings.Repeat("word ", 20):         "word word word word word word word word word wor…",
	} {
		if got := Title(in); got != want {
			t.Errorf("Title(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPromptWithTheSameIDRunsOnce(t *testing.T) {
	m, _, bot := setup(t)
	c, _ := m.Create(bot.ID)
	var runs atomic.Int32
	slow := func() (string, error) {
		runs.Add(1)
		time.Sleep(100 * time.Millisecond) // pi is starting
		return "started", nil
	}
	// The resend arrives while the first copy is still being delivered.
	results := make(chan string, 2)
	for i := 0; i < 2; i++ {
		go func() { d, _ := c.Once("a", slow); results <- d }()
	}
	if a, b := <-results, <-results; a != "started" || b != "started" || runs.Load() != 1 {
		t.Fatalf("dispositions %q %q after %d runs", a, b, runs.Load())
	}
	if d, _ := c.Once("a", slow); d != "started" || runs.Load() != 1 {
		t.Error("a later resend ran again")
	}
	// Without an id nothing is remembered, and a failure is not either.
	_, _ = c.Once("", slow)
	_, _ = c.Once("", slow)
	if runs.Load() != 3 {
		t.Errorf("runs without id: %d", runs.Load()-1)
	}
	fail := func() (string, error) { return "", errors.New("no") }
	if _, err := c.Once("b", fail); err == nil {
		t.Fatal("no error")
	}
	if d, err := c.Once("b", slow); err != nil || d != "started" {
		t.Errorf("a resend after a failure must try again: %q %v", d, err)
	}
}

// The replay of a run is bounded: a run that never settles must not
// grow the server, and a client from before the bound gets the history.
func TestRingIsBounded(t *testing.T) {
	m, sp, bot := setup(t)
	c, _ := m.Create(bot.ID)
	first, snap0 := c.Subscribe(0, "")
	if _, err := c.Prompt(context.Background(), "hold", nil, false); err != nil {
		t.Fatal(err)
	}
	at := next(t, first, "agent_start").Seq
	first.Unsubscribe()
	big := strings.Repeat("x", 1<<20)
	for i := 0; i < 40; i++ {
		sp.procs[0].emit(`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"` + big + `"}}`)
	}
	sp.procs[0].emit(`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"last"}}`)
	deadline := time.Now().Add(3 * time.Second)
	for {
		sub, snap := c.Subscribe(at, snap0.Epoch)
		sub.Unsubscribe()
		if n := len(snap.Replay); n > 0 && strings.Contains(string(snap.Replay[n-1].Data), `"last"`) {
			size := 0
			for _, ev := range snap.Replay {
				size += len(ev.Data)
			}
			if size > maxRingBytes+2<<20 || snap.Resumed {
				t.Errorf("replay of %d MB, resumed %v", size>>20, snap.Resumed)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the events did not arrive")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A spawn that hangs must not freeze what lists the chats.
func TestHungStartDoesNotBlockTheLists(t *testing.T) {
	dir := t.TempDir()
	store, _ := bots.NewStore(dir, noHome{})
	bot, _ := store.Create(bots.Bot{Name: "Ada"})
	root, _ := os.OpenRoot(dir)
	t.Cleanup(func() { root.Close() })
	hang := &hangingSpawner{release: make(chan struct{}), proc: newFakePi()}
	m := NewManager(hang, store, sessions.NewStore(root), nil)
	c, _ := m.Create(bot.ID)
	go func() { _, _ = c.Prompt(context.Background(), "hi", nil, false) }()
	time.Sleep(50 * time.Millisecond)
	done := make(chan struct{})
	go func() {
		m.Live(bot.ID)
		m.Sweep()
		m.Invalidate(bot.ID)
		sub, _ := c.Subscribe(0, "")
		sub.Unsubscribe()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Error("blocked while a spawn hangs")
	}
	// Deleted while starting: the process that finally comes is killed.
	m.Close(c.ID)
	close(hang.release)
	select {
	case <-hang.proc.closed:
	case <-time.After(2 * time.Second):
		t.Error("the process of a deleted chat was left running")
	}
}

type hangingSpawner struct {
	release chan struct{}
	proc    *fakePi
}

func (s *hangingSpawner) Spawn(*runner.Spawn) (Proc, error) {
	<-s.release
	return s.proc, nil
}

// A client recognises its own message by the id it gave it, in the
// order pi delivers: the starting prompt, steering, then follow-ups.
func TestUserMessagesCarryTheSendersID(t *testing.T) {
	m, _, bot := setup(t)
	chat, _ := m.Create(bot.ID)
	sub, _ := chat.Subscribe(0, "")
	defer sub.Unsubscribe()
	ctx := context.Background()
	send := func(id, text string, followUp bool) {
		t.Helper()
		if _, err := chat.PromptAs(ctx, id, text, nil, followUp); err != nil {
			t.Fatal(err)
		}
	}
	send("a", "hold", false)
	send("later", "after the run", true)
	send("", "from a client without ids", false)
	send("b", "flush", false)

	var got []string
	for len(got) < 8 {
		var ev Event
		select {
		case ev = <-sub.C:
		case <-time.After(3 * time.Second):
			t.Fatalf("timeout; got %v", got)
		}
		var rec struct {
			Type     string
			ClientID string `json:"client_id"`
			Message  struct{ Role string }
		}
		_ = json.Unmarshal(ev.Data, &rec)
		if rec.Message.Role == "user" {
			got = append(got, rec.Type[len("message_"):]+":"+rec.ClientID)
		}
	}
	want := "start:a end:a start: end: start:b end:b start:later end:later"
	if strings.Join(got, " ") != want {
		t.Errorf("got  %s\nwant %s", strings.Join(got, " "), want)
	}
}

// Sweep stops what nobody uses and leaves alone what is running or
// watched.
func TestSweep(t *testing.T) {
	m, sp, bot := setup(t)
	m.IdleAfter = 0
	ctx := context.Background()
	settled := func() *Chat {
		c, _ := m.Create(bot.ID)
		sub, _ := c.Subscribe(0, "")
		_, _ = c.Prompt(ctx, "hi", nil, false)
		next(t, sub, "agent_settled")
		sub.Unsubscribe()
		return c
	}
	idle, watched := settled(), settled()
	sub, _ := watched.Subscribe(0, "")
	defer sub.Unsubscribe()
	busy, _ := m.Create(bot.ID)
	_, _ = busy.Prompt(ctx, "hold", nil, false)

	time.Sleep(5 * time.Millisecond) // lastUsed must lie in the past
	m.Sweep()
	gone := func(i int) bool {
		select {
		case <-sp.procs[i].closed:
			return true
		case <-time.After(time.Second):
			return false
		}
	}
	if !gone(0) {
		t.Error("the idle chat's process is still there")
	}
	if n := sp.alive(); n != 2 {
		t.Errorf("alive: %d, want the watched and the running one", n)
	}
	// The stopped chat starts again with its next message.
	sub2, _ := idle.Subscribe(0, "")
	defer sub2.Unsubscribe()
	if _, err := idle.Prompt(ctx, "again", nil, false); err != nil {
		t.Fatal(err)
	}
	next(t, sub2, "agent_settled")
}

// /thinking changes the level for the chat and every client hears it;
// a word that is no level is the request's fault, and a running chat
// is busy.
func TestThinkingLevel(t *testing.T) {
	m, _, bot := setup(t)
	c, _ := m.Create(bot.ID)
	a, _ := c.Subscribe(0, "")
	if err := c.SetThinking(context.Background(), " High "); err != nil {
		t.Fatal(err)
	}
	if ev := next(t, a, "thinking_changed"); !strings.Contains(string(ev.Data), `"thinking":"high"`) {
		t.Errorf("%s", ev.Data)
	}
	if err := c.SetThinking(context.Background(), "enormous"); !ErrInvalid(err) {
		t.Errorf("an unknown level: %v", err)
	}
	_, _ = c.Prompt(context.Background(), "hold", nil, false)
	next(t, a, "agent_start")
	if err := c.SetThinking(context.Background(), "low"); !ErrBusy(err) {
		t.Errorf("while answering: %v", err)
	}
}

// A deleted chat's files go to the trash right after Close: pi must be
// gone by then, or it writes its session again where the bot was.
func TestCloseWaitsForPi(t *testing.T) {
	m, sp, bot := setup(t)
	c, _ := m.Create(bot.ID)
	a, _ := c.Subscribe(0, "")
	_, _ = c.Prompt(context.Background(), "hold", nil, false)
	next(t, a, "agent_start")
	m.CloseBot(bot.ID)
	sp.mu.Lock()
	pi := sp.procs[0]
	sp.mu.Unlock()
	select {
	case <-pi.exited:
	default:
		t.Fatal("Close returned while pi was still there")
	}
	if _, err := c.Prompt(context.Background(), "again", nil, false); err == nil {
		t.Error("a deleted chat took a prompt")
	}
}

// A prompt that was delivered is not run again when its id comes back
// after the server forgot the chat (a restart, an idle drop).
func TestOnceSurvivesARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "acks.json")
	m, _, bot := setup(t)
	m.Acks = OpenAckLog(path)
	c, _ := m.Create(bot.ID)
	runs := 0
	deliver := func() (string, error) { runs++; return "run", nil }
	if d, err := c.Once("id-1", deliver); err != nil || d != "run" {
		t.Fatal(d, err)
	}
	// The same chat id in a new manager, as after a restart.
	m2, _, _ := setup(t)
	m2.Acks = OpenAckLog(path)
	c2 := m2.get(bot.ID, c.ID, true)
	if d, err := c2.Once("id-1", deliver); err != nil || d != "run" || runs != 1 {
		t.Fatalf("resend after a restart: %q %v, delivered %d times", d, err, runs)
	}
	if _, err := c2.Once("id-2", deliver); err != nil || runs != 2 {
		t.Fatalf("another id must run: %v, %d", err, runs)
	}
	// A failed delivery is not remembered.
	if _, err := c2.Once("id-3", func() (string, error) { return "", errors.New("no") }); err == nil {
		t.Fatal("want the error")
	}
	if _, ok := m2.Acks.seenBefore(c.ID, "id-3"); ok {
		t.Error("a failed delivery was remembered")
	}
}
