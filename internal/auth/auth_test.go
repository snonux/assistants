package auth

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func request(a *Auth, method string, set func(*http.Request)) int {
	h := a.Require(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	req := httptest.NewRequest(method, "http://assistants.test/api/bots", nil)
	if set != nil {
		set(req)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

func TestTokenAndCookie(t *testing.T) {
	a := New("s3cret")
	if code := request(a, "GET", nil); code != 401 {
		t.Errorf("no credentials: %d", code)
	}
	// A reverse proxy's basic auth header is not the app token.
	if code := request(a, "GET", func(r *http.Request) { r.SetBasicAuth("paul", "s3cret") }); code != 401 {
		t.Errorf("basic auth: %d", code)
	}
	for _, set := range []func(*http.Request){
		func(r *http.Request) { r.Header.Set("Authorization", "Bearer s3cret") },
		func(r *http.Request) { r.Header.Set(TokenHeader, "s3cret") },
	} {
		if code := request(a, "POST", set); code != 204 {
			t.Errorf("token: %d", code)
		}
	}
	if code := request(a, "GET", func(r *http.Request) { r.Header.Set(TokenHeader, "wrong") }); code != 401 {
		t.Errorf("wrong token: %d", code)
	}

	rec := httptest.NewRecorder()
	if !a.Login(rec, httptest.NewRequest("POST", "/", nil), "s3cret") {
		t.Fatal("login failed")
	}
	cookie := rec.Result().Cookies()[0]
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Errorf("cookie flags: %+v", cookie)
	}
	withCookie := func(r *http.Request) { r.AddCookie(cookie) }
	if code := request(a, "GET", withCookie); code != 204 {
		t.Errorf("cookie: %d", code)
	}
	// A cookie of another token, a forged or an expired one do not work.
	if code := request(New("other"), "GET", withCookie); code != 401 {
		t.Errorf("foreign cookie: %d", code)
	}
	a.now = func() time.Time { return time.Now().Add(31 * 24 * time.Hour) }
	if code := request(a, "GET", withCookie); code != 401 {
		t.Errorf("expired cookie: %d", code)
	}
	if New("").TokenOK("") {
		t.Error("an empty token authenticates")
	}
}

func TestOrigin(t *testing.T) {
	a := New("t")
	tok := func(r *http.Request) { r.Header.Set(TokenHeader, "t") }
	evil := func(r *http.Request) { tok(r); r.Header.Set("Origin", "https://evil.example") }
	same := func(r *http.Request) { tok(r); r.Header.Set("Origin", "https://assistants.test") }
	ws := func(r *http.Request) { evil(r); r.Header.Set("Upgrade", "websocket") }
	if code := request(a, "POST", evil); code != 403 {
		t.Errorf("cross-origin POST: %d", code)
	}
	if code := request(a, "GET", ws); code != 403 {
		t.Errorf("cross-origin websocket: %d", code)
	}
	if code := request(a, "DELETE", same); code != 204 {
		t.Errorf("same-origin DELETE: %d", code)
	}
	if code := request(a, "GET", evil); code != 204 {
		t.Errorf("cross-origin read: %d", code)
	}
}

// Wrong guesses are throttled per source; the right password does not
// get through while a source is throttled, other sources are not
// affected, and a cookie keeps working.
func TestGuessingIsThrottled(t *testing.T) {
	a := New("correct-horse-battery")
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	a.now = func() time.Time { return now }
	req := func(remote, xff, token string) *http.Request {
		r := httptest.NewRequest("GET", "/api/bots", nil)
		r.RemoteAddr = remote
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		r.Header.Set(TokenHeader, token)
		return r
	}
	// The bots' container on loopback cannot dodge by inventing clients.
	for i := 0; i < burst; i++ {
		if a.Authenticated(req("127.0.0.1:5000", "10.9.8."+strconv.Itoa(i), "guess")) {
			t.Fatal("a wrong guess passed")
		}
	}
	if a.Authenticated(req("127.0.0.1:5001", "1.2.3.4", "correct-horse-battery")) {
		t.Error("the right password passed while its source is throttled")
	}
	// Another source, behind the proxy, is not affected.
	if !a.Authenticated(req("10.42.0.7:4000", "203.0.113.9, 10.0.0.1", "correct-horse-battery")) {
		t.Error("another source was locked out")
	}
	// Behind the trusted ingress the client is X-Real-Ip: the last
	// X-Forwarded-For entry is only the relay in front of the ingress,
	// one source for everybody. From another peer the header is a claim.
	a.TrustedProxy = func(r *http.Request) bool { return strings.HasPrefix(r.RemoteAddr, "10.42.0.7:") }
	relayed := func(peer, client, token string) *http.Request {
		r := req(peer, client+", 10.0.0.2", token)
		r.Header.Set("X-Real-Ip", client)
		return r
	}
	for i := 0; i < burst; i++ {
		a.Authenticated(relayed("10.42.0.7:4000", "198.51.100.1", "guess"))
		a.Authenticated(relayed("10.42.0.8:4000", "198.51.100."+strconv.Itoa(100+i), "guess"))
	}
	if a.Authenticated(relayed("10.42.0.7:4000", "198.51.100.1", "correct-horse-battery")) {
		t.Error("the guessing client was not throttled")
	}
	if !a.Authenticated(relayed("10.42.0.7:4000", "198.51.100.2", "correct-horse-battery")) {
		t.Error("a client behind the same relay was locked out")
	}
	if a.Authenticated(relayed("10.42.0.8:4000", "198.51.100.3", "correct-horse-battery")) {
		t.Error("an untrusted peer took a fresh name with X-Real-Ip")
	}
	// A signed-in browser is not either, even from the throttled source.
	rec := httptest.NewRecorder()
	if !a.Login(rec, req("10.42.0.7:4000", "", ""), "correct-horse-battery") {
		t.Fatal("login")
	}
	withCookie := req("127.0.0.1:5002", "", "")
	withCookie.Header.Del(TokenHeader)
	withCookie.AddCookie(rec.Result().Cookies()[0])
	if !a.Authenticated(withCookie) {
		t.Error("the cookie stopped working")
	}
	// Time gives tries back.
	now = now.Add(refill + time.Second)
	if !a.Authenticated(req("127.0.0.1:5003", "", "correct-horse-battery")) {
		t.Error("still throttled after the refill time")
	}
}
