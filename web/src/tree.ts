// The tree of a chat's branches (GET …/tree): a branch is a chat of its
// own, named much like the one it left, so in the list of chats nobody
// can tell which came from where. The dialog shows them as a tree, each
// with the message it goes its own way with, and opens the one chosen.
//
// Keyboard: a tree has one stop for Tab; the arrows, Home and End move
// in it, Left goes to the chat a branch came from, Right to its first
// branch, Enter opens and Escape closes (the dialog's own).
import { api, type TreeChat } from "./api.js";
import { add, h, icon, relativeTime, toast } from "./dom.js";
import { BRANCH_GONE, BRANCH_HERE, branchRow, BRANCHES_NONE, BRANCHES_TEXT, BRANCHES_TITLE } from "./texts.js";

// treeStep is the row a key leads to from row at; -1: not a key that moves.
export function treeStep(key: string, rows: { id: string; parent: string }[], at: number): number {
	switch (key) {
		case "ArrowDown": return Math.min(rows.length - 1, at + 1);
		case "ArrowUp": return Math.max(0, at - 1);
		case "Home": return 0;
		case "End": return rows.length - 1;
		case "ArrowLeft": return Math.max(0, rows.findIndex((r) => r.id === rows[at]!.parent));
		// A chat stands right before its first branch.
		case "ArrowRight": return rows[at + 1]?.parent === rows[at]!.id ? at + 1 : at;
	}
	return -1;
}

// row is one chat. A deleted one stays, to hold its branches together,
// and cannot be opened.
export function treeRow(c: TreeChat, current: string, first: string, open: () => void): HTMLElement {
	const here = c.id === current;
	const what = c.gone ? BRANCH_GONE : c.question || c.name || "New chat";
	const el = h("div", { class: `tree-row ${here ? "current" : ""} ${c.gone ? "gone" : ""}`.replace(/\s+/g, " ").trim(), role: "treeitem", tabindex: -1,
		"aria-level": c.depth + 1, "aria-current": here ? "true" : "false", "aria-disabled": c.gone ? "true" : "false", "data-chat": c.id, onclick: open },
		c.depth ? h("span", { class: "tree-elbow", "aria-hidden": "true" }) : null,
		h("div", { class: "grow" }, h("div", { class: "name" }, what), c.gone ? null : h("div", { class: "small muted" }, branchRow(c, first), here ? h("b", { class: "tree-here" }, ` · ${BRANCH_HERE}`) : null)),
		c.gone ? null : h("span", { class: "row-time" }, c.running ? "answering" : relativeTime(c.modified)));
	// Deep trees stop moving to the right, or nothing is left to read on a phone.
	el.style.marginLeft = `${Math.min(c.depth, 8) * 1.1}rem`;
	return el;
}

// treeDialog shows the tree of a chat; navigate opens an address.
export async function treeDialog(bot: string, chat: string, navigate: (hash: string) => void): Promise<void> {
	if (document.querySelector("dialog.tree-dialog")) return; // one at a time
	let chats: TreeChat[];
	try {
		chats = await api.tree(bot, chat);
	} catch (err) {
		return toast((err as Error).message);
	}
	if (chats.length < 2) return toast(BRANCHES_NONE);
	const dialog = h("dialog", { class: "tree-dialog", "aria-label": BRANCHES_TITLE });
	const done = () => { dialog.close(); dialog.remove(); };
	const open = (c: TreeChat) => {
		if (c.gone) return;
		done();
		if (c.id !== chat) navigate(`#/b/${bot}/c/${c.id}`);
	};
	const rows = chats.map((c) => treeRow(c, chat, chats[0]!.name, () => open(c)));
	const tree = h("div", { class: "tree", role: "tree", "aria-label": BRANCHES_TITLE }, ...rows);
	let at = Math.max(0, chats.findIndex((c) => c.id === chat));
	rows[at]!.tabIndex = 0;
	tree.addEventListener("keydown", (e) => {
		if (e.key === "Enter" || e.key === " ") { e.preventDefault(); return open(chats[at]!); }
		const to = treeStep(e.key, chats, at);
		if (to < 0) return;
		e.preventDefault();
		rows[at]!.tabIndex = -1;
		at = to;
		rows[at]!.tabIndex = 0;
		rows[at]!.focus();
	});
	add(dialog, h("h2", {}, icon("branch"), ` ${BRANCHES_TITLE}`), h("p", { class: "small muted" }, BRANCHES_TEXT), tree,
		h("div", { class: "row end" }, h("button", { type: "button", class: "tree-close", onclick: done }, "Close")));
	dialog.addEventListener("cancel", (e) => { e.preventDefault(); done(); });
	document.body.appendChild(dialog);
	dialog.showModal();
	rows[at]!.focus();
}
