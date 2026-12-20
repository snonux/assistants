package oura

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// tokenServer plays Oura's /oauth/token: it answers a code exchange or
// a refresh with a fresh pair, and counts the refreshes.
type tokenServer struct {
	*httptest.Server
	exchanges int
	refreshes int
	got       url.Values
}

func newTokenServer(t *testing.T) *tokenServer {
	s := &tokenServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.UserAgent(), "assistants/") {
			t.Error("missing assistants user agent for token request")
		}
		r.ParseForm()
		s.got = r.PostForm
		switch r.PostForm.Get("grant_type") {
		case "authorization_code":
			s.exchanges++
		case "refresh_token":
			s.refreshes++

		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"token_type": "bearer", "access_token": "access-" + time.Now().Format(time.RFC3339Nano),
			"expires_in": 86400, "refresh_token": "refresh-" + time.Now().Format(time.RFC3339Nano),
		})
	}))
	t.Cleanup(s.Close)
	return s
}

func testClient(t *testing.T, tok *tokenServer) *Client {
	t.Helper()
	c := Open(t.TempDir())
	c.TokenURL = tok.Server.URL
	err := c.SetConfig(Config{ClientID: "cid", ClientSecret: "csecret", RedirectURI: "http://localhost:8080/callback"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func exchange(t *testing.T, c *Client, code string) error {
	t.Helper()
	link, err := c.AuthorizeURL()
	if err != nil {
		return err
	}
	u, err := url.Parse(link)
	if err != nil {
		return err
	}
	return c.Exchange(t.Context(), code, u.Query().Get("state"))
}

func TestExchangeStoresTokensSafely(t *testing.T) {
	tok := newTokenServer(t)
	c := testClient(t, tok)
	if !c.Configured() || c.Authorized() {
		t.Fatalf("configured=%v authorized=%v", c.Configured(), c.Authorized())
	}
	if err := exchange(t, c, "the-code"); err != nil {
		t.Fatal(err)
	}
	if tok.exchanges != 1 || tok.got.Get("code") != "the-code" || tok.got.Get("client_secret") != "csecret" {
		t.Fatalf("exchange call: %+v", tok.got)
	}
	if !c.Authorized() {
		t.Fatal("not authorized after exchange")
	}
	// The token file is 0600 and holds a rotated expiry with the buffer.
	data, err := os.ReadFile(filepath.Join(c.dir, "tokens.json"))
	if err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(filepath.Join(c.dir, "tokens.json")); fi.Mode().Perm() != 0o600 {
		t.Errorf("tokens.json mode: %v", fi.Mode().Perm())
	}
	var stored struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresAt    int64  `json:"expires_at"`
	}
	if err := json.Unmarshal(data, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.AccessToken == "" || stored.RefreshToken == "" {
		t.Fatalf("no tokens stored: %s", data)
	}
	want := time.Now().Add(24*time.Hour - refreshBuffer).Unix()
	if stored.ExpiresAt < want-5 || stored.ExpiresAt > want+5 {
		t.Errorf("expires_at %d, want about %d", stored.ExpiresAt, want)
	}
}

func TestExchangeErrorDoesNotLeakTheSecret(t *testing.T) {
	tok := newTokenServer(t)
	c := testClient(t, tok)
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"csecret"}`))
	}))
	defer bad.Close()
	c.TokenURL = bad.URL
	err := exchange(t, c, "bad-code")
	if err == nil {
		t.Fatal("exchange of a bad code succeeded")
	}
	if strings.Contains(err.Error(), "csecret") {
		t.Errorf("the error leaks the client secret: %v", err)
	}
	if !strings.Contains(err.Error(), "400") {
		t.Errorf("missing status: %v", err)
	}
}

func TestGetRefreshesOnExpiryAndOn401(t *testing.T) {
	tok := newTokenServer(t)
	c := testClient(t, tok)
	if err := exchange(t, c, "code"); err != nil {
		t.Fatal(err)
	}
	var seen []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.URL.Path+"?"+r.URL.RawQuery)
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "Bearer access-") {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"invalid_token"}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"day":"2026-12-19","score":85}],"next_token":null}`))
	}))
	t.Cleanup(api.Close)
	c.APIBase = api.URL + "/"

	out, err := c.Get(t.Context(), "daily_readiness", url.Values{"start_date": {"2026-12-12"}, "end_date": {"2026-12-19"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `"score":85`) {
		t.Errorf("get: %s", out)
	}
	if len(seen) != 1 {
		t.Fatalf("calls: %v", seen)
	}

	// A token Oura rejects with 401: refreshed once, then retried.
	before := tok.refreshes
	old, _ := c.readTokens()
	staleCalls := 0
	stale := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		staleCalls++
		if staleCalls == 1 {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"invalid_token"}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[],"next_token":null}`))
	}))
	t.Cleanup(stale.Close)
	c.APIBase = stale.URL + "/"
	if _, err := c.Get(t.Context(), "daily_sleep", nil); err != nil {
		t.Fatal(err)
	}
	if staleCalls != 2 {
		t.Errorf("the 401 was not retried: %d calls", staleCalls)
	}
	if tok.refreshes != before+1 {
		t.Errorf("refreshes: %d, want one more", tok.refreshes-before)
	}
	// The fresh token is in the file now.
	data, _ := os.ReadFile(filepath.Join(c.dir, "tokens.json"))
	if len(data) == 0 || strings.Contains(string(data), old.AccessToken) {
		t.Errorf("the refreshed token was not stored: %s", data)
	}
}

func TestGetRefreshesProactively(t *testing.T) {
	tok := newTokenServer(t)
	c := testClient(t, tok)
	if err := exchange(t, c, "code"); err != nil {
		t.Fatal(err)
	}
	// Wind the stored expiry into the past.
	path := filepath.Join(c.dir, "tokens.json")
	data, _ := os.ReadFile(path)
	var m map[string]any
	_ = json.Unmarshal(data, &m)
	m["expires_at"] = time.Now().Add(-time.Hour).Unix()
	data, _ = json.Marshal(m)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	before := tok.refreshes
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[],"next_token":null}`))
	}))
	t.Cleanup(api.Close)
	c.APIBase = api.URL + "/"
	if _, err := c.Get(t.Context(), "daily_activity", nil); err != nil {
		t.Fatal(err)
	}
	if tok.refreshes != before+1 {
		t.Errorf("an expired token was not refreshed before the call: refreshes %d -> %d", before, tok.refreshes)
	}
}

func TestSummaryCoversEveryEndpointIncludingTomorrow(t *testing.T) {
	tok := newTokenServer(t)
	c := testClient(t, tok)
	if err := exchange(t, c, "code"); err != nil {
		t.Fatal(err)
	}
	var calls []url.Values
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Query())
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[],"next_token":null}`))
	}))
	t.Cleanup(api.Close)
	c.APIBase = api.URL + "/"

	out, err := c.Summary(t.Context(), 7, time.Now(), true)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []string{"personal_info", "daily_readiness", "daily_sleep", "daily_activity", "daily_stress", "daily_spo2", "daily_cardiovascular_age", "vO2_max", "sleep", "workout"} {
		if _, ok := out[e]; !ok {
			t.Errorf("summary misses %s", e)
		}
	}
	// Nine of the ten take a date range; Oura reads end_date as
	// exclusive, so it runs to tomorrow to catch last night's sleep.
	today := time.Now()
	wantStart := today.AddDate(0, 0, -6).Format("2006-01-02")
	wantEnd := today.AddDate(0, 0, 1).Format("2006-01-02")
	ranged := 0
	for _, q := range calls {
		if q.Get("start_date") == "" {
			continue // personal_info
		}
		ranged++
		if q.Get("start_date") != wantStart || q.Get("end_date") != wantEnd {
			t.Errorf("range %s..%s, want %s..%s", q.Get("start_date"), q.Get("end_date"), wantStart, wantEnd)
		}
	}
	if ranged != 9 {
		t.Errorf("date-ranged calls: %d, want 9", ranged)
	}
}

func TestAuthorizeURL(t *testing.T) {
	c := testClient(t, newTokenServer(t))
	u, err := c.AuthorizeURL()
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(u)
	if err != nil {
		t.Fatal(err)
	}
	q := parsed.Query()
	if q.Get("client_id") != "cid" || q.Get("redirect_uri") != "http://localhost:8080/callback" {
		t.Errorf("authorize url: %s", u)
	}
	if q.Get("response_type") != "code" {
		t.Errorf("response_type: %s", u)
	}
	for _, scope := range []string{"personal", "daily", "spo2", "heart_health", "stress", "workout"} {
		if !strings.Contains(q.Get("scope"), scope) {
			t.Errorf("scope %q missing from %s", scope, u)
		}
	}
}

func TestNotConfiguredSaysSo(t *testing.T) {
	c := Open(t.TempDir())
	if err := exchange(t, c, "code"); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Errorf("exchange without a config: %v", err)
	}
	if _, err := c.Get(t.Context(), "sleep", nil); err == nil || !strings.Contains(err.Error(), "not authorized") {
		t.Errorf("get without tokens: %v", err)
	}
	if err := c.SetConfig(Config{ClientID: "x"}); err == nil {
		t.Error("an incomplete config was accepted")
	}
}

func TestActivitySummary(t *testing.T) {
	c := testClient(t, newTokenServer(t))
	if err := exchange(t, c, "code"); err != nil {
		t.Fatal(err)
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/daily_activity":
			_, _ = w.Write([]byte(`{"data":[{"day":"2026-12-19","active_calories":400,"total_calories":2000,"id":"private"},{"day":"2026-12-20","steps":9999}]}`))
		case "/workout":
			if r.URL.Query().Get("next_token") == "" {
				_, _ = w.Write([]byte(`{"data":[],"next_token":"private"}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"day":"2026-12-19","activity":"running","calories":225,"label":"private"}]}`))
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	defer api.Close()
	c.APIBase = api.URL + "/"
	out, err := c.Summary(t.Context(), 1, time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC), false)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(out)
	for _, want := range []string{`"active_calories":400`, `"total_calories":2000`, `"calories":225`, `"activity":"running"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("missing %s in %s", want, data)
		}
	}
	if strings.Contains(string(data), "private") || strings.Contains(string(data), "9999") {
		t.Fatalf("unrequested data: %s", data)
	}
}

func TestConcurrentRejectionsShareRefresh(t *testing.T) {
	tok := newTokenServer(t)
	c := testClient(t, tok)
	if err := exchange(t, c, "code"); err != nil {
		t.Fatal(err)
	}
	old, err := c.readTokens()
	if err != nil {
		t.Fatal(err)
	}
	// Both requests must leave with the old token before either can refresh.
	var rejected atomic.Int32
	both := make(chan struct{})
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.UserAgent(), "assistants/") {
			t.Error("missing assistants user agent for data request")
		}
		if r.Header.Get("Authorization") == "Bearer "+old.AccessToken {
			if rejected.Add(1) == 2 {
				close(both)
			}
			select {
			case <-both:
			case <-r.Context().Done():
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer api.Close()
	c.APIBase = api.URL + "/"
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	results := make(chan error, 2)
	for range 2 {
		go func() { _, err := c.Get(ctx, "workout", nil); results <- err }()
	}
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if tok.refreshes != 1 || rejected.Load() != 2 {
		t.Fatalf("%d refreshes for %d rejected requests", tok.refreshes, rejected.Load())
	}
}
