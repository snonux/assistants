// The page's slash commands and its main menu, as far as they are
// logic: the table against the list all three clients share
// (testdata/commands.json), what is listed for a typed word, what a
// server cannot serve, and where the keys lead in the menu and in a
// list to pick from.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import "./fakedom.mjs";

// The message box asks once, when it loads, whether this is a touch device.
globalThis.matchMedia ??= () => ({ matches: false });

const { COMMANDS, find, findBot, matching, menuGroups, parseCommand, unavailable, usage } = await import("../dist/commands.js");
const { suggestions } = await import("../dist/composer.js");
const { letterIndex, nextIndex } = await import("../dist/menu.js");
const { filterItems, step } = await import("../dist/pick.js");
const { searchHelp } = await import("../dist/helpsearch.js");
const { helpItems, searchHelpItems } = await import("../dist/appdialogs.js");

const fixture = JSON.parse(readFileSync(new URL("../../testdata/commands.json", import.meta.url), "utf8"));
const NEW = { api: 6, shares: true, temporaryOff: "", browserOff: "", vault: true };
const OLD = { api: 1, shares: false, temporaryOff: "" };

test("the table is the web UI's part of the shared list", () => {
	const want = fixture.commands.filter((c) => c.clients.includes("web"))
		.map(({ name, aliases, args, group, does, level, feature }) => ({ name, aliases, args, group, does, level, feature }));
	assert.deepEqual(COMMANDS, want);
});

test("a name and its other names find the command", () => {
	assert.equal(find("delete").name, "clear");
	assert.equal(find("THINKING").name, "effort");
	assert.equal(find("cron").name, "tasks");
	assert.equal(find("memory"), undefined); // the bot's own prompt, not the page's
});

test("a line is a command with what follows it, or the bot's", () => {
	assert.deepEqual([parseCommand("/theme  solarized dark ").spec.name, parseCommand("/theme  solarized dark ").arg], ["theme", "solarized dark"]);
	assert.equal(parseCommand("/tasks all").arg, "all");
	assert.equal(parseCommand("/remember this"), null);
	assert.equal(parseCommand("not /new"), null);
	assert.equal(parseCommand("/new\nline").arg, "line");
});

test("a command the server cannot serve says why", () => {
	assert.match(unavailable(find("temp"), OLD), /too old.*0\.4\.2/);
	assert.match(unavailable(find("share"), { ...NEW, shares: false }), /switched off/);
	assert.equal(unavailable(find("temp"), { ...NEW, temporaryOff: "The server is recording." }), "The server is recording.");
	assert.equal(COMMANDS.filter((c) => unavailable(c, NEW)).length, 0);
});

test("what is typed after the slash narrows the list, names that start with it first", () => {
	assert.equal(matching("", NEW).length, COMMANDS.length);
	assert.deepEqual(matching("te", NEW).slice(0, 2).map((m) => m.spec.name), ["temp", "temps"]);
	assert.equal(matching("thinking", NEW)[0].spec.name, "effort");
	assert.ok(matching("colours", NEW).some((m) => m.spec.name === "theme"), "a word of the line finds it too");
	assert.equal(usage(find("rename")), "/rename [name]");
});

test("the message box lists the page's commands and the bot's, the unavailable with the reason", () => {
	const bot = [{ name: "remember", description: "Keep a fact" }, { name: "research", description: "Deep research", argument_hint: "<question>" }];
	const all = suggestions("", bot, OLD);
	assert.equal(all.length, COMMANDS.length + 2);
	const temp = all.find((s) => s.label === "/temp");
	assert.ok(temp.off && /too old/.test(temp.hint));
	const re = suggestions("re", bot, NEW).map((s) => s.label);
	assert.deepEqual(re.slice(0, 3), ["/remember", "/research <question>", "/rename [name]"]);
	assert.equal(suggestions("theme", bot, NEW)[0].insert, "/theme");
	assert.equal(suggestions("mem", [{ name: "memory", description: "Show the memory" }], NEW)[0].insert, "/mem", "the full name comes first");
	assert.equal(suggestions("new", bot, NEW)[0].insert, "/new");
});

test("/help lists every command with its line and its other names", () => {
	const items = helpItems(OLD, [{ name: "remember", description: "Keep a fact" }]);
	assert.equal(items.filter((i) => !i.note).length, COMMANDS.length + 1);
	assert.match(items.find((i) => i.label === "/clear").hint, /also \/delete/);
	assert.ok(items.find((i) => i.label.startsWith("/tasks")).off);
	assert.deepEqual(searchHelpItems(items, "public link").map((i) => i.label), ["/share", "/shares"]);
	assert.deepEqual(filterItems(items, "public link").map((i) => i.label), ["/share", "/shares"], "the plain filter of the other lists");
});

test("the help holds the shortcuts too, first when they are asked for, and one search finds both", () => {
	const items = helpItems(NEW, []);
	assert.ok(items[0].label.startsWith("/") && items.at(-1).note);
	assert.equal(helpItems(NEW, [], true)[0].label, "Ctrl+Shift+O");
	const found = searchHelpItems(items, "sidbar").map((i) => i.label);
	assert.ok(found.includes("/sidebar") && found.includes("Ctrl+\\"), String(found));
	assert.equal(found[0], "/sidebar", "the command itself before what only mentions it");
	assert.equal(searchHelpItems(items, "cron")[0].label, "/tasks [all]", "by another name");
});

test("the search of the help: the cases shared with the other clients", () => {
	const { topics, cases } = JSON.parse(readFileSync(new URL("../../testdata/help_search.json", import.meta.url), "utf8"));
	for (const c of cases) assert.deepEqual(searchHelp(topics, c.query, (t) => t).map((t) => t.id), c.want, `${c.why}: "${c.query}"`);
});

test("the menu has three groups, every entry a command of the table", () => {
	const groups = menuGroups(NEW, true);
	assert.deepEqual(groups.map((g) => g.title), ["This bot", "All bots", "App"]);
	for (const g of groups) for (const e of g.entries) assert.ok(find(e.run.split(" ")[0]), e.run);
	assert.deepEqual(menuGroups(NEW, false).map((g) => g.title), ["All bots", "App"]);
	const old = menuGroups(OLD, true).flatMap((g) => g.entries);
	assert.match(old.find((e) => e.run === "temp").off, /too old/);
	assert.equal(old.find((e) => e.run === "settings").off, "");
	// What the sidebar used to hold is all here.
	const runs = groups.flatMap((g) => g.entries.map((e) => e.run));
	for (const r of ["temp", "newbot", "settings", "mem", "tasks", "tasks all", "files", "export", "share", "skills", "shares", "temps", "usage", "theme", "keys", "speak", "sidebar", "shortcuts", "help", "about", "logout"]) assert.ok(runs.includes(r), r);
});

test("the menu's keys wrap around and Tab stays inside", () => {
	assert.equal(nextIndex("ArrowDown", false, 2, 3), 0);
	assert.equal(nextIndex("ArrowUp", false, 0, 3), 2);
	assert.equal(nextIndex("Tab", false, 2, 3), 0);
	assert.equal(nextIndex("Tab", true, 0, 3), 2);
	assert.equal(nextIndex("Home", false, 2, 3), 0);
	assert.equal(nextIndex("End", false, 0, 3), 2);
	assert.equal(nextIndex("x", false, 0, 3), -1);
	assert.equal(letterIndex("s", ["Memory", "Scheduled tasks", "Sign out"], 1), 2);
	assert.equal(letterIndex("s", ["Memory", "Scheduled tasks", "Sign out"], 2), 1);
	assert.equal(letterIndex("z", ["Memory"], 0), -1);
});

test("a list to pick from stops at its ends", () => {
	assert.equal(step("ArrowDown", 2, 3), 2);
	assert.equal(step("ArrowUp", 0, 3), 0);
	assert.equal(step("End", 0, 3), 2);
	assert.equal(step("a", 1, 3), 1);
});

test("/bot finds a bot by its name or by its role", () => {
	const bots = [{ name: "Ada" }, { name: "Dr. Lagos", role: "Nutritionist" }, { name: "Nut", role: "" }];
	assert.equal(findBot(bots, "nutritionist").name, "Dr. Lagos");
	assert.equal(findBot(bots, "nut").name, "Nut", "a name wins over the start of a role");
	assert.equal(findBot(bots, "dr").name, "Dr. Lagos");
	assert.equal(findBot(bots, "nutri").name, "Dr. Lagos");
	assert.equal(findBot(bots, "zed"), undefined);
});

// ---- where a model is hosted ----

test("a model says where it is hosted: the server's words, or the provider's for an older server", async () => {
	const texts = await import("../dist/texts.js");
	const mac = { name: "Q", provider: "mac", hosted: "Local Mac", hosted_short: "Mac", host: { id: "mac", label: "Local Mac", short: "Mac", kind: "local" } };
	assert.equal(texts.hostedAt(mac), "Local Mac"); // a host this client never heard of
	assert.equal(texts.modelAndHost(mac, true), "Q · Mac");
	assert.equal(texts.hostGroup(mac), "Local Mac");
	const old = { name: "Gemma", provider: "ollama" };
	assert.equal(texts.hostedAt(old), "Ollama API");
	assert.equal(texts.hostedShort(old), "Ollama");
	assert.equal(texts.modelAndHost(old), "Gemma · Ollama API");
	const sim = { name: "Q (sim)", provider: "openrouter", simulated: true };
	assert.equal(texts.hostedAt(sim), "OpenRouter API, paced like a Mac Studio");
	assert.equal(texts.hostedShort(sim), "OpenRouter · simulated Mac");
	assert.equal(texts.hostGroup(sim), "Simulated Mac Studio (slow)");
	assert.equal(texts.hostedAt({ ...sim, hosted: "OpenRouter API, paced like a Mac Studio M5 Max 64GB" }), "OpenRouter API, paced like a Mac Studio M5 Max 64GB");
	assert.equal(texts.modelAndHost({ id: "a/b" }), "a/b"); // nothing known: the name alone
	assert.equal(texts.hostedAt({ name: "X", provider: "garage" }), "garage");
});

test("the task's model picker names the host in every row", async () => {
	const sched = await import("../dist/schedules.js");
	const models = [{ id: "o/g", name: "Gemma", provider: "ollama", available: true }, { id: "r/q", name: "Q", provider: "openrouter", available: false, reason: "No key." }];
	assert.deepEqual(sched.modelOptions(models, "o/g", "").map((o) => o.label), ["Bot's default (currently Gemma)", "Gemma · Ollama", "Q · OpenRouter: No key."]);
});
