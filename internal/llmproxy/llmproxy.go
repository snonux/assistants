// Package llmproxy is the only place the provider API keys are used.
//
// The agent container runs arbitrary bash and reads untrusted web pages,
// so it gets no key. pi and the extension's web tools talk to this
// proxy on loopback with a dummy key; the proxy replaces the
// Authorization header and forwards the few endpoints a chat needs.
// Anything else (account, billing, key management, other models' APIs)
// is refused: other paths, models this installation does not offer,
// and requests a web page made a browser send (guard.go). A daily cap
// on requests, tokens and money bounds what a bot that was talked into
// a loop can spend.
package llmproxy

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"math"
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
	// metered: the provider bills per request, so the money cap applies.
	// The other one is a subscription; its models stay usable when the
	// day's money is spent.
	metered bool
}

// Limits are the daily caps; zero means no cap.
type Limits struct {
	Requests int64
	Tokens   int64
	CostUSD  float64
	// Images is how many pictures may be generated per day.
	Images int64
}

// Usage is one day's count.
type Usage struct {
	Day      string `json:"day"` // UTC date
	Requests int64  `json:"requests"`
	Tokens   int64  `json:"tokens"`
	// CostUSD is what the providers charged, as far as their answers
	// said (OpenRouter does, per request), or an estimate from the
	// model's listed price where an answer of a priced model did not.
	CostUSD float64 `json:"cost_usd"`
	// Images is how many pictures were generated (imagegen.go).
	Images int64 `json:"images"`
}

// Proxy is the handler. Mount it at "/".
type Proxy struct {
	upstreams map[string]*upstream // by path prefix; nil marks a cloud provider missing a key
	limits    Limits
	stateFile string // usage survives a restart, or a crash loop would reset the cap
	now       func() time.Time
	hosts     []string // the Host values accepted; empty: any
	catalog   *catalog // the models that may be asked for; nil: any
	// imageModel is the one model pictures are made with; "" switches
	// the route off. imageSlot lets one picture request in at a time.
	imageModel string
	imageSlot  chan struct{}
	imageHTTP  *http.Client
	// Tools, when set, serves the paths under /tools/: the server's own
	// tools for the bots (the browser). They share this listener, and
	// with it the refusal of whatever a web page made a browser send.
	Tools http.Handler
	// web serves /web/search and /web/fetch: provider-independent web
	// tools. They use the public web only, never a model account.
	web *webHandler

	mu       sync.Mutex
	peer     Usage
	usage    Usage
	reserved int64 // tokens set aside for requests in flight (see admit)
}

// Config holds the keys and caps.
type Config struct {
	OpenRouterKey string
	OllamaKey     string
	Limits        Limits
	StateFile     string
	// ModelsFile is pi's models.json. Chat requests for a model that is
	// not in it are refused. Empty (tests): no such check.
	ModelsFile string
	// Hosts are the Host headers the proxy answers to (see Hosts).
	// Empty (tests): any.
	Hosts []string
	// ImageModel is the OpenRouter model that makes pictures; empty: no
	// picture generation. Without an OpenRouter key there is none either.
	ImageModel string
	// Base URLs, overridden in tests.
	OpenRouterURL string
	OllamaURL     string
	// SearchURLs are the operator's search services (SearXNG's JSON), in
	// the order they are used. Empty: the public default.
	SearchURLs []*url.URL
}

// New builds the proxy. Cloud providers require a server-owned key.
func New(cfg Config) *Proxy {
	upstreams := map[string]*upstream{
		"openrouter": cloudUpstream(cfg.OpenRouterURL, "https://openrouter.ai/api", cfg.OpenRouterKey, true,
			route{"POST", chatPath}, route{"GET", "/v1/models"}, route{"GET", "/v1/models/user"}),
		"ollama": cloudUpstream(cfg.OllamaURL, "https://ollama.com", cfg.OllamaKey, false,
			route{"POST", chatPath}, route{"GET", "/v1/models"},
			route{"POST", "/api/web_search"}, route{"POST", "/api/web_fetch"}),
	}
	p := &Proxy{upstreams: upstreams, limits: cfg.Limits, stateFile: cfg.StateFile, now: time.Now, hosts: cfg.Hosts}
	p.web = newWebHandler()
	p.web.searches = newSearchServices(cfg.SearchURLs)
	if cfg.ModelsFile != "" {
		p.catalog = &catalog{file: cfg.ModelsFile}
	}
	if cfg.OpenRouterKey != "" {
		p.imageModel = cfg.ImageModel
	}
	p.imageSlot, p.imageHTTP = make(chan struct{}, 1), &http.Client{Timeout: imageTimeout}
	if data, err := os.ReadFile(cfg.StateFile); err == nil {
		_ = json.Unmarshal(data, &p.usage)
	}
	return p
}

func cloudUpstream(base, defaultBase, key string, metered bool, routes ...route) *upstream {
	if key == "" {
		return nil
	}
	return &upstream{base: mustURL(base, defaultBase), key: key, metered: metered, routes: routes}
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
	return p.combinedLocked()
}

func (p *Proxy) rollLocked() {
	if day := p.now().UTC().Format("2006-01-02"); p.usage.Day != day {
		p.usage = Usage{Day: day}
	}
}

// admit counts a request and reserves its estimated tokens, or refuses
// it with a reason when a cap is reached. The reservation is what makes
// the token cap hold against requests in flight: their real usage is
// known only when their answers end, and without it any number of
// concurrent requests would pass a cap that is already spent. The money
// cap is checked like the request cap, against what is known: requests
// in flight can overshoot it by what they cost, no further.
func (p *Proxy) admit(estimate int64, metered bool) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.rollLocked()
	if p.limits.Requests > 0 && p.combinedLocked().Requests >= p.limits.Requests {
		return "the daily LLM budget of this server is used up"
	}
	if p.limits.Tokens > 0 && p.combinedLocked().Tokens+p.reserved >= p.limits.Tokens {
		return "the daily LLM budget of this server is used up"
	}
	if metered && p.limits.CostUSD > 0 && p.combinedLocked().CostUSD >= p.limits.CostUSD {
		return "the daily spending limit of this server is reached: models that are billed per request answer again tomorrow"
	}
	p.usage.Requests++
	p.reserved += estimate
	p.saveLocked()
	return ""
}

// settle ends a request: its reservation goes and what it used is
// counted. A request whose answer named no usage (a stream that was not
// asked to report it, or one cut off before its last chunk) is charged
// its estimate: the provider billed it all the same, and counting
// nothing would let the agent container talk its way past the cap by
// leaving the usage out. cost is in USD.
func (p *Proxy) settle(estimate, used int64, cost float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.rollLocked()
	p.reserved = max(0, p.reserved-estimate)
	if used <= 0 {
		used = estimate
	}
	p.usage.Tokens += used
	p.addCostLocked(max(0, cost))
	p.saveLocked()
}

// addCostLocked adds to the day's money, rounded to a millionth of a
// cent: sums of binary fractions would otherwise show as
// 0.00006416000000000001 in the clients.
func (p *Proxy) addCostLocked(cost float64) {
	p.usage.CostUSD = math.Round((p.usage.CostUSD+cost)*1e8) / 1e8
}

// Budget says why a run that nobody is waiting for (a scheduled task)
// should not start now: a daily cap is reached. Empty: go ahead.
// metered is whether the run's model is billed per request.
func (p *Proxy) Budget(metered bool) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.rollLocked()
	switch {
	case p.limits.Requests > 0 && p.combinedLocked().Requests >= p.limits.Requests,
		p.limits.Tokens > 0 && p.combinedLocked().Tokens+p.reserved >= p.limits.Tokens:
		return "the daily LLM budget of this server is used up"
	case metered && p.limits.CostUSD > 0 && p.combinedLocked().CostUSD >= p.limits.CostUSD:
		return "the daily spending limit of this server is reached"
	}
	return ""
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
	if why := p.fromPage(r); why != "" {
		refuse(w, http.StatusForbidden, why)
		return
	}
	if p.Tools != nil && strings.HasPrefix(r.URL.Path, "/tools/") {
		p.Tools.ServeHTTP(w, r)
		return
	}
	if p.web != nil && strings.HasPrefix(r.URL.Path, "/web/") {
		p.web.ServeHTTP(w, r)
		return
	}
	if r.URL.Path == ImagePath && r.Method == http.MethodPost && p.imageModel != "" {
		// The proxy's own route: it builds the upstream request itself.
		// Switched off, the path is like any other that is not allowed.
		p.serveImage(w, r)
		return
	}
	name, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	up, known := p.upstreams[name]
	if known && up == nil {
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
	body, ok := p.readBody(w, r)
	if !ok {
		return
	}
	var cost price
	if r.Method == http.MethodPost && "/"+rest == chatPath {
		var why string
		if cost, why = p.checkModel(name, body); why != "" {
			refuse(w, http.StatusForbidden, why)
			return
		}
	}
	reserved := estimate(r.ContentLength, 0)
	if why := p.admit(reserved, up.metered); why != "" {
		refuse(w, http.StatusTooManyRequests, why)
		return
	}
	p.forward(up, "/"+rest, request{bytes: r.ContentLength, reserved: reserved, price: cost}).ServeHTTP(w, r)
}

// request is what settling a forwarded request needs to know of it.
type request struct {
	bytes    int64 // the body's size
	reserved int64 // the tokens admit set aside
	price    price // the model's listed price; zero for a free one and for what is not a chat
}

// spent is what a finished request is charged: the tokens and the
// money its answer named, or estimates where it named none.
func (q request) spent(status int, tokens int64, cost float64, responseBytes int64) (int64, float64) {
	if status >= 300 {
		return 1, 0 // a refused request cost nothing worth counting, and must not be charged its estimate
	}
	if tokens <= 0 {
		tokens = estimate(q.bytes, responseBytes)
	}
	if cost < 0 {
		// No cost in the answer: the listed price times the sizes. Too
		// rough for a bill, enough for a cap that cannot be dodged by
		// asking the provider not to report.
		cost = (float64(max(0, q.bytes)/4)*q.price.input + float64(max(responseBytes/4, minAnswerTokens))*q.price.output) / 1e6
	}
	return tokens, cost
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
// the client itself when the body is too large or breaks off. Nothing
// is counted yet: a request is admitted only after its body was looked
// at.
func (p *Proxy) readBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if r.Body == nil || r.Method != http.MethodPost {
		return nil, true
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		refuse(w, http.StatusRequestEntityTooLarge, "this request is too large for the proxy")
		return nil, false
	}
	body = asPNG(body)
	p.dump(body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	r.Header.Del("Transfer-Encoding")
	r.TransferEncoding = nil
	return body, true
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

// forward proxies one request. Exactly one of ModifyResponse (through
// the counter, when the answer's body ends) and ErrorHandler settles
// the reservation admit made for it.
func (p *Proxy) forward(up *upstream, path string, q request) *httputil.ReverseProxy {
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
			if up.key != "" {
				pr.Out.Header.Set("Authorization", "Bearer "+up.key)
			}
			pr.Out.Header.Set("User-Agent", "assistants")
		},
		FlushInterval: -1, // answers stream token by token
		ModifyResponse: func(resp *http.Response) error {
			resp.Body = &tokenCounter{ReadCloser: resp.Body, done: func(tokens int64, cost float64, responseBytes int64) {
				used, spent := q.spent(resp.StatusCode, tokens, cost, responseBytes)
				p.settle(q.reserved, used, spent)
			}}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			p.settle(q.reserved, 1, 0) // nothing was generated
			log.Printf("llmproxy: upstream: %v", err)
			refuse(w, http.StatusBadGateway, "the LLM provider could not be reached")
		},
	}
}

// tokenCounter watches a response go by and reports its usage: tokens,
// and the cost where the provider names it. Both providers put the
// usage object at the end of the answer (the last streamed chunk, or
// the end of a JSON body), so the tail of the stream is enough and
// nothing is buffered or re-parsed.
type tokenCounter struct {
	io.ReadCloser
	tail  []byte
	bytes int64
	once  sync.Once
	// tokens is 0 when the answer named none, cost -1.
	done func(tokens int64, cost float64, responseBytes int64)
}

const tailSize = 4096

// The key names are matched with their quotes. Text the model wrote
// cannot forge them: inside a JSON string its quotes are escaped.
// ("cost" alone: OpenRouter's usage also has cost_details, with keys
// of other names.)
var (
	totalTokensRE = regexp.MustCompile(`"total_tokens"\s*:\s*(\d+)`)
	costRE        = regexp.MustCompile(`"cost"\s*:\s*(\d[0-9.eE+-]*)`)
)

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
		cost := -1.0
		if all := costRE.FindAllSubmatch(t.tail, -1); len(all) > 0 {
			if c, err := strconv.ParseFloat(string(all[len(all)-1][1]), 64); err == nil && c >= 0 {
				cost = c
			}
		}
		t.done(n, cost, t.bytes)
	})
}
