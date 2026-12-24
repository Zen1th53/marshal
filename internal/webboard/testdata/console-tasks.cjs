const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const source = fs.readFileSync("page/console-tasks.js", "utf8").replace(/^import .*$/m, fs.readFileSync("page/console-engines.js", "utf8").replace(/^export /gm, ""));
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
  get firstChild() { return this.children[0] || this.text || null; }
  get isConnected() { return true; }
  button(text) { return this.all().find(e => e.tag === "button" && !e.hidden && e.textContent === text); }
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
    return [this, ...this.children.flatMap(c => c.all(cls))].filter(c => !cls || c.className?.split(" ").includes(cls));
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
const settled = () => new Promise(resolve => setImmediate(resolve));
const review = {task: "T1", title: task.title, verdict: "return", reviewer: "peer",
  base: "a", result: "b", reasons: ["Handle <empty> input."], checks: ["Marshal: check failed: exit 7"]};

if (process.argv[2]) test("Go frame and details keep the exact worker sentence separate from findings and checks", async () => {
  const [f, d] = JSON.parse(process.argv[2]);
  const {root, update} = await mount();
  update(f, "r1", d);
  root.one("ct-toggle").onclick();
  assert.equal(root.one("ct-why").textContent || root.one("ct-last").textContent, "I cannot proceed because the required fixture is missing.");
  assert.equal(root.one("ct-checks").textContent, "Marshal: check failed: exit 7");
  assert.equal(root.one("ct-findings").textContent, "Handle empty input.");
});

test("a worker's own last sentence stays beside the reason a task waits", async () => {
  const {root, update} = await mount();
  update(frame({...task, note: "the fixture is missing", waiting: {code: "owner", label: "waits for you: its check failed"}}), "r1");
  root.one("ct-toggle").onclick();
  assert.equal(root.one("ct-why").textContent, "Its check failed");
  assert.equal(root.one("ct-last").textContent, "the fixture is missing");
});

test("a task follows its state through the groups, keeps focus and opens one row", async () => {
  const {root, doc, update} = await mount();
  const other = {...task, id: "T10", title: "Other"};
  update(frame(task, other), "r1");
  const lanes = root.all("ct-lane");
  assert.deepEqual(lanes.map(l => l.attrs["aria-label"]), ["Waits for you", "Building", "In review", "Waiting", "Done"]);
  const button = root.one("ct-toggle");
  assert.equal(button.type, "button");
  button.focus();
  button.key("Enter");
  for (const [state, index, returns, mark] of [
    ["building", 1, 0, "run"], ["review", 2, 0, "look"], ["waiting", 3, 1, "wait"],
    ["building", 1, 1, "run"], ["review", 2, 1, "look"], ["merged", 4, 1, "ok"]
  ]) {
    const f = frame(other, {...task, state, returns});
    f.lanes = {items: [{task: "T10 other", step: "wrong step"}, {task: "T1 Parse input", step: "editing"}]};
    update(f, "r1");
    assert.ok(lanes[index].contains(button), state);
    assert.equal(root.one("ct-open").attrs["data-state"], mark);
    assert.equal(doc.activeElement, button);
    assert.equal(button.attrs["aria-expanded"], "true");
    assert.equal(root.one("ct-steps").textContent, "editing");
    if (returns) assert.match(button.textContent, /sent back 1×/);
  }
  const second = lanes[3].one("ct-toggle");
  second.focus();
  second.key(" ");
  assert.equal(button.attrs["aria-expanded"], "false");
  assert.equal(root.all("ct-open").length, 1);
  assert.ok(second.key("Escape"));
  assert.equal(root.all("ct-open").length, 0);
  assert.equal(doc.activeElement, second);
  update(frame({...task, state: "cancelled"}, {...other, state: "dropped"}), "r1");
  assert.match(lanes[4].textContent, /Cancelled.*Dropped/);
  assert.doesNotMatch(lanes[4].textContent, /passed|merged/);
  assert.match(root.one("cv-says").textContent, /^0 of 2 done\.$/);
});

test("a filter shows one group with one press, and an address opens its task", async () => {
  const {root, update, open} = await mount();
  update(frame(task, {...task, id: "T2", title: "Two", state: "building"}, {...task, id: "T3", title: "Three", state: "merged"}), "r1");
  const chip = name => root.all("cv-filter").find(b => b.textContent.startsWith(name));
  assert.deepEqual(root.all("cv-filter").filter(b => !b.hidden).map(b => b.textContent), ["All3", "Building1", "Waiting1", "Done1"]);
  chip("Building").onclick();
  assert.deepEqual(root.all("ct-lane").filter(l => !l.hidden).map(l => l.attrs["aria-label"]), ["Building"]);
  open("T3");
  assert.equal(root.one("ct-open").one("ct-name").textContent, "Three");
  assert.equal(root.all("ct-lane").filter(l => !l.hidden).length, 3);
  const late = await mount();
  late.open("T9");
  late.update(frame({...task, id: "T9"}), "r1");
  assert.equal(late.root.all("ct-open").length, 1, "an address may come before its task");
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

test("a failed check is told without commands, and the build comes before the merge", async () => {
  const {root, update} = await mount("tasks", {press() {}});
  const f = frame({...task, note: "check failed · your call", waiting: {code: "owner",
    label: task.id + ": check failed: cmp: a.txt: No such file — not offered for merge: fix it (/marshal build x), change the check (/marshal edit x check …) or drop it"}});
  const cap = op => ({op, taskId: task.id, target: {kind: "run", id: "r1"}, runId: "r1", attemptId: "a"});
  f.settingsActions = {capabilities: [cap("manual/merge"), cap("manual/build")]};
  update(f, "r1", details({task: task.id}));
  assert.match(root.textContent, /Check failed: cmp: a\.txt: No such file/);
  assert.doesNotMatch(root.textContent, /\/marshal|not offered for merge/);
  assert.equal(root.one("ct-actions").textContent, "BuildMerge");
});

test("a skipped check leaves the offered merge intact and an attempt change drops stale evidence", async () => {
  const pressed = [];
  const {root, update} = await mount("tasks", {press: (cap, payload) => { pressed.push([cap, payload]); }});
  const manual = {taskId: task.id, runId: "r1", stage: "build", phase: "finished", outcome: "No changes"};
  const f = frame({...task, note: "built", waiting: {code: "owner", label: "waits for you: merge it"}, manualAttempts: [manual, {...manual, runId: "r0", outcome: "Old attempt"}]});
  const cap = {op: "manual/merge", taskId: task.id, target: {kind: "run", id: "r1"}, runId: "r1", attemptId: "a"};
  f.settingsActions = {capabilities: [cap]};
  update(f, "r1", details({...review, verdict: "accept", reasons: [], checks: ["Merge check not run"]}));
  assert.equal(root.one("ct-actions").textContent, "Merge", "what waits for the owner has its button in the list");
  const merge = root.button("Merge");
  root.one("ct-toggle").onclick();
  assert.equal(root.button("Merge"), merge, "opening a task moves no button");
  assert.equal(root.one("ct-steps").textContent, "build · finished · No changes");
  assert.doesNotMatch(root.textContent, /passed|blocking/i);
  merge.onclick();
  assert.deepEqual(pressed, [[cap, {}]]);
  await settled();
  root.one("ct-row").onpointerleave();
  const next = {...f, settingsActions: {capabilities: [{...cap, attemptId: "b"}]}};
  const pending = update(next, "r1", Promise.reject(new Error("offline")));
  assert.equal(root.one("ct-checks"), undefined);
  await pending;
  assert.match(root.one("ct-status").textContent, /unavailable/);
  assert.equal(root.one("ct-toggle").attrs["aria-expanded"], "true");
  root.button("Merge").onclick();
  assert.equal(pressed[1][0].attemptId, "b");
});

test("actions carry their exact binding, a draft survives frames and stale actions go", async () => {
  const cap = {op: "task/return", target: {kind: "task", id: "T1"}, revision: 5, runId: "r1", attemptId: "a"};
  const f = frame({...task, reviewWait: {description: "Waiting for review", runId: "r1", merge: true}});
  f.settingsActions = {capabilities: [cap, {...cap, runId: "other"}, {...cap, target: {kind: "task", id: "T2"}}]};
  const pressed = [];
  const {doc, root, update} = await mount("tasks", {
    press: (...args) => { pressed.push(args.slice(0, 2)); },
    renderDiff(id, box) { assert.equal(id, "retained"); box.textContent = "Reviewed diff"; }
  });
  const d = details({...review, diffId: "retained"});
  update(f, "r1", d);
  assert.equal(root.one("ct-why").textContent, "Waiting for review");
  assert.deepEqual(root.one("ct-acts").children.map(b => b.textContent), ["Send back…"], "no merge without its capability");
  root.one("ct-toggle").onclick();
  root.button("Send back…").onclick();
  const input = root.one("ct-field");
  assert.equal(doc.activeElement, input);
  root.button("Send back").onclick();
  assert.deepEqual(pressed, [], "a reason is needed first");
  input.value = "Keep this";
  input.oninput();
  update({...f}, "r1", d);
  assert.equal(root.one("ct-field"), input);
  assert.match(root.textContent, /Reviewed diff/);
  f.settingsActions = {capabilities: [{...cap, revision: 6}]};
  update({...f}, "r1", d);
  assert.equal(root.one("ct-field").value, "Keep this");
  assert.equal(doc.activeElement, root.one("ct-field"));
  root.button("Send back").onclick();
  assert.deepEqual(pressed, [[{...cap, revision: 6}, {reason: "Keep this"}]]);
  update(frame(task), "r1");
  assert.ok(root.one("ct-field"), "the answered row stands still");
  await settled();
  root.one("ct-row").onpointerleave();
  assert.equal(root.one("ct-field"), undefined);
  assert.equal(doc.activeElement, root.one("ct-toggle"));
  assert.doesNotMatch(root.textContent, /Reviewed diff/);
});

test("an answered task keeps its place until the pointer leaves, so a second press never meets the next task", async () => {
  const pressed = [];
  let answer;
  const {root, doc, update} = await mount("tasks", {press: (cap, payload, button) => {
    pressed.push(cap.target.id);
    return new Promise(resolve => { answer = () => { button.disabled = false; resolve(); }; });
  }});
  const waits = id => ({...task, id, title: id, waiting: {code: "owner", label: "waits for you: its check failed"}});
  const show = (...tasks) => update({...frame(...tasks), settingsActions: {capabilities: tasks.filter(t => t.waiting)
    .map(t => ({op: "task/skip", target: {kind: "task", id: t.id}, runId: "r1", attemptId: "a"}))}}, "r1");
  const names = () => root.one("ct-lane").all("ct-name").map(n => n.textContent);
  const gone = {...task, title: "T1", state: "building"};
  const drop = i => root.one("ct-lane").all("ct-row")[i].button("Skip it and revise the plan");
  show(waits("T1"), waits("T2"), waits("T3"));
  const first = drop(0);
  first.onclick({detail: 1});
  show(gone, waits("T2"), waits("T3")); // The frame is here before the answer.
  assert.deepEqual(names(), ["T1", "T2", "T3"]);
  first.onclick({detail: 2});
  drop(1).onclick({detail: 1});
  assert.deepEqual(pressed, ["T1"], "one action at a time");
  answer();
  await settled();
  assert.deepEqual(names(), ["T1", "T2", "T3"]);
  assert.equal(drop(0), first);
  assert.equal(first.disabled, true, "the page's own reset does not open it again");
  first.onclick({detail: 1});
  assert.deepEqual(pressed, ["T1"]);
  root.one("ct-row").onpointerleave();
  assert.deepEqual(names(), ["T2", "T3"]);
  // Without a pointer that leaves (a finger), the next task answers at once.
  drop(0).onclick({detail: 1});
  answer();
  await settled();
  show(gone, {...gone, id: "T2", title: "T2"}, waits("T3"));
  drop(1).onclick({detail: 1});
  assert.deepEqual(pressed, ["T1", "T2", "T3"]);
  assert.deepEqual(names(), ["T3"]);
  // A refused action gives the buttons back.
  answer();
  await settled();
  root.one("ct-lane").one("ct-row").onpointerleave();
  assert.ok(!drop(0).disabled);
  // Another project does not wait.
  drop(0).onclick({detail: 1});
  update({...frame(waits("T9")), top: {run: "Other", project: "other"}}, "r2");
  assert.deepEqual(names(), ["T9"]);
  answer();
  await settled();
  assert.equal(doc.activeElement, null);
});

test("another engine is one press more, and only an engine that can work is offered", async () => {
  const cap = {op: "task/reassign", target: {kind: "task", id: "T1"}, runId: "r1", attemptId: "a"}, pressed = [];
  const {root, update} = await mount("tasks", {press: (...args) => { pressed.push(args.slice(0, 2)); }});
  const f = {...frame({...task, writer: "claude"}), workers: [{provider: "claude", installed: true, signedIn: true},
    {provider: "codex", installed: true, signedIn: true}, {provider: "agy", installed: true, signedIn: false}, {provider: "opencode"}]};
  f.settingsActions = {capabilities: [cap]};
  update(f, "r1");
  root.one("ct-toggle").onclick();
  const give = root.button("Give it to…");
  give.onclick();
  assert.deepEqual(root.one("ct-ask").children.map(b => b.children.at(-1).textContent), ["Codex"]);
  root.one("ct-ask").children[0].onclick();
  assert.deepEqual(pressed, [[cap, {provider: "codex"}]]);
  give.onclick();
  assert.equal(give.attrs["aria-expanded"], "false");
});

test("not reviewed is said plainly, and a failed task is not called built", async () => {
  const {root, update} = await mount("reviews");
  update(frame({...task, state: "merged"}, {...task, id: "T2", title: "Two", note: "check failed", waiting: {code: "owner", label: "its check failed"}},
    {...task, id: "T3", title: "Three", note: "built", waiting: {code: "owner", label: "merge it"}}), "r1", details());
  assert.deepEqual(root.all("ct-name").map(n => n.textContent), ["Parse input", "Three"]);
  assert.deepEqual(root.all("ct-result").map(n => n.textContent), ["Not reviewed", "Not reviewed"]);
  assert.match(root.textContent, /It was merged, and nobody else has read it\..*It is built, and nobody else has read it yet\./);
});

test("styles follow the Console's tokens, with visible focus, phone targets and calm motion", () => {
  assert.doesNotMatch(css, /@import|@font-face|url\(|#[0-9a-f]{3,8}[;,} ](?![^{]*\{)/);
  for (const name of ["sans", "mono", "text", "muted", "line", "accent", "warn", "ok", "radius", "radius-sm"]) assert.ok(css.includes("var(--" + name + ")"), name);
  assert.match(css, /:focus-visible \{ outline:2px solid var\(--accent\)/);
  assert.match(css, /max-width:640px\), \(pointer:coarse\)[^}]*min-height:44px; min-width:44px/);
  assert.match(css, /overflow-wrap:anywhere/);
  assert.match(css, /prefers-reduced-motion:no-preference/);
  assert.doesNotMatch(css, /transition:[^;}]*(?:width|height|margin|left|top)/);
});

test("worker clocks follow the current lane index without resetting on idle paints", async () => {
  const {root, update} = await mount();
  const f = frame({...task, state: "review"});
  const lane = {task: "review T1 Parse input", reviewing: true, name: "Reviewer", elapsedSec: 252,
    signal: {state: "quiet", at: "2026-01-01T12:00:00Z"}, lastSignalSec: 20};
  f.lanes = {items: [{task: "T10", elapsedSec: 99}, lane]};
  update(f, "r1");
  const button = root.one("ct-toggle");
  assert.match(button.textContent, /4m 12s · last sign 20s ago/);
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

test("an open task gives its own address, and nothing else of the page's", async t => {
  const {root, update, destroy} = await mount();
  const old = ["location", "navigator"].map(k => [k, Object.getOwnPropertyDescriptor(globalThis, k)]);
  t.after(() => { destroy(); for (const [k, d] of old) d ? Object.defineProperty(globalThis, k, d) : delete globalThis[k]; });
  const copied = [];
  let refuse = false;
  const put = (k, value) => Object.defineProperty(globalThis, k, {value, configurable: true});
  put("location", {origin: "http://127.0.0.1:7000", pathname: "/", search: "?token=secret", hash: "#console/tasks"});
  put("navigator", {clipboard: {writeText: async text => { if (refuse) throw new Error("no"); copied.push(text); }}});
  update(frame(task));
  const button = root.all().find(e => e.className === "ct-copylink");
  await button.onclick();
  assert.deepEqual(copied, ["http://127.0.0.1:7000/#console/tasks/T1"]);
  assert.equal(button.textContent, "Copied");
  refuse = true;
  await button.onclick();
  assert.equal(button.textContent, copied[0], "the address can be selected when the browser does not copy");
});
