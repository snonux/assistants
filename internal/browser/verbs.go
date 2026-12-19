package browser

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/snonux/assistants/internal/browser/cdp"
	"github.com/snonux/assistants/internal/browser/outline"
)

// Request is one verb call. The fields mirror the `browser` tool's
// arguments as the model sends them; see docs/browserd.md.
type Request struct {
	Action string  `json:"action"`
	URL    string  `json:"url"`
	Ref    any     `json:"ref"`    // number or label
	Text   string  `json:"text"`   // find: the word; read: a word to jump to; fill with ref: the text
	Fields any     `json:"fields"` // fill: label or number -> string or bool
	Page   any     `json:"page"`   // read: which part
	Value  string  `json:"value"`  // fill_secret: never logged, never echoed
	Origin string  `json:"origin"` // fill_secret: the only origin the value may go to
	Policy *Policy `json:"policy"`
}

// Result is a verb's answer: text for the model, and what the caller
// needs beside it.
type Result struct {
	State string `json:"state"` // ok, error, needs_confirmation
	// Reason names a failure for the daemon's log (a few words, of the
	// daemon's own): the log never quotes the text, which may hold an
	// address. Not part of the API: the server reads the text.
	Reason       string        `json:"-"`
	Text         string        `json:"text"`
	Title        string        `json:"title,omitempty"`
	URL          string        `json:"url,omitempty"`
	Confirmation *Confirmation `json:"confirmation,omitempty"`
	Downloads    []*Download   `json:"downloads,omitempty"`
	Screenshot   *Screenshot   `json:"screenshot,omitempty"`
}

// Screenshot is a PNG of the viewport.
type Screenshot struct {
	Mime string `json:"mime"`
	Data string `json:"data_base64"`
}

const actions = "open, read, outline, find, click, fill, back, screenshot"

func errResult(reason, format string, a ...any) Result {
	return Result{State: "error", Reason: reason, Text: "Error: " + fmt.Sprintf(format, a...)}
}

// isOpen reports whether a verb is the one that may start a context.
func isOpen(action string) bool {
	return strings.ToLower(strings.TrimSpace(action)) == "open"
}

// noPage is the answer to a verb that needs a page when the chat has
// none; gone says why it lost the one it had.
func noPage(gone string) Result {
	if gone != "" {
		return errResult("closed", "no page is open: this chat's browser was closed because %s. Use action \"open\" with a url to start again.", gone)
	}
	return errResult("no-page", `no page is open. Use action "open" with a url first. Example: {"action":"open","url":"https://example.org"}`)
}

// Act runs one verb for a chat.
func (m *Manager) Act(chatID string, req Request) Result {
	req.Action = strings.ToLower(strings.TrimSpace(req.Action))
	c, gone, err := m.enter(chatID, req.Action == "open")
	if err == errNoPage {
		return noPage(gone)
	}
	if err != nil {
		return errResult("busy", "%v", err)
	}
	defer m.leave(c)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := m.ensureStarted(c); err != nil {
		if errors.Is(err, errBusyBots) {
			return errResult("busy", "%v", err)
		}
		m.log.Printf("browserd: cannot start a context: %v", err)
		return errResult("browser-start", "the browser could not be started. Try again in a moment.")
	}
	// Said once, when the chat's browser is really there: not when the
	// chat is first noted, for a call whose browser then fails to start.
	if c.announced.CompareAndSwap(false, true) {
		m.log.Printf("browserd: chat %s started a browser session in %s", c.id, m.who())
	}
	t := c.tabOf(m)
	res := t.act(req)
	if gone != "" && res.State != "error" {
		res.Text = fmt.Sprintf("Note: this chat's earlier browser was closed because %s; its pages, logins and form contents are gone.\n", gone) + res.Text
	}
	res.Text = seal(t.redact(res.Text))
	return res
}

// begin starts a verb: its time limit and the caller's policy.
func (t *tab) begin(p *Policy) {
	t.mu.Lock()
	t.deadline = time.Now().Add(t.m.cfg.ActionTimeout)
	t.stopped = false
	if p != nil {
		t.policy = *p
	} else {
		t.policy = Policy{Mode: "ask"}
	}
	t.mu.Unlock()
}

func (t *tab) act(req Request) Result {
	t.begin(req.Policy)
	if h := t.takeHold(); h != nil {
		return t.waiting(h, "A request of this page is still waiting for the user's confirmation; nothing else can be done on the page until it is answered.")
	}
	switch req.Action {
	case "open":
		return t.open(req.URL)
	case "read":
		return t.read(req.Text, req.Page)
	case "outline":
		return t.finish("", viewElements)
	case "find":
		return t.find(req.Text)
	case "click":
		return t.clickVerb(req.Ref)
	case "fill":
		return t.fill(req)
	case "fill_secret":
		return t.fillSecret(req)
	case "back":
		return t.back()
	case "screenshot":
		return t.screenshot()
	}
	return errResult("unknown-action", "unknown action %q. The actions are: %s.", req.Action, actions)
}

// redact removes secrets from a result, wherever a page may have
// echoed them: no result ever carries a value given to fill_secret.
func (t *tab) redact(s string) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, sec := range t.secrets {
		if len(sec) >= 4 {
			s = strings.ReplaceAll(s, sec, maskText)
		}
	}
	return s
}

// waiting is the result while a confirmation is open.
func (t *tab) waiting(h *hold, lead string) Result {
	title, addr := t.info()
	// The summary quotes the page (its address, its labels); the copy in
	// Confirmation, which the clients show to the user, stays as it is.
	text := lead + "\n" + pgBlock(h.conf.Text)
	return Result{State: "needs_confirmation", Text: text, Title: title, URL: addr, Confirmation: h.conf}
}

const (
	viewPage     = iota // title, address, start of the text, elements
	viewElements        // title, address, elements
)

const (
	hintPage   = "Next you can: click an element by its number, fill form fields, read the full text, or answer the user if you already have what they asked for."
	hintDialog = "Next: click one of the dialog's buttons by its number."
)

// lead joins what was done with what happened meanwhile (dialogs,
// blocked addresses, closed windows).
func (t *tab) lead(s string) string {
	parts := []string{}
	if s != "" {
		parts = append(parts, s)
	}
	parts = append(parts, t.takeNotes()...)
	return strings.Join(parts, "\n")
}

// finish ends a verb that may have set the page in motion: a held
// request asks for confirmation, a download is reported, otherwise the
// page is shown.
func (t *tab) finish(lead string, kind int) Result {
	if h := t.takeHold(); h != nil {
		return t.waiting(h, t.lead(lead)+"\nThis sends data. Nothing has been sent yet: the user is being asked to confirm.")
	}
	if dls := t.c.files.take(t.deadlineAt()); len(dls) > 0 {
		return t.downloaded(lead, dls)
	}
	title, addr := t.info()
	if strings.HasPrefix(addr, "chrome-error://") {
		return errResult("page-failed", "%s", t.lead(lead)+"\nThe page could not be loaded. Check the address, or go back.")
	}
	body, err := t.view(kind)
	if err != nil {
		return errResult("read-failed", "the page could not be read (%v). Use action \"outline\" to try again.", err)
	}
	text := pgBlock(fmt.Sprintf("Page: %s\nURL: %s", title, addr)) + "\n" + body
	if l := t.lead(lead); l != "" {
		text = l + "\n" + text
	}
	return Result{State: "ok", Text: text, Title: title, URL: addr}
}

func (t *tab) deadlineAt() time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.deadline
}

func (t *tab) downloaded(lead string, dls []*Download) Result {
	var sb strings.Builder
	sb.WriteString(t.lead(lead) + "\n")
	var ok []*Download
	for _, d := range dls {
		if d.problem != "" {
			fmt.Fprintf(&sb, "The file %s was NOT downloaded: %s.\n", pg(fmt.Sprintf("%q", d.Name)), d.problem)
			continue
		}
		fmt.Fprintf(&sb, "Downloaded the file %s (%d bytes).\n", pg(fmt.Sprintf("%q", d.Name)), d.Size)
		ok = append(ok, d)
	}
	title, addr := t.info()
	state := "ok"
	if len(ok) == 0 {
		state = "error"
	}
	return Result{State: state, Text: sb.String(), Title: title, URL: addr, Downloads: ok}
}

// view renders the page below its title: the start of the text (not
// under a dialog, which hides it from a person too) and the elements.
// Both are the page's words and marked so; the hint after them is the
// daemon's and is not.
func (t *tab) view(kind int) (string, error) {
	o, _, err := t.render(outline.Options{})
	if err != nil {
		return "", err
	}
	t.mu.Lock()
	t.last, t.found = o, nil
	t.mu.Unlock()
	var sb strings.Builder
	if kind == viewPage && !o.Modal {
		txt := strings.TrimSpace(t.mainText())
		const n = 1200
		if r := []rune(txt); len(r) > n {
			fmt.Fprintf(&sb, "\nText (the first %d of %d characters; action \"read\" gives the rest):\n%s…\n", n, len(r), string(r[:n]))
		} else if txt != "" {
			fmt.Fprintf(&sb, "\nText (complete):\n%s\n", txt)
		}
	}
	sb.WriteString("\nElements:\n" + o.Text)
	body := pgBlock(sb.String())
	sb.Reset()
	sb.WriteString(body)
	if o.Modal {
		sb.WriteString("\n" + hintDialog + "\n")
	} else {
		sb.WriteString("\n" + hintPage + "\n")
	}
	return sb.String(), nil
}

// mainText is the text of <main> (or the body), without the menus.
func (t *tab) mainText() string {
	var s string
	t.eval(t.session, "(document.querySelector('main,[role=main],article')||document.body||{innerText:''}).innerText", &s)
	if strings.TrimSpace(s) == "" {
		s = t.text()
	}
	return t.clipText(s)
}

// fixURL forgives what models leave out: the scheme.
func fixURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw != "" && !strings.Contains(raw, ":") && !strings.HasPrefix(raw, "/") {
		return "https://" + raw
	}
	return raw
}

func (t *tab) open(raw string) Result {
	raw = fixURL(raw)
	if raw == "" {
		return errResult("bad-arguments", `open needs a url. Example: {"action":"open","url":"https://example.org"}`)
	}
	if why := t.m.rules.checkURL(raw, true); why != "" {
		return errResult("address-refused", "%s cannot be opened: %s. The browser opens public web pages only.", raw, why)
	}
	t.takeNotes() // what the page before did is of no interest now
	t.mu.Lock()
	t.nextRef = 0 // a fresh start: small numbers again
	t.mu.Unlock()
	var r struct {
		ErrorText string `json:"errorText"`
	}
	if err := t.call(t.session, "Page.navigate", cdp.M{"url": raw}, &r); err != nil {
		return errResult("page-failed", "%s could not be opened: the address is not valid or the page did not answer.", raw)
	}
	// ERR_ABORTED: the address was a file and became a download, or
	// the daemon stopped the load itself.
	t.mu.Lock()
	stopped := t.stopped
	t.mu.Unlock()
	if r.ErrorText != "" && (r.ErrorText != "net::ERR_ABORTED" || stopped) {
		return t.openFailed(raw, r.ErrorText)
	}
	t.settle(10 * time.Second)
	return t.finish("Opened the page.", viewPage)
}

// openFailed explains a failed page load: by the address rules if they
// refused it (here or in the proxy), else by Chromium's reason.
func (t *tab) openFailed(raw, netErr string) Result {
	notes := t.takeNotes()
	host := ""
	if u, err := url.Parse(raw); err == nil {
		host = u.Hostname()
	}
	if why := t.m.egress.lastBlock(host); why != "" {
		return errResult("address-refused", "%s cannot be opened: %s. The browser opens public web pages only.", raw, why)
	}
	if len(notes) > 0 {
		// The notes may quote the page: they follow on lines of their own.
		return errResult("page-failed", "%s could not be opened.\n%s", raw, strings.Join(notes, "\n"))
	}
	return errResult("page-failed", "%s could not be opened (%s). Check the address.", raw, strings.TrimPrefix(netErr, "net::"))
}

const readPart = 4000 // characters of text per read

// pageNum reads the `page` argument: 2, "2" or nothing.
func pageNum(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(x))
		return n
	}
	return 0
}

// read returns the page's text in parts of readPart characters: the
// part asked for, or the part where a word first occurs.
func (t *tab) read(find string, page any) Result {
	t.loadMore()
	txt := []rune(strings.TrimSpace(t.text()))
	title, addr := t.info()
	if len(txt) == 0 {
		return Result{State: "ok", Title: title, URL: addr, Text: t.lead("The page has no text.") + "\n\n" + hintPage + "\n"}
	}
	parts := (len(txt) + readPart - 1) / readPart
	n := pageNum(page)
	if find != "" {
		low := strings.ToLower(string(txt))
		i := strings.Index(low, strings.ToLower(find))
		if i < 0 {
			return Result{State: "ok", Title: title, URL: addr, Text: fmt.Sprintf(
				"The text %q is not on this page. Try another word, or read the page from the start.\n", find)}
		}
		n = len([]rune(low[:i]))/readPart + 1
	}
	n = min(max(n, 1), parts)
	chunk := string(txt[(n-1)*readPart : min(n*readPart, len(txt))])
	var sb strings.Builder
	sb.WriteString(pgBlock(fmt.Sprintf("Page: %s\nURL: %s\n\nText (part %d of %d):\n%s", title, addr, n, parts, chunk)) + "\n")
	if n < parts {
		fmt.Fprintf(&sb, "\n(More text follows: use read with \"page\": %d, or with a `text` to jump to a passage.)\n", n+1)
	}
	sb.WriteString("\nNext: answer the user from this text, or act on the page.\n")
	text := sb.String()
	if l := t.lead(""); l != "" {
		text = l + "\n" + text
	}
	return Result{State: "ok", Text: text, Title: title, URL: addr}
}

// loadMore scrolls to the end of the page, up to three times while it
// grows: lists that load as one scrolls ("infinite scroll") and images
// of text that appear late are then part of what read returns.
func (t *tab) loadMore() {
	const js = `(()=>{const e=document.scrollingElement||document.documentElement;
	  const more = e.scrollHeight - (scrollY + innerHeight) > 50; if (more) scrollTo(0, e.scrollHeight); return more ? e.scrollHeight : 0})()`
	last := 0
	for i := 0; i < 3; i++ {
		var h int
		if t.eval(t.session, js, &h) != nil || h == 0 || h == last {
			return
		}
		last = h
		t.settle(3 * time.Second)
	}
}

func (t *tab) find(word string) Result {
	if strings.TrimSpace(word) == "" {
		return errResult("bad-arguments", `find needs text. Example: {"action":"find","text":"contact"}`)
	}
	o, _, err := t.render(outline.Options{Find: word, Max: 60})
	if err != nil {
		return errResult("read-failed", "the page could not be read (%v).", err)
	}
	title, addr := t.info()
	if len(o.Items) == 0 {
		return Result{State: "ok", Title: title, URL: addr, Text: fmt.Sprintf(
			"No element's label contains %q. Try a shorter word, or action \"read\" with that text to search the page's text.\n", word)}
	}
	t.mu.Lock()
	t.found = append(t.found, o.Items...)
	t.mu.Unlock()
	return Result{State: "ok", Title: title, URL: addr,
		Text: fmt.Sprintf("Elements matching %q:\n%s\n%s\n", word, pgBlock(o.Text), hintPage)}
}

func (t *tab) back() Result {
	var h struct {
		CurrentIndex int `json:"currentIndex"`
		Entries      []struct {
			ID  int `json:"id"`
			URL string
		}
	}
	if err := t.call(t.session, "Page.getNavigationHistory", nil, &h); err != nil || h.CurrentIndex < 1 ||
		h.Entries[h.CurrentIndex-1].URL == "about:blank" {
		return errResult("no-earlier-page", "there is no earlier page to go back to.")
	}
	if err := t.call(t.session, "Page.navigateToHistoryEntry", cdp.M{"entryId": h.Entries[h.CurrentIndex-1].ID}, nil); err != nil {
		return errResult("back-failed", "could not go back (%v).", err)
	}
	t.settle(8 * time.Second)
	return t.finish("Went back.", viewPage)
}

func (t *tab) screenshot() Result {
	var r struct {
		Data string `json:"data"`
	}
	if err := t.call(t.session, "Page.captureScreenshot", cdp.M{"format": "png"}, &r); err != nil {
		return errResult("screenshot-failed", "the screenshot could not be taken (%v).", err)
	}
	if _, err := base64.StdEncoding.DecodeString(r.Data); err != nil || r.Data == "" {
		return errResult("screenshot-failed", "the screenshot could not be taken.")
	}
	title, addr := t.info()
	return Result{State: "ok", Title: title, URL: addr, Screenshot: &Screenshot{Mime: "image/png", Data: r.Data},
		Text: fmt.Sprintf("Took a screenshot of the page %s.\n", pg(fmt.Sprintf("%q (%s)", title, addr)))}
}

// Confirm answers a waiting confirmation and returns what came of it.
func (m *Manager) Confirm(chatID, token string, yes bool) Result {
	c, _, err := m.enter(chatID, false)
	if err != nil {
		return errResult("no-confirmation", "there is no such confirmation waiting; nothing was sent.")
	}
	defer m.leave(c)
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.tabOf(m)
	if t == nil {
		return errResult("no-confirmation", "there is no such confirmation waiting; nothing was sent.")
	}
	t.mu.Lock()
	t.deadline = time.Now().Add(m.cfg.ActionTimeout)
	t.mu.Unlock()
	if !t.answerHold(token, yes) {
		return errResult("no-confirmation", "there is no such confirmation waiting (it may have timed out); nothing was sent.")
	}
	var res Result
	if yes {
		t.settle(8 * time.Second)
		res = t.finish("The user confirmed. It was sent.", viewPage)
	} else {
		t.settle(2 * time.Second)
		res = t.finish("The user did NOT confirm. Nothing was sent. Do not try again unless the user asks for it.", viewElements)
	}
	res.Text = seal(t.redact(res.Text))
	return res
}
