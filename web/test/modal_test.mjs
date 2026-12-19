// The modal editing core (Vi and Helix keys): every key of the spec as
// a row of a table. Run by `just test` (node --test).
//
// Notation. Vi: "|" stands in front of the character under the cursor
// (in insert mode: the caret). Helix: «…» is the selection, and the
// cursor is at its end unless the row says back. Keys are typed one
// character at a time; <Esc>, <C-r>, <A-;> and <CR> are single keys.
// Whatever the core does not take in insert mode is typed into the
// text, as the text field would do it.
import assert from "node:assert/strict";
import { test } from "node:test";

const { init, insertText, keyName, label, next, place, press, prev, reset, selection, sync, textObject } = await import("../dist/modal.js");

const NAMES = { "<Esc>": "Escape", "<CR>": "Enter", "<BS>": "Backspace" };

function feed(state, keys) {
	for (const token of keys.match(/<[^>]+>|[\s\S]/gu) ?? []) {
		const name = NAMES[token] ?? (token.startsWith("<") ? token.slice(1, -1) : token);
		state = press(state, name);
		if (!state.consumed && state.mode === "insert") state = insertText(state, name === "Enter" ? "\n" : name.length > 2 ? "" : name);
	}
	return state;
}

// vi("a |b") is a normal-mode state with the cursor on b.
function vi(marked, mode = "normal") {
	const at = marked.indexOf("|");
	return place(init("vi", marked.replace("|", "")), at, at, mode);
}

function showVi(s) {
	return `${s.text.slice(0, s.cursor)}|${s.text.slice(s.cursor)}`;
}

function hx(marked, back = false) {
	const lo = marked.indexOf("«"), text = marked.replace("«", "").replace("»", "");
	const hi = Math.max(lo, prev(text, marked.indexOf("»") - 1));
	return place(init("helix", text), back ? hi : lo, back ? lo : hi);
}

function showHx(s) {
	if (s.mode === "insert") return `${s.text.slice(0, s.cursor)}|${s.text.slice(s.cursor)}`;
	const { start, end } = selection(s);
	return `${s.text.slice(0, start)}«${s.text.slice(start, end)}»${s.text.slice(end)}`;
}

function table(name, start, show, rows) {
	test(name, () => {
		for (const [from, keys, want, mode] of rows) {
			const got = feed(start(from), keys);
			assert.equal(show(got), want, `${JSON.stringify(from)} + ${keys}`);
			if (mode) assert.equal(got.mode, mode, `${JSON.stringify(from)} + ${keys}: mode`);
			assert.deepEqual(got.pending, [], `${JSON.stringify(from)} + ${keys}: something is still pending`);
		}
	});
}

// --- Vi ---

table("vi: h l j k", vi, showVi, [
	["ab|c", "h", "a|bc"], ["|abc", "h", "|abc"], ["ab|c", "2h", "|abc"], ["ab|c", "9h", "|abc"],
	["|abc", "l", "a|bc"], ["ab|c", "l", "ab|c"], ["|abc", "2l", "ab|c"], ["x\n|abc", "h", "x\n|abc"],
	["a|bc\ndef", "j", "abc\nd|ef"], ["abc\nd|ef", "k", "a|bc\ndef"], ["a|bc", "j", "a|bc"], ["a|bc", "k", "a|bc"],
	["|a\nb\nc\nd", "2j", "a\nb\n|c\nd"], ["a\nb\nc\n|d", "3k", "|a\nb\nc\nd"], ["|a\nb", "5j", "a\n|b"],
	// the column is kept across a shorter line, and an empty one
	["abc|d\nx\nabcdef", "jj", "abcd\nx\nabc|def"], ["ab|c\n\nabc", "j", "abc\n|\nabc"], ["ab|c\n\nabc", "jj", "abc\n\nab|c"],
	["|", "h", "|"], ["|", "l", "|"], ["|", "j", "|"], ["|", "k", "|"],
]);

table("vi: w b e W B E", vi, showVi, [
	["|foo bar", "w", "foo |bar"], ["|foo bar baz", "2w", "foo bar |baz"], ["|foo.bar", "w", "foo|.bar"], ["foo|.bar", "w", "foo.|bar"],
	["foo |bar", "w", "foo ba|r"], ["|foo\n  bar", "w", "foo\n  |bar"], ["|foo\n\nbar", "w", "foo\n|\nbar"], ["foo\n|\nbar", "w", "foo\n\n|bar"],
	["|foo.bar baz", "W", "foo.bar |baz"], ["|a b c d", "3W", "a b c |d"],
	["foo |bar", "b", "|foo bar"], ["foo ba|r", "b", "foo |bar"], ["foo.ba|r", "2b", "foo|.bar"], ["|foo", "b", "|foo"],
	["foo\n\n|bar", "b", "foo\n|\nbar"], ["foo.bar ba|z", "2B", "|foo.bar baz"], ["a b |c", "B", "a |b c"],
	["|foo bar", "e", "fo|o bar"], ["fo|o bar", "e", "foo ba|r"], ["|foo bar baz", "3e", "foo bar ba|z"], ["|foo.bar", "e", "fo|o.bar"],
	["|foo.bar baz", "E", "foo.ba|r baz"], ["|a.b c.d", "2E", "a.b c.|d"], ["fo|o", "e", "fo|o"],
	["|", "w", "|"], ["|", "b", "|"], ["|", "e", "|"], ["|", "W", "|"], ["|", "B", "|"], ["|", "E", "|"],
]);

table("vi: 0 ^ $ gg G", vi, showVi, [
	["  fo|o", "0", "|  foo"], ["  fo|o", "^", "  |foo"], ["|  foo", "^", "  |foo"], ["  |foo bar", "$", "  foo ba|r"],
	["|ab\ncd\nef", "2$", "ab\nc|d\nef"], ["a\n|\nb", "$", "a\n|\nb"], ["a\n|\nb", "0", "a\n|\nb"],
	["a\nb\n|c", "gg", "|a\nb\nc"], ["|a\nb\n  c", "G", "a\nb\n  |c"], ["|a\nb\nc", "2G", "a\n|b\nc"], ["a\nb\n|c", "2gg", "a\n|b\nc"],
	["|a\nb", "9G", "a\n|b"], ["|", "gg", "|"], ["|", "G", "|"], ["|", "$", "|"], ["|", "0", "|"], ["|", "^", "|"],
]);

table("vi: f t F T ;", vi, showVi, [
	["|a.b.c", "f.", "a|.b.c"], ["|a.b.c", "2f.", "a.b|.c"], ["|a.b.c", "fx", "|a.b.c"], ["|a.b.c", "3f.", "|a.b.c"],
	["|a.b.c", "t.", "|a.b.c"], ["|ab.c", "t.", "a|b.c"], ["|ab.cd.e", "2t.", "ab.c|d.e"],
	["a.b.|c", "F.", "a.b|.c"], ["a.b.|c", "2F.", "a|.b.c"], ["a.bc|d", "T.", "a.|bcd"],
	["|a.b.c.d", "f.;", "a.b|.c.d"], ["|a.b.c.d", "f.2;", "a.b.c|.d"], ["|ab.cd.e", "t.;", "ab.c|d.e"], ["a.b.c.|d", "F.;", "a.b|.c.d"],
	["ab.cd.|e", "T.;", "ab.|cd.e"], ["|a.b\nc.d", "2f.", "|a.b\nc.d"], ["|a\n.b", "f.", "|a\n.b"],
]);

table("vi: i a I A o O", vi, showVi, [
	["a|bc", "iX<Esc>", "a|Xbc"], ["a|bc", "aX<Esc>", "ab|Xc"], ["  a|bc", "IX<Esc>", "  |Xabc"], ["a|bc", "AX<Esc>", "abc|X"],
	["a|b\nc", "oX<Esc>", "ab\n|X\nc"], ["a\nb|c", "OX<Esc>", "a\n|X\nbc"], ["a|b", "oX<CR>Y<Esc>", "ab\nX\n|Y"],
	["|", "ihi<Esc>", "h|i"], ["|", "ahi<Esc>", "h|i"], ["|", "ox<Esc>", "\n|x"], ["|", "Ox<Esc>", "|x\n"],
	["a|bc", "i", "a|bc", "insert"], ["a|bc", "a", "ab|c", "insert"], ["a|bc", "A", "abc|", "insert"], ["a|b", "i<Esc>", "|ab", "normal"],
	["a\n|\nb", "ax<Esc>", "a\n|x\nb"],
]);

table("vi: x X D dd d<motion>", vi, showVi, [
	["a|bc", "x", "a|c"], ["ab|c", "x", "a|b"], ["|abc", "2x", "|c"], ["|abc", "9x", "|"], ["a\n|\nb", "x", "a\n|\nb"],
	["ab|c", "X", "a|c"], ["|abc", "X", "|abc"], ["abc|d", "2X", "a|d"],
	["ab|c def", "D", "a|b"], ["a|b\ncd\nef", "2D", "|a\nef"],
	["a\n|b\nc", "dd", "a\n|c"], ["a\nb\n|c", "dd", "a\n|b"], ["|a\nb\nc", "2dd", "|c"], ["|a\nb\nc", "d2d", "|c"], ["|a", "dd", "|"], ["|a\n  b", "dd", "  |b"],
	["|a\nb\nc", "9dd", "|"],
	["|foo bar baz", "dw", "|bar baz"], ["|foo bar baz", "d2w", "|baz"], ["|foo bar baz", "2dw", "|baz"], ["|a b c d e f g", "2d3w", "|g"],
	["foo |bar\n  baz", "dw", "foo| \n  baz"], ["a\n|\nb", "dw", "a\n|b"], ["foo |bar", "dw", "foo| "],
	["|foo bar", "de", "| bar"], ["|foo.bar baz", "dE", "| baz"], ["foo |bar", "db", "|bar"], ["foo ba|r", "dB", "foo |r"],
	["ab|cd", "dl", "ab|d"], ["ab|cd", "dh", "a|cd"], ["  ab|cd", "d0", "|cd"], ["  ab|cd", "d^", "  |cd"], ["ab|cd", "d$", "a|b"],
	["|a\nb\nc", "dj", "|c"], ["a\nb\n|c", "dk", "|a"], ["a\n|b\nc", "dgg", "|c"], ["a\n|b\nc", "dG", "|a"], ["|a\nb", "dj", "|"],
	["|a.b.c", "df.", "|b.c"], ["|a.b.c", "dt.", "|.b.c"], ["a.b.|c", "dF.", "a.b|c"], ["a.bc|d", "dT.", "a.|d"], ["|a.b.c", "d2f.", "|c"],
	["|a.b.c.d", "f.d;", "a|c.d"], ["|abc", "dfx", "|abc"], ["|", "dd", "|"], ["|", "x", "|"], ["|", "dw", "|"], ["|", "D", "|"],
]);

table("vi: s S C cc c<motion>", vi, showVi, [
	["a|bc", "sX<Esc>", "a|Xc"], ["|abc", "2sX<Esc>", "|Xc"], ["a\n|bc\nd", "SX<Esc>", "a\n|X\nd"], ["ab|c def", "CX<Esc>", "ab|X"],
	["a\n|bc\nd", "ccX<Esc>", "a\n|X\nd"], ["|a\nb\nc", "2ccX<Esc>", "|X\nc"],
	["|foo bar", "cwX<Esc>", "|X bar"], ["f|oo bar", "cwX<Esc>", "f|X bar"], ["|a bc", "cwX<Esc>", "|X bc"], ["|foo bar baz", "c2wX<Esc>", "|X baz"],
	["|foo.bar baz", "cWX<Esc>", "|X baz"], ["foo| bar", "cwX<Esc>", "foo|Xbar"], ["|foo bar", "ceX<Esc>", "|X bar"], ["foo |bar", "cbX<Esc>", "|Xbar"],
	["ab|cd", "c$X<Esc>", "ab|X"], ["a(b|c)d", "ci(X<Esc>", "a(|X)d"], ["|a.b", "ct.X<Esc>", "|X.b"], ["|a.b", "cf.X<Esc>", "|Xb"],
	["|", "ccX<Esc>", "|X"], ["|", "sX<Esc>", "|X"], ["|", "cwX<Esc>", "|X"], ["a|bc", "cw", "a|", "insert"],
]);

table("vi: yy Y y<motion> p P", vi, showVi, [
	["a|b\ncd", "yyp", "ab\n|ab\ncd"], ["a|b\ncd", "yyP", "|ab\nab\ncd"], ["ab\nc|d", "Yp", "ab\ncd\n|cd"], ["|a\nb\nc", "2yyjjp", "a\nb\nc\n|a\nb"],
	["a|b\ncd", "yy2p", "ab\n|ab\nab\ncd"], ["|foo bar", "ywP", "foo| foo bar"], ["|foo bar", "yw$p", "foo barfoo| "], ["foo |bar", "yiw0P", "ba|rfoo bar"],
	["|foo bar", "yep", "ffo|ooo bar"], ["ab|cd", "y$0P", "c|dabcd"], ["|a\nb", "yjGp", "a\nb\n|a\nb"], ["ab|c", "xp", "ab|c"], ["|abc", "xp", "b|ac"],
	["a\n|b\nc", "ddp", "a\nc\n|b"], ["a\n|b\nc", "ddP", "a\n|b\nc"], ["|abc", "x3p", "baa|ac"], ["foo |bar", "ybP", "foo| foo bar"],
	["|", "p", "|"], ["|", "P", "|"], ["|", "yy", "|"], ["|", "yyp", "\n|"], ["|foo bar", "yw", "|foo bar"], ["foo |bar", "y0", "|foo bar"],
]);

table("vi: r J ~", vi, showVi, [
	["a|bc", "rX", "a|Xc"], ["|abc", "2rX", "X|Xc"], ["a|bc", "3rX", "a|bc"], ["|", "rX", "|"], ["a|bc", "r<Esc>", "a|bc"],
	["a|b\n  cd", "J", "ab| cd"], ["|a\nb\nc", "3J", "a b| c"], ["|a\nb\nc", "2J", "a| b\nc"], ["|a\n\nb", "J", "|a\nb"], ["|a \nb", "J", "a |b"],
	["|a\n)", "J", "a|)"], ["|a", "J", "|a"], ["|", "J", "|"], ["|\na", "J", "|a"],
	["|abc", "~", "A|bc"], ["|aBc", "3~", "Ab|C"], ["ab|c", "~", "ab|C"],
]);

table("vi: u Ctrl-r", vi, showVi, [
	["|abc", "xu", "|abc"], ["|abc", "xxu", "|bc"], ["|abc", "xxuu", "|abc"], ["|abc", "xx2u", "|abc"], ["|abc", "xu<C-r>", "|bc"],
	["|abc", "xxuu<C-r><C-r>", "|c"], ["|abc", "xxuu2<C-r>", "|c"], ["|abc", "xux<C-r>", "|bc"], ["|abc", "u", "|abc"], ["|abc", "<C-r>", "|abc"],
	// what was typed in one stay in insert mode is one step, with the change before it
	["|foo bar", "cwone two<Esc>u", "|foo bar"], ["a|b", "oX<CR>Y<Esc>u", "a|b"], ["|a\nb", "ddu", "|a\nb"], ["|a b", "dwibc<Esc>uu", "|a b"],
	["|", "ihi<Esc>u", "|"], ["|", "ihi<Esc>u<C-r>", "h|i"],
]);

table("vi: . repeats the last change", vi, showVi, [
	["|abcd", "x.", "|cd"], ["|abcd", "x..", "|d"], ["|a b c d", "dw.", "|c d"], ["|a\nb\nc\nd", "dd.", "|c\nd"], ["|a\nb\nc\nd\ne", "2dd.", "|e"],
	["|a b c", "cwX<Esc>w.", "X |X c"], ["|abc", "iX<Esc>.", "|XXabc"], ["|ab", "aX<Esc>.", "aX|Xb"], ["|a\nb", "oX<Esc>j.", "a\nX\nb\n|X"],
	["|ab cd", "AX<Esc>.", "ab cdX|X"], ["|abcd", "rXl.", "X|Xcd"], ["|a\nb\nc", "J.", "a b| c"], ["|abc", "xp.", "ba|ac"], ["|abcdef", "x2.", "|def"],
	["|(a) (b)", "ci(X<Esc>f(.", "(X) (|X)"], ["|a b", "dwu.", "|b"], ["|abc", ".", "|abc"], ["|foo bar baz", "dwyw.", "|baz"],
]);

table("vi: text objects after an operator", vi, showVi, [
	["foo b|ar baz", "diw", "foo | baz"], ["foo b|ar baz", "daw", "foo |baz"], ["foo ba|r", "daw", "fo|o"], ["foo|  bar", "diw", "foo|bar"],
	["foo| bar baz", "daw", "foo| baz"], ["a.b|.c", "diw", "a.b|c"], ["|foo", "ciwX<Esc>", "|X"], ["foo b|ar", "yiwP", "foo ba|rbar"],
	['say "h|i there" x', 'di"', 'say "|" x'], ['say "h|i there" x', 'da"', "say | x"], ['|say "hi" x', 'di"', 'say "|" x'], ['"a" |b "c"', 'di"', '"a" b "|"'],
	['a "|b', 'di"', 'a "|b'], ["a 'b|c' d", "ci'X<Esc>", "a '|X' d"],
	["f(a, |b) c", "di(", "f(|) c"], ["f(a, |b) c", "da(", "f| c"], ["f(a, |b) c", "di)", "f(|) c"], ["f(a, |b) c", "dib", "f(|) c"], ["f(a, |b) c", "dab", "f| c"],
	["f((a) |b (c)) d", "di(", "f(|) d"], ["f(|(a) b) d", "di(", "f((|) b) d"], ["f(a|) b", "di(", "f(|) b"], ["f|(a) b", "da(", "f| b"],
	["x[1, |2]y", "di[", "x[|]y"], ["x[1, |2]y", "da]", "x|y"], ["x{a: |1}y", "di{", "x{|}y"], ["x{a: |1}y", "da}", "x|y"], ["x{\n a|\n}y", "di{", "x{|}y"],
	["a |b c", "di(", "a |b c"], ["a (|b c", "di(", "a (|b c"], ["|", "diw", "|"], ["|", "di(", "|"], ['|', 'da"', "|"],
]);

table("vi: visual mode", vi, showVi, [
	["|abcd", "vld", "|cd"], ["|abcd", "vlx", "|cd"], ["ab|cd", "vhd", "a|d"], ["|foo bar", "ved", "| bar"], ["|foo bar", "vwd", "|ar"],
	["|foo bar", "v$d", "|"], ["a|b\ncd\nef", "vjd", "|a\nef"], ["|foo bar", "veyP", "fo|ofoo bar"], ["|foo bar", "vecX<Esc>", "|X bar"],
	["|foo bar", "vlsX<Esc>", "|Xo bar"], ["a.|b.c", "vf.d", "a.|c"], ["a.|b.c", "vF.d", "a|.c"], ["foo b|ar baz", "viwd", "foo | baz"],
	["foo b|ar baz", "vawd", "foo |baz"], ["f(a|b)", "vi(d", "f(|)"], ["f(a|b)", "va(d", "|f"], ['"a|b"', 'vi"d', '"|"'], ["x[a|b]", "va[d", "|x"], ["x{a|b}", "vi{y", "x{|ab}"],
	["a\n|b\nc", "Vd", "a\n|c"], ["|a\nb\nc", "Vjd", "|c"], ["a\nb\n|c", "Vkd", "|a"], ["a\n|b\nc", "VyP", "a\n|b\nb\nc"], ["a\n|bc\nd", "VcX<Esc>", "a\n|X\nd"],
	["|a\nb\nc", "VGd", "|"], ["a\n|b\nc", "Vggx", "|c"], ["|abc", "vl~", "|ABc"], ["|abc", "vlrX", "|XXc"], ["|abcd", "vlohd", "|cd"], ["a|bcd", "vlohd", "|d"],
	["|abc", "v", "|abc", "visual"], ["|abc", "V", "|abc", "vline"], ["|abc", "vl<Esc>", "a|bc", "normal"], ["|abc", "vlv", "a|bc", "normal"],
	["|abc", "vV", "|abc", "vline"], ["|abc", "Vv", "|abc", "visual"], ["|abc", "VV", "|abc", "normal"], ["|", "vd", "|", "normal"], ["|", "Vd", "|", "normal"],
	["|abc", "v3ld", "|"], ["|a b c d", "v2wd", "| d"],
]);

// --- Helix ---

table("helix: h l j k", hx, showHx, [
	["a«b»c", "h", "«a»bc"], ["«a»bc", "h", "«a»bc"], ["«a»bc", "l", "a«b»c"], ["ab«c»", "l", "ab«c»"], ["«a»bcd", "3l", "abc«d»"],
	["«abc»d", "l", "abc«d»"], ["a«bc»d", "h", "a«b»cd"], ["a«b»\ncd", "j", "ab\nc«d»"], ["ab\nc«d»", "k", "a«b»\ncd"], ["«a»\nb\nc", "2j", "a\nb\n«c»"],
	["«a»", "j", "«a»"], ["«a»", "k", "«a»"], ["«»", "h", "«»"], ["«»", "l", "«»"], ["«»", "j", "«»"], ["«»", "k", "«»"],
	["abc«d»\nx\nabcdef", "jj", "abcd\nx\nabc«d»ef"],
]);

table("helix: w b e W B E", hx, showHx, [
	["«f»oo bar baz", "w", "«foo »bar baz"], ["«f»oo bar baz", "ww", "foo «bar »baz"], ["«f»oo bar baz", "www", "foo bar «baz»"], ["fo«o» bar", "w", "foo« »bar"],
	["«f»oo.bar", "w", "«foo».bar"], ["«f»oo.bar baz", "W", "«foo.bar »baz"], ["«f»oo bar baz", "2w", "foo «bar »baz"], ["fo«o»", "w", "fo«o»"],
	["foo «b»ar", "b", "«foo »bar"], ["foo ba«r»", "b", "foo «bar»"], ["foo.ba«r»", "bb", "foo«.»bar"], ["a.b «c»", "B", "«a.b »c"], ["«f»oo", "b", "«f»oo"],
	["«f»oo bar", "e", "«foo» bar"], ["«f»oo bar", "ee", "foo« bar»"], ["«f»oo.bar baz", "E", "«foo.bar» baz"], ["«f»oo bar baz", "2e", "foo« bar» baz"],
	["«»", "w", "«»"], ["«»", "b", "«»"], ["«»", "e", "«»"], ["«»", "W", "«»"], ["«»", "B", "«»"], ["«»", "E", "«»"],
]);

table("helix: f t F T", hx, showHx, [
	["«a».b.c", "f.", "«a.»b.c"], ["«a».b.c", "2f.", "«a.b.»c"], ["«a»b.c", "t.", "«ab».c"], ["a.b.«c»", "F.", "a.b«.c»"], ["a.bc«d»", "T.", "a.«bcd»"],
	["«a»\nb.c", "f.", "«a\nb.»c"], ["«a»bc", "fx", "«a»bc"], ["«»", "fx", "«»"],
]);

table("helix: gh gl gs gg ge x % ; Alt-;", hx, showHx, [
	["  ab«c»", "gh", "« » abc"], ["  «a»bc\nd", "gl", "  ab«c»\nd"], ["  ab«c»", "gs", "  «a»bc"], ["a\nb«c»", "gg", "«a»\nbc"], ["«a»\nbc", "ge", "a\nb«c»"],
	["«a»\nb\nc", "2gg", "a\n«b»\nc"], ["«»", "gg", "«»"], ["«»", "ge", "«»"], ["«»", "gh", "«»"], ["«»", "gl", "«»"], ["«»", "gs", "«»"],
	["a\nb«c»d\ne", "x", "a\n«bcd\n»e"], ["a\nb«c»d\ne", "xx", "a\n«bcd\ne»"], ["«a»\nb\nc", "2x", "«a\nb\n»c"], ["«a»\nb\nc", "x2x", "«a\nb\nc»"], ["a\n«b»", "x", "a\n«b»"],
	["a\n«b»", "xx", "a\n«b»"], ["«a»\n\nb", "xx", "«a\n\n»b"], ["«»", "x", "«»"],
	["a«b»c\nd", "%", "«abc\nd»"], ["«»", "%", "«»"], ["«abc»", ";", "ab«c»"], ["«abc»", "<A-;>;", "«a»bc"], ["«abc»", "<A-;><A-;>;", "ab«c»"],
]);

table("helix: v extends the selection", hx, showHx, [
	["«a»bcd", "vll", "«abc»d"], ["ab«c»d", "vhh", "«abc»d"], ["«a»b\ncd", "vj", "«ab\nc»d"], ["«f»oo bar baz", "vww", "«foo bar »baz"], ["«f»oo bar", "ve", "«foo» bar"],
	["foo ba«r»", "vbb", "«foo bar»"], ["«a».b.c", "vf.f.", "«a.b.»c"], ["a«b»c", "vgl", "a«bc»"], ["a«b»c", "vgh", "«ab»c"], ["a\nb«c»", "vgg", "«a\nbc»"],
	["«a»b\ncd", "vge", "«ab\ncd»"], ["«a»bc", "vl<Esc>l", "ab«c»", "normal"], ["«a»bc", "vlvl", "ab«c»", "normal"], ["«a»bc", "v", "«a»bc", "select"],
	["«a»bcd", "vlld", "«d»", "normal"], ["«a»bcd", "vly", "«ab»cd", "normal"],
]);

table("helix: i a I A o O", hx, showHx, [
	["a«bc»d", "iX<Esc>", "aX«b»cd"], ["a«bc»d", "aX<Esc>", "abcX«d»"], ["  a«b»c", "IX<Esc>", "  X«a»bc"], ["a«b»c\nd", "AX<Esc>", "abcX«\n»d"],
	["a«b»\nc", "oX<Esc>", "ab\nX«\n»c"], ["a\n«b»c", "OX<Esc>", "a\nX«\n»bc"], ["a«bc»d", "i", "a|bcd", "insert"], ["a«bc»d", "a", "abc|d", "insert"],
	["«»", "ihi<Esc>", "h«i»"], ["«»", "ahi<Esc>", "h«i»"], ["«»", "ox<Esc>", "\n«x»"], ["«»", "Ox<Esc>", "x«\n»"], ["«a\n»b", "oX<Esc>", "a\nX«\n»b"],
]);

table("helix: d c y p P", hx, showHx, [
	["a«bc»d", "d", "a«d»"], ["ab«c»", "d", "a«b»"], ["«abc»", "d", "«»"], ["a\n«b\n»c", "d", "a\n«c»"], ["«»", "d", "«»"],
	["a«bc»d", "cX<Esc>", "aX«d»"], ["a«bc»d", "c", "a|d", "insert"], ["«»", "cX<Esc>", "«X»"],
	["a«bc»d", "yp", "abc«bc»d"], ["a«bc»d", "yP", "a«bc»bcd"], ["a«bc»d", "y2p", "abc«bcbc»d"], ["a«b»c", "dp", "ac«b»"], ["a«b»c", "dP", "a«b»c"],
	["«a»\nb", "xyp", "a\n«a\n»b"], ["a\n«b»", "xyp", "a\nb«b»"], ["a\n«b»\nc", "xyP", "a\n«b\n»b\nc"], ["«a»\nb\nc", "xdp", "b\n«a\n»c"],
	["«»", "p", "«»"], ["«»", "P", "«»"], ["«»", "y", "«»"], ["a«bc»d", "y", "a«bc»d"],
]);

// D: from the cursor (the start of a longer selection) to the end of
// the line; the line break stays. The same rows as in
// internal/modal/helix_test.go and the Android app's modal_helix_test.dart.
table("helix: D deletes to the end of the line", hx, showHx, [
	["a«b»cd\nx", "D", "a«\n»x", "normal"], ["ab«c»d", "D", "a«b»", "normal"], ["«a»bcd", "D", "«»", "normal"], ["ab\n«c»d", "D", "ab\n«»"],
	["a «f»oo bar\nx", "wD", "a «\n»x"], ["a «f»oo bar\nx", "w<A-;>D", "a «\n»x"], ["«a»b\ncd\ne", "xD", "«\n»cd\ne"],
	["ab«\n»cd", "D", "ab«\n»cd"], ["a\n«\n»b", "D", "a\n«\n»b"], ["«»", "D", "«»"], ["a«b»\nc", "dDu", "a«b»\nc"],
	["a«b»cd\nx", "Du", "a«b»cd\nx"], ["a«b»cd\nx", "DP", "a«bcd»\nx"], ["a«b»cd\nx\ny", "3D", "a«\n»x\ny"],
	["«a»bcd\nx", "vlD", "«\n»x", "normal"], ["a«b»\ncd\ne", "vjD", "a«\n»e", "normal"], ["ab«\n»cd", "vD", "ab«\n»cd", "normal"],
	["a«b»c", "iD<Esc>", "aD«b»c"], ["a«😀»b\nx", "D", "a«\n»x"],
]);

test("helix: D yanks what it deleted, and nothing when there is nothing", () => {
	const s = feed(hx("a«b»cd\nx"), "D");
	assert.deepEqual([s.register, s.linewise, s.clip, s.undo.length], ["bcd", false, "bcd", 1]);
	const none = feed(hx("ab«\n»cd"), "D");
	assert.deepEqual([none.register, none.undo.length], ["", 0]);
});

table("helix: r ~ J u U", hx, showHx, [
	["a«bc»d", "rX", "a«XX»d"], ["«a\nb»", "rX", "«X\nX»"], ["«»", "rX", "«»"], ["a«bC»d", "~", "a«Bc»d"], ["«»", "~", "«»"],
	["«a»\n  b\nc", "J", "a« »b\nc"], ["«a\nb\nc»", "J", "a b« »c"], ["«a»", "J", "«a»"], ["«»", "J", "«»"],
	["a«bc»d", "du", "a«bc»d"], ["a«b»cd", "ddu", "a«c»d"], ["a«b»cd", "dduu", "a«b»cd"], ["a«b»cd", "dduuU", "a«c»d"], ["a«b»cd", "dduuUU", "a«d»"],
	["a«b»cd", "dd2u2U", "a«d»"], ["a«b»cd", "u", "a«b»cd"], ["a«b»cd", "U", "a«b»cd"], ["a«b»c", "cX Y<Esc>u", "a«b»c"], ["a«b»c", "rXu", "a«b»c"],
	["«»", "ihi<Esc>u", "«»"], ["«»", "ihi<Esc>uU", "h«i»"],
]);

table("helix: match mode mi ma", hx, showHx, [
	["f(a, «b») c", "mi(", "f(«a, b») c"], ["f(a, «b») c", "ma(", "f«(a, b)» c"], ["x[1, «2»]y", "mi[", "x[«1, 2»]y"], ["x[1, «2»]y", "ma[", "x«[1, 2]»y"],
	["x{a: «1»}y", "mi{", "x{«a: 1»}y"], ["x{a: «1»}y", "ma{", "x«{a: 1}»y"], ['say "h«i» there" x', 'mi"', 'say "«hi there»" x'], ['say "h«i» there" x', 'ma"', 'say «"hi there"» x'],
	["it's 'a«b»c' x", "mi'", "it's '«abc»' x"], ["a 'b«c»d' e", "mi'", "a '«bcd»' e"], ["a 'b«c»d' e", "ma'", "a «'bcd'» e"],
	["foo b«a»r baz", "miw", "foo «bar» baz"], ["foo b«a»r baz", "maw", "foo «bar »baz"], ["f(a, «b») c", "mi(d", "f(«)» c"], ["f(a, «b») c", "ma(cX<Esc>", "fX« »c"],
	["a «b» c", "mi(", "a «b» c"], ["f(«)»", "mi(", "f(«)»"], ["«»", "mi(", "«»"], ["«»", "miw", "«»"], ["a«b»", "mx(", "a«b»"],
]);

// --- both ---

test("non-ASCII: no key splits a character", () => {
	const lone = /[\ud800-\udbff](?![\udc00-\udfff])|(?<![\ud800-\udbff])[\udc00-\udfff]/;
	const texts = ["a😀b 😀😀 c", "e\u0301a\u0308 o\u0302u", "👨‍👩‍👧 x 👍🏽 y", "日本語 テキスト", "😀\n😀😀\n\n😀", "😀"];
	const vis = ["h", "l", "j", "k", "w", "b", "e", "W", "B", "E", "0", "^", "$", "gg", "G", "f😀", "t😀", "F😀", "T😀", ";", "x", "X", "D", "dd", "dw", "de", "db",
		"yyp", "ywP", "r😀", "rx", "J", "~", "u", "<C-r>", ".", "vld", "vey", "Vd", "diw", "daw", "s😀<Esc>", "cw😀<Esc>", "i😀<Esc>", "a😀<Esc>", "o😀<Esc>", "p", "P", "2x", "3l"];
	const hxs = ["h", "l", "j", "k", "w", "b", "e", "W", "B", "E", "f😀", "t😀", "F😀", "T😀", "gh", "gl", "gs", "gg", "ge", "x", "%", ";", "<A-;>", "vll", "d", "D", "c😀<Esc>",
		"y", "p", "P", "r😀", "u", "U", "J", "~", "miw", "maw", "i😀<Esc>", "a😀<Esc>", "o😀<Esc>", "O😀<Esc>", "wd", "ed", "bd", "xd"];
	for (const [set, keys] of [["vi", vis], ["helix", hxs]]) {
		for (const text of texts) {
			// From every character, each key; then a walk through all of them.
			let walk = press(init(set, text), "Escape");
			for (let at = 0; at <= text.length; at = Math.max(at + 1, next(text, at))) {
				for (const k of keys) {
					const s = feed(place(init(set, text), at, at), k), sel = selection(s);
					for (const piece of [s.text, s.text.slice(0, sel.start), s.text.slice(sel.end), s.register]) {
						assert.ok(!lone.test(piece), `${set} ${JSON.stringify(text)} at ${at} + ${k} split a character: ${JSON.stringify(piece)}`);
					}
					walk = feed(walk, k);
					assert.ok(!lone.test(walk.text) && !lone.test(walk.text.slice(0, selection(walk).start)), `${set} walk + ${k}`);
				}
			}
		}
	}
});

table("non-ASCII: characters move and go as one", vi, showVi, [
	["|😀b", "l", "😀|b"], ["😀|b", "h", "|😀b"], ["|😀b", "x", "|b"], ["a|😀", "x", "|a"], ["|e\u0301x", "x", "|x"], ["|e\u0301x", "l", "e\u0301|x"],
	["|👨‍👩‍👧x", "x", "|x"], ["|👍🏽x", "l", "👍🏽|x"], ["|😀😀 b", "dw", "|b"], ["|日本語 x", "e", "日本|語 x"], ["|a😀b", "f😀", "a|😀b"], ["|ab", "r😀", "|😀b"],
	["|😀b", "xp", "b|😀"], ["a😀|b\nc😀d", "j", "a😀b\nc😀|d"], ["|äö", "~", "Ä|ö"],
]);

test("starts in insert mode; Esc there is the modal layer's, in normal mode it is not", () => {
	for (const set of ["vi", "helix"]) {
		let s = init(set, "draft");
		assert.equal(s.mode, "insert");
		s = press(s, "x");
		assert.equal(s.consumed, false, "typing is left to the text field");
		s = press(s, "Enter");
		assert.equal(s.consumed, false, "Enter in insert mode keeps its meaning");
		s = press(s, "Escape");
		assert.deepEqual([s.mode, s.consumed], ["normal", true]);
		s = press(s, "Enter");
		assert.equal(s.consumed, false, "Enter in normal mode sends too");
		s = press(s, "Escape");
		assert.deepEqual([s.mode, s.consumed], ["normal", false], "Esc in normal mode keeps its old meaning");
		s = press(press(s, "2"), "Escape");
		assert.deepEqual([s.pending.length, s.consumed], [0, true], "Esc drops a pending count first");
		s = press(press(s, "v"), "Escape");
		assert.deepEqual([s.mode, s.consumed], ["normal", true], "Esc leaves the selection first");
		for (const k of ["q", " ", "Z", "Backspace", "Delete"]) assert.equal(press(s, k).consumed, true, `${k} must not type in normal mode`);
		for (const k of ["ArrowLeft", "Tab", "C-c", "C-v", "M-a", "F5"]) assert.equal(press(s, k).consumed, false, `${k} is the browser's`);
		assert.equal(press(s, set === "vi" ? "x" : "d").text, "draf");
		s = reset(feed(s, set === "vi" ? "yy" : "xy"), "");
		assert.deepEqual([s.mode, s.text, s.register !== ""], ["insert", "", true], "after sending: insert mode, the register stays");
	}
});

test("standard keys: nothing is consumed, nothing changes", () => {
	let s = init("standard", "hello");
	for (const k of ["Escape", "d", "d", "x", "i", "Enter", "C-r", "u", "v", "Backspace"]) {
		s = press(s, k);
		assert.equal(s.consumed, false, k);
	}
	assert.deepEqual([s.text, s.mode, s.pending.length, s.undo.length, label(s)], ["hello", "insert", 0, 0, ""]);
	assert.deepEqual(selection(sync(s, "hello!", 2, 4)), { start: 2, end: 4, backward: false });
});

test("the indicator: mode names and what is pending", () => {
	let s = init("vi", "one two");
	assert.equal(label(s), "INSERT");
	s = press(s, "Escape");
	assert.equal(label(s), "NORMAL");
	assert.equal(label(feed(s, "2")), "NORMAL 2");
	assert.equal(label(feed(s, "2d")), "NORMAL 2d");
	assert.equal(label(feed(s, "d3")), "NORMAL d3");
	assert.equal(label(feed(s, "2d3w")), "NORMAL");
	assert.equal(label(feed(s, "ci")), "NORMAL ci");
	assert.equal(label(feed(s, "g")), "NORMAL g");
	assert.equal(label(feed(s, "v")), "VISUAL");
	assert.equal(label(feed(s, "V")), "V-LINE");
	let h = init("helix", "one two");
	assert.equal(label(h), "INS");
	h = press(h, "Escape");
	assert.equal(label(h), "NOR");
	assert.equal(label(feed(h, "v")), "SEL");
	assert.equal(label(feed(h, "mi")), "NOR mi");
	assert.equal(label(feed(h, "3")), "NOR 3");
});

test("the register goes to the clipboard once, and counts do not run away", () => {
	let s = feed(vi("|foo bar"), "dw");
	assert.deepEqual([s.register, s.clip, s.linewise], ["foo ", "foo ", false]);
	s = press(s, "l");
	assert.equal(s.clip, null, "only the key that yanked says so");
	s = feed(s, "yy");
	assert.deepEqual([s.register, s.clip, s.linewise], ["bar\n", "bar\n", true]);
	assert.equal(feed(hx("a«bc»d"), "y").clip, "bc");
	assert.equal(feed(hx("a«bc»d"), "d").register, "bc");
	assert.equal(feed(vi("|abc"), "99999999x").text, "");
	assert.ok(feed(vi("|abc"), "yl99999999p").text.length < 20000);
	assert.equal(feed(vi("|a b"), "x" + "ix<Esc>".repeat(300)).undo.length, 200, "the undo history is bounded");
});

test("sync: what happens in the text field reaches the state", () => {
	// insert mode: the field types
	let s = sync(init("vi", ""), "hello", 5, 5);
	assert.equal(showVi(press(s, "Escape")), "hell|o");
	assert.equal(showVi(feed(press(s, "Escape"), "u")), "|", "what was typed is one undo step");
	// normal mode: untouched field, same state
	s = press(s, "Escape");
	const shown = selection(s);
	assert.deepEqual(shown, { start: 4, end: 5, backward: false }, "the block cursor is one character");
	assert.equal(sync(s, s.text, shown.start, shown.end), s);
	// a click
	assert.equal(showVi(sync(s, "hello", 1, 1)), "h|ello");
	assert.equal(showVi(sync(s, "hello", 5, 5)), "hell|o", "a click behind the line lands on its last character");
	// a mouse selection becomes a visual one
	let v = sync(s, "hello", 1, 4);
	assert.deepEqual([v.mode, v.anchor, v.cursor], ["visual", 1, 3]);
	assert.equal(showVi(feed(v, "d")), "h|o");
	// text put there from outside (a paste, a starter chip) can be undone
	v = sync(s, "hello world", 11, 11);
	assert.equal(showVi(v), "hello worl|d");
	assert.equal(feed(v, "u").text, "hello");
	// Helix
	let h = press(sync(init("helix", ""), "hello", 5, 5), "Escape");
	assert.deepEqual(selection(h), { start: 4, end: 5, backward: false });
	h = sync(h, "hello", 1, 3);
	assert.equal(showHx(h), "h«el»lo");
	assert.deepEqual(selection(feed(hx("a«bc»d"), "<A-;>")), { start: 1, end: 3, backward: true });
	// empty text and line ends have no character to show as a block
	assert.deepEqual(selection(press(init("vi", ""), "Escape")), { start: 0, end: 0, backward: false });
	assert.deepEqual(selection(vi("a\n|\nb")), { start: 2, end: 2, backward: false });
	assert.deepEqual(selection(feed(vi("a\n|b\nc"), "V")), { start: 2, end: 4, backward: false });
});

test("keyName: key events as the core names them", () => {
	assert.equal(keyName({ key: "a" }), "a");
	assert.equal(keyName({ key: "Escape" }), "Escape");
	assert.equal(keyName({ key: "r", ctrlKey: true }), "C-r");
	assert.equal(keyName({ key: "[", ctrlKey: true }), "Escape");
	assert.equal(keyName({ key: ";", altKey: true }), "A-;");
	assert.equal(keyName({ key: "…", code: "Semicolon", altKey: true }), "A-;");
	assert.equal(keyName({ key: "{", ctrlKey: true, altKey: true }), "{", "AltGr on Windows");
	assert.equal(keyName({ key: "c", metaKey: true }), "M-c");
	for (const key of ["Shift", "Control", "Alt", "Meta", "Dead", "Process", "Unidentified"]) assert.equal(keyName({ key }), null);
});

test("text objects on their own", () => {
	assert.deepEqual(textObject("a (b) c", 3, "i("), { start: 3, end: 4 });
	assert.deepEqual(textObject("a (b) c", 3, "a)"), { start: 2, end: 5 });
	assert.deepEqual(textObject("a <b> c", 3, "i<"), { start: 3, end: 4 });
	assert.deepEqual(textObject("()", 0, "i("), { start: 1, end: 1 });
	assert.equal(textObject("a b", 1, "i("), null);
	assert.equal(textObject("", 0, "iw"), null);
	assert.equal(textObject("abc", 1, "iq"), null);
});
