"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

// Model the DOM operations the transcript uses. Moving a focused subtree
// loses focus, and replacing selected characters collapses that selection.
let selected;
class Text {
  constructor(data) { this.data = data; }
  get textContent() { return this.data; }
  replaceData(start, length, value) {
    if (selected?.node === this && start < selected.end) selected = null;
    this.data = this.data.slice(0, start) + value + this.data.slice(start + length);
  }
}
class Element {
  constructor(tag) {
    this.tag = tag;
    this.children = [];
    this.attrs = {};
    this.events = {};
    this.clientHeight = 80;
    this.offset = 0;
    this.classes = new Set();
    this.classList = {toggle: (c, on) => on ? this.classes.add(c) : this.classes.delete(c)};
  }
  set innerHTML(_) { assert.fail("used HTML rendering"); }
  get textContent() { return this.children.map(c => c.textContent).join(""); }
  set textContent(value) { this.children = [new Text(value)]; }
  get firstChild() { return this.children[0] || null; }
  get nextSibling() {
    const all = this.parentNode.children;
    return all[all.indexOf(this) + 1] || null;
  }
  setAttribute(k, v) { this.attrs[k] = v; }
  addEventListener(k, fn) { this.events[k] = fn; }
  focus() { document.activeElement = this; }
  key(k) {
    assert.equal(document.activeElement, this);
    assert.equal(this.tag, "button");
    assert.equal(this.type, "button");
    if (k === "Enter" || k === " ") this.events.click();
  }
  contains(node) {
    for (; node; node = node.parentNode) if (node === this) return true;
    return false;
  }
  append(...nodes) { for (const n of nodes) this.insertBefore(n, null); }
  insertBefore(n, before) {
    if (n.parentNode) n.remove();
    this.children.splice(before ? this.children.indexOf(before) : this.children.length, 0, n);
    n.parentNode = this;
  }
  remove() {
    if (this.contains(document.activeElement)) document.activeElement = null;
    if (selected && this.contains(selected.node)) selected = null;
    const all = this.parentNode.children;
    all.splice(all.indexOf(this), 1);
    this.parentNode = null;
  }
  get height() { return 20 + 20 * this.textContent.split("\n").length; }
  get scrollHeight() { return this.firstChild.children.reduce((h, n) => h + n.height, 0); }
  get scrollTop() { return this.offset; }
  set scrollTop(n) { this.offset = Math.max(0, Math.min(n, this.scrollHeight - this.clientHeight)); }
  getBoundingClientRect() {
    if (this.tag !== "li") return {top: 0};
    let top = -this.parentNode.parentNode.scrollTop;
    for (const row of this.parentNode.children) {
      if (row === this) break;
      top += row.height;
    }
    return {top, bottom: top + this.height};
  }
}
const document = {createElement: tag => new Element(tag), createTextNode: s => new Text(s)};
const script = fs.readFileSync("page/console-thread.js", "utf8");
const {element, update} = vm.runInNewContext(script + "\ncreateConsoleThread()", {document});
const [notice, viewport, jump] = element.children;
const list = viewport.firstChild;
const injection = "<img src=x onerror=alert(1)> [link](javascript:void(0))";
const tool = {id: "9007199254740993", kind: "tool_use", text: injection, state: "running",
  arguments: "private-args", output: "private-output", duration: "private-duration"};
const reply = {id: "9007199254740992", kind: "text", text: "hello", state: "streaming"};
const turn = {id: "private-turn", state: "running", prompt: injection, blocks: [
  reply, tool, {kind: "diagnostic", text: "private-error"}, {id: "4", kind: "text", text: injection, state: "complete"}
]};
const older = {id: "older", state: "complete", prompt: "Earlier"};
const snapshot = {available: true, turns: [older, turn]};
update(snapshot);
assert.equal(list.children.length, 5);
const [, prompt, message, fold, final] = list.children;
assert.equal(prompt.children[1].textContent, injection);
assert.equal(final.children[1].textContent, injection);
assert.equal(message.classes.has("ct-streaming"), true);
assert.ok(jump.hidden);
assert.equal(viewport.scrollTop, viewport.scrollHeight - viewport.clientHeight);
const [button, detail] = fold.children;
assert.equal(button.attrs["aria-expanded"], "false");
assert.ok(detail.hidden);
button.focus();
button.key("Enter");
assert.equal(button.attrs["aria-expanded"], "true");
assert.equal(detail.hidden, false);
assert.ok(detail.textContent.includes(injection));
assert.doesNotMatch(JSON.stringify(element, (k, v) => k === "parentNode" ? undefined : v), /private-|9007199/);

const text = message.children[1].firstChild;
selected = {node: text, end: 4};
viewport.scrollTop = 85;
viewport.events.scroll();
assert.equal(jump.hidden, false);
const top = message.getBoundingClientRect().top;
older.prompt += "\nmore";
reply.text += "\nhello";
update(snapshot);
update(structuredClone(snapshot));
assert.equal(text.data, "hello\nhello");
assert.equal(message.getBoundingClientRect().top, top);
assert.equal(list.children.length, 5);
assert.equal(list.children[2], message);
assert.equal(message.children[1].firstChild, text);
assert.equal(selected.node, text);
assert.equal(document.activeElement, button);
assert.equal(detail.hidden, false);

snapshot.turns.shift();
snapshot.truncated = true;
snapshot.resync = true;
update(snapshot);
assert.match(notice.textContent, /gap.*omitted/);
assert.equal(notice.attrs.role, "status");
assert.equal(message.getBoundingClientRect().top, top);
assert.equal(message.classes.has("ct-streaming"), false);
assert.match(button.textContent, /Outcome unavailable/);
assert.equal(document.activeElement, button);
button.key(" ");
assert.ok(detail.hidden);
snapshot.resync = false;
tool.state = "private-unknown";
update(snapshot);
assert.doesNotMatch(button.textContent, /private-|Complete/);
assert.match(button.textContent, /Outcome unavailable/);
jump.focus();
jump.key("Enter");
assert.ok(jump.hidden);
assert.equal(document.activeElement, viewport);
reply.text = "hello corrected\nfinal\nanswer";
reply.state = "complete";
tool.state = "failed";
turn.state = "complete";
update(snapshot);
assert.equal(text.data, reply.text);
assert.equal(selected.node, text);
assert.equal(viewport.scrollTop, viewport.scrollHeight - viewport.clientHeight);
assert.match(button.textContent, /Failed/);
assert.equal(button.children[1].attrs.role, "status");
for (const state of ["queued", "running", "refused", "interrupted", "failed", "unavailable"]) {
  turn.state = state;
  update(snapshot);
  assert.ok(prompt.textContent.toLowerCase().includes(state));
}
button.focus();
update({available: false});
assert.equal(document.activeElement, viewport);
assert.equal(list.children.length, 0);
assert.match(notice.textContent, /unavailable/);
