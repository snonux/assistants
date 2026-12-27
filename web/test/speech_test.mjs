// What is read aloud: the shared cases (testdata/speech_cases.json, run
// by the Android app and the terminal client too), the cutting of long
// sentences and the choice of a voice.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { cpuMs } from "./cputime.mjs";

const { chunks, guessLang, pickVoice, speechText, voiceGroups } = await import("../dist/speech.js");
const cases = JSON.parse(readFileSync(new URL("../../testdata/speech_cases.json", import.meta.url), "utf8"));

for (const c of cases) {
	test(`speech: ${c.name}`, () => assert.deepEqual(speechText(c.markdown), c.speech));
}

test("hostile text is read in linear time", () => {
	const took = cpuMs(() => {
		for (const piece of ["[", "<a", "(", "_", "https://", "![", "* "]) {
			const input = piece.repeat(40000);
			const spoken = speechText(`${input}\n\nRead **this**. Then stop.`);
			const expected = ["Read this.", "Then stop."];
			// Only the unfinished tags contain letters that survive cleanup.
			if (piece === "<a") expected.unshift(input);
			assert.deepEqual(spoken, expected, `repeated ${piece}`);
		}
	});
	assert.ok(took < 3000, `took ${Math.round(took)} ms`);
});

test("a long sentence is cut at spaces into pieces Chrome reads to the end", () => {
	const long = Array.from({ length: 120 }, (_, n) => `word${n}`).join(" ");
	const parts = chunks(long);
	assert.ok(parts.length > 1 && parts.every((p) => p.length <= 200));
	assert.equal(parts.join(" "), long);
	assert.deepEqual(chunks("short one"), ["short one"]);
	assert.deepEqual(chunks("x".repeat(450), 200).map((p) => p.length), [200, 200, 50]);
});

test("the language of an answer is guessed from its script or its small words", () => {
	assert.equal(guessLang("Das ist nicht der Hund und die Katze", "en"), "de");
	assert.equal(guessLang("This is the house that you built", "de"), "en");
	assert.equal(guessLang("Привет, как дела?", "en"), "ru");
	assert.equal(guessLang("42", "fr"), "fr");
});

test("the automatic voice is one of the answer's language, the user's region first", () => {
	const voices = [
		{ name: "Anna", lang: "de-DE", voiceURI: "anna" },
		{ name: "Sam", lang: "en-US", voiceURI: "sam", default: true },
		{ name: "Kate", lang: "en_GB", voiceURI: "kate" },
	];
	assert.equal(pickVoice(voices, "", "de").name, "Anna");
	assert.equal(pickVoice(voices, "", "en").name, "Sam");
	assert.equal(pickVoice(voices, "", "en", "en-GB").name, "Kate");
	assert.equal(pickVoice(voices, "anna", "en").name, "Anna"); // the chosen one reads everything
	assert.equal(pickVoice(voices, "gone", "en").name, "Sam");
	assert.equal(pickVoice(voices, "", "ja"), undefined);
	assert.deepEqual(voiceGroups(voices).map(([lang, list]) => `${lang}:${list.map((v) => v.name)}`), ["de-DE:Anna", "en-GB:Kate", "en-US:Sam"]);
});
