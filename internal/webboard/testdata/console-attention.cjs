// Run standalone or with the real projected frames supplied by the Go test.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const read = name => fs.readFileSync(__dirname + "/../page/" + name, "utf8");
let now = 0;
const context = {performance: {now: () => now}};
vm.runInNewContext(read("console-attention.js").replace(/^export /gm, ""), context);
const settle = () => new Promise(resolve => setImmediate(resolve));

class Element {
  constructor(tag, doc) {
    this.ownerDocument = doc;
    this.tagName = tag.toUpperCase();
    this.attrs = {};
    this.children = [];
    this.text = "";
  }
  append(...children) {
    for (const child of children) {
      child.parent = this;
      this.children.push(child);
    }
  }
  replaceChildren(...children) {
    for (const child of this.children) child.parent = null;
    this.text = "";
    this.children = [];
    this.append(...children);
  }
  set textContent(value) { this.replaceChildren(); this.text = value; }
  get textContent() { return this.text + this.children.map(c => c.textContent).join(""); }
  get firstChild() { return this.children[0]; }
  get lastChild() { return this.children.at(-1); }
  get isConnected() { return this === this.ownerDocument.root || !!this.parent?.isConnected; }
  contains(child) { return !!child && (child === this || this.contains(child.parent)); }
  closest() { return this.hidden ? this : this.parent?.closest(); }
  setAttribute(key, value) { this.attrs[key] = value; }
  addEventListener(event, fn) { this["on" + event] = fn; }
  removeAttribute(key) { delete this.attrs[key]; }
  focus() {
    const old = this.ownerDocument.activeElement;
    if (old !== this) for (let p = old; p; p = p.parent) p.onfocusout?.();
    this.ownerDocument.activeElement = this;
  }
  click() { this.onclick(); }
  all(tag) {
    return [...(this.tagName === tag ? [this] : []), ...this.children.flatMap(c => c.all(tag))];
  }
}

function mount(controller) {
  const doc = {createElement: tag => new Element(tag, doc)};
  const root = doc.root = doc.createElement("div");
  const view = context.createAttention(root, controller);
  function one(tag) {
    assert.equal(root.all(tag).length, 1, tag);
    return root.all(tag)[0];
  }
  function button(label) {
    const b = root.all("BUTTON").find(b => b.textContent === label);
    assert.ok(b, "missing " + label);
    return b;
  }
  function key(key, target = one("SECTION"), options = {}) {
    target.focus();
    let prevented = false;
    one("SECTION").onkeydown({key, target, preventDefault() { prevented = true; }, stopPropagation() {}, ...options});
    return prevented;
  }
  return {root, doc, one, button, key, ...view};
}

function decision(kind, choices, extra = {}) {
  const tokens = {};
  for (const c of choices) tokens["choice:" + c.id + "/" + (c.value || "")] = "first";
  return {
    console: {mode: "auto", attention: {kind: "decision", remaining: 1}},
    act: {card: kind, tokens},
    inbox: {open: ["", ""], lines: ["Review", "check the requirements"]},
    decision: {kind, title: "Review", summary: "Changes", revision: kind + ":1", choices, ...extra}
  };
}

const plan = decision("plan", [
  {id: "from-you.decide", value: "allow", label: "Approve", key: "⏎/y"},
  {id: "from-you.decide", value: "deny", label: "Not now", key: "n"}
], {plan: {id: "P", version: 1, digest: "first", tasks: [{id: "T1", checks: ["Check links"]}]}});
const rotated = JSON.parse(JSON.stringify(plan));
rotated.act.tokens["choice:from-you.decide/allow"] = "second";
const [first, second] = process.argv.includes("--frames") ? JSON.parse(fs.readFileSync(0, "utf8")) : [plan, rotated];

async function keyboard() {
  const sent = [];
  // Exercise the existing decision request builder against the displayed frame.
  const app = read("app.js");
  const bridge = {act(body) { sent.push(body); return {status: "done"}; }};
  vm.runInNewContext(app.slice(app.indexOf("  function decide("), app.indexOf("  document.addEventListener", app.indexOf("  function decide("))) +
    app.slice(app.indexOf("  function cardBinding("), app.indexOf("  function sameCardBinding(")), bridge);
  const v = mount(bridge);
  v.update(first);
  assert.match(v.root.textContent, /1 of 2/);
  assert.match(v.root.textContent, /Check links/);
  const old = v.button("Approve");
  old.click();
  now += 500;
  assert.ok(v.key("Enter"));
  assert.ok(v.key("Enter", old));
  v.key("y"); v.key("Enter", v.one("SECTION"), {repeat: true});
  v.key("y"); v.key("Escape"); v.key("Enter");
  v.key("y"); v.update(second); v.key("Enter");
  assert.equal(sent.length, 0);
  v.key("y"); v.key("Enter"); old.click();
  assert.equal(sent.length, 1);
  assert.equal(sent[0].card, first.act.card);
  assert.equal(sent[0].cardRevision, "plan:1");
  assert.equal(sent[0].planDigest, "first");
  assert.equal(sent[0].value, "allow");
  await settle();
  v.update(second);
  assert.ok(v.button("Done"));
  assert.match(v.root.textContent, /1 of 2/);
  const changed = {...plan, decision: {...plan.decision, revision: "plan:2"}};
  v.update(changed);
  now += 500;
  old.click();
  v.key("n"); v.key("Enter");
  assert.equal(sent.length, 2);
  assert.equal(sent[1].value, "deny");
  assert.equal(sent[1].cardRevision, "plan:2");
  v.update({...plan, console: {mode: "manual", attention: {kind: "decision"}}});
  now += 500;
  v.key("y"); v.key("Enter");
  assert.equal(sent.length, 2);
  assert.doesNotMatch(v.root.textContent, /1 of/);
  v.update({...plan, act: null, inbox: {lines: []}});
  assert.equal(v.root.all("BUTTON").length, 0);
  v.destroy();
}

async function race() {
  let winner, finish;
  function client(name) {
    return mount({decide() {
      if (winner) return {status: "stale"};
      winner = name;
      return new Promise(resolve => { finish = resolve; });
    }});
  }
  const a = client("a"), b = client("b");
  for (const v of [a,b]) v.update(plan);
  now += 500;
  a.button("Approve").click();
  a.button("Sending…").click();
  b.button("Approve").click();
  await settle();
  assert.equal(winner, "a");
  assert.match(b.root.textContent, /Review the current card/);
  const next = decision("ask", [{id: "card.choose", value: "ask:0", label: "Pick", key: "1"}]);
  for (const v of [a,b]) {
    v.update(next);
    v.update(next);
    assert.ok(v.button("Pick"));
  }
  finish({status: "done", text: "Old response"});
  await settle();
  assert.doesNotMatch(a.root.textContent, /Old response/);
  a.update(null);
  assert.equal(a.root.all("SECTION").length, 0);
}

async function edits() {
  const sent = [];
  const v = mount({decide(c, extra) {
    sent.push(extra);
    if (!extra.confirmed && c.id === "inbox.return") {
      return {status: "done", confirm: {label: "Send back", prompt: "Reason", text: true}};
    }
    if (sent.length === 2) return {status: "refused", text: "Reason required"};
    throw Error("lost response");
  }});
  const f = decision("inbox", [{id: "inbox.return", label: "Return"}]);
  v.update(f);
  now += 500;
  v.button("Return").click();
  await settle();
  const note = v.one("TEXTAREA");
  assert.equal(v.doc.activeElement, note);
  note.value = "Please revise";
  note.oninput();
  v.key("y", note); v.key("Enter", note);
  v.button("Send back").click();
  assert.equal(sent.length, 1);
  v.update({...f, act: {card: f.act.card, tokens: {"choice:inbox.return/": "confirm"}}});
  v.button("Send back").click();
  await settle();
  assert.match(v.root.textContent, /Reason required/);
  assert.equal(sent[1].confirmed, true);
  assert.equal(sent[1].text, note.value);
  v.update({...f, act: {card: f.act.card, tokens: {"choice:inbox.return/": "new"}}});
  assert.equal(v.doc.activeElement, note);
  assert.equal(v.one("TEXTAREA").value, "Please revise");
  v.button("Send back").click();
  await settle();
  v.update(f);
  v.button("Send back").click();
  assert.equal(sent.length, 3);
  assert.match(v.root.textContent, /Outcome unknown/);
  assert.equal(v.one("TEXTAREA").value, "Please revise");
  const req = decision("requirements", [{id: "requirements.edit", label: "Edit"}],
    {lines: [{key: "a", text: "Old"}, {key: "b", text: "Other"}]});
  v.update(req);
  now += 500;
  v.button("Edit").click();
  const pick = v.one("SELECT");
  pick.value = "b"; pick.onchange();
  assert.equal(v.one("TEXTAREA").value, "Other");
  v.one("TEXTAREA").value = "Revised";
  v.button("Send the edit").click();
  assert.equal(sent[3].line, "b");
  assert.equal(sent[3].text, "Revised");
}

async function review() {
  const calls = [], pages = [];
  let stale = false;
  const v = mount({
    work(cap, payload) { calls.push({cap, payload}); return {status: "interrupted"}; },
    evGet(path) {
      pages.push(path);
      if (stale) return {ok: false, code: 409};
      if (path.endsWith("next")) return {ok: true, d: {text: "", note: "Binary file"}};
      return {ok: true, d: {text: "diff --git a/a b/a\n@@ -1 +1 @@\n-before\n+after\ndiff --git a/b b/b\n<literal>", next: "next"}};
    }
  });
  const task = {task: "T1", diffId: "part/1", result: "one"};
  const review = {card: "owner", task: task.task, attemptId: "attempt", details: {run: "R", tasks: [task]}};
  const caps = ["task/accept", "task/return"].map(op => ({op, target: {kind: "task", id: task.task},
    runId: "R", revision: 4, attemptId: "attempt", token: "available"}));
  const f = {console: {mode: "auto", attention: {kind: "owner"}}, act: {card: "owner", tokens: {}},
    settingsActions: {capabilities: caps}};
  v.update(f, {review: {...review, card: "different"}});
  assert.equal(v.root.all("BUTTON").length, 0);
  v.update(f, {review: {...review, attemptId: "previous"}});
  assert.deepEqual(v.root.all("BUTTON").map(b => b.textContent), ["Open diff"]);
  v.update(f, {review});
  now += 500;
  v.button("Open diff").click();
  await settle();
  assert.equal(pages[0], "/api/details/page?id=part%2F1");
  assert.match(v.one("PRE").textContent, /after/);
  v.button("b").click();
  assert.match(v.one("PRE").textContent, /<literal>/);
  v.button("Next files").click();
  await settle();
  assert.match(v.root.textContent, /Binary file/);
  v.button("Previous files").click();
  await settle();
  v.key("n"); v.key("Enter");
  const note = v.one("TEXTAREA");
  note.value = "Add tests"; note.oninput();
  const old = v.button("Send back");
  v.update(f, {review});
  assert.equal(v.doc.activeElement, note);
  old.click();
  await settle();
  old.click();
  assert.equal(calls.length, 1);
  assert.equal(calls[0].cap, caps[1]);
  assert.equal(calls[0].payload.reason, "Add tests");
  assert.equal(v.one("TEXTAREA").value, "Add tests");
  task.result = "two"; task.diffId = "changed";
  v.update(f, {review});
  now += 500;
  old.click();
  stale = true;
  v.button("Open diff").click();
  await settle();
  v.button("Accept task").click();
  assert.equal(calls.length, 1);
  assert.match(v.root.textContent, /reviewed result changed/);
}

async function owner() {
  const sent = [];
  const v = mount({decide(c) { sent.push(c.value); return {status: "queued"}; },
    work(c, p) { sent.push(p.text); return {status: "applied"}; }});
  const home = decision("guard", [
    {id: "card.choose", value: "guard:0", label: "Switch"},
    {id: "card.choose", value: "guard:1", label: "Wait for reset"}
  ], {title: "Switch Codex home?", lines: [{label: "Current", text: "A resets at 16:00"}, {label: "Candidate", text: "B has 40% left"}]});
  v.update(home);
  now += 500;
  assert.match(v.root.textContent, /B has 40% left/);
  v.key("y"); v.key("Enter");
  assert.ok(v.button("Wait for reset"));
  assert.equal(sent.length, 0);
  v.button("Switch").click();
  await settle();
  assert.deepEqual(sent, ["guard:0"]);
  assert.match(v.root.textContent, /Waiting for the Board/);
  const warning = {reason: "Warm", reading: "93 °C", suggestion: "Consider fewer workers"};
  v.update({console: {mode: "manual", status: {thermalGuard: true}}}, {warning});
  assert.match(v.root.textContent, /Warm · 93 °C · Consider fewer workers/);
  assert.equal(v.root.all("SECTION").length, 0);
  v.update({console: {mode: "manual", status: {thermalGuard: true}}});
  assert.equal(v.root.textContent, "");
  v.update({...plan, settingsActions: {capabilities: [{op: "run/plan.comment", token: "available", target: {kind: "run"}}]}});
  now += 500;
  v.button("Request plan edits").click();
  v.one("TEXTAREA").value = "Split the task";
  v.button("Send the edit").click();
  await settle();
  assert.equal(sent[1], "Split the task");
  assert.ok(v.button("Approve"));
  const ask = decision("ask", [{id: "card.choose", value: "ask:0", key: "1", label: "First"}]);
  v.update(ask);
  now += 500;
  v.root.hidden = true;
  v.button("First").click();
  v.root.hidden = false;
  v.key("1");
  assert.deepEqual(sent, ["guard:0", "Split the task", "ask:0"]);
}

function styles() {
  const css = read("console-attention.css");
  for (const value of ["#111318", "#41b8ee", "#ffffff", "#09608f", '[data-theme="light"]',
    "border-radius: 6px", "border-radius: 4px", "focus-visible", "max-width: 640px",
    "min-width: 44px", "min-height: 44px", "overflow-wrap: anywhere", "ui-monospace", "-apple-system"]) {
    assert.ok(css.includes(value), value);
  }
  assert.doesNotMatch(css, /@import|@font-face|url\(/i);
}

(async () => {
  styles();
  await keyboard();
  await race();
  await edits();
  await review();
  await owner();
})().catch(err => { console.error(err); process.exitCode = 1; });
