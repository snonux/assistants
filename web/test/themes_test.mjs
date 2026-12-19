// The themes: the web UI's table against the list all clients share
// (testdata/themes.json), the contrast of every theme, and what a
// choice means (system with its two themes, /theme's words).
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import "./fakedom.mjs";

const { THEMES } = await import("../dist/themetable.js");
const { cssVars, forBase, isTheme, mix, namedTheme, parseTheme, resolveTheme, themeLabel, themeOf } = await import("../dist/settings.js");

const fixture = JSON.parse(readFileSync(new URL("../../testdata/themes.json", import.meta.url), "utf8"));

function luminance(hex) {
	const part = (i) => {
		const c = parseInt(hex.slice(i, i + 2), 16) / 255;
		return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
	};
	return 0.2126 * part(1) + 0.7152 * part(3) + 0.0722 * part(5);
}

function contrast(a, b) {
	const [x, y] = [luminance(a), luminance(b)].sort((p, q) => q - p);
	return (x + 0.05) / (y + 0.05);
}

test("the table is the shared list", () => {
	assert.deepEqual(THEMES, fixture.themes);
	assert.ok(THEMES.length >= 12);
	for (const t of THEMES) assert.deepEqual(Object.keys(t.colors), fixture.roles, t.name);
});

test("every theme is readable (WCAG AA)", () => {
	for (const t of fixture.themes) {
		const c = t.colors;
		const need = (fg, bg, least) => assert.ok(contrast(c[fg], c[bg]) >= least, `${t.name}: ${fg} on ${bg} is ${contrast(c[fg], c[bg]).toFixed(2)}, below ${least}`);
		for (const bg of ["background", "surface", "raised", "user_bubble", "bot_bubble", "code", "selection"]) need("text", bg, 4.5);
		for (const bg of ["background", "surface"]) {
			need("muted", bg, 3);
			need("link", bg, 4.5);
			for (const fg of ["accent", "success", "warning", "danger"]) need(fg, bg, 3);
		}
		need("accent_text", "accent", 4.5);
	}
});

test("the tinted grounds the page derives keep their text readable", () => {
	for (const t of THEMES) {
		const v = cssVars(t);
		assert.ok(contrast(v["--warn"], v["--warn-bg"]) >= 3, `${t.name}: warning on its ground`);
		assert.ok(contrast(v["--bad"], v["--bad-bg"]) >= 3, `${t.name}: error on its ground`);
	}
	assert.equal(mix("#000000", "#ffffff", 0.5), "#808080");
});

test("a stored theme is a known one or the system's", () => {
	assert.deepEqual(["cyber", "system", "blue", null].map(themeOf), ["cyber", "system", "system", "system"]);
	assert.ok(isTheme("solarized-dark") && !isTheme("solarized"));
	assert.deepEqual([forBase("paper", "light"), forBase("paper", "dark"), forBase(undefined, "dark")], ["paper", "dark", "dark"]);
});

test("system follows the device with the person's two themes", () => {
	const plain = { theme: "system", light: "light", dark: "dark" };
	assert.equal(resolveTheme(plain, true), null, "the default pair is the style sheet's own");
	const mine = { theme: "system", light: "paper", dark: "midnight" };
	assert.equal(resolveTheme(mine, false).name, "paper");
	assert.equal(resolveTheme(mine, true).name, "midnight");
	assert.equal(resolveTheme({ ...mine, theme: "cyber" }, false).name, "cyber");
	assert.equal(themeLabel(mine), "System (Paper / Midnight)");
});

test("/theme takes a name, a label, a beginning, or system with two themes", () => {
	const now = { theme: "system", light: "light", dark: "dark" };
	assert.equal(namedTheme("Solarized Dark").name, "solarized-dark");
	assert.equal(namedTheme("retro").name, "retro-future");
	assert.equal(parseTheme("cyber", now).theme, "cyber");
	assert.deepEqual(parseTheme("system paper midnight", { ...now, theme: "cyber" }), { theme: "system", light: "paper", dark: "midnight" });
	assert.deepEqual(parseTheme("system", { theme: "cyber", light: "paper", dark: "dark" }), { theme: "system", light: "paper", dark: "dark" });
	assert.match(parseTheme("system midnight paper", now), /a light theme and a dark theme/);
	assert.match(parseTheme("neon", now), /no theme "neon".*cyber/);
});
