// Logic without a DOM: single flight, newest answer wins, and the
// memory editor's writes with their precondition.
import assert from "node:assert/strict";
import { test } from "node:test";

const { shared, latest, chatThinking, fileRoutes, recentBotFirst, chatToContinue } = await import("../dist/util.js");
const memory = await import("../dist/memory.js");

test("home and sidebar sort by the instant of activity across a repeated hour", () => {
	const created = "2026-01-01T00:00:00Z";
	const old = { created, last_active: "2026-10-25T03:50:00+03:00" };
	const recent = { created, last_active: "2026-10-25T03:10:00+02:00" };
	const unused = { created: "2026-10-25T01:00:00Z" };
	assert.deepEqual([old, unused, recent].sort(recentBotFirst), [recent, unused, old]);
	assert.equal(recentBotFirst(recent, { created: "2026-10-25T01:10:00Z" }), 0);
});

test("a bot opens its unread answer however old, else a recent chat, else a new one", () => {
	const now = Date.parse("2026-12-24T10:00:00Z");
	const recent = "2026-12-24T05:00:00Z", old = "2026-12-23T17:00:00Z";
	assert.equal(chatToContinue({ last_chat: "c", last_active: recent, unread: 0 }, now), "c");
	assert.equal(chatToContinue({ last_chat: "c", last_active: old, unread: 0 }, now), "");
	assert.equal(chatToContinue({ last_chat: "u", last_active: old, unread: 1, unread_chat: "u" }, now), "u");
	assert.equal(chatToContinue({ last_chat: "c", last_active: recent, unread: 1, unread_chat: "u" }, now), "u");
	assert.equal(chatToContinue({ last_chat: "c", last_active: old, unread: 1 }, now), "c"); // a server that only counts
	assert.equal(chatToContinue({}, now), "");
});

test("two quick calls share one action", async () => {
	let calls = 0, release;
	const create = shared(() => { calls++; return new Promise((ok) => { release = ok; }); });
	const a = create(), b = create();
	release("chat-1");
	assert.deepEqual(await Promise.all([a, b]), ["chat-1", "chat-1"]);
	assert.equal(calls, 1);
	// Once it is over, the next call acts again (a failure can be retried).
	const c = create();
	release("chat-2");
	assert.equal(await c, "chat-2");
	assert.equal(calls, 2);
});

test("a failed shared action can be tried again", async () => {
	let calls = 0;
	const create = shared(async () => { if (++calls === 1) throw new Error("offline"); return "ok"; });
	await assert.rejects(create(), /offline/);
	assert.equal(await create(), "ok");
});

test("an older answer does not count once a newer question was asked", () => {
	const order = latest();
	const first = order.take(), second = order.take();
	assert.equal(first(), false);
	assert.equal(second(), true);
});

test("deleting a topic file removes its index line only", () => {
	const index = "# Memory\n- [family](memory/family.md): who is who\n- [extended-family](memory/extended-family.md): cousins\n- see family.md for names\n";
	assert.equal(memory.withoutIndexLine(index, "family.md"),
		"# Memory\n- [extended-family](memory/extended-family.md): cousins\n- see family.md for names\n");
	assert.equal(memory.withoutIndexLine(index, "nope.md"), index);
});

test("an index line is appended to what is there", () => {
	assert.equal(memory.withIndexLine("", memory.indexLine("family", "")), "- [family](memory/family.md): family\n");
	assert.equal(memory.withIndexLine("# M\n\n", memory.indexLine("family.md", "who")), "# M\n- [family](memory/family.md): who\n");
});

test("a write names the version it is based on", () => {
	assert.equal(memory.precondition({ name: "MEMORY.md", content: "x", version: "abc" }), "abc");
	assert.equal(memory.precondition({ name: "MEMORY.md", content: "" }), "new");
	assert.equal(memory.precondition({ name: "MEMORY.md", content: "", version: "" }), "new");
	assert.equal(memory.precondition(undefined), "new");
});

// A fake server with one index file that the "bot" changes between the
// editor's read and its write.
function fakeServer(file) {
	const puts = [];
	globalThis.fetch = async (path, init) => {
		const answer = (status, body) => ({ status, ok: status < 300, text: async () => JSON.stringify(body) });
		if (init.method === "GET") return answer(200, { files: file.content === null ? [] : [{ name: "MEMORY.md", content: file.content, version: file.version }] });
		const put = JSON.parse(init.body);
		puts.push(put);
		file.beforePut?.();
		const have = file.content === null ? "new" : file.version;
		if (put.if !== have) return answer(409, { error: "the file changed", code: "conflict" });
		file.content = put.content;
		file.version = `v${puts.length}`;
		return answer(200, { ok: true, version: file.version });
	};
	return puts;
}

test("an index change is applied to the bot's newer text after a conflict", async () => {
	const file = { content: "- a\n", version: "v0" };
	// The bot appends once, just before the first write arrives.
	file.beforePut = () => { file.beforePut = undefined; file.content += "- from the bot\n"; file.version = "bot"; };
	const puts = fakeServer(file);
	await memory.updateIndex("b", (text) => memory.withIndexLine(text, "- mine"));
	assert.deepEqual(puts.map((p) => p.if), ["v0", "bot"]);
	assert.equal(file.content, "- a\n- from the bot\n- mine\n");
});

test("the first index is written as new, and no change writes nothing", async () => {
	const file = { content: null, version: "" };
	const puts = fakeServer(file);
	await memory.updateIndex("b", (text) => text);
	assert.equal(puts.length, 0);
	await memory.updateIndex("b", (text) => memory.withIndexLine(text, "- mine"));
	assert.deepEqual(puts, [{ name: "MEMORY.md", content: "- mine\n", if: "new" }]);
});

test("a conflict is told apart from other errors", async () => {
	const file = { content: "x", version: "v0" };
	fakeServer(file);
	const { api } = await import("../dist/api.js");
	const err = await api.putMemory("b", { name: "MEMORY.md", content: "y", if: "stale" }).catch((e) => e);
	assert.equal(memory.isConflict(err), true);
	assert.equal(memory.isConflict(new Error("offline")), false);
	assert.equal(file.content, "x");
});

test("a chat's thinking level is its own, else the bot's, else off", () => {
	assert.equal(chatThinking({ thinking: "high" }, { thinking: "low" }), "high");
	assert.equal(chatThinking({}, { thinking: "low" }), "low");
	assert.equal(chatThinking({}, {}), "off");
});

test("files return to the exact chat or to the bot editor when opened there", () => {
	const files = fileRoutes("bot", "chat-1");
	assert.equal(files.open("research/news #1.md"), "#/b/bot/c/chat-1/files/research%2Fnews%20%231.md");
	assert.equal(files.list, "#/b/bot/c/chat-1/files");
	assert.equal(files.back, "#/b/bot/c/chat-1");
	assert.equal(fileRoutes("bot").back, "#/b/bot/edit");
	assert.equal(fileRoutes("bot").list, "#/b/bot/files");
});
