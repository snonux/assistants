// The chat stream against a fake socket: what is resent after a lost
// connection, where a resume starts, and when it gives up.
import assert from "node:assert/strict";
import { test } from "node:test";

// --- fakes: a socket the test drives, timers it runs by hand ---

let timers = [];
const listeners = {};
globalThis.window = {
	addEventListener: (name, fn) => { listeners[name] = fn; },
	removeEventListener() {},
	setInterval: () => 0,
	setTimeout: (fn, ms) => { timers.push({ fn, ms }); return timers.length; },
};
globalThis.document = {
	visibilityState: "visible",
	addEventListener: (name, fn) => { listeners[name] = fn; },
	removeEventListener() {},
};
globalThis.location = { protocol: "http:", host: "test" };
let chatStatus = 200; // what GET …/chats/{chat} answers
let proxied = false; // … and by whom: a proxy without its server sends no JSON
globalThis.fetch = async () => ({ status: chatStatus, ok: chatStatus < 300, text: async () => proxied ? "404 page not found" : JSON.stringify(chatStatus < 300 ? { id: "c" } : { error: "no such chat", code: "not_found" }) });

class FakeSocket {
	static OPEN = 1;
	static all = [];
	constructor(url) { this.url = url; this.readyState = 0; this.sent = []; FakeSocket.all.push(this); }
	send(text) { this.sent.push(JSON.parse(text)); }
	close() { if (this.readyState !== 3) { this.readyState = 3; this.onclose?.(); } }
	// The test's side:
	open() { this.readyState = 1; this.onopen?.(); }
	deliver(rec) { this.onmessage({ data: JSON.stringify(rec) }); }
}
globalThis.WebSocket = FakeSocket;

const { ChatStream } = await import("../dist/stream.js");

const runTimers = () => { const due = timers; timers = []; for (const t of due) t.fn(); };
const tick = () => new Promise((ok) => setImmediate(ok));
const history = (extra = {}) => ({ type: "history", chat: { id: "c", name: "" }, entries: [], model: "p/m", running: false, seq: 0, epoch: "e1", ...extra });
const userEntry = (text) => ({ id: "u1", type: "message", timestamp: "", message: { role: "user", content: [{ type: "text", text }] } });
const answerEntry = (text) => ({ id: "a1", type: "message", timestamp: "", message: { role: "assistant", content: [{ type: "text", text }] } });
const shape = (s) => s.transcript.items.map((i) => `${i.role}:${i.text || i.parts.map((p) => p.text).join("")}${i.state ? `:${i.state}` : ""}`);

// start opens a stream and returns it with what it told its view.
// temporary: the page knows the chat to be a temporary one.
function start(temporary = false) {
	FakeSocket.all = [];
	timers = [];
	chatStatus = 200;
	const seen = { gone: [], restored: [], files: [], phases: [], notes: [], ended: [], expires: [], runs: [], stale: 0 };
	const noop = () => {};
	const stream = new ChatStream("b", "c", {
		changed: noop, runState: noop, connection: noop, info: noop, modelSet: noop, renamed: noop, dialog: noop, dialogClosed: noop, status: noop, settled: noop,
		dialogsStale: () => { seen.stale++; },
		runChat: (chat) => seen.runs.push(chat),
		phase: (text) => seen.phases.push(text),
		restore: (text, files) => { seen.restored.push(text); seen.files.push(...(files ?? [])); },
		notify: (text) => seen.notes.push(text),
		gone: (message) => seen.gone.push(message ?? ""),
		ended: (message) => seen.ended.push(message),
		expires: (when) => seen.expires.push(when),
	}, temporary);
	return { stream, seen, socket: () => FakeSocket.all[FakeSocket.all.length - 1] };
}

// reconnect drops the connection and brings up the next socket.
function reconnect(s) {
	s.socket().close();
	runTimers();
	s.socket().open();
	return s.socket();
}

const prompts = (ws) => ws.sent.filter((m) => m.type === "prompt");

test("B-03: a prompt whose socket died before the ack is sent again with the same id", () => {
	const s = start();
	s.socket().open();
	s.socket().deliver(history());
	s.stream.prompt("hello", [{ id: "up1", name: "a.png", kind: "image" }], true, "id-1");
	assert.deepEqual(prompts(s.socket()), [{ type: "prompt", client_id: "id-1", text: "hello", attachments: ["up1"], follow_up: true }]);

	const ws = reconnect(s);
	assert.deepEqual(prompts(ws), [], "nothing goes out before the opening");
	ws.deliver(history());
	assert.deepEqual(prompts(ws), [{ type: "prompt", client_id: "id-1", text: "hello", attachments: ["up1"], follow_up: true }]);
	assert.deepEqual(shape(s.stream), ["user:hello:sending"]);

	// It had never arrived: the server runs it now, and its echo settles the bubble.
	ws.deliver({ type: "ack", client_id: "id-1", disposition: "started" });
	ws.deliver({ seq: 1, event: { type: "agent_start" } });
	ws.deliver({ seq: 2, event: { type: "message_end", client_id: "id-1", message: { role: "user", content: [{ type: "text", text: "hello" }] } } });
	runTimers();
	assert.deepEqual(shape(s.stream), ["user:hello"]);
	s.stream.close();
});

test("B-03: a resent prompt that had arrived and was answered shows once", () => {
	const s = start();
	s.socket().open();
	s.socket().deliver(history());
	s.stream.prompt("hello", [], false, "id-1");
	const ws = reconnect(s);
	// The run happened while this client was away: it is in the history.
	ws.deliver(history({ entries: [userEntry("hello"), answerEntry("hi")] }));
	assert.equal(prompts(ws).length, 1);
	assert.deepEqual(shape(s.stream), ["user:hello", "assistant:hi", "user:hello:sending"]);
	ws.deliver({ type: "ack", client_id: "id-1", disposition: "started" }); // acked again, not run again
	runTimers(); // no echo followed
	assert.deepEqual(shape(s.stream), ["user:hello", "assistant:hi"]);
	s.stream.close();
});

test("B-03: a message typed while disconnected goes out once, after the opening", () => {
	const s = start();
	s.stream.prompt("early", [], false, "id-1"); // the socket is not even open
	s.socket().open();
	assert.deepEqual(s.socket().sent, []);
	s.socket().deliver(history());
	assert.equal(prompts(s.socket()).length, 1);
	// An acked prompt is not resent by the next opening.
	s.socket().deliver({ type: "ack", client_id: "id-1", disposition: "started" });
	s.socket().deliver({ seq: 1, event: { type: "agent_start" } });
	const ws = reconnect(s);
	ws.deliver({ type: "resumed", running: true, seq: 1, epoch: "e1" });
	assert.deepEqual(prompts(ws), []);
	s.stream.close();
});

test("B-10: with a run in flight the resume position is the last event, not the opening's seq", () => {
	const s = start();
	assert.match(s.socket().url, /since=0&epoch=$/);
	s.socket().open();
	s.socket().deliver(history({ running: true, seq: 500 }));
	// The connection drops before the first replayed event.
	let ws = reconnect(s);
	assert.match(ws.url, /since=0&epoch=e1$/);
	ws.deliver(history({ running: true, seq: 500 }));
	ws.deliver({ seq: 480, event: { type: "message_update", assistantMessageEvent: { type: "text_delta", delta: "x" } } });
	ws = reconnect(s);
	assert.match(ws.url, /since=480&epoch=e1$/);
	// A resume keeps the position when the run is still in flight …
	ws.deliver({ type: "resumed", running: true, seq: 500, epoch: "e1" });
	ws = reconnect(s);
	assert.match(ws.url, /since=480&epoch=e1$/);
	// … and an opening without a run is where the client stands.
	ws.deliver(history({ running: false, seq: 510 }));
	ws = reconnect(s);
	assert.match(ws.url, /since=510&epoch=e1$/);
	s.stream.close();
});

test("B-09: a stream that is refused because the chat is gone is not retried", async () => {
	const s = start();
	chatStatus = 404;
	s.socket().close(); // the handshake was answered 404: closed before any opening
	await tick();
	await tick();
	assert.deepEqual(s.seen.gone, ["This chat no longer exists."]);
	runTimers();
	assert.equal(FakeSocket.all.length, 1, "no further attempt");
});

test("B-09: a connection that merely failed is tried again", async () => {
	const s = start();
	s.socket().close();
	await tick();
	await tick();
	assert.deepEqual(s.seen.gone, []);
	runTimers();
	assert.equal(FakeSocket.all.length, 2);
	// A connection lost after its opening is no reason to ask at all.
	s.socket().open();
	s.socket().deliver(history());
	chatStatus = 404;
	s.socket().close();
	await tick();
	await tick();
	assert.deepEqual(s.seen.gone, []);
	s.stream.close();
});

test("the 404 of a proxy whose server restarts does not end the chat", async () => {
	for (const temporary of [false, true]) {
		const s = start(temporary);
		[chatStatus, proxied] = [404, true];
		s.socket().close();
		await tick();
		await tick();
		proxied = false;
		assert.deepEqual([s.seen.gone, s.seen.ended], [[], []]);
		runTimers();
		assert.equal(FakeSocket.all.length, 2, "tried again");
		s.stream.close();
	}
});

test("a call that is being written shows its tool and, when long, its size", () => {
	const s = start();
	s.socket().open();
	s.socket().deliver(history());
	s.seen.phases.length = 0;
	const update = (seq, e) => s.socket().deliver({ seq, event: { type: "message_update", assistantMessageEvent: e } });
	update(1, { type: "toolcall_start", id: "c1", toolName: "write" });
	update(2, { type: "toolcall_delta", delta: "x".repeat(250) });
	update(3, { type: "toolcall_delta", delta: "x".repeat(4000) });
	update(4, { type: "toolcall_start", id: "c2", toolName: "research_note" });
	assert.deepEqual(s.seen.phases, ["Writing…", "Writing…", "Writing… 4200 characters", "Taking a note…"]);
	s.stream.close();
});

test("the approved missed run leads to its chat", () => {
	const s = start();
	s.socket().open();
	s.socket().deliver(history());
	s.socket().deliver({ seq: 1, event: { type: "run_chat", chat: "c9" } });
	assert.deepEqual(s.seen.runs, ["c9"]);
	s.stream.close();
});

test("B-12: Stop pressed while disconnected is sent once the run is in reach again", () => {
	const s = start();
	s.socket().open();
	s.socket().deliver(history({ running: true, seq: 3 }));
	s.socket().close();
	s.stream.abort();
	assert.ok(s.seen.phases.some((p) => /stop/i.test(p)), "the user is told that the stop is pending");
	runTimers();
	s.socket().open();
	assert.deepEqual(s.socket().sent, []);
	s.socket().deliver({ type: "resumed", running: true, seq: 3, epoch: "e1" });
	assert.deepEqual(s.socket().sent, [{ type: "abort" }]);
	s.stream.close();
});

test("B-12: a pending Stop does not outlive its run", () => {
	const s = start();
	s.socket().open();
	s.socket().deliver(history({ running: true, seq: 3 }));
	s.socket().close();
	s.stream.abort();
	runTimers();
	s.socket().open();
	s.socket().deliver(history({ running: false, seq: 9 })); // it ended meanwhile
	assert.deepEqual(s.socket().sent, []);
	// The next run is not stopped by the old request.
	s.socket().deliver({ seq: 10, event: { type: "agent_start" } });
	const ws = reconnect(s);
	ws.deliver(history({ running: true, seq: 12 }));
	assert.deepEqual(ws.sent, []);
	s.stream.close();
});

test("B-13: queue_cleared gives back this client's queued messages, not everybody's", () => {
	const s = start();
	s.socket().open();
	s.socket().deliver(history({ running: true, seq: 1 }));
	// Queued from another device: this client has no bubble for it.
	s.socket().deliver({ seq: 2, event: { type: "queue_cleared", steering: ["from the phone"], followUp: [] } });
	assert.deepEqual(s.seen.restored, []);
	// Its own: what was typed comes back, not pi's expanded text.
	s.stream.prompt("/nutrition", [], false, "id-1");
	s.socket().deliver({ type: "ack", client_id: "id-1", disposition: "queued" });
	s.socket().deliver({ seq: 3, event: { type: "queue_cleared", steering: ["from the phone", "Estimate the calories of the attached meal."], followUp: [] } });
	assert.deepEqual(s.seen.restored, ["/nutrition"]);
	assert.deepEqual(shape(s.stream), []);
	// A photo without a word comes back too.
	const photo = { id: "up1", name: "cat.png", kind: "image" };
	s.stream.prompt("", [photo], false, "id-2");
	s.socket().deliver({ type: "ack", client_id: "id-2", disposition: "queued" });
	s.socket().deliver({ seq: 4, event: { type: "queue_cleared", steering: [""], followUp: [] } });
	assert.deepEqual(s.seen.files, [photo]);
	s.stream.close();
});

test("B-16: the watchdog leaves a socket alone that has just opened", () => {
	const s = start();
	s.socket().open();
	listeners.visibilitychange(); // the phone woke up: no message has arrived yet
	assert.equal(s.socket().readyState, 1);
	assert.equal(FakeSocket.all.length, 1);
	s.stream.close();
});

test("thinking_changed becomes a note and tells the view the level", () => {
	const s = start();
	const levels = [];
	s.stream.on.thinkingSet = (level) => levels.push(level);
	s.socket().open();
	s.socket().deliver(history());
	s.socket().deliver({ seq: 1, event: { type: "thinking_changed", thinking: "low" } });
	assert.deepEqual(levels, ["low"]);
	assert.deepEqual(shape(s.stream), ["note:Thinking: low"]);
	assert.equal(s.stream.transcript.thinking, "low");
});

// --- temporary chats (API level 4) ---

test("a temporary chat's stream reports the moved end and, once it ended, does not reconnect", () => {
	for (const [reason, message] of [["expired", "This temporary chat has ended: nothing was said in it for 60 minutes."],
		["lost", "This temporary chat has ended: its scratch space was lost."], ["deleted", "This temporary chat has ended."]]) {
		const s = start();
		s.socket().open();
		s.socket().deliver(history({ chat: { id: "c", name: "", temporary: true, expires: "2026-12-19T11:00:00Z" } }));
		s.socket().deliver({ seq: 1, event: { type: "expires", expires: "2026-12-19T11:42:07Z" } });
		assert.deepEqual(s.seen.expires, ["2026-12-19T11:42:07Z"]);
		s.socket().deliver({ type: "closed", reason, message });
		assert.deepEqual(s.seen.ended, [message]);
		assert.deepEqual(s.seen.gone, [], "not the notice of a chat that was deleted");
		s.socket().close(); // the server hangs up after the notice
		runTimers();
		assert.equal(FakeSocket.all.length, 1, `no reconnect after ${reason}`);
	}
});

test("an ordinary chat that was deleted is gone, not ended; lagging reconnects", () => {
	const s = start();
	s.socket().open();
	s.socket().deliver(history());
	s.socket().deliver({ type: "closed", reason: "lagging" });
	assert.deepEqual([s.seen.gone, s.seen.ended], [[], []]);
	const ws = reconnect(s);
	ws.deliver(history());
	ws.deliver({ type: "closed", reason: "deleted" });
	assert.deepEqual([s.seen.gone, s.seen.ended], [[""], []]);
});

test("a 404 on a temporary chat is its end, in the server's words", async () => {
	// The page made it, so it is known to be one before any opening.
	const s = start(true);
	chatStatus = 404;
	s.socket().close();
	await tick();
	await tick();
	assert.deepEqual([s.seen.ended, s.seen.gone], [["no such chat"], []]);
	runTimers();
	assert.equal(FakeSocket.all.length, 1, "no further attempt");
});

test("a chat that said it is temporary in its opening ends with a 404 as well", async () => {
	const s = start();
	s.socket().open();
	s.socket().deliver(history({ chat: { id: "c", name: "", temporary: true } }));
	s.socket().close(); // the server restarted: the chat went with it
	runTimers();
	chatStatus = 404;
	s.socket().close(); // the next handshake is refused
	await tick();
	await tick();
	assert.deepEqual([s.seen.ended, s.seen.gone], [["no such chat"], []]);
});

test("a budget error is not shown as a retryable provider failure", () => {
	const s = start();
	s.socket().open();
	s.socket().deliver(history());
	s.socket().deliver({ seq: 1, event: { type: "agent_start" } });
	s.socket().deliver({ seq: 2, event: { type: "message_end", message: { role: "assistant", content: [], stopReason: "error", errorMessage: '429: {"message":"the daily LLM budget of this server is used up"}' } } });
	s.socket().deliver({ seq: 3, event: { type: "auto_retry_start", attempt: 1, maxAttempts: 3, delayMs: 2000 } });
	assert.equal(s.stream.transcript.items.at(-1).error, "The daily LLM budget of this server is used up.");
	assert.equal(s.seen.phases.some((p) => p.includes("Retry")), false, s.seen.phases.join(" | "));
	s.stream.close();
});

test("a !command of another window becomes a note", () => {
	const s = start();
	s.socket().open();
	s.socket().deliver(history());
	s.socket().deliver({ seq: 1, event: { type: "user_shell", client_id: "x", message: { role: "bashExecution", command: "ls", output: "a\nb\n", exitCode: 0 } } });
	assert.deepEqual(shape(s.stream), ["note:$ ls\na\nb"]);
});

// --- several clients in one chat: the history names the senders ---

const sentBy = (text, id) => ({ ...userEntry(text), client_id: id });
const named = (extra = {}) => history({ client_ids: true, ...extra });

test("the history says which own messages arrived: they show once, repeats of old words stay", () => {
	const s = start();
	s.socket().open();
	s.socket().deliver(named({ running: true, seq: 1 }));
	s.stream.prompt("arrived", [], false, "id-1");
	s.socket().deliver({ type: "ack", client_id: "id-1", disposition: "queued" });
	s.stream.prompt("yes", [], false, "id-2");
	const ws = reconnect(s);
	// The other "yes" is the phone's, or an earlier one.
	ws.deliver(named({ epoch: "e2", entries: [userEntry("yes"), sentBy("arrived", "id-1"), answerEntry("ok")] }));
	assert.deepEqual(shape(s.stream), ["user:yes", "user:arrived", "assistant:ok", "user:yes:sending"]);
	assert.deepEqual(prompts(ws).map((p) => p.client_id), ["id-2"]);
	s.stream.close();
});

test("messages the server had taken and not read are sent again after its restart", () => {
	const s = start();
	s.socket().open();
	s.socket().deliver(named({ running: true, seq: 1 }));
	s.stream.prompt("queued", [], true, "id-1");
	s.socket().deliver({ type: "ack", client_id: "id-1", disposition: "queued" });
	s.stream.prompt("started", [], false, "id-2");
	s.socket().deliver({ type: "ack", client_id: "id-2", disposition: "started" });
	const ws = reconnect(s);
	ws.deliver(named({ epoch: "e2" }));
	assert.deepEqual(prompts(ws).map((p) => [p.client_id, p.follow_up]), [["id-1", true], ["id-2", false]]);
	assert.deepEqual(shape(s.stream), ["user:queued:sending", "user:started:sending"]);
	// Stopped by another device meanwhile: the words come back.
	ws.deliver({ type: "error", client_id: "id-1", code: "stopped", message: "stopped" });
	assert.deepEqual(s.seen.restored, ["queued"]);
	s.stream.close();
});

test("the assistant dies with a queued message: it can be sent again", () => {
	const s = start();
	s.socket().open();
	s.socket().deliver(named({ running: true, seq: 1 }));
	s.stream.prompt("next", [], false, "id-1");
	s.socket().deliver({ type: "ack", client_id: "id-1", disposition: "queued" });
	s.socket().deliver({ seq: 2, event: { type: "error", fatal: true, message: "gone" } });
	assert.ok(shape(s.stream).includes("user:next:failed"), shape(s.stream).join());
	s.stream.close();
});

test("a kept Stop does not hit a run that another device started since", () => {
	const s = start();
	s.socket().open();
	s.socket().deliver(named({ running: true, seq: 3, run_started: "2026-12-24T10:00:00Z" }));
	s.stream.abort(); // into a socket that is dead already
	let ws = reconnect(s);
	ws.deliver(named({ running: true, seq: 4, run_started: "2026-12-24T10:00:00Z" }));
	assert.deepEqual(ws.sent, [{ type: "abort" }], "the same run");
	ws = reconnect(s);
	ws.deliver(named({ running: true, seq: 9, run_started: "2026-12-24T10:05:00Z" }));
	assert.deepEqual(ws.sent, [], "another one");
	s.stream.close();
});

test("questions on screen are closed when they may have been answered elsewhere", () => {
	const s = start();
	s.socket().open();
	s.socket().deliver(named({ running: true, seq: 3 }));
	const before = s.seen.stale;
	let ws = reconnect(s);
	ws.deliver({ type: "resumed", running: true, seq: 3, epoch: "e1" });
	assert.equal(s.seen.stale, before, "the replay would say so");
	ws = reconnect(s);
	ws.deliver({ type: "resumed", running: false, seq: 9, epoch: "e1" });
	assert.equal(s.seen.stale, before + 1);
	s.stream.close();
});
