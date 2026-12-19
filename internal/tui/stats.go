package tui

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/snonux/assistants/internal/client"
)

// answerMeta is the dim line under an answer: which model gave it and
// how fast, "gemma4 31B · 42 tok/s · first token 0.8 s · prefill 1.9k
// tok/s". An answer is everything between two user messages, so with
// tool calls it is several assistant items; the line goes under the
// last of them only, and not while the run may still add to it. ""
// for every other item.
func answerMeta(items []Item, i int, running bool, models []client.Model) string {
	if !answerEnd(items, i, running) {
		return ""
	}
	var requests []Item
	for j := i; j >= 0 && !delivered(items[j]); j-- {
		if items[j].Kind == KindAssistant && items[j].Stats != nil {
			requests = append([]Item{items[j]}, requests...)
		}
	}
	parts := append([]string{modelLabel(items[i], models)}, speedParts(requests)...)
	if parts[0] == "" {
		parts = parts[1:]
	}
	if items[i].Stopped {
		parts = append([]string{"Stopped"}, parts...) // the answer was cut off by the user
	}
	return strings.Join(parts, " · ")
}

// answerEnd reports whether item i is the last assistant item of an
// answer that is complete: where the lines under an answer go (who
// answered and how fast, the files it wrote). running says that the
// run of the newest answer may still add to it.
func answerEnd(items []Item, i int, running bool) bool {
	if items[i].Kind != KindAssistant || !items[i].Done {
		return false
	}
	for j := i + 1; j < len(items); j++ {
		if items[j].Kind == KindAssistant {
			return false // not the last of its answer
		}
		if delivered(items[j]) {
			return true // the answer ended before this message
		}
	}
	return !running
}

// delivered reports whether an item is a user message the model has
// got: one typed here and still queued is not yet part of the
// conversation, and the answer in flight goes on past it.
func delivered(it Item) bool {
	return it.Kind == KindUser && (it.ClientID == "" || it.echoed)
}

// modelLabel names an answer's model as the model list does. The
// message has pi's provider and model id, the list's ids are
// "provider/id". A session written under another provider name still
// finds its model when exactly one has that id; a model that is gone
// shows its bare id.
func modelLabel(it Item, models []client.Model) string {
	if it.Model == "" {
		return ""
	}
	var same []client.Model
	for _, md := range models {
		if md.ID == it.Provider+"/"+it.Model && md.Name != "" {
			return md.Name
		}
		if strings.HasSuffix(md.ID, "/"+it.Model) {
			same = append(same, md)
		}
	}
	if len(same) == 1 && same[0].Name != "" {
		return same[0].Name
	}
	return it.Model
}

// speedParts sums an answer's requests up, as the web UI does: the
// speed is all tokens written over all the time spent writing; the
// first token and the prefill speed are the first request's (the wait
// after sending, and the one prompt read cold). Only what is known.
func speedParts(requests []Item) []string {
	var written, ms int64
	for _, r := range requests {
		if s := r.Stats; s.TokensPerSecond > 0 && s.OutputTokens > 0 && s.DurationMs > 0 {
			written += s.OutputTokens
			ms += s.DurationMs - s.TTFTMs
		}
	}
	var parts []string
	if ms > 0 {
		speed := float64(written) / float64(ms) * 1000
		if speed < 10 {
			parts = append(parts, strconv.FormatFloat(speed, 'f', 1, 64)+" tok/s")
		} else {
			parts = append(parts, strconv.Itoa(int(math.Round(speed)))+" tok/s")
		}
	}
	if len(requests) > 0 {
		first := requests[0].Stats
		if first.TTFTMs > 0 {
			parts = append(parts, fmt.Sprintf("first token %.1f s", float64(first.TTFTMs)/1000))
		}
		if first.PrefillTokensPerSecond > 0 {
			parts = append(parts, "prefill "+shortCount(first.PrefillTokensPerSecond)+" tok/s")
		}
	}
	return parts
}

// shortCount writes a token count the short way: 950, 1.9k, 128k, 1M.
func shortCount(n float64) string {
	trim := func(v float64, digits int) string {
		return strings.TrimSuffix(strconv.FormatFloat(v, 'f', digits, 64), ".0")
	}
	switch {
	case n < 1000:
		return strconv.Itoa(int(math.Round(n)))
	case n < 100_000:
		return trim(n/1000, 1) + "k"
	case n < 999_950:
		return trim(n/1000, 0) + "k"
	}
	return trim(n/1_000_000, 1) + "M"
}

// contextText says how full the context is: "12.3k / 128k (10%)", the
// tokens alone for a model whose window is not known, "" while the
// size is not known.
func contextText(tokens, window int64) string {
	switch {
	case tokens <= 0:
		return ""
	case window <= 0:
		return shortCount(float64(tokens)) + " tokens"
	}
	pct := int(math.Round(float64(tokens) / float64(window) * 100))
	return shortCount(float64(tokens)) + " / " + shortCount(float64(window)) + " (" + strconv.Itoa(pct) + "%)"
}
