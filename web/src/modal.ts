// Modal editing (Vi and Helix keys) as a pure function: press(state,
// key) returns the next state. Nothing here touches the DOM, so node
// tests cover every key and the Android app can follow the same shape.
// modalbind.ts feeds key events in and writes text and selection back.
//
// Positions are UTF-16 offsets, as a textarea counts them, but they
// only ever rest on the start of a character: a surrogate pair, a base
// letter with its combining marks or an emoji joined with ZWJ moves and
// is deleted as one.
//
// While in insert mode the text field itself does the typing (that is
// what keeps IME composition and on-screen keyboards working); the
// binding reports the result with sync() before the next key.

export type KeySet = "standard" | "vi" | "helix";
export type Mode = "insert" | "normal" | "visual" | "vline" | "select";

interface Snap { text: string; anchor: number; cursor: number }
// Insert remembers how insert mode was entered: the state to undo to,
// and enough to work out afterwards what was typed (for the dot).
interface Insert { base: Snap; text: string; at: number; keys: string[] | null }
interface Change { keys: string[]; typed: string }
interface Find { key: string; ch: string }

export interface State {
	readonly keys: KeySet;
	readonly text: string;
	// Insert mode: the field's selection. Vi normal: cursor is the
	// character under the block. Visual and Helix: the selection runs
	// from anchor to cursor, both characters included.
	readonly anchor: number;
	readonly cursor: number;
	readonly mode: Mode;
	readonly pending: readonly string[]; // count, operator, prefix typed so far
	readonly register: string;
	readonly linewise: boolean; // Vi: the register holds whole lines
	readonly undo: readonly Snap[];
	readonly redo: readonly Snap[];
	readonly last: Change | null; // Vi: what the dot repeats
	readonly find: Find | null; // Vi: what ; repeats
	readonly col: number; // the column j and k try to keep, -1 when unset
	readonly ins: Insert | null;
	readonly consumed: boolean; // did the last key belong to the modal layer
	readonly clip: string | null; // set by the last key: text for the system clipboard
}

interface Cmd { count: number; counted: boolean; op: string; key: string; arg: string }
interface Span { start: number; end: number }
interface Range extends Span { linewise: boolean }
interface Target { pos: number; kind: "excl" | "incl" | "line" }
interface Ctx { t: string; pos: number; count: number; counted: boolean; arg: string; op: boolean; col: number; find: Find | null }

const MAX_UNDO = 200;
const MAX_COUNT = 9999; // 99999x must not freeze the page

// --- characters and lines ---

const JOINED = /[\p{M}\u200d\u{1f3fb}-\u{1f3ff}]/u;

function cpAt(t: string, i: number): string {
	const c = t.codePointAt(i);
	return c === undefined ? "" : String.fromCodePoint(c);
}

// inside: offset i would split a character.
function inside(t: string, i: number): boolean {
	if (i <= 0 || i >= t.length) return false;
	const c = t.charCodeAt(i), p = t.charCodeAt(i - 1);
	if (c >= 0xdc00 && c <= 0xdfff && p >= 0xd800 && p <= 0xdbff) return true;
	return p === 0x200d || JOINED.test(cpAt(t, i));
}

export function next(t: string, i: number): number {
	if (i >= t.length) return t.length;
	i++;
	while (inside(t, i)) i++;
	return i;
}

export function prev(t: string, i: number): number {
	if (i <= 0) return 0;
	i--;
	while (inside(t, i)) i--;
	return i;
}

function lineStart(t: string, i: number): number {
	return i <= 0 ? 0 : t.lastIndexOf("\n", i - 1) + 1;
}

// lineEnd is the offset of the line's newline, or the text's length.
function lineEnd(t: string, i: number): number {
	const e = t.indexOf("\n", i);
	return e < 0 ? t.length : e;
}

function lastCol(t: string, i: number): number {
	const s = lineStart(t, i), e = lineEnd(t, i);
	return e > s ? prev(t, e) : s;
}

function indentEnd(t: string, i: number): number {
	let p = lineStart(t, i);
	const e = lineEnd(t, i);
	while (p < e && (t[p] === " " || t[p] === "\t")) p++;
	return p;
}

// clampVi: in Vi's normal mode the cursor sits on a character, never
// behind the last one of a line (an empty line has only its start).
function clampVi(t: string, i: number): number {
	i = Math.max(0, Math.min(i, t.length));
	const s = lineStart(t, i), e = lineEnd(t, i);
	return i >= e && e > s ? prev(t, e) : i;
}

function firstNonBlank(t: string, i: number): number {
	return clampVi(t, indentEnd(t, i));
}

// hxMax: Helix may rest on a newline, and behind the last one.
function hxMax(t: string): number {
	return t === "" || t.endsWith("\n") ? t.length : prev(t, t.length);
}

function lineAt(t: string, n: number): number {
	let s = 0;
	for (let k = 1; k < n; k++) {
		const e = t.indexOf("\n", s);
		if (e < 0) break;
		s = e + 1;
	}
	return s;
}

function columns(t: string, pos: number): number {
	let n = 0;
	for (let i = lineStart(t, pos); i < pos; i = next(t, i)) n++;
	return n;
}

// vertical moves whole lines and lands in column col, or at the line's
// end when it is shorter. null: there was no line to move to.
function vertical(t: string, pos: number, lines: number, col: number): number | null {
	let s = lineStart(t, pos), moved = 0;
	for (; moved < Math.abs(lines); moved++) {
		if (lines > 0) {
			const e = lineEnd(t, s);
			if (e >= t.length) break;
			s = e + 1;
		} else {
			if (s === 0) break;
			s = lineStart(t, s - 1);
		}
	}
	if (!moved) return null;
	const e = lineEnd(t, s);
	let i = s;
	for (let k = col; k > 0 && i < e; k--) i = next(t, i);
	return i;
}

function times(n: number, p: number, step: (p: number) => number): number {
	for (; n > 0; n--) p = step(p);
	return p;
}

// --- words ---

// cls: 0 blank, 1 word, 2 punctuation; a WORD (big) is all non-blank.
function cls(ch: string, big: boolean): number {
	if (ch === "" || /\s/.test(ch)) return 0;
	if (big) return 1;
	return /[\p{L}\p{N}\p{M}_]/u.test(ch) ? 1 : 2;
}

function emptyLine(t: string, i: number): boolean {
	return t[i] === "\n" && (i === 0 || t[i - 1] === "\n");
}

// wordFwd: the start of the next word. With stops (Vi) an empty line
// counts as a word.
function wordFwd(t: string, i: number, big: boolean, stops: boolean): number {
	const from = i, c = cls(cpAt(t, i), big);
	while (c !== 0 && i < t.length && cls(cpAt(t, i), big) === c) i = next(t, i);
	while (i < t.length && cls(cpAt(t, i), big) === 0 && !(stops && i > from && emptyLine(t, i))) i = next(t, i);
	return i;
}

// wordEnd: the last character of the word ahead; the text's length
// when there is none.
function wordEnd(t: string, i: number, big: boolean): number {
	i = next(t, i);
	while (i < t.length && cls(cpAt(t, i), big) === 0) i = next(t, i);
	if (i >= t.length) return t.length;
	const c = cls(cpAt(t, i), big);
	while (next(t, i) < t.length && cls(cpAt(t, next(t, i)), big) === c) i = next(t, i);
	return i;
}

function wordBack(t: string, i: number, big: boolean, stops: boolean): number {
	if (i <= 0) return 0;
	i = prev(t, i);
	while (i > 0 && cls(cpAt(t, i), big) === 0 && !(stops && emptyLine(t, i))) i = prev(t, i);
	const c = cls(cpAt(t, i), big);
	while (c !== 0 && i > 0 && cls(cpAt(t, prev(t, i)), big) === c) i = prev(t, i);
	return i;
}

// findChar is f, t, F and T. Vi looks in the line only, Helix in the
// whole text. again: a repeated t or T must step over the character it
// stopped in front of, or it would never move.
function findChar(c: Ctx, key: string, ch: string, again: boolean, inLine: boolean): Target | null {
	const fwd = key === "f" || key === "t", till = key === "t" || key === "T";
	const s = inLine ? lineStart(c.t, c.pos) : 0, e = inLine ? lineEnd(c.t, c.pos) : c.t.length;
	let p = c.pos;
	if (till && again) p = fwd ? next(c.t, p) : prev(c.t, p);
	for (let n = 0; n < c.count; n++) {
		p = fwd ? c.t.indexOf(ch, next(c.t, p)) : p > 0 ? c.t.lastIndexOf(ch, p - 1) : -1;
		if (p < s || p >= e) return null;
	}
	if (till) p = fwd ? prev(c.t, p) : next(c.t, p);
	return { pos: p, kind: fwd ? "incl" : "excl" };
}

// --- text objects ---

const PAIRS: Record<string, string> = { "(": "()", ")": "()", b: "()", "[": "[]", "]": "[]", "{": "{}", "}": "{}", B: "{}", "<": "<>", ">": "<>" };

// textObject resolves iw, a(, i" and so on at pos: arg is "i" or "a"
// and the object's character.
export function textObject(t: string, pos: number, arg: string): Span | null {
	const around = arg[0] === "a", ch = arg.slice(1);
	if (ch === "w" || ch === "W") return wordObject(t, pos, around, ch === "W");
	if (ch === '"' || ch === "'" || ch === "`") return quoteObject(t, pos, ch, around);
	const pair = PAIRS[ch];
	return pair ? pairObject(t, pos, pair[0]!, pair[1]!, around) : null;
}

function wordObject(t: string, pos: number, around: boolean, big: boolean): Span | null {
	const s = lineStart(t, pos), e = lineEnd(t, pos);
	if (pos >= e) return null;
	const k = (i: number) => cls(cpAt(t, i), big);
	const grow = (a: number, b: number, c: number): [number, number] => {
		while (a > s && k(prev(t, a)) === c) a = prev(t, a);
		while (b < e && k(b) === c) b = next(t, b);
		return [a, b];
	};
	let [a, b] = grow(pos, next(t, pos), k(pos));
	if (!around) return { start: a, end: b };
	// "a word" takes the blanks behind it, or those in front when
	// there are none behind; on blanks it takes the word that follows.
	if (b < e && (k(pos) === 0 || k(b) === 0)) [, b] = grow(b, b, k(b));
	else if (k(pos) !== 0 && a > s && k(prev(t, a)) === 0) [a] = grow(a, a, 0);
	return { start: a, end: b };
}

// quoteObject pairs the quotes of the line from its start; the pair
// around pos wins, else the first one behind it. Where that pairing
// breaks (the apostrophe of "it's" in front of a quoted word), the
// nearest quotes on both sides of pos are taken.
function quoteObject(t: string, pos: number, q: string, around: boolean): Span | null {
	const s = lineStart(t, pos), e = lineEnd(t, pos);
	const span = (open: number, close: number) => (around ? { start: open, end: close + 1 } : { start: open + 1, end: close });
	let open = t.indexOf(q, s);
	while (open >= 0 && open < e) {
		const close = t.indexOf(q, open + 1);
		if (close < 0 || close >= e) break;
		if (close >= pos) return span(open, close);
		open = t.indexOf(q, close + 1);
	}
	const before = pos > s ? t.lastIndexOf(q, pos - 1) : -1, after = t.indexOf(q, pos);
	return before >= s && after >= 0 && after < e ? span(before, after) : null;
}

function pairObject(t: string, pos: number, open: string, close: string, around: boolean): Span | null {
	let o = -1, c = -1, depth = 0;
	for (let i = t[pos] === open ? pos : pos - 1; i >= 0 && o < 0; i--) {
		if (t[i] === close) depth++;
		else if (t[i] === open && depth-- === 0) o = i;
	}
	if (o < 0) return null;
	depth = 0;
	for (let i = o + 1; i < t.length && c < 0; i++) {
		if (t[i] === open) depth++;
		else if (t[i] === close && depth-- === 0) c = i;
	}
	if (c < 0) return null;
	return around ? { start: o, end: c + 1 } : { start: o + 1, end: c };
}

// --- state helpers ---

function make(keys: KeySet, text: string): State {
	const at = text.length, base = { text, anchor: at, cursor: at };
	return {
		keys, text, anchor: at, cursor: at, mode: "insert", pending: [], register: "", linewise: false,
		undo: [], redo: [], last: null, find: null, col: -1, ins: { base, text, at, keys: null }, consumed: false, clip: null,
	};
}

// init: a composer starts in insert mode, so that typing a message
// works as it always did.
export function init(keys: KeySet, text = ""): State {
	return make(keys, text);
}

// reset is init for the next message: the register, the dot and the
// last find outlive the text that was sent.
export function reset(s: State, text = ""): State {
	return { ...make(s.keys, text), register: s.register, linewise: s.linewise, last: s.last, find: s.find };
}

// place puts cursor and selection somewhere without a key (tests, and
// a binding that restores a position).
export function place(s: State, anchor: number, cursor: number, mode: Mode = "normal"): State {
	return { ...s, anchor, cursor, mode, pending: [], ins: mode === "insert" ? s.ins : null };
}

function snapOf(s: State): Snap {
	return { text: s.text, anchor: s.anchor, cursor: s.cursor };
}

// edit changes the text and remembers the state before it for undo.
function edit(s: State, text: string, cursor: number, anchor = cursor): State {
	if (text === s.text) return { ...s, cursor, anchor };
	return { ...s, text, cursor, anchor, undo: [...s.undo, snapOf(s)].slice(-MAX_UNDO), redo: [] };
}

// insertAt enters insert mode with the caret at `at`. s is the state
// before the command: whatever the command removed (cw) and what is
// typed afterwards are undone together.
function insertAt(s: State, at: number, keys: string[] | null, text = s.text): State {
	return { ...s, text, mode: "insert", anchor: at, cursor: at, ins: { base: snapOf(s), text, at, keys } };
}

function yank(s: State, text: string, linewise: boolean): State {
	return text ? { ...s, register: text, linewise, clip: text } : s;
}

function restore(s: State, redo: boolean, n: number): State {
	let out = s;
	for (; n > 0; n--) {
		const from = redo ? out.redo : out.undo, snap = from[from.length - 1];
		if (!snap) break;
		const rest = from.slice(0, -1), other = [...(redo ? out.undo : out.redo), snapOf(out)];
		out = { ...out, ...snap, undo: redo ? other : rest, redo: redo ? rest : other };
	}
	if (out.keys !== "vi") return out;
	const at = clampVi(out.text, out.cursor);
	return { ...out, cursor: at, anchor: at };
}

// insertText types into insert mode, as the text field would. The dot
// uses it to type again, tests use it to type at all.
export function insertText(s: State, str: string): State {
	if (s.mode !== "insert") return s;
	const lo = Math.min(s.anchor, s.cursor), hi = Math.max(s.anchor, s.cursor);
	const at = lo + str.length;
	return { ...s, text: s.text.slice(0, lo) + str + s.text.slice(hi), anchor: at, cursor: at };
}

// typed: what insert mode added at the place it was entered; "" when
// the text changed in any other way (then the dot repeats less).
function typed(ins: Insert, text: string): string {
	const n = text.length - ins.text.length;
	if (n < 0 || !text.startsWith(ins.text.slice(0, ins.at)) || !text.endsWith(ins.text.slice(ins.at))) return "";
	return text.slice(ins.at, ins.at + n);
}

function leaveInsert(s: State): State {
	const ins = s.ins, t = s.text;
	let { undo, redo, last } = s;
	if (ins && t !== ins.base.text) {
		undo = [...undo, ins.base].slice(-MAX_UNDO);
		redo = [];
	}
	if (ins?.keys) last = { keys: ins.keys, typed: typed(ins, t) };
	// Vi steps back onto the last character typed; Helix stays.
	const caret = Math.min(s.cursor, t.length);
	const at = s.keys === "vi" ? clampVi(t, caret > lineStart(t, caret) ? prev(t, caret) : caret) : Math.min(caret, hxMax(t));
	return { ...s, mode: "normal", anchor: at, cursor: at, pending: [], ins: null, undo, redo, last };
}

function mapRange(t: string, r: Span, fn: (ch: string) => string): string {
	let out = "";
	for (let i = r.start; i < r.end; i = next(t, i)) {
		const ch = t.slice(i, Math.min(next(t, i), r.end));
		out += ch === "\n" ? ch : fn(ch);
	}
	return t.slice(0, r.start) + out + t.slice(r.end);
}

function toggleCase(ch: string): string {
	return ch === ch.toLowerCase() ? ch.toUpperCase() : ch.toLowerCase();
}

// joinLines joins the line at pos with the n lines below, as J does:
// the next line's indent becomes one blank, or none where a blank
// would be wrong.
function joinLines(t: string, pos: number, n: number): { text: string; pos: number } | null {
	let at = -1;
	for (; n > 0; n--) {
		const e = lineEnd(t, pos);
		if (e >= t.length) break;
		let b = e + 1;
		while (b < t.length && (t[b] === " " || t[b] === "\t")) b++;
		const bare = e === lineStart(t, e) || /\s/.test(t[e - 1]!) || b >= t.length || t[b] === "\n" || t[b] === ")";
		t = t.slice(0, e) + (bare ? "" : " ") + t.slice(b);
		at = pos = e;
	}
	return at < 0 ? null : { text: t, pos: at };
}

// pasteLines puts whole lines (reg ends in a newline) below or above
// the line of pos and says where they went.
function pasteLines(t: string, pos: number, reg: string, after: boolean): { text: string } & Span {
	if (!after) {
		const at = lineStart(t, pos);
		return { text: t.slice(0, at) + reg + t.slice(at), start: at, end: at + reg.length };
	}
	const e = lineEnd(t, pos);
	if (e >= t.length) return { text: `${t}\n${reg.slice(0, -1)}`, start: e + 1, end: e + reg.length };
	return { text: t.slice(0, e + 1) + reg + t.slice(e + 1), start: e + 1, end: e + 1 + reg.length };
}

// --- Vi: motions ---

type Motion = (c: Ctx) => Target | null;
const excl = (pos: number): Target => ({ pos, kind: "excl" });
const incl = (pos: number): Target => ({ pos, kind: "incl" });

function lines(c: Ctx, n: number): Target | null {
	const p = vertical(c.t, c.pos, n, c.col);
	return p === null ? null : { pos: p, kind: "line" };
}

// below: the line count-1 under the cursor, for $ and dd with a count.
function below(c: Ctx): number {
	return c.count > 1 ? vertical(c.t, c.pos, c.count - 1, 0) ?? c.pos : c.pos;
}

// changeWord is the w of cw: it ends with the word, as Vi has it,
// instead of taking the blanks behind it too.
function changeWord(c: Ctx, big: boolean): Target {
	let p = c.pos;
	for (let n = 0; n < c.count; n++) {
		while (n > 0 && p < c.t.length && cls(cpAt(c.t, p), big) === 0) p = next(c.t, p);
		const k = cls(cpAt(c.t, p), big);
		while (k !== 0 && p < c.t.length && cls(cpAt(c.t, p), big) === k) p = next(c.t, p);
	}
	return excl(p);
}

const VI_MOTIONS: Record<string, Motion> = {
	h: (c) => excl(times(c.count, c.pos, (p) => (p > lineStart(c.t, p) ? prev(c.t, p) : p))),
	// An operator may reach behind the last character (dl deletes it).
	l: (c) => excl(times(c.count, c.pos, (p) => (p < (c.op ? lineEnd(c.t, p) : lastCol(c.t, p)) ? next(c.t, p) : p))),
	j: (c) => lines(c, c.count),
	k: (c) => lines(c, -c.count),
	w: (c) => excl(times(c.count, c.pos, (p) => wordFwd(c.t, p, false, true))),
	W: (c) => excl(times(c.count, c.pos, (p) => wordFwd(c.t, p, true, true))),
	b: (c) => excl(times(c.count, c.pos, (p) => wordBack(c.t, p, false, true))),
	B: (c) => excl(times(c.count, c.pos, (p) => wordBack(c.t, p, true, true))),
	e: (c) => incl(times(c.count, c.pos, (p) => wordEnd(c.t, p, false))),
	E: (c) => incl(times(c.count, c.pos, (p) => wordEnd(c.t, p, true))),
	cw: (c) => changeWord(c, false),
	cW: (c) => changeWord(c, true),
	"0": (c) => excl(lineStart(c.t, c.pos)),
	"^": (c) => excl(firstNonBlank(c.t, c.pos)),
	$: (c) => (c.op ? excl(lineEnd(c.t, below(c))) : incl(lastCol(c.t, below(c)))),
	gg: (c) => ({ pos: firstNonBlank(c.t, lineAt(c.t, c.counted ? c.count : 1)), kind: "line" }),
	G: (c) => ({ pos: firstNonBlank(c.t, c.counted ? lineAt(c.t, c.count) : lineStart(c.t, c.t.length)), kind: "line" }),
	f: (c) => findChar(c, "f", c.arg, false, true),
	t: (c) => findChar(c, "t", c.arg, false, true),
	F: (c) => findChar(c, "F", c.arg, false, true),
	T: (c) => findChar(c, "T", c.arg, false, true),
	";": (c) => (c.find ? findChar(c, c.find.key, c.find.ch, true, true) : null),
	line: (c) => ({ pos: below(c), kind: "line" }), // dd, cc, yy
};

function ctxOf(s: State, cmd: Cmd, op: boolean): Ctx {
	const col = s.col >= 0 ? s.col : columns(s.text, s.cursor);
	return { t: s.text, pos: s.cursor, count: cmd.count, counted: cmd.counted, arg: cmd.arg, op, col, find: s.find };
}

function viTarget(s: State, cmd: Cmd, op: boolean): Target | null {
	return VI_MOTIONS[cmd.key]?.(ctxOf(s, cmd, op)) ?? null;
}

// --- Vi: operators ---

function opRange(t: string, from: number, target: Target): Range {
	const lo = Math.min(from, target.pos), hi = Math.max(from, target.pos);
	if (target.kind === "line") return { start: lineStart(t, lo), end: lineEnd(t, hi), linewise: true };
	return { start: lo, end: target.kind === "incl" ? Math.min(next(t, hi), t.length) : hi, linewise: false };
}

// wordOpEnd: dw on the last word of a line stops at the line's end
// instead of eating the newline and the next line's indent. On an
// empty line there is only the newline to take.
function wordOpEnd(t: string, start: number, end: number): number {
	let i = end;
	while (i > start && /\s/.test(t[i - 1]!)) i--;
	const nl = t.indexOf("\n", i);
	if (nl < 0 || nl >= end) return end;
	return nl === start ? start + 1 : nl;
}

// applyOp runs d, c or y over a range. A linewise range spans the
// lines' text without the last newline, which d removes as well.
function applyOp(s: State, op: string, r: Range, keys: string[] | null): State {
	const t = s.text, body = t.slice(r.start, r.end);
	if (!r.linewise && !body && op !== "c") return s;
	const y = yank(s, r.linewise ? `${body}\n` : body, r.linewise);
	if (op === "y") {
		const stay = r.linewise && lineStart(t, s.cursor) === r.start;
		const at = stay ? s.cursor : r.linewise ? firstNonBlank(t, r.start) : clampVi(t, r.start);
		return { ...y, cursor: at, anchor: at };
	}
	if (op === "c") return insertAt(y, r.start, keys, t.slice(0, r.start) + t.slice(r.end));
	let a = r.start, b = r.end;
	if (r.linewise) {
		if (b < t.length) b++;
		else if (a > 0) a--;
	}
	const text = t.slice(0, a) + t.slice(b);
	const at = Math.min(a, text.length);
	return edit(y, text, r.linewise ? firstNonBlank(text, lineStart(text, at)) : clampVi(text, at));
}

function operate(s: State, cmd: Cmd, keys: string[] | null): State {
	const t = s.text;
	if (cmd.key === "obj") {
		const o = textObject(t, s.cursor, cmd.arg);
		return o ? applyOp(s, cmd.op, { ...o, linewise: false }, keys) : s;
	}
	const word = cmd.key === "w" || cmd.key === "W";
	const change = cmd.op === "c" && word && cls(cpAt(t, s.cursor), false) !== 0;
	const target = viTarget(s, change ? { ...cmd, key: `c${cmd.key}` } : cmd, true);
	if (!target) return s;
	const r = opRange(t, s.cursor, target);
	if (word && !change) r.end = wordOpEnd(t, r.start, r.end);
	return applyOp(s, cmd.op, r, keys);
}

// --- Vi: the other commands ---

type ViCommand = (s: State, cmd: Cmd, keys: string[] | null) => State;

function viPaste(s: State, cmd: Cmd): State {
	const reg = s.register.repeat(cmd.count), t = s.text, after = cmd.key === "p";
	if (!reg) return s;
	if (s.linewise) {
		const r = pasteLines(t, s.cursor, reg, after);
		return edit(s, r.text, firstNonBlank(r.text, r.start));
	}
	const at = after ? Math.min(next(t, s.cursor), lineEnd(t, s.cursor)) : s.cursor;
	const text = t.slice(0, at) + reg + t.slice(at);
	return edit(s, text, clampVi(text, prev(text, at + reg.length)));
}

// viChars: the count characters from the cursor on, within the line.
function viChars(s: State, count: number): Span {
	const e = lineEnd(s.text, s.cursor);
	return { start: s.cursor, end: times(count, s.cursor, (p) => (p < e ? next(s.text, p) : p)) };
}

function viReplace(s: State, cmd: Cmd): State {
	const r = viChars(s, cmd.count);
	if (columns(s.text, r.end) - columns(s.text, r.start) < cmd.count) return s; // Vi refuses when the line is too short
	const text = mapRange(s.text, r, () => cmd.arg);
	return edit(s, text, s.cursor + cmd.arg.length * (cmd.count - 1));
}

function viTilde(s: State, cmd: Cmd): State {
	const r = viChars(s, cmd.count);
	const text = mapRange(s.text, r, toggleCase);
	return edit(s, text, clampVi(text, r.end + text.length - s.text.length));
}

function viJoin(s: State, cmd: Cmd): State {
	const j = joinLines(s.text, s.cursor, Math.max(1, cmd.count - 1));
	return j ? edit(s, j.text, clampVi(j.text, j.pos)) : s;
}

// viRepeat is the dot: the keys of the last change again, and the text
// that was typed if it ended in insert mode.
function viRepeat(s: State, cmd: Cmd): State {
	const last = s.last;
	if (!last) return s;
	let out = s;
	for (let n = 0; n < cmd.count; n++) {
		for (const k of last.keys) out = press(out, k);
		if (out.mode === "insert") out = press(insertText(out, last.typed), "Escape");
	}
	return { ...out, last };
}

function viOpen(s: State, keys: string[] | null, above: boolean): State {
	const t = s.text, at = above ? lineStart(t, s.cursor) : lineEnd(t, s.cursor);
	return insertAt(s, above ? at : at + 1, keys, `${t.slice(0, at)}\n${t.slice(at)}`);
}

const VI_COMMANDS: Record<string, ViCommand> = {
	i: (s, _, keys) => insertAt(s, s.cursor, keys),
	a: (s, _, keys) => insertAt(s, Math.min(next(s.text, s.cursor), lineEnd(s.text, s.cursor)), keys),
	I: (s, _, keys) => insertAt(s, indentEnd(s.text, s.cursor), keys),
	A: (s, _, keys) => insertAt(s, lineEnd(s.text, s.cursor), keys),
	o: (s, _, keys) => viOpen(s, keys, false),
	O: (s, _, keys) => viOpen(s, keys, true),
	p: viPaste,
	P: viPaste,
	r: viReplace,
	"~": viTilde,
	J: viJoin,
	u: (s, cmd) => restore(s, false, cmd.count),
	"C-r": (s, cmd) => restore(s, true, cmd.count),
	".": viRepeat,
	v: (s) => ({ ...s, mode: "visual", anchor: s.cursor }),
	V: (s) => ({ ...s, mode: "vline", anchor: s.cursor }),
};

// Keys that are short for an operator with a motion.
const VI_ALIAS: Record<string, [string, string]> = {
	x: ["d", "l"], X: ["d", "h"], D: ["d", "$"], C: ["c", "$"], s: ["c", "l"], S: ["c", "line"], Y: ["y", "line"],
};
const VISUAL_OPS: Record<string, string> = { d: "d", x: "d", y: "y", c: "c", s: "c" };

function visualRange(s: State): Range {
	const t = s.text, lo = Math.min(s.anchor, s.cursor), hi = Math.max(s.anchor, s.cursor);
	if (s.mode === "vline") return { start: lineStart(t, lo), end: lineEnd(t, hi), linewise: true };
	return { start: lo, end: Math.min(next(t, hi), t.length), linewise: false };
}

function runVisual(s: State, cmd: Cmd): State {
	const k = cmd.key, t = s.text;
	if (k === "v" || k === "V") {
		const mode = k === "v" ? "visual" : "vline";
		return s.mode === mode ? { ...s, mode: "normal", anchor: s.cursor } : { ...s, mode };
	}
	if (k === "o") return { ...s, anchor: s.cursor, cursor: s.anchor };
	if (k === "obj") {
		const o = textObject(t, s.cursor, cmd.arg);
		return o && o.end > o.start ? { ...s, mode: "visual", anchor: o.start, cursor: prev(t, o.end) } : s;
	}
	const r = visualRange(s), normal: State = { ...s, mode: "normal", cursor: r.start, anchor: r.start };
	if (VISUAL_OPS[k]) return applyOp({ ...normal, cursor: Math.min(s.anchor, s.cursor) }, VISUAL_OPS[k]!, r, null);
	if (k === "~" || k === "r") {
		const text = mapRange(t, r, k === "r" ? () => cmd.arg : toggleCase);
		return edit(normal, text, clampVi(text, r.start));
	}
	const target = viTarget(s, cmd, false);
	return target ? { ...s, cursor: clampVi(t, target.pos) } : s;
}

function runNormal(s: State, cmd: Cmd, keys: string[]): State {
	const alias = cmd.op ? undefined : VI_ALIAS[cmd.key];
	if (alias) cmd = { ...cmd, op: alias[0], key: alias[1] };
	if (cmd.op) return operate(s, cmd, keys);
	const command = VI_COMMANDS[cmd.key];
	if (command) return command(s, cmd, keys);
	const target = viTarget(s, cmd, false);
	return target ? { ...s, cursor: clampVi(s.text, target.pos) } : s;
}

function runVi(s: State, cmd: Cmd, keys: string[]): State {
	if ("fFtT".includes(cmd.key)) s = { ...s, find: { key: cmd.key, ch: cmd.arg } };
	if (s.mode !== "normal") return runVisual(s, cmd);
	let out = runNormal(s, cmd, keys);
	if (out.mode !== "normal") return out;
	out = { ...out, anchor: out.cursor };
	// The dot repeats whatever changed the text, but not itself or undo.
	const again = out.text !== s.text && !["u", "C-r", "."].includes(cmd.key);
	return again ? { ...out, last: { keys, typed: "" } } : out;
}

// --- Helix ---

const HX_MOVES: Record<string, (c: Ctx) => number | null> = {
	h: (c) => times(c.count, c.pos, (p) => prev(c.t, p)),
	l: (c) => Math.min(times(c.count, c.pos, (p) => next(c.t, p)), hxMax(c.t)),
	j: (c) => vertical(c.t, c.pos, c.count, c.col),
	k: (c) => vertical(c.t, c.pos, -c.count, c.col),
	gh: (c) => lineStart(c.t, c.pos),
	gl: (c) => lastCol(c.t, c.pos),
	gs: (c) => indentEnd(c.t, c.pos),
	gg: (c) => (c.counted ? lineAt(c.t, c.count) : 0),
	ge: (c) => prev(c.t, c.t.length),
};

// hxWord is w, e and b the Helix way: the motion selects what it
// passed. A cursor on the last character before a boundary starts the
// selection behind the boundary, so that w w w picks word after word.
function hxWord(t: string, pos: number, key: string, count: number): { anchor: number; cursor: number } | null {
	const big = key !== key.toLowerCase(), k = key.toLowerCase(), back = k === "b";
	const kind = (i: number) => cls(cpAt(t, i), big);
	let a = pos, c = pos, moved = false;
	for (; count > 0; count--) {
		const n = back ? prev(t, c) : next(t, c);
		if (back ? c <= 0 : n >= t.length) break;
		a = kind(n) !== kind(c) ? n : c;
		if (back) c = wordBack(t, c, big, false);
		else if (k === "w") c = prev(t, wordFwd(t, a, big, false));
		else c = Math.min(wordEnd(t, c, big), prev(t, t.length));
		moved = true;
	}
	return moved ? { anchor: a, cursor: c } : null;
}

// hxSelect runs a motion: it makes a new selection, or in select mode
// moves only the cursor end of the one there is.
function hxSelect(s: State, cmd: Cmd): State {
	const t = s.text, k = cmd.key, extend = s.mode === "select";
	let anchor = s.anchor, cursor: number | null = null;
	if (HX_MOVES[k]) {
		cursor = HX_MOVES[k]!(ctxOf(s, cmd, false));
		anchor = cursor ?? anchor;
	} else if (k.length === 1 && "fFtT".includes(k)) {
		cursor = findChar(ctxOf(s, cmd, false), k, cmd.arg, false, false)?.pos ?? null;
		anchor = s.cursor;
	} else if (k.length === 1 && "wbeWBE".includes(k)) {
		const w = hxWord(t, s.cursor, k, cmd.count);
		cursor = w?.cursor ?? null;
		anchor = w?.anchor ?? anchor;
	} else if (k === "obj") {
		const o = textObject(t, s.cursor, cmd.arg);
		if (o && o.end > o.start) return { ...s, anchor: o.start, cursor: prev(t, o.end) };
	}
	if (cursor === null) return s;
	return { ...s, anchor: extend ? s.anchor : anchor, cursor };
}

function hxRange(s: State): Span {
	const lo = Math.min(s.anchor, s.cursor), hi = Math.max(s.anchor, s.cursor);
	return { start: lo, end: Math.min(next(s.text, hi), s.text.length) };
}

// hxLine is x: the whole line with its newline; once a line is
// selected, the next one too.
function hxLine(s: State, cmd: Cmd): State {
	const t = s.text, r = hxRange(s), hi = Math.max(s.anchor, s.cursor);
	const last = (i: number) => (lineEnd(t, i) < t.length ? lineEnd(t, i) : lastCol(t, i));
	const start = lineStart(t, r.start);
	let end = last(hi), n = cmd.count;
	if (r.start !== start || hi !== end) n--; // the first x completes the line
	for (; n > 0 && t[end] === "\n" && end + 1 < t.length; n--) end = last(end + 1);
	return { ...s, anchor: start, cursor: end };
}

function hxDelete(s: State, insert: boolean): State {
	const r = hxRange(s), t = s.text;
	const y = yank(s, t.slice(r.start, r.end), false);
	const text = t.slice(0, r.start) + t.slice(r.end);
	if (insert) return insertAt(y, r.start, null, text);
	return edit(y, text, Math.min(r.start, hxMax(text)));
}

// hxKillLine is D: from the start of the selection (the cursor, when it
// is one character) to the end of the line the selection ends in, so
// that nothing selected survives. The line break stays, and on it or on
// an empty line there is nothing to delete: no undo step then. The
// count is ignored, as in Helix's kill_to_line_end.
function hxKillLine(s: State): State {
	const t = s.text, start = hxRange(s).start, end = lineEnd(t, Math.max(s.anchor, s.cursor));
	if (end <= start) return { ...s, mode: "normal" };
	const text = t.slice(0, start) + t.slice(end);
	return { ...edit(yank(s, t.slice(start, end), false), text, Math.min(start, hxMax(text))), mode: "normal" };
}

// hxPaste: text that ends in a newline goes on lines of its own, as in
// Helix; what was pasted is selected afterwards.
function hxPaste(s: State, cmd: Cmd): State {
	const reg = s.register.repeat(cmd.count), t = s.text, r = hxRange(s), after = cmd.key === "p";
	if (!reg) return s;
	if (reg.endsWith("\n")) {
		const p = pasteLines(t, after ? Math.max(s.anchor, s.cursor) : r.start, reg, after);
		return edit(s, p.text, prev(p.text, p.end), p.start);
	}
	const at = after ? r.end : r.start, text = t.slice(0, at) + reg + t.slice(at);
	return edit(s, text, prev(text, at + reg.length), at);
}

function hxMap(s: State, fn: (ch: string) => string): State {
	const r = hxRange(s), text = mapRange(s.text, r, fn);
	const grown = text.length - s.text.length; // ß becomes SS
	return edit(s, text, s.cursor + (s.cursor >= s.anchor ? grown : 0), s.anchor + (s.anchor > s.cursor ? grown : 0));
}

function hxJoin(s: State): State {
	const r = hxRange(s);
	const inside = s.text.slice(r.start, Math.max(r.start, r.end - 1)).split("\n").length - 1;
	const j = joinLines(s.text, r.start, Math.max(1, inside));
	return j ? edit(s, j.text, Math.min(j.pos, hxMax(j.text))) : s;
}

function hxOpen(s: State, above: boolean): State {
	const t = s.text, r = hxRange(s);
	const at = above ? lineStart(t, r.start) : lineEnd(t, Math.max(s.anchor, s.cursor));
	return insertAt(s, above ? at : at + 1, null, `${t.slice(0, at)}\n${t.slice(at)}`);
}

const HX_ACTIONS: Record<string, (s: State, cmd: Cmd) => State> = {
	i: (s) => insertAt(s, hxRange(s).start, null),
	a: (s) => insertAt(s, hxRange(s).end, null),
	I: (s) => insertAt(s, indentEnd(s.text, hxRange(s).start), null),
	A: (s) => insertAt(s, lineEnd(s.text, Math.max(s.anchor, s.cursor)), null),
	o: (s) => hxOpen(s, false),
	O: (s) => hxOpen(s, true),
	d: (s) => hxDelete(s, false),
	D: hxKillLine,
	c: (s) => hxDelete(s, true),
	y: (s) => ({ ...yank(s, s.text.slice(hxRange(s).start, hxRange(s).end), false), mode: "normal" }),
	p: hxPaste,
	P: hxPaste,
	r: (s, cmd) => hxMap(s, () => cmd.arg),
	"~": (s) => hxMap(s, toggleCase),
	u: (s, cmd) => restore(s, false, cmd.count),
	U: (s, cmd) => restore(s, true, cmd.count),
	J: hxJoin,
	x: hxLine,
	"%": (s) => ({ ...s, anchor: 0, cursor: prev(s.text, s.text.length) }),
	";": (s) => ({ ...s, anchor: s.cursor }),
	"A-;": (s) => ({ ...s, anchor: s.cursor, cursor: s.anchor }),
	v: (s) => ({ ...s, mode: s.mode === "select" ? "normal" : "select" }),
};

function runHx(s: State, cmd: Cmd): State {
	const out = HX_ACTIONS[cmd.key]?.(s, cmd) ?? hxSelect(s, cmd);
	// Every action but the ones that are about the selection ends select mode.
	const stays = out.mode !== "select" || out.text === s.text || cmd.key === "r" || cmd.key === "~";
	return stays ? out : { ...out, mode: "normal" };
}

// --- keys ---

// argCount: how many more keys belong to this one (fx, gg, ci", mi().
function argCount(key: string, s: State, op: string): number {
	if (key === "g" || (key.length === 1 && "fFtT".includes(key)) || (key === "r" && !op)) return 1;
	if (s.keys === "helix") return key === "m" ? 2 : 0;
	return (key === "i" || key === "a") && (op !== "" || s.mode !== "normal") ? 1 : 0;
}

// parse reads the keys typed so far as [count] [operator [count]] key
// [argument]. "more": the command is not complete yet.
function parse(keys: readonly string[], s: State): Cmd | "more" | "bad" {
	let i = 0;
	const num = (): number => {
		let n = "";
		while (i < keys.length && /^[0-9]$/.test(keys[i]!) && (n !== "" || keys[i] !== "0")) n += keys[i++];
		return n ? Number(n) : 0;
	};
	const n1 = num();
	let key = keys[i++], op = "", n2 = 0, arg = "";
	if (key === undefined) return "more";
	if (s.keys === "vi" && s.mode === "normal" && (key === "d" || key === "c" || key === "y")) {
		op = key;
		n2 = num();
		key = keys[i++];
		if (key === undefined) return "more";
		if (key === op) key = "line"; // dd, cc, yy
	}
	const want = argCount(key, s, op), rest = keys.slice(i, i + want);
	if (rest.length < want) return "more";
	if (rest.some((k) => [...k].length !== 1)) return "bad";
	if (key === "g") key = `g${rest[0]}`;
	else if (want === 2) [key, arg] = ["obj", rest.join("")];
	else if (want === 1 && (key === "i" || key === "a")) [key, arg] = ["obj", key + rest[0]];
	else arg = rest.join("");
	return { count: Math.min((n1 || 1) * (n2 || 1), MAX_COUNT), counted: n1 > 0 || n2 > 0, op, key, arg };
}

function escape(s: State): State {
	if (s.mode !== "normal") return { ...s, mode: "normal", pending: [], anchor: s.keys === "vi" ? s.cursor : s.anchor };
	if (s.pending.length) return { ...s, pending: [] };
	return { ...s, consumed: false }; // nothing to leave: Esc keeps its old meaning
}

const CHORDS = new Set(["C-r", "A-;"]);

// press is the whole machine: one key in, the next state out. consumed
// says whether the key was the modal layer's; if not, the caller treats
// it as it always did (typing, Enter to send, Esc to stop).
export function press(s: State, key: string): State {
	const base: State = { ...s, consumed: true, clip: null };
	if (s.keys === "standard") return { ...base, consumed: false };
	if (s.mode === "insert") return key === "Escape" ? leaveInsert(base) : { ...base, consumed: false };
	if (key === "Escape") return escape(base);
	// Outside insert mode nothing may type or delete by itself.
	if (key === "Backspace" || key === "Delete") return { ...base, pending: [] };
	// Enter, arrows, Ctrl+C: not ours, unless they break off a command.
	if ([...key].length > 1 && !CHORDS.has(key)) return { ...base, pending: [], consumed: s.pending.length > 0 };
	const keys = [...s.pending, key];
	const cmd = parse(keys, s);
	if (cmd === "more") return { ...base, pending: keys };
	if (cmd === "bad") return { ...base, pending: [] };
	const ready: State = { ...base, pending: [] };
	const out = s.keys === "vi" ? runVi(ready, cmd, keys) : runHx(ready, cmd);
	const upDown = !cmd.op && (cmd.key === "j" || cmd.key === "k");
	return { ...out, col: upDown ? (s.col >= 0 ? s.col : columns(s.text, s.cursor)) : -1 };
}

// keyName turns a key event into the name press() knows: "a", "Escape",
// "C-r", "A-;". null: a modifier on its own, nothing to do.
export function keyName(e: { key: string; code?: string; ctrlKey?: boolean; altKey?: boolean; metaKey?: boolean }): string | null {
	if (["Shift", "Control", "Alt", "Meta", "AltGraph", "CapsLock", "Dead", "Process", "Unidentified"].includes(e.key)) return null;
	if (e.metaKey) return `M-${e.key}`;
	// Ctrl+Alt is how Windows reports AltGr: { and [ on many layouts.
	if (e.ctrlKey && e.altKey) return e.key;
	if (e.ctrlKey) return e.key === "[" ? "Escape" : `C-${e.key}`;
	// macOS turns Alt+; into another character; the key's place says which it was.
	if (e.altKey) return e.code === "Semicolon" ? "A-;" : `A-${e.key}`;
	return e.key;
}

// --- what the binding shows ---

// sync takes over what happened in the text field: typing in insert
// mode, and outside it a click, a mouse selection, a paste or text the
// page put there. A change of text made outside insert mode can be undone.
export function sync(s: State, text: string, start: number, end: number): State {
	if (s.keys === "standard" || s.mode === "insert") {
		return text === s.text && start === s.anchor && end === s.cursor ? s : { ...s, text, anchor: start, cursor: end };
	}
	const shown = selection(s);
	if (text === s.text && start === shown.start && end === shown.end) return s;
	let out: State = { ...s, pending: [] };
	if (text !== s.text) out = { ...out, text, undo: [...s.undo, snapOf(s)].slice(-MAX_UNDO), redo: [] };
	const lo = Math.min(start, text.length), hi = Math.min(end, text.length);
	const last = hi > lo ? prev(text, hi) : lo;
	if (s.keys === "helix") return { ...out, mode: "normal", anchor: lo, cursor: last };
	if (last > lo) return { ...out, mode: "visual", anchor: lo, cursor: last };
	return { ...out, mode: "normal", anchor: clampVi(text, lo), cursor: clampVi(text, lo) };
}

// selection is what the text field should select: the caret in insert
// mode, else the block cursor (one character, where there is one) or
// the visual selection.
export function selection(s: State): Span & { backward: boolean } {
	const t = s.text, lo = Math.min(s.anchor, s.cursor), hi = Math.max(s.anchor, s.cursor);
	const backward = s.cursor < s.anchor;
	if (s.keys === "standard" || s.mode === "insert") return { start: lo, end: hi, backward };
	if (s.mode === "vline") return { start: lineStart(t, lo), end: Math.min(lineEnd(t, hi) + 1, t.length), backward };
	if (s.keys === "vi" && s.mode === "normal") {
		const c = Math.min(s.cursor, t.length);
		return { start: c, end: c < t.length && t[c] !== "\n" ? next(t, c) : c, backward: false };
	}
	return { start: Math.min(lo, t.length), end: Math.min(next(t, hi), t.length), backward };
}

const LABELS: Record<string, Record<Mode, string>> = {
	vi: { insert: "INSERT", normal: "NORMAL", visual: "VISUAL", vline: "V-LINE", select: "VISUAL" },
	helix: { insert: "INS", normal: "NOR", select: "SEL", visual: "SEL", vline: "SEL" },
};

// label is the mode indicator's text: the mode and, while a command is
// being typed, its count and operator. "" with standard keys.
export function label(s: State): string {
	const name = LABELS[s.keys]?.[s.mode] ?? "";
	return s.pending.length ? `${name} ${s.pending.join("")}` : name;
}
