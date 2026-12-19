package daemon

import (
	"strings"
	"testing"
)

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
