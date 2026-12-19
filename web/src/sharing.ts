// Sharing: a public, read-only link to an answer or a whole chat (see
// "Shares" in docs/API.md), the dialog that makes one, and the page
// that lists and revokes them. All of it is hidden unless the server
// says info.shares.

import { api, type Share, type ShareRequest } from "./api.js";
import { add, clear, h, toast } from "./dom.js";
import { botLabel, COPIED, COPY_REFUSED } from "./texts.js";

export const SHARE = "Share";
export const SHARE_TEXT = "Share text";
export const SHARE_CHAT = "Share chat";
export const ANYONE = "Anyone with this link can read it.";

// EXPIRIES are the choices of the dialog, in days; 0 stays until revoked.
export const EXPIRIES: [number, string][] = [[0, "Never"], [1, "1 day"], [7, "7 days"], [30, "30 days"]];
export const DEFAULT_DAYS = 7;

export interface ShareChoice {
	bot: string;
	chat: string;
	entries: string[] | null; // null: the whole chat
	title: string;
	days: number;
	photos: boolean;
}

// shareRequest is the body of POST /api/shares for what the dialog
// holds. The whole chat sends no entries; an empty title sends none
// (the server then takes the chat's name).
export function shareRequest(c: ShareChoice): ShareRequest {
	const req: ShareRequest = { bot: c.bot, chat: c.chat, expires_days: c.days > 0 ? c.days : 0, photos: c.photos };
	if (c.entries) req.entries = c.entries;
	if (c.title.trim()) req.title = c.title.trim();
	return req;
}

// shareLink is the address to hand out: the server's public one when
// it knows it, else its path behind the address this page was opened by.
export function shareLink(s: { url?: string; path: string }, origin: string): string {
	return s.url || `${origin.replace(/\/$/, "")}${s.path}`;
}

// canShareSheet: does the system have a sheet to share through?
export function canShareSheet(): boolean {
	return typeof navigator !== "undefined" && typeof navigator.share === "function";
}

// shareSheet hands text or a link to the system's sheet. Closing the
// sheet is not an error.
export function shareSheet(data: { title?: string; text?: string; url?: string }): void {
	navigator.share(data).catch((err: Error) => { if (err.name !== "AbortError") toast(err.message); });
}

function copyText(text: string): void {
	navigator.clipboard.writeText(text).then(() => toast(COPIED), () => toast(COPY_REFUSED));
}

export interface ShareSource {
	bot: string;
	chat: string;
	chatName: string;
	// The entries of "this answer with its question"; absent when the
	// dialog was opened for the chat. Asked for only when needed: it
	// may have to load the history first.
	answer?: () => Promise<string[]>;
}

// shareDialog asks what to share and how, creates the share and shows
// its link.
export function shareDialog(src: ShareSource): void {
	const dialog = h("dialog", { class: "share-dialog", "aria-label": SHARE });
	const scope = h("select", { class: "share-scope", "aria-label": "What is shared" });
	if (src.answer) scope.appendChild(h("option", { value: "answer" }, "This answer with its question"));
	scope.appendChild(h("option", { value: "chat" }, "The whole chat"));
	const title = h("input", { type: "text", class: "share-title", maxlength: 200, "aria-label": "Title" });
	title.value = src.chatName;
	const expiry = h("select", { class: "share-expiry", "aria-label": "Expires" });
	for (const [days, label] of EXPIRIES) expiry.appendChild(h("option", { value: days }, label));
	expiry.value = String(DEFAULT_DAYS);
	const photos = h("input", { type: "checkbox", class: "share-photos" });
	const create = h("button", { type: "button", class: "primary share-create" }, "Create link");
	const body = h("div", {},
		h("div", { class: "field" }, h("label", {}, "What is shared"), scope),
		h("div", { class: "field" }, h("label", {}, "Title"), title),
		h("div", { class: "field" }, h("label", {}, "Expires"), expiry),
		h("label", { class: "row" }, photos, "Include photos"),
		h("p", { class: "small muted" }, "A copy of the text as it is now. Tool details, thinking and files are never part of it."),
		h("div", { class: "row end" }, h("button", { type: "button", onclick: () => dialog.remove() }, "Cancel"), create));
	create.addEventListener("click", async () => {
		create.disabled = true;
		try {
			const entries = scope.value === "answer" && src.answer ? await src.answer() : null;
			const made = await api.createShare(shareRequest({ bot: src.bot, chat: src.chat, entries, title: title.value, days: Number(expiry.value), photos: photos.checked }));
			clear(body);
			add(body, shareResult(made, () => dialog.remove()));
		} catch (err) {
			create.disabled = false;
			toast((err as Error).message); // "wait until the answer is finished", too large, switched off
		}
	});
	add(dialog, h("h2", {}, SHARE), body);
	dialog.addEventListener("close", () => dialog.remove());
	document.body.appendChild(dialog);
	dialog.showModal();
}

// shareResult shows the link of a share that was made.
function shareResult(s: Share, close: () => void): HTMLElement {
	const link = shareLink(s, location.origin);
	const field = h("input", { type: "text", class: "share-link", readonly: true, "aria-label": "Link" });
	field.value = link;
	field.addEventListener("focus", () => field.select());
	return h("div", {},
		h("div", { class: "field" }, field, h("div", { class: "help share-note" }, ANYONE)),
		h("div", { class: "row end" },
			h("button", { type: "button", class: "share-copy", onclick: () => copyText(link) }, "Copy"),
			canShareSheet() ? h("button", { type: "button", class: "share-send", onclick: () => shareSheet({ title: s.title, url: link }) }, SHARE) : null,
			h("button", { type: "button", class: "primary", onclick: close }, "Done")));
}

// expiryText: "expires 24 Dec" or "never expires".
export function expiryText(expires: string | undefined): string {
	if (!expires) return "never expires";
	const d = new Date(expires);
	return Number.isNaN(d.getTime()) ? "expires" : `expires ${d.toLocaleDateString(undefined, { day: "numeric", month: "short", year: "numeric" })}`;
}

// sharesList fills the "Shared links" page: every link that is still
// open, with what it shows, until when, and the button that ends it.
export async function sharesList(body: HTMLElement): Promise<void> {
	clear(body);
	let list: Share[];
	try {
		list = await api.shares();
	} catch (err) {
		body.appendChild(h("div", { class: "card warn" }, (err as Error).message));
		return;
	}
	add(body, h("p", { class: "muted" }, `${ANYONE} A link is a copy made when it was created; revoking it ends it at once.`));
	if (!list.length) body.appendChild(h("div", { class: "muted shares-empty" }, "Nothing is shared."));
	for (const s of list) body.appendChild(shareCard(s, () => void sharesList(body)));
}

function shareCard(s: Share, reload: () => void): HTMLElement {
	const link = shareLink(s, location.origin);
	const made = new Date(s.created).toLocaleDateString(undefined, { day: "numeric", month: "short", year: "numeric" });
	const revoke = async () => {
		try {
			await api.revokeShare(s.id);
			toast("The link no longer works.");
		} catch (err) {
			toast((err as Error).message);
		}
		reload();
	};
	return h("div", { class: "card share-card" },
		h("b", { class: "share-card-title" }, s.title || "Untitled"),
		// Whose chat it is, where the server says (API level 3): the list is over all bots.
		h("div", { class: "small muted" }, s.bot_name ? h("span", { class: "share-card-bot" }, `${botLabel(s.bot_name, s.bot_role)} · `) : null, `Created ${made} · ${expiryText(s.expires)}`),
		h("a", { class: "share-card-link small", href: link, target: "_blank", rel: "noopener noreferrer" }, link),
		h("div", { class: "row end" },
			h("button", { type: "button", class: "share-copy", onclick: () => copyText(link) }, "Copy link"),
			h("button", { type: "button", class: "danger revoke-share", onclick: () => void revoke() }, "Revoke")));
}
