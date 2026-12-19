// Sharing: the request the dialog builds, the link it shows, and the
// public page drawn from a share's data.json.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { find } from "./fakedom.mjs";

const { DEFAULT_DAYS, EXPIRIES, expiryText, shareLink, shareRequest } = await import("../dist/sharing.js");
const { FOOT, GONE, isShare, renderNotice, renderShare, shareID } = await import("../dist/sharepage.js");
const data = JSON.parse(readFileSync(new URL("./share_data.json", import.meta.url), "utf8"));

test("the dialog's request: entries for an answer, none for the whole chat", () => {
	const choice = { bot: "b1", chat: "c1", entries: ["u2", "a2"], title: " My title ", days: 7, photos: false };
	assert.deepEqual(shareRequest(choice), { bot: "b1", chat: "c1", entries: ["u2", "a2"], title: "My title", expires_days: 7, photos: false });
	// The whole chat, the chat's own name, no end, with photos.
	assert.deepEqual(shareRequest({ ...choice, entries: null, title: "  ", days: 0, photos: true }), { bot: "b1", chat: "c1", expires_days: 0, photos: true });
	assert.deepEqual(EXPIRIES.map(([days]) => days), [0, 1, 7, 30]);
	assert.equal(DEFAULT_DAYS, 7);
});

test("the link is the server's public address, or its path behind this page's", () => {
	assert.equal(shareLink({ url: "https://pub.example/s/abc", path: "/s/abc" }, "http://localhost:8080"), "https://pub.example/s/abc");
	assert.equal(shareLink({ path: "/s/abc" }, "http://localhost:8080"), "http://localhost:8080/s/abc");
	assert.equal(shareLink({ path: "/s/abc" }, "https://host/"), "https://host/s/abc");
	assert.equal(expiryText(undefined), "never expires");
	assert.match(expiryText("2026-12-26T10:00:00Z"), /^expires .*2026/);
});

test("the id of a share is read from the path, and from nothing else", () => {
	assert.equal(shareID("/s/Ab3_x-9"), "Ab3_x-9");
	assert.equal(shareID("/s/abc/"), "abc");
	for (const path of ["/", "/s/", "/s/a/b", "/s/a.b", "/s/..%2f", "/x/abc", "/s/a?b"]) assert.equal(shareID(path), "", path);
});

test("the public page shows title, bot, date and the messages", () => {
	const page = renderShare(data, "abc");
	assert.equal(find(page, "h1")[0].textContent, "Circles & <b>squares</b>"); // text, not markup
	assert.equal(find(page, "b").length, 0);
	assert.match(find(page, ".share-meta")[0].textContent, /^Ada · .*2026/);
	assert.deepEqual(find(page, ".msg").map((m) => (m.classList.contains("user") ? "user" : "assistant")), ["user", "assistant", "user", "assistant"]);
	assert.equal(find(page, ".bubble")[0].textContent, "Draw a circle <script>alert(1)</script>");
	assert.equal(find(page, "script").length, 0);
	// Answers are Markdown, with the model that gave them.
	assert.equal(find(page, ".md strong")[0].textContent, "it");
	assert.equal(find(page, "a[href=\"https://example.org/\"]").length, 1);
	assert.deepEqual(find(page, ".msg-model").map((m) => m.textContent), ["gemma4 31B"]);
	assert.equal(find(page, ".share-foot")[0].textContent, FOOT);
});

test("the public page draws SVG the safe way and photos from the share", () => {
	const page = renderShare(data, "abc");
	assert.equal(find(page, ".svg-figure").length, 1);
	assert.match(find(page, "img.svg-img")[0].attrs.src, /^blob:/);
	assert.equal(find(page, "circle").length, 0);
	assert.deepEqual(find(page, ".attachments img").map((i) => i.attrs.src), ["/s/abc/photo/0", "/s/abc/photo/1", "/s/abc/photo/2"]);
});

test("the public page needs no style attribute and links nowhere into the app", () => {
	const page = renderShare(data, "abc");
	const all = [page, ...find(page, "div, span, a, img, button, header, footer, article, h1, p, pre, code")];
	assert.ok(all.every((el) => el.attrs.style === undefined)); // the page's policy allows none
	assert.deepEqual(find(page, "a").map((a) => a.attrs.href).filter((href) => !href.startsWith("https://example.org")), []);
});

test("what is not a share is a link that does not exist", () => {
	assert.ok(isShare(data));
	for (const bad of [null, "x", {}, { messages: "no" }, { messages: [{ role: "user" }] }, { error: "not found", code: "not_found" }]) assert.ok(!isShare(bad));
	const page = renderNotice(GONE);
	assert.equal(find(page, ".share-gone")[0].textContent, "This link does not exist or has expired.");
	assert.equal(find(page, ".share-foot")[0].textContent, "Shared from assistants");
});

test("the share page's shell loads only its own scripts and styles", () => {
	const html = readFileSync(new URL("../static/share.html", import.meta.url), "utf8");
	const refs = [...html.matchAll(/(?:src|href)="([^"]+)"/g)].map((m) => m[1]);
	assert.deepEqual(refs, ["/logo.svg", "/style.css", "/share.css", "/js/share.js"]);
	assert.ok(!/<style|style=|<script(?![^>]*\bsrc=)|\bon\w+=/.test(html)); // nothing inline
	// The modules behind share.js: none that needs a login or keeps anything.
	const seen = new Set();
	const walk = (file) => {
		if (seen.has(file)) return;
		seen.add(file);
		const src = readFileSync(new URL(`../dist/${file}`, import.meta.url), "utf8");
		for (const m of src.matchAll(/from "\.\/([\w.]+)"/g)) walk(m[1]);
		assert.ok(!/localStorage|sessionStorage|api\.js|same-origin/.test(src), file);
	};
	walk("share.js");
	assert.deepEqual([...seen].sort(), ["dom.js", "lightbox.js", "md.js", "share.js", "sharepage.js", "speech.js", "svg.js"]);
});
