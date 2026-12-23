"use strict";
// Parts of the Console with a small page of their own: the live output of a
// worker, the marks of attempts in the Logs and the times on the Runs page.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const test = require("node:test");
const read = name => fs.readFileSync(name, "utf8");
const settle = () => new Promise(resolve => setImmediate(resolve));

// A page where every line is 20 high and a dialog tells of its closing later.
function output() {
  const p = {asked: [], waits: [], closes: []};
  let doc;
  class Element {
    constructor(tag) { Object.assign(this, {tag, children: [], attrs: {}, events: {}, text: "", at: 0, clientHeight: 100}); }
    get textContent() { return this.text + this.children.map(c => c.textContent).join(""); }
    set textContent(s) { this.children = []; this.text = s; }
    get firstChild() { return this.children[0] || null; }
    get childElementCount() { return this.children.length; }
    get scrollHeight() { return this.children.length * 20; }
    get scrollTop() { return this.at; }
    set scrollTop(n) { this.at = Math.max(0, Math.min(n, this.scrollHeight - this.clientHeight)); }
    setAttribute(k, v) { this.attrs[k] = v; }
    addEventListener(k, fn) { (this.events[k] ||= []).push(fn); }
    removeEventListener(k, fn) { this.events[k] = this.events[k].filter(f => f !== fn); }
    fire(k) { for (const fn of [...this.events[k] || []]) fn(); }
    append(...nodes) { for (const n of nodes) { n.parentNode = this; this.children.push(n); } this.at = Math.min(this.at, Math.max(0, this.scrollHeight - this.clientHeight)); }
    replaceChildren(...nodes) { this.children = []; this.append(...nodes); }
    remove() { this.parentNode.children.splice(this.parentNode.children.indexOf(this), 1); }
    showModal() { this.open = true; }
    close() { this.open = false; p.closes.push(() => this.fire("close")); }
    focus() { if (!this.gone) doc.activeElement = this; }
    find(cls) { return this.className === cls ? this : this.children.map(c => c.find(cls)).find(Boolean); }
  }
  const body = new Element("body");
  doc = {body, activeElement: body, createElement: tag => new Element(tag), getElementById: () => null};
  const context = vm.createContext({document: doc, encodeURIComponent, setTimeout: (fn, ms) => p.waits.push({fn, ms})});
  vm.runInContext(read("page/console-worker.js").replace(/^import .*$/m, "").replace(/^export /gm, "") + "\nglobalThis.watch = watch;", context);
  p.trigger = new Element("button");
  p.doc = doc;
  p.open = task => {
    const out = context.watch(task, path => new Promise((resolve, reject) => p.asked.push({path, resolve, reject})));
    body.append(out.element);
    return out;
  };
  p.reply = async (page, code = 200) => {
    p.asked.shift().resolve({ok: code === 200, code, d: page});
    await settle();
  };
  p.again = async () => { p.waits.shift().fn(); await settle(); };
  Object.defineProperties(p, {
    dialog: {get: () => body.children[0]}, lines: {get: () => body.children[0].find("cw-lines")},
    state: {get: () => body.children[0].find("cw-state").textContent}, latest: {get: () => body.children[0].find("cw-latest")}});
  p.texts = () => p.lines.children.map(c => c.textContent);
  return p;
}
const numbered = (from, n) => ({lines: Array.from({length: n}, (_, i) => "line " + (from + i))});

test("the oldest lines leave without moving what is read", async () => {
  const p = output();
  p.open("order-1");
  assert.equal(p.asked[0].path, "/api/worker-output?task=order-1");
  await p.reply({entries: [numbered(0, 1000)], next: "a b"});
  assert.equal(p.lines.scrollTop, 20 * 1000 - 100, "it follows the end");
  p.lines.scrollTop = 20 * 500;
  p.lines.fire("scroll");
  assert.equal(p.latest.hidden, false);
  const first = () => p.lines.children[p.lines.scrollTop / 20].textContent;
  assert.equal(first(), "line 500");
  await p.again();
  assert.equal(p.asked[0].path, "/api/worker-output?id=a%20b");
  await p.reply({entries: [numbered(1000, 30)], next: "c", skipped: 1});
  assert.equal(p.lines.children.length, 1000);
  assert.equal(first(), "line 500");
  assert.match(p.dialog.textContent, /30 earlier lines are not shown here.*\(1 line skipped\)/);
  p.latest.fire("click");
  assert.equal(p.latest.hidden, true);
  await p.again();
  await p.reply({entries: [numbered(1030, 1)], next: "d"});
  assert.equal(p.lines.scrollTop, 20 * 1000 - 100);
  assert.match(p.dialog.textContent, /31 earlier lines are/);
  // The host starts over: so do the lines and their counts.
  await p.again();
  await p.reply({entries: [numbered(0, 2)], restarted: true, next: "e"});
  assert.deepEqual(p.texts(), ["(shown again from the start of what is kept)", "line 0", "line 1"]);
  assert.doesNotMatch(p.dialog.textContent, /not shown here|skipped/);
});

test("an answer said twice is shown once, also over two pages", async () => {
  const p = output();
  p.open("order-1");
  await p.reply({entries: [{lines: ["> go test"]}, {lines: ["All", "done."]}], next: "a"});
  await p.again();
  await p.reply({entries: [{lines: ["All", "done."], result: true}], next: "b"});
  assert.deepEqual(p.texts(), ["> go test", "All", "done."]);
  assert.equal(p.lines.children[0].className, "cw-step");
  await p.again();
  await p.reply({entries: [{lines: ["done."]}, {lines: ["Another", "end."], result: true}], ended: true, exitCode: 0});
  assert.deepEqual(p.texts(), ["> go test", "All", "done.", "done.", "Another", "end."]);
  assert.equal(p.state, "The worker has ended (exit code 0).");
  assert.equal(p.waits.length, 0, "nothing more is asked");
});

test("a lost connection is said and tried again, a refusal is not", async () => {
  const p = output();
  p.open("order-1");
  await p.reply({entries: [numbered(0, 1)], next: "a"});
  await p.again();
  p.asked.shift().reject(new Error("offline"));
  await settle();
  assert.equal(p.state, "The output cannot be read now. Trying again.");
  assert.equal(p.waits[0].ms, 1000);
  await p.again();
  await p.reply({}, 503);
  assert.match(p.state, /Trying again/);
  await p.again();
  assert.equal(p.asked[0].path, "/api/worker-output?id=a", "it goes on where it was");
  await p.reply({entries: [numbered(1, 1)], next: "b"});
  assert.deepEqual([p.state, p.texts()], ["The worker is running.", ["line 0", "line 1"]]);
  await p.again();
  await p.reply({text: "Its output is not kept."}, 404);
  assert.deepEqual([p.state, p.waits.length], ["Its output is not kept.", 0]);
});

test("a second worker gets nothing of the first, and a closed output asks for nothing", async () => {
  const p = output();
  p.open("order-1").close();
  assert.equal(p.doc.body.children.length, 0);
  const second = p.open("order-2");
  await p.reply({entries: [numbered(0, 3)], next: "a"});
  assert.deepEqual([p.texts(), p.waits.length], [[], 0]);
  await p.reply({entries: [{lines: ["mine"]}], next: "b"});
  assert.deepEqual(p.texts(), ["mine"]);
  second.close();
  await p.again();
  assert.equal(p.asked.length, 0);
});

test("every end of an attempt has its mark and level in the Logs", () => {
  const context = vm.createContext({});
  vm.runInContext(read("page/console-marks.js") + read("page/console-logs.js").replace(/^import .*$/m, "").replace(/^export /gm, "") +
    "\nglobalThis.logRows = logRows;", context);
  const row = (outcome, phase = "", finished = "2026-01-01T00:01:00Z") => {
    const [r] = context.logRows({tasks: [{id: "T1", manualAttempts: [{stage: "build", phase, outcome, started: "2026-01-01T00:00:00Z", finished}]}]});
    return [r.mark.word, r.level].join(" ");
  };
  for (const [outcome, want] of [
    ["completed", "done info"], ["failed", "failed error"], ["timed out", "failed error"],
    ["interrupted", "interrupted warn"], ["stopped by owner", "stopped warn"],
    ["review accepted", "done info"], ["review advises changes", "done info"],
    ["review returned for changes", "done warn"], ["review returned for a dependency", "done warn"],
    ["review reassigned the task", "done info"], ["review needs your decision", "needs you warn"],
    ["already reviewed", "done info"], ["already in the integration history", "done info"], ["plan check fix requested", "done info"],
    ["review waits (Codex): limit reached", "queued info"], ["review stopped: replaced by a newer hand-in", "interrupted warn"],
    ["not merged: its check failed", "failed error"], ["order-1 not merged: its check failed", "failed error"],
    ["not delivered: main has moved", "failed error"], ["did not accept the result", "failed error"], ["words of a later version", "unknown info"], ["", "unknown info"]
  ]) assert.equal(row(outcome), want, outcome);
  assert.equal(row("", "queued behind order-1", ""), "queued info");
  assert.equal(row("", "starting worker", "0001-01-01T00:00:00Z"), "running info");
});

const texts = el => Array.from(el.children, c => c.textContent);

function runs(now, imports = async () => { throw new Error("no module"); }) {
  const harness = read("testdata/console-runs.cjs");
  const dom = harness.slice(harness.indexOf("class Element {"), harness.indexOf("let timer, selection;"));
  const p = {opened: []};
  const context = vm.createContext({assert, imports, setTimeout() {}, clearTimeout() {}, clearInterval() {},
    setInterval: fn => { p.tick = fn; },
    Date: class extends Date { constructor(...a) { super(...(a.length ? a : [p.now])); } static now() { return p.now; } }});
  p.now = Date.parse(now);
  vm.runInContext(dom + `
    Object.defineProperty(Element.prototype, "dataset", {get() { return this.data ||= {}; }});
    const append = Element.prototype.append;
    Element.prototype.append = function (...nodes) {
      append.call(this, ...nodes.map(n => typeof n === "string" ? Object.assign(new Element("#text"), {text: n}) : n));
    };
    Element.prototype.querySelectorAll = function () {
      const out = [];
      (function walk(n) { if (n.data?.at) out.push(n); n.children.forEach(walk); })(this);
      return out;
    };
    globalThis.document = {createElement: tag => new Element(tag), getSelection() {}};
    document.body = new Element("body");\n` + read("page/console-marks.js") +
    read("page/console-runs.js"), context);
  p.element = tag => context.document.createElement(tag);
  const view = p.view = context.createConsoleRuns({evGet: async () => ({ok: false}), load: imports});
  context.document.body.append(view.element);
  p.show = async (task, lanes = [], manual = true) => {
    view.update({top: {workMode: manual ? "manual" : "auto"}, tasks: [{id: "T1", title: "Parser", state: "building", ...task}], lanes: {items: lanes}});
    view.open(null, "T1", false);
    await settle();
  };
  p.all = cls => {
    const out = [];
    (function walk(n) { if (n.className === cls) out.push(n); n.children.forEach(walk); })(view.element);
    return out;
  };
  return p;
}

test("the time of an attempt says only what the record holds", async () => {
  const p = runs("2026-01-02T12:00:00"), at = "2026-01-02T10:00:00", zero = "0001-01-01T00:00:00Z";
  const old = new Date("2026-01-01T09:30:00").toLocaleDateString() + " ";
  for (const [started, finished, want] of [
    [at, "2026-01-02T10:00:00.050", "build · 10:00, took <0.1 s"],
    [at, "2026-01-02T10:00:01.250", "build · 10:00, took 1.3 s"],
    [at, "2026-01-02T10:00:59.900", "build · 10:00, took 59.9 s"],
    [at, zero, "build · 10:00"],
    [at, undefined, "build · 10:00"],
    [undefined, at, "build · Finished 10:00"],
    [zero, zero, "build"],
    ["2026-01-02T11:00:00", at, "build · 11:00 · Finished 10:00"],
    ["2026-01-01T09:30:00", "2026-01-01T09:30:02", "build · " + old + "09:30, took 2.0 s"],
    ["broken", at, "build · Finished 10:00"]
  ]) {
    await p.show({manualAttempts: [{taskId: "T1", stage: "build", started, finished}]});
    const lines = texts(p.all("cr-lines")[0]);
    assert.deepEqual(lines, [want], [started, finished].join(" to "));
    p.view.close();
  }
});

test("a worker's live lines tick, and its output opens only where it can", async () => {
  const opened = [];
  const modules = async path => {
    if (path === "/console-worker.js") return {watch(task) {
      const element = p.element("div");
      element.className = "cw-out";
      opened.push(task);
      return {element, close() { opened.push("closed"); element.remove(); }};
    }};
    throw new Error("no module");
  };
  const lane = {task: "T1 Parser", name: "Builder", doing: "Runs go test", doingSince: "2026-01-02T11:58:55", retryAt: "2026-01-02T12:00:10", notice: "Codex is busy",
    todoTotal: 4, todoDone: 1, todoNow: "Write the parser", helpers: 1, mayWaitForInput: true};
  const p = runs("2026-01-02T12:00:00", modules);
  await p.show({}, [lane]);
  const live = () => texts(p.all("cr-live")[0]);
  assert.deepEqual(live(), ["Runs go test · 1m 5s", "No output for over 2 min; the command may be waiting for input",
    "retrying in 10s · Codex is busy", "1 of 4 · Write the parser", "1 sub-agent"]);
  p.now += 10000;
  p.tick();
  assert.equal(live()[0], "Runs go test · 1m 15s");
  assert.equal(live()[2], "retrying now · Codex is busy");
  const buttons = () => texts(p.all("cr-output")[0]);
  assert.deepEqual(buttons(), ["Live output"]);
  p.all("cr-output")[0].children[0].click();
  assert.deepEqual([opened, p.all("cw-out").length, buttons()], [["T1"], 1, ["Close output"]]);
  await p.show({}, [lane, {...lane, name: "Reviewer", task: "review T1", reviewing: true}, {...lane, name: "Other", task: "T10"}]);
  assert.deepEqual(buttons(), ["Close output"], "the Board keeps one output of a task, its newest worker's");
  await p.show({}, []);
  assert.deepEqual([buttons(), p.all("cw-out").length], [["Close output"], 1], "what it printed stays to be read");
  p.all("cr-output")[0].children[0].click();
  assert.deepEqual([opened, p.all("cw-out").length], [["T1", "closed"], 0]);
  assert.equal(p.all("cr-output")[0].children.length, 0);
  assert.equal(p.all("cr-live")[0].hidden, true);
  // Without the module the lines stay and there is no button.
  const bare = runs("2026-01-02T12:00:00");
  await bare.show({}, [lane]);
  assert.equal(bare.all("cr-output")[0].children.length, 0);
  assert.equal(bare.all("cr-live")[0].children.length, 5);
});
