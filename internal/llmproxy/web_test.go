package llmproxy

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type webRoundTripFunc func(*http.Request) (*http.Response, error)

func (f webRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestWebToolsShareAdmissionAndReleaseOnCancellation(t *testing.T) {
	p := New(Config{})
	p.web.searches.list[0].url = "https://example.org/search"
	p.web.active = make(chan struct{}, 1)
	started := make(chan struct{})
	var upstreamCalls atomic.Int32
	p.web.client.Transport = webRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		upstreamCalls.Add(1)
		if r.URL.Path == "/held" {
			select {
			case started <- struct{}{}:
			case <-r.Context().Done():
			}
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		body := "<p>Example</p>"
		if r.URL.Path == "/search" {
			body = `{"results":[]}`
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	cancelFetch := startHeldWebFetch(t, p, started)
	for path, body := range map[string]string{
		"/web/search": `{"query":"example"}`,
		"/web/fetch":  `{"url":"https://example.org/page"}`,
	} {
		if got := post(p, path, body).Code; got != http.StatusServiceUnavailable {
			t.Errorf("%s while busy: HTTP %d, want 503", path, got)
		}
	}
	cancelFetch()
	if got := post(p, "/web/search", `{"query":"example"}`).Code; got != http.StatusOK {
		t.Errorf("search after cancellation: HTTP %d, want 200", got)
	}
	if got := upstreamCalls.Load(); got != 2 {
		t.Errorf("upstream calls: got %d, want 2", got)
	}
}

func TestWebAdmissionRejectsCanceledContext(t *testing.T) {
	h := newWebHandler()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/web/search", nil)
	if h.admit(httptest.NewRecorder(), req) || len(h.active) != 0 {
		t.Fatal("canceled request acquired a slot")
	}
}

func startHeldWebFetch(t *testing.T, p *Proxy, started <-chan struct{}) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	stop := func() {
		cancel()
		<-done
	}
	t.Cleanup(stop)
	go func() {
		defer close(done)
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/web/fetch",
			strings.NewReader(`{"url":"https://example.org/held"}`))
		p.ServeHTTP(httptest.NewRecorder(), req)
	}()
	select {
	case <-started:
	case <-done:
		t.Fatal("request failed to reach the fake upstream")
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the fake upstream")
	}
	return stop
}

// allowWebHost gives the test handler the development exception of the
// browser's address rules: an exact host:port that may be reached. In a
// server the list is empty.
func allowWebHost(t *testing.T, p *Proxy, raw string) {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if p.web.allow == nil {
		p.web.allow = map[string]bool{}
	}
	p.web.allow[strings.ToLower(u.Host)] = true
}

// The web tools do not need an LLM provider key, and do not spend the
// daily LLM request budget.
func TestWebToolsWorkWithoutProviderKeys(t *testing.T) {
	search := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") != "capital of Bulgaria" {
			t.Errorf("query: %q", r.URL.Query().Get("q"))
		}
		if r.URL.Query().Get("format") != "json" || r.Header.Get("Authorization") != "" {
			t.Errorf("search backend request: format=%q, auth present=%v", r.URL.Query().Get("format"), r.Header.Get("Authorization") != "")
		}
		_, _ = io.WriteString(w, `{"results":[
			{"title":"Sofia","url":"https://example.org/sofia","content":"Sofia is the capital."},
			{"title":"Other","url":"https://example.net/other","content":"Another result."}
		]}`)
	}))
	defer search.Close()
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<html><head><title>Example page</title><style>x{}</style></head>
			<body><h1>Heading</h1><p>Hello <b>world</b>.</p><script>steal()</script></body></html>`)
	}))
	defer page.Close()

	p := New(Config{})
	p.web.searches.list[0].url = search.URL
	allowWebHost(t, p, search.URL)
	allowWebHost(t, p, page.URL)

	rec := post(p, "/web/search", `{"query":"capital of Bulgaria","max_results":1}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("search: %d %s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"title":"Sofia"`) || !strings.Contains(body, `"url":"https://example.org/sofia"`) {
		t.Fatalf("search results: %s", body)
	}
	if strings.Contains(body, "example.net") {
		t.Errorf("max_results was not applied: %s", body)
	}

	rec = post(p, "/web/fetch", `{"url":`+strconvQuote(page.URL)+`}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("fetch: %d %s", rec.Code, rec.Body)
	}
	body = rec.Body.String()
	if !strings.Contains(body, `"title":"Example page"`) || !strings.Contains(body, "Heading") || !strings.Contains(body, "Hello world") {
		t.Fatalf("fetched page: %s", body)
	}
	if strings.Contains(body, "steal()") || strings.Contains(body, "x{}") {
		t.Errorf("script or style text was returned: %s", body)
	}
	if got := p.Usage().Requests; got != 0 {
		t.Errorf("web tools spent %d LLM requests", got)
	}
}

func strconvQuote(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
}

// A direct fetch is not a way into the pod's own network or the cloud
// metadata service, including through a redirect.
func TestWebFetchRefusesInternalAddresses(t *testing.T) {
	var hits atomic.Int32
	secret := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = io.WriteString(w, "secret")
	}))
	defer secret.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Redirect(w, &http.Request{}, secret.URL, http.StatusFound)
	}))
	defer redirect.Close()

	p := New(Config{})
	allowWebHost(t, p, redirect.URL)
	for _, target := range []string{
		"http://127.0.0.1/secret",
		"http://localhost:8080/secret",
		"http://169.254.169.254/latest/meta-data",
		"http://10.1.2.3/private",
		"file:///etc/passwd",
		redirect.URL,
	} {
		rec := post(p, "/web/fetch", `{"url":`+strconvQuote(target)+`}`)
		if rec.Code == http.StatusOK {
			t.Errorf("fetch %s: succeeded (%s)", target, rec.Body)
		}
	}
	if hits.Load() != 0 {
		t.Errorf("an internal address was reached %d times", hits.Load())
	}
}

// Only the web paths are the new routes; a browser page cannot make
// this request either.
func TestWebRoutesArePostOnlyAndNotForPages(t *testing.T) {
	p := New(Config{})
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8081/web/search", nil)
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET /web/search: %d, want 405", rec.Code)
	}
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8081/web/search", strings.NewReader(`{"query":"x"}`))
	req.Header.Set("Origin", "https://evil.example")
	rec = httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("a page's request: %d, want 403", rec.Code)
	}
}

func TestParseSearchJSONKeepsOnlyDistinctWebResults(t *testing.T) {
	body := []byte(`{"results":[
		{"title":"  First & best ", "url":"https://example.org/a#text", "content":"A snippet."},
		{"title":"Duplicate", "url":"https://example.org/a"},
		{"title":"Unsafe", "url":"javascript:alert(1)"},
		{"title":"Second", "url":"https://example.net/b", "content":"More."},
		{"title":"Third", "url":"https://example.com/c"}
	]}`)
	results, err := parseSearchAnswer(body, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 || results[0] != (webResult{Title: "First & best", URL: "https://example.org/a", Content: "A snippet."}) || results[1].Title != "Second" {
		t.Fatalf("unexpected results: %+v", results)
	}
}

func TestWebFetchRefusesMixedDNSAnswers(t *testing.T) {
	p := New(Config{})
	dialed := false
	p.web.lookup = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("93.184.216.34"), netip.MustParseAddr("127.0.0.1")}, nil
	}
	p.web.dialIP = func(context.Context, string, string) (net.Conn, error) {
		dialed = true
		return nil, errors.New("must not be called")
	}
	rec := post(p, "/web/fetch", `{"url":"http://rebind.example/"}`)
	if rec.Code == http.StatusOK {
		t.Fatalf("fetch succeeded: %s", rec.Body)
	}
	if dialed {
		t.Error("a connection was attempted after a forbidden DNS answer")
	}
}

func TestSearchResultURLKeepsOnlyWebAddresses(t *testing.T) {
	for _, in := range []string{"javascript:alert(1)", "file:///etc/passwd", "https://user@example.com", "/local/path"} {
		if got := webResultURL(in); got != "" {
			t.Errorf("webResultURL(%q) = %q, want refused", in, got)
		}
	}
}

func TestWebFetchReportsSourceURLs(t *testing.T) {
	for _, canonical := range []struct{ href, want string }{
		{"/tower", "https://encyclopedia.example/tower"},
		{"https://unrelated.example/page", ""},
	} {
		p := New(Config{})
		p.web.client.Transport = webRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/alias" {
				return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {"/tower/print"}}, Body: http.NoBody, Request: r}, nil
			}
			html := `<head><title>Tower</title><link rel="canonical" href="` + canonical.href +
				`"></head><article><p>In 1957 it reached 320.75 m.</p></article>`
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/html"}}, Body: io.NopCloser(strings.NewReader(html)), Request: r}, nil
		})
		rec := post(p, "/web/fetch", `{"url":"https://encyclopedia.example/alias"}`)
		var result struct{ URL, Canonical, Content string }
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusOK || result.URL != "https://encyclopedia.example/tower/print" || result.Canonical != canonical.want || !strings.Contains(result.Content, "320.75") {
			t.Fatalf("canonical %q: HTTP %d: %+v", canonical.href, rec.Code, result)
		}
	}
}

func TestWebSearchRejectsEngineErrorsAndNonJSON(t *testing.T) {
	p := New(Config{})
	for _, tc := range []struct {
		body string
		code int
	}{
		{body: `{"results":[],"unresponsive_engines":[["engine","timeout"]]}`, code: 502},
		{body: `{"results":[]}`, code: 200},
		{body: `<html><p>Search response unavailable</p></html>`, code: 502},
	} {
		p.web.client.Transport = webRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tc.body)), Request: r}, nil
		})
		rec := post(p, "/web/search", `{"query":"7UP Zero Sugar ingredients"}`)
		if rec.Code != tc.code {
			t.Errorf("backend %q: HTTP %d, want %d", tc.body, rec.Code, tc.code)
		}
	}
}

func TestConfiguredSearchBackendKeepsDirectFetchSeparate(t *testing.T) {
	var followed bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search":
			if got := r.URL.Query().Get("q"); got != "7UP Zero Sugar състав България" {
				t.Errorf("query: %q", got)
			}
			http.Redirect(w, r, "/should-not-follow", http.StatusFound)
		default:
			followed = true
			t.Error("unexpected request to the configured backend")
		}
	}))
	defer upstream.Close()
	endpoint, err := url.Parse(upstream.URL + "/search")
	if err != nil {
		t.Fatal(err)
	}
	p := New(Config{SearchURLs: []*url.URL{endpoint}, OllamaKey: "test-unused", OpenRouterKey: "test-unused"})
	if got := post(p, "/web/search", `{"query":"7UP Zero Sugar състав България"}`).Code; got != 502 {
		t.Fatalf("search redirect: HTTP %d, want 502", got)
	}
	if got := post(p, "/web/fetch", `{"url":`+strconvQuote(upstream.URL+"/private")+`}`).Code; got != 400 {
		t.Fatalf("private page fetch: HTTP %d, want 400", got)
	}
	if followed || p.Usage().Requests != 0 {
		t.Fatal("search followed a redirect or used a model request")
	}
}
