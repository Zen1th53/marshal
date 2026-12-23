"use strict";
// The panels behind ? and More, run from the page's own script: one is open at
// a time, and Escape closes it before it does anything else.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const page = fs.readFileSync("review.html", "utf8");
const from = (start, end) => {
  const at = page.indexOf(start), to = page.indexOf(end, at);
  assert.ok(at >= 0 && to > at, "the page has no " + start);
  return page.slice(at, to);
};
const source = from("function openSheet(", "\ndocument.addEventListener?.('pointerdown'") +
  "\n" + page.split("\n").find(l => l.startsWith("document.addEventListener?.('pointerdown'")) +
  "\n" + from("function reviewEscape(", "document.onkeydown=");

function open() {
  const parts = {}, said = [];
  let focused = "", down;
  const $ = id => parts[id] ||= {id, hidden: id !== "search", value: "", attributes: {"aria-expanded": "false"},
    setAttribute(k, v) { this.attributes[k] = v; }, getAttribute(k) { return this.attributes[k]; },
    contains(n) { return n === this; }, focus() { focused = id; }, click() { said.push("click " + id); }};
  const run = new Function("$", "document", "hideTip", "closeEditor", "setArea", "clearSearch",
    "let findingAnchor=null,logicSelected=null,full=false,focusId='',target='part';" + source +
    "\nreturn {openSheet,sheetOpen,reviewEscape};");
  const p = run($, {addEventListener: (_, f) => { down = f; }}, () => {}, () => { said.push("editor"); return true; }, () => {}, () => {});
  return {...p, $, said, press: t => down({target: t}), focused: () => focused,
    shown: () => ["help", "more", "history"].filter(n => !$(n + "-panel").hidden)};
}

test("one panel is open at a time", () => {
  const p = open();
  p.$("history-panel").hidden = false;
  p.$("help-open").onclick();
  assert.deepEqual(p.shown(), ["help"], "the history gives way");
  p.$("more-open").onclick();
  assert.deepEqual(p.shown(), ["more"]);
  assert.equal(p.$("help-open").getAttribute("aria-expanded"), "false");
  assert.equal(p.$("more-open").getAttribute("aria-expanded"), "true");
  p.$("more-open").onclick();
  assert.deepEqual(p.shown(), [], "the same button closes it");
});

test("Escape closes the panel first, gives the focus back, and only then the selection", () => {
  const p = open(), escape = () => p.reviewEscape({preventDefault() {}, target: {}});
  p.$("more-open").onclick();
  escape();
  assert.deepEqual(p.shown(), []);
  assert.equal(p.focused(), "more-open");
  assert.deepEqual(p.said, [], "the selected part is still selected");
  escape();
  assert.deepEqual(p.said, ["editor"]);
});

test("a press outside closes the panel, one inside does not", () => {
  const p = open();
  p.$("help-open").onclick();
  p.press(p.$("help-panel"));
  p.press(p.$("help-open"));
  assert.equal(p.sheetOpen(), "help");
  p.press({});
  assert.deepEqual(p.shown(), []);
});

test("the page around the frame drives the drawing and never Accept", () => {
  const source = from("const hostPress=", "\nglobalThis.addEventListener?.('message'");
  const pressed = [], jumps = [], body = new Set();
  const $ = id => id === "all-connections" ? box : {click() { pressed.push(id); }};
  const box = {checked: false};
  const asks = new Function("$", "document", "holdView", "showAllConnections", "drawDiagram", "viewOf", "jumpTo",
    "let state={},camKey='';" + source + "\nreturn hostAsks;")($, {body: {classList: {toggle: (name, on) => body[on ? "add" : "delete"](name)}}},
    () => null, () => {}, () => {}, id => id === "tasks", id => jumps.push(id));
  asks({do: "bar", value: true});
  assert.ok(body.has("hosted") && box.checked);
  for (const what of ["zoom-in", "zoom-out", "fit", "history", "help", "more", "approve", "constructor", "accept"]) asks({do: what});
  assert.deepEqual(pressed, ["zoom-in", "zoom-out", "fit", "history-open", "help-open", "more-open"]);
  asks({do: "show", value: "tasks"});
  asks({do: "show", value: "nothing"});
  assert.deepEqual(jumps, ["tasks"]);
  asks({do: "bar", value: false});
  assert.ok(!body.has("hosted"));
});

test("an accepted draft marks nothing as new or changed; a draft and an earlier revision do", () => {
  const line = page.split("\n").find(l => l.startsWith("function changeOf("));
  const at = (approved, history, change) => new Function("state", "selectedHistory", line + "\nreturn changeOf({change:'" + change + "'});")({approved}, history);
  for (const change of ["new", "changed"]) {
    assert.equal(at(false, null, change), change);
    assert.equal(at(true, null, change), "existing");
    assert.equal(at(true, 2, change), change);
  }
  assert.equal(at(true, null, "removed"), "removed", "a part that went away is not shown as one that stays");
});
