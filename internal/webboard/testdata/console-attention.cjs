// Run standalone or with the real projected frames supplied by the Go test.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const read = name => fs.readFileSync(__dirname + "/../page/" + name, "utf8");
let now = 0;
// Timers run only when a test says that their time has come.
const timers = new Map();
const context = {performance: {now: () => now}, clearTimeout: id => timers.delete(id),
  setTimeout(fn, ms) { const id = {}; timers.set(id, [fn, ms]); return id; }};
const elapse = ms => { for (const [id, [fn, at]] of timers) if (at <= ms) { timers.delete(id); fn(); } };
vm.runInNewContext((read("console-engines.js") + read("console-diff.js") + read("console-attention.js")).replace(/^import .*$/gm, "").replace(/^export /gm, ""), context);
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
  remove() { if (this.parent) this.parent.children.splice(this.parent.children.indexOf(this), 1); this.parent = null; }
  cloneNode() {
    const copy = Object.assign(new Element(this.tagName, this.ownerDocument), {className: this.className, text: this.text});
    copy.attrs = {...this.attrs};
    copy.append(...this.children.map(c => c.cloneNode()));
    return copy;
  }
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
  vm.runInNewContext(app.slice(app.indexOf("  function decide("), app.indexOf("  var pending = false")) +
    app.slice(app.indexOf("  function cardBinding("), app.indexOf("  function sameCardBinding(")), bridge);
  const v = mount(bridge);
  v.update(first);
  assert.match(v.root.textContent, /1 of 2/);
  assert.match(v.root.textContent, /Check links/);
  const old = v.button("Approve");
  old.click();
  now += 500;
  assert.ok(v.key("Enter"));
  // On a button Enter is the browser's own click, but a held key is not.
  assert.ok(!v.key("Enter", old));
  assert.ok(v.key("Enter", old, {repeat: true}));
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
  assert.equal(v.button("Approve").attrs["data-state"], "done");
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
  // Without authority there is no answer. What else waits is still counted.
  assert.deepEqual(v.root.all("BUTTON").map(b => b.textContent), ["2 wait for you"]);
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
  assert.equal(a.button("Approve").attrs["data-state"], "sending");
  a.button("Approve").click();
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

// A tool of the engine is asked for in plain words, with its file on a line of
// its own, and a refusal asks why in a person's words.
async function toolWords() {
  const v = mount({decide(c, extra) {
    if (!extra.confirmed) return {status: "done", confirm: {label: "Confirm Deny with a reason", prompt: "Reason then Enter: ", text: true}};
    return {status: "done", text: "Request denied."};
  }});
  const f = decision("inbox", [{id: "inbox.return", label: "Deny with a reason"}]);
  f.decision.title = "Allow marshal-tool Write /p/demo/a.txt?";
  f.decision.summary = "this tool call · The Marshal asked to run Write in the native chat.";
  v.update(f);
  assert.match(v.root.textContent, /Let Marshal write this file\?/);
  assert.match(v.root.textContent, /\/p\/demo\/a\.txt/);
  assert.doesNotMatch(v.root.textContent, /marshal-tool|native chat/);
  now += 500;
  v.button("Deny with a reason").click();
  await settle();
  assert.match(v.root.textContent, /Why not\?/);
  assert.doesNotMatch(v.root.textContent, /then Enter|Confirm Deny/);
  assert.ok(v.button("Deny with this reason"));
  f.decision.title = "Allow marshal-tool mcp__notes__add?";
  const other = mount({});
  other.update(f);
  assert.match(other.root.textContent, /Let Marshal use mcp__notes__add\?/);
}

// A build whose check failed is one card with its ways on, and no command to type.
async function failedCheck() {
  const words = "order-4: check failed: cmp: d.txt: No such file — not offered for merge: fix it (/marshal build order-4), change the check (/marshal edit order-4 check …) or drop it";
  const cap = (op, target) => ({op, token: "t", runId: "r", taskId: "order-4", target});
  const f = {console: {mode: "manual", attention: {kind: "chat", remaining: 0}}, act: {card: "failed", tokens: {}},
    inbox: {lines: [], open: []}, nowLine: {chatPrompt: words}, settingsActions: {capabilities: [
      cap("manual/build", {kind: "run", id: "r"}), cap("manual/drop", {kind: "run", id: "r"}), cap("manual/merge", {kind: "run", id: "r"}),
      cap("task/return", {kind: "task", id: "order-4"})]}};
  const pressed = [], went = [];
  const v = mount({work: async c => { pressed.push(c.op); return {status: "started"}; }, go: to => went.push(to)});
  v.update(f);
  assert.match(v.root.textContent, /The check of order-4 failed/);
  assert.match(v.root.textContent, /cmp: d\.txt: No such file/);
  assert.doesNotMatch(v.root.textContent, /\/marshal|not offered/);
  assert.ok(v.button("Return"));
  now += 500;
  v.button("Open Tasks").click();
  assert.deepEqual(went, ["tasks"]);
  v.button("Build again").click();
  await settle();
  assert.deepEqual(pressed, ["manual/build"]);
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
  assert.match(v.root.textContent, /Nobody knows yet whether this was done/);
  assert.equal(v.one("TEXTAREA").value, "Please revise");
  const req = decision("requirements", [{id: "requirements.edit", label: "Edit"}],
    {lines: [{key: "a", text: "Old"}, {key: "b", text: "Other"}]});
  v.update(req);
  now += 500;
  v.button("Edit").click();
  // A line, or its name above the note, is the one to change.
  assert.equal(v.one("TEXTAREA").value, "Old");
  v.button("b").click();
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
  assert.match(v.root.textContent, /Marshal is on it/);
  const warning = {reason: "Warm", reading: "93 °C", suggestion: "Consider fewer workers"};
  v.update({console: {mode: "manual", status: {thermalGuard: true}}}, {warning});
  assert.match(v.root.textContent, /Warm · 93 °C · Consider fewer workers/);
  assert.equal(v.root.all("SECTION").length, 0);
  v.update({console: {mode: "manual", status: {thermalGuard: true}}});
  assert.equal(v.root.textContent, "");
  // A core file changed outside Marshal is named in both modes, after a machine warning.
  for (const mode of ["manual", "auto"]) {
    v.update({console: {mode, status: {coreCopyNotice: "A file was changed"}}});
    assert.equal(v.root.textContent, "A file was changed");
  }
  v.update({console: {mode: "manual", status: {coreCopyNotice: "A file was changed"}}}, {warning});
  assert.doesNotMatch(v.root.textContent, /A file was changed/);
  v.update({...plan, settingsActions: {capabilities: [{op: "run/plan.comment", token: "available", target: {kind: "run"}}]}});
  now += 500;
  v.button("Request plan edits").click();
  v.one("TEXTAREA").value = "Split the task";
  v.button("Send the edit").click();
  await settle();
  assert.equal(sent[1], "Split the task");
  assert.ok(v.button("Approve"));
  assert.doesNotMatch(v.root.textContent, /Nothing is delivered/);
  const ask = decision("ask", [{id: "card.choose", value: "ask:0", key: "1", label: "First"}]);
  v.update(ask);
  now += 500;
  v.root.hidden = true;
  v.button("First").click();
  v.root.hidden = false;
  v.key("1");
  assert.deepEqual(sent, ["guard:0", "Split the task", "ask:0"]);
}

// The place rises for a new card only, and a gone card is a dead picture that
// never holds up the next one.
function motion() {
  const v = mount({decide() {}});
  const place = () => v.root.children[2].children[0];
  const ghost = () => v.root.children[2].children[1];
  const entering = () => "data-enter" in place().attrs;
  const card = () => v.one("SECTION");
  const shown = JSON.parse(JSON.stringify(plan));
  shown.decision.revision = "motion:1";
  v.update(shown);
  assert.ok(entering());
  // An animation inside the card is not the card's own.
  place().onanimationend({target: card()});
  assert.ok(entering());
  place().onanimationend({target: place()});
  assert.ok(!entering());
  // A paint, a fresh token, other words and late evidence keep the card still.
  const token = JSON.parse(JSON.stringify(shown));
  token.act.tokens["choice:from-you.decide/allow"] = "third";
  const words = JSON.parse(JSON.stringify(token));
  words.decision.summary = "Other words";
  for (const f of [shown, token, words]) {
    card().offsetHeight = 100;
    v.update(f);
    assert.ok(!entering());
    assert.ok(!ghost());
  }
  assert.match(card().textContent, /Other words/);
  // Stepping to another row and back moves nothing.
  for (const label of ["Next", "Previous"]) {
    card().offsetHeight = 100;
    v.root.all("BUTTON").find(b => b.attrs["aria-label"] === label).click();
    assert.ok(!entering() && !ghost(), label);
  }
  // Answered: the next card is there at once, under the picture of the old one.
  const old = card(), next = decision("ask", [{id: "card.choose", value: "ask:0", label: "Pick", key: "1"}]);
  old.offsetHeight = 100;
  v.update(next);
  assert.ok(entering());
  assert.ok(!old.isConnected);
  assert.ok(place().children[0].textContent.includes("Pick"));
  assert.equal(ghost().className, "ca-face ca-ghost");
  assert.equal(ghost().attrs["aria-hidden"], "true");
  assert.ok("inert" in ghost().attrs);
  assert.ok(ghost().all("BUTTON").every(b => !b.onclick));
  // Its evidence arrives while it still rises: drawn again, not started again.
  const late = JSON.parse(JSON.stringify(next));
  late.decision.summary = "Late facts";
  const before = [...timers.keys()];
  v.update(late);
  assert.ok(entering() && ghost());
  assert.deepEqual([...timers.keys()], before);
  // Without animationend the picture goes after 150 ms, and the mark later.
  elapse(149);
  assert.ok(ghost());
  elapse(150);
  assert.ok(!ghost() && entering());
  elapse(400);
  assert.ok(!entering());
  assert.equal(timers.size, 0);
  // The last card leaves too. A lost connection is no answer, and the same
  // card after it is not new.
  card().offsetHeight = 100;
  v.update(null);
  assert.ok(!ghost() && !v.root.all("SECTION").length);
  v.update(late);
  assert.ok(!entering());
  card().offsetHeight = 100;
  v.update({console: {mode: "auto"}});
  assert.ok(ghost() && !place().firstChild);
  ghost().onanimationend({});
  assert.ok(!ghost());
  // In a hidden tab nothing moves.
  v.doc.hidden = true;
  v.update(shown);
  assert.ok(!entering());
  card().offsetHeight = 100;
  v.update(next);
  assert.ok(!entering() && !ghost());
  v.destroy();
  assert.equal(timers.size, 0);
}

// Text that is cut says so, and all of it can be shown.
function facts() {
  const lines = ["scope", "don't touch", "output"].map(key => ({key, label: key, text: "Text of " + key, note: "· Owner request"}));
  const v = mount({decide() {}});
  let resized;
  context.ResizeObserver = class { constructor(fn) { resized = fn; } observe(node) { this.node = node; } };
  v.update(decision("requirements", [{id: "requirements.confirm", label: "Confirm all"}], {lines}));
  delete context.ResizeObserver;
  assert.match(v.root.textContent, /scope · Text of scope · Owner request/);
  const box = v.one("SECTION").children[1], has = label => v.root.all("BUTTON").some(b => b.textContent === label);
  assert.ok(!has("Show all"));
  Object.assign(box, {clientHeight: 100, scrollHeight: 260});
  resized();
  const all = v.button("Show all");
  assert.equal(all.attrs["aria-expanded"], "false");
  all.click();
  assert.equal(box.className, "ca-facts ca-open");
  assert.equal(v.button("Show less").attrs["aria-expanded"], "true");
  box.clientHeight = 260;
  resized();
  assert.ok(has("Show less"));
  box.clientHeight = 100;
  all.click();
  assert.equal(box.className, "ca-facts");
  assert.ok(has("Show all"));
  box.clientHeight = 260;
  resized();
  assert.ok(!has("Show all") && has("Confirm all"));
  // The sentence after the Accept names it itself.
  v.update(decision("architecture", [], {lines: [{label: "After Accept", text: "Accept lets the Marshal plan and build."}]}));
  assert.match(v.root.textContent, /Accept lets the Marshal/);
  assert.doesNotMatch(v.root.textContent, /After Accept/);
  v.destroy();
}

// Old worker records have three answers. Opening the list is not one of them:
// the card comes back with the list and both answers.
async function oldWorkers() {
  for (const mode of ["auto", "manual"]) {
    const sent = [];
    const v = mount({decide: c => { sent.push(c.id); return {status: c.id === "old-workers.remove" ? "started" : "done"}; }});
    const card = (list, extra) => {
      const f = decision("old-workers", [
        {id: "old-workers.remove", label: "Remove them", key: "y"},
        {id: "old-workers.keep", label: "Keep", key: "n"},
        {id: "old-workers.list", label: list, key: "l"}], extra);
      f.console.mode = mode;
      return f;
    };
    v.update(card("Show the list"));
    // The first place is under the pointer that pressed the card before.
    assert.deepEqual(v.root.all("BUTTON").map(b => b.textContent).filter(t => /^(?:Keep|Show the list|Remove them)$/.test(t)),
      ["Keep", "Show the list", "Remove them"]);
    now += 1000;
    v.key("Enter");
    v.key("y");
    v.key("Enter");
    await settle();
    assert.deepEqual(sent, []);
    v.button("Show the list").click();
    await settle();
    v.update(card("Hide the list", {revision: "old-workers:1:list", lines: [{label: "2026-12-01 10:00", text: "1 worker · run one"}]}));
    now += 1000;
    assert.match(v.root.textContent, /run one/);
    assert.match(v.button("Keep").className, /ca-primary/, "what cannot be undone is not the main answer");
    assert.doesNotMatch(v.button("Remove them").className, /ca-primary/);
    v.button("Remove them").click();
    await settle();
    assert.deepEqual(sent, ["old-workers.list", "old-workers.remove"]);
    v.destroy();
  }
}

// An adapter that is being set up asks nothing: no waiting clock, and its
// progress moves on the same card.
async function adapterProgress() {
  const v = mount({decide() {}});
  const at = (card, line) => {
    const f = decision("adapter", [], {title: "Setting up Claude Code…", summary: line, revision: "adapter:claude:2"});
    f.act.card = card;
    return f;
  };
  v.update(at("a", "Looking for the newest version."));
  const card = v.one("SECTION");
  now += 5000;
  v.update(at("b", "12 of 40 MB"));
  assert.equal(v.one("SECTION"), card);
  assert.match(v.root.textContent, /12 of 40 MB/);
  assert.doesNotMatch(v.root.textContent, /waits \d|Looking for/);
}

// Every line of a long file keeps its colour, a part at a time.
// The figures of the used-up account's question move in place. Another
// account on offer is another card.
async function codexAccount() {
  const sent = [];
  const v = mount({decide(c, extra, label, shown) {
    sent.push([c.value, shown.act.card, shown.decision.revision]);
    return new Promise(() => {});
  }});
  const at = (card, left, revision = "codex-account:1:home:b", name = "Codex 2") => {
    const f = decision("codex-account", [
      {id: "from-you.decide", value: "allow", label: "Switch to " + name, key: "⏎/y"},
      {id: "from-you.decide", value: "deny", label: "Wait for reset", key: "n"}
    ], {title: "Switch the Codex account?", summary: "Codex has no limit left. It resets 11:05 (in " + left + ").",
      revision, lines: [{label: name, text: "has room now · 5h 47% used"}]});
    f.act.card = card;
    return f;
  };
  v.update(at("a", "1h05m"));
  const card = v.one("SECTION"), change = v.button("Switch to Codex 2");
  assert.match(v.root.textContent, /has room now/);
  now += 500;
  v.update(at("b", "1h04m"));
  assert.equal(v.one("SECTION"), card);
  assert.match(v.root.textContent, /in 1h04m/);
  assert.doesNotMatch(v.root.textContent, /1h05m/);
  v.key("Enter");
  assert.equal(sent.length, 0);
  change.click();
  assert.deepEqual(sent, [["allow", "b", "codex-account:1:home:b"]]);
  v.update(at("c", "1h03m", "codex-account:1:home:c", "Codex 3"));
  assert.notEqual(v.one("SECTION"), card);
  now += 500;
  v.button("Wait for reset").click();
  assert.deepEqual(sent[1], ["deny", "c", "codex-account:1:home:c"]);
  // Answered on the other surface.
  v.update({console: {mode: "auto"}, act: {tokens: {}}});
  assert.equal(v.root.all("SECTION").length, 0);
  v.destroy();

  // A click that crossed a moving figure is refused and can be made again,
  // also when the new frame came before the refusal. An unknown outcome
  // stays closed: it may have been carried out.
  for (const early of [false, true]) {
    const replies = [{status: "stale", text: "The card changed."}, {status: "unknown"}], cards = [];
    const w = mount({decide(c, extra, label, shown) { cards.push(shown.act.card); return replies.shift(); }});
    w.update(at("a", "1h05m"));
    now += 500;
    const b = w.button("Wait for reset");
    b.click();
    if (early) w.update(at("b", "1h04m"));
    await settle();
    if (!early) {
      assert.equal(b.attrs["aria-disabled"], "true");
      w.update(at("b", "1h04m"));
    } else w.update(at("b", "1h04m"));
    assert.equal(b.attrs["aria-disabled"], undefined);
    b.click();
    await settle();
    assert.deepEqual(cards, ["a", "b"]);
    w.update(at("c", "1h03m"));
    b.click();
    assert.equal(cards.length, 2);
    assert.equal(b.attrs["aria-disabled"], "true");
    w.destroy();
  }
}

async function longDiff() {
  const text = "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +1 @@\n" + Array.from({length: 4500}, (_, i) => (i % 2 ? "-" : "+") + i).join("\n");
  const v = mount({evGet: () => ({ok: true, d: {text}})});
  const task = {task: "T1", diffId: "p", result: "one"};
  v.update({console: {mode: "auto", attention: {kind: "owner"}}, act: {card: "owner", tokens: {}}},
    {review: {card: "owner", task: "T1", attemptId: "a", details: {run: "R", tasks: [task]}}});
  v.button("Open diff").click();
  await settle();
  const lines = () => v.one("PRE").children;
  assert.equal(lines().length, 2000);
  assert.deepEqual(lines().slice(0, 3).map(l => [l.className, l.attrs["data-s"], l.textContent].join("|")),
    ["cd-meta||Line 1\n", "cd-add|+|0\n", "cd-del|−|1\n"]);
  v.button("Show more lines").click();
  v.button("Show more lines").click();
  assert.equal(lines().length, 4501);
  assert.equal(lines().at(-1).className, "cd-del");
  assert.ok(!v.root.all("BUTTON").some(b => b.textContent === "Show more lines"));
  v.destroy();
}

function styles() {
  const css = read("console-attention.css");
  for (const value of ["var(--panel)", "var(--accent)", "var(--radius-lg)", "var(--radius-md)", "focus-visible", "max-width: 640px",
    "min-width: 44px", "min-height: 44px", "overflow-wrap: anywhere", "var(--mono)", "var(--sans)"]) {
    assert.ok(css.includes(value), value);
  }
  assert.doesNotMatch(css, /@import|@font-face|url\(/i);
}

// Whatever moves the answers, a press just after it counts for none of them.
async function stillness() {
  const sent = [];
  const v = mount({decide: choice => { sent.push(choice.value); return {status: "started"}; }});
  v.update(decision("delivery", [{id: "from-you.decide", value: "allow", label: "Deliver"}, {id: "from-you.decide", value: "defer", label: "Not now"}]));
  elapse(400); // The card has risen into its place.
  const row = v.button("Deliver").parent.parent, place = {top: 600, left: 360};
  row.getBoundingClientRect = () => ({...place});
  const press = (label, detail = 1) => { const b = v.button(label); b.onpointerdown({timeStamp: now}); b.onclick({detail}); };
  v.button("Deliver").onpointerdown({timeStamp: now}); // Where the row stands is known from here on.
  for (const move of [{top: 504}, {left: 180}]) {
    now += 2000;
    Object.assign(place, move);
    now += 40;
    press("Not now");
    assert.deepEqual(sent, []);
    assert.match(v.root.textContent, /The buttons had just moved. Press again./);
    press("Not now", 2);
    now += 400;
    press("Not now");
    assert.deepEqual(sent, [], "it stands still for less than half a second");
  }
  // The page can move under the finger that already presses. That press counts.
  now += 2000;
  const deliver = v.button("Deliver");
  deliver.onpointerdown({timeStamp: now});
  place.top = 560;
  deliver.onclick({detail: 1});
  await settle();
  assert.deepEqual(sent, ["allow"]);
  v.destroy();
}

function paused(cause, caps = []) {
  return {console: {mode: "manual", attention: {kind: "pause", remaining: 0}}, act: {card: "auth", tokens: {"choice:pause/continue/": "t"}},
    inbox: {lines: [], open: []}, settingsActions: {capabilities: caps},
    paused: {kind: "auth", title: "Paused · codex not signed in", cause, will: "retry T02.", tasks: [], actions: [], binding: "b"}};
}

// The way a card rises into its place is no move of its buttons.
async function rise() {
  const sent = [];
  const v = mount({decide: choice => { sent.push(choice.value); return {status: "started"}; }});
  v.update(decision("delivery", [{id: "from-you.decide", value: "allow", label: "Deliver"}]));
  const deliver = v.button("Deliver"), place = {top: 640, left: 360};
  deliver.parent.parent.getBoundingClientRect = () => ({...place});
  deliver.onpointerdown({timeStamp: now});
  elapse(400);
  place.top = 600;
  now += 600;
  deliver.onpointerdown({timeStamp: now});
  deliver.onclick({detail: 1});
  await settle();
  assert.deepEqual(sent, ["allow"]);
  v.destroy();
}

// A sign-in runs outside this page: its command is copied, never typed, and
// the check stands beside the way on and leaves the card open.
async function signin() {
  const work = [], cap = {op: "team/provider.verify", token: "v", target: {kind: "team", id: "codex"}};
  const controller = {pause() {}, cardButtons: () => [{key: "y", label: "Continue after signing in"}],
    work: (c, payload) => { work.push([c.op, payload.provider]); return {status: "applied", result: "Codex is signed in."}; }};
  for (const [cause, name, command] of [
    ["codex is not signed in for workers. To sign in, run codex login (or set CODEX_HOME).", "Codex", "codex login"],
    ["claude is not signed in for workers. To sign in, run claude auth login (or set CLAUDE_CONFIG_DIR).", "Claude", "claude auth login"],
    ["agy is not signed in for workers. To sign in, start agy to sign in again.", "Antigravity", "agy"]]) {
    const v = mount(controller);
    v.update(paused(cause));
    assert.match(v.root.textContent, new RegExp(name + " is not signed in for workers\\."));
    assert.doesNotMatch(v.root.textContent, /To sign in, (run|start)|CODEX_HOME/);
    assert.equal(v.one("CODE").textContent, command);
    assert.ok(!v.root.all("BUTTON").some(b => b.textContent === "Check it again"));
    v.destroy();
  }
  const v = mount(controller), copied = [];
  context.navigator = {clipboard: {writeText: async text => { copied.push(text); }}};
  v.update(paused("codex is not signed in for workers. To sign in, run codex login (or set CODEX_HOME).", [cap]));
  now += 1000;
  v.button("Copy").click();
  await settle();
  assert.deepEqual(copied, ["codex login"]);
  v.button("Copied");
  delete context.navigator;
  v.button("Check it again").click();
  await settle();
  assert.deepEqual(work, [["team/provider.verify", "codex"]]);
  assert.match(v.root.textContent, /Codex is signed in/);
  assert.equal(v.button("Continue after signing in").attrs["aria-disabled"], undefined, "the card still takes its answer");
  v.destroy();
}

// The Marshal's engine is one press on the card. No command is named.
async function planner() {
  const work = [], went = [];
  const v = mount({go: to => went.push(to), work: (c, payload) => { work.push([c.op, payload.provider]); return {status: "applied", result: "Done."}; }});
  const frame = (chatPrompt, caps) => ({console: {mode: "manual", attention: {kind: "chat", remaining: 0}}, act: {card: chatPrompt, tokens: {}},
    inbox: {lines: [], open: []}, nowLine: {chatPrompt}, settingsActions: {capabilities: caps}});
  const choose = (id, label) => ({op: "team/provider.choose", token: "t" + id, target: {kind: "team", id}, values: [label]});
  v.update(frame("Choose which engine is your Marshal: `/marshal model claude|codex`.", [choose("claude", "Claude · ready"), choose("codex", "Codex · ready")]));
  assert.match(v.root.textContent, /Which engine is your Marshal\?/);
  assert.doesNotMatch(v.root.textContent, /\/marshal|terminal/);
  now += 1000;
  v.button("Claude · ready");
  v.button("Codex · ready").click();
  await settle();
  assert.deepEqual(work, [["team/provider.choose", "codex"]]);
  v.update(frame("No engine is your Marshal yet. Marshal takes one when it is the only one ready; `/marshal model <name>` chooses one yourself.", []));
  assert.doesNotMatch(v.root.textContent, /\/marshal|terminal/);
  now += 1000;
  v.button("See the engines").click();
  assert.deepEqual(went, ["team"]);
  v.destroy();
}

// A conversation that did not open has two ways on, and a saved goal has the
// steps that come next. Each is one press, and no command is named.
async function waysOn() {
  const work = [];
  const v = mount({work: c => { work.push(c.op); return {status: "applied", result: "Done."}; }});
  const cap = (op, kind) => ({op, token: "t" + op, target: {kind, id: "x"}});
  const error = "The Marshal chat could not start: the earlier conversation was not continued; it stays readable. Try again, or begin a new conversation.";
  const f = {console: {mode: "manual", attention: {kind: "owner", remaining: 0}}, act: {card: "a", tokens: {}}, inbox: {lines: [], open: []},
    chat: {stage: "failed", error}, nowLine: {fromYou: error}, settingsActions: {capabilities: [cap("team/chat.new", "team"), cap("team/chat.retry", "team")]}};
  v.update(f);
  assert.match(v.root.textContent, /The conversation did not open/);
  now += 1000;
  v.button("Begin a new conversation");
  v.button("Try again").click();
  await settle();
  assert.deepEqual(work, ["team/chat.retry"]);
  v.update({...f, act: {card: "b", tokens: {}}, chat: {}, nowLine: {fromYou: "the next step is yours"},
    settingsActions: {capabilities: [cap("manual/plan", "goal"), cap("manual/tasks", "goal"), cap("manual/architecture", "goal")]}});
  assert.match(v.root.textContent, /What comes next\?/);
  now += 1000;
  v.button("Draw the architecture");
  v.button("Draft requirements and design");
  v.button("Prepare tasks").click();
  await settle();
  assert.deepEqual(work, ["team/chat.retry", "manual/tasks"]);
  v.destroy();
}

// A question in words stands in the conversation: a card would only repeat
// that there is one. With something to press it stays.
function askedInWords() {
  const v = mount({decide() {}});
  const f = {console: {mode: "manual", attention: {kind: "chat", remaining: 0}}, act: {card: "c", tokens: {}}, inbox: {lines: [], open: []},
    nowLine: {fromYou: "the Marshal asked you something in chat", chatAsked: true}, settingsActions: {capabilities: []}};
  v.update(f);
  assert.equal(v.root.textContent, "");
  f.nowLine.chatPrompt = "Which port?";
  v.update(f);
  assert.match(v.root.textContent, /Which port\?/);
  v.destroy();
}

function savedAnswer() {
  const v = mount({decide() {}});
  const f = decision("ask", [{id: "card.choose", value: "ask:0", label: "Yes"}], {answerPending: true});
  f.console.attention = undefined;
  v.update(f);
  assert.equal(v.root.textContent, "Your answer is saved. Marshal has not read it yet.");
  f.decision = null;
  v.update(f);
  assert.equal(v.root.textContent, "");
  v.destroy();
}

(async () => {
  styles();
  const pager = mount({});
  const f = decision("inbox", [], {title: "Allow Write note?"});
  f.inbox = {selected: "write", open: ["other", "write"], lines: ["choose what is next", "permission to write"]};
  pager.update(f);
  assert.match(pager.root.textContent, /Allow Write note/);
  pager.button("2 wait for you · 1 of 2").click();
  assert.match(pager.root.textContent, /choose what is next/);
  pager.button("2 wait for you · 2 of 2").click();
  assert.match(pager.root.textContent, /Allow Write note/);
  // A finished run has no line in the inbox. It is still one click away.
  f.inbox = {selected: "write", open: ["write"], lines: ["permission to write"], beside: ["The note is done"]};
  pager.update(f);
  pager.button("2 wait for you · 1 of 2").click();
  assert.match(pager.root.textContent, /The note is done/);
  // Without its token it is only named. With it, one press opens it.
  assert.match(pager.root.textContent, /Answer the first card/);
  assert.ok(!pager.root.all("button").some(b => b.textContent === "Inspect request"));
  pager.destroy();
  const opened = [];
  const beside = mount({openInbox: async id => { opened.push(id); return {status: "done"}; }});
  f.inbox.besideOpen = ["note"];
  f.act.tokens["choice:card/open/note"] = "t-note";
  beside.update(f);
  beside.button("2 wait for you · 1 of 2").click();
  await Promise.resolve();
  assert.deepEqual(opened, ["note"], "the sign opens the card that waits beside");
  assert.doesNotMatch(beside.root.textContent, /Answer the first card/);
  assert.ok(beside.button("Inspect request"));
  beside.destroy();
  await keyboard();
  await race();
  await toolWords();
  await failedCheck();
  await edits();
  await review();
  await owner();
  await oldWorkers();
  await codexAccount();
  await adapterProgress();
  motion();
  facts();
  await longDiff();
  await stillness();
  await rise();
  await signin();
  await planner();
  await waysOn();
  savedAnswer();
  askedInWords();
})().catch(err => { console.error(err); process.exitCode = 1; });
