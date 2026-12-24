package llmproxy

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	defaultWebSearchURL = "https://api.mwmbl.org/api/v2/search/"
	// One service that hangs must leave time for the next: the whole
	// search has 25 seconds (serveSearch).
	searchServiceTimeout = 10 * time.Second
)

// searchServices are the services the bots search with. A search engine
// can shut out a server from one day to the next (a CAPTCHA, a rate
// limit), and with a single one the bots then had no search at all. The
// one that failed is not asked first again until the server restarts:
// asking it each time costs every search a wait, and keeps the block
// alive.
type searchServices struct {
	list []searchService
	mu   sync.Mutex
	at   int // the one that is asked first
}

type searchService struct {
	url string
	// transport is the plain one for the services the operator chose,
	// which may be private. nil: the one of the pages, which reaches
	// public addresses only.
	transport http.RoundTripper
}

// newSearchServices takes the operator's endpoints in the order they are
// to be used; without any, the public default.
func newSearchServices(endpoints []*url.URL) *searchServices {
	if len(endpoints) == 0 {
		return &searchServices{list: []searchService{{url: defaultWebSearchURL}}}
	}
	transport := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		ResponseHeaderTimeout: 20 * time.Second,
	}
	s := &searchServices{}
	for _, u := range endpoints {
		s.list = append(s.list, searchService{url: u.String(), transport: transport})
	}
	return s
}

func (s *searchServices) first() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.at
}

// failed makes the service after i the preferred one, if i still was it:
// of several searches that fail at the same time only one moves on. After
// the last comes the first again.
func (s *searchServices) failed(i int, why error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.at != i || len(s.list) == 1 {
		return
	}
	s.at = (i + 1) % len(s.list)
	log.Printf("llmproxy: web search with %s failed (%v): %s is used from now on", s.list[i].name(), why, s.list[s.at].name())
}

// name is a service in the log: its host, and the engine asked for.
func (s searchService) name() string {
	u, err := url.Parse(s.url)
	if err != nil {
		return "a search service"
	}
	if engines := u.Query().Get("engines"); engines != "" {
		return u.Host + " (" + engines + ")"
	}
	return u.Host
}

// search asks the services one after the other, the preferred one first,
// until one has results. One that finds nothing did not fail (there may
// be nothing), but the others are asked too.
func (h *webHandler) search(ctx context.Context, query string, max int) ([]webResult, error) {
	s := h.searches
	first := s.first()
	answered := false
	var failure error
	for n := range s.list {
		i := (first + n) % len(s.list)
		results, err := h.searchWith(ctx, s.list[i], query, max)
		if len(results) > 0 {
			return results, nil
		}
		if ctx.Err() != nil {
			break // the bot went away or the time is up: this one's fault or not, nobody knows
		}
		if err != nil {
			s.failed(i, err)
			failure = err
			continue
		}
		answered = true
	}
	switch {
	case answered:
		return []webResult{}, nil
	case failure == nil:
		return nil, fmt.Errorf("the search took too long")
	}
	return nil, failure
}

// searchWith asks one service.
func (h *webHandler) searchWith(ctx context.Context, s searchService, query string, max int) ([]webResult, error) {
	ctx, cancel := context.WithTimeout(ctx, searchServiceTimeout)
	defer cancel()
	u, err := url.Parse(s.url)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("q", query)
	q.Set("format", "json")
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	client := *h.client
	if s.transport != nil {
		client.Transport = s.transport
	}
	// The configured endpoints are the only private addresses this tool
	// can use. An upstream redirect never becomes a second request.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the search service could not be reached")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the search service answered HTTP %d", resp.StatusCode)
	}
	body, err := readWebBody(resp.Body)
	if err != nil {
		return nil, err
	}
	return parseSearchAnswer(body, max)
}

// parseSearchAnswer accepts the SearXNG JSON shape also used by Mwmbl.
func parseSearchAnswer(body []byte, max int) ([]webResult, error) {
	var reply struct {
		Results      []webResult       `json:"results"`
		Unresponsive []json.RawMessage `json:"unresponsive_engines"`
	}
	if err := json.Unmarshal(body, &reply); err != nil || reply.Results == nil {
		return nil, fmt.Errorf("the search service did not return JSON results")
	}
	results := make([]webResult, 0, min(len(reply.Results), max))
	seen := map[string]bool{}
	for _, item := range reply.Results {
		if len(results) >= max {
			break
		}
		title, target := cleanWebText(item.Title), webResultURL(item.URL)
		if title == "" || target == "" || seen[target] {
			continue
		}
		seen[target] = true
		results = append(results, webResult{Title: clipRunes(title, 500), URL: target, Content: clipRunes(cleanWebText(item.Content), 1500)})
	}
	if len(results) == 0 && len(reply.Unresponsive) != 0 {
		return nil, fmt.Errorf("the upstream search engines did not respond")
	}
	return results, nil
}

// webResultURL keeps a search result only if it is an ordinary web
// address; a search service's links must not carry a file: or
// javascript: address to the model and the clients.
func webResultURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil {
		return ""
	}
	if scheme := strings.ToLower(u.Scheme); scheme != "http" && scheme != "https" {
		return ""
	}
	u.Fragment, u.RawFragment = "", ""
	return u.String()
}
