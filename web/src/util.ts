// Small pieces of logic without a DOM, so that node can test them.

type BotTimes = { created: string; last_active?: string };

export function recentBotFirst(a: BotTimes, b: BotTimes): number {
	// Session times may carry different offsets, even on the same day.
	return Date.parse(b.last_active ?? b.created) - Date.parse(a.last_active ?? a.created);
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
