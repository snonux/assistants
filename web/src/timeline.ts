import { api, type SyncStatus, type SyncVersions } from "./api.js";
import { add, clear, h } from "./dom.js";

export function displayTime(utc: string): string {
	if (!utc || utc.startsWith("0001-")) return "Never";
	const time = new Date(utc);
	if (Number.isNaN(time.valueOf())) return "Unknown";
	return time.toLocaleString(undefined, { year: "numeric", month: "short", day: "numeric",
		hour: "2-digit", minute: "2-digit", second: "2-digit", fractionalSecondDigits: 3 });
}

export function syncSummary(s: SyncStatus): string {
	if (s.role === "off") return "Replication is off.";
	if (s.role === "peer") return "Peer · Schedules are paused. Review changes on the coordinator.";
	const state = s.running ? "Sync in progress" : s.offline ? "Last attempt failed" :
		s.deferred ? "Some changes are pending" : s.conflicts?.length ? "Review required" : "Coordinator";
	return [state, "Last contact  " + displayTime(s.last_contact), "Last completed pass  " + displayTime(s.last_sync),
		`Sent ${s.sent} · Received ${s.received} · Deferred ${s.deferred}`].join("\n");
}

type Action = (task: () => Promise<void>) => void;

function legacyChoices(v: SyncVersions): string[] {
	if (v.key.startsWith("upload/")) return [];
	const choices = [];
	if (v.local.hash) choices.push("local");
	if (v.remote.hash) choices.push("remote");
	if (v.local.hash && v.remote.hash && /^(chat|profile|memory)\//.test(v.key)) choices.push("edit");
	return choices;
}

function review(body: HTMLElement, id: string, v: SyncVersions, run: Action, load: () => Promise<void>): void {
	clear(body);
	const choices = v.choices ?? legacyChoices(v);
	const draft = h("textarea", {rows: 7, "aria-label": "Reviewed text"});
	draft.value = v.proposal ?? "";
	const chat = v.key.startsWith("chat/");
	const profile = v.key.startsWith("profile/");
	const submit = (choice: string) => run(async () => {
		if (!window.confirm("Apply this decision on both servers?")) return;
		await api.resolveSync(id, choice, choice === "edit" ? draft.value : "");
		await load();
	});
	add(body, h("button", {onclick: () => run(load)}, "Back"), h("h3", {}, v.key));
	if (!choices.length) {
		add(body, h("p", {}, "This object requires manual reconciliation."));
		return;
	}
	if (!chat && !profile && !v.key.startsWith("memory/")) {
		add(body, h("p", {}, "Check this record on both servers before choosing which copy to keep."));
	}
	for (const [title, side, text, hash] of [
		["Coordinator", "local", v.local_text, v.local.hash], ["Peer", "remote", v.remote_text, v.remote.hash]]) {
		add(body, h("h4", {}, title), hash && !text ? null : h("pre", {}, hash ? text : "Removed"),
			choices.includes(side) ? h("button", {onclick: () => submit(side)}, profile ? "Keep full profile from " + title : "Keep " + title) : null);
	}
	if (!choices.includes("edit")) return;
	add(body, h("h4", {}, v.proposal ? "Suggested draft · review before use" : "Your reconciliation"),
		h("p", {}, chat ? "Append a note to the coordinator chat and preserve the other history as a branch." :
			profile ? "Only personas are shown. Editing keeps the other coordinator profile fields." : "Replace the memory text on both servers."),
		draft, h("button", {onclick: () => submit("edit")}, "Apply reviewed text"));
}

export function showTimeline(): void {
	const dialog = h("dialog", {class: "sync-timeline"});
	const body = h("section");
	const error = h("p", {class: "error", role: "alert"});
	let busy = false;
	const run: Action = async task => {
		if (busy) return;
		busy = true;
		error.textContent = "";
		try { await task(); } catch (e) { error.textContent = (e as Error).message; }
		finally { busy = false; }
	};
	async function load(): Promise<void> {
		const s = await api.syncStatus();
		showSyncWarning(s.conflict_count ?? s.conflicts?.length ?? 0, s.role === "peer");
		clear(body);
		add(body, h("pre", {}, syncSummary(s)), h("button", {onclick: () => run(load)}, "Refresh"));
		if (s.role === "coordinator") {
			add(body, h("button", {disabled: s.running, onclick: () => run(async () => { await api.syncNow(); await load(); })}, "Sync now"));
		}
		for (const conflict of s.conflicts ?? []) {
			add(body, h("p", {}, h("button", {onclick: () => run(async () => {
				review(body, conflict.id, await api.reviewSync(conflict.id), run, load);
			})}, "Review " + conflict.key)));
		}
		if (!s.origin) { add(body, h("p", {}, "The server journal is disabled.")); return; }
		const t = await api.timeline();
		add(body, h("h3", {}, "Recent activity"), t.dropped ? h("p", {}, `Missing observations: ${t.dropped}`) : null);
		for (const e of t.events) {
			add(body, h("div", {}, h("time", {dateTime: e.recorded_at, title: e.recorded_at}, displayTime(e.recorded_at)),
				h("span", {title: e.chat}, e.kind + (e.duration_us ? " · " + (e.duration_us / 1000).toFixed(1) + " ms" : ""))));
		}
	}
	add(dialog, h("div", {class:"row"}, h("h2", {class:"grow"}, "Sync and timeline"),
		h("button", {onclick: () => dialog.close()}, "Close")), error, body);
	dialog.addEventListener("close", () => dialog.remove());
	document.body.appendChild(dialog);
	dialog.showModal();
	run(load);
}

// A successful count of zero is the only dismissal while signed in.
// Keep the warning outside both panes so mobile navigation cannot hide it.
export function syncWarning(count: number, peer: boolean): string {
	if (!(count > 0)) return "";
	const label = count === 1 ? "1 conflict" : count + " conflicts";
	return "Sync paused for " + label + " · " +
		(peer ? "Resolve on the coordinator" : "Review now");
}

export function showSyncWarning(count: number | undefined, peer: boolean): void {
	if (count === undefined) return;
	const text = syncWarning(count, peer);
	const current = document.querySelector(".sync-warning");
	if (!text) { current?.remove(); return; }
	if (current?.textContent === text) return;
	const button = h("button", {type: "button", onclick: () => showTimeline()}, text);
	const alert = h("div", {role: "alert", class: "sync-warning"}, button);
	if (current) current.replaceWith(alert);
	else document.body.prepend(alert);
}
