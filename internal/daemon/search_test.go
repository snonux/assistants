package daemon

import (
	"net/url"
	"strings"
	"testing"
)

func joined(list []*url.URL) string {
	var out []string
	for _, u := range list {
		out = append(out, u.String())
	}
	return strings.Join(out, " ")
}

func TestWebSearchEndpoint(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		bad  bool
	}{
		{name: "default"},
		{name: "private HTTP service", raw: "http://search.svc.cluster.local:8080/search"},
		{name: "HTTPS endpoint", raw: "https://search.example.org/search"},
		{name: "several, one of them an engine", raw: "http://search:8080/search?engines=yahoo https://search.example.org/search"},
		{name: "one of several is bad", raw: "https://search.example.org/search ftp://search.example.org/search", bad: true},
		{name: "another query beside the engine", raw: "https://search.example.org/search?engines=yahoo&key=test-secret", bad: true},
		{name: "malformed URL", raw: "http://[::1/search", bad: true},
		{name: "unsupported scheme", raw: "ftp://search.example.org/search", bad: true},
		{name: "missing host", raw: "https:///search", bad: true},
		{name: "credentials", raw: "https://user:test-secret@search.example.org/search", bad: true},
		{name: "query", raw: "https://search.example.org/search?q=test", bad: true},
		{name: "empty query", raw: "https://search.example.org/search?", bad: true},
		{name: "fragment", raw: "https://search.example.org/search#test", bad: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := webSearchEndpoints(tt.raw)
			switch {
			case tt.bad:
				if got != nil || err == nil || !strings.Contains(err.Error(), "ASSISTANTS_WEB_SEARCH_URL") {
					t.Fatalf("got (%v, %v), want a configuration error and no endpoint", got, err)
				}
				if strings.Contains(err.Error(), "test-secret") {
					t.Fatal("configuration error exposes a credential")
				}
			case tt.raw == "":
				if got != nil || err != nil {
					t.Fatalf("got (%v, %v), want the default endpoint", got, err)
				}
			default:
				if err != nil || joined(got) != tt.raw {
					t.Fatalf("got (%v, %v), want %q", got, err, tt.raw)
				}
			}
		})
	}
}
