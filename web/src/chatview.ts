// One chat on screen: header, transcript, status line, composer.

import { api, type Attachment, type Bot, type ChatInfo, type Command, type Model, type Upload } from "./api.js";
import { Composer } from "./composer.js";
import { add, chooseDialog, clear, h, iconButton, toast } from "./dom.js";
import { avatar, safeItem, signature, type ItemActions } from "./render.js";
import { ChatStream, type Dialog, type StreamEvents } from "./stream.js";
import { sidebarToggle } from "./settings.js";
// The words of a chat are in texts.ts: the other clients copy them.
import { ASK_AGAIN, CHAT_DELETED, CLEARED, earlierConversation, NO_ANSWER, readingConversation, RECONNECTING, SIM_HINT, switchChoices, switchTitle, THINKING, THINKING_LEVELS, thinkingLabel, UNDO } from "./texts.js";
import { carryOver, contextText, modelLabel, type Item } from "./transcript.js";
import { chatThinking, shared } from "./util.js";

export interface ChatHost {
	models: Model[];
	navigate(hash: string, replace?: boolean): void;
	refreshLists(): void; // the sidebar's bots and chats
	showSidebar(): void;
}

const STARTERS: { label: string; text: string; photo?: boolean }[] = [
	{ label: "What can you do?", text: "What can you do?" },
	{ label: "Remember something", text: "/remember " },
	{ label: "Research a question", text: "/research " },
	{ label: "Calories of a meal", text: "/nutrition ", photo: true },
];

// LOCAL are the commands this client runs itself (see Composer.submit).
// The server's list names them too; they are kept here so that they
// are offered even when that list could not be loaded.
const LOCAL: Command[] = [
	{ name: "new", description: "Start a new chat", source: "builtin" },
	{ name: "clear", description: "Clear this conversation and start with a fresh context", source: "builtin" },
];

function withLocal(list: Command[]): Command[] {
	return [...LOCAL.filter((l) => !list.some((c) => c.name === l.name)), ...list];
}

export class ChatView implements StreamEvents, ItemActions {
	readonly el: HTMLElement;
	chatID: string | null;
	private stream: ChatStream | null = null;
	private list = h("div", { class: "messages", role: "log", "aria-label": "Conversation" });
	private statusEl = h("div", { class: "status-line", "aria-live": "polite" });
	private banner = h("div", { class: "banner hidden", role: "status" });
	private pill: HTMLButtonElement;
	private titleEl = h("b", {});
	private subEl = h("span", {});
	// How full the context is, "12.3k / 128k (10%)"; empty while unknown.
	private contextEl = h("span", { class: "context-size", title: "Context: tokens in this conversation / the model's window" });
	private modelSelect = h("select", { "aria-label": "Model", title: "The model that answers in this chat" });
	// How much the model reasons in this chat: the bot's level for a
	// draft, the chat's own once its info has arrived (see info).
	private thinkingSelect = h("select", { class: "thinking-select", "aria-label": "Thinking", title: "How much the model reasons before it answers, in this chat" });
	private thinking: string;
	private composer: Composer;
	private commands: Command[] = LOCAL;
	// What stays on screen from before a "Start fresh": the earlier
	// conversation(s) and their divider lines. Display only, for this
	// visit of the page: no stream feeds them and nothing is sent of them.
	private carried: Item[] = [];
	private fresh = 0; // counts fresh starts, for the keys of carried items
	private wanted = ""; // the entry of a search hit, shown once the history is drawn
	private destroyed = false;
	private clearing = false; // /clear is deleting this chat: its "deleted" notice is ours
	private drawn = new Map<string, { sig: string; el: HTMLElement }>();
	private frame = 0;
	private phaseText = "";
	private simStatus = "";
	private runSince = 0;
	private running = false;
	private clock = 0;
	private follow = true;
	private model: string;
	private connected = false;

	constructor(private bot: Bot, chatID: string | null, private host: ChatHost) {
		this.chatID = chatID;
		this.model = bot.model;
		this.thinking = bot.thinking || "off";
		this.composer = new Composer({
			send: (text, uploads, followUp) => void this.send(text, uploads, followUp),
			stop: () => this.stream?.abort(),
			newChat: () => this.newChat(),
			clearChat: () => void this.clearConversation(),
			model: () => this.currentModel(),
			visionModel: () => host.models.find((m) => m.vision && m.available && !m.simulated),
			switchModel: (id) => void this.pickModel(id),
			commands: () => this.commands,
			models: () => host.models,
			draftKey: () => `draft:${this.chatID ?? `new:${bot.id}`}`,
		});
		this.pill = h("button", { class: "new-pill hidden", type: "button", onclick: () => this.toBottom() }, "↓ New");
		this.el = h("div", { class: "main-inner", style: "display:flex;flex-direction:column;flex:1;min-height:0" },
			this.header(), this.banner,
			h("div", { class: "messages-wrap" }, this.list, this.pill), this.statusEl, this.composer.el);
		this.el.style.setProperty("--accent", bot.accent || "#4f6bed");
		this.list.addEventListener("scroll", () => this.scrolled());
		this.drop();
		this.fillModels();
		api.commands(bot.id).then((c) => (this.commands = withLocal(c)), () => {});
		if (chatID) this.open(chatID);
		else this.draw();
		this.clock = window.setInterval(() => this.drawStatus(), 1000);
		queueMicrotask(() => this.composer.focus());
	}

	destroy(): void {
		this.destroyed = true;
		this.stream?.close();
		this.composer.destroy();
		clearInterval(this.clock);
		cancelAnimationFrame(this.frame);
		window.removeEventListener("dragover", this.dragOver);
		window.removeEventListener("drop", this.dropped);
		window.removeEventListener("dragleave", this.dragLeave);
		this.overlay.remove();
	}

	private header(): HTMLElement {
		const b = this.bot;
		this.titleEl.textContent = b.name;
		this.subEl.textContent = "New chat";
		this.modelSelect.addEventListener("change", () => void this.pickModel(this.modelSelect.value));
		for (const level of THINKING_LEVELS) this.thinkingSelect.appendChild(h("option", { value: level }, thinkingLabel(level)));
		this.thinkingSelect.addEventListener("change", () => void this.pickThinking(this.thinkingSelect.value));
		this.drawThinking();
		return h("header", { class: "chat-head" },
			iconButton("back", "Bots and chats", () => this.host.showSidebar(), "only-phone"),
			sidebarToggle(),
			avatar(b), h("div", { class: "title" }, this.titleEl, this.subEl),
			this.contextEl,
			this.modelSelect, this.thinkingSelect,
			iconButton("plus", "New chat", () => this.newChat()),
			iconButton("brain", `What ${b.name} remembers`, () => this.host.navigate(`#/b/${b.id}/memory`)),
			iconButton("gear", `Edit ${b.name}`, () => this.host.navigate(`#/b/${b.id}/edit`)));
	}

	private fillModels(): void {
		clear(this.modelSelect);
		const groups = new Map<string, HTMLOptGroupElement>();
		for (const m of this.host.models) {
			const name = m.simulated ? "Simulated Mac Studio (slow)" : m.provider === "ollama" ? "Ollama Cloud" : "OpenRouter";
			let g = groups.get(name);
			if (!g) {
				g = h("optgroup", { label: name });
				groups.set(name, g);
				this.modelSelect.appendChild(g);
			}
			const flags = [m.vision ? "sees images" : "text only", m.web_builtin ? "web built in" : ""].filter(Boolean).join(", ");
			g.appendChild(h("option", { value: m.id, disabled: !m.available, title: m.reason ?? "" }, `${m.name} (${flags})`));
		}
		if (!this.host.models.some((m) => m.id === this.model)) this.modelSelect.appendChild(h("option", { value: this.model }, this.model));
		this.modelSelect.value = this.model;
	}

	private currentModel(): Model | undefined {
		return this.host.models.find((m) => m.id === this.model);
	}

	private modelName(id: string): string {
		return this.host.models.find((m) => m.id === id)?.name ?? id;
	}

	// pickModel: the user chose another model. In a conversation that
	// has begun this is a question with two answers: the new model
	// reads on from here, or it begins with an empty context. A chat
	// without messages just takes the model.
	private async pickModel(id: string): Promise<void> {
		if (id === this.model) return;
		if (!this.stream || this.stream.transcript.items.length === 0) return this.setModel(id);
		this.modelSelect.value = this.model; // not switched until the question is answered
		const name = this.modelName(id);
		const choice = await chooseDialog(switchTitle(name), "", switchChoices(name));
		if (this.destroyed) return;
		if (choice === "continue") await this.setModel(id);
		else if (choice === "fresh") this.startFresh(id);
	}

	// setModel switches the model and keeps the context.
	private async setModel(id: string): Promise<void> {
		const before = this.model;
		this.model = id;
		this.modelSelect.value = id;
		this.drawThinking();
		this.composer.refresh();
		if (!this.chatID) return; // a draft: applied when the chat is created
		try {
			await api.setModel(this.bot.id, this.chatID, id);
		} catch (err) {
			this.model = before;
			this.modelSelect.value = before;
			this.drawThinking();
			this.composer.refresh();
			toast((err as Error).message);
		}
	}

	// drawThinking shows the chat's level in the head. A model that
	// does not reason has no levels: no select then, as in the bot editor.
	private drawThinking(): void {
		this.thinkingSelect.value = this.thinking;
		this.thinkingSelect.classList.toggle("hidden", this.currentModel()?.reasoning !== true);
	}

	// pickThinking: the user chose a level in the head. A draft keeps it
	// for the chat it becomes (createChat). In a chat the server is
	// asked; its thinking_changed then writes the note and comes back
	// here through thinkingSet, as it does on every other device.
	private async pickThinking(level: string): Promise<void> {
		const before = this.thinking;
		this.thinking = level;
		if (!this.chatID) return;
		try {
			await api.setThinking(this.bot.id, this.chatID, level);
		} catch (err) {
			this.thinking = before;
			this.drawThinking();
			toast((err as Error).message); // answering just now, most likely: the server says so
		}
	}

	thinkingSet(level: string): void {
		this.thinking = level;
		this.drawThinking();
	}

	// startFresh gives the chosen model an empty context: the view
	// becomes a draft that takes the model with its first message, like
	// any new chat. The screen is not cleared: what was said stays
	// readable and copyable above a line that says it is not part of
	// the new context. The old chat is untouched and stays in the list;
	// if it is still answering, it goes on doing so there.
	private startFresh(id: string): void {
		const earlier = carryOver(this.stream?.transcript.items ?? [], `old${++this.fresh}-`, earlierConversation(this.modelName(this.model)));
		this.model = id;
		this.modelSelect.value = id;
		this.drawThinking();
		this.toDraft([...this.carried, ...earlier]);
		this.composer.refresh();
		this.composer.focus();
	}

	// newChat is the + of the header and /new. On a draft the address
	// does not change, so what is carried from an earlier conversation
	// is cleared here.
	private newChat(): void {
		if (this.chatID) this.host.navigate(`#/b/${this.bot.id}/new`);
		else this.toDraft();
	}

	// toDraft makes this view a new, unsent chat of the same bot, with
	// the given items kept on screen. The address is replaced without a
	// rebuild of the view (see noteRoute in main.ts), so everything that
	// belonged to the chat that was open is let go of here.
	private toDraft(carried: Item[] = []): void {
		this.stream?.close();
		this.stream = null;
		this.chatID = null;
		this.carried = carried;
		this.wanted = "";
		this.runState(false);
		this.phase("");
		this.connected = false;
		this.banner.classList.add("hidden");
		this.subEl.textContent = "New chat";
		document.title = `${this.bot.name} · assistants`;
		this.host.navigate(`#/b/${this.bot.id}/new`, true);
		this.draw();
		this.toBottom();
	}

	// clearConversation is /clear: the conversation goes to the trash
	// and a new one begins, so the bot starts without the old context
	// (its memory files stay). Undo takes the conversation out of the
	// trash and opens it again.
	private async clearConversation(): Promise<void> {
		const bot = this.bot.id, chat = this.chatID;
		if (!chat) return this.toDraft(); // a draft: only what is carried on screen goes
		this.clearing = true;
		try {
			await api.deleteChat(bot, chat);
		} catch (err) {
			toast((err as Error).message);
			return;
		} finally {
			this.clearing = false;
		}
		if (this.destroyed || this.chatID !== chat) return; // the user moved on meanwhile
		this.toDraft();
		toast(CLEARED, { label: UNDO, run: () => void this.undoClear(chat) }, 7000);
	}

	// undoClear restores the cleared chat and shows it again, as it was
	// before /clear. If the user has moved on meanwhile (wrote in the
	// new draft and sent, or opened something else), the chat only
	// returns to the list: what they are doing now is not taken away.
	private async undoClear(chat: string): Promise<void> {
		try {
			await api.restoreChat(this.bot.id, chat);
		} catch (err) {
			toast((err as Error).message);
			return;
		}
		this.host.refreshLists();
		if (!this.destroyed && !this.chatID) this.host.navigate(`#/b/${this.bot.id}/c/${chat}`);
	}

	private open(chatID: string): void {
		this.stream?.close(); // never two streams feeding one view
		this.chatID = chatID;
		this.stream = new ChatStream(this.bot.id, chatID, this);
	}

	// create makes the draft a chat. Shared: a second message sent while
	// the first is still creating the chat waits for that chat instead
	// of making another.
	private create = shared(() => this.createChat());

	// createChat says false (after telling the user why) when there is
	// no chat to send to.
	private async createChat(): Promise<boolean> {
		try {
			const chat = await api.createChat(this.bot.id);
			// The model first, so that the stream's opening already names it.
			if (this.model !== this.bot.model) await api.setModel(this.bot.id, chat.id, this.model).catch(() => {});
			// Likewise a thinking level chosen on the draft.
			if (this.thinking !== (this.bot.thinking || "off")) await api.setThinking(this.bot.id, chat.id, this.thinking).catch(() => {});
			if (this.destroyed) return false;
			localStorage.removeItem(`draft:new:${this.bot.id}`);
			this.open(chat.id);
			this.host.navigate(`#/b/${this.bot.id}/c/${chat.id}`, true);
			return true;
		} catch (err) {
			toast((err as Error).message);
			return false;
		}
	}

	// send delivers a message. A draft becomes a chat here, with the
	// first message: a chat nobody wrote in never reaches the list.
	private send(text: string, uploads: Upload[], followUp: boolean): Promise<void> {
		return this.post(text, uploads.map((u) => ({ id: u.id, name: u.name, kind: u.kind === "image" ? "image" : "file" })), followUp);
	}

	// post is send with the attachments as a message carries them.
	private async post(text: string, attachments: Attachment[], followUp: boolean): Promise<void> {
		if (!this.stream && !(await this.create())) {
			this.composer.insert(text);
			return;
		}
		this.follow = true;
		this.stream?.prompt(text, attachments, followUp);
		this.toBottom();
	}

	// --- ItemActions ---

	answeredBy(item: Item): string {
		return modelLabel(item, this.host.models);
	}

	retry(item: Item): void {
		this.discard(item);
		this.follow = true;
		this.stream?.prompt(item.text, item.attachments);
	}

	// askAgain sends an earlier message once more, with its files, as a
	// new message at the end: the conversation is not rewound. From what
	// "Start fresh" left on screen it asks the new model the old question.
	askAgain(item: Item): void {
		void this.post(item.text, item.attachments, false);
	}

	discard(item: Item): void {
		if (!this.stream) return;
		this.stream.transcript.remove(item);
		this.changed();
	}

	openMemory(file: string): void {
		this.host.navigate(`#/b/${this.bot.id}/memory/${encodeURIComponent(file)}`);
	}

	// --- StreamEvents ---

	changed(): void {
		if (!this.frame) this.frame = requestAnimationFrame(() => { this.frame = 0; this.draw(); });
	}

	phase(text: string): void {
		this.phaseText = text;
		this.drawStatus();
	}

	runState(on: boolean, since?: number): void {
		this.running = on;
		this.runSince = on ? since ?? Date.now() : 0;
		if (!on) this.simStatus = "";
		this.composer.setRunning(on);
		this.drawStatus();
	}

	connection(state: "connecting" | "open" | "reconnecting"): void {
		this.connected = state === "open";
		this.banner.classList.toggle("hidden", state !== "reconnecting");
		this.banner.textContent = state === "reconnecting" ? RECONNECTING : "";
		this.changed();
	}

	info(chat: ChatInfo, model: string): void {
		this.subEl.textContent = chat.name || "New chat";
		document.title = `${chat.name || this.bot.name} · assistants`;
		// The level before the model: modelChanged draws both.
		this.thinking = chatThinking(chat, this.bot);
		this.drawThinking();
		if (model) this.modelChanged(model);
	}

	modelSet(model: string): void {
		this.modelChanged(model);
	}

	// drawContext shows the context size of the newest answer against
	// the window of the chat's model. Called whenever the transcript or
	// the model changed: after each answer, a reload, a compaction.
	private drawContext(): void {
		const text = contextText(this.stream?.transcript.context, this.currentModel()?.context_window);
		if (this.contextEl.textContent !== text) this.contextEl.textContent = text;
	}

	private modelChanged(model: string): void {
		this.model = model;
		this.fillModels();
		this.drawContext();
		this.drawThinking();
		this.composer.refresh();
	}

	renamed(name: string): void {
		this.subEl.textContent = name;
		this.host.refreshLists();
	}

	restore(text: string): void {
		this.composer.insert(text);
	}

	dialog(d: Dialog): void {
		showDialog(d, (answer) => this.stream?.answer(d.id, answer));
	}

	dialogClosed(id: string): void {
		document.querySelector<HTMLDialogElement>(`dialog[data-dialog="${CSS.escape(id)}"]`)?.remove();
	}

	notify(text: string, kind: string): void {
		if (!text) return;
		// The answer to a command the user typed belongs in the chat.
		if (kind === "error") this.stream?.transcript.note(text, "error");
		else this.stream?.transcript.note(text);
		this.changed();
	}

	status(key: string, text: string): void {
		if (key === "mac-studio-sim") this.simStatus = text;
		this.drawStatus();
	}

	// gone: the chat was deleted elsewhere, or its stream was refused
	// because it does not exist. The view goes on as a new chat.
	gone(message = CHAT_DELETED): void {
		if (this.clearing) return; // /clear did it and says so itself
		toast(message);
		this.toDraft();
	}

	settled(): void {
		this.host.refreshLists();
	}

	// --- drawing ---

	private draw(): void {
		const t = this.stream?.transcript;
		this.drawContext();
		const items = t ? [...this.carried, ...t.items] : this.carried;
		if (items.length === 0) {
			if (!this.list.querySelector(".welcome")) {
				clear(this.list);
				this.drawn.clear();
				this.list.appendChild(this.welcome());
			}
			return;
		}
		this.list.querySelector(".welcome")?.remove();
		this.list.querySelector(".stub")?.remove();
		this.place(items);
		this.stub(t?.unanswered());
		if (this.showWanted()) return;
		if (this.follow) this.list.scrollTop = this.list.scrollHeight;
		else if (this.running) this.pill.classList.remove("hidden");
	}

	// place puts the items' elements into the list, drawing those that
	// are new or changed. Items are placed by position: the element that
	// should be at index n is put there unless it already is.
	private place(items: Item[]): void {
		const keep = new Set<string>();
		items.forEach((item, n) => {
			keep.add(item.key);
			const sig = signature(item);
			let d = this.drawn.get(item.key);
			if (!d || d.sig !== sig) {
				// safeItem: one item that cannot be drawn must not stop
				// the ones after it from being placed.
				const el = safeItem(item, this.bot, this);
				keepOpen(d?.el, el);
				d?.el.remove();
				d = { sig, el };
				this.drawn.set(item.key, d);
			}
			const at = this.list.children[n] ?? null;
			if (at !== d.el) this.list.insertBefore(d.el, at);
		});
		for (const [key, d] of this.drawn) if (!keep.has(key)) { d.el.remove(); this.drawn.delete(key); }
	}

	// stub: a question nothing answered. The run was interrupted (a
	// restart, a crash) and its partial answer was never saved.
	private stub(item: Item | undefined): void {
		if (!item || this.running || !this.connected || this.phaseText) return;
		this.list.appendChild(h("div", { class: "stub" }, NO_ANSWER,
			h("button", { class: "link", type: "button", onclick: () => this.stream?.prompt(item.text, item.attachments) }, ASK_AGAIN)));
	}

	private welcome(): HTMLElement {
		const chips = h("div", { class: "chips" });
		for (const s of STARTERS) {
			chips.appendChild(h("button", { class: "chip", type: "button", onclick: () => {
				this.composer.insert(s.text);
				if (s.photo) this.composer.camera();
			} }, s.label));
		}
		return h("div", { class: "welcome" }, avatar(this.bot, "big"), h("h1", {}, `Hi, I'm ${this.bot.name}.`),
			h("div", { class: "muted" }, "Ask me something, send me a photo or a file, or tell me what to remember."), chips);
	}

	private drawStatus(): void {
		clear(this.statusEl);
		const busy = this.running || this.phaseText !== "";
		if (!busy) return;
		const secs = this.runSince ? Math.floor((Date.now() - this.runSince) / 1000) : 0;
		let text = this.phaseText;
		// The simulated models report how long reading the conversation
		// takes ("prefill ~24s"): say that instead of a bare spinner.
		const prefill = /prefill\s*~?\s*(\d+)\s*s/i.exec(this.simStatus);
		if (prefill && this.phaseText === THINKING) text = readingConversation(prefill[1]!);
		if (!text) return; // text is streaming: the cursor says enough
		add(this.statusEl, h("span", { class: "spinner" }), text, secs >= 3 ? h("span", { class: "muted" }, `${Math.floor(secs / 60)}:${String(secs % 60).padStart(2, "0")}`) : null);
		if (secs >= 30 && this.currentModel()?.simulated) {
			add(this.statusEl, h("span", { class: "hint" }, SIM_HINT));
		}
	}

	private scrolled(): void {
		const gap = this.list.scrollHeight - this.list.scrollTop - this.list.clientHeight;
		this.follow = gap < 80;
		if (this.follow) this.pill.classList.add("hidden");
	}

	private toBottom(): void {
		this.follow = true;
		this.pill.classList.add("hidden");
		this.list.scrollTop = this.list.scrollHeight;
	}

	// --- for the page's keyboard shortcuts (main.ts) ---

	stop(): void {
		this.stream?.abort();
	}

	focusComposer(): void {
		this.composer.focus(true);
	}

	// reveal shows one message (a search hit) and flashes it. The hit
	// names the session entry; the message can only be found once the
	// history has arrived and is drawn, however long that takes, so the
	// wish is kept until then (showWanted, called from draw).
	reveal(entryID: string): void {
		this.wanted = entryID;
		this.changed();
	}

	// showWanted scrolls to the wanted entry if the history is there,
	// and reports whether it did.
	private showWanted(): boolean {
		if (!this.wanted || !this.connected || !this.stream) return false;
		const item = this.stream.transcript.byEntry(this.wanted);
		this.wanted = ""; // once: later redraws leave the scroll position alone
		const el = item && this.drawn.get(item.key)?.el;
		if (!el) return false;
		this.follow = false;
		el.scrollIntoView({ block: "center" });
		el.classList.remove("flash");
		el.classList.add("flash");
		return true;
	}

	// --- drag and drop, on the whole window ---

	private overlay = h("div", { class: "drop-overlay hidden" }, "Drop files to attach them");
	private dragOver = (e: DragEvent): void => {
		if (!e.dataTransfer?.types.includes("Files")) return;
		e.preventDefault();
		this.overlay.classList.remove("hidden");
	};
	private dragLeave = (e: DragEvent): void => {
		if (!e.relatedTarget) this.overlay.classList.add("hidden");
	};
	private dropped = (e: DragEvent): void => {
		if (!e.dataTransfer?.files.length) return;
		e.preventDefault();
		this.overlay.classList.add("hidden");
		this.composer.addFiles([...e.dataTransfer.files]);
	};

	private drop(): void {
		document.body.appendChild(this.overlay);
		window.addEventListener("dragover", this.dragOver);
		window.addEventListener("dragleave", this.dragLeave);
		window.addEventListener("drop", this.dropped);
	}
}

// keepOpen carries the open state of <details> over to a redrawn item,
// so a tool list the user opened does not snap shut with the next token.
function keepOpen(old: HTMLElement | undefined, fresh: HTMLElement): void {
	if (!old) return;
	const was = [...old.querySelectorAll("details")].map((d) => d.open);
	fresh.querySelectorAll("details").forEach((d, n) => { if (was[n]) d.open = true; });
}

// showDialog asks a question an extension put to the user.
function showDialog(d: Dialog, answer: (a: { value?: string; confirmed?: boolean; cancelled?: boolean }) => void): void {
	const dialog = h("dialog", { "data-dialog": d.id });
	const done = (a: { value?: string; confirmed?: boolean; cancelled?: boolean }) => { answer(a); dialog.remove(); };
	add(dialog, h("h2", {}, d.title || "Question"), d.message ? h("p", {}, d.message) : null);
	if (d.method === "select") {
		const box = h("div", { class: "options" });
		for (const o of d.options) box.appendChild(h("button", { type: "button", onclick: () => done({ value: o }) }, o));
		add(dialog, box, h("div", { class: "row end" }, h("button", { type: "button", onclick: () => done({ cancelled: true }) }, "Cancel")));
	} else if (d.method === "confirm") {
		add(dialog, h("div", { class: "row end" },
			h("button", { type: "button", onclick: () => done({ confirmed: false }) }, "No"),
			h("button", { type: "button", class: "primary", onclick: () => done({ confirmed: true }) }, "Yes")));
	} else {
		const input = d.method === "editor" ? h("textarea", { rows: 8 }) : h("input", { type: "text", placeholder: d.placeholder });
		input.value = d.prefill;
		add(dialog, input, h("div", { class: "row end", style: "margin-top:.7rem" },
			h("button", { type: "button", onclick: () => done({ cancelled: true }) }, "Cancel"),
			h("button", { type: "button", class: "primary", onclick: () => done({ value: input.value }) }, "OK")));
	}
	dialog.addEventListener("cancel", () => done({ cancelled: true }));
	document.body.appendChild(dialog);
	dialog.showModal();
}

