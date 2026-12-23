const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const source = fs.readFileSync("page/console-tasks.js", "utf8");
const css = fs.readFileSync("page/console-tasks.css", "utf8");
const component = import("data:text/javascript;base64," + Buffer.from(source).toString("base64"));

class Element {
  constructor(tag, doc) {
    this.tag = tag;
    this.ownerDocument = doc;
    this.children = [];
    this.attrs = {};
    this.text = "";
  }
  setAttribute(name, value) { this.attrs[name] = value; }
  contains(child) { return child === this || this.children.some(c => c.contains(child)); }
  focus() { this.ownerDocument.activeElement = this; }
  remove() {
    if (!this.parent) return;
    if (this.contains(this.ownerDocument.activeElement)) this.ownerDocument.activeElement = null;
    this.parent.children.splice(this.parent.children.indexOf(this), 1);
    this.parent = null;
  }
  insertBefore(child, before) {
    child.remove();
    child.parent = this;
    this.children.splice(before ? this.children.indexOf(before) : this.children.length, 0, child);
    return child;
  }
  appendChild(child) { return this.insertBefore(child, null); }
  replaceChildren() { for (const c of [...this.children]) c.remove(); }
  set textContent(s) { this.replaceChildren(); this.text = s; }
  get textContent() { return this.text + this.children.map(c => c.textContent).join(""); }
  all(cls) {
    return [this, ...this.children.flatMap(c => c.all(cls))].filter(c => c.className?.split(" ").includes(cls));
  }
  one(cls) { return this.all(cls)[0]; }
  key(key) {
    let stopped = false;
    this.onkeydown?.({key, stopPropagation() { stopped = true; }});
    if (!stopped && this.tag === "button" && ["Enter", " "].includes(key)) this.onclick();
    return stopped;
  }
}

async function mount(view = "tasks", hooks) {
  const doc = {activeElement: null, createElement(tag) { return new Element(tag, doc); }};
  const root = doc.createElement("main");
  return {doc, root, ...(await component).createConsoleTasks(root, view, hooks)};
}
const task = {id: "T1", title: "Parse input", state: "waiting", writer: "worker"};
const frame = (...tasks) => ({top: {run: "Parser fixes", project: "example"}, tasks});
const details = (...tasks) => ({run: "r1", scope: "r1", tasks});
const review = {task: "T1", title: task.title, verdict: "return", reviewer: "peer",
  base: "a", result: "b", reasons: ["Handle <empty> input."], checks: ["Marshal: check failed: exit 7"]};

if (process.argv[2]) test("Go frame and details keep the exact worker sentence separate from findings and checks", async () => {
  const [f, d] = JSON.parse(process.argv[2]);
  const {root, update} = await mount();
  update(f, "r1", d);
  root.one("ct-toggle").onclick();
  assert.equal(root.one("ct-last").textContent, "I cannot proceed because the required fixture is missing.");
  assert.equal(root.one("ct-checks").textContent, "Marshal: check failed: exit 7");
  assert.equal(root.one("ct-findings").textContent, "Handle empty input.");
});

test("keyed task follows rework, retains keyboard focus and opens one row", async () => {
  const {root, doc, update} = await mount();
  const other = {...task, id: "T10"};
  update(frame(task, other), "r1");
  const lanes = root.all("ct-lane");
  assert.deepEqual(lanes.map(l => l.attrs["aria-label"]), ["Waiting", "Building", "Review", "Done"]);
  const button = root.one("ct-toggle");
  assert.equal(button.type, "button");
  button.focus();
  button.key("Enter");
  for (const [state, index, returns] of [
    ["building", 1, 0], ["review", 2, 0], ["waiting", 0, 1],
    ["building", 1, 1], ["review", 2, 1], ["merged", 3, 1]
  ]) {
    const f = frame(other, {...task, state, returns});
    f.lanes = {items: [{task: "T10 other", step: "wrong step"}, {task: "T1 Parse input", step: "editing"}]};
    update(f, "r1");
    assert.ok(lanes[index].contains(button));
    assert.equal(doc.activeElement, button);
    assert.equal(button.attrs["aria-expanded"], "true");
    assert.equal(root.one("ct-steps").textContent, "editing");
    if (returns) assert.match(button.textContent, /Sent back 1×/);
  }
  const second = lanes[0].one("ct-toggle");
  second.focus();
  second.key(" ");
  assert.equal(button.attrs["aria-expanded"], "false");
  assert.equal(root.all("ct-open").length, 1);
  assert.ok(second.key("Escape"));
  assert.equal(root.all("ct-open").length, 0);
  assert.equal(doc.activeElement, second);
  update(frame({...task, state: "cancelled"}, {...other, state: "dropped"}), "r1");
  assert.match(lanes[3].textContent, /cancelled.*dropped/);
  assert.doesNotMatch(lanes[3].textContent, /passed|merged/);
});

test("review identity, qualified history and late replies stay isolated", async () => {
  const {root, doc, update, destroy} = await mount("reviews");
  const f = frame(task);
  const old = {...review, task: "older/T1", verdict: "accept", reasons: []};
  const d = details(review, old, {task: "T2", checks: ["test — failed"]});
  update(f, "r1", d);
  assert.equal(root.all("ct-toggle").length, 2);
  const button = root.one("ct-toggle");
  button.focus();
  button.onclick();
  assert.equal(root.one("ct-findings").textContent, review.reasons[0]);
  assert.equal(root.one("ct-checks").textContent, review.checks[0]);
  await update(frame(task, {...task, id: "T2"}), "r1", Promise.resolve(d));
  assert.equal(root.one("ct-toggle"), button);
  assert.equal(button.attrs["aria-expanded"], "true");
  let finish;
  const late = update(f, "r1", new Promise(resolve => { finish = resolve; }));
  update(f, "r1", details({...review, result: "c", reasons: ["New finding"]}));
  finish(d);
  await late;
  assert.equal(doc.activeElement.tag, "h1");
  button.onclick();
  assert.equal(root.all("ct-open").length, 0);
  root.one("ct-toggle").onclick();
  assert.equal(root.one("ct-findings").textContent, "New finding");
  for (const stale of [{...d, run: "old"}, {...d, scope: "old"}]) {
    update(f, "r1", stale);
    assert.equal(root.all("ct-row").length, 0);
    assert.match(root.one("ct-status").textContent, /unavailable/);
  }
  const pending = update(f, "r1", Promise.resolve(d));
  destroy();
  await pending;
  assert.equal(root.children.length, 0);
});

test("skipped and unrun checks stay literal, with no verdict or merge inference", async () => {
  const checks = ["unit — not run", "Merge check not run", "Marshal: check not run: skipped"];
  const {root, update} = await mount();
  update(frame({...task, state: "merged"}), "r1", details({task: task.id, checks}));
  root.one("ct-toggle").onclick();
  assert.deepEqual(root.one("ct-checks").children.map(c => c.textContent), checks);
  assert.doesNotMatch(root.textContent, /passed|blocking|failed|accepted|not offered for merge/i);
  assert.equal(root.one("ct-verdict"), undefined);
  update(frame(task), "r2", details(review));
  assert.equal(root.all("ct-open").length, 0);
  root.one("ct-toggle").onclick();
  assert.equal(root.one("ct-checks"), undefined);
});

test("a skipped check leaves the offered merge intact and an attempt change drops stale evidence", async () => {
  const {root, update} = await mount("tasks", {
    renderManualTask(f, t, box) {
      const offered = f.settingsActions.capabilities.find(c => c.op === "manual/merge");
      if (offered) box.textContent = "Merge " + offered.taskId;
    }
  });
  const manual = {taskId: task.id, runId: "r1", stage: "build", phase: "finished", outcome: "No changes"};
  const f = frame({...task, manualAttempts: [manual, {...manual, runId: "r0", outcome: "Old attempt"}]});
  const cap = {op: "manual/merge", taskId: task.id, target: {kind: "run", id: "r1"}, runId: "r1", attemptId: "a"};
  f.settingsActions = {capabilities: [cap]};
  update(f, "r1", details({...review, verdict: "accept", reasons: [], checks: ["Merge check not run"]}));
  root.one("ct-toggle").onclick();
  assert.equal(root.one("ct-actions").textContent, "Merge T1");
  assert.equal(root.one("ct-steps").textContent, "build · finished · No changes");
  assert.doesNotMatch(root.textContent, /passed|blocking/i);
  const next = {...f, settingsActions: {capabilities: [{...cap, attemptId: "b"}]}};
  const pending = update(next, "r1", Promise.reject(new Error("offline")));
  assert.equal(root.one("ct-checks"), undefined);
  await pending;
  assert.match(root.one("ct-status").textContent, /unavailable/);
  assert.equal(root.one("ct-toggle").attrs["aria-expanded"], "true");
});

test("controller receives exact bindings, preserves drafts and loses stale controls", async () => {
  const cap = {op: "task/return", target: {kind: "task", id: "T1"}, revision: 5, runId: "r1", attemptId: "a"};
  const f = frame({...task, reviewWait: {description: "Waiting for review", runId: "r1", merge: true}});
  f.settingsActions = {capabilities: [cap, {...cap, runId: "other"}, {...cap, target: {kind: "task", id: "T2"}}]};
  let calls = 0;
  const {doc, root, update} = await mount("tasks", {
    renderWorkControls(scoped, id, box) {
      calls++;
      assert.equal(id, task.id);
      assert.deepEqual(scoped.settingsActions.capabilities, [cap]);
      const input = box.appendChild(doc.createElement("input"));
      input.className = "reason";
    },
    renderReviewWaitActions(scoped, t) { assert.equal(t.reviewWait.merge, false); },
    renderDiff(id, box) { assert.equal(id, "retained"); box.textContent = "Reviewed diff"; }
  });
  const d = details({...review, diffId: "retained"});
  update(f, "r1", d);
  assert.equal(calls, 0);
  root.one("ct-toggle").onclick();
  const input = root.one("reason");
  input.focus();
  input.value = "Keep this";
  update({...f}, "r1", d);
  assert.equal(calls, 1);
  assert.equal(doc.activeElement, input);
  assert.equal(root.one("reason").value, "Keep this");
  assert.match(root.textContent, /Reviewed diff/);
  update(frame(task), "r1");
  assert.equal(root.one("reason"), undefined);
  assert.equal(doc.activeElement, root.one("ct-toggle"));
  assert.doesNotMatch(root.textContent, /Reviewed diff/);
});

test("offline light and dark styles, visible focus and phone layout", () => {
  assert.doesNotMatch(css, /@import|@font-face|url\(/);
  assert.match(css, /-apple-system,BlinkMacSystemFont/);
  assert.match(css, /ui-monospace/);
  assert.match(css, /\.ct-panel \{\s*--ct-bg: #0b0d11;[^}]+#41b8ee/);
  assert.match(css, /\[data-theme="light"\] .ct-panel \{\s*--ct-bg: #f5f6f8;[^}]+#09608f/);
  assert.match(css, /\.ct-lane \.ct-row \{[^}]*border-radius: 6px/);
  assert.match(css, /button,input,textarea,select\) \{ border-radius: 4px/);
  assert.match(css, /:focus-visible \{ outline: 2px solid var\(--ct-accent\)/);
  assert.match(css, /max-width: 640px\), \(pointer: coarse\)[^}]*min-height: 44px; min-width: 44px/);
  assert.match(css, /@media \(max-width: 640px\) \{[^@]*\.ct-lanes \{ grid-template-columns: minmax\(0,1fr\)/);
  assert.match(css, /overflow-wrap: anywhere/);
});

test("worker clocks follow the current lane index without resetting on idle paints", async () => {
  const {root, update} = await mount();
  const f = frame({...task, state: "review"});
  const lane = {task: "review T1 Parse input", reviewing: true, name: "Reviewer", elapsedSec: 252,
    signal: {state: "live", at: "2026-01-01T12:00:00Z"}, lastSignalSec: 20};
  f.lanes = {items: [{task: "T10", elapsedSec: 99}, lane]};
  update(f, "r1");
  const button = root.one("ct-toggle");
  assert.match(button.textContent, /Reviewer · 4m 12s · last signal 20s ago/);
  assert.equal(button.one("el").attrs["data-lane"], "1");
  assert.equal(button.one("sig").attrs["data-lane"], "1");
  button.one("sig").textContent = "21s ago";
  update(f, "r1");
  assert.match(button.textContent, /21s ago/);
  f.lanes.items = [lane];
  update(f, "r1");
  assert.equal(button.one("sig").attrs["data-lane"], "0");
  f.lanes.items = [{task: "T1", elapsedSec: 0, lastSignalSec: 0, signal: {state: "none"}}];
  update(f, "r1");
  assert.doesNotMatch(button.textContent, /last signal|0s|Reviewer/);
});

test("what a worker does now appears when the sheet's script arrives after the view", async () => {
  const {root, update, destroy} = await mount();
  const working = {...frame(task), lanes: {items: [{task: "T1 Parser", name: "Builder", doing: "Editing files",
    doingSince: new Date(Date.now() - 70500).toISOString()}]}};
  try {
    update(working);
    assert.doesNotMatch(root.textContent, /Editing files/);
    globalThis.createConsoleRuns = require("node:vm").runInThisContext(
      fs.readFileSync("page/console-runs.js", "utf8") + ";createConsoleRuns");
    update(working);
    assert.match(root.textContent, /Editing files · 1m 10s/);
  } finally {
    destroy();
    delete globalThis.createConsoleRuns;
  }
});
