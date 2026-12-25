// The slash commands the page runs itself, and the entries of the
// main menu, which are the same actions by another door. The list is
// the web UI's part of testdata/commands.json (a test compares the
// two), so that the three clients name one action one way. No DOM
// here: what a command does is in main.ts and chatview.ts.

export type Group = "chat" | "bot" | "bots" | "app";

export interface CommandSpec {
	name: string;
	aliases: string[];
	args: string; // "[name]": what may follow, as a hint
	group: Group;
	does: string; // one line for /help and the suggestions
	level: number; // the API level of the server it needs
	feature: "" | "temporary" | "shares" | "browser" | "vault" | "group" | "branches"; // what must be on at the server
}

function c(name: string, group: Group, does: string, more: Partial<CommandSpec> = {}): CommandSpec {
	return { name, aliases: [], args: "", group, does, level: 1, feature: "", ...more };
}

export const COMMANDS: CommandSpec[] = [
	c("new", "chat", "Start a new chat"),
	c("temp", "chat", "Start a temporary chat: nothing of it is kept on the server", { level: 4, feature: "temporary" }),
	c("saved", "chat", "Back to this bot's saved chats, out of a temporary one (which stays open)", { aliases: ["kept"], level: 4 }),
	c("branches", "chat", "The tree of this chat's branches: go to any of them", { aliases: ["tree"], level: 2, feature: "branches" }),
	c("clear", "chat", "Delete this chat and start a fresh one (it can be brought back)", { aliases: ["delete"] }),
	c("rename", "chat", "Give this chat another name", { args: "[name]" }),
	c("model", "chat", "The model of this chat; without one, the list to pick from", { args: "[provider/id]" }),
	c("effort", "chat", "How much the model reasons in this chat", { args: "[off|minimal|low|medium|high]", aliases: ["thinking"] }),
	c("search", "chat", "Search the chats of this bot", { args: "[words]" }),
	c("export", "chat", "Save this chat as Markdown", { level: 2 }),
	c("share", "chat", "A public link to this chat", { level: 2, feature: "shares" }),
	c("settings", "bot", "The settings of this bot: name, persona, model, picture, skills"),
	c("mem", "bot", "What this bot remembers: read and edit its memory"),
	c("tasks", "bot", "Scheduled tasks of this bot (all: of every bot)", { args: "[all]", aliases: ["schedules", "scheduled", "cron"], level: 3 }),
	c("browser", "bot", "The browser of this bot: on or off, what it may send without asking, its saved logins", { args: "[on|off]", level: 6, feature: "browser" }),
	c("files", "bot", "The files the bots have written"),
	c("bot", "bots", "Switch to another bot; without a name, the list", { args: "[name]" }),
	c("newbot", "bots", "Create a bot", { args: "[name]" }),
	c("group", "bots", "The group chat: one room with all bots", { feature: "group" }),
	c("skills", "bots", "The skills: what the bots know how to do"),
	c("prompts", "bots", "The prompts: the bots' own slash commands"),
	c("shares", "bots", "The public links, to open or revoke them", { level: 2, feature: "shares" }),
	c("vault", "bots", "Saved logins: the sites the bots may sign in to", { aliases: ["logins"], level: 6, feature: "vault" }),
	c("temps", "bots", "The temporary chats that are open: go back to one, or end it", { level: 4 }),
	c("usage", "bots", "Today's requests, tokens, cost and pictures against the limits"),
	c("keys", "app", "The editor keys of the message box", { args: "[standard|vi|helix]" }),
	c("theme", "app", "The colours of this app; without a name, the list with a preview", { args: "[name]" }),
	c("speak", "app", "Read answers aloud", { args: "[on|off]" }),
	c("sidebar", "app", "Hide or show the list of bots and chats"),
	c("shortcuts", "app", "The keyboard shortcuts"),
	c("logout", "app", "Sign out on this device"),
	c("about", "app", "The version of this app and of the server"),
	c("help", "app", "All commands, with one line each", { args: "[word]" }),
];

// Server is what a command's availability depends on.
export interface Server {
	api: number;
	shares: boolean;
	temporaryOff: string; // the server's sentence while it makes no temporary chats
	// API level 6: why the server has no browser (its own sentence) and
	// whether it keeps saved logins. "" and true where nothing is known
	// against it.
	browserOff?: string;
	vault?: boolean;
	group?: boolean; // whether it has the group chat
	branches?: boolean; // whether it has the tree of a chat's branches
}

export const NO_BROWSER = "This server has no browser.";
export const NO_GROUP = "This server has no group chat.";
export const NO_BRANCHES = "This server is too old for the tree of branches.";
export const NO_VAULT = "This server keeps no saved logins.";

// RELEASES names the release an API level came with, for "needs …".
const RELEASES: Record<number, string> = { 2: "0.4.0", 3: "0.4.1", 4: "0.4.2", 5: "0.5.0", 6: "0.5.0" };

// unavailable says why the server cannot serve a command, "" when it
// can. Such a command is still listed, with this sentence: a command
// that silently is not there looks like a typo.
export function unavailable(spec: CommandSpec, s: Server): string {
	if (s.api < spec.level) return `The server is too old for this (it needs assistants ${RELEASES[spec.level] ?? "a newer version"} or newer).`;
	if (spec.feature === "shares" && !s.shares) return "Public links are switched off on this server.";
	if (spec.feature === "temporary" && s.temporaryOff) return s.temporaryOff;
	if (spec.feature === "browser" && s.browserOff) return s.browserOff;
	if (spec.feature === "vault" && s.vault === false) return NO_VAULT;
	if (spec.feature === "group" && s.group === false) return NO_GROUP;
	if (spec.feature === "branches" && s.branches === false) return NO_BRANCHES;
	return "";
}

// find is the command of a name or of one of its other names.
export function find(name: string): CommandSpec | undefined {
	const n = name.toLowerCase();
	return COMMANDS.find((x) => x.name === n || x.aliases.includes(n));
}

// parseCommand reads a line of the message box: "/name rest". null for
// anything that is not one of the page's commands, which is the bot's.
export function parseCommand(text: string): { spec: CommandSpec; arg: string } | null {
	const m = /^\/([a-z]+)(?:\s+([\s\S]*))?$/i.exec(text.trim());
	const spec = m ? find(m[1]!) : undefined;
	return spec ? { spec, arg: (m![2] ?? "").trim() } : null;
}

export interface Listed {
	spec: CommandSpec;
	off: string;
}

// matching lists the commands for what was typed after the slash: those
// whose name (or other name) starts with it first, then those that
// contain it in the name or in their line. "" lists all.
export function matching(word: string, s: Server): Listed[] {
	const q = word.toLowerCase().replace(/^\//, "");
	const names = (x: CommandSpec) => [x.name, ...x.aliases];
	const starts = COMMANDS.filter((x) => names(x).some((n) => n.startsWith(q)));
	const holds = COMMANDS.filter((x) => !starts.includes(x) && (names(x).some((n) => n.includes(q)) || x.does.toLowerCase().includes(q)));
	return [...starts, ...holds].map((spec) => ({ spec, off: unavailable(spec, s) }));
}

// usage is a command as it is written: "/rename [name]".
export function usage(spec: CommandSpec): string {
	return `/${spec.name}${spec.args ? ` ${spec.args}` : ""}`;
}

// findBot is the bot a word means, for /bot: the one of that name,
// else of that role, else the first whose name or role starts with it.
export function findBot<B extends { name: string; role?: string }>(bots: B[], word: string): B | undefined {
	const w = word.toLowerCase();
	const name = (b: B) => b.name.toLowerCase(), role = (b: B) => (b.role ?? "").toLowerCase();
	return bots.find((b) => name(b) === w) ?? bots.find((b) => role(b) === w)
		?? bots.find((b) => name(b).startsWith(w)) ?? bots.find((b) => role(b) !== "" && role(b).startsWith(w));
}

// --- the main menu ---

export interface MenuEntry {
	label: string;
	run: string; // the command line the entry stands for, without the slash
	keys?: string; // its keyboard shortcut
	cls?: string; // for the tests and the style sheet
}

export interface MenuGroup {
	title: string;
	entries: (MenuEntry & { off: string })[];
}

const MENU: { title: string; bot?: boolean; entries: MenuEntry[] }[] = [
	{ title: "This bot", bot: true, entries: [
		{ label: "New temporary chat", run: "temp", keys: "Ctrl+Shift+L", cls: "new-temp" },
		{ label: "Bot settings", run: "settings" },
		{ label: "Memory", run: "mem" },
		{ label: "Scheduled tasks", run: "tasks" },
		{ label: "Browser…", run: "browser", cls: "browser-link" },
		{ label: "Files", run: "files" },
		{ label: "Branches of this chat…", run: "branches" },
		{ label: "Export this chat", run: "export" },
		{ label: "Share this chat", run: "share" },
	] },
	{ title: "All bots", entries: [
		{ label: "Switch bot…", run: "bot" },
		{ label: "Group chat", run: "group", cls: "group-link" },
		{ label: "Create new bot", run: "newbot", cls: "new-bot" },
		{ label: "Skills and prompts", run: "skills" },
		{ label: "Shared links", run: "shares", cls: "shares-link" },
		{ label: "Saved logins", run: "vault", cls: "vault-link" },
		{ label: "All scheduled tasks", run: "tasks all", cls: "schedules-link" },
		{ label: "Temporary chats…", run: "temps" },
		{ label: "Today's usage", run: "usage" },
	] },
	{ title: "App", entries: [
		{ label: "Theme…", run: "theme" },
		{ label: "Editor keys…", run: "keys" },
		{ label: "Read answers aloud…", run: "speak" },
		{ label: "Hide or show sidebar", run: "sidebar", keys: "Ctrl+\\" },
		{ label: "Keyboard shortcuts", run: "shortcuts", keys: "?", cls: "shortcuts-link" },
		{ label: "All commands", run: "help" },
		{ label: "About", run: "about" },
		{ label: "Sign out", run: "logout" },
	] },
];

// menuGroups is the menu as it stands right now: the group of the bot
// only while a bot is in view, and every entry with the reason it
// cannot be used on this server, if there is one.
export function menuGroups(s: Server, hasBot: boolean): MenuGroup[] {
	return MENU.filter((g) => !g.bot || hasBot).map((g) => ({
		title: g.title,
		entries: g.entries.map((e) => ({ ...e, off: unavailable(find(e.run.split(" ")[0]!)!, s) })),
	}));
}
