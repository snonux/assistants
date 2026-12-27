import assert from "node:assert/strict";
import { test } from "node:test";
import "./fakedom.mjs";
import { api } from "../dist/api.js";
import { displayTime, showSyncWarning, showTimeline, syncSummary, syncWarning } from "../dist/timeline.js";

test("timeline distinguishes missing time and unfinished work", () => {
 assert.equal(displayTime("0001-01-01T00:00:00Z"), "Never");
 assert.equal(displayTime("bad"), "Unknown");
 assert.match(syncSummary({ role: "peer" }), /Schedules run on the coordinator/);
 assert.match(syncSummary({ role: "coordinator", deferred: 1 }), /pending/);
 assert.match(syncSummary({ role: "coordinator", conflicts: [{}] }), /Review required/);
});

test("conflict warning directs both servers to review until cleared", () => {
 assert.equal(syncWarning(0, false), "");
 assert.match(syncWarning(1, false), /Sync paused for 1 conflict · Review now/);
 assert.match(syncWarning(2, true), /2 conflicts · Resolve on the coordinator/);
});

test("a missing count keeps the last sync warning until an explicit zero", t => {
	const body = document.body = document.createElement("body");
	body.prepend = body.append;
	document.querySelector = query => body.querySelector(query);
	t.after(() => { delete document.querySelector; delete document.body; });
	showSyncWarning(2, true);
	showSyncWarning(undefined, true);
	assert.match(body.textContent, /2 conflicts/);
	showSyncWarning(0, true);
	assert.equal(body.textContent, "");
});

for (const [key, choices, expected] of [
	["state/schedules", ["local", "remote"], ["Keep Coordinator", "Keep Peer"]],
	["memory/a", ["remote"], ["Keep Peer"]],
	["memory/a", [], []],
	["state/vault", undefined, ["Keep Coordinator", "Keep Peer"]],
	["upload/a/b", undefined, []],
	["memory/a", undefined, ["Keep Coordinator", "Keep Peer", "Apply reviewed text"]],
]) {
	test(`review ${key} with ${JSON.stringify(choices)} choices`, async t => {
		const body = document.body = document.createElement("body");
		const prototype = Object.getPrototypeOf(body);
		prototype.showModal = () => {};
		document.querySelector = query => body.querySelector(query);
		t.after(() => { delete prototype.showModal; delete document.querySelector; delete document.body; });
		const conflict = {id: "a", key, local: {hash: "a"}, remote: {hash: "b"}};
		t.mock.method(api, "syncStatus", async () => ({role: "coordinator", conflicts: [conflict], conflict_count: 0}));
		t.mock.method(api, "reviewSync", async () => ({...conflict, choices}));
		showTimeline();
		await new Promise(setImmediate);
		body.querySelector("section p button").click();
		await new Promise(setImmediate);
		assert.deepEqual(body.querySelectorAll("section button").map(b => b.textContent), ["Back", ...expected]);
		assert.equal(!!body.querySelector("textarea"), expected.includes("Apply reviewed text"));
	});
}
