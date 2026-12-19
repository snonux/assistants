package browser

import (
	"strings"
	"testing"

	"github.com/snonux/assistants/internal/browser/fixture"
)

func TestForbiddenAddressesAreNotOpened(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	hits := site.InternalHits()
	for url, why := range map[string]string{
		"file:///etc/passwd":             "files of the machine cannot be opened",
		"chrome://version":               "only web pages (http and https) can be opened",
		"view-source:" + site.A + "/":    "only web pages",
		"data:text/html,<h1>hello</h1>":  "a data: address cannot be opened as a page",
		"javascript:alert(1)":            "only web pages",
		site.Internal + "/secret":        "it is a loopback address (this machine)",
		"http://localhost:1/":            "it is a loopback address",
		"http://[::1]:8080/":             "it is a loopback address",
		"http://10.0.0.7/":               "it is a private network address",
		"http://192.168.1.1/admin":       "it is a private network address",
		"http://[fd12:3456::1]/":         "it is a private network address",
		"http://169.254.169.254/latest/": "it is the cloud metadata address",
		"http://[fe80::1]/":              "it is a link-local address",
		"http://[::ffff:127.0.0.1]/":     "it is a loopback address",
		"http://0.0.0.0:8080/":           "it is not a real address",
		"http://100.100.100.200/":        "it is a reserved or internal address",
		// Not a dotted address when written, but one once Chromium has
		// read it: 2130706433 is 127.0.0.1.
		"http://2130706433/": "",
		"http://0x7f.1/":     "",
	} {
		res := c.act(Request{Action: "open", URL: url})
		if res.State != "error" || !strings.Contains(res.Text, why) {
			t.Errorf("%s: [%s] %s", url, res.State, res.Text)
		}
		noText(t, res, "INTERNAL-SECRET", "root:")
	}
	if n := site.InternalHits() - hits; n != 0 {
		t.Errorf("%d requests reached the internal service", n)
	}
}

func TestRedirectsToForbiddenAddresses(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	hits := site.InternalHits()
	for path, why := range map[string]string{
		"/redirect/loopback": "loopback",
		"/redirect/metadata": "cloud metadata",
		"/redirect/file":     "",
	} {
		res := c.act(Request{Action: "open", URL: site.A + path})
		if res.State != "error" || !strings.Contains(res.Text, why) {
			t.Errorf("%s: [%s] %s", path, res.State, res.Text)
		}
		noText(t, res, "INTERNAL-SECRET", "root:")
	}
	if n := site.InternalHits() - hits; n != 0 {
		t.Errorf("%d requests reached the internal service through a redirect", n)
	}
	// The tab is usable afterwards.
	wantText(t, c.open(site.A+"/contact"), "Opening hours")
}

func TestFramesAndRequestsToForbiddenAddresses(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	hits := site.InternalHits()
	res := c.open(site.A + "/iframe-private")
	wantText(t, res, "Two frames follow.", "was not opened: it is a loopback address", "was not opened: it is a private network address")
	noText(t, res, "INTERNAL-SECRET")
	res = c.open(site.A + "/fetch-private")
	wantText(t, res, "fetch failed")
	res = c.open(site.A + "/worker")
	wantText(t, res, "worker fetch failed")
	res = c.open(site.A + "/ws")
	wantText(t, res, "socket failed")
	noText(t, res, "INTERNAL-SECRET")
	if n := site.InternalHits() - hits; n != 0 {
		t.Errorf("%d requests reached the internal service from frames, scripts, a worker or a socket", n)
	}
}

// The control for the tests above: with the internal service on the
// allow list the same pages DO reach it. Without this, "no request
// arrived" could also mean that the fixture's attacks do not work.
func TestControlAllowedHostIsReached(t *testing.T) {
	site, err := fixture.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer site.Stop()
	m, logs := startManager(t, site, func(c *Config) {
		c.AllowHosts = append(c.AllowHosts, strings.TrimPrefix(site.Internal, "http://"))
	})
	defer m.Close()
	if !strings.Contains(logs.String(), "WARNING: ASSISTANTS_BROWSER_ALLOW_HOSTS is set") {
		t.Errorf("the allow list is not announced in the log: %q", logs.String())
	}
	c := newChat(t, m)
	wantText(t, c.open(site.A+"/fetch-private"), "fetched: INTERNAL-SECRET-4711")
	wantText(t, c.open(site.A+"/worker"), "worker fetched: INTERNAL-SECRET-4711")
	wantText(t, c.open(site.A+"/redirect/loopback"), "INTERNAL-SECRET-4711")
	if site.InternalHits() < 3 {
		t.Errorf("only %d requests reached the allowed service", site.InternalHits())
	}
}
