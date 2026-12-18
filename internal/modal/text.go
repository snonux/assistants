package modal

import "unicode"

// Positions are rune indexes. These helpers never edit in place.

func clamp(i, lo, hi int) int { return max(lo, min(i, hi)) }

// clampNormal limits a cursor to a character (0..len-1; 0 for empty text).
func clampNormal(t []rune, i int) int { return clamp(i, 0, max(0, len(t)-1)) }

// replace returns t with [lo,hi) replaced by ins.
func replace(t []rune, lo, hi int, ins []rune) []rune {
	out := make([]rune, 0, len(t)-(hi-lo)+len(ins))
	out = append(out, t[:lo]...)
	out = append(out, ins...)
	return append(out, t[hi:]...)
}

// lineStart is the index of the first rune of the line holding i
// (i may be len(t), the position after the last rune).
func lineStart(t []rune, i int) int {
	i = clamp(i, 0, len(t))
	for i > 0 && t[i-1] != '\n' {
		i--
	}
	return i
}

// lineEnd is the index of the newline ending the line holding i, or len(t).
func lineEnd(t []rune, i int) int {
	i = clamp(i, 0, len(t))
	for i < len(t) && t[i] != '\n' {
		i++
	}
	return i
}

// lineIndex is the 0-based line number of position i.
func lineIndex(t []rune, i int) int {
	n := 0
	for _, r := range t[:clamp(i, 0, len(t))] {
		if r == '\n' {
			n++
		}
	}
	return n
}

// lineCount is the number of lines (an empty text has one).
func lineCount(t []rune) int { return lineIndex(t, len(t)) + 1 }

// startOfLine returns the start of line n (0-based), clamped to the last.
func startOfLine(t []rune, n int) int {
	n = clamp(n, 0, lineCount(t)-1)
	i := 0
	for ; n > 0; n-- {
		i = lineEnd(t, i) + 1
	}
	return i
}

// firstNonBlank is the first non-space rune of the line starting at ls,
// or the line's last rune when it is all blank.
func firstNonBlank(t []rune, ls int) int {
	le := lineEnd(t, ls)
	i := ls
	for i < le && (t[i] == ' ' || t[i] == '\t') {
		i++
	}
	if i >= le {
		return max(ls, le-1)
	}
	return i
}

// lastOnLine is the last character of the line holding i (a newline is
// not a character of the line); an empty line yields its own position.
func lastOnLine(t []rune, i int) int {
	ls, le := lineStart(t, i), lineEnd(t, i)
	return max(ls, le-1)
}

// column is the offset of i in its line.
func column(t []rune, i int) int { return i - lineStart(t, i) }

// atColumn is the position in line ls at column col, not past the last
// character (normal mode).
func atColumn(t []rune, ls, col int) int {
	le := lineEnd(t, ls)
	return ls + clamp(col, 0, max(0, le-ls-1))
}

// ---- words ----

// class groups runes for word motions: blank, word character, other.
// With big (W B E) every non-blank rune is one class.
func class(r rune, big bool) int {
	switch {
	case unicode.IsSpace(r):
		return 0
	case big, unicode.IsLetter(r), unicode.IsDigit(r), r == '_':
		return 1
	}
	return 2
}

// emptyLineAt reports whether the newline at j ends an empty line; vi
// treats an empty line as a word, so w and b stop on it.
func emptyLineAt(t []rune, j int) bool {
	return j < len(t) && t[j] == '\n' && (j == 0 || t[j-1] == '\n')
}

// nextWordStart is where w goes from i; len(t) when there is none.
func nextWordStart(t []rune, i int, big bool) int {
	n, j := len(t), i
	if j >= n {
		return n
	}
	if c := class(t[j], big); c != 0 {
		for j < n && class(t[j], big) == c {
			j++
		}
	}
	for j < n && class(t[j], big) == 0 {
		if j > i && emptyLineAt(t, j) {
			return j
		}
		j++
	}
	return j
}

// prevWordStart is where b goes from i.
func prevWordStart(t []rune, i int, big bool) int {
	j := min(i, len(t)) - 1
	for j >= 0 && class(t[j], big) == 0 {
		if emptyLineAt(t, j) {
			return j
		}
		j--
	}
	if j < 0 {
		return 0
	}
	c := class(t[j], big)
	for j > 0 && class(t[j-1], big) == c {
		j--
	}
	return j
}

// wordEnd is where e goes from i (the last rune of the word).
func wordEnd(t []rune, i int, big bool) int {
	n, j := len(t), i+1
	for j < n && class(t[j], big) == 0 {
		j++
	}
	if j >= n {
		return max(0, n-1)
	}
	c := class(t[j], big)
	for j+1 < n && class(t[j+1], big) == c {
		j++
	}
	return j
}

// findChar searches the line for ch, n times, from i. kind is f, t, F or
// T. repeat is set for ";": a t that already stands before ch must go
// on to the next one, not stay. It returns the target and whether ch
// was found.
func findChar(t []rune, i int, kind, ch rune, n int, repeat bool) (int, bool) {
	ls, le := lineStart(t, i), lineEnd(t, i)
	step := 1
	if kind == 'F' || kind == 'T' {
		step = -1
	}
	till := kind == 't' || kind == 'T'
	pos := i
	for k := 0; k < n; k++ {
		j := pos + step
		if till && repeat && k == 0 && j >= ls && j < le && t[j] == ch {
			j += step // already in front of it
		}
		for j >= ls && j < le && t[j] != ch {
			j += step
		}
		if j < ls || j >= le {
			return i, false
		}
		pos = j
	}
	if till {
		pos -= step
	}
	return pos, true
}

// swapCase flips the case of letters.
func swapCase(r rune) rune {
	switch {
	case unicode.IsUpper(r):
		return unicode.ToLower(r)
	case unicode.IsLower(r):
		return unicode.ToUpper(r)
	}
	return r
}
