package llmproxy

import (
	"context"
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
)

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
		_, _ = io.WriteString(w, `<html><body>
			<div class="result"><a class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fexample.org%2Fsofia">Sofia</a>
			<div class="result__snippet">Sofia is the <b>capital</b>.</div></div>
			<div class="result"><a class="result__a" href="https://example.net/other">Other</a>
			<div class="result__snippet">Another result.</div></div>
			</body></html>`)
	}))
	defer search.Close()
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<html><head><title>Example page</title><style>x{}</style></head>
			<body><h1>Heading</h1><p>Hello <b>world</b>.</p><script>steal()</script></body></html>`)
	}))
	defer page.Close()

	p := New(Config{})
	p.web.searchURL = search.URL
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

func TestParseSearchRSS(t *testing.T) {
	body := []byte(`<?xml version="1.0"?><rss version="2.0"><channel>
		<title>Search</title>
		<item><title>First &amp; best</title><link>https://example.org/a</link><description>A &lt;b&gt;snippet&lt;/b&gt;.</description></item>
		<item><title>Second</title><link>https://example.net/b</link><description>More.</description></item>
		<item><title>Third</title><link>https://example.com/c</link><description>Even more.</description></item>
		</channel></rss>`)
	results, err := parseSearchAnswer(body, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("got %d results", len(results))
	}
	if results[0].Title != "First & best" || results[0].URL != "https://example.org/a" || !strings.Contains(results[0].Content, "snippet") {
		t.Errorf("first result: %+v", results[0])
	}
}

// A name that resolves to a public and an internal address is refused
// before any connection is attempted (DNS rebinding).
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
	for _, in := range []string{
		"javascript:alert(1)",
		"//duckduckgo.com/l/?uddg=javascript%3Aalert(1)",
		"https://duckduckgo.com/l/?uddg=file%3A%2F%2F%2Fetc%2Fpasswd",
	} {
		if got := resultURL(in); got != "" {
			t.Errorf("resultURL(%q) = %q, want refused", in, got)
		}
	}
	if got := resultURL("//duckduckgo.com/l/?uddg=https%3A%2F%2Fexample.org%2Fx"); got != "https://example.org/x" {
		t.Errorf("an ordinary result was changed: %q", got)
	}
}
