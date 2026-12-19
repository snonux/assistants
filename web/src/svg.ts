// SVG pictures in answers. A model writes an SVG document into a code
// block; it is shown as a picture, and never becomes markup of this
// page: the text goes into a Blob, the Blob's address into an <img>.
// An image element runs no script and loads nothing from elsewhere, so
// whatever the document holds, it can only draw. What could still hurt
// is size and shape (entity bombs, a million elements), so those are
// refused before the browser sees them, by a scan of the text and not
// by parsing it.
//
// Imports dom.ts and lightbox.ts (which imports dom.ts) only: the
// public share page (share.ts) uses this file too, and must not pull
// in anything that needs a login.

import { download, h, toast } from "./dom.js";
import { zoomable } from "./lightbox.js";
import { isSvgBlock } from "./speech.js";

export const MAX_BYTES = 512 * 1024;
export const MAX_ELEMENTS = 5000;
export const MAX_USES = 200; // <use> multiplies what it points at
export const PNG_SIDE = 2048; // the long side of a PNG, at most

export const SHOW_SOURCE = "Show source";
export const HIDE_SOURCE = "Hide source";
export const DOWNLOAD_SVG = "Download SVG";
export const DOWNLOAD_PNG = "Download PNG";
export const NO_PNG = "This picture cannot be converted to PNG";
export const NOT_DRAWN = "This SVG could not be drawn.";

export { isSvgBlock };

// svgRefusal says in one line why a document is not drawn, or "".
export function svgRefusal(text: string): string {
	if (text.length > MAX_BYTES || new TextEncoder().encode(text).length > MAX_BYTES) return "Not drawn: the SVG is larger than 512 KB.";
	if (/<!DOCTYPE/i.test(text) || /<!ENTITY/i.test(text)) return "Not drawn: the SVG has a DOCTYPE or an entity declaration.";
	let elements = 0, uses = 0;
	for (let i = text.indexOf("<"); i >= 0; i = text.indexOf("<", i + 1)) {
		if (!/[A-Za-z]/.test(text[i + 1] ?? "")) continue;
		elements++;
		if (text.startsWith("use", i + 1) && /[\s/>]/.test(text[i + 4] ?? "")) uses++;
	}
	if (elements > MAX_ELEMENTS) return `Not drawn: the SVG has more than ${MAX_ELEMENTS} elements.`;
	if (uses > MAX_USES) return `Not drawn: the SVG has more than ${MAX_USES} <use> elements.`;
	return "";
}

// rootTag finds the opening <svg …> tag: where it starts and where its
// ">" is, read past quoted attribute values.
function rootTag(text: string): { start: number; end: number } | null {
	const m = /<svg(?=[\s/>])/.exec(text);
	if (!m) return null;
	let quote = "";
	for (let i = m.index + 4; i < text.length; i++) {
		const c = text[i]!;
		if (quote) { if (c === quote) quote = ""; }
		else if (c === '"' || c === "'") quote = c;
		else if (c === ">") return { start: m.index, end: i };
	}
	return null;
}

// withXmlns adds the namespace to the root element when the model left
// it out. Inline in a page it is not needed, and models write it that
// way; a document on its own, as an image is, draws nothing without
// it. Likewise xlink, when the document uses it.
export function withXmlns(text: string): string {
	const root = rootTag(text);
	if (!root) return text;
	const tag = text.slice(root.start, root.end);
	let add = "";
	if (!/\sxmlns\s*=/.test(tag)) add += ' xmlns="http://www.w3.org/2000/svg"';
	if (text.includes("xlink:") && !/\sxmlns:xlink\s*=/.test(tag)) add += ' xmlns:xlink="http://www.w3.org/1999/xlink"';
	return add ? `${text.slice(0, root.start + 4)}${add}${text.slice(root.start + 4)}` : text;
}

// pngSize: twice the picture's own size, for a sharp copy, with the
// long side capped. A document that names no size reports none.
export function pngSize(width: number, height: number): { width: number; height: number } {
	const w = width > 0 ? width : 300, ht = height > 0 ? height : 150;
	const scale = Math.min(2, PNG_SIDE / Math.max(w, ht));
	return { width: Math.max(1, Math.round(w * scale)), height: Math.max(1, Math.round(ht * scale)) };
}

// --- object URLs ---

// One address per document, counted: a message is drawn again with
// every token that follows the picture, and each drawing asks for the
// address of the same text. It is revoked when the last element that
// shows it is dropped (dropPictures).
const urls = new Map<string, { url: string; refs: number }>();

function acquire(text: string): string {
	let u = urls.get(text);
	if (!u) {
		u = { url: URL.createObjectURL(new Blob([text], { type: "image/svg+xml" })), refs: 0 };
		urls.set(text, u);
	}
	u.refs++;
	return u.url;
}

function release(url: string): void {
	for (const [text, u] of urls) {
		if (u.url !== url) continue;
		if (--u.refs <= 0) { URL.revokeObjectURL(url); urls.delete(text); }
		return;
	}
}

// dropPictures gives back the addresses of the pictures in (and
// including) an element that leaves the page.
export function dropPictures(root: Element): void {
	const own = (root as HTMLElement).dataset?.blob;
	if (own) release(own);
	for (const el of root.querySelectorAll<HTMLElement>("[data-blob]")) release(el.dataset.blob!);
}

// --- the elements ---

// svgBlocks turns the closed code blocks of rendered Markdown that
// hold an SVG document into pictures. A block still being written
// (md.ts marks only finished ones "closed") stays code.
export function svgBlocks(root: ParentNode): void {
	for (const block of root.querySelectorAll<HTMLElement>(".code.closed")) {
		const lang = block.querySelector("pre")?.getAttribute("data-lang") ?? "";
		const text = block.querySelector("code")?.textContent ?? "";
		if (!isSvgBlock(lang, text)) continue;
		const holder = h("div", {});
		block.replaceWith(holder);
		holder.replaceWith(svgFigure(text, block));
	}
}

// svgFigure is the picture with its actions, or, for a document that
// is refused, the code as it was under a line that says why.
export function svgFigure(source: string, code: HTMLElement): HTMLElement {
	const reason = svgRefusal(source);
	if (reason) return h("div", { class: "svg-refused" }, h("div", { class: "svg-reason small muted" }, reason), code);
	const text = withXmlns(source.trim());
	const url = acquire(text);
	// A click shows it large, in the viewer; still as an image, never as markup.
	const img = zoomable(h("img", { class: "svg-img", src: url, alt: "SVG picture", title: "Show larger" }), () => ({ src: url, alt: "SVG picture", save: { url, name: "picture.svg" } }));
	const toggle = h("button", { class: "link svg-source", type: "button", "aria-expanded": "false" }, SHOW_SOURCE);
	const show = (on: boolean) => {
		code.classList.toggle("hidden", !on);
		toggle.textContent = on ? HIDE_SOURCE : SHOW_SOURCE;
		toggle.setAttribute("aria-expanded", String(on));
	};
	toggle.addEventListener("click", () => show(code.classList.contains("hidden")));
	show(false);
	const fig = h("div", { class: "svg-figure", "data-blob": url, "data-keep": url },
		h("div", { class: "svg-canvas" }, img),
		h("div", { class: "svg-actions" }, toggle,
			h("button", { class: "link svg-download", type: "button", onclick: () => download(url, "picture.svg") }, DOWNLOAD_SVG),
			h("button", { class: "link svg-png", type: "button", onclick: () => void savePNG(url) }, DOWNLOAD_PNG)),
		code);
	// Not an SVG after all (the fence said so, the text does not parse):
	// the source is what there is to show.
	img.addEventListener("error", () => {
		fig.querySelector(".svg-canvas")?.replaceWith(h("div", { class: "svg-reason small muted" }, NOT_DRAWN));
		show(true);
	});
	return fig;
}

// savePNG draws the picture on a canvas and offers that as a download.
// A document with a <foreignObject> taints the canvas in some browsers
// and cannot be read back: that is said, not worked around.
async function savePNG(url: string): Promise<void> {
	try {
		const img = new Image();
		await new Promise<void>((ok, bad) => { img.onload = () => ok(); img.onerror = () => bad(new Error("load")); img.src = url; });
		const size = pngSize(img.naturalWidth, img.naturalHeight);
		const canvas = h("canvas", { width: size.width, height: size.height });
		canvas.getContext("2d")!.drawImage(img, 0, 0, size.width, size.height);
		const blob = await new Promise<Blob>((ok, bad) => canvas.toBlob((b) => (b ? ok(b) : bad(new Error("empty"))), "image/png"));
		const png = URL.createObjectURL(blob);
		download(png, "picture.png");
		setTimeout(() => URL.revokeObjectURL(png), 60000);
	} catch {
		toast(NO_PNG);
	}
}
