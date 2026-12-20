package direct

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"git.buetow.org/assistants/internal/workspace"
)

type Local struct {
	Files    *workspace.Workspace
	Activity func(string)
}

type function struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}
type call struct {
	Index    int      `json:"index,omitempty"`
	ID       string   `json:"id"`
	Type     string   `json:"type"`
	Function function `json:"function"`
}

var functions = map[string]struct{ description, required string }{
	"local_list":   {"List a laptop directory. Use . for the root.", "path"},
	"local_search": {"Recursively find a literal substring in laptop names and text.", "path query"},
	"local_read":   {"Read a laptop text file, optionally from one-based start for limit lines.", "path"},
	"local_write":  {"Create or replace a laptop text file. Read first if it exists.", "path content"},
	"local_edit":   {"Replace one unique occurrence in a previously read laptop file.", "path old new"},
}

func schemas() []any {
	var tools []any
	for name, f := range functions {
		props := map[string]any{}
		fields := strings.Fields(f.required)
		for _, key := range fields {
			props[key] = map[string]string{"type": "string"}
		}
		if name == "local_read" {
			for _, k := range []string{"start", "limit"} {
				props[k] = map[string]string{"type": "integer"}
			}
		}
		params := map[string]any{"type": "object", "properties": props, "required": fields, "additionalProperties": false}
		tools = append(tools, map[string]any{"type": "function", "function": map[string]any{"name": name, "description": f.description, "parameters": params}})
	}
	return tools
}

var invalid = errors.New("invalid or incomplete laptop tool call")

func (m *message) merge(c call) error {
	if c.Index < 0 || c.Index > len(m.Calls) || c.Index >= 8 {
		return invalid
	}
	if c.Index == len(m.Calls) {
		m.Calls = append(m.Calls, call{Type: "function"})
	}
	dst := &m.Calls[c.Index]
	if c.ID != "" {
		if dst.ID != "" && c.ID != dst.ID {
			return invalid
		}
		dst.ID = c.ID
	}
	dst.Function.Name += c.Function.Name
	dst.Function.Arguments += c.Function.Arguments
	if len(dst.Function.Arguments) > 1<<20 || len(dst.Function.Name) > 64 || len(dst.ID) > 256 {
		return invalid
	}
	return nil
}

func (l *Local) execute(ctx context.Context, calls []call, seen map[string]bool) ([]message, error) {
	for _, c := range calls {
		_, ok := functions[c.Function.Name]
		if !ok || seen[c.ID] || c.ID == "" || !json.Valid([]byte(c.Function.Arguments)) {
			return nil, invalid
		}
		seen[c.ID] = true
	}
	var results []message
	for _, c := range calls {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var a workspace.Args
		raw := json.RawMessage(c.Function.Arguments)
		if json.Unmarshal(raw, &a) != nil {
			return nil, invalid
		}
		l.Activity(c.Function.Name + " " + strings.Join(strings.Fields(a.Path), " "))
		text := l.Files.Call(ctx, c.Function.Name, raw)
		results = append(results, message{Role: "tool", CallID: c.ID, Content: text})
	}
	l.Activity("Thinking…")
	return results, nil
}
