// Today's usage against the server's daily caps, in words. Without a
// DOM, so that node can test it. The Android app's budget line
// (lib/ui/budget_line.dart) says the same in the same form.

import { shortCount } from "./transcript.js";

export interface Budget {
	usage: { requests: number; tokens: number };
	limits: { requests: number; tokens: number }; // 0: no cap
}

// WARN_FROM: the share of a cap from which the line turns amber.
export const WARN_FROM = 0.8;

// budgetText: "Today: 212 of 3k requests · 4.1M of 30M tokens"; a
// figure without a cap stands alone ("212 requests").
export function budgetText(b: Budget): string {
	const part = (used: number, limit: number, what: string) =>
		limit > 0 ? `${shortCount(used)} of ${shortCount(limit)} ${what}` : `${shortCount(used)} ${what}`;
	return `Today: ${part(b.usage.requests, b.limits.requests, "requests")} · ${part(b.usage.tokens, b.limits.tokens, "tokens")}`;
}

// budgetShare is how much of the day's budget is used, 0 to 1 and
// beyond: the fuller of the two caps counts, because the first one
// reached stops the bots. 0 when nothing is capped.
export function budgetShare(b: Budget): number {
	const share = (used: number, limit: number) => (limit > 0 ? used / limit : 0);
	return Math.max(share(b.usage.requests, b.limits.requests), share(b.usage.tokens, b.limits.tokens));
}

// budgetLevel: "" while there is room, "warn" from 80 % of either cap,
// "full" when one is reached.
export function budgetLevel(b: Budget): "" | "warn" | "full" {
	const share = budgetShare(b);
	return share >= 1 ? "full" : share >= WARN_FROM ? "warn" : "";
}
