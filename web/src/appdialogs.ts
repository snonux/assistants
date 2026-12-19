// The small dialogs behind the app's commands: the list of commands
// (/help), the bots to switch to (/bot), the editor keys (/keys),
// today's usage (/usage) and the versions (/about).

import type { Bot, Command, Info } from "./api.js";
import { budgetText } from "./budget.js";
import { COMMANDS, usage, unavailable, type Server } from "./commands.js";
import { add, h } from "./dom.js";
import type { KeySet } from "./modal.js";
import { editorKeys } from "./modalbind.js";
import { pickDialog, type PickItem } from "./pick.js";

// helpItems is every command with its line: the page's own, one the
// server cannot serve with the reason, then the bot's (its prompts
// and skills).
export function helpItems(server: Server, bot: Command[]): PickItem[] {
	const ours = COMMANDS.map((spec) => ({ id: `/${spec.name}${spec.args ? " " : ""}`, label: usage(spec), hint: spec.does + (spec.aliases.length ? ` (also /${spec.aliases.join(", /")})` : ""), off: unavailable(spec, server) }));
	const theirs = bot.map((c) => ({ id: `/${c.name} `, label: `/${c.name}${c.argument_hint ? ` ${c.argument_hint}` : ""}`, hint: c.description ?? "" }));
	return [...ours, ...theirs];
}

// helpDialog is /help: the list, narrowed by what is typed. The
// answer is the command line that was chosen, for the message box.
export function helpDialog(word: string, server: Server, bot: Command[]): Promise<string | null> {
	return pickDialog(helpItems(server, bot), { title: "Commands", text: "Typed into the message box. Choose one to put it there.", filter: true, query: word, cls: "pick-help" });
}

// pickBot is /bot without a name: each bot with its role, which the
// filter matches too.
export function pickBot(bots: Bot[], current: string): Promise<string | null> {
	const items = bots.map((b) => ({ id: b.id, label: b.name, hint: b.role ?? "", current: b.id === current }));
	return pickDialog(items, { title: "Switch bot", filter: bots.length > 8, cls: "pick-bot" });
}

const KEYS: [KeySet, string, string][] = [["standard", "Standard", "The browser's own keys"], ["vi", "Vi", "Normal and insert mode, as in Vim"], ["helix", "Helix", "Selection first, as in Helix"]];

// pickKeys is /keys: the set that was named, or the list of them. null
// when nothing was chosen or the name is none of them.
export async function pickKeys(word: string): Promise<KeySet | null> {
	const named = KEYS.find(([id]) => id === word.toLowerCase());
	if (named) return named[0];
	const items = KEYS.map(([id, label, hint]) => ({ id, label, hint, current: id === editorKeys() }));
	return (await pickDialog(items, { title: "Editor keys", text: "Keys for editing text. They are kept on the server, for every browser and client.", cls: "pick-keys" })) as KeySet | null;
}

// note is a small dialog with a title and lines of text.
function note(cls: string, title: string, lines: string[]): void {
	const dialog = h("dialog", { class: `note ${cls}`, "aria-label": title });
	const close = () => dialog.remove();
	add(dialog, h("h2", {}, title), ...lines.map((l) => h("p", {}, l)),
		h("div", { class: "row end" }, h("button", { type: "button", class: "primary", onclick: () => dialog.close() }, "Close")));
	dialog.addEventListener("close", close);
	document.body.appendChild(dialog);
	dialog.showModal();
}

// usageDialog is /usage: the line of the sidebar's foot in full, with
// the time the day's budget comes back.
export function usageDialog(info: Info): void {
	const resets = new Date(info.resets_at).toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
	note("usage-note", "Today's usage", [budgetText(info), `The day's count starts again at ${resets}.`]);
}

// aboutDialog is /about: what is running, here and on the server.
export function aboutDialog(info: Info | null): void {
	note("about-note", "assistants", [
		info?.version ? `Server version ${info.version}, API level ${info.api ?? 1}.` : "The server did not say its version.",
		"This page is the server's own: it is always of the same version.",
	]);
}
