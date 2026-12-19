// Today's usage against the server's daily caps, in words: requests,
// tokens and, where the server knows it, money. Without a
// DOM, so that node can test it. The Android app's budget line
// (lib/ui/budget_line.dart) says the same in the same form.

import { shortCount } from "./transcript.js";

export interface Budget {
	// cost_usd: what the providers charged today, where they say (API
	// level 2); absent on an older server.
	usage: { requests: number; tokens: number; cost_usd?: number };
	limits: { requests: number; tokens: number; cost_usd?: number }; // 0: no cap
}

// WARN_FROM: the share of a cap from which the line turns amber.
export const WARN_FROM = 0.8;

// money writes dollars without needless zeros: $0.41, $5, $12.50.
export function money(usd: number): string {
	return `$${usd.toFixed(2).replace(/\.00$/, "")}`;
}

// budgetText: "Today: 212 of 3k requests · 4.1M of 30M tokens · $0.41
// of $5"; a figure without a cap stands alone ("212 requests"), and
// the money is only there when the server reports it.
export function budgetText(b: Budget): string {
	const part = (used: number, limit: number, what: string) =>
		limit > 0 ? `${shortCount(used)} of ${shortCount(limit)} ${what}` : `${shortCount(used)} ${what}`;
	const parts = [part(b.usage.requests, b.limits.requests, "requests"), part(b.usage.tokens, b.limits.tokens, "tokens")];
	const cost = b.usage.cost_usd, cap = b.limits.cost_usd ?? 0;
	if (cost !== undefined) parts.push(cap > 0 ? `${money(cost)} of ${money(cap)}` : money(cost));
	return `Today: ${parts.join(" · ")}`;
}

// budgetShare is how much of the day's budget is used, 0 to 1 and
// beyond: the fullest of the caps counts, because the first one
// reached stops the bots. 0 when nothing is capped.
export function budgetShare(b: Budget): number {
	const share = (used: number, limit: number) => (limit > 0 ? used / limit : 0);
	return Math.max(share(b.usage.requests, b.limits.requests), share(b.usage.tokens, b.limits.tokens),
		share(b.usage.cost_usd ?? 0, b.limits.cost_usd ?? 0));
}

// budgetLevel: "" while there is room, "warn" from 80 % of any cap,
// "full" when one is reached.
export function budgetLevel(b: Budget): "" | "warn" | "full" {
	const share = budgetShare(b);
	return share >= 1 ? "full" : share >= WARN_FROM ? "warn" : "";
}
