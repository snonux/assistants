import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";

// Pi's user commands use the same event for RPC Bash and the ! and !!
// prefixes. Excluding the model tool alone does not affect that event.
export default function temporaryShell(pi: ExtensionAPI): void {
	pi.on("user_bash", () => ({
		result: {
			output: "Shell commands are disabled in temporary chats.",
			exitCode: 126,
			cancelled: false,
			truncated: false,
		},
	}));
}
