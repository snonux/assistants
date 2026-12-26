// The web app uses same-origin HTTP, cookies and sockets. Switch the
// whole page, leaving the old chat URL and credentials behind.
import { add, h } from "./dom.js";

const key = "assistants.backends";
type Servers = { primary: string; secondary: string };

export function serverOrigin(input: string): string {
	const text = input.trim();
	if (!text) return "";
	const url = new URL(text.includes("://") ? text : "https://" + text);
	if (!["https:", "http:"].includes(url.protocol) || url.username || url.password ||
		url.pathname !== "/" || url.search || url.hash || /[?#\\]/.test(text)) {
		throw new Error("Enter only a server address, without credentials, path, query or fragment.");
	}
	return url.origin;
}

function readServers(): Servers {
	try {
		const saved = JSON.parse(localStorage.getItem(key) ?? "null");
		// Before it was called secondary, the second address was saved as "fallback".
		const secondary = saved?.secondary ?? saved?.fallback;
		if (typeof saved?.primary === "string" && typeof secondary === "string") return { primary: saved.primary, secondary };
	} catch { /* Storage may be disabled. */ }
	return { primary: location.origin, secondary: "" };
}

export function backendButton(): HTMLButtonElement {
	return h("button", { type: "button", onclick: () => showServers() }, "Switch server");
}

export function showServers(signedIn = false): void {
	const saved = readServers();
	const dialog = h("dialog", { class: "confirm" });
	const primary = h("input", { value: saved.primary, autocomplete: "off", placeholder: "https://…" });
	const secondary = h("input", { value: saved.secondary, autocomplete: "off", placeholder: "https://…" });
	const error = h("p", { class: "error", role: "alert" });
	const done = () => { dialog.close(); dialog.remove(); };
	function save(which?: keyof Servers): void {
		try {
			const servers = { primary: serverOrigin(primary.value), secondary: serverOrigin(secondary.value) };
			if (which && !servers[which]) throw new Error("Enter the server address first.");
			try {
				localStorage.setItem(key, JSON.stringify(servers));
			} catch {
				if (!which) throw new Error("Browser storage is disabled.");
			}
			done();
			if (which && servers[which] !== location.origin) location.assign(servers[which] + "/");
		} catch (e) {
			error.textContent = (e as Error).message;
		}
	}
	add(dialog, h("h2", {}, "Switch server"), h("p", {}, "Current server: ", location.origin),
		h("p", { class: "muted" }, "Addresses are saved in this browser on this site. Sign in on the other server with the same password."),
		h("label", {}, "Primary server", primary), h("button", { onclick: () => save("primary") }, "Open primary"),
		h("label", {}, "Secondary server", secondary), h("button", { onclick: () => save("secondary") }, "Open secondary"),
		signedIn ? h("button", { onclick: async () => {
			done();
			(await import("./timeline.js")).showTimeline();
		} }, "Sync and timeline") : null,
		error, h("div", { class: "row end" }, h("button", { onclick: done }, "Cancel"),
			h("button", { class: "primary", onclick: () => save() }, "Save")));
	dialog.addEventListener("cancel", done);
	document.body.appendChild(dialog);
	dialog.showModal();
}
