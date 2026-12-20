package browser

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"git.buetow.org/assistants/internal/browser/cdp"
)

// Manager owns one Chromium and the chats' contexts in it. The daemon
// has one Manager per bot (Pool); a test may run one on its own.
//
// Everything a browser needs is the Manager's alone: the process and
// its pipe, the profile, the scratch of its chats' files, and the
// filtering proxy it is started with, so that one bot's connections are
// never another's.
type Manager struct {
	cfg    Config
	rules  *rules
	egress *egress
	log    *log.Logger
	bot    string // whose browser this is; "" outside a Pool
	sched  *sched // the limits shared with the other bots' browsers; nil outside a Pool

	launchMu sync.Mutex // one launch at a time
	mu       sync.Mutex
	proc     *proc
	ua       string // the user agent pages see; found on the first launch
	version  string // Chromium's product string, kept for /v1/status
	chats    map[string]*chat
	byCtx    map[string]*chat  // by BrowserContext id
	gone     map[string]string // chat -> why its context was closed, told to its next call
	sessions map[string]*tab   // by CDP session id: the tab's own and its iframes'
	popups   map[string]*popup
	dls      map[string]*Download // by guid
	emptyAt  time.Time            // since when there is no context
	last     time.Time            // the last call of any chat
	// launching: a start is under way. It counts as a running browser
	// for the limits, and such a browser is never stopped to make room.
	launching bool
	closed    bool // Close was called: no browser is started any more
	stopped   chan struct{}
}

// chat is one chat's isolated context: its own cookies, storage and
// cache, one tab, and a private directory for its files.
type chat struct {
	id    string
	mu    sync.Mutex // one verb at a time
	ctxID string
	dir   string
	ready chan struct{} // closed when the tab's session is attached

	// announced: the log said that this chat has a browser session (set
	// under the chat's own lock, read under the manager's).
	announced atomic.Bool

	// Guarded by Manager.mu.
	tab     *tab
	busy    int
	last    time.Time
	popupAt []time.Time
	files   *fileStore
}

// New prepares the scratch directory and the egress proxy. Chromium is
// started on first use.
func New(cfg Config, logger *log.Logger) (*Manager, error) {
	cfg.Defaults()
	if logger == nil {
		logger = log.New(os.Stderr, "", 0)
	}
	warnConfig(cfg, logger)
	return newManager(cfg, logger, "", nil)
}

// warnConfig says once, at the start, what an operator must not miss.
func warnConfig(cfg Config, logger *log.Logger) {
	if len(cfg.AllowHosts) > 0 {
		logger.Printf("browserd: WARNING: ASSISTANTS_BROWSER_ALLOW_HOSTS is set: the address rules do NOT apply to %v. This is for development and tests only.", cfg.AllowHosts)
	}
	if cfg.NoSandbox {
		logger.Printf("browserd: WARNING: Chromium runs WITHOUT its sandbox (ASSISTANTS_BROWSER_NO_SANDBOX=1).")
	}
	if os.Getpid() == 1 {
		logger.Printf("browserd: WARNING: running as PID 1: nothing reaps Chromium's orphaned helpers. Start the daemon under tini.")
	}
}

// newManager makes the browser of one bot: its scratch (cfg.Scratch,
// which must be this browser's alone) and its own proxy listener.
func newManager(cfg Config, logger *log.Logger, bot string, sc *sched) (*Manager, error) {
	// What an earlier daemon left behind: profiles and chats' files.
	if err := os.RemoveAll(cfg.Scratch); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(cfg.Scratch), 0o700); err != nil {
		return nil, err
	}
	if err := browserDir(cfg.Scratch, cfg.uid, false); err != nil {
		return nil, err
	}
	m := &Manager{cfg: cfg, rules: newRules(cfg.AllowHosts), log: logger, bot: bot, sched: sc, chats: map[string]*chat{},
		byCtx: map[string]*chat{}, gone: map[string]string{}, sessions: map[string]*tab{},
		popups: map[string]*popup{}, dls: map[string]*Download{}, emptyAt: time.Now(), last: time.Now(),
		stopped: make(chan struct{})}
	eg, err := newEgress(m.rules)
	if err != nil {
		return nil, err
	}
	m.egress = eg
	go m.sweep()
	return m, nil
}

// who names the browser in a log line.
func (m *Manager) who() string {
	if m.bot == "" {
		return "the browser"
	}
	return "the browser of bot " + m.bot
}

// Close stops the sweeper, the browser and the proxy, and deletes the
// scratch. Calls that are still under way end with an error; none of
// them starts a browser again.
func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	p, dead := m.takeAllLocked("")
	m.mu.Unlock()
	close(m.stopped)
	m.bury(dead)
	if p != nil {
		p.stop()
	}
	m.egress.close()
	os.RemoveAll(m.cfg.Scratch)
}

var errClosed = errors.New("the browser was closed")

// browser returns the running Chromium, starting it when there is none
// and the limits shared with the other bots leave room for one.
func (m *Manager) browser() (*proc, error) {
	m.launchMu.Lock()
	defer m.launchMu.Unlock()
	m.mu.Lock()
	p, ua, closed := m.proc, m.ua, m.closed
	m.mu.Unlock()
	if closed {
		return nil, errClosed
	}
	if p != nil {
		return p, nil
	}
	if m.sched != nil {
		if err := m.sched.admitBrowser(m); err != nil {
			return nil, err
		}
		defer m.setLaunching(false)
	}
	if ua == "" {
		var err error
		if ua, err = m.findUA(); err != nil {
			return nil, err
		}
	}
	p, err := launch(m.cfg, m.egress.addr(), ua, m.onEvent)
	if err != nil {
		return nil, err
	}
	// Every new page of the browser is attached here, paused: the chat's
	// own tab, and windows a page opens, which get no chance to load
	// anything before the daemon has looked at them.
	err = p.conn.Call("", "Target.setAutoAttach", cdp.M{"autoAttach": true, "waitForDebuggerOnStart": true, "flatten": true}, nil)
	if err != nil {
		p.stop()
		return nil, err
	}
	m.mu.Lock()
	if m.closed { // the bot was deleted while its browser started
		m.mu.Unlock()
		p.stop()
		return nil, errClosed
	}
	m.proc, m.version = p, p.product
	m.mu.Unlock()
	m.log.Printf("browserd: started %s as %s (pid %d)", p.product, m.who(), p.cmd.Process.Pid)
	go m.watch(p)
	return p, nil
}

func (m *Manager) setLaunching(on bool) {
	m.mu.Lock()
	m.launching = on
	m.mu.Unlock()
}

// userAgent is what pages are told: the configured one, or the
// browser's own made honest.
func (m *Manager) userAgent() string {
	if m.cfg.UserAgent != "" {
		return m.cfg.UserAgent
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ua
}

// findUA asks a short-lived first browser what it calls itself. The
// user agent must be given when Chromium starts (only the flag reaches
// workers too), and it must carry this binary's real version.
func (m *Manager) findUA() (string, error) {
	if m.cfg.UserAgent != "" {
		return m.cfg.UserAgent, nil
	}
	p, err := launch(m.cfg, m.egress.addr(), "", nil)
	if err != nil {
		return "", err
	}
	ua := honestUA(p.userAgent)
	p.stop()
	m.mu.Lock()
	m.ua = ua
	m.mu.Unlock()
	return ua, nil
}

// watch notices a Chromium that died (a crash, the OOM killer). Its
// chats are gone with it; each is told so on its next call, and the
// next call that needs a browser starts a new one.
func (m *Manager) watch(p *proc) {
	<-p.conn.Done()
	m.mu.Lock()
	if m.proc != p { // stopped on purpose
		m.mu.Unlock()
		return
	}
	_, dead := m.takeAllLocked("the browser had to be restarted")
	m.mu.Unlock()
	m.log.Printf("browserd: Chromium exited; %d chat(s) lost their pages (%s)", len(dead), m.who())
	m.bury(dead)
	p.stop()
}

// takeAllLocked takes the process and every chat away from the Manager:
// the browser is going, by a crash or on purpose. why is told to each
// chat's next call; "" tells nothing. The caller stops the process and
// buries the chats outside the lock.
func (m *Manager) takeAllLocked(why string) (*proc, []*chat) {
	p := m.proc
	m.proc = nil
	var dead []*chat
	for id, c := range m.chats {
		if why != "" {
			m.gone[id] = why
		}
		dead = append(dead, c)
	}
	m.chats, m.byCtx = map[string]*chat{}, map[string]*chat{}
	m.sessions, m.popups, m.dls = map[string]*tab{}, map[string]*popup{}, map[string]*Download{}
	m.emptyAt = time.Now()
	return p, dead
}

// bury ends what chats without a browser still hold: requests that wait
// for an answer fail, the files are deleted.
func (m *Manager) bury(dead []*chat) {
	for _, c := range dead {
		m.mu.Lock()
		t := c.tab
		m.mu.Unlock()
		if t != nil {
			t.shutdown()
		}
		if c.dir != "" {
			os.RemoveAll(c.dir)
		}
	}
}

func (c *chat) tabOf(m *Manager) *tab {
	m.mu.Lock()
	defer m.mu.Unlock()
	return c.tab
}

var chatIDRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)

var (
	errNoPage = errors.New("no page is open")
	errBusy   = errors.New("The browser is busy with other chats. Try again in a minute.")
)

// enter finds the chat for a call, or makes its entry when the call may
// start one. It returns the note owed to a chat whose context was
// closed behind its back.
func (m *Manager) enter(id string, create bool) (*chat, string, error) {
	if create && m.sched != nil {
		// One admission at a time over all bots: the count that was
		// checked is the count that holds when the chat's entry is made.
		m.sched.mu.Lock()
		defer m.sched.mu.Unlock()
		if !m.has(id) {
			if err := m.sched.pageRoomLocked(m); err != nil {
				return nil, "", err
			}
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, "", errNoPage
	}
	note := m.gone[id]
	c := m.chats[id]
	if c == nil {
		if !create {
			return nil, note, errNoPage
		}
		if len(m.chats) >= m.cfg.MaxContexts && !m.evictLocked() {
			return nil, "", errBusy
		}
		c = &chat{id: id, ready: make(chan struct{})}
		m.chats[id] = c
		delete(m.gone, id)
	}
	c.busy++
	c.last = time.Now()
	m.last = c.last
	return c, note, nil
}

func (m *Manager) has(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.chats[id] != nil
}

func (m *Manager) leave(c *chat) {
	m.mu.Lock()
	c.busy--
	c.last = time.Now()
	m.last = c.last
	m.mu.Unlock()
}

// evictLocked makes room by closing the chat that was idle the longest.
// A chat in the middle of a call is never closed.
func (m *Manager) evictLocked() bool {
	victim := m.idleChatLocked()
	if victim == nil {
		return false
	}
	m.forgetLocked(victim, "the browser was needed for other chats")
	go m.dispose(victim)
	return true
}

// forgetLocked takes a chat out of the maps; why is told to its next call.
func (m *Manager) forgetLocked(c *chat, why string) {
	if m.chats[c.id] != c {
		return
	}
	if c.announced.Load() {
		// why is the daemon's own sentence (it was idle, the bot was
		// deleted, a chat ended), never anything of a page.
		if why == "" {
			why = "the chat ended"
		}
		m.log.Printf("browserd: chat %s ended its browser session in %s (%s)", c.id, m.who(), why)
	}
	delete(m.chats, c.id)
	delete(m.byCtx, c.ctxID)
	if c.tab != nil {
		for s, t := range m.sessions {
			if t == c.tab {
				delete(m.sessions, s)
			}
		}
	}
	if why != "" {
		if len(m.gone) > 1000 { // notes nobody came back for
			m.gone = map[string]string{}
		}
		m.gone[c.id] = why
	}
	if len(m.chats) == 0 {
		m.emptyAt = time.Now()
	}
}

// dispose ends a forgotten chat's context: held requests fail, the
// pages close, cookies and files are deleted.
func (m *Manager) dispose(c *chat) {
	c.mu.Lock() // a verb in flight finishes first
	defer c.mu.Unlock()
	m.mu.Lock()
	t, p := c.tab, m.proc
	m.mu.Unlock()
	if t != nil {
		t.shutdown()
	}
	if p != nil && c.ctxID != "" {
		p.conn.CallTimeout(10*time.Second, "", "Target.disposeBrowserContext", cdp.M{"browserContextId": c.ctxID}, nil)
	}
	if c.dir != "" {
		os.RemoveAll(c.dir)
	}
}

// CloseChat ends a chat's context at the caller's wish.
func (m *Manager) CloseChat(id string) bool {
	m.mu.Lock()
	c := m.chats[id]
	delete(m.gone, id)
	if c != nil {
		m.forgetLocked(c, "")
	}
	m.mu.Unlock()
	if c == nil {
		return false
	}
	m.dispose(c)
	return true
}

// sweep closes contexts nobody used for IdleTTL, and stops Chromium
// when there has been none for Recycle: an idle browser still holds
// some hundred megabytes, and a fresh one starts in a third of a second.
func (m *Manager) sweep() {
	every := min(m.cfg.IdleTTL/4, m.cfg.Recycle/4, 15*time.Second)
	tick := time.NewTicker(max(every, 50*time.Millisecond))
	defer tick.Stop()
	for {
		select {
		case <-m.stopped:
			return
		case <-tick.C:
		}
		m.mu.Lock()
		var idle []*chat
		for _, c := range m.chats {
			if c.busy == 0 && time.Since(c.last) > m.cfg.IdleTTL {
				idle = append(idle, c)
			}
		}
		for _, c := range idle {
			m.forgetLocked(c, fmt.Sprintf("it was not used for %s", m.cfg.IdleTTL.Round(time.Second)))
		}
		var p *proc
		if len(m.chats) == 0 && m.proc != nil && time.Since(m.emptyAt) > m.cfg.Recycle {
			p, m.proc = m.proc, nil
		}
		m.mu.Unlock()
		for _, c := range idle {
			m.dispose(c)
		}
		if p != nil {
			m.log.Printf("browserd: no chat uses %s; stopping it", m.who())
			p.stop()
		}
	}
}

// start gives a fresh chat its context and tab.
func (m *Manager) start(c *chat) error {
	p, err := m.browser()
	if err != nil {
		return err
	}
	var r struct {
		ID string `json:"browserContextId"`
	}
	if err := p.conn.Call("", "Target.createBrowserContext", cdp.M{"disposeOnDetach": true}, &r); err != nil {
		return err
	}
	c.ctxID = r.ID
	c.dir = filepath.Join(m.cfg.Scratch, "ctx-"+randomHex(8))
	fs, err := newFileStore(c.dir, m.cfg)
	if err != nil {
		return err
	}
	m.mu.Lock()
	c.files = fs
	m.byCtx[c.ctxID] = c
	m.mu.Unlock()
	if err := m.prepareContext(p, c); err != nil {
		return err
	}
	if err := p.conn.Call("", "Target.createTarget", cdp.M{"url": "about:blank", "browserContextId": c.ctxID}, nil); err != nil {
		return err
	}
	select {
	case <-c.ready:
	case <-time.After(10 * time.Second):
		return errors.New("the browser did not open a page")
	}
	return c.tabOf(m).init()
}

// deniedPermissions is everything a page can ask a person for. Nobody
// is there to answer, so each is refused up front, and a page that asks
// gets "denied" at once.
var deniedPermissions = []string{"geolocation", "notifications", "camera", "microphone", "midi", "midi-sysex",
	"clipboard-read", "clipboard-write", "background-sync", "background-fetch", "persistent-storage",
	"accelerometer", "gyroscope", "magnetometer", "ambient-light-sensor", "payment-handler",
	"idle-detection", "screen-wake-lock", "nfc", "display-capture", "local-fonts", "window-management",
	"storage-access", "top-level-storage-access", "periodic-background-sync", "captured-surface-control",
	"speaker-selection", "keyboard-lock", "pointer-lock", "local-network-access"}

// prepareContext sets what holds for every page of the context:
// downloads go to its private directory under a name the browser picks,
// and no permission is granted.
func (m *Manager) prepareContext(p *proc, c *chat) error {
	err := p.conn.Call("", "Browser.setDownloadBehavior", cdp.M{"behavior": "allowAndName",
		"browserContextId": c.ctxID, "downloadPath": c.files.dlDir, "eventsEnabled": true}, nil)
	if err != nil {
		return err
	}
	for _, name := range deniedPermissions {
		// A name this Chromium does not know is an error; the others
		// must still be set.
		p.conn.Call("", "Browser.setPermission", cdp.M{"permission": cdp.M{"name": name},
			"setting": "denied", "browserContextId": c.ctxID}, nil)
	}
	return nil
}

// onEvent routes: browser-level events here, the rest to the tab or
// the popup that owns the session.
func (m *Manager) onEvent(ev cdp.Event) {
	if ev.SessionID == "" {
		switch ev.Method {
		case "Target.attachedToTarget":
			m.onRootAttached(ev)
		case "Browser.downloadWillBegin", "Browser.downloadProgress":
			m.onDownload(ev)
		}
		return
	}
	m.mu.Lock()
	t, pop := m.sessions[ev.SessionID], m.popups[ev.SessionID]
	m.mu.Unlock()
	switch {
	case t != nil:
		t.onEvent(ev)
	case pop != nil:
		m.onPopupEvent(pop, ev)
	}
}

type targetInfo struct {
	TargetID         string `json:"targetId"`
	Type             string `json:"type"`
	URL              string `json:"url"`
	BrowserContextID string `json:"browserContextId"`
}

type attached struct {
	SessionID          string     `json:"sessionId"`
	WaitingForDebugger bool       `json:"waitingForDebugger"`
	TargetInfo         targetInfo `json:"targetInfo"`
}

// onRootAttached sorts a new top-level target: the first page of a
// chat's context is its tab, any further page is a window a page
// opened, and everything else (service and shared workers) runs on
// unwatched; see docs/browserd.md for what that leaves uncovered.
func (m *Manager) onRootAttached(ev cdp.Event) {
	var a attached
	json.Unmarshal(ev.Params, &a)
	m.mu.Lock()
	c, p := m.byCtx[a.TargetInfo.BrowserContextID], m.proc
	if p == nil {
		m.mu.Unlock()
		return
	}
	if a.TargetInfo.Type == "page" && c != nil && c.tab == nil {
		c.tab = newTab(m, c, p, a.TargetInfo.TargetID, a.SessionID)
		m.sessions[a.SessionID] = c.tab
		close(c.ready)
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
	if a.TargetInfo.Type == "page" && c != nil {
		m.onPopup(p, c, a)
		return
	}
	go func() {
		p.conn.Call(a.SessionID, "Runtime.runIfWaitingForDebugger", nil, nil)
		p.conn.Call("", "Target.detachFromTarget", cdp.M{"sessionId": a.SessionID}, nil)
	}()
}

func (m *Manager) register(session string, t *tab) {
	m.mu.Lock()
	m.sessions[session] = t
	m.mu.Unlock()
}

func (m *Manager) unregister(session string) {
	m.mu.Lock()
	delete(m.sessions, session)
	m.mu.Unlock()
}

// The Manager as the limits see it (limits.go).

// tabs lists the live chats' tabs.
func (m *Manager) tabs() []*tab {
	m.mu.Lock()
	defer m.mu.Unlock()
	var ts []*tab
	for _, c := range m.chats {
		if c.tab != nil {
			ts = append(ts, c.tab)
		}
	}
	return ts
}

// holding reports whether a request of the page waits for the user's
// answer, asked about already or not yet.
func (t *tab) holding() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.queue) > 0 {
		return true
	}
	if t.pending != nil {
		for _, r := range t.pending.reqs {
			if !r.done {
				return true
			}
		}
	}
	return false
}

func (m *Manager) anyHolding() bool {
	for _, t := range m.tabs() {
		if t.holding() {
			return true
		}
	}
	return false
}

// busyLocked reports a call in flight or a start under way.
func (m *Manager) busyLocked() bool {
	if m.launching {
		return true
	}
	for _, c := range m.chats {
		if c.busy > 0 {
			return true
		}
	}
	return false
}

func (m *Manager) load() load {
	holding := m.anyHolding()
	m.mu.Lock()
	defer m.mu.Unlock()
	return load{running: m.proc != nil || m.launching, contexts: len(m.chats), busy: m.busyLocked(),
		holding: holding, last: m.last}
}

func (m *Manager) reserve() { m.setLaunching(true) }

// stopIfIdle stops the browser to make room for another bot's. The
// check and the taking away happen under one lock: a call that arrives
// meanwhile either came first (then nothing is stopped) or finds no
// page and is told why.
func (m *Manager) stopIfIdle(minIdle time.Duration, why string) bool {
	if m.anyHolding() {
		return false
	}
	m.mu.Lock()
	if m.proc == nil || m.busyLocked() || time.Since(m.last) < minIdle {
		m.mu.Unlock()
		return false
	}
	p, dead := m.takeAllLocked(why)
	m.mu.Unlock()
	m.log.Printf("browserd: stopping %s (%d chat(s)): %s", m.who(), len(dead), why)
	m.bury(dead)
	p.stop()
	return true
}

// idleChatLocked is the chat that was idle the longest among those that
// may be closed: none with a call in flight.
func (m *Manager) idleChatLocked() *chat {
	var victim *chat
	for _, c := range m.chats {
		if c.busy == 0 && (victim == nil || c.last.Before(victim.last)) {
			victim = c
		}
	}
	return victim
}

func (m *Manager) idlestChat() (time.Time, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c := m.idleChatLocked(); c != nil {
		return c.last, true
	}
	return time.Time{}, false
}

func (m *Manager) closeIdleChat(minIdle time.Duration, why string) bool {
	m.mu.Lock()
	c := m.idleChatLocked()
	if c == nil || time.Since(c.last) < minIdle {
		m.mu.Unlock()
		return false
	}
	m.forgetLocked(c, why)
	m.mu.Unlock()
	go m.dispose(c)
	return true
}
