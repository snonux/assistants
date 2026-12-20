package daemon

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/browse"
)

func TestBrowserReconciliationStartsImmediatelyAndStopsOnCancel(t *testing.T) {
	const botID = "11111111-1111-4111-8111-111111111111"
	store, err := bots.NewStore(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	deleted := make(chan struct{}, 1)
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/status":
			fmt.Fprintf(w, `{"bots":[{"bot":%q}]}`, botID)
		case "DELETE /v1/bots/" + botID:
			deleted <- struct{}{}
		default:
			t.Errorf("unexpected daemon request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer daemon.Close()
	svc := &browse.Service{Daemon: browse.NewClient(daemon.URL, "test-token"), Confirms: browse.NewConfirms()}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		reconcileBrowsers(ctx, svc, store)
	}()
	select {
	case <-deleted:
	case <-time.After(2 * time.Second):
		t.Fatal("startup reconciliation did not close the orphaned browser")
	}
	cancel()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("reconciliation did not stop after cancellation")
	}
}

// browserConfig decides from the environment whether the server has a
// browser, and why it has none. The reason reaches the clients as
// `browser_reason`, so it has to name what is missing and must never
// contain the token.
func TestBrowserConfig(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef" // minBrowserToken characters
	cases := []struct{ name, url, token, wantBase, wantOff string }{
		{"nothing set", "", "", "", "ASSISTANTS_BROWSER_URL"},
		{"an address without a scheme", "assistants-browser:8090", token, "", "ASSISTANTS_BROWSER_URL"},
		{"another scheme", "ftp://assistants-browser:8090", token, "", "ASSISTANTS_BROWSER_URL"},
		{"no host", "http://", token, "", "ASSISTANTS_BROWSER_URL"},
		{"not an address at all", "://", token, "", "ASSISTANTS_BROWSER_URL"},
		{"no token", "http://assistants-browser:8090", "", "", "ASSISTANTS_BROWSER_TOKEN"},
		{"a token one short of the minimum", "http://assistants-browser:8090", token[:31], "", "ASSISTANTS_BROWSER_TOKEN"},
		{"http", "http://assistants-browser:8090", token, "http://assistants-browser:8090", ""},
		{"https", "https://browser.example:8090/", token, "https://browser.example:8090/", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("ASSISTANTS_BROWSER_URL", c.url)
			t.Setenv("ASSISTANTS_BROWSER_TOKEN", c.token)
			base, token, off := browserConfig()
			if c.wantOff != "" {
				// Without a browser nothing of the daemon's address is
				// kept: no route may half-use it.
				if base != "" || token != "" || !strings.Contains(off, c.wantOff) || !strings.HasPrefix(off, "This server has no browser: ") {
					t.Fatalf("got base %q, token of %d characters, reason %q; want no browser, reason naming %s", base, len(token), off, c.wantOff)
				}
				if c.token != "" && strings.Contains(off, c.token) {
					t.Fatal("the reason quotes the token")
				}
				return
			}
			if base != c.wantBase || token != c.token || off != "" {
				t.Fatalf("got base %q, token of %d characters, reason %q; want base %q and no reason", base, len(token), off, c.wantBase)
			}
		})
	}
}
