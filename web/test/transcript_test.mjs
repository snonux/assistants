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

// --- which model gave which answer ---

const { modelLabel } = await import("../dist/transcript.js");
const by = (provider, model, ...content) => ({ role: "assistant", provider, model, content });
const picker = [{ id: "ollama-cloud/gemma4:31b-cloud", name: "gemma4 31B" }, { id: "ollama-cloud/kimi-k3:cloud", name: "kimi k3 2.8T" },
	{ id: "mac-studio-sim/qwen4-35b-a3b", name: "Qwen4 (sim)" }];

test("an answer carries its model, one for all its messages, in history and live", () => {
	const messages = [user("find it"), by("ollama-cloud", "gemma4:31b-cloud", { type: "text", text: "Looking. " }, call("c1", "web_search", { query: "x" })),
		result("c1", "found"), by("ollama-cloud", "gemma4:31b-cloud", { type: "text", text: "Here." }),
		user("and you?"), by("ollama-cloud", "kimi-k3:cloud", { type: "text", text: "Me too." })];
	const history = new Transcript();
	history.reset(messages.map((message, n) => ({ id: String(n), type: "message", timestamp: "", message })));
	const live = new Transcript();
	for (const m of messages) live.addMessage(m, true);
	for (const t of [history, live]) {
		const answers = t.items.filter((i) => i.role === "assistant");
		assert.equal(answers.length, 2); // the tool call in between does not split the first
		assert.deepEqual(answers.map((i) => modelLabel(i, picker)), ["gemma4 31B", "kimi k3 2.8T"]);
	}
});

test("the label is the picker's name, or the bare id of a model it does not know", () => {
	const item = (provider, model) => ({ role: "assistant", provider, model });
	assert.equal(modelLabel(item("mac-studio-sim", "qwen4-35b-a3b"), picker), "Qwen4 (sim)");
	// Written under another provider name: found by the model id alone.
	assert.equal(modelLabel(item("ollama", "gemma4:31b-cloud"), picker), "gemma4 31B");
	assert.equal(modelLabel(item("ollama-cloud", "gone:1b"), picker), "gone:1b");
	assert.equal(modelLabel(item(undefined, "gemma4:31b-cloud"), []), "gemma4:31b-cloud");
	// The same id under two providers and neither is the message's: no guess.
	assert.equal(modelLabel(item("x", "m"), [{ id: "a/m", name: "A" }, { id: "b/m", name: "B" }]), "m");
	assert.equal(modelLabel({ role: "assistant" }, picker), "");
	// A streamed answer has no model before its first message ends.
	const t = new Transcript();
	t.delta("text", "Hel");
	assert.equal(modelLabel(t.items[0], picker), "");
});

// --- speed and context size ---

const { answerFigures, speedText, shortCount, contextText } = await import("../dist/transcript.js");

test("an answer's figures: all tokens over all writing time, the first request's wait", () => {
	const requests = [
		{ ttft_ms: 800, duration_ms: 2800, output_tokens: 80, tokens_per_second: 40, prefill_tokens_per_second: 1900, context_tokens: 1600 },
		{ ttft_ms: 300, duration_ms: 1300, output_tokens: 20, tokens_per_second: 20, prefill_tokens_per_second: 500, context_tokens: 1700 },
	];
	const f = answerFigures(requests);
	assert.equal(f.tokens, 100);
	assert.ok(Math.abs(f.speed - 100 / 3) < 1e-9); // 100 tokens in 2 s + 1 s
	assert.equal(speedText(requests), "33 tok/s · first token 0.8 s · prefill 1.9k tok/s");
});

test("figures that are not known are not shown", () => {
	assert.equal(speedText(undefined), "");
	assert.equal(speedText([]), "");
	// From the history: no first token, so no prefill either.
	assert.equal(speedText([{ duration_ms: 4000, output_tokens: 120, tokens_per_second: 30, context_tokens: 1720 }]), "30 tok/s");
	assert.equal(speedText([{ duration_ms: 700 }]), "");
	assert.equal(speedText([{ ttft_ms: 1200, duration_ms: 1200 }]), "first token 1.2 s");
	assert.equal(speedText([{ duration_ms: 2000, output_tokens: 9, tokens_per_second: 4.5 }]), "4.5 tok/s");
});

test("token counts are written short", () => {
	assert.deepEqual([950, 1000, 1940, 12345, 128000, 262144, 999999, 1048576].map(shortCount), ["950", "1k", "1.9k", "12.3k", "128k", "262k", "1M", "1M"]);
	assert.equal(contextText(12345, 128000), "12.3k / 128k (10%)");
	assert.equal(contextText(12345, undefined), "12.3k tokens");
	assert.equal(contextText(undefined, 128000), "");
});

test("the context size is the newest answer's, unknown after a compaction", () => {
	const answer = (text, context_tokens) => ({ role: "assistant", content: [{ type: "text", text }], stats: { context_tokens, output_tokens: 5 } });
	const entries = [user("a"), answer("one", 1000), user("b"), answer("two", 2500)].map((message, n) => ({ id: String(n), type: "message", timestamp: "", message }));
	const t = new Transcript();
	assert.equal(t.context, undefined);
	t.reset(entries);
	assert.equal(t.context, 2500);
	assert.deepEqual(t.items[3].requests, [{ context_tokens: 2500, output_tokens: 5 }]);
	t.addMessage(answer("three", 3100), true);
	assert.equal(t.context, 3100);
	t.note("Earlier messages were summarised to make room.", "compaction"); // compaction_end
	assert.equal(t.context, undefined);
	t.addMessage(answer("four", 900), true);
	assert.equal(t.context, 900);
	// A history that ends in a compaction: unknown until the next answer.
	t.reset([...entries, { id: "c", type: "compaction", timestamp: "", summary: "s" }]);
	assert.equal(t.context, undefined);
	t.reset([]);
	assert.equal(t.context, undefined);
});

test("a changed thinking level is remembered and said in a quiet line", async () => {
	const { Transcript } = await import("../dist/transcript.js");
	const t = new Transcript();
	assert.equal(t.thinking, undefined);
	t.setThinking("high");
	t.setThinking("off");
	t.setThinking(""); // nothing said, nothing changed
	assert.equal(t.thinking, "off");
	assert.deepEqual(t.items.map((i) => `${i.role}:${i.noteKind}:${i.text}`), ["note:info:Thinking: high", "note:info:Thinking: Off (fastest)"]);
});

test("a budget error is shown once, in plain words", () => {
	const t = new Transcript();
	t.addMessage(user("hello"), true);
	const err = { role: "assistant", content: [], stopReason: "error", errorMessage: '429: {"message":"the daily LLM budget of this server is used up"}' };
	t.addMessage(err, true);
	t.settle(false);
	t.addMessage(err, true); // pi's retry, the same refusal
	assert.equal(t.items.filter((i) => i.role === "assistant").length, 1);
	assert.equal(t.items[1].error, "The daily LLM budget of this server is used up.");
	assert.equal(t.hasBudgetError, true);
	t.addMessage({ role: "assistant", content: [{ type: "text", text: "later" }], stopReason: "stop" }, true);
	assert.equal(t.hasBudgetError, false, "a later answer ends the budget phase");
});

test("two answers stay two when the question between them was deleted", () => {
	const t = new Transcript();
	const ended = (text) => ({ ...assistant({ type: "text", text }), stopReason: "stop" });
	t.reset([user("q1"), { ...assistant({ type: "text", text: "Looking. " }, call("c1", "web_search", { query: "x" })), stopReason: "toolUse" },
		result("c1", "found"), ended("a1"), ended("a2")].map((message, n) => ({ id: `e${n}`, type: "message", timestamp: "", message })));
	assert.deepEqual(shape(t), ["user:q1", "assistant:Looking. [web_search:done]a1", "assistant:a2"]);
	assert.deepEqual(t.items.map((i) => i.entries), [["e0"], ["e1", "e3"], ["e4"]]); // what a deletion sends
});
