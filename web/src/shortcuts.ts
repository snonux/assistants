// The keyboard shortcuts of the page: which key means what (without a
// DOM, for the tests), and the list of them that "?" shows.

import { add, h } from "./dom.js";

export type Action = "help" | "new-chat" | "new-temp-chat" | "search" | "composer" | "stop";

// TEMP_KEYS: the chord of "New temporary chat". L, because the letters
// the browsers use for their own private windows (N, P) never reach a page.
export const TEMP_KEYS = "Ctrl+Shift+L";

// SHORTCUTS is the list as it is shown, every key of the page in it:
// also Ctrl+\, which settings.ts binds itself. level: the API level
// of the server a key needs (shortcutsFor leaves the others out).
export const SHORTCUTS: { keys: string; does: string; level?: number }[] = [
	{ keys: "Ctrl+Shift+O", does: "Start a new chat" },
	{ keys: TEMP_KEYS, does: "Start a temporary chat (not saved on the server)", level: 4 },
	{ keys: "Ctrl+K", does: "Search the chats of this bot" },
	{ keys: "Ctrl+\\", does: "Hide or show the sidebar" },
	{ keys: "/", does: "Go to the message box" },
	{ keys: "Esc", does: "Stop the answer, or the reading aloud (an edit is cancelled first)" },
	{ keys: "↑", does: "Pick one of your messages to edit it (in the empty message box): ↑ and ↓ choose, Enter edits" },
	{ keys: "?", does: "Show this list" },
];

// shortcutsFor: the keys a server of this API level has something for.
export function shortcutsFor(level: number): { keys: string; does: string }[] {
	return SHORTCUTS.filter((s) => (s.level ?? 1) <= level);
}

export interface Key {
	key: string;
	code?: string;
	ctrlKey?: boolean;
	metaKey?: boolean;
	altKey?: boolean;
	shiftKey?: boolean;
}

// shortcutOf names the action of a key press, or null. typing: a text
// box has the focus; the chords with Ctrl work there too, the plain
// keys would be typed and so count only outside. Cmd counts as Ctrl (a
// Mac). Esc in the message box stops the run too, but that is the
// box's own doing (composer.ts): there it first leaves a popup or the
// insert mode.
export function shortcutOf(e: Key, typing: boolean): Action | null {
	const mod = e.ctrlKey === true || e.metaKey === true;
	const letter = e.key.toLowerCase();
	if (mod && !e.altKey) {
		if (e.shiftKey && letter === "o") return "new-chat";
		if (e.shiftKey && letter === "l") return "new-temp-chat";
		if (!e.shiftKey && letter === "k") return "search";
		return null;
	}
	if (typing || mod || e.altKey) return null;
	if (e.key === "?") return "help";
	if (e.key === "/") return "composer";
	if (e.key === "Escape" && !e.shiftKey) return "stop";
	return null;
}

// isTextBox: would a plain key be typed into this element?
export function isTextBox(el: { tagName?: string; isContentEditable?: boolean } | null): boolean {
	if (!el) return false;
	return el.isContentEditable === true || ["INPUT", "TEXTAREA", "SELECT"].includes(el.tagName ?? "");
}

// toggleShortcuts shows the list, or closes it when it is open: "?"
// asked twice puts it away again, as Esc does. level: the server's API
// level, for the keys that need a newer one.
export function toggleShortcuts(level = 1): void {
	const open = document.querySelector<HTMLDialogElement>("dialog.shortcuts");
	if (open) {
		open.remove();
		return;
	}
	const dialog = h("dialog", { class: "shortcuts", "aria-label": "Keyboard shortcuts" });
	const list = h("dl", {});
	for (const s of shortcutsFor(level)) add(list, h("dt", {}, h("kbd", {}, s.keys)), h("dd", {}, s.does));
	add(dialog, h("h2", {}, "Keyboard shortcuts"), list,
		h("p", { class: "small muted" }, "/, Esc and ? are keys of the page: they work while no text box has the focus. In the message box, Esc stops the answer too, / starts a command, and ↑ in the empty box marks your last message to edit it, or one before it. Sent, it goes on in a branch of the chat."),
		h("div", { class: "row end" }, h("button", { type: "button", onclick: () => dialog.remove() }, "Close")));
	dialog.addEventListener("close", () => dialog.remove());
	document.body.appendChild(dialog);
	dialog.showModal();
}
