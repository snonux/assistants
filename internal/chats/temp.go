package chats

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/sessions"
)

// A temporary chat is a chat that is not kept. It is an ordinary pi
// session in every other way, which is the point of how it is built:
// pi writes its session file as always, only into a directory of the
// chat's own on a memory-only volume (the runner's scratch) instead of
// the bot's sessions directory. History, a reload, a second device, an
// evicted or crashed process that starts again: all of that reads the
// file and works as for any chat. What makes the chat temporary is that
// this manager is the only one who knows it. It is in no list, because
// lists are read from the sessions directories; it ends when it is
// deleted, when nothing was said in it for Temp.TTL, or with the server,
// whose memory is the only place its id is written down; and when it
// ends, its directory is removed.

// Temp is what the manager needs to keep temporary chats. A manager
// without one makes none.
type Temp struct {
	// Sessions reads the scratch volume (sessions.NewScratchStore).
	Sessions *sessions.Store
	// Attach resolves the attachments of one chat, from its scratch.
	Attach func(chatID string) Attach
	// Begin is told of a new chat before anything is stored for it;
	// Remove deletes everything stored for a chat that has ended.
	Begin  func(chatID string)
	Remove func(chatID string) error
	// BeginFor, when set, is told the chat's bot as well: the runner
	// makes the chat's scratch directory as that bot's Linux user, so
	// that no other bot can read the chat while it lives.
	BeginFor func(botID, chatID string)
	// TTL is how long a chat lives after the last thing said in it.
	TTL time.Duration
	// Max is how many may live at once: each holds its files in memory.
	Max int
	// Off says why no temporary chat can be made right now ("" when
	// one can), in a sentence for the person. Nil means never off.
	Off func() string
}

var (
	// ErrTempLimit is returned when Temp.Max temporary chats live.
	ErrTempLimit = errors.New("too many temporary chats")
	// ErrTempEnded is what a temporary chat that is over answers. It is
	// a not-found error to everything that asks for the chat again.
	ErrTempEnded = fmt.Errorf("this temporary chat has ended: %w", sessions.ErrNotFound)
	// ErrTemporary refuses what would make a kept copy of a temporary
	// chat: a branch.
	ErrTemporary = errors.New("a temporary chat cannot be branched")
)

// TempOffError says why the server makes no temporary chats.
type TempOffError struct{ Reason string }

func (e *TempOffError) Error() string { return e.Reason }

// TempOff returns why no temporary chat can be made now, "" when one
// can.
func (m *Manager) TempOff() string {
	switch {
	case m.Temp == nil:
		return "This server has no scratch space for temporary chats."
	case m.Temp.Off != nil:
		return m.Temp.Off()
	}
	return ""
}

// CreateTemp makes a temporary chat of a bot.
func (m *Manager) CreateTemp(botID string) (*Chat, error) {
	return m.createTemp(botID, false)
}

func (m *Manager) createTemp(botID string, group bool) (*Chat, error) {
	if _, err := m.bots.Get(botID); err != nil {
		return nil, err
	}
	if reason := m.TempOff(); reason != "" {
		return nil, &TempOffError{reason}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	live := 0
	for _, c := range m.chats {
		if c.Temp {
			live++
		}
	}
	if live >= m.Temp.Max {
		return nil, ErrTempLimit
	}
	c := m.newChatLocked(botID, bots.NewID(), true)
	c.Temp, c.active = true, time.Now()
	c.group, c.unattended = group, group
	// Not titled after its first message, as other chats are: its name
	// is shown where the conversation is not (the list of the open
	// temporary chats, an app bar), and a title made from what was said
	// would carry the conversation there. It is TempName until renamed.
	c.named = true
	m.Temp.Begin(c.ID)
	if m.Temp.BeginFor != nil {
		m.Temp.BeginFor(botID, c.ID)
	}
	return c, nil
}

// TempName is what a temporary chat is called until the person renames
// it.
const TempName = "Temporary chat"

// TempInfo is one open temporary chat as the list of them shows it:
// nothing of what was said in it.
type TempInfo struct {
	BotID, ID, Name  string
	Created, Expires time.Time
	Running          bool
}

// Temps lists the temporary chats that live, oldest first. One whose
// bot is gone is ended on the way and left out: nobody could open it,
// and it would count against the limit until its time is up.
func (m *Manager) Temps() []TempInfo {
	list := []TempInfo{}
	for _, c := range m.snapshot() {
		if !c.Temp || c.group {
			continue
		}
		if _, err := m.bots.Get(c.BotID); err != nil {
			go m.end(c.ID, "deleted")
			continue
		}
		c.mu.Lock()
		info := TempInfo{BotID: c.BotID, ID: c.ID, Name: c.name, Created: c.created, Expires: c.expiresLocked(), Running: c.running}
		c.mu.Unlock()
		if info.Name == "" {
			info.Name = TempName
		}
		list = append(list, info)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Created.Before(list[j].Created) })
	return list
}

// EndTemps ends every temporary chat that lives, as a delete of each
// would, and returns how many: the way out for a person whose client
// lost the ids (a tab that crashed, an app that was killed) and who is
// held by the limit.
func (m *Manager) EndTemps() int {
	n := 0
	for _, c := range m.snapshot() {
		if c.Temp && !c.group {
			m.end(c.ID, "deleted")
			n++
		}
	}
	return n
}

// Temporary returns the live temporary chat with this id, nil when the
// id is not one (an ordinary chat, an unknown one, one that has ended).
func (m *Manager) Temporary(botID, chatID string) *Chat {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c := m.chats[chatID]; c != nil && c.Temp && !c.group && c.BotID == botID {
		return c
	}
	return nil
}

// TemporaryByID is Temporary for a caller that knows no bot (an
// upload).
func (m *Manager) TemporaryByID(chatID string) *Chat {
	if m == nil {
		return nil // a server without chats (a test of the read marks)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if c := m.chats[chatID]; c != nil && c.Temp && !c.group {
		return c
	}
	return nil
}

// maxEnded is how many ids of ended temporary chats are remembered, so
// that a client that comes back to one is told what happened instead of
// "not found". Ids only, and only in memory: nothing of the chats.
const maxEnded = 64

func (m *Manager) noteEndedLocked(chatID string) {
	m.ended = append(m.ended, chatID)
	if len(m.ended) > maxEnded {
		m.ended = m.ended[len(m.ended)-maxEnded:]
	}
}

// Ended reports whether the id is a temporary chat that is over.
func (m *Manager) Ended(chatID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range m.ended {
		if id == chatID {
			return true
		}
	}
	return false
}

// Expires is when the chat ends unless something is said in it before.
// A chat that is answering does not end: its time counts from now.
func (c *Chat) Expires() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.expiresLocked()
}

func (c *Chat) expiresLocked() time.Time {
	from := c.active
	if c.running {
		from = time.Now()
	}
	return from.Add(c.m.Temp.TTL)
}

// Touch counts as something said in the chat: a file was attached.
func (c *Chat) Touch() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.touchLocked()
}

// touchLocked moves a temporary chat's end and tells its clients. It is
// called for what the person does in the chat (a message, an answer, a
// switch of the model) and not for looking at it: a client that polls,
// or an open tab, must not keep the chat alive for ever.
func (c *Chat) touchLocked() {
	if !c.Temp {
		return
	}
	c.active = time.Now()
	c.noteLocked(false, "expires", map[string]any{"expires": c.expiresLocked()})
}

// noteAnswerLocked remembers that an assistant message was written: pi
// has made the chat's session file by then. A chat whose file is gone
// after that has lost its scratch (see spawnFor).
func (c *Chat) noteAnswerLocked(typ string, data json.RawMessage) {
	if !c.Temp || c.answered || typ != "message_end" {
		return
	}
	var m struct {
		Message json.RawMessage `json:"message"`
	}
	_ = json.Unmarshal(data, &m)
	c.answered = sessions.Role(m.Message) == "assistant"
}

// SweepTemp ends the temporary chats in which nothing was said for the
// TTL. Run it often: it is what the promised end rests on.
func (m *Manager) SweepTemp() {
	if m.Temp == nil {
		return
	}
	for _, c := range m.snapshot() {
		if !c.Temp {
			continue
		}
		c.mu.Lock()
		due := !c.running && !c.compacting && c.starting == nil && time.Since(c.active) > m.Temp.TTL
		if due {
			c.gone = true // from here on no prompt starts in it
		}
		c.mu.Unlock()
		if due {
			m.end(c.ID, "expired")
		}
	}
}

// endMessage is the sentence a client shows for a temporary chat that
// ended, by the reason of its `closed` notice.
func (m *Manager) endMessage(reason string) string {
	switch reason {
	case "expired":
		return "This temporary chat has ended: nothing was said in it for " + span(m.Temp.TTL) + "."
	case "lost":
		return "This temporary chat has ended: its scratch space was lost."
	}
	return "This temporary chat has ended."
}

// span words a duration: "60 minutes", "1 minute", "30 seconds".
func span(d time.Duration) string {
	n, unit := int(d.Round(time.Minute)/time.Minute), "minute"
	if d < time.Minute {
		n, unit = int(d.Round(time.Second)/time.Second), "second"
	}
	if n != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s", n, unit)
}

// removeTemp deletes what was stored for a temporary chat. A failure is
// logged: the chat is over either way, and the scratch is emptied whole
// when the server or the runner next starts.
func (m *Manager) removeTemp(chatID string) {
	if err := m.Temp.Remove(chatID); err != nil {
		log.Printf("chats: removing the scratch of temporary chat %s: %v", chatID, err)
	}
}

// goneErr is what a chat that is over answers a late caller.
func (c *Chat) goneErr() error {
	if c.Temp {
		return ErrTempEnded
	}
	return errGone
}

// ReadTemp returns a temporary chat with its settled history, from its
// file in the scratch. Before the first answer there is no file: that
// is an empty chat, not an error.
func (m *Manager) ReadTemp(c *Chat) (*sessions.Session, error) {
	sess, err := m.Temp.Sessions.Read(c.BotID, c.ID)
	if errors.Is(err, sessions.ErrNotFound) {
		c.mu.Lock()
		defer c.mu.Unlock()
		return &sessions.Session{Info: sessions.Info{ID: c.ID, Name: TempName, Created: c.created, Modified: c.created},
			Entries: []sessions.Entry{}}, nil
	}
	if err == nil && sess.Name == "" {
		sess.Name = TempName // never titled after its first message; see CreateTemp
	}
	return sess, err
}
