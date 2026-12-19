// The main menu: one button at the top of the sidebar that holds what
// is not needed all the time, in groups with a heading each. Every
// entry shows the slash command that does the same and its key, so
// the menu also teaches the faster ways.
//
// Keyboard and screen reader: the button says that it has a menu and
// whether it is open; the menu is a role="menu" of role="group"s with
// role="menuitem"s. Arrow keys, Home and End move, a letter goes to
// the next entry that starts with it, Enter and Space choose, Escape
// closes and gives the focus back to the button, Tab stays inside (the
// first entry follows the last) and a click elsewhere closes.

import type { MenuGroup } from "./commands.js";
import { h, icon } from "./dom.js";

// nextIndex is where a key leads from entry at of n: the arrows wrap
// around, Home and End jump, Tab moves like the arrows (the focus
// never leaves an open menu). -1: not a key that moves.
export function nextIndex(key: string, shift: boolean, at: number, n: number): number {
	if (n === 0) return -1;
	switch (key) {
		case "ArrowDown": return (at + 1) % n;
		case "ArrowUp": return (at - 1 + n) % n;
		case "Tab": return shift ? (at - 1 + n) % n : (at + 1) % n;
		case "Home": return 0;
		case "End": return n - 1;
	}
	return -1;
}

// letterIndex is the next entry after at whose label starts with the
// letter, -1 when none does.
export function letterIndex(letter: string, labels: string[], at: number): number {
	const want = letter.toLowerCase();
	for (let i = 1; i <= labels.length; i++) {
		const n = (at + i) % labels.length;
		if (labels[n]!.toLowerCase().startsWith(want)) return n;
	}
	return -1;
}

// mainMenu is the button with its menu. groups is asked each time the
// menu opens, so it says what is possible right then; run gets the
// command line of the entry that was chosen.
export function mainMenu(groups: () => MenuGroup[], run: (line: string) => void): HTMLElement {
	const wrap = h("span", { class: "menu-wrap main-menu-wrap" });
	let menu: HTMLElement | null = null;
	const items = (): HTMLButtonElement[] => [...(menu?.querySelectorAll<HTMLButtonElement>("[role=menuitem]") ?? [])];
	const close = (refocus: boolean) => {
		menu?.remove();
		menu = null;
		button.setAttribute("aria-expanded", "false");
		document.removeEventListener("pointerdown", outside, true);
		if (refocus) button.focus();
	};
	const outside = (e: Event) => { if (!wrap.contains(e.target as Node)) close(false); };
	const onKey = (e: KeyboardEvent) => {
		const list = items();
		const at = list.indexOf(document.activeElement as HTMLButtonElement);
		if (e.key === "Escape") {
			e.preventDefault();
			e.stopPropagation(); // the menu's Esc, not "stop the answer"
			return close(true);
		}
		let to = nextIndex(e.key, e.shiftKey, at, list.length);
		if (to < 0 && e.key.length === 1 && !e.ctrlKey && !e.metaKey && !e.altKey) to = letterIndex(e.key, list.map((b) => b.dataset.label ?? ""), at);
		if (to < 0) return;
		e.preventDefault();
		e.stopPropagation();
		list[to]!.focus();
	};
	const open = () => {
		menu = h("div", { class: "menu main-menu", role: "menu", "aria-label": "Menu" });
		for (const g of groups()) menu.appendChild(group(g, (line) => { close(true); run(line); }));
		menu.addEventListener("keydown", onKey);
		wrap.appendChild(menu);
		button.setAttribute("aria-expanded", "true");
		document.addEventListener("pointerdown", outside, true);
		items()[0]?.focus();
	};
	const button = h("button", { class: "icon-button main-menu-button", type: "button", "aria-label": "Menu", title: "Menu", "aria-haspopup": "menu", "aria-expanded": "false",
		onclick: () => (menu ? close(true) : open()) });
	button.appendChild(icon("menu"));
	wrap.appendChild(button);
	return wrap;
}

// group is one heading with its entries. An entry the server cannot
// serve stays in its place, dimmed, with the reason as its title; it
// can still be chosen, which says the reason where no title is seen.
function group(g: MenuGroup, choose: (line: string) => void): HTMLElement {
	const id = `mg-${g.title.toLowerCase().replace(/\W+/g, "-")}`;
	const box = h("div", { class: "menu-group", role: "group", "aria-labelledby": id }, h("div", { class: "menu-heading", id }, g.title));
	for (const e of g.entries) {
		const entry = h("button", { type: "button", role: "menuitem", class: `menu-entry ${e.cls ?? ""} ${e.off ? "off" : ""}`.trim(), "data-label": e.label, "data-command": e.run,
			onclick: () => choose(e.run) },
			h("span", { class: "menu-label" }, e.label),
			h("span", { class: "menu-hint" }, e.keys ? h("kbd", {}, e.keys) : null, h("code", {}, `/${e.run}`)));
		if (e.off) {
			entry.title = e.off;
			entry.setAttribute("aria-disabled", "true");
		}
		box.appendChild(entry);
	}
	return box;
}
