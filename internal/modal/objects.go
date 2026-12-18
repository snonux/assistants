package modal

// object finds a text object around position i. kind is 'i' (inner) or
// 'a' (around); ch is the object: w, a quote, or an opening or closing
// bracket (b and B are aliases for ( and {). The range is inclusive; an
// empty inner range such as in "()" has hi == lo-1.
func object(t []rune, i int, kind, ch rune) (lo, hi int, ok bool) {
	if len(t) == 0 {
		return 0, 0, false
	}
	i = clampNormal(t, i)
	switch ch {
	case 'w':
		return wordObject(t, i, kind)
	case '"', '\'', '`':
		return quoteObject(t, i, kind, ch)
	}
	open, closing, found := pairOf(ch)
	if !found {
		return 0, 0, false
	}
	return bracketObject(t, i, kind, open, closing)
}

// pairOf maps any of the characters naming a bracket pair to the pair.
func pairOf(ch rune) (open, closing rune, ok bool) {
	switch ch {
	case '(', ')', 'b':
		return '(', ')', true
	case '[', ']':
		return '[', ']', true
	case '{', '}', 'B':
		return '{', '}', true
	}
	return 0, 0, false
}

// bracketObject finds the innermost pair around i (the cursor may sit
// on a bracket itself), counting nesting.
func bracketObject(t []rune, i int, kind, open, closing rune) (lo, hi int, ok bool) {
	lo = -1
	depth := 0
	for j := i; j >= 0; j-- {
		switch {
		case t[j] == closing && j != i:
			depth++
		case t[j] == open:
			if depth == 0 {
				lo = j
			} else {
				depth--
			}
		}
		if lo >= 0 {
			break
		}
	}
	if lo < 0 {
		return 0, 0, false
	}
	depth = 0
	for j := lo + 1; j < len(t); j++ {
		switch t[j] {
		case open:
			depth++
		case closing:
			if depth == 0 {
				if kind == 'a' {
					return lo, j, true
				}
				return lo + 1, j - 1, true
			}
			depth--
		}
	}
	return 0, 0, false
}

// quoteObject pairs the quotes of the line left to right and takes the
// pair around (or after) i.
func quoteObject(t []rune, i int, kind, q rune) (lo, hi int, ok bool) {
	ls, le := lineStart(t, i), lineEnd(t, i)
	var open = -1
	for j := ls; j < le; j++ {
		if t[j] != q {
			continue
		}
		if open < 0 {
			open = j
			continue
		}
		if i <= j { // the pair that holds i, or the first one after it
			if kind == 'a' {
				return aroundQuotes(t, open, j)
			}
			return open + 1, j - 1, true
		}
		open = -1
	}
	return 0, 0, false
}

// wordObject is iw / aw. aw adds the trailing blanks, or the leading
// ones when the word ends the line.
func wordObject(t []rune, i int, kind rune) (lo, hi int, ok bool) {
	c := class(t[i], false)
	lo, hi = i, i
	for lo > 0 && t[lo-1] != '\n' && class(t[lo-1], false) == c {
		lo--
	}
	for hi+1 < len(t) && t[hi+1] != '\n' && class(t[hi+1], false) == c {
		hi++
	}
	if kind == 'i' {
		return lo, hi, true
	}
	if c == 0 { // around blanks: take the word after them too
		for hi+1 < len(t) && t[hi+1] != '\n' && class(t[hi+1], false) != 0 {
			hi++
		}
		return lo, hi, true
	}
	trail := hi
	for trail+1 < len(t) && (t[trail+1] == ' ' || t[trail+1] == '\t') {
		trail++
	}
	if trail > hi {
		return lo, trail, true
	}
	for lo > 0 && (t[lo-1] == ' ' || t[lo-1] == '\t') {
		lo--
	}
	return lo, hi, true
}

// aroundQuotes widens a quoted string to the blanks after it, or before
// it when none follow, as vim's a" does.
func aroundQuotes(t []rune, lo, hi int) (int, int, bool) {
	end := hi
	for end+1 < len(t) && (t[end+1] == ' ' || t[end+1] == '\t') {
		end++
	}
	if end > hi {
		return lo, end, true
	}
	for lo > 0 && (t[lo-1] == ' ' || t[lo-1] == '\t') {
		lo--
	}
	return lo, hi, true
}
