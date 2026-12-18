// Dictation: the browser's speech recognition writes into the message
// box. Only some browsers have it (Chrome, Edge, Safari), and they do
// the recognising, most of them on their maker's servers: nothing of it
// passes through this server. Where it is missing there is no button.

// The part of the Web Speech API used here; TypeScript's DOM library
// does not describe it.
interface Recogniser {
	lang: string;
	continuous: boolean;
	interimResults: boolean;
	onresult: ((e: { resultIndex: number; results: ArrayLike<ArrayLike<{ transcript: string }> & { isFinal: boolean }> }) => void) | null;
	onerror: ((e: { error: string }) => void) | null;
	onend: (() => void) | null;
	start(): void;
	stop(): void;
	abort(): void;
}

type Maker = new () => Recogniser;

function maker(): Maker | undefined {
	const w = globalThis as unknown as { SpeechRecognition?: Maker; webkitSpeechRecognition?: Maker };
	return w.SpeechRecognition ?? w.webkitSpeechRecognition;
}

export function canDictate(): boolean {
	return maker() !== undefined;
}

// joinDictated puts a dictated phrase after the text that is there:
// with one space between words, none after a line break or an opening
// bracket, and none at all at the start.
export function joinDictated(before: string, said: string): string {
	const phrase = said.trim();
	if (!phrase) return before;
	if (!before || /[\s(\[{"„“]$/.test(before)) return before + phrase;
	return `${before} ${phrase}`;
}

// dictationError says why listening ended, or "" when that needs no
// words (the user stopped it, or said nothing).
export function dictationError(code: string): string {
	switch (code) {
		case "aborted":
		case "no-speech":
			return "";
		case "not-allowed":
		case "service-not-allowed":
			return "The microphone is not allowed here.";
		case "audio-capture":
			return "No microphone was found.";
		case "network":
			return "The browser's speech recognition cannot be reached.";
	}
	return "Dictation stopped.";
}

export interface DictationEvents {
	said(phrase: string): void; // a finished phrase
	listening(on: boolean): void;
	failed(message: string): void;
}

// Dictation is one microphone button's worth of state: listening or not.
export class Dictation {
	private rec: Recogniser | null = null;

	constructor(private on: DictationEvents) {}

	get active(): boolean {
		return this.rec !== null;
	}

	toggle(): void {
		if (this.rec) this.stop();
		else this.start();
	}

	// stop ends listening; what was heard so far is still delivered.
	stop(): void {
		this.rec?.stop();
	}

	// cancel ends it without waiting for results: the message box it
	// wrote into is gone or was emptied.
	cancel(): void {
		const rec = this.rec;
		if (!rec) return;
		rec.onresult = null;
		rec.abort();
	}

	private start(): void {
		const Make = maker();
		if (!Make) return;
		const rec = new Make();
		rec.lang = navigator.language || "en-US";
		rec.continuous = true; // until the button is pressed again
		rec.interimResults = false; // only what the recogniser has settled on is written
		rec.onresult = (e) => {
			for (let i = e.resultIndex; i < e.results.length; i++) {
				const result = e.results[i]!;
				if (result.isFinal && result[0]) this.on.said(result[0].transcript);
			}
		};
		rec.onerror = (e) => {
			const message = dictationError(e.error);
			if (message) this.on.failed(message);
		};
		rec.onend = () => {
			if (this.rec === rec) this.rec = null;
			this.on.listening(false);
		};
		try {
			rec.start();
		} catch {
			this.on.failed(dictationError(""));
			return;
		}
		this.rec = rec;
		this.on.listening(true);
	}
}
