package chats

import (
	"encoding/json"
	"log"
	"os"
	"sync"
	"time"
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
type AckLog struct {
	mu   sync.Mutex
	path string
	seen map[string]ackEntry // chat id + "/" + client id
}

type ackEntry struct {
	Disposition string    `json:"disposition"`
	At          time.Time `json:"at"`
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
	return e.Disposition, true
}

// record notes a delivered prompt and writes the log. A failed write is
// logged, not returned: the message was delivered either way.
func (l *AckLog) record(chatID, clientID, disposition string) {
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
	l.seen[chatID+"/"+clientID] = ackEntry{Disposition: disposition, At: now}
	data, err := json.Marshal(l.seen)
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
