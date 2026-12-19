package browser

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/snonux/assistants/internal/browser/fixture"
)

// never fails the test if the secret shows anywhere in a result: its
// text, its summary, its JSON as the API would send it.
func never(t *testing.T, secret string, results ...Result) {
	t.Helper()
	for _, r := range results {
		b, _ := json.Marshal(r)
		if strings.Contains(string(b), secret) {
			t.Fatalf("the secret is in a result:\n%s", b)
		}
	}
}

func TestSecretFillWrongOriginIsRefused(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	c.open(site.A + "/login")
	for _, origin := range []string{site.B, "https://127.0.0.1", "http://127.0.0.1.example.org", strings.Replace(site.A, "127.0.0.1", "localhost", 1)} {
		res := c.act(Request{Action: "fill_secret", Ref: "Password", Value: fixture.Password, Origin: origin})
		if res.State != "error" || !strings.Contains(res.Text, "NOT filled: this field belongs to "+site.A) {
			t.Errorf("origin %s: %s %s", origin, res.State, res.Text)
		}
		never(t, fixture.Password, res)
	}
	res := c.ok(Request{Action: "outline"})
	wantText(t, res, `textbox "Password" (empty)`)
	res = c.act(Request{Action: "fill_secret", Ref: "Password", Origin: site.A})
	wantText(t, res, "fill_secret needs ref, value and origin")
}

func TestSecretFillSignsInAndNeverShows(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	before := len(posts(site, "/login"))
	c.open(site.A + "/login")
	r1 := c.ok(Request{Action: "fill", Fields: map[string]any{"User name": fixture.User}})
	// The origin may be written with a trailing slash or in capitals.
	r2 := c.ok(Request{Action: "fill_secret", Ref: "Password", Value: fixture.Password, Origin: strings.ToUpper(site.A) + "/"})
	wantText(t, r2, `textbox "Password" = (the stored login, hidden)`, `textbox "Password" (filled, hidden)`, `button "Sign in"`)
	r3 := c.ok(Request{Action: "click", Ref: "Show password"})
	wantText(t, r3, `textbox "Password" (filled, hidden)`)
	r4 := c.ok(Request{Action: "read"})
	held := c.held(Request{Action: "click", Ref: "Sign in"})
	f, ok := field(held.Confirmation.Requests[0], "Password")
	if !ok || !f.Masked || f.Value != maskText {
		t.Errorf("the secret in the summary: %+v", held.Confirmation.Requests[0])
	}
	out := c.confirm(held, true)
	wantText(t, out, "Page: Members' area")
	never(t, fixture.Password, r1, r2, r3, r4, held, out)
	got := posts(site, "/login")
	if len(got)-before != 1 || !strings.Contains(got[len(got)-1].Body, "pass="+fixture.Password) {
		t.Errorf("the site did not get the password it was meant to get: %d posts", len(got)-before)
	}
	if strings.Contains(sharedLog.String(), fixture.Password) {
		t.Error("the secret is in the daemon's log")
	}
}

func TestSecretEchoedByThePageIsScrubbed(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	const secret = "S3cret-Name-Value"
	c.open(site.A + "/form")
	c.ok(Request{Action: "fill", Fields: map[string]any{"Email": "ada@example.org"}})
	c.ok(Request{Action: "fill_secret", Ref: "Name", Value: secret, Origin: site.A})
	held := c.held(Request{Action: "click", Ref: "Send message"})
	out := c.confirm(held, true)
	// The fixture answers "Thank you, <name>": the page shows the secret,
	// the result does not.
	wantText(t, out, "Thank you, "+maskText)
	read := c.ok(Request{Action: "read"})
	never(t, secret, held, out, read)
}

func TestSecretFillInAFrameGoesByTheFramesOrigin(t *testing.T) {
	m, site := shared(t)
	for _, page := range []string{"/iframe", "/iframe-same"} {
		c := newChat(t, m)
		c.open(site.A + page)
		frame := site.B
		if page == "/iframe-same" {
			frame = site.BSame
		}
		// The page is site A; the field is in a frame of site B.
		res := c.act(Request{Action: "fill_secret", Ref: "Your name", Value: "frame-secret-1", Origin: site.A})
		if res.State != "error" || !strings.Contains(res.Text, "this field belongs to "+frame) {
			t.Errorf("%s: the page's origin was accepted for a frame's field: %s", page, res.Text)
		}
		res = c.ok(Request{Action: "fill_secret", Ref: "Your name", Value: "frame-secret-1", Origin: frame})
		wantText(t, res, `textbox "Your name" (filled, hidden)`)
		never(t, "frame-secret-1", res)
	}
}
