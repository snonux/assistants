package llmproxy

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
)

const (
	blocked = `{"results":[],"unresponsive_engines":[["duckduckgo","CAPTCHA"]]}`
	nothing = `{"results":[]}`
)

func found(title string) string {
	return `{"results":[{"title":"` + title + `","url":"https://example.org/` + title + `"}]}`
}

// searchWorld is a proxy with three search services, a, b and c, each
// with the answer it gives now; asked is who was asked, in order.
type searchWorld struct {
	p      *Proxy
	mu     sync.Mutex
	answer map[string]string
	asked  string
}

func newSearchWorld(t *testing.T, a, b, c string) *searchWorld {
	w := &searchWorld{answer: map[string]string{"a": a, "b": b, "c": c}}
	var urls []*url.URL
	for _, name := range []string{"a", "b", "c"} {
		urls = append(urls, &url.URL{Scheme: "http", Host: "search", Path: "/search", RawQuery: "engines=" + name})
	}
	w.p = New(Config{SearchURLs: urls})
	for i := range w.p.web.searches.list {
		w.p.web.searches.list[i].transport = webRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			name := r.URL.Query().Get("engines")
			w.asked += name
			if q := r.URL.Query(); q.Get("q") != "a query" || q.Get("format") != "json" {
				t.Errorf("asked with %s", r.URL)
			}
			if w.answer[name] == "" {
				return nil, io.ErrUnexpectedEOF
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(w.answer[name])), Request: r}, nil
		})
	}
	return w
}

// search runs one search; it returns the answer and who was asked.
func (w *searchWorld) search() (code int, body, asked string) {
	w.asked = ""
	rec := post(w.p, "/web/search", `{"query":"a query"}`)
	return rec.Code, rec.Body.String(), w.asked
}

func (w *searchWorld) want(t *testing.T, code int, text, asked string) {
	t.Helper()
	gotCode, body, gotAsked := w.search()
	if gotCode != code || !strings.Contains(body, text) || gotAsked != asked {
		t.Errorf("HTTP %d, asked %q: %s; want HTTP %d with %q, asked %q", gotCode, gotAsked, body, code, text, asked)
	}
}

func TestAFailedSearchServiceIsLeftForTheNext(t *testing.T) {
	w := newSearchWorld(t, found("one"), found("two"), found("three"))
	w.want(t, 200, "one", "a")
	w.answer["a"] = blocked
	w.want(t, 200, "two", "ab") // the same search still gets its answer
	w.answer["a"] = found("one")
	w.want(t, 200, "two", "b") // and the first is not tried again, also when it would work
	w.answer["b"] = ""         // not reached at all
	w.want(t, 200, "three", "bc")
	w.answer["c"] = "<html>"
	w.want(t, 200, "one", "ca") // after the last the first has another chance
	w.want(t, 200, "one", "a")
}

func TestASearchThatFindsNothingAsksTheOthersButKeepsTheOrder(t *testing.T) {
	w := newSearchWorld(t, nothing, blocked, found("three"))
	w.want(t, 200, "three", "abc")
	w.answer["c"] = nothing
	w.want(t, 200, `"results":[]`, "abc") // nothing found is an answer, not an error
	w.answer["a"] = found("one")
	w.want(t, 200, "one", "a")
}

func TestWhenEverySearchServiceFailsTheBotIsToldSo(t *testing.T) {
	w := newSearchWorld(t, blocked, blocked, blocked)
	w.want(t, 502, "did not respond", "abc")
	w.answer["a"] = found("one")
	w.want(t, 200, "one", "a")
}

// Several searches at once see the same service fail; none of the good
// ones may be skipped for that.
func TestSearchesThatFailTogetherMoveOnOnce(t *testing.T) {
	w := newSearchWorld(t, blocked, found("two"), found("three"))
	var all sync.WaitGroup
	for range 6 {
		all.Go(func() {
			if rec := post(w.p, "/web/search", `{"query":"a query"}`); !strings.Contains(rec.Body.String(), "two") {
				t.Errorf("got %s", rec.Body)
			}
		})
	}
	all.Wait()
	w.want(t, 200, "two", "b")
}
