// What the public page of a share shows, built from the data the
// server hands out for the link. The same renderer as the app's
// (md.ts, dom.ts, svg.ts): the text is a model's and a stranger reads
// it, so nothing here becomes markup either. And nothing here sets a
// style attribute: the page is served with a policy that allows no
// inline style (classes only; share.css).
//
// No import of anything that needs a login or keeps something in the
// browser: this page belongs to whoever has the link.

import { add, h } from "./dom.js";
import { renderMarkdown } from "./md.js";
import { svgBlocks } from "./svg.js";

export interface SharedMessage {
	role: string; // user, assistant
	text: string;
	model?: string; // who answered, as a label
	photos?: number[]; // GET /s/<id>/photo/<n>
}

export interface SharedData {
	title: string;
	created: string;
	bot_name: string;
	bot_role?: string; // the bot's role when the share was made, if it had one
	messages: SharedMessage[];
}

export const GONE = "This link does not exist or has expired.";
export const FAILED = "This page could not be loaded. Try again in a moment.";
export const FOOT = "Shared from assistants";

// shareID reads the id of a share out of the page's path, "/s/<id>".
// "" for any other path, and for an id of characters no id has.
export function shareID(path: string): string {
	const m = /^\/s\/([A-Za-z0-9_-]+)\/?$/.exec(path);
	return m ? m[1]! : "";
}

// isShare: is this what data.json should hold? Anything else is shown
// as a link that does not exist.
export function isShare(data: unknown): data is SharedData {
	const d = data as SharedData | null;
	return !!d && typeof d === "object" && Array.isArray(d.messages) && d.messages.every((m) => m && typeof m.text === "string" && typeof m.role === "string");
}

function photos(id: string, list: number[] | undefined): HTMLElement | null {
	const numbers = (list ?? []).filter((n) => Number.isInteger(n) && n >= 0);
	if (!numbers.length) return null;
	const box = h("div", { class: "attachments" });
	for (const n of numbers) box.appendChild(h("img", { src: `/s/${id}/photo/${n}`, alt: "Photo", loading: "lazy" }));
	return box;
}

function message(id: string, m: SharedMessage): HTMLElement {
	if (m.role === "user") {
		return h("div", { class: "msg user" }, h("div", { class: "share-col" },
			m.text ? h("div", { class: "bubble" }, m.text) : null, photos(id, m.photos)));
	}
	const md = h("div", { class: "md" });
	md.appendChild(renderMarkdown(m.text));
	svgBlocks(md);
	return h("div", { class: "msg assistant" }, h("div", { class: "body" }, md, photos(id, m.photos),
		m.model ? h("div", { class: "msg-foot" }, h("span", { class: "msg-model" }, m.model)) : null));
}

// renderShare draws the whole page of a share.
export function renderShare(data: SharedData, id: string): HTMLElement {
	const when = new Date(data.created);
	const date = Number.isNaN(when.getTime()) ? "" : when.toLocaleDateString(undefined, { day: "numeric", month: "long", year: "numeric" });
	const list = h("div", { class: "share-messages" });
	for (const m of data.messages) list.appendChild(message(id, m));
	return h("article", { class: "share" },
		h("header", { class: "share-head" }, h("h1", {}, data.title || "Shared conversation"),
			h("div", { class: "share-meta muted" }, [data.bot_name, data.bot_role, date].filter(Boolean).join(" · "))),
		list, shareFoot());
}

function shareFoot(): HTMLElement {
	return h("footer", { class: "share-foot muted" }, FOOT);
}

// renderNotice is the page for a link that shows nothing.
export function renderNotice(text: string): HTMLElement {
	const el = h("article", { class: "share" });
	add(el, h("p", { class: "share-gone" }, text), shareFoot());
	return el;
}
