package chats

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"time"
)

// Pending prompts still belong to their live process. Only confirmed
// delivery can safely suppress a retry on the other server.
func (l *AckLog) Replicate(old, next []byte) ([]byte, error) {
	l.saving.Lock()
	defer l.saving.Unlock()
	l.mu.Lock()
	defer l.mu.Unlock()
	sent := maps.Clone(l.seen)
	maps.DeleteFunc(sent, func(_ string, e ackEntry) bool { return e.Unread || time.Since(e.At) > ackKeep })
	data, err := json.Marshal(sent)
	if err != nil || next == nil {
		return data, err
	}
	var received map[string]ackEntry
	if !bytes.Equal(data, old) || json.Unmarshal(next, &received) != nil || received == nil {
		return nil, errors.New("invalid or stale receipts")
	}
	for k, e := range l.seen {
		if e.Unread {
			received[k] = e
		}
	}
	raw, err := json.Marshal(received)
	if err != nil {
		return nil, err
	}
	if err = os.WriteFile(l.path+".tmp", raw, 0600); err != nil {
		return nil, err
	}
	if err = os.Rename(l.path+".tmp", l.path); err != nil {
		return nil, err
	}
	l.seen = received
	return next, nil
}

func MergeAcks(x, y []byte) ([]byte, error) {
	var a, b map[string]ackEntry
	if json.Unmarshal(x, &a) != nil || json.Unmarshal(y, &b) != nil || a == nil {
		return nil, errors.New("invalid receipts")
	}
	for k, e := range b {
		prev := a[k]
		if e.At.After(prev.At) || prev.Message == 0 && e.Message != 0 {
			a[k] = e
		}
	}
	return json.Marshal(a)
}
