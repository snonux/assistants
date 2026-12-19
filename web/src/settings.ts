// The preferences that follow the person: the server keeps them (GET
// and PUT /api/settings), because a browser's own storage is per
// address and per browser, and the server is reached under more than
// one name. localStorage is only the copy to start with: the first
// paint has the right keys and the right layout before the server has
// answered, and a page opened offline still has them.

import { api, type Settings } from "./api.js";
import { h, icon, toast } from "./dom.js";
import { editorKeys, setEditorKeys } from "./modalbind.js";
import type { KeySet } from "./modal.js";
import { pickDialog, type PickItem } from "./pick.js";
import { THEMES, type ThemeDef } from "./themetable.js";

const SIDE = "assistants.sidebarHidden";
const HIDDEN = "side-hidden"; // on #app; the style sheet does the rest, for wide windows only
const WIDE = "(min-width: 761px)";

const app = (): HTMLElement | null => document.querySelector<HTMLElement>("#app");

// save writes a changed setting to the server. A failure leaves the
// change in place here and says that it went no further.
export function saveSetting(fields: Partial<Settings>, what: string): void {
	api.putSettings(fields).catch((e: Error) => toast(`${what} changed in this browser only: ${e.message}`));
}

// syncSettings takes over what the server has; its values win over the
// local copy, which another browser or address never saw change. It
// never throws: a server that cannot be reached, or one from before
// the settings, leaves the local copy in charge.
export async function syncSettings(): Promise<void> {
	let set: Settings;
	try {
		set = await api.settings();
	} catch {
		return;
	}
	const keys = set.editor_keys;
	if ((keys === "standard" || keys === "vi" || keys === "helix") && keys !== editorKeys()) {
		setEditorKeys(keys as KeySet);
		for (const s of document.querySelectorAll<HTMLSelectElement>("select.editor-keys-select")) s.value = keys;
	}
	if (typeof set.sidebar_hidden === "boolean") applySidebar(set.sidebar_hidden);
	// A server from before the field sends none: the local copy stays.
	fromServer(set);
}

// --- the side panel ---

export function sidebarHidden(): boolean {
	return app()?.classList.contains(HIDDEN) ?? false;
}

// applySidebar folds the panel away or brings it back, here only.
function applySidebar(hidden: boolean): void {
	app()?.classList.toggle(HIDDEN, hidden);
	try {
		localStorage.setItem(SIDE, hidden ? "1" : "0");
	} catch { /* then it lasts until the page is left */ }
	for (const b of document.querySelectorAll<HTMLElement>(".side-toggle")) labelToggle(b, hidden);
}

function labelToggle(button: HTMLElement, hidden: boolean): void {
	const label = hidden ? "Show sidebar" : "Hide sidebar";
	button.setAttribute("aria-label", label);
	button.setAttribute("aria-expanded", String(!hidden));
	button.title = `${label} (Ctrl+\\)`;
}

export function toggleSidebar(): void {
	const hidden = !sidebarHidden();
	applySidebar(hidden);
	saveSetting({ sidebar_hidden: hidden }, "The sidebar");
}

// showSidebarHere brings the panel back without changing the setting:
// for a screen that has nothing but the panel to go on from.
export function showSidebarHere(): void {
	app()?.classList.remove(HIDDEN);
}

// sidebarToggle is the button for the head of the main pane, where it
// stays in reach while the panel is hidden. Wide windows only: a phone
// shows one pane at a time anyway and has its back button.
export function sidebarToggle(): HTMLButtonElement {
	const b = h("button", { class: "icon-button side-toggle only-wide", type: "button", "aria-controls": "sidebar", onclick: () => toggleSidebar() });
	b.appendChild(icon("sidebar"));
	labelToggle(b, sidebarHidden());
	return b;
}

// initSidebar applies the local copy before anything is drawn and
// binds Ctrl+\: a key no browser has taken and that neither Vi nor
// Helix uses. It is caught before the text boxes see it.
export function initSidebar(): void {
	let hidden = false;
	try {
		hidden = localStorage.getItem(SIDE) === "1";
	} catch { /* storage is blocked: the panel shows */ }
	app()?.classList.toggle(HIDDEN, hidden);
	window.addEventListener("keydown", (e) => {
		if (!e.ctrlKey || e.metaKey || e.altKey || e.shiftKey || (e.code !== "Backslash" && e.key !== "\\")) return;
		if (!matchMedia(WIDE).matches) return;
		e.preventDefault();
		e.stopPropagation();
		toggleSidebar();
	}, true);
}

// --- the theme ---

// The choice is "system" or the name of a theme (themetable.ts, the
// same list in every client). "system" follows the device, with the
// person's own light theme and dark theme. The first two themes,
// light and dark, are the look from before there were themes: their
// colours are the style sheet's, and "system" with those two is the
// style sheet's media query, as it always was. Any other theme is its
// colours written onto the root element as the style sheet's custom
// properties: there are no rules per theme.

export type Theme = string;

export interface ThemeChoice {
	theme: Theme; // "system" or a theme's name
	light: string; // what "system" uses while the device is light
	dark: string; // and while it is dark
}

const THEME = "assistants.theme";
const THEME_LIGHT = "assistants.themeLight";
const THEME_DARK = "assistants.themeDark";
const DARK = "(prefers-color-scheme: dark)";

export function findTheme(name: string | null | undefined): ThemeDef | undefined {
	return THEMES.find((t) => t.name === name);
}

export function isTheme(value: unknown): value is Theme {
	return value === "system" || (typeof value === "string" && !!findTheme(value));
}

// themeOf reads a stored value: anything but a known theme is "system".
export function themeOf(value: string | null | undefined): Theme {
	return isTheme(value) ? value : "system";
}

// forBase reads a stored theme for light or dark: anything that is not
// a theme of that kind is the default one.
export function forBase(value: string | null | undefined, base: "light" | "dark"): string {
	return findTheme(value)?.base === base ? value! : base;
}

function stored(key: string): string | null {
	try {
		return localStorage.getItem(key);
	} catch {
		return null; // storage is blocked: as the system says
	}
}

export function themeChoice(): ThemeChoice {
	return { theme: themeOf(stored(THEME)), light: forBase(stored(THEME_LIGHT), "light"), dark: forBase(stored(THEME_DARK), "dark") };
}

export function theme(): Theme {
	return themeChoice().theme;
}

// resolveTheme is the theme a choice means right now; null for
// "system" with the two default themes, which is left to the style
// sheet's media query.
export function resolveTheme(c: ThemeChoice, deviceDark: boolean): ThemeDef | null {
	if (c.theme !== "system") return findTheme(c.theme) ?? null;
	if (c.light === "light" && c.dark === "dark") return null;
	return findTheme(deviceDark ? c.dark : c.light) ?? null;
}

// mix blends two "#rrggbb" colours: share of a, the rest of b.
export function mix(a: string, b: string, share: number): string {
	const part = (c: string, i: number) => parseInt(c.slice(i, i + 2), 16);
	return "#" + [1, 3, 5].map((i) => Math.round(part(a, i) * share + part(b, i) * (1 - share)).toString(16).padStart(2, "0")).join("");
}

// cssVars are the style sheet's custom properties for a theme. The two
// tinted grounds (of a warning, of an error) are not roles of their
// own: they are the signal colour thinned into the surface.
export function cssVars(t: ThemeDef): Record<string, string> {
	const c = t.colors;
	return {
		"--bg": c.background, "--panel": c.surface, "--panel-2": c.raised, "--line": c.border, "--text": c.text, "--muted": c.muted,
		"--accent": c.accent, "--accent-ink": c.accent_text, "--user": c.user_bubble, "--bot": c.bot_bubble, "--code": c.code, "--link": c.link,
		"--good": c.success, "--warn": c.warning, "--bad": c.danger, "--selection": c.selection,
		"--warn-bg": mix(c.warning, c.surface, 0.16), "--bad-bg": mix(c.danger, c.surface, 0.16),
		"--shadow": t.base === "dark" ? "0 6px 24px rgb(0 0 0 / 45%)" : "0 6px 24px rgb(20 24 40 / 12%)",
	};
}

const BUILT_IN = ["light", "dark"]; // the style sheet has their colours
let painted: string[] = []; // the properties the last theme wrote

// applyTheme paints a choice. data-theme says light or dark to the
// style sheet (and to the browser's own parts), data-palette names the
// theme; neither is there for "system" with the default themes. The
// browser's bars (the theme-color metas) take the background.
export function applyTheme(c: ThemeChoice | Theme): void {
	const choice = typeof c === "string" ? { ...themeChoice(), theme: c } : c;
	const def = resolveTheme(choice, typeof matchMedia === "function" && matchMedia(DARK).matches);
	const root = document.documentElement;
	for (const name of painted) root.style.removeProperty(name);
	painted = [];
	if (!def) {
		root.removeAttribute("data-theme");
		root.removeAttribute("data-palette");
	} else {
		root.setAttribute("data-theme", def.base);
		root.setAttribute("data-palette", def.name);
		if (!BUILT_IN.includes(def.name)) {
			for (const [name, value] of Object.entries(cssVars(def))) root.style.setProperty(name, value);
			painted = Object.keys(cssVars(def));
		}
	}
	for (const meta of document.querySelectorAll<HTMLMetaElement>('meta[name="theme-color"]')) {
		const own = findTheme(meta.media.includes("dark") ? "dark" : "light")!.colors.background;
		meta.content = def ? def.colors.background : own;
	}
}

// initTheme applies the local copy, before anything is drawn and
// before the server has answered: no flash of the other theme. When
// the device turns dark or light, "system" is painted again.
export function initTheme(): void {
	applyTheme(themeChoice());
	if (typeof matchMedia === "function") matchMedia(DARK).addEventListener?.("change", () => applyTheme(themeChoice()));
}

// keep stores a choice in this browser, for the next first paint, and
// paints it. Sending it to the server is the caller's (setThemeChoice);
// a value that came from the server is not sent back.
function keep(c: ThemeChoice): void {
	try {
		localStorage.setItem(THEME, c.theme);
		localStorage.setItem(THEME_LIGHT, c.light);
		localStorage.setItem(THEME_DARK, c.dark);
	} catch { /* then it lasts until the page is left */ }
	applyTheme(c);
}

// fromServer takes over the server's theme fields. A server from
// before the named themes sends no theme_light and theme_dark and
// refuses the names it does not know: then a named theme chosen here
// stays this browser's own, and only "system", light and dark follow.
function fromServer(set: Settings): void {
	if (!isTheme(set.theme)) return;
	const mine = themeChoice();
	const old = set.theme_light === undefined;
	if (old && (!["system", "light", "dark"].includes(mine.theme) || mine.light !== "light" || mine.dark !== "dark")) return;
	const next = { theme: set.theme, light: forBase(set.theme_light, "light"), dark: forBase(set.theme_dark, "dark") };
	if (next.theme !== mine.theme || next.light !== mine.light || next.dark !== mine.dark) keep(next);
}

// setThemeChoice is the person's choice: painted, kept here and sent
// to the server, so that it follows to the other browsers and clients.
// An older server refuses a theme it does not know; that is no error
// to report, the choice then stays with this browser (fromServer).
export function setThemeChoice(c: ThemeChoice): void {
	keep(c);
	api.putSettings({ theme: c.theme, theme_light: c.light, theme_dark: c.dark }).catch((e: Error & { status?: number }) => {
		if (e.status !== 400) toast(`The theme changed in this browser only: ${e.message}`);
	});
}

// themeLabel names a choice: "System (Paper / Midnight)", "Cyber".
export function themeLabel(c: ThemeChoice): string {
	if (c.theme !== "system") return findTheme(c.theme)?.label ?? c.theme;
	return `System (${findTheme(c.light)!.label} / ${findTheme(c.dark)!.label})`;
}

// named finds a theme by what was typed: its name, its label, or the
// start of either ("solarized d").
export function namedTheme(word: string): ThemeDef | undefined {
	const w = word.toLowerCase().trim().replace(/\s+/g, "-");
	if (!w) return undefined;
	const key = (t: ThemeDef) => [t.name, t.label.toLowerCase().replace(/\s+/g, "-")];
	return THEMES.find((t) => key(t).includes(w)) ?? THEMES.find((t) => key(t).some((k) => k.startsWith(w)));
}

// parseTheme reads the words after /theme: a theme, "system", or
// "system <light theme> <dark theme>". A string is the sentence that
// says what was wrong.
export function parseTheme(arg: string, now: ThemeChoice): ThemeChoice | string {
	const words = arg.trim().split(/\s+/);
	if (words[0]!.toLowerCase() !== "system") {
		const t = namedTheme(arg);
		return t ? { ...now, theme: t.name } : `There is no theme "${arg}". The themes: ${THEMES.map((x) => x.name).join(", ")}.`;
	}
	if (words.length === 1) return { ...now, theme: "system" };
	const light = namedTheme(words[1]!), dark = namedTheme(words[2] ?? "");
	if (light?.base !== "light" || dark?.base !== "dark") return "After \"system\" come a light theme and a dark theme, for example: /theme system paper midnight";
	return { theme: "system", light: light.name, dark: dark.name };
}

// themeItems is the list of the picker: "System", every theme, and
// the two entries that choose what "System" uses.
function themeItems(now: ThemeChoice): PickItem[] {
	return [
		{ id: "system", label: "System", hint: `${findTheme(now.light)!.label} while the device is light, ${findTheme(now.dark)!.label} while it is dark`, current: now.theme === "system" },
		...THEMES.map((t) => ({ id: t.name, label: t.label, hint: t.base === "dark" ? "dark" : "light", current: now.theme === t.name })),
		{ id: "+light", label: "Light theme for System…", hint: findTheme(now.light)!.label },
		{ id: "+dark", label: "Dark theme for System…", hint: findTheme(now.dark)!.label },
	];
}

// pickTheme is the list with a preview: the theme under the keys is
// painted while moving through the list, and a list that is left with
// Escape puts the one back that was there.
async function pickTheme(): Promise<void> {
	const now = themeChoice();
	const preview = (id: string) => applyTheme(id.startsWith("+") ? now : { ...now, theme: id });
	const id = await pickDialog(themeItems(now), { title: "Theme", text: "The arrow keys try a theme on. Enter keeps it, Escape leaves things as they were.", cls: "pick-theme", onMove: preview });
	if (id === "+light" || id === "+dark") return pickSystemTheme(now, id === "+light" ? "light" : "dark");
	if (!id) return applyTheme(now);
	setThemeChoice({ ...now, theme: id });
}

// pickSystemTheme chooses the light or the dark theme of "System".
// The preview paints that theme itself, whatever the device is now.
async function pickSystemTheme(now: ThemeChoice, base: "light" | "dark"): Promise<void> {
	const items = THEMES.filter((t) => t.base === base).map((t) => ({ id: t.name, label: t.label, current: now[base] === t.name }));
	const id = await pickDialog(items, { title: `${base === "light" ? "Light" : "Dark"} theme for System`, cls: "pick-theme", onMove: (name) => applyTheme({ ...now, theme: name }) });
	if (!id) return applyTheme(now);
	setThemeChoice({ ...now, [base]: id });
}

// themeCommand is /theme: with a name the theme is set, without one
// the list opens.
export async function themeCommand(arg: string): Promise<void> {
	if (!arg.trim()) return pickTheme();
	const choice = parseTheme(arg, themeChoice());
	if (typeof choice === "string") return toast(choice);
	setThemeChoice(choice);
	toast(`Theme: ${themeLabel(choice)}`);
}
