// The list of the open temporary chats (API level 4, GET
// /api/temporary). A temporary chat is in no other list and a page
// keeps its id in memory only, so one that was left behind by a tab
// that crashed could neither be opened nor ended, and five of them
// would refuse the next one until their time is up. This dialog is the
// way back: it opens when a create is refused for the limit, and from
// the chat menu while any are open. The list is asked for each time
// and never stored.
import { api, type TempChat } from "./api.js";
import { add, clear, confirmDialog, h, toast } from "./dom.js";
import { noteOpenTemporary, noteTemporary, openTemporary } from "./temp.js";
import { TEMP_END_TEXT, TEMP_END_TITLE, TEMP_LIST_CLOSE, TEMP_LIST_EMPTY, TEMP_LIST_END, TEMP_LIST_END_ALL, TEMP_LIST_END_ALL_TEXT, TEMP_LIST_END_ALL_TITLE, TEMP_LIST_OPEN, TEMP_LIST_TEXT, TEMP_LIST_TITLE, tempEndedAll, tempRowEnds, tempRowTitle } from "./texts.js";

let lastRead = 0;
let lastCount = 0;

async function readTemporary(): Promise<TempChat[]> {
	const read = ++lastRead;
	const { chats } = await api.temporaryChats();
	// A count request started before a list refresh may arrive after it.
	if (read > lastCount) {
		lastCount = read;
		noteOpenTemporary(chats.length);
	}
	return chats;
}

// What the dialog needs of the page.
export interface TempListHost {
	api: number;
	navigate(hash: string): void;
}

// countTemporary asks how many are open, for the menu's entry. Called
// at a few cheap moments (the page loads or comes back to the front,
// one was made or ended), not on a timer. A failure keeps what was
// known. Returns whether the menu's entry should appear or disappear.
export async function countTemporary(): Promise<boolean> {
	const hadChats = openTemporary() > 0;
	try {
		await readTemporary();
	} catch {
		// offline, or a server before the route
	}
	return hadChats !== (openTemporary() > 0);
}

// tempListDialog shows the open temporary chats. why is the server's
// sentence when a create was just refused ("There are already 5 …").
export function tempListDialog(host: TempListHost, why = ""): void {
	if (document.querySelector("dialog.temp-list-dialog")) return; // one at a time
	const dialog = h("dialog", { class: "temp-list-dialog", "aria-label": TEMP_LIST_TITLE });
	const rows = h("div", { class: "temp-rows" });
	const endAll = h("button", { type: "button", class: "danger temp-end-all" }, TEMP_LIST_END_ALL);
	endAll.disabled = true;
	const done = () => { dialog.close(); dialog.remove(); };
	const list: TempList = { host, rows, endAll, done, load: () => load(list) };
	endAll.addEventListener("click", async () => {
		if (!await confirmDialog(TEMP_LIST_END_ALL_TITLE, TEMP_LIST_END_ALL_TEXT, TEMP_LIST_END_ALL)) return;
		await act(list, async () => toast(tempEndedAll((await api.endTemporaryChats()).ended)));
	});
	add(dialog, h("h2", {}, TEMP_LIST_TITLE),
		why ? h("p", { class: "temp-list-why", role: "alert" }, why) : null,
		h("p", { class: "small muted" }, TEMP_LIST_TEXT), rows,
		h("div", { class: "row end" }, endAll, h("button", { type: "button", class: "temp-list-close", onclick: done }, TEMP_LIST_CLOSE)));
	dialog.addEventListener("cancel", done);
	document.body.appendChild(dialog);
	dialog.showModal();
	void list.load();
}

interface TempList {
	host: TempListHost;
	rows: HTMLElement;
	endAll: HTMLButtonElement;
	done(): void;
	load(): Promise<void>;
}

// load asks the server and draws what it says.
async function load(list: TempList): Promise<void> {
	let chats: TempChat[];
	try {
		chats = await readTemporary();
	} catch (err) {
		clear(list.rows);
		list.endAll.disabled = true;
		list.rows.appendChild(h("p", { class: "error" }, (err as Error).message));
		return;
	}
	clear(list.rows);
	list.endAll.disabled = chats.length === 0;
	if (!chats.length) list.rows.appendChild(h("p", { class: "muted temp-list-empty" }, TEMP_LIST_EMPTY));
	for (const chat of chats) list.rows.appendChild(row(list, chat));
}

// row is one open chat: whose it is, when it ends, and the two things
// that can be done with it from here.
function row(list: TempList, chat: TempChat): HTMLElement {
	const open = () => {
		// Known as temporary before its view exists: no draft text is
		// stored for it meanwhile.
		noteTemporary({ id: chat.id, expires: chat.expires });
		list.done();
		list.host.navigate(`#/b/${chat.bot}/c/${chat.id}`);
	};
	const end = async () => {
		if (!await confirmDialog(TEMP_END_TITLE, TEMP_END_TEXT, TEMP_LIST_END)) return;
		await act(list, () => api.deleteChat(chat.bot, chat.id));
	};
	return h("div", { class: "temp-row", "data-chat": chat.id },
		h("div", { class: "grow" }, h("div", { class: "name" }, tempRowTitle(chat)), h("div", { class: "small muted temp-row-ends" }, tempRowEnds(chat, Date.now()))),
		h("button", { type: "button", class: "temp-row-open", onclick: open }, TEMP_LIST_OPEN),
		h("button", { type: "button", class: "temp-row-end", onclick: end }, TEMP_LIST_END));
}

// act runs an end and reads the list again, whatever came of it: a
// chat that had ended by itself meanwhile (404) is simply not in it.
async function act(list: TempList, what: () => Promise<unknown>): Promise<void> {
	try {
		await what();
	} catch (err) {
		if ((err as { status?: number }).status !== 404) toast((err as Error).message);
	}
	await list.load();
}
