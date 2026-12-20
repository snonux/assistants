import { api, type GroupChat } from "./api.js";
import { clear, h } from "./dom.js";
import { page, type PageHost } from "./pages.js";

export function groupChatPage(host: PageHost): HTMLElement {
	const { el, body } = page("Group chat", host, "#/");
	const view = new GroupChatView(body);
	void view.poll();
	return el;
}

class GroupChatView {
	private state: GroupChat | null = null;
	private sending = false;
	private reading = false;
	private pending: { id: string; text: string } | null = null;
	private problem = "";
	private participants = h("div", { class: "chips", "aria-label": "Participants" });
	private messages = h("div", { role: "log", "aria-label": "Group messages" });
	private status = h("p", { class: "muted", role: "status" });
	private input = h("textarea", { rows: 2, maxlength: 4000, "aria-label": "Group message" });
	private sendButton = h("button", { class: "primary", type: "submit", disabled: true }, "Send");

	constructor(private body: HTMLElement) {
		const form = h("form", { class: "card" }, this.input, this.sendButton);
		form.addEventListener("submit", (ev) => { ev.preventDefault(); void this.send(); });
		this.input.addEventListener("input", () => this.updateStatus());
		body.append(this.participants, this.messages, this.status, form);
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
		try {
			const next = await api.groupChat();
			if (!this.sending) this.apply(next);
		} catch (err) {
			this.problem = (err as Error).message;
		} finally {
			this.reading = false;
			this.updateStatus();
		}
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
		if (JSON.stringify(before?.participants) !== JSON.stringify(next.participants)) {
			clear(this.participants);
			for (const { handle, name } of next.participants) {
				this.participants.append(h("button", { type: "button", class: "chip", title: `Address ${name}`,
					onclick: () => {
						this.input.value += `${this.input.value && !/\s$/.test(this.input.value) ? " " : ""}@${handle} `;
						this.input.focus();
						this.updateStatus();
					} }, `@${handle}`));
			}
		}
		if (before?.messages.at(-1)?.id !== next.messages.at(-1)?.id) {
			const follow = !before || this.body.scrollHeight - this.body.scrollTop - this.body.clientHeight < 48;
			clear(this.messages);
			for (const { name, text } of next.messages) {
				const message = h("p", { style: "white-space:pre-wrap;overflow-wrap:anywhere" }, text);
				this.messages.append(h("article", { class: "card" }, h("b", {}, name), message));
			}
			if (follow) this.body.scrollTop = this.body.scrollHeight;
		}
	}

	private updateStatus(): void {
		const { state, sending } = this;
		this.sendButton.disabled = !state || sending || state.running || !!state.off ||
			state.participants.length === 0 || !this.input.value.trim();
		this.status.textContent = this.problem || state?.off ||
			(sending || state?.running ? "Waiting for the bots…" : state?.error ||
				(state?.participants.length ? "" : state ? "Create a bot to start the conversation." : "Loading…"));
	}

	private async send(): Promise<void> {
		const text = this.input.value.trim();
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
