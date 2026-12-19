// What is said when an answer is read aloud: Markdown in, sentences
// out. No DOM and no imports: node tests it against
// testdata/speech_cases.json, the file the Android app (Dart) and the
// terminal client (Go) run too. The rules are written down beside that
// file (testdata/speech_cases.md); change them there, here and in the
// other two clients together.
//
// The text is a model's: no pattern here may take time quadratic in its
// length (see md.ts), so every part that scans ahead is bounded or
// stops at the character that would start it again.

const FENCE = /^ {0,3}(```+|~~~+)(.*)$/;
const HEADING = /^ {0,3}#{1,6}\s+(.*)$/;
const RULE = /^ {0,3}([-*_])(\s*\1){2,}\s*$/;
const ITEM = /^\s*(?:[-*+]|\d{1,9}[.)])\s+(.*)$/;
const QUOTE = /^(?: {0,3}> ?)+/;
const WORDY = /[\p{L}\p{N}]/u; // something to pronounce

export const CODE_BLOCK = "code block";
export const PICTURE = "picture";

function fence(line: string): { marks: string; lang: string } | null {
	const m = FENCE.exec(line);
	if (!m) return null;
	const lang = m[2]!.trim();
	return /^[\w+#.-]*$/.test(lang) ? { marks: m[1]!, lang } : null;
}

// isSvgBlock: is this fenced block an SVG document? By its language,
// or, for the languages models also use for it, by its content.
export function isSvgBlock(lang: string, content: string): boolean {
	const l = lang.toLowerCase();
	if (l === "svg") return true;
	if (l !== "" && l !== "xml" && l !== "html") return false;
	const t = content.trim();
	return (t.startsWith("<svg") || (t.startsWith("<?xml") && t.includes("<svg"))) && t.endsWith("</svg>");
}

function separator(line: string | undefined): boolean {
	if (line === undefined || !line.includes("-")) return false;
	let s = line.trim();
	if (s.startsWith("|")) s = s.slice(1);
	if (s.endsWith("|")) s = s.slice(0, -1);
	return s.split("|").every((cell) => /^:?-+:?$/.test(cell.trim()));
}

// skipFence says what the block starting at line i is and returns the
// index of its last line (the closing fence, or the end of the text).
function skipFence(lines: string[], i: number, open: { marks: string; lang: string }, out: string[]): number {
	const body: string[] = [];
	let n = i + 1;
	for (; n < lines.length; n++) {
		const close = fence(lines[n]!);
		if (close && close.marks[0] === open.marks[0] && close.marks.length >= open.marks.length && !close.lang) break;
		body.push(lines[n]!);
	}
	out.push(isSvgBlock(open.lang, body.join("\n")) ? PICTURE : CODE_BLOCK);
	return n;
}

// skipTable says "Table, N rows" and returns the index of its last row.
function skipTable(lines: string[], i: number, out: string[]): number {
	let n = i + 2;
	while (n < lines.length && lines[n]!.trim() !== "" && lines[n]!.includes("|")) n++;
	const rows = n - i - 2;
	out.push(`Table, ${rows} ${rows === 1 ? "row" : "rows"}`);
	return n - 1;
}

export function speechText(markdown: string): string[] {
	const lines = markdown.replace(/\r\n?/g, "\n").split("\n").map((l) => l.replace(QUOTE, ""));
	const out: string[] = [];
	let para: string[] = [];
	const flush = () => {
		if (para.length) out.push(...sentences(clean(para.join(" "))));
		para = [];
	};
	for (let i = 0; i < lines.length; i++) {
		const line = lines[i]!;
		if (line.trim() === "") { flush(); continue; }
		const f = fence(line);
		if (f) { flush(); i = skipFence(lines, i, f, out); continue; }
		const head = HEADING.exec(line);
		if (head) {
			flush();
			// A heading is one sentence, whatever full stops it holds.
			const text = clean(head[1]!.replace(/[#\s]+$/, ""));
			if (WORDY.test(text)) out.push(text);
			continue;
		}
		if (RULE.test(line)) { flush(); continue; }
		const item = ITEM.exec(line);
		if (item) { flush(); para.push(item[1]!.replace(/^\[[ xX]\]\s+/, "")); continue; }
		if (line.includes("|") && separator(lines[i + 1])) { flush(); i = skipTable(lines, i, out); continue; }
		para.push(line);
	}
	flush();
	return out;
}

const LINK = /!?\[([^\]]{0,1000})\]\((?:[^()\s]|\([^()\s]*\))*(?:\s+"[^"]*")?\s*\)/g;
const TAG = /<[A-Za-z/][^<>]*>/g;
const URL_ = /https?:\/\/[^\s<>]*[^\s<>.,;:!?)\]"']/g;
const EMOJI = /[\u{1F000}-\u{1FAFF}\u{2300}-\u{23FF}\u{2600}-\u{27BF}\u{2B00}-\u{2BFF}\u{FE00}-\u{FE0F}\u{200D}\u{20E3}\u{E0020}-\u{E007F}]/gu;

// clean takes the Markdown out of a paragraph: what is left is what a
// person would read out.
export function clean(text: string): string {
	return text
		.replace(LINK, "$1")
		.replace(TAG, " ")
		.replace(URL_, "")
		.replace(/\(\s*\)|\[\s*\]/g, "")
		.replace(/[`*]|~~/g, "")
		// An underscore inside a word (snake_case) is part of the word.
		.replace(/(?<![\p{L}\p{N}])_|_(?![\p{L}\p{N}])/gu, "")
		.replace(EMOJI, "")
		.replace(/\s+/g, " ")
		// What a dropped emoji or address left before a mark: "done ." A
		// mark that begins something ("./...") keeps its space.
		.replace(/ ([.,;:!?])(?= |$)/g, "$1")
		.trim();
}

// sentences cuts cleaned text after ".", "!", "?" or "…" (with closing
// quotes and brackets), unless a lowercase letter follows: "e.g. this"
// stays whole. There is no list of abbreviations.
export function sentences(text: string): string[] {
	const out: string[] = [];
	const end = /[.!?…]+["')\]”’»]*/g;
	let start = 0;
	for (let m = end.exec(text); m; m = end.exec(text)) {
		const rest = text.slice(m.index + m[0].length);
		const next = /^\s+(\S)/u.exec(rest);
		if (rest.trim() !== "" && (!next || /\p{Ll}/u.test(next[1]!))) continue;
		out.push(text.slice(start, m.index + m[0].length).trim());
		start = m.index + m[0].length;
	}
	out.push(text.slice(start).trim());
	return out.filter((s) => WORDY.test(s));
}

// chunks cuts a sentence into pieces of at most max characters, at
// spaces: Chrome stops speaking in the middle of a long utterance, so
// none is handed to it. A word longer than max is cut where it must be.
export function chunks(sentence: string, max = 200): string[] {
	const out: string[] = [];
	let piece = "";
	for (let word of sentence.split(" ")) {
		while (word.length > max) {
			if (piece) { out.push(piece); piece = ""; }
			out.push(word.slice(0, max));
			word = word.slice(max);
		}
		if (piece && piece.length + 1 + word.length > max) { out.push(piece); piece = ""; }
		piece = piece ? `${piece} ${word}` : word;
	}
	if (piece) out.push(piece);
	return out;
}

// --- which voice ---

export interface Voice {
	name: string;
	lang: string; // BCP 47, "en-GB"; some browsers write "en_GB"
	voiceURI: string;
	default?: boolean;
	localService?: boolean;
}

const WORDS: Record<string, string[]> = {
	en: ["the", "and", "is", "of", "to", "that", "with", "for", "you", "this"],
	de: ["der", "die", "das", "und", "ist", "nicht", "ein", "mit", "ich", "für"],
	fr: ["le", "les", "des", "est", "et", "une", "pour", "dans", "que", "pas"],
	es: ["el", "los", "las", "es", "una", "para", "que", "por", "con", "del"],
	it: ["il", "gli", "che", "è", "una", "per", "non", "con", "della", "sono"],
	nl: ["het", "een", "van", "en", "niet", "dat", "voor", "met", "zijn", "ik"],
	pt: ["os", "uma", "não", "para", "com", "que", "é", "em", "do", "da"],
};
const SCRIPTS: [RegExp, string][] = [
	[/[\u3040-\u30ff]/, "ja"], [/[\uac00-\ud7af]/, "ko"], [/[\u4e00-\u9fff]/, "zh"],
	[/[\u0400-\u04ff]/, "ru"], [/[\u0370-\u03ff]/, "el"], [/[\u0590-\u05ff]/, "he"], [/[\u0600-\u06ff]/, "ar"],
];

// guessLang names the language of a text, for the automatic choice of
// a voice: by its script, or by the commonest small words of a few
// languages. fallback (the page's language) when nothing tells.
export function guessLang(text: string, fallback: string): string {
	const sample = text.slice(0, 2000).toLowerCase();
	for (const [script, lang] of SCRIPTS) if (script.test(sample)) return lang;
	const words = sample.split(/[^\p{L}]+/u);
	let best = "", most = 1; // one hit is no evidence
	for (const [lang, list] of Object.entries(WORDS)) {
		const hits = words.filter((w) => list.includes(w)).length;
		if (hits > most) [best, most] = [lang, hits];
	}
	return best || fallback;
}

const primary = (lang: string): string => lang.toLowerCase().split(/[-_]/)[0] ?? "";

// pickVoice chooses the voice that reads lang: the one the user chose
// (by its URI) if it still exists; else one of that language, the
// user's own region first (prefer, the browser's language: "en-GB"
// before "en-US" for a Briton), then the browser's default, then a
// voice of the device. undefined: let the browser decide.
export function pickVoice<V extends Voice>(voices: V[], chosen: string, lang: string, prefer = ""): V | undefined {
	const own = chosen ? voices.find((v) => v.voiceURI === chosen) : undefined;
	if (own) return own;
	const same = voices.filter((v) => primary(v.lang) === primary(lang));
	const norm = (l: string) => l.toLowerCase().replace("_", "-");
	const score = (v: V) => (norm(v.lang) === norm(prefer) ? 4 : 0) + (v.default ? 2 : 0) + (v.localService ? 1 : 0);
	return same.sort((a, b) => score(b) - score(a))[0];
}

// voiceGroups sorts the voices by language, for the select.
export function voiceGroups<V extends Voice>(voices: V[]): [string, V[]][] {
	const groups = new Map<string, V[]>();
	for (const v of voices) {
		const lang = v.lang.replace("_", "-");
		groups.set(lang, [...(groups.get(lang) ?? []), v]);
	}
	return [...groups.entries()].sort((a, b) => a[0].localeCompare(b[0]))
		.map(([lang, list]) => [lang, list.sort((a, b) => a.name.localeCompare(b.name))]);
}
