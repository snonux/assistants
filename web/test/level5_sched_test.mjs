// What 0.4.4 brought to scheduled tasks in the web UI, as far as it is
// logic: the model of a task and its picker, the /tasks command and
// the address it opens, and the words of the past runs.
import assert from "node:assert/strict";
import { test } from "node:test";

const sched = await import("../dist/schedules.js");
const { api } = await import("../dist/api.js");

const ZONE = "Europe/Sofia";
const MODELS = [
	{ id: "ollama-cloud/gemma", name: "Gemma", available: true },
	{ id: "ollama-cloud/kimi", name: "Kimi K3", available: true },
	{ id: "openrouter/q", name: "Q", available: false, reason: "The server has no API key for openrouter." },
];
const stored = { id: "s1", bot: "b1", title: "News", prompt: "What is new?", rule: { kind: "daily", time: "07:30" }, summary: "Daily at 07:30", enabled: true, keep: 30 };
const form = { title: "News", prompt: "What is new?", form: sched.formOf(stored.rule, ZONE), keep: 30, enabled: true };

test("the picker starts with the bot's default, named with the bot's present model", () => {
	const opts = sched.modelOptions(MODELS, "ollama-cloud/gemma", "");
	assert.deepEqual(opts[0], { value: "", label: "Bot's default (currently Gemma)", disabled: false });
	assert.deepEqual(opts.map((o) => o.value), ["", "ollama-cloud/gemma", "ollama-cloud/kimi", "openrouter/q"]);
	// A model without a key says why and cannot be chosen.
	assert.deepEqual(opts[3], { value: "openrouter/q", label: "Q: The server has no API key for openrouter.", disabled: true });
	// A bot whose model the list does not know is named by its id; none at all is just the default.
	assert.equal(sched.modelOptions(MODELS, "x/y", "")[0].label, "Bot's default (currently x/y)");
	assert.equal(sched.modelOptions(MODELS, "", "")[0].label, "Bot's default");
});

test("a task's own model stays in the picker when the server has lost it", () => {
	const gone = sched.modelOptions(MODELS, "ollama-cloud/gemma", "old/model");
	assert.deepEqual(gone.at(-1), { value: "old/model", label: "old/model (no longer available)", disabled: false });
	// One that lost its key is still the task's: not disabled, or the select could not show it.
	assert.equal(sched.modelOptions(MODELS, "ollama-cloud/gemma", "openrouter/q")[3].disabled, false);
});

test("an edit sends the model only when it changed, and \"\" to go back to the default", () => {
	assert.deepEqual(sched.changedFields(stored, { ...form, model: "" }, ZONE), {});
	assert.deepEqual(sched.changedFields(stored, { ...form, model: "ollama-cloud/kimi" }, ZONE), { model: "ollama-cloud/kimi" });
	const own = { ...stored, model: "ollama-cloud/kimi" };
	assert.deepEqual(sched.changedFields(own, { ...form, model: "ollama-cloud/kimi" }, ZONE), {});
	assert.deepEqual(sched.changedFields(own, { ...form, model: "" }, ZONE), { model: "" });
	// An older server: the editor has no picker, and nothing is sent.
	assert.deepEqual(sched.changedFields(own, form, ZONE), {});
	assert.match(sched.NO_TASK_MODEL, /too old/);
});

test("/tasks, /scheduled and /cron are read by the page; anything else is the bot's", () => {
	assert.deepEqual(sched.taskCommand("/tasks"), { all: false });
	assert.deepEqual(sched.taskCommand(" /Scheduled "), { all: false });
	assert.deepEqual(sched.taskCommand("/cron"), { all: false });
	assert.deepEqual(sched.taskCommand("/tasks all"), { all: true });
	assert.deepEqual(sched.taskCommand("/cron ALL"), { all: true });
	for (const text of ["/tasks for today", "/tasks all of them", "/task", "tasks", "/tasksall", "what are my /tasks"]) assert.equal(sched.taskCommand(text), null, text);
});

test("the overview's address: this bot's tasks, all with the way back, or all", () => {
	assert.equal(sched.tasksHash("b1", false), "#/b/b1/schedules");
	assert.equal(sched.tasksHash("b1", true), "#/schedules/b1");
	assert.equal(sched.tasksHash(undefined, true), "#/schedules");
});

test("a past run in words: when, how, the model, how long", () => {
	const run = { at: "2026-12-19T05:30:02Z", finished: "2026-12-19T05:30:43Z", status: "ok", model: "ollama-cloud/kimi", chat: "c1" };
	assert.equal(sched.runLine(run, MODELS, ZONE, "en-GB"), "Sat 19 Dec, 07:30: worked · Kimi K3 · 41 s");
	// A run that was not started has neither a model nor an end.
	assert.equal(sched.runLine({ at: run.at, status: "skipped" }, MODELS, ZONE, "en-GB"), "Sat 19 Dec, 07:30: skipped");
	assert.equal(sched.runLine({ ...run, status: "failed", model: "gone/model", finished: undefined }, MODELS, ZONE, "en-GB"), "Sat 19 Dec, 07:30: failed · gone/model");
	assert.equal(sched.durationText({ at: run.at, finished: "2026-12-19T05:32:07Z" }), "2 min 5 s");
	assert.equal(sched.durationText({ at: run.at, finished: "2026-12-19T06:33:07Z" }), "1 h 3 min");
	assert.equal(sched.durationText({ at: run.at, finished: "2026-12-19T05:00:00Z" }), ""); // a clock that went back
	assert.equal(sched.durationText({ at: run.at }), "");
});

test("the routes of the model and of the past runs", async () => {
	const calls = [];
	const real = globalThis.fetch;
	globalThis.fetch = async (url, init) => {
		calls.push([init?.method ?? "GET", String(url), init?.body ? JSON.parse(init.body) : undefined]);
		return new Response(JSON.stringify({ runs: [{ at: "2026-12-19T05:30:02Z", status: "ok" }] }), { status: 200, headers: { "Content-Type": "application/json" } });
	};
	try {
		const runs = await api.scheduleRuns("b1", "s 1");
		assert.equal(runs.length, 1);
		await api.putSchedule("b1", "s1", { model: "" });
		await api.createSchedule("b1", { prompt: "x", rule: { kind: "daily", time: "07:30" }, model: "ollama-cloud/kimi" });
	} finally {
		globalThis.fetch = real;
	}
	assert.deepEqual(calls[0].slice(0, 2), ["GET", "/api/bots/b1/schedules/s%201/runs"]);
	assert.deepEqual(calls[1], ["PUT", "/api/bots/b1/schedules/s1", { model: "" }]);
	assert.equal(calls[2][2].model, "ollama-cloud/kimi");
});
