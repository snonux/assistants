// The Markdown renderer: structure, and above all that nothing a model
// writes becomes markup or a script link. Run by `just test` (node --test).
import assert from "node:assert/strict";
import { test } from "node:test";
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
