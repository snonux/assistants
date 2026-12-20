// The pages beside the chat: bot editor, memory, library (skills and
// prompts) and a bot's files.

import { api, type Bot, type MemoryFile, type Model, type Resource } from "./api.js";
import { browserSection } from "./botbrowser.js";
import { createBot, pictureField } from "./botpicture.js";
import { add, clear, confirmDialog, download, h, icon, iconButton, saveBlob, toast } from "./dom.js";
import { zoomable } from "./lightbox.js";
import { renderMarkdown } from "./md.js";
import { current, INDEX, indexLine, isConflict, precondition, updateIndex, withIndexLine, withoutIndexLine } from "./memory.js";
import { attachModal } from "./modalbind.js";
import { sharesList } from "./sharing.js";
import { fileRoutes } from "./util.js";
import { sidebarToggle } from "./settings.js";
import { modelAndHost, ROLE_EXAMPLE, ROLE_HELP, ROLE_LABEL, SCHEDULED_TASKS, THINKING_LEVELS, thinkingLabel } from "./texts.js";

export interface PageHost {
	models: Model[];
	navigate(hash: string, replace?: boolean): void;
	refreshLists(): void;
	showSidebar(): void;
	// What the server can do: its API level (schedules, pictures and
	// file chips came with 3) and whether it can make pictures.
	api: number;
	images: boolean;
	// Level 6: whether the server has a headless browser (browserOff is
	// its sentence while it has none) and a vault of saved logins; and
	// the bots, for the page that says which of them use a login.
	browser: boolean;
	browserOff: string;
	vault: boolean;
	bots: Bot[];
}

export function page(title: string, host: PageHost, back?: string): { el: HTMLElement; body: HTMLElement } {
	const body = h("div", { class: "page" });
	const head = h("header", { class: "chat-head" },
		sidebarToggle(),
		iconButton("back", "Back", () => (back ? host.navigate(back) : host.showSidebar()), back ? "" : "only-phone"),
		h("div", { class: "title" }, h("b", {}, title)));
	return { el: h("div", { style: "display:flex;flex-direction:column;flex:1;min-height:0" }, head, body), body };
}

export function field(label: string, control: HTMLElement, help = ""): HTMLElement {
	const id = `f${Math.random().toString(36).slice(2)}`;
	control.id = id;
	return h("div", { class: "field" }, h("label", { for: id }, label), control, help ? h("div", { class: "help" }, help) : null);
}

// --- bot editor ---

const ACCENTS = ["#4f6bed", "#0e9f8e", "#d9480f", "#b5179e", "#2f9e44", "#e0a100", "#5f3dc4", "#c2255c"];
const FILE_TOOLS = ["read", "write", "edit", "grep", "find", "ls"];
const PRESETS: { id: string; label: string; help: string; disabled: string[] }[] = [
	{ id: "full", label: "Everything", help: "Files and a shell in its own sandbox. Needed for memory, attachments and the other bots' knowledge.", disabled: [] },
	{ id: "noshell", label: "No shell", help: "Reads and writes its files (memory and attachments work), runs no commands. Cannot ask the other bots.", disabled: ["bash"] },
	{ id: "chat", label: "Chat only", help: "No tools: it cannot remember anything new or open attached files. Images still work.", disabled: ["bash", ...FILE_TOOLS] },
];

// IMPLIED_SKILLS are switched with "May use a browser" and the saved
// logins a bot is given, not with a box in the list of skills.
const IMPLIED_SKILLS = ["browse", "vault"];

function presetOf(disabled: string[]): string {
	const key = [...disabled].sort().join(",");
	return PRESETS.find((p) => [...p.disabled].sort().join(",") === key)?.id ?? "custom";
}

// botEditor is the form of a bot, the same for a new one and for one
// that exists, so that "Create new bot" offers every setting the editor has
// (the picture included). What needs the bot itself (its files, its
// scheduled tasks, duplicate and delete) is only there for an edit.
// named: the name a new bot starts with (/newbot Ada). show: the part
// to bring into view ("browser", for /browser).
export function botEditor(bot: Bot | null, host: PageHost, named = "", show = ""): HTMLElement {
	const draft: Partial<Bot> = bot ? { ...bot } : { name: named, persona: "", model: host.models.find((m) => m.available && !m.simulated)?.id ?? "", thinking: "off", web: true, skills: ["bots"], disabled_tools: [], accent: ACCENTS[0] };
	const { el, body } = page(bot ? `Edit ${bot.name}` : "Create new bot", host, bot ? `#/b/${bot.id}` : "#/");
	// A real form: Enter in the name creates the bot, as a person expects.
	// The fields used to sit in a plain div, so Enter did nothing.
	const form = h("form", { class: "bot-form", id: "bot-editor" });
	const name = h("input", { type: "text", class: "bot-name", maxlength: 60, placeholder: "Ada" });
	name.value = draft.name ?? "";
	// The role, beside the name everywhere the bot is shown. Only where
	// the server keeps it (API level 5): an older one would drop it
	// without a word, so there the field is not offered.
	const role = h("input", { type: "text", class: "bot-role-input", maxlength: 40, placeholder: ROLE_EXAMPLE });
	role.value = draft.role ?? "";
	const roles = host.api >= 5;
	let accent = draft.accent || ACCENTS[0]!;
	const persona = h("textarea", { class: "bot-persona", rows: 8, maxlength: 8000, placeholder: "You are a patient cooking teacher. You explain why, not only how…" });
	persona.value = draft.persona ?? "";
	attachModal(persona);
	const counter = h("div", { class: "help" });
	const count = () => (counter.textContent = `${persona.value.length} of 8000 characters. Who the bot is and how it talks.`);
	persona.addEventListener("input", count);
	count();
	// The face of a new bot is its initial on its colour until a picture
	// is chosen: it follows the name and the colour as they change.
	const picture = pictureField(bot, host, () => ({ name: name.value, role: role.value.trim(), persona: persona.value, accent }));
	if (!bot) name.addEventListener("input", picture.redraw);

	const model = modelSelect(host.models, draft.model ?? "");
	model.classList.add("bot-model");
	const thinking = h("select", { class: "bot-thinking" });
	for (const level of THINKING_LEVELS) thinking.appendChild(h("option", { value: level }, thinkingLabel(level)));
	thinking.value = draft.thinking || "off";
	const thinkingField = field("Thinking", thinking, "More thinking gives better answers to hard questions and longer waits.");
	const modelHelp = h("div", { class: "help" });
	const modelChanged = () => {
		const m = host.models.find((x) => x.id === model.value);
		thinkingField.classList.toggle("hidden", !m?.reasoning);
		modelHelp.textContent = [m?.vision ? "Sees images." : "Text only: it cannot see photos.", m?.simulated ? "Paced like a Mac Studio: answers start after 20 s or more." : "",
			bot ? "Applies to new chats; open chats keep their model until you switch them." : ""].filter(Boolean).join(" ");
	};
	model.addEventListener("change", modelChanged);
	modelChanged();

	const web = h("input", { type: "checkbox", class: "bot-web" });
	web.checked = draft.web !== false;
	const images = imagesSwitch(draft, host);
	const browser = browserSection(draft, host);
	const preset = h("select", { class: "bot-tools" });
	for (const p of PRESETS) preset.appendChild(h("option", { value: p.id }, p.label));
	if (presetOf(draft.disabled_tools ?? []) === "custom") preset.appendChild(h("option", { value: "custom" }, "Custom"));
	preset.value = presetOf(draft.disabled_tools ?? []);
	const presetHelp = h("div", { class: "help" });
	const presetChanged = () => (presetHelp.textContent = (PRESETS.find((p) => p.id === preset.value)?.help ?? "A set of tools chosen through the API.") +
		" Commands run without asking, inside the bots' container, which can reach the internet but not your network.");
	preset.addEventListener("change", presetChanged);
	presetChanged();

	const skills = h("div", { class: "checks" });
	const chosen = new Set(draft.skills ?? []);
	api.resources("skills").then((list) => {
		for (const s of list) {
			// The skills of the browser and of the saved logins come with
			// their switches (the server gives them): no box of their own.
			if (IMPLIED_SKILLS.includes(s.name)) continue;
			const box = h("input", { type: "checkbox", value: s.name });
			box.checked = chosen.has(s.name);
			box.addEventListener("change", () => (box.checked ? chosen.add(s.name) : chosen.delete(s.name)));
			skills.appendChild(h("label", {}, box, h("span", {}, h("b", {}, s.name), ` ${describe(s)}`)));
		}
	}, () => {});

	const swatches = h("div", { class: "swatches" });
	const drawSwatches = () => {
		clear(swatches);
		for (const c of ACCENTS) {
			const b = h("button", { type: "button", class: c === accent ? "on" : "", "aria-label": `Colour ${c}`, onclick: () => { accent = c; drawSwatches(); picture.redraw(); } });
			b.style.background = c;
			swatches.appendChild(b);
		}
	};
	drawSwatches();

	const collect = (): Partial<Bot> => ({
		name: name.value.trim(), ...(roles ? { role: role.value.trim() } : {}), persona: persona.value, model: model.value, thinking: thinking.value, web: web.checked, accent,
		skills: [...chosen], disabled_tools: preset.value === "custom" ? draft.disabled_tools ?? [] : PRESETS.find((p) => p.id === preset.value)!.disabled,
		...images.value(), ...browser.value(),
	});
	const save = wireBotSave(el, form, bot, name, collect, picture.pending, host);

	add(form, picture.el, field("Name", name),
		roles ? h("div", { class: "field" }, h("label", {}, ROLE_LABEL), role, h("div", { class: "help" }, ROLE_HELP)) : null,
		h("div", { class: "field" }, h("label", {}, "Persona"), persona, counter),
		h("div", { class: "field" }, h("label", {}, "Model"), model, modelHelp), thinkingField,
		h("div", { class: "field" }, h("div", { class: "checks" }, h("label", {}, web, h("span", {}, h("b", {}, "Web access"), " It can search the web and read pages.")), images.el)),
		browser.el,
		h("div", { class: "field" }, h("label", {}, "Tools"), preset, presetHelp),
		h("div", { class: "field" }, h("div", { class: "label" }, "Skills"), skills),
		h("div", { class: "field" }, h("div", { class: "label" }, "Colour"), swatches),
		h("div", { class: "row" }, save, bot ? h("button", { type: "button", onclick: () => host.navigate(fileRoutes(bot.id).list) }, "Files") : null,
			bot && host.api >= 3 ? h("button", { type: "button", class: "schedules-link", onclick: () => host.navigate(`#/b/${bot.id}/schedules`) }, SCHEDULED_TASKS) : null));
	body.appendChild(form);
	if (bot) body.appendChild(dangerZone(bot, host));
	// Once the form is in the page: the part that was asked for.
	if (show === "browser") queueMicrotask(() => { browser.el.scrollIntoView({ block: "start" }); browser.el.querySelector<HTMLElement>("input:not([disabled])")?.focus({ preventScroll: true }); });
	else if (!bot) queueMicrotask(() => name.focus());
	return el;
}

// wireBotSave puts Create bot / Save in the head and at the end of the
// form. The form is longer than a laptop window: the head button is
// the one that can be reached without scrolling. The one at the end
// stays for whoever filled the form from top to bottom.
function wireBotSave(el: HTMLElement, form: HTMLFormElement, bot: Bot | null, name: HTMLInputElement, collect: () => Partial<Bot>, pending: () => Blob | null, host: PageHost): HTMLButtonElement {
	const saveLabel = bot ? "Save" : "Create bot";
	const headSave = h("button", { class: "primary bot-save bot-save-head", type: "submit", form: "bot-editor" }, saveLabel);
	const save = h("button", { class: "primary bot-save", type: "submit" }, saveLabel);
	el.querySelector(".chat-head")!.appendChild(headSave);
	// Enter and a second click can both fire before the buttons disable:
	// the flag is what keeps one form from making two bots.
	let saving = false;
	form.addEventListener("submit", (e) => {
		e.preventDefault();
		if (saving) return;
		saving = true;
		void submitBot(bot, name, collect, pending, host, [headSave, save]).finally(() => { saving = false; });
	});
	return save;
}

// submitBot is Create bot / Save. A missing name is said, and the
// buttons stay disabled until the request has answered.
async function submitBot(bot: Bot | null, name: HTMLInputElement, collect: () => Partial<Bot>, pending: () => Blob | null, host: PageHost, buttons: HTMLButtonElement[]): Promise<void> {
	if (!name.value.trim()) { toast("The bot needs a name."); name.focus(); return; }
	for (const b of buttons) b.disabled = true;
	await saveBot(bot, collect(), pending(), host);
	for (const b of buttons) b.disabled = false;
}

// saveBot stores the form: a change of the bot, or a new bot with its
// picture. A new bot whose picture could not be stored exists all the
// same: that is said, and its editor opens, where the picture can be
// set again.
async function saveBot(bot: Bot | null, profile: Partial<Bot>, picture: Blob | null, host: PageHost): Promise<void> {
	try {
		if (bot) {
			await api.patchBot(bot.id, profile);
			host.refreshLists();
			toast("Saved. It applies from your next message.");
			host.navigate(`#/b/${bot.id}`);
			return;
		}
		const made = await createBot(profile, picture);
		host.refreshLists();
		toast(made.pictureError ? `${made.bot.name} was created, but its picture was not saved: ${made.pictureError} Choose it again here.` : `${made.bot.name} is ready.`);
		host.navigate(made.pictureError ? `#/b/${made.bot.id}/edit` : `#/b/${made.bot.id}`);
	} catch (err) { toast((err as Error).message); }
}

// imagesSwitch is "May generate pictures": the bot gets the tool that
// makes them (API level 3; no switch before). Where the server cannot
// make pictures the switch is shown but cannot be moved, with the
// reason, and a save leaves the stored value as it is.
function imagesSwitch(draft: Partial<Bot>, host: PageHost): { el: HTMLElement | null; value(): Partial<Bot> } {
	if (host.api < 3) return { el: null, value: () => ({}) };
	const box = h("input", { type: "checkbox", class: "bot-images", disabled: !host.images });
	box.checked = draft.images === true;
	const hint = host.images ? " It can make a picture when asked for one; each counts against the day's pictures."
		: " This server makes no pictures: it has no image model, or no key for it.";
	const el = h("label", { class: host.images ? "" : "muted" }, box, h("span", {}, h("b", {}, "May generate pictures"), h("span", { class: "bot-images-hint" }, hint)));
	return { el, value: () => (host.images ? { images: box.checked } : {}) };
}

function describe(r: Resource): string {
	const m = /^description:\s*(.+)$/m.exec(r.content);
	const text = m ? m[1]!.replace(/^["']|["']$/g, "") : "";
	return text.length > 110 ? `${text.slice(0, 110)}…` : text;
}

export function modelSelect(models: Model[], value: string): HTMLSelectElement {
	const select = h("select", {});
	for (const m of models) {
		// Where it is hosted stands in the row itself, and so in the
		// chosen state too (a select shows its option's text).
		const flags = [m.vision ? "images" : "text only", m.reasoning ? "thinking" : "", m.web_builtin ? "web built in" : ""].filter(Boolean).join(", ");
		select.appendChild(h("option", { value: m.id, disabled: !m.available }, `${modelAndHost(m)} (${flags})${m.available ? "" : ": no API key"}`));
	}
	if (value && !models.some((m) => m.id === value)) select.appendChild(h("option", { value }, value));
	select.value = value;
	return select;
}

function dangerZone(bot: Bot, host: PageHost): HTMLElement {
	const duplicate = h("button", { type: "button", onclick: async () => {
		const copy = await api.duplicateBot(bot.id).catch((e: Error) => { toast(e.message); return null; });
		if (!copy) return;
		host.refreshLists();
		host.navigate(`#/b/${copy.id}/edit`);
	} }, "Duplicate");
	const remove = h("button", { class: "danger", type: "button", onclick: async () => {
		if (!(await confirmDialog(`Delete ${bot.name}?`, "Its chats and its memory move to the trash on the server. They no longer show up here.", "Delete"))) return;
		await api.deleteBot(bot.id).then(() => { host.refreshLists(); host.navigate("#/", true); }, (e: Error) => toast(e.message));
	} }, "Delete bot");
	return h("div", {}, h("h2", {}, "More"), h("div", { class: "row" }, duplicate, remove),
		h("div", { class: "help", style: "margin-top:.5rem" }, "A duplicate gets the profile and the picture, not the chats or the memory."));
}

// --- memory ---

const INDEX_CAP = 16 * 1024;

export function memoryPage(bot: Bot, host: PageHost, open?: string): HTMLElement {
	const { el, body } = page(`What ${bot.name} remembers`, host, `#/b/${bot.id}`);
	const load = async () => {
		clear(body);
		let files: MemoryFile[];
		try { files = await api.memory(bot.id); } catch (err) { body.appendChild(h("div", { class: "card warn" }, (err as Error).message)); return; }
		const wanted = open ? files.find((f) => f.name === open || f.name === `memory/${open}`) : undefined;
		if (wanted) { body.appendChild(memoryEditor(bot, wanted, () => { open = undefined; void load(); })); return; }
		drawMemoryList(body, bot, files, (f) => { open = f.name; void load(); }, () => void load());
	};
	void load();
	return el;
}

function drawMemoryList(body: HTMLElement, bot: Bot, files: MemoryFile[], edit: (f: MemoryFile) => void, reload: () => void): void {
	const index = files.find((f) => f.name === INDEX) ?? { name: INDEX, content: "" };
	const size = new Blob([index.content]).size;
	add(body, h("p", { class: "muted" }, `${bot.name} reads the index before every answer and opens the topic files when they matter. Tell it "remember that…" in a chat, or edit here.`));
	const meter = h("div", { class: `meter ${size > INDEX_CAP ? "full" : size > INDEX_CAP * 0.8 ? "warn" : ""}` }, h("div", {}));
	(meter.firstChild as HTMLElement).style.width = `${Math.min(100, (size / INDEX_CAP) * 100)}%`;
	const card = h("div", { class: "card click", role: "button", tabindex: 0, onclick: () => edit(index) }, h("b", {}, "The index"),
		h("div", { class: "small muted" }, `${(size / 1024).toFixed(1)} of 16 KB. ${size > INDEX_CAP ? "Too long: the end is cut off before the bot sees it." : ""}`), meter,
		h("div", { class: "small", style: "white-space:pre-wrap;max-height:9rem;overflow:hidden" }, index.content.trim() || "Empty so far."));
	body.appendChild(card);
	const topics = files.filter((f) => f.name !== INDEX);
	if (topics.length) body.appendChild(h("h2", {}, "Topic files"));
	for (const f of topics) {
		const short = f.name.replace(/^memory\//, "");
		// The name as a whole word: extended-family.md in the index does
		// not make family.md listed.
		const listed = index.content.split(/[\s()[\]/]+/).includes(short);
		body.appendChild(h("div", { class: "card click", role: "button", tabindex: 0, onclick: () => edit(f) }, h("b", {}, short),
			listed ? null : h("div", { class: "small", style: "color:var(--warn)" }, `Not in the index: ${bot.name} will not find this file. Add a line for it to the index.`),
			h("div", { class: "small muted", style: "white-space:pre-wrap;max-height:4.5rem;overflow:hidden" }, f.content.trim().slice(0, 300))));
	}
	body.appendChild(h("button", { type: "button", onclick: () => void newTopic(bot, reload) }, "New topic file"));
}

// newTopic creates a topic file and its line in the index. Both writes
// carry their precondition: the file must not exist yet, and the index
// line is added to the index as it is now (updateIndex), not to the
// copy this page loaded, which the bot may have added to since.
async function newTopic(bot: Bot, reload: () => void): Promise<void> {
	const name = prompt("File name (letters, digits, dashes), for example: family")?.trim().toLowerCase().replace(/\.md$/, "");
	if (!name) return;
	if (!/^[a-z0-9][a-z0-9-]*$/.test(name)) { toast("Use letters, digits and dashes."); return; }
	const about = prompt("One line for the index: what is in this file?")?.trim() ?? "";
	try {
		await api.putMemory(bot.id, { name: `memory/${name}.md`, content: `# ${name}\n\n`, if: "new" });
		await updateIndex(bot.id, (index) => withIndexLine(index, indexLine(name, about)));
	} catch (err) {
		toast(isConflict(err) ? `There is a file ${name}.md already.` : (err as Error).message);
	}
	reload();
}

// memoryEditor edits one file. The bot writes these files too ("remember
// that…" in a chat on another device), so a save says which version it
// is based on. When the file has changed since, nothing is written: the
// file as it is now is shown above the editor, the user's text stays in
// the editor, and the next save is based on what was shown.
function memoryEditor(bot: Bot, file: MemoryFile, back: () => void): HTMLElement {
	const area = h("textarea", { class: "editor", spellcheck: "false", "aria-label": file.name });
	area.value = file.content;
	attachModal(area);
	let based = precondition(file); // the version the next write is based on
	const notice = h("div", {});
	const conflict = async () => {
		const now = await current(bot.id, file.name).catch(() => null);
		if (!now) { toast("The file changed, and its new text could not be loaded. Try again."); return; }
		based = precondition(now);
		clear(notice);
		notice.appendChild(conflictCard(bot, now, area));
	};
	// write saves or (with empty content) deletes; false: not written.
	const write = async (content: string): Promise<boolean> => {
		try {
			await api.putMemory(bot.id, { name: file.name, content, if: based });
			return true;
		} catch (err) {
			if (isConflict(err)) await conflict();
			else toast((err as Error).message);
			return false;
		}
	};
	const save = async () => { if (await write(area.value)) { toast("Saved"); back(); } };
	const remove = async () => {
		if (!(await confirmDialog(`Delete ${file.name}?`, `${bot.name} forgets what is in it.`, "Delete"))) return;
		if (!(await write(""))) return;
		// The index line goes too: a line that points nowhere misleads the bot.
		const short = file.name.replace(/^memory\//, "");
		await updateIndex(bot.id, (index) => withoutIndexLine(index, short)).catch((e: Error) => toast(`The file is deleted, but its line is still in the index: ${e.message}`));
		back();
	};
	const buttons = h("div", { class: "row", style: "margin-top:.6rem" },
		h("button", { class: "primary", type: "button", onclick: () => void save() }, "Save"),
		h("button", { type: "button", onclick: back }, "Cancel"),
		file.name !== INDEX ? h("button", { class: "danger", type: "button", onclick: () => void remove() }, "Delete file") : null);
	return h("div", {}, h("h2", { style: "margin-top:0" }, file.name), notice, area, buttons);
}

// conflictCard shows the file as it is on the server next to the text
// in the editor, which is the user's and is not touched unless they ask.
function conflictCard(bot: Bot, now: MemoryFile, area: HTMLTextAreaElement): HTMLElement {
	const theirs = h("textarea", { class: "editor theirs", readonly: true, spellcheck: "false", "aria-label": `${now.name} as it is now` });
	theirs.value = now.content;
	const gone = now.version === undefined || now.version === "";
	return h("div", { class: "card warn conflict", role: "alert" },
		h("b", {}, gone ? "This file was deleted while you were editing." : "This file changed while you were editing."),
		h("div", { class: "small" }, gone
			? "Nothing was saved. Your text is still in the editor below: Save writes it as a new file."
			: `Nothing was saved. ${bot.name} (or another window) wrote to it meanwhile. Its text now is shown here, yours is still in the editor below: bring over what you want to keep, then save again. Save then replaces the text shown here.`),
		gone ? null : theirs,
		gone ? null : h("div", { class: "row", style: "margin-top:.4rem" },
			h("button", { type: "button", onclick: () => navigator.clipboard.writeText(area.value).then(() => toast("Your text was copied"), () => toast("Copying is not allowed here")) }, "Copy my text"),
			h("button", { type: "button", onclick: () => { area.value = now.content; area.dispatchEvent(new Event("input", { bubbles: true })); } }, "Use the text shown here")));
}

// --- library: skills and prompts ---

export function libraryPage(host: PageHost): HTMLElement {
	const { el, body } = page("Skills and prompts", host, "#/");
	const draw = async () => {
		clear(body);
		add(body, h("p", { class: "muted" }, "Skills teach a bot how to do something; turn them on per bot. Prompts are the slash commands. Saving restarts idle assistants, so save when you are done."));
		for (const kind of ["skills", "prompts"] as const) {
			const list = await api.resources(kind).catch(() => [] as Resource[]);
			body.appendChild(h("h2", {}, kind === "skills" ? "Skills" : "Prompts"));
			for (const r of list) {
				body.appendChild(h("div", { class: "card click", role: "button", tabindex: 0, onclick: () => edit(kind, r) },
					h("b", {}, kind === "prompts" ? `/${r.name}` : r.name), h("div", { class: "small muted" }, describe(r))));
			}
			body.appendChild(h("button", { type: "button", onclick: () => {
				const name = prompt("Name (letters, digits, dashes)")?.trim().toLowerCase();
				if (!name) return;
				if (!/^[a-z0-9][a-z0-9-]*$/.test(name)) { toast("Use letters, digits and dashes."); return; }
				edit(kind, { name, content: kind === "skills" ? `---\nname: ${name}\ndescription: When to use this skill.\n---\n\n# ${name}\n\n` : `---\ndescription: What this command does\n---\n` });
			} }, kind === "skills" ? "New skill" : "New prompt"));
		}
	};
	const edit = (kind: "skills" | "prompts", r: Resource) => {
		clear(body);
		const area = h("textarea", { class: "editor", spellcheck: "false", "aria-label": r.name });
		area.value = r.content;
		attachModal(area);
		add(body, h("h2", { style: "margin-top:0" }, kind === "prompts" ? `/${r.name}` : r.name), area, h("div", { class: "row", style: "margin-top:.6rem" },
			h("button", { class: "primary", type: "button", onclick: () => api.putResource(kind, r.name, area.value).then(() => { toast("Saved"); void draw(); }, (e: Error) => toast(e.message)) }, "Save"),
			h("button", { type: "button", onclick: () => void draw() }, "Cancel"),
			h("button", { class: "danger", type: "button", onclick: async () => {
				if (!(await confirmDialog(`Delete ${r.name}?`, "Bots that use it lose it.", "Delete"))) return;
				await api.deleteResource(kind, r.name).then(() => void draw(), (e: Error) => toast(e.message));
			} }, "Delete")));
	};
	void draw();
	return el;
}

// --- a bot's files ---

// filesPage lists what a bot has written, folder by folder, and shows
// one file (open: its path in the agent's home, from the address or
// from a file chip under an answer).
export function filesPage(bot: Bot, host: PageHost, open?: string, chat?: string): HTMLElement {
	const root = `bots/${bot.id}`;
	const routes = fileRoutes(bot.id, chat);
	const { el, body } = page(`${bot.name}'s files`, host, routes.back);
	const view = (path: string) => host.navigate(routes.open(path));
	const show = async (path: string) => {
		clear(body);
		const rel = path.slice(root.length) || "/";
		add(body, h("p", { class: "muted" }, `Everything ${bot.name} has written: memory, notes, research. Read-only here. ${rel}`));
		const list = h("div", { class: "file-list" });
		if (path !== root) list.appendChild(h("button", { type: "button", onclick: () => void show(path.slice(0, path.lastIndexOf("/"))) }, icon("back"), ".."));
		try {
			const dir = await api.files(path);
			for (const e of dir.entries.sort((a, b) => Number(b.dir) - Number(a.dir) || a.name.localeCompare(b.name))) {
				const full = `${path}/${e.name}`;
				if (e.dir) list.appendChild(h("button", { type: "button", onclick: () => void show(full) }, icon("folder"), e.name));
				else list.appendChild(h("button", { type: "button", class: "file-open", onclick: () => view(full) }, icon("file"), h("span", { class: "grow" }, e.name), h("span", { class: "muted small" }, `${Math.ceil(e.size / 1024)} KB`)));
			}
			if (!dir.entries.length) list.appendChild(h("div", { class: "muted", style: "padding:.5rem" }, "Nothing here yet."));
		} catch (err) { list.appendChild(h("div", { class: "card warn" }, (err as Error).message)); }
		body.appendChild(list);
	};
	if (open) void fileView(body, open, () => host.navigate(routes.list));
	else void show(root);
	return el;
}

// VIEW_CAP: a file larger than this is offered as a download only.
const VIEW_CAP = 2 * 1024 * 1024;
const PICTURE = /\.(png|jpe?g|gif|webp)$/i;

// fileView shows one file of the home: its name, a download, and what
// is in it. Markdown is rendered (by md.ts, as an answer is: the text
// is a bot's, so it becomes elements and text nodes, never markup), a
// picture is shown, other text stays text, and what is neither (or too
// large) is only offered as a download.
async function fileView(body: HTMLElement, path: string, back: () => void): Promise<void> {
	clear(body);
	const name = path.split("/").pop() || path;
	const content = h("div", { class: "file-content" }, h("span", { class: "spinner" }));
	// Until the file is in memory the download is the server's address;
	// after that the copy serves it: no second request.
	let saveFile = () => download(api.fileURL(path), name);
	const save = h("button", { type: "button", class: "file-download", onclick: () => saveFile() }, icon("download"), "Download");
	add(body, h("div", { class: "row file-view-head" }, h("button", { type: "button", class: "file-back", onclick: back }, "All files"), h("b", { class: "grow file-name" }, name), save),
		content);
	if (PICTURE.test(name)) {
		const img = h("img", { class: "file-picture", src: api.inlineImageURL(path), alt: name });
		content.replaceChildren(zoomable(img, () => ({ src: img.src, alt: name, save: { url: api.fileURL(path), name } })));
		return;
	}
	try {
		const file = await api.file(path);
		saveFile = () => saveBlob(file.blob, name);
		const text = file.blob.size <= VIEW_CAP ? await file.blob.text() : null;
		content.replaceChildren(fileBody(name, text));
	} catch (err) {
		content.replaceChildren(h("div", { class: "card warn" }, (err as Error).message));
	}
}

// fileBody is the content of a file as the viewer shows it; text null:
// too large to show.
function fileBody(name: string, text: string | null): HTMLElement {
	if (text === null || text.includes("\u0000")) return h("div", { class: "muted file-binary" }, "This file is not shown here. Download it to open it.");
	if (/\.(md|markdown)$/i.test(name)) {
		const md = h("div", { class: "md file-md" });
		md.appendChild(renderMarkdown(text));
		return md;
	}
	return h("pre", { class: "file-text" }, text);
}

// --- shared links ---

// sharesPage lists the public links that are open, to copy or revoke.
export function sharesPage(host: PageHost): HTMLElement {
	const { el, body } = page("Shared links", host, "#/");
	body.classList.add("shares-page");
	void sharesList(body);
	return el;
}
