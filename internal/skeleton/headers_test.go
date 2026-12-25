package skeleton

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestShippedHeadersAreYAML: pi drops a skill whose header is not valid
// YAML with a warning that nobody sees. The nutrition skill had a colon
// and a space in its description and was missing from every bot for
// days. There is no YAML parser among this module's dependencies, so
// the test holds the headers to what is safe without quotes.
func TestShippedHeadersAreYAML(t *testing.T) {
	var files []string
	for _, pattern := range []string{"../../agent/skills/*/SKILL.md", "../../agent/prompts/*.md"} {
		found, err := filepath.Glob(pattern)
		if err != nil || len(found) == 0 {
			t.Fatalf("no files at %s (%v)", pattern, err)
		}
		files = append(files, found...)
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		_, rest, ok := strings.Cut(string(data), "---\n")
		header, _, closed := strings.Cut(rest, "\n---")
		if !ok || !closed {
			t.Errorf("%s: no header", file)
			continue
		}
		for line := range strings.SplitSeq(header, "\n") {
			if why := unsafePlain(line); why != "" {
				t.Errorf("%s: %s, quote the value or write it differently: %s", file, why, line)
			}
		}
	}
}

// unsafePlain says why "key: value" is not one plain YAML line; "" when
// it is, or when the value is quoted.
func unsafePlain(line string) string {
	_, value, ok := strings.Cut(line, ": ")
	switch {
	case !ok:
		return "not a key and a value"
	case strings.HasPrefix(value, `"`) && strings.HasSuffix(value, `"`):
		return ""
	case strings.Contains(value, ": ") || strings.HasSuffix(value, ":"):
		return "a second colon"
	case strings.Contains(value, " #"):
		return "a comment sign"
	case strings.ContainsAny(value[:min(1, len(value))], "[]{}>|*&!%#`@,?-\"'"):
		return "a sign with a meaning at the start"
	}
	return ""
}
