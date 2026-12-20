// The words of a chat are the reference for the Android app and the
// terminal client, which copy them. This pins them: a rewording fails
// here first and is then made in all three clients, or not at all.
import assert from "node:assert/strict";
import { test } from "node:test";

const t = await import("../dist/texts.js");

test("the texts of a waiting message", () => {
	assert.equal(t.SENDING, "Sending…");
	assert.equal(t.QUEUED, "Queued: read after the current step");
	assert.equal(t.NOT_SENT, "Not sent.");
	assert.deepEqual([t.RETRY, t.DISCARD, t.ASK_AGAIN], ["Retry", "Discard", "Ask again"]);
});

test("the status texts", () => {
	assert.equal(t.WAKING, "Waking up…");
	assert.equal(t.THINKING, "Thinking…");
	assert.equal(t.SUMMARISING, "Summarising earlier messages…");
	assert.equal(t.STOP_PENDING, "Stopping as soon as the connection is back…");
	assert.equal(t.providerBusy(2, 3, 8), "The provider is busy. Retry 2 of 3 in 8 s…");
	assert.equal(t.readingConversation("24"), "Reading the conversation, about 24 s…");
	assert.deepEqual(["web_search", "web_fetch", "bash", "write", "edit", "read", "other"].map(t.toolPhase),
		["Searching the web…", "Reading a page…", "Running a command…", "Writing…", "Writing…", "Reading a file…", "Working…"]);
});

test("the model-switch question", () => {
	assert.equal(t.switchTitle("Gemma"), "Switch to Gemma?");
	assert.deepEqual(t.switchChoices("Gemma"), [
		{ id: "continue", label: "Continue this conversation", hint: "Gemma takes over and reads everything said so far." },
		{ id: "fresh", label: "Start fresh", hint: "Gemma starts with an empty context in a new chat. The messages so far stay on screen." },
	]);
	assert.equal(t.earlierConversation("Gemma"), "Earlier conversation with Gemma, not in the context");
});

test("the lines in a conversation", () => {
	assert.equal(t.COMPACTED, "Earlier messages were summarised to make room.");
	assert.equal(t.NO_ANSWER + t.ASK_AGAIN, "No answer: it was interrupted. Ask again");
	assert.equal(t.RECONNECTING, "Reconnecting… the answer keeps being written on the server.");
	assert.equal(t.CLEARED, "Conversation cleared");
	assert.equal(t.STOPPED, "Stopped");
});

test("the thinking levels and their note", () => {
	assert.deepEqual(t.THINKING_LEVELS, ["off", "minimal", "low", "medium", "high"]);
	assert.equal(t.thinkingNote("high"), "Thinking: high");
	assert.equal(t.thinkingNote("off"), "Thinking: Off (fastest)");
});

test("a budget refusal is one plain sentence, not raw JSON", () => {
	assert.equal(t.budgetError('429: {"message":"the daily LLM budget of this server is used up"}'), t.BUDGET_USED);
	assert.equal(t.budgetError("the daily LLM budget of this server is used up"), t.BUDGET_USED);
	assert.equal(t.budgetError('429: {"message":"the daily spending limit of this server is reached: models that are billed per request answer again tomorrow"}'), t.SPENDING_LIMIT);
	assert.equal(t.budgetError("some other provider error"), "");
});

test("a budget error can carry the reset time", () => {
	assert.equal(t.budgetWithReset(t.BUDGET_USED, ""), t.BUDGET_USED);
	assert.equal(t.budgetWithReset(t.BUDGET_USED, "not a time"), t.BUDGET_USED);
	assert.equal(t.budgetWithReset("other", "2026-12-20T02:00:00Z"), "other");
	assert.match(t.budgetWithReset(t.BUDGET_USED, "2026-12-20T02:00:00Z"), /^Today's budget is used up\. It resets at .+\.$/);
});

test("a spending-limit error can carry the reset time", () => {
	assert.equal(t.budgetWithReset(t.SPENDING_LIMIT, ""), t.SPENDING_LIMIT);
	assert.equal(t.budgetWithReset(t.SPENDING_LIMIT, "not a time"), t.SPENDING_LIMIT);
	const shown = t.budgetWithReset(t.SPENDING_LIMIT, "2026-12-20T02:00:00Z");
	assert.match(shown, /^The daily spending limit of this server is reached: models that are billed per request answer again tomorrow\. It resets at .+\.$/);
	assert.equal(shown.includes("Today's budget is used up"), false);
});
