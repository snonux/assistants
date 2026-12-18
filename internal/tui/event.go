// Package tui is the terminal chat: a Bubble Tea program that talks to
// the assistants API. The pure parts (the event reducer, tool labels,
// Markdown block splitting) live in their own files so they can be
// tested with scripted records; model.go ties them to the screen.
package tui

import (
	"encoding/json"
	"strings"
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

	Attempt int `json:"attempt"` // auto_retry_start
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

// MessageText is the text of an event whose "message" is a string
// (error, notify); empty for message events.
func (e Event) MessageText() string {
	var s string
	if json.Unmarshal(e.Message, &s) == nil {
		return s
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
			out = append(out, s)
			continue
		}
		var o struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(raw, &o) == nil && o.Text != "" {
			out = append(out, o.Text)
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
		return s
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
		return s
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
	return strings.Join(parts, "\n")
}
