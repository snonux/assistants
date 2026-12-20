package browser

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/browser/fixture"
)

// startPool is a daemon with one browser per bot for the fixture site.
func startPool(t *testing.T, site *fixture.Site, change func(*Config)) (*Pool, *safeBuffer) {
	t.Helper()
	cfg := testConfig(t, site)
	cfg.MaxContexts = 0 // the default, as shipped
	if change != nil {
		change(&cfg)
	}
	buf := &safeBuffer{}
	p, err := NewPool(cfg, log.New(buf, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p, buf
}

// botT drives one chat of one bot in a test.
type botT struct {
	t         *testing.T
	p         *Pool
	bot, chat string
}

func (b botT) act(req Request) Result {
	b.t.Helper()
	res := b.p.Act(b.bot, b.chat, req)
	if testing.Verbose() {
		b.t.Logf("%s/%s %s -> [%s]\n%s", b.bot, b.chat, req.Action, res.State, res.Text)
	}
	return res
}

func (b botT) open(url string) Result {
	b.t.Helper()
	res := b.act(Request{Action: "open", URL: url})
	if res.State != "ok" {
		b.t.Fatalf("%s: open: %s: %s", b.bot, res.State, res.Text)
	}
	return res
}

// pidOf is the process of a bot's Chromium; 0 when none runs.
func pidOf(p *Pool, bot string) int {
	m, _ := p.manager(bot, false)
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.proc == nil {
		return 0
	}
	return m.proc.cmd.Process.Pid
}

func botStatus(p *Pool, bot string) (BotStatus, bool) {
	for _, b := range p.Status().Bots {
		if b.Bot == bot {
			return b, true
		}
	}
	return BotStatus{}, false
}

// waitFor polls until ok or the time is up.
func waitFor(t *testing.T, what string, limit time.Duration, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("%s: not within %s", what, limit)
}

// groupAlive reports whether any process of a process group is left.
func groupAlive(pgid int) bool { return syscall.Kill(-pgid, 0) == nil }

// groupGone waits for a stopped browser's process group to be empty:
// its helpers are killed with it, and reaped by init a moment later.
func groupGone(t *testing.T, pgid int) {
	t.Helper()
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if !groupAlive(pgid) {
			return
		}
	}
	t.Errorf("processes of the browser's group %d are still there", pgid)
}

// zombies lists the dead processes nobody has reaped that this test
// binary is the ancestor of or that are a Chromium's: under tini (the
// image) and with the daemon waiting for its own children there must
// be none once a browser is gone.
func zombies() []string {
	ents, _ := os.ReadDir("/proc")
	var out []string
	for _, e := range ents {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		st, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		s := string(st)
		open, end := strings.Index(s, "("), strings.LastIndex(s, ")")
		if open < 0 || end < open {
			continue
		}
		comm, f := s[open+1:end], strings.Fields(s[end+1:])
		chromium := strings.Contains(comm, "headless") || strings.Contains(comm, "chrom")
		if len(f) > 1 && f[0] == "Z" && (chromium || f[1] == strconv.Itoa(os.Getpid())) {
			out = append(out, e.Name()+" ("+comm+")")
		}
	}
	return out
}

func noZombies(t *testing.T) {
	t.Helper()
	var left []string
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if left = zombies(); len(left) == 0 {
			return
		}
	}
	t.Errorf("zombie processes are left: %v", left)
}

// TestBotsHaveSeparateBrowsers: two bots get two Chromium processes in
// two process groups, with their own profile, proxy listener, cookies
// and downloads, even for chats of the same id.
func TestBotsHaveSeparateBrowsers(t *testing.T) {
	site := ownSite(t)
	p, _ := startPool(t, site, nil)
	// Use IDs that cannot be mistaken for the random hex scratch suffix.
	a, b := botT{t, p, "bot-alice", "chat-1"}, botT{t, p, "bot-bobby", "chat-1"}
	a.open(site.A + "/setcookie?v=alice")
	b.open(site.A + "/setcookie?v=bobby")
	wantText(t, a.open(site.A+"/showcookie"), "who=alice")
	wantText(t, b.open(site.A+"/showcookie"), "who=bobby")
	pa, pb := pidOf(p, a.bot), pidOf(p, b.bot)
	ga, _ := syscall.Getpgid(pa)
	gb, _ := syscall.Getpgid(pb)
	if pa == 0 || pb == 0 || pa == pb || ga != pa || gb != pb {
		t.Fatalf("processes: a pid %d group %d, b pid %d group %d", pa, ga, pb, gb)
	}
	ma, _ := p.manager(a.bot, false)
	mb, _ := p.manager(b.bot, false)
	if os.Geteuid() == 0 {
		checkBrowserIdentity(t, pa, ma.cfg.uid)
		checkBrowserIdentity(t, pb, mb.cfg.uid)
		if ma.cfg.uid == mb.cfg.uid {
			t.Fatal("bot browsers share a user")
		}
	}
	if ma.proc.profile == mb.proc.profile || ma.egress.addr() == mb.egress.addr() || ma.cfg.Scratch == mb.cfg.Scratch ||
		filepath.Dir(ma.proc.profile) != ma.cfg.Scratch || filepath.Dir(mb.proc.profile) != mb.cfg.Scratch ||
		strings.Contains(filepath.Base(ma.cfg.Scratch), a.bot) || strings.Contains(filepath.Base(mb.cfg.Scratch), b.bot) {
		t.Errorf("shared between the bots: profiles %s %s, proxies %s %s, scratch %s %s",
			ma.proc.profile, mb.proc.profile, ma.egress.addr(), mb.egress.addr(), ma.cfg.Scratch, mb.cfg.Scratch)
	}
	// A download of one bot is no download of the other.
	res := a.act(Request{Action: "open", URL: site.A + "/files/readers.csv"})
	if len(res.Downloads) != 1 {
		t.Fatalf("download: %+v", res)
	}
	handle := res.Downloads[0].Handle
	if _, f, err := p.Download(a.bot, a.chat, handle); err != nil {
		t.Errorf("the bot's own download: %v", err)
	} else {
		data, _ := io.ReadAll(f)
		f.Close()
		if len(data) == 0 {
			t.Error("the download is empty")
		}
	}
	if _, _, err := p.Download(b.bot, b.chat, handle); err == nil {
		t.Error("bot-b could fetch bot-a's download")
	}
	st := p.Status()
	if st.Browsers != 2 || st.Contexts != 2 || len(st.Bots) != 2 || st.Bots[0].Bot != a.bot || !st.Bots[0].Running ||
		st.Bots[0].RSSBytes == 0 || st.Bots[1].RSSBytes == 0 || st.MaxBrowsers != 4 || st.MaxContexts != 3 || st.MaxPages != 8 {
		t.Errorf("status: %+v", st)
	}
}

func checkBrowserIdentity(t *testing.T, pid int, uid uint32) {
	t.Helper()
	status, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		t.Fatal(err)
	}
	id := strconv.FormatUint(uint64(uid), 10)
	if uid < firstBotUID {
		t.Errorf("Chromium PID %d has a reserved UID %s", pid, id)
	}
	ids := strings.Repeat("\t"+id, 4)
	for _, line := range []string{"Uid:" + ids, "Gid:" + ids, "CapEff:\t0000000000000000"} {
		if !strings.Contains(string(status), "\n"+line+"\n") {
			t.Errorf("Chromium PID %d: want %q", pid, line)
		}
	}
}

// TestKilledBrowserLeavesTheOtherBotAlone: one bot's Chromium dies (a
// crash, the OOM killer); the other bot's next call works, cookies and
// page intact, and the first bot gets a new browser and is told.
func TestKilledBrowserLeavesTheOtherBotAlone(t *testing.T) {
	site := ownSite(t)
	p, logs := startPool(t, site, nil)
	a, b := botT{t, p, "bot-a", "c"}, botT{t, p, "bot-b", "c"}
	a.open(site.A + "/setcookie?v=alice")
	b.open(site.A + "/setcookie?v=bobby")
	b.open(site.A + "/contact")
	pa, pb := pidOf(p, "bot-a"), pidOf(p, "bot-b")
	syscall.Kill(-pa, syscall.SIGKILL) // the whole group, as the OOM killer of a cgroup may
	waitFor(t, "the killed browser is noticed", 5*time.Second, func() bool { return pidOf(p, "bot-a") == 0 })
	// The other bot goes on where it was.
	res := b.act(Request{Action: "read"})
	if res.State != "ok" || !strings.Contains(res.Text, "Opening hours") {
		t.Fatalf("bot-b after bot-a's browser was killed: %s %s", res.State, res.Text)
	}
	wantText(t, b.open(site.A+"/showcookie"), "who=bobby")
	if pidOf(p, "bot-b") != pb {
		t.Error("bot-b's browser was restarted")
	}
	if sa, _ := botStatus(p, "bot-a"); sa.Running || sa.Contexts != 0 {
		t.Errorf("bot-a in the status: %+v", sa)
	}
	res = a.act(Request{Action: "read"})
	if res.State != "error" || !strings.Contains(res.Text, "the browser had to be restarted") {
		t.Errorf("bot-a after the kill: %s %s", res.State, res.Text)
	}
	wantText(t, a.open(site.A+"/showcookie"), "Note: this chat's earlier browser was closed", "who=none")
	if pa2 := pidOf(p, "bot-a"); pa2 == 0 || pa2 == pa {
		t.Errorf("bot-a's new browser: pid %d (was %d)", pa2, pa)
	}
	wantText(t, Result{Text: logs.String()}, "Chromium exited; 1 chat(s) lost their pages (the browser of bot bot-a)")
	noZombies(t)
}

// TestBrowserCapOverBots: with the cap reached a new bot must wait
// while the others were used a moment ago; later the one that was idle
// the longest is stopped for it, and its chat is told why.
func TestBrowserCapOverBots(t *testing.T) {
	site := ownSite(t)
	p, logs := startPool(t, site, func(c *Config) { c.MaxBrowsers = 2; c.EvictIdle = 6 * time.Second })
	a, b, c := botT{t, p, "bot-a", "c"}, botT{t, p, "bot-b", "c"}, botT{t, p, "bot-c", "c"}
	a.open(site.A + "/contact")
	b.open(site.A + "/contact")
	res := c.act(Request{Action: "open", URL: site.A + "/contact"})
	if res.State != "error" || res.Text != "Error: The browser is busy with other bots right now. Try again in a minute." {
		t.Fatalf("a third bot at once: %s %q", res.State, res.Text)
	}
	if st := p.Status(); st.Browsers != 2 || pidOf(p, "bot-c") != 0 {
		t.Fatalf("after the refusal: %+v", st)
	}
	pa := pidOf(p, "bot-a")
	time.Sleep(6100 * time.Millisecond)
	b.act(Request{Action: "outline"}) // bot-b was used last: bot-a is the one idle the longest
	c.open(site.A + "/contact")
	if pidOf(p, "bot-a") != 0 || pidOf(p, "bot-b") == 0 || pidOf(p, "bot-c") == 0 {
		t.Fatalf("after bot-c's start: pids a=%d b=%d c=%d", pidOf(p, "bot-a"), pidOf(p, "bot-b"), pidOf(p, "bot-c"))
	}
	groupGone(t, pa)
	res = a.act(Request{Action: "read"})
	if res.State != "error" || !strings.Contains(res.Text, "this chat's browser was closed because the browser was needed for other bots") {
		t.Errorf("the stopped bot's next call: %s %s", res.State, res.Text)
	}
	wantText(t, b.act(Request{Action: "read"}), "Opening hours")
	wantText(t, Result{Text: logs.String()}, "stopping the browser of bot bot-a (1 chat(s)): the browser was needed for other bots")
	noZombies(t)
}

// TestBrowserWithOpenConfirmationIsNotStopped: a browser that holds a
// request the user has not answered stays, however long it is idle.
func TestBrowserWithOpenConfirmationIsNotStopped(t *testing.T) {
	site := ownSite(t)
	p, _ := startPool(t, site, func(c *Config) { c.MaxBrowsers = 1; c.EvictIdle = 300 * time.Millisecond })
	a, b := botT{t, p, "bot-a", "c"}, botT{t, p, "bot-b", "c"}
	a.open(site.A + "/form")
	a.act(Request{Action: "fill", Fields: map[string]any{"Name": "Ada", "Email": "ada@example.org", "Message": "hello"}})
	res := a.act(Request{Action: "click", Ref: "Send message"})
	if res.State != "needs_confirmation" {
		t.Fatalf("click: %s %s", res.State, res.Text)
	}
	time.Sleep(500 * time.Millisecond)
	if res := b.act(Request{Action: "open", URL: site.A + "/contact"}); res.State != "error" || !strings.Contains(res.Text, "busy with other bots") {
		t.Fatalf("a start against a browser that waits for the user: %s %s", res.State, res.Text)
	}
	if got := p.Confirm("bot-a", "c", res.Confirmation.Token, false); !strings.Contains(got.Text, "The user did NOT confirm") {
		t.Fatalf("the confirmation was lost: %s", got.Text)
	}
	time.Sleep(500 * time.Millisecond)
	b.open(site.A + "/contact") // answered and idle: now it gives way
	if pidOf(p, "bot-a") != 0 {
		t.Error("bot-a's browser still runs")
	}
}

// TestDeleteBotStopsItsBrowser: at once, with its files, and without a
// word to the other bot.
func TestDeleteBotStopsItsBrowser(t *testing.T) {
	site := ownSite(t)
	p, _ := startPool(t, site, nil)
	a, b := botT{t, p, "bot-a", "c"}, botT{t, p, "bot-b", "c"}
	a.open(site.A + "/setcookie?v=alice")
	b.open(site.A + "/setcookie?v=bobby")
	pa := pidOf(p, "bot-a")
	ma, _ := p.manager("bot-a", false)
	scratch := ma.cfg.Scratch
	if !p.DeleteBot("bot-a") || p.DeleteBot("bot-a") || p.DeleteBot("nobody") {
		t.Error("DeleteBot: want true once, then false")
	}
	groupGone(t, pa)
	if _, err := os.Stat(scratch); err == nil {
		t.Errorf("bot-a's scratch %s is still there", scratch)
	}
	if _, ok := botStatus(p, "bot-a"); ok || p.Status().Browsers != 1 {
		t.Errorf("status after the delete: %+v", p.Status())
	}
	wantText(t, b.open(site.A+"/showcookie"), "who=bobby")
	// A bot of the same id starts from nothing.
	res := a.open(site.A + "/showcookie")
	wantText(t, res, "who=none")
	noText(t, res, "Note:")
	noZombies(t)
}

// TestIdleBotBrowserStops: a bot without a live chat context loses its
// Chromium after the recycle time; the next call starts a new one.
func TestIdleBotBrowserStops(t *testing.T) {
	site := ownSite(t)
	p, logs := startPool(t, site, func(c *Config) { c.IdleTTL = 700 * time.Millisecond; c.Recycle = 500 * time.Millisecond })
	a, b := botT{t, p, "bot-a", "c"}, botT{t, p, "bot-b", "c"}
	a.open(site.A + "/contact")
	pa := pidOf(p, "bot-a")
	waitFor(t, "the idle browser stops", 10*time.Second, func() bool {
		b.open(site.A + "/contact") // bot-b stays in use meanwhile
		sa, _ := botStatus(p, "bot-a")
		return !sa.Running && sa.Contexts == 0
	})
	groupGone(t, pa)
	if pidOf(p, "bot-b") == 0 {
		t.Error("bot-b's browser was stopped too")
	}
	wantText(t, Result{Text: logs.String()}, "no chat uses the browser of bot bot-a; stopping it")
	wantText(t, a.act(Request{Action: "read"}), "this chat's browser was closed because it was not used for 1s")
	a.open(site.A + "/contact")
	noZombies(t)
}

// TestMemoryPressureStopsAnIdleBrowser: the reading of the container's
// memory is the test's; above the threshold the idle bot's browser
// goes, the one in use stays.
func TestMemoryPressureStopsAnIdleBrowser(t *testing.T) {
	site := ownSite(t)
	used := make(chan int64, 1)
	used <- 10
	read := func() (int64, int64) { u := <-used; used <- u; return u, 100 }
	p, logs := startPool(t, site, func(c *Config) {
		c.EvictIdle = 800 * time.Millisecond
		c.sweepEvery = 100 * time.Millisecond
		c.memory = read
	})
	a, b := botT{t, p, "bot-a", "c"}, botT{t, p, "bot-b", "c"}
	a.open(site.A + "/contact")
	b.open(site.A + "/contact")
	<-used
	used <- 90 // above 85 %
	waitFor(t, "the idle browser is shed", 10*time.Second, func() bool {
		b.act(Request{Action: "outline"})
		return pidOf(p, "bot-a") == 0
	})
	<-used
	used <- 10
	if pidOf(p, "bot-b") == 0 {
		t.Error("the browser in use was stopped too")
	}
	res := a.act(Request{Action: "read"})
	wantText(t, res, "this chat's browser was closed because the browser's memory was running short")
	wantText(t, Result{Text: logs.String()}, "stopping the browser of bot bot-a (1 chat(s)): the browser's memory was running short")
}

// TestPageCapOverBots: the cap on pages counts all bots' contexts.
func TestPageCapOverBots(t *testing.T) {
	site := ownSite(t)
	p, _ := startPool(t, site, func(c *Config) { c.MaxPages = 2; c.EvictIdle = time.Hour })
	a1, a2, b := botT{t, p, "bot-a", "c1"}, botT{t, p, "bot-a", "c2"}, botT{t, p, "bot-b", "c"}
	a1.open(site.A + "/contact")
	b.open(site.A + "/contact")
	// bot-a's second chat costs bot-a's first; bot-b keeps its page.
	a2.open(site.A + "/contact")
	wantText(t, a1.act(Request{Action: "read"}), "closed because the browser was needed for other chats")
	wantText(t, b.act(Request{Action: "read"}), "Opening hours")
	// A third bot finds nothing it may take: the others were just used.
	c := botT{t, p, "bot-c", "c"}
	if res := c.act(Request{Action: "open", URL: site.A + "/contact"}); res.State != "error" || !strings.Contains(res.Text, "busy with other bots") {
		t.Errorf("a page beyond the cap: %s %s", res.State, res.Text)
	}
	if st := p.Status(); st.Contexts != 2 || st.MaxPages != 2 {
		t.Errorf("status: %+v", st)
	}
}
