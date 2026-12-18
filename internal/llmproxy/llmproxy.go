// Package llmproxy is the only place the provider API keys are used.
//
// The agent container runs arbitrary bash and reads untrusted web pages,
// so it gets no key. pi and the extension's web tools talk to this
// proxy on loopback with a dummy key; the proxy replaces the
// Authorization header and forwards the few endpoints a chat needs.
// Anything else (account, billing, key management, other models' APIs)
// is refused, and a daily cap on requests and tokens bounds what a bot
// that was talked into a loop can spend.
package llmproxy

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// route is one allowed method and path.
type route struct{ method, path string }

type upstream struct {
	base   *url.URL
	key    string
	routes []route
}

// Limits are the daily caps; zero means no cap.
type Limits struct {
	Requests int64
	Tokens   int64
}

// Usage is one day's count.
type Usage struct {
	Day      string `json:"day"` // UTC date
	Requests int64  `json:"requests"`
	Tokens   int64  `json:"tokens"`
}

// Proxy is the handler. Mount it at "/".
type Proxy struct {
	upstreams map[string]*upstream // by path prefix: "openrouter", "ollama"
	limits    Limits
	stateFile string // usage survives a restart, or a crash loop would reset the cap
	now       func() time.Time

	mu       sync.Mutex
	usage    Usage
	reserved int64 // tokens set aside for requests in flight (see admit)
}

// Config holds the keys and caps.
type Config struct {
	OpenRouterKey string
	OllamaKey     string
	Limits        Limits
	StateFile     string
	// Base URLs, overridden in tests.
	OpenRouterURL string
	OllamaURL     string
}

// New builds the proxy. A provider without a key is left out: its paths
// answer 404.
func New(cfg Config) *Proxy {
	p := &Proxy{upstreams: map[string]*upstream{}, limits: cfg.Limits, stateFile: cfg.StateFile, now: time.Now}
	if cfg.OpenRouterKey != "" {
		p.upstreams["openrouter"] = &upstream{base: mustURL(cfg.OpenRouterURL, "https://openrouter.ai/api"), key: cfg.OpenRouterKey, routes: []route{
			{"POST", "/v1/chat/completions"}, {"GET", "/v1/models"}, {"GET", "/v1/models/user"},
		}}
	}
	if cfg.OllamaKey != "" {
		p.upstreams["ollama"] = &upstream{base: mustURL(cfg.OllamaURL, "https://ollama.com"), key: cfg.OllamaKey, routes: []route{
			{"POST", "/v1/chat/completions"}, {"GET", "/v1/models"},
			{"POST", "/api/web_search"}, {"POST", "/api/web_fetch"},
		}}
	}
	if data, err := os.ReadFile(cfg.StateFile); err == nil {
		_ = json.Unmarshal(data, &p.usage)
	}
	return p
}

func mustURL(s, fallback string) *url.URL {
	if s == "" {
		s = fallback
	}
	u, err := url.Parse(s)
	if err != nil {
		panic(err)
	}
	return u
}

// Usage returns today's count.
func (p *Proxy) Usage() Usage {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.rollLocked()
	return p.usage
}

func (p *Proxy) rollLocked() {
	if day := p.now().UTC().Format("2006-01-02"); p.usage.Day != day {
		p.usage = Usage{Day: day}
	}
}

// admit counts a request and reserves its estimated tokens, or refuses
// it when a cap is reached. The reservation is what makes the token cap
// hold against requests in flight: their real usage is known only when
// their answers end, and without it any number of concurrent requests
// would pass a cap that is already spent.
func (p *Proxy) admit(estimate int64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.rollLocked()
	if p.limits.Requests > 0 && p.usage.Requests >= p.limits.Requests {
		return false
	}
	if p.limits.Tokens > 0 && p.usage.Tokens+p.reserved >= p.limits.Tokens {
		return false
	}
	p.usage.Requests++
	p.reserved += estimate
	p.saveLocked()
	return true
}

// settle ends a request: its reservation goes and what it used is
// counted. A request whose answer named no usage (a stream that was not
// asked to report it, or one cut off before its last chunk) is charged
// its estimate: the provider billed it all the same, and counting
// nothing would let the agent container talk its way past the cap by
// leaving the usage out.
func (p *Proxy) settle(estimate, used int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.rollLocked()
	p.reserved = max(0, p.reserved-estimate)
	if used <= 0 {
		used = estimate
	}
	p.usage.Tokens += used
	p.saveLocked()
}

// estimate guesses the tokens of an exchange from its size in bytes, at
// four bytes a token, with a floor for the answer.
func estimate(requestBytes, responseBytes int64) int64 {
	return max(0, requestBytes)/4 + max(responseBytes/4, minAnswerTokens)
}

// minAnswerTokens is what an answer is assumed to cost at least.
const minAnswerTokens = 500

func (p *Proxy) saveLocked() {
	if p.stateFile == "" {
		return
	}
	data, _ := json.Marshal(p.usage)
	if err := os.WriteFile(p.stateFile, data, 0o600); err != nil {
		log.Printf("llmproxy: saving usage: %v", err)
	}
}

// maxBody bounds one request: a few photos as base64 fit, a runaway
// upload does not.
const maxBody = 48 << 20

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	up := p.upstreams[name]
	if up == nil && (name == "openrouter" || name == "ollama") {
		// A provider without a key has no upstream. Said plainly: the
		// text ends up in front of the user, as the reason their bot
		// did not answer.
		refuse(w, http.StatusForbidden, "this server has no API key for "+name+": pick a model of another provider, or set the key")
		return
	}
	if up == nil || !up.allows(r.Method, "/"+rest) {
		refuse(w, http.StatusForbidden, "this path is not on the proxy's allowlist")
		return
	}
	reserved := estimate(r.ContentLength, 0)
	if !p.admit(reserved) {
		refuse(w, http.StatusTooManyRequests, "the daily LLM budget of this server is used up")
		return
	}
	if !p.readBody(w, r) {
		p.settle(reserved, 1) // nothing was sent on
		return
	}
	p.forward(up, "/"+rest, r.ContentLength, reserved).ServeHTTP(w, r)
}

func (u *upstream) allows(method, path string) bool {
	for _, rt := range u.routes {
		if rt.method == method && rt.path == path {
			return true
		}
	}
	return false
}

func refuse(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": msg}})
}

// passHeaders are the request headers that go upstream. Everything else
// is dropped, the dummy Authorization first of all.
var passHeaders = []string{"Content-Type", "Accept", "X-Session-Id", "X-Session-Affinity", "X-Client-Request-Id"}

// readBody takes the request's body in, bounded, and puts it back with
// its pictures in formats every provider reads (see asPNG). It answers
// the client itself when the body is too large or breaks off.
func (p *Proxy) readBody(w http.ResponseWriter, r *http.Request) bool {
	if r.Body == nil || r.Method != http.MethodPost {
		return true
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		refuse(w, http.StatusRequestEntityTooLarge, "this request is too large for the proxy")
		return false
	}
	body = asPNG(body)
	p.dump(body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	r.Header.Del("Transfer-Encoding")
	r.TransferEncoding = nil
	return true
}

// dump writes a request body to the directory named by
// ASSISTANTS_DEBUG_REQUESTS, for looking at what pi really sends (is
// the prompt a stable prefix, so that provider caches hit?). Off unless
// set: the bodies are whole conversations.
func (p *Proxy) dump(body []byte) {
	dir := os.Getenv("ASSISTANTS_DEBUG_REQUESTS")
	if dir == "" {
		return
	}
	name := filepath.Join(dir, time.Now().UTC().Format("20060102-150405.000000")+".json")
	if err := os.WriteFile(name, body, 0o600); err != nil {
		log.Printf("llmproxy: debug dump: %v", err)
	}
}

// forward proxies one request. requestBytes and reserved are its size
// and the tokens admit set aside for it; exactly one of ModifyResponse
// (through the counter, when the answer's body ends) and ErrorHandler
// settles that reservation.
func (p *Proxy) forward(up *upstream, path string, requestBytes, reserved int64) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme, pr.Out.URL.Host = up.base.Scheme, up.base.Host
			pr.Out.URL.Path, pr.Out.URL.RawPath = up.base.Path+path, ""
			pr.Out.URL.RawQuery = "" // no allowed endpoint takes one
			pr.Out.Host = up.base.Host
			pr.Out.Header = http.Header{}
			for _, h := range passHeaders {
				if v := pr.In.Header.Get(h); v != "" {
					pr.Out.Header.Set(h, v)
				}
			}
			pr.Out.Header.Set("Authorization", "Bearer "+up.key)
			pr.Out.Header.Set("User-Agent", "assistants")
		},
		FlushInterval: -1, // answers stream token by token
		ModifyResponse: func(resp *http.Response) error {
			resp.Body = &tokenCounter{ReadCloser: resp.Body, done: func(used, responseBytes int64) {
				if used <= 0 && resp.StatusCode < 300 {
					used = estimate(requestBytes, responseBytes)
				}
				if resp.StatusCode >= 300 {
					used = 1 // a refused request cost nothing worth counting, and must not be charged its estimate
				}
				p.settle(reserved, used)
			}}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			p.settle(reserved, 1) // nothing was generated
			log.Printf("llmproxy: upstream: %v", err)
			refuse(w, http.StatusBadGateway, "the LLM provider could not be reached")
		},
	}
}

// tokenCounter watches a response go by and reports its token usage.
// Both providers put the usage object at the end of the answer (the
// last streamed chunk, or the end of a JSON body), so the tail of the
// stream is enough and nothing is buffered or re-parsed.
type tokenCounter struct {
	io.ReadCloser
	tail  []byte
	bytes int64
	once  sync.Once
	done  func(tokens, responseBytes int64) // tokens is 0 when the answer named none
}

const tailSize = 4096

var totalTokensRE = regexp.MustCompile(`"total_tokens"\s*:\s*(\d+)`)

func (t *tokenCounter) Read(p []byte) (int, error) {
	n, err := t.ReadCloser.Read(p)
	t.bytes += int64(n)
	t.tail = append(t.tail, p[:n]...)
	if len(t.tail) > 2*tailSize {
		t.tail = append(t.tail[:0], t.tail[len(t.tail)-tailSize:]...)
	}
	if err != nil {
		t.report()
	}
	return n, err
}

func (t *tokenCounter) Close() error {
	t.report()
	return t.ReadCloser.Close()
}

func (t *tokenCounter) report() {
	t.once.Do(func() {
		var n int64
		if all := totalTokensRE.FindAllSubmatch(t.tail, -1); len(all) > 0 {
			n, _ = strconv.ParseInt(string(all[len(all)-1][1]), 10, 64)
		}
		t.done(n, t.bytes)
	})
}
