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
export const EDIT_MESSAGE = "Edit"; // take a message of the user into the box again (edit.ts)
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
		case "local_read":
		case "local_write":
		case "local_edit":
		case "local_list":
		case "local_search":
			return "Working on laptop files…";
		case "web_search":
			return "Searching the web…";
		case "web_fetch":
			return "Reading a page…";
		case "bash":
			return "Running a command…";
		case "browser":
			// Until the tool says what exactly ("Browser: opening …").
			return "Using the browser…";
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

// draftPhase is the status while the model still writes the arguments
// of a call to that tool, chars of them so far. Those of a report are
// thousands of characters and take minutes with a slow model, and
// nothing else is heard from it in that time. The size of a short one (a
// query, an address) is not worth saying; the count goes by the
// hundred, to be read and not to flicker.
export function draftPhase(name: string, chars: number): string {
	return chars < 300 ? toolPhase(name) : `${toolPhase(name)} ${Math.floor(chars / 100) * 100} characters`;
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

// The line over the message box while one of the user's messages is
// picked to be edited, and while it is being edited.
export const PICKING = (n: number, of: number) => `Edit your message ${n} of ${of}: ↑ and ↓ choose, Enter edits it, Esc leaves`;
export const EDITING = "Editing a sent message. Sent, it goes on in a branch; this chat stays as it is.";

// branchedFrom is the quiet line at the top of a branch; name is the
// chat it came from, "" when that chat is gone.
export function branchedFrom(name: string): string {
	return name ? `Branched from ${name}` : "Branched from a chat that no longer exists";
}

// --- the tree of a chat's branches ---

export const BRANCHES = "Branches…";
export const BRANCHES_TITLE = "Branches of this chat";
export const BRANCHES_TEXT = "Editing an earlier message, or asking it again, goes on in a branch. Each row is a chat, with the message it goes its own way with.";
export const BRANCHES_NONE = "This chat has no branches. Edit one of your earlier messages to make one: this chat stays as it is.";
export const BRANCHES_DRAFT = "There is nothing to branch from yet. Send a message first.";
export const BRANCHES_TEMP = "A temporary chat has no branches: a branch would be a chat that is kept.";
export const BRANCH_HERE = "you are here";
export const BRANCH_GONE = "A deleted chat";

// branchCount is the button at the top of a chat that has any.
export function branchCount(chats: number): string {
	return chats === 2 ? "1 branch" : `${chats - 1} branches`;
}

// ownName is a chat's name when it says something the row does not say
// anyway: the server names a chat after its first message, and a branch
// after its origin with "(branch 2)". Only a name somebody gave is left.
function ownName(c: { name: string; question: string }, first: string): string {
	const plain = (s: string) => s.replace(/ \(branch(?: \d+)?\)$/, "").replace(/…$/, "").trim();
	const name = plain(c.name);
	return name === plain(first) && c.name !== first || plain(c.question).startsWith(name) ? "" : c.name;
}

// branchRow is the second line of a row: the chat's own name, and where
// it left the chat above it. first is the name of the tree's first chat.
export function branchRow(c: { name: string; question: string; depth: number; at: number; messages: number }, first: string): string {
	const from = c.depth === 0 ? "the first chat" : c.at > 0 ? `from your message ${c.at}` : "nothing said yet";
	return [ownName(c, first), from, c.messages === 1 ? "1 message" : `${c.messages} messages`].filter(Boolean).join(" · ");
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

// The switch in a chat's head: which of the two kinds the chat is, and
// the way to the other kind.
export const KIND_SWITCH = "Kind of chat";
export const KIND_SAVED = "Saved";
export const KIND_TEMP = "Temporary";
export const KIND_SAVED_IS = "This chat is saved on the server and stays in the list";
export const KIND_SAVED_GO = "Go to the saved chats of this bot";
export const KIND_TEMP_IS = "This chat is temporary: it is not saved, and is removed when it ends";
export const KIND_TEMP_GO = "Go to the temporary chat of this bot, or start one: it is not saved";
export const TEMP_LEFT = "The temporary chat stays open until its time is up. \"Temporary\" goes back to it.";
export const TEMP_SECTION = "Temporary · not saved"; // of the side panel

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
export const TEMP_LIST_END_ALL_TITLE = "End all temporary chats?";
export const TEMP_LIST_END_ALL_TEXT = "The server removes all open temporary conversations and their files immediately. There is no undo.";
export const TEMP_LIST_CLOSE = "Close";

// botLabel is how a bot is named in one line, everywhere: the name,
// and its role after it when it has one ("Dr. Lagos · Nutritionist").
// The name comes first so that a line that is cut short keeps it.
export function botLabel(name: string | undefined, role?: string): string {
	return role ? `${name ?? ""} · ${role}` : name ?? "";
}

// ROLE_LABEL, ROLE_EXAMPLE and ROLE_HELP are the role's field in the
// bot's form.
export const ROLE_LABEL = "Role (optional)";
export const ROLE_EXAMPLE = "e.g. Nutritionist";
export const ROLE_HELP = "What the bot is to you. It is shown beside the name, and the bot is told it.";

// greeting is the first line of an empty chat.
export function greeting(name: string, role?: string): string {
	return role ? `Hi, I'm ${name}, your ${role}.` : `Hi, I'm ${name}.`;
}

// tempRowTitle is a row of that list: the bot (with its role), and the
// chat's name where the person gave it one ("Temporary chat" says nothing).
export function tempRowTitle(chat: { bot_name: string; bot_role?: string; name: string }): string {
	const bot = botLabel(chat.bot_name, chat.bot_role);
	return chat.name && chat.name !== TEMP_CHAT ? `${bot} · ${chat.name}` : bot;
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

// --- where a model is hosted ---

// Hosted is what of a model says where it runs: the server's words
// (0.5.0 on), and what an older server sends instead.
export interface Hosted { name?: string; id?: string; provider?: string; simulated?: boolean; hosted?: string; hosted_short?: string; host?: { label: string } }

// OLD_HOSTS are the two providers a server before 0.5.0 names, long
// and short. A newer server sends the words itself, so that a further
// host (a Mac in the room) needs no change here.
const OLD_HOSTS: Record<string, [string, string]> = { ollama: ["Ollama API", "Ollama"], openrouter: ["OpenRouter API", "OpenRouter"] };

function oldHosted(m: Hosted, form: 0 | 1, sim: string, alone: string): string {
	const host = OLD_HOSTS[m.provider ?? ""]?.[form] ?? m.provider ?? "";
	if (!m.simulated) return host;
	return host ? host + sim : alone;
}

// hostedAt is the line every model list shows beside the model's name:
// "Ollama API", for a simulated model both facts ("OpenRouter API,
// paced like a Mac Studio M5 Max 64GB"). "" when nothing is known.
export function hostedAt(m: Hosted): string {
	return m.hosted || oldHosted(m, 0, ", paced like a Mac Studio", "paced like a Mac Studio");
}

// hostedShort is hostedAt where room is tight: "OpenRouter",
// "OpenRouter · simulated Mac".
export function hostedShort(m: Hosted): string {
	return m.hosted_short || oldHosted(m, 1, " · simulated Mac", "simulated Mac");
}

// modelAndHost is a model as a list names it: the name first (a line
// that is cut keeps it), then where it is hosted.
export function modelAndHost(m: Hosted, short = false): string {
	const where = short ? hostedShort(m) : hostedAt(m);
	const name = m.name || m.id || "";
	return where ? `${name} · ${where}` : name;
}

// hostGroup is the heading a model stands under in a grouped list:
// its host; the simulated ones apart, since they are slow on purpose.
export function hostGroup(m: Hosted): string {
	if (m.simulated) return "Simulated Mac Studio (slow)";
	return m.host?.label || oldHosted(m, 0, "", "") || "Other";
}

// --- a model provider's refusal that is not a failure to retry ---

// The server's daily caps, when pi reports the proxy's 429 as an
// assistant error. budgetError turns that raw text (which can be
// `429: {"message":"the daily LLM budget..."}`) into one sentence;
// "" for every other error, which is shown as it is.
export const BUDGET_USED = "The daily LLM budget of this server is used up.";
export const SPENDING_LIMIT = "The daily spending limit of this server is reached: models that are billed per request answer again tomorrow.";

export function budgetError(message: string): string {
	const m = (message || "").toLowerCase();
	if (m.includes("daily llm budget")) return BUDGET_USED;
	if (m.includes("daily spending limit")) return SPENDING_LIMIT;
	return "";
}

// budgetWithReset adds the reset time the server's info names, for the
// client that shows it beside the error. Without a usable time the
// sentence stays as it is. Each cap keeps its own wording.
export function budgetWithReset(message: string, resetsAt?: string): string {
	if ((message !== BUDGET_USED && message !== SPENDING_LIMIT) || !resetsAt) return message;
	const at = new Date(resetsAt);
	if (isNaN(at.getTime())) return message;
	const clock = at.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
	if (message === BUDGET_USED) return `Today's budget is used up. It resets at ${clock}.`;
	return `${SPENDING_LIMIT} It resets at ${clock}.`;
}
