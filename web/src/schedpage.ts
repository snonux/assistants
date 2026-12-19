// The "Scheduled tasks" page: the tasks of one bot, or of all bots, with
// their switches and "Run now", and the editor of one task with its
// rule builder. The logic and the words are in schedules.ts; the
// contract is "Schedules" in docs/API.md. What the server refuses it
// says in a whole sentence, which is shown as it is.

import { api, type Bot, type Schedule, type ScheduleList } from "./api.js";
import { add, clear, confirmDialog, h, toast } from "./dom.js";
import { attachModal } from "./modalbind.js";
import { field, page, type PageHost } from "./pages.js";
import { changedFields, DAYS, DEFAULT_KEEP, disabledReason, formOf, KINDS, lastRunText, nextRunText, ruleOf, ruleProblem, scheduleName, type RuleForm } from "./schedules.js";
import { SCHEDULED_TASKS } from "./texts.js";

export interface ScheduleHost extends PageHost {
	bots: Bot[]; // to choose from, when a task is made on the page of all bots
}

// POLL: how often the list is asked while a run is in flight.
const POLL = 2000;

// schedulesPage shows the tasks of a bot, or of all of them (bot null).
export function schedulesPage(bot: Bot | null, host: ScheduleHost): HTMLElement {
	const { el, body } = page(bot ? `${SCHEDULED_TASKS} of ${bot.name}` : SCHEDULED_TASKS, host, bot ? `#/b/${bot.id}` : "#/");
	body.classList.add("schedules-page");
	void new SchedulePage(body, bot, host).load();
	return el;
}

class SchedulePage {
	private data: ScheduleList = { schedules: [], timezone: "" };
	private editing = false; // the editor is open: the list is not drawn over it
	private polling = 0;

	constructor(private body: HTMLElement, private bot: Bot | null, private host: ScheduleHost) {}

	async load(): Promise<void> {
		try {
			this.data = await this.fetch();
		} catch (err) {
			clear(this.body);
			this.body.appendChild(h("div", { class: "card warn" }, (err as Error).message));
			return;
		}
		this.draw();
		this.poll();
	}

	private async fetch(): Promise<ScheduleList> {
		const list = await (this.bot ? api.schedules(this.bot.id) : api.allSchedules());
		return { ...list, schedules: list.schedules ?? [] };
	}

	private draw(): void {
		if (this.editing) return;
		const { schedules, timezone } = this.data;
		clear(this.body);
		add(this.body, h("p", { class: "muted schedule-zone" },
			`A task sends ${this.bot?.name ?? "a bot"} a message at set times. Every run is a new chat, which shows up as unread.${timezone ? ` Clock times are in ${timezone}.` : ""}`));
		if (!schedules.length) this.body.appendChild(h("div", { class: "muted schedules-empty" }, "No scheduled tasks yet."));
		for (const s of schedules) this.body.appendChild(this.card(s));
		if (this.bot || this.host.bots.length) {
			this.body.appendChild(h("button", { type: "button", class: "schedule-new", onclick: () => this.edit(null) }, "New task"));
		}
	}

	// card is one task: what it is, when it runs, how the last run went,
	// and what can be done with it.
	private card(s: Schedule): HTMLElement {
		const on = h("input", { type: "checkbox", class: "schedule-enabled", "aria-label": `${scheduleName(s)} is on` });
		on.checked = s.enabled;
		on.addEventListener("change", () => void this.change(s, () => api.putSchedule(s.bot, s.id, { enabled: on.checked })));
		const off = disabledReason(s.enabled ? undefined : s.disabled_by);
		return h("div", { class: `card schedule-card ${s.enabled ? "" : "off"}`.trim(), "data-id": s.id },
			h("div", { class: "row" }, h("b", { class: "schedule-title grow" }, scheduleName(s)), h("label", { class: "row schedule-switch" }, on, s.enabled ? "On" : "Off")),
			this.bot ? null : h("div", { class: "small muted schedule-bot" }, s.bot_name ?? ""),
			h("div", { class: "schedule-summary" }, s.summary),
			off ? h("div", { class: "small schedule-off" }, off) : null,
			s.next_run ? h("div", { class: "small muted schedule-next" }, nextRunText(s.next_run, this.data.timezone)) : null,
			this.lastRun(s),
			h("div", { class: "row end" }, this.runButton(s),
				h("button", { type: "button", class: "schedule-edit", onclick: () => this.edit(s) }, "Edit"),
				h("button", { type: "button", class: "danger schedule-delete", onclick: () => void this.remove(s) }, "Delete")));
	}

	// lastRun: when, how it went, the chat it made and, for a run that
	// did not work, the server's sentence about why.
	private lastRun(s: Schedule): HTMLElement | null {
		const run = s.last_run;
		if (!run) return null;
		const line = h("div", { class: `small muted schedule-last ${run.status}` }, lastRunText(run, this.data.timezone));
		if (run.chat) add(line, " · ", h("a", { class: "schedule-chat", href: `#/b/${s.bot}/c/${run.chat}` }, "Open its chat"));
		return h("div", {}, line, run.error ? h("div", { class: "small schedule-run-error" }, run.error) : null);
	}

	private runButton(s: Schedule): HTMLElement {
		const b = h("button", { type: "button", class: "schedule-run", disabled: s.running === true, onclick: () => void this.run(s) });
		add(b, s.running ? h("span", { class: "spinner" }) : null, s.running ? "Running…" : "Run now");
		return b;
	}

	// change does something to one task and draws the list as the server
	// has it afterwards; what it refuses is said in its own words.
	private async change(s: Schedule, act: () => Promise<unknown>): Promise<void> {
		try {
			const answer = await act();
			const updated = answer as Schedule | undefined;
			if (updated?.id === s.id) Object.assign(s, updated);
		} catch (err) {
			toast((err as Error).message);
		}
		await this.reload();
	}

	// run starts the task now. The answer does not wait for the run: the
	// list is asked until it says the run is over (poll).
	private async run(s: Schedule): Promise<void> {
		s.running = true;
		this.draw();
		await this.change(s, () => api.runSchedule(s.bot, s.id));
	}

	private async remove(s: Schedule): Promise<void> {
		if (!(await confirmDialog(`Delete "${scheduleName(s)}"?`, "It no longer runs. The chats its runs made stay.", "Delete"))) return;
		await this.change(s, () => api.deleteSchedule(s.bot, s.id));
	}

	private async reload(): Promise<void> {
		try {
			this.data = await this.fetch();
		} catch { /* the next round, or the next visit, shows it */ }
		this.draw();
		this.poll();
	}

	// poll asks again while a run is in flight, as long as the page is
	// on screen. When the last run is over the lists are refreshed: its
	// chat is new, and unread.
	private poll(): void {
		clearTimeout(this.polling);
		if (!this.data.schedules.some((s) => s.running)) return;
		this.polling = window.setTimeout(async () => {
			if (!this.body.isConnected) return;
			await this.reload();
			if (!this.data.schedules.some((s) => s.running)) this.host.refreshLists();
		}, POLL);
	}

	private edit(s: Schedule | null): void {
		this.editing = true;
		clear(this.body);
		const done = () => { this.editing = false; void this.reload(); };
		this.body.appendChild(scheduleEditor({ schedule: s, bot: this.bot, bots: this.host.bots, timezone: this.data.timezone, done }));
	}
}

interface EditorOptions {
	schedule: Schedule | null; // null: a new task
	bot: Bot | null; // null: the page of all bots, where a new task chooses one
	bots: Bot[];
	timezone: string;
	done(): void; // saved or cancelled: back to the list
}

// scheduleEditor is the form of one task.
function scheduleEditor(o: EditorOptions): HTMLElement {
	const s = o.schedule;
	const title = h("input", { type: "text", class: "schedule-title-input", maxlength: 80, placeholder: "Morning news" });
	title.value = s?.title ?? "";
	const prompt = h("textarea", { class: "schedule-prompt", rows: 6, maxlength: 8000, placeholder: "What happened overnight? Five headlines." });
	prompt.value = s?.prompt ?? "";
	attachModal(prompt);
	const owner = botSelect(o);
	const rule = ruleBuilder(formOf(s?.rule, o.timezone), o.timezone);
	const keep = h("input", { type: "number", class: "schedule-keep", min: 1, max: 500, step: 1 });
	keep.value = String(s?.keep ?? DEFAULT_KEEP);
	const enabled = h("input", { type: "checkbox", class: "schedule-on" });
	enabled.checked = s?.enabled ?? true;
	const error = h("div", { class: "errbox schedule-error hidden", role: "alert" });
	const save = h("button", { type: "button", class: "primary schedule-save" }, s ? "Save" : "Create task");
	save.addEventListener("click", async () => {
		const now = { title: title.value.trim(), prompt: prompt.value, form: rule.form(), keep: Number(keep.value) || DEFAULT_KEEP, enabled: enabled.checked };
		const problem = now.prompt.trim() ? ruleProblem(now.form) : "Write what the bot is asked each time.";
		error.textContent = problem;
		error.classList.toggle("hidden", !problem);
		if (problem) return;
		save.disabled = true;
		try {
			if (s) await api.putSchedule(s.bot, s.id, changedFields(s, now, o.timezone));
			else await api.createSchedule(owner?.value || o.bot!.id, { title: now.title, prompt: now.prompt, rule: ruleOf(now.form), keep: now.keep, enabled: now.enabled });
			o.done();
		} catch (err) {
			save.disabled = false;
			error.textContent = (err as Error).message; // the server's sentence names the fix
			error.classList.remove("hidden");
		}
	});
	return h("div", { class: "schedule-editor" }, h("h2", {}, s ? "Edit task" : "New task"),
		owner ? field("Bot", owner) : null,
		field("Title", title, "Names the chats of the runs. Optional."),
		h("div", { class: "field" }, h("label", {}, "Message"), prompt, h("div", { class: "help" }, "Sent like a message you type, so it may be a command: /deepresearch …")),
		h("div", { class: "field" }, h("div", { class: "label" }, "When"), rule.el),
		field("Chats to keep", keep, "Older result chats of this task go to the trash. One you wrote in stays."),
		h("div", { class: "field" }, h("div", { class: "checks" }, h("label", {}, enabled, h("span", {}, h("b", {}, "On"), " It runs at its times.")))),
		error, h("div", { class: "row" }, save, h("button", { type: "button", class: "schedule-cancel", onclick: () => o.done() }, "Cancel")));
}

// botSelect: whose task a new one is, asked only on the page of all
// bots. A task that exists stays with its bot.
function botSelect(o: EditorOptions): HTMLSelectElement | null {
	if (o.schedule || o.bot) return null;
	const select = h("select", { class: "schedule-bot-select" });
	for (const b of o.bots) select.appendChild(h("option", { value: b.id }, b.name));
	return select;
}

// ruleBuilder is the "When" of the editor: the kind, and under it the
// controls of that kind. All controls keep their values while another
// kind is on show; form() reads them.
function ruleBuilder(start: RuleForm, timezone: string): { el: HTMLElement; form(): RuleForm } {
	const kind = h("select", { class: "schedule-kind", "aria-label": "How often" });
	for (const [value, label] of KINDS) kind.appendChild(h("option", { value }, label));
	kind.value = start.kind;
	const time = h("input", { type: "time", class: "schedule-time", "aria-label": "Time" });
	time.value = start.time;
	const days = dayChips(start.days);
	const hours = h("input", { type: "number", class: "schedule-hours", min: 1, max: 744, step: 1, "aria-label": "Hours" });
	hours.value = String(start.hours);
	const at = h("input", { type: "datetime-local", class: "schedule-at", "aria-label": "Date and time" });
	at.value = start.at;
	const everyN = h("span", { class: "row" }, "Every", hours, "hours");
	const show = () => {
		const k = kind.value;
		time.classList.toggle("hidden", k !== "daily" && k !== "weekdays");
		days.el.classList.toggle("hidden", k !== "weekdays");
		everyN.classList.toggle("hidden", k !== "hours");
		at.classList.toggle("hidden", k !== "once");
	};
	kind.addEventListener("change", show);
	show();
	const el = h("div", { class: "schedule-rule" }, h("div", { class: "row" }, kind, time, everyN, at), days.el,
		timezone ? h("div", { class: "help" }, `Clock times are in ${timezone}, the server's time zone.`) : null);
	return { el, form: () => ({ kind: kind.value, time: time.value, days: days.chosen(), hours: Number(hours.value), at: at.value }) };
}

// dayChips: one chip per day of the week, pressed or not.
function dayChips(start: string[]): { el: HTMLElement; chosen(): string[] } {
	const el = h("div", { class: "chips schedule-days", role: "group", "aria-label": "Days" });
	for (const [day, label] of DAYS) {
		const chip = h("button", { type: "button", class: "chip", "data-day": day, "aria-pressed": String(start.includes(day)) }, label);
		chip.addEventListener("click", () => chip.setAttribute("aria-pressed", String(chip.getAttribute("aria-pressed") !== "true")));
		el.appendChild(chip);
	}
	return { el, chosen: () => [...el.querySelectorAll<HTMLElement>("[aria-pressed=true]")].map((c) => c.dataset.day!) };
}
