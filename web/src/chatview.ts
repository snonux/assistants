// One chat on screen: header, transcript, status line, composer.

import { api, ApiError, type Attachment, type Bot, type ChatInfo, type Command, type Model, type Upload } from "./api.js";
import { Composer } from "./composer.js";
import { ConfirmDock } from "./confirmcard.js";
import { add, chooseDialog, clear, confirmDialog, h, icon, iconButton, menuButton, saveBlob, toast, type MenuItem } from "./dom.js";
import { MessageEdit } from "./edit.js";
import { find as findCommand, parseCommand, type Server } from "./commands.js";
import { pickDialog } from "./pick.js";
import { avatar, carryNodes, dropItem, safeItem, signature, type ItemActions } from "./render.js";
import { SHARE_CHAT, shareDialog } from "./sharing.js";
import { LiveReader, speaker } from "./speak.js";
import { ChatStream, type Dialog, type StreamEvents } from "./stream.js";
import { sidebarToggle } from "./settings.js";
// The words of a chat are in texts.ts: the other clients copy them.
import { scheduleName } from "./schedules.js";
import { countTemporary } from "./templist.js";
import { treeDialog } from "./tree.js";
import { keepOpen } from "./fold.js";
import { isEndedError, isTemporary, noteTemporary, openTemporary, temporaryExpires } from "./temp.js";
import { ASK_AGAIN, budgetWithReset, botLabel, branchCount, BRANCHES, BRANCHES_DRAFT, BRANCHES_TEMP, KIND_SAVED, KIND_SAVED_GO, KIND_SAVED_IS, KIND_SWITCH, KIND_TEMP, KIND_TEMP_GO, KIND_TEMP_IS, hostedAt, hostGroup, modelAndHost, branchedFrom, greeting, CHAT_DELETED, CLEARED, earlierConversation, EXPORT_MD, EXPORT_MD_TOOLS, NEW_TEMP_CHAT, NO_ANSWER, TEMP_LIST, PRINT_CHAT, readingConversation, RECONNECTING, SCHEDULED_TASKS, scheduledBy, SIM_HINT, switchChoices, switchTitle, TEMP_BACK, TEMP_CHAT, TEMP_END_NOW, TEMP_END_TEXT, TEMP_END_TITLE, TEMP_ENDED, TEMP_LINE, tempExpires, THINKING, THINKING_LEVELS, thinkingLabel, UNDO } from "./texts.js";
import { answerText, carryOver, contextText, modelLabel, modelOf, sameItem, Transcript, type Item } from "./transcript.js";
import { setTitle } from "./unread.js";
import { chatThinking, fileRoutes, shared } from "./util.js";

export interface ChatHost {
	models: Model[];
	navigate(hash: string, replace?: boolean): void;
	refreshLists(): void; // the sidebar's bots and chats
	showSidebar(): void;
	// What the server can do: its API level (fork, export and read
	// marks came with 2; schedules, file chips and deep research with 3)
	// and whether it makes public links.
	api: number;
	shares: boolean;
	htmlExport: boolean;
	chats: ChatInfo[]; // the chats of the bot in view, as the sidebar lists them
	// openBranch opens a chat that was just forked off and hands it the
	// message it was forked at.
	openBranch(bot: string, chat: string, hand: Handover): void;
	// newTemporary makes a temporary chat of the bot on the server and
	// opens it (API level 4). false, after telling the user the
	// server's reason, when none was made.
	newTemporary(bot: string): Promise<boolean>;
	// The switch between the two kinds of chat: toTemporary goes to the
	// bot's open temporary chat or makes one, with text for its message
	// box; toSaved goes back to the saved chat that was open last.
	toTemporary(bot: string, text: string): void;
	toSaved(bot: string): void;
	// branchTree: the server has the tree of a chat's branches.
	branchTree: boolean;
	// temporaryOff: why no temporary chat can be made right now, in the
	// server's sentence; "" when one can.
	temporaryOff: string;
	// temporaryChats opens the list of the open temporary chats.
	temporaryChats(): void;
	// command runs one of the page's slash commands (main.ts); false:
	// the text is the bot's. server: what the commands depend on.
	command(name: string, arg: string): boolean;
	server: Server;
	// When the server's day starts again, for an error that says so.
	resetsAt: string;
	// waiting: this chat's bot asks the person something until then (0:
	// no longer); the sidebar marks the chat (API level 6).
	waiting(chat: string, until: number): void;
}

// Handover is the message a branch starts with: the edited one, or an
// older question once more (Ask again).
export interface Handover {
	text: string;
	attachments: Attachment[];
}

// attached: uploads as a message carries them.
function attached(uploads: Upload[]): Attachment[] {
	return uploads.map((u) => ({ id: u.id, name: u.name, kind: u.kind === "image" ? "image" : "file" }));
}

const EDIT_GONE = "Edit cancelled: nothing was sent. The empty branch is in the chat list.";

// NOT_SAVED: a message whose place in the chat's file cannot be found
// (yet): it cannot be forked at or shared.
const NOT_SAVED = "This message is not saved yet. Try again in a moment.";

// needs: the command a starter stands on, offered only once the bot's
// command list is known to have it (deep research came with API level
// 3 and wants a bot with web access).
const STARTERS: { label: string; text: string; photo?: boolean; needs?: string }[] = [
	{ label: "What can you do?", text: "What can you do?" },
	{ label: "Remember something", text: "/remember " },
	{ label: "Research a question", text: "/research " },
	{ label: "Research a topic in depth", text: "/deepresearch ", needs: "deepresearch" },
	{ label: "Calories of a meal", text: "/nutrition ", photo: true },
];

// ownCommands leaves out of the bot's list what the page answers
// itself (commands.ts): the page's command of that name wins, as /new
// always did, and the list shows one entry per name.
function ownCommands(list: Command[]): Command[] {
	return list.filter((c) => !findCommand(c.name));
}

// DEFAULT_ACCENTS: the colours of a bot nobody chose a colour for:
// the first of the editor's list and the server's own default.
const DEFAULT_ACCENTS = ["#4f6bed", "#5b8def"];

export class ChatView implements StreamEvents, ItemActions {
	readonly el: HTMLElement;
	chatID: string | null;
	private stream: ChatStream | null = null;
	private list = h("div", { class: "messages", role: "log", "aria-label": "Conversation" });
	private statusEl = h("div", { class: "status-line", "aria-live": "polite" });
	private banner = h("div", { class: "banner hidden", role: "status" });
	// "Branched from …", for a chat that was forked off another.
	private branchEl = h("div", { class: "branch-line hidden" });
	// "From the scheduled task …", for a chat a task's run made.
	private schedEl = h("div", { class: "branch-line sched-line hidden" });
	// A temporary chat (API level 4): the line that says what it is, when
	// it ends and the button that ends it; and, once it has ended, what
	// takes the composer's place. See setTemporary and ended.
	private temporary = false;
	private endsAt = ""; // when it ends unless something is said in it
	private over = false; // it has ended: what is on screen stays, nothing is sent
	private tempEl = h("div", { class: "temp-banner hidden", role: "note" });
	// Which kind this chat is, always in the head, and the way to the other.
	private savedBtn = h("button", { type: "button", class: "kind-saved", onclick: () => { if (this.temporary) this.host.toSaved(this.bot.id); } }, icon("saved"), h("span", {}, KIND_SAVED));
	private tempBtn = h("button", { type: "button", class: "kind-temp", onclick: () => this.goTemporary() }, icon("temp"), h("span", {}, KIND_TEMP));
	private expiresEl = h("span", { class: "temp-expires" });
	private endedEl = h("div", { class: "temp-ended hidden", role: "status" });
	// What the bot's browser asks before it sends (API level 6): the
	// card above the message box.
	private dock: ConfirmDock;
	private reader = new LiveReader(); // reads the answer in flight aloud, if the user wants that
	private reading: Item | null = null; // the answer the reader is being fed
	private unseen = false; // an answer arrived while the page was hidden: not read yet
	private branching = false; // a fork is being asked for: one at a time
	private editing: MessageEdit; // picking and editing a sent message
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
	private commands: Command[] = [];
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
	// What the bot's own tools say they are doing ("Making a picture…",
	// "Reading source 7 of 25: example.org"): the status key "assistants".
	private toolStatus = "";
	private runSince = 0;
	private running = false;
	private clock = 0;
	private follow = true;
	private pinnedTop = 0; // where the list was put or last seen: see scrolled
	private touching = false; // a finger is on the list: it is not moved from under it
	private model: string;
	private connected = false;

	constructor(private bot: Bot, chatID: string | null, private host: ChatHost) {
		this.chatID = chatID;
		this.model = bot.model;
		this.thinking = bot.thinking || "off";
		this.composer = new Composer({
			send: (text, uploads, followUp) => void this.send(text, uploads, followUp),
			stop: () => this.stop(),
			localCommand: (text) => this.localCommand(text),
			model: () => this.currentModel(),
			visionModel: () => host.models.find((m) => m.vision && m.available && !m.simulated),
			switchModel: (id) => void this.pickModel(id),
			commands: () => this.commands,
			server: () => this.host.server,
			models: () => host.models,
			draftKey: () => this.draftKey(),
			uploadChat: () => (this.temporary && this.chatID ? this.chatID : ""),
			uploadFailed: (err) => void this.lost(err),
			pickMessage: () => this.editing.pick(),
			editKey: (name) => this.editing.key(name),
			endEdit: () => this.editing.end(),
			sendEdit: (text, uploads) => void this.sendEdit(text, attached(uploads)),
		});
		this.editing = new MessageEdit({
			items: () => this.stream?.transcript.items ?? [],
			canBranch: (item) => this.canBranch(item),
			elementOf: (item) => this.drawn.get(item.key)?.el,
			say: (line) => {
				this.composer.setBar(line);
				if (line) this.follow = false; // the view stays on the message
			},
			fill: (text, attachments) => this.composer.fill(text, attachments),
			giveBack: () => this.composer.giveBack(),
			resolve: (item) => this.entriesOf(item),
		});
		this.dock = new ConfirmDock({
			bot: bot.id,
			chat: () => this.chatID,
			note: (text) => this.notify(text, "info"),
			failed: (message) => toast(message),
			waiting: (chat, until) => host.waiting(chat, until),
		});
		this.pill = h("button", { class: "new-pill hidden", type: "button", onclick: () => this.toBottom() }, "↓ New");
		this.el = h("div", { class: "main-inner", style: "display:flex;flex-direction:column;flex:1;min-height:0" },
			this.header(), this.tempEl, this.banner, this.branchEl, this.schedEl,
			h("div", { class: "messages-wrap" }, this.list, this.pill), this.statusEl, this.dock.el, this.composer.el, this.endedEl);
		// The bot's colour is the accent of its chat (style.css). A bot
		// nobody chose a colour for has one of the two defaults: under a
		// named theme its chat takes the theme's accent instead.
		this.el.style.setProperty("--bot-accent", bot.accent || DEFAULT_ACCENTS[0]!);
		this.el.classList.toggle("plain-accent", !bot.accent || DEFAULT_ACCENTS.includes(bot.accent));
		this.list.addEventListener("scroll", () => this.scrolled());
		this.list.addEventListener("touchstart", () => (this.touching = true), { passive: true });
		for (const end of ["touchend", "touchcancel"]) this.list.addEventListener(end, () => (this.touching = false), { passive: true });
		this.drop();
		document.addEventListener("visibilitychange", this.shown);
		this.fillModels();
		api.commands(bot.id).then((c) => this.gotCommands(c), () => {});
		// A temporary chat this page made is one from the first moment,
		// not only once its stream has opened.
		if (chatID && isTemporary(chatID)) this.setTemporary(temporaryExpires(chatID));
		if (chatID) this.open(chatID);
		else this.draw();
		this.clock = window.setInterval(() => { this.drawStatus(); this.drawExpiry(); this.dock.tick(); }, 1000);
		queueMicrotask(() => this.composer.focus());
	}

	// gotCommands: the bot's commands are known. A greeting on screen is
	// drawn again: some of its suggestions depend on them.
	private gotCommands(list: Command[]): void {
		this.commands = ownCommands(list);
		if (!this.destroyed) this.list.querySelector(".welcome")?.replaceWith(this.welcome());
	}

	destroy(): void {
		this.destroyed = true;
		this.stream?.close();
		this.composer.destroy();
		this.dock.reset(); // the question waits on at the server; its card goes with the view
		speaker.stop(); // what was being read belonged to this chat
		document.removeEventListener("visibilitychange", this.shown);
		for (const d of this.drawn.values()) dropItem(d.el);
		clearInterval(this.clock);
		cancelAnimationFrame(this.frame);
		window.removeEventListener("dragover", this.dragOver);
		window.removeEventListener("drop", this.dropped);
		window.removeEventListener("dragleave", this.dragLeave);
		this.overlay.remove();
	}

	private header(): HTMLElement {
		const b = this.bot;
		// The name, and the role after it in a quieter voice.
		add(this.titleEl, b.name, b.role ? h("span", { class: "bot-role" }, ` · ${b.role}`) : null);
		this.titleEl.title = botLabel(b.name, b.role);
		this.subEl.textContent = "New chat";
		this.modelSelect.addEventListener("change", () => void this.pickModel(this.modelSelect.value));
		for (const level of THINKING_LEVELS) this.thinkingSelect.appendChild(h("option", { value: level }, thinkingLabel(level)));
		this.thinkingSelect.addEventListener("change", () => void this.pickThinking(this.thinkingSelect.value));
		this.drawThinking();
		const pic = avatar(b);
		pic.classList.add("head-avatar");
		return h("header", { class: "chat-head" },
			iconButton("back", "Bots and chats", () => this.host.showSidebar(), "only-phone"),
			sidebarToggle(),
			pic, h("div", { class: "title" }, this.titleEl, this.subEl),
			this.kindSwitch(),
			this.contextEl,
			this.modelSelect, this.thinkingSelect,
			iconButton("plus", "New chat", () => this.newChat()),
			this.memBtn = iconButton("brain", `What ${b.name} remembers`, () => this.host.navigate(`#/b/${b.id}/memory`), "head-wide"),
			this.editBtn = iconButton("gear", `Edit ${b.name}`, () => this.host.navigate(`#/b/${b.id}/edit`), "head-wide"),
			menuButton("Chat menu", "chat-menu-button", () => this.menu(), async () => this.host.api >= 4 && countTemporary()));
	}

	// kindSwitch says in every chat whether it is kept, in the same
	// place: a saved chat used to say nothing, and the way into a
	// temporary one and out again was in menus. Not on a server without
	// temporary chats, where there is nothing to tell apart.
	private kindSwitch(): HTMLElement | null {
		if (this.host.api < 4) return null;
		this.drawKind();
		return h("div", { class: "kind-switch", role: "group", "aria-label": KIND_SWITCH }, this.savedBtn, this.tempBtn);
	}

	private drawKind(): void {
		const set = (b: HTMLButtonElement, on: boolean, title: string) => {
			b.setAttribute("aria-pressed", String(on));
			b.title = title;
		};
		set(this.savedBtn, !this.temporary, this.temporary ? KIND_SAVED_GO : KIND_SAVED_IS);
		set(this.tempBtn, this.temporary, this.temporary ? KIND_TEMP_IS : this.host.temporaryOff || KIND_TEMP_GO);
		this.tempBtn.classList.toggle("off", !this.temporary && !!this.host.temporaryOff);
	}

	// goTemporary: what was typed on a new chat's page goes along (it was
	// written before the person thought of keeping nothing), and is not
	// left behind in this browser.
	private goTemporary(): void {
		if (this.temporary && !this.over) return;
		const text = this.chatID ? "" : this.composer.typed();
		this.host.toTemporary(this.bot.id, text);
	}

	// The head's buttons for the memory and the editor: hidden by the style sheet when the head is narrow ("the head keeps to its width"), and then offered in the menu.
	private memBtn!: HTMLButtonElement;
	private editBtn!: HTMLButtonElement;

	// menu: what can be done with the chat as a whole. Export and
	// sharing need the chat on the server (and a server that can);
	// printing needs only what is on screen. A temporary chat is never
	// shared (a share is a copy that is kept); its export stays, for as
	// long as it lives: that is how the person keeps what the server does not.
	private menu(): MenuItem[] {
		const items: MenuItem[] = [];
		if (this.chatID && this.host.api >= 2 && !this.over) {
			items.push({ label: EXPORT_MD, cls: "export-md", run: () => void this.downloadExport(false) });
			items.push({ label: EXPORT_MD_TOOLS, cls: "export-md-tools", run: () => void this.downloadExport(true) });
			if (this.host.htmlExport) {
				items.push({ label: "Export as HTML", cls: "export-html", run: () => void this.downloadExport(false, "html") });
				items.push({ label: "Export as HTML with tool details", cls: "export-html-tools", run: () => void this.downloadExport(true, "html") });
			}
		}
		items.push({ label: PRINT_CHAT, cls: "print-chat", run: () => this.print() });
		if (this.chatID && this.host.shares && !this.temporary) items.push({ label: SHARE_CHAT, cls: "share-chat", run: () => this.shareChat() });
		if (this.chatID && this.host.branchTree && !this.temporary) items.push({ label: BRANCHES, cls: "branches-link", run: () => this.showBranches() });
		if (this.host.api >= 4) {
			items.push({ label: NEW_TEMP_CHAT, cls: "new-temp-chat", off: this.host.temporaryOff, run: () => void this.host.newTemporary(this.bot.id) });
			// Only while any are open: this one, or what the server said
			// when it was last asked (one left behind by a page that died).
			if ((this.temporary && !this.over) || openTemporary() > 0) items.push({ label: TEMP_LIST, cls: "temp-list", run: () => this.host.temporaryChats() });
		}
		if (this.host.api >= 3) items.push({ label: SCHEDULED_TASKS, cls: "schedules-link", run: () => this.host.navigate(`#/b/${this.bot.id}/schedules`) });
		// The head's buttons for these are not on screen when the head is
		// narrow: the menu is their way in there (the main menu is another).
		if (!this.memBtn.getClientRects().length) items.push({ label: `What ${this.bot.name} remembers`, cls: "head-memory", run: () => this.host.navigate(`#/b/${this.bot.id}/memory`) });
		if (!this.editBtn.getClientRects().length) items.push({ label: `Edit ${this.bot.name}`, cls: "head-edit", run: () => this.host.navigate(`#/b/${this.bot.id}/edit`) });
		return items;
	}

	// downloadExport saves the standalone transcript generated by the server.
	private async downloadExport(tools: boolean, format: "md" | "html" = "md"): Promise<void> {
		if (!this.chatID) return;
		try {
			const file = await api.exportChat(this.bot.id, this.chatID, tools, format);
			saveBlob(file.blob, file.name || `${(this.subEl.textContent || "chat").replace(/[\\/:*?"<>|]+/g, " ").trim() || "chat"}.${format}`);
		} catch (err) {
			this.failed(err);
		}
	}

	// print hands the conversation to the browser's print dialog, which
	// is also its "save as PDF". The style sheet's print rules leave
	// only the transcript on the page. Pictures that were not loaded
	// yet, because they were never scrolled to, are asked for now.
	private print(): void {
		for (const img of this.list.querySelectorAll<HTMLImageElement>("img[loading=lazy]")) img.loading = "eager";
		window.print();
	}

	private shareChat(): void {
		if (!this.chatID) return;
		shareDialog({ bot: this.bot.id, chat: this.chatID, chatName: this.subEl.textContent ?? "" });
	}

	// fillModels: every row says where the model is hosted, in the row
	// itself: the chosen one shows it too, since a select shows its
	// option's text. (Short: the header has little room.)
	private fillModels(): void {
		clear(this.modelSelect);
		const groups = new Map<string, HTMLOptGroupElement>();
		for (const m of this.host.models) {
			const name = hostGroup(m);
			let g = groups.get(name);
			if (!g) {
				g = h("optgroup", { label: name });
				groups.set(name, g);
				this.modelSelect.appendChild(g);
			}
			const flags = [m.vision ? "sees images" : "text only", m.web_builtin ? "web built in" : ""].filter(Boolean).join(", ");
			g.appendChild(h("option", { value: m.id, disabled: !m.available, title: m.reason ?? "" }, `${modelAndHost(m, true)} (${flags})`));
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
	// without messages just takes the model. So does a temporary chat:
	// a fresh start there would be an ordinary chat, one that is kept;
	// /clear is its way to an empty context.
	private async pickModel(id: string): Promise<void> {
		if (id === this.model) return;
		if (!this.stream || this.stream.transcript.items.length === 0 || this.temporary) return this.setModel(id);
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
			this.failed(err);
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
			this.failed(err); // answering just now, most likely: the server says so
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

	// localCommand runs what the page itself answers (commands.ts): the
	// bot never sees it. Anything else is the bot's, and so are /model
	// and /effort with a value, which the server sets.
	private localCommand(text: string): boolean {
		const cmd = parseCommand(text);
		return cmd ? this.host.command(cmd.spec.name, cmd.arg) : false;
	}

	// command runs a command about this chat, for main.ts, which has
	// the list. false: it is the bot's to read (a model or level given).
	command(name: string, arg: string): boolean {
		switch (name) {
			case "new": this.newChat(); return true;
			case "clear": void this.clearConversation(); return true;
			case "model": if (arg) return false; void this.chooseModel(); return true;
			case "effort": if (arg) return false; void this.chooseThinking(); return true;
			case "export": this.exportCommand(); return true;
			case "share": this.shareCommand(); return true;
			case "branches": this.showBranches(); return true;
		}
		return false;
	}

	// showBranches is /branches, the menu's entry and the button of the
	// line at the top.
	private showBranches(): void {
		if (this.temporary) return toast(BRANCHES_TEMP);
		if (!this.chatID) return toast(BRANCHES_DRAFT);
		void treeDialog(this.bot.id, this.chatID, (hash) => this.host.navigate(hash));
	}

	// chooseModel is /model without one: the list of the models that
	// can answer, the chat's own marked.
	private async chooseModel(): Promise<void> {
		const items = this.host.models.filter((m) => m.available).map((m) => ({ id: m.id, label: modelAndHost(m), hint: m.id, current: m.id === this.model }));
		const id = await pickDialog(items, { title: "Model of this chat", filter: true, cls: "pick-model" });
		if (id && !this.destroyed) void this.pickModel(id);
	}

	// chooseThinking is /effort without a level.
	private async chooseThinking(): Promise<void> {
		if (this.currentModel()?.reasoning !== true) return toast("This model does not reason: it has no levels.");
		const items = THINKING_LEVELS.map((l) => ({ id: l, label: thinkingLabel(l), current: l === this.thinking }));
		const level = await pickDialog(items, { title: THINKING, cls: "pick-effort" });
		if (!level || this.destroyed) return;
		this.thinkingSelect.value = level;
		void this.pickThinking(level);
	}

	// exportCommand and shareCommand are /export and /share: what the
	// chat menu offers, with a sentence where the menu has no entry.
	private exportCommand(): void {
		if (!this.chatID || this.over) return toast("There is nothing to export yet.");
		void this.downloadExport(false);
	}

	private shareCommand(): void {
		if (!this.chatID) return toast("There is nothing to share yet.");
		if (this.temporary) return toast("A temporary chat is never shared: a share is a copy that is kept.");
		this.shareChat();
	}

	// botCommands: the bot's own commands (its prompts and skills), for /help.
	botCommands(): Command[] {
		return this.commands;
	}

	// fillComposer puts a command line into the message box, to be
	// completed or sent (a choice in /help).
	fillComposer(line: string): void {
		this.composer.set(line);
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
		this.editing.end();
		const previous = this.draftKey();
		this.stream?.close();
		this.stream = null;
		this.chatID = null;
		this.carried = carried;
		this.wanted = "";
		this.dock.reset();
		this.runState(false);
		this.phase("");
		this.connected = false;
		this.banner.classList.add("hidden");
		this.branchEl.classList.add("hidden");
		this.schedEl.classList.add("hidden");
		this.leaveTemporary();
		this.composer.switchDraft(previous);
		this.unseen = false;
		this.subEl.textContent = "New chat";
		setTitle(`${this.bot.name} · assistants`);
		this.host.navigate(`#/b/${this.bot.id}/new`, true);
		this.draw();
		this.toBottom();
	}

	// clearConversation is /clear: the conversation goes to the trash
	// and a new one begins, so the bot starts without the old context
	// (its memory files stay). Undo takes the conversation out of the
	// trash and opens it again. A temporary chat has no trash: see
	// clearTemporary.
	private async clearConversation(): Promise<void> {
		const bot = this.bot.id, chat = this.chatID;
		if (!chat) return this.toDraft(); // a draft: only what is carried on screen goes
		if (this.temporary) return this.clearTemporary(chat);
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
		this.stream = new ChatStream(this.bot.id, chatID, this, isTemporary(chatID));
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
		return this.post(text, attached(uploads), followUp);
	}

	// post is send with the attachments as a message carries them.
	private async post(text: string, attachments: Attachment[], followUp: boolean): Promise<void> {
		if (this.over) return; // a temporary chat that has ended takes nothing
		if (!this.stream && !(await this.create())) {
			this.composer.restore(text, attachments);
			return;
		}
		this.follow = true;
		speaker.stop(); // the user speaks now: the old answer is not read on
		this.stream?.prompt(text, attachments, followUp);
		this.toBottom();
	}

	// take sends what a branch starts with (see Handover).
	take(hand: Handover): void {
		void this.post(hand.text, hand.attachments, false);
	}

	// --- ItemActions ---

	// The error of an answer, with the reset time the server's info
	// gives when the daily budget is what stopped it.
	errorText(item: Item): string {
		return budgetWithReset(item.error ?? "", this.host.resetsAt);
	}

	answeredBy(item: Item): string {
		return modelLabel(item, this.host.models);
	}

	// answeredAt: where that model is hosted, for the label's tooltip
	// (the foot of an answer has no room for it).
	answeredAt(item: Item): string {
		const m = modelOf(item, this.host.models);
		return m ? hostedAt(m) : "";
	}

	retry(item: Item): void {
		if (this.over) return;
		this.discard(item);
		this.follow = true;
		this.stream?.prompt(item.text, item.attachments);
	}

	// askAgain asks a question once more, with its files. The last one
	// goes out again as a new message at the end: the conversation is
	// not rewound. An older one would be answered out of its place
	// there, with everything said since in the context, so it is asked
	// in a branch that ends before it (where the server can fork). From
	// what "Start fresh" left on screen it asks the new model the old
	// question.
	askAgain(item: Item): void {
		if (this.canBranch(item) && item !== this.lastQuestion()) void this.branch(item);
		else void this.post(item.text, item.attachments, false);
	}

	// canAskAgain: an older question is asked again in a branch, and a
	// temporary chat has none (a branch would be a chat that is kept):
	// there only the last question can be asked again, at the end.
	canAskAgain(item: Item): boolean {
		return !this.temporary || (!this.over && item === this.lastQuestion());
	}

	// canBranch: can the chat be forked at this message? It must be a
	// confirmed message of the chat that is open (not one carried over
	// from an earlier conversation), on a server that forks, and not a
	// temporary chat, which the server refuses to fork.
	canBranch(item: Item): boolean {
		return this.host.api >= 2 && !this.temporary && this.chatID !== null && item.state === undefined && this.stream?.transcript.items.includes(item) === true;
	}

	async deleteMessage(item: Item): Promise<void> {
		const chat = this.chatID, stream = this.stream;
		if (!chat || !stream || !this.canBranch(item) || this.running) return toast("Wait for the answer to finish.");
		try {
			let entries = item.entries;
			if (!entries?.length) {
				// A repeated live message cannot be identified safely by text.
				const fresh = new Transcript();
				fresh.reset((await api.messages(this.bot.id, chat)).entries ?? []);
				const matches = fresh.items.filter(i => i.role === item.role && i.text === item.text && answerText(i) === answerText(item));
				if (matches.length === 1) entries = matches[0].entries;
			}
			if (!entries?.length) return toast("Reopen the chat to select the exact saved message.");
			if (stream !== this.stream || !window.confirm("Delete this message and its tool results from this chat on both servers? Other replies and shared copies stay.")) return;
			await api.deleteMessages(this.bot.id, chat, entries);
			if (this.stream === stream) this.host.refreshLists();
		} catch (err) {
			toast((err as Error).message);
		}
	}

	// edit takes the message into the box, to be changed (edit.ts).
	edit(item: Item): void {
		this.editing.begin(item);
	}

	// sendEdit sends the changed message in a branch that ends before
	// the original. The chat itself stays as it is, and what its box
	// held before the edit stays its draft.
	private sendEdit(text: string, attachments: Attachment[]): Promise<void> {
		const item = this.editing.item;
		return item ? this.branch(item, { text, attachments }) : Promise.resolve();
	}

	private lastQuestion(): Item | undefined {
		return this.stream?.transcript.items.filter((i) => i.role === "user" && i.state === undefined).pop();
	}

	// entriesOf finds the session entries of an item. The history has
	// them; a message this page watched arrive has none (events carry
	// no entry ids), so the history is loaded to find it there.
	private async entriesOf(item: Item): Promise<string[]> {
		if (item.entries?.length || !this.chatID || !this.stream) return item.entries ?? [];
		const history = await api.messages(this.bot.id, this.chatID);
		const fresh = new Transcript();
		fresh.reset(history.entries ?? []);
		const found = sameItem(this.stream.transcript.items, item, fresh.items);
		if (found?.entries?.length) item.entries = found.entries;
		return item.entries ?? [];
	}

	// branch forks the chat at a message of the user, opens the new chat
	// and sends the message there: as edited, or once more as it was.
	// While the chat answers the server refuses, and says so.
	private async branch(item: Item, edited?: Handover): Promise<void> {
		const chat = this.chatID;
		if (!chat || this.branching) return;
		this.branching = true;
		const round = this.editing.round;
		try {
			const [entry] = await this.entriesOf(item);
			if (!entry) return toast(NOT_SAVED);
			const fork = await api.fork(this.bot.id, chat, entry);
			if (this.destroyed || this.chatID !== chat) return; // the user moved on: the branch is in the list
			if (edited && this.editing.round !== round) {
				// Cancelled while the server worked: its text must not go out.
				this.host.refreshLists();
				return toast(EDIT_GONE);
			}
			this.editing.end();
			this.host.openBranch(this.bot.id, fork.chat.id, edited ?? { text: fork.text, attachments: fork.attachments ?? [] });
		} catch (err) {
			toast((err as Error).message);
		} finally {
			this.branching = false;
		}
	}

	// canShare: never in a temporary chat: a share is a copy that is kept.
	canShare(item: Item): boolean {
		return this.host.shares && !this.temporary && this.chatID !== null && item.state === undefined && this.stream?.transcript.items.includes(item) === true;
	}

	// share offers a public link to an answer, with the question it answers.
	share(item: Item): void {
		if (!this.chatID) return;
		shareDialog({ bot: this.bot.id, chat: this.chatID, chatName: this.subEl.textContent ?? "", answer: () => this.answerEntries(item) });
	}

	// answerEntries: the entries of an answer and of the question before
	// it, in the chat's order.
	private async answerEntries(item: Item): Promise<string[]> {
		const items = this.stream?.transcript.items ?? [];
		const question = items.slice(0, items.indexOf(item)).reverse().find((i) => i.role === "user" && i.state === undefined);
		const answer = await this.entriesOf(item);
		if (!answer.length) throw new Error(NOT_SAVED);
		return [...(question ? await this.entriesOf(question) : []), ...answer];
	}

	discard(item: Item): void {
		if (!this.stream) return;
		this.stream.transcript.remove(item);
		this.changed();
	}

	openMemory(file: string): void {
		this.host.navigate(`#/b/${this.bot.id}/memory/${encodeURIComponent(file)}`);
	}

	// openFile shows a file the bot wrote in the viewer of its files
	// page. The path is the one of the home, as the tool's result gave it.
	openFile(path: string): void {
		this.host.navigate(fileRoutes(this.bot.id, this.chatID).open(path));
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
		if (!on) this.simStatus = this.toolStatus = "";
		this.composer.setRunning(on);
		this.drawStatus();
	}

	connection(state: "connecting" | "open" | "reconnecting"): void {
		this.connected = state === "open";
		this.banner.classList.toggle("hidden", state !== "reconnecting");
		this.banner.textContent = state === "reconnecting" ? RECONNECTING : "";
		// Every opening: a question may wait that this page never saw
		// arrive, or one it shows may have ended while it was away.
		if (state === "open" && this.host.api >= 6) void this.dock.sync();
		this.changed();
	}

	// confirm and confirmClosed (StreamEvents): the bot's browser asks
	// before it sends, and the question is over.
	confirm(raw: unknown): void {
		this.dock.add(raw);
	}

	// Ask for the current draft instead of reconstructing it from tool arguments.
	recoverApproval(): void {
		if (!this.dock.waiting) void this.dock.sync();
	}

	confirmClosed(id: string, answer: string): void {
		this.dock.closed(id, answer);
	}

	// runChat (StreamEvents): the missed run approved here is at work in
	// its own chat. The page goes there, to see it happen.
	runChat(chat: string): void {
		this.host.navigate(`#/b/${this.bot.id}/c/${chat}`);
	}

	info(chat: ChatInfo, model: string): void {
		this.subEl.textContent = chat.name || "New chat";
		setTitle(`${chat.name || this.bot.name} · assistants`);
		this.drawScheduled(chat.scheduled_by, chat.scheduled_title);
		if (chat.temporary) {
			noteTemporary(chat);
			this.setTemporary(chat.expires ?? "");
		}
		// After that: a temporary chat has no branches to ask for.
		void this.drawBranches(chat.id, chat.forked_from);
		// Opening a chat is reading it.
		if (chat.unread) void this.seen().then(() => this.host.refreshLists());
		// The level before the model: modelChanged draws both.
		this.thinking = chatThinking(chat, this.bot);
		this.drawThinking();
		if (model) this.modelChanged(model);
	}

	// drawBranches is the line at the top of a chat that belongs to a tree
	// of branches: where it came from, and the button that shows the
	// tree. Also in the chat that was branched: from there the branches
	// could not be seen at all. An older server only names the origin.
	private async drawBranches(chat: string, from: string | undefined): Promise<void> {
		if (!this.host.branchTree || this.temporary) return this.drawBranch(from);
		const tree = await api.tree(this.bot.id, chat).catch(() => null);
		if (this.destroyed || this.chatID !== chat) return;
		if (!tree) return this.drawBranch(from);
		this.branchEl.classList.toggle("hidden", tree.length < 2);
		if (tree.length < 2) return;
		clear(this.branchEl);
		const parent = tree.find((c) => c.id === tree.find((n) => n.id === chat)?.parent);
		if (parent) {
			const name = parent.gone ? "" : parent.name || "a chat";
			const full = branchedFrom(name);
			add(this.branchEl, full.slice(0, full.length - name.length), name ? h("a", { class: "branch-link", href: `#/b/${this.bot.id}/c/${parent.id}` }, name) : null, " · ");
		}
		add(this.branchEl, h("button", { class: "link branch-tree", type: "button", onclick: () => this.showBranches() }, icon("branch"), branchCount(tree.length)));
	}

	// drawBranch says where a forked chat came from, with a link to
	// that chat while it exists. Its name is in the sidebar's list, or
	// asked for; a chat that is gone has neither name nor link.
	private drawBranch(from: string | undefined): void {
		this.branchEl.classList.toggle("hidden", !from);
		if (!from) return;
		const show = (name: string | null) => {
			clear(this.branchEl);
			if (name === null) return add(this.branchEl, branchedFrom(""));
			const full = branchedFrom(name);
			add(this.branchEl, full.slice(0, full.length - name.length), h("a", { class: "branch-link", href: `#/b/${this.bot.id}/c/${from}` }, name));
		};
		const listed = this.host.chats.find((c) => c.id === from);
		if (listed) return show(listed.name || "a chat");
		show(null);
		this.branchEl.classList.add("hidden"); // nothing is said until it is known
		api.chat(this.bot.id, from).then((c) => show(c.name || "a chat"), () => show(null)).finally(() => {
			if (!this.destroyed && this.chatID) this.branchEl.classList.remove("hidden");
		});
	}

	// drawScheduled says that a task's run made this chat, with the
	// task's name as a link to the page of the bot's tasks. The chat's
	// info has the name (scheduled_title) while the task exists; where
	// it has none (an older server, a task without a title, a task that
	// is gone) the tasks are asked, and a task that is gone has no name:
	// the line says so.
	private drawScheduled(by: string | undefined, title = ""): void {
		this.schedEl.classList.add("hidden");
		if (!by || this.host.api < 3) return;
		const chat = this.chatID;
		const show = (name: string) => {
			if (this.destroyed || this.chatID !== chat) return; // the answer of a chat that was left
			const full = scheduledBy(name);
			clear(this.schedEl);
			add(this.schedEl, full.slice(0, full.length - name.length), name ? h("a", { class: "sched-link", href: `#/b/${this.bot.id}/schedules` }, name) : null);
			this.schedEl.classList.remove("hidden");
		};
		if (title) return show(title);
		api.schedules(this.bot.id).then((list) => {
			const task = (list.schedules ?? []).find((s) => s.id === by);
			show(task ? scheduleName(task) : "");
		}, () => {}); // not known just now: nothing is said
	}

	// seen tells the server that the newest answer of this chat was
	// read: it is on a page that is in view. With the page hidden it
	// is only noted, and told when the page is looked at again (shown).
	private async seen(): Promise<void> {
		// A temporary chat is never unread: the server keeps no mark for it.
		if (this.host.api < 2 || !this.chatID || this.temporary) return;
		if (document.visibilityState !== "visible") {
			this.unseen = true;
			return;
		}
		this.unseen = false;
		await api.markRead(this.bot.id, this.chatID).catch(() => {}); // the next answer or visit tries again
	}

	private shown = (): void => {
		if (document.visibilityState === "visible" && this.unseen) void this.seen().then(() => this.host.refreshLists());
	};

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

	restore(text: string, attachments: Attachment[]): void {
		this.composer.restore(text, attachments);
	}

	dialog(d: Dialog): void {
		showDialog(d, (answer) => this.stream?.answer(d.id, answer));
	}

	dialogClosed(id: string): void {
		document.querySelector<HTMLDialogElement>(`dialog[data-dialog="${CSS.escape(id)}"]`)?.remove();
	}

	dialogsStale(): void {
		for (const d of document.querySelectorAll("dialog[data-dialog]")) d.remove();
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
		if (key === "assistants") this.toolStatus = text;
		this.drawStatus();
	}

	// gone: the chat was deleted elsewhere, or its stream was refused
	// because it does not exist. The view goes on as a new chat.
	gone(message = CHAT_DELETED): void {
		if (this.clearing) return; // /clear did it and says so itself
		toast(message);
		this.toDraft();
	}

	// --- a temporary chat ---

	// draftKey: where the composer keeps unsent text across a reload. A
	// temporary chat's is kept nowhere: nothing of it is to outlive the page.
	private draftKey(): string | null {
		if (this.temporary || isTemporary(this.chatID)) return null;
		return `draft:${this.chatID ?? `new:${this.bot.id}`}`;
	}

	// setTemporary: this chat is a temporary one. The line under the
	// head says so for as long as it is open, and the head is drawn
	// with a dashed border (the class). A chat that turns out to be
	// temporary only with its stream's opening (a reload, another
	// device's address) may have had a few keys stored meanwhile: gone.
	private setTemporary(expires: string): void {
		this.temporary = true;
		this.endsAt = expires;
		this.el.classList.add("temporary");
		if (this.chatID) localStorage.removeItem(`draft:${this.chatID}`);
		if (!this.tempEl.firstChild) {
			// The icon inside the text: on a narrow screen it wraps with it.
			add(this.tempEl, h("span", { class: "temp-text" }, icon("temp"), h("b", {}, TEMP_CHAT), ` · ${TEMP_LINE}`), this.expiresEl,
				h("button", { class: "link temp-end", type: "button", onclick: () => void this.endNow() }, TEMP_END_NOW));
		}
		this.tempEl.classList.toggle("hidden", this.over);
		this.drawKind();
		this.drawExpiry();
	}

	// leaveTemporary: the view goes on as an ordinary draft.
	private leaveTemporary(): void {
		this.temporary = this.over = false;
		this.endsAt = "";
		this.el.classList.remove("temporary");
		this.drawKind();
		this.tempEl.classList.add("hidden");
		this.endedEl.classList.add("hidden");
		this.composer.el.classList.remove("hidden");
		this.modelSelect.disabled = this.thinkingSelect.disabled = false;
	}

	// expires (StreamEvents): the moment the chat ends has moved.
	expires(when: string): void {
		if (this.chatID) noteTemporary({ id: this.chatID, expires: when });
		this.endsAt = when;
		this.drawExpiry();
	}

	// drawExpiry writes how long the chat still has, every second with
	// the status line. Nothing while the bot answers: the chat does not
	// end then, and the moment moves when the answer is complete.
	private drawExpiry(): void {
		if (!this.temporary || this.over) return;
		const text = this.running ? "" : tempExpires(this.endsAt, Date.now());
		if (this.expiresEl.textContent !== text) this.expiresEl.textContent = text;
	}

	// endNow is the button of the line: the chat is removed from the
	// server at once, after a question, because nothing brings it back.
	private async endNow(): Promise<void> {
		const chat = this.chatID;
		if (!chat || !(await confirmDialog(TEMP_END_TITLE, TEMP_END_TEXT, TEMP_END_NOW))) return;
		if (this.destroyed || this.chatID !== chat || this.over) return; // it ended or was left meanwhile
		try {
			await api.deleteChat(this.bot.id, chat);
		} catch (err) {
			return this.failed(err);
		}
		this.ended(TEMP_ENDED); // unless the stream's notice was quicker
	}

	// clearTemporary is /clear in a temporary chat: it is ended, and a
	// new temporary chat opens. Nothing can be restored, so no undo is
	// offered. If no new one can be made, the server's reason is shown
	// (by the host) and this view shows the end of the old one.
	private async clearTemporary(chat: string): Promise<void> {
		this.clearing = true; // the "closed" notice of this delete is ours
		try {
			await api.deleteChat(this.bot.id, chat);
		} catch (err) {
			// 404: it had ended already, which is what was asked for.
			if (!(err instanceof ApiError && err.gone)) {
				this.clearing = false;
				return toast((err as Error).message);
			}
		}
		if (await this.host.newTemporary(this.bot.id)) return; // the new chat's view takes over
		this.clearing = false;
		if (!this.destroyed) this.ended(TEMP_ENDED);
	}

	// lost: was this failure the end of the temporary chat? Any 404 of
	// the server on one is (it expired, was ended on another device, or
	// the server restarted); the view then shows the end and says true.
	private lost(err: unknown): boolean {
		if (!(err instanceof ApiError) || !err.gone) return false;
		// Of a chat not known to be temporary only the server's code says
		// that it was one.
		if (!this.temporary && !isEndedError(err)) return false;
		this.ended(err.message);
		return true;
	}

	// failed shows why a request was refused, in the server's words (a
	// 409 "temporary" sentence as it is), or the end of a temporary chat.
	private failed(err: unknown): void {
		if (!this.lost(err)) toast((err as Error).message);
	}

	// ended (StreamEvents, and every 404): the temporary chat is over.
	// The server's sentence is shown where the composer was, with the
	// ways on; what was said stays readable, and nothing reconnects.
	ended(message: string): void {
		if (this.clearing || this.over || this.destroyed) return; // /clear says so itself
		// Not known to be temporary until now (a reload on the address of
		// one that is over): it is marked as one, without its live banner.
		if (!this.temporary) this.setTemporary("");
		this.over = true;
		this.stream?.close(); // kept: its transcript is what stays on screen
		this.dock.reset(); // the end of the chat was the browser's "no"
		this.connected = false;
		this.runState(false);
		this.phase("");
		speaker.stop();
		this.banner.classList.add("hidden");
		this.tempEl.classList.add("hidden");
		this.composer.el.classList.add("hidden");
		this.modelSelect.disabled = this.thinkingSelect.disabled = true;
		clear(this.endedEl);
		add(this.endedEl, h("p", { class: "temp-ended-text" }, message || TEMP_ENDED), h("div", { class: "row" },
			h("button", { class: "primary temp-again", type: "button", onclick: () => void this.host.newTemporary(this.bot.id) }, NEW_TEMP_CHAT),
			h("button", { class: "temp-back", type: "button", onclick: () => this.back() }, TEMP_BACK)));
		this.endedEl.classList.remove("hidden");
		void countTemporary(); // one fewer is open: the menu's entry follows
		this.changed(); // the messages lose what can no longer be done with them
	}

	// back is "Back to chats" after the end: the view becomes a new,
	// ordinary draft of the bot, and on a phone the list of chats shows.
	private back(): void {
		this.toDraft();
		this.host.showSidebar();
	}

	// settled: the answer is complete. It is read if the page is in
	// view; the lists are asked for after the mark, so that the chat
	// does not show up as unread for one round.
	settled(): void {
		void this.seen().finally(() => this.host.refreshLists());
	}

	// --- drawing ---

	private draw(): void {
		const t = this.stream?.transcript;
		this.drawContext();
		const items = t ? [...this.carried, ...t.items] : this.carried;
		if (items.length === 0) {
			if (!this.list.querySelector(".welcome")) {
				for (const d of this.drawn.values()) dropItem(d.el);
				clear(this.list);
				this.drawn.clear();
				this.list.appendChild(this.welcome());
			}
			return;
		}
		this.list.querySelector(".welcome")?.remove();
		this.list.querySelector(".stub")?.remove();
		this.place(items);
		this.editing.mark();
		this.readAloud(t);
		this.stub(t?.unanswered());
		if (this.showWanted()) return;
		if (this.follow && !this.touching) this.pin();
		else if (this.running && !this.follow) this.pill.classList.remove("hidden");
	}

	// readAloud feeds the answer in flight to the reader, and tells it
	// when that answer is complete. The reader itself decides whether
	// anything is said (the setting, a gesture, a stop by the user).
	private readAloud(t: Transcript | undefined): void {
		const last = t?.items.filter((i) => i.role === "assistant").pop();
		if (last?.live) {
			this.reading = last;
			this.reader.feed(last.key, answerText(last), false);
		} else if (this.reading) {
			this.reader.feed(this.reading.key, answerText(this.reading), true);
			this.reading = null;
		}
	}

	// pin puts the list at its end and remembers where that was, so that
	// scrolled can tell the person's scrolling from the list's own.
	private pin(): void {
		this.list.scrollTop = this.list.scrollHeight;
		this.pinnedTop = this.list.scrollTop;
	}

	// place puts the items' elements into the list, drawing those that
	// are new or changed. Items are placed by position: the element that
	// should be at index n is put there unless it already is.
	private place(items: Item[]): void {
		const keep = new Set<string>();
		// What a message offers depends, in a temporary chat, on more
		// than the message: whether it is the last question (ask again),
		// and whether the chat has ended. Both are part of what is drawn.
		const last = this.temporary && !this.over ? this.lastQuestion() : undefined;
		const mark = this.temporary ? (this.over ? "|over" : "|temp") : "";
		items.forEach((item, n) => {
			keep.add(item.key);
			const sig = signature(item) + mark + (item === last ? "|last" : "");
			let d = this.drawn.get(item.key);
			if (!d || d.sig !== sig) {
				// safeItem: one item that cannot be drawn must not stop
				// the ones after it from being placed.
				const el = safeItem(item, this.bot, this);
				keepOpen(d?.el, el);
				carryNodes(d?.el, el);
				if (d) dropItem(d.el);
				d?.el.remove();
				d = { sig, el };
				this.drawn.set(item.key, d);
			}
			const at = this.list.children[n] ?? null;
			if (at !== d.el) this.list.insertBefore(d.el, at);
		});
		for (const [key, d] of this.drawn) if (!keep.has(key)) { dropItem(d.el); d.el.remove(); this.drawn.delete(key); }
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
		const known = (name: string) => this.commands.some((c) => c.name === name);
		for (const s of STARTERS) {
			if (s.needs && !(this.host.api >= 3 && this.bot.web && known(s.needs))) continue;
			chips.appendChild(h("button", { class: "chip", type: "button", onclick: () => {
				this.composer.insert(s.text);
				if (s.photo) this.composer.camera();
			} }, s.label));
		}
		return h("div", { class: "welcome" }, avatar(this.bot, "big"), h("h1", {}, greeting(this.bot.name, this.bot.role)),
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
		// A tool that says what it is doing knows better than its name does.
		if (this.toolStatus) text = this.toolStatus;
		if (!text) return; // text is streaming: the cursor says enough
		add(this.statusEl, h("span", { class: "spinner" }), text, secs >= 3 ? h("span", { class: "muted" }, `${Math.floor(secs / 60)}:${String(secs % 60).padStart(2, "0")}`) : null);
		if (secs >= 30 && this.currentModel()?.simulated) {
			add(this.statusEl, h("span", { class: "hint" }, SIM_HINT));
		}
	}

	// scrolled decides whether the list follows the answer. Any move up
	// by the person stops it at once, however small: an answer that is
	// being written pins the list many times a second, and waiting for a
	// distance from the end (as this did) pulled the text away from
	// under a slow finger or a single wheel step. Following starts again
	// at the end of the list, or with the pill.
	private scrolled(): void {
		const top = this.list.scrollTop;
		const gap = this.list.scrollHeight - top - this.list.clientHeight;
		if (gap < 8) this.follow = true;
		else if (top < this.pinnedTop - 1) this.follow = false;
		this.pinnedTop = top;
		if (this.follow) this.pill.classList.add("hidden");
		else if (this.running) this.pill.classList.remove("hidden");
	}

	private toBottom(): void {
		this.follow = true;
		this.pill.classList.add("hidden");
		this.pin();
	}

	// --- for the page's keyboard shortcuts (main.ts) ---

	// stop is Esc and the Stop button: the answer ends, and so does
	// what is being read aloud.
	stop(): void {
		speaker.stop();
		this.stream?.abort();
	}

	// escape is Esc outside the message box: it ends an edit first, like
	// Esc in the box.
	escape(): void {
		if (!this.editing.end()) this.stop();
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

