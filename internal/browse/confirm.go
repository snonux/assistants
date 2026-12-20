package browse

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

// Confirmations are raised by the server, not by the bot: the tool call
// that needs one waits inside this package while the question goes out
// on the chat's stream, and the answer comes back over the API from a
// client that is logged in. The agent container sees neither the
// question's id nor a way to answer it.

// The answers a confirmation can end with.
const (
	AnswerYes     = "yes"
	AnswerNo      = "no"
	AnswerExpired = "expired" // nobody answered in time: counts as no
	AnswerAborted = "aborted" // the run was stopped, or the chat ended: counts as no
)

// The things a user is asked.
const (
	KindMail   = "mail"   // the owner approves a single email
	KindSubmit = "submit" // a page wants to send what the browser typed
	KindLogin  = "login"  // the bot wants a saved login typed into a page
)

// ErrNoConfirmation is returned for an id that is not waiting (any
// more) in the chat named.
var ErrNoConfirmation = errors.New("this confirmation is not waiting any more")

// maxPending is how many confirmations of one chat may wait at once.
// The daemon holds one request per chat at a time; more than a few
// means something is asking in a loop.
const maxPending = 4

// LoginAsk is what a login confirmation shows: which saved login, for
// which site, with which user name. Never the password.
type LoginAsk struct {
	Label    string `json:"label"`
	Origin   string `json:"origin"`
	Username string `json:"username"`
}

// Pending is a confirmation that waits for the user, as the clients get
// it (in the browser_confirm event and from the list route).
type Pending struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// Text is the question in sentences. For a submit it is the
	// daemon's summary of the held request, built from the request
	// itself and not from anything the model said.
	Text      string `json:"text"`
	Recipient string `json:"recipient,omitempty"`
	// Requests are the held requests in structured form (submit only).
	Requests json.RawMessage `json:"requests,omitempty"`
	Login    *LoginAsk       `json:"login,omitempty"`
	Expires  time.Time       `json:"expires_at"`

	botID, chatID string
	answer        chan string
	answered      bool // an answer was given; guarded by the registry's lock
}

// PendingAt is a waiting confirmation together with the chat it
// waits in: what the all-chats route adds to the question. The
// per-chat route keeps the shape of Pending, without these fields.
type PendingAt struct {
	Pending
	BotID  string `json:"bot_id"`
	ChatID string `json:"chat_id"`
}

// Confirms keeps the confirmations that wait.
type Confirms struct {
	now func() time.Time
	// Notify is set before serving and must return without waiting on I/O.
	Notify func(expires time.Time)

	mu      sync.Mutex
	pending map[string]*Pending
}

// NewConfirms returns an empty registry.
func NewConfirms() *Confirms {
	return &Confirms{now: time.Now, pending: map[string]*Pending{}}
}

func newID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// add registers a question, or refuses when the chat has too many.
func (c *Confirms) add(caller *Caller, p *Pending, wait time.Duration) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, other := range c.pending {
		if other.chatID == caller.ChatID {
			n++
		}
	}
	if n >= maxPending {
		return false
	}
	p.ID, p.botID, p.chatID = newID(), caller.BotID, caller.ChatID
	p.Expires = c.now().Add(wait).UTC()
	p.answer = make(chan string, 1)
	c.pending[p.ID] = p
	return true
}

func (c *Confirms) remove(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.pending, id)
}

// Ask raises a confirmation on the caller's chat and waits for its end:
// the user's yes or no, the expiry, or ctx (the tool call was aborted).
// It returns one of the Answer constants. Both ends are told to the
// chat's clients: browser_confirm when it starts, browser_confirm_closed
// when it is over, so that a second client's dialog closes too.
func (c *Confirms) Ask(ctx context.Context, caller *Caller, p *Pending, wait time.Duration) string {
	if !c.add(caller, p, wait) {
		return AnswerNo
	}
	defer c.remove(p.ID)
	event := map[string]any{"id": p.ID, "kind": p.Kind, "text": p.Text, "expires_at": p.Expires,
		"expires_in_seconds": int(wait.Seconds())}
	if p.Recipient != "" {
		event["recipient"] = p.Recipient
	}
	if p.Requests != nil {
		event["requests"] = p.Requests
	}
	if p.Login != nil {
		event["login"] = p.Login
	}
	caller.Note("browser_confirm", event)
	if c.Notify != nil && !caller.Temp {
		c.Notify(p.Expires)
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	answer := AnswerExpired
	select {
	case answer = <-p.answer:
	case <-timer.C:
		// The question is closed here, under the registry's lock, the moment
		// its time is up. An answer that comes in this very moment is then
		// either the one the API already said yes to (it is kept), or it is
		// refused there as too late. Before, the API could accept a yes and
		// answer ok, and the form was still not sent: "expired" won.
		c.mu.Lock()
		delete(c.pending, p.ID)
		select {
		case answer = <-p.answer:
		default:
		}
		c.mu.Unlock()
	case <-ctx.Done():
		answer = AnswerAborted
	}
	caller.Note("browser_confirm_closed", map[string]any{"id": p.ID, "answer": answer})
	return answer
}

// Answer takes the user's word for a waiting confirmation of this chat.
// The first answer counts; a second one, an expired id and an id of
// another chat are all ErrNoConfirmation.
func (c *Confirms) Answer(botID, chatID, id string, yes bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.pending[id]
	if p == nil || p.botID != botID || p.chatID != chatID {
		return ErrNoConfirmation
	}
	answer := AnswerNo
	if yes {
		answer = AnswerYes
	}
	if p.answered || !p.Expires.After(c.now()) {
		return ErrNoConfirmation
	}
	p.answered = true
	p.answer <- answer // buffered, and written once
	return nil
}

// List returns the confirmations of a chat that wait right now, oldest
// expiry first: for a client that opens the chat while one is up.
func (c *Confirms) List(botID, chatID string) []Pending {
	c.mu.Lock()
	defer c.mu.Unlock()
	list := []Pending{}
	now := c.now()
	for _, p := range c.pending {
		if p.botID == botID && p.chatID == chatID && !p.answered && p.Expires.After(now) {
			list = append(list, *p)
		}
	}
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j].Expires.Before(list[j-1].Expires); j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
	return list
}

// ListAll returns the confirmations that wait in every chat, oldest
// expiry first: one request for a client that watches all its chats.
func (c *Confirms) ListAll() []PendingAt {
	c.mu.Lock()
	defer c.mu.Unlock()
	list := []PendingAt{}
	now := c.now()
	for _, p := range c.pending {
		if p.answered || !p.Expires.After(now) {
			continue
		}
		list = append(list, PendingAt{Pending: *p, BotID: p.botID, ChatID: p.chatID})
	}
	sortPendingAt(list)
	return list
}

func sortPendingAt(list []PendingAt) {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j].Expires.Before(list[j-1].Expires); j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}

// Cancel ends every waiting confirmation of a chat as aborted: the chat
// was deleted or is over.
func (c *Confirms) Cancel(chatID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, p := range c.pending {
		if p.chatID == chatID && !p.answered {
			p.answered = true
			p.answer <- AnswerAborted
		}
	}
}
