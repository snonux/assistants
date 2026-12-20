package llmproxy

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// provider is a fake upstream that records what reached it.
type provider struct {
	*httptest.Server
	paths []string
	auth  []string
	extra []string
}

func newProvider(t *testing.T) *provider {
	p := &provider{}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.paths = append(p.paths, r.Method+" "+r.URL.RequestURI())
		p.auth = append(p.auth, r.Header.Get("Authorization"))
		p.extra = append(p.extra, r.Header.Get("X-Evil")+r.Header.Get("Cookie"))
		_, _ = io.WriteString(w, "data: {\"choices\":[]}\n\ndata: {\"usage\":{\"prompt_tokens\":90,\"total_tokens\": 100}}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(p.Close)
	return p
}

func do(t *testing.T, h http.Handler, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer proxy")
	req.Header.Set("X-Evil", "1")
	req.Header.Set("Cookie", "c=1")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestAllowlistAndKey(t *testing.T) {
	up := newProvider(t)
	p := New(Config{OpenRouterKey: "sk-or", OllamaKey: "sk-ol", OpenRouterURL: up.URL + "/api", OllamaURL: up.URL})
	allowed := []string{
		"POST /openrouter/v1/chat/completions", "GET /openrouter/v1/models", "GET /openrouter/v1/models/user",
		"POST /ollama/v1/chat/completions", "POST /ollama/api/web_search", "POST /ollama/api/web_fetch",
	}
	for _, a := range allowed {
		method, path, _ := strings.Cut(a, " ")
		if rec := do(t, p, method, path+"?x=1"); rec.Code != 200 {
			t.Errorf("%s: %d", a, rec.Code)
		}
	}
	if up.paths[0] != "POST /api/v1/chat/completions" || up.auth[0] != "Bearer sk-or" {
		t.Errorf("openrouter got %q with %q", up.paths[0], up.auth[0])
	}
	if up.paths[4] != "POST /api/web_search" || up.auth[4] != "Bearer sk-ol" {
		t.Errorf("ollama got %q with %q", up.paths[4], up.auth[4])
	}
	for _, e := range up.extra {
		if e != "" {
			t.Errorf("a client header reached the provider: %q", e)
		}
	}
	before := len(up.paths)
	refused := []string{
		"GET /openrouter/v1/credits", "GET /openrouter/v1/keys", "POST /openrouter/v1/models",
		"DELETE /ollama/api/delete", "POST /ollama/api/pull", "GET /ollama/v1/chat/completions",
		"POST /ollama/v1/chat/completions/../../api/pull", "POST /other/v1/chat/completions", "GET /",
	}
	for _, r := range refused {
		method, path, _ := strings.Cut(r, " ")
		if rec := do(t, p, method, path); rec.Code != http.StatusForbidden {
			t.Errorf("%s: %d, want 403", r, rec.Code)
		}
	}
	if len(up.paths) != before {
		t.Errorf("a refused request reached the provider: %v", up.paths[before:])
	}
}

func TestCapsAndPersistence(t *testing.T) {
	up := newProvider(t)
	state := filepath.Join(t.TempDir(), "usage.json")
	cfg := Config{OllamaKey: "k", OllamaURL: up.URL, StateFile: state, Limits: Limits{Requests: 3, Tokens: 150}}
	p := New(cfg)
	day := time.Date(2026, 12, 18, 23, 0, 0, 0, time.UTC)
	p.now = func() time.Time { return day }

	if rec := do(t, p, "POST", "/ollama/v1/chat/completions"); rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	if u := p.Usage(); u.Requests != 1 || u.Tokens != 100 {
		t.Fatalf("usage: %+v", u)
	}
	do(t, p, "POST", "/ollama/v1/chat/completions") // 200 tokens now: over the cap
	if rec := do(t, p, "POST", "/ollama/v1/chat/completions"); rec.Code != http.StatusTooManyRequests {
		t.Errorf("over the token cap: %d", rec.Code)
	}
	// A restart does not reset the day's count.
	p2 := New(cfg)
	p2.now = p.now
	if rec := do(t, p2, "POST", "/ollama/v1/chat/completions"); rec.Code != http.StatusTooManyRequests {
		t.Errorf("after restart: %d", rec.Code)
	}
	// The next day does.
	p2.now = func() time.Time { return day.Add(2 * time.Hour) }
	if rec := do(t, p2, "POST", "/ollama/v1/chat/completions"); rec.Code != 200 {
		t.Errorf("next day: %d", rec.Code)
	}
}

func TestProviderWithoutKeyIsOff(t *testing.T) {
	p := New(Config{OllamaKey: "k"})
	if rec := do(t, p, "POST", "/openrouter/v1/chat/completions"); rec.Code != http.StatusForbidden {
		t.Errorf("got %d", rec.Code)
	}
}

func TestKeylessUpstream(t *testing.T) {
	up := newProvider(t)
	p := New(Config{Limits: Limits{Requests: 1}})
	p.upstreams["fixture"] = &upstream{
		base:   mustURL(up.URL, ""),
		routes: []route{{http.MethodPost, chatPath}},
	}
	path := "/fixture" + chatPath
	if rec := do(t, p, http.MethodGet, path); rec.Code != http.StatusForbidden {
		t.Fatalf("unlisted method: %d", rec.Code)
	}
	if rec := do(t, p, http.MethodPost, path); rec.Code != http.StatusOK {
		t.Fatalf("allowed request: %d", rec.Code)
	}
	if len(up.auth) != 1 || up.auth[0] != "" {
		t.Fatalf("expected one request without Authorization, got %q", up.auth)
	}
	if rec := do(t, p, http.MethodPost, path); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("request cap: %d", rec.Code)
	}
}

// The token cap must hold against a caller that leaves the usage out of
// its answers, and against requests made at the same time: the bots'
// container writes the requests, so both are in its hands.
func TestTokenCapHoldsWithoutUsageAndInParallel(t *testing.T) {
	release := make(chan struct{})
	silent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		<-release
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer silent.Close()
	p := New(Config{OllamaKey: "k", OllamaURL: silent.URL, Limits: Limits{Tokens: 3 * minAnswerTokens}})

	codes := make(chan int, 20)
	for i := 0; i < 20; i++ {
		go func() { codes <- do(t, p, "POST", "/ollama/v1/chat/completions").Code }()
	}
	// Those over the cap are refused while the others are still in flight.
	refused := 0
	for refused < 17 {
		select {
		case code := <-codes:
			if code != http.StatusTooManyRequests {
				t.Fatalf("a request finished early with %d", code)
			}
			refused++
		case <-time.After(3 * time.Second):
			t.Fatalf("only %d of 20 concurrent requests were refused", refused)
		}
	}
	close(release)
	for i := 0; i < 3; i++ {
		if code := <-codes; code != 200 {
			t.Errorf("admitted request: %d", code)
		}
	}
	// No usage in the answers: each is charged its estimate, not nothing.
	if u := p.Usage(); u.Tokens < 3*minAnswerTokens {
		t.Errorf("counted %d tokens for 3 answers without usage", u.Tokens)
	}
	if rec := do(t, p, "POST", "/ollama/v1/chat/completions"); rec.Code != http.StatusTooManyRequests {
		t.Errorf("after the cap: %d", rec.Code)
	}
}
