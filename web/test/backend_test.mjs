import assert from "node:assert/strict";
import { test } from "node:test";
import "./fakedom.mjs";
import { backendButton, serverOrigin } from "../dist/backend.js";

test("accepts only bare web origins", () => {
	assert.equal(serverOrigin(" backup.example.org/ "), "https://backup.example.org");
	assert.equal(serverOrigin("http://localhost:1234"), "http://localhost:1234");
	for (const bad of ["file:///tmp", "javascript:alert(1)", "https://name:pw@example.org",
		"https://example.org/chat", "https://example.org/?password=value", "https://example.org/#/b/private"]) {
		assert.throws(() => serverOrigin(bad));
	}
});

test("save, cancel and manual navigation never forward chat paths or credentials", () => {
	const values = new Map(), visits = [];
	globalThis.localStorage = { getItem: k => values.get(k), setItem: (k, v) => values.set(k, v) };
	globalThis.location = { origin: "https://primary.example.org", assign: url => visits.push(url) };
	document.body = document.createElement("body");
	const create = document.createElement;
	document.createElement = tag => {
		const el = create(tag);
		if (tag === "dialog") { el.showModal = () => {}; el.close = () => {}; }
		return el;
	};
	const open = () => {
		backendButton().click();
		const fields = document.body.querySelectorAll("input");
		for (const field of fields) field.value = field.getAttribute("value");
		return fields;
	};
	const click = label => document.body.querySelectorAll("button").find(b => b.textContent === label).click();
	const backup = "https://backup.example.org";
	open()[1].value = backup;
	click("Save");
	assert.equal(open()[1].value, backup);
	click("Cancel");
	assert.deepEqual(visits, []);
	open();
	click("Open secondary");
	assert.deepEqual(visits, [backup + "/"]);
	location.origin = backup;
	open();
	click("Open primary");
	assert.equal(visits[1], "https://primary.example.org/");
	// Addresses saved under the old name are still there.
	values.set("assistants.backends", JSON.stringify({ primary: "https://primary.example.org", fallback: backup }));
	assert.equal(open()[1].value, backup);
});
