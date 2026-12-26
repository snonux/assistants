// Package chats keeps the live chats: the pi processes, the clients
// attached to them and the events of the run in flight. Everything that
// has settled is read from pi's session files instead (package
// sessions), so this package holds no history.
package chats

import (
	"context"
	"errors"
	"io"
	"log"
	"path"
	"slices"
	"sort"
	"sync"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/journal"
	"git.buetow.org/assistants/internal/pirpc"
	"git.buetow.org/assistants/internal/runner"
	"git.buetow.org/assistants/internal/sessions"
)

// Proc is a running pi: commands are written to it, its output is read
// from it. Close ends its stdin, which asks pi to exit in order; Kill
// drops the connection.
type Proc interface {
	io.Reader
	io.Writer
	Close() error
	Kill() error
}

// Spawner starts pi processes; the runner client in production.
type Spawner interface {
	Spawn(*runner.Spawn) (Proc, error)
}

// RunnerSpawner adapts the runner client.
type RunnerSpawner struct{ Client *runner.Client }

// Spawn starts pi through the runner.
func (r RunnerSpawner) Spawn(sp *runner.Spawn) (Proc, error) { return r.Client.Spawn(sp) }

// Attach turns a prompt's attachment ids into what pi gets: text that
// names the files, and images to pass inline. vision says whether the
// chat's model takes images; a text-only model is told that it got none.
type Attach func(text string, ids []string, vision bool) (string, []pirpc.Image, error)

// Manager owns the chats.
type Manager struct {
	Journal *journal.Journal
	// Acks, when set, keeps delivered prompt ids on disk (see AckLog).
	Acks *AckLog

	spawner  Spawner
	bots     *bots.Store
	sessions *sessions.Store
	attach   Attach
	// MaxProcs is how many pi processes may idle at once. pi is a node
	// process of a few hundred MB; a handful is what a small pod affords.
	MaxProcs int
	// IdleAfter is when an unwatched, idle process is stopped.
	IdleAfter time.Duration
	// Vision reports whether a model ("provider/id") takes images. Nil
	// means every model does.
	Vision func(model string) bool
	// Images says that the server can make pictures: bots whose profile
	// allows it then get the generate_image tool.
	Images bool
	// ResearchSources is the source cap of a /deepresearch run, passed
	// to the extension; 0 is its default.
	ResearchSources int
	// Browser says that the server has a headless browser: bots whose
	// profile allows it then get the `browser` tool (see tools.go).
	Browser bool
	// OnEnd, when set, hears the id of every chat that ended for good
	// (deleted, a temporary chat over, its bot deleted), live or not:
	// what the server keeps for a chat elsewhere ends with it.
	OnEnd func(chatID string)
	// OnChange, when set, hears the bot of a chat that looks different in
	// the lists now: a run began or ended, or the chat got its name. It is
	// called with the chat locked: it must not block or call back.
	OnChange func(botID string)
	// Temp is set where temporary chats can be kept (see temp.go).
	Temp *Temp
	// AttachFor, when set, resolves a chat's attachments for its bot
	// instead of attach: every bot is a Linux user of its own and is
	// given its own copy of what was attached (uploads.Store.AttachFor).
	AttachFor func(botID string) Attach

	mu    sync.Mutex
	chats map[string]*Chat // by chat id
	// tickets maps the ticket of a chat's running pi to the chat.
	tickets map[string]*Chat
	ended   []string // ids of temporary chats that are over, newest last
}

// NewManager wires a manager. attach may be nil when there are no uploads.
func NewManager(sp Spawner, b *bots.Store, s *sessions.Store, attach Attach) *Manager {
	if attach == nil {
		attach = func(text string, _ []string, _ bool) (string, []pirpc.Image, error) { return text, nil, nil }
	}
	return &Manager{spawner: sp, bots: b, sessions: s, attach: attach, MaxProcs: 5, IdleAfter: 15 * time.Minute, chats: map[string]*Chat{}}
}

// Create makes a new chat of a bot. pi writes the session file with the
// first answer, so until then the chat exists only here.
func (m *Manager) Create(botID string) (*Chat, error) {
	return m.create(botID, nil)
}

func (m *Manager) create(botID string, init func(*Chat)) (*Chat, error) {
	if _, err := m.bots.Get(botID); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.newChatLocked(botID, bots.NewID(), true)
	// No caller can open the chat before its spawn fields are set.
	if init != nil {
		init(c)
	}
	return c, nil
}

// Open returns a chat that already exists, live or on disk.
func (m *Manager) Open(botID, chatID string) (*Chat, error) {
	m.mu.Lock()
	c := m.chats[chatID]
	if c != nil {
		// Touched under the manager's lock, so that Sweep cannot forget
		// the chat between this call and the caller's use of it.
		c.mu.Lock()
		c.lastUsed = time.Now()
		c.mu.Unlock()
	}
	m.mu.Unlock()
	if c != nil {
		if c.BotID != botID || c.group {
			return nil, sessions.ErrNotFound
		}
		return c, nil
	}
	if m.Ended(chatID) {
		return nil, ErrTempEnded
	}
	if _, err := m.sessions.Find(botID, chatID); err != nil {
		return nil, err
	}
	return m.get(botID, chatID, false), nil
}

func (m *Manager) get(botID, chatID string, fresh bool) *Chat {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.newChatLocked(botID, chatID, fresh)
}

// newChatLocked returns the chat with this id, making it when the map
// has none.
func (m *Manager) newChatLocked(botID, chatID string, fresh bool) *Chat {
	if c := m.chats[chatID]; c != nil {
		return c
	}
	c := &Chat{BotID: botID, ID: chatID, m: m, subs: map[*Sub]struct{}{}, dialogs: map[string]bool{},
		lastUsed: time.Now(), created: time.Now(), named: !fresh, prompted: !fresh, epoch: bots.NewID()[:8]}
	m.chats[chatID] = c
	return c
}

// spawnFor builds the pi invocation of a chat from its bot's profile as
// it is now. Called without the chat's lock (see Chat.ensure); it reads
// only what never changes of the chat.
func (m *Manager) spawnFor(c *Chat) (*runner.Spawn, error) {
	bot, err := m.bots.Get(c.BotID)
	if err != nil {
		return nil, err
	}
	m.evict(c)
	if c.group {
		return &runner.Spawn{Bot: bot.ID, Model: bot.Model, Thinking: bot.Thinking, Temp: true, Group: true, SessionID: c.ID}, nil
	}
	sp := m.profileSpawn(bot)
	// Every chat's pi gets a ticket: the browser's calls carry it, and
	// so do the calls of the bots skill, through which a bot reads
	// another bot's notes (the bots are Linux users of their own and
	// cannot open each other's files).
	sp.Ticket = m.ticketFor(c)
	if c.Temp {
		// The runner keeps the file under the chat's id in its scratch.
		sp.Temp, sp.SessionID = true, c.ID
	}
	store := m.storeOf(c)
	file, err := store.Find(c.BotID, c.ID)
	if err != nil && !errors.Is(err, sessions.ErrNotFound) {
		// There may well be a file. A pi started without it would answer
		// as if nothing had been said, and write a second one.
		return nil, err
	}
	if err != nil {
		if c.Temp && c.hasAnswer() {
			// It had a file. The scratch was emptied under it (the agent
			// container started anew): starting pi now would give a chat
			// that has silently forgotten everything.
			go m.end(c.ID, "lost")
			return nil, ErrTempEnded
		}
		sp.SessionID = c.ID // no file yet: a chat without an answer so far
		if c.presetModel != "" {
			sp.Model = c.presetModel // set when the chat was made, never changed
		}
		if c.presetThinking != "" {
			sp.Thinking = c.presetThinking // "off" is a level, not the bot's
		}
		return sp, nil
	}
	sp.SessionFile = path.Base(file)
	// An existing chat keeps the model and the thinking level it was last
	// using; the profile's are for new chats. Every client shows the
	// chat's own, so a pi that is started again must not go back.
	last := lastInfo(store, c)
	if validModel(last.Model) {
		sp.Model = last.Model
	}
	if slices.Contains(ThinkingLevels, last.Thinking) {
		sp.Thinking = last.Thinking
	}
	return sp, nil
}

// storeOf is where a chat's session file is read from: the bots' home,
// or the scratch for a temporary chat.
func (m *Manager) storeOf(c *Chat) *sessions.Store {
	if c.Temp {
		return m.Temp.Sessions
	}
	return m.sessions
}

// lastInfo is what a chat's session file says the chat was using last.
// The list is cached per file; the scratch has no list (and no cache:
// nothing of a temporary chat is kept in memory), so a temporary chat's
// file is read.
func lastInfo(store *sessions.Store, c *Chat) sessions.Info {
	if c.Temp {
		if sess, err := store.Read(c.BotID, c.ID); err == nil {
			return sess.Info
		}
		return sessions.Info{}
	}
	infos, _ := store.List(c.BotID)
	for _, in := range infos {
		if in.ID == c.ID {
			return in
		}
	}
	return sessions.Info{}
}

// profileSpawn is the part of a pi invocation that comes from the bot's
// profile and the server's configuration.
func (m *Manager) profileSpawn(bot *bots.Bot) *runner.Spawn {
	browser := bot.Browser && m.Browser
	vault := browser && len(bot.Vault) > 0
	return &runner.Spawn{Bot: bot.ID, Model: bot.Model, Thinking: bot.Thinking,
		ExcludeTools: bot.DisabledTools, Skills: toolSkills(bot.Skills, browser, vault), Web: bot.Web,
		Images: bot.Images && m.Images, ResearchSources: m.ResearchSources,
		Browser: browser, Vault: vault}
}

// validModel reports whether a session names a model ("/" is what a
// file without a model change reads as).
func validModel(model string) bool { return model != "" && model != "/" }

// evict stops the least recently used idle processes so that the new
// one fits. A chat with a run in flight is never stopped, even if that
// leaves more than MaxProcs running.
func (m *Manager) evict(starting *Chat) {
	// TryLock, never Lock: two chats starting at once must not wait for
	// each other. A chat that is busy right now is not a candidate anyway.
	type candidate struct {
		chat *Chat
		used time.Time // read under the chat's lock; sorting must not touch the chat again
	}
	var idle []candidate
	procs := 0
	for _, c := range m.snapshot() {
		if c == starting || !c.mu.TryLock() {
			continue
		}
		if c.proc != nil {
			procs++
			if !c.inUseLocked() {
				idle = append(idle, candidate{c, c.lastUsed})
			}
		}
		c.mu.Unlock()
	}
	sort.Slice(idle, func(i, j int) bool { return idle[i].used.Before(idle[j].used) })
	for _, cand := range idle {
		c := cand.chat
		if procs < m.MaxProcs {
			return
		}
		if !c.mu.TryLock() {
			continue
		}
		if !c.inUseLocked() && c.proc != nil {
			c.stopLocked()
			procs--
		}
		c.mu.Unlock()
	}
}

// inUseLocked reports work that stopping pi would cut off: a run, a
// compaction, a command of the user or a prompt on its way.
func (c *Chat) inUseLocked() bool {
	return c.running || c.compacting || c.shell || c.deliveringLocked()
}

// releasedLocked is called when a compaction or a command is over. A
// profile that was edited meanwhile takes effect now.
func (c *Chat) releasedLocked() {
	c.lastUsed = time.Now()
	if c.stale && !c.inUseLocked() {
		c.stopLocked()
	}
}

// Invalidate makes a bot's chats pick up an edited profile: idle
// processes stop now and start again on their next use, and one with a
// run, a compaction or a user's command in flight stops when that is over.
func (m *Manager) Invalidate(botID string) {
	for _, c := range m.snapshot() {
		if c.BotID != botID {
			continue
		}
		c.mu.Lock()
		if c.inUseLocked() {
			c.stale = true
		} else {
			c.stopLocked()
		}
		c.mu.Unlock()
	}
}

func (m *Manager) snapshot() []*Chat {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := make([]*Chat, 0, len(m.chats))
	for _, c := range m.chats {
		list = append(list, c)
	}
	return list
}

// closeWait is how long a delete waits for pi to be gone. The runner
// kills a pi that has not left 20 s after its input closed.
var closeWait = 25 * time.Second

// Close ends a chat for good (it was deleted): pi stops and clients are
// detached. It returns when pi has exited (or closeWait is over): the
// caller moves the chat's files to the trash next, and a pi that is
// still shutting down would write its session file again, into a
// directory it re-creates where the deleted one was. A temporary chat
// has no trash: what was stored for it is removed here.
func (m *Manager) Close(chatID string) { m.end(chatID, "deleted") }

// end is Close with the reason the chat's clients are given: "deleted",
// or for a temporary chat also "expired" and "lost".
func (m *Manager) end(chatID, reason string) {
	m.mu.Lock()
	c := m.chats[chatID]
	delete(m.chats, chatID)
	m.dropTicketLocked(c)
	if c != nil && c.Temp {
		m.noteEndedLocked(chatID)
	}
	m.mu.Unlock()
	if m.OnEnd != nil {
		// Also for a chat that is not live here: its browser context
		// may outlive its pi by the daemon's idle time.
		m.OnEnd(chatID)
	}
	if c == nil {
		return
	}
	message := ""
	if c.Temp {
		message = m.endMessage(reason)
	}
	if rpc := c.detach(reason, message); rpc != nil {
		select {
		case <-rpc.Done():
		case <-time.After(closeWait):
			log.Printf("chats: pi of deleted chat %s did not exit in %s", chatID, closeWait)
		}
	}
	if c.Temp {
		m.removeTemp(chatID) // after pi: it would write its file again
		// And once more: a pi that was stopped a moment before the end
		// (idle, or a profile edit) is not waited for above, and may
		// still be writing on its way out.
		time.AfterFunc(closeWait+5*time.Second, func() { m.removeTemp(chatID) })
	}
}

// detach marks the chat as gone, stops its pi and lets its clients go,
// with the reason and, for a temporary chat, a sentence to show. It
// returns the pi that is on its way out, if there was one.
func (c *Chat) detach(reason, message string) *pirpc.Client {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gone = true // a start in progress, or a handler that still holds the chat, must not bring pi back
	rpc := c.rpc
	if rpc != nil && c.running {
		// A run in flight would keep pi busy until the runner kills
		// it; asked to stop, it leaves at once. Not waited for.
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = rpc.Abort(ctx)
		}()
	}
	if c.running {
		// Whoever waits for the run without being a client (a scheduled
		// task) would wait for its time limit: no event ends it any more.
		c.running, c.died = false, errGone.Error()
		c.runOverLocked()
	}
	c.stopLocked()
	for sub := range c.subs {
		delete(c.subs, sub)
		sub.Reason, sub.Message = reason, message
		close(sub.C)
	}
	return rpc
}

// CloseBot ends all live chats of a bot that is being deleted.
func (m *Manager) CloseBot(botID string) {
	for _, c := range m.snapshot() {
		if c.BotID == botID {
			m.Close(c.ID)
		}
	}
}

// Pending lists a bot's chats that have no session file yet, so that a
// chat shows up in the list from its first message on. A chat nobody
// has written in is a draft and is left out: opening "new chat" must
// not litter the list.
func (m *Manager) Pending(botID string, onDisk []sessions.Info) []sessions.Info {
	have := map[string]bool{}
	for _, in := range onDisk {
		have[in.ID] = true
	}
	var out []sessions.Info
	for _, c := range m.snapshot() {
		// A temporary chat is in no list, with or without a message.
		if c.BotID != botID || have[c.ID] || c.Temp {
			continue
		}
		c.mu.Lock()
		if c.prompted {
			out = append(out, sessions.Info{ID: c.ID, Name: c.name, Created: c.created, Modified: c.lastUsed, Model: c.model})
		}
		c.mu.Unlock()
	}
	return out
}

// Live is the state of a chat that only the manager knows.
type Live struct {
	Running    bool
	RunStarted time.Time
}

// Live returns the chats of a bot that have a run in flight, by chat id.
func (m *Manager) Live(botID string) map[string]Live {
	out := map[string]Live{}
	for _, c := range m.snapshot() {
		if c.BotID != botID {
			continue
		}
		c.mu.Lock()
		if c.running {
			out[c.ID] = Live{Running: true, RunStarted: c.runStart}
		}
		c.mu.Unlock()
	}
	return out
}

// Sweep stops processes nobody has used or watched for IdleAfter and
// forgets chats that have neither a process nor a client. Run it
// periodically.
func (m *Manager) Sweep() {
	for _, c := range m.snapshot() {
		c.mu.Lock()
		quiet := c.quietLocked(m.IdleAfter)
		if quiet && c.proc != nil {
			c.stopLocked()
		}
		c.mu.Unlock()
		if quiet {
			m.forget(c)
		}
	}
}

// quietLocked reports whether nobody has used or watched the chat for
// the given time.
func (c *Chat) quietLocked(idle time.Duration) bool {
	return !c.inUseLocked() && c.starting == nil && len(c.subs) == 0 && time.Since(c.lastUsed) > idle
}

// forget drops a quiet chat without a process from the map. Checked
// again under both locks (the manager's first, as in Open): a client
// that opened the chat in between has touched it, and it stays. Else
// that client would hold a Chat the map no longer knows, and the next
// one would get a second Chat for the same session. A temporary chat is
// never forgotten: the map is the only place it is known, and its idle
// process is stopped like any other and started again from its file.
func (m *Manager) forget(c *Chat) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.Temp && c.proc == nil && c.quietLocked(m.IdleAfter) && m.chats[c.ID] == c {
		delete(m.chats, c.ID)
		m.dropTicketLocked(c)
	}
}

// Shutdown stops every process; called when the server exits.
func (m *Manager) Shutdown() {
	for _, c := range m.snapshot() {
		c.mu.Lock()
		c.stopLocked()
		c.mu.Unlock()
	}
}

// ErrBusy reports whether err means the chat has a run in flight.
func ErrBusy(err error) bool { return errors.Is(err, errBusy) }

// ErrInvalid reports whether err means the request itself was wrong.
func ErrInvalid(err error) bool { return errors.Is(err, errInvalid) }

// ErrStopped reports whether err means the user pressed stop before
// the prompt reached the assistant.
func ErrStopped(err error) bool { return errors.Is(err, errStopped) }

func (m *Manager) vision(model string) bool { return m.Vision == nil || m.Vision(model) }
