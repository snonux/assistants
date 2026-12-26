import assert from "node:assert/strict";
import { test } from "node:test";
import "./fakedom.mjs";

globalThis.matchMedia = () => ({ matches: false });
globalThis.innerHeight = 800;
const saved = new Map();
globalThis.localStorage = { getItem: (k) => saved.get(k), setItem: (k, v) => saved.set(k, v) };
const { Composer } = await import("../dist/composer.js");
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
