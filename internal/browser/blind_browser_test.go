package browser

import (
	"encoding/base64"
	"strings"
	"testing"
)

// A value the page transforms before sending is still held: the hold
// no longer depends on recognising the text.
func TestTransformedPostIsHeld(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	before := len(posts(site, "/api/blind"))
	c.open(site.A + "/blindform")
	c.ok(Request{Action: "fill", Fields: map[string]any{"Secret": "hunter2"}})
	held := c.held(Request{Action: "click", Ref: "Send"})
	if len(posts(site, "/api/blind")) != before {
		t.Fatal("the transformed request left before the answer")
	}
	out := c.confirm(held, true)
	wantText(t, out, "The user confirmed. It was sent.")
	got := posts(site, "/api/blind")
	if len(got) != before+1 {
		t.Fatalf("posts: %d, want %d", len(got), before+1)
	}
	body := got[len(got)-1].Body
	if !strings.Contains(body, base64.StdEncoding.EncodeToString([]byte("hunter2"))) {
		t.Errorf("the site received %q", body)
	}
}

// sendBeacon is a request too: it is routed through fetch, which the
// network hold can pause, and held like any other.
func TestBeaconIsHeld(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	before := len(posts(site, "/api/beacon"))
	c.open(site.A + "/beacon")
	c.ok(Request{Action: "fill", Fields: map[string]any{"Secret": "hunter2"}})
	held := c.held(Request{Action: "click", Ref: "Send"})
	if len(posts(site, "/api/beacon")) != before {
		t.Fatal("the beacon left before the answer")
	}
	out := c.confirm(held, true)
	wantText(t, out, "The user confirmed. It was sent.")
	got := posts(site, "/api/beacon")
	if len(got) != before+1 {
		t.Fatalf("beacons: %d, want %d", len(got), before+1)
	}
	if body := got[len(got)-1].Body; !strings.Contains(body, base64.StdEncoding.EncodeToString([]byte("hunter2"))) {
		t.Errorf("the site received %q", body)
	}
}
