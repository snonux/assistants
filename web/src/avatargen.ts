// A profile picture from a prompt (see "Pictures" in docs/API.md): a
// dialog with the prompt, the preview the server made of it, and the
// choice to use it or try again. Offered only where the server's info
// says images.enabled. Every "Generate" is one picture of the day's
// cap, so nothing is generated before the person asks.
//
// The dialog is the same for a bot that exists and for one that is
// still the "New bot" form; what differs is where the prompt and the
// preview come from and what "Use" does (an AvatarSource).

import { api, fetchFile, type Bot } from "./api.js";
import { add, h } from "./dom.js";

export const GENERATE_PICTURE = "Generate picture…";
const GENERATE = "Generate";
const TRY_AGAIN = "Try again";

// AvatarSource is what the dialog asks the server, for one bot or for
// a bot to be.
export interface AvatarSource {
	prompt(): Promise<string>;
	generate(prompt: string): Promise<{ preview: string }>;
	previewURL(preview: string): string;
	// use takes the preview on show: stored at once, or kept for later.
	use(preview: string): Promise<void>;
}

// botSource is a bot that exists: "Use" stores the preview as its
// picture, and used gets the bot as the server answers it.
export function botSource(bot: Bot, used: (updated: Bot) => void): AvatarSource {
	return {
		prompt: () => api.avatarPrompt(bot.id),
		generate: (prompt) => api.generateAvatar(bot.id, prompt),
		previewURL: (preview) => api.avatarPreviewURL(bot.id, preview),
		use: async (preview) => used(await api.useAvatar(bot.id, preview)),
	};
}

// draftSource is the form of a new bot (API level 5): the suggestion
// is made from the name, role and persona as they are typed, and "Use" hands
// the picture itself to the form, which sends it once the bot is
// created. The server forgets a preview after 15 minutes; the form may
// stay open longer, so the bytes are taken now.
export function draftSource(form: () => { name: string; role?: string; persona: string }, used: (picture: Blob) => void): AvatarSource {
	return {
		prompt: () => { const f = form(); return api.draftAvatarPrompt(f.name, f.persona, f.role ?? ""); },
		generate: (prompt) => api.generateDraftAvatar(prompt),
		previewURL: (preview) => api.draftAvatarPreviewURL(preview),
		use: async (preview) => used((await fetchFile(api.draftAvatarPreviewURL(preview))).blob),
	};
}

// avatarDialog opens the dialog on a source.
export function avatarDialog(source: AvatarSource): void {
	new AvatarDialog(source).open();
}

class AvatarDialog {
	private dialog = h("dialog", { class: "avatar-gen", "aria-label": "Generate a profile picture" });
	private prompt = h("textarea", { class: "avatar-prompt", rows: 6, maxlength: 4000, "aria-label": "What the picture shows" });
	private error = h("div", { class: "avatar-error errbox hidden", role: "alert" });
	private stage = h("div", { class: "avatar-stage" });
	private generate = h("button", { type: "button", class: "primary avatar-generate", onclick: () => void this.make() }, GENERATE);
	private use = h("button", { type: "button", class: "primary avatar-use hidden", onclick: () => void this.take() }, "Use");
	private preview = ""; // the id of the picture on show

	constructor(private source: AvatarSource) {}

	open(): void {
		const d = this.dialog;
		add(d, h("h2", {}, "Generate a profile picture"),
			h("div", { class: "field" }, this.prompt, h("div", { class: "help" }, "Each picture counts against the day's pictures.")),
			this.stage, this.error,
			h("div", { class: "row end" }, h("button", { type: "button", class: "avatar-cancel", onclick: () => d.remove() }, "Cancel"), this.generate, this.use));
		d.addEventListener("close", () => d.remove()); // Esc
		document.body.appendChild(d);
		d.showModal();
		// The suggestion is made from the name and persona; without it the
		// box stays empty and the person writes their own.
		this.source.prompt().then((text) => { if (!this.prompt.value) this.prompt.value = text; }, () => {});
	}

	// say shows the server's sentence as it is: it tells when to try again.
	private say(text: string): void {
		this.error.textContent = text;
		this.error.classList.toggle("hidden", !text);
	}

	private busy(on: boolean): void {
		this.generate.disabled = this.use.disabled = on;
	}

	// make asks for one picture and shows it as it would be stored.
	private async make(): Promise<void> {
		this.say("");
		this.busy(true);
		this.stage.replaceChildren(h("span", { class: "spinner" }), "Making the picture… this takes a few seconds.");
		try {
			this.preview = (await this.source.generate(this.prompt.value.trim())).preview;
			this.stage.replaceChildren(h("img", { class: "avatar-preview", src: this.source.previewURL(this.preview), alt: "The generated picture", width: 256, height: 256 }));
			// From here the main button is "Use"; this one makes another.
			this.generate.textContent = TRY_AGAIN;
			this.generate.classList.remove("primary");
			this.use.classList.remove("hidden");
		} catch (err) {
			this.stage.replaceChildren();
			this.use.classList.add("hidden"); // the old preview is off the screen
			this.say((err as Error).message);
		}
		this.busy(false);
	}

	// take makes the preview the bot's picture (or the form's, for a
	// bot that is being created).
	private async take(): Promise<void> {
		this.say("");
		this.busy(true);
		try {
			await this.source.use(this.preview);
			this.dialog.remove();
		} catch (err) {
			// A preview the server no longer has (15 minutes, a restart):
			// its sentence says so, and "Try again" makes a new one.
			this.busy(false);
			this.use.classList.add("hidden");
			this.say((err as Error).message);
		}
	}
}
