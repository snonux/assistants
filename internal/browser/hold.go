package browser

import (
	"bytes"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"git.buetow.org/assistants/internal/browser/cdp"
	"git.buetow.org/assistants/internal/browser/outline"
)

// The submit hold. Nothing a model typed into a page leaves the browser
// before a person agreed: the daemon remembers every value it filled
// and every file it attached in the tab, pauses each request of the
// page at the network (Fetch.requestPaused) and holds
//
//   - any request, of any method, whose URL or body carries one of
//     those values (a form POST, a fetch() POST, a GET form or search
//     with the value in the address);
//   - a multipart request while files are attached;
//   - the request that follows a click the daemon recognised as
//     submitting a form, whatever it carries.
//
// A held request waits until the caller answers confirm(token, yes|no)
// or HoldTimeout passes, which counts as "no". The summary shown to the
// person is built here from the request itself, never from what the
// model says it is doing.
//
// What this does NOT cover, stated plainly:
//
//   - The page guard (guard.go) refuses WebSockets, WebRTC, workers
//     and sendBeacon to every host that is not on the development
//     allow list, and WebRTC always. A normal pod has an empty allow
//     list. On an allow-listed host those channels are allowed as the
//     development exception they are, and their messages are not held.
//   - A value the page transformed before sending (hash, base64,
//     split) is held when it goes in a request body, a beacon, a
//     document/XHR/fetch address or query. A value encrypted with a
//     cipher of the page's own is held in a body, but in a path or a
//     query only when it is still a common encoding or hash of what
//     was typed. Headers, cookies and static sub-resource addresses
//     are not searched.
//   - Values shorter than three characters are not looked for (a "1"
//     is in every address); they are covered by the submit click only.
//
// The pod's NetworkPolicy and the address rules bound where data can
// go; the hold decides when. It is a guard against a model sending a
// form by mistake or under a page's instruction, not a data-loss
// barrier against a page written to defeat it.

// Policy is the caller's word, per call, on when to ask.
type Policy struct {
	Mode    string   `json:"mode"`    // ask (default), allow-domains, never
	Domains []string `json:"domains"` // for allow-domains: hosts that need no confirmation
}

// asks says whether a request to host needs a confirmation at all.
func (p Policy) asks(host string) bool {
	switch p.Mode {
	case "never":
		return false
	case "allow-domains":
		host = strings.ToLower(host)
		for _, d := range p.Domains {
			d = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(d)), ".")
			if d != "" && (host == d || strings.HasSuffix(host, "."+d)) {
				return false
			}
		}
	}
	return true
}

// filledValue is something the daemon put into the page.
type filledValue struct {
	label, value string
	show         string // what a person reads instead of value: a select's option as labelled
	masked       bool   // a password or a secret: matched, never shown
	file         bool   // value is a file name
}

// heldReq is one request paused at the network.
type heldReq struct {
	session, id, networkID string
	method, resType, ctype string
	u                      *url.URL
	body                   string
	matched                []filledValue
	// Force explicit confirmation for unreadable data or a transformed
	// value. Unfamiliar field names could themselves carry that data.
	forceAsk bool
	timer    *time.Timer
	done     bool // guarded by tab.mu
	t        *tab
}

// hold is a set of held requests a person is being asked about.
type hold struct {
	token string
	reqs  []*heldReq
	conf  *Confirmation
}

// Confirmation is what the caller shows the person and answers with.
type Confirmation struct {
	Token     string    `json:"token"`
	ExpiresIn int       `json:"expires_in_seconds"`
	Requests  []Summary `json:"requests"`
	Text      string    `json:"text"` // the same, as sentences
	// NoGrant is set when a request has content the login's one
	// sign-in grant must not cover (a transformed copy of the password,
	// say). The caller then asks even where it might otherwise use the
	// grant. It is the daemon's word; clients do not need it.
	NoGrant bool `json:"no_grant,omitempty"`
}

// Summary describes one held request.
type Summary struct {
	Origin      string         `json:"origin"`
	Path        string         `json:"path"`
	Method      string         `json:"method"`
	Fields      []SummaryField `json:"fields"`
	Files       []string       `json:"files,omitempty"`
	OtherFields []string       `json:"other_fields,omitempty"` // names only: sent, but not typed by the browser
}

// SummaryField is one value the browser filled that the request carries.
type SummaryField struct {
	Label  string `json:"label"`
	Value  string `json:"value"` // "••••••" when Masked
	Masked bool   `json:"masked,omitempty"`
}

const maskText = "••••••"

type pausedEvent struct {
	RequestID    string `json:"requestId"`
	NetworkID    string `json:"networkId"`
	FrameID      string `json:"frameId"`
	ResourceType string `json:"resourceType"`
	Request      struct {
		URL         string            `json:"url"`
		Method      string            `json:"method"`
		PostData    string            `json:"postData"`
		HasPostData bool              `json:"hasPostData"`
		Headers     map[string]string `json:"headers"`
	} `json:"request"`
}

// onPaused decides about every request of the page before it leaves:
// refused by the address rules, refused by the page-load cap, held for
// confirmation, or let through.
func (t *tab) onPaused(ev cdp.Event) {
	var d pausedEvent
	json.Unmarshal(ev.Params, &d)
	r := &heldReq{t: t, session: ev.SessionID, id: d.RequestID, networkID: d.NetworkID,
		method: d.Request.Method, resType: d.ResourceType, body: d.Request.PostData}
	for k, v := range d.Request.Headers {
		if strings.EqualFold(k, "content-type") {
			r.ctype = strings.ToLower(v)
		}
	}
	doc := d.ResourceType == "Document"
	if why := t.m.rules.checkURL(d.Request.URL, doc); why != "" {
		if doc {
			t.note(pg(fmt.Sprintf("The address %s was not opened: %s.", outline.Clip(d.Request.URL, 120), why)))
		}
		r.answer(false, "BlockedByClient")
		return
	}
	r.u, _ = url.Parse(d.Request.URL)
	if doc && d.FrameID == t.targetID && !t.allowNav() {
		t.note(fmt.Sprintf("Too many page loads in a minute (the limit is %d); this one was stopped. Wait a little.", t.m.cfg.NavPerMinute))
		t.mu.Lock()
		t.stopped = true
		t.mu.Unlock()
		r.answer(false, "Aborted")
		return
	}
	if r.u == nil || !t.wantsHold(r, d.Request.HasPostData) {
		r.answer(true, "")
		return
	}
	t.enqueue(r)
}

// allowNav counts the main frame's page loads of the last minute.
func (t *tab) allowNav() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	keep := t.navAt[:0]
	for _, at := range t.navAt {
		if now.Sub(at) < time.Minute {
			keep = append(keep, at)
		}
	}
	t.navAt = keep
	if len(t.navAt) >= t.m.cfg.NavPerMinute {
		return false
	}
	t.navAt = append(t.navAt, now)
	return true
}

func sendsBody(method string) bool {
	return method != "GET" && method != "HEAD" && method != "OPTIONS"
}

// wantsHold applies the rules at the top of this file to one request.
func (t *tab) wantsHold(r *heldReq, hasBody bool) bool {
	methodSendsBody := sendsBody(r.method)
	maySendBody := hasBody || r.body != "" || methodSendsBody
	t.mu.Lock()
	policy, filled := t.policy, append([]filledValue(nil), t.filled...)
	agreed := t.confirmed[originOf(r.u)]
	armed := time.Now().Before(t.armedUntil) && (r.resType == "Document" || maySendBody)
	// The arm is left on while the logical submit's requests are being
	// asked about: a decoy must not disarm the real form that follows.
	// answerHold clears it after the person has answered.
	t.mu.Unlock()
	if !policy.asks(r.u.Hostname()) || (len(filled) == 0 && !armed) {
		return false
	}
	readable := t.inspectBody(r, hasBody)
	r.matched = matchValues(filled, r.u.String(), r.body, maySendBody && strings.HasPrefix(r.ctype, "multipart/"))
	// Chromium can report post data without providing its bytes. The
	// login grant cannot approve a request whose body we could not read.
	if !readable {
		r.forceAsk = true
		return true
	}
	// A page can change a value before it sends it (hash, encrypt,
	// base64, split), so its text need not contain what was typed. While
	// anything is filled, a request that could carry such a value is
	// held even when nothing was recognised, and the person is shown
	// the request. The search's own results page is the exception: its
	// address carries the word the person already agreed to send.
	blind := len(filled) > 0 && (maySendBody || blindRequest(r, filled))
	sent := map[string]bool{}
	for _, v := range r.matched {
		sent[v.value] = true
	}
	if blind {
		query, err := url.ParseQuery(r.u.RawQuery)
		if err != nil || transformedRequest(r, query, filled) || r.sensitiveFieldNames(query, filled) {
			r.forceAsk = true
			return true
		}
		switch {
		case len(r.matched) == 0:
			return true
		case maySendBody && unknownBody(r, sent):
			return true
		case !methodSendsBody && r.u.RawQuery != "":
			if unknownQuery(query, sent) {
				return true
			}
		}
	}
	fresh := false
	for _, v := range r.matched {
		// What the person already agreed to send to this site passes:
		// the results page of a confirmed search carries the search word
		// in every link, and asking again for each would teach them to
		// stop reading.
		if !agreed[v.value] {
			fresh = true
		}
	}
	return fresh || armed
}

// inspectBody uses Chromium's network request when the pause event
// reports body data without including it.
func (t *tab) inspectBody(r *heldReq, reported bool) bool {
	if !reported || r.body != "" {
		return true
	}
	if r.networkID == "" {
		return false
	}
	var data struct {
		PostData *string `json:"postData"`
	}
	err := t.p.conn.Call(r.session, "Network.getRequestPostData", cdp.M{"requestId": r.networkID}, &data)
	if err != nil || data.PostData == nil {
		return false
	}
	r.body = *data.PostData
	return true
}

// blindRequest identifies address-bearing requests that could carry a
// transformed value. The caller checks separately for request bodies.
func blindRequest(r *heldReq, filled []filledValue) bool {
	if r.resType == "Ping" || r.resType == "XHR" || r.resType == "Fetch" {
		return true
	}
	if r.resType != "Document" {
		return false
	}
	if r.u.RawQuery != "" {
		return true
	}
	return transformedPath(r.u, filled)
}

// sensitiveFieldNames checks decoded names, including JSON object keys
// at any depth. A field name can carry data as readily as its value.
func (r *heldReq) sensitiveFieldNames(query url.Values, filled []filledValue) bool {
	sensitive := func(name string) bool {
		for _, v := range filled {
			if v.masked && len(v.value) >= 3 && strings.Contains(name, v.value) {
				return true
			}
		}
		return transformed(name, filled)
	}
	if containsFieldName(query, sensitive) {
		return true
	}
	if r.body == "" {
		return false
	}
	switch {
	case strings.HasPrefix(r.ctype, "application/x-www-form-urlencoded"):
		form, err := url.ParseQuery(r.body)
		return err != nil || containsFieldName(form, sensitive)
	case strings.Contains(r.ctype, "json"):
		return unknownJSONText([]byte(r.body), nil, sensitive)
	}
	return false
}

func containsFieldName(values url.Values, matches func(string) bool) bool {
	for name := range values {
		if matches(name) {
			return true
		}
	}
	return false
}

// unknownBody reports whether a body carries something other than the
// values the person agreed to send. A form is read value by value (so
// repeated names count), JSON by its values, and any other type is
// unknown unless it is exactly an agreed value.
func unknownBody(r *heldReq, sent map[string]bool) bool {
	if r.body == "" {
		return false
	}
	switch {
	case strings.HasPrefix(r.ctype, "application/x-www-form-urlencoded"):
		values, err := url.ParseQuery(r.body)
		if err != nil {
			return true
		}
		return unknownValues(values, sent)
	case strings.Contains(r.ctype, "json"):
		return unknownJSONText([]byte(r.body), sent, nil)
	case strings.HasPrefix(r.ctype, "multipart/"):
		// The body is not read whole; only the names of the fields are.
		return true
	}
	return !sent[r.body]
}

func unknownValues(values url.Values, sent map[string]bool) bool {
	for _, list := range values {
		for _, v := range list {
			if !sent[v] {
				return true
			}
		}
	}
	return false
}

// unknownJSONText scans every JSON object key and value, including
// repeated keys. The caller can check names, known values, or both.
func unknownJSONText(body []byte, sent map[string]bool, sensitive func(string) bool) bool {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if unknownJSONValue(dec, sent, sensitive) {
		return true
	}
	_, err := dec.Token()
	return err != io.EOF
}

func unknownJSONValue(dec *json.Decoder, sent map[string]bool, sensitive func(string) bool) bool {
	tok, err := dec.Token()
	if err != nil {
		return true
	}
	switch x := tok.(type) {
	case json.Delim:
		return unknownJSONContainer(dec, x, sent, sensitive)
	case string, json.Number, bool:
		return sent != nil && !sent[fmt.Sprint(x)]
	case nil:
		return false
	}
	return true
}

func unknownJSONContainer(dec *json.Decoder, delim json.Delim, sent map[string]bool, sensitive func(string) bool) bool {
	if delim != '{' && delim != '[' {
		return true
	}
	for dec.More() {
		if delim == '{' {
			key, err := dec.Token()
			name, ok := key.(string)
			if err != nil || !ok || (sensitive != nil && sensitive(name)) {
				return true
			}
		}
		if unknownJSONValue(dec, sent, sensitive) {
			return true
		}
	}
	_, err := dec.Token()
	return err != nil
}

// unknownQuery allows agreed values and ordinary short page or sort
// values after checking the address for recognized transformations.
func unknownQuery(values url.Values, sent map[string]bool) bool {
	for _, list := range values {
		for _, v := range list {
			if sent[v] {
				continue
			}
			if len(v) > 3 || !isAlphaNum(v) {
				return true
			}
		}
	}
	return false
}

func isAlphaNum(s string) bool {
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return s != ""
}

// transformed reports whether text contains a common encoding or hash
// of a value the browser typed. It does not know a page's own cipher:
// that is why an unknown body is held whole, not searched.
func transformed(text string, filled []filledValue) bool {
	for _, v := range filled {
		for _, form := range transformations(v.value) {
			if form == "" || form == v.value {
				continue
			}
			if len(form) < 8 {
				if text == form {
					return true
				}
				continue
			}
			if strings.Contains(text, form) {
				return true
			}
		}
	}
	return false
}

// transformedPath matches short encodings only as whole decoded path
// components. Substring matching short values catches ordinary paths.
func transformedPath(u *url.URL, filled []filledValue) bool {
	if transformed(u.Path, filled) {
		return true
	}
	parts := strings.Split(u.EscapedPath(), "/")
	for i, part := range parts {
		parts[i], _ = url.PathUnescape(part)
	}
	for _, v := range filled {
		if len(v.value) < 3 {
			continue
		}
		for _, form := range encodings(v.value) {
			if len(form) < 8 && slices.Contains(parts, form) {
				return true
			}
		}
	}
	return false
}

// transformedRequest reports whether the request's address or body
// carries a common encoding or hash of a value the browser typed.
func transformedRequest(r *heldReq, query url.Values, filled []filledValue) bool {
	if r.u != nil && (transformed(r.u.String(), filled) || transformedPath(r.u, filled)) {
		return true
	}
	for _, list := range query {
		for _, value := range list {
			if transformed(value, filled) {
				return true
			}
		}
	}
	return r.body != "" && transformed(r.body, filled)
}

func encodings(v string) []string {
	b := []byte(v)
	return []string{
		base64.StdEncoding.EncodeToString(b), base64.RawStdEncoding.EncodeToString(b),
		base64.URLEncoding.EncodeToString(b), base64.RawURLEncoding.EncodeToString(b),
		hex.EncodeToString(b), strings.ToUpper(hex.EncodeToString(b)),
	}
}

func transformations(v string) []string {
	out := encodings(v)
	b := []byte(v)
	for _, sum := range [][]byte{md5sum(b), sha1sum(b), sha256sum(b)} {
		out = append(out, hex.EncodeToString(sum), base64.StdEncoding.EncodeToString(sum))
	}
	// A value split over two fields or requests.
	if len(v) >= 6 {
		for _, part := range []string{v[:len(v)/2], v[len(v)/2:]} {
			out = append(out, base64.StdEncoding.EncodeToString([]byte(part)), hex.EncodeToString([]byte(part)))
		}
	}
	return out
}

func md5sum(b []byte) []byte    { s := md5.Sum(b); return s[:] }
func sha1sum(b []byte) []byte   { s := sha1.Sum(b); return s[:] }
func sha256sum(b []byte) []byte { s := sha256.Sum256(b); return s[:] }

func originOf(u *url.URL) string {
	return strings.ToLower(u.Scheme + "://" + u.Host)
}

// haystacks are the forms a request's text is searched in: as sent,
// and URL-decoded. Line ends are normalised, as form encoding turns
// them into CR LF.
func haystacks(rawURL, body string) []string {
	var out []string
	for _, s := range []string{rawURL, body} {
		if s == "" {
			continue
		}
		out = append(out, strings.ReplaceAll(s, "\r", ""))
		if dec, err := url.QueryUnescape(s); err == nil && dec != s {
			out = append(out, strings.ReplaceAll(dec, "\r", ""))
		} else if err != nil {
			// A stray % somewhere: decode what can be decoded.
			out = append(out, strings.ReplaceAll(lenientUnescape(s), "\r", ""))
		}
	}
	return out
}

func lenientUnescape(s string) string {
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == '&' || r == '=' || r == '?' })
	for i, p := range parts {
		if d, err := url.QueryUnescape(p); err == nil {
			parts[i] = d
		}
	}
	return strings.Join(parts, "\n")
}

// matchValues finds the filled values a request carries. A value is
// looked for as typed and as JSON writes it; attached files count for
// every multipart request, whose body the browser does not show whole.
func matchValues(filled []filledValue, rawURL, body string, multipart bool) []filledValue {
	hay := haystacks(rawURL, body)
	var out []filledValue
	seen := map[string]bool{}
	for _, v := range filled {
		key := v.label + "\x00" + v.value
		if seen[key] {
			continue
		}
		if v.file {
			if multipart {
				seen[key] = true
				out = append(out, v)
			}
			continue
		}
		needle := strings.ReplaceAll(v.value, "\r", "")
		if len(needle) < 3 && !v.masked || needle == "" {
			continue
		}
		jb, _ := json.Marshal(needle)
		asJSON := string(jb[1 : len(jb)-1])
		for _, h := range hay {
			if strings.Contains(h, needle) || strings.Contains(h, asJSON) {
				seen[key] = true
				out = append(out, v)
				break
			}
		}
	}
	return out
}

// answer lets a paused request go or fails it.
func (r *heldReq) answer(ok bool, reason string) {
	conn := r.t.p.conn
	if ok {
		conn.Call(r.session, "Fetch.continueRequest", cdp.M{"requestId": r.id}, nil)
		return
	}
	conn.Call(r.session, "Fetch.failRequest", cdp.M{"requestId": r.id, "errorReason": reason}, nil)
}

// stop fails a held request for good.
func (r *heldReq) stop() {
	r.timer.Stop()
	go r.answer(false, "Aborted")
}

func (t *tab) enqueue(r *heldReq) {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		r.answer(false, "Aborted")
		return
	}
	r.timer = time.AfterFunc(t.m.cfg.HoldTimeout, func() { t.expire(r) })
	t.queue = append(t.queue, r)
	t.lastBusy = time.Now()
	t.mu.Unlock()
}

// unqueue takes a request out of the held ones; false if it was
// answered already. Locked by the caller.
func (t *tab) unqueueLocked(r *heldReq) bool {
	if r.done {
		return false
	}
	r.done = true
	for i, x := range t.queue {
		if x == r {
			t.queue = append(t.queue[:i], t.queue[i+1:]...)
		}
	}
	return true
}

// expire is the timeout of a hold: no answer is "no".
func (t *tab) expire(r *heldReq) {
	t.mu.Lock()
	ok := t.unqueueLocked(r)
	// An unanswered submit is a no, like an explicit answer: its arm
	// must not catch the person's later, ordinary navigation.
	t.armedUntil = time.Time{}
	t.mu.Unlock()
	if !ok {
		return
	}
	r.answer(false, "Aborted")
	t.note("A request waited for the user's confirmation and was not answered in time; nothing was sent.")
}

// arm marks the next page load or body-carrying request as an explicit
// submit: it is held whatever it carries.
func (t *tab) arm() {
	t.mu.Lock()
	t.armedUntil = time.Now().Add(5 * time.Second)
	t.mu.Unlock()
}

// hasMasked reports whether a held request carries a password or
// another value the daemon hides in a summary.
func hasMasked(r *heldReq) bool {
	for _, v := range r.matched {
		if v.masked {
			return true
		}
	}
	return false
}

// takeHold returns the confirmation that is waiting, making one from
// the held requests if none is. Requests that arrive later are not
// added to a summary a person may already be reading: they wait for
// the next one.
func (t *tab) takeHold() *hold {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.pending != nil {
		alive := false
		for _, r := range t.pending.reqs {
			alive = alive || !r.done
		}
		if alive {
			return t.pending
		}
		t.pending = nil
	}
	if len(t.queue) == 0 {
		return nil
	}
	reqs := append([]*heldReq(nil), t.queue...)
	// A sign-in and a request the page made alongside it are not one
	// question. The hidden password belongs to the login; anything
	// else (a transformed copy of it, for one) is asked about on its
	// own, and the login's one-request grant cannot cover it.
	if len(reqs) > 1 {
		var signIn, rest []*heldReq
		for _, r := range reqs {
			if hasMasked(r) && !r.forceAsk {
				signIn = append(signIn, r)
			} else {
				rest = append(rest, r)
			}
		}
		if len(signIn) > 0 && len(rest) > 0 {
			reqs, t.queue = signIn, rest
		}
	}
	h := &hold{token: randomHex(16), reqs: append([]*heldReq(nil), reqs...)}
	h.conf = &Confirmation{Token: h.token, ExpiresIn: int(t.m.cfg.HoldTimeout.Seconds())}
	for _, r := range reqs {
		h.conf.NoGrant = h.conf.NoGrant || r.forceAsk
	}
	for _, r := range h.reqs {
		h.conf.Requests = append(h.conf.Requests, summarize(r))
	}
	h.conf.Text = confirmText(h.conf.Requests)
	// The question waits for the person now: said without what it holds.
	t.m.log.Printf("browserd: question held chat=%s in %s for %d request(s)", t.c.id, t.m.who(), len(h.reqs))
	t.pending = h
	return h
}

// answerHold releases or fails the requests of a confirmation. It
// reports false when there was nothing left to answer.
func (t *tab) answerHold(token string, yes bool) bool {
	t.mu.Lock()
	h := t.pending
	if h == nil || h.token != token {
		t.mu.Unlock()
		return false
	}
	t.pending = nil
	// The logical submit is answered; its arm does not outlive it.
	t.armedUntil = time.Time{}
	var live []*heldReq
	for _, r := range h.reqs {
		if t.unqueueLocked(r) {
			live = append(live, r)
			if yes {
				t.agreeLocked(r)
			}
		}
	}
	t.mu.Unlock()
	for _, r := range live {
		r.timer.Stop()
		r.answer(yes, "Aborted")
	}
	return len(live) > 0
}

func (t *tab) agreeLocked(r *heldReq) {
	o := originOf(r.u)
	if t.confirmed[o] == nil {
		t.confirmed[o] = map[string]bool{}
	}
	for _, v := range r.matched {
		t.confirmed[o][v.value] = true
	}
}

// summarize describes a held request from the request itself.
func summarize(r *heldReq) Summary {
	s := Summary{Origin: originOf(r.u), Path: r.u.Path, Method: r.method, Fields: []SummaryField{}}
	sent, listed := map[string]bool{}, map[string]bool{}
	for _, v := range r.matched {
		sent[v.value] = true
		shown := v.value
		if v.show != "" {
			shown = v.show
		}
		if listed[v.label+"\x00"+shown] {
			continue // a select's option matched by its label and by its value
		}
		listed[v.label+"\x00"+shown] = true
		switch {
		case v.file:
			s.Files = append(s.Files, shown)
		case v.masked:
			s.Fields = append(s.Fields, SummaryField{Label: v.label, Value: maskText, Masked: true})
		default:
			s.Fields = append(s.Fields, SummaryField{Label: v.label, Value: shown})
		}
	}
	if !r.forceAsk {
		s.OtherFields = otherFields(r, sent)
	}
	return s
}

// otherFields lists the names of what else the request carries: hidden
// inputs, fields the page filled itself. Names only: their values were
// not typed by the browser and may be anything.
func otherFields(r *heldReq, sent map[string]bool) []string {
	vals := url.Values{}
	for k, v := range r.u.Query() {
		vals[k] = v
	}
	switch {
	case strings.HasPrefix(r.ctype, "application/x-www-form-urlencoded"):
		if q, err := url.ParseQuery(r.body); err == nil {
			for k, v := range q {
				vals[k] = v
			}
		}
	case strings.Contains(r.ctype, "json"):
		var obj map[string]any
		if json.Unmarshal([]byte(r.body), &obj) == nil {
			for k, v := range obj {
				vals[k] = []string{fmt.Sprint(v)}
			}
		}
	}
	var names []string
	for k, v := range vals {
		if len(v) > 0 && !sent[v[0]] {
			names = append(names, outline.Clip(k, 40))
		}
	}
	sort.Strings(names)
	if len(names) > 20 {
		names = append(names[:20], fmt.Sprintf("and %d more", len(names)-20))
	}
	return names
}

// confirmText is the summary as a person reads it.
func confirmText(reqs []Summary) string {
	var sb strings.Builder
	for i, s := range reqs {
		if i > 0 {
			sb.WriteString("\n")
		}
		fmt.Fprintf(&sb, "The page wants to send this to %s%s (%s):\n", s.Origin, s.Path, s.Method)
		for _, f := range s.Fields {
			fmt.Fprintf(&sb, "- %s: %s\n", labelOr(f.Label), f.Value)
		}
		for _, f := range s.Files {
			fmt.Fprintf(&sb, "- File: %s\n", f)
		}
		if len(s.Fields) == 0 && len(s.Files) == 0 {
			sb.WriteString("- (nothing the browser typed was recognised in it)\n")
		}
		if len(s.OtherFields) > 0 {
			fmt.Fprintf(&sb, "Also in the request, not typed by the browser: %s\n", strings.Join(s.OtherFields, ", "))
		}
	}
	return sb.String()
}

func labelOr(l string) string {
	if l == "" {
		return "(no label)"
	}
	return l
}
