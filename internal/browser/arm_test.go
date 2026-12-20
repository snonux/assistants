package browser

import (
	"net/url"
	"testing"
	"time"
)

// One submit click is one logical operation, not one arbitrary request:
// a decoy POST held first must not disarm the real GET form that follows.
func TestArmedSubmitSurvivesDecoyRequest(t *testing.T) {
	tab := &tab{policy: Policy{Mode: "ask"}, confirmed: map[string]map[string]bool{}}
	tab.arm()
	decoy, _ := url.Parse("https://example.org/decoy")
	if !tab.wantsHold(&heldReq{u: decoy, method: "POST", resType: "Fetch"}, true) {
		t.Fatal("the decoy itself was not held")
	}
	real, _ := url.Parse("https://example.org/submit")
	if !tab.wantsHold(&heldReq{u: real, method: "GET", resType: "Document"}, false) {
		t.Fatal("the real form after the decoy was released without a question")
	}
}

func TestSubmitArmEndsWithTheTimeout(t *testing.T) {
	tab := &tab{policy: Policy{Mode: "ask"}, confirmed: map[string]map[string]bool{}}
	tab.arm()
	u, _ := url.Parse("https://example.org/submit")
	tab.wantsHold(&heldReq{u: u, method: "GET", resType: "Document"}, false)
	tab.mu.Lock()
	tab.armedUntil = time.Now().Add(-time.Second)
	tab.mu.Unlock()
	if tab.wantsHold(&heldReq{u: u, method: "GET", resType: "Document"}, false) {
		t.Fatal("an expired submit arm is still holding navigation")
	}
}

func TestArmedSubmitDistinguishesOptionsBody(t *testing.T) {
	tab := &tab{policy: Policy{Mode: "ask"}}
	tab.arm()
	u, err := url.Parse("https://example.org/submit")
	if err != nil {
		t.Fatal(err)
	}
	request := func() *heldReq {
		return &heldReq{u: u, method: "OPTIONS", resType: "Fetch"}
	}
	if tab.wantsHold(request(), false) {
		t.Fatal("bodyless OPTIONS should proceed")
	}
	unreadable := request()
	if !tab.wantsHold(unreadable, true) {
		t.Fatal("OPTIONS reporting a body should be held during a submit")
	}
	if !unreadable.forceAsk {
		t.Fatal("an unreadable body must require explicit confirmation")
	}
}
