// The transcript model: what a chat looks like, built from two sources
// that must give the same picture. History entries come from the
// session file; live events come from the stream while the bot answers.
// One reducer takes both, so a reload looks exactly like what the user
// watched happen.

import type { Attachment, Block, Entry, Message, Stats } from "./api.js";
import { browserAction } from "./confirm.js";
import { budgetError, COMPACTED, thinkingNote } from "./texts.js";

export interface ToolCall {
	id: string;
	name: string;
	args: Record<string, unknown>;
	state: "running" | "done" | "error";
	output: string; // text of the result, capped by the renderer
	started?: number; // ms, live calls only
	ended?: number;
	// Pictures the tool made in the bot's home (the result's
	// details.images), shown under the call.
	images?: HomeImage[];
	// Files the tool wrote there (the result's details.files, API level
	// 3), offered as chips under the answer.
	files?: HomeFile[];
}

// A file a tool wrote in the agent's home.
export interface HomeFile {
	path: string; // in the agent's home, for GET /api/files
	name: string;
}

export interface HomeImage {
	path: string; // in the agent's home, for GET /api/files
	name: string;
}

// MAX_IMAGES: how many pictures of one tool call are shown.
const MAX_IMAGES = 12;

// imagesOf reads details.images of a tool result: [{path, name}].
// The details are a tool's (and so, in the end, a model's) data:
// anything that is not that shape is left out.
export function imagesOf(details: unknown): HomeImage[] {
	const list = (details as { images?: unknown } | null | undefined)?.images;
	if (!Array.isArray(list)) return [];
	const out: HomeImage[] = [];
	for (const i of list as { path?: unknown; name?: unknown }[]) {
		if (!i || typeof i.path !== "string" || !i.path) continue;
		out.push({ path: i.path, name: typeof i.name === "string" && i.name ? i.name : i.path.split("/").pop() || "picture" });
		if (out.length === MAX_IMAGES) break;
	}
	return out;
}

// MAX_FILES: how many file chips one tool call may add.
const MAX_FILES = 20;

// filesOf reads details.files of a tool result, [{path, name}], with
// the same distrust as imagesOf.
export function filesOf(details: unknown): HomeFile[] {
	const list = (details as { files?: unknown } | null | undefined)?.files;
	if (!Array.isArray(list)) return [];
	const out: HomeFile[] = [];
	for (const f of list as { path?: unknown; name?: unknown }[]) {
		if (!f || typeof f.path !== "string" || !f.path) continue;
		out.push({ path: f.path, name: typeof f.name === "string" && f.name ? f.name : f.path.split("/").pop() || "file" });
		if (out.length === MAX_FILES) break;
	}
	return out;
}

// answerFiles are the files an answer's tools wrote, one per distinct
// path in the order they were first written (a report written and then
// edited is one chip). Only finished calls count: a file is offered
// when it is there.
export function answerFiles(item: Item): HomeFile[] {
	const seen = new Set<string>();
	const out: HomeFile[] = [];
	for (const p of item.parts) {
		if (p.kind !== "tool" || p.call.state !== "done") continue;
		for (const f of p.call.files ?? []) {
			if (seen.has(f.path)) continue;
			seen.add(f.path);
			out.push(f);
		}
	}
	return out;
}

// One assistant turn part, in the order the model produced it.
export type Part =
	| { kind: "text"; text: string }
	| { kind: "thinking"; text: string }
	| { kind: "tool"; call: ToolCall };

export interface Item {
	key: string; // stable identity for the renderer
	role: "user" | "assistant" | "note";
	text: string; // user text or note text
	attachments: Attachment[];
	parts: Part[]; // assistant only
	// user bubbles the server has not confirmed yet
	state?: "sending" | "queued" | "failed";
	clientID?: string;
	followUp?: boolean; // how it was sent, for sending it again
	// The session entries this item was built from (history only): a
	// search hit names its entry, and the view scrolls to the item.
	entries?: string[];
	error?: string; // a turn that ended in an error
	stopped?: boolean; // the user stopped it
	live?: boolean; // still being written
	ended?: boolean; // its last message ended the run: what follows is another answer
	// divider: the line between an earlier conversation, kept on screen
	// after "Start fresh", and the new one.
	noteKind?: "info" | "error" | "compaction" | "divider";
	// Who answered: pi's provider and model of the item's last
	// assistant message. An answer is one run, and the model cannot be
	// switched during a run, so its messages agree.
	provider?: string;
	model?: string;
	stats?: { ms: number; tokens: number };
	// The server's figures of the answer's messages, one per request to
	// the model (an answer with tool calls made several), in order.
	requests?: Stats[];
}

// The stop reasons after which pi's run is over. Not "toolUse", and not
// "error": pi may try such a request again in the same run.
const ENDS_RUN = new Set(["stop", "length", "aborted"]);

export class Transcript {
	items: Item[] = [];
	private counter = 0;
	private tools = new Map<string, ToolCall>();
	// version changes whenever the items changed in a way that needs a
	// repaint of more than the last item.
	version = 0;

	// hasBudgetError is true once this chat shows the server's daily
	// cap. pi's automatic retry is not a provider being busy then, so
	// the stream does not show "Retry n of m" for it.
	get hasBudgetError(): boolean {
		const last = this.last("assistant");
		return last?.error !== undefined && budgetError(last.error) !== "";
	}
	// The chat's thinking level, once a change of it was seen in the
	// stream. (What it was when the chat was opened is in the chat's info.)
	thinking?: string;
	// The chat's context size in tokens: that of the newest answer.
	// Unknown (undefined) before the first one, and again after a
	// compaction, which shrinks the context by an amount nobody reports:
	// the next answer says how full it is then.
	context: number | undefined = undefined;

	private key(prefix: string): string {
		return `${prefix}${++this.counter}`;
	}

	reset(entries: Entry[]): void {
		this.items = [];
		this.context = undefined;
		this.tools.clear();
		for (const e of entries) this.addEntry(e);
		this.version++;
	}

	private addEntry(e: Entry): void {
		if (e.type === "compaction") {
			this.note(COMPACTED, "compaction");
		} else if (e.message) {
			this.addMessage(e.message, false, undefined, e.id);
		}
	}

	// byEntry finds the item a session entry became.
	byEntry(id: string): Item | undefined {
		return id ? this.items.find((i) => i.entries?.includes(id)) : undefined;
	}

	note(text: string, kind: Item["noteKind"] = "info"): void {
		if (kind === "compaction") this.context = undefined;
		this.items.splice(this.tail(), 0, { key: this.key("n"), role: "note", text, attachments: [], parts: [], noteKind: kind });
		this.version++;
	}

	// setThinking: the chat's thinking level was changed (/thinking, the
	// select in the head, another device). It is remembered, for the
	// select, and said in a quiet line where it happened: the answers
	// below it were reasoned at that level.
	setThinking(level: string): void {
		if (!level) return;
		this.thinking = level;
		this.note(thinkingNote(level));
	}

	// addPending shows the user's message at once; the ack settles it.
	addPending(clientID: string, text: string, attachments: Attachment[], followUp = false): Item {
		const item: Item = { key: this.key("u"), role: "user", text, attachments, parts: [], state: "sending", clientID, followUp };
		this.items.push(item);
		this.version++;
		return item;
	}

	remove(item: Item): void {
		this.items = this.items.filter((i) => i !== item);
		this.version++;
	}

	pending(clientID: string): Item | undefined {
		return this.items.find((i) => i.clientID === clientID);
	}

	// dropQueued removes the bubbles of messages that stop took out of
	// the queue and returns them: they go back to the composer.
	// Only this client's messages have such a bubble, so what another
	// device queued is not handed to this one.
	dropQueued(): Item[] {
		const queued = this.items.filter((i) => i.state === "queued");
		this.items = this.items.filter((i) => i.state !== "queued");
		this.version++;
		return queued;
	}

	// keepOwn is called with the history of a reconnect, before reset,
	// and returns the bubbles that stay below it. byID: the history names
	// the senders, so a message of this client is either in it or has not
	// been read, whatever its ack said ("queued" in a server that was
	// restarted since). Those are sent again. Without the names only
	// the bubbles that were never acked are.
	keepOwn(entries: Entry[], byID: boolean): Item[] {
		if (!byID) return this.items.filter((i) => i.state === "sending" || i.state === "failed");
		const shown = new Set(entries.map((e) => e.client_id));
		const own = this.items.filter((i) => i.role === "user" && i.clientID !== undefined && !shown.has(i.clientID));
		for (const i of own) if (i.state !== "failed") i.state = "sending";
		return own;
	}

	// failTaken: the assistant's process died with messages of this
	// client that it had taken and not read. They get their Retry.
	failTaken(message: string): void {
		for (const i of this.items) {
			if (i.role !== "user" || i.clientID === undefined || (i.state !== "queued" && i.state !== undefined)) continue;
			i.state = "failed";
			i.error = message;
		}
		this.version++;
	}

	// tail is where the user's unconfirmed bubbles begin. They stay at
	// the end: the answer in flight is written above them, and a queued
	// message is only part of the conversation once it is delivered.
	private tail(): number {
		let n = this.items.length;
		while (n > 0 && this.items[n - 1]!.role === "user" && this.items[n - 1]!.clientID !== undefined) n--;
		return n;
	}

	// last returns the newest confirmed item if it has the given role.
	private last(role: Item["role"]): Item | undefined {
		const item = this.items[this.tail() - 1];
		return item && item.role === role ? item : undefined;
	}

	private newAssistant(live: boolean): Item {
		const item: Item = { key: this.key("a"), role: "assistant", text: "", attachments: [], parts: [], live };
		this.items.splice(this.tail(), 0, item);
		this.version++;
		return item;
	}

	// liveAssistant returns the assistant item being written, creating it.
	// All messages of one run share an item: text, tools and more text
	// read as one answer.
	private liveAssistant(): Item {
		const item = this.last("assistant");
		return item?.live ? item : this.newAssistant(true);
	}

	// addMessage folds one complete message in. live says it arrived as
	// an event (message_end) rather than from the history; clientID is
	// the event's client_id, the sender's own id of a user message;
	// entry is the session entry of a message from the history.
	addMessage(m: Message, live: boolean, clientID?: string, entry?: string): void {
		switch (m.role) {
			case "user":
				this.addUser(m, clientID, entry);
				break;
			case "assistant":
				this.addAssistant(m, live, entry);
				break;
			case "toolResult":
				this.toolResult(m.toolCallId ?? "", resultText(m.content), m.isError === true, m.details);
				break;
			case "bashExecution":
				this.note(`$ ${m.command ?? ""}\n${m.output ?? ""}`.trim());
				break;
			case "custom":
				if (textOf(m.content)) this.note(textOf(m.content));
				break;
		}
	}

	private addUser(m: Message, clientID?: string, entry?: string): void {
		const text = textOf(m.content);
		// The echo of a message this client sent: settle its bubble. It
		// is known by its id. The text is no proof: a prompt template
		// (/nutrition) arrives expanded, and the bubble keeps what was
		// typed. Text only decides for a server that sends no id.
		const waiting = (i: Item) => i.role === "user" && i.clientID !== undefined && i.state !== "failed";
		const mine = clientID
			? this.items.find((i) => waiting(i) && i.clientID === clientID)
			: this.items.find((i) => waiting(i) && i.text.trim() === text.trim());
		if (mine) {
			mine.state = undefined;
			mine.clientID = undefined;
			if (m.attachments?.length) mine.attachments = m.attachments;
			// A queued message is delivered now: it belongs after what
			// was written since.
			this.items = this.items.filter((i) => i !== mine);
			this.closeLive();
			this.items.splice(this.tail(), 0, mine);
		} else {
			this.closeLive();
			this.items.splice(this.tail(), 0, { key: this.key("u"), role: "user", text, attachments: m.attachments ?? [], parts: [], entries: entry ? [entry] : undefined });
		}
		this.version++;
	}

	private closeLive(): void {
		for (const i of this.items) i.live = false;
	}

	private addAssistant(m: Message, live: boolean, entry?: string): void {
		const budget = m.stopReason === "error" ? budgetError(m.errorMessage ?? "") : "";
		// pi retries a refused request, and every attempt ends in the
		// same error. Show it once: a retry adds no new bubble.
		if (budget && this.last("assistant")?.error === budget) return;
		let item = this.last("assistant");
		// History: consecutive assistant messages of one run (text, tool
		// calls, text) are one item too; a user message starts a new one.
		// So does the end of a run: the question between two answers may
		// have been deleted, and as one item they would be deleted, copied
		// and shared together.
		if (!item || (live ? !item.live : item.ended)) item = this.newAssistant(live);
		item.ended = ENDS_RUN.has(m.stopReason ?? "");
		if (entry) (item.entries ??= []).push(entry);
		// The complete message replaces what streaming built for it, in
		// the same place: the drafts, and the tool calls that were
		// announced before the message ended.
		const blocks = blocksOf(m.content);
		const ids = new Set(blocks.filter((b) => b.type === "toolCall").map((b) => b.id));
		const streamed = (p: Part) => (p as { draft?: boolean }).draft === true || (p.kind === "tool" && ids.has(p.call.id));
		const at = item.parts.findIndex(streamed);
		const after = at < 0 ? [] : item.parts.slice(at).filter((p) => !streamed(p));
		if (at >= 0) item.parts.length = at;
		for (const b of blocks) this.addBlock(item, b);
		item.parts.push(...after);
		if (m.stopReason === "error") item.error = budget || m.errorMessage || "The model returned an error.";
		if (m.stopReason === "aborted") item.stopped = true;
		if (m.model) [item.provider, item.model] = [m.provider, m.model];
		if (m.stats) (item.requests ??= []).push(m.stats);
		if (m.stats?.context_tokens) this.context = m.stats.context_tokens;
		this.version++;
	}

	private addBlock(item: Item, b: Block): void {
		if (b.type === "text" && b.text) item.parts.push({ kind: "text", text: b.text });
		else if (b.type === "thinking" && b.thinking) item.parts.push({ kind: "thinking", text: b.thinking });
		else if (b.type === "toolCall" && b.id) {
			let call = this.tools.get(b.id);
			if (!call) {
				call = { id: b.id, name: b.name ?? "tool", args: (b.arguments as Record<string, unknown>) ?? {}, state: "running", output: "" };
				this.tools.set(b.id, call);
			}
			if (!item.parts.some((p) => p.kind === "tool" && p.call === call)) item.parts.push({ kind: "tool", call });
		}
	}

	private toolResult(id: string, output: string, isError: boolean, details?: unknown): void {
		const call = this.tools.get(id);
		if (!call) return;
		call.state = isError ? "error" : "done";
		call.output = output;
		const images = imagesOf(details);
		if (images.length) call.images = images;
		const files = filesOf(details);
		if (files.length) call.files = files;
		call.ended ??= Date.now();
		this.version++;
	}

	// --- live events ---

	// delta appends streamed text or thinking to the answer in flight.
	// Streamed parts are drafts: message_end replaces them with the
	// final blocks.
	delta(kind: "text" | "thinking", text: string): Item {
		const item = this.liveAssistant();
		const last = item.parts[item.parts.length - 1] as (Part & { draft?: boolean }) | undefined;
		if (last && last.kind === kind && last.draft) {
			(last as { text: string }).text += text;
		} else {
			item.parts.push({ kind, text, draft: true } as Part);
		}
		return item;
	}

	toolStart(id: string, name: string, args: Record<string, unknown>): void {
		const item = this.liveAssistant();
		let call = this.tools.get(id);
		if (!call) {
			call = { id, name, args, state: "running", output: "" };
			this.tools.set(id, call);
		}
		call.started = Date.now();
		if (!item.parts.some((p) => p.kind === "tool" && p.call === call)) item.parts.push({ kind: "tool", call });
		this.version++;
	}

	toolEnd(id: string, output: string, isError: boolean, details?: unknown): void {
		this.toolResult(id, output, isError, details);
	}

	// settle ends the run: nothing is live any more.
	settle(aborted: boolean, stats?: Item["stats"]): void {
		const item = this.last("assistant");
		if (item?.live) {
			if (aborted) item.stopped = true;
			if (stats) item.stats = stats;
		}
		this.closeLive();
		for (const call of this.tools.values()) if (call.state === "running") call.state = aborted ? "error" : "done";
		this.version++;
	}

	// fail marks the answer in flight as lost (the process died).
	fail(message: string): void {
		const item = this.last("assistant");
		if (item?.live) {
			item.error = message;
			item.live = false;
		} else {
			this.note(message, "error");
		}
		this.closeLive();
		this.version++;
	}

	// unanswered is the last user message if nothing answered it: the
	// run was interrupted (a restart, a crash) and can be retried.
	unanswered(): Item | undefined {
		return this.items.length === this.tail() ? this.last("user") : undefined;
	}
}

// sameItem finds, in a transcript built from the chat's history
// (fresh), the item that a live one is: the message was watched as it
// arrived, and events carry no entry ids, which a fork or a share
// needs. Items are matched by their place among those of their role,
// counted from the end (the history may begin later than what is on
// screen; it never ends earlier). A message of the user is also known
// by its text: when the place disagrees and exactly one message says
// that, it is the one.
export function sameItem(live: Item[], item: Item, fresh: Item[]): Item | undefined {
	const settled = (list: Item[]) => list.filter((i) => i.role === item.role && i.state === undefined);
	const mine = settled(live), theirs = settled(fresh);
	const fromEnd = mine.length - 1 - mine.indexOf(item);
	if (fromEnd >= mine.length) return undefined; // not an item of this transcript
	const there = theirs[theirs.length - 1 - fromEnd];
	if (item.role !== "user" || there?.text.trim() === item.text.trim()) return there;
	const saying = theirs.filter((i) => i.text.trim() === item.text.trim());
	// A prompt template arrives expanded: the texts differ and the place decides.
	return saying.length === 1 ? saying[0] : there;
}

// answerText is the Markdown of an answer: its text parts, without
// thinking and tools. What is copied, shared and read aloud.
export function answerText(item: Item): string {
	return item.parts.filter((p): p is Extract<Part, { kind: "text" }> => p.kind === "text").map((p) => p.text).join("\n\n");
}

// carryOver turns the items of a conversation into what stays on
// screen when the user starts fresh with another model: copies that no
// stream will change any more, under keys of their own (the new chat's
// transcript counts its keys from one again), followed by the line that
// says they are not part of the new context. Bubbles the server never
// confirmed are left out: they were not part of the conversation.
export function carryOver(items: Item[], prefix: string, label: string): Item[] {
	const earlier = items.filter((i) => i.state === undefined)
		.map((i): Item => ({ ...i, key: `${prefix}${i.key}`, live: false, clientID: undefined, entries: undefined }));
	return [...earlier, { key: `${prefix}divider`, role: "note", noteKind: "divider", text: label, attachments: [], parts: [] }];
}

// modelLabel names the model that gave an answer the way the model
// picker does. The message has pi's provider and model id; the picker's
// ids are "provider/id". A session written under another provider name
// (the provider was renamed in the configuration) still finds its model
// when exactly one has that id; a model that is gone shows its bare id.
export function modelLabel(item: Item, models: { id: string; name: string }[]): string {
	if (!item.model) return "";
	return modelOf(item, models)?.name || item.model;
}

// modelOf finds the model that gave an answer in the picker's list, by
// the rule above; undefined when the list does not have it.
export function modelOf<M extends { id: string }>(item: Item, models: M[]): M | undefined {
	if (!item.model) return undefined;
	const exact = models.find((m) => m.id === `${item.provider ?? ""}/${item.model}`);
	if (exact) return exact;
	const same = models.filter((m) => m.id.endsWith(`/${item.model}`));
	return same.length === 1 ? same[0] : undefined;
}

// answerFigures sums an answer's requests up to what its foot shows.
// An answer with tool calls is several requests; the choice here:
//   - the speed is all tokens written over all the time spent writing
//     (not the last request's alone: a closing line of ten tokens would
//     give a figure that says little);
//   - the first token and the prefill speed are the first request's:
//     that is the wait after sending, and the one prompt read cold.
// A request without a figure adds nothing to it.
export function answerFigures(requests: Stats[]): { tokens: number; speed: number; ttft: number; prefill: number } {
	let tokens = 0, written = 0, ms = 0;
	for (const r of requests) {
		tokens += r.output_tokens ?? 0;
		if (!r.tokens_per_second || !r.output_tokens || !r.duration_ms) continue;
		written += r.output_tokens;
		ms += r.duration_ms - (r.ttft_ms ?? 0);
	}
	return { tokens, speed: ms > 0 ? (written / ms) * 1000 : 0, ttft: requests[0]?.ttft_ms ?? 0, prefill: requests[0]?.prefill_tokens_per_second ?? 0 };
}

// speedText is those figures in words: "42 tok/s · first token 0.8 s ·
// prefill 1.9k tok/s", each part only when it is known.
export function speedText(requests: Stats[] | undefined): string {
	if (!requests?.length) return "";
	const f = answerFigures(requests);
	const parts: string[] = [];
	if (f.speed > 0) parts.push(`${f.speed < 10 ? f.speed.toFixed(1) : Math.round(f.speed)} tok/s`);
	if (f.ttft > 0) parts.push(`first token ${(f.ttft / 1000).toFixed(1)} s`);
	if (f.prefill > 0) parts.push(`prefill ${shortCount(f.prefill)} tok/s`);
	return parts.join(" · ");
}

// shortCount writes a token count the short way: 950, 1.9k, 128k, 1M.
export function shortCount(n: number): string {
	if (n < 1000) return String(Math.round(n));
	if (n < 999_950) return `${trim(n / 1000, n < 100_000 ? 1 : 0)}k`;
	return `${trim(n / 1_000_000, 1)}M`;
}

function trim(n: number, digits: number): string {
	return n.toFixed(digits).replace(/\.0$/, "");
}

// contextText says how full the context is: "12.3k / 128k (10%)", or
// the tokens alone for a model whose window is not known. "" while the
// size is not known.
export function contextText(tokens: number | undefined, window: number | undefined): string {
	if (!tokens) return "";
	if (!window) return `${shortCount(tokens)} tokens`;
	return `${shortCount(tokens)} / ${shortCount(window)} (${Math.round((tokens / window) * 100)}%)`;
}

export function blocksOf(content: Message["content"]): Block[] {
	if (typeof content === "string") return content ? [{ type: "text", text: content }] : [];
	return content ?? [];
}

export function textOf(content: Message["content"]): string {
	return blocksOf(content)
		.filter((b) => b.type === "text" && b.text)
		.map((b) => b.text)
		.join("\n");
}

// resultText is a tool result for display: its text, with images named.
export function resultText(content: unknown): string {
	if (typeof content === "string") return content;
	if (!Array.isArray(content)) return "";
	return (content as Block[])
		.map((b) => (b.type === "text" ? b.text ?? "" : b.type === "image" ? "[image]" : ""))
		.join("\n");
}

// --- how a tool call reads to a person ---

function str(v: unknown): string {
	return typeof v === "string" ? v : "";
}

// The address of a tool call is chosen by the model and may be no
// address at all ("http://", a space in the host): new URL throws for
// those, and nothing that draws a chat may throw.
function parseURL(url: string): URL | null {
	try {
		return new URL(url);
	} catch {
		return null;
	}
}

function shortURL(url: string): string {
	const u = parseURL(url);
	return u ? u.host.replace(/^www\./, "") + (u.pathname.length > 1 ? u.pathname : "") : url;
}

// urlHost is the site of a web address, "" for anything else.
export function urlHost(url: string): string {
	const u = parseURL(url);
	return u && /^https?:$/.test(u.protocol) ? u.host.replace(/^www\./, "") : "";
}

// memoryFile returns the memory file a path names, or "".
export function memoryFile(path: string): string {
	const m = /(?:^|\/)(MEMORY\.md|memory\/[^/]+)$/.exec(path);
	return m ? m[1]!.replace(/^memory\//, "") : "";
}

export interface ToolLabel {
	verb: string; // "Searched the web"
	detail: string; // the query, the path, the command
	group: string; // for the one-line summary of a turn
	url?: string;
	host?: string; // the site of url; "" when url is not a web address
	memory?: string; // the memory file written
}

export function toolLabel(call: ToolCall): ToolLabel {
	const a = call.args;
	const path = str(a.path) || str(a.file_path);
	switch (call.name) {
		case "local_read":
		case "local_write":
		case "local_edit":
		case "local_list":
		case "local_search":
			return {verb: `Laptop ${call.name.slice(6)}`, detail: path, group: "file"};
		case "web_search":
			return { verb: "Searched the web", detail: str(a.query), group: "search" };
		case "web_fetch":
			return { verb: "Read", detail: shortURL(str(a.url)), group: "page", url: str(a.url), host: urlHost(str(a.url)) };
		case "bash": {
			const cmd = str(a.command);
			const bots = /^\s*assistants\s+bots\s+(list|memory|search|show)\b\s*(.*)$/s.exec(cmd);
			if (bots) return { verb: "Asked the other bots", detail: `${bots[1]} ${bots[2]}`.trim(), group: "bots" };
			return { verb: "Ran", detail: cmd, group: "command" };
		}
		case "read":
			return { verb: "Read", detail: path, group: "file" };
		case "write":
		case "edit": {
			const mem = memoryFile(path);
			if (mem) return { verb: "Remembered", detail: mem, group: "memory", memory: mem };
			return { verb: call.name === "write" ? "Wrote" : "Edited", detail: path, group: "file" };
		}
		case "generate_image":
			return { verb: call.state === "error" ? "Made no picture" : "Made a picture", detail: str(a.prompt), group: "picture" };
		case "research_note":
			return { verb: "Took a note", detail: str(a.text), group: "note" };
		case "browser":
			// What it did, as a person would say it; the page it got back
			// is the folded result.
			return { verb: "Browser", detail: browserAction(a), group: "browser" };
		case "grep":
		case "find":
		case "ls":
			return { verb: "Looked through files", detail: str(a.pattern) || path, group: "file" };
	}
	return { verb: call.name, detail: "", group: "other" };
}

// summarise says in one line what a turn's tools did.
export function summarise(calls: ToolCall[]): string {
	const count = new Map<string, number>();
	for (const c of calls) {
		const g = toolLabel(c).group;
		count.set(g, (count.get(g) ?? 0) + 1);
	}
	const n = (g: string) => count.get(g) ?? 0;
	const parts: string[] = [];
	if (n("search")) parts.push(n("search") > 1 ? `Searched the web ${n("search")} times` : "Searched the web");
	if (n("page")) parts.push(`read ${n("page")} page${n("page") > 1 ? "s" : ""}`);
	if (n("memory")) parts.push("updated its memory");
	if (n("bots")) parts.push("asked the other bots");
	if (n("file")) parts.push(`used ${n("file")} file${n("file") > 1 ? "s" : ""}`);
	if (n("command")) parts.push(`ran ${n("command")} command${n("command") > 1 ? "s" : ""}`);
	if (n("picture")) parts.push(n("picture") > 1 ? `made ${n("picture")} pictures` : "made a picture");
	if (n("browser")) parts.push(n("browser") > 1 ? `used the browser ${n("browser")} times` : "used the browser");
	if (n("note")) parts.push(`took ${n("note")} note${n("note") > 1 ? "s" : ""}`);
	if (n("other")) parts.push(`used ${n("other")} tool${n("other") > 1 ? "s" : ""}`);
	const line = parts.join(" · ");
	return line.charAt(0).toUpperCase() + line.slice(1);
}
