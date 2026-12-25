// The tree of a chat's branches, and the open temporary chats of the
// side panel.
import assert from "node:assert/strict";
import { test } from "node:test";
import "./fakedom.mjs";

const { treeRow, treeStep } = await import("../dist/tree.js");
const { noteOpenTemporary, noteTemporary, onOpenTemporary, openOf } = await import("../dist/temp.js");
const { branchCount, branchRow } = await import("../dist/texts.js");

// a ── c, a ── b ── d
const rows = [{ id: "a", parent: "" }, { id: "c", parent: "a" }, { id: "b", parent: "a" }, { id: "d", parent: "b" }];

test("the arrows walk the tree", () => {
	const go = (key, at) => rows[treeStep(key, rows, at)]?.id;
	assert.equal(go("ArrowDown", 0), "c");
	assert.equal(go("ArrowDown", 3), "d", "the last row is the end");
	assert.equal(go("ArrowUp", 0), "a");
	assert.equal(go("ArrowLeft", 3), "b", "left: the chat it was branched from");
	assert.equal(go("ArrowLeft", 2), "a");
	assert.equal(go("ArrowLeft", 0), "a", "the first came from none");
	assert.equal(go("ArrowRight", 0), "c", "right: its first branch");
	assert.equal(go("ArrowRight", 1), "c", "a chat without branches");
	assert.equal(go("ArrowRight", 2), "d");
	assert.equal(go("End", 0), "d");
	assert.equal(treeStep("x", rows, 0), -1);
});

test("a row says the message, the chat and where it left", () => {
	assert.equal(branchCount(2), "1 branch");
	assert.equal(branchCount(4), "3 branches");
	const row = (c) => branchRow({ question: "", at: 1, ...c }, "Boats");
	assert.equal(row({ name: "Boats", depth: 0, messages: 4 }), "Boats · the first chat · 4 messages");
	// A name the server made says nothing new; one that was given does.
	assert.equal(row({ name: "Boats", question: "Boats on the lake", depth: 0, messages: 4 }), "the first chat · 4 messages");
	assert.equal(row({ name: "Boats (branch)", depth: 1, at: 2, messages: 1 }), "from your message 2 · 1 message");
	assert.equal(row({ name: "Boats (branch 3)", depth: 1, at: 0, messages: 0 }), "nothing said yet · 0 messages");
	assert.equal(row({ name: "Sailing", question: "And sails?", depth: 1, at: 2, messages: 2 }), "Sailing · from your message 2 · 2 messages");
	const chat = { id: "b", parent: "a", depth: 1, name: "Boats (branch)", question: "And a <b>yawl</b>?", at: 2, messages: 4, modified: "2026-12-25T10:00:00Z", running: false, unread: false };
	const here = treeRow(chat, "b", "", () => {});
	assert.equal(here.getAttribute("aria-current"), "true");
	assert.match(here.textContent, /And a <b>yawl<\/b>\?.*you are here/);
	const gone = treeRow({ ...chat, id: "x", question: "", name: "", gone: true }, "b", "", () => {});
	assert.equal(gone.getAttribute("aria-disabled"), "true");
	assert.match(gone.textContent, /A deleted chat/);
});

test("the open temporary chats of a bot, the newest first, without those that are over", () => {
	const now = Date.parse("2026-12-25T12:00:00Z");
	const chat = (id, bot, created, expires, running = false) => ({ id, bot, name: "Temporary chat", created: `2026-12-25T${created}:00Z`, expires: `2026-12-25T${expires}:00Z`, running });
	let heard = 0;
	onOpenTemporary(() => heard++);
	const list = [chat("old", "x", "11:00", "12:30"), chat("new", "x", "11:30", "12:40"), chat("over", "x", "10:00", "11:59"),
		chat("busy", "x", "10:30", "11:58", true), chat("other", "y", "11:00", "12:30")];
	noteOpenTemporary(list);
	noteOpenTemporary(list.map((c) => ({ ...c })));
	assert.equal(heard, 1, "the same list again is no news");
	assert.deepEqual(openOf("x", now).map((c) => c.id), ["new", "old", "busy"]);
	// The chat's own stream knows better when it ends.
	noteTemporary({ id: "over", expires: "2026-12-25T12:59:00Z" });
	assert.equal(openOf("x", now).length, 4);
	noteOpenTemporary([]);
	assert.equal(heard, 2);
	onOpenTemporary(() => {});
});
