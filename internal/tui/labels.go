package tui

import (
	"encoding/json"
	"net/url"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/snonux/assistants/internal/client"
)

// maxLabel is how long a tool line may get before it is cut. The line
// is a hint, not a log; Ctrl-O shows the whole output.
const maxLabel = 100

// ToolLabel turns a tool call into the short human line the transcript
// shows, so a run reads as "searched: go 1.27 release" and not as JSON.
// Unknown tools fall back to their name and the first argument.
func ToolLabel(name string, rawArgs json.RawMessage) string {
	var args map[string]any
	_ = json.Unmarshal(rawArgs, &args)
	str := func(keys ...string) string {
		for _, k := range keys {
			if s, ok := args[k].(string); ok && s != "" {
				return s
			}
		}
		return ""
	}
	filePath := str("path", "file_path", "file")
	var label string
	switch name {
	case "web_search":
		label = "searched: " + str("query", "q")
	case "web_fetch":
		label = "read " + hostPath(str("url"))
	case "bash":
		label = "ran " + firstLine(str("command", "cmd"))
	case "write", "edit":
		if mem := memoryFile(filePath); mem != "" {
			label = "remembered → " + mem
		} else {
			label = map[string]string{"write": "wrote ", "edit": "edited "}[name] + filePath
		}
	case "read":
		label = "read " + filePath
	case "grep", "find":
		label = name + " " + str("pattern", "query", "name")
	case "ls":
		label = "ls " + filePath
	default:
		label = strings.TrimSpace(name + " " + firstArg(args))
	}
	return clip(client.Printable(strings.TrimSpace(label)), maxLabel)
}

// memoryFile returns the part of p that names a memory file
// ("memory/x.md" or "MEMORY.md"), or "" when p is anything else. The
// bot's memory is the one thing the user wants to see being written, so
// those calls get their own wording.
func memoryFile(p string) string {
	if p == "" {
		return ""
	}
	p = path.Clean(strings.ReplaceAll(p, "\\", "/"))
	if path.Base(p) == "MEMORY.md" {
		return "MEMORY.md"
	}
	if strings.HasPrefix(p, "memory/") {
		return p
	}
	if i := strings.Index(p, "/memory/"); i >= 0 {
		return p[i+1:]
	}
	return ""
}

// hostPath shortens a URL to host and path; the scheme and query are
// noise in a status line.
func hostPath(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	return u.Host + strings.TrimRight(u.Path, "/")
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i] + " …"
	}
	return s
}

// firstArg picks one string argument (the alphabetically first key, so
// the output is stable) for tools without their own wording.
func firstArg(args map[string]any) string {
	best := ""
	for k, v := range args {
		if _, ok := v.(string); ok && (best == "" || k < best) {
			best = k
		}
	}
	if best == "" {
		return ""
	}
	return firstLine(args[best].(string))
}

// clip cuts s to n runes, adding an ellipsis.
func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

// TitleFrom makes a chat title out of a first message: the first
// non-empty line, whitespace collapsed, cut to n runes.
func TitleFrom(text string, n int) string {
	for _, line := range strings.Split(client.Printable(text), "\n") {
		if f := strings.Fields(line); len(f) > 0 {
			return clip(strings.Join(f, " "), n)
		}
	}
	return ""
}
