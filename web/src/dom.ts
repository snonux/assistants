// Small DOM helpers. Everything the UI shows is built with these from
// text nodes and elements, never from HTML strings: chat messages, file
// names and tool output come from models and web pages, and must not be
// able to become markup.

type Child = Node | string | null | undefined | false;
type Attrs = Record<string, string | number | boolean | EventListener | null | undefined>;

// h creates an element. Attributes starting with "on" are listeners;
// "class" sets the class; true/false toggle boolean attributes.
export function h<K extends keyof HTMLElementTagNameMap>(tag: K, attrs: Attrs = {}, ...children: Child[]): HTMLElementTagNameMap[K] {
	const el = document.createElement(tag);
	for (const [key, value] of Object.entries(attrs)) {
		if (value === null || value === undefined || value === false) continue;
		if (key.startsWith("on") && typeof value === "function") {
			el.addEventListener(key.slice(2), value);
		} else if (value === true) {
			el.setAttribute(key, "");
		} else {
			el.setAttribute(key, String(value));
		}
	}
	add(el, ...children);
	return el;
}

export function add(parent: Node, ...children: Child[]): void {
	for (const child of children) {
		if (child === null || child === undefined || child === false) continue;
		parent.appendChild(typeof child === "string" ? document.createTextNode(child) : child);
	}
}

export function clear(el: Element): void {
	el.replaceChildren();
}

export function $(selector: string, root: ParentNode = document): HTMLElement {
	const el = root.querySelector<HTMLElement>(selector);
	if (!el) throw new Error(`missing element ${selector}`);
	return el;
}

// icon returns one of the inline SVG icons. The paths are constants of
// this file, so innerHTML sees no outside data here.
const ICONS: Record<string, string> = {
	send: '<path d="M3 11.5 21 3l-8.5 18-2.2-7.3z"/>',
	stop: '<rect x="6" y="6" width="12" height="12" rx="2"/>',
	plus: '<path d="M12 5v14M5 12h14"/>',
	back: '<path d="m15 5-7 7 7 7"/>',
	clip: '<path d="M20 11.5 12 19.5a5 5 0 0 1-7-7l8.5-8.5a3.5 3.5 0 0 1 5 5L10 17.5a2 2 0 0 1-3-3l7.5-7.5"/>',
	camera: '<path d="M4 8h3l2-2.5h6L17 8h3v11H4z"/><circle cx="12" cy="13" r="3.5"/>',
	copy: '<rect x="8" y="8" width="12" height="12" rx="2"/><path d="M16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2"/>',
	edit: '<path d="M4 20h4L19 9l-4-4L4 16z"/>',
	trash: '<path d="M5 7h14M10 7V4h4v3M7 7l1 13h8l1-13"/>',
	search: '<circle cx="11" cy="11" r="6"/><path d="m20 20-4.5-4.5"/>',
	sidebar: '<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M9 4v16"/>',
	menu: '<path d="M4 7h16M4 12h16M4 17h16"/>',
	brain: '<path d="M9 4a3 3 0 0 0-3 3 3 3 0 0 0-2 5 3 3 0 0 0 2 5 3 3 0 0 0 6 0V7a3 3 0 0 0-3-3zM15 4a3 3 0 0 1 3 3 3 3 0 0 1 2 5 3 3 0 0 1-2 5 3 3 0 0 1-6 0"/>',
	folder: '<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>',
	file: '<path d="M7 3h7l5 5v13H7z"/><path d="M14 3v5h5"/>',
	gear: '<circle cx="12" cy="12" r="3"/><path d="M12 3v3M12 18v3M3 12h3M18 12h3M5.6 5.6l2.1 2.1M16.3 16.3l2.1 2.1M5.6 18.4l2.1-2.1M16.3 7.7l2.1-2.1"/>',
	down: '<path d="m6 9 6 6 6-6"/>',
	retry: '<path d="M4 12a8 8 0 1 0 2.5-5.8M4 4v5h5"/>',
	check: '<path d="m5 12 5 5 9-10"/>',
	close: '<path d="M6 6l12 12M18 6 6 18"/>',
	tool: '<path d="M14 6a4 4 0 0 0 5 5l-9 9-4-4 9-9a4 4 0 0 1-1-1z"/>',
	globe: '<circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3c3 3 3 15 0 18M12 3c-3 3-3 15 0 18"/>',
	more: '<circle cx="5" cy="12" r="1.3"/><circle cx="12" cy="12" r="1.3"/><circle cx="19" cy="12" r="1.3"/>',
	speaker: '<path d="M4 9v6h4l5 4V5L8 9z"/><path d="M16.5 8.5a5 5 0 0 1 0 7M19 6a8.5 8.5 0 0 1 0 12"/>',
	share: '<circle cx="6" cy="12" r="2.5"/><circle cx="18" cy="5.5" r="2.5"/><circle cx="18" cy="18.5" r="2.5"/><path d="m8.2 10.8 7.6-4.1M8.2 13.2l7.6 4.1"/>',
	download: '<path d="M12 4v11M7 11l5 5 5-5M5 20h14"/>',
	clock: '<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>',
	// A clock in a dashed ring: a chat that is not kept.
	temp: '<circle cx="12" cy="12" r="9" stroke-dasharray="2.6 3"/><path d="M12 7.5V12l3 2"/>',
	// A bookmark: a chat that is kept.
	saved: '<path d="M7 4h10v16l-5-4-5 4z"/>',
	branch: '<circle cx="6" cy="5" r="2.2"/><circle cx="6" cy="19" r="2.2"/><circle cx="18" cy="9" r="2.2"/><path d="M6 7.2v9.6M18 11.2c0 3-3 3.8-6 4.2-3 .3-6 .8-6 1.4"/>',
	mic: '<rect x="9" y="3" width="6" height="11" rx="3"/><path d="M5 11a7 7 0 0 0 14 0M12 18v3"/>',
};

export function icon(name: string, label?: string): SVGElement {
	const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
	svg.setAttribute("viewBox", "0 0 24 24");
	svg.setAttribute("class", "icon");
	svg.setAttribute("fill", "none");
	svg.setAttribute("stroke", "currentColor");
	svg.setAttribute("stroke-width", "2");
	svg.setAttribute("stroke-linecap", "round");
	svg.setAttribute("stroke-linejoin", "round");
	if (label) {
		svg.setAttribute("role", "img");
		svg.setAttribute("aria-label", label);
	} else {
		svg.setAttribute("aria-hidden", "true");
	}
	svg.innerHTML = ICONS[name] ?? "";
	return svg;
}

// button with an icon and an accessible name.
export function iconButton(name: string, label: string, onclick: EventListener, cls = ""): HTMLButtonElement {
	const b = h("button", { class: `icon-button ${cls}`.trim(), type: "button", title: label, "aria-label": label, onclick });
	b.appendChild(icon(name));
	return b;
}

// download saves what is behind an address under a name, the one way
// this page hands out files: a click on a link with "download". A blob
// address is never opened in a tab, where its content would be a
// document of this origin.
export function download(url: string, name: string): void {
	const a = h("a", { href: url, download: name, class: "hidden" });
	document.body.appendChild(a);
	a.click();
	a.remove();
}

// saveBlob is download for data this page holds.
export function saveBlob(blob: Blob, name: string): void {
	const url = URL.createObjectURL(blob);
	download(url, name);
	setTimeout(() => URL.revokeObjectURL(url), 60000);
}

export interface MenuItem {
	label: string;
	cls: string;
	run(): void;
	// off: the entry is drawn as switched off and says why (its title);
	// choosing it still runs, to say so where a title is not seen.
	off?: string;
}

// menuButton is a button that opens a small list of actions under it.
// The list is made when it opens (items()), so it says what is possible
// right then; it closes with a choice, a click elsewhere or Esc.
export function menuButton(label: string, cls: string, items: () => MenuItem[], refresh?: () => Promise<boolean>): HTMLElement {
	const wrap = h("span", { class: "menu-wrap" });
	let menu: HTMLElement | null = null;
	const close = () => {
		menu?.remove();
		menu = null;
		button.setAttribute("aria-expanded", "false");
		document.removeEventListener("pointerdown", outside, true);
		document.removeEventListener("keydown", esc, true);
	};
	const outside = (e: Event) => { if (!wrap.contains(e.target as Node)) close(); };
	const esc = (e: KeyboardEvent) => {
		if (e.key !== "Escape") return;
		e.stopPropagation(); // the menu's Esc, not "stop the answer"
		close();
		button.focus();
	};
	const draw = (target: HTMLElement) => {
		const focused = document.activeElement?.getAttribute("class");
		const hadFocus = target.contains(document.activeElement);
		clear(target);
		for (const item of items()) {
			const entry = h("button", { type: "button", role: "menuitem", class: item.cls, onclick: () => { close(); item.run(); } }, item.label);
			if (item.off) {
				entry.classList.add("off");
				entry.title = item.off;
				entry.setAttribute("aria-disabled", "true");
			}
			target.appendChild(entry);
			if (hadFocus && item.cls === focused) entry.focus();
		}
		if (hadFocus && !target.contains(document.activeElement)) target.querySelector("button")?.focus();
	};
	const open = () => {
		const opened = h("div", { class: "menu", role: "menu" });
		menu = opened;
		draw(opened);
		wrap.appendChild(menu);
		button.setAttribute("aria-expanded", "true");
		document.addEventListener("pointerdown", outside, true);
		document.addEventListener("keydown", esc, true);
		menu.querySelector("button")?.focus();
		void refresh?.().then((changed) => {
			if (changed && menu === opened) draw(opened);
		});
	};
	const button = iconButton("more", label, () => (menu ? close() : open()), cls);
	button.setAttribute("aria-haspopup", "menu");
	button.setAttribute("aria-expanded", "false");
	wrap.appendChild(button);
	return wrap;
}

// toast shows a short notice at the bottom; an optional action button
// (for example "Undo") stays as long as the notice does.
export function toast(message: string, action?: { label: string; run: () => void }, ms = 5000): void {
	let host = document.querySelector<HTMLElement>("#toasts");
	if (!host) {
		host = h("div", { id: "toasts", role: "status", "aria-live": "polite" });
		document.body.appendChild(host);
	}
	const t = h("div", { class: "toast" }, message);
	if (action) {
		t.appendChild(h("button", { type: "button", onclick: () => { action.run(); t.remove(); } }, action.label));
	}
	host.appendChild(t);
	setTimeout(() => t.remove(), ms);
}

// confirmDialog asks before something destructive.
export function confirmDialog(title: string, text: string, okLabel: string): Promise<boolean> {
	return new Promise((resolve) => {
		const dialog = h("dialog", { class: "confirm" });
		const done = (value: boolean) => { dialog.close(); dialog.remove(); resolve(value); };
		add(dialog,
			h("h2", {}, title), h("p", {}, text),
			h("div", { class: "row end" },
				h("button", { type: "button", onclick: () => done(false) }, "Cancel"),
				h("button", { type: "button", class: "danger", onclick: () => done(true) }, okLabel)));
		dialog.addEventListener("cancel", () => done(false));
		document.body.appendChild(dialog);
		dialog.showModal();
	});
}

// chooseDialog asks a question that has more than a yes and a no: one
// button per answer, each with a line saying what it means. It returns
// the chosen answer's id, or null when the dialog is dismissed.
export function chooseDialog(title: string, text: string, choices: { id: string; label: string; hint: string }[]): Promise<string | null> {
	return new Promise((resolve) => {
		const dialog = h("dialog", { class: "choose" });
		const done = (value: string | null) => { dialog.close(); dialog.remove(); resolve(value); };
		const box = h("div", { class: "options" });
		for (const c of choices) {
			box.appendChild(h("button", { type: "button", "data-choice": c.id, onclick: () => done(c.id) }, h("b", {}, c.label), h("span", { class: "small muted" }, c.hint)));
		}
		add(dialog, h("h2", {}, title), text ? h("p", {}, text) : null, box,
			h("div", { class: "row end" }, h("button", { type: "button", onclick: () => done(null) }, "Cancel")));
		dialog.addEventListener("cancel", () => done(null));
		document.body.appendChild(dialog);
		dialog.showModal();
	});
}

// relativeTime: "now", "5 min", "3 h", "Tue", "12 Mar".
export function relativeTime(iso: string): string {
	const then = new Date(iso);
	const mins = Math.floor((Date.now() - then.getTime()) / 60000);
	if (Number.isNaN(mins)) return "";
	if (mins < 1) return "now";
	if (mins < 60) return `${mins} min`;
	if (mins < 24 * 60) return `${Math.floor(mins / 60)} h`;
	if (mins < 7 * 24 * 60) return then.toLocaleDateString(undefined, { weekday: "short" });
	return then.toLocaleDateString(undefined, { day: "numeric", month: "short" });
}
