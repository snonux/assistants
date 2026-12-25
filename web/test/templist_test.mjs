import assert from "node:assert/strict";
import { test } from "node:test";
import "./fakedom.mjs";

const { countTemporary, tempListDialog } = await import("../dist/templist.js");
const { noteOpenTemporary, openTemporary } = await import("../dist/temp.js");
const { menuButton } = await import("../dist/dom.js");

const settle = () => new Promise(setImmediate);

test("the open chat menu updates after the temporary count comes back", async (t) => {
	noteOpenTemporary([]);
	let answer;
	t.mock.method(globalThis, "fetch", () => new Promise((resolve) => { answer = resolve; }));
	const prototype = Object.getPrototypeOf(document.createElement("button"));
	prototype.focus = function () { document.activeElement = this; };
	prototype.contains = function (node) { return !!node && (this === node || this.children.some((c) => c.contains?.(node))); };
	document.addEventListener = document.removeEventListener = () => {};
	t.after(() => {
		delete prototype.focus;
		delete prototype.contains;
		delete document.activeElement;
		delete document.addEventListener;
		delete document.removeEventListener;
	});

	const item = (label, cls) => ({ label, cls, run() {} });
	const wrap = menuButton("Chat menu", "chat-menu-button", () => [
		item("Print chat", "print-chat"),
		...(openTemporary() ? [item("Temporary chats…", "temp-list")] : []),
	], countTemporary);
	const button = wrap.querySelector(".chat-menu-button");
	button.click();
	assert.equal(wrap.querySelector(".menu .temp-list"), null);
	answer({ ok: true, status: 200, text: async () => '{"chats":[{"id":"t1"}]}' });
	await settle();
	assert.equal(wrap.querySelector(".menu .temp-list")?.textContent, "Temporary chats…");
	assert.equal(document.activeElement, wrap.querySelector(".menu .print-chat"));
	button.click();
});

test("a late count cannot put ended temporary chats back in the menu", async (t) => {
	noteOpenTemporary([{ id: "old" }]);
	const replies = [];
	t.mock.method(globalThis, "fetch", () => new Promise((resolve) => replies.push(resolve)));
	const old = countTemporary();
	const fresh = countTemporary();
	replies[1]({ ok: true, status: 200, text: async () => '{"chats":[]}' });
	assert.equal(await fresh, true);
	replies[0]({ ok: true, status: 200, text: async () => '{"chats":[{"id":"ended"}]}' });
	await old;
	assert.equal(openTemporary(), 0);
});

for (const [label, selector, target] of [
	["End", ".temp-row-end", "/api/bots/b1/chats/t1"],
	["End all", ".temp-end-all", "/api/temporary"],
]) {
	test(`${label} waits for confirmation and cancel leaves chats open`, async (t) => {
		const body = document.createElement("body");
		const prototype = Object.getPrototypeOf(body);
		prototype.showModal = () => {};
		prototype.close = () => {};
		t.after(() => { delete prototype.showModal; delete prototype.close; });
		document.body = body;
		document.querySelector = (query) => body.querySelector(query);
		const deleted = [];
		let chats = [{ id: "t1", bot: "b1", bot_name: "Ada", name: "Temporary chat" }];
		t.mock.method(globalThis, "fetch", async (path, init = {}) => {
			if (init.method === "DELETE") {
				deleted.push(path);
				chats = [];
			}
			return { ok: true, status: 200, text: async () => JSON.stringify({ chats, ended: 1 }) };
		});
		t.mock.timers.enable({ apis: ["setTimeout"] });
		tempListDialog({ api: 4, navigate: () => assert.fail("unexpected navigation") });
		await settle();
		assert.equal(openTemporary(), 1);
		body.querySelector(selector).click();
		assert.deepEqual(deleted, [], "no request before confirmation");
		const cancel = body.querySelector("dialog.confirm button");
		assert.ok(cancel, "a confirmation offers Cancel");
		cancel.click();
		await settle();
		assert.deepEqual(deleted, [], "cancel leaves chats alone");
		assert.equal(openTemporary(), 1);
		body.querySelector(selector).click();
		body.querySelector("dialog.confirm button.danger").click();
		await settle();
		assert.deepEqual(deleted, [target]);
		assert.equal(openTemporary(), 0, "the menu count follows the updated list");
	});
}
