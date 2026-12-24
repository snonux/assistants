package chats

import (
	"encoding/json"
	"log"
	"maps"
	"os"
	"strings"
	"sync"
	"time"

	"git.buetow.org/assistants/internal/pirpc"
)

// ackKeep is how long a delivered prompt id is remembered on disk. A
// client that queues messages while the server is away (the Android
// app does, for hours) resends with the same id: longer than any
// plausible retry, short enough that the file stays small.
const ackKeep = 14 * 24 * time.Hour

// AckLog remembers which prompts were delivered, across restarts and
// after a quiet chat was dropped from memory. Without it a client whose
// ack was lost (the server went down right after taking the message)
// would run the message a second time when it resends: the ids in
// Chat.acks live only as long as the chat object. pi's session file
// cannot carry the id, so it is kept here, on the config volume.
//
// It also knows which message of the session a prompt became (shown), so
// that the history can carry the senders' ids as the events do.
//
// Changes are made in memory, where they cost nothing to a caller that
// holds a chat's lock, and written by flush.
type AckLog struct {
	mu   sync.Mutex
	path string
	seen map[string]ackEntry // chat id + "/" + client id
	// saving is held while the file is written, so that an older state
	// never replaces a newer one. Taken before mu.
	saving sync.Mutex
}

type ackEntry struct {
	Disposition string    `json:"disposition"`
	At          time.Time `json:"at"`
	// Message is the timestamp pi gave the user message (milliseconds),
	// 0 until it has shown it.
	Message int64 `json:"message,omitempty"`
	// Nth tells apart the messages pi stamped with the same millisecond
	// (it does, with messages queued together): 0 is the first of them.
	Nth int `json:"nth,omitempty"`
	// Unread: taken, and pi has not shown it yet. A server that starts
	// with such an entry knows that the message was lost: the pi that
	// had it ended with the server before.
	Unread bool `json:"unread,omitempty"`
}

// OpenAckLog reads the log at path; a missing or broken file is an
// empty log (the worst case is one message run twice, as before).
func OpenAckLog(path string) *AckLog {
	l := &AckLog{path: path, seen: map[string]ackEntry{}}
	data, err := os.ReadFile(path)
	if err != nil {
		return l
	}
	if err := json.Unmarshal(data, &l.seen); err != nil {
		log.Printf("chats: ack log %s unreadable, starting empty: %v", path, err)
		l.seen = map[string]ackEntry{}
	}
	maps.DeleteFunc(l.seen, func(_ string, e ackEntry) bool { return e.Unread })
	return l
}

// seenBefore says how the prompt was taken, if it was.
func (l *AckLog) seenBefore(chatID, clientID string) (string, bool) {
	if l == nil {
		return "", false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.seen[chatID+"/"+clientID]
	if !ok || time.Since(e.At) > ackKeep {
		return "", false
	}
	if e.Disposition == "" {
		// Shown, and the server ended before it noted the answer: a
		// message that is in the chat was taken.
		return pirpc.Started, true
	}
	return e.Disposition, true
}

// record notes how a prompt was taken.
func (l *AckLog) record(chatID, clientID, disposition string) {
	l.change(chatID, clientID, func(e *ackEntry) {
		e.Disposition = disposition
		e.Unread = e.Message == 0 && (disposition == pirpc.Started || disposition == pirpc.Queued)
	})
}

// shown notes the message a prompt became. The answer to the prompt may
// not have been recorded yet.
func (l *AckLog) shown(chatID, clientID string, at Stamp) {
	l.change(chatID, clientID, func(e *ackEntry) { e.Message, e.Nth, e.Unread = at.Ms, at.Nth, false })
}

func (l *AckLog) change(chatID, clientID string, edit func(*ackEntry)) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	for k, e := range l.seen {
		if now.Sub(e.At) > ackKeep {
			delete(l.seen, k)
		}
	}
	e := l.seen[chatID+"/"+clientID]
	edit(&e)
	e.At = now
	l.seen[chatID+"/"+clientID] = e
}

// forget takes an id back: the prompt was taken and got lost.
func (l *AckLog) forget(chatID, clientID string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.seen, chatID+"/"+clientID)
}

// Stamp names a user message of a chat: pi's timestamp, and which of the
// user messages with that timestamp it is.
type Stamp struct {
	Ms  int64
	Nth int
}

// Next is the stamp of the user message with this timestamp that follows
// the message s.
func (s Stamp) Next(ms int64) Stamp {
	if ms == s.Ms {
		return Stamp{ms, s.Nth + 1}
	}
	return Stamp{ms, 0}
}

// senders maps the messages of a chat to the client ids they were sent
// with.
func (l *AckLog) senders(chatID string) map[Stamp]string {
	out := map[Stamp]string{}
	if l == nil {
		return out
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for k, e := range l.seen {
		if id, ok := strings.CutPrefix(k, chatID+"/"); ok && e.Message != 0 {
			out[Stamp{e.Message, e.Nth}] = id
		}
	}
	return out
}

// flush writes the log. A failed write is logged, not returned: the
// message was delivered either way.
func (l *AckLog) flush() {
	if l == nil {
		return
	}
	l.saving.Lock()
	defer l.saving.Unlock()
	l.mu.Lock()
	data, err := json.Marshal(l.seen)
	l.mu.Unlock()
	if err == nil {
		tmp := l.path + ".tmp"
		if err = os.WriteFile(tmp, data, 0o600); err == nil {
			err = os.Rename(tmp, l.path)
		}
	}
	if err != nil {
		log.Printf("chats: writing the ack log: %v", err)
	}
}
