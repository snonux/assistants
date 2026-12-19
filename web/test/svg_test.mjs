// SVG pictures in answers: which code blocks are one, which documents
// are refused, the namespace that is added, and what is drawn.
import assert from "node:assert/strict";
import { test } from "node:test";
import { find } from "./fakedom.mjs";

const { isSvgBlock, MAX_BYTES, pngSize, svgBlocks, svgRefusal, withXmlns, dropPictures } = await import("../dist/svg.js");
const { renderMarkdown } = await import("../dist/md.js");

const SVG = '<svg viewBox="0 0 10 10"><circle r="4"/></svg>';

test("which code blocks are SVG documents", () => {
	const table = [
		["svg", SVG, true],
		["SVG", SVG, true],
		["svg", "not even xml", true], // the fence says so; the picture then fails and shows its source
		["xml", SVG, true],
		["html", `\n  ${SVG}\n`, true],
		["", SVG, true],
		["xml", `<?xml version="1.0"?>\n<!-- a comment -->\n${SVG}`, true],
		["xml", "<note>hi</note>", false],
		["xml", '<?xml version="1.0"?><note/>', false],
		["html", `<div>${SVG}</div>`, false],
		["", `${SVG} and more`, false],
		["", '<svg viewBox="0 0 1 1">', false], // not whole
		["js", SVG, false],
		["python", SVG, false],
	];
	for (const [lang, content, want] of table) assert.equal(isSvgBlock(lang, content), want, `${lang}: ${content.slice(0, 30)}`);
});

test("documents that could hurt are refused, with a reason", () => {
	assert.equal(svgRefusal(SVG), "");
	assert.match(svgRefusal(`<!DOCTYPE svg [<!ENTITY a "aaaa">]>${SVG}`), /DOCTYPE/);
	assert.match(svgRefusal(`<!doctype svg>${SVG}`), /DOCTYPE/);
	assert.match(svgRefusal(`<svg><!ENTITY x "y"></svg>`), /entity/);
	assert.match(svgRefusal(`<svg>${" ".repeat(MAX_BYTES)}</svg>`), /512 KB/);
	assert.match(svgRefusal(`<svg>${"é".repeat(MAX_BYTES / 2)}</svg>`), /512 KB/); // bytes, not characters
	assert.match(svgRefusal(`<svg>${"<g/>".repeat(5000)}</svg>`), /5000 elements/);
	assert.equal(svgRefusal(`<svg>${"<g/>".repeat(4999)}</svg>`), "");
	assert.match(svgRefusal(`<svg>${'<use href="#a"/>'.repeat(201)}</svg>`), /200 <use>/);
	assert.equal(svgRefusal(`<svg>${'<use href="#a"/>'.repeat(200)}<user/></svg>`), "");
	// Closing tags and comparisons in text are no elements.
	assert.equal(svgRefusal(`<svg><text>${"a < b </x>".repeat(6000).slice(0, 50000)}</text></svg>`), "");
});

test("the namespace is added to a root that lacks it, and only then", () => {
	assert.equal(withXmlns(SVG), '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><circle r="4"/></svg>');
	const has = '<svg width="1" xmlns="http://www.w3.org/2000/svg"><g/></svg>';
	assert.equal(withXmlns(has), has);
	assert.equal(withXmlns('<?xml version="1.0"?>\n<svg><g/></svg>'), '<?xml version="1.0"?>\n<svg xmlns="http://www.w3.org/2000/svg"><g/></svg>');
	// An xmlns further down is not the root's; a ">" in an attribute does not end the tag.
	assert.ok(withXmlns('<svg data-x="a>b"><g xmlns="http://www.w3.org/2000/svg"/></svg>').startsWith('<svg xmlns="http://www.w3.org/2000/svg" data-x'));
	assert.ok(withXmlns('<svg><use xlink:href="#a"/></svg>').startsWith('<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink">'));
	assert.equal(withXmlns("no root here"), "no root here");
});

test("a PNG is twice the picture's size, 2048 px at most on the long side", () => {
	assert.deepEqual(pngSize(100, 50), { width: 200, height: 100 });
	assert.deepEqual(pngSize(4000, 1000), { width: 2048, height: 512 });
	assert.deepEqual(pngSize(1000, 3000), { width: 683, height: 2048 });
	assert.deepEqual(pngSize(0, 0), { width: 600, height: 300 }); // a document without a size
});

const draw = (markdown) => {
	const el = document.createElement("div");
	el.appendChild(renderMarkdown(markdown));
	svgBlocks(el);
	return el;
};

test("a closed SVG block is a picture with three actions and its source folded away", () => {
	const el = draw(`Here:\n\n\`\`\`svg\n${SVG}\n\`\`\`\n`);
	const [fig] = find(el, ".svg-figure");
	assert.ok(fig);
	const [img] = find(fig, "img.svg-img");
	assert.match(img.attrs.src, /^blob:/);
	assert.deepEqual(find(fig, ".svg-actions button").map((b) => b.textContent), ["Show source", "Download SVG", "Download PNG"]);
	const [code] = find(fig, ".code");
	assert.ok(code.classList.contains("hidden"));
	assert.equal(find(code, "code")[0].textContent, SVG); // the text, never markup
	find(fig, ".svg-source")[0].click();
	assert.ok(!code.classList.contains("hidden"));
	assert.equal(find(fig, ".svg-source")[0].textContent, "Hide source");
	// Nothing of the document became an element of the page.
	assert.equal(find(el, "circle").length, 0);
	dropPictures(fig);
});

test("a block that is still being written stays code", () => {
	const el = draw(`\`\`\`svg\n<svg viewBox="0 0 10 10"><circle r="4"/>`);
	assert.equal(find(el, ".svg-figure").length, 0);
	assert.equal(find(el, ".code").length, 1);
	// Closed, but not a picture: other XML, other languages.
	assert.equal(find(draw("```xml\n<note/>\n```"), ".svg-figure").length, 0);
	assert.equal(find(draw(`\`\`\`js\n${SVG}\n\`\`\``), ".svg-figure").length, 0);
});

test("a refused document is shown as code under one line that says why", () => {
	const el = draw(`\`\`\`svg\n<!DOCTYPE svg>\n${SVG}\n\`\`\``);
	assert.equal(find(el, ".svg-figure").length, 0);
	assert.equal(find(el, "img").length, 0);
	const [box] = find(el, ".svg-refused");
	assert.match(find(box, ".svg-reason")[0].textContent, /^Not drawn: .*DOCTYPE/);
	assert.ok(!find(box, ".code")[0].classList.contains("hidden"));
});

test("the same document has one address, given back when its last picture goes", () => {
	const a = draw(`\`\`\`svg\n${SVG}\n\`\`\``), b = draw(`\`\`\`svg\n${SVG}\n\`\`\``);
	const url = find(a, "img")[0].attrs.src;
	assert.equal(find(b, "img")[0].attrs.src, url);
	const revoked = [];
	const real = URL.revokeObjectURL;
	URL.revokeObjectURL = (u) => revoked.push(u);
	try {
		dropPictures(a);
		assert.deepEqual(revoked, []);
		dropPictures(b);
		assert.deepEqual(revoked, [url]);
	} finally {
		URL.revokeObjectURL = real;
	}
});
