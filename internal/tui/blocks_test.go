package tui

import (
	"strings"
	"testing"
)

func TestSplitBlocks(t *testing.T) {
	cases := []struct {
		name, in string
		done     []string
		tail     string
	}{
		{"one paragraph streaming", "Hello wor", nil, "Hello wor"},
		{"paragraph then blank: not finished yet", "Hello\n\n", nil, "Hello\n\n"},
		{"second block begun", "Hello\n\nNext", []string{"Hello"}, "Next"},
		{"code fence never splits", "Intro\n\n```go\na\n\nb\n```\n\nafter", []string{"Intro", "```go\na\n\nb\n```"}, "after"},
		{"open fence stays open", "x\n\n```\ncode\n\nmore", []string{"x"}, "```\ncode\n\nmore"},
		{"list across blank line", "- a\n\n- b\n\ntext", []string{"- a\n\n- b"}, "text"},
		{"numbered list", "1. a\n\n2. b", nil, "1. a\n\n2. b"},
		{"heading then paragraph", "# T\n\npara", []string{"# T"}, "para"},
		{"empty", "", nil, ""},
	}
	for _, c := range cases {
		done, tail := SplitBlocks(c.in)
		if strings.Join(done, "|") != strings.Join(c.done, "|") || tail != c.tail {
			t.Errorf("%s: done %q tail %q; want %q %q", c.name, done, tail, c.done, c.tail)
		}
	}
}

func TestRendererCachesAndTrims(t *testing.T) {
	r := NewRenderer(60, "notty")
	out := r.Render("# Title\n\nSome **bold** text.")
	if !strings.Contains(out, "Title") || !strings.Contains(out, "bold") || strings.HasPrefix(out, "\n") || strings.HasSuffix(out, "\n") {
		t.Errorf("render = %q", out)
	}
	if r.Render("# Title\n\nSome **bold** text.") != out {
		t.Error("same input, same output")
	}
	if GlamourStyle(true, true) != "notty" || GlamourStyle(false, true) != "dark" || GlamourStyle(false, false) != "light" {
		t.Error("style choice")
	}
}
