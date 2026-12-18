// A fake DOM, just enough for the renderer and the reducer: the tests
// run in node without a browser.
class Node_ {
	constructor(tag) { this.tag = tag; this.children = []; this.attrs = {}; }
	appendChild(c) { this.children.push(c); return c; }
	setAttribute(k, v) { this.attrs[k] = v; }
	addEventListener() {}
	get childNodes() { return this.children; }
	get childElementCount() { return this.children.filter((c) => c.tag !== "#text").length; }
	set textContent(v) { this.children = [{ tag: "#text", text: v, children: [] }]; }
	get textContent() { return this.children.map((c) => (c.tag === "#text" ? c.text : c.textContent)).join(""); }
}
globalThis.document = {
	createElement: (t) => new Node_(t),
	createElementNS: (_, t) => new Node_(t),
	createTextNode: (v) => ({ tag: "#text", text: v, children: [] }),
	createDocumentFragment: () => new Node_("#frag"),
};

// dump writes a tree as compact pseudo-HTML for assertions.
export function dump(n) {
	if (n.tag === "#text") return n.text;
	const href = n.attrs.href ? ` href="${n.attrs.href}"` : "";
	const inner = n.children.map(dump).join("");
	return n.tag === "#frag" ? inner : `<${n.tag}${href}>${inner}</${n.tag}>`;
}
