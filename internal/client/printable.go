package client

import "strings"

// Printable removes what could drive the terminal from text that came
// from outside: ESC (which starts CSI, OSC and every other escape
// sequence: clipboard writes, title changes, cursor moves, fake
// prompts), the other C0 controls except newline and tab, DEL, and the
// C1 controls U+0080..U+009F (8-bit forms of the same sequences).
// Everything else stays, emoji and non-Latin text included.
//
// Models quote web pages and tools echo files, so every string from a
// server or a model goes through this before it reaches a screen or
// stdout. Text that is JSON-escaped on output does not need it.
func Printable(s string) string {
	if !strings.ContainsFunc(s, isControl) {
		return s // the common case allocates nothing
	}
	return strings.Map(func(r rune) rune {
		if isControl(r) {
			return -1
		}
		return r
	}, s)
}

// isControl reports the runes Printable drops.
func isControl(r rune) bool {
	switch {
	case r == '\n' || r == '\t':
		return false
	case r < 0x20, r == 0x7f, r >= 0x80 && r <= 0x9f:
		return true
	}
	return false
}
