"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const asset = ext => fs.readFileSync(path.join(__dirname, "../page/console-runs." + ext), "utf8");

// Only the owning shell can deliver an outside click, a send or navigation.
// Model losing focus when the focused row is removed or moved.
class Element {
  constructor(tag) {
    this.tag = tag;
    this.children = [];
    this.attrs = {};
    this.events = {};
    this.text = "";
  }
  set innerHTML(_) { assert.fail("HTML injection"); }
  set textContent(s) { this.replaceChildren(); this.text = s; }
  get textContent() { return this.text + this.children.map(c => c.textContent).join(""); }
  get visible() { return this.hidden ? "" : this.text + this.children.map(c => c.visible).join(" "); }
  get firstChild() { return this.children[0] || null; }
  get nextSibling() {
    const all = this.parent.children;
    return all[all.indexOf(this) + 1] || null;
  }
  get isConnected() { return document.body.contains(this); }
  setAttribute(k, v) { this.attrs[k] = v; }
  contains(n) { return n === this || this.children.some(c => c.contains(n)); }
  append(...nodes) { for (const n of nodes) this.insertBefore(n, null); }
  insertBefore(n, before) {
    n.remove();
    n.parent = this;
    const i = before ? this.children.indexOf(before) : this.children.length;
    assert.ok(i >= 0);
    this.children.splice(i, 0, n);
  }
  remove() {
    if (!this.parent) return;
    if (this.contains(document.activeElement)) document.activeElement = document.body;
    this.parent.children.splice(this.parent.children.indexOf(this), 1);
    this.parent = null;
  }
  replaceChildren(...nodes) {
    for (const n of [...this.children]) n.remove();
    this.text = "";
    this.append(...nodes);
  }
  addEventListener(name, fn) { this.events[name] = fn; }
  fire(name, ev = {}) { this.events[name](ev); }
  click() { this.fire("click"); }
  focus() { assert.ok(this.isConnected); document.activeElement = this; }
  matches(s) { assert.equal(s, ":focus-visible"); return !!this.focusVisible; }
  scrollIntoView() { this.revealed = true; }
  find(fn) {
    if (this.hidden) return;
    if (fn(this)) return this;
    for (const c of this.children) {
      const match = c.find(fn);
      if (match) return match;
    }
  }
}

let timer, selection;
const document = {body: new Element("body"), createElement: tag => new Element(tag), getSelection: () => selection};
const ctx = vm.createContext({document,
  setTimeout(fn, ms) { assert.equal(ms, 1400); timer = fn; return fn; },
  clearTimeout(id) { if (timer === id) timer = null; },
  setInterval() {}, clearInterval() {}
});
vm.runInContext(asset("js"), ctx);
const requests = [];
function evGet(url) {
  return new Promise(resolve => requests.push({url, resolve}));
}
async function reply(url, d, code = 200) {
  const r = requests.shift();
  assert.equal(r.url, url);
  r.resolve({ok: code === 200, code, d});
  await new Promise(resolve => setImmediate(resolve));
}
const details = "/api/details?run=R";
const page = "/api/details/page?id=";
const task = {id: "T1", title: "Build parser", state: "failed", writer: "codex", manualAttempts: [
  {runId: "R", taskId: "T1", requestId: "a", stage: "build", phase: "finished", outcome: "failed", started: "2026-01-01T00:00:00Z"},
  {runId: "R", taskId: "T1", requestId: "b", stage: "review", phase: "queued", deadline: "0001-01-01T00:00:00Z"},
  {runId: "other", taskId: "T1", outcome: "wrong run"},
  {runId: "R", taskId: "T2", outcome: "wrong task"}
]};
const frame = {
  top: {workMode: "manual", run: "Short title"},
  settingsActions: {capabilities: [{target: {kind: "run"}, runId: "R"}]},
  tasks: [task, {id: "T2", title: "Docs", state: "queued"}],
  plan: {title: "Parser plan", stages: [{name: "reqs", state: "skipped"},
    {name: "Build", state: "active"}, {name: "review", state: "skipped", note: "accepted without a separate review"}]},
  lanes: {items: [{task: "T1 Parser", name: "Worker 1", step: "Read grammar"}, {task: "T10", name: "wrong lane"}]},
  activity: [{text: "Started build"}]
};
const evidence = {scope: "R", tasks: [
  {task: "T1", checks: ["unit — not run", "Merge check not run", "lint skipped"], result: "current", handInAttempt: 7, diffId: "a/b"},
  {task: "old/T1", title: "Old parser", state: "returned", result: "earlier", checks: ["lint — failed"],
    verdict: "returned", reasons: ["Needs work"], changed: ["parser.go"], diffId: "old+page", retainedPath: "do not render"}
]};

function workerRates() {
  const view = ctx.createConsoleRuns();
  document.body.append(view.element);
  const tasks = [{id: "T1", state: "merged"}, {id: "old/T1", state: "merged"}];
  const lane = {name: "Builder", task: "T1 Parser", step: "idle", signal: {state: "none"}};
  const finished = {...lane, rate: 38};
  const show = (items, lastRun = false) => view.update({...frame, tasks, lastRun, lanes: {items}});
  const absent = () => assert.doesNotMatch(view.element.visible, /last task|t\/s/);
  const expect = value => {
    const fact = view.element.find(n => n.className === "cr-fact" && n.firstChild.textContent === "Lane");
    assert.equal(fact.children[1].textContent, "Builder · idle · last task " + value + " t/s");
  };
  show([lane]);
  view.open(null, "T1");
  absent();
  show([finished]);
  expect("38");
  show([{...lane, rate: 0}]);
  expect("<1");
  show([{...lane, rate: 1e6}]);
  expect("1000000");
  for (const rate of [null, -1, 1.5, 1000001, NaN, Infinity, "38", true]) {
    show([{...lane, rate}]);
    absent();
  }
  for (const change of [{step: "working"}, {step: "waiting on model"}, {waiting: {label: "Approval"}},
    {modelWaitSec: 5}, {process: "running"}, {signal: {state: "live"}}, {signal: {state: "stale"}},
    {stale: true}, {reviewing: true}, {task: "T10"}, {name: "Replacement", rate: undefined}]) {
    show([finished]);
    expect("38");
    show([{...finished, ...change}]);
    absent();
  }
  show([finished]);
  show([]);
  absent();
  show([finished]);
  show([finished], true);
  absent();
  show([finished, {...finished, task: "old/T1"}]);
  expect("38");
  view.open(null, "old/T1");
  absent();
  view.dispose();
}
workerRates();

// The details of a task say how long each of its attempts took.
function attemptTimes() {
  const view = ctx.createConsoleRuns();
  document.body.append(view.element);
  const began = Date.parse("2026-01-01T00:00:00Z");
  for (const [ms, took] of [[40, "<0.1 s"], [59000, "59.0 s"], [60000, "1m 0s"], [70000, "1m 10s"], [5400000, "90m 0s"]]) {
    const attempt = {...task.manualAttempts[0], finished: new Date(began + ms).toISOString()};
    view.update({...frame, tasks: [{...task, manualAttempts: [attempt]}]});
    view.open(null, "T1");
    assert.ok(view.element.visible.includes("took " + took), took);
    assert.ok(view.element.visible.includes("Attempts"));
  }
  view.dispose();
}
attemptTimes();

async function interactions() {
  const trigger = new Element("button"), composer = new Element("textarea");
  const routes = [];
  let changed;
  const view = ctx.createConsoleRuns({evGet, onTask: id => routes.push(id ? "#work/" + encodeURIComponent(id) : "#work"),
    setAdvanced: value => { changed = value; }});
  const root = view.element;
  document.body.append(trigger, root, composer);
  const control = text => root.find(n => n.tag === "button" && n.visible.includes(text));
  const openLink = hash => view.open(trigger, decodeURIComponent(hash.slice("#work/".length)));
  view.update(frame, {advanced: false});
  assert.equal(requests.length, 0);
  openLink("#work/T1");
  const first = control("Build parser");
  assert.equal(document.activeElement, first);
  assert.equal(first.attrs["aria-expanded"], "true");
  assert.equal(trigger.attrs["aria-expanded"], "true");
  assert.equal(root.attrs["aria-label"], "Runs");
  const manualRows = () => root.find(n => n.className === "cr-lines" && n.visible.includes("build · finished")).visible;
  const attempts = manualRows();
  await reply(details, evidence);
  assert.equal(root.find(n => n.tag === "h4" && n.visible.startsWith("Latest retained")).visible,
    "Latest retained hand-in · attempt 7");
  assert.equal(manualRows(), attempts);
  // Manual has no use for the goal's planning stages. What happened stays.
  assert.doesNotMatch(root.visible, /reqs/);
  assert.match(root.visible, /review · skipped · accepted without a separate review/);
  for (const text of ["Worker 1", "Read grammar", "codex", "build · finished · failed", "review · queued",
    "Parser plan", "Started build", "Latest retained hand-in", "current", "unit — not run", "lint skipped"]) {
    assert.ok(root.visible.includes(text), text);
  }
  assert.doesNotMatch(root.visible, /wrong|0001-|earlier|passed|block|do not render/i);
  control("Advanced").click();
  assert.equal(changed, true);
  view.update({...frame, tasks: [...frame.tasks].reverse()}, {advanced: true});
  assert.equal(document.activeElement, first);
  await reply(details, evidence);
  control("Old parser").click();
  assert.equal(routes.at(-1), "#work/old%2FT1");
  assert.match(root.visible, /earlier/);
  assert.equal(root.find(n => n.tag === "h4" && n.visible.startsWith("Latest retained")).visible,
    "Latest retained hand-in");
  assert.match(root.visible, /Needs work/);
  assert.match(root.visible, /lint — failed/);
  assert.doesNotMatch(root.visible, /current|Started build|Parser plan|do not render/);
  control("Open diff").click();
  composer.focus();
  const fileA = "diff --git a/one b/one\n--- a/one\n+++ b/one\n@@ -1 +1 @@\n-old\n+<script>\n";
  const fileB = "diff --git a/two words b/two words\n@@ -1 +1 @@\n-original\n+replacement";
  await reply(page + "old%2Bpage", {text: fileA + fileB, next: "second"});
  assert.equal(document.activeElement, composer);
  assert.match(root.visible, /\+<script>/);
  const pick = root.find(n => n.attrs["aria-label"] === "Changed file");
  const reviewed = root.find(n => n.attrs["aria-label"] === "Reviewed diff");
  assert.deepEqual(pick.children.map(n => n.textContent), ["one", "two words"]);
  assert.equal(reviewed.textContent, fileA);
  assert.equal(reviewed.children[2].className, "cr-meta-line");
  assert.equal(reviewed.children[4].className, "cr-del");
  assert.equal(reviewed.children[5].className, "cr-add");
  pick.value = "1";
  pick.fire("change");
  assert.equal(reviewed.textContent, fileB);
  assert.equal(requests.length, 0);
  control("Next page").click();
  control("Next page").click();
  assert.equal(requests.length, 1);
  const long = "-removed\n" + "+line\n".repeat(2500) + "+end";
  await reply(page + "second", {text: long});
  assert.doesNotMatch(root.visible, /<script>|Next page/);
  assert.equal(pick.hidden, true);
  // The page starts inside a file of the page before it, and says which.
  assert.match(root.visible, /Page 2 · two words, continued/);
  assert.equal(reviewed.children[0].className, "cr-del");
  assert.equal(reviewed.children.length, 2000);
  control("Show more lines").click();
  assert.equal(reviewed.textContent, long);
  assert.equal(reviewed.children.at(-1).className, "cr-add");
  assert.doesNotMatch(root.visible, /Show more lines/);
  control("Previous page").click();
  await reply(page + "old%2Bpage", {text: "private error"}, 409);
  assert.match(root.visible, /Diff changed/);
  assert.equal(pick.children.length, 0);
  assert.equal(reviewed.textContent, "");
  assert.doesNotMatch(root.visible, /private error|removed|Previous page/);
  control("Back").click();
  assert.equal(document.activeElement, control("Old parser"));
  assert.equal(routes.at(-1), "#work");
  first.click();
  control("Open diff").click();
  control("Docs").click();
  first.click();
  await reply(page + "a%2Fb", {text: "abandoned"});
  assert.doesNotMatch(root.visible, /abandoned/);
  control("Open diff").click();
  const retried = {...frame, tasks: [{...task, manualAttempts: [{...task.manualAttempts[0], requestId: "retry"}]}]};
  view.update(retried);
  await reply(page + "a%2Fb", {text: "stale page"});
  await reply(details, {scope: "previous", tasks: evidence.tasks});
  assert.doesNotMatch(root.visible, /stale page|Open diff|current|Advanced/);
  assert.match(root.visible, /Run changed/);
  let prevented, stopped;
  root.fire("keydown", {key: "Escape", preventDefault() { prevented = true; }, stopPropagation() { stopped = true; }});
  assert.ok(prevented && stopped && root.hidden);
  assert.equal(document.activeElement, trigger);
  assert.equal(trigger.attrs["aria-expanded"], "false");
  view.update(frame);
  openLink("#work/old%2FT1");
  view.sent();
  openLink("#work/old%2FT1");
  await reply(details, {scope: "R", tasks: [{task: "old/T1", result: "stale response"}]});
  assert.doesNotMatch(root.visible, /stale response/);
  await reply(details, evidence);
  assert.ok(control("Old parser").revealed);
  assert.match(root.visible, /earlier/);
  view.outside(trigger);
  view.outside(control("Old parser"));
  assert.ok(!root.hidden);
  composer.focus();
  view.outside(composer);
  assert.ok(root.hidden);
  assert.equal(document.activeElement, composer);
  view.dispose();

  const invalid = ctx.createConsoleRuns({evGet});
  document.body.append(invalid.element);
  const heading = () => invalid.element.find(n => n.tag === "h4" && n.visible.startsWith("Latest retained"));
  invalid.update(frame);
  invalid.open(trigger, "T1");
  await reply(details, {scope: "R", tasks: [{task: "old/T1", handInAttempt: 7}, {task: "T1", checks: ["not run"]}]});
  assert.equal(heading(), undefined);
  for (const handInAttempt of [undefined, null, 0, -1, 1.5, "7", true, Number.MAX_SAFE_INTEGER + 1]) {
    invalid.update(frame, {revision: String(handInAttempt)});
    await reply(details, {scope: "R", tasks: [{task: "T1", result: "legacy", manualAttemptId: "guess", handInAttempt}]});
    assert.equal(heading().visible, "Latest retained hand-in");
    assert.doesNotMatch(invalid.element.visible, /guess|attempt [0-9]/i);
  }
  invalid.dispose();

  const auto = ctx.createConsoleRuns();
  const sheet = auto.element;
  document.body.append(sheet);
  auto.update({...frame, top: {workMode: "auto"}});
  auto.open(trigger);
  assert.equal(document.activeElement.attrs["aria-label"], "Close tasks");
  assert.equal(sheet.find(n => n.className === "cr-row").attrs["aria-expanded"], "true");
  assert.equal(sheet.attrs["aria-label"], "Tasks");
  assert.match(sheet.visible, /Stages/);
  assert.match(sheet.visible, /reqs · skipped/);
  assert.doesNotMatch(sheet.visible, /Attempts|Open diff|Advanced/);
  const leave = () => sheet.fire("pointerleave", {pointerType: "mouse"});
  leave();
  timer();
  assert.ok(!sheet.hidden, "keyboard focus holds sheet");
  sheet.fire("pointerdown");
  sheet.fire("pointerleave", {pointerType: "touch"});
  assert.ok(!timer);
  leave();
  sheet.fire("pointerenter");
  assert.ok(!timer);
  selection = {anchorNode: document.activeElement, isCollapsed: false};
  leave();
  timer();
  assert.ok(!sheet.hidden);
  selection = null;
  composer.focus();
  leave();
  timer();
  assert.ok(sheet.hidden);
  assert.equal(document.activeElement, composer);
  auto.open(trigger, "", false);
  auto.sent();
  assert.ok(sheet.hidden);
  assert.equal(document.activeElement, composer);
  auto.dispose();

  const timed = ctx.createConsoleRuns();
  document.body.append(timed.element);
  const lane = {task: "T1 Parser", name: "Builder", elapsedSec: 252, lastSignalSec: 20,
    signal: {state: "live", at: "2026-01-01T12:00:00Z"}};
  const snapshot = {...frame, tasks: [task, {id: "old/T1", title: "Old parser"}],
    lanes: {items: [{task: "T10", elapsedSec: 90}, lane, {...lane, task: "old/T1"}]}};
  timed.update(snapshot);
  timed.open(trigger, "");
  const current = timed.element.find(n => n.className === "cr-meta" && n.textContent.startsWith("T1"));
  assert.match(current.textContent, /Builder · 4m 12s · last signal 20s ago/);
  assert.equal(current.find(n => n.className === "el").attrs["data-lane"], "1");
  const signal = current.find(n => n.className === "sig");
  assert.equal(signal.attrs["data-lane"], "1");
  signal.textContent = "21s ago";
  timed.update(snapshot);
  assert.match(current.textContent, /21s ago/);
  assert.doesNotMatch(timed.element.find(n => n.className === "cr-meta" && n.textContent.startsWith("old/")).textContent, /last signal|Builder/);
  timed.update({...snapshot, lanes: {items: [{task: "T1", elapsedSec: 0, lastSignalSec: 0}]}});
  assert.doesNotMatch(current.textContent, /last signal|0s|Builder/);
  timed.dispose();
  assert.equal(requests.length, 0);
}

const css = asset("css");
for (const item of ["light-dark(#fff, #181a1e)", "light-dark(#09608f, #41b8ee)", "border-radius: 6px",
  "border-radius: 4px", "max-width: 640px", "calc(100% - 24px)", "min-height: 44px", "min-width: 44px",
  "overflow-wrap: anywhere", "white-space: pre-wrap", ":focus-visible", "prefers-reduced-motion",
  "-apple-system", "ui-monospace"]) assert.ok(css.includes(item), item);
assert.doesNotMatch(css, /@import|@font-face|url\(/i);
interactions().catch(err => { console.error(err); process.exitCode = 1; });
