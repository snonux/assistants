package chats

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"git.buetow.org/assistants/internal/pirpc"
	"git.buetow.org/assistants/internal/runner"
	"git.buetow.org/assistants/internal/sessions"
)

// Event is one record sent to the clients of a chat. Seq numbers rise by
// one per event within a chat, so a client that reconnects can say what
// it saw last.
type Event struct {
	ID     string    `json:"event_id,omitempty"`
	At     time.Time `json:"recorded_at"`
	Run    string    `json:"run_id,omitempty"`
	Origin string    `json:"origin,omitempty"`

	Seq  int64           `json:"seq"`
	Data json.RawMessage `json:"event"`
	kind string          // the event's type, for the ring
}

// subBuffer is how far a client may fall behind before it is dropped. A
// dropped client reconnects and resumes; a blocked one would stall pi
// for everybody.
const subBuffer = 2048

// Sub is one client's view of a chat.
type Sub struct {
	C chan Event // closed when the client was dropped or the chat ended
	// Reason says why C was closed by the server: "lagging" (reconnect
	// and resume) or "deleted" (the chat is gone); for a temporary chat
	// also "expired" and "lost". Read it after C closed.
	Reason string
	// Message is a sentence to show with the reason; set for the end of
	// a temporary chat.
	Message string
	chat    *Chat
}

// Chat is one conversation. It outlives its pi process: the process is
// started on demand and may be gone (evicted while idle, crashed, or
// restarted after a profile edit) while clients stay subscribed.
type Chat struct {
	timeline  timeline
	laptop    *laptopRun
	BotID, ID string
	// Temp marks a temporary chat (see temp.go). Set when the chat is
	// made, before anybody else holds it, and never changed.
	Temp  bool
	group bool // hidden temporary child used for one text-only reply
	m     *Manager

	// An import must wait for RPC commands even between ensure and delivery.
	commands sync.RWMutex
	// settings is held for a change of the model or the thinking level:
	// with two clients at it, what pi took last must be what all are told
	// last. Taken before mu.
	settings sync.Mutex
	// cancelling counts the withdrawn questions pi has not been told yet.
	cancelling atomic.Int32
	mu         sync.Mutex
	proc       Proc
	rpc        *pirpc.Client
	// epoch names this incarnation of the chat's event stream. seq starts
	// again at zero when the server restarts or a swept chat is opened
	// again; a client that resumes with a seq of another epoch would be
	// dropped into the middle of a run it never saw the start of.
	epoch      string
	model      string        // "provider/id" in effect; known once pi has been started
	prompted   bool          // a message was sent: the chat is more than a draft
	aborts     int           // counts Abort calls, so a prompt still on its way can notice one
	compacting bool          // a manual compaction is in flight
	compacted  chan struct{} // closed when that one is over
	lastTurn   chan struct{} // closed when the newest prompt so far is delivered (see Turn)
	acks       []*ack        // the last prompts by client id, to answer a resend without running it twice
	starting   chan struct{} // closed when the start in progress is over; nil when none is
	gone       bool          // the chat was deleted: it must not start a process again
	ringBytes  int           // size of the events in ring
	expecting  []*expected   // prompts sent to pi whose user message has not appeared yet, oldest first
	echo       string        // client id of the user message between its message_start and message_end
	seq        int64
	ring       []Event // events of the run in flight, for clients that reconnect
	trimmed    int     // messages of the run that ring no longer holds
	running    bool
	live       bool      // pi has begun the run in flight (its agent_start was seen)
	shown      Stamp     // the newest user message pi has shown
	lateRun    bool      // the run was noticed by its agent_start; its first message dates it
	shell      bool      // a command of the user (!ls) is in flight: no run, but pi is in use
	runStart   time.Time // when the run in flight began
	stale      bool      // the profile changed: restart pi once the run settles
	named      bool      // the chat has a display name
	name       string
	subs       map[*Sub]struct{}
	dialogs    map[string]bool // dialog requests no client has answered yet
	lastUsed   time.Time
	created    time.Time
	meter      meter // times the model request in flight, for the answer's stats
	// over is closed when the run in flight has ended, however it ended;
	// nil while there is none. It is what Wait waits on, so that a
	// caller without a client (a scheduled task) need not subscribe.
	over chan struct{}
	died string // why the last run ended without settling; "" when it settled
	// unattended marks a run the server started by itself (RunOnce):
	// set before its prompt, cleared when the run is over.
	unattended bool
	// ticket names the chat's pi to the server's tool routes; made at
	// the first start that needs one. Guarded by the manager's lock.
	ticket string
	// uid is the Linux user the chat's pi runs as, as the runner said
	// at its last start; 0 unknown. uidKnown says that the runner has
	// said it at all: before that a ticket is not checked against a
	// caller (and, with one user per bot, is refused). Guarded by the
	// manager's lock.
	uid      int
	uidKnown bool
	// A chat branched at another chat's first message has nothing to
	// copy, so no file: it starts as a draft that remembers the name it
	// gets with its first message and the model its origin was using.
	presetName, presetModel, presetThinking string
	// Of a temporary chat: when something was last said in it, which is
	// what its end is counted from, and whether an answer was written
	// (pi has made its session file by then).
	active   time.Time
	answered bool
}

// hasAnswer reports whether an answer was written in this chat since
// the server knows it.
func (c *Chat) hasAnswer() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.answered
}

// Snapshot is what a subscriber needs to draw the chat before live
// events arrive.
type Snapshot struct {
	Epoch   string    // the stream's incarnation; seq numbers count within it
	Model   string    // "provider/id" in effect, "" while no pi has run yet
	Running bool      // a run is in flight
	Seq     int64     // the last event sent so far
	Since   time.Time // start of the run in flight; history from then on comes as events
	Replay  []Event   // the run's events so far, after the requested seq
	// Trimmed is how many messages of the run in flight are not in Replay
	// any more (see trimRingLocked): the history has them.
	Trimmed int
	At      time.Time // the moment of the snapshot
	Resumed bool      // Replay continues exactly where the client left off
}

// Subscribe attaches a client. since is the last seq the client has
// seen in the given epoch, 0 for a fresh view. The snapshot and the
// subscription are taken under one lock, so no event falls between them.
func (c *Chat) Subscribe(since int64, epoch string) (*Sub, Snapshot) {
	c.mu.Lock()
	defer c.mu.Unlock()
	sub := &Sub{C: make(chan Event, subBuffer), chat: c}
	c.subs[sub] = struct{}{}
	c.lastUsed = time.Now()
	snap := Snapshot{Epoch: c.epoch, Model: c.model, Running: c.running, Seq: c.seq, Since: c.runStart, Trimmed: c.trimmed, At: time.Now()}
	// A client resumes when nothing it missed has left the ring: either
	// it is up to date, or the ring still starts at or before its seq.
	first := c.seq + 1
	if len(c.ring) > 0 {
		first = c.ring[0].Seq
	}
	snap.Resumed = epoch == c.epoch && since > 0 && since <= c.seq && since+1 >= first
	for _, ev := range c.ring {
		if !snap.Resumed || ev.Seq > since {
			snap.Replay = append(snap.Replay, ev)
		}
	}
	return sub, snap
}

// Unsubscribe detaches a client. Dialogs nobody is left to answer are
// cancelled, or the extension that asked would wait forever.
func (s *Sub) Unsubscribe() {
	c := s.chat
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.subs[s]; ok {
		delete(c.subs, s)
		close(s.C)
	}
	// Also for one that was dropped as too slow before it left.
	if len(c.subs) == 0 {
		c.cancelDialogsLocked()
	}
}

// StartedAfter returns the start of the newest run if that began after
// at: whoever read the history since then may hold messages of the run
// that also come as events.
func (c *Chat) StartedAfter(at time.Time) (time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.runStart, c.runStart.After(at)
}

// Senders are the client ids of the chat's user messages, as far as the
// server knows them. Nil for a
// temporary chat, of which nothing is noted.
func (c *Chat) Senders() map[Stamp]string {
	if c.Temp {
		return nil
	}
	return c.m.Acks.senders(c.ID)
}

// cancelDialogsLocked closes the open questions, for pi and on every
// screen: one that shows the question later (from the replay) must also
// see that it is closed.
func (c *Chat) cancelDialogsLocked() {
	for id := range c.dialogs {
		c.cancelDialogLocked(id)
		delete(c.dialogs, id)
		c.noteLocked(true, "dialog_closed", map[string]any{"id": id})
	}
}

// cancelDialogLocked tells pi that nobody answers a question. It does not
// write under the lock: pi may be busy writing itself, and what it writes
// is only read by who gets this lock. Both would wait for ever, and every
// client of the chat with them. A pi that asks and asks and never reads
// does not get more than maxDialogs of these waiting.
func (c *Chat) cancelDialogLocked(id string) {
	if c.rpc == nil || c.cancelling.Load() >= maxDialogs {
		return
	}
	rpc := c.rpc
	c.cancelling.Add(1)
	go func() {
		defer c.cancelling.Add(-1)
		_ = rpc.Send(map[string]any{"type": "extension_ui_response", "id": id, "cancelled": true})
	}()
}

// emitLocked numbers an event and hands it to every subscriber.
func (c *Chat) emitLocked(kind string, data json.RawMessage, keep bool) {
	c.seq++
	ev := c.stamp(kind, data)
	if keep {
		c.ring = append(c.ring, ev)
		c.ringBytes += len(data)
		c.trimRingLocked()
	}
	for sub := range c.subs {
		select {
		case sub.C <- ev:
		default: // too far behind: drop it, it will reconnect and resume
			delete(c.subs, sub)
			sub.Reason = "lagging"
			close(sub.C)
		}
	}
}

// listedLocked tells that the chat's line in the lists has changed. A
// temporary chat is in no list, and the group's replies are not chats.
func (c *Chat) listedLocked() {
	if c.m.OnChange != nil && !c.Temp && !c.group {
		c.m.OnChange(c.BotID)
	}
}

// noteLocked emits an event of the server's own making (pi's events
// pass through onRecord): starting, model_changed, queue_cleared,
// dialog_closed. keep puts it in the run's replay.
func (c *Chat) noteLocked(keep bool, typ string, fields map[string]any) {
	rec := map[string]any{"type": typ}
	for k, v := range fields {
		rec[k] = v
	}
	data, _ := json.Marshal(rec)
	c.emitLocked(typ, data, keep && c.running)
}

// Notify shows feedback about an owner action that did not start Pi.
func (c *Chat) Notify(message string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.noteLocked(false, "extension_ui_request", map[string]any{"method": "notify", "message": message})
}

// RunStartedIn tells the clients of this chat that what was asked for
// here is being done in another chat of the bot (a missed scheduled run).
func (c *Chat) RunStartedIn(chatID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.noteLocked(false, "run_chat", map[string]any{"chat": chatID})
}

// maxDialogs is how many dialogs of a chat may wait for an answer.
const maxDialogs = 16

// dialogMethods are the extension UI requests that wait for an answer.
var dialogMethods = map[string]bool{"select": true, "confirm": true, "input": true, "editor": true}

// onRecord takes everything pi writes that is not a command response.
// It runs on the rpc reader goroutine and must not block.
func (c *Chat) onRecord(rpc *pirpc.Client, rec *pirpc.Record) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.rpc != rpc {
		return // a process that was already replaced
	}
	if rec == nil {
		c.endedLocked("")
		return
	}
	switch rec.Type {
	case "runner_exit":
		c.Observe("runner_exit")
		var exit runner.Exit
		_ = json.Unmarshal(rec.Raw, &exit)
		c.endedLocked(exitMessage(exit))
		return
	case "extension_ui_request":
		if c.dialogLocked(rec) {
			c.Observe("extension_ui_request")
			return
		}
	case "agent_start":
		c.runSeenLocked()
	case "session_info_changed":
		var info struct{ Name string }
		_ = json.Unmarshal(rec.Raw, &info)
		c.name, c.named = info.Name, info.Name != ""
		c.listedLocked()
	}
	data, ok := slim(rec)
	if !ok {
		c.Observe("internal." + eventKind(rec.Type))
		return
	}
	if timing, done := c.meter.observe(rec, time.Now()); done {
		data = sessions.EventWithStats(data, timing)
	}
	c.noteAnswerLocked(rec.Type, data)
	if rec.Type == "message_start" {
		c.datedLocked(messageOf(data))
	}
	c.foldRingLocked(rec.Type)
	c.emitLocked(rec.Type, c.echoLocked(rec, data), c.running)
	if rec.Type == "agent_settled" {
		c.settledLocked()
	}
}

// dialogLocked tracks a dialog request, or answers it at once when no
// client is attached. It reports whether the record was consumed.
func (c *Chat) dialogLocked(rec *pirpc.Record) bool {
	var req struct{ Method string }
	_ = json.Unmarshal(rec.Raw, &req)
	if !dialogMethods[req.Method] {
		return false
	}
	if len(c.subs) == 0 {
		c.cancelDialogLocked(rec.ID)
		return true
	}
	if len(c.dialogs) >= maxDialogs {
		// More open questions than a person answers: refuse, so the
		// agent side cannot grow this map without end.
		c.cancelDialogLocked(rec.ID)
		return true
	}
	c.dialogs[rec.ID] = true
	return false
}

// settledLocked ends a run: its events are in the session file now, so
// the ring is dropped. agent_settled, not agent_end, is the end: after
// agent_end pi may still retry, compact or take a queued message.
func (c *Chat) settledLocked() {
	c.running, c.live, c.lateRun = false, false, false
	c.runOverLocked()
	c.ring, c.ringBytes, c.trimmed = nil, 0, 0
	// Nothing is queued once pi has settled. What pi has not answered yet
	// is another matter: it starts the next run (see runSeenLocked).
	c.expecting = slices.DeleteFunc(c.expecting, func(p *expected) bool { return p.returned })
	c.echo = ""
	c.lastUsed = time.Now()
	c.touchLocked() // a temporary chat's time counts from its last answer
	c.listedLocked()
	if c.stale && !c.inUseLocked() {
		c.stopLocked()
	}
}

// endedLocked handles a pi that is gone. Clients are told, and the chat
// stays: the next prompt starts a new process on the same session file.
func (c *Chat) endedLocked(reason string) {
	wasRunning := c.running
	if c.proc != nil {
		// The stream ended, but not always because pi did: a record
		// over the size limit stops the reader while pi runs on.
		_ = c.proc.Kill()
	}
	c.proc, c.rpc = nil, nil
	c.cancelDialogsLocked()
	c.running, c.live, c.lateRun, c.stale = false, false, false, false
	c.ring, c.ringBytes, c.trimmed = nil, 0, 0
	c.loseLocked()
	c.compactedLocked()
	if wasRunning {
		c.died = strings.TrimSpace("the assistant stopped unexpectedly " + reason)
		c.listedLocked()
	}
	c.runOverLocked()
	if wasRunning || reason != "" {
		// One fixed sentence for the user; what the process said last is
		// a detail for whoever wants to look.
		data, _ := json.Marshal(map[string]any{"type": "error", "code": "process_died", "fatal": true,
			"message": "The assistant stopped unexpectedly. Send your message again to continue.", "detail": reason})
		c.emitLocked("error", data, false)
	}
}

// exitMessage is the detail of a failed exit: the last line pi wrote to
// its stderr.
func exitMessage(e runner.Exit) string {
	if e.Code == 0 {
		return ""
	}
	msg := fmt.Sprintf("exit code %d", e.Code)
	if s := strings.TrimSpace(e.Stderr); s != "" {
		lines := strings.Split(s, "\n")
		msg += ": " + lines[len(lines)-1]
	}
	return msg
}

// slim drops what clients do not need from the largest records: the
// system prompt, the message lists that agent_end and turn_end repeat
// (clients already got each message on its own), and inline image data
// (a client loads an attachment by its id instead; see sessions.Lean).
func slim(rec *pirpc.Record) (json.RawMessage, bool) {
	switch rec.Type {
	case "agent_end", "turn_end":
		return json.RawMessage(`{"type":"` + rec.Type + `"}`), true
	case "message_start", "message_end":
		var m struct {
			Message json.RawMessage `json:"message"`
		}
		_ = json.Unmarshal(rec.Raw, &m)
		if sessions.Role(m.Message) == "system" {
			return nil, false
		}
	}
	return sessions.Lean(rec.Raw), true
}

// stopLocked asks pi to exit. The chat's state is reset when the
// process's stream ends, or right away for the caller's purposes.
func (c *Chat) stopLocked() {
	if c.proc != nil {
		proc := c.proc
		_ = proc.Close()
		// The runner kills pi after its grace period; the connection is
		// dropped a little later in case the runner itself is stuck.
		time.AfterFunc(40*time.Second, func() { _ = proc.Kill() })
	}
	c.proc, c.rpc, c.stale = nil, nil, false
	c.cancelDialogsLocked()
	c.loseLocked()
}

// ensure returns the chat's pi, starting it when there is none.
//
// The start happens outside the chat's lock: the runner sits in the
// agent container and may answer slowly or not at all, and everything
// that lists chats (the bot list, Sweep, a profile edit) takes this
// lock. Callers that arrive during a start wait for it.
func (c *Chat) ensure(ctx context.Context) (*pirpc.Client, error) {
	for {
		c.mu.Lock()
		switch {
		case c.gone:
			c.mu.Unlock()
			return nil, c.goneErr()
		case c.rpc != nil:
			rpc := c.rpc
			c.mu.Unlock()
			return rpc, nil
		case c.starting == nil:
			done := make(chan struct{})
			c.starting = done
			// Starting node takes a moment; clients show it instead of nothing.
			c.noteLocked(false, "starting", nil)
			c.mu.Unlock()
			return c.start(done)
		}
		wait := c.starting
		c.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// start spawns pi and installs it. done is closed when it is over,
// whatever the outcome, to wake the callers waiting in ensure.
func (c *Chat) start(done chan struct{}) (*pirpc.Client, error) {
	spawn, err := c.m.spawnFor(c)
	var proc Proc
	if err == nil {
		proc, err = c.m.spawner.Spawn(spawn)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.starting = nil
	close(done)
	if err != nil {
		return nil, err
	}
	if c.gone {
		// Deleted while it started: nobody would ever stop this one.
		_ = proc.Kill()
		if c.Temp {
			// The runner made the chat's directory again for this start,
			// after it was removed. Once more, when pi is surely gone.
			time.AfterFunc(closeWait, func() { c.m.removeTemp(c.ID) })
		}
		return nil, c.goneErr()
	}
	c.model = spawn.Model
	var rpc *pirpc.Client
	ready := make(chan struct{})
	rpc = pirpc.NewObserved(proc, proc, c.Observe, func(rec *pirpc.Record) {
		<-ready // rpc is assigned before the first record is handled
		c.onRecord(rpc, rec)
	})
	c.proc, c.rpc = proc, rpc
	c.m.noteUID(c, proc)
	close(ready)
	return rpc, nil
}
