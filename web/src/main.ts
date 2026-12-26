// The app shell: login, the sidebar with bots and chats, and the
// router that puts a chat or a page into the main pane.

import { budgetLevel, budgetShare, budgetText } from "./budget.js";
import { api, ApiError, setUnauthorizedHandler, type Bot, type ChatInfo, type Info, type Model, type SearchHit } from "./api.js";
import { ChatView, type Handover } from "./chatview.js";
import { aboutDialog, helpDialog, pickBot, pickKeys, usageDialog } from "./appdialogs.js";
import { showSyncWarning } from "./timeline.js";
import { backendButton, showServers } from "./backend.js";
import { find, findBot, menuGroups, parseCommand, unavailable, type Server } from "./commands.js";
import { add, clear, h, icon, iconButton, relativeTime, toast } from "./dom.js";
import { mainMenu } from "./menu.js";
import { setEditorKeys } from "./modalbind.js";
import { botEditor, filesPage, libraryPage, memoryPage, sharesPage } from "./pages.js";
import { vaultPage } from "./vaultpage.js";
import { follow, oneAtATime } from "./changes.js";
import { groupChanged, groupChatPage } from "./groupchat.js";
import { botWaiting, isWaiting, noteWaiting, pollWaiting } from "./waiting.js";
import { WAITING_MARK } from "./confirm.js";
import { NO_BROWSER } from "./commands.js";
import { schedulesPage } from "./schedpage.js";
import { isLimitError, isTemporary, noteTemporary, onOpenTemporary, openOf, type OpenTemp, tempOffReason } from "./temp.js";
import { countTemporary, tempListDialog } from "./templist.js";
import { tasksHash } from "./schedules.js";
import { KIND_SAVED, SCHEDULED_MARK, TEMP_CHAT, TEMP_LEFT, TEMP_OFF, TEMP_SECTION, tempRowEnds } from "./texts.js";
import { avatar } from "./render.js";
import { initSidebar, initTheme, saveSetting, showSidebarHere, sidebarHidden, syncSettings, themeCommand, toggleSidebar } from "./settings.js";
import { isTextBox, shortcutOf, type Action } from "./shortcuts.js";
import { canSpeak, initSpeech, speaker, speechDialog, speechPrefs } from "./speak.js";
import { setUnread, unreadCount } from "./unread.js";
import { chatToContinue, fileRoutes, latest, recentBotFirst } from "./util.js";

const app = document.querySelector<HTMLElement>("#app")!;
const sidebar = h("aside", { class: "sidebar", id: "sidebar" });
const main = h("main", { class: "main" });

const state = {
	bots: [] as Bot[],
	chats: [] as ChatInfo[],
	models: [] as Model[],
	info: null as Info | null,
	bot: "" as string, // the bot in view
	chat: "" as string,
	query: "",
	view: null as ChatView | null,
	// A search hit that was clicked: the chat to open and the entry to
	// show in it, taken up when that chat's view exists (chatRoute).
	reveal: null as { chat: string; entry: string } | null,
	// The message a branch starts with, for the view of the chat that
	// was just forked off (chatRoute).
	handover: null as { chat: string; hand: Handover } | null,
	// The saved chat that was open last, per bot: where the switch in a
	// temporary chat's head goes back to.
	saved: new Map<string, string>(),
	// What was typed on a new chat's page, for the temporary chat that
	// is to have it instead (chatRoute).
	carry: null as { chat: string; text: string } | null,
};

const host = {
	get models() { return state.models; },
	// A server from before the field is level 1: nothing of level 2 is offered.
	get api() { return state.info?.api ?? 1; },
	get shares() { return state.info?.shares === true; },
	get htmlExport() { return state.info?.html_export === true; },
	get resetsAt() { return state.info?.resets_at ?? ""; },
	// Level 3: the server can make pictures (an image model and its key).
	get images() { return state.info?.images?.enabled === true; },
	get bots() { return state.bots; },
	get chats() { return state.chats; },
	openBranch(bot: string, chat: string, hand: Handover): void {
		state.handover = { chat, hand };
		location.hash = `#/b/${bot}/c/${chat}`;
	},
	navigate(hash: string, replace = false): void {
		if (replace) history.replaceState(null, "", hash);
		else location.hash = hash;
		if (replace) noteRoute();
	},
	// command runs one of the page's slash commands (commands.ts);
	// false: it is not the page's, or it is the bot's with this argument.
	command: (name: string, arg: string) => runCommand(name, arg),
	get server(): Server { return { api: host.api, shares: host.shares, temporaryOff: host.api >= 4 ? host.temporaryOff : "", browserOff: host.browser ? "" : host.browserOff, vault: host.vault, group: state.info?.group_chat === true, branches: host.branchTree }; },
	get branchTree() { return state.info?.branch_tree === true; },
	// Level 6: the server has a headless browser (browserOff: its own
	// sentence while it has none) and keeps saved logins.
	get browser() { return state.info?.browser === true; },
	get browserOff() { return state.info?.browser ? "" : state.info?.browser_reason || NO_BROWSER; },
	get vault() { return state.info?.vault === true; },
	// waiting: the chat's view says that its bot asks the person
	// something (until then; 0: no longer). The sidebar marks the chat.
	waiting(chat: string, until: number): void {
		if (noteWaiting(state.bot, chat, until)) redrawSidebar();
	},
	newTemporary: (bot: string) => newTemporary(bot),
	toTemporary: (bot: string, text: string) => void toTemporary(bot, text),
	toSaved: (bot: string) => toSaved(bot),
	get temporaryOff() { return tempOffReason(state.info, TEMP_OFF); },
	temporaryChats: () => tempListDialog(host),
	refreshLists: () => void refresh(),
	showSidebar: () => app.classList.remove("show-main"),
};

// --- login ---

function showLogin(message = ""): void {
	showSyncWarning(0, false);
	if (document.querySelector(".login")) return;
	const password = h("input", { type: "password", name: "password", autocomplete: "current-password", placeholder: "Password", required: true, "aria-label": "Password" });
	const error = h("div", { class: "error", role: "alert" }, message);
	const form = h("form", {},
		h("img", { src: "logo.svg", alt: "" }), h("h1", {}, "assistants"),
		// A user name field, hidden: it makes password managers offer to
		// store the password.
		h("input", { type: "text", name: "username", autocomplete: "username", value: "assistants", class: "hidden", tabindex: -1, "aria-hidden": "true" }),
		password, h("button", { class: "primary", type: "submit" }, "Sign in"), error, backendButton());
	form.addEventListener("submit", async (e) => {
		e.preventDefault();
		try {
			await api.login(password.value.trim());
			overlay.remove();
			await start();
		} catch (err) {
			// The server's own words: it knows whether the password was
			// wrong or too many wrong ones came before it.
			error.textContent = (err as Error).message;
		}
	});
	const overlay = h("div", { class: "login" }, form);
	document.body.appendChild(overlay);
	password.focus();
}

// --- sidebar ---

// The sidebar holds what is used all the time: the bots, the chats of
// the bot in view with their search, and "New chat". Everything else
// is behind the menu button beside the name (menu.ts), grouped, and
// each entry there names the slash command that does the same.
function drawSidebar(): void {
	clear(sidebar);
	const scroll = h("div", { class: "side-scroll" });
	add(scroll, h("div", { class: "side-title" }, "Bots"));
	if (state.info?.group_chat) scroll.append(h("button", { class: "bot-row", type: "button",
		onclick: () => host.navigate("#/group-chat") }, h("span", { class: "name" }, "Group chat")));
	if (!state.bots.length) scroll.appendChild(h("div", { class: "muted", style: "padding:.5rem" }, state.info?.ready === false ? "Setting up your first assistant…" : "No bots yet. The menu above has \"Create new bot\"."));
	const sorted = [...state.bots].sort(recentBotFirst);
	for (const bot of sorted) scroll.appendChild(botRow(bot));
	const bot = state.bots.find((b) => b.id === state.bot);
	if (bot) drawChats(scroll, bot);
	const menu = mainMenu(() => menuGroups(host.server, !!state.bot), (line) => void runLine(line));
	add(sidebar, h("div", { class: "brand" }, h("img", { src: "logo.svg", alt: "" }), h("span", { class: "grow" }, "assistants"), iconButton("globe", "Switch server", () => showServers(true)), menu), scroll, footer());
}

function botRow(bot: Bot): HTMLElement {
	const answering = (bot.running ?? 0) > 0;
	const snippet = botWaiting(bot.id, Date.now()) ? waitingMark() : answering ? h("div", { class: "snippet answering" }, "Answering") :
		h("div", { class: "snippet" }, bot.last_preview ? `${bot.last_role === "user" ? "You: " : ""}${bot.last_preview}` : "No chats yet");
	const unread = bot.unread ?? 0;
	return h("button", { class: `bot-row ${bot.id === state.bot ? "current" : ""} ${unread > 0 ? "unread" : ""}`, type: "button", onclick: () => host.navigate(`#/b/${bot.id}`) },
		avatar(bot), h("div", { class: "grow" }, h("div", { class: "name" }, bot.name), bot.role ? h("div", { class: "role" }, bot.role) : null, snippet),
		h("span", { class: "row-time" }, bot.last_active ? relativeTime(bot.last_active) : "", unreadDot(unread)));
}

// waitingMark stands where "Answering" would: the bot's browser asked
// something in that chat and nothing goes on until the person answers.
function waitingMark(): HTMLElement {
	return h("div", { class: "snippet waiting-mark" }, WAITING_MARK.charAt(0).toUpperCase() + WAITING_MARK.slice(1));
}

// unreadDot marks a row with answers nobody has read: of a bot, how
// many of its chats; of a chat, that it is one.
function unreadDot(n: number): HTMLElement | null {
	if (n <= 0) return null;
	const label = n === 1 ? "Unread answer" : `${n} chats with unread answers`;
	return h("span", { class: "unread-dot", role: "img", "aria-label": label, title: label });
}

function drawChats(scroll: HTMLElement, bot: Bot): void {
	add(scroll, h("div", { class: "side-title" }, `Chats with ${bot.name}`, h("span", { class: "side-actions" },
		iconButton("plus", "New chat", () => host.navigate(`#/b/${bot.id}/new`)))));
	drawTemporary(scroll, bot);
	const search = h("input", { type: "search", placeholder: "Search these chats", "aria-label": "Search these chats", value: state.query });
	const results = h("div", {});
	let timer = 0;
	search.addEventListener("input", () => {
		clearTimeout(timer);
		state.query = search.value;
		timer = window.setTimeout(() => void drawResults(results, bot), 300);
	});
	add(scroll, h("div", { style: "padding:0 .25rem .4rem" }, search), results);
	void drawResults(results, bot);
}

// drawTemporary lists the bot's open temporary chats, apart from the
// saved ones and marked as what they are. They are in no list of the
// server's chats, so without this one that was left could only be found
// through a menu.
function drawTemporary(scroll: HTMLElement, bot: Bot): void {
	const chats = host.api >= 4 ? openOf(bot.id, Date.now()) : [];
	if (!chats.length) return;
	add(scroll, h("div", { class: "side-section temp-section" }, TEMP_SECTION), ...chats.map((c) => tempChatRow(bot, c)),
		h("div", { class: "side-section" }, KIND_SAVED));
}

function tempChatRow(bot: Bot, chat: OpenTemp): HTMLElement {
	const open = () => { noteTemporary(chat); openTemp(bot.id, chat.id); };
	const at = new Date(chat.created).toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
	return h("button", { class: `chat-row temp-chat-row ${chat.id === state.chat ? "current" : ""}`.trim(), type: "button", "data-chat": chat.id, onclick: open },
		icon("temp"), h("div", { class: "grow" }, h("div", { class: "name" }, chat.name && chat.name !== TEMP_CHAT ? chat.name : `Started at ${at}`),
			h("div", { class: "snippet" }, tempRowEnds(chat, Date.now()))));
}

let makingTemporary = false; // one at a time: a second click makes no second chat

// newTemporary makes a temporary chat on the server and opens it.
// Unlike an ordinary new chat it is no draft of this page: its id is
// needed for the uploads, and its time runs from now. The id is kept
// in memory (temp.ts) and in the address, nowhere else. While the info
// says the server makes none, its reason is shown and nothing is asked
// (the info is read again, in case that has changed). A refusal is
// shown in the server's words; when too many are open (429
// temporary_limit), in the list of them, where they can be ended.
// false when none was made.
async function newTemporary(botID: string, text = ""): Promise<boolean> {
	if (makingTemporary) return false;
	if (host.temporaryOff) {
		toast(host.temporaryOff);
		void refresh();
		return false;
	}
	makingTemporary = true;
	try {
		const chat = await api.createTemporary(botID);
		noteTemporary(chat);
		openTemp(botID, chat.id, text);
		void countTemporary();
		return true;
	} catch (err) {
		if (isLimitError(err as ApiError)) tempListDialog(host, (err as Error).message);
		else toast((err as Error).message);
		void refresh(); // the info may say by now that none can be made
		return false;
	} finally {
		makingTemporary = false;
	}
}

// openTemp opens a temporary chat, with text for its message box.
function openTemp(botID: string, chat: string, text = ""): void {
	if (text) {
		state.carry = { chat, text };
		localStorage.removeItem(`draft:new:${botID}`); // it is to be kept nowhere now
	}
	host.navigate(`#/b/${botID}/c/${chat}`);
}

// toTemporary is "Temporary" in a saved chat's head: the bot's open
// temporary chat, the newest, or a new one. The server is asked which
// are open: one may have ended, or been opened on another device.
async function toTemporary(botID: string, text: string): Promise<void> {
	await countTemporary();
	const open = openOf(botID, Date.now())[0];
	if (!open) return void await newTemporary(botID, text);
	noteTemporary(open);
	openTemp(botID, open.id, text);
}

// toSaved is "Saved" in a temporary chat's head, and /saved: the saved
// chat that was open before, or a new one. The temporary chat is not
// ended by leaving it, and that is said.
function toSaved(botID: string): void {
	const left = isTemporary(state.chat) && openOf(botID, Date.now()).some((c) => c.id === state.chat);
	const chat = state.saved.get(botID);
	const there = chat && !isTemporary(chat) && state.chats.some((c) => c.id === chat);
	host.navigate(there ? `#/b/${botID}/c/${chat}` : `#/b/${botID}/new`);
	if (left) toast(TEMP_LEFT);
}

// One search is asked per pause in typing, and the answers may come
// back in another order: only the newest question's answer is drawn.
const searches = latest();

async function drawResults(box: HTMLElement, bot: Bot): Promise<void> {
	const newest = searches.take();
	const q = state.query.trim();
	if (!q) {
		clear(box);
		if (!state.chats.length) box.appendChild(h("div", { class: "muted small", style: "padding:.5rem" }, "No chats yet. Say hello."));
		for (const chat of state.chats) box.appendChild(chatRow(bot, chat));
		return;
	}
	const hits = await api.search(bot.id, q).catch(() => []);
	if (!newest()) return; // a later query (or the cleared box) has drawn or will
	clear(box);
	if (!hits.length) box.appendChild(h("div", { class: "muted small", style: "padding:.5rem" }, "Nothing found."));
	for (const hit of hits) {
		box.appendChild(h("button", { class: "chat-row", type: "button", onclick: () => openHit(bot, hit) },
			h("div", { class: "grow" }, h("div", { class: "name" }, hit.chat_name || "Chat"), h("div", { class: "snippet" }, hit.snippet))));
	}
}

// openHit opens the chat of a search hit at the message that matched.
// The message is known by its entry id; the view scrolls to it when the
// history is drawn (ChatView.reveal).
function openHit(bot: Bot, hit: SearchHit): void {
	if (state.view && state.view.chatID === hit.chat_id) {
		state.view.reveal(hit.entry_id);
		app.classList.add("show-main"); // on a phone: from the list to the chat
		return;
	}
	state.reveal = { chat: hit.chat_id, entry: hit.entry_id };
	host.navigate(`#/b/${bot.id}/c/${hit.chat_id}`);
}

function chatRow(bot: Bot, chat: ChatInfo): HTMLElement {
	const open = () => host.navigate(`#/b/${bot.id}/c/${chat.id}`);
	const snippet = isWaiting(chat.id, Date.now()) ? waitingMark() : chat.running ? h("div", { class: "snippet answering" }, "Answering") : h("div", { class: "snippet" }, chat.last_preview ?? chat.preview ?? "");
	const actions = h("span", { class: "actions" },
		iconButton("edit", "Rename", (e) => { e.stopPropagation(); void renameChat(bot, chat); }),
		iconButton("trash", "Delete", (e) => { e.stopPropagation(); void deleteChat(bot, chat); }));
	const row = h("div", { class: `chat-row ${chat.id === state.chat ? "current" : ""} ${chat.unread ? "unread" : ""}`, role: "button", tabindex: 0, onclick: open },
		h("div", { class: "grow" }, h("div", { class: "name" }, scheduledMark(chat), chat.name || "New chat"), snippet),
		h("span", { class: "row-time" }, relativeTime(chat.modified), unreadDot(chat.unread ? 1 : 0)), actions);
	row.addEventListener("keydown", (e) => { if (e.key === "Enter" && e.target === row) open(); });
	return row;
}

// scheduledMark is the small clock before the name of a chat that a
// scheduled task's run made.
function scheduledMark(chat: ChatInfo): HTMLElement | null {
	if (!chat.scheduled_by || host.api < 3) return null;
	return h("span", { class: "scheduled-mark", title: SCHEDULED_MARK }, icon("clock", SCHEDULED_MARK));
}

async function renameChat(bot: Bot, chat: ChatInfo): Promise<void> {
	const name = prompt("Name of this chat", chat.name)?.trim();
	if (!name || name === chat.name) return;
	await api.renameChat(bot.id, chat.id, name).then(() => refresh(), (e: Error) => toast(e.message));
}

// deleteChat removes at once and offers to take it back: no question
// before, an undo after.
async function deleteChat(bot: Bot, chat: ChatInfo): Promise<void> {
	try {
		await api.deleteChat(bot.id, chat.id);
	} catch (err) {
		toast((err as Error).message);
		return;
	}
	if (state.chat === chat.id) host.navigate(`#/b/${bot.id}/new`, true);
	await refresh();
	toast(`Deleted "${chat.name || "chat"}"`, { label: "Undo", run: () => void api.restoreChat(bot.id, chat.id).then(() => refresh(), (e: Error) => toast(e.message)) }, 7000);
}

// footer is the day's usage and nothing else: it is watched, not
// operated. The settings that used to live here are in the menu.
function footer(): HTMLElement {
	const foot = h("div", { class: "side-foot" });
	if (state.info) budgetLine(foot, state.info);
	return foot;
}

// budgetLine: today's requests and tokens (and money, where the server
// reports it) against the day's caps, in
// amber from 80 % of either, as the Android app shows them; under it
// the meter of the fuller cap, when there is a cap. A budget that is
// used up says when it comes back, with the figures as the tooltip.
function budgetLine(foot: HTMLElement, info: Info): void {
	const level = budgetLevel(info);
	const text = budgetText(info);
	const resets = new Date(info.resets_at).toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
	foot.appendChild(h("div", { class: `budget ${level}`.trim(), title: text }, level === "full" ? `Today's budget is used up. It resets at ${resets}.` : text));
	if (info.limits.requests <= 0 && info.limits.tokens <= 0 && (info.limits.cost_usd ?? 0) <= 0) return;
	const meter = h("div", { class: `meter ${level}`.trim() }, h("div", {}));
	(meter.firstChild as HTMLElement).style.width = `${Math.min(100, budgetShare(info) * 100)}%`;
	foot.appendChild(meter);
}

// --- commands ---

// runLine runs a command line as the menu has them ("tasks all").
function runLine(line: string): void {
	const cmd = parseCommand(`/${line}`);
	if (cmd) runCommand(cmd.spec.name, cmd.arg);
}

// needBot says that a command is about a bot when none is in view.
function needBot(): string {
	if (!state.bot) toast("Open a bot first.");
	return state.bot;
}

// runCommand does what a slash command of the page says (commands.ts
// has the list; the menu's entries come here too). true: it was the
// page's. false: the bot's, as /model and /effort are with an argument
// (the server sets them). A command the server cannot serve says why.
function runCommand(name: string, arg: string): boolean {
	const spec = find(name);
	if (!spec) return false;
	const off = unavailable(spec, host.server);
	if (off) {
		toast(off);
		return true;
	}
	if (spec.group === "chat" && spec.name !== "search" && spec.name !== "rename" && spec.name !== "temp" && spec.name !== "saved") {
		if (state.view) return state.view.command(spec.name, arg);
		if (spec.name === "new" && needBot()) host.navigate(`#/b/${state.bot}/new`);
		else if (spec.name !== "new") toast("Open a chat first.");
		return true;
	}
	(BOT_COMMANDS[spec.name] ?? APP_COMMANDS[spec.name])?.(arg);
	return true;
}

// The commands about the bot in view and its chats.
const BOT_COMMANDS: Record<string, (arg: string) => void> = {
	temp: () => { if (needBot()) void newTemporary(state.bot); },
	saved: () => {
		if (!needBot()) return;
		if (state.chat && !isTemporary(state.chat)) toast("This chat is saved already.");
		else if (state.chat) toSaved(state.bot);
	},
	rename: (arg) => void renameCurrent(arg),
	search: (arg) => focusSearch(arg),
	settings: () => { if (needBot()) host.navigate(`#/b/${state.bot}/edit`); },
	mem: () => { if (needBot()) host.navigate(`#/b/${state.bot}/memory`); },
	tasks: (arg) => host.navigate(tasksHash(state.bot || undefined, arg.toLowerCase() === "all" || !state.bot)),
	files: () => { if (needBot()) host.navigate(fileRoutes(state.bot, state.chat).list); },
	browser: (arg) => void browserCommand(arg),
	bot: (arg) => void switchBot(arg),
	newbot: (arg) => host.navigate(arg ? `#/new-bot/${encodeURIComponent(arg)}` : "#/new-bot"),
};

// The commands about all bots and about the page itself.
const APP_COMMANDS: Record<string, (arg: string) => void> = {
	group: () => host.navigate("#/group-chat"),
	skills: () => host.navigate("#/library"),
	prompts: () => host.navigate("#/library"),
	shares: () => host.navigate("#/shares"),
	vault: () => host.navigate("#/vault"),
	temps: () => tempListDialog(host),
	usage: () => { if (state.info) usageDialog(state.info); },
	keys: (arg) => void chooseKeys(arg),
	theme: (arg) => void themeCommand(arg),
	speak: (arg) => speakCommand(arg),
	sidebar: () => (matchMedia("(min-width: 761px)").matches ? toggleSidebar() : host.showSidebar()),
	shortcuts: () => showHelp("", true),
	logout: () => void api.logout().then(() => location.reload()),
	about: () => aboutDialog(state.info),
	help: (arg) => showHelp(arg),
};

// showHelp opens the help; a command chosen there goes into the message box.
function showHelp(word: string, keysFirst = false): void {
	void helpDialog(word, host.server, state.view?.botCommands() ?? [], keysFirst).then((line) => { if (line) state.view?.fillComposer(line); });
}

// browserCommand is /browser: the browser part of the bot's settings,
// or with on or off the switch itself, set at once.
async function browserCommand(arg: string): Promise<void> {
	const bot = state.bots.find((b) => b.id === needBot());
	if (!bot) return;
	const word = arg.toLowerCase();
	if (word !== "on" && word !== "off") return host.navigate(`#/b/${bot.id}/edit/browser`);
	try {
		await api.patchBot(bot.id, { browser: word === "on" });
		toast(word === "on" ? `${bot.name} may use the browser from your next message. Sending still needs your yes.` : `${bot.name} no longer uses the browser, from your next message.`);
		void refresh();
	} catch (err) { toast((err as Error).message); }
}

// renameCurrent is /rename: with a name at once, without one it asks.
async function renameCurrent(arg: string): Promise<void> {
	const bot = state.bots.find((b) => b.id === state.bot);
	const chat = state.chats.find((c) => c.id === state.chat);
	if (!bot || !chat) return toast("There is no saved chat to rename yet.");
	if (!arg) return renameChat(bot, chat);
	await api.renameChat(bot.id, chat.id, arg).then(() => refresh(), (e: Error) => toast(e.message));
}

// switchBot is /bot: the bot whose name or role was given (or starts
// so), else the list of them.
async function switchBot(arg: string): Promise<void> {
	const want = arg.toLowerCase();
	const named = want ? findBot(state.bots, want) : undefined;
	if (want && !named) toast(`No bot is called "${arg}".`);
	const id = named?.id ?? await pickBot(state.bots, state.bot);
	if (id) host.navigate(`#/b/${id}`);
}

// chooseKeys is /keys: the editor keys by name, or the list. They are
// kept on the server, for every browser and client.
async function chooseKeys(arg: string): Promise<void> {
	const keys = await pickKeys(arg);
	if (!keys) return;
	setEditorKeys(keys);
	saveSetting({ editor_keys: keys }, "The editor keys");
	toast(`Editor keys: ${keys}`);
}

// speakCommand is /speak: on or off for every new answer; without a
// word, the dialog with the switch, the voice and the speed.
function speakCommand(arg: string): void {
	if (!canSpeak()) return toast("This browser cannot read aloud.");
	const word = arg.toLowerCase();
	if (word !== "on" && word !== "off") return speechDialog();
	speechPrefs.on = word === "on";
	if (!speechPrefs.on) speaker.stop();
	toast(speechPrefs.on ? "Answers are read aloud." : "Answers are not read aloud.");
}

// --- data ---

let countedTemporary = false;
onOpenTemporary(() => redrawSidebar());

async function refresh(): Promise<void> {
	try {
		[state.bots, state.info] = await Promise.all([api.bots(), api.info()]);
		showSyncWarning(state.info.sync_conflicts ?? 0, !!state.info.sync_peer);
		const bot = state.bot;
		const chats = bot && state.bots.some((b) => b.id === bot) ? await api.chats(bot) : [];
		// Another bot was opened meanwhile: its own round lists its chats.
		if (state.bot !== bot) return;
		state.chats = chats;
	} catch {
		return; // offline or signed out: the next round tries again
	}
	countUnread();
	// The list can discover an approval that the live stream missed.
	if (host.api >= 6 && host.browser) void pollWaiting(state.bots, state.chats, state.bot, state.view?.chatID ?? "").then((changed) => {
		if (changed) redrawSidebar();
		const view = state.view;
		if (view?.chatID && isWaiting(view.chatID, Date.now())) view.recoverApproval();
	});
	if (!countedTemporary && host.api >= 4) {
		// Once, when the page has loaded: a temporary chat left open by a
		// page that died is offered in the chat menu. Not with every
		// round of this refresh: see countTemporary.
		countedTemporary = true;
		void countTemporary();
	}
	redrawSidebar();
}

// redrawSidebar draws the sidebar again with what was just learned,
// unless the person is in the middle of something there: typing in the
// search box, or with the main menu open (a redraw builds the sidebar
// anew and would take the menu away from under the pointer). The next
// round draws it.
function redrawSidebar(): void {
	const at = document.activeElement as HTMLElement | null;
	if (at?.closest(".sidebar") && ["INPUT", "SELECT"].includes(at.tagName)) return;
	if (sidebar.querySelector(".main-menu")) return;
	drawSidebar();
}

// countUnread writes the number of chats with an unread answer into
// the tab's title. The chat that is open in a visible page is not
// counted: it is being read.
function countUnread(): void {
	setUnread(unreadCount(state.bots, state.chats, state.view?.chatID ?? "", document.visibilityState === "visible"));
}

// --- routing ---

function setMain(el: HTMLElement): void {
	state.view?.destroy();
	state.view = null;
	clear(main);
	main.appendChild(el);
}

// noteRoute records the bot and chat of the address without rebuilding
// the view: used when a draft became a chat under the user's hands.
function noteRoute(): void {
	const m = /^#\/b\/([^/]+)(?:\/c\/([^/]+))?/.exec(location.hash);
	state.bot = m?.[1] ?? "";
	state.chat = m?.[2] ?? "";
	if (state.chat && !isTemporary(state.chat)) state.saved.set(state.bot, state.chat);
	void refresh();
}

const looked = new Set<string>();

function route(): void {
	const parts = location.hash.replace(/^#\/?/, "").split("/").filter(Boolean).map(decodeURIComponent);
	const bot = parts[0] === "b" ? state.bots.find((b) => b.id === parts[1]) : undefined;
	app.classList.toggle("show-main", parts.length > 0);
	if (parts[0] === "new-bot") return pageRoute("", botEditor(null, host, parts[1] ?? ""));
	if (parts[0] === "library") return pageRoute("", libraryPage(host));
	if (parts[0] === "shares" && host.shares) return pageRoute("", sharesPage(host));
	if (parts[0] === "vault") return pageRoute("", vaultPage(host));
	if (parts[0] === "group-chat" && state.info?.group_chat) return pageRoute("", groupChatPage(host));
	// "#/schedules/<bot>": the tasks of all bots, opened from that bot's (the way back).
	if (parts[0] === "schedules" && host.api >= 3) return pageRoute("", schedulesPage(null, host, state.bots.find((b) => b.id === parts[1]) ?? null));
	if (!bot && parts[0] === "b" && parts[1] && !looked.has(parts[1])) {
		// A bot this window has not heard of yet (made on another
		// device a moment ago): ask once before giving up on the address.
		looked.add(parts[1]);
		void api.bots().then((list) => { state.bots = list; route(); }, () => home(true));
		return;
	}
	if (!bot) return home(parts.length > 0);
	const sub = parts[2];
	if (sub === "edit") return pageRoute(bot.id, botEditor(bot, host, "", parts[3] ?? ""));
	if (sub === "memory") return pageRoute(bot.id, memoryPage(bot, host, parts[3]));
	if (sub === "files") return pageRoute(bot.id, filesPage(bot, host, parts[3]));
	if (sub === "schedules" && host.api >= 3) return pageRoute(bot.id, schedulesPage(bot, host));
	if (sub === "c" && parts[3] && parts[4] === "files") return pageRoute(bot.id, filesPage(bot, host, parts[5], parts[3]));
	if (sub === "c" && parts[3]) return chatRoute(bot, parts[3]);
	if (sub === "new") return chatRoute(bot, null);
	// The bot itself: what is unread, or the conversation if it is recent.
	const chat = chatToContinue(bot, Date.now());
	host.navigate(chat ? `#/b/${bot.id}/c/${chat}` : `#/b/${bot.id}/new`, true);
	route();
}

function pageRoute(botID: string, el: HTMLElement): void {
	state.bot = botID;
	state.chat = "";
	setMain(el);
	void refresh();
}

function chatRoute(bot: Bot, chatID: string | null): void {
	if (state.view && state.bot === bot.id && state.view.chatID === chatID && chatID) return;
	state.bot = bot.id;
	state.chat = chatID ?? "";
	state.query = "";
	const view = new ChatView(bot, chatID, host);
	setMain(view.el);
	state.view = view;
	if (state.reveal && state.reveal.chat === chatID) view.reveal(state.reveal.entry);
	state.reveal = null;
	if (state.handover && state.handover.chat === chatID) view.take(state.handover.hand);
	state.handover = null;
	if (state.carry && state.carry.chat === chatID) view.fillComposer(state.carry.text);
	state.carry = null;
	if (chatID && !isTemporary(chatID)) state.saved.set(bot.id, chatID);
	void refresh();
}

// home: with a wide window the most recent bot opens; on a phone the
// list of bots is the home screen.
function home(unknown: boolean): void {
	if (unknown) history.replaceState(null, "", "#/");
	app.classList.remove("show-main");
	state.bot = "";
	state.chat = "";
	const first = [...state.bots].sort(recentBotFirst)[0];
	if (first && (matchMedia("(min-width: 761px)").matches || state.bots.length === 1 && !first.chats)) {
		host.navigate(`#/b/${first.id}`, true);
		route();
		return;
	}
	// This screen has no head and so no button for the side panel: it
	// shows, whatever the setting, or there would be no way on.
	showSidebarHere();
	setMain(h("div", { class: "welcome" }, h("img", { src: "logo.svg", alt: "", width: 72, height: 72 }),
		h("h1", {}, state.bots.length ? "Pick a bot" : "No bots yet"),
		state.bots.length ? null : h("button", { class: "primary", type: "button", onclick: () => host.navigate("#/new-bot") }, "Create a bot")));
	drawSidebar();
}

// --- start ---

async function start(): Promise<void> {
	try {
		// The settings with the rest, so that the first drawing after
		// sign-in already has the server's editor keys and side panel.
		[state.info, state.bots, state.models] = await Promise.all([api.info(), api.bots(), api.models(), syncSettings()]);
		showSyncWarning(state.info.sync_conflicts ?? 0, !!state.info.sync_peer);
	} catch (err) {
		if (!(err instanceof ApiError && err.status === 401)) showFatal((err as Error).message);
		return;
	}
	if (!state.info.ready) {
		// A fresh install: the starter bot appears within seconds.
		setMain(h("div", { class: "welcome" }, h("h1", {}, "Setting up your first assistant…")));
		setTimeout(() => void start(), 1500);
		return;
	}
	if (!Object.values(state.info.providers).some(Boolean)) {
		toast("The server has no LLM API key (OLLAMA_API_KEY or OPENROUTER_API_KEY): the bots cannot answer.", undefined, 15000);
	}
	drawSidebar();
	route();
	followChanges();
}

const refreshNow = oneAtATime(refresh);

// followChanges keeps the stream of changes open. A page in the
// background loads nothing: it does when it is looked at again.
function followChanges(): void {
	if (!state.info?.events) return;
	follow({ lists: () => { if (document.visibilityState === "visible") refreshNow(); }, group: groupChanged });
}

function showFatal(message: string): void {
	setMain(h("div", { class: "welcome" }, h("h1", {}, "The server cannot be reached"), h("p", { class: "muted" }, message),
		h("button", { type: "button", onclick: () => void start() }, "Try again"), backendButton()));
}

// --- keyboard ---

// focusSearch goes to the search box of the bot in view, bringing the
// side panel back first if it is folded away (or, on a phone, behind
// the chat).
function focusSearch(words = ""): void {
	if (sidebarHidden() && matchMedia("(min-width: 761px)").matches) toggleSidebar();
	host.showSidebar();
	const box = sidebar.querySelector<HTMLInputElement>("input[type=search]");
	if (!box) return;
	box.focus();
	if (words) {
		// /search words: as if they were typed into the box.
		box.value = words;
		box.dispatchEvent(new Event("input"));
	}
	box.select();
}

function runShortcut(action: Action): void {
	switch (action) {
		case "help":
			return showHelp("", true);
		case "new-chat":
			if (state.bot) host.navigate(`#/b/${state.bot}/new`);
			return;
		case "new-temp-chat":
			if (state.bot && host.api >= 4) void newTemporary(state.bot);
			return;
		case "search":
			return focusSearch();
		case "composer":
			return state.view?.focusComposer();
		case "stop":
			speaker.stop(); // also where no chat is open: a page beside it
			return state.view?.escape();
	}
}

// onKey is the page's keyboard: see shortcuts.ts for the keys. It
// listens before the text boxes do (capture), so that a chord is not
// first taken for a Vi or Helix command. While a dialog is open the
// keys are the dialog's.
function onKey(e: KeyboardEvent): void {
	if (e.isComposing || document.querySelector(".login")) return;
	const action = shortcutOf(e, isTextBox(e.target as HTMLElement | null));
	if (!action) return;
	if (document.querySelector("dialog[open]")) return;
	// Esc with nothing to stop stays the browser's (and a popup's).
	if (action !== "stop") {
		e.preventDefault();
		e.stopPropagation();
	}
	runShortcut(action);
}

initTheme();
initSidebar();
initSpeech();
app.append(sidebar, main);
setUnauthorizedHandler(() => showLogin());
window.addEventListener("hashchange", route);
// The lists stay fresh while the window is in view: who is answering,
// who answered on another device.
setInterval(() => {
	if (document.visibilityState !== "visible" || document.querySelector(".login")) return;
	void refresh();
	followChanges();
}, 10000);
document.addEventListener("visibilitychange", () => {
	countUnread(); // a hidden page counts the open chat too
	if (document.visibilityState !== "visible") return;
	void refresh();
	followChanges();
	if (host.api >= 4) void countTemporary(); // another device may have made or ended one
});
window.addEventListener("keydown", onKey, true);
void start();
