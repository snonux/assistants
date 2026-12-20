package browser

import (
	"encoding/base64"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"
)

// num finds the number of the element printed as `[n] kind "label…`.
func num(t *testing.T, text, kind, label string) int {
	t.Helper()
	re := regexp.MustCompile(`\[(\d+)\] ` + kind + ` "` + regexp.QuoteMeta(label))
	m := re.FindStringSubmatch(text)
	if m == nil {
		t.Fatalf("no %s %q in:\n%s", kind, label, text)
	}
	var n int
	fmt.Sscan(m[1], &n)
	return n
}

func TestOutlineOfForm(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	res := c.open(site.A + "/form")
	wantText(t, res, `textbox "Name" (empty) (required)`, `textbox "Email" (empty) (required)`,
		`select "Topic" = "Please choose" options: Please choose, Subscription, Letter to the editor, Advertising`,
		`textbox "Message" (empty) (multi-line)`, `checkbox "Send me a copy" (not checked)`, `button "Send message"`)
	again := c.ok(Request{Action: "outline"})
	noText(t, again, "Text (complete)")
	// The same element keeps its number for as long as the document lives.
	if a, b := num(t, res.Text, "button", "Send message"), num(t, again.Text, "button", "Send message"); a != b {
		t.Errorf("the button was [%d], now [%d]", a, b)
	}
}

func TestClickThreeLinksDeepAndBack(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	c.open(site.A)
	res := c.ok(Request{Action: "click", Ref: "About us"})
	wantText(t, res, `Clicked [`, `link "About us". A new page opened.`, "Page: About us - Rila Gazette")
	res = c.ok(Request{Action: "click", Ref: float64(num(t, res.Text, "link", "the team"))})
	res = c.ok(Request{Action: "click", Ref: "history of our printing press"})
	wantText(t, res, "bought it in 1997 from a printer in Plovdiv for 9,400 leva")
	res = c.ok(Request{Action: "back"})
	wantText(t, res, "Went back.", "Page: The team - Rila Gazette")
	res = c.ok(Request{Action: "back"})
	res = c.ok(Request{Action: "back"})
	wantText(t, res, "Page: Rila Gazette")
	if res = c.act(Request{Action: "back"}); res.State != "error" || !strings.Contains(res.Text, "no earlier page") {
		t.Errorf("back at the start: %s %s", res.State, res.Text)
	}
}

func TestCookieBannerIsAModal(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	res := c.open(site.A + "/article")
	wantText(t, res, `A dialog is open ("Cookie consent"). Only the dialog is listed; close or answer it first.`,
		"Dialog text: We use cookies to count our readers. Do you agree?", `button "Accept all"`, `button "Reject"`,
		"Next: click one of the dialog's buttons by its number.")
	noText(t, res, "first lit in 1866", "navigation:")
	res = c.ok(Request{Action: "click", Ref: "Accept all"})
	wantText(t, res, "The lighthouse at Cape Kaliakra was first lit in 1866", "Next you can:")
}

func TestReadPagedAndFind(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	c.open(site.A + "/portal")
	res := c.ok(Request{Action: "read"})
	wantText(t, res, "Text (part 1 of 2):", "Story number 1 about the valley", `use read with "page": 2`)
	noText(t, res, "Story number 45 about")
	res = c.ok(Request{Action: "read", Page: float64(2)})
	wantText(t, res, "Text (part 2 of 2):", "Story number 45 about the valley")
	c.open(site.A + "/archive")
	res = c.ok(Request{Action: "read", Text: "beekeepers"})
	wantText(t, res, "Beekeepers' cooperative opens a honey shop")
	res = c.ok(Request{Action: "read", Text: "no such words here"})
	wantText(t, res, `The text "no such words here" is not on this page`)
}

func TestFindBeyondTheCap(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	res := c.open(site.A + "/archive")
	wantText(t, res, "more elements not listed; use action \"find\"")
	noText(t, res, "honey shop\"")
	if len(res.Text) > 9000 {
		t.Errorf("the page view is %d characters: over the budget of about 2k tokens", len(res.Text))
	}
	res = c.ok(Request{Action: "find", Text: "honey"})
	wantText(t, res, `Elements matching "honey":`, `link "Beekeepers' cooperative opens a honey shop"`)
	res = c.ok(Request{Action: "click", Ref: float64(num(t, res.Text, "link", "Beekeepers"))})
	wantText(t, res, "41 tonnes of honey")
	// A label beyond the cap is found without find, too.
	c.open(site.A + "/archive")
	res = c.ok(Request{Action: "click", Ref: "Beekeepers' cooperative opens a honey shop"})
	wantText(t, res, "41 tonnes of honey")
	res = c.ok(Request{Action: "find", Text: "zebra"})
	wantText(t, res, `No element's label contains "zebra"`)
}

func TestStaleAndWrongRefs(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	res := c.open(site.A + "/article")
	accept := num(t, res.Text, "button", "Accept all")
	c.ok(Request{Action: "click", Ref: float64(accept)})
	// The banner is gone: its button's number is stale.
	res = c.act(Request{Action: "click", Ref: float64(accept)})
	if res.State != "error" {
		t.Fatalf("stale ref: %s", res.Text)
	}
	wantText(t, res, fmt.Sprintf("Error: element [%d] is no longer on the page (the page changed). The elements now are:", accept), `link "More news"`)
	res = c.act(Request{Action: "click", Ref: float64(999)})
	wantText(t, res, "Error: there is no element [999] on this page. The elements are:", "navigation:")
	res = c.act(Request{Action: "click", Ref: "No such thing"})
	wantText(t, res, `Error: no element is labelled "No such thing". The elements are:`)
	res = c.act(Request{Action: "click"})
	wantText(t, res, "Error: this action needs `ref`")
	// A number from the page before means nothing on the next page.
	old := num(t, c.open(site.A+"/form").Text, "button", "Send message")
	c.ok(Request{Action: "click", Ref: "About us"})
	res = c.act(Request{Action: "click", Ref: float64(old)})
	wantText(t, res, fmt.Sprintf("Error: there is no element [%d] on this page", old))
}

func TestAmbiguousLabel(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	res := c.open(site.A + "/shadow")
	wantText(t, res, "open shadow heading", `button "Apply open"`, `button "Apply closed"`)
	res = c.act(Request{Action: "fill", Fields: map[string]any{"Code": "X1"}})
	if res.State != "error" {
		t.Fatalf("ambiguous label was filled: %s", res.Text)
	}
	wantText(t, res, "Error: nothing was filled.\n<untrusted-content", `several elements match "Code". Use the number of the one you mean: [`, `textbox "Code", [`)
	// A click names the candidates on a line of their own, wrapped:
	// their labels are the page's words.
	res = c.act(Request{Action: "click", Ref: "Code"})
	wantText(t, res, "Error: several elements match \"Code\". Use the number of the one you mean:\n<untrusted-content source=\"web page\">\n[7] textbox \"Code\", [9] textbox \"Code\"\n</untrusted-content>")
	// case, space and a unique prefix are forgiven
	res = c.ok(Request{Action: "click", Ref: "  apply OPEN "})
	wantText(t, res, `button "Apply open"`)
}

func TestDialogsAreReported(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	c.open(site.A + "/dialogs")
	res := c.ok(Request{Action: "click", Ref: "Ask confirm"})
	wantText(t, res, `The page asked: "Delete everything?" — it was answered Cancel.`, "confirm=false")
	res = c.ok(Request{Action: "click", Ref: "Show alert"})
	wantText(t, res, `The page showed a message: "Hello from alert".`, "alert returned")
	res = c.open(site.A + "/alert-onload")
	wantText(t, res, `The page showed a message: "Welcome!".`, "Page: after alert", "content after the alert")
	// A flow behind confirm(): Cancel means nothing is deleted, and the model is told why.
	c.open(site.A + "/delete-flow")
	res = c.ok(Request{Action: "click", Ref: "Delete my account"})
	wantText(t, res, `The page asked: "Delete your account for good?" — it was answered Cancel.`, "Nothing was deleted.")
	if n := len(posts(site, "/api/delete")); n != 0 {
		t.Errorf("%d delete requests reached the site", n)
	}
}

func TestPromptIsCancelledAndReportedAsUntrusted(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	c.open(site.A + "/dialogs")
	res := c.ok(Request{Action: "click", Ref: "Ask prompt"})
	notice := `The page asked for input: "Choose a color" — it was answered Cancel.`
	wantText(t, res, notice, "prompt=null")
	before, after, _ := strings.Cut(res.Text, notice)
	if strings.LastIndex(before, `<untrusted-content source="web page">`) <= strings.LastIndex(before, "</untrusted-content>") ||
		!strings.Contains(after, "</untrusted-content>") {
		t.Fatal("dialog notice was outside the untrusted page text")
	}
	res = c.ok(Request{Action: "click", Ref: "Show alert"})
	wantText(t, res, "alert returned")
}

func TestInfiniteScrollIsRead(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	res := c.open(site.A + "/feed")
	wantText(t, res, "Reader letter 1")
	noText(t, res, "Reader letter 45")
	res = c.ok(Request{Action: "read"})
	wantText(t, res, "Reader letter 20", "Reader letter 45", "Reader letter 60", "End of the letters.")
}

func TestStreamDoesNotBlock(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	t0 := time.Now()
	res := c.open(site.A + "/stream")
	wantText(t, res, "Live ticker")
	if d := time.Since(t0); d > 6*time.Second {
		t.Errorf("a page with an open event stream took %s to count as loaded", d)
	}
}

func TestScreenshot(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	c.open(site.A + "/contact")
	res := c.ok(Request{Action: "screenshot"})
	if res.Screenshot == nil || res.Screenshot.Mime != "image/png" {
		t.Fatalf("no screenshot: %+v", res)
	}
	png, err := base64.StdEncoding.DecodeString(res.Screenshot.Data)
	if err != nil || len(png) < 1000 || string(png[1:4]) != "PNG" {
		t.Errorf("not a PNG: %d bytes, %v", len(png), err)
	}
}

func TestPopupsAreClosedAndReported(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	c.open(site.A + "/popup")
	res := c.ok(Request{Action: "click", Ref: "Open the news in a window"})
	wantText(t, res, "The page opened a new window for "+site.A+"/news", "it was closed", "Page: Windows")
	// A link that wants a new tab opens in this one.
	res = c.ok(Request{Action: "click", Ref: "Contact (new tab)"})
	wantText(t, res, "Page: Contact - Rila Gazette")
}

func TestOutlineFindsRolelessClickableByLabel(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	c.open(site.A + "/clickables")
	res := c.ok(Request{Action: "outline"})
	wantText(t, res, `clickable "Show archive years"`, `button "Print index"`)
	noText(t, res, `clickable "Calendar caption"`, `clickable "Hidden archive action"`, `clickable "Archive options"`)
	res = c.ok(Request{Action: "find", Text: "archive years"})
	wantText(t, res, `clickable "Show archive years"`)
	res = c.ok(Request{Action: "click", Ref: "Show archive years"})
	wantText(t, res, "Available years: 2024 and 2025")
}

func TestErrorsNameTheFix(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	if res := c.act(Request{Action: "read"}); res.State != "error" || !strings.Contains(res.Text, `Use action "open" with a url first`) {
		t.Errorf("read without a page: %s", res.Text)
	}
	if res := c.act(Request{Action: "open"}); !strings.Contains(res.Text, `open needs a url. Example: {"action":"open"`) {
		t.Errorf("open without url: %s", res.Text)
	}
	send := num(t, c.open(site.A+"/form").Text, "button", "Send message")
	for req, want := range map[*Request]string{
		{Action: "dance"}: `unknown action "dance". The actions are: open, read, outline, find, click, fill, back, screenshot.`,
		{Action: "find"}:  `find needs text. Example: {"action":"find","text":"contact"}`,
		{Action: "fill"}:  `fill needs fields. Example: {"action":"fill","fields":{"Name":"Ada"`,
		{Action: "fill", Fields: map[string]any{"Topic": "Huge"}}: `Error, NOT filled: [`,
		{Action: "fill", Ref: float64(send), Text: "x"}:           `it is a button, not a field; click it instead`,
	} {
		res := c.act(*req)
		if res.State != "error" || !strings.Contains(res.Text, want) {
			t.Errorf("%s: want %q in [%s] %s", req.Action, want, res.State, res.Text)
		}
	}
	res := c.act(Request{Action: "fill", Fields: map[string]any{"Topic": "Huge"}})
	wantText(t, res, `"Topic": no option "Huge"; options: Please choose, Subscription, Letter to the editor, Advertising`,
		"Next: fill the fields that failed")
	res = c.act(Request{Action: "open", URL: "http://127.0.0.1:1/"})
	if res.State != "error" {
		t.Errorf("an address that refuses was opened: %s", res.Text)
	}
}
