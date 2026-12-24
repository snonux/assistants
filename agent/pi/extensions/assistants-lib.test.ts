// Run with: node --test agent/pi/extensions/assistants-lib.test.ts
// (Node 22.18+ strips TypeScript types natively.) `go test ./...` runs
// it too, through internal/skeleton.
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, rmSync, symlinkSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import {
	aspectOf,
	browserArgs,
	browserSchema,
	browserStatus,
	dateStamp,
	deepQuestion,
	deepRequest,
	DEEP_WEB_CAP,
	fetchCap,
	homeFile,
	imageDone,
	imageFailed,
	imageFile,
	IMAGE_TYPES,
	isMemoryPath,
	planItems,
	Research,
	slug,
	sourceLimit,
	temporaryFile,
	temporaryWriteAllowed,
	strayCitations,
	WEB_CAP,
	whoLine,
} from "./assistants-lib.ts";

const agentDir = join(dirname(fileURLToPath(import.meta.url)), "..", "..");

test("temporary artifacts use a chat's workspace and keep existing links inside it", () => {
	const cwd = mkdtempSync(join(tmpdir(), "assistants-workspace-"));
	try {
		assert.ok(temporaryWriteAllowed(cwd, "images/drawing.png"));
		assert.ok(temporaryWriteAllowed(cwd, "~/note.txt"));
		assert.equal(temporaryWriteAllowed(cwd, "../kept.txt"), false);
		symlinkSync("../kept.txt", join(cwd, "link"));
		assert.equal(temporaryWriteAllowed(cwd, "link"), false);
		assert.deepEqual(temporaryFile("chat-a", cwd, "images/drawing.png"),
			{ path: "temporary/chat-a/images/drawing.png", name: "drawing.png" });
		assert.equal(temporaryFile("chat-a", cwd, "../kept.txt"), null);
	} finally {
		rmSync(cwd, { recursive: true, force: true });
	}
});

test("slug: short, ASCII, never empty", () => {
	assert.equal(slug("A red bicycle, leaning on a white wall in Paris!", "picture"), "a-red-bicycle-leaning-on-a");
	assert.equal(slug("Çà et là: über Straßen", "x"), "ca-et-la-uber-stra-en");
	assert.equal(slug("…!?", "picture"), "picture");
	assert.equal(slug("../../etc/passwd", "x"), "etc-passwd");
	assert.ok(slug("a".repeat(200), "x").length <= 200);
	assert.equal(slug(`${"word ".repeat(3)}${"y".repeat(60)}`, "x"), "word-word-word");
});

test("dateStamp", () => {
	assert.equal(dateStamp(new Date(2026, 11, 9, 23, 59)), "2026-12-09");
});

test("aspectOf forgives spelling and falls back to a square", () => {
	assert.deepEqual(aspectOf(undefined), { aspect: "square", note: "" });
	assert.deepEqual(aspectOf(" Wide "), { aspect: "wide", note: "" });
	assert.deepEqual(aspectOf("16:9"), { aspect: "wide", note: "" });
	assert.deepEqual(aspectOf("vertical"), { aspect: "portrait", note: "" });
	const odd = aspectOf("8192x8192");
	assert.equal(odd.aspect, "square");
	assert.match(odd.note, /not one of square, landscape, portrait, wide, tall/);
	assert.equal(aspectOf(42).aspect, "square");
});

test("imageFile: images/<date>-<slug>.<ext>, numbered when taken", () => {
	const taken = new Set<string>();
	const has = (n: string) => taken.has(n);
	assert.equal(imageFile("A red bicycle", "2026-12-19", "jpg", has), "images/2026-12-19-a-red-bicycle.jpg");
	taken.add("images/2026-12-19-a-red-bicycle.jpg");
	assert.equal(imageFile("A red bicycle", "2026-12-19", "jpg", has), "images/2026-12-19-a-red-bicycle-2.jpg");
	taken.add("images/2026-12-19-a-red-bicycle-2.jpg");
	assert.equal(imageFile("A red bicycle", "2026-12-19", "jpg", has), "images/2026-12-19-a-red-bicycle-3.jpg");
	assert.equal(imageFile("???", "2026-12-19", "png", has), "images/2026-12-19-picture.png");
	assert.deepEqual(IMAGE_TYPES, { "image/png": "png", "image/jpeg": "jpg" });
});

test("imageFile: named after what is on the picture, not after how it is made", () => {
	const name = (prompt: string) => imageFile(prompt, "2026-12-24", "jpg", () => false).slice("images/2026-12-24-".length, -".jpg".length);
	assert.equal(name("A high quality, detailed photograph of a red bicycle leaning on a wall"), "a-red-bicycle-leaning-on-a");
	assert.equal(name("A photo-realistic close-up shot of Çà, the cat"), "ca-the-cat");
	assert.equal(name("Watercolor painting showing two boats"), "two-boats");
	// The words are cut only as an opening, and only before "of".
	assert.equal(name("A girl holding a picture of her cat"), "a-girl-holding-a-picture-of");
	assert.equal(name("A clear glass of water"), "a-clear-glass-of-water");
	assert.equal(name("A picture frame"), "a-picture-frame");
	assert.equal(name("A beautiful photograph of"), "a-beautiful-photograph-of");
	assert.equal(name("A photo of …"), "a-photo-of");
});

test("the image result tells the model what to say next", () => {
	const text = imageDone("images/2026-12-19-a-red-bicycle.jpg", "");
	assert.match(text, /^Saved as images\/2026-12-19-a-red-bicycle\.jpg\./);
	assert.match(text, /The picture is shown to the user\. Describe it in one sentence, from what you asked for \(you have not seen it\); do not repeat the file path\.$/);
});

test("image errors are the proxy's plain words, with what to do", () => {
	const cap = imageFailed(429, JSON.stringify({ error: { code: "image_limit", message: "The daily limit of 20 pictures is used up. New pictures can be made again after midnight UTC (in 5 h 12 min)." } }));
	assert.match(cap, /^No picture was made\. The daily limit of 20 pictures is used up\. .*in 5 h 12 min\)\. Tell the user; do not try again/);
	assert.match(imageFailed(403, "<html>"), /switched off/);
	assert.match(imageFailed(502, ""), /HTTP 502/);
});

test("homeFile: paths for the clients, only inside the home, not memory", () => {
	const home = "/home/agent";
	const cwd = "/home/agent/bots/b1";
	assert.deepEqual(homeFile(home, cwd, "research/2026-12-19-x.md"), { path: "bots/b1/research/2026-12-19-x.md", name: "2026-12-19-x.md" });
	assert.deepEqual(homeFile(home, cwd, "/home/agent/bots/b1/notes.txt"), { path: "bots/b1/notes.txt", name: "notes.txt" });
	assert.deepEqual(homeFile(home, cwd, "@draft.md"), { path: "bots/b1/draft.md", name: "draft.md" });
	assert.equal(homeFile(home, cwd, "../../../etc/passwd"), null);
	assert.equal(homeFile(home, cwd, "/tmp/x"), null);
	assert.equal(homeFile(home, cwd, "MEMORY.md"), null);
	assert.equal(homeFile(home, cwd, "memory/family.md"), null);
	assert.equal(homeFile(home, cwd, 7), null);
	assert.equal(homeFile("", cwd, "x.md"), null);
});

test("isMemoryPath: the memory of this bot and of the others, however it is written", () => {
	const home = "/home/agent";
	const cwd = "/home/agent/bots/b1";
	for (const p of ["MEMORY.md", "./MEMORY.md", "memory/family.md", "memory", "memory/a/b.md", "@MEMORY.md", " memory/x.md ",
		"/home/agent/bots/b1/MEMORY.md", "research/../memory/x.md", "~/bots/b1/memory/x.md",
		"../b2/MEMORY.md", "/home/agent/bots/b2/memory/x.md", "memory.md"]) {
		assert.equal(isMemoryPath(home, cwd, p), true, p);
	}
	for (const p of ["notes.md", "research/MEMORY.md", "memory-of-rome.md", "memories/x.md", "/tmp/MEMORY.md",
		"/home/agent/uploads/x/MEMORY.md", "", "   "]) {
		assert.equal(isMemoryPath(home, cwd, p), false, p);
	}
	assert.equal(isMemoryPath(home, cwd, 7), false);
	assert.equal(isMemoryPath(home, cwd, undefined), false);
});

test("fetchCap: small pages in deep research, bounded always", () => {
	assert.equal(fetchCap(undefined, false), WEB_CAP);
	assert.equal(fetchCap(undefined, true), DEEP_WEB_CAP);
	assert.equal(fetchCap(20000, true), 20000);
	assert.equal(fetchCap("30000", false), 30000);
	assert.equal(fetchCap(10, true), 1000);
	assert.equal(fetchCap(10_000_000, true), WEB_CAP);
	assert.equal(fetchCap("lots", true), DEEP_WEB_CAP);
});

test("deepQuestion and sourceLimit", () => {
	assert.equal(deepQuestion("/deepresearch heat pumps in old houses"), "heat pumps in old houses");
	assert.equal(deepQuestion("  /deepresearch"), "");
	assert.equal(deepQuestion("/research heat pumps"), null);
	assert.equal(deepQuestion("what is /deepresearch?"), null);
	assert.equal(deepQuestion("/deepresearcher x"), null);
	assert.equal(deepQuestion("/deepresearch --depth 6 heat pumps in old houses"), "heat pumps in old houses");
	assert.deepEqual(deepRequest("/deepresearch --depth 6 heat pumps in old houses"), { question: "heat pumps in old houses", depth: 6 });
	assert.deepEqual(deepRequest("/deepresearch heat pumps --depth 8"), { question: "heat pumps", depth: 8 });
	assert.deepEqual(deepRequest("/deepresearch heat pumps in old houses"), { question: "heat pumps in old houses", depth: null });
	assert.equal(sourceLimit(undefined), 25);
	assert.equal(sourceLimit("6"), 6);
	assert.equal(sourceLimit("0"), 25);
	assert.equal(sourceLimit("9999"), 25);
});

test("a deep research run: the cap holds, every step names the next", () => {
	const run = new Research("Heat pumps in old houses?", 3, "2026-12-19");
	assert.match(run.reportFile, /^research\/2026-12-19-heat-pumps-in-old-houses-[a-f0-9]+\.md$/);
	assert.equal(run.notesFile, run.reportFile.replace(/\.md$/, "-notes.md"));
	assert.match(run.briefing(), /3 sources in total/);
	assert.ok(run.briefing().includes(run.reportFile));
	assert.equal(run.note("1. cost 2. noise"), "## Plan\n\n1. cost 2. noise\n\n");

	assert.ok(run.take("search"));
	assert.equal(run.status("search", "heat pump cost 2026"), "Searching source 1 of 3: heat pump cost 2026");
	assert.match(run.afterSearch(), /Web call 1 of 3 used\. Next: read the most useful result with web_fetch\./);

	assert.ok(run.take());
	assert.equal(run.status("fetch", "https://www.example.org/heat?x=1"), "Reading source 2 of 3: example.org");
	const first = run.addSource("https://www.example.org/heat?x=1", "  Heat pumps\n explained ");
	assert.deepEqual(first, { n: 1, url: "https://www.example.org/heat?x=1", title: "Heat pumps explained" });
	assert.match(run.afterFetch(first), /source \[1\]\. Next: call research_note .* 1 web calls left\./);
	assert.equal(run.note("They cost 12k."), "## [1] Heat pumps explained\n\nhttps://www.example.org/heat?x=1\n\nThey cost 12k.\n\n");
	assert.equal(run.note("And are quiet."), "And are quiet.\n\n", "a second note on the same page has no second heading");
	assert.ok(run.afterNote().endsWith("Note saved under source [1] in " + run.notesFile + ". Your plan has 2 sub-questions and you have notes on 1 page: at least 1 sub-question has no note yet. 1 web calls left. Next: search or read for the next sub-question."));

	assert.ok(run.take());
	const second = run.addSource("https://study.example/", "");
	assert.equal(second.title, "study.example");
	assert.match(run.afterFetch(second), /That was your last web call/);
	assert.equal(run.addSource("https://study.example/", "again").n, 2, "the same page is one source");

	assert.equal(run.take(), false);
	assert.equal(run.used, 3);
	assert.match(run.refusal(), /^Source limit reached: write the report now\./);
	assert.ok(run.refusal().includes("write the report to " + run.reportFile + " with the write tool"));
	assert.match(run.afterNote(), /No web calls left\. Next: Read research\//);
});

test("a report always ends with the numbered pages that were read", () => {
	const run = new Research("x", 5, "2026-12-19");
	assert.equal(
		run.withSources("# Report\n\nNothing read [1, 3]."),
		"# Report\n\nNothing read [1, 3].\n\n## Sources\n\nNo sources could be read. The findings could not be verified against fetched sources.\n",
		"no pages: the section says so",
	);
	assert.match(run.afterReport(), /cites \[1\], \[3\], but no page was read: remove these numbers with the edit tool first\. No sources could be read\./);
	run.addSource("https://a.example/1", "One");
	run.addSource("https://b.example/2", "Two");
	const list = "## Sources\n\n1. [One](https://a.example/1)\n2. [Two](https://b.example/2)\n";
	// (A budget of 5 asks for 2 pages: these are enough.)
	assert.equal(run.withSources("Text.\n\n**Sources:**\n- [Made up](https://never-fetched.example)"), `Text.\n\n${list}`, "a list under a bold line is the model's own too");
	assert.equal(run.withSources("Text.\n\nSources\n\n1. https://never-fetched.example"), `Text.\n\n${list}`);
	assert.equal(run.withSources("# Report\n\nText [1]."), `# Report\n\nText [1].\n\n${list}`);
	// The model's own list at the end, with a page it never fetched, is replaced.
	assert.equal(run.withSources("# Report\n\nText [1].\n\n## Sources\n1. [One](https://a.example/1)\n4. https://never-fetched.example/\n"), `# Report\n\nText [1].\n\n${list}`);
	assert.equal(run.withSources("# Report\n\nText.\n\n### References:\n- <https://never-fetched.example>"), `# Report\n\nText.\n\n${list}`);
	assert.equal(run.withSources("# Report\n\nText.\n\n## Sources Cited\n\n[1] https://a.example/1"), `# Report\n\nText.\n\n${list}`);
	assert.equal(run.withSources("# Report\n\nText.\n\n## Sources\n\n- [1], [2] [One](https://a.example/1)"), `# Report\n\nText.\n\n${list}`);
	// A heading that only mentions sources in the middle of the report stays.
	const middle = "# Report\n\n## Sources\n\nSee below.\n\n## Findings\n\nText.";
	assert.equal(run.withSources(middle), `${middle}\n\n${list}`);
	const other = "# Report\n\n## Sources of error\n\nMany.";
	assert.equal(run.withSources(other), `${other}\n\n${list}`);

	const caveat = "# Report\n\n## Sources\n\nThe annual report excludes late-night services.";
	assert.equal(run.withSources(caveat), `${caveat}\n\n${list}`);
	const mixed = "# Report\n\n## References\n\n- [Annual report](https://a.example/1)\n\nThe annual report excludes late-night services.";
	assert.equal(run.withSources(mixed), `${mixed}\n\n${list}`);
	const bullet = "# Report\n\n## Sources\n\n- The annual report excludes late-night services.";
	assert.equal(run.withSources(bullet), `${bullet}\n\n${list}`);
	const linkedCaveat = "# Report\n\n## Sources\n\n- [Index](https://a.example/)\n- [Annual report](https://a.example/1) excludes late-night services.";
	assert.equal(run.withSources(linkedCaveat), `${linkedCaveat}\n\n${list}`);
	assert.ok(run.isReport("./" + run.reportFile));
	assert.ok(!run.isReport(run.notesFile));
	assert.ok(run.afterReport().includes("summary of 3 to 5 sentences and name the file " + run.reportFile));
	assert.match(run.briefing(), /Do not write the list of sources yourself/);
	// A citation of a source that does not exist is named, once.
	run.withSources("# Report\n\nA [1], b [2][4], c [0] and a [3](http://link.example).");
	assert.deepEqual(strayCitations("a [1, 3, 4] b [2-5] c [7](x) d [1][2]", 2), [3, 4, 5]);
	assert.match(run.afterReport(), /cites \[0\], \[4\], but its sources are only \[1\] to \[2\]: correct that with the edit tool first\. Next: answer/);
	assert.doesNotMatch(run.afterReport(), /cites/);
});

test("same-day research runs have separate reports and notes", () => {
	const first = new Research("News", 5, "2026-01-01");
	const second = new Research("News", 5, "2026-01-01");
	assert.notEqual(second.reportFile, first.reportFile);
	assert.notEqual(second.notesFile, first.notesFile);
	assert.ok(!second.isReport(first.reportFile));
});

test("next-day research starts a new notes file", () => {
	const first = new Research("News", 5, "2026-01-01");
	const second = new Research("News", 5, "2026-01-02");
	assert.notEqual(second.notesFile, first.notesFile);
});

test("a stale file cannot settle research before a successful report write", () => {
	const run = new Research("News", 1, "2026-01-01");
	assert.ok(run.reminder(true));
	run.afterReport();
	assert.equal(run.reminder(true), null);
	assert.ok(run.reminder(false));
});

test("a run without a report is sent back, twice at most", () => {
	const run = new Research("x", 5, "2026-12-19");
	run.addSource("https://a.example/", "A");
	run.addSource("https://b.example/", "B"); // enough read: only the report is missing
	assert.ok(run.reminder(false)?.includes(run.reportFile));
	assert.ok(run.reminder(false));
	assert.equal(run.reminder(false), null);
});

test("planItems counts numbered sub-questions only", () => {
	assert.equal(planItems("Plan: 1. What does it cost? 2. What does it save? 3. Subsidies in 2026?"), 3);
	assert.equal(planItems("Sub-questions:\n1) cost\n2) noise\n3) radiators\n4) subsidies"), 4);
	assert.equal(planItems("**1.** cost\n**2.** noise"), 2);
	assert.equal(planItems("- cost\n- noise"), 0);
	assert.equal(planItems("In 2026. Prices rose 3. times"), 0);
	assert.equal(planItems("1. only one"), 0, "one item is not a list");
});

test("the report is refused until enough pages were read", () => {
	const run = new Research("x", 8, "2026-12-19");
	assert.equal(run.minPages(), 3);
	assert.equal(new Research("x", 4, "d").minPages(), 2, "half a small budget");
	assert.equal(new Research("x", 25, "d").minPages(), 3);
	assert.equal(new Research("x", 1, "d").minPages(), 0, "a budget of one search cannot read");
	assert.match(run.briefing(), /refused until you have read at least 3 pages/);

	assert.ok(run.take("search"));
	assert.equal(run.reportRefusal(), "You have read 0 pages. Read at least 3 before the report: call web_fetch on the best search results, then research_note after each.");
	assert.match(run.reminder(false) ?? "", /^The research is not finished: You have read 0 pages\. Read at least 3 .* Then write the report to research\/2026-12-19-x-[a-f0-9]+\.md/);
	assert.ok(run.take());
	run.addSource("https://a.example/", "A");
	assert.match(run.reportRefusal() ?? "", /^You have read 1 page\. Read at least 3/);
	run.note("a fact");
	assert.match(run.afterNote(), /The report needs at least 3 pages read; you have read 1\.$/);
	assert.ok(run.take());
	run.addSource("https://b.example/", "B");
	assert.ok(run.take());
	run.addSource("https://c.example/", "C");
	assert.equal(run.reportRefusal(), null);
	assert.equal(run.shortfall(), "");
	run.note("more");
	assert.ok(run.afterNote().includes("4 web calls left. Next: search or read for the next sub-question, or write the report if every sub-question is answered. Read " + run.notesFile + ", then write"));
	assert.doesNotMatch(run.afterReport(), /could be read/);
	assert.match(run.reminder(false) ?? "", /^The report is not written yet/);
});

test("a budget spent on pages that failed lets an honest report through", () => {
	const run = new Research("x", 4, "2026-12-19");
	assert.ok(run.take("search"));
	assert.ok(run.take());
	assert.match(run.fetchFailed("HTTP 502"), /^This page could not be read \(HTTP 502\)\. It is not a source: do not cite it\. 2 web calls left\. Next: call web_fetch on another search result\.$/);
	assert.ok(run.take());
	run.addSource("https://a.example/", "A");
	assert.ok(run.reportRefusal(), "one page of two, and a call left");
	assert.ok(run.take());
	assert.ok(run.fetchFailed("timeout").includes("That was your last web call. Next: Read " + run.notesFile + ", then write the report"));
	assert.equal(run.reportRefusal(), null, "nothing left to read with");
	assert.equal(run.withSources("# R\n\nText [1]."), "# R\n\nText [1].\n\n## Sources\n\n1. [A](https://a.example/)\n\nOnly 1 source could be read.\n");
	assert.match(run.afterReport(), /Only 1 source could be read\. That line was added to the report: say so in your summary too\. Next: answer the user/);
});

test("the last web calls are kept for pages", () => {
	const run = new Research("x", 6, "2026-12-19");
	assert.equal(run.searchRefusal(), null, "the first search is always allowed");
	for (let i = 0; i < 3; i++) {
		assert.equal(run.searchRefusal(), null);
		assert.ok(run.take("search"));
	}
	assert.equal(run.searchRefusal(), "No search now: you have 3 web calls left and have read 0 pages of the 3 the report needs. Next: call web_fetch on a search result you have not read yet.");
	assert.equal(run.used, 3, "a refused search is not counted");
	assert.ok(run.take());
	run.addSource("https://a.example/", "A");
	assert.ok(run.searchRefusal(), "2 calls for 2 pages");
	assert.ok(run.take());
	run.addSource("https://b.example/", "B");
	assert.ok(run.take());
	run.addSource("https://c.example/", "C");
	assert.equal(run.searchRefusal(), null);
});

test("a model that will not read gets its report after three refusals, with the admission", () => {
	const run = new Research("x", 25, "2026-12-19");
	assert.ok(run.take("search"));
	for (let i = 0; i < 3; i++) assert.ok(run.reportRefusal());
	assert.equal(run.reportRefusal(), null);
	assert.match(run.withSources("# R"), /## Sources\n\nNo sources could be read\./);
});

// pageBudget is the number a local or simulated model takes from the
// skill, the prompt and the run's briefing: the first concrete "N
// pages" it is given. A skill that still says "three pages" wins over
// a later instruction, which is why those texts have to agree.
function pageBudget(...texts: string[]): number {
	for (const text of texts) {
		const m = /(?:at least |read )(?:(\d+)|three) pages/i.exec(text);
		if (m) return m[1] ? Number(m[1]) : 3;
	}
	return 3;
}

// fakeLocalModel plays a local or simulated model: it reads the skill,
// the prompt and the briefing, then fetches pages until that count,
// writing a note after each. It never calls a real model or the web.
function fakeLocalModel(run: Research): number {
	const skill = readFileSync(join(agentDir, "skills", "research", "SKILL.md"), "utf8");
	const prompt = readFileSync(join(agentDir, "prompts", "deepresearch.md"), "utf8");
	const want = pageBudget(skill, prompt, run.briefing());
	run.note("1. cost 2. savings 3. radiators 4. subsidies");
	while (run.sources.length < want && run.left() > 0) {
		if (!run.take("search") || !run.take()) break;
		const n = run.sources.length + 1;
		run.addSource(`https://example.org/p${n}`, `Page ${n}`);
		run.note(`fact from page ${n}`);
		if (!run.mustRead() && run.sources.length >= want) break;
	}
	return run.sources.length;
}

test("a local model reads past three pages when a depth is requested", () => {
	const asked = deepRequest("/deepresearch heat pumps in old houses --depth 6");
	assert.ok(asked);
	assert.equal(asked.question, "heat pumps in old houses");
	const run = new Research(asked.question, 25, "2026-12-21", asked.depth);
	assert.equal(run.minPages(), 6);
	assert.match(run.briefing(), /at least 6 pages/);
	const pages = fakeLocalModel(run);
	assert.ok(pages > 3, `a requested depth of 6 read ${pages} pages`);
	assert.equal(pages, 6);
	assert.equal(run.reportRefusal(), null);
});

test("unspecified depth still asks a local model for three pages", () => {
	const asked = deepQuestion("/deepresearch heat pumps in old houses");
	assert.equal(asked, "heat pumps in old houses");
	const run = new Research(asked ?? "", 25, "2026-12-21");
	assert.equal(run.minPages(), 3);
	assert.equal(fakeLocalModel(run), 3);
});

test("requested depth is held to half the source cap", () => {
	const run = new Research("heat pumps", 8, "2026-12-21", 20);
	assert.equal(run.minPages(), 4, "half of 8, the other half kept for searches");
	assert.equal(fakeLocalModel(run), 4);
});

test("the bot is told its name, and its role when it has one", () => {
	assert.equal(whoLine("Ada", ""), "Your name is Ada.");
	assert.equal(whoLine("Ada", undefined), "Your name is Ada.");
	assert.equal(whoLine("Dr. Lagos", " Nutritionist "), "Your name is Dr. Lagos. You are the user's Nutritionist.");
	assert.equal(whoLine("", ""), "");
	assert.equal(whoLine("Ada", "line\nbreak"), "Your name is Ada.");
	assert.equal(whoLine("Ada", "x".repeat(81)), "Your name is Ada.");
});

// The schema is the contract the small models were tested with
// (e2e/browsertasks): its actions and arguments, and nothing about the
// vault for a bot without saved logins.
test("browser: the schema", () => {
	const plain = browserSchema(false) as { properties: Record<string, { enum?: string[]; type?: unknown }>; required: string[] };
	assert.deepEqual(plain.properties.action.enum, ["open", "read", "outline", "find", "click", "fill", "back", "screenshot"]);
	assert.deepEqual(Object.keys(plain.properties), ["action", "url", "ref", "text", "fields"]);
	assert.deepEqual(plain.properties.ref.type, ["integer", "string"]);
	assert.deepEqual(plain.required, ["action"]);
	assert.ok(!JSON.stringify(plain).includes("login"));
	const vault = browserSchema(true) as typeof plain;
	assert.equal(vault.properties.action.enum?.at(-1), "login");
	assert.ok("login" in vault.properties);
});

test("browser: arguments pass as written, but for the two shapes of fields pi would refuse", () => {
	const plain = { action: "fill", fields: { Name: "Ada", Copy: true }, ref: 7, extra: [1] };
	assert.deepEqual(browserArgs(plain), plain);
	assert.deepEqual(browserArgs({ action: " Fill ", fields: '{"Name":"Ada"}' }), { action: "fill", fields: { Name: "Ada" } });
	assert.deepEqual(browserArgs({ action: "fill", fields: [{ Name: "Ada" }, { Email: "a@b.c" }] }), { action: "fill", fields: { Name: "Ada", Email: "a@b.c" } });
	assert.deepEqual(browserArgs({ action: "fill", fields: "Name: Ada" }), { action: "fill" });
	assert.equal(browserArgs("open"), "open");
});

test("browser: the status line says what is being done, briefly", () => {
	assert.equal(browserStatus({ action: "open", url: "https://www.example.org/a/very/long/path?x=1" }), "Browser: opening example.org…");
	assert.equal(browserStatus({ action: "click", ref: 7 }), "Browser: clicking 7…");
	assert.equal(browserStatus({ action: "login", login: "Gazette" }), "Browser: signing in with a saved login…");
	assert.equal(browserStatus({ action: "dance" }), "Browser: working…");
	assert.ok(browserStatus({ action: "click", ref: "x".repeat(200) }).length < 70);
});

test("deep research counts redirected and canonical aliases once and keeps primary evidence separate", () => {
	const run = new Research("When did the tower reach its present height?", 10, "2026-12-21");
	const wiki = "https://encyclopedia.example/wiki/Tower";
	const secondary = run.addSource("https://encyclopedia.example/wiki/Old_Tower", "Tower", wiki);
	assert.match(run.note("1957: it reached 320.75 m.")!, /^## \[1\]/);
	const primary = run.addSource("https://tower.example/timeline", "Official timeline");
	assert.match(run.note("The antenna added in 2022 brought it to 330 m.")!, /^## \[2\]/);
	const redirect = run.addSource("https://encyclopedia.example/wiki/Tour", "Tower", wiki + "#height");
	assert.equal(redirect.n, secondary.n);
	assert.match(run.afterFetch(redirect), /already recorded as source \[1\]/);
	assert.match(run.note("A detail found when reading more of the same article.")!, /^## \[1\]/);
	const canonical = run.addSource("https://encyclopedia.example/wiki/Tower?view=print", "Tower", undefined, wiki);
	assert.equal(canonical.n, secondary.n);
	assert.deepEqual(run.sources.map((s) => s.url), [wiki, primary.url]);
	assert.equal(run.notedPages, 2);
	run.fetchFailed("HTTP 403");
	assert.equal(run.note("An inference from a blocked page."), null);
	assert.match(run.briefing(), /primary sources/);
	assert.match(run.briefing(), /mark.*uncertain/i);
});

test("deep research merges late aliases without invalidating earlier citations", () => {
	const root = "https://example.org";
	const run = new Research("Example question", 12, "2026-12-22");
	run.addSource(root + "/a", "Page A");
	run.note("A detail from A.");
	run.addSource(root + "/b", "Page B");
	run.note("Another detail from B.");
	const print = run.addSource(root + "/b/print", "Print version", undefined, root + "/b");
	assert.equal(print.n, 2);
	run.addSource(root + "/c", "Unrelated page");

	const merged = run.addSource(root + "/a", "Page A", undefined, root + "/b");
	assert.deepEqual(run.sources.map((s) => s.n), [1, 3]);
	assert.equal(merged.n, 1);
	assert.equal(run.notedPages, 1);
	assert.equal(run.missing(), 1);
	assert.equal(run.addSource(root + "/b/print", "Print version").n, 1);
	assert.equal(run.addSource(root + "/d", "Fourth citation").n, 4);

	const report = run.withSources("Details [1, 2], separate evidence [3, 4], invalid reference [5].");
	assert.match(report, /Details \[1, 2\]/);
	assert.match(report, /\[1\].*\[2\].*\[Page A\]/);
	assert.match(report, /\[3\].*\[Unrelated page\]/);
	assert.doesNotMatch(report, /\[Page B\]/);
	assert.deepEqual(run.stray, [5]);
	assert.match(run.afterReport(), /\[1\] to \[4\]/);
});
