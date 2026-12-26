// Editing a sent message, in two steps: one of the user's messages is
// picked in the conversation itself (↑ in the empty message box, then
// ↑, ↓ and Enter; or its Edit button), and then it is in the box with
// what came after it dimmed. Nothing is asked of the server before the
// message is sent: only then the branch is made. It used to be made
// when the editing began, and a change of mind left a chat behind that
// nobody wanted.

import type { Attachment } from "./api.js";
import { EDITING, PICKING } from "./texts.js";
import type { Item } from "./transcript.js";

// EditHost is the chat view, as far as an edit needs it.
export interface EditHost {
	items(): Item[];
	canBranch(item: Item): boolean; // it is one of the user's that can be edited
	elementOf(item: Item): HTMLElement | undefined; // as drawn, if it is
	say(line: string): void; // the line over the message box; "" for none
	fill(text: string, attachments: Attachment[]): void; // the box, with what it held put aside
	giveBack(): void; // what was put aside is in the box again
	resolve(item: Item): Promise<unknown>; // finds the message's entry in the history
}

export class MessageEdit {
	private picked: Item | null = null;
	private edited: Item | null = null;
	// round changes with every begin and end: whoever waits for the
	// server on behalf of an edit sees that it is not the same any more.
	round = 0;

	constructor(private host: EditHost) {}

	get picking(): boolean { return this.picked !== null; }

	// item is the message that is being edited, null without one. A
	// history that was loaded again has new items: the entry names it.
	get item(): Item | null {
		const was = this.edited;
		if (!was || this.host.items().includes(was)) return was;
		const entry = was.entries?.[0];
		return (entry && this.host.items().find((i) => i.entries?.includes(entry))) || was;
	}

	private choices(): Item[] {
		return this.host.items().filter((i) => i.role === "user" && this.host.canBranch(i) && (i.text !== "" || i.attachments.length > 0));
	}

	// pick marks the last message. false: there is none to edit.
	pick(): boolean {
		const last = this.choices().pop();
		if (!last) return false;
		this.choose(last);
		return true;
	}

	// key: a key press while a message is being picked; true when it was
	// one of the picking. Any other key ends the picking and is typed.
	key(name: string): boolean {
		if (!this.picked) return false;
		const list = this.choices();
		const at = list.indexOf(this.picked);
		const to = { ArrowUp: Math.max(0, at - 1), ArrowDown: Math.min(list.length - 1, at + 1), Home: 0, End: list.length - 1 }[name];
		if (to !== undefined && list[to]) {
			this.choose(list[to]!);
			return true;
		}
		if (["Shift", "Control", "Alt", "Meta"].includes(name)) return true;
		const chosen = this.picked;
		this.unpick();
		if (name === "Enter" && at >= 0) this.begin(chosen);
		return name === "Enter" || name === "Escape";
	}

	private choose(item: Item): void {
		this.picked = item;
		const list = this.choices();
		this.host.say(PICKING(list.indexOf(item) + 1, list.length));
		this.mark();
		this.host.elementOf(item)?.scrollIntoView?.({ block: "center" });
	}

	unpick(): void {
		if (!this.picked) return;
		this.picked = null;
		this.host.say(this.edited ? EDITING : "");
		this.mark();
	}

	// begin puts a message into the box. An edit that was going on gives
	// way to it; what was typed before the first one stays put aside.
	begin(item: Item): void {
		this.unpick();
		if (this.edited) this.host.giveBack();
		this.edited = item;
		this.round++;
		this.host.fill(item.text, item.attachments);
		this.host.say(EDITING);
		this.mark();
		this.host.elementOf(item)?.scrollIntoView?.({ block: "center" });
		// At once and not when it is sent: an edit can take minutes, in
		// which the chat may go on, and a message that arrived live is
		// found by its place in the chat. Failing is no harm here,
		// sending asks again.
		if (!item.entries?.length) void this.host.resolve(item).catch(() => {});
	}

	// end leaves both steps. false: there was nothing to leave.
	end(): boolean {
		const was = this.picked !== null || this.edited !== null;
		this.picked = null;
		if (this.edited) {
			this.edited = null;
			this.round++;
			this.host.giveBack();
		}
		if (was) {
			this.host.say("");
			this.mark();
		}
		return was;
	}

	// mark sets the classes of the picked or edited message and of what
	// the branch will not have. Called after every drawing.
	mark(): void {
		const edited = this.item;
		const one = this.picked ?? edited;
		let after = false;
		for (const item of this.host.items()) {
			const el = this.host.elementOf(item);
			el?.classList.toggle("picked", item === one);
			el?.classList.toggle("after-edit", after);
			if (!this.picked && item === edited) after = true;
		}
	}
}
