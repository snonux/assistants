import assert from "node:assert/strict";
import { test } from "node:test";
import "./fakedom.mjs";

globalThis.matchMedia = () => ({ matches: false });
globalThis.innerHeight = 800;
const saved = new Map();
globalThis.localStorage = { getItem: (k) => saved.get(k), setItem: (k, v) => saved.set(k, v) };
const { Composer } = await import("../dist/composer.js");
const { ChatView } = await import("../dist/chatview.js");
const { api } = await import("../dist/api.js");
const file = { id: "up1", name: "notes.txt", kind: "file" };

function composer(host = {}) {
	const box = new Composer({ draftKey: () => null, model: () => undefined, ...host });
	const area = box.el.querySelector("textarea");
	area.focus = area.setSelectionRange = () => {};
	return box;
}

test("cancelling an edit brings back the message and file returned by Stop", () => {
	const box = composer();
	box.fill("old question", []);
	box.restore("queued", [file]);
	box.giveBack();
	assert.equal(box.typed(), "queued");
	assert.equal(box.el.querySelector(".file-chip")?.title, file.name);
});

test("the original chat keeps the file returned by Stop across edit branch navigation", () => {
	const sent = [];
	const host = { draftKey: () => "draft:original" };
	const send = (text, files) => sent.push([text, files.map((f) => f.id)]);
	const box = composer({ ...host, sendEdit: send });
	box.set("draft");
	box.fill("old question", []);
	box.restore("queued", [file]);
	box.el.querySelector(".send").click();
	assert.deepEqual(sent, [["old question", []]]);
	box.giveBack();
	assert.equal(box.typed(), "draft\n\nqueued");
	assert.equal(box.el.querySelector(".file-chip")?.title, file.name);
	box.destroy();
	const branch = composer({ draftKey: () => "draft:branch" });
	assert.equal(branch.el.querySelector(".file-chip"), null);
	branch.destroy();
	const back = composer({ ...host, send });
	assert.equal(back.typed(), "draft\n\nqueued");
	assert.equal(back.el.querySelector(".file-chip")?.title, file.name);
	back.el.querySelector(".send").click();
	assert.deepEqual(sent[1], ["draft\n\nqueued", [file.id]]);
	back.destroy();
	assert.equal(composer(host).el.querySelector(".file-chip"), null);
});

test("a removed file stays gone after cancelling an edit and revisiting the chat", () => {
	const host = { draftKey: () => "draft:cancel" };
	const box = composer(host);
	box.fill("old question", []);
	box.restore("", [file]);
	box.giveBack();
	box.destroy();
	const back = composer(host);
	back.el.querySelector(".file-chip button").click();
	back.destroy();
	assert.equal(composer(host).el.querySelector(".file-chip"), null);
});

test("leaving during an edit keeps only the returned file with the saved draft", () => {
	const host = { draftKey: () => "draft:chat" };
	const box = composer(host);
	box.set("draft");
	box.fill("old question", [{ ...file, id: "up2", name: "old.txt" }]);
	box.restore("queued", []);
	box.restore("", [file]);
	box.destroy();
	const back = composer(host);
	assert.equal(back.typed(), "draft\n\nqueued");
	assert.deepEqual(back.el.querySelectorAll(".file-chip").map((c) => c.title), [file.name]);
});

test("a temporary chat keeps no returned files for the next composer", () => {
	const box = composer();
	box.restore("", [file]);
	box.destroy();
	assert.equal(composer().el.querySelector(".file-chip"), null);
});

// Keep the real in-place transitions and composer, without a stream or the message list.
function viewWithFile(bot, chatID, temporary) {
	const el = () => document.createElement("div");
	const view = Object.assign(Object.create(ChatView.prototype), {
		bot: { id: bot }, chatID, temporary, carried: [], fresh: 0,
		host: { navigate() {}, showSidebar() {} }, editing: { end() {} }, dock: { reset() {} },
		el: el(), endedEl: el(), tempEl: el(), banner: el(), subEl: el(), branchEl: el(), schedEl: el(),
		modelSelect: el(), thinkingSelect: el(), modelName: () => "first",
		drawThinking() {}, drawKind() {}, runState() {}, phase() {}, changed() {}, draw() {}, toBottom() {},
	});
	view.composer = composer({ draftKey: () => view.draftKey() });
	view.restore("queued", [file]);
	assert.equal(view.composer.el.querySelector(".file-chip")?.title, file.name);
	return view;
}

test("Back from an ended temporary chat leaves no temporary file in the ordinary draft", (t) => {
	t.mock.method(globalThis, "fetch", async () => Response.json([]));
	const view = viewWithFile("b1", "temp", true);
	view.ended("Ended");
	view.endedEl.querySelector(".temp-back").click();
	assert.equal(view.draftKey(), "draft:new:b1");
	assert.equal(view.composer.el.querySelector(".file-chip"), null);
	assert.equal(view.composer.typed(), "");
	view.composer.destroy();
	const back = composer({ draftKey: () => "draft:new:b1" });
	assert.equal(back.el.querySelector(".file-chip"), null);
	assert.equal(back.typed(), "");
});

test("a temporary file still being prepared cannot upload to the new ordinary draft", async (t) => {
	const uploads = [];
	t.mock.method(api, "upload", async (f, chat) => { uploads.push([f.name, chat]); return file; });
	let chat = "temp";
	const box = composer({ draftKey: () => chat ? null : "draft:new:b3", uploadChat: () => chat });
	box.addFiles([new File([], "first.txt")]);
	await Promise.resolve();
	assert.deepEqual(uploads, [["first.txt", "temp"]]);
	box.addFiles([new File([], file.name)]);
	chat = "";
	box.switchDraft(null);
	await new Promise(setImmediate);
	assert.deepEqual(uploads, [["first.txt", "temp"]]);
	assert.equal(box.el.querySelector(".file-chip"), null);
});

test("Start fresh restores the bot's draft and leaves the returned file in its original chat", () => {
	const host = { draftKey: () => "draft:new:b2" };
	const draft = composer(host);
	draft.restore("waiting", [{ ...file, id: "up2", name: "draft.txt" }]);
	draft.destroy();
	const view = viewWithFile("b2", "old", false);
	view.startFresh("next");
	assert.equal(view.draftKey(), "draft:new:b2");
	assert.deepEqual(view.composer.el.querySelectorAll(".file-chip").map((c) => c.title), ["draft.txt"]);
	assert.equal(view.composer.typed(), "waiting");
	view.composer.destroy();
	const original = composer({ draftKey: () => "draft:old" });
	assert.equal(original.el.querySelector(".file-chip")?.title, file.name);
	assert.equal(original.typed(), "queued");
	assert.equal(composer(host).el.querySelector(".file-chip")?.title, "draft.txt");
});
