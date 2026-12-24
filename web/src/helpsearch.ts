// The search of the help. The terminal client and the Android app have
// the same rules (internal/tui/helpsearch.go says why they are these),
// and testdata/help_search.json holds the three to one result.

export interface Topic {
	strong: string; // the command or key itself, with its other names
	weak: string; // what is said about it
}

// What a typed word is worth by how it fits a word of the text.
const WHOLE = 100, START = 80, INSIDE = 60;
const JOINED = 50; // "newchat" for "new chat"
const TYPO = 40;
const LETTERS = 20; // "kbd" for "keyboard"
const STRONG = 3; // times as much in the command or key itself
const NOISE = 5; // beside a good match one that is this many times worse is noise

// searchWords: the words of a text in lower case. What is neither a
// letter nor a digit only separates them ("Ctrl-K", "ctrl+k").
function searchWords(s: string): string[] {
	return s.toLowerCase().split(/[^\p{L}\p{N}]+/u).filter(Boolean);
}

// helpScore says how well a topic fits what was typed; 0: not at all.
// Every typed word must be found somewhere.
export function helpScore(query: string, t: Topic): number {
	const words = searchWords(query);
	if (!words.length) {
		// No letter in it: a key such as ↑, or nothing typed at all.
		const sign = query.trim();
		return t.strong.includes(sign) ? STRONG * WHOLE : t.weak.includes(sign) ? WHOLE : 0;
	}
	let sum = 0;
	for (const q of words) {
		const best = Math.max(STRONG * fieldFit(q, t.strong), fieldFit(q, t.weak));
		if (!best) return 0;
		sum += best;
	}
	return sum;
}

function fieldFit(q: string, text: string): number {
	const words = searchWords(text);
	const best = Math.max(0, ...words.map((w) => wordFit(q, w)));
	return q.length >= 5 && words.join("").includes(q) ? Math.max(best, JOINED) : best;
}

// wordFit compares a typed word with one word of the text. The looser
// ways need a few letters and the same first one: of short words nearly
// all are alike.
function wordFit(q: string, w: string): number {
	if (q === w) return WHOLE;
	if (w.startsWith(q)) return START;
	if (q.length < 3) return 0;
	if (w.includes(q)) return INSIDE;
	if (q[0] !== w[0]) return 0;
	if (q.length >= 4 && startDistance(q, w) <= 1 + Math.floor(q.length / 8)) return TYPO;
	if (w.length <= 3 * q.length && lettersInOrder(q, w)) return LETTERS;
	return 0;
}

// startDistance is how many typing mistakes (a letter wrong, missing,
// too many, or two exchanged) lie between q and the start of w it is
// most like: the word may not be finished yet.
function startDistance(q: string, w: string): number {
	let before: number[] = [];
	let row = Array.from({ length: w.length + 1 }, (_, j) => j);
	for (let i = 1; i <= q.length; i++) {
		const next = [i];
		for (let j = 1; j <= w.length; j++) {
			let d = Math.min(row[j]! + 1, next[j - 1]! + 1, row[j - 1]! + (q[i - 1] === w[j - 1] ? 0 : 1));
			if (i > 1 && j > 1 && q[i - 1] === w[j - 2] && q[i - 2] === w[j - 1]) d = Math.min(d, before[j - 2]! + 1);
			next.push(d);
		}
		before = row;
		row = next;
	}
	return Math.min(...row);
}

// lettersInOrder: w has the letters of q, others between them.
function lettersInOrder(q: string, w: string): boolean {
	let at = 0;
	for (const c of w) if (c === q[at]) at++;
	return at === q.length;
}

// searchHelp returns the items that fit, best first; of equally good
// ones the order of the list decides.
export function searchHelp<T>(items: T[], query: string, topic: (item: T) => Topic): T[] {
	const all = items.map((item) => ({ item, score: helpScore(query, topic(item)) })).filter((x) => x.score > 0);
	const best = Math.max(0, ...all.map((x) => x.score));
	return all.sort((a, b) => b.score - a.score).filter((x) => x.score * NOISE >= best).map((x) => x.item);
}
