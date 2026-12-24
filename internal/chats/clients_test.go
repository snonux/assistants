package chats

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/pirpc"
	"git.buetow.org/assistants/internal/sessions"
)

// What happens when several clients use one chat at the same time.

func ctxFor(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// Messages that arrive together all get through, in their order, and
// each is echoed with its own sender's id.
func TestMessagesOfSeveralClientsArriveInOrder(t *testing.T) {
	m, sp, bot := setup(t)
	c, _ := m.Create(bot.ID)
	var wg sync.WaitGroup
	for i := range 8 {
		text := fmt.Sprintf("m%d", i)
		if i == 0 {
			text = "hold"
		}
		turn := c.TakeTurn()
		wg.Go(func() {
			defer turn.Done()
			if err := turn.Wait(ctxFor(t)); err != nil {
				t.Error(err)
			}
			if _, err := c.PromptAs(ctxFor(t), "id-"+text, text, nil, false); err != nil {
				t.Errorf("%s: %v", text, err)
			}
		})
	}
	wg.Wait()
	c.mu.Lock()
	defer c.mu.Unlock()
	if want := []string{"m1", "m2", "m3", "m4", "m5", "m6", "m7"}; !slices.Equal(sp.procs[0].steering, want) {
		t.Errorf("pi got %v", sp.procs[0].steering)
	}
	if !c.running {
		t.Error("the run is in flight")
	}
}

// A stop is meant for the messages that still wait for their turn too.
func TestStopReachesAMessageThatWaitsForItsTurn(t *testing.T) {
	m, _, bot := setup(t)
	c, _ := m.Create(bot.ID)
	first, second := c.TakeTurn(), c.TakeTurn()
	_ = c.Abort(ctxFor(t))
	first.Done()
	if err := second.Wait(ctxFor(t)); !ErrStopped(err) {
		t.Errorf("got %v", err)
	}
	second.Done()
}

// A message for the run in flight that reaches pi just after that run
// ended starts the next one. The chat must know.
func TestMessageThatArrivesAsTheRunEnds(t *testing.T) {
	m, _, bot := setup(t)
	c, _ := m.Create(bot.ID)
	sub, _ := c.Subscribe(0, "")
	defer sub.Unsubscribe()
	_, _ = c.PromptAs(ctxFor(t), "a", "hold", nil, false)
	if d, err := c.PromptAs(ctxFor(t), "b", "late", nil, false); err != nil || d != "started" {
		t.Fatal(d, err)
	}
	next(t, sub, "agent_settled")
	next(t, sub, "agent_start")
	if ev := next(t, sub, "message_end"); !strings.Contains(string(ev.Data), `"client_id":"b"`) {
		t.Errorf("the sender does not get its message back: %s", ev.Data)
	}
	if on, _ := c.Running(); !on {
		t.Error("an answer is being written and the chat counts as idle")
	}
	other, snap := c.Subscribe(0, "")
	defer other.Unsubscribe()
	if !snap.Running || len(snap.Replay) != 3 {
		t.Errorf("another client gets running=%v and %d events", snap.Running, len(snap.Replay))
	}
}

// A refused prompt must not end a run that another client started.
func TestRefusedPromptLeavesTheRunAlone(t *testing.T) {
	m, _, bot := setup(t)
	c, _ := m.Create(bot.ID)
	_, _ = c.Prompt(ctxFor(t), "hold", nil, false)
	if d, err := c.Prompt(ctxFor(t), "/cmd", nil, false); err != nil || d != "handled" {
		t.Fatal(d, err)
	}
	if on, _ := c.Running(); !on {
		t.Error("the run is still in flight")
	}
}

// One client compacts, another writes: the message waits, and arrives.
func TestPromptWaitsForACompaction(t *testing.T) {
	m, sp, bot := setup(t)
	c, _ := m.Create(bot.ID)
	_, _ = c.Query(ctxFor(t), "get_commands") // starts pi
	pi := sp.procs[0]
	pi.holdCompact = true
	compacted := make(chan error, 1)
	go func() { compacted <- c.Compact(context.Background()) }()
	id := <-pi.bash
	sent := make(chan error, 1)
	go func() { _, err := c.Prompt(context.Background(), "hold", nil, false); sent <- err }()
	select {
	case err := <-sent:
		t.Fatalf("sent into the compaction: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	pi.emit(`{"id":"` + id + `","type":"response","command":"compact","success":true,"data":{}}`)
	if err := <-compacted; err != nil {
		t.Error(err)
	}
	if err := <-sent; err != nil {
		t.Error(err)
	}
	if err := c.Compact(ctxFor(t)); !ErrBusy(err) {
		t.Errorf("a compaction would stop the other client's run: %v", err)
	}
}

// pi dies with a message in its queue. The sender was told "queued"; sent
// again under the same id, it must run and not be waved through.
func TestQueuedMessageOfADeadProcessRunsWhenSentAgain(t *testing.T) {
	m, sp, bot := setup(t)
	m.Acks = OpenAckLog(filepath.Join(t.TempDir(), "acks.json"))
	c, _ := m.Create(bot.ID)
	sub, _ := c.Subscribe(0, "")
	defer sub.Unsubscribe()
	send := func(id, text string) (string, error) {
		return c.Once(id, func() (string, error) { return c.PromptAs(ctxFor(t), id, text, nil, false) })
	}
	_, _ = send("a", "hold")
	if d, _ := send("b", "me too"); d != "queued" {
		t.Fatal(d)
	}
	sp.procs[0].emit(`{"type":"runner_exit","code":137}`)
	next(t, sub, "error")
	if d, err := send("b", "hold"); err != nil || d != "started" || len(sp.procs) != 2 {
		t.Errorf("sent again: %q %v, %d processes", d, err, len(sp.procs))
	}
	if d, err := send("a", "hold"); err != nil || d != "started" || len(sp.procs) != 2 {
		t.Errorf("a message that was shown is not run twice: %q %v", d, err)
	}
}

// A stop empties the queue. A client that was away then hears it when it
// asks for its message.
func TestQueuedMessageThatWasStoppedSaysSo(t *testing.T) {
	m, _, bot := setup(t)
	path := filepath.Join(t.TempDir(), "acks.json")
	m.Acks = OpenAckLog(path)
	c, _ := m.Create(bot.ID)
	_, _ = c.Prompt(ctxFor(t), "hold", nil, false)
	send := func() error {
		_, err := c.Once("b", func() (string, error) { return c.PromptAs(ctxFor(t), "b", "wait", nil, false) })
		return err
	}
	if err := send(); err != nil {
		t.Fatal(err)
	}
	_ = c.Abort(ctxFor(t))
	if err := send(); !ErrStopped(err) {
		t.Errorf("in memory: %v", err)
	}
	m.Acks.flush()
	c.acks, m.Acks = nil, OpenAckLog(path)
	if err := send(); !ErrStopped(err) {
		t.Errorf("after a restart: %v", err)
	}
}

// A device that opens the chat in the middle of a long run gets every
// message of it, whole, however many pieces they were streamed in.
func TestJoiningALongRunMissesNothing(t *testing.T) {
	m, sp, bot := setup(t)
	c, _ := m.Create(bot.ID)
	sub, snap := c.Subscribe(0, "")
	_, _ = c.Prompt(ctxFor(t), "hold", nil, false)
	next(t, sub, "agent_start")
	pi := sp.procs[0]
	var middle int64
	for i := range 3 {
		pi.emit(`{"type":"message_start","message":{"role":"assistant","content":[]}}`)
		for range 1000 {
			pi.emit(`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"x"}}`)
		}
		middle = next(t, sub, "message_update").Seq
		pi.emit(fmt.Sprintf(`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"answer %d"}]}}`, i))
		next(t, sub, "message_end")
	}
	pi.emit(`{"type":"turn_end"}`)
	next(t, sub, "turn_end")
	late, all := c.Subscribe(0, "")
	defer late.Unsubscribe()
	ends := 0
	for _, ev := range all.Replay {
		if ev.kind == "message_update" {
			t.Fatal("a piece of a message that is there as a whole")
		}
		if strings.Contains(string(ev.Data), "answer ") {
			ends++
		}
	}
	if ends != 3 || all.Trimmed != 0 {
		t.Errorf("%d of 3 answers, %d trimmed", ends, all.Trimmed)
	}
	if _, back := c.Subscribe(middle, snap.Epoch); !back.Resumed {
		t.Error("a client that saw half a message resumes")
	}
}

// What the bound does push out is counted, for the history to fill in.
func TestTrimmedMessagesAreCounted(t *testing.T) {
	c := &Chat{running: true}
	big := strings.Repeat("x", 6<<20)
	for range 4 {
		data := []byte(`{"type":"message_end","message":{"role":"toolResult","content":"` + big + `"}}`)
		c.emitLocked("message_end", data, true)
	}
	if len(c.ring) != 2 || c.trimmed != 2 {
		t.Errorf("%d in the ring, %d trimmed", len(c.ring), c.trimmed)
	}
}

// The last client leaves and pi's question is withdrawn. One that comes
// back finds the question in the replay, and must find its end there too.
func TestWithdrawnDialogIsClosedInTheReplay(t *testing.T) {
	m, sp, bot := setup(t)
	c, _ := m.Create(bot.ID)
	sub, snap := c.Subscribe(0, "")
	_, _ = c.Prompt(ctxFor(t), "hold", nil, false)
	at := next(t, sub, "agent_start").Seq
	next(t, sub, "message_end")
	sp.procs[0].emit(`{"type":"extension_ui_request","id":"q1","method":"confirm","title":"Sure?"}`)
	next(t, sub, "extension_ui_request")
	sub.Unsubscribe() // while pi may still be writing: it must not wait for that
	_, back := c.Subscribe(at, snap.Epoch)
	if last := back.Replay[len(back.Replay)-1]; last.kind != "dialog_closed" || !strings.Contains(string(last.Data), "q1") {
		t.Errorf("the replay ends with %s", last.Data)
	}
}

// All clients show the level chosen in the chat; a pi that is started
// again (idle for a while, the bot edited) must think at it.
func TestRestartedChatKeepsItsThinkingLevel(t *testing.T) {
	m, sp, bot, home := setupIn(t)
	id := "aaaaaaaa-0000-0000-0000-000000000001"
	dir := filepath.Join(home, filepath.FromSlash(sessions.Dir(bot.ID)))
	_ = os.MkdirAll(dir, 0o755)
	lines := `{"type":"session","version":3,"id":"` + id + `","timestamp":"2026-12-18T10:00:00.000Z"}` + "\n" +
		`{"type":"thinking_level_change","id":"t1","parentId":null,"timestamp":"2026-12-18T10:00:01.000Z","thinkingLevel":"high"}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "2026-12-18T10-00-00-000Z_"+id+".jsonl"), []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := m.Open(bot.ID, id)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = c.Query(ctxFor(t), "get_commands")
	if got := sp.last().Thinking; got != "high" {
		t.Errorf("started at %q", got)
	}
}

// A client deletes the chat of a scheduled task that is running: the task
// ends with it instead of waiting for its time limit.
func TestDeletingAChatEndsTheWaitForItsRun(t *testing.T) {
	m, _, bot := setup(t)
	c, _ := m.Create(bot.ID)
	_, _ = c.Prompt(ctxFor(t), "hold", nil, false)
	waited := make(chan error, 1)
	go func() { waited <- c.Wait(ctxFor(t)) }()
	time.Sleep(20 * time.Millisecond)
	m.Close(c.ID)
	if err := <-waited; err == nil || !strings.Contains(err.Error(), "deleted") {
		t.Errorf("got %v", err)
	}
}

// The server is killed with a message taken and not read. The client
// sends it again to the next server, which must run it.
func TestAckLogForgetsWhatACrashLost(t *testing.T) {
	path := filepath.Join(t.TempDir(), "acks.json")
	l := OpenAckLog(path)
	l.record("c", "lost", "queued")
	l.record("c", "read", "started")
	l.shown("c", "read", Stamp{Ms: 42})
	l.shown("c", "early", Stamp{42, 1}) // shown before the answer was noted
	l.record("c", "command", "handled")
	l.flush()
	l = OpenAckLog(path)
	if _, ok := l.seenBefore("c", "lost"); ok {
		t.Error("nobody will ever answer it")
	}
	for id, want := range map[string]string{"read": "started", "early": "started", "command": "handled"} {
		if d, ok := l.seenBefore("c", id); !ok || d != want {
			t.Errorf("%s: %q %v", id, d, ok)
		}
	}
	if got := l.senders("c"); len(got) != 2 || got[Stamp{Ms: 42}] != "read" || got[Stamp{42, 1}] != "early" {
		t.Errorf("senders: %v", got)
	}
}

// pi writes and does not read while the last client leaves. Withdrawing
// its question must not wait for it: the chat would be locked for good.
func TestLeavingDoesNotWaitForAPiThatDoesNotRead(t *testing.T) {
	r, w := io.Pipe() // nobody reads r
	defer r.Close()
	in, out := io.Pipe()
	defer out.Close()
	rpc := pirpc.New(in, w, func(*pirpc.Record) {})
	c := &Chat{rpc: rpc, dialogs: map[string]bool{"q1": true, "q2": true}}
	left := make(chan struct{})
	go func() {
		c.mu.Lock()
		c.cancelDialogsLocked()
		c.mu.Unlock()
		close(left)
	}()
	select {
	case <-left:
	case <-time.After(3 * time.Second):
		t.Fatal("the chat is locked while pi does not read")
	}
}
