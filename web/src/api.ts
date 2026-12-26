// The API client of the web UI. The browser authenticates with the
// session cookie, so the password is not kept in script-readable storage.

export interface Bot {
	id: string;
	name: string;
	persona: string;
	model: string;
	thinking: string;
	// What the bot is to the person ("Nutritionist"); "" or absent for
	// none (API level 5: an older server neither keeps nor sends it).
	role?: string;
	web: boolean;
	// May make pictures with generate_image (API level 3); it has an
	// effect only where the server's info says images.enabled.
	images?: boolean;
	// The headless browser (API level 6; an older server ignores all
	// four): the tool itself, what it may send without asking (ask,
	// allow-domains, allow-all), the hosts allow-domains trusts, and the
	// ids of the saved logins the bot may use.
	browser?: boolean;
	browser_submit?: string;
	browser_domains?: string[];
	vault?: string[];
	skills: string[];
	disabled_tools: string[];
	accent: string;
	created: string;
	avatar_version: number;
	// Where the bot's conversations stand (bot lists only).
	chats?: number;
	running?: number;
	last_active?: string;
	last_preview?: string;
	last_role?: string;
	last_chat?: string;
	unread?: number; // how many of its chats have an unread answer (API level 2)
	unread_chat?: string; // the most recently active of those; absent from a server that only counts
}

export interface ChatInfo {
	id: string;
	name: string;
	created: string;
	modified: string;
	preview: string;
	last_preview?: string;
	last_role?: string;
	messages: number;
	model: string;
	// The thinking level chosen last in this chat; absent: the bot's own.
	thinking?: string;
	running?: boolean;
	run_started?: string;
	// API level 2:
	unread?: boolean; // the newest answer is later than the read mark
	last_answer?: string; // time of the newest assistant message
	forked_from?: string; // the chat this one was branched from; it may be gone
	// API level 3:
	scheduled_by?: string; // the schedule whose run made this chat; it may be gone
	scheduled_title?: string; // that schedule's title, while it exists
	// API level 4: a chat that is not kept (see temp.ts).
	temporary?: boolean;
	expires?: string; // only with temporary: when it ends unless something is said before
}

// When a schedule runs (see "Schedules" in docs/API.md). Only the
// fields of its kind are set.
export interface Rule {
	kind: string; // daily, weekdays, hours, once
	time?: string; // "07:30", a clock time of the server's zone
	days?: string[]; // some of mon tue wed thu fri sat sun
	hours?: number; // every N hours
	at?: string; // once: RFC 3339, or a clock time of the server's zone
}

// How a run of a schedule went. finished and model came with API level
// 5; chat_deleted only in the history (GET …/runs): the run made a chat
// that is gone, and chat is then absent.
export interface ScheduleRun {
	at: string;
	status: string; // ok, failed, timeout, skipped
	chat?: string;
	error?: string; // the server's sentence, for every status but ok
	finished?: string;
	model?: string; // the model its chat was started with
	chat_deleted?: boolean;
}

// A prompt a bot is sent at set times; every run is a new chat.
export interface Schedule {
	id: string;
	bot: string;
	bot_name?: string;
	bot_role?: string; // the bot's role, "" or absent without one (level 5)
	title?: string;
	prompt: string;
	rule: Rule;
	summary: string; // the rule in the server's words
	model?: string; // API level 5. Absent: the bot's model, as it is when a run starts
	thinking?: string; // API level 7. Absent: the bot's level, as it is when a run starts. "off" is a level
	enabled: boolean;
	disabled_by?: string; // why the server switched it off: failures, done
	keep: number;
	created?: string;
	next_run?: string; // absent while it is off
	last_run?: ScheduleRun;
	failures?: number;
	running?: boolean; // a run is in flight or waits for its turn
	running_chat?: string; // the chat that run works in, to watch it; absent while it waits
}

// What a list of schedules answers: the clock times are meant in
// timezone, and now is the server's time there.
export interface ScheduleList {
	schedules: Schedule[];
	timezone: string;
	now?: string;
	max_per_bot?: number;
}

// The fields of a schedule a client sets; on a change only those sent.
export interface ScheduleFields {
	title?: string;
	prompt?: string;
	rule?: Rule;
	enabled?: boolean;
	keep?: number;
	model?: string; // API level 5; "" goes back to the bot's default
	thinking?: string; // API level 7; "" goes back to the bot's default; "off" is a level
}

// One chat in the tree of a chat's branches, as GET …/tree lists them:
// every chat before its branches.
export interface TreeChat {
	id: string;
	parent: string; // "" for the first
	depth: number;
	name: string;
	question: string; // the message with which it goes its own way
	at: number; // which of the user's messages that is, from 1; 0: none yet
	messages: number;
	modified: string;
	running: boolean;
	unread: boolean;
	gone?: boolean; // deleted, but there are branches of it
}

// What a fork answers: the new chat, and the message it was forked at,
// for the composer.
export interface Fork {
	chat: ChatInfo;
	text: string;
	attachments?: Attachment[];
}

// A public, read-only copy of a chat or of some of its messages.
export interface Share {
	id: string;
	path: string; // "/s/<id>"
	url?: string; // the whole address, when the server knows its public one
	title: string;
	created: string;
	expires?: string; // absent: it stays until revoked
	bot?: string;
	bot_name?: string; // whose chat it is (API level 3)
	bot_role?: string; // and that bot's role (level 5)
	chat?: string;
	messages?: number;
	photos?: boolean | number;
}

// The body of POST /api/shares.
export interface ShareRequest {
	bot: string;
	chat: string;
	entries?: string[]; // absent: the whole chat
	title?: string; // absent: the chat's name
	expires_days: number; // 0: until revoked
	photos: boolean;
}

export interface Model {
	id: string;
	name: string;
	vision: boolean;
	reasoning: boolean;
	simulated: boolean;
	provider: string;
	// Where the model is hosted, in the server's words (0.5.0 on; see
	// hostedAt in texts.ts, which also serves an older server).
	host?: { id: string; label: string; short: string; kind: string };
	hosted?: string;
	hosted_short?: string;
	available: boolean;
	reason?: string;
	context_window?: number;
	web_builtin?: boolean;
}

// A content block of a pi message.
export interface Block {
	type: string; // text, image, thinking, toolCall
	text?: string;
	thinking?: string;
	data?: string;
	mimeType?: string;
	id?: string;
	name?: string;
	arguments?: unknown;
	omitted?: boolean;
}

// A file the user sent with a message.
export interface Attachment {
	id: string;
	name: string;
	kind: string; // image, document, file
}

// The server's figures of one assistant message (one request to the
// model). A figure it could not compute is absent, never 0.
export interface Stats {
	ttft_ms?: number; // request start to first token; live answers only
	duration_ms?: number;
	input_tokens?: number;
	output_tokens?: number;
	tokens_per_second?: number;
	prefill_tokens_per_second?: number;
	context_tokens?: number; // prompt plus answer: the context after it
}

// A pi message, as stored in the session file and sent in events.
export interface Message {
	role: string; // user, assistant, toolResult, custom, bashExecution, …
	content?: string | Block[];
	timestamp?: number;
	stopReason?: string;
	errorMessage?: string;
	// Who wrote an assistant message: pi's provider id and the model's
	// id there; together "provider/model", a model id of /api/models.
	provider?: string;
	model?: string;
	toolCallId?: string;
	toolName?: string;
	isError?: boolean;
	usage?: { input: number; output: number; totalTokens: number };
	command?: string;
	output?: string;
	attachments?: Attachment[];
	stats?: Stats; // assistant messages: added by the server
	details?: unknown;
}

export interface Entry {
	id: string;
	type: string; // message, compaction, custom_message
	timestamp: string;
	message?: Message;
	summary?: string;
	client_id?: string; // of a user message: the id its sender gave it, where the server knows it
}

export interface Command {
	name: string;
	description?: string;
	argument_hint?: string;
	source: string;
}

export interface Upload {
	id: string;
	name: string;
	kind: string;
	mime: string;
	size: number;
	extracted?: boolean;
}

export interface MemoryFile {
	name: string;
	content: string;
	// What the server calls this content; sent back as "if" with a save,
	// so that a write of the bot in between is not overwritten.
	version?: string;
}

export interface SearchHit {
	chat_id: string;
	chat_name: string;
	entry_id: string; // the message, to scroll to
	role: string;
	when: string;
	snippet: string;
}

export interface Resource {
	name: string;
	content: string;
}

export interface FileEntry {
	name: string;
	dir: boolean;
	size: number;
	modified: string;
}

export interface Info {
	sync_conflicts?: number;
	sync_peer?: boolean;
	name: string;
	api: number;
	version: string;
	usage: { day: string; requests: number; tokens: number; cost_usd?: number; images?: number };
	limits: { requests: number; tokens: number; cost_usd?: number; images?: number };
	resets_at: string;
	providers: Record<string, boolean>;
	ready: boolean;
	shares?: boolean; // public links can be made (see "Shares" in docs/API.md)
	html_export?: boolean;
	branch_tree?: boolean; // GET …/tree
	device_pairing?: boolean;
	chat_import?: boolean;
	group_chat?: boolean;
	events?: boolean; // GET /api/events, the stream of what to load again
	// API level 3: whether the server can make pictures, and how many of
	// the day's it has made (limit 0: no cap).
	images?: { enabled: boolean; model?: string; used: number; limit: number };
	timezone?: string; // the zone the clock times of schedules are meant in
	// API level 4: whether a temporary chat can be made right now, and
	// while not, the sentence a create would be refused with.
	temporary?: boolean;
	temporary_reason?: string;
	// API level 6: whether the server has a headless browser (while not,
	// the sentence to show beside the disabled switch) and a vault.
	browser?: boolean;
	browser_reason?: string;
	vault?: boolean;
}

export interface GroupChat {
	messages: { id: string; name: string; text: string; bot_id?: string; at: string }[];
	participants: { id: string; name: string; handle: string; muted?: boolean }[];
	settings?: GroupSettings; // absent: a server from before the room had any
	running: boolean;
	off?: string;
	error?: string;
}

// How the bots behave in the group chat; kept on the server.
export interface GroupSettings {
	enabled: boolean;
	reply_chance: number; // percent: a message that names no bot is answered
	followup_chance: number; // percent: one more bot joins in after a reply
	max_replies: number; // 1 to 8 bots a message is put to at most
	handoffs: boolean;
	reply_length: "brief" | "normal" | "detailed";
	muted: string[]; // bot ids
}

// A saved login as the vault lists it (API level 6). There is no
// password in it, ever: no route returns one.
export interface VaultEntry {
	id: string;
	label: string;
	origins: string[];
	username: string;
	notes?: string;
	totp?: boolean;
	created: string;
	updated: string;
}

// What a create or a change of a saved login sends. password absent or
// "": the stored one is kept (a change), refused (a create).
export interface VaultFields {
	label?: string;
	origins?: string[];
	username?: string;
	password?: string;
	notes?: string;
	totp_secret?: string;
}

// An open temporary chat as GET /api/temporary lists it: nothing of
// what was said in it.
export interface TempChat {
	bot: string;
	bot_name: string;
	bot_role?: string; // level 5
	id: string;
	name: string;
	created: string;
	expires: string;
	running: boolean;
}

// The preferences the server keeps, so that they are the same in every
// browser and under every address the server is reached by.
export interface Settings {
	editor_keys: string; // standard, vi, helix
	sidebar_hidden: boolean;
	theme: string; // system, or the name of a theme (themetable.ts)
	// The themes "system" uses (level 5; absent on an older server).
	theme_light?: string;
	theme_dark?: string;
}

export class ApiError extends Error {
	constructor(public status: number, message: string, public code = "") {
		super(message);
	}

	// gone: the server itself says that the thing is not there. A 404
	// without its code is a reverse proxy's that has no server behind it
	// at the moment (one that is restarting), and says nothing about it.
	get gone(): boolean {
		return this.status === 404 && this.code !== "";
	}
}

// onUnauthorized is called when the server answers 401: the cookie is
// missing or expired and the login screen has to come back.
let onUnauthorized: () => void = () => {};
export function setUnauthorizedHandler(fn: () => void): void {
	onUnauthorized = fn;
}

async function request<T>(method: string, path: string, body?: unknown, raw?: BodyInit, contentType?: string): Promise<T> {
	const headers: Record<string, string> = {};
	let payload: BodyInit | undefined = raw;
	if (body !== undefined) {
		headers["Content-Type"] = "application/json";
		payload = JSON.stringify(body);
	} else if (contentType) {
		headers["Content-Type"] = contentType;
	}
	let res: Response;
	try {
		res = await fetch(path, { method, headers, body: payload, credentials: "same-origin" });
	} catch {
		throw new ApiError(0, "The server cannot be reached.");
	}
	if (res.status === 401 && path !== "/api/login") onUnauthorized();
	const text = await res.text();
	let data: unknown = undefined;
	try {
		data = text ? JSON.parse(text) : undefined;
	} catch {
		// A proxy's error page, not ours.
	}
	if (!res.ok) {
		const body = data as { error?: string; code?: string } | undefined;
		throw new ApiError(res.status, body?.error ?? `The server answered ${res.status}.`, body?.code ?? "");
	}
	return data as T;
}

// dispositionName reads the file name out of a Content-Disposition
// header: the UTF-8 form (filename*=) when there is one, else the
// quoted or bare one. "" when the header names none.
export function dispositionName(header: string | null): string {
	if (!header) return "";
	const star = /filename\*\s*=\s*(?:UTF-8|utf-8)''([^;]+)/.exec(header);
	if (star) {
		try {
			return decodeURIComponent(star[1]!.trim());
		} catch { /* badly encoded: the plain name below */ }
	}
	const plain = /filename\s*=\s*(?:"([^"]*)"|([^;]+))/.exec(header);
	return (plain?.[1] ?? plain?.[2] ?? "").trim();
}

// fetchFile loads a download into memory, with the page's credential
// (the cookie) and the server's own words when it refuses: a plain
// link would save the error's JSON under the file's name.
export async function fetchFile(path: string): Promise<{ blob: Blob; name: string }> {
	let res: Response;
	try {
		res = await fetch(path, { credentials: "same-origin" });
	} catch {
		throw new ApiError(0, "The server cannot be reached.");
	}
	if (res.status === 401) onUnauthorized();
	if (!res.ok) {
		const body = await res.json().catch(() => undefined) as { error?: string; code?: string } | undefined;
		throw new ApiError(res.status, body?.error ?? `The server answered ${res.status}.`, body?.code ?? "");
	}
	return { blob: await res.blob(), name: dispositionName(res.headers.get("Content-Disposition")) };
}

const enc = encodeURIComponent;

export interface SyncStatus {
 conflict_count?: number;
 role: "off" | "peer" | "coordinator";
 origin: string;
 last_contact: string;
 last_sync: string;
 sent: number;
 received: number;
 deferred: number;
 running: boolean;
 offline: boolean;
 conflicts: { id: string; key: string }[] | null;
}

export interface SyncVersions {
 key: string;
 choices?: string[];
 local_text: string;
 remote_text: string;
 local: {hash: string};
 remote: {hash: string};
 proposal?: string;
}

export interface Timeline {
 dropped: number;
 events: { recorded_at: string; kind: string; chat?: string; duration_us?: number }[];
}

export const api = {
 syncStatus: () => request<SyncStatus>("GET", "/api/sync"),
 syncNow: () => request("POST", "/api/sync", {}),
 reviewSync: (id: string) => request<SyncVersions>("GET", "/api/sync/" + encodeURIComponent(id)),
 resolveSync: (id: string, choose: string, text: string) => request("POST", "/api/sync/" + encodeURIComponent(id), {choose, text}),
 timeline: () => request<Timeline>("GET", "/api/timeline"),
	// The field is called "token" from before the password was the only login.
	login: (password: string) => request<void>("POST", "/api/login", { token: password }),
	logout: () => request<void>("POST", "/api/logout"),
	info: () => request<Info>("GET", "/api/info"),
	groupChat: () => request<GroupChat>("GET", "/api/group-chat"),
	sendGroupChat: (id: string, text: string) => request<void>("POST", "/api/group-chat", { id, text }),
	// The fields given change, the others stay.
	changeGroupChat: (part: Partial<GroupSettings>) => request<GroupSettings>("PATCH", "/api/group-chat/settings", part),

	bots: async () => (await request<{ bots: Bot[] }>("GET", "/api/bots")).bots,
	createBot: (bot: Partial<Bot>) => request<Bot>("POST", "/api/bots", bot),
	patchBot: (id: string, fields: Partial<Bot>) => request<Bot>("PATCH", `/api/bots/${id}`, fields),
	deleteBot: (id: string) => request<void>("DELETE", `/api/bots/${id}`),
	duplicateBot: (id: string) => request<Bot>("POST", `/api/bots/${id}/duplicate`),
	putAvatar: (id: string, file: Blob) => request<Bot>("PUT", `/api/bots/${id}/avatar`, undefined, file, "application/octet-stream"),
	avatarURL: (bot: Bot) => `/api/bots/${bot.id}/avatar?v=${bot.avatar_version}`,

	memory: async (id: string) => (await request<{ files: MemoryFile[] }>("GET", `/api/bots/${id}/memory`)).files,
	// "if" is the version the editor loaded ("new": no such file yet);
	// the answer is 409 conflict when the file changed meanwhile.
	putMemory: (id: string, file: { name: string; content: string; if: string }) =>
		request<{ ok: boolean; version?: string }>("PUT", `/api/bots/${id}/memory`, file),
	search: async (id: string, q: string) => (await request<{ hits: SearchHit[] }>("GET", `/api/bots/${id}/search?q=${enc(q)}`)).hits,

	chats: async (bot: string) => (await request<{ chats: ChatInfo[] }>("GET", `/api/bots/${bot}/chats`)).chats,
	chat: (bot: string, chat: string) => request<ChatInfo>("GET", `/api/bots/${bot}/chats/${chat}`),
	createChat: (bot: string) => request<ChatInfo>("POST", `/api/bots/${bot}/chats`),
	// API level 4: a chat that is not kept, made on the server at once
	// (403 temporary_off, 429 temporary_limit: the error is a sentence).
	createTemporary: (bot: string) => request<ChatInfo>("POST", `/api/bots/${bot}/chats`, { temporary: true }),
	// The open temporary chats of all bots, and ending all of them: the
	// way back to one whose id a page lost (see templist.ts).
	temporaryChats: () => request<{ chats: TempChat[]; limit: number }>("GET", "/api/temporary"),
	endTemporaryChats: () => request<{ ok: boolean; ended: number }>("DELETE", "/api/temporary"),
	renameChat: (bot: string, chat: string, name: string) => request<void>("PATCH", `/api/bots/${bot}/chats/${chat}`, { name }),
	deleteMessages: (bot: string, chat: string, entries: string[]) => request<void>("POST", `/api/bots/${bot}/chats/${chat}/messages/delete`, { entries }),
	deleteChat: (bot: string, chat: string) => request<void>("DELETE", `/api/bots/${bot}/chats/${chat}`),
	setModel: (bot: string, chat: string, model: string) => request<void>("PUT", `/api/bots/${bot}/chats/${chat}/model`, { model }),
	// How much the model reasons in this chat, from the next message on.
	setThinking: (bot: string, chat: string, thinking: string) => request<void>("PUT", `/api/bots/${bot}/chats/${chat}/thinking`, { thinking }),
	restoreChat: (bot: string, chat: string) => request<void>("POST", `/api/bots/${bot}/chats/${chat}/restore`),
	// --- API level 2 (callers check info.api first) ---
	// The chat's history without opening its stream: for the entry ids
	// of messages this page watched arrive (events carry none).
	messages: (bot: string, chat: string) => request<ChatInfo & { entries: Entry[] }>("GET", `/api/bots/${bot}/chats/${chat}/messages`),
	fork: (bot: string, chat: string, entry: string) => request<Fork>("POST", `/api/bots/${bot}/chats/${chat}/fork`, { entry }),
	// The chat with all it was branched from and all branched off it (info.branch_tree).
	tree: async (bot: string, chat: string) => (await request<{ chats: TreeChat[] }>("GET", `/api/bots/${bot}/chats/${chat}/tree`)).chats,
	// Everything up to now is read.
	markRead: (bot: string, chat: string) => request<ChatInfo>("POST", `/api/bots/${bot}/chats/${chat}/read`, {}),
	exportChat: (bot: string, chat: string, tools: boolean, format: "md" | "html" = "md") => fetchFile(`/api/bots/${bot}/chats/${chat}/export?format=${format}${tools ? "&tools=1" : ""}`),
	createShare: (req: ShareRequest) => request<Share>("POST", "/api/shares", req),
	shares: async () => (await request<{ shares: Share[] }>("GET", "/api/shares")).shares ?? [],
	revokeShare: (id: string) => request<void>("DELETE", `/api/shares/${enc(id)}`),
	// --- API level 3 (callers check info.api first) ---
	schedules: (bot: string) => request<ScheduleList>("GET", `/api/bots/${bot}/schedules`),
	allSchedules: () => request<ScheduleList>("GET", "/api/schedules"),
	createSchedule: (bot: string, fields: ScheduleFields) => request<Schedule>("POST", `/api/bots/${bot}/schedules`, fields),
	putSchedule: (bot: string, id: string, fields: ScheduleFields) => request<Schedule>("PUT", `/api/bots/${bot}/schedules/${enc(id)}`, fields),
	deleteSchedule: (bot: string, id: string) => request<void>("DELETE", `/api/bots/${bot}/schedules/${enc(id)}`),
	// Answers at once, with running: true; the list says when it is over.
	runSchedule: (bot: string, id: string) => request<Schedule>("POST", `/api/bots/${bot}/schedules/${enc(id)}/run`),
	// API level 5 (callers check info.api first): the last runs of a
	// schedule, newest first.
	scheduleRuns: async (bot: string, id: string) => (await request<{ runs: ScheduleRun[] }>("GET", `/api/bots/${bot}/schedules/${enc(id)}/runs`)).runs ?? [],
	// A profile picture from a prompt: a suggestion for the prompt, a
	// preview (one picture of the day's cap each), and the preview stored.
	avatarPrompt: async (bot: string) => (await request<{ prompt: string }>("GET", `/api/bots/${bot}/avatar/prompt`)).prompt ?? "",
	generateAvatar: (bot: string, prompt: string) => request<{ preview: string; mime?: string }>("POST", `/api/bots/${bot}/avatar/generate`, { prompt }),
	avatarPreviewURL: (bot: string, preview: string) => `/api/bots/${bot}/avatar/preview/${enc(preview)}`,
	useAvatar: (bot: string, preview: string) => request<Bot>("POST", `/api/bots/${bot}/avatar/use`, { preview }),
	// --- API level 5 (callers check info.api first) ---
	// The same for a bot that is still a form: the suggestion from what
	// the form holds, and a preview that belongs to no bot. There is no
	// "use": the page loads the PNG and sends it with putAvatar once the
	// bot exists.
	draftAvatarPrompt: async (name: string, persona: string, role = "") => (await request<{ prompt: string }>("POST", "/api/avatar/prompt", { name, role, persona })).prompt ?? "",
	generateDraftAvatar: (prompt: string) => request<{ preview: string; mime?: string }>("POST", "/api/avatar/generate", { prompt }),
	draftAvatarPreviewURL: (preview: string) => `/api/avatar/preview/${enc(preview)}`,

	// --- API level 6 (callers check info.api first) ---
	// What the browser asks the person right now in this chat, as the
	// stream's browser_confirm events carry it (confirm.ts reads them),
	// and the answer: "yes" or "no". 404 confirmation_gone: answered
	// elsewhere, or expired.
	confirmations: async (bot: string, chat: string) => (await request<{ confirmations: unknown[] }>("GET", `/api/bots/${bot}/chats/${chat}/confirmations`)).confirmations ?? [],
	// Every chat's waiting questions in one request, each with bot_id
	// and chat_id. An older server answers 404: the caller asks per chat.
	allConfirmations: async () => (await request<{ confirmations: unknown[] }>("GET", "/api/confirmations")).confirmations ?? [],
	answerConfirmation: (bot: string, chat: string, id: string, answer: "yes" | "no") => request<void>("POST", `/api/bots/${bot}/chats/${chat}/confirmations/${enc(id)}`, { answer }),
	// The saved logins. A password goes in with create and change and
	// never comes back.
	vault: async () => (await request<{ entries: VaultEntry[] }>("GET", "/api/vault")).entries ?? [],
	createVaultEntry: (fields: VaultFields) => request<VaultEntry>("POST", "/api/vault", fields),
	putVaultEntry: (id: string, fields: VaultFields) => request<VaultEntry>("PUT", `/api/vault/${enc(id)}`, fields),
	deleteVaultEntry: (id: string) => request<void>("DELETE", `/api/vault/${enc(id)}`),

	commands: async (bot: string) => (await request<{ commands: Command[] }>("GET", `/api/bots/${bot}/commands`)).commands,

	models: async () => (await request<{ models: Model[] }>("GET", "/api/models")).models,
	settings: () => request<Settings>("GET", "/api/settings"),
	// Only the fields sent are changed; the answer is all of them.
	putSettings: (fields: Partial<Settings>) => request<Settings>("PUT", "/api/settings", fields),
	// chat: the temporary chat the file is for (level 4). It is then
	// kept with that chat and removed with it; an ordinary chat's file
	// is sent without it.
	upload: (file: File, chat = "") => {
		const form = new FormData();
		form.append("file", file, file.name || "pasted.png");
		return request<Upload>("POST", `/api/uploads${chat ? `?chat=${enc(chat)}` : ""}`, undefined, form);
	},
	files: (path: string) => request<{ path: string; entries: FileEntry[] }>("GET", `/api/files?path=${enc(path)}`),
	fileURL: (path: string) => `/api/files?path=${enc(path)}`,
	// A file of the home in memory, for the viewer of the files page.
	file: (path: string) => fetchFile(`/api/files?path=${enc(path)}`),
	// A picture of the home, served with its type for an <img> (level 2;
	// 415 for anything that is not a PNG, JPEG, GIF or WebP).
	inlineImageURL: (path: string) => `/api/files?path=${enc(path)}&inline=image`,

	resources: async (kind: "skills" | "prompts") => (await request<Record<string, Resource[]>>("GET", `/api/${kind}`))[kind] ?? [],
	putResource: (kind: "skills" | "prompts", name: string, content: string) => request<void>("PUT", `/api/${kind}/${enc(name)}`, { content }),
	deleteResource: (kind: "skills" | "prompts", name: string) => request<void>("DELETE", `/api/${kind}/${enc(name)}`),

	uploadURL: (id: string) => `/api/uploads/${id}`,
	eventsURL: () => `${location.protocol === "https:" ? "wss:" : "ws:"}//${location.host}/api/events`,
	streamURL: (bot: string, chat: string, since: number, epoch: string) => {
		const scheme = location.protocol === "https:" ? "wss:" : "ws:";
		return `${scheme}//${location.host}/api/bots/${bot}/chats/${chat}/stream?since=${since}&epoch=${enc(epoch)}`;
	},
};
