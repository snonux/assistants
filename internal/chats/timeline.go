package chats

import (
	"encoding/json"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/journal"
	"git.buetow.org/assistants/internal/sessions"
)

type timeline struct {
	run, parent string
	start       time.Time
	tools       map[string]time.Time
}

// The agent chooses its event names. Persist only known constants and never
// the raw event, which can include private reasoning or a tool's arguments.
func eventKind(kind string) string {
	switch kind {
	case "agent_start", "agent_end", "agent_settled", "turn_start", "turn_end",
		"message_start", "message_end", "tool_execution_start", "tool_execution_end",
		"auto_compaction_start", "auto_compaction_end", "auto_retry_start", "auto_retry_end",
		"extension_ui_request", "dialog_closed", "session_info_changed", "starting",
		"model_changed", "queue_cleared", "error", "run_chat", "runner_exit", "thinking_level_changed":
		return kind
	}
	return "other"
}

func (c *Chat) stamp(kind string, data json.RawMessage) Event {
	now := time.Now()
	ev := Event{Seq: c.seq, Data: data, kind: kind, ID: bots.NewID(), At: now.UTC()}
	line := &c.timeline
	if kind == "agent_start" {
		line.run, line.start = bots.NewID(), now
	}
	ev.Run = line.run
	if !c.Temp && c.m != nil && c.m.Journal != nil {
		ev.Origin = c.m.Journal.Origin
		if kind != "message_update" && kind != "tool_execution_update" {
			e := journal.Event{ID: ev.ID, At: ev.At, Kind: eventKind(kind), Bot: c.BotID, Chat: c.ID, Run: line.run, Parent: line.parent}
			if kind == "agent_settled" && !line.start.IsZero() {
				e.Duration = now.Sub(line.start).Microseconds()
			}
			line.annotate(&e, data, now)
			c.m.Journal.Record(e)
			line.parent = e.ID
		}
	}
	if kind == "agent_settled" {
		line.run, line.start, line.tools = "", time.Time{}, nil
	}
	return ev
}

// Observe is for server-selected labels only. It also runs on the RPC
// reader, where acquiring the chat lock would deadlock a pending command.
func (c *Chat) Observe(kind string) {
	if !c.Temp && c.m != nil {
		c.m.Journal.Record(journal.Event{Bot: c.BotID, Chat: c.ID, Kind: kind})
	}
}

func (line *timeline) annotate(e *journal.Event, data json.RawMessage, now time.Time) {
	switch e.Kind {
	case "message_start", "message_end":
		switch role := sessions.Role(messageOf(data)); role {
		case "user", "assistant", "toolResult", "bashExecution", "custom":
			e.Kind += "." + role
		}
	case "tool_execution_start", "tool_execution_end":
		var tool struct{ ToolCallID string }
		if json.Unmarshal(data, &tool) != nil || len(tool.ToolCallID) > 256 || tool.ToolCallID == "" {
			return
		}
		if e.Kind == "tool_execution_end" {
			if start, ok := line.tools[tool.ToolCallID]; ok {
				e.Duration = now.Sub(start).Microseconds()
				delete(line.tools, tool.ToolCallID)
			}
		} else if len(line.tools) < 256 {
			if line.tools == nil {
				line.tools = map[string]time.Time{}
			}
			line.tools[tool.ToolCallID] = now
		}
	}
}
