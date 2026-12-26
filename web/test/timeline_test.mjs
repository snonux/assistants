import assert from "node:assert/strict";
import { test } from "node:test";
import "./fakedom.mjs";
import { displayTime, syncSummary, syncWarning } from "../dist/timeline.js";

test("timeline distinguishes missing time and unfinished work", () => {
 assert.equal(displayTime("0001-01-01T00:00:00Z"), "Never");
 assert.equal(displayTime("bad"), "Unknown");
 assert.match(syncSummary({ role: "peer" }), /paused/);
 assert.match(syncSummary({ role: "coordinator", deferred: 1 }), /pending/);
 assert.match(syncSummary({ role: "coordinator", conflicts: [{}] }), /Review required/);
});

test("conflict warning directs both servers to review until cleared", () => {
 assert.equal(syncWarning(0, false), "");
 assert.match(syncWarning(1, false), /Sync paused for 1 conflict · Review now/);
 assert.match(syncWarning(2, true), /2 conflicts · Resolve on the coordinator/);
});
