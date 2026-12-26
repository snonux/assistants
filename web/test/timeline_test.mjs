import assert from "node:assert/strict";
import { test } from "node:test";
import "./fakedom.mjs";
import { displayTime, syncSummary } from "../dist/timeline.js";

test("timeline distinguishes missing time and unfinished work", () => {
 assert.equal(displayTime("0001-01-01T00:00:00Z"), "Never");
 assert.equal(displayTime("bad"), "Unknown");
 assert.match(syncSummary({ role: "peer" }), /paused/);
 assert.match(syncSummary({ role: "coordinator", deferred: 1 }), /pending/);
 assert.match(syncSummary({ role: "coordinator", conflicts: [{}] }), /Review required/);
});
