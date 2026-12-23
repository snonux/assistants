// The server says when a list or the group room has changed
// (docs/API.md, "Changes"), so that what another device does shows here
// at once. The page's polls stay: for a server without this stream, for
// a connection that is gone, and as the pace at which it is opened again.

import { api } from "./api.js";

const SILENCE = 60000; // the server says something every 25 seconds

let socket: WebSocket | null = null;
let heard = 0;

export interface Listener { lists(): void; group(): void }

// follow connects unless it is connected, and closes a connection that
// is dead without the browser knowing. Called again and again, by the
// page's refresh timer.
export function follow(on: Listener, now = Date.now()): void {
	if (socket && now - heard < SILENCE) return;
	socket?.close();
	const ws = new WebSocket(api.eventsURL());
	socket = ws;
	heard = now;
	ws.onmessage = (ev) => {
		if (socket !== ws) return;
		heard = Date.now();
		const rec = JSON.parse(ev.data as string) as { type: string; changes?: { what: string; bot?: string }[] };
		// "listening": nothing is missed from now on, so all is loaded once.
		const all = rec.type === "listening";
		const changes = rec.changes ?? [];
		if (all || changes.some((c) => c.what !== "group")) on.lists();
		if (all || changes.some((c) => c.what === "group")) on.group();
	};
	ws.onclose = () => { if (socket === ws) socket = null; };
}

// oneAtATime runs fn, and once more when it was asked for meanwhile: the
// answer under way may be older than the change that asked.
export function oneAtATime(fn: () => Promise<void>): () => void {
	let busy = false, again = false;
	return () => {
		if (busy) { again = true; return; }
		busy = true;
		void (async () => {
			try {
				do {
					again = false;
					await fn();
				} while (again);
			} finally {
				busy = false;
			}
		})();
	};
}
