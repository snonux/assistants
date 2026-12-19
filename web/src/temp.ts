// Temporary chats (API level 4): what this page knows about them, kept
// in memory and nowhere else. The server lists such a chat nowhere, so
// the id it gave is the only way to it; and the contract forbids
// writing it into anything that outlives the page (localStorage, a
// cache). It does stand in the address (the hash), so that a reload
// shows the chat again, which the server supports while the chat lives.
//
// No DOM and no imports: node reads this file in the tests.

// The chats this page made or opened and found to be temporary, with
// the moment each ends ("" while not known).
const known = new Map<string, string>();

// noteTemporary: this chat is a temporary one. Said when it is made and
// when a chat's info says so, so that a view knows before its stream
// has opened (no banner that appears late, no draft text stored meanwhile).
export function noteTemporary(chat: { id: string; expires?: string }): void {
	known.set(chat.id, chat.expires ?? known.get(chat.id) ?? "");
}

export function isTemporary(id: string | null): boolean {
	return id !== null && known.has(id);
}

// temporaryExpires: when the chat ends, as far as this page has heard.
export function temporaryExpires(id: string): string {
	return known.get(id) ?? "";
}

// tempOffReason: why "New temporary chat" is switched off, "" when one
// can be made. The sentence is the server's (`temporary_reason`, the
// one a create would be refused with), so that the entry can say it
// without asking; fallback is for a server that names none.
export function tempOffReason(info: { temporary?: boolean; temporary_reason?: string } | null | undefined, fallback: string): string {
	if (info?.temporary === true) return "";
	return info?.temporary_reason || fallback;
}

// isEndedError: is this failure the server saying that the id was a
// temporary chat that is over (404 `temporary_ended`)? Then the ended
// state is shown, not "this chat no longer exists": also for a chat
// this page did not know to be temporary (a reload on its address).
export function isEndedError(err: { status?: number; code?: string } | null | undefined): boolean {
	return err?.status === 404 && err.code === "temporary_ended";
}

// isLimitError: the create was refused because too many are open (429
// `temporary_limit`): the list of the open ones is the way on.
export function isLimitError(err: { status?: number; code?: string } | null | undefined): boolean {
	return err?.status === 429 && err.code === "temporary_limit";
}

// How many temporary chats are open on the server, as far as this page
// has heard (GET /api/temporary, asked at a few cheap moments and never
// stored): whether the menu offers the list of them.
let open = 0;
export function noteOpenTemporary(n: number): void {
	open = n;
}
export function openTemporary(): number {
	return open;
}

// isEnd: does this "closed" notice of a stream say that a temporary
// chat has ended? expired and lost are said of no other chat; deleted
// is said of every chat, and has a message only for a temporary one.
export function isEnd(reason: string | undefined, message: string | undefined): boolean {
	return reason === "expired" || reason === "lost" || (reason === "deleted" && !!message);
}
