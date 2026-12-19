// The small logic of the page's shell: the budget line, the keyboard
// shortcuts, dictated text, the stored theme.
import assert from "node:assert/strict";
import { test } from "node:test";
import "./fakedom.mjs";

const { budgetLevel, budgetShare, budgetText } = await import("../dist/budget.js");
const { isTextBox, shortcutOf, SHORTCUTS } = await import("../dist/shortcuts.js");
const { dictationError, joinDictated } = await import("../dist/dictate.js");
const { isTheme, themeOf } = await import("../dist/settings.js");

const budget = (requests, tokens, rl = 3000, tl = 30_000_000) => ({ usage: { requests, tokens }, limits: { requests: rl, tokens: tl } });

test("the budget line names requests and tokens with their caps", () => {
	assert.equal(budgetText(budget(212, 4_100_000)), "Today: 212 of 3k requests · 4.1M of 30M tokens");
	assert.equal(budgetText(budget(212, 4_100_000, 0, 0)), "Today: 212 requests · 4.1M tokens");
	assert.equal(budgetText(budget(5, 900, 0, 2000)), "Today: 5 requests · 900 of 2k tokens");
});

test("the budget warns from 80 % of either cap and is full at 100 %", () => {
	assert.equal(budgetLevel(budget(2399, 0)), "");
	assert.equal(budgetLevel(budget(2400, 0)), "warn");
	assert.equal(budgetLevel(budget(10, 24_000_000)), "warn"); // the tokens alone
	assert.equal(budgetLevel(budget(10, 30_000_000)), "full");
	assert.equal(budgetLevel(budget(9999, 9e9, 0, 0)), ""); // no cap, no warning
	assert.equal(budgetShare(budget(1500, 3_000_000)), 0.5);
	assert.equal(budgetLevel(budget(0, 1700, 0, 2000)), "warn"); // a token cap without a request cap
});

test("chords work in a text box, plain keys only outside", () => {
	assert.equal(shortcutOf({ key: "O", ctrlKey: true, shiftKey: true }, true), "new-chat");
	assert.equal(shortcutOf({ key: "k", metaKey: true }, true), "search");
	assert.equal(shortcutOf({ key: "k" }, false), null);
	for (const [key, action] of [["?", "help"], ["/", "composer"], ["Escape", "stop"]]) {
		assert.equal(shortcutOf({ key, shiftKey: key === "?" }, false), action);
		assert.equal(shortcutOf({ key, shiftKey: key === "?" }, true), null, `${key} is typed in a text box`);
	}
	assert.equal(shortcutOf({ key: "?", altKey: true }, false), null);
	assert.equal(shortcutOf({ key: "o", ctrlKey: true }, false), null); // the browser's "open"
});

test("the list of shortcuts names every key of the page", () => {
	assert.deepEqual(SHORTCUTS.map((s) => s.keys), ["Ctrl+Shift+O", "Ctrl+Shift+L", "Ctrl+K", "Ctrl+\\", "/", "Esc", "↑", "?"]);
});

test("what counts as a text box", () => {
	assert.ok(isTextBox({ tagName: "TEXTAREA" }) && isTextBox({ tagName: "INPUT" }) && isTextBox({ tagName: "DIV", isContentEditable: true }));
	assert.ok(!isTextBox({ tagName: "BUTTON" }) && !isTextBox(null));
});

test("a dictated phrase joins the text with one space where one belongs", () => {
	assert.equal(joinDictated("", " hello there "), "hello there");
	assert.equal(joinDictated("Hello", "there"), "Hello there");
	assert.equal(joinDictated("Hello ", "there"), "Hello there");
	assert.equal(joinDictated("Line\n", "next"), "Line\nnext");
	assert.equal(joinDictated("see (", "this"), "see (this");
	assert.equal(joinDictated("kept", "   "), "kept");
});

test("a dictation that the user ended needs no words", () => {
	assert.equal(dictationError("aborted"), "");
	assert.equal(dictationError("no-speech"), "");
	assert.equal(dictationError("not-allowed"), "The microphone is not allowed here.");
	assert.ok(dictationError("something-new"));
});

test("an unknown stored theme is the system's", () => {
	assert.deepEqual(["light", "dark", "system", "", null, "blue"].map(themeOf), ["light", "dark", "system", "system", "system", "system"]);
});

test("only the three themes are taken from the server", () => {
	assert.deepEqual(["system", "light", "dark", "", undefined, "blue"].map(isTheme), [true, true, true, false, false, false]);
});
