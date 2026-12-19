package browser

import (
	"testing"
	"time"
)

// fakeBrowser stands in for a bot's Chromium in the tests of the
// limits: it starts and stops by setting a flag, and counts both.
type fakeBrowser struct {
	name    string
	l       load
	chats   []time.Time // when each context was last used
	started int
	stops   []string // why it was stopped, each time
	closed  []string // why a context was closed, each time
	clock   *time.Time
}

func (f *fakeBrowser) load() load {
	l := f.l
	l.contexts = len(f.chats)
	return l
}

func (f *fakeBrowser) reserve() { f.l.running = true; f.started++ }

func (f *fakeBrowser) stopIfIdle(minIdle time.Duration, why string) bool {
	if !f.l.running || f.l.busy || f.l.holding || f.clock.Sub(f.l.last) < minIdle {
		return false
	}
	f.l.running, f.chats = false, nil
	f.stops = append(f.stops, why)
	return true
}

func (f *fakeBrowser) oldest() int {
	at := -1
	for i, t := range f.chats {
		if at < 0 || t.Before(f.chats[at]) {
			at = i
		}
	}
	return at
}

func (f *fakeBrowser) idlestChat() (time.Time, bool) {
	if i := f.oldest(); i >= 0 && !f.l.busy {
		return f.chats[i], true
	}
	return time.Time{}, false
}

func (f *fakeBrowser) closeIdleChat(minIdle time.Duration, why string) bool {
	i := f.oldest()
	if i < 0 || f.l.busy || f.clock.Sub(f.chats[i]) < minIdle {
		return false
	}
	f.chats = append(f.chats[:i], f.chats[i+1:]...)
	f.closed = append(f.closed, why)
	return true
}

// fakeFleet is a scheduler over fake browsers, with a clock and a
// memory reading the test sets.
type fakeFleet struct {
	s           *sched
	now         time.Time
	used, limit int64
	all         []*fakeBrowser
}

func newFleet(maxBrowsers, maxPages int) *fakeFleet {
	f := &fakeFleet{now: time.Unix(1_800_000_000, 0)}
	f.s = &sched{maxBrowsers: maxBrowsers, maxPages: maxPages, evictIdle: time.Minute, shedAt: 0.85,
		now: func() time.Time { return f.now },
		mem: func() (int64, int64) { return f.used, f.limit },
		members: func() []member {
			out := make([]member, len(f.all))
			for i, b := range f.all {
				out[i] = b
			}
			return out
		}}
	return f
}

// bot adds a browser that was last used idle ago; running if it has a
// process already.
func (f *fakeFleet) bot(name string, running bool, idle time.Duration, chats int) *fakeBrowser {
	b := &fakeBrowser{name: name, clock: &f.now, l: load{running: running, last: f.now.Add(-idle)}}
	for i := 0; i < chats; i++ {
		b.chats = append(b.chats, f.now.Add(-idle))
	}
	f.all = append(f.all, b)
	return b
}

func TestBrowserCapStopsTheLongestIdle(t *testing.T) {
	f := newFleet(3, 99)
	a := f.bot("a", true, 5*time.Minute, 1)
	b := f.bot("b", true, 9*time.Minute, 1)
	c := f.bot("c", true, 2*time.Minute, 1)
	d := f.bot("d", false, 0, 0)
	if err := f.s.admitBrowser(d); err != nil {
		t.Fatalf("a fourth bot with idle browsers around: %v", err)
	}
	if len(b.stops) != 1 || b.stops[0] != whyOtherBots || len(a.stops)+len(c.stops) != 0 || !d.l.running || d.started != 1 {
		t.Errorf("stopped: a=%v b=%v c=%v; d running=%v", a.stops, b.stops, c.stops, d.l.running)
	}
	// Under the cap nobody is touched.
	e := newFleet(3, 99)
	x := e.bot("x", true, time.Hour, 1)
	y := e.bot("y", false, 0, 0)
	if err := e.s.admitBrowser(y); err != nil || len(x.stops) != 0 {
		t.Errorf("under the cap: %v, stops %v", err, x.stops)
	}
	// A bot whose own browser runs is not counted against itself.
	g := newFleet(1, 99)
	own := g.bot("own", true, 0, 1)
	if err := g.s.admitBrowser(own); err != nil {
		t.Errorf("a bot's own browser stood in its way: %v", err)
	}
}

func TestBrowserCapSparesTheBusyAndTheRecent(t *testing.T) {
	f := newFleet(3, 99)
	recent := f.bot("recent", true, 59*time.Second, 1)
	busy := f.bot("busy", true, 10*time.Minute, 1)
	busy.l.busy = true // an action in flight (its last call began long ago)
	holding := f.bot("holding", true, 10*time.Minute, 1)
	holding.l.holding = true // a confirmation the user has not answered
	d := f.bot("d", false, 0, 0)
	err := f.s.admitBrowser(d)
	if err != errBusyBots || err.Error() != "The browser is busy with other bots right now. Try again in a minute." {
		t.Fatalf("with nobody to stop: %v", err)
	}
	if d.l.running || len(recent.stops)+len(busy.stops)+len(holding.stops) != 0 {
		t.Errorf("something was stopped or started: %v %v %v, d running=%v", recent.stops, busy.stops, holding.stops, d.l.running)
	}
	// A second later the recent one has been idle for a minute.
	f.now = f.now.Add(time.Second)
	if err := f.s.admitBrowser(d); err != nil || len(recent.stops) != 1 || len(busy.stops)+len(holding.stops) != 0 {
		t.Errorf("after a minute of idleness: %v; stops %v %v %v", err, recent.stops, busy.stops, holding.stops)
	}
	// The confirmation is answered: now that browser may go too.
	holding.l.holding = false
	e := f.bot("e", false, 0, 0)
	if err := f.s.admitBrowser(e); err != nil || len(holding.stops) != 1 || len(busy.stops) != 0 {
		t.Errorf("after the answer: %v; stops %v %v", err, holding.stops, busy.stops)
	}
}

func TestBrowserStartedWhileAnotherStartsCountsBoth(t *testing.T) {
	f := newFleet(2, 99)
	a, b, c := f.bot("a", false, 0, 0), f.bot("b", false, 0, 0), f.bot("c", false, 0, 0)
	if f.s.admitBrowser(a) != nil || f.s.admitBrowser(b) != nil {
		t.Fatal("two browsers under a cap of two")
	}
	// Both are reserved and were used just now: the third must wait.
	if err := f.s.admitBrowser(c); err != errBusyBots || c.l.running {
		t.Errorf("a third start: %v", err)
	}
}

func TestPageCap(t *testing.T) {
	f := newFleet(9, 4)
	a := f.bot("a", true, 3*time.Minute, 2)
	b := f.bot("b", true, 30*time.Second, 2)
	// b's own oldest chat gives way first, however briefly it was idle.
	f.s.mu.Lock()
	err := f.s.pageRoomLocked(b)
	f.s.mu.Unlock()
	if err != nil || len(b.closed) != 1 || len(a.closed) != 0 {
		t.Fatalf("own chat first: %v, closed a=%v b=%v", err, a.closed, b.closed)
	}
	b.chats = append(b.chats, f.now) // the new page
	// A bot without a chat of its own takes the longest idle one of
	// another bot, if it was idle for a minute.
	c := f.bot("c", false, 0, 0)
	f.s.mu.Lock()
	err = f.s.pageRoomLocked(c)
	f.s.mu.Unlock()
	if err != nil || len(a.closed) != 1 || a.closed[0] != whyOtherBots || len(b.closed) != 1 {
		t.Fatalf("another bot's idle chat: %v, closed a=%v b=%v", err, a.closed, b.closed)
	}
	c.chats = append(c.chats, f.now)
	// Everybody else was used within the minute or is busy: wait.
	a.chats[0], a.l.busy = f.now, true
	d := f.bot("d", false, 0, 0)
	f.s.mu.Lock()
	err = f.s.pageRoomLocked(d)
	f.s.mu.Unlock()
	if err != errBusyBots {
		t.Errorf("no page to take: %v", err)
	}
	// Below the cap nothing is closed.
	g := newFleet(9, 4)
	x := g.bot("x", true, time.Hour, 3)
	g.s.mu.Lock()
	err = g.s.pageRoomLocked(x)
	g.s.mu.Unlock()
	if err != nil || len(x.closed) != 0 {
		t.Errorf("below the cap: %v %v", err, x.closed)
	}
}

func TestMemoryShedsIdleBrowsers(t *testing.T) {
	f := newFleet(9, 99)
	f.limit = 2 << 30
	old := f.bot("old", true, 10*time.Minute, 1)
	mid := f.bot("mid", true, 5*time.Minute, 1)
	busy := f.bot("busy", true, 20*time.Minute, 1)
	busy.l.busy = true
	f.used = 80 * f.limit / 100
	if f.s.shed() || len(old.stops)+len(mid.stops) != 0 {
		t.Fatal("shed below the threshold")
	}
	f.used = 86 * f.limit / 100
	if !f.s.shed() || len(old.stops) != 1 || old.stops[0] != whyMemory || len(mid.stops)+len(busy.stops) != 0 {
		t.Fatalf("above the threshold: old=%v mid=%v busy=%v", old.stops, mid.stops, busy.stops)
	}
	// Still short at the next look: the next idle one goes; the busy
	// one never does.
	if !f.s.shed() || len(mid.stops) != 1 || f.s.shed() || len(busy.stops) != 0 {
		t.Errorf("second and third look: mid=%v busy=%v", mid.stops, busy.stops)
	}
	// Without a known limit nothing is ever shed.
	f.limit = 0
	idle := f.bot("idle", true, time.Hour, 1)
	if f.s.shed() || len(idle.stops) != 0 {
		t.Error("shed without a limit")
	}
}

func TestNoNewBrowserIntoAFullContainer(t *testing.T) {
	f := newFleet(9, 99)
	f.limit, f.used = 2<<30, 90*(2<<30)/100
	a := f.bot("a", true, 10*time.Second, 1)
	b := f.bot("b", false, 0, 0)
	// Memory is short and the only other browser was used a moment ago.
	if err := f.s.admitBrowser(b); err != errBusyBots {
		t.Fatalf("a start into a full container: %v", err)
	}
	a.l.last = f.now.Add(-2 * time.Minute)
	if err := f.s.admitBrowser(b); err != nil || len(a.stops) != 1 {
		t.Errorf("with an idle browser to stop: %v %v", err, a.stops)
	}
	// The first browser of all is started whatever the reading says:
	// there is nothing to stop, and the bot must not wait for nobody.
	g := newFleet(9, 99)
	g.limit, g.used = 2<<30, 2<<30
	if err := g.s.admitBrowser(g.bot("only", false, 0, 0)); err != nil {
		t.Errorf("the only browser: %v", err)
	}
}
