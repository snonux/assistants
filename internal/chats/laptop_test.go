package chats

import (
	"testing"
	"time"
)

func TestLaptopBoundToPromptAndConnection(t *testing.T) {
	c := &Chat{m: &Manager{}}
	out := make(chan any, 1)
	peer := &Laptop{Out: out, Done: make(chan struct{})}
	if _, err := c.begin(t.Context(), nil, &expected{id: "prompt"}, 0, peer); err != nil {
		t.Fatal(err)
	}
	if _, err := c.begin(t.Context(), nil, &expected{id: "other"}, 0, nil); err != errBusy {
		t.Fatal("steering allowed")
	}
	run := c.LaptopID()
	if _, err := c.LaptopCall(t.Context(), "previous", "local_read", nil); err == nil {
		t.Fatal("stale run")
	}
	result := make(chan string, 1)
	go func() {
		text, _ := c.LaptopCall(t.Context(), run, "local_read", nil)
		result <- text
	}()
	var id string
	select {
	case raw := <-out:
		rec := raw.(map[string]any)
		id = rec["id"].(string)
		if rec["client_id"] != "prompt" {
			t.Fatal(rec)
		}
	case <-time.After(time.Second):
		t.Fatal("no request")
	}
	other := &Laptop{}
	other.Result(id, "wrong")
	c.DropLaptop(other)
	peer.Result(id, "right")
	peer.Result(id, "duplicate")
	if got := <-result; got != "right" {
		t.Fatal(got)
	}
	c.DropLaptop(peer)
	if _, err := c.LaptopCall(t.Context(), run, "local_edit", nil); err == nil {
		t.Fatal("revoked run")
	}
}

func TestNoLaptopInUnattendedOrTemporaryChat(t *testing.T) {
	for _, c := range []*Chat{{unattended: true}, {Temp: true}} {
		if _, err := c.begin(t.Context(), nil, &expected{id: "a"}, 0, &Laptop{}); err == nil {
			t.Fatal("unexpected access")
		}
	}
}
