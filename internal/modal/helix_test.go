package modal

import "testing"

type hxCase struct {
	name, text string
	cur        int
	keys       string
	want       string
	anchor, hd int // expected selection: anchor and cursor
}

func runHelix(t *testing.T, cases []hxCase) {
	t.Helper()
	for _, c := range cases {
		s := Feed(at(Helix, c.text, c.cur), c.keys)
		if s.String() != c.want || s.Anchor != c.anchor || s.Cursor != c.hd {
			t.Errorf("%s: %q cur %d keys %q → %q sel %d..%d (mode %v), want %q sel %d..%d",
				c.name, c.text, c.cur, c.keys, s.String(), s.Anchor, s.Cursor, s.Mode, c.want, c.anchor, c.hd)
		}
	}
}

func TestHelixMotionsSelect(t *testing.T) {
	runHelix(t, []hxCase{
		{"l collapses and moves", "abc", 0, "l", "abc", 1, 1},
		{"3l", "abcdef", 0, "3l", "abcdef", 3, 3},
		{"l at end", "abc", 2, "l", "abc", 2, 2},
		{"h", "abc", 2, "h", "abc", 1, 1},
		{"j", "abc\ndef", 1, "j", "abc\ndef", 5, 5},
		{"k", "abc\ndef", 5, "k", "abc\ndef", 1, 1},
		{"j on last line", "abc", 1, "j", "abc", 1, 1},
		{"w selects the word and blanks", "foo bar baz", 0, "w", "foo bar baz", 0, 3},
		{"w twice", "foo bar baz", 0, "ww", "foo bar baz", 4, 7},
		{"2w", "foo bar baz", 0, "2w", "foo bar baz", 0, 7},
		{"w at end of text", "foo", 0, "w", "foo", 0, 2},
		{"W", "a.b c", 0, "W", "a.b c", 0, 3},
		{"b selects backwards", "foo bar", 6, "b", "foo bar", 6, 4},
		{"B", "a.b c.d", 6, "B", "a.b c.d", 6, 4},
		{"e", "foo bar", 0, "e", "foo bar", 0, 2},
		{"e twice", "foo bar", 0, "ee", "foo bar", 3, 6},
		{"E", "a.b c", 0, "E", "a.b c", 0, 2},
		{"f selects to the char", "a,b,c", 0, "f,", "a,b,c", 0, 1},
		{"t stops before it", "a,b,c", 0, "t,", "a,b,c", 0, 0},
		{"t further", "abc,d", 0, "t,", "abc,d", 0, 2},
		{"F", "a,b,c", 4, "F,", "a,b,c", 4, 3},
		{"T", "a,b,c", 4, "T,", "a,b,c", 4, 4},
		{"f no match keeps selection", "abc", 1, "fz", "abc", 1, 1},
		{"gh", "  abc", 4, "gh", "  abc", 0, 0},
		{"gl", "abc\ndef", 0, "gl", "abc\ndef", 2, 2},
		{"gs", "  abc", 4, "gs", "  abc", 2, 2},
		{"gg", "a\nb\nc", 4, "gg", "a\nb\nc", 0, 0},
		{"3gg", "a\nb\nc\nd", 0, "3gg", "a\nb\nc\nd", 4, 4},
		{"ge", "a\nb\nc", 0, "ge", "a\nb\nc", 4, 4},
		{"x selects the line", "ab\ncd\nef", 4, "x", "ab\ncd\nef", 3, 5},
		{"x again extends", "ab\ncd\nef", 0, "xx", "ab\ncd\nef", 0, 5},
		{"x on last line", "ab\ncd", 3, "x", "ab\ncd", 3, 4},
		{"2x", "a\nb\nc", 0, "2x", "a\nb\nc", 0, 3},
		{"% selects all", "ab\ncd", 1, "%", "ab\ncd", 0, 4},
		{"; collapses", "foo bar", 0, "w;", "foo bar", 3, 3},
		{"alt-; flips", "foo bar", 0, "w" + altS, "foo bar", 3, 0},
		{"empty text", "", 0, "wbexlhjk%;", "", 0, 0},
		{"non-ASCII w", "héllo wörld", 0, "w", "héllo wörld", 0, 5},
		{"astral l", "a😀b", 0, "l", "a😀b", 1, 1},
	})
}

func TestHelixSelectMode(t *testing.T) {
	runHelix(t, []hxCase{
		{"v then l extends", "abcd", 0, "vll", "abcd", 0, 2},
		{"v then w extends", "foo bar baz", 0, "vw", "foo bar baz", 0, 3},
		{"v then f", "a,b,c", 0, "vf,", "a,b,c", 0, 1},
		{"v then gl", "abc\nd", 0, "vgl", "abc\nd", 0, 2},
		{"Esc leaves select and keeps selection", "abcd", 0, "vll" + esc + "l", "abcd", 3, 3},
		{"v twice leaves", "abcd", 0, "vvl", "abcd", 1, 1},
		{"extend backwards", "abcd", 3, "vhh", "abcd", 3, 1},
	})
	s := Feed(at(Helix, "abc", 0), "v")
	if s.Mode != Select || s.Indicator() != "SEL" {
		t.Errorf("indicator %q", s.Indicator())
	}
	s = Feed(s, esc)
	if s.Mode != Normal || s.Indicator() != "NOR" {
		t.Errorf("indicator %q", s.Indicator())
	}
	if _, used := Handle(s, Esc); used {
		t.Error("Esc in plain normal mode is the host's")
	}
}

func TestHelixActions(t *testing.T) {
	runHelix(t, []hxCase{
		{"d one char", "abc", 1, "d", "ac", 1, 1},
		{"d selection", "foo bar", 0, "wd", "bar", 0, 0},
		{"d at end", "abc", 2, "d", "ab", 1, 1},
		{"d line", "a\nb\nc", 2, "xd", "a\nc", 2, 2},
		{"d on empty", "", 0, "d", "", 0, 0},
		{"c", "foo bar", 0, "wcX" + esc, "Xbar", 0, 0},
		{"c one char", "abc", 1, "cX" + esc, "aXc", 1, 1},
		{"y then P", "foo bar", 0, "eyP", "foofoo bar", 0, 2},
		{"y p", "ab", 0, "yp", "aab", 1, 1},
		{"d then p", "abc", 0, "dp", "bac", 1, 1},
		{"y moves on, p pastes after", "abc", 0, "ylp", "abac", 2, 2},
		{"P before", "abc", 2, "yhP", "acbc", 1, 1},
		{"x y p line", "a\nb", 0, "xyp", "a\na\nb", 2, 3},
		{"x d p line", "a\nb\nc", 0, "xdp", "b\na\nc", 2, 3},
		{"p with nothing", "abc", 1, "p", "abc", 1, 1},
		{"i", "abc", 1, "iX" + esc, "aXbc", 1, 1},
		{"i at selection start", "foo bar", 0, "wiX" + esc, "Xfoo bar", 0, 0},
		{"a after selection", "foo bar", 0, "eaX" + esc, "fooX bar", 3, 3},
		{"I", "  abc", 4, "IX" + esc, "  Xabc", 2, 2},
		{"A", "ab\ncd", 0, "AX" + esc, "abX\ncd", 2, 2},
		{"A after multi-line selection", "ab\ncd", 0, "xxAX" + esc, "ab\ncdX", 5, 5},
		{"o", "a\nc", 0, "ob" + esc, "a\nb\nc", 2, 2},
		{"o on last line", "a", 0, "ob" + esc, "a\nb", 2, 2},
		{"O", "b", 0, "Oa" + esc, "a\nb", 0, 0},
		{"r", "abc", 1, "rx", "axc", 1, 1},
		{"r over selection", "abc d", 0, "erx", "xxx d", 0, 2},
		{"r keeps newlines", "ab\ncd", 0, "xrx", "xx\ncd", 0, 2},
		{"r unicode", "abc", 0, "r日", "日bc", 0, 0},
		{"~", "aBc", 0, "%~", "AbC", 0, 2},
		{"~ unicode", "éÉ", 0, "%~", "Éé", 0, 1},
		{"J", "a\nb", 0, "J", "a b", 1, 1},
		{"J selection", "a\nb\nc", 0, "%J", "a b c", 3, 3},
		{"J last line", "a", 0, "J", "a", 0, 0},
		{"d in select mode leaves it", "abcd", 0, "vld" + "l", "cd", 1, 1},
		{"u", "abc", 0, "du", "abc", 0, 0},
		{"U redoes", "abc", 0, "duU", "bc", 0, 0},
		{"u twice", "abc", 0, "ddu" + "u", "abc", 0, 0},
		{"insert is one undo step", "", 0, "iabc" + esc + "u", "", 0, 0},
	})
}

// D: from the cursor (the start of a longer selection) to the end of
// the line; the line break stays. The same rows as in
// web/test/modal_test.mjs and the Android app's modal_helix_test.dart.
func TestHelixKillToLineEnd(t *testing.T) {
	runHelix(t, []hxCase{
		{"D", "abcd\nx", 1, "D", "a\nx", 1, 1},
		{"D on the last line", "abcd", 2, "D", "ab", 1, 1},
		{"D the whole text", "abcd", 0, "D", "", 0, 0},
		{"D after the last line break", "ab\ncd", 3, "D", "ab\n", 2, 2},
		{"D from the selection's start", "a foo bar\nx", 2, "wD", "a \nx", 2, 2},
		{"D with the cursor at the start", "a foo bar\nx", 2, "w" + altS + "D", "a \nx", 2, 2},
		{"D keeps the line break of a selected line", "ab\ncd\ne", 0, "xD", "\ncd\ne", 0, 0},
		{"D on the line break", "ab\ncd", 2, "D", "ab\ncd", 2, 2},
		{"D on an empty line", "a\n\nb", 2, "D", "a\n\nb", 2, 2},
		{"D on empty", "", 0, "D", "", 0, 0},
		{"D with nothing to delete is no undo step", "ab\nc", 1, "dDu", "ab\nc", 1, 1},
		{"D u", "abcd\nx", 1, "Du", "abcd\nx", 1, 1},
		{"D yanks characters", "abcd\nx", 1, "DP", "abcd\nx", 1, 3},
		{"count is ignored", "abcd\nx\ny", 1, "3D", "a\nx\ny", 1, 1},
		{"D in select mode", "abcd\nx", 0, "vlD", "\nx", 0, 0},
		{"D over lines in select mode", "ab\ncd\ne", 1, "vjD", "a\ne", 1, 1},
		{"D in select mode on the line break", "ab\ncd", 2, "vD", "ab\ncd", 2, 2},
		{"D in insert mode is typed", "abc", 1, "iD" + esc, "aDbc", 1, 1},
		{"D non-ASCII", "a😀b\nx", 1, "D", "a\nx", 1, 1},
	})
	for _, keys := range []string{"vlD", "vD"} {
		if s := Feed(at(Helix, "ab\ncd", 2), keys); s.Mode != Normal {
			t.Errorf("%s leaves select mode, got %v", keys, s.Mode)
		}
	}
	s := Feed(at(Helix, "abcd\nx", 1), "D")
	if string(s.Register) != "bcd" || s.RegLine || len(s.undo) != 1 {
		t.Errorf("register %q linewise %v undo %d", string(s.Register), s.RegLine, len(s.undo))
	}
	if s = Feed(at(Helix, "ab\ncd", 2), "D"); len(s.Register) != 0 || len(s.undo) != 0 {
		t.Errorf("nothing deleted: register %q undo %d", string(s.Register), len(s.undo))
	}
}

func TestHelixMatchMode(t *testing.T) {
	runHelix(t, []hxCase{
		{"mi(", "f(a, b) g", 3, "mi(", "f(a, b) g", 2, 5},
		{"ma(", "f(a, b) g", 3, "ma(", "f(a, b) g", 1, 6},
		{"mi)", "f(ab)", 2, "mi)", "f(ab)", 2, 3},
		{"mi[", "x[1,2]y", 3, "mi[", "x[1,2]y", 2, 4},
		{"ma{", "{ a }", 2, "ma{", "{ a }", 0, 4},
		{"mi\"", "say \"hi\" now", 6, "mi\"", "say \"hi\" now", 5, 6},
		{"ma\"", "say \"hi\" now", 6, "ma\"", "say \"hi\" now", 4, 8},
		{"mi'", "a 'b c' d", 4, "mi'", "a 'b c' d", 3, 5},
		{"miw", "foo bar", 5, "miw", "foo bar", 4, 6},
		{"maw", "foo bar baz", 4, "maw", "foo bar baz", 4, 7},
		{"mi no pair", "abc", 1, "mi(", "abc", 1, 1},
		{"mi empty pair", "f()", 1, "mi(", "f()", 1, 1},
		{"mi then d", "f(a, b)", 3, "mi(d", "f()", 2, 2},
		{"mx is nothing", "abc", 1, "mxa", "abc", 1, 1},
		{"miw non-ASCII", "héllo wörld", 8, "miw", "héllo wörld", 6, 10},
	})
}

func TestHelixPendingAndCounts(t *testing.T) {
	s := Feed(at(Helix, "abc", 0), "m")
	if s.Pending != "m" || s.Indicator() != "NOR m" {
		t.Errorf("pending %q %q", s.Pending, s.Indicator())
	}
	s = Feed(s, "i")
	if s.Pending != "mi" {
		t.Errorf("pending %q", s.Pending)
	}
	s = Feed(s, esc)
	if s.Pending != "" {
		t.Error("Esc cancels")
	}
	s = Feed(at(Helix, "a b c d", 0), "g")
	s = Feed(s, "z")
	if s.Pending != "" {
		t.Error("an unknown g command is dropped")
	}
	if Feed(New(Helix), "x").Indicator() != "INS" {
		t.Error("starts in insert mode")
	}
}
