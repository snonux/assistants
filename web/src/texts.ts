// The words of a chat, in one place: what a bubble says while it waits,
// what the status line says while the bot works, the question asked
// when the model is switched, the lines that divide and explain. The
// web UI is the reference: the Android app and the terminal client copy
// these texts, so that the three say the same thing in the same words.
// Change a text here and change it there (and in web/test/texts_test.mjs,
// which pins them so that a rewording is never an accident).
//
// No DOM and no imports: node reads this file in the tests.

// --- a message of the user that the server has not confirmed ---

export const SENDING = "Sending…";
export const QUEUED = "Queued: read after the current step";
export const NOT_SENT = "Not sent."; // a failed bubble without the server's reason
export const RETRY = "Retry";
export const DISCARD = "Discard";

// --- actions on a message ---

export const ASK_AGAIN = "Ask again"; // send an earlier message once more, as a new one
export const EDIT_MESSAGE = "Edit"; // branch the chat at a message of the user and change it
export const COPY_MESSAGE = "Copy message";
export const COPY_ANSWER = "Copy answer";
export const COPY_CODE = "Copy code";
export const COPIED = "Copied";
export const COPY_REFUSED = "Copying is not allowed here";

// --- the status line: what the bot is doing right now ---

export const WAKING = "Waking up…"; // the assistant's process is being started
export const THINKING = "Thinking…";
export const SUMMARISING = "Summarising earlier messages…"; // a compaction runs
export const STOP_PENDING = "Stopping as soon as the connection is back…";
export const SIM_HINT = "This model is paced like a local Mac. You can leave; the answer will be here.";

// providerBusy: the provider refused or failed and pi tries again.
export function providerBusy(attempt: number, attempts: number, seconds: number): string {
	return `The provider is busy. Retry ${attempt} of ${attempts} in ${seconds} s…`;
}

// readingConversation: a simulated model says how long its prefill takes.
export function readingConversation(seconds: string | number): string {
	return `Reading the conversation, about ${seconds} s…`;
}

// toolPhase is the status while a tool of that name runs.
export function toolPhase(name: string): string {
	switch (name) {
		case "web_search":
			return "Searching the web…";
		case "web_fetch":
			return "Reading a page…";
		case "bash":
			return "Running a command…";
		case "write":
		case "edit":
			return "Writing…";
		case "read":
			return "Reading a file…";
		case "generate_image":
			return "Making a picture…";
		case "research_note":
			return "Taking a note…";
	}
	return "Working…";
}

// --- how much the model reasons (the bot's profile, /thinking, the chat's head) ---

export const THINKING_LEVELS = ["off", "minimal", "low", "medium", "high"];

// thinkingLabel names a level as the bot editor's Thinking field does.
export function thinkingLabel(level: string): string {
	return level === "off" ? "Off (fastest)" : level;
}

// thinkingNote is the quiet line in the conversation after the level
// of a chat was changed: "Thinking: high".
export function thinkingNote(level: string): string {
	return `Thinking: ${thinkingLabel(level)}`;
}

// --- lines in the conversation ---

export const COMPACTED = "Earlier messages were summarised to make room.";
export const STOPPED = "Stopped"; // under an answer the user stopped
export const NO_ANSWER = "No answer: it was interrupted. "; // followed by ASK_AGAIN
export const RECONNECTING = "Reconnecting… the answer keeps being written on the server.";
export const CHAT_DELETED = "This chat was deleted.";
export const CHAT_GONE = "This chat no longer exists.";
export const SEND_FAILED = "This message could not be sent."; // a failed bubble, when the server gave no reason
export const COMMAND_FAILED = "That did not work."; // a failed command, likewise
export const PROCESS_DIED = "The assistant stopped unexpectedly.";
export const CLEARED = "Conversation cleared"; // the notice after /clear, with UNDO
export const UNDO = "Undo";

// --- a chat branched from another (Edit, Ask again on an older message) ---

// branchedFrom is the quiet line at the top of a branch; name is the
// chat it came from, "" when that chat is gone.
export function branchedFrom(name: string): string {
	return name ? `Branched from ${name}` : "Branched from a chat that no longer exists";
}

// --- a chat a scheduled task made ---

export const SCHEDULED_TASKS = "Scheduled tasks";
export const SCHEDULED_MARK = "From a scheduled task"; // the clock in the chat list

// scheduledBy is the quiet line under the head of such a chat; title is
// the task's, "" when the task is gone.
export function scheduledBy(title: string): string {
	return title ? `From the scheduled task ${title}` : "From a scheduled task that no longer exists";
}

// --- a temporary chat (API level 4): one the server does not keep ---

export const NEW_TEMP_CHAT = "New temporary chat";
export const TEMP_CHAT = "Temporary chat";
// The line that is shown for as long as such a chat is open: the
// contract's words (docs/API.md, "Temporary chats").
export const TEMP_LINE = "Not saved on this server. Still sent to the model provider.";
export const TEMP_END_NOW = "End now";
export const TEMP_END_TITLE = "End this temporary chat?";
export const TEMP_END_TEXT = "The conversation and its files are removed from the server at once. There is no undo. Export it as Markdown first to keep it.";
export const TEMP_ENDED = "This temporary chat has ended."; // where the server's own sentence is missing
export const TEMP_BACK = "Back to chats";
// The entry while the server says it makes none and gives no sentence
// of its own (`temporary_reason`).
export const TEMP_OFF = "This server makes no temporary chats right now.";

// The list of the open temporary chats: shown when a create is refused
// because too many are open, and from the chat menu while any exist.
export const TEMP_LIST = "Temporary chats…";
export const TEMP_LIST_TITLE = "Temporary chats";
export const TEMP_LIST_TEXT = "Open on this server, for all bots and devices. Ending one removes it at once; there is no undo.";
export const TEMP_LIST_EMPTY = "No temporary chats are open.";
export const TEMP_LIST_OPEN = "Open";
export const TEMP_LIST_END = "End";
export const TEMP_LIST_END_ALL = "End all";
export const TEMP_LIST_CLOSE = "Close";

// tempRowTitle is a row of that list: the bot, and the chat's name
// where the person gave it one ("Temporary chat" says nothing).
export function tempRowTitle(chat: { bot_name: string; name: string }): string {
	return chat.name && chat.name !== TEMP_CHAT ? `${chat.bot_name} · ${chat.name}` : chat.bot_name;
}

// tempRowEnds is when a row's chat ends. While the bot answers it does
// not end, so that is said instead.
export function tempRowEnds(chat: { expires: string; running: boolean }, now: number): string {
	if (chat.running) return "answering";
	const left = Date.parse(chat.expires) - now;
	if (Number.isNaN(left)) return "";
	if (left <= 0) return "ending";
	const mins = Math.ceil(left / 60000);
	if (mins <= 1) return "ends in less than a minute";
	return mins <= 90 ? `ends in ${mins} min` : `ends in ${Math.round(mins / 60)} h`;
}

// tempEndedAll says how many were ended.
export function tempEndedAll(n: number): string {
	return n === 1 ? "Ended 1 temporary chat." : `Ended ${n} temporary chats.`;
}

// tempExpires says when a temporary chat ends unless something is said
// in it: expires is the server's moment, now the clock's. The minutes
// are rounded up, so a fresh chat with an hour to live says "60 min".
export function tempExpires(expires: string, now: number): string {
	const left = Date.parse(expires) - now;
	if (Number.isNaN(left)) return "";
	if (left <= 0) return "Ending…";
	const mins = Math.ceil(left / 60000);
	if (mins <= 1) return "Ends in less than a minute without activity";
	return `Ends after ${mins < 120 ? `${mins} min` : `${Math.round(mins / 60)} h`} without activity`;
}

// --- the chat's menu ---

export const EXPORT_MD = "Export as Markdown";
export const EXPORT_MD_TOOLS = "Export as Markdown with tool details";
export const PRINT_CHAT = "Print / save as PDF";

// --- the question when another model is picked in a chat with messages ---

export interface Choice {
	id: string;
	label: string;
	hint: string;
}

export function switchTitle(model: string): string {
	return `Switch to ${model}?`;
}

// switchChoices: the two answers. Their ids are what the code acts on.
export function switchChoices(model: string): Choice[] {
	return [
		{ id: "continue", label: "Continue this conversation", hint: `${model} takes over and reads everything said so far.` },
		{ id: "fresh", label: "Start fresh", hint: `${model} starts with an empty context in a new chat. The messages so far stay on screen.` },
	];
}

// earlierConversation is the divider under what stays on screen after
// "Start fresh"; model is the one that had answered until then.
export function earlierConversation(model: string): string {
	return `Earlier conversation with ${model}, not in the context`;
}
