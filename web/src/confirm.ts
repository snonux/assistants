// What the headless browser asks the person (API level 6): the model of
// a confirmation, the ones that wait in a chat, and the words of the
// card. No DOM here (confirmcard.ts draws it), so that the node tests
// reach all of it.
//
// Every string in a confirmation but its kind comes from a web page or
// was shaped by one (labels, values, the origin a script chose): it is
// cleaned of control characters here and only ever shown as text.

export interface ConfirmField {
	label: string;
	value: string; // MASK for a masked field, whatever the server sent
	masked: boolean;
}

export interface ConfirmRequest {
	origin: string; // where the data goes: shown first, and large
	path: string;
	method: string;
	fields: ConfirmField[];
	files: string[]; // names of the files a file field sends
	others: string[]; // names of what is sent that the browser did not type
}

export interface Confirmation {
	id: string;
	kind: "submit" | "login" | "mail";
	recipient?: string;
	text: string; // the server's own summary, enough on its own
	requests: ConfirmRequest[]; // submit
	login: { label: string; origin: string; username: string } | null; // login
	expiresAt: number; // ms since the epoch; 0: the server named no time
}

export type Outcome = "yes" | "no" | "expired" | "aborted" | "gone";

export const MASK = "••••••";
export const WAITING_MARK = "waiting for you";
export const GONE = "This question was already answered or has expired.";
export const ENTER_HINT = "Enter does not send: click the button, or press Space on it.";

// plain makes a page's string safe to show in one line: control
// characters (and the marks that turn text around) become spaces, and
// it is cut where it would push the buttons off the card.
export function plain(v: unknown, max = 200): string {
	if (typeof v !== "string") return "";
	const s = v.replace(/[\u0000-\u001f\u007f-\u009f\u200e\u200f\u202a-\u202e\u2066-\u2069]+/g, " ").trim();
	return s.length > max ? `${s.slice(0, max - 1)}…` : s;
}

// block is plain for the summary, which has lines.
function block(v: unknown): string {
	if (typeof v !== "string") return "";
	return v.split("\n").map((l) => plain(l, 400)).join("\n").trim().slice(0, 4000);
}

function strings(v: unknown): string[] {
	return Array.isArray(v) ? v.map((x) => plain(x, 80)).filter(Boolean).slice(0, 50) : [];
}

function requestOf(raw: unknown): ConfirmRequest | null {
	if (typeof raw !== "object" || raw === null) return null;
	const r = raw as Record<string, unknown>;
	const fields = (Array.isArray(r.fields) ? r.fields : []).slice(0, 100).map((f) => {
		const o = (typeof f === "object" && f !== null ? f : {}) as Record<string, unknown>;
		const masked = o.masked === true;
		// A masked value is never shown, even if a server sent one.
		return { label: plain(o.label, 80) || "(no label)", value: masked ? MASK : plain(o.value, 300), masked };
	});
	return { origin: plain(r.origin), path: plain(r.path), method: plain(r.method, 10).toUpperCase(), fields, files: strings(r.files), others: strings(r.other_fields) };
}

// parseConfirmation reads a browser_confirm event or an entry of the
// list route. null for what is not one: nothing half-understood is
// ever put before the person as a question. now is this machine's
// clock, used only when the server named no moment.
export function parseConfirmation(raw: unknown, now: number): Confirmation | null {
	if (typeof raw !== "object" || raw === null) return null;
	const r = raw as Record<string, unknown>;
	const id = typeof r.id === "string" ? r.id : "";
	if (!id || (r.kind !== "submit" && r.kind !== "login" && r.kind !== "mail")) return null;
	const l = (typeof r.login === "object" && r.login !== null ? r.login : null) as Record<string, unknown> | null;
	const at = typeof r.expires_at === "string" ? Date.parse(r.expires_at) : NaN;
	const left = typeof r.expires_in_seconds === "number" ? now + r.expires_in_seconds * 1000 : 0;
	return {
		id, kind: r.kind,
		// Mail is bounded by the server. Show the complete draft, including long lines.
		text: r.kind === "mail" && typeof r.text === "string" ? r.text : block(r.text),
		...(r.kind === "mail" ? { recipient: plain(r.recipient, 254) } : {}),
		requests: (Array.isArray(r.requests) ? r.requests : []).slice(0, 8).map(requestOf).filter((x): x is ConfirmRequest => x !== null),
		login: r.kind === "login" && l ? { label: plain(l.label, 80), origin: plain(l.origin), username: plain(l.username, 120) } : null,
		expiresAt: Number.isNaN(at) ? left : at,
	};
}

// originsOf are the places the data would go, each once: the line the
// card shows largest.
export function originsOf(c: Confirmation): string[] {
	if (c.kind === "mail") return [c.recipient ?? ""];
	const all = c.kind === "login" ? [c.login?.origin ?? ""] : c.requests.map((r) => r.origin);
	return [...new Set(all.filter(Boolean))];
}

export function titleOf(c: Confirmation): string {
	if (c.kind === "mail") return "Send this email?";
	return c.kind === "login" ? "Sign in with a saved login?" : "Send this form?";
}

export function yesLabel(c: Confirmation): string {
	return c.kind === "login" ? "Sign in" : "Send";
}

export function noLabel(c: Confirmation): string {
	return c.kind === "login" ? "Don't sign in" : "Don't send";
}

// countdown is the time left to answer, "1:45"; "0:00" from the moment
// on (the server's "expired" then closes the card); "" without a time.
export function countdown(expiresAt: number, now: number): string {
	if (!expiresAt) return "";
	const s = Math.max(0, Math.ceil((expiresAt - now) / 1000));
	return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}

// outcome is the one line the chat keeps of a question that is over.
export function outcome(c: Confirmation, answer: Outcome): string {
	if (answer === "gone") return GONE;
	const why = answer === "no" ? "you declined." : answer === "expired" ? "nobody answered in time." : "the run was stopped.";
	if (c.kind === "login") return answer === "yes" ? `You allowed the saved login ${c.login?.label || "of this site"}.` : `Saved login not used: ${why}`;
	return answer === "yes" ? `You allowed sending to ${originsOf(c).join(", ") || "the site"}.` : `Not sent: ${why}`;
}

// outcomeOf reads the answer of a browser_confirm_closed event; a word
// this client does not know counts as the run having moved on.
export function outcomeOf(answer: unknown): Outcome {
	return answer === "yes" || answer === "no" || answer === "expired" ? answer : "aborted";
}

// GRACE: how long after its time a question may stay on screen without
// the server's "expired" (a stream that is down) before the card
// closes on its own. The server has long said no by then.
export const GRACE = 5000;

// ConfirmQueue is what waits in one chat, oldest first. One tool call
// may ask several times in a row (up to 4 wait at once): the card
// shows the first, the others follow as each is answered.
export class ConfirmQueue {
	private list: Confirmation[] = [];

	// add takes a question in; one that is already known is not added twice
	// (the stream replays its events to a client that joins a run).
	add(c: Confirmation): boolean {
		if (this.list.some((x) => x.id === c.id)) return false;
		this.list.push(c);
		return true;
	}

	// close takes a question out, and says which it was (undefined: not
	// known here, so nothing is said about it).
	close(id: string): Confirmation | undefined {
		const at = this.list.findIndex((x) => x.id === id);
		return at < 0 ? undefined : this.list.splice(at, 1)[0];
	}

	// reconcile makes the queue agree with the list route's answer: what
	// waits on the server and is not known is added; what was known when
	// the list was asked for (known) and is not in it has ended while
	// nobody listened, and is returned to be noted as gone.
	reconcile(waiting: Confirmation[], known: string[]): Confirmation[] {
		const ended = this.list.filter((x) => known.includes(x.id) && !waiting.some((w) => w.id === x.id));
		this.list = this.list.filter((x) => !ended.includes(x));
		for (const w of waiting) this.add(w);
		return ended;
	}

	// overdue are the questions whose time is up by more than GRACE.
	overdue(now: number): Confirmation[] {
		return this.list.filter((x) => x.expiresAt > 0 && now > x.expiresAt + GRACE);
	}

	get current(): Confirmation | undefined { return this.list[0]; }
	get size(): number { return this.list.length; }
	get ids(): string[] { return this.list.map((x) => x.id); }
	// until is when the last of them expires, for the sidebar's mark.
	get until(): number { return this.list.reduce((t, x) => Math.max(t, x.expiresAt), 0); }
	clear(): void { this.list = []; }
}

// --- the tool call, readable at a glance ---

function word(v: unknown, max = 60): string {
	return plain(typeof v === "number" ? String(v) : v, max);
}

// shortAddress is an address without its scheme and its query:
// "example.org/news".
function shortAddress(url: string): string {
	try {
		const u = new URL(url);
		return plain(`${u.host}${u.pathname === "/" ? "" : u.pathname}`, 80);
	} catch {
		return plain(url, 80);
	}
}

// browserAction says what a call of the browser tool does, as a person
// would: "open example.org/news", "fill 3 fields", "click 'Sign in'".
export function browserAction(args: Record<string, unknown>): string {
	const ref = typeof args.ref === "number" ? String(args.ref) : word(args.ref) ? `'${word(args.ref)}'` : "";
	switch (String(args.action ?? "").trim().toLowerCase()) {
		case "open": return `open ${shortAddress(word(args.url, 300)) || "a page"}`;
		case "read": return "read the page";
		case "outline": return "list the elements";
		case "find": return `find '${word(args.text)}'`;
		case "click": return `click ${ref || "an element"}`;
		case "fill": {
			const n = typeof args.fields === "object" && args.fields !== null ? Object.keys(args.fields).length : 0;
			if (n > 0) return `fill ${n} field${n === 1 ? "" : "s"}`;
			return ref ? `fill ${ref}` : "fill the form";
		}
		case "back": return "go back";
		case "screenshot": return "take a screenshot";
		case "login": return word(args.login) ? `sign in with the saved login '${word(args.login)}'` : "sign in with a saved login";
	}
	return word(args.action, 30) || "work";
}
