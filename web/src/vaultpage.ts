// The page of the saved logins (API level 6): list, add, change,
// delete. A password is typed here and sent once; the page keeps it
// nowhere (no draft, no storage, no log), empties the box after every
// request, and never gets one back: the server has no route for that.

import { api, type VaultEntry } from "./api.js";
import { NO_VAULT } from "./commands.js";
import { add, clear, confirmDialog, h, toast } from "./dom.js";
import { field, page, type PageHost } from "./pages.js";
import { checkForm, deleteText, OLD_SERVER, readOrigins, sentence, usedBy, VAULT_INTRO, VAULT_TITLE, vaultFields, type VaultForm } from "./vault.js";

export function vaultPage(host: PageHost): HTMLElement {
	const { el, body } = page(VAULT_TITLE, host, "#/");
	body.classList.add("vault-page");
	if (host.api < 6 || !host.vault) {
		// Reached by its address on a server without one: say why.
		body.appendChild(h("div", { class: "card warn vault-off" }, host.api < 6 ? OLD_SERVER : NO_VAULT));
		return el;
	}
	void drawList(body, host);
	return el;
}

async function drawList(body: HTMLElement, host: PageHost): Promise<void> {
	clear(body);
	let list: VaultEntry[];
	try {
		list = await api.vault();
	} catch (err) {
		body.appendChild(h("div", { class: "card warn" }, sentence((err as Error).message)));
		return;
	}
	const reload = () => { host.refreshLists(); void drawList(body, host); };
	const formAt = h("div", {});
	const open = (entry: VaultEntry | null) => { clear(formAt); formAt.appendChild(vaultForm(entry, () => clear(formAt), reload)); formAt.scrollIntoView({ block: "nearest" }); };
	add(body, h("p", { class: "muted" }, VAULT_INTRO),
		h("div", { class: "row" }, h("button", { type: "button", class: "primary vault-new", onclick: () => open(null) }, "Add a login")), formAt);
	if (!list.length) body.appendChild(h("div", { class: "muted vault-empty" }, "No saved logins yet."));
	for (const e of list) body.appendChild(entryCard(e, host, () => open(e), reload));
}

// entryCard is one login: everything but the password, which is
// nowhere on this page.
function entryCard(e: VaultEntry, host: PageHost, edit: () => void, reload: () => void): HTMLElement {
	const bots = usedBy(e.id, host.bots);
	const updated = new Date(e.updated).toLocaleDateString(undefined, { day: "numeric", month: "short", year: "numeric" });
	const remove = async () => {
		if (!(await confirmDialog(`Delete the saved login ${e.label}?`, deleteText(bots), "Delete"))) return;
		await api.deleteVaultEntry(e.id).then(() => toast(`The saved login ${e.label} is deleted.`), (err: Error) => toast(sentence(err.message)));
		reload();
	};
	return h("div", { class: "card vault-card", "data-vault": e.id },
		h("b", { class: "vault-card-label" }, e.label),
		h("div", { class: "vault-card-origins" }, ...e.origins.map((o) => h("div", { class: "vault-origin" }, o))),
		h("div", { class: "small muted" }, e.username ? `User name ${e.username} · ` : "", `Updated ${updated} · `, bots.length ? `Used by ${bots.join(", ")}` : "No bot uses it"),
		e.totp ? h("div", { class: "small muted" }, "One-time code configured") : null,
		e.notes ? h("div", { class: "small vault-card-notes" }, e.notes) : null,
		h("div", { class: "row end" },
			h("button", { type: "button", class: "vault-edit", onclick: edit }, "Edit"),
			h("button", { type: "button", class: "danger vault-delete", onclick: () => void remove() }, "Delete")));
}

// passwordBox is the write-only field. For a login that exists it is
// folded behind "Replace password": left alone, the stored one stays.
function passwordBox(editing: boolean): { el: HTMLElement; input: HTMLInputElement } {
	// new-password: a password manager offers to make one and does not
	// fill in the password of this site.
	const input = h("input", { type: "password", class: "vault-password", autocomplete: "new-password", maxlength: 1000, spellcheck: false, autocapitalize: "off" });
	if (!editing) return { el: field("Password", input, "Typed into the site's sign-in form by the server. Nothing shows it again."), input };
	const wrap = field("New password", input, "Leave it empty to keep the stored one.");
	wrap.classList.add("hidden");
	const replace = h("button", { type: "button", class: "vault-replace", onclick: () => { wrap.classList.remove("hidden"); replace.classList.add("hidden"); input.focus(); } }, "Replace password");
	return { el: h("div", {}, h("div", { class: "field" }, h("div", { class: "label" }, "Password"), h("div", { class: "row" }, h("span", { class: "muted" }, "Stored. It cannot be shown."), replace)), wrap), input };
}

function totpBox(configured: boolean) {
	const input = h("input", { type: "password", class: "vault-totp-secret", autocomplete: "off", spellcheck: false, autocapitalize: "off" });
	const remove = h("input", { type: "checkbox", onchange: () => { input.disabled = remove.checked; if (remove.checked) input.value = ""; } });
	return {
		el: h("div", {}, field(configured ? "New one-time-code setup key" : "One-time-code setup key (optional)", input,
			configured ? "One-time code configured. Leave empty to keep it." : "Use the base32 setup key from the site."),
			configured ? h("label", {}, remove, " Remove one-time code") : null),
		value: () => remove.checked ? "" : input.value.trim() || undefined,
		clear: () => { input.value = ""; },
	};
}

// vaultForm is the form of a new login or of one that exists.
function vaultForm(entry: VaultEntry | null, close: () => void, saved: () => void): HTMLElement {
	const label = h("input", { type: "text", class: "vault-label", maxlength: 60, placeholder: "Gazette", autocomplete: "off" });
	label.value = entry?.label ?? "";
	const origins = h("textarea", { class: "vault-origins", rows: 2, placeholder: "https://example.org", spellcheck: false, autocapitalize: "off" });
	origins.value = (entry?.origins ?? []).join("\n");
	const username = h("input", { type: "text", class: "vault-username", maxlength: 200, autocomplete: "off", spellcheck: false, autocapitalize: "off" });
	username.value = entry?.username ?? "";
	const notes = h("textarea", { class: "vault-notes", rows: 2, maxlength: 2000 });
	notes.value = entry?.notes ?? "";
	const password = passwordBox(entry !== null);
	const totp = totpBox(entry?.totp === true);
	const error = h("div", { class: "error vault-error", role: "alert" });
	const warning = h("div", { class: "help vault-warning" });
	origins.addEventListener("input", () => (warning.textContent = readOrigins(origins.value).warning));
	const read = (): VaultForm => ({ label: label.value, origins: origins.value, username: username.value, password: password.input.value, notes: notes.value, totpSecret: totp.value() });
	const save = h("button", { type: "button", class: "primary vault-save", onclick: async () => {
		error.textContent = checkForm(read(), entry !== null);
		if (error.textContent) return;
		save.disabled = true;
		const fields = vaultFields(read());
		password.input.value = ""; // sent once, kept nowhere: whatever the answer
		totp.clear();
		try {
			await (entry ? api.putVaultEntry(entry.id, fields) : api.createVaultEntry(fields));
			toast(entry ? "Saved." : `The saved login ${fields.label} is ready. Allow it for a bot in the bot's settings.`);
			saved();
		} catch (err) {
			error.textContent = `${sentence((err as Error).message)}${fields.password ? " Type the password again." : ""}${fields.totp_secret ? " Type the setup key again." : ""}`;
			save.disabled = false;
		}
	} }, entry ? "Save" : "Add login");
	return h("div", { class: "card vault-form" }, h("h2", {}, entry ? `Edit ${entry.label}` : "New login"),
		field("Label", label, "What you and the bot call it."),
		field("Sites", origins, "One per line, up to five. Only the site itself: an address with a path is cut down to it. The login is typed into exactly these sites and no look-alike. If the site redirects to another host, add that host too."), warning,
		field("User name", username), password.el, totp.el, field("Notes", notes, "For you: what it is for, when it was last changed at the site."), error,
		h("div", { class: "row end" }, h("button", { type: "button", class: "vault-cancel", onclick: () => { password.input.value = ""; totp.clear(); close(); } }, "Cancel"), save));
}
