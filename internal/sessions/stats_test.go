package sessions

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

const answered = `{"role":"assistant","content":[{"type":"text","text":"hi"}],"provider":"p","model":"m",` +
	`"usage":{"input":300,"output":120,"cacheRead":1200,"cacheWrite":100,"totalTokens":1720},"stopReason":"stop","timestamp":1797618250622,"durationMs":4000}`

func TestStatsOfALiveMessage(t *testing.T) {
	s := MessageStats(json.RawMessage(answered), Timing{TTFT: 500 * time.Millisecond, Duration: 3500 * time.Millisecond})
	want := Stats{TTFTMs: 500, DurationMs: 3500, InputTokens: 1600, OutputTokens: 120,
		TokensPerSecond:        40,   // 120 tokens in the 3 s after the first one
		PrefillTokensPerSecond: 800,  // 300 new + 100 written to the cache, in 0.5 s; the 1200 cached were not read
		ContextTokens:          1720, // prompt and answer
	}
	if s == nil || *s != want {
		t.Fatalf("got %+v\nwant %+v", s, want)
	}
}

// The session file has pi's duration and the usage, no first token.
func TestStatsOfAMessageFromHistory(t *testing.T) {
	s := MessageStats(json.RawMessage(answered), Timing{})
	want := Stats{DurationMs: 4000, InputTokens: 1600, OutputTokens: 120, TokensPerSecond: 30, ContextTokens: 1720}
	if s == nil || *s != want {
		t.Fatalf("got %+v\nwant %+v", s, want)
	}
	out := string(WithStats(json.RawMessage(answered), s))
	for _, absent := range []string{"ttft_ms", "prefill_tokens_per_second"} {
		if strings.Contains(out, absent) {
			t.Errorf("%s is sent though it is not known: %s", absent, out)
		}
	}
	// The message is otherwise as it was, its long number included.
	if !strings.Contains(out, `"timestamp":1797618250622`) || !strings.Contains(out, `"tokens_per_second":30`) {
		t.Errorf("message changed: %s", out)
	}
}

func TestStatsLeaveOutWhatCannotBeComputed(t *testing.T) {
	cases := map[string]struct {
		msg    string
		timing Timing
		want   *Stats
	}{
		"an error":       {`{"role":"assistant","stopReason":"error","usage":{"input":5,"output":0},"durationMs":90}`, Timing{Duration: time.Second}, nil},
		"a user message": {`{"role":"user","content":"x"}`, Timing{Duration: time.Second}, nil},
		"nothing known":  {`{"role":"assistant","content":[]}`, Timing{}, nil},
		"not JSON":       {`{`, Timing{}, nil},
		"no usage": {`{"role":"assistant"}`, Timing{TTFT: time.Second, Duration: 2 * time.Second},
			&Stats{TTFTMs: 1000, DurationMs: 2000}},
		"no time at all": {`{"role":"assistant","usage":{"input":10,"output":4}}`, Timing{},
			&Stats{InputTokens: 10, OutputTokens: 4, ContextTokens: 14}},
		"the first token at the very end": {`{"role":"assistant","usage":{"input":10,"output":4}}`, Timing{TTFT: time.Second, Duration: time.Second},
			&Stats{TTFTMs: 1000, DurationMs: 1000, InputTokens: 10, OutputTokens: 4, PrefillTokensPerSecond: 10, ContextTokens: 14}},
		"an answer in one burst": {`{"role":"assistant","usage":{"input":10,"output":19}}`, Timing{TTFT: time.Second, Duration: 1001 * time.Millisecond},
			&Stats{TTFTMs: 1000, DurationMs: 1001, InputTokens: 10, OutputTokens: 19, PrefillTokensPerSecond: 10, ContextTokens: 29}},
		"a first token after the end": {`{"role":"assistant","usage":{"input":10,"output":4}}`, Timing{TTFT: 3 * time.Second, Duration: time.Second},
			&Stats{DurationMs: 1000, InputTokens: 10, OutputTokens: 4, TokensPerSecond: 4, ContextTokens: 14}},
		"all from the cache": {`{"role":"assistant","usage":{"input":0,"output":8,"cacheRead":50}}`, Timing{TTFT: time.Second, Duration: 2 * time.Second},
			&Stats{TTFTMs: 1000, DurationMs: 2000, InputTokens: 50, OutputTokens: 8, TokensPerSecond: 8, ContextTokens: 58}},
		"no output (aborted before a token)": {`{"role":"assistant","stopReason":"aborted","usage":{"input":0,"output":0}}`, Timing{Duration: 700 * time.Millisecond},
			&Stats{DurationMs: 700}},
	}
	for name, c := range cases {
		got := MessageStats(json.RawMessage(c.msg), c.timing)
		if (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
			t.Errorf("%s: got %+v, want %+v", name, got, c.want)
		}
	}
}

func TestEventWithStats(t *testing.T) {
	ev := json.RawMessage(`{"type":"message_end","message":` + answered + `}`)
	var out struct {
		Type    string
		Message struct {
			Model string
			Stats *Stats
		}
	}
	if err := json.Unmarshal(EventWithStats(ev, Timing{TTFT: time.Second, Duration: 4 * time.Second}), &out); err != nil {
		t.Fatal(err)
	}
	if out.Type != "message_end" || out.Message.Model != "m" || out.Message.Stats == nil || out.Message.Stats.TokensPerSecond != 40 {
		t.Errorf("%+v", out)
	}
	// Nothing to add: the event is passed on as it came.
	user := json.RawMessage(`{"type":"message_end","message":{"role":"user","content":"x"}}`)
	if string(EventWithStats(user, Timing{Duration: time.Second})) != string(user) {
		t.Error("a user message was touched")
	}
}

// The history carries the figures the session file allows.
func TestHistoryEntriesHaveStats(t *testing.T) {
	var s Session
	s.add(raw{Type: "message", ID: "a", Message: json.RawMessage(answered)})
	var m struct{ Stats *Stats }
	if err := json.Unmarshal(s.Entries[0].Message, &m); err != nil || m.Stats == nil {
		t.Fatalf("%v %s", err, s.Entries[0].Message)
	}
	if m.Stats.ContextTokens != 1720 || m.Stats.TokensPerSecond != 30 || m.Stats.TTFTMs != 0 {
		t.Errorf("%+v", m.Stats)
	}
}
