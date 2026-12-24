// A list to pick one thing from, in a dialog: the bots, the themes,
// the editor keys, the commands. The arrow keys move through it (and
// tell the caller, so a theme can be tried on while moving), Enter or
// a click picks, Escape gives null. With filter, typing narrows the
// list. A <dialog> keeps the focus inside and closes on Escape itself.

import { add, clear, h } from "./dom.js";

export interface PickItem {
	id: string;
	label: string;
	hint?: string;
	off?: string; // why it cannot be picked; shown in place of the hint
	current?: boolean; // the one in use: marked, and where the list starts
	group?: string; // a heading over it, while nothing is typed
	note?: boolean; // there to be read: it cannot be picked
}

export interface PickOptions {
	title: string;
	text?: string;
	cls?: string;
	filter?: boolean; // a box to type in
	query?: string; // what the box starts with
	placeholder?: string;
	search?(items: PickItem[], query: string): PickItem[]; // in place of filterItems
	closeKey?: string; // typed into the empty box, it closes the list
	onMove?(id: string): void; // the row the keys are on changed
}

// filterItems narrows a list by what was typed: every word must be in
// the label, the id or the hint.
export function filterItems(items: PickItem[], query: string): PickItem[] {
	const words = query.toLowerCase().split(/\s+/).filter(Boolean);
	return items.filter((i) => words.every((w) => `${i.label} ${i.id} ${i.hint ?? ""}`.toLowerCase().includes(w)));
}

// step is the row the keys lead to from at, of n; it stops at the ends.
export function step(key: string, at: number, n: number): number {
	if (key === "ArrowDown") return Math.min(n - 1, at + 1);
	if (key === "ArrowUp") return Math.max(0, at - 1);
	if (key === "Home" || key === "PageUp") return 0;
	if (key === "End" || key === "PageDown") return n - 1;
	return at;
}

export function pickDialog(items: PickItem[], o: PickOptions): Promise<string | null> {
	return new Promise((resolve) => {
		const dialog = h("dialog", { class: `pick ${o.cls ?? ""}`.trim(), "aria-label": o.title });
		const list = h("div", { class: "pick-list", role: "listbox", "aria-label": o.title, tabindex: o.filter ? -1 : 0 });
		const box = o.filter ? h("input", { type: "search", class: "pick-filter", placeholder: o.placeholder ?? "Type to filter", "aria-label": o.placeholder ?? "Filter", value: o.query ?? "" }) : null;
		let shown = items;
		let at = Math.max(0, items.findIndex((i) => i.current));
		const done = (value: string | null) => { dialog.close(); dialog.remove(); resolve(value); };
		const pick = (i: PickItem | undefined) => { if (i && !i.off && !i.note) done(i.id); };
		const draw = () => {
			clear(list);
			let group = "";
			shown.forEach((i, n) => {
				// What was searched for comes best first, across the groups.
				if (i.group && i.group !== group && !box?.value.trim()) list.appendChild(h("div", { class: "pick-group", role: "presentation" }, i.group));
				group = i.group ?? "";
				const row = h("button", { type: "button", role: "option", tabindex: -1, class: `pick-row ${n === at ? "active" : ""} ${i.off ? "off" : ""} ${i.note ? "note" : ""}`.trim(), "data-id": i.id,
					"aria-selected": String(n === at), onclick: () => pick(i) },
					h("b", {}, i.label, i.current ? h("span", { class: "pick-current" }, " ✓") : null), h("span", { class: "small muted" }, i.off || i.hint || ""));
				if (i.off) row.setAttribute("aria-disabled", "true");
				list.appendChild(row);
				if (n === at) row.scrollIntoView?.({ block: "nearest" });
			});
			if (!shown.length) list.appendChild(h("div", { class: "muted small pick-empty" }, "Nothing matches."));
		};
		const narrow = () => {
			shown = (o.search ?? filterItems)(items, box?.value ?? "");
			at = 0;
			draw();
		};
		dialog.addEventListener("keydown", (e) => {
			if (e.key === "Escape") {
				// Not left to the dialog's own "cancel" alone: this way the key
				// never reaches the page, where it would stop an answer.
				e.preventDefault();
				e.stopPropagation();
				return done(null);
			}
			if (e.key === o.closeKey && !box?.value) {
				e.preventDefault();
				return done(null);
			}
			if (e.key === "Enter") {
				e.preventDefault();
				return pick(shown[at]);
			}
			const to = step(e.key, at, shown.length);
			if (to === at) return;
			e.preventDefault();
			at = to;
			draw();
			if (shown[at]) o.onMove?.(shown[at]!.id);
		});
		box?.addEventListener("input", narrow);
		add(dialog, h("h2", {}, o.title), o.text ? h("p", { class: "small muted" }, o.text) : null, box, list,
			h("div", { class: "row end" }, h("button", { type: "button", class: "pick-cancel", onclick: () => done(null) }, "Cancel")));
		dialog.addEventListener("cancel", (e) => { e.preventDefault(); done(null); });
		document.body.appendChild(dialog);
		dialog.showModal();
		if (box?.value) narrow(); else draw();
		(box ?? list).focus();
	});
}
