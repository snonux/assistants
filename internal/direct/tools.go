package direct

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"git.buetow.org/assistants/internal/workspace"
)

type Local struct {
	Files    *workspace.Workspace
	Activity func(string)
	Changed  []string // paths written so far, for the case that no answer follows
}

// Explain adds to the reason of a failed answer which files it changed
// before: the turn is not remembered, so nobody else will say it.
func (l *Local) Explain(err error) error {
	if err == nil || l == nil || len(l.Changed) == 0 {
		return err
	}
	return fmt.Errorf("%w. Laptop files were already changed: %s", err, strings.Join(l.Changed, ", "))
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

var errInvalidToolCall = errors.New("invalid or incomplete laptop tool call")

// merge collects a call that arrives in pieces. The bounds are against
// a broken stream; how many calls may run is decided in execute.
func (m *message) merge(c call) error {
	if c.Index < 0 || c.Index > len(m.Calls) || c.Index >= 128 {
		return errInvalidToolCall
	}
	if c.Index == len(m.Calls) {
		m.Calls = append(m.Calls, call{Type: "function"})
	}
	dst := &m.Calls[c.Index]
	if c.ID != "" {
		if dst.ID != "" && c.ID != dst.ID {
			return errInvalidToolCall
		}
		dst.ID = c.ID
	}
	dst.Function.Name += c.Function.Name
	dst.Function.Arguments += c.Function.Arguments
	if len(dst.Function.Arguments) > 1<<20 || len(dst.Function.Name) > 64 || len(dst.ID) > 256 {
		return errInvalidToolCall
	}
	return nil
}

// execute answers every call, also one it does not run: the model can
// react to a reason, while an error here would end the answer after files
// may have been changed. done is the number of earlier calls.
//
// It also repairs calls for the history that goes back to the provider.
// Models number them anew in every step, or send names and arguments that
// are refused there.
func (l *Local) execute(ctx context.Context, calls []call, done int) ([]message, error) {
	var results []message
	for i := range calls {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		c := &calls[i]
		c.ID = fmt.Sprintf("call_%d", done+i)
		var text string
		if done+i >= maxCalls {
			text = fmt.Sprintf("Not run: the limit of %d laptop calls per answer is reached. Answer with what you have.", maxCalls)
		} else {
			text = l.run(ctx, c)
		}
		c.repair()
		results = append(results, message{Role: "tool", CallID: c.ID, Content: text})
	}
	l.Activity("Thinking…")
	return results, nil
}

// repair makes a call that was refused acceptable as history: a name of
// the allowed characters and an object as arguments.
func (c *call) repair() {
	if !toolName.MatchString(c.Function.Name) {
		c.Function.Name = "unknown"
	}
	var args map[string]any
	if json.Unmarshal([]byte(c.Function.Arguments), &args) != nil || args == nil {
		c.Function.Arguments = "{}"
	}
}

var toolName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func (l *Local) run(ctx context.Context, c *call) string {
	if _, ok := functions[c.Function.Name]; !ok {
		return "Not run: there is no such tool. Use " + strings.Join(slices.Sorted(maps.Keys(functions)), ", ") + "."
	}
	var a workspace.Args
	raw := json.RawMessage(c.Function.Arguments)
	if !json.Valid(raw) {
		return "Not run: the arguments are not valid JSON."
	}
	if json.Unmarshal(raw, &a) != nil || !strings.HasPrefix(strings.TrimSpace(string(raw)), "{") {
		return "Not run: the arguments do not match the tool's parameters."
	}
	l.Activity(c.Function.Name + " " + strings.Join(strings.Fields(a.Path), " "))
	text := l.Files.Call(ctx, c.Function.Name, raw)
	if text == "Saved "+a.Path && !slices.Contains(l.Changed, a.Path) {
		l.Changed = append(l.Changed, a.Path)
	}
	return text
}
