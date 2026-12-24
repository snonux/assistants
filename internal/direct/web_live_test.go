//go:build e2e

package direct

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestLiveSearch asks the real OpenRouter. The answer alone proves nothing:
// a model gives addresses from memory when a search fails. So this looks at
// what OpenRouter reports beside it: that it searched, and which pages it
// found, one of which the answer has to name.
func TestLiveSearch(t *testing.T) {
	key := os.Getenv("OPENROUTER_API_KEY")
	if key == "" {
		t.Skip("set OPENROUTER_API_KEY to ask a model")
	}
	var stream bytes.Buffer
	real := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = real })
	http.DefaultTransport = roundTrip(func(r *http.Request) (*http.Response, error) {
		res, err := real.RoundTrip(r)
		if err == nil {
			res.Body = struct {
				io.Reader
				io.Closer
			}{io.TeeReader(res.Body, &stream), res.Body}
		}
		return res, err
	})
	var answer strings.Builder
	err := Complete(t.Context(), Request{
		Key: key, Model: "google/gemma-4-31b-it", Web: true,
		Prompt: "Search the web for the release notes of the newest Go version. Give the address of a page you found.",
	}, func(s string) { answer.WriteString(s) })
	if err != nil {
		t.Fatal(err)
	}
	checkSearch(t, stream.String(), answer.String())
}

var (
	searched = regexp.MustCompile(`"web_search_requests":\s*[1-9]`)
	cited    = regexp.MustCompile(`"url_citation":\s*\{"url":\s*"([^"]+)"`)
)

func checkSearch(t *testing.T, stream, answer string) {
	t.Helper()
	if !searched.MatchString(stream) {
		t.Errorf("OpenRouter reports no search; the answer: %s", answer)
	}
	pages := cited.FindAllStringSubmatch(stream, -1)
	for _, page := range pages {
		if strings.Contains(answer, strings.TrimSuffix(page[1], "/")) {
			return
		}
	}
	t.Errorf("the answer names none of the %d pages found: %s", len(pages), answer)
}
