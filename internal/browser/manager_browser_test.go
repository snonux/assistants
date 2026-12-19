package browser

import (
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/snonux/assistants/internal/browser/fixture"
)

func ownSite(t *testing.T) *fixture.Site {
	t.Helper()
	site, err := fixture.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(site.Stop)
	return site
}

func TestContextsAreIsolated(t *testing.T) {
	m, site := shared(t)
	a, b, n := newChat(t, m), newChat(t, m), newChat(t, m)
	a.open(site.A + "/setcookie?v=alice")
	b.open(site.A + "/setcookie?v=bobby")
	wantText(t, a.open(site.A+"/showcookie"), "who=alice")
	wantText(t, b.open(site.A+"/showcookie"), "who=bobby")
	wantText(t, n.open(site.A+"/showcookie"), "who=none")
	// A closed chat starts from nothing.
	m.CloseChat(a.id)
	wantText(t, a.open(site.A+"/showcookie"), "who=none")
	if res := a.act(Request{Action: "open", URL: site.A}); strings.Contains(res.Text, "Note: this chat's earlier browser") {
		t.Errorf("a chat closed by the caller is not owed a note: %s", res.Text)
	}
	for _, bad := range []string{"", "a/b", "a b", strings.Repeat("x", 200)} {
		if chatIDRe.MatchString(bad) {
			t.Errorf("chat id %q accepted", bad)
		}
	}
}

func TestIdentityLocaleAndPermissions(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	res := c.open(site.A + "/ua")
	noText(t, res, "Headless")
	wantText(t, res, "header-ua=Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/", ".0.0.0 Safari/537.36",
		`sec-ch-ua="Chromium";v="`, "brands=Chromium,",
		"js-ua=Mozilla/5.0", "accept-language=en-GB,en", "lang=en-GB", "tz=Europe/Sofia", "geolocation=denied", "notification=denied")
}

func TestContextCapClosesTheOldestIdle(t *testing.T) {
	site := ownSite(t)
	m, _ := startManager(t, site, func(c *Config) { c.MaxContexts = 2 })
	defer m.Close()
	a, b, c := newChat(t, m), newChat(t, m), newChat(t, m)
	a.open(site.A + "/contact")
	time.Sleep(20 * time.Millisecond)
	b.open(site.A + "/contact")
	a.ok(Request{Action: "outline"}) // a was used last: b is the oldest idle
	c.open(site.A + "/contact")
	if st := m.Status(); st.Contexts != 2 || st.MaxContexts != 2 {
		t.Errorf("status: %+v", st)
	}
	res := b.act(Request{Action: "read"})
	if res.State != "error" || !strings.Contains(res.Text, "this chat's browser was closed because the browser was needed for other chats") ||
		!strings.Contains(res.Text, `Use action "open"`) {
		t.Errorf("the evicted chat's next call: %s %s", res.State, res.Text)
	}
	wantText(t, a.ok(Request{Action: "read"}), "Opening hours")
	// It may come back, at another chat's cost, and is told what it lost.
	res = b.open(site.A + "/contact")
	wantText(t, res, "Note: this chat's earlier browser was closed because the browser was needed for other chats; its pages, logins and form contents are gone.")
}

func TestIdleContextsAndIdleBrowserAreClosed(t *testing.T) {
	site := ownSite(t)
	m, logs := startManager(t, site, func(c *Config) { c.IdleTTL = 700 * time.Millisecond; c.Recycle = 500 * time.Millisecond })
	defer m.Close()
	c := newChat(t, m)
	if res := c.act(Request{Action: "open", URL: site.A + "/setcookie?v=alice"}); res.State != "ok" {
		t.Fatalf("open: %s\n%s", res.Text, logs.String())
	}
	if st := m.Status(); !st.BrowserRunning || st.Contexts != 1 || st.BrowserRSSBytes == 0 || !strings.Contains(st.ChromiumProduct, "Chrome") || !strings.Contains(st.ChromiumVersion, ".") {
		t.Errorf("status with a page open: %+v", st)
	}
	deadline := time.Now().Add(10 * time.Second)
	for m.Status().BrowserRunning && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	if st := m.Status(); st.BrowserRunning || st.Contexts != 0 {
		t.Fatalf("the idle browser still runs: %+v", st)
	}
	wantText(t, Result{Text: logs.String()}, "no chat uses the browser; stopping it")
	res := c.act(Request{Action: "read"})
	wantText(t, res, "this chat's browser was closed because it was not used for 1s")
	// The next call starts a new browser; the old cookies are gone.
	wantText(t, c.open(site.A+"/showcookie"), "who=none")
}

func TestRestartAfterChromiumIsKilled(t *testing.T) {
	site := ownSite(t)
	m, logs := startManager(t, site, nil)
	defer m.Close()
	c := newChat(t, m)
	c.open(site.A + "/contact")
	m.mu.Lock()
	pid := m.proc.cmd.Process.Pid
	m.mu.Unlock()
	syscall.Kill(pid, syscall.SIGKILL)
	deadline := time.Now().Add(5 * time.Second)
	for m.Status().BrowserRunning && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	res := c.act(Request{Action: "read"})
	if res.State != "error" || !strings.Contains(res.Text, "this chat's browser was closed because the browser had to be restarted") {
		t.Errorf("after the kill: %s %s", res.State, res.Text)
	}
	res = c.open(site.A + "/contact")
	wantText(t, res, "Note: this chat's earlier browser was closed because the browser had to be restarted", "Opening hours")
	m.mu.Lock()
	pid2 := m.proc.cmd.Process.Pid
	m.mu.Unlock()
	if pid2 == pid {
		t.Error("the same process?")
	}
	wantText(t, Result{Text: logs.String()}, "Chromium exited; 1 chat(s) lost their pages")
}

func TestNavigationCap(t *testing.T) {
	site := ownSite(t)
	m, _ := startManager(t, site, func(c *Config) { c.NavPerMinute = 3 })
	defer m.Close()
	c := newChat(t, m)
	for i := 0; i < 3; i++ {
		c.open(site.A + "/contact")
	}
	res := c.act(Request{Action: "open", URL: site.A + "/about"})
	if res.State != "error" || !strings.Contains(res.Text, "Too many page loads in a minute (the limit is 3)") {
		t.Errorf("the fourth page load: %s %s", res.State, res.Text)
	}
}

func TestActionTimeout(t *testing.T) {
	site := ownSite(t)
	m, _ := startManager(t, site, func(c *Config) { c.ActionTimeout = 1500 * time.Millisecond })
	defer m.Close()
	c := newChat(t, m)
	t0 := time.Now()
	// The stream never ends and the letters keep coming: the verb must
	// still return within its time.
	c.act(Request{Action: "open", URL: site.A + "/stream"})
	c.act(Request{Action: "read"})
	if d := time.Since(t0); d > 6*time.Second {
		t.Errorf("two verbs with a 1.5 s limit took %s", d)
	}
}

func TestShutdownLeavesNothing(t *testing.T) {
	site := ownSite(t)
	m, _ := startManager(t, site, nil)
	c := newChat(t, m)
	c.open(site.A + "/iframe")
	scratch := m.cfg.Scratch
	m.mu.Lock()
	pid := m.proc.cmd.Process.Pid
	m.mu.Unlock()
	m.Close()
	time.Sleep(300 * time.Millisecond)
	if err := syscall.Kill(-pid, 0); err == nil {
		t.Errorf("processes of the browser's group %d are still there", pid)
	}
	if _, err := os.Stat(scratch); err == nil {
		t.Errorf("the scratch directory %s is still there", scratch)
	}
}
