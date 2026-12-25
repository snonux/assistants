// Package tui is the terminal chat: a Bubble Tea program that talks to
// the assistants API. The pure parts (the event reducer, tool labels,
// Markdown block splitting) live in their own files so they can be
// tested with scripted records; model.go ties them to the screen.
package tui

import (
	"encoding/json"
	"strings"
	"time"

	"git.buetow.org/assistants/internal/client"
)

// Event is a pi event or one of the server's own events (docs/API.md,
// "Stream"), with every field the terminal looks at. internal/client
// has a smaller type for the one-shot commands; the TUI needs tool call
// ids, results and queue contents as well.
type Event struct {
	Type string `json:"type"`
	// ClientID is on user message events: the id the sender gave the prompt.
	ClientID string          `json:"client_id"`
	Message  json.RawMessage `json:"message"` // an object in message events, a string in errors and notifications
	AME      struct {
		Type    string `json:"type"`
		Delta   string `json:"delta"`
		Content string `json:"content"`
		// ToolName is on toolcall_start: the call the model writes now.
		ToolName string `json:"toolName"`
	} `json:"assistantMessageEvent"`

	ToolCallID    string          `json:"toolCallId"`
	ToolName      string          `json:"toolName"`
	Args          json.RawMessage `json:"args"`
	Result        json.RawMessage `json:"result"`
	PartialResult json.RawMessage `json:"partialResult"`
	IsError       bool            `json:"isError"`

	Aborted bool   `json:"aborted"`
	Fatal   bool   `json:"fatal"`
	Code    string `json:"code"`
	Detail  string `json:"detail"`
	Name    string `json:"name"` // session_info_changed

	Model    string            `json:"model"` // model_changed
	Steering []json.RawMessage `json:"steering"`
	FollowUp []json.RawMessage `json:"followUp"`

	// extension_ui_request
	ID         string   `json:"id"`
	Method     string   `json:"method"`
	Title      string   `json:"title"`
	Prefill    string   `json:"prefill"`
	Options    []string `json:"options"`
	StatusKey  string   `json:"statusKey"`
	StatusText string   `json:"statusText"`
	NotifyType string   `json:"notifyType"`

	// auto_retry_start: which try comes next, of how many, and after
	// how long a wait.
	Attempt     int `json:"attempt"`
	MaxAttempts int `json:"maxAttempts"`
	DelayMs     int `json:"delayMs"`

	Thinking string `json:"thinking"` // thinking_changed: the chat's new level

	// Chat: the "run_chat" event, the chat in which the missed run that
	// was approved here is being done.
	Chat string `json:"chat"`

	// Expires: the "expires" event of a temporary chat, the new moment
	// at which it ends.
	Expires *time.Time `json:"expires"`
}

// DecodeEvent parses a record's "event" member. A malformed event
// decodes to the zero Event, which the reducer ignores.
func DecodeEvent(raw json.RawMessage) Event {
	var ev Event
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &ev)
	}
	return ev
}

// DecodeEventSafe is DecodeEvent with every string that can reach the
// screen made printable (client.Printable): the terminal must never
// receive escape sequences that a model or a web page put into an event.
func DecodeEventSafe(raw json.RawMessage) Event {
	e := DecodeEvent(raw)
	for _, p := range []*string{&e.AME.Delta, &e.AME.Content, &e.AME.ToolName, &e.ToolName, &e.Code, &e.Detail, &e.Name,
		&e.Model, &e.Thinking, &e.Title, &e.Prefill, &e.StatusKey, &e.StatusText, &e.NotifyType, &e.Method} {
		*p = client.Printable(*p)
	}
	for i := range e.Options {
		e.Options[i] = client.Printable(e.Options[i])
	}
	return e
}

// MessageText is the printable text of an event whose "message" is a
// string (error, notify); empty for message events.
func (e Event) MessageText() string {
	var s string
	if json.Unmarshal(e.Message, &s) == nil {
		return client.Printable(s)
	}
	return ""
}

// queued returns the texts of a queue list. pi sends strings; an object
// with a "text" member is accepted too, so a protocol tweak does not
// lose the user's message.
func queued(list []json.RawMessage) []string {
	var out []string
	for _, raw := range list {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			out = append(out, client.Printable(s))
			continue
		}
		var o struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(raw, &o) == nil && o.Text != "" {
			out = append(out, client.Printable(o.Text))
		}
	}
	return out
}

// resultText is the text of a tool result: {"content":[{"type":"text",
// "text":"…"}]}, or a bare string.
func resultText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return client.Printable(s)
	}
	var r struct {
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &r) != nil {
		return ""
	}
	return blocksText(r.Content)
}

// blocksText joins the text blocks of a content value (a string or an
// array of blocks).
func blocksText(content json.RawMessage) string {
	var s string
	if json.Unmarshal(content, &s) == nil {
		return client.Printable(s)
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	_ = json.Unmarshal(content, &blocks)
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" && b.Text != "" {
			parts = append(parts, b.Text)
		}
	}
	return client.Printable(strings.Join(parts, "\n"))
}
