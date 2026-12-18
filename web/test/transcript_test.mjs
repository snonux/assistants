// The transcript reducer: history and live events must give the same
// picture, and a sent message must show exactly once.
import assert from "node:assert/strict";
import { test } from "node:test";
import "./fakedom.mjs";

const { Transcript, summarise, toolLabel, memoryFile } = await import("../dist/transcript.js");

const user = (text, attachments) => ({ role: "user", content: [{ type: "text", text }], attachments });
const assistant = (...content) => ({ role: "assistant", content });
const call = (id, name, args) => ({ type: "toolCall", id, name, arguments: args });
const result = (id, text, isError = false) => ({ role: "toolResult", toolCallId: id, content: [{ type: "text", text }], isError });
const shape = (t) => t.items.map((i) => `${i.role}:${i.text || i.parts.map((p) => (p.kind === "tool" ? `[${p.call.name}:${p.call.state}]` : p.text)).join("")}`);

test("history and live give the same transcript", () => {
	const messages = [user("find it"), assistant({ type: "text", text: "Looking. " }, call("c1", "web_search", { query: "x" })),
		result("c1", "found"), assistant({ type: "text", text: "Here it is." })];
	const fromHistory = new Transcript();
	fromHistory.reset(messages.map((message, n) => ({ id: String(n), type: "message", timestamp: "", message })));

	const live = new Transcript();
	live.addPending("id-1", "find it", []);
	live.addMessage(messages[0], true);
	live.delta("text", "Look");
	live.delta("text", "ing. ");
	live.toolStart("c1", "web_search", { query: "x" });
	live.addMessage(messages[1], true);
	live.toolEnd("c1", "found", false);
	live.delta("text", "Here it is.");
	live.addMessage(messages[3], true);
	live.settle(false);
	assert.deepEqual(shape(live), shape(fromHistory));
	assert.deepEqual(shape(live), ["user:find it", "assistant:Looking. [web_search:done]Here it is."]);
});

test("a sent message shows once, whatever order ack and echo come in", () => {
	const t = new Transcript();
	t.addPending("id-1", "hello", []);
	t.pending("id-1").state = undefined; // the ack: started
	t.addMessage(user("hello"), true); // the echo
	assert.equal(t.items.length, 1);
	assert.equal(t.items[0].clientID, undefined);
	// The same text sent again later is a new message.
	t.addMessage(user("hello"), true);
	assert.equal(t.items.length, 2);
});

test("a prompt template comes back expanded and is still one bubble", () => {
	const t = new Transcript();
	t.addPending("id-1", "/nutrition", []);
	// Another client's message with the same id scheme is not ours.
	t.addMessage(user("somebody else"), true, "id-9");
	t.addMessage(user("Estimate the calories of the attached meal, as a table."), true, "id-1");
	assert.deepEqual(shape(t), ["user:somebody else", "user:/nutrition"]);
	assert.equal(t.items[1].clientID, undefined);
});

test("a queued message moves behind the answer when it is delivered", () => {
	const t = new Transcript();
	t.addMessage(user("first"), true);
	t.delta("text", "working");
	t.addPending("id-2", "second", []);
	t.pending("id-2").state = "queued";
	t.addMessage(assistant({ type: "text", text: "working" }), true);
	t.addMessage(user("second"), true);
	assert.deepEqual(shape(t), ["user:first", "assistant:working", "user:second"]);
	t.addPending("id-3", "third", []);
	t.pending("id-3").state = "queued";
	t.dropQueued();
	assert.equal(t.items.length, 3);
});

test("interrupted and failed turns", () => {
	const t = new Transcript();
	t.reset([{ id: "1", type: "message", timestamp: "", message: user("anyone?") }]);
	assert.equal(t.unanswered()?.text, "anyone?");
	t.delta("text", "half an ans");
	t.fail("The assistant stopped unexpectedly.");
	assert.equal(t.items[1].error, "The assistant stopped unexpectedly.");
	assert.equal(t.items[1].live, false);
	assert.equal(t.unanswered(), undefined);
});

test("tool labels read like sentences", () => {
	const label = (name, args) => toolLabel({ id: "x", name, args, state: "done", output: "" });
	assert.equal(label("web_search", { query: "go 1.27" }).detail, "go 1.27");
	assert.equal(label("web_fetch", { url: "https://www.go.dev/doc/" }).detail, "go.dev/doc/");
	assert.equal(label("write", { path: "/home/agent/bots/b/memory/family.md" }).verb, "Remembered");
	assert.equal(label("edit", { path: "MEMORY.md" }).memory, "MEMORY.md");
	assert.equal(label("write", { path: "notes/memory-of-water.md" }).verb, "Wrote");
	assert.equal(label("bash", { command: "assistants bots search Ada passport" }).verb, "Asked the other bots");
	assert.equal(memoryFile("memory/a/b.md"), "");
	const calls = [["web_search", {}], ["web_fetch", { url: "https://a.b" }], ["web_fetch", { url: "https://c.d" }], ["bash", { command: "ls" }]]
		.map(([name, args]) => ({ id: "x", name, args, state: "done", output: "" }));
	assert.equal(summarise(calls), "Searched the web · read 2 pages · ran 1 command");
});

test("stop gives back only the messages this client queued", () => {
	const t = new Transcript();
	t.addMessage(user("somebody else's, queued on a phone"), true);
	t.addPending("id-1", "mine, queued", []);
	t.pending("id-1").state = "queued";
	t.addPending("id-2", "mine, not acked yet", []);
	const back = t.dropQueued();
	assert.deepEqual(back.map((i) => i.text), ["mine, queued"]);
	assert.deepEqual(shape(t), ["user:somebody else's, queued on a phone", "user:mine, not acked yet"]);
	// Nothing of this client was queued: nothing comes back.
	assert.deepEqual(t.dropQueued(), []);
});

test("history items know their entries, for a search hit to find them", () => {
	const t = new Transcript();
	const messages = [user("find it"), assistant({ type: "text", text: "Looking. " }, call("c1", "web_search", { query: "x" })),
		result("c1", "found"), assistant({ type: "text", text: "Here it is." }), user("thanks")];
	t.reset(messages.map((message, n) => ({ id: `e${n}`, type: "message", timestamp: "", message })));
	assert.equal(t.byEntry("e0"), t.items[0]);
	assert.equal(t.byEntry("e1"), t.items[1]);
	assert.equal(t.byEntry("e3"), t.items[1]); // one answer, several entries
	assert.equal(t.byEntry("e4"), t.items[2]);
	assert.equal(t.byEntry("nope"), undefined);
	assert.equal(t.byEntry(""), undefined);
});

test("a malformed address in a tool call is shown, not thrown", () => {
	for (const url of ["http://", "https://exa mple.org/x", "https://[::1"]) {
		const label = toolLabel({ id: "c", name: "web_fetch", args: { url }, state: "done", output: "" });
		assert.equal(label.detail, url);
		assert.equal(label.host, "");
	}
	assert.equal(toolLabel({ id: "c", name: "web_fetch", args: { url: "https://www.example.org/a" }, state: "done", output: "" }).host, "example.org");
});

test("a fresh start keeps the earlier messages for the screen only", async () => {
	const { carryOver } = await import("../dist/transcript.js");
	const t = new Transcript();
	t.addMessage(user("hello"), true);
	t.delta("text", "half an ans"); // still being written
	t.addPending("id-1", "never confirmed", []);
	const kept = carryOver(t.items, "old1-", "Earlier conversation with Model A, not in the context");
	assert.deepEqual(kept.map((i) => `${i.role}:${i.text || i.parts.map((p) => p.text).join("")}`),
		["user:hello", "assistant:half an ans", "note:Earlier conversation with Model A, not in the context"]);
	assert.equal(kept[2].noteKind, "divider");
	assert.ok(kept.every((i) => i.key.startsWith("old1-") && !i.live && i.clientID === undefined));
	// The originals are untouched, and the keys cannot meet a new transcript's.
	assert.equal(t.items[1].live, true);
	const fresh = new Transcript();
	fresh.addMessage(user("again"), true);
	assert.ok(!kept.some((i) => i.key === fresh.items[0].key));
});
