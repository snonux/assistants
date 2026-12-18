// The app shell: login, the sidebar with bots and chats, and the
// router that puts a chat or a page into the main pane.

import { api, ApiError, setUnauthorizedHandler, type Bot, type ChatInfo, type Info, type Model } from "./api.js";
import { ChatView } from "./chatview.js";
import { add, clear, h, iconButton, relativeTime, toast } from "./dom.js";
import { botEditor, filesPage, libraryPage, memoryPage } from "./pages.js";
import { avatar } from "./render.js";

const app = document.querySelector<HTMLElement>("#app")!;
const sidebar = h("aside", { class: "sidebar" });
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
};

const host = {
	get models() { return state.models; },
	navigate(hash: string, replace = false): void {
		if (replace) history.replaceState(null, "", hash);
		else location.hash = hash;
		if (replace) noteRoute();
	},
	refreshLists: () => void refresh(),
	showSidebar: () => app.classList.remove("show-main"),
};

// CONTINUE_WITHIN: a bot's last chat is continued when it is this
// fresh; older than that, a tap on the bot starts a new one.
const CONTINUE_WITHIN = 6 * 3600 * 1000;

// --- login ---

function showLogin(message = ""): void {
	if (document.querySelector(".login")) return;
	const token = h("input", { type: "password", name: "password", autocomplete: "current-password", placeholder: "App token", required: true, "aria-label": "App token" });
	const error = h("div", { class: "error", role: "alert" }, message);
	const form = h("form", {},
		h("img", { src: "logo.svg", alt: "" }), h("h1", {}, "assistants"),
		// A user name field, hidden: it makes password managers offer to
		// store the token.
		h("input", { type: "text", name: "username", autocomplete: "username", value: "assistants", class: "hidden", tabindex: -1, "aria-hidden": "true" }),
		token, h("button", { class: "primary", type: "submit" }, "Sign in"), error);
	form.addEventListener("submit", async (e) => {
		e.preventDefault();
		try {
			await api.login(token.value.trim());
			overlay.remove();
			await start();
		} catch (err) {
			error.textContent = (err as ApiError).status === 401 ? "That token is not right." : (err as Error).message;
		}
	});
	const overlay = h("div", { class: "login" }, form);
	document.body.appendChild(overlay);
	token.focus();
}

// --- sidebar ---

function drawSidebar(): void {
	clear(sidebar);
	const scroll = h("div", { class: "side-scroll" });
	add(scroll, h("div", { class: "side-title" }, "Bots", iconButton("plus", "New bot", () => host.navigate("#/new-bot"))));
	if (!state.bots.length) scroll.appendChild(h("div", { class: "muted", style: "padding:.5rem" }, state.info?.ready === false ? "Setting up your first assistant…" : "No bots yet. Create one with +."));
	const sorted = [...state.bots].sort((a, b) => (b.last_active ?? b.created).localeCompare(a.last_active ?? a.created));
	for (const bot of sorted) scroll.appendChild(botRow(bot));
	const bot = state.bots.find((b) => b.id === state.bot);
	if (bot) drawChats(scroll, bot);
	add(sidebar, h("div", { class: "brand" }, h("img", { src: "logo.svg", alt: "" }), "assistants"), scroll, footer());
}

function botRow(bot: Bot): HTMLElement {
	const answering = (bot.running ?? 0) > 0;
	const snippet = answering ? h("div", { class: "snippet answering" }, "Answering") :
		h("div", { class: "snippet" }, bot.last_preview ? `${bot.last_role === "user" ? "You: " : ""}${bot.last_preview}` : "No chats yet");
	return h("button", { class: `bot-row ${bot.id === state.bot ? "current" : ""}`, type: "button", onclick: () => host.navigate(`#/b/${bot.id}`) },
		avatar(bot), h("div", { class: "grow" }, h("div", { class: "name" }, bot.name), snippet),
		h("span", { class: "row-time" }, bot.last_active ? relativeTime(bot.last_active) : ""));
}

function drawChats(scroll: HTMLElement, bot: Bot): void {
	add(scroll, h("div", { class: "side-title" }, `Chats with ${bot.name}`, iconButton("plus", "New chat", () => host.navigate(`#/b/${bot.id}/new`))));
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

async function drawResults(box: HTMLElement, bot: Bot): Promise<void> {
	const q = state.query.trim();
	if (!q) {
		clear(box);
		if (!state.chats.length) box.appendChild(h("div", { class: "muted small", style: "padding:.5rem" }, "No chats yet. Say hello."));
		for (const chat of state.chats) box.appendChild(chatRow(bot, chat));
		return;
	}
	const hits = await api.search(bot.id, q).catch(() => []);
	clear(box);
	if (!hits.length) box.appendChild(h("div", { class: "muted small", style: "padding:.5rem" }, "Nothing found."));
	for (const hit of hits) {
		box.appendChild(h("button", { class: "chat-row", type: "button", onclick: () => {
			host.navigate(`#/b/${bot.id}/c/${hit.chat_id}`);
			setTimeout(() => state.view?.scrollToText(hit.snippet), 0);
		} }, h("div", { class: "grow" }, h("div", { class: "name" }, hit.chat_name || "Chat"), h("div", { class: "snippet" }, hit.snippet))));
	}
}

function chatRow(bot: Bot, chat: ChatInfo): HTMLElement {
	const open = () => host.navigate(`#/b/${bot.id}/c/${chat.id}`);
	const snippet = chat.running ? h("div", { class: "snippet answering" }, "Answering") : h("div", { class: "snippet" }, chat.last_preview ?? chat.preview ?? "");
	const actions = h("span", { class: "actions" },
		iconButton("edit", "Rename", (e) => { e.stopPropagation(); void renameChat(bot, chat); }),
		iconButton("trash", "Delete", (e) => { e.stopPropagation(); void deleteChat(bot, chat); }));
	const row = h("div", { class: `chat-row ${chat.id === state.chat ? "current" : ""}`, role: "button", tabindex: 0, onclick: open },
		h("div", { class: "grow" }, h("div", { class: "name" }, chat.name || "New chat"), snippet),
		h("span", { class: "row-time" }, relativeTime(chat.modified)), actions);
	row.addEventListener("keydown", (e) => { if (e.key === "Enter" && e.target === row) open(); });
	return row;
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

function footer(): HTMLElement {
	const foot = h("div", { class: "side-foot" });
	const info = state.info;
	if (info && info.limits.requests > 0) {
		const used = Math.max(info.usage.requests / info.limits.requests, info.limits.tokens > 0 ? info.usage.tokens / info.limits.tokens : 0);
		const meter = h("div", { class: `meter ${used >= 1 ? "full" : used >= 0.8 ? "warn" : ""}` }, h("div", {}));
		(meter.firstChild as HTMLElement).style.width = `${Math.min(100, used * 100)}%`;
		const resets = new Date(info.resets_at).toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
		add(foot, used >= 1 ? `Today's budget is used up. It resets at ${resets}.` : `Today: ${info.usage.requests} of ${info.limits.requests} requests`, meter);
	}
	add(foot, h("div", { class: "row" },
		h("button", { class: "link", type: "button", onclick: () => host.navigate("#/library") }, "Skills and prompts"),
		h("span", { class: "grow" }),
		h("button", { class: "link", type: "button", onclick: () => void api.logout().then(() => location.reload()) }, "Sign out")));
	return foot;
}

// --- data ---

async function refresh(): Promise<void> {
	try {
		[state.bots, state.info] = await Promise.all([api.bots(), api.info()]);
		state.chats = state.bot && state.bots.some((b) => b.id === state.bot) ? await api.chats(state.bot) : [];
	} catch {
		return; // offline or signed out: the next round tries again
	}
	// Do not redraw under a user who is typing in the search box.
	if (document.activeElement?.closest(".sidebar")?.tagName && (document.activeElement as HTMLElement).tagName === "INPUT") return;
	drawSidebar();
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
	void refresh();
}

const looked = new Set<string>();

function route(): void {
	const parts = location.hash.replace(/^#\/?/, "").split("/").filter(Boolean).map(decodeURIComponent);
	const bot = parts[0] === "b" ? state.bots.find((b) => b.id === parts[1]) : undefined;
	app.classList.toggle("show-main", parts.length > 0);
	if (parts[0] === "new-bot") return pageRoute("", botEditor(null, host));
	if (parts[0] === "library") return pageRoute("", libraryPage(host));
	if (!bot && parts[0] === "b" && parts[1] && !looked.has(parts[1])) {
		// A bot this window has not heard of yet (made on another
		// device a moment ago): ask once before giving up on the address.
		looked.add(parts[1]);
		void api.bots().then((list) => { state.bots = list; route(); }, () => home(true));
		return;
	}
	if (!bot) return home(parts.length > 0);
	const sub = parts[2];
	if (sub === "edit") return pageRoute(bot.id, botEditor(bot, host));
	if (sub === "memory") return pageRoute(bot.id, memoryPage(bot, host, parts[3]));
	if (sub === "files") return pageRoute(bot.id, filesPage(bot, host));
	if (sub === "c" && parts[3]) return chatRoute(bot, parts[3]);
	if (sub === "new") return chatRoute(bot, null);
	// The bot itself: continue the conversation if it is recent.
	const recent = bot.last_chat && bot.last_active && Date.now() - Date.parse(bot.last_active) < CONTINUE_WITHIN;
	host.navigate(recent ? `#/b/${bot.id}/c/${bot.last_chat}` : `#/b/${bot.id}/new`, true);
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
	void refresh();
}

// home: with a wide window the most recent bot opens; on a phone the
// list of bots is the home screen.
function home(unknown: boolean): void {
	if (unknown) history.replaceState(null, "", "#/");
	app.classList.remove("show-main");
	state.bot = "";
	state.chat = "";
	const first = [...state.bots].sort((a, b) => (b.last_active ?? b.created).localeCompare(a.last_active ?? a.created))[0];
	if (first && (matchMedia("(min-width: 761px)").matches || state.bots.length === 1 && !first.chats)) {
		host.navigate(`#/b/${first.id}`, true);
		route();
		return;
	}
	setMain(h("div", { class: "welcome" }, h("img", { src: "logo.svg", alt: "", width: 72, height: 72 }),
		h("h1", {}, state.bots.length ? "Pick a bot" : "No bots yet"),
		state.bots.length ? null : h("button", { class: "primary", type: "button", onclick: () => host.navigate("#/new-bot") }, "Create a bot")));
	drawSidebar();
}

// --- start ---

async function start(): Promise<void> {
	try {
		[state.info, state.bots, state.models] = await Promise.all([api.info(), api.bots(), api.models()]);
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
}

function showFatal(message: string): void {
	setMain(h("div", { class: "welcome" }, h("h1", {}, "The server cannot be reached"), h("p", { class: "muted" }, message),
		h("button", { type: "button", onclick: () => void start() }, "Try again")));
}

app.append(sidebar, main);
setUnauthorizedHandler(() => showLogin());
window.addEventListener("hashchange", route);
// The lists stay fresh while the window is in view: who is answering,
// who answered on another device.
setInterval(() => { if (document.visibilityState === "visible" && !document.querySelector(".login")) void refresh(); }, 10000);
document.addEventListener("visibilitychange", () => { if (document.visibilityState === "visible") void refresh(); });
window.addEventListener("keydown", (e) => {
	if ((e.ctrlKey || e.metaKey) && e.shiftKey && e.key.toLowerCase() === "o" && state.bot) {
		e.preventDefault();
		host.navigate(`#/b/${state.bot}/new`);
	}
});
void start();
