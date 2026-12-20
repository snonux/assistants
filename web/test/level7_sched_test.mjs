// What API level 7 brought to scheduled tasks in the web UI, as far as
// it is logic: the thinking level of a task and its picker.
import assert from "node:assert/strict";
import { test } from "node:test";

const sched = await import("../dist/schedules.js");

const ZONE = "Europe/Sofia";
const stored = { id: "s1", bot: "b1", title: "News", prompt: "What is new?", rule: { kind: "daily", time: "07:30" }, summary: "Daily at 07:30", enabled: true, keep: 30 };
const form = { title: "News", prompt: "What is new?", form: sched.formOf(stored.rule, ZONE), keep: 30, enabled: true };

test("the thinking picker starts with the bot's default, named with the bot's present level", () => {
	const opts = sched.thinkingOptions("high", "");
	assert.deepEqual(opts[0], { value: "", label: "Bot's default (currently high)", disabled: false });
	assert.deepEqual(opts.map((o) => o.value), ["", "off", "minimal", "low", "medium", "high"]);
	assert.equal(opts[1].label, "Off (fastest)");
	assert.equal(sched.thinkingOptions("off", "")[0].label, "Bot's default (currently Off (fastest))");
	assert.equal(sched.thinkingOptions("", "")[0].label, "Bot's default");
});

test("an edit sends thinking only when it changed, \"\" to go back to the default, and \"off\" as a level", () => {
	assert.deepEqual(sched.changedFields(stored, { ...form, thinking: "" }, ZONE), {});
	assert.deepEqual(sched.changedFields(stored, { ...form, thinking: "off" }, ZONE), { thinking: "off" });
	assert.deepEqual(sched.changedFields(stored, { ...form, thinking: "low" }, ZONE), { thinking: "low" });
	const own = { ...stored, thinking: "off" };
	assert.deepEqual(sched.changedFields(own, { ...form, thinking: "off" }, ZONE), {});
	assert.deepEqual(sched.changedFields(own, { ...form, thinking: "" }, ZONE), { thinking: "" });
	// An older server: the editor has no picker, and nothing is sent.
	assert.deepEqual(sched.changedFields(own, form, ZONE), {});
	assert.match(sched.NO_TASK_THINKING, /too old/);
});

test("deep research edits only the command and works alongside thinking", () => {
	const prompt = sched.taskPrompt(stored.prompt, true);
	assert.equal(prompt, "/deepresearch What is new?");
	assert.equal(sched.taskPrompt(prompt, true), prompt);
	assert.deepEqual(sched.changedFields(stored, { ...form, prompt, thinking: "high" }, ZONE), { prompt, thinking: "high" });
	const { enabled, question } = sched.researchParts(prompt);
	assert.equal(enabled, true);
	assert.deepEqual(sched.changedFields({ ...stored, prompt }, { ...form, prompt: sched.taskPrompt(question, false) }, ZONE), { prompt: stored.prompt });
	assert.equal(sched.researchParts("/deepresearcher foo").enabled, false);
});
