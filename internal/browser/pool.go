package browser

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"
)

// Pool is the daemon: one browser per bot (a Manager each, with its own
// Chromium process), started on the bot's first use, and the limits
// they share. A page that takes over or crashes one bot's Chromium
// meets no other bot's pages, cookies or files in it.
type Pool struct {
	cfg   Config
	log   *log.Logger
	sched *sched

	mu      sync.Mutex
	bots    map[string]*Manager
	ua      string // what the browsers call themselves; found once
	version string // Chromium's product string, for /v1/status
	closed  bool
	stopped chan struct{}
	nextUID uint32 // never recycled within the lifetime of the daemon
}

// botIDRe is the shape of a bot's id, as for a chat's.
var botIDRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)

// forgetAfter is how long the entry of a bot without a browser is kept:
// for the notes owed to its chats, and nothing else.
const forgetAfter = time.Hour

// NewPool empties the scratch directory and starts the watch on the
// memory. No Chromium runs before a bot's first call.
func NewPool(cfg Config, logger *log.Logger) (*Pool, error) {
	cfg.Defaults()
	if logger == nil {
		logger = log.New(os.Stderr, "", 0)
	}
	// What an earlier daemon left behind: profiles and chats' files.
	if err := os.RemoveAll(cfg.Scratch); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(cfg.Scratch, 0o700); err != nil {
		return nil, err
	}
	if cfg.uid != 0 {
		if err := os.Chmod(cfg.Scratch, 0o711); err != nil {
			return nil, err
		}
	}
	warnConfig(cfg, logger)
	p := &Pool{cfg: cfg, log: logger, bots: map[string]*Manager{}, stopped: make(chan struct{}), nextUID: firstBotUID}
	p.sched = &sched{maxBrowsers: cfg.MaxBrowsers, maxPages: cfg.MaxPages, evictIdle: cfg.EvictIdle,
		shedAt: float64(cfg.ShedPercent) / 100, members: p.members, mem: workingMemory, now: time.Now}
	if cfg.memory != nil {
		p.sched.mem = cfg.memory
	}
	go p.sweep()
	return p, nil
}

// members lists the bots' browsers for the limits.
func (p *Pool) members() []member {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]member, 0, len(p.bots))
	for _, m := range p.bots {
		out = append(out, m)
	}
	return out
}

// Close stops every browser and the watch.
func (p *Pool) Close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	all := p.bots
	p.bots = map[string]*Manager{}
	p.mu.Unlock()
	close(p.stopped)
	for _, m := range all {
		m.Close()
	}
	os.RemoveAll(p.cfg.Scratch)
}

// manager returns a bot's browser, or nil when the bot has none and
// the call is not one that starts it.
func (p *Pool) manager(bot string, create bool) (*Manager, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if m := p.bots[bot]; m != nil || !create || p.closed {
		return m, nil
	}
	if p.ua == "" && p.cfg.UserAgent == "" {
		if err := p.findUALocked(); err != nil {
			return nil, err
		}
	}
	cfg := p.cfg
	if cfg.uid != 0 {
		if p.nextUID > lastBotUID {
			return nil, fmt.Errorf("all Chromium user IDs have been allocated")
		}
		cfg.uid = p.nextUID
		p.nextUID++
	}
	// The browser's own name, found once, is given to every bot's
	// browser as if it were configured: none asks again.
	if cfg.UserAgent == "" {
		cfg.UserAgent = p.ua
	}
	// A directory per bot, under a name the bot's id has no part in.
	cfg.Scratch = filepath.Join(p.cfg.Scratch, "bot-"+randomHex(8))
	m, err := newManager(cfg, p.log, bot, p.sched)
	if err != nil {
		return nil, err
	}
	p.bots[bot] = m
	return m, nil
}

// findUALocked asks a short-lived first browser what it calls itself
// (see Manager.findUA). It loads nothing, so it needs no proxy.
func (p *Pool) findUALocked() error {
	b, err := launch(p.cfg, "127.0.0.1:9", "", nil)
	if err != nil {
		return err
	}
	p.ua, p.version = honestUA(b.userAgent), b.product
	b.stop()
	return nil
}

// Act runs one verb for a chat of a bot.
func (p *Pool) Act(bot, chat string, req Request) Result {
	create := isOpen(req.Action)
	m, err := p.manager(bot, create)
	if err != nil {
		p.log.Printf("browserd: cannot start a browser: %v", err)
		return errResult("browser-start", "the browser could not be started. Try again in a moment.")
	}
	if m == nil {
		return noPage("")
	}
	return m.Act(chat, req)
}

// Confirm answers a waiting confirmation of a bot's chat.
func (p *Pool) Confirm(bot, chat, token string, yes bool) Result {
	m, _ := p.manager(bot, false)
	if m == nil {
		return errResult("no-confirmation", "there is no such confirmation waiting; nothing was sent.")
	}
	return m.Confirm(chat, token, yes)
}

// Upload stores a file for a chat's file inputs; the bot's browser is
// started if need be.
func (p *Pool) Upload(bot, chat, name string, r io.Reader) (*Upload, error) {
	m, err := p.manager(bot, true)
	if err != nil {
		return nil, err
	}
	if m == nil {
		return nil, errClosed
	}
	return m.Upload(chat, name, r)
}

// Download opens a finished download of a bot's chat.
func (p *Pool) Download(bot, chat, handle string) (*Download, *os.File, error) {
	m, _ := p.manager(bot, false)
	if m == nil {
		return nil, nil, os.ErrNotExist
	}
	return m.Download(chat, handle)
}

// CloseChat ends a chat's context. The bot's browser goes on; without
// any context it is stopped after Config.Recycle.
func (p *Pool) CloseChat(bot, chat string) bool {
	m, _ := p.manager(bot, false)
	return m != nil && m.CloseChat(chat)
}

// DeleteBot stops a bot's browser at once and forgets the bot: its
// process, its chats' pages and cookies, its files. It reports whether
// a process was running.
func (p *Pool) DeleteBot(bot string) bool {
	p.mu.Lock()
	m := p.bots[bot]
	delete(p.bots, bot)
	p.mu.Unlock()
	if m == nil {
		return false
	}
	running := m.load().running
	m.Close()
	if running {
		p.log.Printf("browserd: bot %s was deleted; its browser is stopped", bot)
	}
	return running
}

// sweep watches the container's memory and stops an idle browser when
// it runs short, one at a time, and drops the entries of bots that have
// had no browser for a long time.
func (p *Pool) sweep() {
	every := p.cfg.sweepEvery
	if every <= 0 {
		every = 5 * time.Second
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-p.stopped:
			return
		case <-tick.C:
		}
		if p.sched.shed() {
			used, limit := p.sched.mem()
			p.log.Printf("browserd: memory was short; an idle browser was stopped (now %d of %d MiB)", used>>20, limit>>20)
		}
		for _, m := range p.stale() {
			m.Close()
		}
	}
}

// stale takes the bots out of the pool that have no browser, no chat
// and no call since forgetAfter.
func (p *Pool) stale() []*Manager {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []*Manager
	for bot, m := range p.bots {
		if l := m.load(); !l.running && l.contexts == 0 && time.Since(l.last) > forgetAfter {
			delete(p.bots, bot)
			out = append(out, m)
		}
	}
	return out
}
