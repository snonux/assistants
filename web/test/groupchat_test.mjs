import assert from "node:assert/strict";
import { setImmediate } from "node:timers/promises";
import { test } from "node:test";
import "./fakedom.mjs";
import { groupChatPage } from "../dist/groupchat.js";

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
