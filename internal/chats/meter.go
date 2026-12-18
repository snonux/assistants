package chats

import (
	"encoding/json"
	"time"

	"github.com/snonux/assistants/internal/pirpc"
	"github.com/snonux/assistants/internal/sessions"
)

// meter times one request to the model from pi's events, as the server
// sees them arrive: the clients get the same figures whichever of them
// watched, and none has to trust its own connection's delays.
//
//   - The request starts with the last thing that happened before the
//     assistant's message_start: the run or the turn began, the user's
//     message or a tool's result was complete. pi announces the message
//     only when the provider's stream opens, which is too late.
//   - The first token is the first delta of text, thinking or a tool
//     call.
//   - The end is the assistant's message_end.
type meter struct {
	boundary time.Time // the newest event that can start a request
	start    time.Time // the request in flight; zero when none
	first    time.Time // its first token; zero while none came
}

// observe takes one record at the time it arrived. For the message_end
// of an assistant message it returns what was measured and true.
func (m *meter) observe(rec *pirpc.Record, now time.Time) (sessions.Timing, bool) {
	switch rec.Type {
	case "agent_start", "turn_start", "tool_execution_end":
		m.boundary = now
	case "message_start":
		if messageRole(rec.Raw) == "assistant" {
			m.start, m.first = m.boundary, time.Time{}
			if m.start.IsZero() {
				m.start = now
			}
		}
	case "message_update":
		// Only until the first token: after it, the deltas (one per
		// token) are not looked into.
		if !m.start.IsZero() && m.first.IsZero() && isToken(rec.Raw) {
			m.first = now
		}
	case "message_end":
		if messageRole(rec.Raw) != "assistant" {
			m.boundary = now
			return sessions.Timing{}, false
		}
		return m.end(now), true
	}
	return sessions.Timing{}, false
}

// end closes the request in flight. A message_end without its start (pi
// was attached to mid-message) has no times.
func (m *meter) end(now time.Time) sessions.Timing {
	var t sessions.Timing
	if !m.start.IsZero() {
		t.Duration = now.Sub(m.start)
		if !m.first.IsZero() {
			t.TTFT = m.first.Sub(m.start)
		}
	}
	m.start, m.first, m.boundary = time.Time{}, time.Time{}, now
	return t
}

func messageRole(event json.RawMessage) string {
	var ev struct {
		Message json.RawMessage `json:"message"`
	}
	_ = json.Unmarshal(event, &ev)
	return sessions.Role(ev.Message)
}

// isToken reports whether a message_update brought generated content.
func isToken(event json.RawMessage) bool {
	var ev struct {
		AME struct {
			Type string `json:"type"`
		} `json:"assistantMessageEvent"`
	}
	_ = json.Unmarshal(event, &ev)
	switch ev.AME.Type {
	case "text_delta", "thinking_delta", "toolcall_delta":
		return true
	}
	return false
}
