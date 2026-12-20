package client

import (
	"fmt"
	"strings"
)

// What level 7 of the API added to scheduled tasks (docs/API.md,
// "Schedules"): a thinking level of the task's own. A server before it
// ignores a thinking level that is sent, so callers ask
// Info().Supports(7) first and say ErrNoTaskThinking instead.

// ErrNoTaskThinking is what a client says instead of sending a thinking
// level to a server that would drop it.
var ErrNoTaskThinking = fmt.Errorf("the server is too old to choose a thinking level for a task: it runs with the bot's level (%w)", ErrTooOld7)

// ErrTooOld7 is ErrTooOld for what came with level 7.
var ErrTooOld7 = fmt.Errorf("the server is too old for this (it needs API level 7 or newer)")

// TaskThinking reads a thinking level as typed for a task: one of
// DefaultModelWords is "" (the bot's default), anything else is the
// level, lowercased.
func TaskThinking(typed string) string {
	typed = strings.TrimSpace(typed)
	for _, w := range DefaultModelWords {
		if strings.EqualFold(typed, w) {
			return ""
		}
	}
	return strings.ToLower(typed)
}

// DefaultThinkingLabel words the first entry of a task's thinking
// picker: the bot's default, with the level the bot has now.
func DefaultThinkingLabel(botThinking string) string {
	if botThinking == "" {
		return "Bot's default"
	}
	label := botThinking
	if botThinking == "off" {
		label = "Off (fastest)"
	}
	return "Bot's default (currently " + label + ")"
}
