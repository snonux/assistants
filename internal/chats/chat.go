package chats

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/snonux/assistants/internal/pirpc"
	"github.com/snonux/assistants/internal/runner"
	"github.com/snonux/assistants/internal/sessions"
)

// Event is one record sent to the clients of a chat. Seq numbers rise by
// one per event within a chat, so a client that reconnects can say what
// it saw last.
type Event struct {
	Seq  int64           `json:"seq"`
	Data json.RawMessage `json:"event"`
}

// subBuffer is how far a client may fall behind before it is dropped. A
// dropped client reconnects and resumes; a blocked one would stall pi
// for everybody.
const subBuffer = 2048

// Sub is one client's view of a chat.
type Sub struct {
	C chan Event // closed when the client was dropped or the chat ended
	// Reason says why C was closed by the server: "lagging" (reconnect
	// and resume) or "deleted" (the chat is gone). Read it after C closed.
	Reason string
	chat   *Chat
}

// Chat is one conversation. It outlives its pi process: the process is
// started on demand and may be gone (evicted while idle, crashed, or
// restarted after a profile edit) while clients stay subscribed.
type Chat struct {
	BotID, ID string
	m         *Manager

	mu   sync.Mutex
	proc Proc
	rpc  *pirpc.Client
	// epoch names this incarnation of the chat's event stream. seq starts
	// again at zero when the server restarts or a swept chat is opened
	// again; a client that resumes with a seq of another epoch would be
	// dropped into the middle of a run it never saw the start of.
	epoch      string
	model      string      // "provider/id" in effect; known once pi has been started
	prompted   bool        // a message was sent: the chat is more than a draft
	aborts     int         // counts Abort calls, so a prompt still on its way can notice one
	compacting bool        // a manual compaction is in flight
	acks       []ack       // the last prompts by client id, to answer a resend without running it twice
	expecting  []*expected // prompts sent to pi whose user message has not appeared yet, oldest first
	echo       string      // client id of the user message between its message_start and message_end
	seq        int64
	ring       []Event // events of the run in flight, for clients that reconnect
	running    bool
	runStart   time.Time // when the run in flight began
	stale      bool      // the profile changed: restart pi once the run settles
	named      bool      // the chat has a display name
	name       string
	subs       map[*Sub]struct{}
	dialogs    map[string]bool // dialog requests no client has answered yet
	lastUsed   time.Time
	created    time.Time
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
	snap := Snapshot{Epoch: c.epoch, Model: c.model, Running: c.running, Seq: c.seq, Since: c.runStart}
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
	if _, ok := c.subs[s]; !ok {
		return
	}
	delete(c.subs, s)
	close(s.C)
	if len(c.subs) == 0 {
		c.cancelDialogsLocked()
	}
}

func (c *Chat) cancelDialogsLocked() {
	for id := range c.dialogs {
		if c.rpc != nil {
			_ = c.rpc.Send(map[string]any{"type": "extension_ui_response", "id": id, "cancelled": true})
		}
		delete(c.dialogs, id)
	}
}

// emitLocked numbers an event and hands it to every subscriber.
func (c *Chat) emitLocked(data json.RawMessage, keep bool) {
	c.seq++
	ev := Event{Seq: c.seq, Data: data}
	if keep {
		c.ring = append(c.ring, ev)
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

// noteLocked emits an event of the server's own making (pi's events
// pass through onRecord): starting, model_changed, queue_cleared,
// dialog_closed. keep puts it in the run's replay.
func (c *Chat) noteLocked(keep bool, typ string, fields map[string]any) {
	rec := map[string]any{"type": typ}
	for k, v := range fields {
		rec[k] = v
	}
	data, _ := json.Marshal(rec)
	c.emitLocked(data, keep && c.running)
}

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
		var exit runner.Exit
		_ = json.Unmarshal(rec.Raw, &exit)
		c.endedLocked(exitMessage(exit))
		return
	case "extension_ui_request":
		if c.dialogLocked(rec) {
			return
		}
	case "session_info_changed":
		var info struct{ Name string }
		_ = json.Unmarshal(rec.Raw, &info)
		c.name, c.named = info.Name, info.Name != ""
	}
	data, ok := slim(rec)
	if !ok {
		return
	}
	c.emitLocked(c.echoLocked(rec, data), c.running)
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
		_ = c.rpc.Send(map[string]any{"type": "extension_ui_response", "id": rec.ID, "cancelled": true})
		return true
	}
	c.dialogs[rec.ID] = true
	return false
}

// settledLocked ends a run: its events are in the session file now, so
// the ring is dropped. agent_settled, not agent_end, is the end: after
// agent_end pi may still retry, compact or take a queued message.
func (c *Chat) settledLocked() {
	c.running = false
	c.ring = nil
	c.expecting, c.echo = nil, "" // nothing is queued once pi has settled
	c.lastUsed = time.Now()
	if c.stale {
		c.stopLocked()
	}
}

// endedLocked handles a pi that is gone. Clients are told, and the chat
// stays: the next prompt starts a new process on the same session file.
func (c *Chat) endedLocked(reason string) {
	wasRunning := c.running
	c.proc, c.rpc = nil, nil
	c.running, c.ring, c.stale = false, nil, false
	c.expecting, c.echo = nil, ""
	c.dialogs = map[string]bool{}
	c.compacting = false
	if wasRunning || reason != "" {
		// One fixed sentence for the user; what the process said last is
		// a detail for whoever wants to look.
		data, _ := json.Marshal(map[string]any{"type": "error", "code": "process_died", "fatal": true,
			"message": "The assistant stopped unexpectedly. Send your message again to continue.", "detail": reason})
		c.emitLocked(data, false)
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
}

// ensure starts pi if the chat has none and returns its client.
func (c *Chat) ensure(ctx context.Context) (*pirpc.Client, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.rpc != nil {
		return c.rpc, nil
	}
	spawn, err := c.m.spawnFor(c)
	if err != nil {
		return nil, err
	}
	// Starting node takes a moment; clients show it instead of nothing.
	c.noteLocked(false, "starting", nil)
	proc, err := c.m.spawner.Spawn(spawn)
	if err != nil {
		return nil, err
	}
	c.model = spawn.Model
	var rpc *pirpc.Client
	ready := make(chan struct{})
	rpc = pirpc.New(proc, proc, func(rec *pirpc.Record) {
		<-ready // rpc is assigned before the first record is handled
		c.onRecord(rpc, rec)
	})
	c.proc, c.rpc = proc, rpc
	close(ready)
	return rpc, nil
}
