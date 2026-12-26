// The browser part of the bot form (API level 6): the switch, what the
// browser may send without asking, the domains that needs, and which
// saved logins the bot may use. The same for a new bot and for one
// that exists, like the rest of the form.

import { api, type Bot, type VaultEntry } from "./api.js";
import { NO_BROWSER, NO_VAULT } from "./commands.js";
import { add, clear, h } from "./dom.js";
import { addDomain, ALLOW_ALL_WARNING, browserFields, OLD_SERVER, SUBMIT_CHOICES, VAULT_TITLE } from "./vault.js";

// What the section needs to know of the server (PageHost has it).
export interface BrowserHost {
	api: number;
	browser: boolean;
	browserOff: string; // the server's sentence while it has no browser
	vault: boolean;
}

export interface BrowserSection {
	el: HTMLElement;
	// value is what a save sends: nothing where the server has no
	// browser (the stored values stay as they are).
	value(): Partial<Bot>;
}

// browserSection builds the part. Where the server cannot serve it the
// switch is shown all the same, unmovable, with the reason: a setting
// that is silently not there looks like a broken page.
export function browserSection(draft: Partial<Bot>, host: BrowserHost): BrowserSection {
	const off = host.api < 6 ? OLD_SERVER : host.browser ? "" : host.browserOff || NO_BROWSER;
	const box = h("input", { type: "checkbox", class: "bot-browser", disabled: off !== "" });
	// Older saved profiles can lack this field. Only a new draft opts in.
	box.checked = (draft.browser ?? !draft.id) && !off;
	const hint = off || "It can open pages that need JavaScript, click, fill forms, download files and take screenshots. Sending needs your yes in the chat, unless you allow it below.";
	const more = h("div", { class: "browser-more" });
	const policy = submitPolicy(draft.browser_submit ?? "ask", () => drawMore());
	const domains = domainEditor(draft.browser_domains ?? []);
	const logins = loginPicker(draft.vault ?? [], host);
	const drawMore = () => {
		more.classList.toggle("hidden", !box.checked);
		domains.el.classList.toggle("hidden", policy.value() !== "allow-domains");
	};
	box.addEventListener("change", drawMore);
	add(more, policy.el, domains.el, logins.el);
	drawMore();
	const el = h("div", { class: "field browser-field" }, h("div", { class: "label" }, "Browser"),
		h("div", { class: "checks" }, h("label", { class: off ? "muted" : "" }, box, h("span", {}, h("b", {}, "May use a browser"), " ", h("span", { class: "bot-browser-hint" }, hint)))), more);
	return { el, value: () => (off ? {} : browserFields(box.checked, policy.value(), domains.value(), logins.value())) };
}

function submitPolicy(chosen: string, changed: () => void): { el: HTMLElement; value(): string } {
	const name = `submit-${Math.random().toString(36).slice(2)}`;
	const warning = h("div", { class: "browser-warning", role: "note" }, ALLOW_ALL_WARNING);
	const radios = SUBMIT_CHOICES.map((c) => {
		const r = h("input", { type: "radio", name, value: c.id, class: `bot-submit bot-submit-${c.id}` });
		r.checked = c.id === (SUBMIT_CHOICES.some((x) => x.id === chosen) ? chosen : "ask");
		return r;
	});
	const value = () => radios.find((r) => r.checked)?.value ?? "ask";
	const draw = () => { warning.classList.toggle("hidden", value() !== "allow-all"); changed(); };
	for (const r of radios) r.addEventListener("change", draw);
	const el = h("fieldset", { class: "browser-submit" }, h("legend", {}, "Sending forms and data"),
		h("div", { class: "checks" }, ...SUBMIT_CHOICES.map((c, n) => h("label", {}, radios[n]!, h("span", {}, h("b", {}, c.label), ` ${c.help}`)))), warning);
	warning.classList.toggle("hidden", value() !== "allow-all");
	return { el, value };
}

// domainEditor is the list of hosts for "Allow the listed domains":
// one box to add, each host a chip with its own remove button.
function domainEditor(start: string[]): { el: HTMLElement; value(): string[] } {
	let list = [...start];
	const chips = h("div", { class: "chips browser-domains" });
	const error = h("div", { class: "help browser-domain-error", role: "alert" });
	const input = h("input", { type: "text", class: "browser-domain-input", placeholder: "example.org", "aria-label": "Domain to allow", autocapitalize: "off", spellcheck: false });
	const draw = () => {
		clear(chips);
		if (!list.length) chips.appendChild(h("span", { class: "muted small" }, "No domains yet: every send is asked."));
		for (const d of list) {
			chips.appendChild(h("span", { class: "chip browser-domain" }, d,
				h("button", { type: "button", class: "chip-remove", "aria-label": `Remove ${d}`, onclick: () => { list = list.filter((x) => x !== d); draw(); } }, "×")));
		}
	};
	const take = () => {
		const next = addDomain(list, input.value);
		error.textContent = next.error;
		if (next.error) return;
		list = next.list;
		input.value = "";
		draw();
	};
	input.addEventListener("keydown", (e) => { if (e.key === "Enter") { e.preventDefault(); take(); } });
	draw();
	const el = h("div", { class: "browser-domains-field" }, h("div", { class: "label" }, "Domains that need no confirmation"), chips,
		h("div", { class: "row" }, input, h("button", { type: "button", class: "browser-domain-add", onclick: take }, "Add")), error);
	// What is still in the box when the form is saved counts as added.
	return { el, value: () => { if (input.value.trim()) take(); return list; } };
}

// loginPicker lists the saved logins with a box each. The list is
// asked from the vault; an id the bot has that the vault no longer
// lists is dropped by the server, and here simply not shown.
function loginPicker(start: string[], host: BrowserHost): { el: HTMLElement; value(): string[] } {
	const chosen = new Set(start);
	const list = h("div", { class: "checks browser-logins" });
	const manage = h("a", { class: "vault-link small", href: "#/vault" }, `Manage ${VAULT_TITLE.toLowerCase()}`);
	const el = h("div", { class: "browser-logins-field" }, h("div", { class: "label" }, "Saved logins it may use"), list, host.vault ? manage : null);
	if (!host.vault) {
		list.appendChild(h("span", { class: "muted small" }, NO_VAULT));
		return { el, value: () => [...chosen] };
	}
	api.vault().then((entries) => drawLogins(list, entries, chosen), (err: Error) => list.appendChild(h("span", { class: "muted small" }, err.message)));
	return { el, value: () => [...chosen] };
}

function drawLogins(list: HTMLElement, entries: VaultEntry[], chosen: Set<string>): void {
	if (!entries.length) list.appendChild(h("span", { class: "muted small" }, "No saved logins yet."));
	for (const e of entries) {
		const box = h("input", { type: "checkbox", class: "bot-login", value: e.id });
		box.checked = chosen.has(e.id);
		box.addEventListener("change", () => (box.checked ? chosen.add(e.id) : chosen.delete(e.id)));
		list.appendChild(h("label", {}, box, h("span", {}, h("b", {}, e.label), ` ${e.origins.join(", ")}${e.username ? ` · ${e.username}` : ""}`)));
	}
}
