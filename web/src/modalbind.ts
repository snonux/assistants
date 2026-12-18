// The thin side of modal editing: key events of a textarea go to the
// pure core in modal.ts, its text and selection come back. Also the
// "Editor keys" setting. The server keeps it (see settings.ts), so it
// is the same in every browser; what is stored here is the copy this
// browser starts with before the server has answered.

import { h } from "./dom.js";
import { init, keyName, label, press, reset, selection, sync, type KeySet, type State } from "./modal.js";

const STORE = "assistants.editorKeys";
const CHANGED = "editorkeyschange";
const NAMES: [KeySet, string][] = [["standard", "Standard"], ["vi", "Vi"], ["helix", "Helix"]];

export function editorKeys(): KeySet {
	let value: string | null = null;
	try {
		value = localStorage.getItem(STORE);
	} catch { /* storage is blocked: standard keys */ }
	return value === "vi" || value === "helix" ? value : "standard";
}

// setEditorKeys stores the choice in this browser and tells the text
// boxes on screen, so that it applies at once. Sending it to the server
// is the caller's (the select below); a value that came from the server
// is not sent back. The event goes to the textareas rather
// than to the window: a binding then needs no listener that outlives
// its textarea.
export function setEditorKeys(keys: KeySet): void {
	try {
		localStorage.setItem(STORE, keys);
	} catch { /* then it lasts until the page is left */ }
	for (const area of document.querySelectorAll("textarea")) area.dispatchEvent(new CustomEvent(CHANGED, { detail: keys }));
}

// editorKeysSelect is the control for the setting. onChange gets the
// choice once it applies here: main.ts sends it to the server from
// there (this module stays free of the API, for the tests' sake).
export function editorKeysSelect(onChange: (keys: KeySet) => void = () => {}): HTMLSelectElement {
	const select = h("select", { class: "editor-keys-select", "aria-label": "Editor keys", title: "Keys for editing text: the browser's, Vi's or Helix's" });
	for (const [value, name] of NAMES) select.appendChild(h("option", { value }, name));
	select.value = editorKeys();
	select.addEventListener("change", () => {
		setEditorKeys(select.value as KeySet);
		onChange(select.value as KeySet);
	});
	return select;
}

export class ModalBinding {
	// The mode indicator; the owner puts it next to the textarea.
	readonly indicator = h("span", { class: "modal-mode hidden", role: "status" });
	private s: State;
	private writing = false;

	constructor(private area: HTMLTextAreaElement) {
		this.s = init(editorKeys(), area.value);
		area.addEventListener(CHANGED, (e) => this.rekey((e as CustomEvent<KeySet>).detail));
		// Outside insert mode a paste, a drop or a click changes text or
		// caret behind the core's back: take it over and redraw the block.
		area.addEventListener("input", (e) => { if (!this.writing && !(e as InputEvent).isComposing) this.adopt(); });
		area.addEventListener("mouseup", () => setTimeout(() => this.adopt()));
		area.addEventListener("paste", () => this.beforePaste());
		this.draw();
	}

	// commandMode: keys are commands now, not text.
	get commandMode(): boolean {
		return this.s.keys !== "standard" && this.s.mode !== "insert";
	}

	// key offers a keydown to the modal layer. true: it was consumed
	// (and its default prevented); false: the caller goes on as ever.
	key(e: KeyboardEvent): boolean {
		// Never during composition: an IME or an on-screen keyboard
		// owns those keys (229 is what they report instead of a key).
		if (this.s.keys === "standard" || e.isComposing || e.keyCode === 229) return false;
		const name = keyName(e);
		if (!name) return false;
		this.pull();
		this.s = press(this.s, name);
		if (!this.s.consumed) {
			this.draw();
			return false;
		}
		e.preventDefault();
		// The register is offered to the system clipboard; where the
		// browser refuses, p and P still have it.
		if (this.s.clip !== null) void navigator.clipboard?.writeText(this.s.clip).catch(() => {});
		this.show();
		return true;
	}

	// reset returns to insert mode: after a message was sent, the next
	// one is typed as ever.
	reset(): void {
		this.s = reset(this.s, this.area.value);
		this.draw();
	}

	private rekey(keys: KeySet): void {
		const a = this.area;
		this.s = sync(init(keys, a.value), a.value, a.selectionStart, a.selectionEnd);
		this.draw();
	}

	private pull(): void {
		const a = this.area;
		this.s = sync(this.s, a.value, a.selectionStart, a.selectionEnd);
	}

	private adopt(): void {
		if (!this.commandMode) return;
		this.pull();
		this.show();
	}

	// show writes the state to the textarea. A changed text is announced
	// as input, so that whoever watches the textarea (draft, height,
	// counter) hears of it as if it had been typed.
	private show(): void {
		const a = this.area;
		if (a.value !== this.s.text) {
			a.value = this.s.text;
			this.writing = true;
			a.dispatchEvent(new Event("input", { bubbles: true }));
			this.writing = false;
		}
		const sel = selection(this.s);
		a.setSelectionRange(sel.start, sel.end, sel.backward ? "backward" : "forward");
		this.reveal();
		this.draw();
	}

	// reveal scrolls the cursor's line into view; setting a selection
	// does not. Counted in text lines, so with wrapped lines it is only
	// roughly right.
	private reveal(): void {
		const a = this.area;
		if (a.scrollHeight <= a.clientHeight) return;
		const height = parseFloat(getComputedStyle(a).lineHeight) || 20;
		const top = (this.s.text.slice(0, this.s.cursor).split("\n").length - 1) * height;
		if (top < a.scrollTop) a.scrollTop = top;
		else if (top + 2 * height > a.scrollTop + a.clientHeight) a.scrollTop = top + 2 * height - a.clientHeight;
	}

	// The block cursor is a selected character: a paste would replace
	// it. Make it a caret first, so that the paste inserts.
	private beforePaste(): void {
		if (!this.commandMode) return;
		this.pull();
		if (this.s.mode === "normal" && this.s.anchor === this.s.cursor) this.area.setSelectionRange(this.s.cursor, this.s.cursor);
	}

	private draw(): void {
		this.indicator.textContent = label(this.s);
		this.indicator.dataset.mode = this.s.mode;
		this.indicator.classList.toggle("hidden", this.s.keys === "standard");
	}
}

// attachModal gives a plain textarea (persona, memory, skill) the
// editor keys. The indicator appears under it once it has the focus.
export function attachModal(area: HTMLTextAreaElement): void {
	const binding = new ModalBinding(area);
	area.addEventListener("keydown", (e) => {
		// Enter is not a command, but outside insert mode it must not type either.
		if (!binding.key(e) && binding.commandMode && e.key === "Enter") e.preventDefault();
	});
	area.addEventListener("focus", () => { if (!binding.indicator.isConnected) area.after(binding.indicator); });
}
