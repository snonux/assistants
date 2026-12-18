package auth

import (
	"net/http"
	"net/http/httptest"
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
