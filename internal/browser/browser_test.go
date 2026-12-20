package browser

import (
	"bytes"
	"log"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/browser/fixture"
)

// The browser tests need a Chromium: ASSISTANTS_BROWSER_BIN, or one on
// PATH. Without it they are skipped; `just browser-test` runs them in
// the browser image, under the pod's restrictions.

var (
	sharedOnce sync.Once
	sharedM    *Manager
	sharedSite *fixture.Site
	sharedLog  *safeBuffer
)

// safeBuffer collects the daemon's log for the tests that read it.
type safeBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *safeBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func needBrowser(t *testing.T) string {
	t.Helper()
	bin := FindBinary()
	if bin == "" {
		t.Skip("no Chromium found (set ASSISTANTS_BROWSER_BIN, or run `just browser-test`): browser test skipped")
	}
	return bin
}

// testConfig is a daemon configuration for the fixture site.
func testConfig(t *testing.T, site *fixture.Site) Config {
	t.Helper()
	bin := needBrowser(t)
	scratch, err := os.MkdirTemp("", "browser-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(scratch) })
	return Config{Bin: bin, Token: strings.Repeat("t", 40), Scratch: scratch,
		AllowHosts: site.AllowHosts(), NoSandbox: os.Getenv("ASSISTANTS_BROWSER_NO_SANDBOX") == "1",
		Timezone: "Europe/Sofia", Locale: "en-GB", MaxContexts: 16}
}

func startManager(t *testing.T, site *fixture.Site, change func(*Config)) (*Manager, *safeBuffer) {
	t.Helper()
	cfg := testConfig(t, site)
	if change != nil {
		change(&cfg)
	}
	buf := &safeBuffer{}
	m, err := New(cfg, log.New(buf, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	return m, buf
}

// shared is one daemon and one site for the tests that need nothing
// special; each test uses its own chat.
func shared(t *testing.T) (*Manager, *fixture.Site) {
	t.Helper()
	needBrowser(t)
	sharedOnce.Do(func() {
		site, err := fixture.Start()
		if err != nil {
			t.Fatal(err)
		}
		cfg := testConfig(t, site)
		cfg.Scratch, _ = os.MkdirTemp("", "browser-test-")
		sharedLog = &safeBuffer{}
		m, err := New(cfg, log.New(sharedLog, "", 0))
		if err != nil {
			t.Fatal(err)
		}
		sharedM, sharedSite = m, site
	})
	if sharedM == nil {
		t.Fatal("the shared browser did not start")
	}
	return sharedM, sharedSite
}

func TestMain(m *testing.M) {
	code := m.Run()
	if sharedM != nil {
		sharedM.Close()
		sharedSite.Stop()
	}
	os.Exit(code)
}

// chatT drives one chat in a test.
type chatT struct {
	t  *testing.T
	m  *Manager
	id string
}

func newChat(t *testing.T, m *Manager) *chatT {
	t.Helper()
	c := &chatT{t, m, "chat-" + randomHex(4)}
	t.Cleanup(func() { m.CloseChat(c.id) })
	return c
}

func (c *chatT) act(req Request) Result {
	c.t.Helper()
	res := c.m.Act(c.id, req)
	if testing.Verbose() {
		c.t.Logf("%s -> [%s]\n%s", req.Action, res.State, res.Text)
	}
	return res
}

// ok runs a verb that must succeed.
func (c *chatT) ok(req Request) Result {
	c.t.Helper()
	res := c.act(req)
	if res.State != "ok" {
		c.t.Fatalf("%s: state %s: %s", req.Action, res.State, res.Text)
	}
	return res
}

func (c *chatT) open(url string) Result { c.t.Helper(); return c.ok(Request{Action: "open", URL: url}) }

func wantText(t *testing.T, res Result, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if !strings.Contains(res.Text, s) {
			t.Errorf("result lacks %q:\n%s", s, res.Text)
		}
	}
}

func noText(t *testing.T, res Result, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if strings.Contains(res.Text, s) {
			t.Errorf("result must not contain %q:\n%s", s, res.Text)
		}
	}
}

func posts(site *fixture.Site, path string) []fixture.Post {
	var out []fixture.Post
	for _, p := range site.Received() {
		if p.Path == path {
			out = append(out, p)
		}
	}
	return out
}

func TestOpenReadsScriptedPage(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	t0 := time.Now()
	res := c.open(site.A + "/news")
	wantText(t, res, "Opened the page.", "Page: News - Rila Gazette", "URL: "+site.A+"/news", "Text (complete):",
		"Old tram depot becomes a public library", "Elements:", "navigation: [1] Home | [2] News",
		"## Storks return early", "footer: [7] Imprint", "Next you can:")
	if d := time.Since(t0); d > 8*time.Second {
		t.Errorf("open took %s", d)
	}
}
