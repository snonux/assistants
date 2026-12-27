// Picking one of the user's messages and editing it (edit.ts).
import assert from "node:assert/strict";
import { test } from "node:test";
import "./fakedom.mjs";

const { MessageEdit } = await import("../dist/edit.js");
const { EDITING, PICKING } = await import("../dist/texts.js");

// chat is a conversation of three questions and what the view of it
// was asked to do. The last question arrived live: no entry id yet.
function chat() {
	const item = (key, role, entries) => ({ key, role, text: key, attachments: [], parts: [], entries });
	const items = [item("q1", "user", ["e1"]), item("a1", "assistant"), item("q2", "user", ["e2"]), item("a2", "assistant"), item("q3", "user"), item("a3", "assistant")];
	const classes = new Map();
	const view = { items, line: "", box: "draft", asked: [], classes };
	let aside = "";
	view.edit = new MessageEdit({
		items: () => view.items,
		canBranch: () => true,
		elementOf: (i) => ({ classList: { toggle: (c, on) => { const s = classes.get(i.key) ?? new Set(); on ? s.add(c) : s.delete(c); classes.set(i.key, s); } } }),
		say: (line) => { view.line = line; },
		fill: (text) => { aside = view.box; view.box = text; },
		giveBack: () => { view.box = aside; },
		resolve: async (i) => { view.asked.push(i.key); i.entries = ["e3"]; },
	});
	view.having = (c) => [...classes].filter(([, s]) => s.has(c)).map(([k]) => k);
	return view;
}

test("the arrows walk through the user's messages and Enter takes one into the box", () => {
	const v = chat();
	assert.equal(v.edit.key("ArrowUp"), false); // nothing is being picked: the key is the box's
	assert.equal(v.edit.pick(), true);
	assert.equal(v.line, PICKING(3, 3));
	assert.deepEqual(v.having("picked"), ["q3"]);
	for (const [key, n] of [["ArrowUp", 2], ["ArrowUp", 1], ["ArrowUp", 1], ["End", 3], ["ArrowDown", 3], ["ArrowUp", 2]]) {
		assert.equal(v.edit.key(key), true);
		assert.equal(v.line, PICKING(n, 3), key);
	}
	assert.equal(v.box, "draft"); // still what was written
	assert.equal(v.edit.key("Enter"), true);
	assert.equal(v.box, "q2");
	assert.equal(v.line, EDITING);
	assert.equal(v.edit.item.key, "q2");
	assert.deepEqual(v.having("picked"), ["q2"]);
	assert.deepEqual(v.having("after-edit"), ["a2", "q3", "a3"]);
});

test("Esc leaves the picking, then the edit, and gives the draft back", () => {
	const v = chat();
	v.edit.pick();
	assert.equal(v.edit.key("Escape"), true);
	assert.equal(v.edit.picking, false);
	assert.equal(v.line, "");
	v.edit.begin(v.items[0]);
	assert.equal(v.edit.key("Escape"), false); // no longer a key of the picking: the box asks end()
	assert.equal(v.edit.end(), true);
	assert.equal(v.box, "draft");
	assert.equal(v.edit.item, null);
	assert.deepEqual([...v.having("picked"), ...v.having("after-edit")], []);
	assert.equal(v.edit.end(), false); // the next Esc stops the run
});

test("typing ends the picking and the key is typed", () => {
	const v = chat();
	v.edit.pick();
	assert.equal(v.edit.key("Shift"), true); // on the way to a capital: nothing yet
	assert.equal(v.edit.key("H"), false);
	assert.equal(v.edit.picking, false);
	assert.equal(v.box, "draft");
});

test("another message in the middle of an edit keeps the first draft aside", () => {
	const v = chat();
	v.edit.begin(v.items[0]);
	v.edit.begin(v.items[2]);
	assert.equal(v.box, "q2");
	v.edit.end();
	assert.equal(v.box, "draft");
});

test("a message that arrived live is looked up at once, and found after a reload of the history", async () => {
	const v = chat();
	v.edit.begin(v.items[4]);
	assert.deepEqual(v.asked, ["q3"]);
	await Promise.resolve();
	v.items = v.items.map((i) => ({ ...i, key: `new-${i.key}` }));
	v.classes.clear(); // the new history is drawn with new elements
	assert.equal(v.edit.item.key, "new-q3");
	v.edit.mark();
	assert.deepEqual(v.having("after-edit"), ["new-a3"]);
});

test("a chat without a message of the user has nothing to pick", () => {
	const v = chat();
	v.items = [];
	assert.equal(v.edit.pick(), false);
	assert.equal(v.line, "");
});

test("deleting a message does not assume a second server", async (t) => {
	globalThis.matchMedia ??= () => ({ matches: false });
	const { ChatView } = await import("../dist/chatview.js");
	const was = globalThis.window;
	t.after(() => { globalThis.window = was; });
	let prompt;
	globalThis.window = { confirm(text) { prompt = text; return false; } };
	const view = { chatID: "c1", stream: {}, canBranch: () => true };
	await ChatView.prototype.deleteMessage.call(view, chat().items[0]);
	assert.match(prompt, /tool results/);
	assert.doesNotMatch(prompt, /both servers/);
});

// The view's side of sending an edit: Esc while the server makes the
// branch must keep the text from going out.
test("a cancelled edit is not sent when the branch arrives later", async (t) => {
	globalThis.matchMedia ??= () => ({ matches: false });
	const { ChatView } = await import("../dist/chatview.js");
	const was = globalThis.fetch;
	document.querySelector = () => document.createElement("div"); // where a toast goes
	t.after(() => { globalThis.fetch = was; delete document.querySelector; });
	for (const cancel of [false, true]) {
		const v = chat();
		const opened = [];
		globalThis.fetch = async () => {
			if (cancel) v.edit.end();
			return new Response(JSON.stringify({ chat: { id: "c9" }, text: "q1" }), { headers: { "Content-Type": "application/json" } });
		};
		v.edit.begin(v.items[0]);
		const view = { chatID: "c1", bot: { id: "b" }, editing: v.edit, entriesOf: async (i) => i.entries,
			host: { openBranch: (...a) => opened.push(a[1]), refreshLists() {} } };
		await ChatView.prototype.branch.call(view, v.items[0], { text: "changed", attachments: [] });
		assert.deepEqual(opened, cancel ? [] : ["c9"]);
		assert.equal(v.box, "draft");
	}
});

test("a first message that cannot be sent goes back with its files", async () => {
	const { ChatView } = await import("../dist/chatview.js");
	const back = [];
	const view = { create: async () => false, composer: { insert: (text) => back.push([text, []]), restore: (...a) => back.push(a) } };
	const photo = { id: "up1", name: "cat.png", kind: "image" };
	await ChatView.prototype.post.call(view, "what is this", [photo], false);
	assert.deepEqual(back, [["what is this", [photo]]]);
});
