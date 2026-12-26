// The composer: text, attachments, slash-command suggestions. It is
// never disabled: what is typed while the bot answers is queued.

import { api, ApiError, type Attachment, type Command, type Model, type Upload } from "./api.js";
import { add, clear, h, icon, iconButton, toast } from "./dom.js";
import { canDictate, Dictation, joinDictated } from "./dictate.js";
import { ModalBinding } from "./modalbind.js";
import { THINKING_LEVELS, thinkingLabel } from "./texts.js";
import { matching, usage, type Server } from "./commands.js";

export interface Pending {
	file: File;
	upload?: Upload;
	attachment?: Attachment; // a message's file, already on the server
	error?: string;
	final?: boolean; // the error is one a second try cannot mend (too large)
	preview?: string; // object URL of an image
}

// uploaded is a file as the tray holds it, for one that is on the server.
function uploaded(a: Attachment): Pending {
	return {
		file: new File([], a.name),
		attachment: a,
		upload: { id: a.id, name: a.name, kind: a.kind, mime: "", size: 0 },
		preview: a.kind === "image" ? api.uploadURL(a.id) : undefined,
	};
}

export interface ComposerHost {
	send(text: string, attachments: Upload[], followUp: boolean): void;
	stop(): void;
	// localCommand: a command the page runs itself and the bot never
	// sees (/new, /tasks, /theme: commands.ts). true: it was one, and
	// it is done.
	localCommand?(text: string): boolean;
	// server: what the page's commands depend on; one it cannot serve
	// is listed with the reason.
	server?(): Server;
	model(): Model | undefined; // the model that will answer
	visionModel(): Model | undefined; // one to switch to for images
	switchModel(id: string): void;
	commands(): Command[];
	models(): Model[];
	// draftKey: where the text that is not sent yet is kept across a
	// reload (localStorage); null: nowhere, as for a temporary chat.
	draftKey(): string | null;
	// uploadChat: the temporary chat the files are for ("" for any
	// other chat): they are uploaded with ?chat= and kept with it.
	uploadChat?(): string;
	// uploadFailed is told every failed upload after its chip has the
	// reason: a 404 for a temporary chat is that chat's end.
	uploadFailed?(err: Error): void;
	// pickMessage: ArrowUp in the empty box marks the user's last
	// message in the conversation, to choose one to edit (edit.ts).
	// false: there is none, and the key stays the box's.
	pickMessage?(): boolean;
	// editKey: a key while a message is being picked; true: it was
	// one of the picking.
	editKey?(name: string): boolean;
	// endEdit is Esc and the bar's button; false: nothing to end.
	endEdit?(): boolean;
	// sendEdit sends the changed message. The box is not emptied: where
	// that fails, nothing that was written is lost.
	sendEdit?(text: string, attachments: Upload[]): void;
}

export interface Suggestion {
	insert: string;
	label: string;
	hint: string;
	off?: boolean; // the server cannot serve it: the hint says why
}

// suggestions is the list under the message box for what was typed
// after the slash: the bot's commands that match (those that remember
// first, as before), then the page's own (commands.ts), all of them,
// one the server cannot serve with the reason in place of its line.
// Names that start with the word come before those that only hold it.
// One of the page's is completed without a space after it: what may
// follow is optional, so Enter on the full name runs it.
export function suggestions(word: string, bot: Command[], server: Server): Suggestion[] {
	const q = word.toLowerCase();
	const rank = (c: Command) => (["remember", "memory"].includes(c.name) ? 0 : 1);
	const theirs = bot.filter((c) => c.name.toLowerCase().includes(q)).sort((a, b) => rank(a) - rank(b))
		.map((c) => ({ name: c.name, s: { insert: `/${c.name} `, label: `/${c.name}${c.argument_hint ? ` ${c.argument_hint}` : ""}`, hint: c.description ?? "" } as Suggestion }));
	const ours = matching(q, server).map(({ spec, off }) => ({ name: spec.name, s: { insert: `/${spec.name}`, label: usage(spec), hint: off || spec.does, off: !!off } as Suggestion }));
	const all = q ? [...theirs, ...ours] : [...ours, ...theirs];
	// The name itself first: Enter on a full name runs that command.
	const order = (name: string) => (name.toLowerCase() === q ? 0 : name.toLowerCase().startsWith(q) ? 1 : 2);
	return all.sort((a, b) => order(a.name) - order(b.name)).map((x) => x.s);
}

const MAX_BYTES = 25 << 20;
const touch = matchMedia("(pointer: coarse)").matches;

// Sending an edit opens a branch and destroys the original composer.
// Keep returned files with that draft in this tab, by server reference only.
const draftFiles = new Map<string, Attachment[]>();

export class Composer {
	readonly el: HTMLElement;
	private text: HTMLTextAreaElement;
	private tray = h("div", { class: "tray" });
	private suggest = h("div", { class: "suggest hidden", role: "listbox" });
	private sendButton: HTMLButtonElement;
	private stopButton: HTMLButtonElement;
	private files: Pending[] = [];
	// The line over the box while a message is picked or edited, and
	// what the box held before the edit (null: no edit).
	private barText = h("span", { class: "grow" });
	private bar = h("div", { class: "edit-bar hidden", role: "status" }, icon("edit"), this.barText,
		h("button", { class: "link edit-cancel", type: "button", onclick: () => { this.host.endEdit?.(); this.focus(); } }, "Cancel"));
	private aside: { text: string; files: Pending[]; edited: string } | null = null;
	private active = 0;
	private matches: Suggestion[] = [];
	private modal: ModalBinding; // Vi or Helix keys, if chosen
	// Dictation, where the browser can do it; the button is not drawn elsewhere.
	private dictation: Dictation | null = null;

	constructor(private host: ComposerHost) {
		this.text = h("textarea", { rows: 1, placeholder: "Message", "aria-label": "Message", enterkeyhint: touch ? "enter" : "send" });
		this.loadDraft(host.draftKey());
		this.modal = new ModalBinding(this.text);
		this.text.addEventListener("input", () => this.changed());
		this.text.addEventListener("keydown", (e) => this.key(e));
		this.text.addEventListener("paste", (e) => this.paste(e));
		const picker = h("input", { type: "file", multiple: true, class: "hidden" });
		picker.addEventListener("change", () => { this.addFiles([...(picker.files ?? [])]); picker.value = ""; });
		const camera = h("input", { type: "file", accept: "image/*", capture: "environment", class: "hidden" });
		camera.addEventListener("change", () => { this.addFiles([...(camera.files ?? [])]); camera.value = ""; });
		this.sendButton = iconButton("send", "Send", () => this.submit(false), "send");
		this.stopButton = iconButton("stop", "Stop", () => host.stop(), "stop hidden");
		const buttons = h("div", { class: "buttons" },
			iconButton("clip", "Attach files", () => picker.click()),
			touch ? iconButton("camera", "Take a photo", () => camera.click()) : null,
			this.mic(),
			this.modal.indicator, h("span", { class: "grow" }), this.stopButton, this.sendButton);
		this.el = h("div", { class: "composer" }, this.suggest,
			h("div", { class: "composer-box" }, this.bar, this.tray, this.text, buttons), picker, camera);
		this.camera = () => camera.click();
		queueMicrotask(() => this.grow());
	}

	camera: () => void;

	// focus puts the cursor in the box. Not on a touch screen, where it
	// would raise the keyboard over the conversation, unless the user
	// asked for it (always).
	focus(always = false): void {
		if (always || !touch) this.text.focus();
	}

	// destroy: the view is going away; a microphone must not stay open.
	// An edit that is left with changes becomes the chat's draft, unless
	// one waited there: words that were typed are not thrown away.
	destroy(): void {
		this.dictation?.cancel();
		const key = this.host.draftKey();
		if (!key) return;
		this.keepFiles(key);
		if (this.aside && this.aside.text === "" && this.text.value !== this.aside.edited) localStorage.setItem(key, this.text.value);
	}

	private keepFiles(key: string): void {
		const returned = (this.aside?.files ?? this.files).flatMap((f) => f.attachment ?? []);
		if (returned.length) draftFiles.set(key, returned);
	}

	private loadDraft(key: string | null): void {
		this.text.value = key ? localStorage.getItem(key) ?? "" : "";
		this.files = key ? (draftFiles.get(key) ?? []).map(uploaded) : [];
		if (key) draftFiles.delete(key); // the tray now owns them, including removal and send
		this.drawTray();
	}

	// Back and Start fresh reuse the composer. Only the old draft can
	// keep its files, and a temporary chat has no draft to keep them in.
	switchDraft(previous: string | null): void {
		const key = this.host.draftKey();
		if (key === previous) return;
		if (previous) this.keepFiles(previous);
		this.releaseMessage();
		this.loadDraft(key);
		this.modal.reset();
		this.grow();
		this.updateSuggest();
	}

	// mic makes the dictation button, or nothing where the browser has
	// no speech recognition. What is said is added to the end of the
	// text, phrase by phrase, and can be edited before it is sent.
	private mic(): HTMLButtonElement | null {
		if (!canDictate()) return null;
		const button = iconButton("mic", "Dictate", () => this.dictation?.toggle(), "mic");
		button.setAttribute("aria-pressed", "false");
		button.title = "Dictate (the browser's speech recognition)";
		this.dictation = new Dictation({
			said: (phrase) => {
				this.text.value = joinDictated(this.text.value, phrase);
				this.changed();
				this.text.scrollTop = this.text.scrollHeight;
			},
			listening: (on) => {
				button.classList.toggle("on", on);
				button.setAttribute("aria-pressed", String(on));
				button.setAttribute("aria-label", on ? "Stop dictating" : "Dictate");
			},
			failed: (message) => toast(message),
		});
		return button;
	}

	setRunning(on: boolean): void {
		this.stopButton.classList.toggle("hidden", !on);
	}

	// typed is what the box holds.
	typed(): string {
		return this.text.value;
	}

	// set replaces the text with a command line, ready to be completed.
	set(text: string): void {
		this.text.value = text;
		this.changed();
		this.text.focus();
		this.text.setSelectionRange(text.length, text.length);
	}

	// insert puts text in the composer (a starter chip).
	insert(text: string): void {
		this.text.value = this.text.value ? `${this.text.value}\n\n${text}` : text;
		this.changed();
		this.text.focus();
		this.text.setSelectionRange(this.text.value.length, this.text.value.length);
	}

	// restore puts a message back that did not go out: its text, and its
	// files, which are on the server already. During an edit the draft
	// waits aside, so Stop must return queued messages there too.
	restore(text: string, attachments: Attachment[]): void {
		const files = attachments.map(uploaded);
		if (this.aside) {
			this.aside.files.push(...files);
			if (text) {
				this.aside.text = this.aside.text ? `${this.aside.text}\n\n${text}` : text;
				this.saveDraft(this.aside.text);
			}
			return;
		}
		this.files.push(...files);
		this.drawTray();
		if (text) this.insert(text);
	}

	// setBar writes the line over the box; "" takes it away.
	setBar(line: string): void {
		this.barText.textContent = line;
		this.bar.classList.toggle("hidden", line === "");
	}

	// giveBack ends an edit: the box holds again what it held before.
	giveBack(): void {
		const was = this.aside;
		if (!was) return;
		this.aside = null;
		this.files = was.files;
		this.text.value = was.text;
		this.drawTray();
		this.changed();
	}

	// fill puts a message that was sent before into the box (Edit): its
	// text, and its files as they are on the server, so nothing is
	// uploaded again. What the box held is put aside (giveBack). The
	// cursor goes to the end.
	fill(text: string, attachments: Attachment[]): void {
		this.aside = { text: this.text.value, files: this.files, edited: text };
		this.files = attachments.map(uploaded);
		this.text.value = text;
		this.drawTray();
		this.changed();
		this.text.focus();
		this.text.setSelectionRange(text.length, text.length);
	}

	private changed(): void {
		this.grow();
		if (!this.aside) this.saveDraft(this.text.value); // an edit is no draft
		this.updateSuggest();
	}

	private saveDraft(text: string): void {
		const key = this.host.draftKey();
		if (key) localStorage.setItem(key, text);
	}

	private grow(): void {
		this.text.style.height = "auto";
		this.text.style.height = `${Math.min(this.text.scrollHeight, innerHeight * 0.4)}px`;
	}

	private key(e: KeyboardEvent): void {
		if (!e.isComposing && this.host.editKey?.(e.key)) {
			e.preventDefault();
			return;
		}
		if (!this.suggest.classList.contains("hidden")) {
			if (e.key === "ArrowDown" || e.key === "ArrowUp") {
				this.active = (this.active + (e.key === "ArrowDown" ? 1 : -1) + this.matches.length) % this.matches.length;
				this.drawSuggest();
				e.preventDefault();
				return;
			}
			if (e.key === "Tab" || (e.key === "Enter" && !e.shiftKey && this.matches[this.active]?.insert !== this.text.value)) {
				this.complete(this.matches[this.active]!);
				e.preventDefault();
				return;
			}
			if (e.key === "Escape") {
				this.suggest.classList.add("hidden");
				e.preventDefault();
				return;
			}
		}
		// The popup's keys came first. Now the modal layer (Vi, Helix)
		// may take the key: Esc that leaves insert mode must not also
		// stop the run.
		// Up in an empty box marks the last message to pick one to edit,
		// where keys type (standard keys, or the insert mode of Vi and
		// Helix): in a command mode Up and k move, as they always do.
		if (e.key === "ArrowUp" && !e.shiftKey && !e.ctrlKey && !e.altKey && !e.metaKey && !e.isComposing && !this.modal.commandMode
			&& this.text.value === "" && this.files.length === 0 && !this.aside && this.host.pickMessage?.()) {
			e.preventDefault();
			return;
		}
		if (this.modal.key(e)) return;
		// Enter sends with a keyboard; on a touch keyboard it is a new
		// line and the button sends. Alt+Enter: after the run finishes.
		// In a modal normal mode Enter always sends: there it could
		// only overwrite the character under the cursor.
		const command = this.modal.commandMode;
		if (e.key === "Enter" && !e.isComposing && (command || (!e.shiftKey && !touch))) {
			e.preventDefault();
			this.submit(e.altKey);
		} else if (e.key === "Escape") {
			// The edit first: it is what is in front.
			if (!this.host.endEdit?.()) this.host.stop();
		}
	}

	private submit(followUp: boolean): void {
		const text = this.text.value.trim();
		if (this.files.some((f) => !f.upload && !f.error)) {
			toast("Still uploading…");
			return;
		}
		const uploads = this.files.filter((f) => f.upload).map((f) => f.upload!);
		if (!text && !uploads.length) return;
		if (!uploads.length && text.startsWith("/")) {
			// The box is emptied first: a command may fill it again (/help).
			const kept = this.text.value;
			this.reset();
			if (this.host.localCommand?.(text)) return;
			this.text.value = kept;
		}
		if (this.aside) return this.host.sendEdit?.(text, uploads);
		this.host.send(text, uploads, followUp);
		this.reset();
	}

	private reset(): void {
		this.releaseMessage();
		this.text.value = "";
		this.files = [];
		this.drawTray();
		this.changed();
		this.modal.reset();
	}

	private releaseMessage(): void {
		this.dictation?.cancel();
		// Only what this page made: a file put back by Edit is shown from the server.
		for (const f of this.files) if (f.preview?.startsWith("blob:")) URL.revokeObjectURL(f.preview);
	}

	// --- attachments ---

	private paste(e: ClipboardEvent): void {
		const files = [...(e.clipboardData?.files ?? [])];
		if (files.length) {
			e.preventDefault();
			this.addFiles(files);
			return;
		}
		// A very long paste is better as a file: the bot reads it with
		// its tools and the chat stays readable.
		const text = e.clipboardData?.getData("text/plain") ?? "";
		if (text.length > 20000) {
			e.preventDefault();
			this.addFiles([new File([text], "pasted.txt", { type: "text/plain" })]);
			toast("The long text was attached as pasted.txt");
		}
	}

	addFiles(files: File[]): void {
		for (const file of files) {
			const p: Pending = { file };
			if (file.type.startsWith("image/")) p.preview = URL.createObjectURL(file);
			this.files.push(p);
			if (file.size > MAX_BYTES) {
				p.error = "Larger than 25 MB";
				p.final = true;
				continue;
			}
			this.upload(p);
		}
		this.drawTray();
	}

	// upload sends one file; called again for a retry. The chip may
	// have been removed meanwhile: its result is then drawn nowhere.
	// The reason of a refusal is the server's sentence. A second try
	// cannot mend "too large" (413: the file, or a temporary chat that
	// has no room left) or "this temporary chat has ended" (404).
	private upload(p: Pending): void {
		p.error = undefined;
		// Back can replace the temporary tray while a photo is shrinking.
		const stillHere = () => this.files.includes(p) || this.aside?.files.includes(p);
		shrink(p.file).then((f) => stillHere() ? api.upload(f, this.host.uploadChat?.() ?? "") : undefined).then(
			(up) => { if (up && stillHere()) { p.upload = up; this.drawTray(); } },
			(err: Error) => {
				if (!stillHere()) return;
				p.error = err.message;
				p.final = err instanceof ApiError && (err.status === 413 || err.status === 404);
				this.drawTray();
				this.host.uploadFailed?.(err);
			});
	}

	private drawTray(): void {
		clear(this.tray);
		for (const p of this.files) {
			const chip = h("span", { class: `file-chip ${p.error ? "bad" : ""}`, title: p.error ?? p.file.name });
			add(chip, p.preview ? h("img", { src: p.preview, alt: "" }) : icon("file"),
				h("span", {}, p.error ? `${p.file.name}: ${p.error}` : p.file.name),
				!p.upload && !p.error ? h("span", { class: "spinner" }) : null);
			if (p.upload?.extracted === false) add(chip, h("span", { class: "muted" }, "(no text found)"));
			// A failed upload (the connection, the server) can be tried
			// again in place; a file that is too large cannot.
			if (p.error && !p.final) {
				chip.appendChild(h("button", { class: "link retry-upload", type: "button", "aria-label": `Retry ${p.file.name}`, onclick: () => {
					this.upload(p);
					this.drawTray();
				} }, "Retry"));
			}
			chip.appendChild(h("button", { type: "button", "aria-label": `Remove ${p.file.name}`, onclick: () => {
				this.files = this.files.filter((x) => x !== p);
				this.drawTray();
			} }, "✕"));
			this.tray.appendChild(chip);
		}
		this.visionWarning();
	}

	// An image for a model that cannot see: say so before it is sent,
	// and offer the way out.
	private visionWarning(): void {
		const model = this.host.model();
		if (!this.files.some((f) => f.preview) || !model || model.vision) return;
		const other = this.host.visionModel();
		const chip = h("span", { class: "file-chip warn" }, `${model.name} cannot see images.`);
		if (other) chip.appendChild(h("button", { class: "link", type: "button", onclick: () => this.host.switchModel(other.id) }, `Use ${other.name}`));
		this.tray.appendChild(chip);
	}

	refresh(): void {
		this.drawTray();
	}

	// --- slash commands ---

	private updateSuggest(): void {
		const value = this.text.value;
		this.matches = [];
		const model = /^\/model\s+(\S*)$/.exec(value);
		const thinking = /^\/(thinking|effort)\s+(\S*)$/i.exec(value);
		if (model) {
			const q = model[1]!.toLowerCase();
			this.matches = this.host.models().filter((m) => m.available && (m.id.toLowerCase().includes(q) || m.name.toLowerCase().includes(q)))
				.map((m) => ({ insert: `/model ${m.id}`, label: m.name, hint: m.id }));
		} else if (thinking) {
			// The levels after /thinking (or /effort), like the ids after /model.
			const q = thinking[2]!.toLowerCase();
			this.matches = THINKING_LEVELS.filter((l) => l.startsWith(q))
				.map((l) => ({ insert: `/${thinking[1]} ${l}`, label: l, hint: l === "off" ? thinkingLabel(l) : "" }));
		} else if (/^\/[\w:-]*$/.test(value)) {
			this.matches = suggestions(value.slice(1), this.host.commands(), this.host.server?.() ?? { api: 1, shares: false, temporaryOff: "" });
		}
		this.active = 0;
		this.drawSuggest();
	}

	private drawSuggest(): void {
		clear(this.suggest);
		this.suggest.classList.toggle("hidden", this.matches.length === 0);
		this.matches.forEach((m, n) => {
			const b = h("button", { type: "button", role: "option", class: `${n === this.active ? "active" : ""} ${m.off ? "off" : ""}`.trim(), onclick: () => this.complete(m) },
				h("b", {}, m.label), h("span", {}, m.hint));
			this.suggest.appendChild(b);
			if (n === this.active) b.scrollIntoView({ block: "nearest" });
		});
	}

	private complete(m: { insert: string }): void {
		this.text.value = m.insert;
		this.suggest.classList.add("hidden");
		this.grow();
		this.text.focus();
	}
}

// shrink scales a large photo down before upload. pi resizes images to
// 2000 px anyway; sending 12 megapixels over a phone connection first
// only costs time and data.
async function shrink(file: File): Promise<File> {
	if (!/^image\/(jpeg|png|webp)$/.test(file.type) || file.size < 600_000) return file;
	try {
		const bitmap = await createImageBitmap(file);
		const scale = Math.min(1, 2000 / Math.max(bitmap.width, bitmap.height));
		if (scale === 1 && file.size < 3_000_000) return file;
		const canvas = document.createElement("canvas");
		canvas.width = Math.round(bitmap.width * scale);
		canvas.height = Math.round(bitmap.height * scale);
		canvas.getContext("2d")!.drawImage(bitmap, 0, 0, canvas.width, canvas.height);
		const blob = await new Promise<Blob | null>((ok) => canvas.toBlob(ok, "image/jpeg", 0.85));
		if (!blob || blob.size >= file.size) return file;
		return new File([blob], file.name.replace(/\.\w+$/, "") + ".jpg", { type: "image/jpeg" });
	} catch {
		return file; // not decodable here: the server decides
	}
}
