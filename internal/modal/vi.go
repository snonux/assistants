package modal

// Vi key set. Supported, as in the shared spec:
//
//	motions   h l j k  w b e  W B E  0 ^ $  gg G  f t F T  ;
//	insert    i a I A o O          change  s S C cc c{motion}
//	delete    x X D dd d{motion}   yank    yy Y y{motion}
//	put       p P                  other   r{char} J u Ctrl-r .
//	objects   iw aw  i" a"  i( a( ) b  i[ a[  i{ a{ B   (after an operator or in visual)
//	visual    v V with all motions; d x y c s; Esc or v leaves
//
// "." repeats the last simple change: an operator with a motion or text
// object, x X D C s S, p P, r, J, and the insert commands with the text
// typed. It does not repeat visual-mode commands. Counts work before and
// between operator and motion (3w, 2dd, d3w, 2d3w).

type motionKind int

const (
	exclusive motionKind = iota
	inclusive
	linewise
)

// execVi runs a parsed command. text is the keys as typed, kept for ".".
func execVi(s State, c cmd, text string) State {
	if s.Mode == Visual || s.Mode == VisualLine {
		return execViVisual(s, c)
	}
	keepWant := c.key == "j" || c.key == "k"
	s, changed := viNormal(s, c)
	if !keepWant {
		s.want = -1
	}
	switch {
	case s.replaying || !changed:
	case s.Mode == Insert:
		s.rec = text // the change ends, and is saved, when insert mode does
	default:
		s.last = change{cmd: text}
	}
	return s
}

// viNormal runs a normal-mode command and reports whether it changed
// text or entered insert mode (so "." can repeat it).
func viNormal(s State, c cmd) (State, bool) {
	if c.line {
		return viLineOp(s, c.op, c.count())
	}
	if c.op != 0 {
		return viOpMotion(s, c)
	}
	if op, key, ok := viShortcut(c.key); ok { // x X D C s S Y are operator shortcuts
		c.op, c.key = op, key
		if c.key == "" {
			return viLineOp(s, c.op, c.count())
		}
		return viOpMotion(s, c)
	}
	if t, kind, ok := viMotion(&s, c.key, c.count(), c.hasCount(), false); ok {
		_ = kind
		s.Cursor, s.Anchor = clampNormal(s.Text, t), clampNormal(s.Text, t)
		return s, false
	}
	return viOther(s, c)
}

// viShortcut maps the one-letter commands that are an operator plus a
// motion: x is dl, X is dh, D is d$, C is c$, s is cl, S is cc, Y is yy.
func viShortcut(key string) (op rune, motion string, ok bool) {
	switch key {
	case "x":
		return 'd', "l", true
	case "X":
		return 'd', "h", true
	case "D":
		return 'd', "$", true
	case "C":
		return 'c', "$", true
	case "s":
		return 'c', "l", true
	case "S":
		return 'c', "", true
	case "Y":
		return 'y', "", true
	}
	return 0, "", false
}

// viMotion computes where a motion goes. forOp is set when an operator
// will use the range: a few motions differ then (dw stops at the end of
// the line, dl may take the last character).
func viMotion(s *State, key string, n int, has, forOp bool) (int, motionKind, bool) {
	t, c := s.Text, s.Cursor
	if len(t) == 0 && key != "gg" && key != "G" {
		return 0, exclusive, false
	}
	switch key {
	case "h":
		return max(lineStart(t, c), c-n), exclusive, true
	case "l":
		if forOp {
			return min(lineEnd(t, c), c+n), exclusive, true
		}
		return min(lastOnLine(t, c), c+n), exclusive, true
	case "j", "k":
		return viVertical(s, key == "j", n)
	case "w", "W":
		return viWordForward(t, c, n, key == "W", forOp), exclusive, true
	case "b", "B":
		for ; n > 0; n-- {
			c = prevWordStart(t, c, key == "B")
		}
		return c, exclusive, true
	case "e", "E":
		for ; n > 0; n-- {
			c = wordEnd(t, c, key == "E")
		}
		return c, inclusive, true
	case "0":
		return lineStart(t, c), exclusive, true
	case "^":
		return firstNonBlank(t, lineStart(t, c)), exclusive, true
	case "$":
		line := min(lineIndex(t, c)+n-1, lineCount(t)-1)
		return lastOnLine(t, startOfLine(t, line)), inclusive, true
	case "gg", "G":
		return viGoto(t, key == "G", n, has), linewise, true
	}
	return viFind(s, key, n)
}

// viGoto handles gg and G: with a count they go to that line, else gg
// goes to the first and G to the last.
func viGoto(t []rune, last bool, n int, has bool) int {
	line := 0
	switch {
	case has:
		line = n - 1
	case last:
		line = lineCount(t) - 1
	}
	return firstNonBlank(t, startOfLine(t, line))
}

// viVertical is j / k with the sticky column.
func viVertical(s *State, down bool, n int) (int, motionKind, bool) {
	t, c := s.Text, s.Cursor
	if s.want < 0 {
		s.want = column(t, c)
	}
	line := lineIndex(t, c)
	if down {
		line += n
	} else {
		line -= n
	}
	if line < 0 || line >= lineCount(t) {
		return c, linewise, false
	}
	return atColumn(t, startOfLine(t, line), s.want), linewise, true
}

func viWordForward(t []rune, c, n int, big, forOp bool) int {
	for ; n > 0; n-- {
		next := nextWordStart(t, c, big)
		if forOp && n == 1 && lineIndex(t, next) > lineIndex(t, c) {
			next = lineEnd(t, c) // dw on the last word keeps the line break
		}
		c = next
	}
	return c
}

// viFind handles f t F T and ; and remembers the search.
func viFind(s *State, key string, n int) (int, motionKind, bool) {
	r := []rune(key)
	repeat := false
	switch {
	case key == ";":
		if s.find.kind == 0 {
			return s.Cursor, exclusive, false
		}
		r, repeat = []rune{s.find.kind, s.find.ch}, true
	case len(r) == 2 && (r[0] == 'f' || r[0] == 't' || r[0] == 'F' || r[0] == 'T'):
		s.find = findState{kind: r[0], ch: r[1]}
	default:
		return s.Cursor, exclusive, false
	}
	pos, ok := findChar(s.Text, s.Cursor, r[0], r[1], n, repeat)
	kind := inclusive
	if r[0] == 'F' || r[0] == 'T' {
		kind = exclusive
	}
	return pos, kind, ok
}

// ---- operators ----

// viLineOp is dd, cc, yy: n whole lines from the cursor line.
func viLineOp(s State, op rune, n int) (State, bool) {
	t := s.Text
	first := lineIndex(t, s.Cursor)
	last := min(first+n-1, lineCount(t)-1)
	lo, hi := startOfLine(t, first), lineEnd(t, startOfLine(t, last))
	return applyOp(s, op, lo, hi, true)
}

// viOpMotion is an operator followed by a motion or a text object.
func viOpMotion(s State, c cmd) (State, bool) {
	t := s.Text
	if kr := []rune(c.key); len(kr) == 2 && (kr[0] == 'i' || kr[0] == 'a') {
		lo, hi, ok := object(t, s.Cursor, kr[0], kr[1])
		if !ok {
			return s, false
		}
		return applyOp(s, c.op, lo, hi+1, false)
	}
	key := c.key
	if c.op == 'c' && (key == "w" || key == "W") && s.Cursor < len(t) && class(t[s.Cursor], false) != 0 {
		// cw changes the word, not the blanks after it: to the end of
		// this word, then to the end of each further one.
		end := changeWordEnd(t, s.Cursor, key == "W", c.count())
		return applyOp(s, 'c', s.Cursor, end+1, false)
	}
	target, kind, ok := viMotion(&s, key, c.count(), c.hasCount(), true)
	if !ok {
		return s, false
	}
	lo, hi := min(s.Cursor, target), max(s.Cursor, target)
	switch kind {
	case inclusive:
		if hi < len(t) && t[hi] != '\n' {
			hi++
		}
	case linewise:
		lo, hi = lineStart(t, lo), lineEnd(t, hi)
	}
	return applyOp(s, c.op, lo, hi, kind == linewise)
}

// changeWordEnd is the last character cw takes: the end of the word the
// cursor is in (even when it stands on its last character), then n-1
// more words.
func changeWordEnd(t []rune, c int, big bool, n int) int {
	cl := class(t[c], big)
	for c+1 < len(t) && class(t[c+1], big) == cl {
		c++
	}
	for ; n > 1; n-- {
		c = wordEnd(t, c, big)
	}
	return c
}

// applyOp applies d, c or y to [lo,hi) (hi exclusive). linewise takes
// whole lines: lo is a line start and hi the end of the last line.
func applyOp(s State, op rune, lo, hi int, linewise bool) (State, bool) {
	t := s.Text
	reg := append([]rune(nil), t[lo:hi]...)
	if linewise {
		reg = append(reg, '\n')
	}
	s.Register, s.RegLine = reg, linewise
	if op == 'y' {
		if linewise {
			s.Cursor = atColumn(t, lo, column(t, s.Cursor))
		} else {
			s.Cursor = clampNormal(t, lo)
		}
		s.Anchor = s.Cursor
		return s, false
	}
	s.checkpoint()
	if linewise && op == 'd' {
		lo, hi = lineRemoveRange(t, lo, hi)
	}
	s.Text = replace(t, lo, hi, nil)
	if op == 'c' {
		return enterInsert(s, lo), true
	}
	s.Cursor = clampNormal(s.Text, lo)
	if linewise {
		s.Cursor = firstNonBlank(s.Text, lineStart(s.Text, lo))
	}
	s.Anchor = s.Cursor
	return s, true
}

// lineRemoveRange widens [lo,hi) over a line break so that deleting
// whole lines leaves no empty line behind: the break after the lines, or,
// at the end of the text, the one before them.
func lineRemoveRange(t []rune, lo, hi int) (int, int) {
	if hi < len(t) {
		return lo, hi + 1
	}
	return max(0, lo-1), hi
}

// ---- the other normal-mode commands ----

func viOther(s State, c cmd) (State, bool) {
	n := c.count()
	switch c.key {
	case "i":
		return viInsert(s, s.Cursor), true
	case "a":
		return viInsert(s, min(s.Cursor+1, len(s.Text))), true
	case "I":
		return viInsert(s, firstNonBlank(s.Text, lineStart(s.Text, s.Cursor))), true
	case "A":
		return viInsert(s, lineEnd(s.Text, s.Cursor)), true
	case "o", "O":
		return viOpenLine(s, c.key == "o"), true
	case "p", "P":
		return viPut(s, c.key == "p", n)
	case "J":
		return viJoin(s, n)
	case "u":
		return undo(s), false
	case "v":
		s.Mode, s.Anchor = Visual, s.Cursor
		return s, false
	case "V":
		s.Mode, s.Anchor = VisualLine, s.Cursor
		return s, false
	case ".":
		return viRepeat(s), false
	}
	if kr := []rune(c.key); len(kr) == 2 && kr[0] == 'r' {
		return viReplace(s, kr[1], n)
	}
	return s, false
}

func viInsert(s State, pos int) State {
	s.checkpoint()
	return enterInsert(s, pos)
}

func viOpenLine(s State, below bool) State {
	t := s.Text
	s.checkpoint()
	at := lineStart(t, s.Cursor)
	if below {
		at = lineEnd(t, s.Cursor)
	}
	s.Text = replace(t, at, at, []rune{'\n'})
	if below {
		at++
	}
	return enterInsert(s, at)
}

// viPut is p / P: after or before the cursor, or below or above the
// line for a register of whole lines.
func viPut(s State, after bool, n int) (State, bool) {
	if len(s.Register) == 0 {
		return s, false
	}
	t := s.Text
	s.checkpoint()
	var ins []rune
	for i := 0; i < n; i++ {
		ins = append(ins, s.Register...)
	}
	var at, cursor int
	if s.RegLine {
		at, ins, cursor = linePutAt(t, s.Cursor, after, ins)
	} else {
		at = s.Cursor
		if after && len(t) > 0 {
			at++
		}
		cursor = at + len(ins) - 1
	}
	s.Text = replace(t, at, at, ins)
	s.Cursor = clampNormal(s.Text, cursor)
	if s.RegLine {
		s.Cursor = firstNonBlank(s.Text, lineStart(s.Text, s.Cursor))
	}
	s.Anchor = s.Cursor
	return s, true
}

// linePutAt returns where whole lines go, the text to insert there and
// where the first put line starts. Below the last line, which has no
// newline of its own, the lines get a leading break instead of a
// trailing one.
func linePutAt(t []rune, cursor int, after bool, ins []rune) (at int, text []rune, first int) {
	if !after {
		at = lineStart(t, cursor)
		return at, ins, at
	}
	le := lineEnd(t, cursor)
	if le >= len(t) {
		return len(t), append([]rune{'\n'}, ins[:len(ins)-1]...), len(t) + 1
	}
	return le + 1, ins, le + 1
}

// viReplace is r{char}: replace n characters from the cursor.
func viReplace(s State, ch rune, n int) (State, bool) {
	t, c := s.Text, s.Cursor
	if len(t) == 0 || c+n > lineEnd(t, c) {
		return s, false
	}
	s.checkpoint()
	nt := append([]rune(nil), t...)
	for i := 0; i < n; i++ {
		nt[c+i] = ch
	}
	s.Text, s.Cursor, s.Anchor = nt, c+n-1, c+n-1
	return s, true
}

// viJoin is J: join n lines (at least two) into one, with one space.
func viJoin(s State, n int) (State, bool) {
	n = max(n, 2)
	if lineEnd(s.Text, s.Cursor) >= len(s.Text) {
		return s, false
	}
	s.checkpoint()
	s.Text, s.Cursor = joinLines(s.Text, s.Cursor, n-1)
	s.Anchor = s.Cursor
	return s, true
}

// joinLines joins the line holding pos with the following `times`
// lines. Leading blanks of a joined line go, and one space separates the
// parts unless either side is empty, or the line already ends in a blank.
// It returns the text and the position of the last join.
func joinLines(t []rune, pos, times int) ([]rune, int) {
	cursor := pos
	for ; times > 0; times-- {
		le := lineEnd(t, pos)
		if le >= len(t) {
			break
		}
		next := le + 1
		for next < len(t) && (t[next] == ' ' || t[next] == '\t') {
			next++
		}
		sep := []rune{' '}
		ls := lineStart(t, pos)
		if le == ls || next >= len(t) || t[next] == '\n' || t[le-1] == ' ' || t[le-1] == '\t' {
			sep = nil
		}
		t = replace(t, le, next, sep)
		cursor = le
	}
	return t, clampNormal(t, cursor)
}

// viRepeat is ".": the last change again, with the text it inserted.
func viRepeat(s State) State {
	if s.last.cmd == "" {
		return s
	}
	last := s.last
	s.replaying = true
	s.Pending = ""
	s = Feed(s, last.cmd)
	if s.Mode == Insert {
		s.Text = replace(s.Text, s.Cursor, s.Cursor, last.ins)
		s.Cursor += len(last.ins)
		s = leaveInsert(s)
	}
	s.replaying = false
	s.last = last
	return s
}

// ---- visual mode ----

func execViVisual(s State, c cmd) State {
	key := c.key
	if t, _, ok := viMotion(&s, key, c.count(), c.hasCount(), false); ok {
		s.Cursor = clampNormal(s.Text, t)
		if key != "j" && key != "k" {
			s.want = -1
		}
		return s
	}
	if kr := []rune(key); len(kr) == 2 && (kr[0] == 'i' || kr[0] == 'a') {
		if lo, hi, ok := object(s.Text, s.Cursor, kr[0], kr[1]); ok && hi >= lo {
			s.Anchor, s.Cursor = lo, hi
		}
		return s
	}
	switch key {
	case "v":
		return toggleVisual(s, Visual)
	case "V":
		return toggleVisual(s, VisualLine)
	case "d", "x", "y", "c", "s":
		return viVisualOp(s, key)
	}
	return s
}

func toggleVisual(s State, m Mode) State {
	if s.Mode == m {
		s.Mode, s.Anchor = Normal, s.Cursor
	} else {
		s.Mode = m
	}
	return s
}

// viVisualOp applies an operator to the selection and leaves visual mode.
func viVisualOp(s State, key string) State {
	op := map[string]rune{"d": 'd', "x": 'd', "y": 'y', "c": 'c', "s": 'c'}[key]
	lo, hi := s.Selection()
	if len(s.Text) == 0 || hi < lo {
		s.Mode = Normal
		return s
	}
	line := s.Mode == VisualLine
	s.Mode = Normal
	if line {
		lo, hi = lineStart(s.Text, lo), lineEnd(s.Text, hi)
		out, _ := applyOp(s, op, lo, hi, true)
		return out
	}
	out, _ := applyOp(s, op, lo, hi+1, false)
	return out
}
