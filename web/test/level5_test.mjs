// What API level 5 brought to the web UI, as far as it is logic: a
// profile picture before the bot exists (the routes asked, and where
// the dialog gets its pictures from), and "Create bot" as two steps
// whose second may fail without losing the bot.
import assert from "node:assert/strict";
import { test } from "node:test";
import "./fakedom.mjs";

const { api } = await import("../dist/api.js");
const { botSource, draftSource } = await import("../dist/avatargen.js");
const { createBot } = await import("../dist/botpicture.js");

// serve answers fetch from a table of "METHOD path" → [status, body].
function serve(table) {
	const calls = [];
	globalThis.fetch = async (path, init = {}) => {
		const key = `${init.method ?? "GET"} ${path}`;
		calls.push(typeof init.body === "string" ? `${key} ${init.body}` : key);
		const [status, body] = table[key] ?? [404, '{"error":"not found","code":"not_found"}'];
		return { status, ok: status < 300, text: async () => body, json: async () => JSON.parse(body), blob: async () => new Blob([body]), headers: { get: () => null } };
	};
	return calls;
}

test("the routes of a picture for a bot that is still a form", async () => {
	const calls = serve({
		"POST /api/avatar/prompt": [200, '{"prompt":"A portrait of Ada"}'],
		"POST /api/avatar/generate": [200, '{"preview":"p 1","mime":"image/png"}'],
	});
	assert.equal(await api.draftAvatarPrompt("Ada", "A tutor."), "A portrait of Ada");
	assert.equal((await api.generateDraftAvatar("A portrait of Ada")).preview, "p 1");
	assert.equal(api.draftAvatarPreviewURL("p 1"), "/api/avatar/preview/p%201");
	assert.deepEqual(calls, ['POST /api/avatar/prompt {"name":"Ada","role":"","persona":"A tutor."}', 'POST /api/avatar/generate {"prompt":"A portrait of Ada"}']);
});

test("the dialog of a new bot asks with the form's name and keeps the picture itself", async () => {
	const calls = serve({
		"POST /api/avatar/prompt": [200, '{"prompt":"P"}'],
		"POST /api/avatar/generate": [200, '{"preview":"p1"}'],
		"GET /api/avatar/preview/p1": [200, "PNG"],
	});
	let name = "Ada";
	let kept = null;
	const source = draftSource(() => ({ name, persona: "" }), (blob) => (kept = blob));
	name = "Grace"; // typed after the row was made: the form is read when asked
	assert.equal(await source.prompt(), "P");
	assert.equal((await source.generate("P")).preview, "p1");
	assert.equal(source.previewURL("p1"), "/api/avatar/preview/p1");
	await source.use("p1");
	assert.equal(await kept.text(), "PNG");
	// Nothing was stored anywhere: no bot exists.
	assert.deepEqual(calls, ['POST /api/avatar/prompt {"name":"Grace","role":"","persona":""}', 'POST /api/avatar/generate {"prompt":"P"}', "GET /api/avatar/preview/p1"]);
});

test("the dialog of a bot that exists stores the preview on Use", async () => {
	const calls = serve({ "POST /api/bots/b1/avatar/use": [200, '{"id":"b1","avatar_version":7}'] });
	let got = null;
	await botSource({ id: "b1" }, (b) => (got = b)).use("p1");
	assert.equal(got.avatar_version, 7);
	assert.deepEqual(calls, ['POST /api/bots/b1/avatar/use {"preview":"p1"}']);
});

test("Create bot sends every setting in one request, then the picture", async () => {
	const profile = { name: "Ada", persona: "Short.", model: "p/m", thinking: "high", web: false, images: true, skills: ["bots"], disabled_tools: ["bash"], accent: "#0e9f8e" };
	const calls = serve({
		"POST /api/bots": [201, '{"id":"b1","name":"Ada","avatar_version":0}'],
		"PUT /api/bots/b1/avatar": [200, '{"id":"b1","name":"Ada","avatar_version":3}'],
	});
	const made = await createBot(profile, new Blob(["PNG"]));
	assert.equal(made.pictureError, "");
	assert.equal(made.bot.avatar_version, 3);
	assert.deepEqual(calls, [`POST /api/bots ${JSON.stringify(profile)}`, "PUT /api/bots/b1/avatar"]);
	// Without a picture there is one request.
	calls.length = 0;
	await createBot(profile, null);
	assert.equal(calls.length, 1);
});

test("a picture that cannot be stored leaves the bot created, and says why", async () => {
	const calls = serve({
		"POST /api/bots": [201, '{"id":"b1","name":"Ada","avatar_version":0}'],
		"PUT /api/bots/b1/avatar": [400, '{"error":"The avatar is not a picture.","code":"bad_request"}'],
	});
	const made = await createBot({ name: "Ada" }, new Blob(["x"]));
	assert.equal(made.bot.id, "b1");
	assert.equal(made.pictureError, "The avatar is not a picture.");
	assert.equal(calls.length, 2); // the bot is not made again
	// A bot that was not created is an error, as before.
	serve({ "POST /api/bots": [400, '{"error":"a bot needs a name of at most 60 characters"}'] });
	await assert.rejects(createBot({ name: "" }, null), /needs a name/);
});

test("a bot is named with its role after the name, everywhere", async () => {
	const texts = await import("../dist/texts.js");
	assert.equal(texts.botLabel("Dr. Lagos", "Nutritionist"), "Dr. Lagos · Nutritionist");
	assert.equal(texts.botLabel("Ada", ""), "Ada");
	assert.equal(texts.botLabel("Ada"), "Ada");
	assert.equal(texts.greeting("Dr. Lagos", "Nutritionist"), "Hi, I'm Dr. Lagos, your Nutritionist.");
	assert.equal(texts.greeting("Ada", ""), "Hi, I'm Ada.");
	assert.equal(texts.tempRowTitle({ bot_name: "Dr. Lagos", bot_role: "Nutritionist", name: "Tax notes" }), "Dr. Lagos · Nutritionist · Tax notes");
	assert.equal(texts.tempRowTitle({ bot_name: "Ada", name: "Temporary chat" }), "Ada");
});

test("the suggestion for a new bot's picture is asked with the role", async () => {
	const calls = serve({ "POST /api/avatar/prompt": [200, '{"prompt":"P"}'] });
	await draftSource(() => ({ name: "Dr. Lagos", role: "Nutritionist", persona: "" }), () => {}).prompt();
	assert.deepEqual(calls, ['POST /api/avatar/prompt {"name":"Dr. Lagos","role":"Nutritionist","persona":""}']);
});

test("the public page of a share names the bot with its role", async () => {
	const { renderShare } = await import("../dist/sharepage.js");
	const page = renderShare({ title: "T", created: "2026-01-02T00:00:00Z", bot_name: "Dr. Lagos", bot_role: "Nutritionist", messages: [] }, "abc");
	assert.match(page.querySelector(".share-meta").textContent, /^Dr\. Lagos · Nutritionist · /);
});
