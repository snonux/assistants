// The picture viewer: a picture of the conversation opens over the
// page, large, on a dark backdrop, instead of in a tab of its own. Esc
// or a click closes it; a button saves the file.
//
// Imports dom.ts only, and sets no style attribute: the public share
// page uses it too (through svg.ts), under a policy without inline
// styles and without a login.

import { add, download, h, icon } from "./dom.js";

export interface Picture {
	src: string; // what the <img> shows
	alt: string;
	// What "Download" saves and under which name: the file itself, which
	// is not always what is shown (a picture of the home is shown through
	// inline=image and saved from the plain address).
	save: { url: string; name: string };
}

// saveName gives a download its ending: the name as it is when it has
// one, otherwise with the ending of the path it comes from (a JPEG
// stays .jpg). A name without any ending is left alone.
export function saveName(name: string, path = ""): string {
	const ending = (text: string) => /\.[A-Za-z0-9]{1,5}$/.exec(text)?.[0] ?? "";
	const base = name || path.split("/").pop() || "picture";
	return ending(base) ? base : `${base}${ending(path)}`;
}

export function openLightbox(p: Picture): void {
	document.querySelector("dialog.lightbox")?.remove(); // one at a time
	const dialog = h("dialog", { class: "lightbox", "aria-label": p.alt || "Picture" });
	const close = () => dialog.remove();
	const bar = h("div", { class: "lightbox-bar" },
		h("button", { class: "lightbox-download", type: "button", title: `Download ${p.save.name}`, "aria-label": `Download ${p.save.name}`, onclick: () => download(p.save.url, p.save.name) }, icon("download")),
		h("button", { class: "lightbox-close", type: "button", title: "Close", "aria-label": "Close", onclick: close }, icon("close")));
	add(dialog, bar, h("img", { class: "lightbox-img", src: p.src, alt: p.alt }));
	// A click anywhere but on the buttons closes: on the backdrop, and on
	// the picture too, which fills most of a phone's screen.
	dialog.addEventListener("click", (e) => { if (!bar.contains(e.target as Node)) close(); });
	dialog.addEventListener("close", close); // Esc
	document.body.appendChild(dialog);
	dialog.showModal();
}

// zoomable makes an element open the viewer. A link keeps its address:
// with Ctrl, Shift, Cmd or the middle button it still opens a tab, as
// links do. Anything else becomes a button for the keyboard.
export function zoomable<T extends HTMLElement>(el: T, picture: () => Picture): T {
	const link = el.tagName === "A";
	el.addEventListener("click", (e) => {
		const m = e as MouseEvent;
		if (link && (m.ctrlKey || m.metaKey || m.shiftKey || m.button > 0)) return;
		e.preventDefault();
		openLightbox(picture());
	});
	if (link) return el;
	el.setAttribute("role", "button");
	el.setAttribute("tabindex", "0");
	el.addEventListener("keydown", (e) => {
		if ((e as KeyboardEvent).key !== "Enter") return;
		e.preventDefault();
		openLightbox(picture());
	});
	return el;
}
