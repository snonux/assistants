package sessions

import (
	"encoding/json"
	"math"
	"time"
)

// Stats are the figures of one assistant message, that is of one
// request to the model: how fast it answered and how full the context
// is. The server computes them, so every client shows the same numbers.
// A figure that cannot be computed is left out, never sent as zero.
type Stats struct {
	// TTFTMs: from the request's start to the first token (text,
	// thinking or a tool call). It contains the network and the
	// provider's queue, not only the model reading the prompt.
	TTFTMs int64 `json:"ttft_ms,omitempty"`
	// DurationMs: from the request's start to the end of the message.
	DurationMs int64 `json:"duration_ms,omitempty"`
	// InputTokens: the whole prompt, what the provider took from its
	// cache included.
	InputTokens  int64 `json:"input_tokens,omitempty"`
	OutputTokens int64 `json:"output_tokens,omitempty"`
	// TokensPerSecond: output over the time after the first token.
	// Without TTFTMs (history) it is output over the whole request,
	// which is lower. Left out for an answer that came in one burst
	// (minWriting).
	TokensPerSecond float64 `json:"tokens_per_second,omitempty"`
	// PrefillTokensPerSecond: the prompt tokens the model had to read
	// (not those from the cache) over TTFTMs: a lower bound.
	PrefillTokensPerSecond float64 `json:"prefill_tokens_per_second,omitempty"`
	// ContextTokens: prompt plus answer, the context after this message.
	ContextTokens int64 `json:"context_tokens,omitempty"`
}

// minWriting is the shortest time between the first token and the end
// of a message that says how fast the model wrote. Many providers hand
// a short answer over in one piece: the few milliseconds left are those
// of the network, and the "speed" they gave was 19000 tokens a second.
const minWriting = 250 // milliseconds

// Timing is what a clock measured of one request. Zero: not measured.
type Timing struct {
	TTFT     time.Duration // request start to first token
	Duration time.Duration // request start to the message's end
}

// measured is the part of pi's assistant message the figures come from.
type measured struct {
	Role       string `json:"role"`
	StopReason string `json:"stopReason"`
	DurationMs int64  `json:"durationMs"` // pi's own: request to end
	Usage      *struct {
		Input, Output, CacheRead, CacheWrite int64
	} `json:"usage"`
}

// MessageStats computes the figures of an assistant message. With a
// zero Timing (a message from the session file) the duration is pi's
// durationMs, and there is no time to first token: pi does not store
// one. An answer that ended in an error has no figures: its times and
// counts describe a failure, not a model. nil: nothing can be said.
func MessageStats(msg json.RawMessage, t Timing) *Stats {
	var m measured
	if json.Unmarshal(msg, &m) != nil || m.Role != "assistant" || m.StopReason == "error" {
		return nil
	}
	s := Stats{TTFTMs: positive(t.TTFT.Milliseconds()), DurationMs: positive(t.Duration.Milliseconds())}
	if s.DurationMs == 0 {
		s.DurationMs = positive(m.DurationMs)
	}
	if s.TTFTMs > s.DurationMs {
		s.TTFTMs = 0 // clocks that disagree: no figure rather than a wrong one
	}
	if u := m.Usage; u != nil {
		prompt := positive(u.Input) + positive(u.CacheRead) + positive(u.CacheWrite)
		s.InputTokens, s.OutputTokens = prompt, positive(u.Output)
		if prompt > 0 {
			s.ContextTokens = prompt + s.OutputTokens
		}
		// The generation ran from the first token to the end; without
		// a first token, the whole request is all there is to divide by.
		if writing := s.DurationMs - s.TTFTMs; s.TTFTMs == 0 || writing >= minWriting {
			s.TokensPerSecond = rate(s.OutputTokens, writing)
		}
		s.PrefillTokensPerSecond = rate(positive(u.Input)+positive(u.CacheWrite), s.TTFTMs)
	}
	if s == (Stats{}) {
		return nil
	}
	return &s
}

func positive(n int64) int64 { return max(n, 0) }

// rate is tokens per second with one decimal, 0 (left out) when either
// side is missing.
func rate(tokens, ms int64) float64 {
	if tokens <= 0 || ms <= 0 {
		return 0
	}
	return math.Round(float64(tokens)/float64(ms)*10000) / 10
}

// WithStats returns the message with the figures as its "stats". The
// other fields keep their bytes (numbers are not reformatted).
func WithStats(msg json.RawMessage, s *Stats) json.RawMessage {
	if s == nil {
		return msg
	}
	return setField(msg, "stats", s)
}

// EventWithStats does the same for the message inside an event.
func EventWithStats(event json.RawMessage, t Timing) json.RawMessage {
	var ev struct {
		Message json.RawMessage `json:"message"`
	}
	if json.Unmarshal(event, &ev) != nil {
		return event
	}
	s := MessageStats(ev.Message, t)
	if s == nil {
		return event
	}
	return setField(event, "message", WithStats(ev.Message, s))
}

// setField sets one field of a JSON object and leaves the bytes of the
// others alone; anything that is not an object comes back unchanged.
func setField(object json.RawMessage, name string, value any) json.RawMessage {
	var fields map[string]json.RawMessage
	if json.Unmarshal(object, &fields) != nil || fields == nil {
		return object
	}
	data, err := json.Marshal(value)
	if err != nil {
		return object
	}
	fields[name] = data
	out, err := json.Marshal(fields)
	if err != nil {
		return object
	}
	return out
}
