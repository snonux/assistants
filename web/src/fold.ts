// The <details> of a drawn message across its redraws.

// keepOpen carries over to a redrawn item what the user opened or
// closed, so that a result being read does not snap shut with the next
// token, nor a worklog that was closed spring open. Only the user's own
// choice is carried: a worklog that stood open because the answer was
// being written (data-live) folds when the answer is complete.
export function keepOpen(old: HTMLElement | undefined, fresh: HTMLElement): void {
	if (!old) return;
	const chosen = new Map<string, boolean>();
	for (const d of old.querySelectorAll("details")) {
		if (d.open !== (d.dataset.live !== undefined)) chosen.set(d.dataset.fold ?? "", d.open);
	}
	for (const d of fresh.querySelectorAll("details")) {
		const open = chosen.get(d.dataset.fold ?? "");
		if (open !== undefined) d.open = open;
	}
}
