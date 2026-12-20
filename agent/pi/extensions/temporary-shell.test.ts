import { deepEqual, ok } from "node:assert/strict";
import { test } from "node:test";
import type { ExtensionAPI, UserBashEvent, UserBashEventResult } from "@earendil-works/pi-coding-agent";
import temporaryShell from "./temporary-shell.ts";

test("the temporary shell guard supplies a refusal for both user command modes", () => {
	let handler: ((event: UserBashEvent) => UserBashEventResult | undefined) | undefined;
	const pi = {
		on(event: string, callback: NonNullable<typeof handler>) {
			deepEqual(event, "user_bash");
			handler = callback;
		},
	} as unknown as ExtensionAPI;
	temporaryShell(pi);
	ok(handler);
	for (const excludeFromContext of [false, true]) {
		deepEqual(handler({ type: "user_bash", command: "true", excludeFromContext, cwd: "/tmp" }), {
			result: {
				output: "Shell commands are disabled in temporary chats.",
				exitCode: 126,
				cancelled: false,
				truncated: false,
			},
		});
	}
});
