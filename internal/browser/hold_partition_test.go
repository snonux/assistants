package browser

import (
	"io"
	"log"
	"net/url"
	"testing"
)

func TestTakeHoldSeparatesBlindRequestsFromSignIn(t *testing.T) {
	m := &Manager{cfg: Config{}, log: log.New(io.Discard, "", 0)}
	c := &chat{id: "c"}
	tab := &tab{m: m, c: c}
	secret := filledValue{label: "Password", value: "hunter2", masked: true}
	u, _ := url.Parse("https://gazette.test/login")
	tab.queue = []*heldReq{
		{u: u, matched: []filledValue{secret}},
		{u: u, matched: nil}, // a transformed copy the page sent alongside
	}
	h := tab.takeHold()
	if h == nil || len(h.reqs) != 1 || !hasMasked(h.reqs[0]) {
		t.Fatalf("the sign-in question holds %+v", h)
	}
	if len(tab.queue) != 1 || hasMasked(tab.queue[0]) {
		t.Fatalf("the blind request was not left for its own question: %+v", tab.queue)
	}
	tab.pending = nil // the person answered the sign-in
	if h2 := tab.takeHold(); h2 == nil || len(h2.reqs) != 1 || hasMasked(h2.reqs[0]) {
		t.Fatalf("the blind request is not asked about on its own: %+v", h2)
	}
}
