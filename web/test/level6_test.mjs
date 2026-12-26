// What API level 6 brought to the web UI, as far as it is logic: the
// browser's question before it sends (its model, its queue, its words),
// the form of a saved login, the browser part of a bot's profile, the
// two commands, and how a call of the browser tool reads.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import "./fakedom.mjs";

const { api } = await import("../dist/api.js");
const { browserAction, ConfirmQueue, countdown, GONE, GRACE, MASK, originsOf, outcome, outcomeOf, parseConfirmation, plain, titleOf, yesLabel, noLabel } = await import("../dist/confirm.js");
const { addDomain, browserFields, checkForm, deleteText, readDomain, readOrigins, sentence, usedBy, vaultFields } = await import("../dist/vault.js");
const { find, menuGroups, unavailable } = await import("../dist/commands.js");
const { askable, botWaiting, isWaiting, noteWaiting, pollWaiting } = await import("../dist/waiting.js");
const { summarise, toolLabel } = await import("../dist/transcript.js");

const { browserSection } = await import("../dist/botbrowser.js");

test("new bots can browse, ask before submitting and start without logins", () => {
	const host = { api: 7, browser: true, vault: false };
	const form = browserSection({}, host);
	assert.equal(form.value().browser, true);
	assert.equal(form.value().browser_submit, "ask");
	assert.deepEqual(form.value().vault, []);
	form.el.querySelector(".bot-browser").checked = false;
	assert.equal(form.value().browser, false);
	assert.equal(browserSection({ id: "old" }, host).value().browser, false);
	assert.equal(browserSection({ browser: false }, host).value().browser, false);
	assert.deepEqual(browserSection({}, { ...host, browser: false }).value(), {});
});

const NOW = Date.parse("2026-12-19T10:00:00Z");
const SUBMIT = {
	type: "browser_confirm", id: "9c1f", kind: "submit",
	text: "The page wants to send this to https://example.org/form (POST):\n- Name: Ada\n",
	requests: [{ origin: "https://example.org", path: "/form", method: "post",
		fields: [{ label: "Name", value: "Ada" }, { label: "Password", value: "hunter2", masked: true }],
		files: ["report.pdf"], other_fields: ["csrf", "newsletter"] }],
	expires_at: "2026-12-19T10:02:00Z", expires_in_seconds: 110,
};
const LOGIN = { id: "aa01", kind: "login", text: "Type the saved login Gazette into https://example.org?", login: { label: "Gazette", origin: "https://example.org", username: "ada" }, expires_at: "2026-12-19T10:01:00Z" };

test("a confirmation is read with distrust: masked values never show, control characters go", () => {
	const c = parseConfirmation(SUBMIT, NOW);
	assert.equal(c.kind, "submit");
	assert.deepEqual(originsOf(c), ["https://example.org"]);
	assert.equal(c.requests[0].method, "POST");
	assert.deepEqual(c.requests[0].fields, [{ label: "Name", value: "Ada", masked: false }, { label: "Password", value: MASK, masked: true }]);
	assert.deepEqual(c.requests[0].files, ["report.pdf"]);
	assert.deepEqual(c.requests[0].others, ["csrf", "newsletter"]);
	assert.equal(c.expiresAt, Date.parse("2026-12-19T10:02:00Z"));
	// A page's label with an escape sequence, a bidi override and a line break in it.
	assert.equal(plain("Na\u001b[31mme\u202e\nx"), "Na [31mme x");
	assert.equal(plain(42), "");
	assert.ok(plain("x".repeat(500)).length <= 200);
	// Not a question: nothing half-understood is asked.
	for (const bad of [null, "x", {}, { id: "1", kind: "delete" }, { kind: "submit" }]) assert.equal(parseConfirmation(bad, NOW), null);
	// Without a moment from the server, its seconds count from now.
	assert.equal(parseConfirmation({ id: "1", kind: "submit", expires_in_seconds: 30 }, NOW).expiresAt, NOW + 30000);
});

test("a login question names the login, the site and the user, and no password", () => {
	const c = parseConfirmation(LOGIN, NOW);
	assert.deepEqual(c.login, { label: "Gazette", origin: "https://example.org", username: "ada" });
	assert.deepEqual(originsOf(c), ["https://example.org"]);
	assert.equal(titleOf(c), "Sign in with a saved login?");
	assert.deepEqual([yesLabel(c), noLabel(c)], ["Sign in", "Don't sign in"]);
	const s = parseConfirmation(SUBMIT, NOW);
	assert.equal(titleOf(s), "Send this form?");
	assert.deepEqual([yesLabel(s), noLabel(s)], ["Send", "Don't send"]);
});

test("the countdown and the line a question leaves in the chat", () => {
	assert.equal(countdown(NOW + 105000, NOW), "1:45");
	assert.equal(countdown(NOW + 400, NOW), "0:01");
	assert.equal(countdown(NOW - 5000, NOW), "0:00");
	assert.equal(countdown(0, NOW), "");
	const s = parseConfirmation(SUBMIT, NOW), l = parseConfirmation(LOGIN, NOW);
	assert.equal(outcome(s, "yes"), "You allowed sending to https://example.org.");
	assert.equal(outcome(s, "no"), "Not sent: you declined.");
	assert.equal(outcome(s, "expired"), "Not sent: nobody answered in time.");
	assert.equal(outcome(s, "aborted"), "Not sent: the run was stopped.");
	assert.equal(outcome(l, "yes"), "You allowed the saved login Gazette.");
	assert.equal(outcome(l, "no"), "Saved login not used: you declined.");
	assert.equal(outcome(l, "expired"), "Saved login not used: nobody answered in time.");
	assert.equal(outcome(s, "gone"), GONE);
	assert.equal(outcomeOf("yes"), "yes");
	assert.equal(outcomeOf("something new"), "aborted");
});

test("questions wait one after another, a replayed one is not asked twice", () => {
	const q = new ConfirmQueue();
	const a = parseConfirmation(SUBMIT, NOW), b = parseConfirmation(LOGIN, NOW);
	assert.equal(q.add(a), true);
	assert.equal(q.add(parseConfirmation(SUBMIT, NOW)), false, "the stream replays its events to a client that joins");
	q.add(b);
	assert.equal(q.size, 2);
	assert.equal(q.current.id, "9c1f");
	assert.equal(q.until, a.expiresAt);
	assert.equal(q.close("9c1f").id, "9c1f");
	assert.equal(q.close("9c1f"), undefined, "closed once: one line in the chat");
	assert.equal(q.current.id, "aa01");
	assert.equal(q.close("aa01").kind, "login");
	assert.equal(q.current, undefined);
});

test("the list route puts the queue right: what waits is added, what ended unseen is let go", () => {
	const q = new ConfirmQueue();
	const a = parseConfirmation(SUBMIT, NOW), b = parseConfirmation(LOGIN, NOW);
	q.add(a);
	// Asked while a was known; the answer names only b: a ended meanwhile.
	assert.deepEqual(q.reconcile([b], ["9c1f"]).map((c) => c.id), ["9c1f"]);
	assert.deepEqual(q.ids, ["aa01"]);
	// A question that arrived by the stream after the list was asked stays.
	q.add(a);
	assert.deepEqual(q.reconcile([b], ["aa01"]), []);
	assert.deepEqual(q.ids, ["aa01", "9c1f"]);
	// One whose end the stream never told is overdue a moment after its time.
	assert.deepEqual(q.overdue(b.expiresAt + GRACE - 1).map((c) => c.id), []);
	assert.deepEqual(q.overdue(b.expiresAt + GRACE + 1).map((c) => c.id), ["aa01"]);
});

test("the routes of the confirmations and of the vault", async () => {
	const calls = [];
	globalThis.fetch = async (path, init = {}) => {
		calls.push(`${init.method ?? "GET"} ${path}${typeof init.body === "string" ? ` ${init.body}` : ""}`);
		const gone = path.endsWith("/gone");
		const body = gone ? '{"error":"This question is not waiting any more: it was answered or has expired.","code":"confirmation_gone"}'
			: path === "/api/confirmations" ? JSON.stringify({ confirmations: [{ ...LOGIN, bot_id: "b1", chat_id: "c1" }] })
			: path.endsWith("/confirmations") ? JSON.stringify({ confirmations: [LOGIN] }) : path === "/api/vault" && init.method === "GET" ? '{"entries":[{"id":"e1","totp":true}]}' : '{"ok":true}';
		return { status: gone ? 404 : 200, ok: !gone, text: async () => body, headers: { get: () => null } };
	};
	assert.equal((await api.allConfirmations())[0].chat_id, "c1");
	assert.equal((await api.confirmations("b1", "c1"))[0].id, "aa01");
	await api.answerConfirmation("b1", "c1", "9c 1f", "yes");
	await assert.rejects(api.answerConfirmation("b1", "c1", "gone", "no"), (e) => e.status === 404 && e.code === "confirmation_gone");
	assert.equal((await api.vault())[0].totp, true);
	await api.createVaultEntry({ label: "Gazette", origins: ["https://example.org"], username: "ada", password: "s3cret", totp_secret: "ABCDEFGHIJKLMNOP" });
	await api.putVaultEntry("e 1", { label: "Paper" });
	await api.putVaultEntry("e 1", { totp_secret: "PONMLKJIHGFEDCBA" });
	await api.putVaultEntry("e 1", { totp_secret: "" });
	await api.deleteVaultEntry("e1");
	assert.deepEqual(calls, [
		"GET /api/confirmations",
		"GET /api/bots/b1/chats/c1/confirmations",
		'POST /api/bots/b1/chats/c1/confirmations/9c%201f {"answer":"yes"}',
		'POST /api/bots/b1/chats/c1/confirmations/gone {"answer":"no"}',
		"GET /api/vault",
		'POST /api/vault {"label":"Gazette","origins":["https://example.org"],"username":"ada","password":"s3cret","totp_secret":"ABCDEFGHIJKLMNOP"}',
		'PUT /api/vault/e%201 {"label":"Paper"}',
		'PUT /api/vault/e%201 {"totp_secret":"PONMLKJIHGFEDCBA"}',
		'PUT /api/vault/e%201 {"totp_secret":""}',
		"DELETE /api/vault/e1",
	]);
});

test("the sites of a login: cut down to the origin, https unless said, http with a warning", () => {
	assert.deepEqual(readOrigins("example.org\nhttps://shop.example.org/login?x=1, https://example.org").origins, ["https://example.org", "https://shop.example.org"]);
	assert.equal(readOrigins("https://example.org:8443/a").origins[0], "https://example.org:8443");
	const http = readOrigins("http://intranet.test");
	assert.deepEqual(http.origins, ["http://intranet.test"]);
	assert.match(http.warning, /not encrypted/);
	assert.equal(readOrigins("https://example.org").warning, "");
	assert.match(readOrigins("").error, /needs the site/);
	assert.match(readOrigins("ftp://example.org").error, /not a site like/);
	assert.match(readOrigins("https://*.example.org").error, /not a site like/);
	assert.match(readOrigins("https://user:pw@example.org").error, /not a site like/);
	assert.match(readOrigins("a.test b.test c.test d.test e.test f.test").error, /at most 5/);
});

test("the form of a login: a new one needs a password, a change keeps the stored one when none is typed", () => {
	const form = { label: " Gazette ", origins: "example.org", username: " ada ", password: "", notes: "" };
	assert.equal(checkForm(form, false), "A login needs a password.");
	assert.equal(checkForm(form, true), "");
	assert.equal(checkForm({ ...form, label: " " }, true), "A login needs a label.");
	assert.match(checkForm({ ...form, label: "x".repeat(61) }, true), /at most 60/);
	assert.match(checkForm({ ...form, origins: "exa<mple" }, true), /not a site like/);
	// No password key at all when none was typed: absent keeps the stored one.
	assert.deepEqual(vaultFields(form), { label: "Gazette", origins: ["https://example.org"], username: "ada", notes: "" });
	assert.equal(vaultFields({ ...form, password: " s3cret " }).password, " s3cret ", "a password is sent as typed");
	assert.equal(sentence("a login needs a password"), "A login needs a password.");
	assert.equal(sentence("Not found. It may have been deleted."), "Not found. It may have been deleted.");
});

test("the vault form sends a one-time-code seed only to set or remove it", () => {
	const form = { label: "Gazette", origins: "example.org", username: "", password: "", notes: "" };
	assert.equal(Object.hasOwn(vaultFields(form), "totp_secret"), false);
	assert.equal(vaultFields({ ...form, totpSecret: "ABCDEFGHIJKLMNOP" }).totp_secret, "ABCDEFGHIJKLMNOP");
	assert.equal(vaultFields({ ...form, totpSecret: "" }).totp_secret, "");
});

test("deleting a login says which bots lose it", () => {
	const bots = [{ name: "Ada", vault: ["e1", "e2"] }, { name: "Bo", vault: ["e2"] }, { name: "Cy" }];
	assert.deepEqual(usedBy("e2", bots), ["Ada", "Bo"]);
	assert.equal(deleteText(usedBy("e2", bots)), "These bots lose it: Ada, Bo.");
	assert.equal(deleteText(usedBy("e9", bots)), "No bot uses it.");
});

test("the domains that need no confirmation: host names, pasted addresses cut down, no wildcards", () => {
	assert.deepEqual(readDomain(" Example.ORG "), { domain: "example.org", error: "" });
	assert.equal(readDomain("https://shop.example.org:8443/cart?x=1").domain, "shop.example.org");
	assert.match(readDomain("*.example.org").error, /No wildcards/);
	assert.match(readDomain("exa mple").error, /not a host name/);
	assert.deepEqual(addDomain(["example.org"], "example.org"), { list: ["example.org"], error: "" });
	assert.deepEqual(addDomain(["example.org"], "b.test").list, ["example.org", "b.test"]);
	assert.match(addDomain(Array.from({ length: 50 }, (_, i) => `h${i}.test`), "one.more").error, /At most 50/);
	assert.deepEqual(browserFields(true, "allow-domains", ["a.test"], ["e1"]), { browser: true, browser_submit: "allow-domains", browser_domains: ["a.test"], vault: ["e1"] });
	assert.equal(browserFields(false, "everything", [], []).browser_submit, "ask", "a word that is no policy is the careful one");
});

test("/browser and /vault: in the list, in the menu, and unavailable with the reason", () => {
	const NEW = { api: 6, shares: true, temporaryOff: "", browserOff: "", vault: true };
	assert.equal(find("logins").name, "vault");
	assert.equal(unavailable(find("browser"), NEW), "");
	assert.equal(unavailable(find("vault"), NEW), "");
	assert.match(unavailable(find("browser"), { ...NEW, api: 5 }), /too old.*0\.5\.0/);
	assert.match(unavailable(find("vault"), { ...NEW, api: 5 }), /too old.*0\.5\.0/);
	assert.equal(unavailable(find("browser"), { ...NEW, browserOff: "The browser pod is not configured." }), "The browser pod is not configured.");
	assert.equal(unavailable(find("vault"), { ...NEW, vault: false }), "This server keeps no saved logins.");
	const entries = menuGroups({ ...NEW, api: 5 }, true).flatMap((g) => g.entries);
	assert.match(entries.find((e) => e.run === "browser").off, /too old/);
	assert.match(entries.find((e) => e.run === "vault").off, /too old/);
	assert.equal(menuGroups(NEW, false).flatMap((g) => g.entries).some((e) => e.run === "browser"), false, "the bot's entries need a bot");
});

test("a call of the browser tool reads at a glance", () => {
	assert.equal(browserAction({ action: "open", url: "https://example.org/news?utm=1#top" }), "open example.org/news");
	assert.equal(browserAction({ action: "open", url: "https://example.org/" }), "open example.org");
	assert.equal(browserAction({ action: "fill", fields: { Name: "Ada", Email: "a@b.c", Copy: true } }), "fill 3 fields");
	assert.equal(browserAction({ action: "fill", fields: { Name: "Ada" } }), "fill 1 field");
	assert.equal(browserAction({ action: "fill", ref: "Name", text: "Ada" }), "fill 'Name'");
	assert.equal(browserAction({ action: "click", ref: "Sign in" }), "click 'Sign in'");
	assert.equal(browserAction({ action: "click", ref: 7 }), "click 7");
	assert.equal(browserAction({ action: "find", text: "rates" }), "find 'rates'");
	assert.equal(browserAction({ action: "read" }), "read the page");
	assert.equal(browserAction({ action: "outline" }), "list the elements");
	assert.equal(browserAction({ action: "back" }), "go back");
	assert.equal(browserAction({ action: "screenshot" }), "take a screenshot");
	assert.equal(browserAction({ action: "login", login: "Gazette" }), "sign in with the saved login 'Gazette'");
	assert.equal(browserAction({ action: "dance\u001b[2J" }), "dance [2J");
	const call = { id: "1", name: "browser", args: { action: "click", ref: "Send message" }, state: "done", output: "" };
	assert.deepEqual(toolLabel(call), { verb: "Browser", detail: "click 'Send message'", group: "browser" });
	assert.equal(summarise([call, call]), "Used the browser 2 times");
});

test("the sidebar's mark: a chat waits until its question's time is up", () => {
	assert.equal(noteWaiting("b1", "c1", NOW + 60000), true);
	assert.equal(noteWaiting("b1", "c1", NOW + 90000), false, "still waiting: nothing to redraw");
	assert.equal(isWaiting("c1", NOW), true);
	assert.equal(botWaiting("b1", NOW), 1);
	assert.equal(botWaiting("b2", NOW), 0);
	assert.equal(isWaiting("c1", NOW + 90000 + GRACE + 1), false, "the server has said no by then");
	assert.equal(noteWaiting("b1", "c1", 0), true);
	assert.equal(isWaiting("c1", NOW), false);
	assert.deepEqual(askable([{ id: "a", browser: true, running: 1 }, { id: "b", browser: true, running: 0 }, { id: "c", running: 2 }]).map((b) => b.id), ["a"]);
});

test("the sidebar asks every chat's questions with one request", async () => {
	const oldFetch = globalThis.fetch;
	globalThis.fetch = async (path) => ({
		status: 200, ok: true, headers: { get: () => null },
		text: async () => JSON.stringify({ confirmations: path === "/api/confirmations" ? [{ ...LOGIN, bot_id: "b1", chat_id: "c1" }] : [] }),
	});
	try {
		assert.equal(await pollWaiting([], [], "", "", NOW), true);
		assert.equal(isWaiting("c1", NOW), true);
		assert.equal(botWaiting("b1", NOW), 1);
	} finally {
		globalThis.fetch = oldFetch;
		noteWaiting("b1", "c1", 0);
	}
});

test("an old server is asked chat by chat", async () => {
	const oldFetch = globalThis.fetch;
	globalThis.fetch = async (path) => {
		const p = String(path);
		const all = p === "/api/confirmations";
		const body = all ? '{"error":"not found"}'
			: p === "/api/bots/b1/chats" ? JSON.stringify({ chats: [{ id: "c1", running: true }] })
			: p.endsWith("/chats/c1/confirmations") ? JSON.stringify({ confirmations: [LOGIN] }) : "{}";
		return { status: all ? 404 : 200, ok: !all, headers: { get: () => null }, text: async () => body };
	};
	try {
		assert.equal(await pollWaiting([{ id: "b1", browser: true, running: 1 }], [], "", "", NOW + 5000), true);
		assert.equal(isWaiting("c1", NOW + 5000), true);
	} finally {
		globalThis.fetch = oldFetch;
		noteWaiting("b1", "c1", 0);
	}
});

test("a stale empty all-chats answer does not erase a newer stream mark", async () => {
	const oldFetch = globalThis.fetch;
	let release;
	const held = new Promise((r) => { release = r; });
	let saw;
	const asked = new Promise((r) => { saw = r; });
	globalThis.fetch = async () => {
		saw();
		await held;
		return { status: 200, ok: true, headers: { get: () => null }, text: async () => JSON.stringify({ confirmations: [] }) };
	};
	const at = NOW + 10000;
	try {
		const poll = pollWaiting([], [], "", "", at);
		await asked;
		assert.equal(noteWaiting("b1", "c1", at + 60000), true);
		release();
		await poll;
		assert.equal(isWaiting("c1", at), true, "the stream's mark is newer than the empty answer");
	} finally {
		globalThis.fetch = oldFetch;
		noteWaiting("b1", "c1", 0);
	}
});

test("a stale nonempty all-chats answer does not resurrect a mark the stream cleared", async () => {
	const oldFetch = globalThis.fetch;
	let release;
	const held = new Promise((r) => { release = r; });
	let saw;
	const asked = new Promise((r) => { saw = r; });
	globalThis.fetch = async () => {
		saw();
		await held;
		return { status: 200, ok: true, headers: { get: () => null }, text: async () => JSON.stringify({ confirmations: [{ ...LOGIN, bot_id: "b1", chat_id: "c1" }] }) };
	};
	const at = NOW + 15000;
	try {
		assert.equal(noteWaiting("b1", "c1", at + 60000), true);
		const poll = pollWaiting([], [], "", "", at);
		await asked;
		assert.equal(noteWaiting("b1", "c1", 0), true);
		release();
		await poll;
		assert.equal(isWaiting("c1", at), false, "the stream's clear is newer than the list");
	} finally {
		globalThis.fetch = oldFetch;
		noteWaiting("b1", "c1", 0);
	}
});

test("the web UI's commands of level 6 are the shared list's", () => {
	const shared = JSON.parse(readFileSync(new URL("../../testdata/commands.json", import.meta.url), "utf8")).commands;
	for (const name of ["browser", "vault"]) {
		const want = shared.find((c) => c.name === name), got = find(name);
		assert.deepEqual([got.aliases, got.args, got.group, got.does, got.level, got.feature], [want.aliases, want.args, want.group, want.does, want.level, want.feature]);
	}
});

test("mail approval displays the entire email and recipient", () => {
	const text = "To: a@example.org\nSubject: Hello\n\n" + "x".repeat(7900);
	const q = parseConfirmation({ id: "email", kind: "mail", recipient: "a@example.org", text });
	assert.equal(titleOf(q), "Send this email?");
	assert.deepEqual(originsOf(q), ["a@example.org"]);
	assert.equal(q.text, text);
	assert.equal(noLabel(q), "Don't send");
});

test("the open chat recovers a missed mail prompt without replacing a visible one", async () => {
	globalThis.matchMedia ??= () => ({ matches: false });
	const { ChatView } = await import("../dist/chatview.js");
	let syncs = 0;
	const view = { dock: { waiting: false, sync() { syncs++; } } };
	ChatView.prototype.recoverApproval.call(view);
	assert.equal(syncs, 1);
	view.dock.waiting = true;
	ChatView.prototype.recoverApproval.call(view);
	assert.equal(syncs, 1);
});
