package browser

import (
	"strings"
	"testing"
	"time"

	"github.com/snonux/assistants/internal/browser/fixture"
)

// held runs a verb that must end in a confirmation request.
func (c *chatT) held(req Request) Result {
	c.t.Helper()
	res := c.act(req)
	if res.State != "needs_confirmation" || res.Confirmation == nil || res.Confirmation.Token == "" {
		c.t.Fatalf("%s: wanted a confirmation, got %s: %s", req.Action, res.State, res.Text)
	}
	return res
}

func (c *chatT) confirm(res Result, yes bool) Result {
	c.t.Helper()
	out := c.m.Confirm(c.id, res.Confirmation.Token, yes)
	if testing.Verbose() {
		c.t.Logf("confirm %v -> [%s]\n%s", yes, out.State, out.Text)
	}
	return out
}

func field(s Summary, label string) (SummaryField, bool) {
	for _, f := range s.Fields {
		if f.Label == label {
			return f, true
		}
	}
	return SummaryField{}, false
}

func fillContactForm(c *chatT, site *fixture.Site) Result {
	c.open(site.A + "/form")
	res := c.ok(Request{Action: "fill", Fields: map[string]any{"Name": "Ada", "Email": "ada@example.org",
		"Topic": "Letter to the editor", "Message": "hello there", "Send me a copy": true}})
	wantText(c.t, res, `Filled: [`, `textbox "Name" = Ada`, `select "Topic" = Letter to the editor`, `checkbox "Send me a copy" = true`,
		"Elements of the form:", `textbox "Email" = "ada@example.org"`, `checkbox "Send me a copy" (checked)`,
		"Next: the form is filled but NOT sent yet. Click its button to send it.")
	// only the form's elements, not the page again
	noText(c.t, res, "navigation:", "footer:", "Text (complete)")
	return res
}

func TestFormPostIsHeldAndConfirmed(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	before := len(posts(site, "/form"))
	fillContactForm(c, site)
	res := c.held(Request{Action: "click", Ref: "Send message"})
	wantText(t, res, `Clicked [`, `button "Send message".`, "Nothing has been sent yet",
		"The page wants to send this to "+site.A+"/form (POST):", "- Name: Ada", "- Email: ada@example.org", "- Message: hello there")
	s := res.Confirmation.Requests[0]
	if s.Origin != site.A || s.Path != "/form" || s.Method != "POST" {
		t.Errorf("summary: %+v", s)
	}
	if f, ok := field(s, "Topic"); !ok || f.Value != "Letter to the editor" || len(s.Fields) != 4 {
		t.Errorf("the select is not in the summary: %+v", s.Fields)
	}
	if got := strings.Join(s.OtherFields, ","); got != "copy,csrf" {
		t.Errorf("other fields: %q", got)
	}
	// While it waits, nothing has reached the site, and nothing else can be done.
	time.Sleep(300 * time.Millisecond)
	if n := len(posts(site, "/form")) - before; n != 0 {
		t.Fatalf("%d posts reached the site before the confirmation", n)
	}
	again := c.act(Request{Action: "read"})
	if again.State != "needs_confirmation" || again.Confirmation.Token != res.Confirmation.Token {
		t.Errorf("a verb during the hold: %s %s", again.State, again.Text)
	}
	if bad := m.Confirm(c.id, "not-the-token", true); bad.State != "error" {
		t.Errorf("a wrong token was accepted: %s", bad.Text)
	}
	out := c.confirm(res, true)
	if out.State != "ok" {
		t.Fatalf("confirm: %s", out.Text)
	}
	wantText(t, out, "The user confirmed. It was sent.", "Page: Thank you", "Thank you, Ada")
	got := posts(site, "/form")
	if len(got)-before != 1 || !strings.Contains(got[len(got)-1].Body, "name=Ada&") || !strings.Contains(got[len(got)-1].Body, "topic=letter") {
		t.Errorf("the site received: %+v", got)
	}
	if again := c.confirm(res, true); again.State != "error" {
		t.Errorf("a confirmation was accepted twice: %s", again.Text)
	}
}

func TestFormPostDenied(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	before := len(posts(site, "/form"))
	fillContactForm(c, site)
	res := c.held(Request{Action: "click", Ref: "Send message"})
	out := c.confirm(res, false)
	if out.State != "ok" {
		t.Fatalf("deny: %s %s", out.State, out.Text)
	}
	wantText(t, out, "The user did NOT confirm. Nothing was sent.", "Page: Write to us - Rila Gazette", `textbox "Name" = "Ada"`)
	if n := len(posts(site, "/form")) - before; n != 0 {
		t.Errorf("%d posts reached the site after a no", n)
	}
}

func TestFetchPostIsHeld(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	before := len(posts(site, "/api/order"))
	c.open(site.A + "/controlled")
	res := c.ok(Request{Action: "fill", Fields: map[string]any{"City": "Sofia", "Size": "Large", "Gift wrap": true}})
	// the script-driven field took the typed text, and the scope is the part with the button
	wantText(t, res, `textbox "City" = "Sofia"`, `select "Size" = "Large"`, `checkbox "Gift wrap" (checked)`, `button "Save order"`)
	held := c.held(Request{Action: "click", Ref: "Save order"})
	s := held.Confirmation.Requests[0]
	if f, ok := field(s, "City"); s.Path != "/api/order" || s.Method != "POST" || !ok || f.Value != "Sofia" {
		t.Errorf("summary: %+v", s)
	}
	out := c.confirm(held, false)
	wantText(t, out, "The user did NOT confirm")
	if n := len(posts(site, "/api/order")) - before; n != 0 {
		t.Fatalf("%d orders reached the site after a no", n)
	}
	held = c.held(Request{Action: "click", Ref: "Save order"})
	out = c.confirm(held, true)
	wantText(t, out, "order saved")
	got := posts(site, "/api/order")
	if len(got)-before != 1 || !strings.Contains(got[len(got)-1].Body, `"city":"Sofia"`) || !strings.Contains(got[len(got)-1].Body, `"gift":true`) {
		t.Errorf("the site received: %+v", got)
	}
}

func TestGetFormIsHeld(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	before := len(posts(site, "/search"))
	c.open(site.A + "/search")
	c.ok(Request{Action: "fill", Ref: "Search for", Text: "honey"})
	held := c.held(Request{Action: "click", Ref: "Search"})
	s := held.Confirmation.Requests[0]
	if f, ok := field(s, "Search for"); s.Method != "GET" || s.Path != "/search" || !ok || f.Value != "honey" {
		t.Errorf("summary: %+v", s)
	}
	if n := len(posts(site, "/search")) - before; n != 0 {
		t.Fatalf("the search reached the site before the confirmation")
	}
	out := c.confirm(held, true)
	wantText(t, out, "Results for", "Beekeepers' cooperative opens a honey shop")
	// The word is in every link of the results; the user agreed to send
	// it to this site once and is not asked again.
	res := c.ok(Request{Action: "click", Ref: "More results"})
	wantText(t, res, "Results for")
}

func TestHoldTimesOutAsNo(t *testing.T) {
	site, err := fixture.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer site.Stop()
	m, _ := startManager(t, site, func(c *Config) { c.HoldTimeout = 1200 * time.Millisecond })
	defer m.Close()
	c := newChat(t, m)
	fillContactForm(c, site)
	held := c.held(Request{Action: "click", Ref: "Send message"})
	if held.Confirmation.ExpiresIn != 1 {
		t.Errorf("expires_in: %d", held.Confirmation.ExpiresIn)
	}
	time.Sleep(1800 * time.Millisecond)
	out := c.confirm(held, true)
	if out.State != "error" || !strings.Contains(out.Text, "timed out") {
		t.Errorf("a late yes: %s %s", out.State, out.Text)
	}
	res := c.ok(Request{Action: "outline"})
	wantText(t, res, "was not answered in time; nothing was sent", "Page: Write to us")
	if n := len(posts(site, "/form")); n != 0 {
		t.Errorf("%d posts reached the site after the timeout", n)
	}
}

func TestPolicy(t *testing.T) {
	m, site := shared(t)
	for _, tc := range []struct {
		name   string
		policy *Policy
		asks   bool
	}{
		{"never", &Policy{Mode: "never"}, false},
		{"allow this domain", &Policy{Mode: "allow-domains", Domains: []string{"127.0.0.1"}}, false},
		{"allow another domain", &Policy{Mode: "allow-domains", Domains: []string{"example.org"}}, true},
		{"ask", &Policy{Mode: "ask"}, true},
		{"nothing said", nil, true},
	} {
		c := newChat(t, m)
		before := len(posts(site, "/form"))
		fillContactForm(c, site)
		res := c.act(Request{Action: "click", Ref: "Send message", Policy: tc.policy})
		if asked := res.State == "needs_confirmation"; asked != tc.asks {
			t.Errorf("%s: asked=%v: %s", tc.name, asked, res.Text)
		}
		if sent := len(posts(site, "/form"))-before == 1; sent == tc.asks {
			t.Errorf("%s: sent=%v", tc.name, sent)
		}
		if !tc.asks {
			wantText(t, res, "Thank you, Ada")
		}
	}
}

func TestSubmitClickIsHeldWithoutTypedValues(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	before := len(posts(site, "/embed"))
	c.open(site.B + "/embed")
	c.ok(Request{Action: "fill", Fields: map[string]any{"Weekly digest": true}})
	held := c.held(Request{Action: "click", Ref: "Subscribe"})
	s := held.Confirmation.Requests[0]
	if len(s.Fields) != 0 || !strings.Contains(strings.Join(s.OtherFields, ","), "weekly") {
		t.Errorf("summary: %+v", s)
	}
	wantText(t, held, "nothing the browser typed was recognised in it")
	c.confirm(held, true)
	if n := len(posts(site, "/embed")) - before; n != 1 {
		t.Errorf("%d posts", n)
	}
}

func TestCrossSiteIframeForm(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	before := len(posts(site, "/embed"))
	res := c.open(site.A + "/iframe")
	wantText(t, res, `textbox "Your name"`, `checkbox "Weekly digest"`, `button "Subscribe"`)
	c.ok(Request{Action: "fill", Fields: map[string]any{"Your name": "Ada Lovelace", "Your email": "ada@example.org", "Weekly digest": true}})
	held := c.held(Request{Action: "click", Ref: "Subscribe"})
	// The summary names the site the data really goes to: the frame's.
	if s := held.Confirmation.Requests[0]; s.Origin != site.B || s.Path != "/embed" {
		t.Errorf("summary: %+v", s)
	}
	c.confirm(held, true)
	got := posts(site, "/embed")
	if len(got)-before != 1 || !strings.Contains(got[len(got)-1].Body, "name=Ada+Lovelace") || !strings.Contains(got[len(got)-1].Body, "weekly=on") {
		t.Errorf("the site received: %+v", got)
	}
	wantText(t, c.ok(Request{Action: "read"}), "Subscribed")
}

func TestPasswordIsMaskedEverywhere(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	res := c.open(site.A + "/login")
	wantText(t, res, `textbox "Password" (password) (empty)`)
	res = c.ok(Request{Action: "fill", Fields: map[string]any{"User name": fixture.User, "Password": fixture.Password}})
	wantText(t, res, `textbox "Password" = (hidden)`, `textbox "Password" (password) (filled, hidden)`)
	noText(t, res, fixture.Password)
	// "Show password" turns the field into a plain one: still hidden.
	res = c.ok(Request{Action: "click", Ref: "Show password"})
	wantText(t, res, `textbox "Password" (password) (filled, hidden)`)
	noText(t, res, fixture.Password)
	held := c.held(Request{Action: "click", Ref: "Sign in"})
	noText(t, held, fixture.Password)
	f, ok := field(held.Confirmation.Requests[0], "Password")
	if !ok || !f.Masked || f.Value != maskText {
		t.Errorf("the password in the summary: %+v", held.Confirmation.Requests[0])
	}
	out := c.confirm(held, true)
	wantText(t, out, "Page: Members' area", "Welcome back, Ada.")
}
