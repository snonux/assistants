// A fake DOM, just enough for the renderer and the reducer: the tests
// run in node without a browser. Elements know their parent (for
// replaceWith), their classes and data attributes, and can be searched
// with the simple selectors the code uses: tag, .class, [attr],
// [attr=value], their compounds, and "a b" for a descendant.
class Node_ {
	constructor(tag) { this.tag = tag; this.children = []; this.attrs = {}; this.parent = null; this.listeners = {}; this.style = {}; }
	appendChild(c) { c.parent?.removeChild?.(c); c.parent = this; this.children.push(c); return c; }
	append(...list) { for (const c of list) this.appendChild(typeof c === "string" ? text(c) : c); }
	removeChild(c) { this.children = this.children.filter((x) => x !== c); c.parent = null; }
	remove() { this.parent?.removeChild(this); }
	replaceChildren(...list) { for (const c of this.children) c.parent = null; this.children = []; this.append(...list); }
	replaceWith(other) {
		const p = this.parent;
		if (!p) return;
		other.parent?.removeChild?.(other);
		p.children[p.children.indexOf(this)] = other;
		other.parent = p;
		this.parent = null;
	}
	setAttribute(k, v) { this.attrs[k] = String(v); }
	getAttribute(k) { return this.attrs[k] ?? null; }
	addEventListener(name, fn) { (this.listeners[name] ??= []).push(fn); }
	// click runs the listeners a test wants to fire.
	click() { for (const fn of this.listeners.click ?? []) fn({ preventDefault() {}, stopPropagation() {} }); }
	get tagName() { return this.tag.toUpperCase(); }
	get childNodes() { return this.children; }
	get childElementCount() { return this.children.filter((c) => c.tag !== "#text").length; }
	set textContent(v) { this.children = [text(v)]; }
	get textContent() { return this.children.map((c) => (c.tag === "#text" ? c.text : c.textContent)).join(""); }
	get classList() {
		const el = this;
		const list = () => (el.attrs.class ?? "").split(/\s+/).filter(Boolean);
		const set = (l) => { el.attrs.class = l.join(" "); };
		return {
			contains: (c) => list().includes(c),
			add: (c) => { if (!list().includes(c)) set([...list(), c]); },
			remove: (c) => set(list().filter((x) => x !== c)),
			toggle: (c, on = !list().includes(c)) => { set(on ? [...new Set([...list(), c])] : list().filter((x) => x !== c)); return on; },
		};
	}
	get dataset() {
		const attrs = this.attrs;
		return new Proxy({}, {
			get: (_, k) => attrs[`data-${String(k)}`],
			set: (_, k, v) => { attrs[`data-${String(k)}`] = String(v); return true; },
		});
	}
	get open() { return this.attrs.open !== undefined; } // of a <details>
	set open(v) { if (v) this.attrs.open = ""; else delete this.attrs.open; }
	set title(v) { this.attrs.title = v; }
	get title() { return this.attrs.title ?? ""; }
	querySelectorAll(selector) {
		const out = [];
		const walk = (n) => { for (const c of n.children ?? []) { if (c.tag !== "#text" && matches(c, selector)) out.push(c); walk(c); } };
		walk(this);
		return out;
	}
	querySelector(selector) { return this.querySelectorAll(selector)[0] ?? null; }
}

const text = (v) => ({ tag: "#text", text: v, children: [] });

function matches(el, selector) {
	return selector.split(",").some((one) => {
		// "a b": b matches the element, a one of its ancestors.
		const steps = one.trim().split(/\s+/);
		if (!compound(el, steps.pop())) return false;
		let up = el.parent;
		for (let i = steps.length - 1; i >= 0; i--) {
			while (up && !compound(up, steps[i])) up = up.parent;
			if (!up) return false;
			up = up.parent;
		}
		return true;
	});
}

function compound(el, selector) {
	const parts = selector.match(/^[a-z0-9]+|\.[\w-]+|\[[^\]]+\]/gi) ?? [];
	return el.tag !== "#text" && parts.every((p) => {
		if (p.startsWith(".")) return el.classList.contains(p.slice(1));
		if (p.startsWith("[")) {
			const [k, v] = p.slice(1, -1).split("=");
			return v === undefined ? el.attrs[k] !== undefined : el.attrs[k] === v.replace(/^"|"$/g, "");
		}
		return el.tag === p.toLowerCase();
	});
}

globalThis.document = {
	createElement: (t) => t === "input" ? Object.assign(new Node_(t), { value: "" }) : new Node_(t),
	createElementNS: (_, t) => new Node_(t),
	createTextNode: text,
	createDocumentFragment: () => new Node_("#frag"),
};

// A fragment gives its children away when it is appended, as a real one does.
const append = Node_.prototype.appendChild;
Node_.prototype.appendChild = function (c) {
	if (c.tag !== "#frag") return append.call(this, c);
	for (const child of [...c.children]) append.call(this, child);
	return c;
};

// dump writes a tree as compact pseudo-HTML for assertions.
export function dump(n) {
	if (n.tag === "#text") return n.text;
	const href = n.attrs.href ? ` href="${n.attrs.href}"` : "";
	const inner = n.children.map(dump).join("");
	return n.tag === "#frag" ? inner : `<${n.tag}${href}>${inner}</${n.tag}>`;
}

// find returns the elements under n that a selector matches.
export const find = (n, selector) => n.querySelectorAll(selector);
