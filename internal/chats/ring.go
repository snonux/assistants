package chats

import (
	"encoding/json"
	"slices"

	"git.buetow.org/assistants/internal/sessions"
)

// The ring holds the events of the run in flight, for clients that join
// or reconnect while it goes on. The history a client gets with them ends
// where the run began, so what is missing here is missing on its screen.

// maxRing and maxRingBytes bound the replay of a run. pi decides when a
// run ends, and pi runs in the agent container: without a bound a run
// that never settles would grow the server until it is killed. Events are
// small (a token or two each), so the bytes are the bound that counts.
const (
	maxRing      = 1 << 16
	maxRingBytes = 16 << 20
)

// messageOf is the message an event carries.
func messageOf(data json.RawMessage) json.RawMessage {
	var ev struct {
		Message json.RawMessage `json:"message"`
	}
	_ = json.Unmarshal(data, &ev)
	return ev.Message
}

// foldRingLocked drops the pieces of a message, or of a tool's output,
// that has just ended: the event of its end carries the whole. Without
// this a long answer pushed the start of its own run out of the ring, and
// a second device opened in the middle of it showed half a conversation.
// The numbers of the others stay, so a client that saw some of the pieces
// resumes all the same and has its half message replaced by the whole.
func (c *Chat) foldRingLocked(ended string) {
	piece := map[string]string{"message_end": "message_update", "tool_execution_end": "tool_execution_update"}[ended]
	if piece == "" {
		return
	}
	c.ring = slices.DeleteFunc(c.ring, func(ev Event) bool {
		if ev.kind != piece {
			return false
		}
		c.ringBytes -= len(ev.Data)
		return true
	})
}

// trimRingLocked drops the oldest events over the bound. A client that
// reconnects from before them no longer resumes; Subscribe sees that
// the ring starts after its position and sends it the history instead,
// with as many of the run's messages as are counted here.
func (c *Chat) trimRingLocked() {
	n := 0
	for len(c.ring)-n > maxRing || (c.ringBytes > maxRingBytes && len(c.ring)-n > 1) {
		c.ringBytes -= len(c.ring[n].Data)
		if c.ring[n].kind == "message_end" && isEntry(sessions.Role(messageOf(c.ring[n].Data))) {
			c.trimmed++
		}
		n++
	}
	if n > 0 {
		c.ring = append([]Event(nil), c.ring[n:]...)
	}
}

// isEntry reports whether pi keeps a message of this role as a "message"
// entry of the session, and the history shows it.
func isEntry(role string) bool {
	return role == "user" || role == "assistant" || role == "toolResult"
}
