// The saved logins (API level 6) and the browser settings of a bot:
// what the forms check before they ask the server, and their words.
// No DOM here; vaultpage.ts and botbrowser.ts draw. The server checks
// everything again and its sentence is what a refusal shows.

import type { Bot, VaultFields } from "./api.js";

export const VAULT_TITLE = "Saved logins";
export const VAULT_INTRO = "A saved login is a site, a user name and a password. A bot uses the ones you allow it in its settings, only in its browser, and only after you said yes in the chat. A password can be set and replaced here; nothing shows it again.";
export const MAX_ORIGINS = 5;
export const MAX_LABEL = 60;
export const MAX_DOMAINS = 50;
export const OLD_SERVER = "The server is older than 0.5.0: it has no browser and keeps no saved logins.";

// The ways a bot's browser may send what it typed (browser_submit).
export const SUBMIT_CHOICES: { id: string; label: string; help: string }[] = [
	{ id: "ask", label: "Ask every time", help: "You confirm every form and every request that sends data." },
	{ id: "allow-domains", label: "Allow the listed domains", help: "Sends to the sites listed below (and their subdomains) go through; everything else is asked." },
	{ id: "allow-all", label: "Allow everything", help: "Nothing is asked." },
];
export const ALLOW_ALL_WARNING = "The bot may send anything it typed to any site without asking.";

// sentence makes a server's error fit to stand alone: a capital first
// letter and a full stop ("a login needs a password").
export function sentence(message: string): string {
	const m = message.trim();
	if (!m) return "";
	return m.charAt(0).toUpperCase() + m.slice(1) + (/[.!?]$/.test(m) ? "" : ".");
}

export interface Origins {
	origins: string[];
	error: string; // why the list cannot be sent, "" when it can
	warning: string; // what the person should know before saving
}

// readOrigins reads the sites of a login as they were typed: one per
// line (commas and blanks separate too). Each is cut down to scheme,
// host and port, as the server does; "example.org" means https. An
// http site is let through with a warning: the server allows it, and
// the password then travels unencrypted.
export function readOrigins(text: string): Origins {
	const out: string[] = [];
	let warning = "";
	for (const raw of text.split(/[\s,]+/).filter(Boolean)) {
		const o = originOf(raw);
		if (!o) return { origins: [], error: `"${raw}" is not a site like https://example.org.`, warning: "" };
		if (o.startsWith("http://")) warning = `${o} is not encrypted (http): the password would be sent in the clear. Use https where the site has it.`;
		if (!out.includes(o)) out.push(o);
	}
	if (!out.length) return { origins: [], error: "A login needs the site it is for, like https://example.org.", warning: "" };
	if (out.length > MAX_ORIGINS) return { origins: [], error: `A login is for at most ${MAX_ORIGINS} sites.`, warning: "" };
	return { origins: out, error: "", warning };
}

function originOf(raw: string): string {
	if (raw.includes("*")) return "";
	try {
		const u = new URL(raw.includes("://") ? raw : `https://${raw}`);
		if ((u.protocol !== "http:" && u.protocol !== "https:") || !u.hostname || u.username || u.password) return "";
		return u.origin;
	} catch {
		return "";
	}
}

export interface VaultForm {
	label: string;
	origins: string;
	username: string;
	password: string;
	notes: string;
	totpSecret?: string;
}

// checkForm is the first thing wrong with the form, "" when it can be
// sent. A new login needs a password; a change may leave it empty.
export function checkForm(f: VaultForm, editing: boolean): string {
	if (!f.label.trim()) return "A login needs a label.";
	if (f.label.trim().length > MAX_LABEL) return `The label has at most ${MAX_LABEL} characters.`;
	const o = readOrigins(f.origins);
	if (o.error) return o.error;
	if (!editing && !f.password) return "A login needs a password.";
	return "";
}

// vaultFields is what the form sends. The password is in it only when
// one was typed: absent, the server keeps the stored one.
export function vaultFields(f: VaultForm): VaultFields {
	const fields: VaultFields = { label: f.label.trim(), origins: readOrigins(f.origins).origins, username: f.username.trim(), notes: f.notes.trim() };
	if (f.password) fields.password = f.password;
	if (f.totpSecret !== undefined) fields.totp_secret = f.totpSecret;
	return fields;
}

// usedBy are the names of the bots that may use a login.
export function usedBy(id: string, bots: Pick<Bot, "name" | "vault">[]): string[] {
	return bots.filter((b) => (b.vault ?? []).includes(id)).map((b) => b.name);
}

// deleteText is the second line of the question before a delete.
export function deleteText(names: string[]): string {
	return names.length ? `These bots lose it: ${names.join(", ")}.` : "No bot uses it.";
}

const HOST = /^[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?$/;

// readDomain reads one host for "Allow the listed domains". A whole
// address is cut down to its host (a person pastes what the address
// bar shows); a wildcard is refused: subdomains are covered already.
export function readDomain(raw: string): { domain: string; error: string } {
	const typed = raw.trim().toLowerCase();
	if (!typed) return { domain: "", error: "" };
	if (typed.includes("*")) return { domain: "", error: "No wildcards: example.org covers its subdomains too." };
	const host = typed.replace(/^[a-z][a-z0-9+.-]*:\/\//, "").replace(/[/?#].*$/, "").replace(/:\d+$/, "").replace(/^[^@]*@/, "");
	return HOST.test(host) ? { domain: host, error: "" } : { domain: "", error: `"${raw.trim()}" is not a host name like example.org.` };
}

// addDomain puts a host into the list, once, up to the server's limit.
export function addDomain(list: string[], raw: string): { list: string[]; error: string } {
	const { domain, error } = readDomain(raw);
	if (error || !domain) return { list, error };
	if (list.includes(domain)) return { list, error: "" };
	if (list.length >= MAX_DOMAINS) return { list, error: `At most ${MAX_DOMAINS} domains.` };
	return { list: [...list, domain], error: "" };
}

// browserFields is the browser part of a bot's profile as the form
// holds it. The domains and the logins are sent whatever the switch
// says: switching the browser off and on again loses nothing.
export function browserFields(on: boolean, submit: string, domains: string[], logins: string[]): Partial<Bot> {
	return { browser: on, browser_submit: SUBMIT_CHOICES.some((c) => c.id === submit) ? submit : "ask", browser_domains: domains, vault: logins };
}
