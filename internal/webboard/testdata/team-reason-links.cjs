"use strict";
// The Team page writes a provider's reason as text, and a web address in it can
// be opened.
const assert = require("node:assert/strict"), fs = require("node:fs"), vm = require("node:vm");
const source = fs.readFileSync("page/app.js", "utf8");
const start = source.indexOf("  function withLinks(node, text) {"), end = source.indexOf("  function teamCard(", start);
assert.ok(start > 0 && end > start, "the page has withLinks before teamCard");
assert.match(source.slice(end, source.indexOf("\n  }", end)), /o\.problems[^\n]*withLinks\(/, "the card's reasons go through it");
const node = tag => ({tag, textContent: "", children: [], appendChild(c) { this.children.push(c); return c; }});
const withLinks = vm.runInNewContext("(function () {" + source.slice(start, end) + "return withLinks; })()", {
  document: {createTextNode: text => ({tag: "#text", textContent: text})},
  el: (tag, _class, text) => Object.assign(node(tag), {textContent: text || ""})});
const shape = text => withLinks(node("p"), text).children.map(c => [c.tag, c.textContent]);
assert.deepEqual(shape("Update it: https://example.com/install then try again."),
  [["#text", "Update it: "], ["a", "https://example.com/install"], ["#text", " then try again."]]);
assert.deepEqual(shape("Not signed in."), [["#text", "Not signed in."]]);
assert.deepEqual(shape(""), []);
assert.deepEqual(shape("<b>http://example.com</b> javascript:alert(1)"), [["#text", "<b>http://example.com</b> javascript:alert(1)"]],
  "only https addresses are links, and markup stays text");
const [link] = withLinks(node("p"), "https://example.com/a").children;
assert.deepEqual([link.href, link.target, link.rel], ["https://example.com/a", "_blank", "noopener noreferrer"]);
