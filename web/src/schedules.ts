// Scheduled tasks, as far as they are logic: the rule builder's form
// and the rule it stands for, clock times in the server's zone, and
// the words of the list. Without a DOM, so that node can test it; the
// page is schedpage.ts. The contract is "Schedules" in docs/API.md.

import type { Model, Rule, Schedule, ScheduleFields, ScheduleRun } from "./api.js";
import { modelAndHost, THINKING_LEVELS, thinkingLabel } from "./texts.js";

// The days of a "weekdays" rule, in the server's spelling, with the
// labels of their chips.
export const DAYS: [string, string][] = [["mon", "Mon"], ["tue", "Tue"], ["wed", "Wed"], ["thu", "Thu"], ["fri", "Fri"], ["sat", "Sat"], ["sun", "Sun"]];
export const WORKDAYS = ["mon", "tue", "wed", "thu", "fri"];

// The kinds of rule, as the builder names them.
export const KINDS: [string, string][] = [["daily", "Daily at"], ["weekdays", "Weekdays at"], ["hours", "Every N hours"], ["once", "Once at"]];

export const DEFAULT_KEEP = 30;

// The stored command also works on servers predating the switch.
export function researchParts(prompt: string) {
	const prefix = /^\s*\/deepresearch(?:\s+|$)/;
	return { enabled: prefix.test(prompt), question: prompt.replace(prefix, "") };
}

export function taskPrompt(text: string, deep: boolean): string {
	const { enabled, question } = researchParts(text);
	return deep || enabled ? "/deepresearch " + question.trim() : text;
}

// RuleForm is what the rule builder holds: every control's value,
// whichever kind is chosen, so that switching the kind loses nothing.
export interface RuleForm {
	kind: string;
	time: string; // "07:30"
	days: string[];
	hours: number;
	at: string; // "2026-12-24T18:00", a clock time of the server's zone
}

// wallClock is a moment as the clock of a zone shows it, in the form a
// datetime-local input takes: "2026-12-24T18:00". The server's zone is
// not the browser's, so the Date's own getters would be wrong. For a
// zone this browser does not know, the text's own figures are kept.
export function wallClock(iso: string, zone: string): string {
	const d = new Date(iso);
	if (Number.isNaN(d.getTime())) return "";
	try {
		const parts = new Intl.DateTimeFormat("en-CA", { timeZone: zone || undefined, hourCycle: "h23", year: "numeric", month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" }).formatToParts(d);
		const p = (type: string) => parts.find((x) => x.type === type)?.value ?? "";
		return `${p("year")}-${p("month")}-${p("day")}T${p("hour")}:${p("minute")}`;
	} catch {
		return iso.slice(0, 16);
	}
}

// whenText writes a moment for the list, in the server's zone: "Sat 20
// Dec, 07:30". The zone itself is named once, by the page.
export function whenText(iso: string, zone: string, locale?: string): string {
	const d = new Date(iso);
	if (Number.isNaN(d.getTime())) return "";
	const form: Intl.DateTimeFormatOptions = { weekday: "short", day: "numeric", month: "short", hour: "2-digit", minute: "2-digit", hourCycle: "h23" };
	try {
		return d.toLocaleString(locale, { ...form, timeZone: zone || undefined });
	} catch {
		return d.toLocaleString(locale, form); // an unknown zone: the browser's own
	}
}

// formOf fills the builder from a rule (none: a new task, daily at 08:00).
export function formOf(rule: Rule | undefined, zone: string): RuleForm {
	const known = KINDS.some(([k]) => k === rule?.kind);
	return {
		kind: known ? rule!.kind : "daily",
		time: rule?.time || "08:00",
		days: rule?.days?.length ? [...rule.days] : [...WORKDAYS],
		hours: rule?.hours && rule.hours > 0 ? rule.hours : 6,
		at: rule?.at ? wallClock(rule.at, zone) : "",
	};
}

// ruleOf is the rule a form stands for: the fields of its kind only.
// A "once" time goes out without a zone, which the server reads as a
// clock time of its own zone: what the person typed is what is meant.
export function ruleOf(form: RuleForm): Rule {
	switch (form.kind) {
		case "weekdays":
			return { kind: "weekdays", time: form.time, days: DAYS.map(([d]) => d).filter((d) => form.days.includes(d)) };
		case "hours":
			return { kind: "hours", hours: form.hours };
		case "once":
			return { kind: "once", at: form.at };
	}
	return { kind: "daily", time: form.time };
}

// ruleProblem says what the builder can see is missing, or "". What
// else may be wrong with a rule the server says, in its own sentence.
export function ruleProblem(form: RuleForm): string {
	if ((form.kind === "daily" || form.kind === "weekdays") && !form.time) return "Choose a time.";
	if (form.kind === "weekdays" && !form.days.length) return "Choose at least one day.";
	if (form.kind === "hours" && (!Number.isInteger(form.hours) || form.hours < 1 || form.hours > 744)) {
		return "Choose a whole number of hours from 1 to 744.";
	}
	if (form.kind === "once" && !form.at) return "Choose a date and a time.";
	return "";
}

// sameRule: does the form still say what the stored rule says? A rule
// that is sent again plans the schedule anew and forgets its failures,
// so an edit of the title must not send one.
export function sameRule(rule: Rule, form: RuleForm, zone: string): boolean {
	const now = ruleOf(form), was = ruleOf(formOf(rule, zone));
	return rule.kind === now.kind && JSON.stringify(was) === JSON.stringify(now);
}

// changedFields is the body of a PUT: only what the editor changed.
// model and thinking, when given, are the pickers' values ("" for the
// bot's default); they are absent where the server is too old to have
// them, and then nothing is sent. "off" is a thinking level.
export function changedFields(old: Schedule, now: { title: string; prompt: string; form: RuleForm; keep: number; enabled: boolean; model?: string; thinking?: string }, zone: string): ScheduleFields {
	const out: ScheduleFields = {};
	if (now.title !== (old.title ?? "")) out.title = now.title;
	if (now.prompt !== old.prompt) out.prompt = now.prompt;
	if (!sameRule(old.rule, now.form, zone)) out.rule = ruleOf(now.form);
	if (now.keep !== old.keep) out.keep = now.keep;
	if (now.enabled !== old.enabled) out.enabled = now.enabled;
	if (now.model !== undefined && now.model !== (old.model ?? "")) out.model = now.model;
	if (now.thinking !== undefined && now.thinking !== (old.thinking ?? "")) out.thinking = now.thinking;
	return out;
}

// --- the model of a task (API level 5) ---

// modelName is a model as a person knows it: its name in the server's
// list, or its id when the list does not have it (any more).
export function modelName(models: Model[], id: string): string {
	return models.find((m) => m.id === id)?.name ?? id;
}

// ModelOption is one entry of a task's model picker.
export interface ModelOption { value: string; label: string; disabled: boolean }

// modelOptions are the entries of the picker. The first is the bot's
// default, worded with the model the bot has now: that is what a task
// without a model runs with, whatever the bot is given later. A model
// without a key cannot be chosen and says why; a task's own model that
// left the list stays in it, marked, so that opening the editor and
// saving does not change it unnoticed.
export function modelOptions(models: Model[], botModel: string, current: string): ModelOption[] {
	const out: ModelOption[] = [{ value: "", label: botModel ? `Bot's default (currently ${modelName(models, botModel)})` : "Bot's default", disabled: false }];
	for (const m of models) out.push({ value: m.id, label: m.available ? modelAndHost(m, true) : `${modelAndHost(m, true)}: ${m.reason || "not available"}`, disabled: !m.available && m.id !== current });
	if (current && !models.some((m) => m.id === current)) out.push({ value: current, label: `${current} (no longer available)`, disabled: false });
	return out;
}

// NO_TASK_MODEL says why the picker is not offered on an older server:
// it would take the task and drop the model without a word.
export const NO_TASK_MODEL = "This server is too old to choose a model for a task: it runs with the bot's model. Update the server to choose one.";

// --- the thinking level of a task (API level 7) ---

// ThinkingOption is one entry of a task's thinking picker.
export interface ThinkingOption { value: string; label: string; disabled: boolean }

// thinkingOptions are the entries of the picker. The first is the bot's
// default, worded with the level the bot has now: that is what a task
// without a level runs with, whatever the bot is given later. "off" is
// a level of its own.
export function thinkingOptions(botThinking: string, current: string): ThinkingOption[] {
	const first = botThinking ? `Bot's default (currently ${thinkingLabel(botThinking)})` : "Bot's default";
	const out: ThinkingOption[] = [{ value: "", label: first, disabled: false }];
	for (const level of THINKING_LEVELS) out.push({ value: level, label: thinkingLabel(level), disabled: false });
	if (current && !THINKING_LEVELS.includes(current)) out.push({ value: current, label: current, disabled: false });
	return out;
}

// NO_TASK_THINKING says why the picker is not offered on an older
// server: it would take the task and drop the level without a word.
export const NO_TASK_THINKING = "This server is too old to choose a thinking level for a task: it runs with the bot's level. Update the server to choose one.";

// --- the overview and the past runs ---

// taskCommand reads what was typed into the message box: /tasks (also
// /scheduled and /cron) opens the tasks of the chat's bot, "/tasks all"
// those of all bots. null: something else, which is the bot's to read.
export function taskCommand(text: string): { all: boolean } | null {
	const m = /^\/(tasks|scheduled|cron)(?:\s+(\S+))?$/i.exec(text.trim());
	if (!m) return null;
	if (m[2] && m[2].toLowerCase() !== "all") return null;
	return { all: !!m[2] };
}

// tasksHash is the address of the overview. From a bot, "all" keeps
// the bot in the address, so that the page can offer the way back.
export function tasksHash(bot: string | undefined, all: boolean): string {
	if (!bot) return "#/schedules";
	return all ? `#/schedules/${bot}` : `#/b/${bot}/schedules`;
}

// durationText: how long a run took, "41 s", "2 min 5 s", "1 h 3 min";
// "" when the server did not say when it ended.
export function durationText(run: { at: string; finished?: string }): string {
	if (!run.finished) return "";
	const s = Math.round((Date.parse(run.finished) - Date.parse(run.at)) / 1000);
	if (!(s >= 0)) return "";
	if (s < 60) return `${s} s`;
	if (s < 3600) return `${Math.floor(s / 60)} min ${s % 60} s`;
	return `${Math.floor(s / 3600)} h ${Math.floor((s % 3600) / 60)} min`;
}

// runLine is one past run in words: "Fri 19 Dec, 07:30: worked · Kimi
// K3 · 41 s". Why it did not work is the server's sentence, beside it.
export function runLine(run: ScheduleRun, models: Model[], zone: string, locale?: string): string {
	const parts = [`${whenText(run.at, zone, locale)}: ${STATUS[run.status] ?? run.status}`];
	if (run.model) parts.push(modelName(models, run.model));
	const took = durationText(run);
	if (took) parts.push(took);
	return parts.join(" · ");
}

// scheduleName is what a task is called in a list and in the line of
// its chats: its title, or the start of its prompt.
export function scheduleName(s: { title?: string; prompt: string }): string {
	const title = s.title?.trim();
	if (title) return title;
	const line = s.prompt.trim().split("\n")[0] ?? "";
	return line.length > 60 ? `${line.slice(0, 60)}…` : line || "Task";
}

// disabledReason says why the server switched a task off, or "".
export function disabledReason(by: string | undefined): string {
	if (by === "failures") return "Switched off after three failures";
	if (by === "done") return "Done";
	return "";
}

const STATUS: Record<string, string> = { ok: "worked", failed: "failed", timeout: "timed out", skipped: "skipped" };

// lastRunText: "Last run Fri 19 Dec, 07:30: worked". Why a run did not
// work is the server's sentence (last_run.error), shown beside this.
export function lastRunText(run: { at: string; status: string }, zone: string, locale?: string): string {
	return `Last run ${whenText(run.at, zone, locale)}: ${STATUS[run.status] ?? run.status}`;
}

// nextRunText: "Next run Sat 20 Dec, 07:30 (Europe/Sofia)".
export function nextRunText(iso: string, zone: string, locale?: string): string {
	return `Next run ${whenText(iso, zone, locale)}${zone ? ` (${zone})` : ""}`;
}
