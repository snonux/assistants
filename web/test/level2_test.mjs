// What API level 2 brought to the web UI, as far as it is logic: the
// money in the usage line, unread counts and the title, finding the
// entry of a message that arrived live, pictures of a tool, the routes
// asked, and which actions a message offers.
import assert from "node:assert/strict";
import { test } from "node:test";
import { find } from "./fakedom.mjs";

const { budgetLevel, budgetShare, budgetText, money } = await import("../dist/budget.js");
const { titleWith, unreadCount } = await import("../dist/unread.js");
const { answerText, imagesOf, sameItem, Transcript } = await import("../dist/transcript.js");
const { api, dispositionName } = await import("../dist/api.js");
const { renderItem, carryNodes } = await import("../dist/render.js");
const { branchedFrom } = await import("../dist/texts.js");
globalThis.matchMedia ??= () => ({ matches: false });
const { ChatView } = await import("../dist/chatview.js");

test("the chat menu offers HTML only when the server advertises it", () => {
	const button = { getClientRects: () => [{}] };
	const menu = (info) => ChatView.prototype.menu.call({
		chatID: "chat", host: { api: 7, ...info }, memBtn: button, editBtn: button,
	}).map(({ cls }) => cls).filter((cls) => cls.startsWith("export-"));
	assert.deepEqual(menu({}), ["export-md", "export-md-tools"]);
	assert.deepEqual(menu({ htmlExport: true }), ["export-md", "export-md-tools", "export-html", "export-html-tools"]);
});

test("the usage line shows the money when the server reports it", () => {
	const b = (cost, cap) => ({ usage: { requests: 212, tokens: 4_100_000, cost_usd: cost }, limits: { requests: 3000, tokens: 30_000_000, cost_usd: cap } });
	assert.equal(budgetText(b(0.41, 5)), "Today: 212 of 3k requests · 4.1M of 30M tokens · $0.41 of $5");
	assert.equal(budgetText(b(0.41, 0)), "Today: 212 of 3k requests · 4.1M of 30M tokens · $0.41");
	assert.equal(budgetText(b(0, undefined)), "Today: 212 of 3k requests · 4.1M of 30M tokens · $0");
	assert.equal(budgetText(b(undefined, 5)), "Today: 212 of 3k requests · 4.1M of 30M tokens"); // an older server
	assert.deepEqual([0.005, 12.5, 5, 0.1].map(money), ["$0.01", "$12.50", "$5", "$0.10"]);
	// The money cap counts like the others: the fullest decides.
	assert.equal(budgetShare(b(4, 5)), 0.8);
	assert.equal(budgetLevel(b(4, 5)), "warn");
	assert.equal(budgetLevel(b(5, 5)), "full");
	assert.equal(budgetLevel(b(99, 0)), "");
});

test("unread chats are counted over all bots, without the one being read", () => {
	const bots = [{ unread: 2 }, { unread: 1 }, {}];
	const chats = [{ id: "a", unread: true }, { id: "b" }];
	assert.equal(unreadCount(bots, chats, "", true), 3);
	assert.equal(unreadCount(bots, chats, "a", true), 2); // open and in view: being read
	assert.equal(unreadCount(bots, chats, "a", false), 3); // the page is hidden
	assert.equal(unreadCount(bots, chats, "b", true), 3); // another chat is open
	assert.equal(unreadCount([{}], [], "", true), 0); // an older server
	assert.equal(titleWith(2, "Ada · assistants"), "(2) Ada · assistants");
	assert.equal(titleWith(0, "Ada · assistants"), "Ada · assistants");
});

const user = (id, text) => ({ id, type: "message", timestamp: "", message: { role: "user", content: [{ type: "text", text }] } });
const answer = (id, text) => ({ id, type: "message", timestamp: "", message: { role: "assistant", content: [{ type: "text", text }] } });

test("a message that arrived live is found in the history by its place", () => {
	const live = new Transcript();
	live.reset([user("u1", "one"), answer("a1", "1")]);
	// Two more turns arrive as events: no entry ids.
	live.addMessage({ role: "user", content: [{ type: "text", text: "two" }] }, true);
	live.addMessage({ role: "assistant", content: [{ type: "text", text: "2" }] }, true);
	live.settle(false);
	live.addMessage({ role: "user", content: [{ type: "text", text: "two" }] }, true); // the same words again
	live.addMessage({ role: "assistant", content: [{ type: "text", text: "3" }] }, true);
	live.settle(false);
	live.addPending("c9", "not sent yet", []);
	const fresh = new Transcript();
	fresh.reset([user("u1", "one"), answer("a1", "1"), user("u2", "two"), answer("a2", "2"), user("u3", "two"), answer("a3", "3")]);
	const [, , q2, a2, q3, a3, pending] = live.items;
	assert.deepEqual(sameItem(live.items, q2, fresh.items).entries, ["u2"]);
	assert.deepEqual(sameItem(live.items, q3, fresh.items).entries, ["u3"]);
	assert.deepEqual(sameItem(live.items, a2, fresh.items).entries, ["a2"]);
	assert.deepEqual(sameItem(live.items, a3, fresh.items).entries, ["a3"]);
	assert.equal(sameItem(live.items, pending, fresh.items), undefined);
	// A history that begins later (a compaction) still ends the same.
	const tail = new Transcript();
	tail.reset([user("u3", "two"), answer("a3", "3")]);
	assert.deepEqual(sameItem(live.items, q3, tail.items).entries, ["u3"]);
	// The place is off by one (a message from another device came in
	// between): the text decides when it is unique.
	const more = new Transcript();
	more.reset([user("u1", "one"), answer("a1", "1"), user("u2", "two"), user("u4", "later")]);
	assert.deepEqual(sameItem([live.items[0]], live.items[0], more.items).entries, ["u1"]);
	assert.equal(answerText(a3), "3");
});

test("a tool's pictures are read from details.images, and only that shape", () => {
	assert.deepEqual(imagesOf({ images: [{ path: "out/a.png", name: "A" }, { path: "out/b.webp" }] }), [{ path: "out/a.png", name: "A" }, { path: "out/b.webp", name: "b.webp" }]);
	for (const bad of [undefined, null, "x", {}, { images: "a.png" }, { images: [null, 3, { name: "n" }, { path: "" }, { path: 7 }] }]) assert.deepEqual(imagesOf(bad), []);
	assert.equal(imagesOf({ images: Array.from({ length: 50 }, (_, n) => ({ path: `p${n}.png` })) }).length, 12);
	// From the history and from the live event alike.
	const t = new Transcript();
	t.toolStart("c1", "bash", {});
	t.toolEnd("c1", "done", false, { images: [{ path: "plot.png", name: "plot.png" }] });
	assert.deepEqual(t.items[0].parts[0].call.images, [{ path: "plot.png", name: "plot.png" }]);
});

test("the name of a download comes from its Content-Disposition", () => {
	assert.equal(dispositionName('attachment; filename="My chat.md"'), "My chat.md");
	assert.equal(dispositionName("attachment; filename=chat.md"), "chat.md");
	assert.equal(dispositionName("attachment; filename=\"x.md\"; filename*=UTF-8''Gr%C3%BC%C3%9Fe.md"), "Grüße.md");
	assert.equal(dispositionName("attachment"), "");
	assert.equal(dispositionName(null), "");
});

test("the level 2 routes are asked as docs/API.md writes them", async () => {
	const calls = [];
	globalThis.fetch = async (path, init = {}) => {
		calls.push(`${init.method ?? "GET"} ${path} ${init.body ?? ""}`.trim());
		const exported = String(path).includes("/export");
		return {
			status: 200, ok: true, text: async () => "{}", blob: async () => new Blob(["# chat"]),
			headers: { get: () => (exported ? 'attachment; filename="chat.md"' : null) },
		};
	};
	await api.fork("b1", "c1", "e7");
	await api.markRead("b1", "c1");
	await api.messages("b1", "c1");
	const file = await api.exportChat("b1", "c1", false);
	await api.exportChat("b1", "c1", true);
	await api.exportChat("b1", "c1", true, "html");
	await api.createShare({ bot: "b1", chat: "c1", expires_days: 7, photos: false });
	await api.shares();
	await api.revokeShare("s 1");
	assert.deepEqual(calls, [
		'POST /api/bots/b1/chats/c1/fork {"entry":"e7"}',
		"POST /api/bots/b1/chats/c1/read {}",
		"GET /api/bots/b1/chats/c1/messages",
		"GET /api/bots/b1/chats/c1/export?format=md",
		"GET /api/bots/b1/chats/c1/export?format=md&tools=1",
		"GET /api/bots/b1/chats/c1/export?format=html&tools=1",
		'POST /api/shares {"bot":"b1","chat":"c1","expires_days":7,"photos":false}',
		"GET /api/shares",
		"DELETE /api/shares/s%201",
	]);
	assert.equal(file.name, "chat.md");
	assert.equal(api.inlineImageURL("out/a b.png"), "/api/files?path=out%2Fa%20b.png&inline=image");
});

const bot = { id: "b", name: "Bot", accent: "#4f6bed", avatar_version: 1 };
const base = { retry() {}, discard() {}, openMemory() {}, askAgain() {} };
const labels = (n) => [n.attrs?.["aria-label"], ...(n.children ?? []).flatMap(labels)].filter(Boolean);
const mine = { key: "u1", role: "user", text: "What is 2 + 2?", attachments: [], parts: [] };

test("Edit is offered on a sent message where the chat can be forked", () => {
	const edited = [];
	const forking = { ...base, edit: (i) => edited.push(i.key), canBranch: () => true };
	const el = renderItem(mine, bot, forking);
	assert.deepEqual(labels(el), ["Ask again", "Edit", "Copy message"]);
	find(el, "button.edit-message")[0].click();
	assert.deepEqual(edited, ["u1"]);
	// An older server, or a message carried over from another chat.
	assert.deepEqual(labels(renderItem(mine, bot, { ...forking, canBranch: () => false })), ["Ask again", "Copy message"]);
	assert.deepEqual(labels(renderItem(mine, bot, base)), ["Ask again", "Copy message"]);
	assert.deepEqual(labels(renderItem({ ...mine, state: "sending" }, bot, forking)), []);
});

const reply = (images) => ({ key: "a1", role: "assistant", text: "", attachments: [], live: false,
	parts: [{ kind: "tool", call: { id: "c1", name: "bash", args: { command: "plot" }, state: "done", output: "ok", images } }, { kind: "text", text: "Done." }] });

test("the pictures of a tool are shown under its group, with a download", () => {
	const el = renderItem(reply([{ path: "out/plot 1.png", name: "plot 1.png" }]), bot, base);
	const [img] = find(el, ".tool-images img");
	assert.equal(img.attrs.src, "/api/files?path=out%2Fplot%201.png&inline=image");
	assert.equal(img.attrs.alt, "plot 1.png");
	assert.equal(find(el, "a.home-image-open")[0].attrs.target, "_blank");
	const [save] = find(el, "a.home-image-download");
	assert.equal(save.attrs.href, "/api/files?path=out%2Fplot%201.png");
	assert.equal(save.attrs.download, "plot 1.png");
	// Not inside the folded list of calls.
	assert.equal(find(find(el, "details.tools")[0], "img").length, 0);
	assert.equal(find(renderItem(reply(undefined), bot, base), ".tool-images").length, 0);
});

test("a picture is carried into the next drawing of its message, not made again", () => {
	const item = reply([{ path: "a.png", name: "a.png" }]);
	const old = renderItem(item, bot, base), fresh = renderItem(item, bot, base);
	const kept = find(old, ".home-image")[0];
	carryNodes(old, fresh);
	assert.equal(find(fresh, ".home-image")[0], kept);
	assert.equal(find(old, ".home-image").length, 0);
});

test("an answer offers a public link only where the server makes them", () => {
	const shared = [];
	const sharing = { ...base, share: (i) => shared.push(i.key), canShare: () => true };
	const el = renderItem(reply(undefined), bot, sharing);
	const [button] = find(el, "button.share-answer");
	assert.equal(button.textContent, "Share");
	button.click();
	assert.deepEqual(shared, ["a1"]);
	assert.equal(find(renderItem(reply(undefined), bot, { ...sharing, canShare: () => false }), "button.share-answer").length, 0);
	assert.equal(find(renderItem(reply(undefined), bot, base), "button.share-answer").length, 0);
	// Node has neither speech synthesis nor a share sheet: no such buttons.
	assert.equal(find(el, "button.read-aloud, button.share-text").length, 0);
	assert.equal(find(el, "button.copy-answer").length, 1);
});

test("the line of a branch names the chat it came from", () => {
	assert.equal(branchedFrom("Holiday plans"), "Branched from Holiday plans");
	assert.equal(branchedFrom(""), "Branched from a chat that no longer exists");
});
