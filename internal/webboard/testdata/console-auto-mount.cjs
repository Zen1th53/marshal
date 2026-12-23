"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const vm = require("node:vm");
const read = file => fs.readFileSync(file, "utf8");

// Share the Attention page fixture, including app startup, route, stream,
// controller and receipt handling. Load both production modules in its DOM.
const fixture = read("testdata/console-attention-mount.cjs");
const {page, reply, html} = vm.runInNewContext(fixture.slice(0, fixture.indexOf('test("'))
  .replace('read("page/app.js")', 'read("page/app.js").replace(\'import("/console-auto-adapter.js")\', \'load("/console-auto-adapter.js")\')') +
  "\n({page, reply, html})", {require, EventTarget, Event, setImmediate});
const run = op => ({op, target: {kind: "run", id: "run"}, runId: "run", revision: 2, token: op});
const preview = () => reply({status: "preview", confirmation: {digest: "reviewed"}});

function board() {
  const p = page("#home");
  const {env, frame} = p;
  const load = env.load;
  env.load = async path => {
    if (path !== "/console-auto-adapter.js") return load(path);
    p.imports.push(path);
    const source = read("page/console-auto.js").replace('import "./console-marks.js";', read("page/console-marks.js")) + "\n" + read("page" + path);
    return vm.runInContext("(() => {" + source.replace(/^import .*$/m, "").replace(/^export /gm, "") +
      "\nreturn {mountConsoleAutoAdapter};})()", env);
  };
  Object.defineProperty(env.Element.prototype, "childElementCount", {get() { return this.children.length; }});
  const get = id => env.elements.get(id);
  const auto = get("console-auto"), shell = get("console-shell"), feedback = get("console-feedback");
  const ids = ["command-failure", "run-confirm", "feedback", "command-recovery", "command-receipts"];
  get("main").append(...ids.map(get));
  get("board-shell").append(get("main"));
  get("console-chat").append(get("console-lead"), auto, get("console-thread"), p.slot);
  const dock = get("console-auto-dock");
  shell.append(get("console-chat"), dock, feedback, get("console-composer"));
  frame.console = {mode: "auto", run: "working"};
  frame.top.run = "run";
  frame.act = {card: "card", sayMax: 100, tokens: {say: "note"}};
  delete frame.decision;
  frame.settingsActions.capabilities = [run("run/stop")];
  frame.plan = {title: "Build the parser", stages: [{name: "build", state: "current"}]};
  p.show();
  const buttons = label => shell.all("button").filter(b => !b.closest("[hidden]") && b.textContent === label);
  // The attention module loads with the Console, card or no card.
  const autoImports = () => p.imports.filter(path => path === "/console-auto-adapter.js").length;
  return Object.assign(p, {autoImports, get, auto, dock, feedback, ids, buttons, button: label => buttons(label)[0],
    async enter() { p.go("#console"); await p.ready(); }});
}

test("only an active Auto goal mounts, from the latest frame, and exit restores the Board", async () => {
  assert.match(html, /href="\/console-auto.css"/);
  assert.match(html, /id="console-chat"[^]*id="console-auto"><\/div>[^]*id="console-thread"[^]*id="console-attention"[^]*id="console-auto-dock"[^]*id="console-composer"/);
  const p = board();
  p.go("#work");
  p.frame.console.mode = "manual";
  p.show();
  await p.enter();
  assert.equal(p.autoImports(), 0);
  p.frame.console.mode = "auto";
  p.frame.console.run = "ready";
  p.show();
  assert.equal(p.autoImports(), 0);
  p.frame.console.run = "working";
  p.show();
  p.go("#home");
  await p.ready();
  assert.ok(!p.auto.firstChild);
  p.frame.plan.title = "New title";
  p.show();
  await p.enter();
  assert.equal(p.auto.querySelector("h3").textContent, "New title");
  assert.equal(p.autoImports(), 1);
  const stop = p.button("Stop");
  stop.focus();
  for (const id of p.ids) assert.ok(p.feedback.contains(p.get(id)));
  p.go("#settings");
  assert.ok(!p.auto.firstChild);
  assert.equal(p.env.document.activeElement, p.get("main"));
  for (const id of p.ids) assert.ok(p.get("main").contains(p.get(id)));
  await p.enter();
  stop.click();
  assert.equal(p.posts.length, 0);
  p.env.window.dispatchEvent(new Event("pagehide"));
  assert.ok(!p.auto.firstChild);
});

test("an empty wait is not the owner's turn", async () => {
  const p = board();
  p.frame.console = {mode: "auto", run: "needs-you", attention: {kind: "owner"}};
  p.frame.nowLine = {...p.frame.nowLine, fromYou: "nothing", work: "", marshal: ""};
  p.frame.waiting = {label: "nothing"};
  p.show();
  await p.enter();
  const text = () => p.auto.querySelector("h2").textContent;
  assert.equal(text(), "Nothing waits on you.");
  assert.doesNotMatch(p.auto.querySelector("section").textContent, /needs you|nothing$/);
  p.frame.nowLine.fromYou = "Choose a database";
  p.show();
  assert.equal(text(), "Marshal needs you.");
  assert.match(p.auto.textContent, /Choose a database/);
});

test("Stop survives a redraw with Cancel focused, stale authority and disconnect retire it", async () => {
  const p = board();
  await p.enter();
  p.env.post = preview;
  const view = p.auto.firstChild;
  await p.button("Stop").click();
  const cancel = p.button("Cancel"), confirm = p.button("Confirm");
  cancel.focus();
  p.frame.nowLine.work = "Building";
  p.show();
  assert.equal(p.auto.firstChild, view);
  assert.equal(p.auto.nextSibling, cancel.parentNode);
  assert.equal(p.env.document.activeElement, cancel);
  p.frame.settingsActions.capabilities[0].revision++;
  p.show();
  confirm.click();
  assert.ok(!confirm.isConnected);
  assert.match(p.feedback.textContent, /action changed/);
  const box = p.dock.querySelector("textarea");
  box.value = "Keep this";
  await p.button("Stop").click();
  const old = p.button("Confirm");
  p.env.disconnected("Offline");
  old.click();
  assert.equal(p.posts.length, 2);
  assert.ok(!p.button("Confirm") && !p.button("Send") && !p.button("Stop"));
  assert.match(view.textContent, /last known state/);
  p.show();
  assert.equal(box.value, "Keep this");
  await p.button("Stop").click();
  const stale = p.button("Confirm");
  p.frame.console.mode = "manual";
  p.show();
  stale.click();
  assert.ok(!p.auto.firstChild && !p.dock.firstChild && !stale.isConnected);
  assert.equal(p.posts.length, 3);
});

test("a frame between the press and the release does not take the button away", async () => {
  const p = board();
  await p.enter();
  p.env.post = preview;
  let timers = [];
  p.env.setTimeout = (run, wait) => { const t = {run, wait}; timers.push(t); return t; };
  p.env.clearTimeout = t => { timers = timers.filter(x => x !== t); };
  const fire = wait => { const due = timers.filter(t => t.wait === wait); timers = timers.filter(t => t.wait !== wait); due.forEach(t => t.run()); };
  const pointer = (type, target) => p.events.dispatchEvent(Object.defineProperty(new Event(type), "target", {value: target}));
  const work = () => p.auto.querySelector("section").textContent;
  const next = words => { p.frame.nowLine.work = words; p.show(); };

  const stop = p.button("Stop");
  pointer("pointerdown", stop);
  next("The first task has started");
  assert.ok(stop.isConnected && p.button("Stop") === stop, "the pressed button was replaced");
  pointer("pointerup", stop);
  next("The second task has started");
  assert.ok(stop.isConnected);
  pointer("click", stop);
  await stop.click();
  assert.ok(p.button("Confirm"), "the press asked nothing");
  fire(0);
  assert.match(work(), /The second task has started/);
  assert.ok(p.button("Confirm"));
  p.button("Cancel").click();

  // A press that ends without a click, and a button that is held down.
  for (const wait of [50, 1000]) {
    pointer("pointerdown", p.button("Stop"));
    next("Waited " + wait);
    if (wait === 50) pointer("pointerup", p.button("Stop"));
    assert.doesNotMatch(work(), new RegExp("Waited " + wait));
    fire(wait);
    assert.match(work(), new RegExp("Waited " + wait));
  }
  // Anywhere else on the page a press holds nothing up.
  pointer("pointerdown", p.auto);
  next("Drawn at once");
  assert.match(work(), /Drawn at once/);
});

test("a withdrawn action cannot reopen from a late preview reply or cross projects", async () => {
  const p = board();
  await p.enter();
  let finish;
  p.env.post = () => new Promise(resolve => { finish = resolve; });
  const opening = p.button("Stop").click();
  await p.ready();
  p.frame.settingsActions.capabilities[0].token = "";
  p.show();
  finish(preview());
  await opening;
  assert.ok(!p.button("Stop") && !p.button("Confirm"));
  assert.match(p.feedback.textContent, /action changed/);
  p.frame.settingsActions.capabilities[0].token = "fresh";
  p.show();
  p.dock.querySelector("textarea").value = "Private draft";
  p.env.post = preview;
  await p.button("Stop").click();
  const confirm = p.button("Confirm");
  p.frame.settingsActions.projectId = "other";
  p.show();
  confirm.click();
  assert.equal(p.dock.querySelector("textarea").value, "");
  assert.equal(p.posts.length, 2);
  assert.ok(!confirm.isConnected);
});

test("typed commands use say, notes require preview and a receipt before clearing", async () => {
  const p = board();
  p.frame.settingsActions.capabilities.push({...run("run/chat.send"), attemptId: "chat"});
  p.show();
  await p.enter();
  const box = p.dock.querySelector("textarea");
  let finish;
  p.env.post = () => new Promise(resolve => { finish = resolve; });
  box.value = "/msg hello";
  box.key("Enter");
  assert.equal(p.posts[0].action, "say");
  assert.equal(p.posts[0].token, "note");
  assert.ok(box.disabled && p.button("Stop").disabled);
  finish(reply({status: "refused", text: "Message declined"}, 409));
  await p.ready();
  assert.equal(box.value, "/msg hello");
  assert.match(p.get("command-failure").textContent, /Message declined/);
  p.env.post = body => body.preview ? preview() :
    reply({requestId: body.requestId, status: "applied", result: "Note received"});
  box.value = "Keep this change";
  await p.button("Send").click();
  assert.equal(p.posts[1].op, "run/chat.send");
  assert.equal(p.posts[1].payload.text, box.value);
  p.frame.nowLine.work = "Still building";
  p.show();
  await p.button("Confirm").click();
  assert.equal(p.posts[2].requestId, p.posts[1].requestId);
  assert.equal(p.posts[2].confirmation.digest, "reviewed");
  assert.equal(box.value, "");
  assert.match(p.feedback.textContent, /Note received/);
});

test("a sent note is not kept as unsent, and a refused one is", async () => {
  const p = board();
  await p.enter();
  const box = () => p.dock.querySelector("textarea");
  const kept = () => p.env.sessionStorage.getItem("marshal-board-draft-sample-auto");
  p.env.post = () => reply({status: "refused", text: "Not now"}, 409);
  box().type("Keep it short");
  assert.match(kept(), /Keep it short/);
  box().key("Enter");
  await p.ready();
  assert.match(kept(), /Keep it short/);
  p.env.post = () => reply({status: "sent"});
  box().key("Enter");
  await p.ready();
  assert.equal(p.posts.at(-1).text, "Keep it short");
  assert.equal(box().value, "");
  assert.equal(kept(), null);
  p.go("#home");
  await p.enter();
  assert.equal(box().value, "", "the sent note came back");
});

test("Attention alone offers the pending decision and pause with the current token", async () => {
  const p = board(), f = p.frame;
  f.console = {mode: "auto", run: "needs-you", attention: {kind: "decision"}};
  f.decision = {kind: "delivery", title: "Deliver now?", revision: "v2",
    choices: [{id: "from-you.decide", value: "allow", label: "Deliver"}]};
  f.act.tokens["choice:from-you.decide/allow"] = "delivery";
  p.show();
  await p.enter();
  assert.ok(p.card() && p.auto.querySelector(".auto-card").hidden);
  assert.equal(p.buttons("Deliver").length, 1);
  p.env.post = () => reply({status: "done"});
  p.button("Deliver").click();
  await p.ready();
  assert.equal(p.posts[0].cardRevision, "v2");
  delete f.decision;
  f.console = {mode: "auto", run: "paused", attention: {kind: "pause"}};
  f.paused = {kind: "final_check", title: "Paused", binding: "check", actions: [{key: "y", label: "Continue"}]};
  f.act.tokens = {"choice:pause/continue/": "resume"};
  p.show();
  await p.ready();
  assert.equal(p.buttons("Continue").length, 1);
  assert.ok(p.card().contains(p.button("Continue")));
  const resume = p.button("Continue");
  resume.click();
  resume.click();
  await p.ready();
  assert.equal(p.posts.length, 2);
  assert.equal(p.posts[1].token, "resume");
  assert.equal(p.posts[1].cardRevision, "check");
  delete f.paused;
  delete f.console.attention;
  f.console.run = "working";
  p.show();
  assert.ok(!p.card() && p.button("Stop"));
});

test("the requirements card of a run paused for a new plan is shown and answered", async () => {
  for (const lines of [[], ["check the requirements", "Write down the module map?"]]) {
    const p = board(), f = p.frame;
    f.console = {mode: "auto", run: "paused", attention: {kind: "decision", remaining: Math.max(0, lines.length - 1)}};
    f.plan.stages = [{name: "reqs", state: "done"}, {name: "arch", state: "done"}, {name: "build", state: "current"}];
    f.inbox = {lines, open: lines.map(() => "")};
    f.decision = {kind: "requirements", resume: true, title: "Confirm requirements · 7 of 7", revision: "r2", lines: [{key: "a", label: "In scope", text: "The parser"}],
      choices: [{id: "requirements.confirm", key: "y", label: "confirm all"}]};
    f.act.tokens["choice:requirements.confirm/"] = "requirements";
    p.show();
    await p.enter();
    await p.ready();
    assert.match(p.card().textContent, /Confirm requirements/);
    assert.equal(p.buttons("confirm all").length, 1);
    p.env.post = () => reply({status: "done"});
    p.button("confirm all").click();
    await p.ready();
    assert.deepEqual([p.posts[0].choice, p.posts[0].token], ["requirements.confirm", "requirements"]);

    // Without a paused run behind it, the same card is an old one.
    delete f.decision.resume;
    f.console = {...f.console, run: "working"};
    p.show();
    await p.ready();
    assert.equal(p.buttons("confirm all").length, 0);
  }
});

test("return stays bound to its attempt and uncertain recovery survives route changes", async () => {
  const p = board();
  p.frame.settingsActions.capabilities = [{...run("task/return"), target: {kind: "task", id: "T1"}, attemptId: "a"}];
  p.show();
  await p.enter();
  p.env.post = body => body.preview ? preview() : Promise.reject(new Error("Reply lost"));
  p.env.read = () => reply({}, 404);
  p.auto.querySelector("input").value = "Fix parsing";
  await p.button("Return T1").click();
  assert.equal(p.posts[0].payload.reason, "Fix parsing");
  assert.equal(p.posts[0].attemptId, "a");
  await p.button("Confirm").click();
  const recover = p.button("Preview previous action");
  assert.ok(p.feedback.contains(recover));
  p.go("#home");
  assert.ok(p.get("main").contains(recover));
  await p.enter();
  assert.equal(p.button("Preview previous action"), recover);
  assert.equal(p.posts.length, 2);
  p.env.read = () => reply({requestId: p.posts[0].requestId, status: "interrupted", result: "Return interrupted"});
  recover.click();
  await p.ready();
  assert.match(p.get("command-receipts").textContent, /Return interrupted/);
  assert.equal(p.posts.length, 2);
});

test("missing sources, skipped review and session loss never expose active controls", async () => {
  const p = board();
  p.frame.settingsActions.capabilities = [];
  p.frame.act.tokens = {};
  p.show();
  await p.enter();
  assert.equal(p.auto.all("button").length + p.dock.all("button").length, 0);
  p.frame.console.run = "done-unchecked";
  p.frame.plan.stages = [{name: "review", state: "skipped"}];
  p.show();
  assert.match(p.auto.textContent, /Done, unchecked/);
  assert.match(p.auto.textContent, /Reviewskipped/);
  assert.doesNotMatch(p.auto.textContent, /passed/i);
  p.env.loseSession();
  assert.ok(!p.auto.firstChild);
});

// What the Board shows once an Auto goal is delivered: the closed run stays,
// its stages are done and the "What next?" card asks for the next goal.
function delivered(p) {
  const f = p.frame;
  f.top.state = "DONE";
  f.console = {mode: "auto", run: "done-unchecked", attention: {kind: "decision"}};
  f.nowLine = {work: "1 of 1 tasks merged · delivered to main"};
  f.plan = {title: "1 task", done: 1, total: 1, stages: [{name: "merge", state: "done"}]};
  f.decision = {kind: "next", title: "What next?", summary: "Done: 1 of 1 task verified and merged.", revision: "next:run", choices: [{id: "card.choose", value: "next:n", key: "⏎", label: "New goal"}]};
  f.act.tokens["choice:card.choose/next:n"] = "new-goal";
  f.settingsActions.capabilities = [];
}

test("a delivered Auto goal keeps a message box for the next one, also after a reload", async () => {
  const p = board();
  await p.enter();
  const box = p.dock.querySelector("textarea");
  box.value = "Half a thought";
  delivered(p);
  p.show();
  const fields = () => p.dock.all("textarea").filter(b => !b.closest("[hidden]"));
  assert.ok(fields().length === 1 && fields()[0] === box, "no field on the What next? card");
  assert.equal(box.value, "Half a thought", "the words typed during the delivery were lost");
  assert.equal(p.auto.querySelector("h2").textContent, "Done, unchecked.");
  assert.doesNotMatch(p.auto.textContent, /needs you/);
  assert.ok(p.card().contains(p.button("New goal")));
  assert.ok(!p.button("Stop"));

  // New goal puts the card away. The field stays and takes the goal.
  p.env.post = () => reply({status: "done"});
  await p.ready();
  p.button("New goal").click();
  await p.ready();
  assert.deepEqual([p.posts[0].choice, p.posts[0].value], ["card.choose", "next:n"]);
  delete p.frame.decision;
  delete p.frame.console.attention;
  p.show();
  assert.ok(fields().length === 1 && fields()[0] === box);
  assert.equal(box.getAttribute("aria-label"), "Tell Marshal the next goal");
  assert.ok(!box.disabled);
  p.env.post = () => reply({status: "sent"});
  box.value = "Add a --version flag";
  box.key("Enter");
  await p.ready();
  assert.equal(p.posts.length, 2);
  assert.deepEqual([p.posts[1].action, p.posts[1].text, p.posts[1].token], ["say", "Add a --version flag", "note"]);
  assert.equal(box.value, "");

  const again = board();
  delivered(again);
  delete again.frame.decision;
  delete again.frame.console.attention;
  again.show();
  await again.enter();
  assert.equal(again.dock.all("textarea").filter(b => !b.closest("[hidden]")).length, 1, "no field after a reload");

  // The next goal is a run again: the same field takes notes.
  again.frame.top.state = "RUNNING";
  again.frame.top.run = "run-2";
  again.frame.console.run = "working";
  again.show();
  assert.equal(again.dock.querySelector("textarea").getAttribute("aria-label"), "Add a note for Marshal");
});

test("a task count is progress, never the goal", async () => {
  const p = board();
  p.frame.plan = {title: "3 tasks", done: 1, total: 3, stages: [{name: "merge", state: "todo"}]};
  p.show();
  await p.enter();
  const name = p.auto.querySelector("h3");
  assert.ok(name.hidden);
  assert.match(p.auto.querySelector("ol").textContent, /^Deliver○ queued$/);
  p.frame.plan.goal = "Build the parser";
  p.frame.activity = [{text: "Told the Marshal: read the inbox"}, {text: "Plan approved"}];
  p.show();
  assert.equal(name.textContent, "Build the parser");
  assert.equal(p.auto.querySelector("ul").textContent, "Plan approved");
  delivered(p);
  p.show();
  assert.ok(name.hidden, "the line below already says what was delivered");
  assert.match(p.auto.querySelector("p").textContent, /1 of 1 tasks merged · delivered to main/);
  // Before a run the plan carries the goal's own words.
  delete p.frame.decision;
  p.frame.top.run = "";
  p.frame.console = {mode: "auto", run: "planning"};
  p.frame.plan = {title: "Add a --version flag", stages: []};
  p.show();
  assert.equal(name.textContent, "Add a --version flag");
  assert.ok(!name.hidden);
});
