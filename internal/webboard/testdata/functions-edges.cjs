"use strict";
// The Functions dialog while the Board changes under it, and a waiting message
// that goes back into the box. Both use the DOM of their own page checks.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const vm = require("node:vm");
const read = name => fs.readFileSync(name, "utf8");
const tick = () => new Promise(resolve => setImmediate(resolve));

function functions() {
  const harness = read("testdata/console-functions.cjs");
  return new Function("require", harness.slice(harness.indexOf("const fs ="), harness.indexOf("async function check()"))
    .replace(/^/, 'const assert = require("node:assert/strict");\n') +
    "\nreturn {document, composer, ui, input, trigger, dialog, filter, find, frame, calls, chat, changes, pressed, state, actions, update, feedback: ui.element.children[1]};")(require);
}
const setting = id => ({op: "settings/set", revision: 4, target: {kind: "setting", id}});
const names = p => p.dialog.querySelectorAll("button").map(b => b.textContent);

test("a list that comes late keeps the place, and no command stands in it", () => {
  const p = functions();
  p.input.readOnly = false;
  p.state.commands = () => [{text: "/review", of: "Codex", meaning: "Review the changes"}];
  p.state.terminalCommands = () => ["claude", "quit"];
  p.update();
  p.trigger.click();
  p.find("Build").focus();
  p.state.refreshCommands();
  assert.equal(p.document.activeElement, p.find("Build"));
  assert.ok(!names(p).some(n => n.startsWith("/")));
  for (const words of ["quit", "codex changes", "no such thing"]) {
    p.filter.type(words);
    assert.match(p.dialog.textContent, /No matching functions\./);
    assert.doesNotMatch(p.dialog.textContent, /Terminal only/);
  }
  p.filter.type("");
  p.find("Keys").click();
  assert.doesNotMatch(p.dialog.textContent, /\/|command/);
});

test("the list of files opens in an empty box only", () => {
  const p = functions();
  p.input.setSelectionRange = () => {};
  p.state.commands = () => [];
  p.update();
  p.input.type("half a sentence");
  p.trigger.click();
  p.find("Files of the project").click();
  assert.deepEqual([p.input.value, p.feedback.textContent], ["half a sentence", "Set aside or finish your draft first."]);
  p.input.type("");
  p.trigger.click();
  p.find("Files of the project").click();
  assert.equal(p.input.value, "@");
  assert.deepEqual(p.chat, [], "nothing is sent by it");
});

test("Stop is offered while a worker works, and is one order", async () => {
  const p = functions(), stop = {op: "run/stop", target: {kind: "run", id: "session"}, runId: "session", attemptId: "board-work-control", token: "t"};
  const offered = extra => {
    p.update([stop], extra);
    p.trigger.click();
    const found = names(p).some(n => n.startsWith("Stop running work"));
    p.ui.dismiss();
    return found;
  };
  assert.equal(offered({tasks: [{id: "T1", state: "building"}]}), true);
  assert.equal(offered({tasks: [{id: "T1", state: "review"}]}), true);
  assert.equal(offered({tasks: [{id: "T1", state: "waiting"}, {id: "T2", state: "merged"}]}), false);
  assert.equal(offered({}), false);
  p.update([{...stop, token: ""}], {tasks: [{id: "T1", state: "building"}]});
  p.trigger.click();
  assert.equal(p.find("Stop running work"), undefined);
  p.ui.dismiss();
  p.update([stop], {tasks: [{id: "T1", state: "building"}]});
  p.trigger.click();
  const button = p.find("Stop running work");
  button.click();
  button.click();
  await tick();
  assert.equal(p.calls.length, 0);
  assert.deepEqual([p.pressed.length, p.pressed[0].cap.op, p.dialog.open, p.feedback.textContent], [1, "run/stop", false, ""]);
});

test("two runs with a task of one name are told apart", async () => {
  const p = functions();
  const build = run => ({op: "manual/build", runId: run, attemptId: "a", taskId: "T1", target: {kind: "run", id: run}});
  p.update([build("one"), build("two"), {...build("three"), target: {kind: "run", id: "other"}}]);
  p.trigger.click();
  assert.deepEqual(names(p).filter(n => n.startsWith("Build")), ["Build task T1one", "Build task T1two"]);
  p.ui.dismiss();
  p.input.type("/marshal build T1");
  p.input.key("Enter");
  await tick();
  assert.equal(p.calls.length, 0, "it is not known which one is meant");
  assert.equal(p.input.value, "/marshal build T1");
  p.input.type("/marshal build two/T1");
  p.input.key("Enter");
  await tick();
  assert.equal(p.calls[0].cap.runId, "two");
});

// A waiting message goes back into the box word for word, or stays.
function delivery(answers) {
  const nodes = {}, posts = [], given = [];
  class Element {
    constructor(tag) { Object.assign(this, {tag, children: [], attrs: {}, events: {}, text: "", value: ""}); }
    set textContent(s) { this.children = []; this.text = s; }
    get textContent() { return this.text + this.children.map(c => c.textContent).join(""); }
    append(...n) { this.children.push(...n); }
    replaceChildren(...n) { this.text = ""; this.children = n; }
    setAttribute(k, v) { this.attrs[k] = v; }
    getAttribute(k) { return this.attrs[k] ?? null; }
    addEventListener(k, fn) { this.events[k] = fn; }
    dispatchEvent(e) { given.push(e.detail.text); }
    querySelectorAll(tag) { return this.children.flatMap(c => [...(c.tag === tag ? [c] : []), ...c.querySelectorAll(tag)]); }
    contains() { return false; }
    before(el) { nodes.above = el; }
    after(el) { nodes.below = el; }
    remove() {}
  }
  const box = new Element("div");
  box.setAttribute("data-takes-draft", "true");
  const document = {createElement: tag => new Element(tag), getElementById: () => box};
  const context = vm.createContext({document, CustomEvent: class { constructor(type, init) { Object.assign(this, {type}, init); } }});
  vm.runInContext(read("page/console-delivery.js"), context);
  let id = 0;
  const ui = context.createConsoleDelivery(new Element("section"), {id: () => "r" + ++id, again: async () => {}, redraw() {},
    post: async body => { posts.push(body); return answers.shift()?.(body); }});
  const message = {id: "m1", text: "first words …", state: "intent", revision: 3};
  const frame = {act: {}, console: {mode: "manual"}, conversation: {id: "c", queue: [message]}, thread: {available: true, turns: []}};
  ui.update(frame);
  return {ui, posts, given, box, frame, message, said: () => nodes.below.textContent,
    kept: () => nodes.below.querySelectorAll("textarea").map(el => el.value),
    offers: label => nodes.below.querySelectorAll("button").some(b => b.textContent === label),
    async press(label) {
      nodes.below.querySelectorAll("button").find(b => b.textContent === label).events.click();
      for (let i = 0; i < 20; i++) await tick();
    }};
}
const whole = body => ({status: "done", message: "first words and all the rest", revision: 3});
const done = () => ({status: "done"});

test("a message is pulled back whole, once, also when an answer is lost", async () => {
  const p = delivery([whole, () => { throw new Error("offline"); }, () => ({status: "pending"}), done]);
  await p.press("Pull back");
  assert.deepEqual(p.given, ["first words and all the rest"]);
  assert.deepEqual(p.posts.map(b => b.action), ["text", "remove", "remove", "remove"]);
  assert.equal(new Set(p.posts.slice(1).map(b => b.request)).size, 1, "one request, asked again");
  assert.match(p.said(), /Back in the message box\./);
});

test("a message that cannot be read or taken out stays where it is", async () => {
  for (const [answers, words, given] of [
    [[() => ({status: "refused", text: "Part of it is hidden."})], /Part of it is hidden\./, []],
    [[() => ({status: "done", message: "other words", revision: 4})], /The box or message changed\. Try again\./, []],
    [[() => ({status: "done", message: " ", revision: 3})], /The box or message changed/, []],
    [[whole, () => ({status: "refused", text: "It was sent meanwhile."})],
      /It was sent meanwhile\. The message box has a copy of it\./, ["first words and all the rest"]]
  ]) {
    const p = delivery(answers);
    await p.press("Pull back");
    assert.deepEqual(p.given, given);
    assert.match(p.said(), words);
  }
});

test("a box that is gone after the removal still leaves the owner the words", async () => {
  let p;
  p = delivery([whole, () => { p.box.setAttribute("data-takes-draft", "false"); return done(); }]);
  await p.press("Pull back");
  assert.deepEqual(p.given, ["first words and all the rest"]);
  assert.match(p.said(), /Removed\. The box is unavailable\. Copy your message here\./);
  assert.deepEqual(p.kept(), ["first words and all the rest"]);
  p = delivery([]);
  p.box.setAttribute("data-takes-draft", "false");
  p.ui.update(p.frame);
  assert.equal(p.offers("Pull back"), false);
});

test("the words are in the box before the message leaves the list, whatever happens to the answer", async () => {
  const lost = () => { throw new Error("offline"); };
  for (const [during, words] of [
    [p => { p.ui.update({...p.frame, conversation: {id: "next", queue: []}}); return done(); }, /^$/],
    [p => { p.ui.dispose(); return done(); }, null],
    [lost, /Not known whether this was done.*The message box has a copy of it\./]
  ]) {
    let p, before;
    const remove = () => { before ??= [...p.given]; return during(p); };
    p = delivery([whole, ...Array(21).fill(remove)]);
    await p.press("Pull back");
    for (let i = 0; i < 60; i++) await tick();
    assert.deepEqual(before, ["first words and all the rest"], "the removal went out first");
    assert.deepEqual(p.given, ["first words and all the rest"]);
    if (words) assert.match(p.said(), words);
  }
});
