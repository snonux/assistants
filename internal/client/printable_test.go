package client

import "testing"

func TestPrintable(t *testing.T) {
	for name, c := range map[string]struct{ in, want string }{
		"plain":          {"hello, world", "hello, world"},
		"newline, tab":   {"a\nb\tc", "a\nb\tc"},
		"osc 52":         {"x\x1b]52;c;ZXZpbA==\x07y", "x]52;c;ZXZpbA==y"},
		"csi":            {"\x1b[2J\x1b[1;1Hboo", "[2J[1;1Hboo"},
		"title with st":  {"\x1b]0;pwned\x1b\\ok", "]0;pwned\\ok"},
		"c0":             {"a\x00b\x01c\x08d\re\x0bf\x0cg", "abcdefg"},
		"del":            {"a\x7fb", "ab"},
		"c1":             {"a\u0080b\u009bc\u009fd\u00a0e", "abcd\u00a0e"}, // NBSP stays
		"emoji, scripts": {"héllo 👩‍💻 日本語 Ωmega", "héllo 👩‍💻 日本語 Ωmega"},
		"empty":          {"", ""},
	} {
		if got := Printable(c.in); got != c.want {
			t.Errorf("%s: Printable(%q) = %q, want %q", name, c.in, got, c.want)
		}
	}
}
