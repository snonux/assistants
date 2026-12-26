import assert from "node:assert/strict";
import { test } from "node:test";
import "./fakedom.mjs";

globalThis.matchMedia = () => ({ matches: false });
globalThis.innerHeight = 800;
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

test("sending an edit leaves the returned message and file with the draft", () => {
	const sent = [];
	const box = composer({ sendEdit: (text, files) => sent.push([text, files]) });
	box.set("draft");
	box.fill("old question", []);
	box.restore("queued", [file]);
	box.el.querySelector(".send").click();
	assert.deepEqual(sent, [["old question", []]]);
	box.giveBack();
	assert.equal(box.typed(), "draft\n\nqueued");
	assert.equal(box.el.querySelector(".file-chip")?.title, file.name);
});

test("reloading during an edit keeps returned text with the saved draft", () => {
	const saved = new Map();
	globalThis.localStorage = { getItem: (k) => saved.get(k), setItem: (k, v) => saved.set(k, v) };
	const host = { draftKey: () => "draft:chat" };
	const box = composer(host);
	box.set("draft");
	box.fill("old question", []);
	box.restore("queued", []);
	box.restore("", [file]);
	box.destroy();
	assert.equal(composer(host).typed(), "draft\n\nqueued");
});
