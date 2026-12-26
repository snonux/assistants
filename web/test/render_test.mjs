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

test("a finished answer names its model in its foot, a live one not yet", () => {
	// A tool call for a body: the test's DOM cannot draw Markdown.
	const answer = (live) => ({ ...fetched("https://example.org/"), live, model: "m" });
	const named = { ...actions, answeredBy: () => "gemma4 31B" };
	const done = renderItem(answer(false), bot, named);
	assert.equal(done.textContent.split("gemma4 31B").length - 1, 1);
	assert.ok(!renderItem(answer(true), bot, named).textContent.includes("gemma4 31B"));
	assert.ok(!renderItem(answer(false), bot, actions).textContent.includes("gemma4"));
});

test("a sent message can be asked again and copied; one on its way cannot", () => {
	const mine = (state) => ({ key: "u1", role: "user", text: "What is 2 + 2?", attachments: [], parts: [], state });
	const labels = (n) => [n.attrs?.["aria-label"], ...(n.children ?? []).flatMap(labels)].filter(Boolean);
	const asking = { ...actions, askAgain() {} };
	assert.deepEqual(labels(renderItem(mine(undefined), bot, asking)), ["Ask again", "Copy message"]);
	// A view that cannot send (no askAgain) still lets the text be copied.
	assert.deepEqual(labels(renderItem(mine(undefined), bot, actions)), ["Copy message"]);
	for (const state of ["sending", "queued", "failed"]) assert.deepEqual(labels(renderItem(mine(state), bot, asking)), [], state);
	// A picture without words: nothing to copy, but it can be asked again.
	const photo = { ...mine(undefined), text: "", attachments: [{ id: "f1", name: "meal.jpg", kind: "image" }] };
	assert.deepEqual(labels(renderItem(photo, bot, asking)), ["Ask again"]);
});

test("the worklog stands open while the answer is written and folds after it", async () => {
	const { keepOpen } = await import("../dist/fold.js");
	const { find } = await import("./fakedom.mjs");
	const call = (id, name, args, state, output = "") => ({ kind: "tool", call: { id, name, args, state, output } });
	const answer = (live) => renderItem({ key: "a1", role: "assistant", text: "", attachments: [], live, parts: [
		call("c1", "web_search", { query: "tides" }, "done", "1. a page"),
		call("c2", "research_note", { text: "High water at noon." }, live ? "running" : "done"),
	] }, bot, actions);
	const tools = (el) => find(el, "details.tools")[0];
	const live = answer(true);
	assert.ok(tools(live).open);
	assert.ok(live.textContent.includes("High water at noon."));
	assert.equal(find(find(live, ".tool-list")[0], ".spinner").length, 1, "the step that runs is marked");
	// Nobody touched it: it folds with the end of the answer.
	const done = answer(false);
	keepOpen(live, done);
	assert.ok(!tools(done).open);
	// What the user closed stays closed, and a result that was opened open.
	const result = (el) => find(el, "details").find((d) => d.dataset.fold === "result:c1");
	tools(live).open = false;
	result(live).open = true;
	const next = answer(true);
	keepOpen(live, next);
	assert.deepEqual([tools(next).open, result(next).open], [false, true]);
});

test("delete is offered only on saved selectable messages", () => {
 const item = { key: "u", role: "user", text: "question", entries: ["id"], attachments: [], parts: [] };
 const enabled = { ...actions, deleteMessage() {}, canBranch: () => true };
 assert.ok(renderItem(item, bot, enabled).querySelector(".delete-message"));
 assert.equal(renderItem(item, bot, { ...enabled, canBranch: () => false }).querySelector(".delete-message"), null);
});
