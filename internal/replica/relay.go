package replica

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"sync"
	"time"
)

// Relay pairs a live request with a waiting coordinator. Each operation
// has its own queue, poll endpoint and handler.
// Nothing goes into the journal. In particular a lost SMTP acknowledgement
// must never cause a second delivery on reconnect.
type Relay struct {
	requests chan relayRequest
	pending  sync.Map // random request ID -> one buffered reply
}

type relayRequest struct {
	ID, Bot string
	// Keep the original field name on the wire for older mail peers.
	Operation string `json:"Skill"`
	Deadline  time.Time
	Body      json.RawMessage
}

type relayReply struct {
	OK   bool
	Text string
}

func NewRelay() *Relay {
	return &Relay{requests: make(chan relayRequest)}
}

func (m *Relay) Call(ctx context.Context, bot, operation string, payload any) (string, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return "", ErrInvalid
	}
	return m.CallRaw(ctx, bot, operation, body)
}

func (m *Relay) CallRaw(ctx context.Context, bot, operation string, body json.RawMessage) (string, error) {
	deadline, ok := ctx.Deadline()
	if !ok || ctx.Err() != nil {
		return "", ErrInvalid
	}
	var id [16]byte
	rand.Read(id[:])
	req := relayRequest{hex.EncodeToString(id[:]), bot, operation, deadline, body}
	result := make(chan relayReply, 1)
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

func (m *Relay) poll(ctx context.Context) (relayRequest, error) {
	if m == nil {
		return relayRequest{}, ErrOffline
	}
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	select {
	case req := <-m.requests:
		return req, nil
	case <-timer.C:
		return relayRequest{}, nil
	case <-ctx.Done():
		return relayRequest{}, ctx.Err()
	}
}

func (m *Relay) reply(w Write) (bool, error) {
	var r relayReply
	if m == nil || len(w.Data) > 1<<20 || json.Unmarshal(w.Data, &r) != nil {
		return false, ErrInvalid
	}
	ch, ok := m.pending.LoadAndDelete(w.Key)
	if !ok {
		return false, ErrChanged
	}
	ch.(chan relayReply) <- r
	return true, nil
}

type RelayHandler func(context.Context, string, string, json.RawMessage) (string, error)

// mailCalls is how many mail requests run at the same time. A search can
// take half a minute, and a request nobody fetches fails after three
// seconds: with one at a time a bot reading mail kept another from it,
// and an email the owner had just approved was not sent.
const mailCalls = 4

// ServeMail initiates every connection from the coordinator, even when
// the peer has no route to the coordinator's private services. It returns
// when the requests in flight are over.
func (r *remote) ServeMail(ctx context.Context, handle RelayHandler) {
	r.serveRelay(ctx, "mail", mailCalls, handle)
}

// ServeSchedules is independent of mail and never accepts mail tool calls.
func (r *remote) ServeSchedules(ctx context.Context, handle RelayHandler) {
	r.serveRelay(ctx, "schedules", 1, handle)
}

func (r *remote) serveRelay(ctx context.Context, service string, limit int, handle RelayHandler) {
	var calls sync.WaitGroup
	defer calls.Wait()
	free := make(chan struct{}, limit)
	for ctx.Err() == nil {
		// Before the poll: a request that was fetched cannot be put back.
		select {
		case free <- struct{}{}:
		case <-ctx.Done():
			return
		}
		var req relayRequest
		poll, cancel := context.WithTimeout(ctx, 22*time.Second)
		err := r.call(poll, service+"/poll", Write{}, &req)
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
				r.handleRelay(ctx, service, req, handle)
			})
		}
	}
}

func (r *remote) handleRelay(ctx context.Context, service string, req relayRequest, handle RelayHandler) {
	if !req.Deadline.After(time.Now()) || len(req.Body) > 48<<10 {
		return
	}
	deadline := time.Now().Add(30 * time.Second)
	if req.Deadline.Before(deadline) {
		deadline = req.Deadline
	}
	run, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	text, err := handle(run, req.Bot, req.Operation, req.Body)
	if err != nil {
		text = ""
	}
	data, _ := json.Marshal(relayReply{OK: err == nil, Text: text})
	var ok bool
	_ = r.call(run, service+"/reply", Write{Key: req.ID, Data: data}, &ok)
}
