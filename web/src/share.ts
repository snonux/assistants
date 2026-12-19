// The public page of a share, /s/<id>: loads the share's data without
// credentials and draws it (sharepage.ts). The server sends this page
// with a strict policy: scripts and styles from itself only, no
// connection to anywhere else.

import { FAILED, GONE, isShare, renderNotice, renderShare, shareID } from "./sharepage.js";

async function show(): Promise<void> {
	const root = document.querySelector<HTMLElement>("#share");
	if (!root) return;
	const id = shareID(location.pathname);
	let page: HTMLElement;
	try {
		// "omit": a signed-in owner's cookie has no business here either.
		const res = id ? await fetch(`/s/${id}/data.json`, { credentials: "omit" }) : null;
		const data: unknown = res?.ok ? await res.json() : null;
		if (isShare(data)) {
			document.title = data.title || "Shared conversation";
			page = renderShare(data, id);
		} else {
			// Gone (404, expired, revoked) or a server in trouble (5xx).
			page = renderNotice(!res || res.status < 500 ? GONE : FAILED);
		}
	} catch {
		page = renderNotice(FAILED); // no network, or no JSON
	}
	root.replaceChildren(page);
}

void show();
