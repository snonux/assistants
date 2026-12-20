package browse

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestBrowserCallLimitStopsForwarding(t *testing.T) {
	r := newRig(t)
	run := make(chan struct{})
	r.caller.RunDone = func() <-chan struct{} { return run }
	for range maxBrowserCalls - 1 {
		if got := r.act(`{"action":"read"}`); !strings.Contains(got.Text, "Did read") {
			t.Fatalf("ordinary browser call: %q", got.Text)
		}
	}
	r.answer(true)
	r.d.queue("click", held("Send", site, false, 120))
	if got := r.act(`{"action":"click","ref":9}`); !strings.Contains(got.Text, "confirmed") {
		t.Fatalf("the last admitted call must finish its confirmation: %q", got.Text)
	}
	if got := r.act(`{"action":"read"}`); !strings.Contains(got.Text, "call limit") {
		t.Fatalf("browser calls continued past the limit: %q", got.Text)
	}
	if got := len(r.d.acts); got != maxBrowserCalls {
		t.Fatalf("daemon received %d calls, want %d", got, maxBrowserCalls)
	}
	close(run)
	run = nil
	if got := r.act(`{"action":"read"}`); got.Text != browserRunEnded {
		t.Fatalf("idle call: %q", got.Text)
	}
	run = make(chan struct{})
	if got := r.act(`{"action":"read"}`); !strings.Contains(got.Text, "Did read") {
		t.Fatalf("the next run must have a fresh browser allowance: %q", got.Text)
	}
}

func TestBrowserCallAdmissionBoundsConcurrentRequests(t *testing.T) {
	run := make(chan struct{})
	c := &Caller{RunDone: func() <-chan struct{} { return run }}
	s := &session{run: make(chan struct{}, 1)}
	results := make(chan string, maxBrowserPending*2)
	for range cap(results) {
		go func() {
			_, why := s.admit(c)
			results <- why
		}()
	}
	var accepted int
	for range cap(results) {
		switch why := <-results; why {
		case "":
			accepted++
		case browserBusy:
		default:
			t.Fatalf("unexpected result for a concurrent call: %q", why)
		}
	}
	if accepted != maxBrowserPending {
		t.Fatalf("accepted %d concurrent calls, want %d", accepted, maxBrowserPending)
	}
	s.run <- struct{}{}
	waiting := make(chan bool, 1)
	go func() { waiting <- s.acquire(context.Background(), run) }()
	close(run)
	select {
	case got := <-waiting:
		if got {
			t.Fatal("an admitted call could start after its run ended")
		}
	case <-time.After(time.Second):
		t.Fatal("the queued call still waits for the busy browser after its run ended")
	}
	<-s.run
	s.release()
	run = make(chan struct{})
	if _, why := s.admit(c); why != "" {
		t.Fatalf("released slot unavailable to next run: %s", why)
	}
}
