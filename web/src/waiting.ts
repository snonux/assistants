// Which chats wait for the person: the bot's browser asked before it
// sends something (API level 6) and nothing goes on until the answer.
// The chat that is open says so itself (its card, confirmcard.ts); the
// others come from the one all-chats route. A server from before that
// route is asked chat by chat, and only where a question can be: a
// chat that is answering, of a bot that has the browser.

import { api, type Bot, type ChatInfo } from "./api.js";
import { GRACE, parseConfirmation } from "./confirm.js";

interface Mark { bot: string; until: number }

const marks = new Map<string, Mark>(); // by chat id
let notedDuringPoll: Set<string> | undefined;

// noteWaiting sets or clears a chat's mark; true when that changed
// what the sidebar shows.
export function noteWaiting(bot: string, chat: string, until: number): boolean {
	notedDuringPoll?.add(chat);
	const had = marks.has(chat);
	if (until > 0) marks.set(chat, { bot, until });
	else marks.delete(chat);
	return had !== marks.has(chat);
}

// isWaiting: does the chat wait right now? A mark whose time is up has
// been answered with "no" by the server, whoever was looking.
export function isWaiting(chat: string, now: number): boolean {
	const m = marks.get(chat);
	return m !== undefined && now <= m.until + GRACE;
}

// botWaiting is how many chats of the bot wait.
export function botWaiting(bot: string, now: number): number {
	let n = 0;
	for (const [chat, m] of marks) if (m.bot === bot && isWaiting(chat, now)) n++;
	return n;
}

// askable are the bots whose chats may hold a question: they have the
// browser and something of theirs is answering.
export function askable(bots: Bot[]): Bot[] {
	return bots.filter((b) => b.browser === true && (b.running ?? 0) > 0);
}

let asked = 0;
const EVERY = 4000; // the lists are refreshed more often than this needs asking

// pollWaiting asks the server about the running chats of the askable
// bots (not the open one: its view knows better) and drops the marks
// that are over. True when a mark came or went.
export async function pollWaiting(bots: Bot[], chatsInView: ChatInfo[], botInView: string, open: string, now = Date.now()): Promise<boolean> {
	if (notedDuringPoll || now - asked < EVERY) return false;
	const noted = new Set<string>();
	notedDuringPoll = noted;
	asked = now;
	const before = [...marks.keys()].filter((c) => isWaiting(c, now)).sort().join();
	try {
		const all = await api.allConfirmations().catch(() => null);
		if (all !== null) {
			const seen = new Set<string>();
			for (const raw of all) {
				if (!raw || typeof raw !== "object") continue;
				const bot = typeof (raw as { bot_id?: unknown }).bot_id === "string" ? (raw as { bot_id: string }).bot_id : "";
				const chat = typeof (raw as { chat_id?: unknown }).chat_id === "string" ? (raw as { chat_id: string }).chat_id : "";
				const c = parseConfirmation(raw, now);
				if (!bot || !chat || !c) continue;
				seen.add(chat);
				if (!noted.has(chat)) marks.set(chat, { bot, until: c.expiresAt || now + 120000 });
			}
			// The all-chats answer is authoritative for a mark the
			// stream did not touch while this request was in flight:
			// a question that ended while no stream was open goes.
			for (const chat of [...marks.keys()]) if (!seen.has(chat) && !noted.has(chat)) marks.delete(chat);
			return before !== [...marks.keys()].filter((c) => isWaiting(c, now)).sort().join();
		}
		const live = new Set(askable(bots).map((b) => b.id));
		// A mark of a bot that answers nowhere any more is over.
		for (const [chat, m] of marks) if (chat !== open && (!live.has(m.bot) || !isWaiting(chat, now))) marks.delete(chat);
		for (const bot of askable(bots)) {
			const chats = bot.id === botInView ? chatsInView : await api.chats(bot.id).catch(() => [] as ChatInfo[]);
			for (const chat of chats.filter((c) => c.running && c.id !== open)) await askChat(bot.id, chat.id, now);
		}
	} finally {
		notedDuringPoll = undefined;
	}
	return before !== [...marks.keys()].filter((c) => isWaiting(c, now)).sort().join();
}

async function askChat(bot: string, chat: string, now: number): Promise<void> {
	const list = await api.confirmations(bot, chat).catch(() => null);
	if (list === null) return; // not known just now: the mark stays as it is
	const until = list.map((raw) => parseConfirmation(raw, now)?.expiresAt ?? 0).reduce((a, b) => Math.max(a, b), 0);
	if (list.length) marks.set(chat, { bot, until: until || now + 120000 });
	else marks.delete(chat);
}
