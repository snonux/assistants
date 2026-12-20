package api

import (
	"context"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/client"
)

// The terminal client against the real handlers: a prompt, its ack and
// answer, and a reconnect in the middle of a run that loses nothing.
func TestClientStreamAndResume(t *testing.T) {
	e := newEnv(t)
	b := e.bot("Ada")
	c := client.New(e.srv.URL, testToken)
	chat, err := c.CreateChat(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	s, err := c.Stream(ctx, b.ID, chat.ID, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	until := func(s *client.Stream, what string, match func(*client.Record) bool) *client.Record {
		t.Helper()
		for {
			rec, err := s.NextIdle(5 * time.Second)
			if err != nil {
				t.Fatalf("waiting for %s: %v", what, err)
			}
			if match(rec) {
				return rec
			}
		}
	}
	isEvent := func(typ string) func(*client.Record) bool {
		return func(r *client.Record) bool { return r.PiEvent().Type == typ }
	}
	opening := until(s, "the opening", func(r *client.Record) bool { return r.Type == "history" })
	if opening.Running || s.Epoch == "" {
		t.Fatalf("opening: %+v", opening)
	}
	id, err := s.Prompt("hold", nil)
	if err != nil {
		t.Fatal(err)
	}
	// The ack may come before or after the run's first events.
	acked, started := false, false
	for !acked || !started {
		rec := until(s, "ack and start", func(*client.Record) bool { return true })
		acked = acked || (rec.Type == "ack" && rec.ClientID == id && rec.Disposition == "started")
		started = started || rec.PiEvent().Type == "agent_start"
	}
	at, epoch := s.Seq, s.Epoch
	s.Close()

	// A reconnect from where the client stood gets the rest, not the past.
	again, err := c.Stream(ctx, b.ID, chat.ID, at, epoch)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if rec := until(again, "resumed", func(r *client.Record) bool { return r.Type != "" }); rec.Type != "resumed" || !rec.Running {
		t.Fatalf("reconnect: %+v", rec)
	}
	// The opening names the newest event; the position must not jump
	// there before the events in between have arrived.
	if again.Seq != at {
		t.Errorf("position after the opening: %d, want %d", again.Seq, at)
	}
	if err := again.Abort(); err != nil {
		t.Fatal(err)
	}
	until(again, "the run's end", isEvent("agent_settled"))
	if again.Seq <= at {
		t.Errorf("the position did not move: %d", again.Seq)
	}

	// A fresh client during no run stands at the newest event at once.
	fresh, err := c.Stream(ctx, b.ID, chat.ID, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	if rec := until(fresh, "history", func(r *client.Record) bool { return r.Type == "history" }); fresh.Seq != rec.LastSeq {
		t.Errorf("idle chat: position %d, newest %d", fresh.Seq, rec.LastSeq)
	}
}

func TestLaptopStreamPrivateAndRevoked(t *testing.T) {
	e := newEnv(t)
	bot := e.bot("Ada")
	c := client.New(e.srv.URL, testToken)
	info, err := c.CreateChat(bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	chat, err := e.server.Chats.Open(bot.ID, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	open := func() *client.Stream {
		s, err := c.Stream(t.Context(), bot.ID, info.ID, 0, "")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		if rec, err := s.NextIdle(3 * time.Second); err != nil || !rec.LocalTools {
			t.Fatal("missing capability", err)
		}
		return s
	}
	owner, other := open(), open()
	if err = owner.LaptopPrompt("user", "hold", nil); err != nil {
		t.Fatal(err)
	}
	next := func(s *client.Stream, typ string) *client.Record {
		for {
			rec, err := s.NextIdle(3 * time.Second)
			if err != nil {
				t.Fatal(err)
			}
			if rec.Type == "local_call" && s != owner {
				t.Fatal("request broadcast")
			}
			if rec.Type == typ {
				return rec
			}
		}
	}
	next(owner, "ack")
	result := make(chan string, 1)
	run := chat.LaptopID()
	go func() {
		s, _ := chat.LaptopCall(t.Context(), run, "local_read", []byte(`{"path":"sample"}`))
		result <- s
	}()
	call := next(owner, "local_call")
	if call.ClientID != "user" || call.CallID == "" {
		t.Fatal(call)
	}
	if err = other.LaptopResult(call.CallID, "wrong"); err != nil {
		t.Fatal(err)
	}
	if _, err = other.Prompt("steer", nil); err != nil {
		t.Fatal(err)
	}
	next(other, "error")
	if err = owner.LaptopResult(call.CallID, "right"); err != nil {
		t.Fatal(err)
	}
	if got := <-result; got != "right" {
		t.Fatal(got)
	}
	owner.Close()
	deadline := time.Now().Add(2 * time.Second)
	for chat.LaptopID() != "" && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if chat.LaptopID() != "" {
		t.Fatal("grant survived disconnect")
	}
	other.Abort()
}
