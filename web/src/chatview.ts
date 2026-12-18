// One chat on screen: header, transcript, status line, composer.

import { api, type Bot, type ChatInfo, type Command, type Model, type Upload } from "./api.js";
import { Composer } from "./composer.js";
import { add, clear, h, iconButton, toast } from "./dom.js";
import { avatar, renderItem, signature, type ItemActions } from "./render.js";
import { ChatStream, type Dialog, type StreamEvents } from "./stream.js";
import type { Item } from "./transcript.js";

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
	private modelSelect = h("select", { "aria-label": "Model", title: "The model that answers in this chat" });
	private composer: Composer;
	private commands: Command[] = [];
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
		this.composer = new Composer({
			send: (text, uploads, followUp) => void this.send(text, uploads, followUp),
			stop: () => this.stream?.abort(),
			newChat: () => host.navigate(`#/b/${bot.id}/new`),
			model: () => this.currentModel(),
			visionModel: () => host.models.find((m) => m.vision && m.available && !m.simulated),
			switchModel: (id) => void this.setModel(id),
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
		api.commands(bot.id).then((c) => (this.commands = c), () => {});
		if (chatID) this.open(chatID);
		else this.draw();
		this.clock = window.setInterval(() => this.drawStatus(), 1000);
		queueMicrotask(() => this.composer.focus());
	}

	destroy(): void {
		this.stream?.close();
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
		this.modelSelect.addEventListener("change", () => void this.setModel(this.modelSelect.value));
		return h("header", { class: "chat-head" },
			iconButton("back", "Bots and chats", () => this.host.showSidebar(), "only-phone"),
			avatar(b), h("div", { class: "title" }, this.titleEl, this.subEl),
			this.modelSelect,
			iconButton("plus", "New chat", () => this.host.navigate(`#/b/${b.id}/new`)),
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

	private async setModel(id: string): Promise<void> {
		const before = this.model;
		this.model = id;
		this.modelSelect.value = id;
		this.composer.refresh();
		if (!this.chatID) return; // a draft: applied when the chat is created
		try {
			await api.setModel(this.bot.id, this.chatID, id);
		} catch (err) {
			this.model = before;
			this.modelSelect.value = before;
			this.composer.refresh();
			toast((err as Error).message);
		}
	}

	private open(chatID: string): void {
		this.chatID = chatID;
		this.stream = new ChatStream(this.bot.id, chatID, this);
	}

	// send delivers a message. A draft becomes a chat here, with the
	// first message: a chat nobody wrote in never reaches the list.
	private async send(text: string, uploads: Upload[], followUp: boolean): Promise<void> {
		const attachments = uploads.map((u) => ({ id: u.id, name: u.name, kind: u.kind === "image" ? "image" : "file" }));
		if (!this.stream) {
			try {
				const chat = await api.createChat(this.bot.id);
				const key = `draft:new:${this.bot.id}`;
				localStorage.removeItem(key);
				this.open(chat.id);
				this.host.navigate(`#/b/${this.bot.id}/c/${chat.id}`, true);
				if (this.model !== this.bot.model) await api.setModel(this.bot.id, chat.id, this.model).catch(() => {});
			} catch (err) {
				toast((err as Error).message);
				this.composer.insert(text);
				return;
			}
		}
		this.follow = true;
		this.stream!.prompt(text, attachments, followUp);
		this.toBottom();
	}

	// --- ItemActions ---

	retry(item: Item): void {
		this.discard(item);
		this.follow = true;
		this.stream?.prompt(item.text, item.attachments);
	}

	discard(item: Item): void {
		if (!this.stream) return;
		this.stream.transcript.items = this.stream.transcript.items.filter((i) => i !== item);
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
		this.banner.textContent = state === "reconnecting" ? "Reconnecting… the answer keeps being written on the server." : "";
		this.changed();
	}

	info(chat: ChatInfo, model: string): void {
		this.subEl.textContent = chat.name || "New chat";
		document.title = `${chat.name || this.bot.name} · assistants`;
		if (model) this.modelChanged(model);
	}

	modelSet(model: string): void {
		this.modelChanged(model);
	}

	private modelChanged(model: string): void {
		this.model = model;
		this.fillModels();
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

	gone(): void {
		toast("This chat was deleted.");
		this.host.navigate(`#/b/${this.bot.id}/new`, true);
	}

	settled(): void {
		this.host.refreshLists();
	}

	// --- drawing ---

	private draw(): void {
		const t = this.stream?.transcript;
		if (!t || t.items.length === 0) {
			if (!this.list.querySelector(".welcome")) {
				clear(this.list);
				this.drawn.clear();
				this.list.appendChild(this.welcome());
			}
			return;
		}
		this.list.querySelector(".welcome")?.remove();
		this.list.querySelector(".stub")?.remove();
		const keep = new Set<string>();
		// Items are placed by position: the element that should be at
		// index n is put there unless it already is.
		t.items.forEach((item, n) => {
			keep.add(item.key);
			const sig = signature(item);
			let d = this.drawn.get(item.key);
			if (!d || d.sig !== sig) {
				const el = renderItem(item, this.bot, this);
				keepOpen(d?.el, el);
				d?.el.remove();
				d = { sig, el };
				this.drawn.set(item.key, d);
			}
			const at = this.list.children[n] ?? null;
			if (at !== d.el) this.list.insertBefore(d.el, at);
		});
		for (const [key, d] of this.drawn) if (!keep.has(key)) { d.el.remove(); this.drawn.delete(key); }
		this.stub(t.unanswered());
		if (this.follow) this.list.scrollTop = this.list.scrollHeight;
		else if (this.running) this.pill.classList.remove("hidden");
	}

	// stub: a question nothing answered. The run was interrupted (a
	// restart, a crash) and its partial answer was never saved.
	private stub(item: Item | undefined): void {
		if (!item || this.running || !this.connected || this.phaseText) return;
		this.list.appendChild(h("div", { class: "stub" }, "No answer: it was interrupted. ",
			h("button", { class: "link", type: "button", onclick: () => this.stream?.prompt(item.text, item.attachments) }, "Ask again")));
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
		if (prefill && this.phaseText === "Thinking…") text = `Reading the conversation, about ${prefill[1]} s…`;
		if (!text) return; // text is streaming: the cursor says enough
		add(this.statusEl, h("span", { class: "spinner" }), text, secs >= 3 ? h("span", { class: "muted" }, `${Math.floor(secs / 60)}:${String(secs % 60).padStart(2, "0")}`) : null);
		if (secs >= 30 && this.currentModel()?.simulated) {
			add(this.statusEl, h("span", { class: "hint" }, "This model is paced like a local Mac. You can leave; the answer will be here."));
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

	// scrollTo shows one message (a search hit) and flashes it.
	scrollToText(snippet: string): void {
		const needle = snippet.slice(0, 40);
		setTimeout(() => {
			for (const el of this.list.querySelectorAll<HTMLElement>(".msg")) {
				if (el.textContent?.includes(needle)) {
					this.follow = false;
					el.scrollIntoView({ block: "center" });
					el.classList.add("flash");
					return;
				}
			}
		}, 600);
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

