package llmproxy

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// Three checks that bound what the agent container can make the keys
// pay for, beyond the daily caps:
//
//   - the request must come from a program in the pod, not from a web
//     page (fromPage);
//   - a chat request must name a model this installation offers
//     (catalog): the bots write their own requests, and without this
//     any model the provider sells, at any price, is one curl away.

// Hosts returns the Host values a request to a proxy listening on
// listen may carry: loopback by number and by name, and the listen
// address's own host when it names one.
func Hosts(listen string) []string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return nil
	}
	hosts := []string{"127.0.0.1:" + port, "localhost:" + port}
	if host != "" && host != "127.0.0.1" && host != "localhost" && host != "0.0.0.0" && host != "::" {
		hosts = append(hosts, net.JoinHostPort(host, port))
	}
	return hosts
}

// fromPage reports whether a request looks like a browser sent it for a
// web page, and why. The proxy has no login: being on loopback is its
// only wall, and a page open in a browser on the same network namespace
// is behind that wall too. A page can make the browser send requests
// here, but not without marks: Origin or Sec-Fetch-Site on what it
// sends, and, when it reached this port under a name of its own (DNS
// rebinding), that name in Host. pi and the extension's fetch (node)
// send neither header (Sec-Fetch-Mode they do send) and address the
// proxy as 127.0.0.1.
func (p *Proxy) fromPage(r *http.Request) string {
	if r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" {
		return "requests from web pages are refused"
	}
	if len(p.hosts) == 0 {
		return ""
	}
	for _, h := range p.hosts {
		if r.Host == h {
			return ""
		}
	}
	return "this proxy answers on its loopback address only"
}

// price is what a model costs per million tokens, as models.json says.
type price struct{ input, output float64 }

// catalog is the models pi is configured with, by proxy route
// ("ollama", "openrouter"). It is read from the same models.json pi
// reads, on the config volume, and read again when the file changes.
type catalog struct {
	file string

	mu     sync.Mutex
	size   int64
	mod    time.Time
	routes map[string]map[string]price
}

// models returns the models of a route. An error means the file could
// not be read: the caller then refuses, it does not let everything by.
func (c *catalog) models(route string) (map[string]price, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	st, err := os.Stat(c.file)
	if err != nil {
		return nil, err
	}
	if c.routes == nil || st.Size() != c.size || !st.ModTime().Equal(c.mod) {
		routes, err := readCatalog(c.file)
		if err != nil {
			return nil, err
		}
		c.routes, c.size, c.mod = routes, st.Size(), st.ModTime()
	}
	return c.routes[route], nil
}

// readCatalog sorts the models of models.json by the proxy route their
// provider's baseUrl points at (http://127.0.0.1:8081/<route>/v1). A
// provider that does not go through the proxy has no route here. The
// simulated models are not listed in the file: their extension asks for
// their upstream models, which are.
func readCatalog(file string) (map[string]map[string]price, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var cfg struct {
		Providers map[string]struct {
			BaseURL string `json:"baseUrl"`
			Models  []struct {
				ID   string `json:"id"`
				Cost struct {
					Input  float64 `json:"input"`
					Output float64 `json:"output"`
				} `json:"cost"`
			} `json:"models"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	routes := map[string]map[string]price{}
	for _, prov := range cfg.Providers {
		u, err := url.Parse(prov.BaseURL)
		if err != nil {
			continue
		}
		route, _, _ := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/")
		if routes[route] == nil {
			routes[route] = map[string]price{}
		}
		for _, m := range prov.Models {
			routes[route][m.ID] = price{m.Cost.Input, m.Cost.Output}
		}
	}
	return routes, nil
}

// chatPath is the one endpoint that names a model.
const chatPath = "/v1/chat/completions"

// checkModel returns the price of the model a chat request asks for, or
// the reason it is refused. Without a catalog (tests of other things)
// every model passes.
func (p *Proxy) checkModel(route string, body []byte) (price, string) {
	if p.catalog == nil {
		return price{}, ""
	}
	allowed, err := p.catalog.models(route)
	if err != nil {
		return price{}, "the proxy could not read its list of models"
	}
	names, err := requestedModels(body)
	if err != nil {
		return price{}, "this request names no model the proxy can read: " + err.Error()
	}
	for _, name := range names {
		if _, ok := allowed[name]; !ok {
			return price{}, "the model " + clipName(name) + " is not one of this server's models"
		}
	}
	return allowed[names[0]], ""
}

// clipName bounds a name that is repeated in an error text.
func clipName(s string) string {
	if len(s) > 80 {
		s = s[:80] + "…"
	}
	return `"` + s + `"`
}

// requestedModels returns every model a request body can make the
// provider use: "model", first, and the entries of "models" (a list of
// fallbacks some providers take).
//
// The top level is walked key by key instead of being decoded into a
// struct: Go matches struct fields without regard to case and keeps the
// last of two equal keys, and a provider's parser may do neither. A
// body like {"model":"dear","Model":"cheap"} must not pass as "cheap".
// So "model" must be there exactly once, spelled exactly so.
func requestedModels(body []byte) ([]string, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, errors.New("the body is not a JSON object")
	}
	var model []string
	var more []string
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, errors.New("the body is not valid JSON")
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, errors.New("the body is not valid JSON")
		}
		switch key {
		case "model":
			var name string
			if json.Unmarshal(value, &name) != nil || name == "" {
				return nil, errors.New("model is not a name")
			}
			model = append(model, name)
		case "models":
			var list []string // every list counts, should the key come twice
			if json.Unmarshal(value, &list) != nil {
				return nil, errors.New("models is not a list of names")
			}
			more = append(more, list...)
		}
	}
	if len(model) != 1 {
		return nil, errors.New("model must be given exactly once")
	}
	return append(model, more...), nil
}
