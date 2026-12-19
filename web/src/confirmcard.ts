// The card that asks before the bot's browser sends something or types
// a saved login (API level 6). It stands in the chat's own column,
// directly above the message box: not a toast that goes away and not a
// dialog that hides the conversation the question is about. While it
// shows, the page's toasts move to the top (the class on <body>), so
// that no notice ever lies on its buttons.
//
// What it shows comes from a web page, by way of the server: every
// string is a text node (dom.ts makes nothing else), and no address in
// it is a link. Where the data goes is the largest line.

import { api, ApiError } from "./api.js";
import { ConfirmQueue, countdown, ENTER_HINT, noLabel, originsOf, outcome, outcomeOf, parseConfirmation, titleOf, yesLabel, type Confirmation, type ConfirmRequest, type Outcome } from "./confirm.js";
import { add, clear, h } from "./dom.js";

export interface DockHost {
	bot: string;
	chat(): string | null;
	note(text: string): void; // one line into the chat: how a question ended
	failed(message: string): void; // an answer that could not be given
	// waiting tells the shell that this chat waits for the person until
	// then (0: no longer), for the mark in the sidebar.
	waiting(chat: string, until: number): void;
}

// ARMED: how long a card that was just drawn ignores its buttons. A
// second question takes the place of the first one, button on button:
// the second half of a double click must not answer it.
const ARMED = 600;

export class ConfirmDock {
	readonly el = h("div", { class: "confirm-dock hidden" });
	private queue = new ConfirmQueue();
	private drawn = ""; // the id of the question on screen
	private drawnAt = 0;
	private busy = false; // an answer is on its way
	private timeEl = h("span", { class: "confirm-time", title: "Time left to answer; after it the answer is no" });

	constructor(private host: DockHost) {}

	// add takes a browser_confirm event.
	add(raw: unknown): void {
		const c = parseConfirmation(raw, Date.now());
		if (c && this.queue.add(c)) this.changed();
	}

	// closed takes a browser_confirm_closed event: whoever answered, on
	// whatever device, the card goes and the chat says how it ended.
	closed(id: string, answer: unknown): void {
		this.finish(id, outcomeOf(answer));
	}

	// sync asks the server what waits: when a chat is opened (the
	// question may be older than this page) and after every reconnect
	// (its end may have been missed).
	async sync(): Promise<void> {
		const chat = this.host.chat();
		if (!chat) return;
		const known = this.queue.ids;
		const list = await api.confirmations(this.host.bot, chat).catch(() => null);
		if (!list || this.host.chat() !== chat) return; // not known just now, or the chat was left
		const now = Date.now();
		const waiting = list.map((raw) => parseConfirmation(raw, now)).filter((c): c is Confirmation => c !== null);
		for (const c of this.queue.reconcile(waiting, known)) this.host.note(outcome(c, "gone"));
		this.changed();
	}

	// tick moves the countdown, once a second, and lets go of a question
	// whose end the stream never told.
	tick(): void {
		const now = Date.now();
		for (const c of this.queue.overdue(now)) this.finish(c.id, "expired");
		const c = this.queue.current;
		const text = c ? countdown(c.expiresAt, now) : "";
		if (this.timeEl.textContent !== text) this.timeEl.textContent = text;
	}

	// reset: the view leaves this chat. What waits there keeps waiting
	// on the server; the sidebar's mark stays until its time.
	reset(): void {
		this.queue.clear();
		this.draw();
	}

	get waiting(): boolean { return this.queue.size > 0; }

	private finish(id: string, how: Outcome): void {
		const c = this.queue.close(id);
		if (!c) return; // not known here, or said already
		this.host.note(outcome(c, how));
		this.changed();
	}

	private changed(): void {
		const chat = this.host.chat();
		if (chat) this.host.waiting(chat, this.queue.size ? this.queue.until || Date.now() + 120000 : 0);
		this.draw();
	}

	private async answer(c: Confirmation, yes: boolean): Promise<void> {
		const chat = this.host.chat();
		if (this.busy || !chat || Date.now() - this.drawnAt < ARMED) return;
		this.busy = true;
		this.el.classList.add("busy");
		try {
			await api.answerConfirmation(this.host.bot, chat, c.id, yes ? "yes" : "no");
			this.finish(c.id, yes ? "yes" : "no");
		} catch (err) {
			// 404: answered on another device, or its time was up.
			if (err instanceof ApiError && err.status === 404) this.finish(c.id, "gone");
			else this.host.failed((err as Error).message);
		} finally {
			this.busy = false;
			this.el.classList.remove("busy");
		}
	}

	// draw shows the first question that waits, or nothing. A card that
	// is on screen is left as it is (the countdown is tick's): a redraw
	// would take the focus from under the person.
	private draw(): void {
		const c = this.queue.current;
		document.body.classList.toggle("confirming", !!c);
		this.el.classList.toggle("hidden", !c);
		if (!c) {
			this.drawn = "";
			clear(this.el);
			return;
		}
		const more = this.el.querySelector(".confirm-more");
		if (more) more.textContent = this.queue.size > 1 ? `${this.queue.size - 1} more to answer after this one` : "";
		if (this.drawn === c.id) return;
		this.drawn = c.id;
		this.drawnAt = Date.now();
		clear(this.el);
		const no = h("button", { type: "button", class: "primary confirm-no", onclick: () => void this.answer(c, false) }, noLabel(c));
		this.el.appendChild(card(c, this.timeEl, no, () => void this.answer(c, true), this.queue.size - 1));
		this.tick();
		focusSafely(no);
	}
}

// focusSafely gives the focus to the safe button, unless the person is
// in the middle of writing something: their keys stay theirs.
function focusSafely(button: HTMLButtonElement): void {
	const at = document.activeElement as HTMLElement | null;
	const typing = at instanceof HTMLTextAreaElement || at instanceof HTMLInputElement ? at.value.trim() !== "" : false;
	if (!typing && !document.querySelector("dialog[open]")) button.focus({ preventScroll: true });
}

// card builds one question. Enter never says yes: on the "yes" button
// the key is swallowed (Space, or a click, is the deliberate act), and
// anywhere else in the card it does nothing but what the focused
// "no" button does with it.
function card(c: Confirmation, time: HTMLElement, no: HTMLButtonElement, yes: () => void, more: number): HTMLElement {
	const id = `confirm-${c.id.replace(/[^a-z0-9]/gi, "").slice(0, 16)}`;
	const send = h("button", { type: "button", class: "confirm-yes", title: ENTER_HINT, onclick: yes }, yesLabel(c));
	send.addEventListener("keydown", (e) => { if (e.key === "Enter") e.preventDefault(); });
	const el = h("section", { class: `confirm-card confirm-${c.kind}`, role: "alertdialog", "aria-labelledby": `${id}-t`, "aria-describedby": `${id}-d`, "data-confirm": c.id },
		h("div", { class: "confirm-head" }, h("b", { id: `${id}-t`, class: "confirm-title" }, titleOf(c)), time),
		h("div", { id: `${id}-d`, class: "confirm-body" }, ...(c.kind === "login" ? loginBody(c) : submitBody(c))),
		h("div", { class: "confirm-foot" }, h("span", { class: "confirm-more muted small" }, more > 0 ? `${more} more to answer after this one` : ""),
			h("span", { class: "row" }, no, send)));
	return el;
}

// where is the line that says where the data goes.
function where(label: string, origin: string): HTMLElement {
	return h("div", { class: "confirm-where" }, h("span", { class: "muted small" }, label), h("span", { class: "confirm-origin" }, origin || "an unknown site"));
}

function loginBody(c: Confirmation): HTMLElement[] {
	const l = c.login;
	if (!l) return [h("pre", { class: "confirm-text" }, c.text)];
	return [where("Typed into", l.origin),
		h("dl", { class: "confirm-fields" }, h("dt", {}, "Saved login"), h("dd", {}, l.label), h("dt", {}, "User name"), h("dd", {}, l.username || "(none)"), h("dt", {}, "Password"), h("dd", { class: "masked" }, "•••••• (never shown)")),
		summary(c.text)];
}

function submitBody(c: Confirmation): HTMLElement[] {
	// A server that sent no structure still sent its words: they are enough.
	if (!c.requests.length) return [where("Sends to", originsOf(c)[0] ?? ""), h("pre", { class: "confirm-text" }, c.text)];
	return [...c.requests.flatMap(requestBody), summary(c.text)];
}

function requestBody(r: ConfirmRequest): HTMLElement[] {
	const fields = h("dl", { class: "confirm-fields" });
	for (const f of r.fields) add(fields, h("dt", {}, f.label), h("dd", { class: f.masked ? "masked" : "" }, f.value || "(empty)"));
	for (const f of r.files) add(fields, h("dt", {}, "File"), h("dd", {}, f));
	return [where("Sends to", r.origin), h("div", { class: "confirm-path muted small" }, `${r.method} ${r.path}`.trim()),
		r.fields.length || r.files.length ? fields : h("div", { class: "muted small" }, "Nothing the browser typed."),
		r.others.length ? h("div", { class: "confirm-others small" }, `Also in the request, not typed by the browser: ${r.others.join(", ")}`) : h("span", { class: "hidden" })];
}

// summary keeps the server's own sentences within reach, folded away:
// the laid-out fields say the same.
function summary(text: string): HTMLElement {
	if (!text) return h("span", { class: "hidden" });
	return h("details", { class: "confirm-words" }, h("summary", { class: "small muted" }, "In the server's words"), h("pre", { class: "confirm-text" }, text));
}
