package modal

import "testing"

const (
	esc  = "\x1b"
	ctrR = "\x12"
	altS = "\uE001"
)

// at returns a state in normal mode with the cursor on position cur.
func at(k Keyset, text string, cur int) State {
	s := NewText(k, text)
	s.Mode, s.Cursor, s.Anchor = Normal, cur, cur
	return s
}

type viCase struct {
	name, text string
	cur        int
	keys       string
	want       string
	wantCur    int
}

func runCases(t *testing.T, k Keyset, cases []viCase) {
	t.Helper()
	for _, c := range cases {
		s := Feed(at(k, c.text, c.cur), c.keys)
		if s.String() != c.want || s.Cursor != c.wantCur {
			t.Errorf("%s: %q cur %d keys %q → %q cur %d (mode %v), want %q cur %d",
				c.name, c.text, c.cur, c.keys, s.String(), s.Cursor, s.Mode, c.want, c.wantCur)
		}
	}
}

func TestViMotions(t *testing.T) {
	runCases(t, Vi, []viCase{
		{"l", "abc", 0, "l", "abc", 1},
		{"l stops at line end", "abc", 2, "l", "abc", 2},
		{"3l", "abcdef", 0, "3l", "abcdef", 3},
		{"l does not cross lines", "ab\ncd", 1, "l", "ab\ncd", 1},
		{"h", "abc", 2, "h", "abc", 1},
		{"h at start", "abc", 0, "h", "abc", 0},
		{"h does not cross lines", "ab\ncd", 3, "h", "ab\ncd", 3},
		{"j", "abc\ndef", 1, "j", "abc\ndef", 5},
		{"j on last line", "abc\ndef", 5, "j", "abc\ndef", 5},
		{"j clamps column", "abcdef\nxy", 4, "j", "abcdef\nxy", 8},
		{"j sticky column", "abcdef\nxy\nabcdef", 4, "jj", "abcdef\nxy\nabcdef", 14},
		{"k", "abc\ndef", 5, "k", "abc\ndef", 1},
		{"k on first line", "abc", 1, "k", "abc", 1},
		{"2j", "a\nb\nc", 0, "2j", "a\nb\nc", 4},
		{"w", "foo bar baz", 0, "w", "foo bar baz", 4},
		{"2w", "foo bar baz", 0, "2w", "foo bar baz", 8},
		{"w punctuation", "foo.bar", 0, "w", "foo.bar", 3},
		{"w over newline", "foo\nbar", 0, "w", "foo\nbar", 4},
		{"w stops on empty line", "foo\n\nbar", 0, "w", "foo\n\nbar", 4},
		{"w at end", "foo", 0, "w", "foo", 2},
		{"W", "foo.bar baz", 0, "W", "foo.bar baz", 8},
		{"b", "foo bar", 6, "b", "foo bar", 4},
		{"b from word start", "foo bar", 4, "b", "foo bar", 0},
		{"b at start", "foo", 0, "b", "foo", 0},
		{"B", "foo.bar baz", 10, "B", "foo.bar baz", 8},
		{"e", "foo bar", 0, "e", "foo bar", 2},
		{"e from word end", "foo bar", 2, "e", "foo bar", 6},
		{"E", "foo.bar baz", 0, "E", "foo.bar baz", 6},
		{"0", "  abc", 3, "0", "  abc", 0},
		{"^", "  abc", 4, "^", "  abc", 2},
		{"$", "abc\ndef", 0, "$", "abc\ndef", 2},
		{"$ on empty line", "a\n\nb", 2, "$", "a\n\nb", 2},
		{"2$", "abc\ndef", 0, "2$", "abc\ndef", 6},
		{"G", "a\nb\n  c", 0, "G", "a\nb\n  c", 6},
		{"gg", "a\nb\n  c", 6, "gg", "a\nb\n  c", 0},
		{"3G", "a\nb\nc\nd", 0, "3G", "a\nb\nc\nd", 4},
		{"2gg", "a\nb\nc", 0, "2gg", "a\nb\nc", 2},
		{"f", "a,b,c", 0, "f,", "a,b,c", 1},
		{"2f", "a,b,c", 0, "2f,", "a,b,c", 3},
		{"f not found", "abc", 0, "fz", "abc", 0},
		{"f stays on line", "ab\ncd", 0, "fc", "ab\ncd", 0},
		{"t", "a,b,c", 0, "t,", "a,b,c", 0},
		{"t further", "abc,d", 0, "t,", "abc,d", 2},
		{"F", "a,b,c", 4, "F,", "a,b,c", 3},
		{"T", "a,b,c", 4, "T,", "a,b,c", 4},
		{"; repeats f", "a,b,c,d", 0, "f,;", "a,b,c,d", 3},
		{"; repeats t past neighbour", "a,b,c,d", 0, "t,;", "a,b,c,d", 2},
		{"; with nothing before", "abc", 0, ";", "abc", 0},
		{"empty text", "", 0, "wbeh$0jl", "", 0},
		{"non-ASCII w", "héllo wörld", 0, "w", "héllo wörld", 6},
		{"non-ASCII e", "日本語 text", 0, "e", "日本語 text", 2},
		{"astral plane l", "a😀b", 0, "ll", "a😀b", 2},
		{"astral plane x", "a😀b", 1, "x", "ab", 1},
	})
}

func TestViInsertCommands(t *testing.T) {
	runCases(t, Vi, []viCase{
		{"i", "ac", 1, "ib" + esc, "abc", 1},
		{"a", "ac", 0, "ab" + esc, "abc", 1},
		{"a at end", "ab", 1, "ac" + esc, "abc", 2},
		{"I", "  bc", 3, "Ia" + esc, "  abc", 2},
		{"A", "ab\ncd", 0, "Ac" + esc, "abc\ncd", 2},
		{"o", "a\nc", 0, "ob" + esc, "a\nb\nc", 2},
		{"o on last line", "a", 0, "ob" + esc, "a\nb", 2},
		{"O", "b", 0, "Oa" + esc, "a\nb", 0},
		{"insert multi-byte", "ab", 0, "ié🙂" + esc, "é🙂ab", 1},
		{"Esc moves left", "", 0, "ixyz" + esc, "xyz", 2},
		{"typing in empty text", "", 0, "ia" + esc, "a", 0},
	})
}

func TestViDeleteChangeYank(t *testing.T) {
	runCases(t, Vi, []viCase{
		{"x", "abc", 1, "x", "ac", 1},
		{"x at end", "abc", 2, "x", "ab", 1},
		{"3x", "abcdef", 1, "3x", "aef", 1},
		{"x past end", "abc", 1, "9x", "a", 0},
		{"x on empty", "", 0, "x", "", 0},
		{"X", "abc", 2, "X", "ac", 1},
		{"D", "abc def", 3, "D", "abc", 2},
		{"D keeps next line", "ab\ncd", 0, "D", "\ncd", 0},
		{"dd", "a\nb\nc", 2, "dd", "a\nc", 2},
		{"dd last line", "a\nb", 2, "dd", "a", 0},
		{"dd only line", "abc", 1, "dd", "", 0},
		{"2dd", "a\nb\nc\nd", 2, "2dd", "a\nd", 2},
		{"dd count too big", "a\nb\nc", 2, "9dd", "a", 0},
		{"dw", "foo bar", 0, "dw", "bar", 0},
		{"dw last word keeps line break", "foo\nbar", 0, "dw", "\nbar", 0},
		{"d2w", "a b c d", 0, "d2w", "c d", 0},
		{"2dw", "a b c d", 0, "2dw", "c d", 0},
		{"2d2w", "a b c d e", 0, "2d2w", "e", 0},
		{"de", "foo bar", 0, "de", " bar", 0},
		{"db", "foo bar", 4, "db", "bar", 0},
		{"d$", "foo bar", 3, "d$", "foo", 2},
		{"d0", "foo bar", 4, "d0", "bar", 0},
		{"d^", "  foo", 4, "d^", "  o", 2},
		{"dj", "a\nb\nc", 0, "dj", "c", 0},
		{"dk", "a\nb\nc", 2, "dk", "c", 0},
		{"dG", "a\nb\nc", 2, "dG", "a", 0},
		{"dgg", "a\nb\nc", 2, "dgg", "c", 0},
		{"dfx", "abxcd", 0, "dfx", "cd", 0},
		{"dtx", "abxcd", 0, "dtx", "xcd", 0},
		{"dFa", "abxcd", 3, "dFa", "cd", 0},
		{"dTa", "abxcd", 3, "dTa", "acd", 1},
		{"dl", "abc", 1, "dl", "ac", 1},
		{"dh", "abc", 1, "dh", "bc", 0},
		{"cw", "foo bar", 0, "cwxy" + esc, "xy bar", 1},
		{"cw on blank", "a  b", 1, "cwx" + esc, "axb", 1},
		{"c2w", "a b c", 0, "c2wx" + esc, "x c", 0},
		{"cc", "  foo\nbar", 0, "ccx" + esc, "x\nbar", 0},
		{"S", "foo\nbar", 0, "Sx" + esc, "x\nbar", 0},
		{"C", "foo bar", 3, "Cx" + esc, "foox", 3},
		{"s", "abc", 1, "sx" + esc, "axc", 1},
		{"3s", "abcde", 0, "3sx" + esc, "xde", 0},
		{"ce", "foo bar", 0, "cex" + esc, "x bar", 0},
		{"d on empty", "", 0, "dw", "", 0},
		{"failed motion cancels operator", "abc", 0, "dfz", "abc", 0},
		{"non-ASCII dw", "héllo wörld", 0, "dw", "wörld", 0},
		{"non-ASCII x", "日本語", 1, "x", "日語", 1},
	})
}

func TestViRegisterAndPut(t *testing.T) {
	runCases(t, Vi, []viCase{
		{"yw p", "foo bar", 0, "ywP", "foo foo bar", 3},
		{"yw then p", "ab", 0, "ylp", "aab", 1},
		{"x then p", "abc", 0, "xp", "bac", 1},
		{"yy p", "a\nb", 0, "yyp", "a\na\nb", 2},
		{"yy P", "a\nb", 2, "yyP", "a\nb\nb", 2},
		{"yy p on last line", "a\nb", 2, "yyp", "a\nb\nb", 4},
		{"dd p", "a\nb\nc", 0, "ddp", "b\na\nc", 2},
		{"3p", "ab", 0, "yl3p", "aaaab", 3},
		{"Y", "a\nb", 0, "Yjp", "a\nb\na", 4},
		{"yj", "a\nb\nc", 0, "yjGp", "a\nb\nc\na\nb", 6},
		{"p with empty register", "abc", 1, "p", "abc", 1},
		{"yiw", "foo bar", 4, "yiwP", "foo barbar", 6},
		{"p multi-byte", "é😀", 0, "xp", "😀é", 1},
	})
	s := Feed(at(Vi, "foo bar", 0), "dw")
	if string(s.Register) != "foo " || s.RegLine {
		t.Errorf("register after dw = %q line=%v", string(s.Register), s.RegLine)
	}
	s = Feed(at(Vi, "a\nb", 0), "yy")
	if string(s.Register) != "a\n" || !s.RegLine {
		t.Errorf("register after yy = %q line=%v", string(s.Register), s.RegLine)
	}
}

func TestViReplaceAndJoin(t *testing.T) {
	runCases(t, Vi, []viCase{
		{"r", "abc", 1, "rx", "axc", 1},
		{"3r", "abcd", 0, "3rx", "xxxd", 2},
		{"r too many", "abc", 1, "5rx", "abc", 1},
		{"r unicode", "abc", 0, "r日", "日bc", 0},
		{"J", "a\nb", 0, "J", "a b", 1},
		{"J strips indent", "a\n   b", 0, "J", "a b", 1},
		{"J last line", "a", 0, "J", "a", 0},
		{"3J", "a\nb\nc\nd", 0, "3J", "a b c\nd", 3},
		{"J with empty line", "a\n\nb", 0, "J", "a\nb", 1},
	})
}

func TestViTextObjects(t *testing.T) {
	runCases(t, Vi, []viCase{
		{"diw", "foo bar baz", 5, "diw", "foo  baz", 4},
		{"daw", "foo bar baz", 5, "daw", "foo baz", 4},
		{"daw at line end takes leading blank", "foo bar", 5, "daw", "foo", 2},
		{"ciw", "foo bar", 0, "ciwx" + esc, "x bar", 0},
		{"di\"", "say \"hi there\" now", 6, "di\"", "say \"\" now", 5},
		{"da\"", "say \"hi\" now", 6, "da\"", "say now", 4},
		{"di\" before the quotes", "x \"a\" y", 0, "di\"", "x \"\" y", 3},
		{"di(", "f(a, b) g", 3, "di(", "f() g", 2},
		{"da(", "f(a, b) g", 3, "da(", "f g", 1},
		{"di) alias", "f(a)", 2, "di)", "f()", 2},
		{"dib alias", "f(a)", 2, "dib", "f()", 2},
		{"nested (", "f(a(b)c)", 4, "di(", "f(a()c)", 4},
		{"outer of nested", "f(a(b)c)", 2, "di(", "f()", 2},
		{"on the inner bracket", "f(a(b)c)", 3, "di(", "f(a()c)", 4},
		{"di[", "x[1,2]y", 3, "di[", "x[]y", 2},
		{"da[", "x[1,2]y", 3, "da[", "xy", 1},
		{"di{", "{ a }", 2, "di{", "{}", 1},
		{"diB alias", "{ a }", 2, "diB", "{}", 1},
		{"ci( on empty pair", "f()", 1, "ci(x" + esc, "f(x)", 2},
		{"no pair", "abc", 1, "di(", "abc", 1},
		{"unbalanced", "(abc", 2, "di(", "(abc", 2},
		{"yi(", "(ab)", 1, "yi(P", "(abab)", 2},
		{"object on empty", "", 0, "diw", "", 0},
		{"diw non-ASCII", "héllo wörld", 8, "diw", "héllo ", 5},
	})
}

func TestViVisual(t *testing.T) {
	runCases(t, Vi, []viCase{
		{"vld", "abcd", 1, "vld", "ad", 1},
		{"vwd", "foo bar", 0, "vwd", "ar", 0},
		{"vy then p", "abc", 0, "vlyp", "aabbc", 2},
		{"vx", "abc", 0, "vlx", "c", 0},
		{"vc", "abc", 0, "vlcX" + esc, "Xc", 0},
		{"vs", "abc", 1, "vsX" + esc, "aXc", 1},
		{"v backwards", "abcd", 3, "vhhd", "a", 0},
		{"v Esc leaves", "abc", 0, "vl" + esc + "x", "ac", 1},
		{"v again leaves", "abc", 0, "vlvx", "ac", 1},
		{"V d", "a\nb\nc", 2, "Vd", "a\nc", 2},
		{"Vjd", "a\nb\nc", 0, "Vjd", "c", 0},
		{"V y p", "a\nb", 0, "Vyp", "a\na\nb", 2},
		{"V c", "a\nb", 0, "Vcx" + esc, "x\nb", 0},
		{"v iw", "foo bar", 4, "viwd", "foo ", 3},
		{"v aw", "foo bar baz", 4, "vawd", "foo baz", 4},
		{"v i(", "f(a b)", 3, "vi(d", "f()", 2},
		{"v i\"", "x \"ab\" y", 4, "vi\"d", "x \"\" y", 3},
		{"v G", "a\nb\nc", 0, "vGd", "", 0},
		{"v switch to V", "a\nb", 0, "vVd", "b", 0},
		{"v on empty", "", 0, "vd", "", 0},
	})
}

func TestViUndoRedoAndDot(t *testing.T) {
	runCases(t, Vi, []viCase{
		{"u", "abc", 0, "xu", "abc", 0},
		{"uu", "abc", 0, "xxuu", "abc", 0},
		{"u extra", "abc", 0, "uuu", "abc", 0},
		{"redo", "abc", 0, "xu" + ctrR, "bc", 0},
		{"redo cleared by new change", "abc", 0, "xuix" + esc + ctrR, "xabc", 0},
		{"insert session is one undo step", "", 0, "iabc" + esc + "u", "", 0},
		{"u after cw", "foo bar", 0, "cwx" + esc + "u", "foo bar", 0},
		{"u after dd", "a\nb", 0, "ddu", "a\nb", 0},
		{"u of nothing keeps no step", "abc", 0, "ix" + esc + "ix" + esc + "u", "xabc", 0},
		{". x", "abcd", 0, "x.", "cd", 0},
		{". dw", "a b c d", 0, "dw.", "c d", 0},
		{". dd", "a\nb\nc", 0, "dd.", "c", 0},
		{". cw with text", "foo bar baz", 0, "cwX" + esc + "w.", "X X baz", 2},
		{". A", "a\nb", 0, "Ax" + esc + "j.", "ax\nbx", 4},
		{". p", "ab", 0, "ylp.", "aaab", 2},
		{". 2x keeps count", "abcdef", 0, "2x.", "ef", 0},
		{". r", "abc", 0, "rxl.", "xxc", 1},
		{". o", "a", 0, "ox" + esc + ".", "a\nx\nx", 4},
		{". is one undo step", "abcd", 0, "x.u", "bcd", 0},
		{". with nothing", "abc", 1, ".", "abc", 1},
		{". not repeated for visual", "abcd", 0, "xvld.", "", 0},
	})
}

func TestViCountsAndPending(t *testing.T) {
	s := Feed(at(Vi, "abcdef", 0), "2d")
	if s.Pending != "2d" || s.Indicator() != "NORMAL 2d" {
		t.Errorf("pending %q indicator %q", s.Pending, s.Indicator())
	}
	s = Feed(s, esc)
	if s.Pending != "" || s.Mode != Normal {
		t.Errorf("Esc cancels a pending command: %+v", s.Pending)
	}
	s = Feed(at(Vi, "abc", 0), "fx")
	if s.Pending != "" {
		t.Error("a complete command leaves nothing pending")
	}
	for _, c := range []viCase{
		{"count 0 is a motion", "  ab", 3, "0", "  ab", 0},
		{"10l", "abcdefghijkl", 0, "10l", "abcdefghijkl", 10},
		{"unknown key", "abc", 1, "Z", "abc", 1},
		{"unknown after count", "abc", 1, "3Z", "abc", 1},
		{"g unknown", "abc", 1, "gz", "abc", 1},
	} {
		runCases(t, Vi, []viCase{c})
	}
}

func TestViEscAndIndicators(t *testing.T) {
	s := at(Vi, "abc", 0)
	if _, used := Handle(s, Esc); used {
		t.Error("Esc in plain normal mode is the host's")
	}
	s, used := Handle(s, R('v'))
	if !used || s.Mode != Visual || s.Indicator() != "VISUAL" {
		t.Errorf("v: %+v %q", s.Mode, s.Indicator())
	}
	if s, used = Handle(s, Esc); !used || s.Mode != Normal || s.Anchor != s.Cursor {
		t.Error("Esc leaves visual")
	}
	s, _ = Handle(s, R('i'))
	if s.Mode != Insert || s.Indicator() != "INSERT" {
		t.Errorf("i: %q", s.Indicator())
	}
	if _, used := Handle(s, Key{R: 'x', Ctrl: true}); used {
		t.Error("chords are the host's in insert mode")
	}
	if New(Vi).Mode != Insert {
		t.Error("starts in insert mode")
	}
}

func TestViSyncTextForHostTyping(t *testing.T) {
	// The TUI types through its own text field and syncs the result.
	s := NewText(Vi, "")
	s = s.SyncText([]rune("hello"), 5)
	s, _ = Handle(s, Esc)
	if s.Mode != Normal || s.Cursor != 4 || s.String() != "hello" {
		t.Errorf("after Esc: %+v", s)
	}
	s = Feed(s, "ib")
	s = s.SyncText([]rune("hellbo"), 5) // the host typed "b" before the 'o'
	s = Feed(s, esc+"u")
	if s.String() != "hello" {
		t.Errorf("host-typed insert is one undo step: %q", s.String())
	}
	s2 := NewText(Vi, "").SyncText([]rune("ab"), 2)
	s2 = Feed(s2, esc)
	s2 = Feed(s2, "x")
	if s2.String() != "a" {
		t.Errorf("%q", s2.String())
	}
}

func TestReset(t *testing.T) {
	s := Feed(at(Vi, "abc", 0), "yl")
	s = s.Reset()
	if s.Mode != Insert || len(s.Text) != 0 || string(s.Register) != "a" {
		t.Errorf("%+v", s)
	}
}
