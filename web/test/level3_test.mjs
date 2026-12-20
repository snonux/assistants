// What API level 3 brought to the web UI, as far as it is logic: the
// rule builder of scheduled tasks and the words of their list, clock
// times in the server's zone, the pictures in the usage line, the
// label of generate_image, file chips, the names of downloads, and
// the routes asked.
import assert from "node:assert/strict";
import { test } from "node:test";
import { find } from "./fakedom.mjs";

const sched = await import("../dist/schedules.js");
const { budgetLevel, budgetText } = await import("../dist/budget.js");
const { answerFiles, filesOf, summarise, toolLabel, Transcript } = await import("../dist/transcript.js");
const { api } = await import("../dist/api.js");
const { renderItem, signature } = await import("../dist/render.js");
const { saveName } = await import("../dist/lightbox.js");
const texts = await import("../dist/texts.js");

const ZONE = "Europe/Sofia";

test("a rule is built from the form with the fields of its kind only", () => {
	const form = { kind: "daily", time: "07:30", days: ["fri", "mon"], hours: 6, at: "2026-12-24T18:00" };
	assert.deepEqual(sched.ruleOf(form), { kind: "daily", time: "07:30" });
	// The days go out in the order of the week, whatever order they were pressed in.
	assert.deepEqual(sched.ruleOf({ ...form, kind: "weekdays" }), { kind: "weekdays", time: "07:30", days: ["mon", "fri"] });
	assert.deepEqual(sched.ruleOf({ ...form, kind: "hours" }), { kind: "hours", hours: 6 });
	// Without a zone: a clock time of the server's zone, as typed.
	assert.deepEqual(sched.ruleOf({ ...form, kind: "once" }), { kind: "once", at: "2026-12-24T18:00" });
});

test("the form of a stored rule, and of a new task", () => {
	assert.deepEqual(sched.formOf(undefined, ZONE), { kind: "daily", time: "08:00", days: ["mon", "tue", "wed", "thu", "fri"], hours: 6, at: "" });
	assert.equal(sched.formOf({ kind: "weekdays", time: "18:05", days: ["mon", "fri"] }, ZONE).days.join(), "mon,fri");
	assert.equal(sched.formOf({ kind: "hours", hours: 12 }, ZONE).hours, 12);
	// The moment as the server's clock shows it, whatever zone it is written in.
	assert.equal(sched.formOf({ kind: "once", at: "2026-12-24T18:00:00+02:00" }, ZONE).at, "2026-12-24T18:00");
	assert.equal(sched.formOf({ kind: "once", at: "2026-12-24T16:00:00Z" }, ZONE).at, "2026-12-24T18:00");
	assert.equal(sched.formOf({ kind: "yearly" }, ZONE).kind, "daily"); // a kind of a later level
});

test("clock times are the server's zone's, not the browser's", () => {
	assert.equal(sched.wallClock("2026-07-01T05:30:00Z", ZONE), "2026-07-01T08:30"); // summer time
	assert.equal(sched.wallClock("2026-12-19T22:30:00Z", ZONE), "2026-12-20T00:30"); // the next day there
	assert.equal(sched.wallClock("2026-12-19T22:30:00Z", "UTC"), "2026-12-19T22:30");
	assert.equal(sched.wallClock("2026-12-24T18:00:00+02:00", "Not/AZone"), "2026-12-24T18:00"); // unknown: the text's figures
	assert.equal(sched.wallClock("soon", ZONE), "");
	assert.equal(sched.whenText("2026-12-20T05:30:00Z", ZONE, "en-GB"), "Sun 20 Dec, 07:30");
	assert.equal(sched.nextRunText("2026-12-20T07:30:00+02:00", ZONE, "en-GB"), "Next run Sun 20 Dec, 07:30 (Europe/Sofia)");
});

test("hour intervals must be whole hours from 1 to 744", () => {
	const form = { ...sched.formOf(undefined, ZONE), kind: "hours" };
	for (const hours of [1.6, 0, -1, 745, NaN, Infinity]) {
		assert.ok(sched.ruleProblem({ ...form, hours }), "accepted " + hours);
	}
	for (const hours of [1, 744]) {
		assert.equal(sched.ruleProblem({ ...form, hours }), "");
		assert.deepEqual(sched.ruleOf({ ...form, hours }), { kind: "hours", hours });
	}
});

test("what the builder can see is missing, it says", () => {
	const form = { kind: "weekdays", time: "07:30", days: [], hours: 0, at: "" };
	assert.equal(sched.ruleProblem(form), "Choose at least one day.");
	assert.equal(sched.ruleProblem({ ...form, days: ["mon"] }), "");
	assert.equal(sched.ruleProblem({ ...form, kind: "daily", time: "" }), "Choose a time.");
	assert.equal(sched.ruleProblem({ ...form, kind: "hours" }), "Choose a whole number of hours from 1 to 744.");
	assert.equal(sched.ruleProblem({ ...form, kind: "once" }), "Choose a date and a time.");
	assert.equal(sched.ruleProblem({ ...form, kind: "once", at: "2026-12-24T18:00" }), "");
});

const stored = {
	id: "s1", bot: "b1", title: "Morning news", prompt: "Five headlines.", rule: { kind: "once", at: "2026-12-24T18:00:00+02:00" },
	summary: "Once on 24 Dec 2026 at 18:00", enabled: true, keep: 30,
};

test("an edit sends only what changed, and no rule that is the same", () => {
	const now = { title: "Morning news", prompt: "Five headlines.", form: sched.formOf(stored.rule, ZONE), keep: 30, enabled: true };
	// A rule sent again would plan the task anew and forget its failures.
	assert.deepEqual(sched.changedFields(stored, now, ZONE), {});
	assert.deepEqual(sched.changedFields(stored, { ...now, title: "News", enabled: false }, ZONE), { title: "News", enabled: false });
	assert.deepEqual(sched.changedFields(stored, { ...now, form: { ...now.form, at: "2026-12-25T09:00" } }, ZONE), { rule: { kind: "once", at: "2026-12-25T09:00" } });
	assert.deepEqual(sched.changedFields(stored, { ...now, form: { ...now.form, kind: "hours" }, keep: 5 }, ZONE), { rule: { kind: "hours", hours: 6 }, keep: 5 });
	const weekly = { ...stored, rule: { kind: "weekdays", time: "08:00", days: ["mon", "tue", "wed", "thu", "fri"] } };
	assert.equal(sched.sameRule(weekly.rule, sched.formOf(weekly.rule, ZONE), ZONE), true);
	assert.equal(sched.sameRule(weekly.rule, { ...sched.formOf(weekly.rule, ZONE), days: ["mon"] }, ZONE), false);
});

test("the words of the list of tasks", () => {
	assert.equal(sched.scheduleName(stored), "Morning news");
	assert.equal(sched.scheduleName({ title: " ", prompt: "What happened overnight?\nFive headlines." }), "What happened overnight?");
	assert.equal(sched.scheduleName({ prompt: "x".repeat(80) }), `${"x".repeat(60)}…`);
	assert.equal(sched.disabledReason("failures"), "Switched off after three failures");
	assert.equal(sched.disabledReason("done"), "Done");
	assert.equal(sched.disabledReason(undefined), "");
	const at = "2026-12-19T05:30:02Z";
	assert.equal(sched.lastRunText({ at, status: "ok" }, ZONE, "en-GB"), "Last run Sat 19 Dec, 07:30: worked");
	assert.equal(sched.lastRunText({ at, status: "timeout" }, ZONE, "en-GB"), "Last run Sat 19 Dec, 07:30: timed out");
	assert.equal(sched.lastRunText({ at, status: "paused" }, ZONE, "en-GB"), "Last run Sat 19 Dec, 07:30: paused"); // a status of a later level
	assert.equal(texts.scheduledBy("Morning news"), "From the scheduled task Morning news");
	assert.equal(texts.scheduledBy(""), "From a scheduled task that no longer exists");
});

test("the usage line counts the day's pictures where the server makes them", () => {
	const b = (images) => ({ usage: { requests: 212, tokens: 4_100_000 }, limits: { requests: 3000, tokens: 30_000_000 }, images });
	assert.equal(budgetText(b({ enabled: true, used: 3, limit: 20 })), "Today: 212 of 3k requests · 4.1M of 30M tokens · 3 of 20 pictures");
	assert.equal(budgetText(b({ enabled: true, used: 3, limit: 0 })), "Today: 212 of 3k requests · 4.1M of 30M tokens · 3 pictures");
	assert.equal(budgetText(b({ enabled: false, used: 0, limit: 20 })), "Today: 212 of 3k requests · 4.1M of 30M tokens");
	assert.equal(budgetText(b(undefined)), "Today: 212 of 3k requests · 4.1M of 30M tokens"); // an older server
	// A day without more pictures stops no bot: the line stays calm.
	assert.equal(budgetLevel(b({ enabled: true, used: 20, limit: 20 })), "");
});

const call = (name, args, more = {}) => ({ id: name, name, args, state: "done", output: "", ...more });

test("generate_image and research_note read as what they did", () => {
	const made = call("generate_image", { prompt: "a red bicycle", aspect: "wide" });
	assert.deepEqual(toolLabel(made), { verb: "Made a picture", detail: "a red bicycle", group: "picture" });
	assert.equal(toolLabel({ ...made, state: "error" }).verb, "Made no picture"); // the cap, or a refusal
	assert.equal(toolLabel(call("research_note", { text: "Costs fell." })).verb, "Took a note");
	assert.equal(summarise([made]), "Made a picture");
	assert.equal(summarise([call("web_search", { query: "x" }), made, made, call("research_note", {})]), "Searched the web · made 2 pictures · took 1 note");
	assert.deepEqual(["generate_image", "research_note"].map(texts.toolPhase), ["Making a picture…", "Taking a note…"]);
});

test("a tool's files are read from details.files, and only that shape", () => {
	assert.deepEqual(filesOf({ files: [{ path: "bots/b/research/r.md", name: "r.md" }, { path: "bots/b/x/list.txt" }, { name: "no path" }, null, "x"] }),
		[{ path: "bots/b/research/r.md", name: "r.md" }, { path: "bots/b/x/list.txt", name: "list.txt" }]);
	assert.deepEqual(filesOf({ files: "r.md" }), []);
	assert.deepEqual(filesOf(undefined), []);
});

const report = { path: "bots/b/research/2026-12-19-heat-pumps.md", name: "2026-12-19-heat-pumps.md" };
const bot = { id: "b", name: "Bot", accent: "#4f6bed", avatar_version: 1 };
const base = { retry() {}, discard() {}, openMemory() {} };

test("history and stream give a written file to its call", () => {
	const t = new Transcript();
	t.reset([
		{ id: "e1", type: "message", message: { role: "user", content: "Research heat pumps" } },
		{ id: "e2", type: "message", message: { role: "assistant", content: [{ type: "toolCall", id: "w1", name: "write", arguments: { path: "research/r.md" } }] } },
		{ id: "e3", type: "message", message: { role: "toolResult", toolCallId: "w1", content: "ok", details: { files: [report] } } },
	]);
	assert.deepEqual(answerFiles(t.items[1]), [report]);
	// Live: a run that writes the report, then edits it and a second file.
	t.addMessage({ role: "user", content: "Add the costs" }, true);
	t.toolStart("w2", "write", { path: "research/r.md" });
	const live = t.items[3];
	assert.deepEqual(answerFiles(live), []); // not before the file is there
	const before = signature(live);
	t.toolEnd("w2", "ok", false, { files: [report] });
	assert.notEqual(signature(live), before); // the item is drawn again, with its chip
	t.toolStart("w3", "edit", { path: "research/r.md" });
	t.toolEnd("w3", "ok", false, { files: [report, { path: "bots/b/research/notes.md", name: "notes.md" }] });
	// The report was written twice: one chip.
	assert.deepEqual(answerFiles(live).map((f) => f.name), ["2026-12-19-heat-pumps.md", "notes.md"]);
});

test("one chip per file an answer's tools wrote, opening the viewer", () => {
	const item = { key: "a1", role: "assistant", text: "", attachments: [], live: false, parts: [
		{ kind: "tool", call: call("write", { path: "research/r.md" }, { files: [report] }) },
		{ kind: "tool", call: call("edit", { path: "research/r.md" }, { id: "e", files: [report] }) },
		{ kind: "tool", call: call("write", { path: "memory/pumps.md" }, { id: "m", files: [{ path: "bots/b/memory/pumps.md", name: "pumps.md" }] }) },
		{ kind: "tool", call: call("write", { path: "draft.md" }, { id: "f", state: "error", files: [{ path: "bots/b/draft.md", name: "draft.md" }] }) },
		{ kind: "text", text: "The report is in research/2026-12-19-heat-pumps.md." }] };
	const opened = [];
	const el = renderItem(item, bot, { ...base, openFile: (p) => opened.push(p) });
	const chips = find(el, "button.chip.file");
	// Not the memory file (it has its own chip), not the write that failed.
	assert.deepEqual(chips.map((c) => c.textContent), ["2026-12-19-heat-pumps.md"]);
	chips[0].click();
	assert.deepEqual(opened, [report.path]);
	assert.equal(find(el, "button.chip.memory").length, 1);
	// A client without a file viewer draws none.
	assert.equal(find(renderItem(item, bot, base), "button.chip.file").length, 0);
});

test("a generated JPEG keeps its ending in the download", () => {
	assert.equal(saveName("2026-12-19-a-red-bicycle.jpg", "bots/b/images/2026-12-19-a-red-bicycle.jpg"), "2026-12-19-a-red-bicycle.jpg");
	assert.equal(saveName("a red bicycle", "bots/b/images/x.jpg"), "a red bicycle.jpg");
	assert.equal(saveName("", "bots/b/images/x.png"), "x.png");
	assert.equal(saveName("photo"), "photo");
	const item = { key: "a2", role: "assistant", text: "", attachments: [], live: false, parts: [
		{ kind: "tool", call: call("generate_image", { prompt: "a red bicycle" }, { images: [{ path: "bots/b/images/bike.jpg", name: "bike" }] }) }] };
	const el = renderItem(item, bot, base);
	assert.equal(find(el, ".tool-images img")[0].attrs.src, "/api/files?path=bots%2Fb%2Fimages%2Fbike.jpg&inline=image");
	assert.equal(find(el, "a.home-image-download")[0].attrs.download, "bike.jpg");
	assert.equal(find(el, ".tool-row b")[0].textContent, "Made a picture");
});

test("the level 3 routes are asked as docs/API.md writes them", async () => {
	const calls = [];
	globalThis.fetch = async (path, init = {}) => {
		calls.push(`${init.method ?? "GET"} ${path} ${init.body ?? ""}`.trim());
		return { status: 200, ok: true, text: async () => '{"prompt":"A portrait","preview":"p1"}', blob: async () => new Blob(["# r"]), headers: { get: () => null } };
	};
	await api.schedules("b1");
	await api.allSchedules();
	await api.createSchedule("b1", { prompt: "News", rule: { kind: "daily", time: "07:30" } });
	await api.putSchedule("b1", "s1", { enabled: false });
	await api.runSchedule("b1", "s1");
	await api.deleteSchedule("b1", "s1");
	assert.equal(await api.avatarPrompt("b1"), "A portrait");
	assert.equal((await api.generateAvatar("b1", "A portrait")).preview, "p1");
	await api.useAvatar("b1", "p1");
	await api.file("bots/b1/research/r.md");
	assert.deepEqual(calls, [
		"GET /api/bots/b1/schedules",
		"GET /api/schedules",
		'POST /api/bots/b1/schedules {"prompt":"News","rule":{"kind":"daily","time":"07:30"}}',
		'PUT /api/bots/b1/schedules/s1 {"enabled":false}',
		"POST /api/bots/b1/schedules/s1/run",
		"DELETE /api/bots/b1/schedules/s1",
		"GET /api/bots/b1/avatar/prompt",
		'POST /api/bots/b1/avatar/generate {"prompt":"A portrait"}',
		'POST /api/bots/b1/avatar/use {"preview":"p1"}',
		"GET /api/files?path=bots%2Fb1%2Fresearch%2Fr.md",
	]);
	assert.equal(api.avatarPreviewURL("b1", "p 1"), "/api/bots/b1/avatar/preview/p%201");
});
