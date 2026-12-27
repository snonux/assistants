package replica

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestMailOverPrivateTransport(t *testing.T) {
	a, b := node(t, files{}), node(t, files{})
	b.Mail = NewRelay()
	srv := httptest.NewUnstartedServer(b.Handler(func() bool { return true }))
	client, server := pair(t)
	srv.TLS = server
	srv.StartTLS()
	defer srv.Close()
	r, err := Connect(srv.URL, a.j.Origin, client)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var sends atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.ServeMail(ctx, func(_ context.Context, id, skill string, body json.RawMessage) (string, error) {
			if id == "example" && skill == "mail" && string(body) == `{"action":"count"}` {
				return "fixture", nil
			}
			if skill == "mail-send" {
				sends.Add(1)
			}
			return "private diagnostic", errors.New("private")
		})
	}()
	msg, err := b.Mail.Call(ctx, "example", "mail", map[string]string{"action": "count"})
	if err != nil || msg != "fixture" {
		t.Fatal(msg, err)
	}
	msg, err = b.Mail.Call(ctx, "example", "mail-send", struct{}{})
	if err == nil || msg != "" || sends.Load() != 1 {
		t.Fatal("failed submission leaked or retried")
	}
	cancel()
	<-done
}

func TestMailCancellationDropsLateReplies(t *testing.T) {
	m := NewRelay()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	done := make(chan error, 1)
	go func() { _, err := m.Call(ctx, "bot", "mail-send", struct{}{}); done <- err }()
	request, err := m.poll(ctx)
	cancel()
	if err != nil || request.ID == "" || <-done == nil {
		t.Fatal("cancellation", err)
	}
	if _, err := m.reply(Write{Key: request.ID, Data: []byte(`{"OK":true}`)}); err != ErrChanged {
		t.Fatal("accepted late reply")
	}
	select {
	case <-m.requests:
		t.Fatal("requeued a submission")
	default:
	}
}

func TestSchedulesOverPrivateTransportWithoutMail(t *testing.T) {
	a, b := node(t, files{}), node(t, files{})
	b.Schedules = NewRelay()
	r := overTLS(t, a, b)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.ServeSchedules(ctx, func(_ context.Context, bot, id string, body json.RawMessage) (string, error) {
			if bot != "example" || id != "task" || string(body) != `"revision"` {
				return "", ErrInvalid
			}
			return "accepted", nil
		})
	}()
	reply, err := b.Schedules.Call(ctx, "example", "task", "revision")
	if err != nil || reply != "accepted" {
		t.Fatal(reply, err)
	}
	cancel()
	<-done
}
