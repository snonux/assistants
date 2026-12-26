package replica

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"sync"
	"time"
)

// MailRelay pairs a live tool invocation with a waiting coordinator.
// Nothing goes into the journal. In particular a lost SMTP acknowledgement
// must never cause a second delivery on reconnect.
type MailRelay struct {
	requests chan mailRequest
	pending  sync.Map // random request ID -> one buffered reply
}

type mailRequest struct {
	ID, Bot, Skill string
	Deadline       time.Time
	Body           json.RawMessage
}

type mailReply struct {
	OK   bool
	Text string
}

func NewMailRelay() *MailRelay {
	return &MailRelay{requests: make(chan mailRequest)}
}

func (m *MailRelay) Call(ctx context.Context, bot, skill string, payload any) (string, error) {
	body, err := json.Marshal(payload)
	deadline, ok := ctx.Deadline()
	if err != nil || !ok || ctx.Err() != nil {
		return "", ErrInvalid
	}
	var id [16]byte
	rand.Read(id[:])
	req := mailRequest{hex.EncodeToString(id[:]), bot, skill, deadline, body}
	result := make(chan mailReply, 1)
	m.pending.Store(req.ID, result)
	defer m.pending.Delete(req.ID)
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	select {
	case m.requests <- req:
	case <-timer.C:
		return "", ErrOffline
	case <-ctx.Done():
		return "", ctx.Err()
	}
	select {
	case r := <-result:
		if !r.OK {
			return "", ErrOffline
		}
		return r.Text, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (m *MailRelay) poll(ctx context.Context) (mailRequest, error) {
	if m == nil {
		return mailRequest{}, ErrOffline
	}
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	select {
	case req := <-m.requests:
		return req, nil
	case <-timer.C:
		return mailRequest{}, nil
	case <-ctx.Done():
		return mailRequest{}, ctx.Err()
	}
}

func (m *MailRelay) reply(w Write) (bool, error) {
	var r mailReply
	if m == nil || len(w.Data) > 1<<20 || json.Unmarshal(w.Data, &r) != nil {
		return false, ErrInvalid
	}
	ch, ok := m.pending.LoadAndDelete(w.Key)
	if !ok {
		return false, ErrChanged
	}
	ch.(chan mailReply) <- r
	return true, nil
}

type MailHandler func(context.Context, string, string, json.RawMessage) (string, error)

// mailCalls is how many mail requests run at the same time. A search can
// take half a minute, and a request nobody fetches fails after three
// seconds: with one at a time a bot reading mail kept another from it,
// and an email the owner had just approved was not sent.
const mailCalls = 4

// ServeMail initiates every connection from the coordinator, even when
// the peer has no route to the coordinator's private services. It returns
// when the requests in flight are over.
func (r *remote) ServeMail(ctx context.Context, handle MailHandler) {
	var calls sync.WaitGroup
	defer calls.Wait()
	free := make(chan struct{}, mailCalls)
	for ctx.Err() == nil {
		// Before the poll: a request that was fetched cannot be put back.
		select {
		case free <- struct{}{}:
		case <-ctx.Done():
			return
		}
		var req mailRequest
		poll, cancel := context.WithTimeout(ctx, 22*time.Second)
		err := r.call(poll, "mail/poll", Write{}, &req)
		cancel()
		if err != nil || req.ID == "" {
			<-free
		}
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
			continue
		}
		if req.ID != "" {
			calls.Go(func() {
				defer func() { <-free }()
				r.handleMail(ctx, req, handle)
			})
		}
	}
}

func (r *remote) handleMail(ctx context.Context, req mailRequest, handle MailHandler) {
	if !req.Deadline.After(time.Now()) || len(req.Body) > 48<<10 {
		return
	}
	deadline := time.Now().Add(30 * time.Second)
	if req.Deadline.Before(deadline) {
		deadline = req.Deadline
	}
	run, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	text, err := handle(run, req.Bot, req.Skill, req.Body)
	if err != nil {
		text = ""
	}
	data, _ := json.Marshal(mailReply{OK: err == nil, Text: text})
	var ok bool
	_ = r.call(run, "mail/reply", Write{Key: req.ID, Data: data}, &ok)
}
