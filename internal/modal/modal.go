// Package modal is the editing core for the "Vi" and "Helix" key sets of
// the message composer. It is pure: a function (state, key) -> state
// over a rune slice, with no terminal or UI imports, so one table of
// tests covers every key. The web UI and the Android app implement the
// same spec; keep the key sets identical. The TUI binds it to its
// composer in internal/tui.
//
// Text is a []rune: a position is a code point, so a character outside
// the BMP is never split. Grapheme clusters (an emoji with a joiner) are
// several positions; that is the "at least code points" level of the spec.
//
// The model: Cursor is a position on a character (0..len-1) in the
// modes other than Insert, where it is an insertion point (0..len).
// A selection is Anchor..Cursor, both inclusive, in either order.
package modal

// Keyset says which key bindings apply.
type Keyset int

// The two modal key sets (standard editing needs no core).
const (
	Vi Keyset = iota
	Helix
)

// Mode is the editing mode. Visual is Vi's characterwise visual mode and
// VisualLine its linewise one; Select is Helix's extend mode.
type Mode int

// The modes.
const (
	Insert Mode = iota
	Normal
	Visual
	VisualLine
	Select
)

// Key is one key press. R is the character for a plain key; Esc is the
// escape key; Ctrl and Alt mark chords (Ctrl+R is {R:'r', Ctrl:true}).
// In insert mode '\n' inserts a newline and '\b' (or DEL) deletes
// backwards; the TUI types through its text area instead and tells the
// core with SyncText.
type Key struct {
	R         rune
	Ctrl, Alt bool
	Esc       bool
}

// Esc is the escape key.
var Esc = Key{Esc: true}

// R makes a plain character key.
func R(r rune) Key { return Key{R: r} }

type snapshot struct {
	text   []rune
	cursor int
}

// change is the last repeatable command for ".": the keys that started
// it and the text typed in the insert mode it ended in.
type change struct {
	cmd string
	ins []rune
}

// State is the whole editor state. Treat it as a value: Handle returns a
// new State, and slices are never edited in place, so older states
// (undo snapshots, test fixtures) stay valid.
type State struct {
	Keys           Keyset
	Mode           Mode
	Text           []rune
	Anchor, Cursor int
	// Pending holds a half-typed command ("2d", "g", "mi") for the
	// mode indicator.
	Pending string
	// Register is the unnamed register; RegLine says it holds whole
	// lines (p then opens a line instead of inserting inline).
	Register []rune
	RegLine  bool

	undo, redo []snapshot
	last       change
	rec        string // command being recorded for "." while its insert mode runs
	insFrom    int    // where the current insert session began
	want       int    // sticky column for j/k, -1 when unset
	find       findState
	fromWord   bool // Helix: the selection came from a word motion
	replaying  bool
}

// findState remembers the last f/t/F/T for ";".
type findState struct {
	kind rune // 'f', 't', 'F', 'T'; 0 when none
	ch   rune
}

// New returns an empty editor in insert mode, so typing works at once.
func New(keys Keyset) State { return State{Keys: keys, Mode: Insert, want: -1} }

// NewText is New with initial text and the cursor at its end.
func NewText(keys Keyset, text string) State {
	s := New(keys)
	s.Text = []rune(text)
	s.Cursor, s.Anchor = len(s.Text), len(s.Text)
	return s
}

// String is the text.
func (s State) String() string { return string(s.Text) }

// Indicator is the text of the mode indicator: NORMAL / INSERT / VISUAL
// for Vi, NOR / INS / SEL for Helix, then the pending count or operator.
func (s State) Indicator() string {
	names := [...][5]string{
		Vi:    {"INSERT", "NORMAL", "VISUAL", "VISUAL", "VISUAL"},
		Helix: {"INS", "NOR", "NOR", "NOR", "SEL"},
	}
	out := names[s.Keys][s.Mode]
	if s.Pending != "" {
		out += " " + s.Pending
	}
	return out
}

// Selection returns the selected range as inclusive positions. In
// insert mode, and for empty text, the range is empty (hi < lo).
func (s State) Selection() (lo, hi int) {
	if s.Mode == Insert || len(s.Text) == 0 {
		return s.Cursor, s.Cursor - 1
	}
	lo, hi = min(s.Anchor, s.Cursor), max(s.Anchor, s.Cursor)
	if s.Mode == VisualLine {
		lo, hi = lineStart(s.Text, lo), lineEnd(s.Text, hi)
		hi = min(hi, len(s.Text)-1)
	}
	return lo, min(hi, len(s.Text)-1)
}

// SetText replaces the text from outside (the editor returned, a
// restored message) and keeps the state valid. In insert mode the
// cursor goes to the end, as when typing continues.
func (s State) SetText(text string) State {
	s.Text = []rune(text)
	s.Pending = ""
	if s.Mode == Insert {
		s.Cursor = len(s.Text)
	} else {
		s.Cursor = clampNormal(s.Text, s.Cursor)
	}
	s.Anchor = min(s.Anchor, max(0, len(s.Text)-1))
	if s.Mode == Insert {
		s.Anchor = s.Cursor
	}
	return s
}

// SyncText tells the core what the host's text field holds after the
// host edited it itself in insert mode (typing, IME, paste). The core
// keeps no copy of those keystrokes; "." later uses the difference
// between the cursor at the start of the session and now.
func (s State) SyncText(text []rune, cursor int) State {
	s.Text, s.Cursor, s.Anchor = text, clamp(cursor, 0, len(text)), clamp(cursor, 0, len(text))
	return s
}

// Reset returns to insert mode with no text, as after a message was
// sent. The register and the undo history of the next message start over.
func (s State) Reset() State {
	reg, line := s.Register, s.RegLine
	n := New(s.Keys)
	n.Register, n.RegLine = reg, line
	return n
}

// Handle feeds one key. The bool says whether the core used the key: it
// is false for Esc in plain normal mode (the host keeps its own Esc
// meaning there) and for keys the core does not know in insert mode.
func Handle(s State, k Key) (State, bool) {
	if s.Mode == Insert {
		return handleInsert(s, k)
	}
	return handleNormal(s, k)
}

// Feed runs a string of keys through Handle; it is the way tests and
// ".", which replays recorded keys, write a key sequence. ESC (0x1b) is
// the Escape key, 0x12 is Ctrl-R and U+E001 is Alt-;.
func Feed(s State, keys string) State {
	for _, r := range keys {
		k := R(r)
		switch r {
		case 0x1b:
			k = Esc
		case 0x12: // Ctrl-R
			k = Key{R: 'r', Ctrl: true}
		case '': // Alt-;, which has no character of its own
			k = Key{R: ';', Alt: true}
		}
		s, _ = Handle(s, k)
	}
	return s
}

func handleInsert(s State, k Key) (State, bool) {
	switch {
	case k.Esc:
		return leaveInsert(s), true
	case k.Ctrl || k.Alt:
		return s, false
	case k.R == '\b' || k.R == 0x7f:
		if s.Cursor > 0 {
			s.Text = replace(s.Text, s.Cursor-1, s.Cursor, nil)
			s.Cursor--
		}
		s.Anchor = s.Cursor
		return s, true
	case k.R != 0:
		s.Text = replace(s.Text, s.Cursor, s.Cursor, []rune{k.R})
		s.Cursor++
		s.Anchor = s.Cursor
		return s, true
	}
	return s, false
}

// enterInsert starts an insert session at pos. The undo checkpoint is
// taken by the caller when the command changes text before it.
func enterInsert(s State, pos int) State {
	s.Mode, s.Pending, s.want = Insert, "", -1
	s.Cursor, s.Anchor, s.insFrom = clamp(pos, 0, len(s.Text)), clamp(pos, 0, len(s.Text)), clamp(pos, 0, len(s.Text))
	return s
}

// leaveInsert ends the insert session: the typed text is saved for ".",
// an undo checkpoint that changed nothing is dropped, and the cursor
// steps back onto the last typed character, as in vi and Helix.
func leaveInsert(s State) State {
	if s.rec != "" && !s.replaying {
		var ins []rune
		if s.Cursor >= s.insFrom && s.insFrom <= len(s.Text) {
			ins = append(ins, s.Text[s.insFrom:s.Cursor]...)
		}
		s.last = change{cmd: s.rec, ins: ins}
	}
	s.rec = ""
	if n := len(s.undo); n > 0 && string(s.undo[n-1].text) == string(s.Text) {
		s.undo = s.undo[:n-1] // nothing changed: no undo step
	}
	s.Mode = Normal
	s.Cursor = clampNormal(s.Text, s.Cursor-1)
	s.Anchor = s.Cursor
	return s
}

// checkpoint saves the state before a change so u can return to it.
func (s *State) checkpoint() {
	s.undo = append(s.undo, snapshot{text: s.Text, cursor: s.Cursor})
	s.redo = nil
}

func undo(s State) State {
	n := len(s.undo)
	if n == 0 {
		return s
	}
	snap := s.undo[n-1]
	s.redo = append(s.redo, snapshot{text: s.Text, cursor: s.Cursor})
	s.undo = s.undo[:n-1]
	s.Text, s.Cursor = snap.text, clampNormal(snap.text, snap.cursor)
	s.Anchor = s.Cursor
	return s
}

func redo(s State) State {
	n := len(s.redo)
	if n == 0 {
		return s
	}
	snap := s.redo[n-1]
	s.undo = append(s.undo, snapshot{text: s.Text, cursor: s.Cursor})
	s.redo = s.redo[:n-1]
	s.Text, s.Cursor = snap.text, clampNormal(snap.text, snap.cursor)
	s.Anchor = s.Cursor
	return s
}

// handleNormal collects a command in Pending until it is complete.
func handleNormal(s State, k Key) (State, bool) {
	if k.Esc {
		return handleEsc(s)
	}
	if k.Ctrl || k.Alt {
		return handleChord(s, k)
	}
	if k.R == 0 {
		return s, false
	}
	s.Pending += string(k.R)
	c, more, ok := parseCmd([]rune(s.Pending), s.Keys == Vi, s.Mode == Visual || s.Mode == VisualLine)
	switch {
	case more:
		return s, true
	case !ok:
		s.Pending = ""
		return s, true
	}
	cmdText := s.Pending
	s.Pending = ""
	if s.Keys == Vi {
		return execVi(s, c, cmdText), true
	}
	return execHelix(s, c, cmdText), true
}

func handleEsc(s State) (State, bool) {
	switch {
	case s.Pending != "":
		s.Pending = ""
	case s.Mode == Normal:
		return s, false // the host's own Esc (stop the run, close a popup)
	case s.Keys == Vi:
		s.Mode, s.Anchor = Normal, s.Cursor
	default:
		s.Mode = Normal // Helix keeps the selection
	}
	return s, true
}

func handleChord(s State, k Key) (State, bool) {
	switch {
	case s.Keys == Vi && k.Ctrl && k.R == 'r':
		s.Pending = ""
		return redo(s), true
	case s.Keys == Helix && k.Alt && k.R == ';':
		s.Pending = ""
		s.Anchor, s.Cursor = s.Cursor, s.Anchor
		return s, true
	}
	return s, false
}

// ---- command parsing ----

// cmd is a parsed normal-mode command: [count] [op [count]] key.
type cmd struct {
	count1, count2 int  // 0 when absent
	op             rune // d, c or y (Vi)
	line           bool // the operator was doubled: dd, cc, yy
	key            string
}

// count is the product of both counts (3d2w is 6w), 1 when none.
func (c cmd) count() int {
	n := 1
	if c.count1 > 0 {
		n *= c.count1
	}
	if c.count2 > 0 {
		n *= c.count2
	}
	return n
}

func (c cmd) hasCount() bool { return c.count1 > 0 || c.count2 > 0 }

// parseCmd reads a pending command. more means "wait for more keys";
// !ok (with !more) means the keys are not a command.
func parseCmd(p []rune, vi, visual bool) (c cmd, more, ok bool) {
	i := 0
	c.count1, i = readCount(p, i)
	if i >= len(p) {
		return c, true, false
	}
	if vi && !visual && (p[i] == 'd' || p[i] == 'c' || p[i] == 'y') {
		c.op = p[i]
		i++
		c.count2, i = readCount(p, i)
		if i >= len(p) {
			return c, true, false
		}
		if p[i] == c.op {
			c.line = true
			return c, false, i == len(p)-1
		}
	}
	key, more, ok := parseKey(p[i:], vi, visual, c.op != 0)
	c.key = key
	return c, more, ok
}

// readCount reads digits at i; a leading 0 is the motion, not a count.
func readCount(p []rune, i int) (n, next int) {
	for i < len(p) && p[i] >= '0' && p[i] <= '9' && !(p[i] == '0' && n == 0) {
		n = n*10 + int(p[i]-'0')
		i++
	}
	return n, i
}

// parseKey reads the command or motion keys after counts and operator.
func parseKey(p []rune, vi, visual, afterOp bool) (key string, more, ok bool) {
	need := 1
	switch p[0] {
	case 'g', 'f', 't', 'F', 'T':
		need = 2
	case 'r':
		if !afterOp {
			need = 2
		}
	case 'i', 'a':
		if vi && (afterOp || visual) {
			need = 2
		}
	case 'm':
		if !vi {
			need = 3 // m, then i or a, then the pair
		}
	}
	if len(p) < need {
		return "", true, false
	}
	if len(p) > need {
		return "", false, false
	}
	return string(p), false, true
}
