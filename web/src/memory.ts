// A bot's memory files, as the editor changes them. The bot writes
// these files too, so every write names the version it is based on
// ("if", docs/API.md) and the server refuses it when the file has moved
// on. Nothing here touches the DOM: node tests it with a fake fetch.

import { api, ApiError, type MemoryFile } from "./api.js";

export const INDEX = "MEMORY.md";

// precondition is the "if" of a write: the version that was loaded, or
// "new" for a file the editor believes does not exist. (An empty "if"
// would switch the check off.)
export function precondition(file: MemoryFile | undefined): string {
	return file?.version || "new";
}

export function isConflict(err: unknown): boolean {
	return err instanceof ApiError && err.status === 409 && err.code === "conflict";
}

// indexLine is the index entry of a topic file.
export function indexLine(short: string, about: string): string {
	const name = short.replace(/\.md$/, "");
	return `- [${name}](memory/${name}.md): ${about || name}`;
}

export function withIndexLine(index: string, line: string): string {
	return `${index.trimEnd()}\n${line}\n`.trimStart();
}

// withoutIndexLine drops the lines that link to one topic file. The
// link target is matched whole: deleting family.md must leave the line
// of extended-family.md alone.
export function withoutIndexLine(index: string, short: string): string {
	const target = `(memory/${short})`;
	return index.split("\n").filter((l) => !l.includes(target)).join("\n");
}

// updateIndex applies a change to the index as it is on the server now,
// not as it was when the page was loaded. If the bot writes between the
// read and the write, the server says so and the change is applied to
// the newer text: a change of one line merges by itself.
export async function updateIndex(bot: string, change: (content: string) => string): Promise<void> {
	for (let attempt = 0; ; attempt++) {
		const index = (await api.memory(bot)).find((f) => f.name === INDEX);
		const before = index?.content ?? "";
		const after = change(before);
		if (after === before) return;
		try {
			await api.putMemory(bot, { name: INDEX, content: after, if: precondition(index) });
			return;
		} catch (err) {
			if (!isConflict(err) || attempt >= 3) throw err;
		}
	}
}

// current reads one file as it is on the server now; a file that is
// gone comes back empty and without a version.
export async function current(bot: string, name: string): Promise<MemoryFile> {
	return (await api.memory(bot)).find((f) => f.name === name) ?? { name, content: "" };
}
