package chats

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"git.buetow.org/assistants/internal/pirpc"
	"git.buetow.org/assistants/internal/sessions"
)

// The way of a prompt to pi. Several clients write into one chat at any
// moment, and pi goes on by itself meanwhile, so nothing here may rest on
// "no run is in flight" still being true a moment later:
//
//   - prompts go to pi one after the other, in the order they came in
//     (Turn): two that reach an idle pi together would both try to start
//     the run, and pi refuses the second;
//   - what pi answers is applied in the order pi wrote it, between its
//     events (taken runs on the reader), not when the waiting
//     goroutine happens to wake up;
//   - a run is known by its agent_start, whoever caused it (runSeenLocked).

var (
	// errReplaced: pi was stopped (idle, a profile edit) between the
	// moment the prompt got it and the delivery. The next one takes it.
	errReplaced = errors.New("the assistant was restarted before it took the message")
	// errLost: pi had taken the message and died before it read it.
	errLost = errors.New("the assistant stopped before it read this message")
)

// expected is a prompt whose user message pi has not shown yet.
type expected struct {
	id       string
	followUp bool
	returned bool // pi has said how it took the prompt
	queued   bool // it waits in pi's queue, where a stop removes it
}

// turnWait is how long a prompt waits for those before it. One that asks
// the user something first (an extension's dialog) must not hold up what
// another client writes until somebody finds the question.
var turnWait = 10 * time.Second

// Turn is a prompt's place in the order of arrival.
type Turn struct {
	chat   *Chat
	aborts int
	before <-chan struct{} // closed when the prompt before it is delivered; nil for the first
	done   chan struct{}
}

// TakeTurn queues up for a delivery. Call it where the messages arrive,
// before a goroutine is started for each: goroutines keep no order.
func (c *Chat) TakeTurn() *Turn {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &Turn{chat: c, aborts: c.aborts, before: c.lastTurn, done: make(chan struct{})}
	c.lastTurn = t.done
	return t
}

// Wait returns when it is this prompt's turn; with an error when the
// user pressed stop meanwhile, which is meant for the waiting ones too.
func (t *Turn) Wait(ctx context.Context) error {
	if t.before != nil {
		select {
		case <-t.before:
		case <-time.After(turnWait):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	t.chat.mu.Lock()
	defer t.chat.mu.Unlock()
	if t.chat.aborts != t.aborts {
		return errStopped
	}
	return nil
}

// Done lets the next prompt go.
func (t *Turn) Done() { close(t.done) }

// Prompt is PromptAs for a caller that has no id for its message.
func (c *Chat) Prompt(ctx context.Context, text string, attachments []string, followUp bool) (string, error) {
	return c.PromptAs(ctx, "", text, attachments, followUp)
}

// PromptAs sends a user message and returns how pi took it (started,
// queued, handled). While a run is in flight the message is queued as a
// steering message (delivered after the current tool calls) unless
// followUp asks for delivery after the run. clientID is the sender's
// own id for the message; it comes back on the message's events (see
// echoLocked).
func (c *Chat) PromptAs(ctx context.Context, clientID, text string, attachments []string, followUp bool) (string, error) {
	return c.PromptWithLaptop(ctx, clientID, text, attachments, followUp, nil)
}

// promptTries is how often a prompt looks for a new pi when the one it
// had was stopped before the delivery. A pi that dies at every start
// must become an error at some point.
const promptTries = 3

// PromptWithLaptop is PromptAs, for a run that may use the sender's own
// files when peer is given.
func (c *Chat) PromptWithLaptop(ctx context.Context, clientID, text string, attachments []string, followUp bool, peer *Laptop) (string, error) {
	c.commands.RLock()
	defer c.commands.RUnlock()
	c.mu.Lock()
	aborts := c.aborts
	c.mu.Unlock()
	for try := 1; ; try++ {
		p := &expected{id: clientID, followUp: followUp}
		disposition, err := c.promptOnce(ctx, p, text, attachments, aborts, peer)
		if !errors.Is(err, errReplaced) || try == promptTries {
			return disposition, err
		}
	}
}

// promptOnce delivers to the pi of this moment, or fails with
// errReplaced when that one is stopped before it got the message.
func (c *Chat) promptOnce(ctx context.Context, p *expected, text string, attachments []string, aborts int, peer *Laptop) (string, error) {
	rpc, err := c.ensure(ctx)
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	model := c.model
	c.mu.Unlock()
	message, images, err := c.attachFor()(text, attachments, c.m.vision(model))
	if err != nil {
		return "", err
	}
	// Always said, also to a pi that seems idle: it ignores this unless a
	// run is in flight, and without it refuses the prompt when one is.
	behavior := "steer"
	switch {
	case peer != nil:
		behavior = "" // never into somebody else's run
	case p.followUp:
		behavior = "followUp"
	}
	needName, err := c.begin(ctx, rpc, p, aborts, peer)
	if err != nil {
		return "", err
	}
	disposition, err := rpc.PromptNoting(ctx, message, images, behavior, func(disposition string, err error) {
		c.taken(rpc, p, disposition, err)
	})
	if err != nil {
		c.taken(rpc, p, "", err) // no answer came (ctx is over): nothing else notes it
	}
	if err == nil && needName && disposition != pirpc.Handled {
		c.autoName(rpc, text)
	}
	return disposition, err
}

// begin marks the start of a prompt's delivery and registers its user
// message. A stop pressed while pi was still starting or the attachments
// were being read cancels the prompt here: without this check the stop
// would do nothing and the run would begin after it.
func (c *Chat) begin(ctx context.Context, rpc *pirpc.Client, p *expected, aborts int, peer *Laptop) (needName bool, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	// pi refuses a prompt while it summarises, and the client that wrote
	// it need not know that another one asked for that.
	if err := c.awaitCompactionLocked(ctx); err != nil {
		return false, err
	}
	switch {
	case c.aborts != aborts:
		return false, errStopped
	case c.gone:
		return false, c.goneErr()
	case c.rpc != rpc:
		return false, errReplaced
	}
	if err := c.laptopAllowedLocked(peer, p); err != nil {
		return false, err
	}
	if !c.running {
		// Marked before pi answers: its first events can arrive before
		// the response does, and they belong in the ring.
		c.beginRunLocked(time.Now())
		p.followUp = false // nothing to wait for: it starts the run
		if peer != nil {
			c.laptop = newLaptopRun(peer, p.id)
		}
	}
	c.expecting = append(c.expecting, p) // before pi answers, as above
	c.prompted = true
	c.lastUsed = time.Now()
	c.touchLocked()
	c.listedLocked()
	return !c.named, nil
}

// beginRunLocked is the start of a run, from at on.
func (c *Chat) beginRunLocked(at time.Time) {
	c.running, c.runStart = true, at
	c.over, c.died = make(chan struct{}), ""
	c.ring, c.ringBytes, c.trimmed = nil, 0, 0
}

// runSeenLocked is called with every agent_start. Usually the run is
// known already, from the prompt that starts it. It is not when a
// message meant for the run before arrived in pi just after that one had
// ended, or when an extension starts a run: without this the chat would
// count as idle with an answer being written, unlisted, lost for whoever
// connects meanwhile, and free to be stopped.
func (c *Chat) runSeenLocked() {
	if !c.running {
		c.beginRunLocked(time.Now())
		c.lateRun = true
		c.listedLocked()
	}
	c.live = true
}

// datedLocked corrects the start of a run that was noticed late: its
// first message was written a moment before its event arrived here, and
// the history (which ends where the run begins) must not show it too.
func (c *Chat) datedLocked(message json.RawMessage) {
	if !c.lateRun {
		return
	}
	c.lateRun = false
	if at := time.UnixMilli(sessions.Stamp(message)); sessions.Stamp(message) > 0 && at.Before(c.runStart) {
		c.runStart = at
	}
}

// taken notes how pi took a prompt. It is called on the reader, so
// what it sees is what pi's events before the answer have made of the
// chat and nothing later.
func (c *Chat) taken(rpc *pirpc.Client, p *expected, disposition string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if p.returned || c.rpc != rpc {
		return // noted before, or pi is gone and with it the prompt (loseLocked)
	}
	p.returned = true
	switch {
	case err != nil || disposition == pirpc.Handled:
		// No user message comes for it. And no run, if it was to start
		// one: no agent_settled will come to clear the flag. Unless pi
		// is at work all the same, for another client's prompt.
		c.expecting = slices.DeleteFunc(c.expecting, func(x *expected) bool { return x == p })
		if c.running && !c.live && len(c.expecting) == 0 {
			c.running, c.ring, c.ringBytes = false, nil, 0
			c.listedLocked()
			c.runOverLocked()
		}
	case disposition == pirpc.Queued:
		p.queued = true
	default:
		p.followUp = false // it started a run: its message is the next one
	}
	if c.stale && !c.inUseLocked() {
		c.stopLocked()
	}
}

// deliveringLocked reports a prompt that pi has not answered yet.
func (c *Chat) deliveringLocked() bool {
	return slices.ContainsFunc(c.expecting, func(p *expected) bool { return !p.returned })
}

// loseLocked forgets the prompts of a pi that is gone. Those it had taken
// were acknowledged to their senders and will never be read, so their
// ids are taken back: sent again, they run.
func (c *Chat) loseLocked() {
	c.recallLocked(c.expecting, "")
	c.expecting, c.echo = nil, ""
}

// cancelQueuedLocked is for a queue that a stop has emptied. The ids
// stay known, as stopped: a client that was away and sends such a
// message again is told so, and puts the text back into its composer.
func (c *Chat) cancelQueuedLocked() {
	queued := func(p *expected) bool { return p.queued }
	var gone []*expected
	for _, p := range c.expecting {
		if queued(p) {
			gone = append(gone, p)
		}
	}
	c.recallLocked(gone, stopped)
	c.expecting = slices.DeleteFunc(c.expecting, queued)
}
