// What API level 4 brought to the web UI, as far as it is logic:
// temporary chats. What this page knows of them (in memory only), when
// a stream's "closed" is the end of one, the words of the line that is
// shown in one, which messages can be asked again, the key, and the
// routes asked.
import assert from "node:assert/strict";
import { test } from "node:test";
import { find } from "./fakedom.mjs";

const temp = await import("../dist/temp.js");
const texts = await import("../dist/texts.js");
const { api, ApiError } = await import("../dist/api.js");
const { renderItem } = await import("../dist/render.js");
const { shortcutOf, shortcutsFor, TEMP_KEYS } = await import("../dist/shortcuts.js");

test("a temporary chat is known from its making, with the moment it ends", () => {
	assert.equal(temp.isTemporary("t1"), false);
	assert.equal(temp.isTemporary(null), false); // a draft
	temp.noteTemporary({ id: "t1", expires: "2026-12-19T11:42:07Z" });
	assert.equal(temp.isTemporary("t1"), true);
	assert.equal(temp.temporaryExpires("t1"), "2026-12-19T11:42:07Z");
	// Named again without a moment (an info that had none): the known one stays.
	temp.noteTemporary({ id: "t1" });
	assert.equal(temp.temporaryExpires("t1"), "2026-12-19T11:42:07Z");
	// The stream's "expires" event moves it.
	temp.noteTemporary({ id: "t1", expires: "2026-12-19T12:00:00Z" });
	assert.equal(temp.temporaryExpires("t1"), "2026-12-19T12:00:00Z");
	assert.equal(temp.temporaryExpires("other"), "");
});

test("which closed notice is the end of a temporary chat", () => {
	assert.ok(temp.isEnd("expired", "This temporary chat has ended: nothing was said in it for 60 minutes."));
	assert.ok(temp.isEnd("lost", undefined));
	assert.ok(temp.isEnd("deleted", "This temporary chat has ended."));
	assert.ok(!temp.isEnd("deleted", undefined)); // an ordinary chat that was deleted
	assert.ok(!temp.isEnd("lagging", undefined));
});

test("the words of a temporary chat", () => {
	assert.equal(texts.NEW_TEMP_CHAT, "New temporary chat");
	assert.equal(`${texts.TEMP_CHAT} · ${texts.TEMP_LINE}`, "Temporary chat · Not saved on this server. Still sent to the model provider.");
	assert.equal(texts.TEMP_END_NOW, "End now");
	assert.equal(texts.TEMP_ENDED, "This temporary chat has ended.");
	assert.equal(texts.TEMP_BACK, "Back to chats");
});

test("when a temporary chat ends, as a relative time", () => {
	const now = Date.parse("2026-12-19T10:00:00Z");
	const at = (ms) => new Date(now + ms).toISOString();
	assert.equal(texts.tempExpires(at(60 * 60000), now), "Ends after 60 min without activity");
	assert.equal(texts.tempExpires(at(59 * 60000 + 1000), now), "Ends after 60 min without activity"); // rounded up
	assert.equal(texts.tempExpires(at(59 * 60000), now), "Ends after 59 min without activity");
	assert.equal(texts.tempExpires(at(61000), now), "Ends after 2 min without activity");
	assert.equal(texts.tempExpires(at(60000), now), "Ends in less than a minute without activity");
	assert.equal(texts.tempExpires(at(180 * 60000), now), "Ends after 3 h without activity");
	assert.equal(texts.tempExpires(at(-1), now), "Ending…");
	assert.equal(texts.tempExpires("", now), ""); // not known yet: nothing is said
});

test("in a temporary chat only the last question can be asked again", () => {
	const bot = { id: "b", name: "Ada", accent: "", avatar_version: 0 };
	const mine = { key: "u1", role: "user", text: "hello", attachments: [], parts: [] };
	const labels = (el) => find(el, ".msg-foot button").map((b) => b.attrs["aria-label"]);
	const actions = { retry() {}, discard() {}, answeredBy: () => "", askAgain() {}, edit() {}, canBranch: () => false };
	assert.deepEqual(labels(renderItem(mine, bot, { ...actions, canAskAgain: () => false })), ["Copy message"]);
	assert.deepEqual(labels(renderItem(mine, bot, { ...actions, canAskAgain: () => true })), ["Ask again", "Copy message"]);
	assert.deepEqual(labels(renderItem(mine, bot, actions)), ["Ask again", "Copy message"]); // a view that does not say: as before
});

test("the key of a new temporary chat, listed only for a server that makes them", () => {
	assert.equal(shortcutOf({ key: "L", ctrlKey: true, shiftKey: true }, true), "new-temp-chat");
	assert.equal(shortcutOf({ key: "l", metaKey: true, shiftKey: true }, false), "new-temp-chat");
	assert.equal(shortcutOf({ key: "l", ctrlKey: true }, false), null); // the browser's address bar
	assert.ok(shortcutsFor(4).some((s) => s.keys === TEMP_KEYS));
	assert.ok(!shortcutsFor(3).some((s) => s.keys === TEMP_KEYS));
	assert.equal(shortcutsFor(1).length, shortcutsFor(4).length - 1);
});

test("the level 4 routes are asked as docs/API.md writes them", async () => {
	const calls = [];
	let answer = { status: 201, body: '{"id":"t1","temporary":true,"expires":"2026-12-19T11:42:07Z"}' };
	globalThis.fetch = async (path, init = {}) => {
		calls.push(`${init.method ?? "GET"} ${path} ${typeof init.body === "string" ? init.body : ""}`.trim());
		return { status: answer.status, ok: answer.status < 300, text: async () => answer.body };
	};
	const chat = await api.createTemporary("b1");
	assert.equal(chat.temporary, true);
	await api.createChat("b1"); // an ordinary chat: no body, as before
	await api.upload(new File(["x"], "a.txt"), "t 1");
	await api.upload(new File(["x"], "a.txt")); // an ordinary chat's file: without the parameter
	assert.deepEqual(calls, ['POST /api/bots/b1/chats {"temporary":true}', "POST /api/bots/b1/chats", "POST /api/uploads?chat=t%201", "POST /api/uploads"]);
	// A refusal is an ApiError with the server's sentence and its code.
	answer = { status: 429, body: '{"error":"There are already 5 temporary chats. Close one of them first.","code":"temporary_limit"}' };
	await assert.rejects(api.createTemporary("b1"), (err) => err instanceof ApiError && err.status === 429 && err.code === "temporary_limit"
		&& err.message === "There are already 5 temporary chats. Close one of them first.");
});

// --- 0.4.2: the reason on the disabled entry, the list of the open
// ones, and the ended state by the server's code ---

test("why New temporary chat is off: the server's sentence, without asking", () => {
	const reason = "Temporary chats are off while the server records model requests for debugging (ASSISTANTS_DEBUG_REQUESTS).";
	assert.equal(temp.tempOffReason({ temporary: true }, texts.TEMP_OFF), "");
	assert.equal(temp.tempOffReason({ temporary: true, temporary_reason: reason }, texts.TEMP_OFF), ""); // on wins
	assert.equal(temp.tempOffReason({ temporary: false, temporary_reason: reason }, texts.TEMP_OFF), reason);
	// A server that names no reason, and no info at all yet.
	assert.equal(temp.tempOffReason({ temporary: false }, texts.TEMP_OFF), "This server makes no temporary chats right now.");
	assert.equal(temp.tempOffReason({}, texts.TEMP_OFF), texts.TEMP_OFF);
	assert.equal(temp.tempOffReason(null, texts.TEMP_OFF), texts.TEMP_OFF);
});

test("ended or gone, and the limit, are told by the code", () => {
	assert.ok(temp.isEndedError(new ApiError(404, "This temporary chat has ended.", "temporary_ended")));
	assert.ok(!temp.isEndedError(new ApiError(404, "Not found. It may have been deleted.", "not_found")));
	assert.ok(!temp.isEndedError(new ApiError(409, "x", "temporary_ended")));
	assert.ok(!temp.isEndedError(new Error("offline")));
	assert.ok(!temp.isEndedError(null));
	assert.ok(temp.isLimitError(new ApiError(429, "There are already 5 temporary chats. Close one of them first.", "temporary_limit")));
	assert.ok(!temp.isLimitError(new ApiError(429, "The day's requests are used up.", "budget")));
	assert.ok(!temp.isLimitError(new ApiError(403, "off", "temporary_off")));
});

test("how many are open is kept in memory, for the menu's entry", () => {
	assert.equal(temp.openTemporary(), 0);
	temp.noteOpenTemporary([{ id: "a" }, { id: "b" }]);
	assert.equal(temp.openTemporary(), 2);
	temp.noteOpenTemporary([]);
	assert.equal(temp.openTemporary(), 0);
});

test("a row of the list of open temporary chats", () => {
	const now = Date.parse("2026-12-19T10:00:00Z");
	const at = (ms) => new Date(now + ms).toISOString();
	assert.equal(texts.tempRowTitle({ bot_name: "Ada", name: "Temporary chat" }), "Ada");
	assert.equal(texts.tempRowTitle({ bot_name: "Ada", name: "" }), "Ada");
	assert.equal(texts.tempRowTitle({ bot_name: "Ada", name: "Tax notes" }), "Ada · Tax notes");
	assert.equal(texts.tempRowEnds({ expires: at(60 * 60000), running: false }, now), "ends in 60 min");
	assert.equal(texts.tempRowEnds({ expires: at(61000), running: false }, now), "ends in 2 min");
	assert.equal(texts.tempRowEnds({ expires: at(30000), running: false }, now), "ends in less than a minute");
	assert.equal(texts.tempRowEnds({ expires: at(180 * 60000), running: false }, now), "ends in 3 h");
	assert.equal(texts.tempRowEnds({ expires: at(-1), running: false }, now), "ending");
	assert.equal(texts.tempRowEnds({ expires: at(60 * 60000), running: true }, now), "answering"); // it does not end meanwhile
	assert.equal(texts.tempRowEnds({ expires: "", running: false }, now), "");
	assert.equal(texts.tempEndedAll(1), "Ended 1 temporary chat.");
	assert.equal(texts.tempEndedAll(3), "Ended 3 temporary chats.");
	assert.equal(texts.TEMP_LIST, "Temporary chats…");
});

test("the routes of the open temporary chats", async () => {
	const calls = [];
	let body = '{"chats":[{"bot":"b1","bot_name":"Ada","id":"t1","name":"Temporary chat","created":"2026-12-19T10:00:00Z","expires":"2026-12-19T11:00:00Z","running":false}],"limit":5}';
	globalThis.fetch = async (path, init = {}) => {
		calls.push(`${init.method ?? "GET"} ${path}`);
		return { status: 200, ok: true, text: async () => body };
	};
	const list = await api.temporaryChats();
	assert.equal(list.limit, 5);
	assert.equal(list.chats[0].bot_name, "Ada");
	body = '{"ok":true,"ended":1}';
	assert.equal((await api.endTemporaryChats()).ended, 1);
	assert.deepEqual(calls, ["GET /api/temporary", "DELETE /api/temporary"]);
});
