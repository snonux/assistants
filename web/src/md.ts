// A small Markdown renderer that builds DOM nodes.
//
// Model output is untrusted, and so is everything a model quotes from
// the web. This renderer never parses HTML: every character of the
// input ends up in a text node, and the only attributes it sets are a
// link's href (http, https and mailto only), a code block's
// language label and its "closed" mark. There is no sanitiser because there is nothing to
// sanitise.
//
// Supported: paragraphs, headings, fenced and indented code, block
// quotes, ordered and unordered lists (nested), tables, horizontal
// rules; inline code, bold, italic, strikethrough, links and bare URLs.
//
// The input is also hostile in size and shape: a model can be made to
// repeat what a fetched page says. So nesting has a depth (below it the
// text is shown plain), and no pattern here may take time quadratic in
// the length of a line: none has two adjacent parts that can share a
// run of the same characters, and the inline spans that scan ahead for
// their closing mark give up after SPAN characters.

import { add, h } from "./dom.js";

export function renderMarkdown(src: string): DocumentFragment {
	const out = document.createDocumentFragment();
	blocks(src.replace(/\r\n?/g, "\n").split("\n"), out, 0);
	return out;
}

// MAX_DEPTH is how deep quotes and lists may nest. Real answers stay
// under ten; thousands of ">" would otherwise recurse until the stack
// is full.
const MAX_DEPTH = 30;
// SPAN is how far code, bold and a link's label may reach in a line. An
// opening mark that is never closed otherwise makes the matcher read
// to the end of the line, once per mark.
const SPAN = 1000;

const FENCE_START = /^ {0,3}(```+|~~~+)(.*)$/;
const HEADING_START = /^ {0,3}(#{1,6})\s+(.*)$/;
const RULE = /^ {0,3}([-*_])(\s*\1){2,}\s*$/;
const ITEM = /^(\s*)([-*+]|\d{1,9}[.)])\s+(.*)$/;

// fence reads a code fence line: its marks and the language after
// them. The rest of the line is checked in a second step, which keeps
// the pattern free of two neighbours that both match spaces.
function fence(line: string): { marks: string; lang: string } | null {
	const m = FENCE_START.exec(line);
	if (!m) return null;
	const lang = m[2]!.trim();
	return /^[\w+#.-]*$/.test(lang) ? { marks: m[1]!, lang } : null;
}

// heading reads a heading line: its level and its text, without the
// closing run of "#" some writers add.
function heading(line: string): { level: number; text: string } | null {
	const m = HEADING_START.exec(line);
	if (!m) return null;
	let text = m[2]!.trimEnd();
	let end = text.length;
	while (end > 0 && text[end - 1] === "#") end--;
	text = text.slice(0, end).trimEnd();
	return { level: m[1]!.length, text };
}

// tableSeparator: the line under a table's head, cells of dashes with
// optional colons.
function tableSeparator(line: string): boolean {
	let s = line.trim();
	if (!s.includes("-")) return false;
	if (s.startsWith("|")) s = s.slice(1);
	if (s.endsWith("|")) s = s.slice(0, -1);
	return s.split("|").every((cell) => /^:?-+:?$/.test(cell.trim()));
}

function blocks(lines: string[], out: Node, depth: number): void {
	if (depth > MAX_DEPTH) {
		// Too deep to be meant: the rest is shown as it was written.
		out.appendChild(h("p", {}, lines.join("\n")));
		return;
	}
	let i = 0;
	while (i < lines.length) {
		const line = lines[i]!;
		if (line.trim() === "") { i++; continue; }
		const f = fence(line);
		if (f) { i = codeBlock(lines, i, f.marks, f.lang, out); continue; }
		const head = heading(line);
		if (head) {
			const el = h(`h${Math.min(head.level + 1, 6)}` as "h2");
			inline(head.text, el);
			out.appendChild(el);
			i++;
			continue;
		}
		if (RULE.test(line)) { out.appendChild(h("hr")); i++; continue; }
		if (/^ {0,3}>/.test(line)) { i = quote(lines, i, out, depth); continue; }
		if (ITEM.test(line)) { i = list(lines, i, out, depth); continue; }
		if (line.includes("|") && i + 1 < lines.length && tableSeparator(lines[i + 1]!)) {
			i = table(lines, i, out);
			continue;
		}
		i = paragraph(lines, i, out);
	}
}

// codeBlock renders a fenced block. A fence the model has not closed
// yet (the answer is still streaming) runs to the end of the text; a
// finished one is marked "closed", which is what lets a block that
// holds an SVG document be shown as a picture (svg.ts) once it is whole.
function codeBlock(lines: string[], start: number, marks: string, lang: string, out: Node): number {
	const body: string[] = [];
	let closed = false;
	let i = start + 1;
	for (; i < lines.length; i++) {
		const close = fence(lines[i]!);
		if (close && close.marks[0] === marks[0] && close.marks.length >= marks.length && !close.lang) { i++; closed = true; break; }
		body.push(lines[i]!);
	}
	const code = h("code", {}, body.join("\n"));
	const pre = h("pre", lang ? { "data-lang": lang } : {}, code);
	out.appendChild(h("div", { class: closed ? "code closed" : "code" }, pre));
	return i;
}

function quote(lines: string[], start: number, out: Node, depth: number): number {
	const inner: string[] = [];
	let i = start;
	for (; i < lines.length && /^ {0,3}>/.test(lines[i]!); i++) inner.push(lines[i]!.replace(/^ {0,3}> ?/, ""));
	const el = h("blockquote");
	blocks(inner, el, depth + 1);
	out.appendChild(el);
	return i;
}

// list renders consecutive items of one indentation level; deeper
// indented lines belong to the item above and are rendered recursively.
function list(lines: string[], start: number, out: Node, depth: number): number {
	const first = ITEM.exec(lines[start]!)!;
	const indent = first[1]!.length;
	const ordered = /\d/.test(first[2]!);
	const el = ordered ? h("ol") : h("ul");
	if (ordered) {
		const n = parseInt(first[2]!, 10);
		if (n !== 1) el.setAttribute("start", String(n));
	}
	let i = start;
	while (i < lines.length) {
		const m = ITEM.exec(lines[i]!);
		if (!m || m[1]!.length !== indent || /\d/.test(m[2]!) !== ordered) break;
		const body = [m[3]!];
		i++;
		// Continuation: blank lines followed by indented text, or lines
		// indented deeper than the marker.
		while (i < lines.length) {
			const next = lines[i]!;
			const deeper = /^\s*/.exec(next)![0].length > indent;
			if (next.trim() === "") {
				const after = lines[i + 1];
				if (after !== undefined && after.trim() !== "" && /^\s*/.exec(after)![0].length > indent) { body.push(""); i++; continue; }
				break;
			}
			if (!deeper) break;
			body.push(next.slice(Math.min(indent + 2, /^\s*/.exec(next)![0].length)));
			i++;
		}
		const li = h("li");
		if (body.length === 1) inline(body[0]!, li);
		else blocks(body, li, depth + 1);
		el.appendChild(li);
		while (i < lines.length && lines[i]!.trim() === "" && i + 1 < lines.length && ITEM.test(lines[i + 1]!)) i++;
	}
	out.appendChild(el);
	return i;
}

function cells(line: string): string[] {
	let s = line.trim();
	if (s.startsWith("|")) s = s.slice(1);
	if (s.endsWith("|") && !s.endsWith("\\|")) s = s.slice(0, -1);
	return s.split(/(?<!\\)\|/).map((c) => c.trim().replace(/\\\|/g, "|"));
}

function table(lines: string[], start: number, out: Node): number {
	const head = cells(lines[start]!);
	const align = cells(lines[start + 1]!).map((c) => (c.endsWith(":") ? (c.startsWith(":") ? "center" : "right") : ""));
	const row = (texts: string[], tag: "th" | "td") => {
		const tr = h("tr");
		head.forEach((_, n) => {
			const cell = h(tag, align[n] ? { class: `align-${align[n]}` } : {});
			inline(texts[n] ?? "", cell);
			tr.appendChild(cell);
		});
		return tr;
	};
	const body = h("tbody");
	let i = start + 2;
	for (; i < lines.length && lines[i]!.includes("|") && lines[i]!.trim() !== ""; i++) body.appendChild(row(cells(lines[i]!), "td"));
	// The wrapper scrolls sideways: a wide table must not widen the page
	// on a phone.
	out.appendChild(h("div", { class: "table-wrap" }, h("table", {}, h("thead", {}, row(head, "th")), body)));
	return i;
}

function paragraph(lines: string[], start: number, out: Node): number {
	const text: string[] = [];
	let i = start;
	for (; i < lines.length; i++) {
		const line = lines[i]!;
		if (line.trim() === "" || fence(line) || heading(line) || RULE.test(line) || /^ {0,3}>/.test(line)) break;
		if (i > start && ITEM.test(line)) break;
		text.push(line);
	}
	const p = h("p");
	let broken = false; // the line before asked for a line break
	text.forEach((line, n) => {
		if (n > 0) p.appendChild(broken ? h("br") : document.createTextNode("\n"));
		// Two spaces or a backslash at the end ask for a line break.
		// Read with string functions: a pattern anchored at the end is
		// tried from every space of a long run.
		broken = line.endsWith("  ") || line.endsWith("\\");
		inline(line.endsWith("\\") ? line.slice(0, -1) : broken ? line.trimEnd() : line, p);
	});
	out.appendChild(p);
	return i;
}

// One pattern finds the next inline construct; text between matches is
// appended as text nodes.
const INLINE = new RegExp([
	`(\`+)([\\s\\S]{0,${SPAN}}?[^\`])\\1(?!\`)`,            // 1,2 code
	// The address may hold one level of parentheses, as Wikipedia's do.
	`\\[([^\\]\\n]{1,${SPAN}})\\]` + "\\(\\s*<?((?:[^\\s()<>]|\\([^\\s()<>]*\\))+)>?(?:\\s+\"[^\"]*\")?\\s*\\)", // 3,4 link
	`(\\*\\*|__)(?=\\S)([\\s\\S]{0,${SPAN}}?\\S)\\5`,     // 5,6 bold
	"(\\*|_)(?=\\S)([^*_\\n]*?\\S)\\7(?![\\w*])",       // 7,8 italic
	"~~(?=\\S)([^~\\n]*?\\S)~~",                        // 9 strike
	"(https?:\\/\\/[^\\s<>\"')\\]]+[^\\s<>\"').,;:!?\\]])", // 10 bare URL
	"\\\\([\\\\`*_{}\\[\\]()#+\\-.!|~>])",               // 11 escape
].join("|"));

export function inline(text: string, out: Node, depth = 0): void {
	// Marks inside marks: a few levels are meant, more are not.
	if (depth > MAX_DEPTH) { add(out, text); return; }
	let last = 0;
	// A matcher of its own per call: inline() calls itself for the text
	// inside bold and links, and a shared matcher's position would be
	// reset under the caller, which then never ends.
	const re = new RegExp(INLINE.source, "g");
	for (let m = re.exec(text); m; m = re.exec(text)) {
		// An underscore inside a word (snake_case) is not emphasis.
		if (m[7] === "_" && /\w/.test(text[m.index - 1] ?? "")) { re.lastIndex = m.index + 1; continue; }
		if (m.index > last) add(out, text.slice(last, m.index));
		last = m.index + m[0].length;
		if (m[1]) out.appendChild(h("code", {}, m[2]!.replace(/^ (.*) $/, "$1")));
		else if (m[3]) out.appendChild(link(m[4]!, m[3], depth));
		else if (m[5]) { const b = h("strong"); inline(m[6]!, b, depth + 1); out.appendChild(b); }
		else if (m[7]) { const e = h("em"); inline(m[8]!, e, depth + 1); out.appendChild(e); }
		else if (m[9]) { const s = h("del"); inline(m[9], s, depth + 1); out.appendChild(s); }
		else if (m[10]) out.appendChild(link(m[10], m[10], depth));
		else if (m[11]) add(out, m[11]);
	}
	if (last < text.length) add(out, text.slice(last));
}

// LINK is what may become clickable: an absolute web address or a mail
// address, judged by the text as written. Parsing the address first
// would be too kind: a browser reads "http:/api/x" or "https:x" as
// relative to the page, which is this app's own origin.
const LINK = /^(https?:\/\/|mailto:)/i;

// link renders an anchor for web and mail addresses and plain text for
// everything else: a javascript: or data: URL from a model must never
// become clickable.
function link(href: string, label: string, depth: number): Node {
	if (!LINK.test(href)) {
		const span = document.createElement("span");
		inline(label === href ? href : `${label} (${href})`.replace(/[[\]()]/g, ""), span, depth + 1);
		return span;
	}
	const a = h("a", { href, target: "_blank", rel: "noopener noreferrer nofollow" });
	if (label === href) a.textContent = label;
	else inline(label, a, depth + 1);
	return a;
}
