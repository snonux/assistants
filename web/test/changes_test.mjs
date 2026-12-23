// The stream of what to load again.
import assert from "node:assert/strict";
import { setImmediate } from "node:timers/promises";
import { test } from "node:test";
import "./fakedom.mjs";
import { follow, oneAtATime } from "../dist/changes.js";

test("changes reach the lists and the room, and a silent connection is replaced", () => {
	const sockets = [];
	globalThis.location = { protocol: "https:", host: "h" };
	globalThis.WebSocket = class { constructor(url) { this.url = url; sockets.push(this); } close() { this.closed = true; this.onclose(); } };
	const seen = [];
	const on = { lists: () => seen.push("lists"), group: () => seen.push("group") };
	const say = (ws, rec) => ws.onmessage({ data: JSON.stringify(rec) });
	const heardOf = () => seen.splice(0).join();
	follow(on);
	follow(on);
	assert.equal(sockets.length, 1);
	assert.equal(sockets[0].url, "wss://h/api/events");
	say(sockets[0], { type: "listening" });
	assert.equal(heardOf(), "lists,group", "all is loaded once it listens");
	say(sockets[0], { type: "ping" });
	assert.equal(heardOf(), "");
	say(sockets[0], { type: "changed", changes: [{ what: "group" }] });
	assert.equal(heardOf(), "group");
	say(sockets[0], { type: "changed", changes: [{ what: "chats", bot: "b" }, { what: "bots" }] });
	assert.equal(heardOf(), "lists");
	follow(on, Date.now() + 61000);
	assert.equal(sockets.length, 2);
	assert.ok(sockets[0].closed);
	sockets[1].onclose();
	follow(on);
	assert.equal(sockets.length, 3, "a closed connection is opened again");
});

test("a refresh asked for during one runs once more after it", async () => {
	let runs = 0, release;
	const ask = oneAtATime(() => { runs++; return new Promise((r) => { release = r; }); });
	ask(); ask(); ask();
	assert.equal(runs, 1);
	release();
	await setImmediate();
	assert.equal(runs, 2);
	release();
	await setImmediate();
	assert.equal(runs, 2);
});
