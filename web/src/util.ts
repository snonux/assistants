// Small pieces of logic without a DOM, so that node can test them.

type BotTimes = { created: string; last_active?: string };

export function recentBotFirst(a: BotTimes, b: BotTimes): number {
	// Session times may carry different offsets, even on the same day.
	return Date.parse(b.last_active ?? b.created) - Date.parse(a.last_active ?? a.created);
}

// CONTINUE_WITHIN: a bot's last chat is continued when it is this
// fresh; older than that, a tap on the bot starts a new one.
const CONTINUE_WITHIN = 6 * 3600 * 1000;

type BotChats = { last_active?: string; last_chat?: string; unread?: number; unread_chat?: string };

// chatToContinue is the chat a tap on a bot opens, "" for a new one. An
// unread answer goes first, however old: the list shows the count, and
// an empty chat behind it looks as if the history were lost. A server
// that only counts leaves the last chat as the best guess.
export function chatToContinue(bot: BotChats, now: number): string {
	if (bot.unread) return bot.unread_chat || bot.last_chat || "";
	const recent = bot.last_active !== undefined && now - Date.parse(bot.last_active) < CONTINUE_WITHIN;
	return recent ? bot.last_chat ?? "" : "";
}

// shared wraps an asynchronous action so that calls made while one is
// under way get that one's result instead of starting another: two
// quick sends on a draft must create one chat, not two.
export function shared<T>(make: () => Promise<T>): () => Promise<T> {
	let running: Promise<T> | null = null;
	return () => {
		running ??= make().finally(() => { running = null; });
		return running;
	};
}

// chatThinking is the thinking level of a chat as its info tells it:
// the one chosen last in the chat, or, when none was, the bot's own.
export function chatThinking(chat: { thinking?: string }, bot: { thinking?: string }): string {
	return chat.thinking || bot.thinking || "off";
}

// latest guards answers that may arrive out of order (a search per
// keystroke): take() numbers a question, and its answer counts only
// while no later question was asked.
export function latest(): { take(): () => boolean } {
	let newest = 0;
	return {
		take() {
			const mine = ++newest;
			return () => mine === newest;
		},
	};
}

// File chips and /files share a route. Keeping the chat in the hash
// lets Back return to it after a reload or a trip through All files.
export function fileRoutes(bot: string, chat?: string | null) {
	const root = `#/b/${bot}`;
	const origin = chat ? `${root}/c/${encodeURIComponent(chat)}` : root;
	const list = `${origin}/files`;
	return { back: chat ? origin : `${root}/edit`, list, open: (path: string) => `${list}/${encodeURIComponent(path)}` };
}
