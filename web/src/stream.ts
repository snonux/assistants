// One chat's live connection: the websocket, its reconnects, and the
// translation of stream records into transcript changes.

import { api, type ChatInfo, type Entry, type Message } from "./api.js";
import { resultText, Transcript } from "./transcript.js";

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
	assistantMessageEvent?: { type: string; delta?: string };
	toolCallId?: string;
	toolName?: string;
	args?: Record<string, unknown>;
	result?: { content?: unknown };
	isError?: boolean;
	aborted?: boolean;
	fatal?: boolean;
	detail?: string;
	model?: string;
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
	renamed(name: string): void;
	restore(text: string): void; // queued text that stop took back
	dialog(d: Dialog): void;
	dialogClosed(id: string): void;
	notify(text: string, kind: string): void;
	status(key: string, text: string): void;
	gone(): void; // the chat was deleted elsewhere
	settled(): void;
}

// Like webterm's reconnect delays: quick first, then patient.
const DELAYS = [0, 1000, 2000, 4000, 8000, 15000];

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
	private outbox: string[] = []; // messages typed while offline
	private runStart = 0;
	private tokens = 0;
	isRunning = false;

	constructor(private bot: string, private chat: string, private on: StreamEvents) {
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
	// connection is dead even if the browser has not noticed.
	private checkAlive(): void {
		if (this.ws?.readyState === WebSocket.OPEN && Date.now() - this.lastHeard > 60000) this.ws.close();
	}

	private connect(): void {
		if (this.closed) return;
		this.on.connection(this.attempt === 0 && this.seq === 0 ? "connecting" : "reconnecting");
		const ws = new WebSocket(api.streamURL(this.bot, this.chat, this.seq, this.epoch));
		this.ws = ws;
		ws.onmessage = (e) => {
			this.lastHeard = Date.now();
			try {
				this.record(JSON.parse(e.data as string) as Rec);
			} catch (err) {
				console.error("stream record", err);
			}
		};
		ws.onclose = () => {
			if (this.ws !== ws || this.closed) return;
			this.ws = null;
			this.on.connection("reconnecting");
			const delay = DELAYS[Math.min(this.attempt++, DELAYS.length - 1)]!;
			this.timer = window.setTimeout(() => this.connect(), delay);
		};
	}

	close(): void {
		this.closed = true;
		clearTimeout(this.timer);
		clearInterval(this.watchdog);
		document.removeEventListener("visibilitychange", this.wake);
		window.removeEventListener("online", this.wake);
		this.ws?.close();
	}

	private sendRaw(msg: object): void {
		const text = JSON.stringify(msg);
		if (this.ws?.readyState === WebSocket.OPEN) this.ws.send(text);
		else this.outbox.push(text); // goes out after the next opening
	}

	// prompt shows the message at once and sends it. The client id makes
	// a resend after a lost connection safe.
	prompt(text: string, attachments: { id: string; name: string; kind: string }[], followUp = false, clientID: string = crypto.randomUUID()): void {
		if (!this.transcript.pending(clientID)) this.transcript.addPending(clientID, text, attachments);
		this.sendRaw({ type: "prompt", client_id: clientID, text, attachments: attachments.map((a) => a.id), follow_up: followUp });
		this.on.changed();
		if (!this.isRunning) this.on.phase("Sending…");
	}

	abort(): void {
		if (this.ws?.readyState === WebSocket.OPEN) this.ws.send(JSON.stringify({ type: "abort" }));
	}

	answer(id: string, answer: { value?: string; confirmed?: boolean; cancelled?: boolean }): void {
		this.sendRaw({ type: "dialog", id, ...answer });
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
				if (r.reason === "deleted") {
					this.closed = true;
					this.on.gone();
				}
				return; // lagging: the close that follows reconnects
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
		this.seq = r.seq ?? 0;
		this.epoch = r.epoch ?? "";
		if (r.type === "history") {
			// Bubbles the server never confirmed survive the reload.
			const unsent = this.transcript.items.filter((i) => i.state === "sending" || i.state === "failed");
			this.transcript.reset(r.entries ?? []);
			this.transcript.items.push(...unsent);
			if (r.chat) this.on.info(r.chat, r.model ?? "");
		}
		this.setRunning(r.running === true, r.run_started ? Date.parse(r.run_started) : undefined);
		this.on.connection("open");
		this.on.changed();
		for (const text of this.outbox.splice(0)) this.ws?.send(text);
	}

	private setRunning(on: boolean, since?: number): void {
		if (on && !this.isRunning) {
			this.runStart = since ?? Date.now();
			this.tokens = 0;
		}
		this.isRunning = on;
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
		this.on.changed();
	}

	private commandFailed(r: Rec): void {
		const item = this.transcript.pending(r.client_id ?? "");
		if (item && r.code === "stopped") {
			// Stopped before delivery: back to the composer.
			this.transcript.items = this.transcript.items.filter((i) => i !== item);
			this.on.restore(item.text);
		} else if (item) {
			item.state = "failed";
			item.error = r.message ?? "This message could not be sent.";
		} else {
			this.on.notify(r.message ?? "That did not work.", "error");
		}
		if (!this.isRunning) this.on.phase("");
		this.on.changed();
	}

	private event(ev: PiEvent): void {
		const t = this.transcript;
		switch (ev.type) {
			case "starting":
				this.on.phase("Waking up…");
				return;
			case "agent_start":
				this.setRunning(true);
				this.on.phase("Thinking…");
				return;
			case "message_update":
				this.update(ev);
				return;
			case "message_end":
				if (typeof ev.message === "object") t.addMessage(ev.message, true, ev.client_id);
				break;
			case "tool_execution_start":
				t.toolStart(ev.toolCallId ?? "", ev.toolName ?? "tool", ev.args ?? {});
				this.on.phase(toolPhase(ev.toolName ?? ""));
				break;
			case "tool_execution_end":
				t.toolEnd(ev.toolCallId ?? "", resultText(ev.result?.content), ev.isError === true);
				this.on.phase("Thinking…");
				break;
			case "agent_settled":
				t.settle(ev.aborted === true, this.runStart ? { ms: Date.now() - this.runStart, tokens: this.tokens } : undefined);
				this.setRunning(false);
				this.on.settled();
				break;
			case "error":
				if (ev.fatal) {
					t.fail(typeof ev.message === "string" ? ev.message : "The assistant stopped unexpectedly.");
					this.setRunning(false);
				}
				break;
			case "queue_cleared": {
				t.dropQueued();
				const texts = [...(ev.steering ?? []), ...(ev.followUp ?? [])];
				if (texts.length) this.on.restore(texts.join("\n\n"));
				break;
			}
			case "model_changed":
				this.on.modelSet(ev.model ?? "");
				return;
			case "session_info_changed":
				if (ev.name) this.on.renamed(ev.name);
				return;
			case "compaction_start":
				this.on.phase("Summarising earlier messages…");
				return;
			case "compaction_end":
				t.note("Earlier messages were summarised to make room.", "compaction");
				this.on.phase("");
				break;
			case "auto_retry_start":
				this.on.phase(`The provider is busy. Retry ${ev.attempt ?? 1} of ${ev.maxAttempts ?? 3} in ${Math.round((ev.delayMs ?? 0) / 1000)} s…`);
				return;
			case "extension_ui_request":
				this.ui(ev);
				return;
			case "dialog_closed":
				this.on.dialogClosed(ev.id ?? "");
				return;
			default:
				return;
		}
		this.on.changed();
	}

	private update(ev: PiEvent): void {
		const d = ev.assistantMessageEvent;
		if (!d?.delta) return;
		if (d.type === "text_delta") {
			this.transcript.delta("text", d.delta);
			this.tokens += d.delta.length / 4; // a rough count, for the speed line
			this.on.phase("");
		} else if (d.type === "thinking_delta") {
			this.transcript.delta("thinking", d.delta);
			this.on.phase("Thinking…");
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

function toolPhase(name: string): string {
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
	}
	return "Working…";
}
