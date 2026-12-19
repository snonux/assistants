package client

import (
	"fmt"
	"net/url"
	"strings"
	"time"
)

// What level 5 of the API added to scheduled tasks (docs/API.md,
// "Schedules"): a model of the task's own, and the history of its
// runs. A server before it ignores a model that is sent and has no
// history, so callers ask Info().Supports(5) first and say
// ErrNoTaskModel or ErrTooOld5 instead.

// ErrNoTaskModel is what a client says instead of sending a model to a
// server that would drop it.
var ErrNoTaskModel = fmt.Errorf("the server is too old to choose a model for a task: it runs with the bot's model (%w)", ErrTooOld5)

// DefaultModelWords are what a person may type for "no model of its
// own": the bot's default.
var DefaultModelWords = []string{"", "default", "bot", "none"}

// TaskModel reads a model as typed for a task: one of DefaultModelWords
// is "" (the bot's default), anything else is the model's id.
func TaskModel(typed string) string {
	typed = strings.TrimSpace(typed)
	for _, w := range DefaultModelWords {
		if strings.EqualFold(typed, w) {
			return ""
		}
	}
	return typed
}

// ModelName is a model as a person knows it: its name in the list, or
// the id when the list does not have it (any more).
func ModelName(models []Model, id string) string {
	for _, m := range models {
		if m.ID == id {
			return m.Name
		}
	}
	return id
}

// DefaultModelLabel words the first entry of a task's model picker:
// the bot's default, with the model the bot has now.
func DefaultModelLabel(models []Model, botModel string) string {
	if botModel == "" {
		return "Bot's default"
	}
	return "Bot's default (currently " + ModelName(models, botModel) + ")"
}

// ScheduleRuns lists the runs the server remembers of a schedule,
// newest first (level 5).
func (c *Client) ScheduleRuns(botID, id string) ([]ScheduleRun, error) {
	var out struct {
		Runs []ScheduleRun `json:"runs"`
	}
	return out.Runs, c.json("GET", schedulesPath(botID)+"/"+url.PathEscape(id)+"/runs", nil, &out)
}

// Took is how long the run lasted, "41s" or "2m5s"; "" when the server
// did not say when it ended.
func (r ScheduleRun) Took() string {
	if r.Finished == nil || r.Finished.Before(r.At) {
		return ""
	}
	return r.Finished.Sub(r.At).Round(time.Second).String()
}
