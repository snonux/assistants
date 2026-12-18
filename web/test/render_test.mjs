// Drawing items: one that cannot be drawn must not take the chat down.
import assert from "node:assert/strict";
import { test } from "node:test";
import { dump } from "./fakedom.mjs";

const { renderItem } = await import("../dist/render.js");

const bot = { id: "b", name: "Bot", accent: "#4f6bed", avatar_version: 1 };
const actions = { retry() {}, discard() {}, openMemory() {} };
const fetched = (url) => ({ key: "a1", role: "assistant", text: "", attachments: [], live: false,
	parts: [{ kind: "tool", call: { id: "c1", name: "web_fetch", args: { url }, state: "done", output: "" } }] });

test("a web_fetch call with a malformed address draws", () => {
	for (const url of ["http://", "https://exa mple.org/x", "https://[::1", "http://%"]) {
		const out = dump(renderItem(fetched(url), bot, actions));
		assert.ok(out.includes("Read"), url);
		// No source chip for an address that is none.
		assert.ok(!out.includes(`<a href="${url}"`), url);
	}
});

test("a web_fetch call with a good address gets its source chip", () => {
	const out = dump(renderItem(fetched("https://www.example.org/page"), bot, actions));
	assert.ok(out.includes('<a href="https://www.example.org/page">'));
	assert.ok(out.includes("example.org</a>"));
});

test("the divider of a fresh start is a note", () => {
	const out = renderItem({ key: "d", role: "note", noteKind: "divider", text: "Earlier conversation with X, not in the context", attachments: [], parts: [] }, bot, actions);
	assert.ok(out.attrs.class.includes("divider"));
	assert.equal(out.textContent, "Earlier conversation with X, not in the context");
});

test("an item that cannot be drawn becomes one line, not an exception", async () => {
	const { safeItem } = await import("../dist/render.js");
	const broken = { key: "x", role: "assistant", text: "", attachments: [], parts: null };
	const quiet = console.error;
	console.error = () => {};
	try {
		assert.equal(safeItem(broken, bot, actions).textContent, "This message could not be shown.");
	} finally {
		console.error = quiet;
	}
});
