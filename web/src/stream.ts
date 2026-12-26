// One chat's live connection: the websocket, its reconnects, and the
// translation of stream records into transcript changes.

import { api, ApiError, type Attachment, type ChatInfo, type Entry, type Message } from "./api.js";
import { isEnd, isEndedError } from "./temp.js";
import { resultText, Transcript, type Item } from "./transcript.js";
// The status texts are in texts.ts: the other clients copy them.
import { CHAT_GONE, COMMAND_FAILED, COMPACTED, draftPhase, PROCESS_DIED, providerBusy, SENDING, SEND_FAILED, STOP_PENDING, SUMMARISING, TEMP_ENDED, THINKING, toolPhase, WAKING } from "./texts.js";

// A record as the server sends it; docs/API.md has the protocol.
interface Rec {
	type?: string;
	seq?: number;
	epoch?: string;
	running?: boolean;
	run_started?: string;
	model?: string;
	chat?: ChatInfo;
	entries?: Entry[];
	client_ids?: boolean; // history: the entries name the senders of the user messages
	event?: PiEvent;
	client_id?: string;
	disposition?: string;
	code?: string;
	message?: string;
	reason?: string;
}

interface PiEvent {
	type: string;
	message?: Message | string;
	client_id?: string; // on a user message: the id its sender gave it
	assistantMessageEvent?: { type: string; delta?: string; toolName?: string }; // toolName: on toolcall_start
	toolCallId?: string;
	toolName?: string;
	args?: Record<string, unknown>;
	result?: { content?: unknown; details?: unknown };
	isError?: boolean;
	aborted?: boolean;
	fatal?: boolean;
	detail?: string;
	model?: string;
	thinking?: string; // thinking_changed: the chat's new level
	chat?: string; // run_chat: where the missed run approved here is being done
	expires?: string; // expires: the new moment a temporary chat ends
	answer?: string; // browser_confirm_closed: yes, no, expired, aborted
	steering?: string[];
	followUp?: string[];
	name?: string;
	// extension UI
	id?: string;
	method?: string;
	title?: string;
	options?: string[];
	placeholder?: string;
	prefill?: string;
	statusKey?: string;
	statusText?: string;
	notifyType?: string;
	attempt?: number;
	maxAttempts?: number;
	delayMs?: number;
}

export interface Dialog {
	id: string;
	method: string; // select, confirm, input, editor
	title: string;
	message: string;
	options: string[];
	placeholder: string;
	prefill: string;
}

// What the chat view is told. All optional: the view implements what
// it shows.
export interface StreamEvents {
	changed(): void; // the transcript changed
	phase(text: string): void; // what the bot is doing right now ("" = nothing to say)
	runState(on: boolean, since?: number): void;
	connection(state: "connecting" | "open" | "reconnecting"): void;
	info(chat: ChatInfo, model: string): void;
	modelSet(model: string): void;
	thinkingSet?(level: string): void; // the chat's thinking level changed; its note is in the transcript
	renamed(name: string): void;
	restore(text: string, attachments: Attachment[]): void; // queued messages that stop took back
	dialog(d: Dialog): void;
	dialogClosed(id: string): void;
	// The questions on screen may be out of date: those that still wait
	// for an answer come again.
	dialogsStale?(): void;
	notify(text: string, kind: string): void;
	status(key: string, text: string): void;
	gone(message?: string): void; // the chat was deleted elsewhere, or cannot be opened
	// A temporary chat (API level 4): the moment it ends has moved, and
	// it has ended (message: the server's sentence, to be shown). A view
	// without ended is told gone instead.
	expires?(when: string): void;
	ended?(message: string): void;
	// The bot's browser (API level 6) asks before it sends something:
	// the question as the event carries it (confirm.ts reads it), and
	// its end, whoever answered.
	confirm?(raw: unknown): void;
	confirmClosed?(id: string, answer: string): void;
	// The missed run that was approved in this chat has begun, in a chat
	// of its own: that is where its work can be seen.
	runChat?(chat: string): void;
	settled(): void;
}

// Like webterm's reconnect delays: quick first, then patient.
const DELAYS = [0, 1000, 2000, 4000, 8000, 15000];

// RESENT_GRACE: how long the echo of a prompt that was sent again may
// take after its ack before the bubble counts as a leftover (see
// sweepResent).
const RESENT_GRACE = 1500;

export class ChatStream {
	readonly transcript = new Transcript();
	private ws: WebSocket | null = null;
	private seq = 0;
	private epoch = "";
	private attempt = 0;
	private closed = false;
	private timer = 0;
	private lastHeard = 0;
	private watchdog = 0;
	// ready: this socket's opening has arrived. Nothing is written
	// before it: a command sent into a socket that never gets that far
	// is lost without a trace.
	private ready = false;
	private outbox: string[] = []; // dialog answers given while offline
	// Prompts that an opening sent again and whose echo is still awaited.
	private resent = new Set<Item>();
	private abortWanted = false; // Stop was pressed and the run is not known to have ended
	private runStart = 0;
	private runID = ""; // the run_started of the run in flight, from an opening
	private tokens = 0;
	private drafting = { tool: "", chars: 0 }; // the tool call the model is writing
	isRunning = false;

	// temporary: the chat is known to be a temporary one (the page made
	// it, or an opening said so). Its 404 is then its end, not a chat
	// that went missing.
	constructor(private bot: string, private chat: string, private on: StreamEvents, private temporary = false) {
		this.connect();
		// A phone that wakes up should not wait for a backoff timer.
		document.addEventListener("visibilitychange", this.wake);
		window.addEventListener("online", this.wake);
		this.watchdog = window.setInterval(() => this.checkAlive(), 10000);
	}

	private wake = (): void => {
		if (document.visibilityState !== "visible" || this.closed) return;
		if (!this.ws || this.ws.readyState > WebSocket.OPEN) {
			clearTimeout(this.timer);
			this.attempt = 0;
			this.connect();
		} else {
			this.checkAlive();
		}
	};

	// The server pings every 25 s. Silence for a minute means the
	// connection is dead even if the browser has not noticed. The
	// minute counts from when the socket opened (see connect).
	private checkAlive(): void {
		if (this.ws?.readyState === WebSocket.OPEN && Date.now() - this.lastHeard > 60000) this.ws.close();
	}

	private connect(): void {
		if (this.closed) return;
		this.on.connection(this.attempt === 0 && this.seq === 0 ? "connecting" : "reconnecting");
		const ws = new WebSocket(api.streamURL(this.bot, this.chat, this.seq, this.epoch));
		this.ws = ws;
		this.ready = false;
		// A fresh socket has been heard from: without this the watchdog
		// would judge it by the silence of the one before and close it
		// before its opening arrives.
		ws.onopen = () => { this.lastHeard = Date.now(); };
		ws.onmessage = (e) => {
			// A socket that was let go of may still deliver what was on
			// its way: it must not reach a view that has moved on.
			if (this.ws !== ws || this.closed) return;
			this.lastHeard = Date.now();
			try {
				this.record(JSON.parse(e.data as string) as Rec);
			} catch (err) {
				console.error("stream record", err);
			}
		};
		ws.onclose = () => {
			if (this.ws !== ws || this.closed) return;
			const refused = !this.ready; // it never got as far as its opening
			this.ws = null;
			this.ready = false;
			this.on.connection("reconnecting");
			const delay = DELAYS[Math.min(this.attempt++, DELAYS.length - 1)]!;
			this.timer = window.setTimeout(() => this.connect(), delay);
			if (refused) void this.probe();
		};
	}

	// probe asks why the stream did not open. The browser gives a failed
	// websocket handshake no status, so a chat that is gone (deleted on
	// another device, an old address) looks like a network that is down
	// and would be retried for ever. The chat's own route tells them
	// apart: the server's 404 ends it. Anything else keeps trying (a 401
	// has already brought the login screen up, and the retry succeeds
	// after it), also the 404 of a proxy whose server is restarting: the
	// chat is there, and leaving it looked as if its history were lost.
	private async probe(): Promise<void> {
		try {
			await api.chat(this.bot, this.chat);
		} catch (err) {
			if (this.closed || !(err instanceof ApiError) || !err.gone) return;
			// A temporary chat that answers 404 has ended; the sentence
			// is the server's ("This temporary chat has ended."). The
			// code says so also of a chat this page did not know to be
			// temporary: a reload on the address of one that is over.
			if (this.temporary || isEndedError(err)) this.end(err.message);
			else {
				this.close();
				this.on.gone(CHAT_GONE);
			}
		}
	}

	// end: the temporary chat is over. Nothing reconnects: every route
	// of it answers 404 from now on.
	private end(message: string): void {
		this.close();
		if (this.on.ended) this.on.ended(message || TEMP_ENDED);
		else this.on.gone(message || TEMP_ENDED);
	}

	// shut is the "closed" notice. A temporary chat's end comes with a
	// sentence to show (deleted, expired, lost); an ordinary chat that
	// was deleted is gone; lagging says nothing here: the socket's close
	// that follows reconnects.
	private shut(r: Rec): void {
		if (isEnd(r.reason, r.message)) return this.end(r.message ?? "");
		if (r.reason !== "deleted") return;
		this.closed = true;
		this.on.gone();
	}

	close(): void {
		this.closed = true;
		clearTimeout(this.timer);
		clearInterval(this.watchdog);
		document.removeEventListener("visibilitychange", this.wake);
		window.removeEventListener("online", this.wake);
		this.ws?.close();
	}

	// write sends a message if the connection is up, and says whether it did.
	private write(msg: object): boolean {
		if (!this.ready || this.ws?.readyState !== WebSocket.OPEN) return false;
		this.ws.send(JSON.stringify(msg));
		return true;
	}

	// prompt shows the message at once and sends it. Its bubble stays
	// "sending" until the server acks it, and every opening sends the
	// bubbles in that state again (resend): the socket may have been
	// dead already when the message was written into it. The client id
	// makes that safe: the server runs an id once.
	prompt(text: string, attachments: { id: string; name: string; kind: string }[], followUp = false, clientID: string = crypto.randomUUID()): void {
		const item = this.transcript.pending(clientID) ?? this.transcript.addPending(clientID, text, attachments, followUp);
		this.write(promptOf(item));
		this.on.changed();
		if (!this.isRunning) this.on.phase(SENDING);
	}

	// resend sends the prompts again that no ack has confirmed.
	private resend(): void {
		for (const item of this.transcript.items) {
			if (item.state !== "sending" || !item.clientID) continue;
			this.resent.add(item);
			this.write(promptOf(item));
		}
	}

	// sweepResent drops the bubbles of resent prompts that turned out to
	// be leftovers. A prompt that had reached the server the first time
	// is acked again but not run again, so no echo comes to settle its
	// bubble: the message is in the history above, and the bubble would
	// show it a second time. It is a leftover when the ack is in, the
	// echo is not, and no run is in flight that could still bring it.
	// (Should an echo come after all, it adds the message as a new item.)
	private sweepResent(): void {
		if (this.isRunning) return;
		for (const item of this.resent) {
			const acked = item.state !== "sending" && item.state !== "failed";
			if (item.clientID !== undefined && !acked) continue; // still open
			this.resent.delete(item);
			if (item.clientID !== undefined && acked) this.transcript.remove(item);
		}
		this.on.changed();
	}

	// abort is Stop. While disconnected it cannot be sent, and a socket
	// that is dead without the browser knowing swallows it, so the wish
	// is kept until the run is seen to end and sent again with the next
	// opening that still reports the run.
	abort(): void {
		const sent = this.write({ type: "abort" });
		if (!this.isRunning) return; // nothing known to stop, nothing to remember
		this.abortWanted = true;
		if (!sent) this.on.phase(STOP_PENDING);
	}

	answer(id: string, answer: { value?: string; confirmed?: boolean; cancelled?: boolean }): void {
		const msg = { type: "dialog", id, ...answer };
		if (!this.write(msg)) this.outbox.push(JSON.stringify(msg)); // goes out after the next opening
	}

	private record(r: Rec): void {
		switch (r.type) {
			case "history":
			case "resumed":
				this.opening(r);
				return;
			case "ack":
				this.ack(r);
				return;
			case "error":
				this.commandFailed(r);
				return;
			case "closed":
				this.shut(r);
				return;
			case "ping":
			case "pong":
				return;
		}
		if (r.seq !== undefined && r.event) {
			this.seq = r.seq;
			this.event(r.event);
		}
	}

	private opening(r: Rec): void {
		this.attempt = 0;
		this.ready = true;
		// Where to resume from. The opening's seq is the newest event the
		// server has, and the events of a run in flight are still to
		// come with numbers up to it: taking it now would skip them if
		// the connection dropped during that replay. So with a run in
		// flight the position stays where it was (a resume) or starts
		// over (a history), and the events move it.
		if (r.running !== true) this.seq = r.seq ?? 0;
		else if (r.type === "history") this.seq = 0;
		this.epoch = r.epoch ?? "";
		if (r.type === "history") {
			// Bubbles of messages the assistant has not read survive.
			const own = this.transcript.keepOwn(r.entries ?? [], r.client_ids === true);
			this.transcript.reset(r.entries ?? []);
			this.transcript.items.push(...own);
			if (r.chat?.temporary) this.temporary = true;
			if (r.chat) this.on.info(r.chat, r.model ?? "");
		}
		// A resume with a run is still about the same one. A history is
		// not, unless it says so: Stop must not hit what another device
		// has started since.
		if (r.type === "history" && r.run_started !== this.runID) this.abortWanted = false;
		this.runID = r.run_started ?? "";
		this.setRunning(r.running === true, r.run_started ? Date.parse(r.run_started) : undefined);
		if (r.type === "history" || r.running !== true) this.on.dialogsStale?.();
		this.on.connection("open");
		this.on.changed();
		for (const text of this.outbox.splice(0)) this.ws?.send(text);
		// Stop first: it was meant for the run in flight, not for what
		// is sent after it.
		if (this.abortWanted && this.isRunning) this.write({ type: "abort" });
		this.resend();
	}

	private setRunning(on: boolean, since?: number): void {
		if (on && !this.isRunning) {
			this.runStart = since ?? Date.now();
			this.tokens = 0;
		}
		this.isRunning = on;
		if (!on) this.abortWanted = false; // the run it was meant for is over
		this.on.runState(on, this.runStart);
		if (!on) this.on.phase("");
	}

	private ack(r: Rec): void {
		const item = this.transcript.pending(r.client_id ?? "");
		if (!item) return;
		if (r.disposition === "queued") item.state = "queued";
		else if (r.disposition === "started") item.state = undefined;
		else {
			// builtin or handled: a command, no run follows. The bubble
			// stays as what the user typed.
			item.state = undefined;
			item.clientID = undefined;
			this.on.phase("");
		}
		// The echo of a resent prompt gets a moment to arrive (it and the
		// ack come in either order); then the bubble is judged.
		if (this.resent.has(item)) window.setTimeout(() => { if (!this.closed) this.sweepResent(); }, RESENT_GRACE);
		this.on.changed();
	}

	private commandFailed(r: Rec): void {
		const item = this.transcript.pending(r.client_id ?? "");
		if (item && r.code === "stopped") {
			// Stopped before delivery: back to the composer.
			this.transcript.remove(item);
			this.on.restore(item.text, item.attachments);
		} else if (item) {
			item.state = "failed";
			item.error = r.message ?? SEND_FAILED;
		} else {
			this.on.notify(r.message ?? COMMAND_FAILED, "error");
		}
		if (!this.isRunning) this.on.phase("");
		this.on.changed();
	}

	private event(ev: PiEvent): void {
		const t = this.transcript;
		switch (ev.type) {
			case "starting":
				this.on.phase(WAKING);
				return;
			case "agent_start":
				this.setRunning(true);
				this.on.phase(THINKING);
				return;
			case "message_update":
				this.update(ev);
				return;
			case "message_end":
				if (typeof ev.message === "object") {
					t.addMessage(ev.message, true, ev.client_id);
					if (t.hasBudgetError) this.on.phase("");
				}
				break;
			case "tool_execution_start":
				t.toolStart(ev.toolCallId ?? "", ev.toolName ?? "tool", ev.args ?? {});
				this.on.phase(toolPhase(ev.toolName ?? ""));
				break;
			case "tool_execution_end":
				t.toolEnd(ev.toolCallId ?? "", resultText(ev.result?.content), ev.isError === true, ev.result?.details);
				this.on.phase(THINKING);
				break;
			case "agent_settled":
				t.settle(ev.aborted === true, this.runStart ? { ms: Date.now() - this.runStart, tokens: this.tokens } : undefined);
				this.setRunning(false);
				this.sweepResent();
				this.on.settled();
				break;
			case "error":
				if (ev.fatal) {
					const why = typeof ev.message === "string" ? ev.message : PROCESS_DIED;
					t.fail(why);
					t.failTaken(why);
					this.setRunning(false);
				}
				break;
			case "queue_cleared": {
				// The event lists every client's queued messages, as pi
				// holds them (a template expanded, attachments gone). What
				// goes back to this composer is what this client wrote:
				// its own queued bubbles, with their files.
				const mine = t.dropQueued();
				if (mine.length) this.on.restore(mine.map((i) => i.text).filter(Boolean).join("\n\n"), mine.flatMap((i) => i.attachments));
				break;
			}
			default:
				this.aside(ev);
				return;
		}
		this.on.changed();
	}

	// aside handles the events that are not part of the answer: they
	// tell the view something else (the model, the name, what the bot
	// is busy with, a question of an extension).
	private aside(ev: PiEvent): void {
		switch (ev.type) {
			case "model_changed":
				this.on.modelSet(ev.model ?? "");
				return;
			case "user_shell": // someone ran a !command in the terminal
				if (typeof ev.message === "object") this.transcript.addMessage(ev.message, true);
				if (!this.isRunning) this.on.phase(""); // pi may have been started for this alone
				this.on.changed();
				return;
			case "thinking_changed":
				if (!ev.thinking) return;
				this.transcript.setThinking(ev.thinking);
				this.on.thinkingSet?.(ev.thinking);
				this.on.changed();
				return;
			case "session_info_changed":
				if (ev.name) this.on.renamed(ev.name);
				return;
			case "compaction_start":
				this.on.phase(SUMMARISING);
				return;
			case "compaction_end":
				this.transcript.note(COMPACTED, "compaction");
				this.on.phase("");
				this.on.changed();
				return;
			case "auto_retry_start":
				// The daily cap is not a transient provider failure: no
				// retry wording for it, the error itself says why.
				this.on.phase(this.transcript.hasBudgetError ? "" : providerBusy(ev.attempt ?? 1, ev.maxAttempts ?? 3, Math.round((ev.delayMs ?? 0) / 1000)));
				return;
			case "extension_ui_request":
				this.ui(ev);
				return;
			case "dialog_closed":
				this.on.dialogClosed(ev.id ?? "");
				return;
			case "run_chat":
				if (ev.chat) this.on.runChat?.(ev.chat);
				return;
			case "expires":
				if (ev.expires) this.on.expires?.(ev.expires);
				return;
			case "browser_confirm":
				this.on.confirm?.(ev);
				return;
			case "browser_confirm_closed":
				this.on.confirmClosed?.(ev.id ?? "", ev.answer ?? "");
				return;
		}
	}

	private update(ev: PiEvent): void {
		const d = ev.assistantMessageEvent;
		if (d?.type === "toolcall_start") {
			this.drafting = { tool: d.toolName ?? "", chars: 0 };
			this.on.phase(draftPhase(this.drafting.tool, 0));
		}
		if (!d?.delta) return;
		if (d.type === "text_delta") {
			this.transcript.delta("text", d.delta);
			this.tokens += d.delta.length / 4; // a rough count, for the speed line
			this.on.phase("");
		} else if (d.type === "thinking_delta") {
			this.transcript.delta("thinking", d.delta);
			this.on.phase(THINKING);
		} else if (d.type === "toolcall_delta") {
			this.drafting.chars += d.delta.length;
			this.on.phase(draftPhase(this.drafting.tool, this.drafting.chars));
			return; // the call becomes a step of the worklog once it is made
		} else {
			return;
		}
		this.on.changed();
	}

	private ui(ev: PiEvent): void {
		switch (ev.method) {
			case "select":
			case "confirm":
			case "input":
			case "editor":
				this.on.dialog({
					id: ev.id ?? "", method: ev.method, title: ev.title ?? "", message: typeof ev.message === "string" ? ev.message : "",
					options: ev.options ?? [], placeholder: ev.placeholder ?? "", prefill: ev.prefill ?? "",
				});
				break;
			case "notify":
				this.on.notify(typeof ev.message === "string" ? ev.message : "", ev.notifyType ?? "info");
				break;
			case "setStatus":
				this.on.status(ev.statusKey ?? "", ev.statusText ?? "");
				break;
		}
	}
}

// promptOf is the message that sends a pending bubble.
function promptOf(item: Item): object {
	return { type: "prompt", client_id: item.clientID, text: item.text, attachments: item.attachments.map((a) => a.id), follow_up: item.followUp === true };
}
