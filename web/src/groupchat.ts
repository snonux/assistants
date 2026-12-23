import { api, type Bot, type GroupChat, type GroupSettings } from "./api.js";
import { clear, h, iconButton } from "./dom.js";
import { GroupSettingsPanel } from "./groupsettings.js";
import { page, type PageHost } from "./pages.js";
import { avatar } from "./render.js";

export function groupChatPage(host: PageHost): HTMLElement {
	const { el, body } = page("Group chat", host, "#/");
	const view = new GroupChatView(body, host.bots ?? []);
	el.querySelector("header")?.append(view.settingsButton);
	open = view;
	void view.poll();
	return el;
}

let open: GroupChatView | undefined; // the page shown last

// groupChanged reads the room at once if it is on the screen: the server
// said that it has changed (changes.ts).
export function groupChanged(): void { open?.changed(); }

type Message = GroupChat["messages"][number];

// GAP is how long one sender's messages stay under one name.
const GAP = 5 * 60 * 1000;

// startsRun reports whether a message gets a head (picture, name and
// time) or stands right under the one before it, as chat apps for
// teams do: most of the room's height goes to what was said.
export function startsRun(before: Message | undefined, m: Message): boolean {
	return !before || (before.bot_id ?? "") !== (m.bot_id ?? "") || before.name !== m.name ||
		Date.parse(m.at) - Date.parse(before.at) > GAP;
}

// clock is the time of a message: the hour today, with the day before
// it for an older one. "" when the server gave none.
export function clock(at: string, now = new Date()): string {
	const d = new Date(at);
	if (!at || Number.isNaN(d.getTime())) return "";
	const time = d.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
	return d.toDateString() === now.toDateString() ? time : `${d.toLocaleDateString(undefined, { day: "numeric", month: "short" })} ${time}`;
}

class GroupChatView {
	private state: GroupChat | null = null;
	private sending = false;
	private reading = false;
	private stale = false; // the room changed while it was being read
	private pending: { id: string; text: string } | null = null;
	private problem = "";
	private changes = 0; // counts the changed settings, to tell an answer from before one
	private participants = h("div", { class: "chips", "aria-label": "Participants" });
	private messages = h("div", { class: "group-log", role: "log", "aria-label": "Group messages" });
	private status = h("p", { class: "muted small group-status", role: "status" });
	private input = h("textarea", { rows: 1, maxlength: 4000, "aria-label": "Group message", placeholder: "Message the group" });
	private sendButton = h("button", { class: "primary", type: "submit", disabled: true }, "Send");
	private panel = new GroupSettingsPanel((part) => void this.change(part));
	readonly settingsButton = iconButton("gear", "Group chat settings", () => {
		this.settingsButton.setAttribute("aria-expanded", String(this.panel.toggle()));
	});

	constructor(private body: HTMLElement, private bots: Bot[]) {
		body.classList.add("group-page");
		this.settingsButton.hidden = true; // until the server has told its settings
		const form = h("form", { class: "group-composer" }, this.input, this.sendButton);
		form.addEventListener("submit", (ev) => { ev.preventDefault(); void this.send(); });
		this.input.addEventListener("input", () => this.updateStatus());
		this.input.addEventListener("keydown", (ev) => {
			// Enter sends where there is a keyboard, as in the chats; on a
			// touch screen it is the only way to a new line.
			if (ev.key !== "Enter" || ev.shiftKey || ev.isComposing || matchMedia("(pointer: coarse)").matches) return;
			ev.preventDefault();
			void this.send();
		});
		body.append(this.panel.el, this.messages, this.status, this.participants, form);
	}

	changed(): void {
		if (!this.body.isConnected) return;
		// The answer under way may be older than the change.
		if (this.reading) this.stale = true;
		else void this.read();
	}

	async poll(): Promise<void> {
		await this.read();
		if (this.body.isConnected) window.setTimeout(() => {
			if (this.body.isConnected) void this.poll();
		}, this.state?.running ? 900 : 3500);
	}

	private async read(): Promise<void> {
		if (this.reading || this.sending) return;
		this.reading = true;
		const changes = this.changes;
		let again = false;
		this.stale = false;
		try {
			const next = await api.groupChat();
			// Asked before a setting was changed: what it says is old.
			again = changes !== this.changes;
			if (!this.sending && !again) this.apply(next);
		} catch (err) {
			this.problem = (err as Error).message;
		} finally {
			this.reading = false;
			this.updateStatus();
		}
		if (again || this.stale) await this.read();
	}

	private apply(next: GroupChat): void {
		const before = this.state;
		this.state = next;
		if (this.pending && next.messages.some((m) => !m.bot_id && m.id === this.pending?.id)) {
			if (this.input.value.trim() === this.pending.text) this.input.value = "";
			this.pending = null;
			this.problem = "";
		} else if (!this.pending) {
			this.problem = "";
		}
		// A server from before the settings sends none: no button then.
		this.settingsButton.hidden = !next.settings;
		if (next.settings) this.panel.update(next.settings, next.participants);
		if (JSON.stringify(before?.participants) !== JSON.stringify(next.participants)) this.drawParticipants(next);
		if (before?.messages.at(-1)?.id !== next.messages.at(-1)?.id) this.drawMessages(next, !before);
	}

	private drawParticipants(next: GroupChat): void {
		clear(this.participants);
		for (const { handle, name, muted } of next.participants) {
			if (muted) continue; // it would not answer
			this.participants.append(h("button", { type: "button", class: "chip", title: `Address ${name}`,
				onclick: () => {
					this.input.value += `${this.input.value && !/\s$/.test(this.input.value) ? " " : ""}@${handle} `;
					this.input.focus();
					this.updateStatus();
				} }, `@${handle}`));
		}
	}

	private drawMessages(next: GroupChat, first: boolean): void {
		const log = this.messages;
		const follow = first || log.scrollHeight - log.scrollTop - log.clientHeight < 48;
		clear(log);
		next.messages.forEach((m, i) => log.append(this.row(m, startsRun(next.messages[i - 1], m))));
		if (follow) log.scrollTop = log.scrollHeight;
	}

	private row(m: Message, head: boolean): HTMLElement {
		const time = clock(m.at);
		const text = h("div", { class: "group-text" }, m.text);
		if (!head) return h("article", { class: "group-msg", title: time, "aria-label": m.name }, text);
		// You are grey, so as not to look like a bot; a bot that was
		// deleted since keeps its name and gets an initial.
		const bot = this.bots.find((b) => b.id === m.bot_id) ?? { name: m.name, avatar_version: 0, accent: m.bot_id ? "" : "#646b7d" } as Bot;
		return h("article", { class: "group-msg head" }, avatar(bot, "small"),
			h("div", { class: "group-name" }, h("b", {}, m.name), time ? h("time", { datetime: m.at }, time) : null), text);
	}

	private updateStatus(): void {
		const { state, sending } = this;
		this.sendButton.disabled = !state || sending || state.running || !!state.off ||
			state.participants.length === 0 || !this.input.value.trim();
		this.status.textContent = this.problem || state?.off ||
			(sending || state?.running ? "Waiting for the bots…" : state?.error ||
				(state?.participants.length ? "" : state ? "Create a bot to start the conversation." : "Loading…"));
	}

	private async change(part: Partial<GroupSettings>): Promise<void> {
		this.changes++;
		try {
			await api.changeGroupChat(part);
			this.changes++; // a read that began meanwhile may have seen either
			await this.read(); // also "off" and who is muted follow from the settings
		} catch (err) {
			if (this.state?.settings) this.panel.update(this.state.settings, this.state.participants, true);
			this.problem = (err as Error).message;
			this.updateStatus();
		}
	}

	private async send(): Promise<void> {
		const text = this.input.value.trim();
		this.updateStatus();
		if (this.sendButton.disabled || !text) return;
		if (this.pending?.text !== text) this.pending = { text, id: crypto.randomUUID() };
		this.sending = true;
		this.problem = "";
		this.updateStatus();
		try {
			await api.sendGroupChat(this.pending.id, text);
			if (this.input.value.trim() === text) this.input.value = "";
			if (this.state) this.state.running = true;
		} catch (err) {
			this.problem = (err as Error).message;
		} finally {
			this.sending = false;
			await this.read();
		}
	}
}
