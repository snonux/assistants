package tui

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestToolLabels(t *testing.T) {
	cases := []struct{ name, args, want string }{
		{"web_search", `{"query":"best espresso grinder"}`, "Searched the web: best espresso grinder"},
		{"web_fetch", `{"url":"https://www.example.org/a/b/?x=1#f"}`, "Read www.example.org/a/b"},
		{"web_fetch", `{"url":"https://example.org/"}`, "Read example.org"},
		{"bash", `{"command":"ls -la\ncat x"}`, "Ran ls -la …"},
		{"read", `{"path":"notes/todo.md"}`, "Read notes/todo.md"},
		{"write", `{"path":"report.txt"}`, "Wrote report.txt"},
		{"edit", `{"path":"src/main.go"}`, "Edited src/main.go"},
		{"write", `{"path":"memory/recipes.md"}`, "Remembered → memory/recipes.md"},
		{"edit", `{"path":"MEMORY.md"}`, "Remembered → MEMORY.md"},
		{"edit", `{"path":"/home/agent/bots/abc/memory/people.md"}`, "Remembered → memory/people.md"},
		{"write", `{"path":"/home/agent/bots/abc/MEMORY.md"}`, "Remembered → MEMORY.md"},
		{"read", `{"path":"memory/recipes.md"}`, "Read memory/recipes.md"}, // only writes are "remembered"
		{"write", `{"path":"memoryfoo/x.md"}`, "Wrote memoryfoo/x.md"},
		{"grep", `{"pattern":"TODO"}`, "Looked through files: TODO"},
		{"bash", `{"command":"assistants bots search Ada tea"}`, "Asked the other bots: search Ada tea"},
		{"ls", `{"path":"."}`, "Looked through files: ."},
		{"frobnicate", `{"zeta":"z","alpha":"first"}`, "frobnicate first"},
		{"web_search", `not json`, "Searched the web:"},
	}
	for _, c := range cases {
		if got := ToolLabel(c.name, json.RawMessage(c.args)); got != c.want {
			t.Errorf("%s %s = %q, want %q", c.name, c.args, got, c.want)
		}
	}
	long := ToolLabel("bash", json.RawMessage(`{"command":"`+strings.Repeat("x", 300)+`"}`))
	if n := len([]rune(long)); n != maxLabel || !strings.HasSuffix(long, "…") {
		t.Errorf("long label has %d runes", n)
	}
}

func TestTitleFrom(t *testing.T) {
	for in, want := range map[string]string{
		"  hello   world \n second": "hello world",
		"\n\nfirst real line":       "first real line",
		"":                          "",
		strings.Repeat("a", 100):    strings.Repeat("a", 19) + "…",
	} {
		if got := TitleFrom(in, 20); got != want {
			t.Errorf("TitleFrom(%q) = %q, want %q", in, got, want)
		}
	}
}
