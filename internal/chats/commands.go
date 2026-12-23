package chats

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"git.buetow.org/assistants/internal/sessions"
	"net/url"
	"slices"
	"strings"
	"time"

	"git.buetow.org/assistants/internal/pirpc"
)

var (
	// errBusy is returned for commands that need an idle chat.
	errBusy = errors.New("the assistant is still answering")
	// errStopped is returned for a prompt the user stopped before it was
	// delivered.
	errStopped = errors.New("stopped before the message was delivered")
	// errInvalid marks a request that could never work as sent.
	errInvalid = errors.New("bad request")
	// errGone is what a deleted chat answers.
	errGone = errors.New("this chat was deleted")
)

// Builtin is the disposition of a slash command the server ran itself.
const Builtin = "builtin"

// ack remembers how a prompt was taken, by the id its client gave it.
// done is closed once the outcome is known.
type ack struct {
	id          string
	disposition string
	done        chan struct{}
}

// maxAcks is how many prompt ids a chat remembers.
const maxAcks = 64

// Once delivers a prompt with the given client id at most once. A
// client that lost its connection before the ack resends the prompt
// with the same id, possibly while the first copy is still on its way
// (pi may take seconds to start): the resend waits for that delivery
// and gets its outcome instead of running the message a second time.
// A delivery that failed is forgotten, so a resend tries again. A
// delivery that worked is also written to the manager's AckLog, so the
// promise holds across a restart.
func (c *Chat) Once(clientID string, deliver func() (string, error)) (string, error) {
	if clientID == "" {
		return deliver()
	}
	c.mu.Lock()
	for _, a := range c.acks {
		if a.id == clientID {
			c.mu.Unlock()
			<-a.done
			if a.disposition == "" {
				return "", errors.New("the first copy of this message failed; send it again")
			}
			return a.disposition, nil
		}
	}
	// Not in memory: the server may have restarted, or the chat was
	// dropped while idle, since the first copy (see AckLog). Not for a
	// temporary chat: it is neither dropped nor does it outlive the
	// server, and nothing of it is written to a volume that is kept.
	if d, ok := c.m.Acks.seenBefore(c.ID, clientID); ok && !c.Temp {
		c.mu.Unlock()
		return d, nil
	}
	mine := &ack{id: clientID, done: make(chan struct{})}
	c.acks = append(c.acks, mine)
	if len(c.acks) > maxAcks {
		c.acks = c.acks[len(c.acks)-maxAcks:]
	}
	c.mu.Unlock()

	disposition, err := deliver()
	c.mu.Lock()
	if err != nil {
		c.acks = slices.DeleteFunc(c.acks, func(a *ack) bool { return a == mine })
	} else {
		mine.disposition = disposition
	}
	c.mu.Unlock()
	if err == nil && !c.Temp {
		c.m.Acks.record(c.ID, clientID, disposition)
	}
	close(mine.done)
	return disposition, err
}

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

func (c *Chat) PromptWithLaptop(ctx context.Context, clientID, text string, attachments []string, followUp bool, peer *Laptop) (string, error) {
	c.commands.RLock()
	defer c.commands.RUnlock()
	c.mu.Lock()
	aborts := c.aborts
	c.mu.Unlock()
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
	behavior, needName, err := c.beginLocked(aborts, followUp, peer, clientID)
	if err != nil {
		return "", err
	}
	// Before pi answers: the message's events can arrive first.
	mine := c.expect(clientID, behavior == "followUp")
	disposition, err := rpc.Prompt(ctx, message, images, behavior)
	if err != nil || disposition == pirpc.Handled {
		c.forget(mine) // no user message will come for it
	}
	if behavior == "" && (err != nil || disposition == pirpc.Handled) {
		// No run started (rejected, or an extension command consumed
		// the prompt), so no agent_settled will come to clear the flag.
		c.mu.Lock()
		c.running, c.ring, c.ringBytes = false, nil, 0
		c.listedLocked()
		c.runOverLocked()
		c.mu.Unlock()
	}
	if err == nil && needName && disposition != pirpc.Handled {
		c.autoName(rpc, text)
	}
	return disposition, err
}

// attachFor is what resolves this chat's attachments: the uploads in
// the home, or for a temporary chat those in its own scratch.
func (c *Chat) attachFor() Attach {
	if c.Temp {
		return c.m.Temp.Attach(c.ID)
	}
	if c.m.AttachFor != nil {
		return c.m.AttachFor(c.BotID)
	}
	return c.m.attach
}

// expected is a prompt whose user message pi has not shown yet.
type expected struct {
	id       string
	followUp bool
}

// expect notes a prompt on its way to pi.
func (c *Chat) expect(clientID string, followUp bool) *expected {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := &expected{clientID, followUp}
	c.expecting = append(c.expecting, e)
	return e
}

// forget drops a prompt that will not become a message.
func (c *Chat) forget(e *expected) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expecting = slices.DeleteFunc(c.expecting, func(x *expected) bool { return x == e })
}

// echoLocked puts the sender's client_id on the events of a user
// message. pi shows a prompt as a user message whose text may differ
// from what was sent (a prompt template is expanded, attachments add a
// note), so a client cannot recognise its own message by its text.
//
// pi does not say which prompt a message came from; the order does: a
// message that starts a run is the prompt that started it, steering
// messages are delivered before follow-ups, each kind in the order
// sent.
func (c *Chat) echoLocked(rec *pirpc.Record, data json.RawMessage) json.RawMessage {
	if rec.Type != "message_start" && rec.Type != "message_end" {
		return data
	}
	var m struct {
		Message json.RawMessage `json:"message"`
	}
	// (From data, which slim has freed of image bytes: the raw record
	// of a message with photos is tens of MB.)
	_ = json.Unmarshal(data, &m)
	if sessions.Role(m.Message) != "user" {
		return data
	}
	if rec.Type == "message_start" {
		c.echo = c.nextExpectedLocked()
	}
	id := c.echo
	if rec.Type == "message_end" {
		c.echo = ""
	}
	var fields map[string]json.RawMessage
	if id == "" || json.Unmarshal(data, &fields) != nil {
		return data
	}
	fields["client_id"], _ = json.Marshal(id)
	out, err := json.Marshal(fields)
	if err != nil {
		return data
	}
	return out
}

// nextExpectedLocked takes the prompt the next user message belongs to.
func (c *Chat) nextExpectedLocked() string {
	at := slices.IndexFunc(c.expecting, func(e *expected) bool { return !e.followUp })
	if at < 0 {
		at = 0
	}
	if len(c.expecting) == 0 {
		return ""
	}
	id := c.expecting[at].id
	c.expecting = slices.Delete(c.expecting, at, at+1)
	return id
}

// beginLocked marks the start of a prompt's delivery and picks how pi
// should take it. A stop pressed while pi was still starting or the
// attachments were being read cancels the prompt here: without this
// check the stop would do nothing and the run would begin after it.
func (c *Chat) beginLocked(aborts int, followUp bool, peer *Laptop, clientID string) (behavior string, needName bool, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.aborts != aborts {
		return "", false, errStopped
	}
	if peer != nil {
		select {
		case <-peer.Done:
			return "", false, errStopped
		default:
		}
	}
	if peer != nil && (c.Temp || c.unattended || clientID == "" || followUp) {
		return "", false, errInvalid
	}
	if c.running && (peer != nil || c.laptop != nil) {
		return "", false, errBusy
	}
	if c.running {
		behavior = "steer"
		if followUp {
			behavior = "followUp"
		}
	} else {
		// Marked before pi answers: its first events can arrive before
		// the response does, and they belong in the ring.
		c.running, c.runStart = true, time.Now()
		c.over, c.died = make(chan struct{}), ""
		if peer != nil {
			c.laptop = &laptopRun{peer: peer, prompt: clientID, id: rand.Text(), done: make(chan struct{})}
		}
	}
	c.prompted = true
	c.lastUsed = time.Now()
	c.touchLocked()
	c.listedLocked()
	return behavior, !c.named, nil
}

// autoName titles a chat after its first message.
func (c *Chat) autoName(rpc *pirpc.Client, text string) {
	name := Title(text)
	c.mu.Lock()
	if c.presetName != "" {
		name = c.presetName // a branch is named after its origin
	}
	if name == "" {
		c.mu.Unlock()
		return
	}
	c.named, c.name = true, name
	c.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = rpc.SetSessionName(ctx, name)
	}()
}

// Title makes a chat name from its first message: the message's start,
// without a leading slash command ("/remember my sister's birthday" is
// about the birthday) and with a bare link shortened to host and path.
func Title(text string) string {
	fields := strings.Fields(text)
	if len(fields) > 1 && strings.HasPrefix(fields[0], "/") {
		fields = fields[1:]
	}
	if len(fields) == 0 {
		return "Attachment"
	}
	if u, err := url.Parse(fields[0]); err == nil && len(fields) == 1 && u.Host != "" {
		fields[0] = u.Host + strings.TrimSuffix(u.Path, "/")
	}
	name := strings.Join(fields, " ")
	if r := []rune(name); len(r) > 48 {
		name = strings.TrimSpace(string(r[:48])) + "…"
	}
	return name
}

// Abort stops the run in flight, and with it the messages queued behind
// it: pi would otherwise go on with the next queued message, and "stop"
// would not stop. The cleared texts are sent to the clients so the one
// that wrote them can put them back in its composer.
func (c *Chat) Abort(ctx context.Context) error {
	c.mu.Lock()
	c.aborts++
	c.stopLaptopLocked()
	rpc := c.rpc
	c.mu.Unlock()
	if rpc == nil {
		return nil
	}
	if data, err := rpc.Data(ctx, "clear_queue"); err == nil {
		c.mu.Lock()
		c.expecting = nil // the queue is empty now: no user message will come for these
		c.mu.Unlock()
		var q struct {
			Steering []string `json:"steering"`
			FollowUp []string `json:"followUp"`
		}
		_ = json.Unmarshal(data, &q)
		if len(q.Steering)+len(q.FollowUp) > 0 {
			c.mu.Lock()
			c.noteLocked(false, "queue_cleared", map[string]any{"steering": q.Steering, "followUp": q.FollowUp})
			c.mu.Unlock()
		}
	}
	return rpc.Abort(ctx)
}

// AnswerDialog passes a client's answer to an extension dialog on and
// tells the other clients that the question is closed.
func (c *Chat) AnswerDialog(answer map[string]any) error {
	id, _ := answer["id"].(string)
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.dialogs[id] || c.rpc == nil {
		return errors.New("this question is no longer open")
	}
	delete(c.dialogs, id)
	answer["type"] = "extension_ui_response"
	err := c.rpc.Send(answer)
	c.noteLocked(true, "dialog_closed", map[string]any{"id": id})
	return err
}

// Rename sets the chat's display name.
func (c *Chat) Rename(ctx context.Context, name string) error {
	c.commands.RLock()
	defer c.commands.RUnlock()
	rpc, err := c.ensure(ctx)
	if err != nil {
		return err
	}
	if err := rpc.SetSessionName(ctx, name); err != nil {
		return err
	}
	c.mu.Lock()
	c.named, c.name = name != "", name
	c.touchLocked()
	c.mu.Unlock()
	return nil
}

// ThinkingLevels are the levels /thinking takes. pi knows two more
// (xhigh, max) that only a few models have; a bot's profile does not
// offer them either.
var ThinkingLevels = []string{"off", "minimal", "low", "medium", "high"}

// SetThinking changes how much the model reasons in this chat, from
// the next message on, and tells the clients. The bot's profile keeps
// its own level, which new chats start with.
func (c *Chat) SetThinking(ctx context.Context, level string) error {
	c.commands.RLock()
	defer c.commands.RUnlock()
	level = strings.ToLower(strings.TrimSpace(level))
	if !slices.Contains(ThinkingLevels, level) {
		return fmt.Errorf("%w: the thinking level is one of %s", errInvalid, strings.Join(ThinkingLevels, ", "))
	}
	rpc, err := c.idle(ctx)
	if err != nil {
		return err
	}
	if err := rpc.SetThinkingLevel(ctx, level); err != nil {
		return err
	}
	c.mu.Lock()
	c.noteLocked(false, "thinking_changed", map[string]any{"thinking": level})
	c.touchLocked()
	c.mu.Unlock()
	return nil
}

// SetModel switches the chat's model ("provider/id") and tells the
// clients, so every device shows the model that will answer next.
func (c *Chat) SetModel(ctx context.Context, model string) error {
	c.commands.RLock()
	defer c.commands.RUnlock()
	provider, id, ok := strings.Cut(model, "/")
	if !ok {
		return fmt.Errorf("%w: a model is written provider/id", errInvalid)
	}
	rpc, err := c.idle(ctx)
	if err != nil {
		return err
	}
	if err := rpc.SetModel(ctx, provider, id); err != nil {
		return err
	}
	c.mu.Lock()
	c.model = model
	c.noteLocked(false, "model_changed", map[string]any{"model": model})
	c.touchLocked()
	c.mu.Unlock()
	return nil
}

// Compact summarises the conversation so far to free context. The chat
// counts as busy meanwhile: a prompt sent into a compaction would race it.
func (c *Chat) Compact(ctx context.Context) error {
	c.commands.RLock()
	defer c.commands.RUnlock()
	rpc, err := c.idle(ctx)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.compacting = true
	c.mu.Unlock()
	_, err = rpc.Data(ctx, "compact")
	c.mu.Lock()
	c.compacting = false
	c.releasedLocked()
	c.mu.Unlock()
	return err
}

// Query runs a read-only pi command (get_commands, get_available_models).
func (c *Chat) Query(ctx context.Context, command string) (json.RawMessage, error) {
	rpc, err := c.ensure(ctx)
	if err != nil {
		return nil, err
	}
	return rpc.Data(ctx, command)
}

// idle returns pi's client if no run or compaction is in flight.
func (c *Chat) idle(ctx context.Context) (*pirpc.Client, error) {
	rpc, err := c.ensure(ctx)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running || c.compacting {
		return nil, errBusy
	}
	return rpc, nil
}

// Running reports whether a run is in flight, and since when.
func (c *Chat) Running() (bool, time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.running, c.runStart
}
