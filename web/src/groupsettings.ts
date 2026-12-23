// The options of the group chat: on or off, how readily the bots
// speak, and which of them take part. They are kept on the server and
// so are the same in all clients; every change is saved at once.

import type { GroupChat, GroupSettings } from "./api.js";
import { clear, h } from "./dom.js";

const LENGTHS: { id: GroupSettings["reply_length"]; label: string }[] = [
	{ id: "brief", label: "Brief" },
	{ id: "normal", label: "Normal" },
	{ id: "detailed", label: "Detailed" },
];

export class GroupSettingsPanel {
	readonly el = h("section", { class: "group-settings", "aria-label": "Group chat settings", hidden: true });
	private shown = "";

	// change saves a part of the settings; the panel is drawn again by
	// update, with what the server then has.
	constructor(private change: (part: Partial<GroupSettings>) => void) {}

	toggle(): boolean {
		this.el.hidden = !this.el.hidden;
		return !this.el.hidden;
	}

	// update draws the settings when they are others than on screen: the
	// page polls, and a redraw would take a slider out of the hand. force
	// draws anyway, to put back a control whose change was refused.
	update(s: GroupSettings, participants: GroupChat["participants"], force = false): void {
		const next = JSON.stringify([s, participants]);
		if (!force && next === this.shown) return;
		this.shown = next;
		clear(this.el);
		this.el.append(
			this.check("Group chat on", "Off: nobody can write, no bot answers, and a turn that is running stops.", s.enabled, (enabled) => this.change({ enabled })),
			this.percent("Response probability", "How often a message that names no bot gets an answer. A bot named with @ always gets its turn.", s.reply_chance, (reply_chance) => this.change({ reply_chance })),
			this.percent("Follow-up probability", "How often another bot joins in after a reply.", s.followup_chance, (followup_chance) => this.change({ followup_chance })),
			this.select("Bots per message", "The most bots one message is put to.", Array.from({ length: 8 }, (_, i) => ({ id: String(i + 1), label: String(i + 1) })),
				String(s.max_replies), (n) => this.change({ max_replies: Number(n) })),
			this.select("Reply length", "", LENGTHS, s.reply_length, (id) => this.change({ reply_length: id as GroupSettings["reply_length"] })),
			this.check("Bots may hand over to each other", "A bot that names another with @ gives it the next turn.", s.handoffs, (handoffs) => this.change({ handoffs })),
			this.members(s, participants));
	}

	private members(s: GroupSettings, participants: GroupChat["participants"]): HTMLElement {
		const list = h("div", { class: "group-members", role: "group", "aria-label": "Bots that take part" }, h("b", {}, "Bots that take part"));
		let muted = s.muted; // kept here: two quick clicks must both count
		for (const { id, name } of participants) {
			list.append(this.check(name, "", !muted.includes(id), (on) => {
				muted = on ? muted.filter((m) => m !== id) : [...muted, id];
				this.change({ muted });
			}));
		}
		return list;
	}

	private check(label: string, help: string, on: boolean, save: (on: boolean) => void): HTMLElement {
		const box = h("input", { type: "checkbox", "aria-label": label });
		box.checked = on;
		box.addEventListener("change", () => save(box.checked));
		return h("label", { class: "group-option" }, box, text(label, help));
	}

	private percent(label: string, help: string, value: number, save: (n: number) => void): HTMLElement {
		const out = h("output", {}, `${value} %`);
		const range = h("input", { type: "range", min: 0, max: 100, step: 5, "aria-label": label });
		range.value = String(value);
		range.addEventListener("input", () => { out.textContent = `${range.value} %`; });
		range.addEventListener("change", () => save(Number(range.value))); // when it is let go, not at every step
		return h("div", { class: "group-option" }, text(label, help), range, out);
	}

	private select(label: string, help: string, options: { id: string; label: string }[], value: string, save: (id: string) => void): HTMLElement {
		const box = h("select", { "aria-label": label }, ...options.map((o) => h("option", { value: o.id }, o.label)));
		box.value = value;
		box.addEventListener("change", () => save(box.value));
		return h("div", { class: "group-option" }, text(label, help), box);
	}
}

function text(label: string, help: string): HTMLElement {
	return h("span", { class: "grow" }, label, help ? h("span", { class: "help" }, help) : null);
}
