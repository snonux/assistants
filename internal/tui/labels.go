package tui

import (
	"encoding/json"
	"net/url"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	"git.buetow.org/assistants/internal/client"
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
	case "local_list", "local_read", "local_write", "local_edit", "local_search":
		label = "Laptop " + strings.TrimPrefix(name, "local_") + " " + filePath
	case "web_search":
		label = "Searched the web: " + str("query", "q")
	case "web_fetch":
		label = "Read " + hostPath(str("url"))
	case "bash":
		label = bashLabel(str("command", "cmd"))
	case "write", "edit":
		if mem := memoryFile(filePath); mem != "" {
			label = "Remembered → " + mem
		} else {
			label = map[string]string{"write": "Wrote ", "edit": "Edited "}[name] + filePath
		}
	case "generate_image":
		// The picture itself is the row under it (▣ name · /open); the
		// prompt is the model's own wording and adds nothing to read.
		label = "Made a picture"
	case "research_note":
		label = "Took a note: " + firstLine(str("text"))
	case "browser":
		label = "Browser: " + browserLabel(args)
	case "read":
		label = "Read " + filePath
	case "grep", "find", "ls":
		label = "Looked through files: " + first(str("pattern", "query", "name"), filePath)
	default:
		label = strings.TrimSpace(name + " " + firstArg(args))
	}
	return clip(client.Printable(strings.TrimSpace(label)), maxLabel)
}

// browserLabel says what one call of the browser tool does: the action
// and its target, "open example.org/news", "fill 3 fields", "click
// 'Sign in'". The words are the same in every client.
func browserLabel(args map[string]any) string {
	text := func(key string) string { s, _ := args[key].(string); return oneLine(s) }
	target := func() string { // an element: its number, or its label in quotes
		switch ref := args["ref"].(type) {
		case float64:
			return itoa(int(ref))
		case string:
			if ref = oneLine(ref); ref != "" {
				return "'" + ref + "'"
			}
		}
		return ""
	}
	switch action := strings.ToLower(text("action")); action {
	case "open":
		return "open " + first(hostPath(text("url")), "a page")
	case "read":
		return "read the page"
	case "outline":
		return "list the elements"
	case "find":
		return "find '" + text("text") + "'"
	case "click":
		return "click " + first(target(), "an element")
	case "fill":
		return browserFill(args, target())
	case "back":
		return "go back"
	case "screenshot":
		return "take a screenshot"
	case "login":
		return "sign in with the saved login '" + text("login") + "'"
	default:
		return strings.TrimSpace("browser " + action)
	}
}

// browserFill words a fill: how many fields, or the one that was
// named. Never the values: a line of the transcript is not the place
// for what was typed into a form.
func browserFill(args map[string]any, target string) string {
	fields, _ := args["fields"].(map[string]any)
	switch {
	case len(fields) == 1:
		return "fill 1 field"
	case len(fields) > 1:
		return "fill " + itoa(len(fields)) + " fields"
	case target != "":
		return "fill " + target
	}
	return "fill the form"
}

// The words are the web UI's (toolLabel in web/src/transcript.ts).

var otherBots = regexp.MustCompile(`(?s)^\s*assistants\s+bots\s+(list|memory|search|show)\b\s*(.*)$`)

// bashLabel words a command; a look into the other bots' knowledge
// reads as that, not as a shell line.
func bashLabel(cmd string) string {
	if m := otherBots.FindStringSubmatch(cmd); m != nil {
		return "Asked the other bots: " + firstLine(strings.TrimSpace(m[1]+" "+m[2]))
	}
	return "Ran " + firstLine(cmd)
}

// first returns the first non-empty string.
func first(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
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
