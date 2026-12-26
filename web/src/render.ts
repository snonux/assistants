// Turning transcript items into DOM. Everything here builds elements
// from text; nothing parses HTML (see dom.ts and md.ts).

import { api, type Attachment, type Bot } from "./api.js";
import { add, h, icon, iconButton, toast } from "./dom.js";
import { saveName, zoomable } from "./lightbox.js";
import { renderMarkdown } from "./md.js";
import { canShareSheet, SHARE, SHARE_TEXT, shareSheet } from "./sharing.js";
import { canSpeak, markReading, READ_ALOUD, toggleReading } from "./speak.js";
import { dropPictures, svgBlocks } from "./svg.js";
import { ASK_AGAIN, COPIED, COPY_ANSWER, COPY_CODE, COPY_MESSAGE, COPY_REFUSED, DISCARD, EDIT_MESSAGE, NOT_SENT, QUEUED, RETRY, SENDING, STOPPED } from "./texts.js";
import { answerFigures, answerFiles, answerText, memoryFile, speedText, summarise, toolLabel, type HomeImage, type Item, type Part, type ToolCall } from "./transcript.js";

export interface ItemActions {
	retry(item: Item): void; // send a failed user message again, in its place
	// askAgain sends an earlier message of the user once more, as a new
	// message at the end. Without the method the button is not drawn.
	askAgain?(item: Item): void;
	// canAskAgain: absent, every sent message can be asked again. A
	// temporary chat cannot be branched, so only its last question can.
	canAskAgain?(item: Item): boolean;
	// edit puts a message of the user into the composer again; sent, it
	// goes on in a branch. Drawn only where canBranch says the message can be
	// forked at (a chat on a server of API level 2, not what "Start
	// fresh" left on screen).
	deleteMessage?(item: Item): void;
	edit?(item: Item): void;
	canBranch?(item: Item): boolean;
	// share opens the dialog for a public link to an answer; canShare
	// says whether this answer can have one (the server has shares on).
	share?(item: Item): void;
	canShare?(item: Item): boolean;
	discard(item: Item): void; // drop a failed bubble
	openMemory(file: string): void;
	// openFile shows a file a tool wrote (details.files) in the file
	// viewer. Without the method no file chips are drawn.
	openFile?(path: string): void;
	// errorText is the error of an answer as this client shows it (the
	// server's reset time where it knows it). Without it item.error.
	errorText?(item: Item): string;
	// answeredBy says which model gave an answer, in the picker's words;
	// "" (or no such method) and the answer carries no label.
	answeredBy?(item: Item): string;
	// answeredAt says where that model is hosted ("" when not known):
	// shown as the label's tooltip, not in the foot.
	answeredAt?(item: Item): string;
}

// avatar draws a bot's picture, or its initial on its colour while it
// has none: a list of bots that all show the same logo tells nobody apart.
export function avatar(bot: Bot, cls = ""): HTMLElement {
	if (bot.avatar_version > 0) {
		return h("img", { class: `avatar ${cls}`.trim(), src: api.avatarURL(bot), alt: "", loading: "lazy" });
	}
	const el = h("span", { class: `avatar ${cls}`.trim(), "aria-hidden": "true" }, (bot.name.trim()[0] ?? "?").toUpperCase());
	el.style.background = bot.accent || "var(--accent)";
	el.style.color = inkFor(bot.accent);
	return el;
}

// inkFor picks black or white text for a background colour the user
// chose, whichever reads better.
export function inkFor(hex: string): string {
	const m = /^#?([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i.exec(hex ?? "");
	if (!m) return "#fff";
	const [r, g, b] = [m[1]!, m[2]!, m[3]!].map((x) => parseInt(x, 16) / 255);
	const lum = 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
	return lum > 0.6 ? "#14161c" : "#fff";
}

// signature changes when an item must be drawn again.
export function signature(item: Item): string {
	const parts = item.parts.map((p) => (p.kind === "tool" ? `t${p.call.state}${p.call.output.length}i${p.call.images?.length ?? 0}f${p.call.files?.length ?? 0}` : `${p.kind[0]}${p.text.length}`));
	return [item.state ?? "", item.live ? 1 : 0, item.error ?? "", item.stopped ? 1 : 0, item.text.length, item.attachments.length, item.stats?.ms ?? "", item.model ?? "", item.requests?.length ?? 0, parts.join(",")].join("|");
}

export function renderItem(item: Item, bot: Bot, actions: ItemActions): HTMLElement {
	if (item.role === "user") return userItem(item, actions);
	if (item.role === "note") {
		return h("div", { class: `msg note ${item.noteKind ?? ""}`, "data-key": item.key }, h("div", { class: "note-text" }, item.text));
	}
	return assistantItem(item, bot, actions);
}

// safeItem is renderItem for the chat view: an item that cannot be
// drawn (a bug here, met by something a model wrote) becomes one line
// saying so, and the rest of the chat is drawn as ever.
export function safeItem(item: Item, bot: Bot, actions: ItemActions): HTMLElement {
	try {
		return renderItem(item, bot, actions);
	} catch (err) {
		console.error("render item", err);
		return h("div", { class: "msg note error", "data-key": item.key }, h("div", { class: "note-text" }, "This message could not be shown."));
	}
}

function userItem(item: Item, actions: ItemActions): HTMLElement {
	const col = h("div", { class: "grow", style: "display:flex;flex-direction:column;align-items:flex-end;min-width:0" });
	if (item.text) col.appendChild(h("div", { class: "bubble" }, item.text));
	if (item.attachments.length) col.appendChild(attachmentList(item.attachments));
	if (item.state === "sending") col.appendChild(h("div", { class: "msg-state" }, SENDING));
	if (item.state === "queued") col.appendChild(h("div", { class: "msg-state" }, QUEUED));
	if (item.state === "failed") {
		col.appendChild(h("div", { class: "msg-state failed" }, `${item.error ?? NOT_SENT} `,
			h("button", { class: "link", type: "button", onclick: () => actions.retry(item) }, RETRY), " · ",
			h("button", { class: "link", type: "button", onclick: () => actions.discard(item) }, DISCARD)));
	}
	if (!item.state) userFoot(col, item, actions);
	return h("div", { class: `msg user ${item.state ? "pending" : ""}`, "data-key": item.key }, col);
}

// userFoot: what can be done with a message that was sent: ask it
// again (it goes out once more; the answer may differ, or the first
// one was lost), edit it (it comes back into the composer and goes on in a
// branch; the chat itself is never rewritten) and copy its
// text. A bubble still on its way has its own line instead (Retry,
// Discard).
function userFoot(col: HTMLElement, item: Item, actions: ItemActions): void {
	const foot = h("div", { class: "msg-foot" });
	const again = actions.askAgain;
	const full = item.text !== "" || item.attachments.length > 0;
	if (again && full && actions.canAskAgain?.(item) !== false) foot.appendChild(iconButton("retry", ASK_AGAIN, () => again.call(actions, item), "ask-again"));
	if (actions.edit && full && actions.canBranch?.(item)) foot.appendChild(iconButton("edit", EDIT_MESSAGE, () => actions.edit!(item), "edit-message"));
	deleteButton(foot, item, actions);
	if (item.text) foot.appendChild(iconButton("copy", COPY_MESSAGE, () => copy(item.text), "copy-message"));
	if (foot.childNodes.length) col.appendChild(foot);
}

export function attachmentList(list: Attachment[]): HTMLElement {
	const box = h("div", { class: "attachments" });
	for (const a of list) {
		if (a.kind === "image") {
			const src = api.uploadURL(a.id);
			box.appendChild(zoomable(h("a", { class: "photo-open", href: src, target: "_blank", rel: "noopener" },
				h("img", { src, alt: a.name, loading: "lazy" })), () => ({ src, alt: a.name, save: { url: src, name: saveName(a.name) } })));
		} else {
			const chip = h("a", { class: "file-chip", href: api.uploadURL(a.id), download: a.name });
			add(chip, icon("file"), h("span", {}, a.name));
			box.appendChild(chip);
		}
	}
	return box;
}

function assistantItem(item: Item, bot: Bot, actions: ItemActions): HTMLElement {
	const body = h("div", { class: "body" });
	let group: ToolCall[] = [];
	const flush = () => {
		if (group.length) body.appendChild(toolGroup(group, item.live === true));
		// The pictures the tools made, under their group and not inside
		// it: a picture is the answer, not a detail to unfold.
		const images = group.flatMap((c) => c.images ?? []);
		if (images.length) body.appendChild(homeImages(images));
		group = [];
	};
	const lastText = lastIndex(item.parts, "text");
	item.parts.forEach((part, n) => {
		if (part.kind === "tool") {
			group.push(part.call);
			return;
		}
		flush();
		if (part.kind === "thinking") body.appendChild(thinking(part.text, item.live === true && n === item.parts.length - 1, n));
		else body.appendChild(markdown(part.text, item.live === true && n === lastText && n === item.parts.length - 1));
	});
	flush();
	extras(body, item, actions);
	return h("div", { class: "msg assistant", "data-key": item.key }, avatar(bot, "small"), body);
}

function lastIndex(parts: Part[], kind: Part["kind"]): number {
	for (let i = parts.length - 1; i >= 0; i--) if (parts[i]!.kind === kind) return i;
	return -1;
}

function markdown(text: string, live: boolean): HTMLElement {
	const el = h("div", { class: `md ${live ? "cursor" : ""}` });
	el.appendChild(renderMarkdown(text));
	for (const block of el.querySelectorAll<HTMLElement>(".code")) {
		block.appendChild(iconButton("copy", COPY_CODE, () => copy(block.querySelector("code")?.textContent ?? ""), "copy"));
	}
	svgBlocks(el);
	return el;
}

// homeImages shows pictures from the bot's home. The server sends one
// only if it is a picture by its content (inline=image; an SVG never);
// what it refuses becomes the file's name. A click opens the picture
// in the viewer, as the pictures of a message do; beside it the
// download of the file itself, under a name with the file's ending (a
// generated picture is a JPEG or a PNG, and says which).
export function homeImages(images: HomeImage[]): HTMLElement {
	const box = h("div", { class: "tool-images" });
	for (const i of images) {
		const src = api.inlineImageURL(i.path);
		const img = h("img", { src, alt: i.name, loading: "lazy" });
		const name = saveName(i.name, i.path);
		const open = zoomable(h("a", { class: "home-image-open", href: src, target: "_blank", rel: "noopener", title: i.name }, img),
			() => ({ src, alt: i.name, save: { url: api.fileURL(i.path), name } }));
		img.addEventListener("error", () => open.replaceWith(h("span", { class: "file-chip" }, icon("file"), h("span", {}, i.name))));
		const save = h("a", { class: "icon-button home-image-download", href: api.fileURL(i.path), download: name, title: `Download ${name}`, "aria-label": `Download ${name}` }, icon("download"));
		box.appendChild(h("div", { class: "home-image", "data-keep": `home:${i.path}` }, open, save));
	}
	return box;
}

// carryNodes moves what must not be made anew from the old drawing of
// an item into the new one: a picture (an SVG figure, a picture of the
// home) would otherwise be decoded again with every token written
// after it, and flicker. Such elements carry "data-keep", the same
// value for the same content.
export function carryNodes(old: HTMLElement | undefined, fresh: HTMLElement): void {
	if (!old) return;
	const pool = new Map<string, HTMLElement[]>();
	for (const el of old.querySelectorAll<HTMLElement>("[data-keep]")) pool.set(el.dataset.keep!, [...(pool.get(el.dataset.keep!) ?? []), el]);
	for (const el of fresh.querySelectorAll<HTMLElement>("[data-keep]")) {
		const kept = pool.get(el.dataset.keep!)?.shift();
		if (!kept) continue;
		dropPictures(el); // the new one's hold on the picture: the kept one has its own
		el.replaceWith(kept);
	}
}

// dropItem lets go of what a drawn item holds outside the page's tree
// (the addresses of its SVG pictures), when it leaves the page.
export function dropItem(el: HTMLElement): void {
	dropPictures(el);
}

export function copy(text: string): void {
	navigator.clipboard.writeText(text).then(() => toast(COPIED), () => toast(COPY_REFUSED));
}

// data-fold names a <details> across the redraws of its item (keepOpen
// in fold.ts): the calls by their id, the thinking by its place.
function thinking(text: string, live: boolean, n: number): HTMLElement {
	const lines = text.trim().split("\n");
	const summary = h("summary", {}, live ? h("span", { class: "spinner" }) : null, live ? `Thinking: ${lines[lines.length - 1]!.slice(0, 60)}` : "Thought about it");
	return h("details", { class: "thinking", "data-fold": `thinking:${n}` }, summary, h("div", { class: "thinking-text" }, text.trim()));
}

// toolGroup is the worklog of a run of tool calls: a line that sums
// them up, with the calls behind it. While the answer is being written
// (live) the calls stand open, one line each as it happens: a research
// works for minutes before its first word, and a single closed line
// looked as if nothing were going on. Afterwards they are a detail.
function toolGroup(calls: ToolCall[], live: boolean): HTMLElement {
	const busy = calls.some((c) => c.state === "running");
	const summary = h("summary", {}, busy ? h("span", { class: "spinner" }) : null, summarise(calls));
	const list = h("div", { class: "tool-list" });
	for (const call of calls) list.appendChild(toolRow(call));
	const fold = `tools:${calls[0]!.id}`;
	return live ? h("details", { class: "tools", open: true, "data-live": "1", "data-fold": fold }, summary, list)
		: h("details", { class: "tools", "data-fold": fold }, summary, list);
}

const OUTPUT_CAP = 6000;
const DETAIL_CAP = 300;
const NOTE_CAP = 1200; // a research note is what was found: it is there to be read

function toolRow(call: ToolCall): HTMLElement {
	const label = toolLabel(call);
	const row = h("div", { class: `tool-row ${call.state === "error" ? "error" : ""}` }, call.state === "running" ? h("span", { class: "spinner" }) : null, h("b", {}, label.verb), " ");
	if (label.group === "note") {
		row.appendChild(h("span", { class: "tool-note" }, cut(label.detail, NOTE_CAP))); // prose, not a command
	} else if (label.url && label.host) {
		row.appendChild(h("a", { href: label.url, target: "_blank", rel: "noopener noreferrer nofollow" }, label.detail));
	} else if (label.detail) {
		row.appendChild(h("code", {}, cut(label.detail, DETAIL_CAP)));
	}
	if (call.started && call.ended) add(row, h("span", { class: "muted" }, ` · ${Math.max(1, Math.round((call.ended - call.started) / 1000))} s`));
	if (call.output.trim()) {
		// What a tool returns may come from the web: shown as plain text.
		const text = call.output.replace(/<\/?untrusted-content[^>]*>/g, "").trim();
		row.appendChild(h("details", { "data-fold": `result:${call.id}` }, h("summary", {}, call.state === "error" ? "What went wrong" : "Result"),
			h("pre", {}, text.length > OUTPUT_CAP ? `${text.slice(0, OUTPUT_CAP)}\n… (${text.length - OUTPUT_CAP} more characters)` : text)));
	}
	return row;
}

function cut(text: string, cap: number): string {
	return text.length > cap ? `${text.slice(0, cap)}…` : text;
}

// extras are what follows the answer: memory and source chips, the
// error box and the footer with its actions.
function extras(body: HTMLElement, item: Item, actions: ItemActions): void {
	const calls = item.parts.filter((p): p is Extract<Part, { kind: "tool" }> => p.kind === "tool").map((p) => p.call);
	const chips = h("div", { class: "chips" });
	const seen = new Set<string>();
	for (const call of calls) {
		const label = toolLabel(call);
		if (label.memory && call.state === "done" && !seen.has(label.memory)) {
			seen.add(label.memory);
			chips.appendChild(h("button", { class: "chip memory", type: "button", onclick: () => actions.openMemory(label.memory!) }, `Remembered → ${label.memory}`));
		}
		// label.host is "" for an address that does not parse: no chip then.
		if (label.url && label.host && !item.live && !seen.has(label.url)) {
			seen.add(label.url);
			chips.appendChild(h("a", { class: "chip", href: label.url, target: "_blank", rel: "noopener noreferrer nofollow", title: label.url }, icon("globe"), label.host));
		}
	}
	fileChips(chips, item, actions);
	if (chips.childElementCount) body.appendChild(chips);
	if (item.error) body.appendChild(h("div", { class: "errbox" }, actions.errorText?.(item) ?? item.error));
	if (item.live) return;
	const text = answerText(item);
	const foot = h("div", { class: "msg-foot" });
	if (item.stopped) add(foot, STOPPED);
	if (item.stats && !item.stopped) add(foot, statsLine(item.stats, item.requests ? answerFigures(item.requests).tokens : 0));
	// One label per answer, however many messages and tool calls it
	// took: in a chat whose model was switched it says who said what.
	const model = actions.answeredBy?.(item) ?? "";
	const at = actions.answeredAt?.(item) ?? "";
	if (model) foot.appendChild(h("span", { class: "msg-model", title: at ? `The model that gave this answer, hosted at: ${at}` : "The model that gave this answer" }, model));
	// The server's figures, the same in every client. The first token
	// waits for the network and the provider too, so the prefill speed
	// is a lower bound; the title says so.
	const speed = speedText(item.requests);
	if (speed) foot.appendChild(h("span", { class: "msg-model msg-speed", title: "Generation speed, time to the first token (network and provider queue included) and prompt reading speed (at least)" }, speed));
	deleteButton(foot, item, actions);
	if (text) answerActions(foot, item, text, actions);
	if (foot.childNodes.length) body.appendChild(foot);
}

// fileChips: one chip per file the answer's tools wrote (a report, a
// draft), next to the source chips; a click opens it in the viewer of
// the files page. Memory files have their own chip ("Remembered →").
function fileChips(chips: HTMLElement, item: Item, actions: ItemActions): void {
	const open = actions.openFile;
	if (!open) return;
	for (const f of answerFiles(item)) {
		if (memoryFile(f.path)) continue;
		chips.appendChild(h("button", { class: "chip file", type: "button", title: f.path, "data-path": f.path, onclick: () => open.call(actions, f.path) }, icon("file"), f.name));
	}
}

function deleteButton(foot: HTMLElement, item: Item, actions: ItemActions): void {
	if (!actions.deleteMessage || item.live || !actions.canBranch?.(item)) return;
	foot.appendChild(iconButton("trash", "Delete message", () => actions.deleteMessage!(item), "delete-message"));
}

// answerActions: copy the answer, hear it, hand its text to the
// system's share sheet, make a public link to it. Each only where it
// can work: no speaker without speech synthesis, no sheet without
// navigator.share, no link unless the server makes them.
function answerActions(foot: HTMLElement, item: Item, text: string, actions: ItemActions): void {
	foot.appendChild(iconButton("copy", COPY_ANSWER, () => copy(text), "copy-answer"));
	if (canSpeak()) {
		const b = iconButton("speaker", READ_ALOUD, () => toggleReading(item.key, text), "read-aloud");
		markReading(b, item.key);
		foot.appendChild(b);
	}
	if (canShareSheet()) foot.appendChild(iconButton("share", SHARE_TEXT, () => shareSheet({ text }), "share-text"));
	if (actions.share && actions.canShare?.(item)) foot.appendChild(h("button", { class: "link share-answer", type: "button", onclick: () => actions.share!(item) }, SHARE));
}

// statsLine: how long the answer took, as this page watched it, and
// its tokens: the server's count when there is one (exact), else this
// page's estimate from the text that streamed.
function statsLine(stats: { ms: number; tokens: number }, counted: number): string {
	const s = stats.ms / 1000;
	const parts = [s < 60 ? `${Math.round(s)} s` : `${Math.floor(s / 60)} min ${Math.round(s % 60)} s`];
	if (counted > 0) parts.push(`${counted} tokens`);
	else if (stats.tokens > 20) parts.push(`about ${Math.round(stats.tokens)} tokens`);
	return parts.join(" · ");
}
