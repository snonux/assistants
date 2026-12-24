// The Markdown renderer: structure, and above all that nothing a model
// writes becomes markup or a script link. Run by `just test` (node --test).
import assert from "node:assert/strict";
import { test } from "node:test";
import { cpuMs } from "./cputime.mjs";
import { dump } from "./fakedom.mjs";

const { renderMarkdown } = await import("../dist/md.js");
const md = (src) => dump(renderMarkdown(src));

test("inline marks, nested", () => {
	assert.equal(md("**a *b* c** and `code`"), "<p><strong>a <em>b</em> c</strong> and <code>code</code></p>");
	// This used to loop forever: bold inside bold reset a shared matcher.
	assert.equal(md("**a **b** c** tail"), md("**a **b** c** tail"));
	assert.equal(md("snake_case_name and _em_"), "<p>snake_case_name and <em>em</em></p>");
	assert.equal(md("~~gone~~"), "<p><del>gone</del></p>");
});

test("links: web and mail only", () => {
	assert.equal(md("[Go](https://en.wikipedia.org/wiki/Go_(programming_language)) end"),
		'<p><a href="https://en.wikipedia.org/wiki/Go_(programming_language)">Go</a> end</p>');
	assert.equal(md("see https://example.org/x?y=1, ok"), '<p>see <a href="https://example.org/x?y=1">https://example.org/x?y=1</a>, ok</p>');
	for (const bad of ["[x](javascript:alert(1))", "[x](data:text/html,hi)", "[x](vbscript:x)", "[x](JaVaScRiPt:alert(1))"]) {
		assert.ok(!md(bad).includes("<a"), `${bad} became a link: ${md(bad)}`);
	}
});

test("HTML stays text", () => {
	const out = renderMarkdown('<img src=x onerror="alert(1)"> <script>alert(1)</script>');
	const tags = [];
	const walk = (n) => { if (n.tag !== "#text") tags.push(n.tag); n.children.forEach(walk); };
	walk(out);
	assert.deepEqual(tags, ["#frag", "p"]);
	assert.ok(out.textContent.includes("<script>"));
});

test("blocks", () => {
	assert.equal(md("# Title\n\ntext"), "<h2>Title</h2><p>text</p>");
	assert.equal(md("1. one\n2. two\n   - nested\n\n- a\n- b"),
		"<ol><li>one</li><li><p>two</p><ul><li>nested</li></ul></li></ol><ul><li>a</li><li>b</li></ul>");
	assert.equal(md("| a | b |\n|---|--:|\n| 1 | 2 |"),
		"<div><table><thead><tr><th>a</th><th>b</th></tr></thead><tbody><tr><td>1</td><td>2</td></tr></tbody></table></div>");
	assert.equal(md("> quoted\n> more"), "<blockquote><p>quoted\nmore</p></blockquote>");
	assert.equal(md("a\n\n---\n\nb"), "<p>a</p><hr></hr><p>b</p>");
});

test("code fences, also one still being streamed", () => {
	assert.equal(md("```go\nfunc main() {}\n```\nafter"), "<div><pre><code>func main() {}</code></pre></div><p>after</p>");
	assert.equal(md("```\n<b>not bold</b>\n"), "<div><pre><code><b>not bold</b>\n</code></pre></div>");
});

// Hostile input: what a model can be made to repeat from a fetched
// page must neither overflow the stack nor hold the tab. Each case has
// to render within the limit: half a second of processor time, or a
// millisecond per KB for the nested list, which is 2.2 MB of text. A
// renderer that goes over its text again and again needs far more.
const limitMs = (src) => Math.max(500, src.length / 1000);
const hostile = {
	"5000 nested quotes": ">".repeat(5000) + " hi",
	"5000 nested quotes with spaces": "> ".repeat(5000) + "hi",
	"deeply nested list": Array.from({ length: 1500 }, (_, n) => " ".repeat(2 * n) + "- x").join("\n"),
	"unclosed bold, 80 KB": "**a ".repeat(20000),
	"unclosed underscores, 80 KB": "__a ".repeat(20000),
	"unclosed links, 60 KB": "[a ".repeat(20000),
	"unclosed code, 60 KB": "`` a` ".repeat(10000),
	"heading with a run of spaces": "# a" + " ".repeat(40000) + "b",
	"fence with a run of spaces": "```" + " ".repeat(40000) + "x y",
	"table separator of spaces": "a|b\n" + " ".repeat(40000) + "x",
	"paragraph line of spaces": "a" + " ".repeat(40000) + "b\nc",
	"nested emphasis": "**__".repeat(10000) + "x" + "__**".repeat(10000),
	"link with a run of spaces": "[a](x" + " ".repeat(40000) + "y",
};
for (const [name, src] of Object.entries(hostile)) {
	test(`hostile Markdown returns in time: ${name}`, () => {
		let out = "";
		const took = cpuMs(() => { out = dump(renderMarkdown(src)); });
		assert.ok(out.length > 0);
		assert.ok(took < limitMs(src), `took ${Math.round(took)} ms`);
	});
}

test("quotes nest up to a depth and are text below it", () => {
	assert.equal(md("> > hi"), "<blockquote><blockquote><p>hi</p></blockquote></blockquote>");
	const deep = dump(renderMarkdown(">".repeat(100) + " hi"));
	assert.ok(deep.includes("hi"));
	assert.ok(deep.split("<blockquote>").length - 1 < 50);
});

test("the block rules still read as before", () => {
	assert.equal(md("# Title ##"), "<h2>Title</h2>");
	assert.equal(md("```js\nx\n```"), "<div><pre><code>x</code></pre></div>");
	assert.equal(md("a|b\n-|:-:\n1|2"), "<div><table><thead><tr><th>a</th><th>b</th></tr></thead><tbody><tr><td>1</td><td>2</td></tr></tbody></table></div>");
	assert.equal(md("one  \ntwo\\\nthree"), "<p>one<br></br>two<br></br>three</p>");
	assert.equal(md("**bold** and `code` and [x](https://example.org/a_(b))"), '<p><strong>bold</strong> and <code>code</code> and <a href="https://example.org/a_(b)">x</a></p>');
});

test("only absolute web and mail addresses become links", () => {
	assert.equal(md("[x](https://example.org/)"), '<p><a href="https://example.org/">x</a></p>');
	assert.equal(md("[x](HTTP://example.org/)"), '<p><a href="HTTP://example.org/">x</a></p>');
	assert.equal(md("[m](mailto:a@example.org)"), '<p><a href="mailto:a@example.org">m</a></p>');
	// Relative to the page in a browser: the app's own origin.
	for (const href of ["http:/api/logout", "https:api/x", "/api/x", "//example.org/x", "javascript:alert(1)", "data:text/html,x"]) {
		assert.ok(!md(`[x](${href})`).includes("<a"), href);
	}
});
