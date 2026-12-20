package browser

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"git.buetow.org/assistants/internal/browser/cdp"
	"git.buetow.org/assistants/internal/browser/outline"
)

// tab is a chat's one page: its main session plus one flattened session
// per out-of-process (cross-site) iframe, attached automatically.
type tab struct {
	m        *Manager
	c        *chat
	p        *proc
	targetID string // also the id of the main frame
	session  string

	mu       sync.Mutex
	children map[string]string    // child session id -> its frame id
	frames   map[string]bool      // frames seen in this page, for downloads
	inflight map[string]time.Time // requests under way, by request id
	loading  bool
	lastBusy time.Time
	notes    []string // what happened behind the model's back; told in the next result
	navAt    []time.Time
	deadline time.Time // of the verb in flight
	stopped  bool      // the daemon stopped the main frame's page load during this verb
	closed   bool

	// Element numbers (ax.go).
	refs    map[outline.Ref]int
	byRef   map[int]outline.Ref
	nextRef int
	frameOf map[outline.Ref]string // the frame an element's document is in
	masked  map[outline.Ref]bool   // password and secret fields, never shown
	hints   map[outline.Ref]string // what the page calls a text field, for one without a label
	last    *outline.Outline
	found   []outline.Item // elements listed by find, beyond the outline's caps

	// The submit hold (hold.go).
	policy     Policy
	filled     []filledValue
	secrets    []string
	confirmed  map[string]map[string]bool // origin -> values the user agreed to send there
	armedUntil time.Time
	queue      []*heldReq
	pending    *hold
}

func newTab(m *Manager, c *chat, p *proc, target, session string) *tab {
	return &tab{m: m, c: c, p: p, targetID: target, session: session, children: map[string]string{},
		frames: map[string]bool{target: true}, inflight: map[string]time.Time{},
		refs: map[outline.Ref]int{}, byRef: map[int]outline.Ref{}, frameOf: map[outline.Ref]string{},
		masked: map[outline.Ref]bool{}, hints: map[outline.Ref]string{}, confirmed: map[string]map[string]bool{}, deadline: time.Now().Add(time.Minute)}
}

var errTimeout = errors.New("the page did not answer in time")

// call sends a command within the time left for the verb in flight.
func (t *tab) call(session, method string, params, out any) error {
	t.mu.Lock()
	left := time.Until(t.deadline)
	t.mu.Unlock()
	if left <= 0 {
		return errTimeout
	}
	return t.p.conn.CallTimeout(left, session, method, params, out)
}

func (t *tab) init() error { return t.initSession(t.session, true) }

// initSession switches on what every session of the page needs. A
// session starts paused, so that Fetch is on before its first request
// leaves: no request of a page escapes the address rules or the hold.
func (t *tab) initSession(s string, waiting bool) error {
	c := t.p.conn
	steps := []struct {
		m string
		p cdp.M
	}{
		{"Page.enable", nil},
		{"Page.addScriptToEvaluateOnNewDocument", cdp.M{"source": pageGuard(t.m.rules.allow)}},
		{"Network.enable", nil},
		{"Fetch.enable", cdp.M{"patterns": []cdp.M{{"urlPattern": "*", "requestStage": "Request"}}}},
		{"Target.setAutoAttach", cdp.M{"autoAttach": true, "waitForDebuggerOnStart": true, "flatten": true}},
	}
	for _, st := range steps {
		if err := c.Call(s, st.m, st.p, nil); err != nil {
			return err
		}
	}
	// A service worker would answer requests out of the daemon's sight;
	// the page's requests go to the network, where Fetch sees them.
	c.Call(s, "Network.setBypassServiceWorker", cdp.M{"bypass": true}, nil)
	// No file chooser can open: nobody could close it. Files are
	// attached with fill and an upload handle.
	c.Call(s, "Page.setInterceptFileChooserDialog", cdp.M{"enabled": true}, nil)
	c.Call(s, "DOM.enable", nil, nil)
	// The user agent itself is a start-up flag; the client hints can
	// only be set here, per session (so not for workers).
	c.Call(s, "Emulation.setUserAgentOverride", cdp.M{"userAgent": t.m.userAgent(), "acceptLanguage": acceptLang(t.m.cfg.Locale),
		"userAgentMetadata": uaMetadata(t.p.product)}, nil)
	if waiting {
		return c.Call(s, "Runtime.runIfWaitingForDebugger", nil, nil)
	}
	return nil
}

// note queues a sentence for the next result. Repeats are dropped: a
// page that retries a blocked address says so once.
func (t *tab) note(s string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, n := range t.notes {
		if n == s {
			return
		}
	}
	if len(t.notes) < 8 {
		t.notes = append(t.notes, s)
	}
}

func (t *tab) takeNotes() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := t.notes
	t.notes = nil
	return n
}

func (t *tab) ownsFrame(frame string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.frames[frame]
}

func (t *tab) onEvent(ev cdp.Event) {
	switch ev.Method {
	case "Target.attachedToTarget":
		t.onAttached(ev)
	case "Target.detachedFromTarget":
		var d struct {
			SessionID string `json:"sessionId"`
		}
		json.Unmarshal(ev.Params, &d)
		t.mu.Lock()
		delete(t.children, d.SessionID)
		t.mu.Unlock()
		t.m.unregister(d.SessionID)
	case "Page.javascriptDialogOpening":
		t.onDialog(ev)
	case "Fetch.requestPaused":
		go t.onPaused(ev) // it may ask for the body; the event loop goes on
	case "Network.requestWillBeSent", "Network.loadingFinished", "Network.loadingFailed":
		t.onNetwork(ev)
	case "Page.frameStartedLoading", "Page.frameStoppedLoading":
		if ev.SessionID == t.session {
			t.mu.Lock()
			t.loading = ev.Method == "Page.frameStartedLoading"
			t.lastBusy = time.Now()
			t.mu.Unlock()
		}
	case "Page.frameAttached", "Page.frameNavigated":
		t.onFrame(ev)
	case "Inspector.targetCrashed":
		if ev.SessionID == t.session {
			go t.m.crashed(t.c)
		}
	}
}

// quietTypes are requests a page keeps open for as long as it lives;
// waiting for them to end would be waiting for ever.
var quietTypes = map[string]bool{"EventSource": true, "WebSocket": true, "Media": true, "Ping": true}

func (t *tab) onNetwork(ev cdp.Event) {
	var d struct {
		RequestID string `json:"requestId"`
		Type      string `json:"type"`
	}
	json.Unmarshal(ev.Params, &d)
	t.mu.Lock()
	defer t.mu.Unlock()
	// By request id alone: the load of a cross-site frame starts in the
	// page's session and ends in the frame's own.
	if ev.Method != "Network.requestWillBeSent" {
		delete(t.inflight, d.RequestID)
	} else if !quietTypes[d.Type] {
		t.inflight[d.RequestID] = time.Now()
	}
	t.lastBusy = time.Now()
}

func (t *tab) onFrame(ev cdp.Event) {
	var d struct {
		FrameID string `json:"frameId"`
		Frame   struct {
			ID       string `json:"id"`
			ParentID string `json:"parentId"`
			URL      string `json:"url"`
		} `json:"frame"`
	}
	json.Unmarshal(ev.Params, &d)
	t.mu.Lock()
	t.frames[d.FrameID+d.Frame.ID] = true
	main := ev.Method == "Page.frameNavigated" && ev.SessionID == t.session && d.Frame.ParentID == ""
	if main {
		// A new document: the old numbers point nowhere. The counter
		// goes on, so that a number from the page before is recognised
		// as stale and never means another element.
		t.refs, t.byRef = map[outline.Ref]int{}, map[int]outline.Ref{}
		t.frameOf, t.masked = map[outline.Ref]string{}, map[outline.Ref]bool{}
		t.last, t.found = nil, nil
		t.inflight = map[string]time.Time{} // its requests died with the old one
	}
	t.mu.Unlock()
	if main && !pageScheme(d.Frame.URL) {
		// Chromium itself keeps web pages from navigating to file: or
		// chrome:; should one get there all the same, it is left at once.
		t.note("The page went to an address that is not a web page; it was closed.")
		go t.p.conn.Call(t.session, "Page.navigate", cdp.M{"url": "about:blank"}, nil)
	}
}

// pageScheme says that a main-frame URL is one a tab may rest on.
func pageScheme(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	switch u.Scheme {
	case "http", "https", "about", "chrome-error":
		return true
	}
	return false
}

func (t *tab) onAttached(ev cdp.Event) {
	var a attached
	json.Unmarshal(ev.Params, &a)
	if a.TargetInfo.Type != "iframe" {
		// Workers: let them run, do not track them. Their requests go
		// through the egress proxy like all others, so the address rules
		// hold; the submit hold does not see them (docs/browserd.md).
		go func() {
			t.p.conn.Call(a.SessionID, "Runtime.runIfWaitingForDebugger", nil, nil)
			t.p.conn.Call(ev.SessionID, "Target.detachFromTarget", cdp.M{"sessionId": a.SessionID}, nil)
		}()
		return
	}
	t.mu.Lock()
	t.children[a.SessionID] = a.TargetInfo.TargetID
	t.frames[a.TargetInfo.TargetID] = true
	t.mu.Unlock()
	t.m.register(a.SessionID, t)
	go t.initSession(a.SessionID, a.WaitingForDebugger)
}

// onDialog answers a JavaScript dialog at once (the renderer is blocked
// while it is open) and remembers what was asked: the model is told in
// the next result, because a flow that needed "OK" has silently not
// happened.
func (t *tab) onDialog(ev cdp.Event) {
	var d struct{ Type, Message string }
	json.Unmarshal(ev.Params, &d)
	msg := outline.Clip(d.Message, 200)
	switch d.Type {
	case "alert":
		t.note(pg(fmt.Sprintf("The page showed a message: %q.", msg)))
	case "beforeunload":
		// Leaving a page is the model's choice; it is not asked twice.
	case "prompt":
		t.note(pg(fmt.Sprintf("The page asked for input: %q — it was answered Cancel.", msg)))
	default:
		t.note(pg(fmt.Sprintf("The page asked: %q — it was answered Cancel.", msg)))
	}
	go t.p.conn.Call(ev.SessionID, "Page.handleJavaScriptDialog", cdp.M{"accept": d.Type == "beforeunload"}, nil)
}

// settle waits until the page is quiet: not loading and no request
// under way for 400 ms; or a request is being held; or limit has
// passed. This is what makes JavaScript-rendered pages readable without
// sleeps. A request older than four seconds no longer counts: it is a
// stream or a long poll, and the page is as ready as it will get.
func (t *tab) settle(limit time.Duration) {
	t.mu.Lock()
	end := time.Now().Add(limit)
	if t.deadline.Before(end) {
		end = t.deadline
	}
	t.mu.Unlock()
	time.Sleep(150 * time.Millisecond) // let a click's navigation begin
	for time.Now().Before(end) {
		t.mu.Lock()
		active := 0
		for _, at := range t.inflight {
			if time.Since(at) < 4*time.Second {
				active++
			}
		}
		held := len(t.queue)
		busy := t.loading || active > held
		quiet := time.Since(t.lastBusy)
		t.mu.Unlock()
		if held > 0 && quiet > 200*time.Millisecond {
			return
		}
		if !busy && quiet > 400*time.Millisecond {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// sessions lists the main session and the child-frame sessions.
func (t *tab) sessions() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := []string{t.session}
	for s := range t.children {
		out = append(out, s)
	}
	return out
}

// eval runs an expression in a session's main world and returns its
// JSON value. The page can make it lie: it is used for what a page may
// say about itself (its text), never for a decision.
func (t *tab) eval(session, expr string, out any) error {
	var r struct {
		Result           struct{ Value json.RawMessage }
		ExceptionDetails *struct{ Text string }
	}
	err := t.call(session, "Runtime.evaluate", cdp.M{"expression": expr, "returnByValue": true, "awaitPromise": true}, &r)
	if err != nil {
		return err
	}
	if r.ExceptionDetails != nil {
		return fmt.Errorf("js: %s", r.ExceptionDetails.Text)
	}
	if out != nil && len(r.Result.Value) > 0 {
		return json.Unmarshal(r.Result.Value, out)
	}
	return nil
}

type frameTree struct {
	Frame struct {
		ID             string `json:"id"`
		SecurityOrigin string `json:"securityOrigin"`
	} `json:"frame"`
	ChildFrames []frameTree `json:"childFrames"`
}

// find returns the frame with that id; "" is the root.
func (ft *frameTree) find(id string) *frameTree {
	if id == "" || ft.Frame.ID == id {
		return ft
	}
	for i := range ft.ChildFrames {
		if f := ft.ChildFrames[i].find(id); f != nil {
			return f
		}
	}
	return nil
}

// childIDs lists the ids of all frames below the root.
func (ft *frameTree) childIDs(acc []string) []string {
	for _, c := range ft.ChildFrames {
		acc = append(acc, c.Frame.ID)
		acc = c.childIDs(acc)
	}
	return acc
}

// text is the visible text of the page, frames included: every
// session's main document, and each same-process child frame read
// through an isolated world (innerText does not cross frame borders).
func (t *tab) text() string {
	var sb strings.Builder
	const js = "document.body ? document.body.innerText : ''"
	for _, s := range t.sessions() {
		var txt string
		if t.eval(s, js, &txt) == nil && txt != "" {
			sb.WriteString(txt + "\n")
		}
		var ft struct {
			FrameTree frameTree `json:"frameTree"`
		}
		if t.call(s, "Page.getFrameTree", nil, &ft) != nil {
			continue
		}
		for _, id := range ft.FrameTree.childIDs(nil) {
			var w struct {
				ID int64 `json:"executionContextId"`
			}
			if t.call(s, "Page.createIsolatedWorld", cdp.M{"frameId": id}, &w) != nil {
				continue
			}
			var r struct{ Result struct{ Value string } }
			t.call(s, "Runtime.evaluate", cdp.M{"expression": js, "contextId": w.ID, "returnByValue": true}, &r)
			if r.Result.Value != "" {
				sb.WriteString(r.Result.Value + "\n")
			}
		}
	}
	return t.clipText(sb.String())
}

// clipText tidies a page's text and keeps it within the cap. Empty
// lines and trailing space go: innerText puts a blank line around every
// block, which costs a model tokens and tells it nothing.
func (t *tab) clipText(s string) string {
	var sb strings.Builder
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimRight(line, " \t\r\u00a0"); strings.TrimSpace(line) != "" {
			sb.WriteString(line + "\n")
		}
	}
	s = sb.String()
	if r := []rune(s); len(r) > t.m.cfg.MaxPageText {
		return string(r[:t.m.cfg.MaxPageText])
	}
	return s
}

// info is the title and address of the page, from the browser's
// navigation history: what the address bar would show, not what the
// page's script claims.
func (t *tab) info() (title, addr string) {
	var h struct {
		CurrentIndex int `json:"currentIndex"`
		Entries      []struct{ URL, Title string }
	}
	if t.call(t.session, "Page.getNavigationHistory", nil, &h) != nil || h.CurrentIndex >= len(h.Entries) {
		return "", ""
	}
	e := h.Entries[h.CurrentIndex]
	return outline.Clip(e.Title, 120), e.URL
}

// shutdown fails whatever the tab still holds; the context is going.
func (t *tab) shutdown() {
	t.mu.Lock()
	t.closed = true
	q := t.queue
	t.queue, t.pending = nil, nil
	t.mu.Unlock()
	for _, h := range q {
		h.stop()
	}
}

// crashed closes the chat whose renderer died; its next call is told.
func (m *Manager) crashed(c *chat) {
	m.mu.Lock()
	m.forgetLocked(c, "its page crashed")
	m.mu.Unlock()
	m.dispose(c)
}

// ensureStarted gives the chat its context on first use; a chat that
// could not be started is forgotten again.
func (m *Manager) ensureStarted(c *chat) error {
	if c.tabOf(m) != nil {
		return nil
	}
	err := m.start(c)
	if err != nil {
		m.mu.Lock()
		m.forgetLocked(c, "")
		m.mu.Unlock()
		go m.dispose(c)
	}
	return err
}
