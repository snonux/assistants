package chats

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/snonux/assistants/internal/pirpc"
	"github.com/snonux/assistants/internal/sessions"
)

// script feeds records to a meter at fixed times (ms from a start) and
// returns the timings it reported, one per assistant message.
func script(t *testing.T, steps ...[2]any) []sessions.Timing {
	t.Helper()
	var m meter
	var out []sessions.Timing
	base := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	for _, s := range steps {
		raw := json.RawMessage(s[1].(string))
		var head struct{ Type string }
		if err := json.Unmarshal(raw, &head); err != nil {
			t.Fatal(err)
		}
		at := base.Add(time.Duration(s[0].(int)) * time.Millisecond)
		if timing, done := m.observe(&pirpc.Record{Type: head.Type, Raw: raw}, at); done {
			out = append(out, timing)
		}
	}
	return out
}

const (
	userEnd  = `{"type":"message_end","message":{"role":"user"}}`
	asstBeg  = `{"type":"message_start","message":{"role":"assistant"}}`
	asstEnd  = `{"type":"message_end","message":{"role":"assistant"}}`
	textTok  = `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"x"}}`
	thinkTok = `{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","delta":"x"}}`
	textBeg  = `{"type":"message_update","assistantMessageEvent":{"type":"text_start"}}`
)

func TestMeterTimesEachRequestOfARun(t *testing.T) {
	got := script(t,
		[2]any{0, `{"type":"agent_start"}`},
		[2]any{5, `{"type":"turn_start"}`},
		[2]any{10, userEnd}, // the request starts here: the last thing before the answer
		[2]any{900, asstBeg},
		[2]any{905, textBeg}, // no content yet
		[2]any{1010, thinkTok},
		[2]any{1500, textTok},
		[2]any{3010, asstEnd},
		[2]any{3020, `{"type":"tool_execution_start"}`},
		[2]any{8000, `{"type":"tool_execution_end"}`},
		[2]any{8010, `{"type":"message_end","message":{"role":"toolResult"}}`},
		[2]any{8020, `{"type":"turn_start"}`}, // the second request: the tool's 5 s are not its wait
		[2]any{8100, asstBeg},
		[2]any{8520, textTok},
		[2]any{9020, asstEnd},
	)
	want := []sessions.Timing{
		{TTFT: 1000 * time.Millisecond, Duration: 3000 * time.Millisecond},
		{TTFT: 500 * time.Millisecond, Duration: 1000 * time.Millisecond},
	}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestMeterWithoutAFirstTokenOrAStart(t *testing.T) {
	// An answer without content (an error, a stop before the first
	// token): a duration, no time to first token.
	got := script(t, [2]any{0, userEnd}, [2]any{100, asstBeg}, [2]any{400, asstEnd})
	if len(got) != 1 || got[0] != (sessions.Timing{Duration: 400 * time.Millisecond}) {
		t.Errorf("no token: %v", got)
	}
	// The end of a message whose start was never seen: no times.
	got = script(t, [2]any{0, textTok}, [2]any{50, asstEnd})
	if len(got) != 1 || got[0] != (sessions.Timing{}) {
		t.Errorf("no start: %v", got)
	}
	// Nothing before the message's start: it is the start.
	got = script(t, [2]any{100, asstBeg}, [2]any{300, textTok}, [2]any{700, asstEnd})
	if len(got) != 1 || got[0] != (sessions.Timing{TTFT: 200 * time.Millisecond, Duration: 600 * time.Millisecond}) {
		t.Errorf("no boundary: %v", got)
	}
}
