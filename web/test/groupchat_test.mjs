import assert from "node:assert/strict";
import { setImmediate } from "node:timers/promises";
import { test } from "node:test";
import "./fakedom.mjs";
import { clock, groupChatPage, startsRun } from "../dist/groupchat.js";

test("the group composer submits, retries the same message, and polls for the reply", async (t) => {
	const requests = [];
	const timers = [];
	const messages = [];
	const participants = [{ id: "ada", name: "Ada", handle: "ada" }];
	globalThis.window = { setTimeout: (callback) => timers.push(callback) };
	document.querySelector = () => null;
	t.after(() => {
		delete globalThis.window;
		delete document.querySelector;
	});
	t.mock.method(globalThis, "fetch", async (path, init) => {
		assert.equal(path, "/api/group-chat");
		if (init.method === "GET") return Response.json({ participants, messages, running: false });
		assert.equal(init.method, "POST");
		requests.push(JSON.parse(init.body));
		if (requests.length === 1) throw new TypeError("response lost");
		return new Response(null, { status: 204 });
	});

	const el = groupChatPage({});
	el.querySelector(".page").isConnected = true;
	const input = el.querySelector("textarea");
	input.value = "";
	await setImmediate();
	const form = el.querySelector("form");
	const send = form.querySelector("button");
	const submit = () => form.listeners.submit[0]({ preventDefault() {} });
	input.value = "  @ada Is it ready?  ";
	input.listeners.input[0]();
	assert.equal(send.disabled, false);
	submit();
	await setImmediate();
	assert.equal(requests.length, 1, "submitting the composer makes a POST");
	assert.equal(requests[0].text, "@ada Is it ready?");
	assert.match(requests[0].id, /^[0-9a-f-]{36}$/);
	assert.match(el.querySelector("[role=status]").textContent, /cannot be reached/i);
	assert.equal(input.value, "  @ada Is it ready?  ");
	assert.equal(send.disabled, false);

	submit();
	await setImmediate();
	assert.deepEqual(requests, [requests[0], requests[0]], "an uncertain retry keeps its client ID and text");
	assert.equal(input.value, "");

	messages.push(
		{ ...requests[0], name: "You" },
		{ id: "reply", bot_id: "ada", name: "Ada", text: "It is ready." },
	);
	timers.shift()();
	await setImmediate();
	assert.match(el.querySelector("[role=log]").textContent, /AdaIt is ready\./);
});

const settings = { enabled: true, reply_chance: 100, followup_chance: 50, max_replies: 4, handoffs: true, reply_length: "brief", muted: [] };
const labelled = (el, label) => el.querySelector(`[aria-label="${label}"]`) ?? [...el.querySelectorAll("input"), ...el.querySelectorAll("select")].find((x) => x.attrs["aria-label"] === label);

test("the settings save one field each, and a refused change goes back", async (t) => {
	const patches = [];
	let refuse = false;
	let now = { ...settings };
	globalThis.window = { setTimeout: () => 0 };
	document.querySelector = () => null;
	t.after(() => { delete globalThis.window; delete document.querySelector; });
	t.mock.method(globalThis, "fetch", async (path, init) => {
		if (init.method === "GET") {
			return Response.json({ messages: [], running: false, settings: now, off: now.enabled ? undefined : "The group chat is switched off.",
				participants: [{ id: "ada", name: "Ada", handle: "ada", muted: now.muted.includes("ada") }, { id: "bob", name: "Bob", handle: "bob", muted: now.muted.includes("bob") }] });
		}
		assert.equal(`${init.method} ${path}`, "PATCH /api/group-chat/settings");
		patches.push(JSON.parse(init.body));
		if (refuse) return Response.json({ error: "No." }, { status: 400 });
		now = { ...now, ...patches.at(-1) };
		return Response.json(now);
	});
	const el = groupChatPage({});
	el.querySelector("textarea").value = "";
	const set = async (label, part) => {
		const control = labelled(el, label);
		Object.assign(control, part);
		for (const fn of control.listeners.change) fn();
		await setImmediate();
		await setImmediate();
	};
	await setImmediate();
	await set("Response probability", { value: "30" });
	await set("Ada", { checked: false });
	await set("Group chat on", { checked: false });
	assert.deepEqual(patches, [{ reply_chance: 30 }, { muted: ["ada"] }, { enabled: false }]);
	assert.match(el.querySelector("[role=status]").textContent, /switched off/);
	assert.deepEqual(el.querySelectorAll(".chip").map((c) => c.textContent), ["@bob"], "a muted bot is not offered");
	refuse = true;
	await set("Follow-up probability", { value: "90" });
	assert.equal(labelled(el, "Follow-up probability").value, "50");
});

test("a server without settings gets no settings button", async (t) => {
	globalThis.window = { setTimeout: () => 0 };
	document.querySelector = () => null;
	t.after(() => { delete globalThis.window; delete document.querySelector; });
	t.mock.method(globalThis, "fetch", async () => Response.json({ participants: [], messages: [], running: false }));
	const el = groupChatPage({});
	el.querySelector("textarea").value = "";
	await setImmediate();
	assert.equal(el.querySelectorAll("button").find((b) => b.attrs["aria-label"] === "Group chat settings").hidden, true);
});

test("one sender's messages stand under one name until time passes", () => {
	const at = (min) => new Date(Date.UTC(2026, 0, 1, 10, min)).toISOString();
	const m = (bot_id, name, min) => ({ id: `${name}${min}`, bot_id, name, text: "x", at: at(min) });
	assert.equal(startsRun(undefined, m("a", "Ada", 0)), true);
	assert.equal(startsRun(m("a", "Ada", 0), m("a", "Ada", 3)), false);
	assert.equal(startsRun(m("a", "Ada", 0), m("a", "Ada", 6)), true);
	assert.equal(startsRun(m("a", "Ada", 0), m("b", "Ada", 1)), true, "another bot of the same name");
	assert.equal(startsRun(m(undefined, "You", 0), m("", "You", 1)), false);
	assert.equal(clock(""), "");
});
