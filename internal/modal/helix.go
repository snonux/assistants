package modal

// Helix key set: every motion selects, actions work on the selection.
//
//	motions  h l j k (collapse to one character and move)
//	         w b e W B E (select to the next word start / previous word
//	         start / word end), f t F T {char}, gh gl gs, gg ge,
//	         x (select the line, again extends), % (all), ; (collapse),
//	         Alt-; (flip anchor and cursor)
//	select   v toggles extend mode: motions extend instead of replace
//	actions  i a I A o O  d c y  D  p P  r{char}  u U  J  ~
//	match    mi{c} ma{c} for ( [ { " ' and w
//
// I goes to the first non-blank of the line, as in Helix itself.
// D deletes from the cursor to the end of the line (Vi's D; Helix has it
// as kill_to_line_end, which people bind to D).
// There is no "." in Helix mode (the spec lists it for Vi only).

// execHelix runs one parsed command.
func execHelix(s State, c cmd, _ string) State {
	extend := s.Mode == Select
	wasWord := s.fromWord
	s.fromWord = false
	if a, cur, word, ok := helixMotion(&s, c, wasWord); ok {
		s.fromWord = word
		if !extend {
			s.Anchor = a
		}
		s.Cursor = cur
		return s
	}
	return helixAction(s, c)
}

// helixMotion computes the new selection of a motion: where the anchor
// goes when not extending, where the cursor goes, and whether it was a
// word motion (a second w then starts after the selection).
func helixMotion(s *State, c cmd, wasWord bool) (anchor, cursor int, word, ok bool) {
	t, cur, n := s.Text, s.Cursor, c.count()
	if len(t) == 0 {
		return 0, 0, false, c.key == "%" || c.key == ";"
	}
	switch c.key {
	case "h":
		p := max(lineStart(t, cur), cur-n)
		return p, p, false, true
	case "l":
		p := min(lastOnLine(t, cur), cur+n)
		return p, p, false, true
	case "j", "k":
		p, _, ok := viVertical(s, c.key == "j", n)
		if !ok {
			return cur, cur, false, true
		}
		return p, p, false, true
	case "w", "W", "b", "B", "e", "E":
		a, p, ok := helixWord(s, c.key, n, wasWord)
		return a, p, true, ok
	case "gh", "gl", "gs", "gg", "ge":
		p := gotoTarget(t, c.key, n, c.hasCount(), cur)
		return p, p, false, true
	case "x":
		a, p := helixLines(s, n)
		return a, p, false, true
	case "%":
		return 0, len(t) - 1, false, true
	case ";":
		return cur, cur, false, true
	}
	return helixFind(s, c.key, n)
}

// helixWord selects with w, b, e and their WORD forms. After a word
// motion the selection ends on the last character it took, so the next
// motion starts one further on.
func helixWord(s *State, key string, n int, wasWord bool) (anchor, cursor int, ok bool) {
	t, cur := s.Text, s.Cursor
	big := key == "W" || key == "B" || key == "E"
	start := cur
	if wasWord && s.Cursor >= s.Anchor && cur+1 < len(t) {
		start = cur + 1
	}
	switch key {
	case "w", "W":
		p := start
		for i := 0; i < n; i++ {
			p = nextWordStart(t, p, big)
		}
		return start, clamp(p-1, start, len(t)-1), true
	case "b", "B":
		p := cur
		for i := 0; i < n; i++ {
			p = prevWordStart(t, p, big)
		}
		return cur, p, true
	}
	p := start - 1
	for i := 0; i < n; i++ {
		p = wordEnd(t, p, big)
	}
	return start, p, true
}

// gotoTarget is gh gl gs gg ge: positions in the line or the text.
func gotoTarget(t []rune, key string, n int, has bool, cur int) int {
	switch key {
	case "gh":
		return lineStart(t, cur)
	case "gl":
		return lastOnLine(t, cur)
	case "gs":
		return firstNonBlank(t, lineStart(t, cur))
	case "ge":
		return len(t) - 1
	}
	if has { // gg with a count goes to that line
		return startOfLine(t, n-1)
	}
	return 0
}

// helixLines is x: select the line, or when whole lines are selected
// already, extend by the next line.
func helixLines(s *State, n int) (anchor, cursor int) {
	t := s.Text
	lo, hi := min(s.Anchor, s.Cursor), max(s.Anchor, s.Cursor)
	anchor, cursor = lineStart(t, lo), lineEndChar(t, hi)
	if lo == lineStart(t, lo) && (t[hi] == '\n' || hi == len(t)-1) && hi+1 < len(t) {
		cursor = lineEndChar(t, hi+1) // already whole lines: take the next one
		anchor = lo
	}
	for ; n > 1 && cursor+1 < len(t); n-- {
		cursor = lineEndChar(t, cursor+1)
	}
	return anchor, cursor
}

// lineEndChar is the newline ending the line of i, or the last
// character when the line is the last: the line as a selection includes
// its break, so deleting it leaves no empty line.
func lineEndChar(t []rune, i int) int { return min(lineEnd(t, i), len(t)-1) }

// helixFind is f t F T: select from the cursor to the character.
func helixFind(s *State, key string, n int) (anchor, cursor int, word, ok bool) {
	r := []rune(key)
	if len(r) != 2 || (r[0] != 'f' && r[0] != 't' && r[0] != 'F' && r[0] != 'T') {
		return 0, 0, false, false
	}
	pos, found := findChar(s.Text, s.Cursor, r[0], r[1], n, false)
	if !found {
		return s.Cursor, s.Cursor, false, true // no match: the selection stays put
	}
	return s.Cursor, pos, false, true
}

// ---- actions ----

func helixAction(s State, c cmd) State {
	switch c.key {
	case "v":
		if s.Mode == Select {
			s.Mode = Normal
		} else {
			s.Mode = Select
		}
		return s
	case "u":
		return undo(s)
	case "U":
		return redo(s)
	case "d", "c", "y":
		return helixOp(s, rune(c.key[0]))
	case "D":
		return helixKillLine(s)
	case "p", "P":
		return helixPut(s, c.key == "p")
	case "J":
		return helixJoin(s)
	case "~":
		return helixTransform(s, swapCase)
	case "i", "a", "I", "A", "o", "O":
		return helixInsert(s, c.key)
	}
	if kr := []rune(c.key); len(kr) == 2 && kr[0] == 'r' {
		return helixTransform(s, func(rune) rune { return kr[1] })
	}
	if kr := []rune(c.key); len(kr) == 3 && kr[0] == 'm' {
		return helixMatch(s, c.key)
	}
	return s
}

// leaveSelect ends extend mode after an action.
func (s State) leaveSelect() State {
	if s.Mode == Select {
		s.Mode = Normal
	}
	return s
}

// wholeLines reports whether [lo,hi] is made of complete lines.
func wholeLines(t []rune, lo, hi int) bool {
	return lo == lineStart(t, lo) && (t[hi] == '\n' || hi == len(t)-1)
}

// helixOp is d, c, y on the selection.
func helixOp(s State, op rune) State {
	if len(s.Text) == 0 {
		if op == 'c' {
			return viInsert(s, 0)
		}
		return s
	}
	lo, hi := s.Selection()
	s.Register = append([]rune(nil), s.Text[lo:hi+1]...)
	s.RegLine = wholeLines(s.Text, lo, hi)
	s = s.leaveSelect()
	if op == 'y' {
		return s
	}
	s.checkpoint()
	s.Text = replace(s.Text, lo, hi+1, nil)
	if op == 'c' {
		return enterInsert(s, lo)
	}
	s.Cursor = clampNormal(s.Text, lo)
	s.Anchor = s.Cursor
	return s
}

// helixKillLine is D: delete from the start of the selection (the
// cursor, when it is one character) to the end of the line the
// selection ends in, so that nothing selected survives. The line break
// stays; on it or on an empty line there is nothing to delete, and no
// undo step is made. The count is ignored, as in Helix's
// kill_to_line_end.
func helixKillLine(s State) State {
	s = s.leaveSelect()
	if len(s.Text) == 0 {
		return s
	}
	lo, hi := s.Selection()
	end := lineEnd(s.Text, hi)
	if end <= lo {
		return s
	}
	s.Register = append([]rune(nil), s.Text[lo:end]...)
	s.RegLine = false
	s.checkpoint()
	s.Text = replace(s.Text, lo, end, nil)
	s.Cursor = clampNormal(s.Text, lo)
	s.Anchor = s.Cursor
	return s
}

// helixPut is p / P: paste after or before the selection, and select
// what was pasted.
func helixPut(s State, after bool) State {
	if len(s.Register) == 0 {
		return s
	}
	t := s.Text
	lo, hi := s.Selection()
	if len(t) == 0 {
		lo, hi = 0, -1
	}
	reg := s.Register
	at, first := lo, lo
	switch {
	case s.RegLine:
		at, reg, first = linePutAt(t, max(hi, 0), after, reg)
	case after:
		at, first = hi+1, hi+1
	}
	s.checkpoint()
	s.Text = replace(t, at, at, reg)
	s.Anchor, s.Cursor = first, max(first, at+len(reg)-1)
	return s.leaveSelect()
}

// helixInsert is i a I A o O.
func helixInsert(s State, key string) State {
	t := s.Text
	lo, hi := s.Selection()
	s.checkpoint()
	switch key {
	case "i":
		return enterInsert(s, lo)
	case "a":
		return enterInsert(s, hi+1)
	case "I":
		return enterInsert(s, firstNonBlank(t, lineStart(t, lo)))
	case "A":
		return enterInsert(s, lineEnd(t, max(hi, 0)))
	}
	at := lineStart(t, lo)
	if key == "o" {
		at = lineEnd(t, max(hi, 0))
	}
	s.Text = replace(t, at, at, []rune{'\n'})
	if key == "o" {
		at++
	}
	return enterInsert(s, at)
}

// helixTransform maps every selected character (r and ~); line breaks
// stay.
func helixTransform(s State, f func(rune) rune) State {
	if len(s.Text) == 0 {
		return s
	}
	lo, hi := s.Selection()
	s.checkpoint()
	nt := append([]rune(nil), s.Text...)
	for i := lo; i <= hi; i++ {
		if nt[i] != '\n' {
			nt[i] = f(nt[i])
		}
	}
	s.Text = nt
	return s.leaveSelect()
}

// helixJoin is J: join the selected lines, or the line with the next.
func helixJoin(s State) State {
	if len(s.Text) == 0 {
		return s
	}
	lo, hi := s.Selection()
	times := max(1, lineIndex(s.Text, hi)-lineIndex(s.Text, lo))
	if lineEnd(s.Text, lo) >= len(s.Text) {
		return s
	}
	s.checkpoint()
	s.Text, s.Cursor = joinLines(s.Text, lo, times)
	s.Anchor = s.Cursor
	return s.leaveSelect()
}

// helixMatch is mi{c} / ma{c}: select inside or around a pair or word.
func helixMatch(s State, key string) State {
	r := []rune(key)
	lo, hi, ok := object(s.Text, s.Cursor, r[1], r[2])
	if !ok || hi < lo || (r[1] != 'i' && r[1] != 'a') {
		return s
	}
	s.Anchor, s.Cursor = lo, hi
	return s
}
