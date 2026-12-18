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
	if (isTheme(set.theme) && set.theme !== theme()) setTheme(set.theme);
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

export type Theme = "system" | "light" | "dark";

const THEME = "assistants.theme";
const THEMES: [Theme, string][] = [["system", "System"], ["light", "Light"], ["dark", "Dark"]];
// The page's background per theme, for the browser's own bars (the
// theme-color metas of index.html); the same colours as --bg in style.css.
const BAR = { light: "#f6f7fb", dark: "#14161c" };

export function isTheme(value: unknown): value is Theme {
	return value === "system" || value === "light" || value === "dark";
}

// themeOf reads a stored value: anything but a known theme is "system".
export function themeOf(value: string | null | undefined): Theme {
	return isTheme(value) ? value : "system";
}

export function theme(): Theme {
	try {
		return themeOf(localStorage.getItem(THEME));
	} catch {
		return "system"; // storage is blocked: as the system says
	}
}

// applyTheme: a chosen theme is an attribute of the root element, and
// the style sheet does the rest; "system" is no attribute, so that the
// media query decides as it did before there was a choice.
export function applyTheme(t: Theme): void {
	const root = document.documentElement;
	if (t === "system") root.removeAttribute("data-theme");
	else root.setAttribute("data-theme", t);
	for (const meta of document.querySelectorAll<HTMLMetaElement>('meta[name="theme-color"]')) {
		const own = meta.media.includes("dark") ? BAR.dark : BAR.light;
		meta.content = t === "system" ? own : BAR[t];
	}
}

// initTheme applies the local copy, before anything is drawn and
// before the server has answered: no flash of the other theme.
export function initTheme(): void {
	applyTheme(theme());
}

// setTheme applies a theme here and keeps the local copy, for the next
// first paint. Sending it to the server is the caller's (the select);
// a value that came from the server is not sent back.
function setTheme(t: Theme): void {
	try {
		localStorage.setItem(THEME, t);
	} catch { /* then it lasts until the page is left */ }
	applyTheme(t);
	for (const s of document.querySelectorAll<HTMLSelectElement>("select.theme-select")) s.value = t;
}

// themeSelect is the control for the sidebar's foot.
export function themeSelect(): HTMLSelectElement {
	const select = h("select", { class: "theme-select", "aria-label": "Theme", title: "Light or dark, or as the system says" });
	for (const [value, name] of THEMES) select.appendChild(h("option", { value }, name));
	select.value = theme();
	select.addEventListener("change", () => {
		const t = themeOf(select.value);
		setTheme(t);
		saveSetting({ theme: t }, "The theme");
	});
	return select;
}
