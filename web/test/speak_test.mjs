// Reading aloud against a fake speech synthesis: an answer in flight
// is said sentence by sentence, each once, and stops when told.
import assert from "node:assert/strict";
import { test } from "node:test";
import "./fakedom.mjs";

const said = [];
let cancelled = 0;
const store = new Map([["assistants.speak", "1"]]);
globalThis.localStorage = { getItem: (k) => store.get(k) ?? null, setItem: (k, v) => store.set(k, String(v)) };
globalThis.SpeechSynthesisUtterance = class { constructor(text) { this.text = text; } };
globalThis.speechSynthesis = {
	getVoices: () => [],
	speak: (u) => said.push(u),
	cancel: () => { cancelled++; },
};
Object.defineProperty(globalThis, "navigator", { value: { language: "en-GB", userActivation: { hasBeenActive: true } }, configurable: true });
document.documentElement = { lang: "en" };
document.querySelectorAll = () => [];

const { LiveReader, rateOf, speaker, speechPrefs, toggleReading } = await import("../dist/speak.js");
const texts = () => said.map((u) => u.text);
const finishAll = () => { for (const u of said.splice(0)) u.onend(); };

test("a live answer is spoken sentence by sentence, each once", () => {
	const r = new LiveReader();
	r.feed("a1", "Hello", false);
	assert.deepEqual(texts(), []); // the sentence may still grow
	r.feed("a1", "Hello there. How", false);
	assert.deepEqual(texts(), ["Hello there."]);
	r.feed("a1", "Hello there. How are you?\n\n```js\nlet a", false);
	assert.deepEqual(texts(), ["Hello there.", "How are you?"]);
	r.feed("a1", "Hello there. How are you?\n\n```js\nlet a = 1;\n```\nBye", false);
	assert.deepEqual(texts(), ["Hello there.", "How are you?", "code block"]);
	r.feed("a1", "Hello there. How are you?\n\n```js\nlet a = 1;\n```\nBye", true);
	assert.deepEqual(texts(), ["Hello there.", "How are you?", "code block", "Bye"]);
	assert.equal(speaker.current, "a1");
	assert.equal(said[0].lang, "en");
	finishAll();
	assert.equal(speaker.current, ""); // all said and the answer is done
});

test("no utterance is longer than Chrome reads to the end", () => {
	const r = new LiveReader();
	r.feed("a2", `${"word ".repeat(100)}end. Next`, false);
	assert.ok(said.length > 1 && said.every((u) => u.text.length <= 200));
	said.length = 0;
	speaker.stop();
});

test("a stopped answer is not read on; the next one is", () => {
	const r = new LiveReader();
	r.feed("a3", "One. Two. Three", false);
	assert.deepEqual(texts(), ["One.", "Two."]);
	said.length = 0;
	const before = cancelled;
	speaker.stop(); // Esc, Stop, a new message
	assert.ok(cancelled > before);
	r.feed("a3", "One. Two. Three. Four. Five", false);
	r.feed("a3", "One. Two. Three. Four. Five", true);
	assert.deepEqual(texts(), []);
	r.feed("a4", "New answer. More", false);
	assert.deepEqual(texts(), ["New answer."]);
	said.length = 0;
	speaker.stop();
});

test("with the setting off, or for an answer that was never in flight, nothing is said", () => {
	const r = new LiveReader();
	r.feed("a5", "From the history. All of it.", true);
	assert.deepEqual(texts(), []);
	speechPrefs.on = false;
	r.feed("a6", "Quiet. Please. Now", false);
	assert.deepEqual(texts(), []);
	speechPrefs.on = true;
});

test("the button reads an answer and stops it when pressed again", () => {
	toggleReading("a7", "# Title\n\nSome *text* here. And `code`.");
	assert.deepEqual(texts(), ["Title", "Some text here.", "And code."]);
	assert.equal(speaker.current, "a7");
	toggleReading("a7", "ignored");
	assert.equal(speaker.current, "");
	said.length = 0;
	// The rate comes out of storage: anything odd is normal speed.
	assert.deepEqual(["1.5", "0.5", "2", "", "9", "abc", null].map(rateOf), [1.5, 0.5, 2, 1, 1, 1, 1]);
});
