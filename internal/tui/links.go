package tui

import (
	"encoding/json"
	"net/url"
	"strings"
)

// maxURL bounds a link: longer than this is not an address anybody
// follows, and a terminal has limits of its own.
const maxURL = 2000

// safeURL returns raw as an address that may go into a hyperlink
// escape sequence, or "". The address comes from a model's tool call,
// so from anywhere: only http and https with a host pass, and the
// result is the parsed URL written out again, in which a control
// character (which could end the sequence early and start another)
// can only appear percent-encoded. The check for one stays anyway.
func safeURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	out := u.String()
	if len(out) > maxURL || strings.ContainsFunc(out, func(r rune) bool { return r < 0x21 || r == 0x7f || (r >= 0x80 && r <= 0x9f) }) {
		return ""
	}
	return out
}

// hyperlink wraps text in an OSC 8 link. address must come from
// safeURL.
func hyperlink(address, text string) string {
	return "\x1b]8;;" + address + "\x1b\\" + text + "\x1b]8;;\x1b\\"
}

// toolURL is the web address a tool call read, "" for other tools and
// for addresses that are not safe to link.
func toolURL(it Item) string {
	if it.ToolName != "web_fetch" {
		return ""
	}
	var args struct {
		URL string `json:"url"`
	}
	_ = json.Unmarshal(it.Args, &args)
	return safeURL(args.URL)
}

// toolMemory is the memory file a finished tool call wrote, "" for
// everything else.
func toolMemory(it Item) string {
	if (it.ToolName != "write" && it.ToolName != "edit") || !it.Finished || it.IsError {
		return ""
	}
	var args map[string]any
	_ = json.Unmarshal(it.Args, &args)
	for _, k := range []string{"path", "file_path", "file"} {
		if s, ok := args[k].(string); ok && s != "" {
			return memoryFile(s)
		}
	}
	return ""
}
