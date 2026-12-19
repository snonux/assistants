// The picture row of the bot form, the same for a bot that exists and
// for one that is being created. An existing bot's picture is stored
// the moment it is chosen or generated. A new bot has nowhere to store
// one yet: the form keeps the picture (a file, or a generated preview)
// and createBot sends it right after the bot is made.

import { api, type Bot } from "./api.js";
import { avatarDialog, botSource, draftSource, GENERATE_PICTURE } from "./avatargen.js";
import { clear, h, toast } from "./dom.js";
import { avatar } from "./render.js";

// What the row needs to know of the server (PageHost has both).
export interface PictureHost {
	api: number;
	images: boolean;
	refreshLists(): void;
}

// DraftFace is what a new bot looks like before it has a picture: its
// initial on its colour. role and persona are for the suggested prompt.
export interface DraftFace { name: string; role?: string; persona: string; accent: string }

export interface PictureField {
	el: HTMLElement;
	// pending is the picture to send once the bot is created; null for
	// none, and always for a bot that exists.
	pending(): Blob | null;
	// redraw shows the face again after the name or the colour changed.
	redraw(): void;
}

// pictureField is the row: the face, "Change picture" (a file) and,
// where the server makes pictures, "Generate picture…". Before the bot
// exists the latter needs API level 5.
export function pictureField(bot: Bot | null, host: PictureHost, face: () => DraftFace): PictureField {
	const holder = h("div", {});
	let picture: Blob | null = null;
	let shown = ""; // the object URL of the pending picture on show
	const redraw = () => {
		if (shown) URL.revokeObjectURL(shown);
		shown = picture ? URL.createObjectURL(picture) : "";
		clear(holder);
		holder.appendChild(picture ? h("img", { class: "avatar big avatar-pending", src: shown, alt: "The new bot's picture" })
			: avatar(bot ?? ({ ...face(), avatar_version: 0 } as Bot), "big"));
	};
	const stored = (updated: Bot) => {
		bot!.avatar_version = updated.avatar_version;
		redraw();
		host.refreshLists();
	};
	const keep = (blob: Blob) => { picture = blob; redraw(); };
	const picker = h("input", { type: "file", accept: "image/*", class: "hidden avatar-file" });
	picker.addEventListener("change", async () => {
		const file = picker.files?.[0];
		if (!file) return;
		try {
			const square = await squareCrop(file);
			if (bot) stored(await api.putAvatar(bot.id, square));
			else keep(square);
		} catch (err) { toast((err as Error).message); }
	});
	const source = () => (bot ? botSource(bot, stored) : draftSource(face, keep));
	const generate = host.images && host.api >= (bot ? 3 : 5)
		? h("button", { type: "button", class: "avatar-gen-open", onclick: () => avatarDialog(source()) }, GENERATE_PICTURE) : null;
	redraw();
	const el = h("div", { class: "field row" }, holder, h("button", { type: "button", class: "avatar-pick", onclick: () => picker.click() }, bot ? "Change picture" : "Choose picture"), generate, picker);
	return { el, pending: () => picture, redraw };
}

// squareCrop cuts the middle square out of a picture and scales it to
// 512 px, so the upload is small and the face stays in the circle.
async function squareCrop(file: File): Promise<Blob> {
	const bitmap = await createImageBitmap(file);
	const side = Math.min(bitmap.width, bitmap.height);
	const canvas = document.createElement("canvas");
	canvas.width = canvas.height = Math.min(512, side);
	canvas.getContext("2d")!.drawImage(bitmap, (bitmap.width - side) / 2, (bitmap.height - side) / 2, side, side, 0, 0, canvas.width, canvas.height);
	return new Promise((ok, fail) => canvas.toBlob((b) => (b ? ok(b) : fail(new Error("The picture could not be read."))), "image/png"));
}

// createBot makes the bot and then gives it its picture. The two are
// two requests: when the second fails the bot exists all the same, and
// pictureError says why it has no picture, so the form reports it and
// does not create the bot a second time.
export async function createBot(profile: Partial<Bot>, picture: Blob | null): Promise<{ bot: Bot; pictureError: string }> {
	const bot = await api.createBot(profile);
	if (!picture) return { bot, pictureError: "" };
	try {
		return { bot: await api.putAvatar(bot.id, picture), pictureError: "" };
	} catch (err) {
		return { bot, pictureError: (err as Error).message };
	}
}
