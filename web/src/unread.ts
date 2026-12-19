// Unread answers: how many chats have one, and the "(n) " the tab's
// title carries while there are any. The server keeps the read marks
// (API level 2); this file only counts and writes the title.

// unreadCount: the chats with an unread answer over all bots, without
// the one that is open in a visible page: that one is being read, and
// is marked so on the server in the same moment (ChatView.seen).
export function unreadCount(bots: { unread?: number }[], chats: { id: string; unread?: boolean }[], open: string, visible: boolean): number {
	const all = bots.reduce((n, b) => n + (b.unread ?? 0), 0);
	const reading = visible && open !== "" && chats.some((c) => c.id === open && c.unread === true);
	return Math.max(0, all - (reading ? 1 : 0));
}

// titleWith puts the count before a title: "(2) Ada · assistants".
export function titleWith(n: number, title: string): string {
	return n > 0 ? `(${n}) ${title}` : title;
}

let base = "assistants";
let count = 0;

// setTitle and setUnread are the two writers of document.title: the
// view says what the page shows, the shell how many answers wait.
export function setTitle(title: string): void {
	base = title;
	document.title = titleWith(count, base);
}

export function setUnread(n: number): void {
	count = n;
	document.title = titleWith(count, base);
}
