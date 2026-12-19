// Reading answers aloud with the browser's speech synthesis: the
// button on an answer, and, when the user asked for it, the answer in
// flight, sentence by sentence as it is written. What is said is
// speech.ts's; this file is the queue and the choices.
//
// The choices (on, voice, rate) are kept in this browser only: which
// device talks is a matter of the device (a phone in a pocket, a
// laptop in an office), and the voices differ from one to the next.

import { h } from "./dom.js";
import { chunks, guessLang, pickVoice, speechText, voiceGroups } from "./speech.js";

export const READ_ALOUD = "Read aloud";
export const STOP_READING = "Stop reading";

const ON = "assistants.speak";
const VOICE = "assistants.speakVoice";
const RATE = "assistants.speakRate";

export function canSpeak(): boolean {
	return typeof speechSynthesis !== "undefined" && typeof SpeechSynthesisUtterance !== "undefined";
}

function stored(key: string): string {
	try {
		return localStorage.getItem(key) ?? "";
	} catch {
		return ""; // storage is blocked: the defaults
	}
}

function store(key: string, value: string): void {
	try {
		localStorage.setItem(key, value);
	} catch { /* then it lasts until the page is left */ }
}

// rateOf reads a stored rate: between half and double speed, 1 for
// anything else.
export function rateOf(value: string | null | undefined): number {
	const n = Number(value);
	return Number.isFinite(n) && n >= 0.5 && n <= 2 ? n : 1;
}

export const speechPrefs = {
	get on(): boolean { return canSpeak() && stored(ON) === "1"; },
	set on(v: boolean) { store(ON, v ? "1" : "0"); },
	get voice(): string { return stored(VOICE); }, // a voiceURI; "": automatic
	set voice(v: string) { store(VOICE, v); },
	get rate(): number { return rateOf(stored(RATE)); },
	set rate(v: number) { store(RATE, String(v)); },
};

// --- the user gesture ---

// Browsers refuse speech before the user has done something in the
// page. An answer that arrives in a tab nobody touched yet (a reload
// during a run) is therefore not read: silently, since nothing went
// wrong.
let touched = false;

export function initSpeech(): void {
	if (!canSpeak()) return;
	const seen = () => { touched = true; };
	window.addEventListener("pointerdown", seen, { capture: true, once: true });
	window.addEventListener("keydown", seen, { capture: true, once: true });
	// A page that is left must not go on talking in some browsers' next page.
	window.addEventListener("pagehide", () => speechSynthesis.cancel());
}

function gestured(): boolean {
	return touched || navigator.userActivation?.hasBeenActive === true;
}

// --- the speaker ---

class Speaker {
	current = ""; // the key of the item being read; "": silence
	silenced = ""; // the item the user stopped: the live reader leaves it alone
	private run = 0; // counts starts and stops: events of an old run are ignored
	private waiting = 0; // utterances handed over and not finished
	private open = false; // more sentences of this item may come (a live answer)
	private lang = "";

	// start reads sentences as the item `key`. more: further sentences
	// will be added (add) until finish.
	start(key: string, sentences: string[], more = false): void {
		if (!canSpeak()) return;
		speechSynthesis.cancel();
		this.run++;
		this.waiting = 0;
		this.current = key;
		this.silenced = "";
		this.open = more;
		this.lang = guessLang(sentences.join(" "), document.documentElement.lang || navigator.language || "en");
		this.add(key, sentences);
		if (!more && this.waiting === 0) this.current = "";
		this.changed();
	}

	add(key: string, sentences: string[]): void {
		if (key !== this.current) return;
		const voice = pickVoice(speechSynthesis.getVoices(), speechPrefs.voice, this.lang, navigator.language);
		const run = this.run;
		for (const piece of sentences.flatMap((s) => chunks(s))) {
			const u = new SpeechSynthesisUtterance(piece);
			if (voice) { u.voice = voice; u.lang = voice.lang; } else u.lang = this.lang;
			u.rate = speechPrefs.rate;
			u.onend = u.onerror = () => { if (run === this.run) this.done(); };
			this.waiting++;
			speechSynthesis.speak(u);
		}
	}

	// finish: no more sentences will be added to this item.
	finish(key: string): void {
		if (key !== this.current) return;
		this.open = false;
		if (this.waiting === 0) this.end();
	}

	private done(): void {
		if (--this.waiting <= 0 && !this.open) this.end();
	}

	private end(): void {
		this.current = "";
		this.changed();
	}

	// stop is the user's: the button again, Esc, Stop, a new message.
	stop(): void {
		if (!canSpeak() || !this.current) return;
		this.silenced = this.current;
		this.run++;
		this.waiting = 0;
		this.open = false;
		speechSynthesis.cancel();
		this.end();
	}

	// changed shows on every speaker button whether it is the one talking.
	private changed(): void {
		for (const b of document.querySelectorAll<HTMLElement>("button.read-aloud")) markButton(b, b.dataset.key === this.current);
	}
}

export const speaker = new Speaker();

function markButton(b: HTMLElement, on: boolean): void {
	b.classList.toggle("on", on);
	b.setAttribute("aria-pressed", String(on));
	b.setAttribute("aria-label", on ? STOP_READING : READ_ALOUD);
	b.title = on ? STOP_READING : READ_ALOUD;
}

// toggleReading is the speaker button of an answer: read it, or stop
// if it is the one being read.
export function toggleReading(key: string, markdown: string): void {
	if (speaker.current === key) speaker.stop();
	else speaker.start(key, speechText(markdown));
}

// markReading sets a freshly drawn button to the state of the speaker.
export function markReading(button: HTMLElement, key: string): void {
	button.dataset.key = key;
	markButton(button, speaker.current === key);
}

// --- the answer in flight ---

// LiveReader reads an answer while it is written. It is fed the text
// so far with every change; a sentence is said once the next one has
// begun (until then it may still grow), the last one when the answer
// is done. Never more than chunks() allows goes into one utterance.
export class LiveReader {
	private key = "";
	private said = 0;

	feed(key: string, markdown: string, done: boolean): void {
		if (!speechPrefs.on || !gestured() || key === speaker.silenced) return;
		if (key !== this.key) {
			if (done) return; // an answer that was never seen in flight is not read
			this.key = key;
			this.said = 0;
			speaker.start(key, [], true);
		}
		const all = speechText(markdown);
		const upto = done ? all.length : all.length - 1;
		if (upto > this.said) {
			speaker.add(key, all.slice(this.said, upto));
			this.said = upto;
		}
		if (done) {
			speaker.finish(key);
			this.key = "";
		}
	}
}

// --- the settings ---

// langName writes a language code as a person would: "English (United
// Kingdom)", in the browser's own language; the code where it cannot.
function langName(code: string): string {
	try {
		return new Intl.DisplayNames([navigator.language], { type: "language" }).of(code) ?? code;
	} catch {
		return code;
	}
}

function fillVoices(select: HTMLSelectElement): void {
	select.replaceChildren(h("option", { value: "" }, "Automatic (by the answer's language)"));
	for (const [lang, voices] of voiceGroups(speechSynthesis.getVoices())) {
		const group = h("optgroup", { label: langName(lang) });
		for (const v of voices) group.appendChild(h("option", { value: v.voiceURI }, v.name));
		select.appendChild(group);
	}
	select.value = speechPrefs.voice;
	if (select.value !== speechPrefs.voice) select.value = ""; // the chosen voice is not on this device
}

// speechToggle is the checkbox "Read answers aloud" of the dialog below.
export function speechToggle(): HTMLInputElement {
	const box = h("input", { type: "checkbox", class: "speak-toggle", "aria-label": "Read answers aloud" });
	box.checked = speechPrefs.on;
	box.addEventListener("change", () => {
		speechPrefs.on = box.checked;
		if (!box.checked) speaker.stop();
	});
	return box;
}

// speechDialog: the switch, the voice and the speed, with a sentence
// to try them (the menu's "Read answers aloud…" and /speak).
export function speechDialog(): void {
	const voice = h("select", { class: "speak-voice", "aria-label": "Voice" });
	fillVoices(voice);
	// Chrome loads its voices after the page: the list fills when they are there.
	const filled = () => fillVoices(voice);
	speechSynthesis.addEventListener("voiceschanged", filled);
	voice.addEventListener("change", () => { speechPrefs.voice = voice.value; });
	const rate = h("input", { type: "range", class: "speak-rate", min: 0.5, max: 2, step: 0.1, "aria-label": "Speed" });
	rate.value = String(speechPrefs.rate);
	const shown = h("span", { class: "muted small" }, `${speechPrefs.rate}×`);
	rate.addEventListener("input", () => { speechPrefs.rate = rateOf(rate.value); shown.textContent = `${speechPrefs.rate}×`; });
	const dialog = h("dialog", { class: "speech-settings", "aria-label": "Voice for reading aloud" });
	const close = () => { speechSynthesis.removeEventListener("voiceschanged", filled); speaker.stop(); dialog.remove(); };
	dialog.append(h("h2", {}, "Reading aloud"),
		h("label", { class: "speak-row" }, speechToggle(), " Read answers aloud as they arrive"),
		h("div", { class: "field" }, h("label", {}, "Voice"), voice, h("div", { class: "help" }, "The voices are this device's. Automatic picks one for the language of each answer.")),
		h("div", { class: "field" }, h("label", {}, "Speed ", shown), rate),
		h("div", { class: "row end" },
			h("button", { type: "button", class: "speak-test", onclick: () => speaker.start("test", ["This is how an answer sounds."]) }, "Try it"),
			h("button", { type: "button", class: "primary", onclick: close }, "Close")));
	dialog.addEventListener("close", close);
	document.body.appendChild(dialog);
	dialog.showModal();
}
