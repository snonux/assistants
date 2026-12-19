package browser

import (
	"errors"
	"sort"
	"sync"
	"time"
)

// The limits the bots' browsers share. Memory is what is finite: every
// bot has a Chromium of its own, and the pod has one memory limit for
// all of them (docs/browserd.md has the measured figures). So there is
// a cap on live browsers, a cap on pages over all of them, and a watch
// on the container's memory that stops idle browsers before the kernel
// kills busy ones.
//
// Who gives way is always the one that was idle the longest, and only
// one that has been idle for a while (EvictIdle): a bot that used its
// browser a moment ago is in the middle of a task, and its model is
// about to call again. A browser with a call in flight or a
// confirmation the user has not answered is never stopped. When nobody
// can give way the newcomer is told to wait, in a sentence a model can
// act on.

var errBusyBots = errors.New("The browser is busy with other bots right now. Try again in a minute.")

// Why a chat lost its pages, as its next call is told.
const (
	whyOtherBots = "the browser was needed for other bots"
	whyMemory    = "the browser's memory was running short"
)

// load is what the limits look at in one bot's browser.
type load struct {
	running  bool      // a process runs or is being started
	contexts int       // live chat contexts; each has one page
	busy     bool      // a call is in flight, or the start is
	holding  bool      // a confirmation waits for the user's answer
	last     time.Time // the last call
}

// member is one bot's browser as the limits see it. Manager is the real
// one; the unit tests have their own, without a Chromium.
type member interface {
	load() load
	// reserve counts the member as running from now on: its start has
	// been admitted.
	reserve()
	// stopIfIdle stops the browser if it is still neither busy nor
	// holding and was idle for minIdle, and says whether it did.
	stopIfIdle(minIdle time.Duration, why string) bool
	// closeIdleChat closes the member's context that was idle the
	// longest, if one was idle for minIdle, and says whether it did.
	closeIdleChat(minIdle time.Duration, why string) bool
	// idlestChat is when that context was last used; false if none can
	// be closed.
	idlestChat() (time.Time, bool)
}

// sched applies the shared limits.
type sched struct {
	mu          sync.Mutex // one admission at a time
	maxBrowsers int
	maxPages    int
	evictIdle   time.Duration
	shedAt      float64 // the share of the memory limit above which idle browsers go
	// members lists the bots' browsers; mem reads the container's
	// memory in use and its limit (0: no limit known).
	members func() []member
	mem     func() (used, limit int64)
	now     func() time.Time
}

// tight reports whether the container's memory is near its limit.
func (s *sched) tight() bool {
	used, limit := s.mem()
	return limit > 0 && float64(used) > s.shedAt*float64(limit)
}

// admitBrowser makes room for self's Chromium and reserves its place:
// under the cap on browsers, and not into a container that is short of
// memory already. errBusyBots when nobody can give way.
func (s *sched) admitBrowser(self member) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	running := 0
	for _, o := range s.members() {
		if o != self && o.load().running {
			running++
		}
	}
	// The memory an idle browser held is free when stopIdlest returns
	// (its processes are gone), so one eviction answers either reason.
	if running >= s.maxBrowsers || (running > 0 && s.tight()) {
		if !s.stopIdlest(self, whyOtherBots) {
			return errBusyBots
		}
	}
	self.reserve()
	return nil
}

// stopIdlest stops the browser, other than self, that was idle the
// longest, among those that may be stopped at all.
func (s *sched) stopIdlest(self member, why string) bool {
	type cand struct {
		m    member
		last time.Time
	}
	var cands []cand
	for _, o := range s.members() {
		l := o.load()
		if o == self || !l.running || l.busy || l.holding || s.now().Sub(l.last) < s.evictIdle {
			continue
		}
		cands = append(cands, cand{o, l.last})
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].last.Before(cands[j].last) })
	for _, c := range cands {
		// It may have been called since it was looked at: the member
		// checks again, with its own lock held.
		if c.m.stopIfIdle(s.evictIdle, why) {
			return true
		}
	}
	return false
}

// pageRoomLocked makes room for one more page of self under the cap on
// pages over all browsers. A chat of the same bot gives way first,
// however briefly it was idle (the bot's own choice of what to work
// on); another bot's chat only after EvictIdle. s.mu is held.
func (s *sched) pageRoomLocked(self member) error {
	total := 0
	for _, o := range s.members() {
		total += o.load().contexts
	}
	if total < s.maxPages {
		return nil
	}
	if self.closeIdleChat(0, "the browser was needed for other chats") {
		return nil
	}
	var victim member
	var oldest time.Time
	for _, o := range s.members() {
		if at, ok := o.idlestChat(); ok && o != self && s.now().Sub(at) >= s.evictIdle && (victim == nil || at.Before(oldest)) {
			victim, oldest = o, at
		}
	}
	if victim != nil && victim.closeIdleChat(s.evictIdle, whyOtherBots) {
		return nil
	}
	return errBusyBots
}

// shed stops one idle browser when the container's memory is near its
// limit, and says whether it did. Called from the pool's sweep: the
// kernel's answer to a full cgroup is to kill a process of its choice,
// which may be the browser of the bot that is working.
func (s *sched) shed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tight() && s.stopIdlest(nil, whyMemory)
}
