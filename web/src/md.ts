// A small Markdown renderer that builds DOM nodes.
//
// Model output is untrusted, and so is everything a model quotes from
// the web. This renderer never parses HTML: every character of the
// input ends up in a text node, and the only attributes it sets are a
// link's href (http, https and mailto only) and a code block's
// language label. There is no sanitiser because there is nothing to
// sanitise.
//
// Supported: paragraphs, headings, fenced and indented code, block
// quotes, ordered and unordered lists (nested), tables, horizontal
// rules; inline code, bold, italic, strikethrough, links and bare URLs.

import { add, h } from "./dom.js";

export function renderMarkdown(src: string): DocumentFragment {
	const out = document.createDocumentFragment();
	blocks(src.replace(/\r\n?/g, "\n").split("\n"), out);
	return out;
}

const FENCE = /^ {0,3}(```+|~~~+)\s*([\w+#.-]*)\s*$/;
const HEADING = /^ {0,3}(#{1,6})\s+(.*?)\s*#*\s*$/;
const RULE = /^ {0,3}([-*_])(\s*\1){2,}\s*$/;
const ITEM = /^(\s*)([-*+]|\d{1,9}[.)])\s+(.*)$/;
const TABLE_SEP = /^\s*\|?\s*:?-{1,}:?\s*(\|\s*:?-{1,}:?\s*)*\|?\s*$/;

function blocks(lines: string[], out: Node): void {
	let i = 0;
	while (i < lines.length) {
		const line = lines[i]!;
		if (line.trim() === "") { i++; continue; }
		const fence = FENCE.exec(line);
		if (fence) { i = codeBlock(lines, i, fence[1]!, fence[2] ?? "", out); continue; }
		const heading = HEADING.exec(line);
		if (heading) {
			const el = h(`h${Math.min(heading[1]!.length + 1, 6)}` as "h2");
			inline(heading[2]!, el);
			out.appendChild(el);
			i++;
			continue;
		}
		if (RULE.test(line)) { out.appendChild(h("hr")); i++; continue; }
		if (/^ {0,3}>/.test(line)) { i = quote(lines, i, out); continue; }
		if (ITEM.test(line)) { i = list(lines, i, out); continue; }
		if (line.includes("|") && i + 1 < lines.length && TABLE_SEP.test(lines[i + 1]!) && lines[i + 1]!.includes("-")) {
			i = table(lines, i, out);
			continue;
		}
		i = paragraph(lines, i, out);
	}
}

// codeBlock renders a fenced block. A fence the model has not closed
// yet (the answer is still streaming) runs to the end of the text.
function codeBlock(lines: string[], start: number, fence: string, lang: string, out: Node): number {
	const body: string[] = [];
	let i = start + 1;
	for (; i < lines.length; i++) {
		const close = FENCE.exec(lines[i]!);
		if (close && close[1]![0] === fence[0] && close[1]!.length >= fence.length && !close[2]) { i++; break; }
		body.push(lines[i]!);
	}
	const code = h("code", {}, body.join("\n"));
	const pre = h("pre", lang ? { "data-lang": lang } : {}, code);
	out.appendChild(h("div", { class: "code" }, pre));
	return i;
}

function quote(lines: string[], start: number, out: Node): number {
	const inner: string[] = [];
	let i = start;
	for (; i < lines.length && /^ {0,3}>/.test(lines[i]!); i++) inner.push(lines[i]!.replace(/^ {0,3}> ?/, ""));
	const el = h("blockquote");
	blocks(inner, el);
	out.appendChild(el);
	return i;
}

// list renders consecutive items of one indentation level; deeper
// indented lines belong to the item above and are rendered recursively.
function list(lines: string[], start: number, out: Node): number {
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
		else blocks(body, li);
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
		if (line.trim() === "" || FENCE.test(line) || HEADING.test(line) || RULE.test(line) || /^ {0,3}>/.test(line)) break;
		if (i > start && ITEM.test(line)) break;
		text.push(line);
	}
	const p = h("p");
	text.forEach((line, n) => {
		if (n > 0) p.appendChild(/ {2,}$|\\$/.test(text[n - 1]!) ? h("br") : document.createTextNode("\n"));
		inline(line.replace(/( {2,}|\\)$/, ""), p);
	});
	out.appendChild(p);
	return i;
}

// One pattern finds the next inline construct; text between matches is
// appended as text nodes.
const INLINE = new RegExp([
	"(`+)([\\s\\S]*?[^`])\\1(?!`)",                     // 1,2 code
	// The address may hold one level of parentheses, as Wikipedia's do.
	"\\[([^\\]\\n]+)\\]\\(\\s*<?((?:[^\\s()<>]|\\([^\\s()<>]*\\))+)>?(?:\\s+\"[^\"]*\")?\\s*\\)", // 3,4 link
	"(\\*\\*|__)(?=\\S)([\\s\\S]*?\\S)\\5",             // 5,6 bold
	"(\\*|_)(?=\\S)([^*_\\n]*?\\S)\\7(?![\\w*])",       // 7,8 italic
	"~~(?=\\S)([^~\\n]*?\\S)~~",                        // 9 strike
	"(https?:\\/\\/[^\\s<>\"')\\]]+[^\\s<>\"').,;:!?\\]])", // 10 bare URL
	"\\\\([\\\\`*_{}\\[\\]()#+\\-.!|~>])",               // 11 escape
].join("|"));

export function inline(text: string, out: Node): void {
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
		else if (m[3]) out.appendChild(link(m[4]!, m[3]));
		else if (m[5]) { const b = h("strong"); inline(m[6]!, b); out.appendChild(b); }
		else if (m[7]) { const e = h("em"); inline(m[8]!, e); out.appendChild(e); }
		else if (m[9]) { const s = h("del"); inline(m[9], s); out.appendChild(s); }
		else if (m[10]) out.appendChild(link(m[10], m[10]));
		else if (m[11]) add(out, m[11]);
	}
	if (last < text.length) add(out, text.slice(last));
}

// link renders an anchor for web and mail addresses and plain text for
// everything else: a javascript: or data: URL from a model must never
// become clickable.
function link(href: string, label: string): Node {
	let ok = false;
	try {
		const url = new URL(href, "https://invalid.invalid/");
		ok = ["http:", "https:", "mailto:"].includes(url.protocol) && url.host !== "invalid.invalid";
		if (url.protocol === "mailto:") ok = true;
	} catch {
		ok = false;
	}
	if (!ok) {
		const span = document.createElement("span");
		inline(label === href ? href : `${label} (${href})`.replace(/[[\]()]/g, ""), span);
		return span;
	}
	const a = h("a", { href, target: "_blank", rel: "noopener noreferrer nofollow" });
	if (label === href) a.textContent = label;
	else inline(label, a);
	return a;
}
