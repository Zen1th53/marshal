"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const vm = require("node:vm");
const read = path => fs.readFileSync(path, "utf8");
const details = JSON.parse(read(0));

// Share the shell fixture's startup, routing, frame delivery and command flow.
// Load the real component and adapter in the controller's realm.
const fixture = read("testdata/console-architecture-mount.cjs");
const {page, html, settle} = vm.runInNewContext(fixture.slice(0, fixture.indexOf('test("'))
  .replace('read("page/app.js")', 'read("page/app.js").replaceAll(\'import("/console-tasks\', \'loadTasks("/console-tasks\')')
  + "\n({page, html, settle})", {require, EventTarget, Event, performance, setImmediate});

function board(hash) {
  const p = page(hash);
  const {env, get, frame, doc, reply} = p;
  const slot = get("console-tasks");
  const shell = get("console-shell");
  shell.insertBefore(slot, get("console-chat"));
  shell.insertBefore(get("console-feedback"), get("console-composer"));
  const make = doc.createElement;
  doc.createElement = tag => {
    const node = make(tag);
    node.tagName = tag.toUpperCase();
    node.addEventListener = (event, handler) => { node["on" + event] = handler; };
    return node;
  };
  env.loadTasks = async path => {
    p.imports.push(path);
    const component = read("page/console-tasks.js").replace(/^export /gm, "");
    const source = read("page" + path).replace(/^import .*$/m, "").replace(/^export /gm, "");
    return vm.runInContext("(() => {" + component + "\n" + source + "\nreturn {mountConsoleTasks};})()", env);
  };
  frame.currentRunId = "RUN-1";
  frame.top.run = "Parser work";
  frame.tasks = [{id: "T1", title: "Parser", state: "review", note: "Waiting for input."},
    {id: "T2", title: "Writer", state: "building"}];
  const action = {op: "task/return", target: {kind: "task", id: "T1"}, runId: "RUN-1",
    attemptId: "first", revision: 4, token: "initial"};
  frame.settingsActions.capabilities = [action];
  const fetch = env.fetch;
  env.fetch = async (path, options) => {
    if (path.startsWith("/api/details")) {
      assert.equal(options.headers.Authorization, "Bearer fixture");
      p.reads.push(path);
      if (path.startsWith("/api/details/page?")) return p.diff || reply({text: "Diff expired."}, 409);
      return p.answer || reply(details);
    }
    if (path.startsWith("/api/act/receipts/")) {
      assert.equal(path, "/api/act/receipts/" + p.posts.at(-1).requestId);
      return reply({}, 404);
    }
    const response = await fetch(path, options);
    if (path === "/api/act") {
      assert.equal(options.method, "POST");
      if (p.preview && p.posts.at(-1).preview) return p.preview;
      if (p.refuse && !p.posts.at(-1).preview) return reply({text: "Review changed."}, 409);
    }
    return response;
  };
  const all = cls => Array.from(slot.querySelectorAll("*")).filter(n => n.className?.split(" ").includes(cls));
  const button = name => env.button(slot, name);
  function visible(id) {
    const line = get(id);
    assert.ok(get("console-feedback").contains(line) && shell.contains(line));
    for (let n = line; n; n = n.parentNode) assert.ok(!n.hidden, id);
    return line.textContent;
  }
  return Object.assign(p, {slot, action, all, button, visible});
}

async function open(p, name = "Tasks") {
  p.show();
  await settle();
  p.view(name);
  await settle();
  assert.equal(p.slot.hidden, false);
  assert.ok(p.get("console-chat").hidden && p.get("console-composer").hidden);
  assert.equal(p.slot.querySelector("h1").textContent, name);
}

test("opt-in only, existing Work route, lane updates, diff errors and disposal", async () => {
  assert.equal(html.split('href="/console-tasks.css"').length, 2);
  assert.match(html, /id="console-shell"[^]*id="console-tasks" hidden><\/div>[^]*id="console-chat"/);
  const p = board("#work/T1");
  p.preference.advanced = false;
  p.show();
  assert.equal(p.get("s-work").hidden, false);
  p.go("#console");
  await settle();
  assert.equal(p.imports.length, 0);
  p.preference.advanced = true;
  await open(p);
  assert.equal(p.env.location.hash, "#console");
  assert.deepEqual([...p.reads], ["/api/details?run=RUN-1"]);
  assert.equal(p.all("ct-lane").length, 4);
  const toggle = p.all("ct-toggle").find(n => n.textContent.startsWith("T1 "));
  toggle.click();
  assert.equal(p.all("ct-findings")[0].textContent, "Check input for <email>");
  assert.deepEqual(Array.from(p.all("ct-checks")[0].children, n => n.textContent), ["lint — skipped", "tests — not run"]);
  assert.doesNotMatch(p.slot.textContent, /passed|reader@|initial/);
  p.show();
  assert.equal(p.reads.length, 1);
  p.frame.tasks[0].state = "building";
  p.show();
  await settle();
  assert.ok(p.all("ct-lane")[1].contains(toggle));
  assert.equal(toggle.attrs["aria-expanded"], "true");
  p.button("Show the diff").click();
  await settle();
  assert.equal(p.reads.at(-1), "/api/details/page?id=" + encodeURIComponent(details.tasks[0].diffId));
  assert.match(p.slot.textContent, /Diff expired/);
  p.diff = p.reply({text: "diff --git a/a.go b/a.go\n@@ -1 +1 @@\n-old\n+checked\ndiff --git a/b.go b/b.go\n@@ -1 +1 @@\n+" + "second\n+".repeat(500)});
  p.button("Show the diff").click();
  await settle();
  assert.match(p.slot.textContent, /\+checked/);
  assert.doesNotMatch(p.slot.textContent, /Diff expired/);
  assert.equal(p.all("diff-added")[0].textContent.trim(), "+checked");
  assert.equal(p.all("diff-removed")[0].textContent.trim(), "-old");
  assert.ok(p.button("Show all").hidden);
  const file = p.all("dr-diff")[0].children[0];
  assert.deepEqual(Array.from(file.children, o => o.textContent), ["a.go", "b.go"]);
  file.value = "1";
  file.onchange();
  assert.equal(p.all("diff-removed").length, 0);
  assert.ok(p.all("diff-added").length < 450);
  p.button("Show all").onclick();
  assert.equal(p.all("diff-added").length, 501);
  p.view("Reviews");
  await settle();
  assert.equal(toggle.isConnected, false);
  assert.equal(p.all("ct-toggle").length, 1, "a check failure is not a review");
  p.all("ct-toggle")[0].focus();
  p.view("Chat");
  assert.equal(p.doc.activeElement, p.env.button(p.nav, "Chat"));
  assert.ok(p.slot.hidden && !p.slot.children.length && !p.get("console-chat").hidden);
  p.view("Tasks");
  p.go("#work/T1");
  await settle();
  assert.equal(p.get("s-work").hidden, false);
  assert.equal(p.slot.children.length, 0);
  assert.equal(p.imports.filter(x => x === "/console-tasks-adapter.js").length, 1);
  // "view work" on a card of the Console.
  p.go("#console/tasks");
  assert.equal(p.get("console-shell").hidden, false);
  assert.ok(!p.slot.hidden && p.get("console-chat").hidden);
});

for (const refuse of [false, true]) {
  test("Confirm posts the reviewed request with renewed authority and shows " + (refuse ? "refusal" : "receipt"), async () => {
    const p = board();
    p.refuse = refuse;
    delete p.frame.currentRunId; // Older acting frames still supply the binding.
    await open(p, "Reviews");
    p.all("ct-toggle")[0].click();
    p.slot.querySelector("input").value = "Handle blanks";
    p.button("Return for rework").click();
    await settle();
    const confirm = p.button("Confirm");
    assert.equal(p.doc.activeElement, confirm);
    assert.equal(p.posts.length, 1);
    const preview = JSON.parse(JSON.stringify(p.posts[0]));
    assert.equal(preview.preview, true);
    assert.equal(preview.token, "initial");
    assert.equal(preview.payload.reason, "Handle blanks");
    assert.deepEqual([preview.op, preview.target.id, preview.runId, preview.attemptId], ["task/return", "T1", "RUN-1", "first"]);
    p.action.token = "renewed";
    await confirm.click();
    await settle();
    assert.equal(p.posts.length, 2);
    const {preview: ignored, ...body} = preview;
    assert.deepEqual(JSON.parse(JSON.stringify(p.posts[1])), {...body, token: "renewed", confirmation: {nonce: "confirmed"}});
    assert.match(p.visible(refuse ? "command-recovery" : "feedback"), refuse ? /Review changed/ : /Done\./);
    assert.equal(p.button("Confirm"), undefined);
  });
}

test("a late preview cannot attach to a replacement task", async () => {
  const p = board();
  await open(p);
  let release;
  p.preview = new Promise(resolve => { release = resolve; });
  p.all("ct-toggle").find(n => n.textContent.startsWith("T1 ")).click();
  p.button("Return for rework").click();
  await settle();
  assert.equal(p.posts.length, 1);
  p.frame.tasks.shift();
  p.show();
  release(p.reply({status: "preview", confirmation: {nonce: "old"}}));
  await settle();
  assert.equal(p.button("Confirm"), undefined);
  assert.match(p.visible("command-failure"), /action changed/);
  assert.doesNotMatch(p.slot.textContent, /Parser/);
});

test("pending review controls retire with the request even when the setting remains", async () => {
  const p = board();
  p.frame.tasks[0].reviewWait = {description: "Waiting for review", providers: ["codex"], merge: true, runId: "RUN-1"};
  p.frame.settingsActions.capabilities.push(
    {op: "settings/set", target: {kind: "setting", id: "review-provider"}, revision: 1, token: "setting"},
    {op: "manual/merge", target: {kind: "run", id: "RUN-1"}, taskId: "T1", runId: "RUN-1", revision: 4, token: "merge"});
  await open(p);
  p.all("ct-toggle").find(n => n.textContent.startsWith("T1 ")).click();
  assert.ok(p.button("Merge on your own checks"));
  const change = p.button("Switch to codex");
  change.click();
  await settle();
  const confirm = p.button("Confirm");
  assert.equal(p.posts[0].payload.value, "codex");
  delete p.frame.tasks[0].reviewWait;
  p.show();
  assert.match(p.visible("command-failure"), /action changed/);
  confirm.click();
  change.click();
  await settle();
  assert.equal(p.posts.length, 1);
  assert.equal(p.button("Switch to codex"), undefined);
});

test("a Manual task offers its own steps, without the merge a review wait already has", async () => {
  const p = board();
  const step = (op, more) => ({op, target: {kind: "run", id: "RUN-1"}, runId: "RUN-1", taskId: "T1", attemptId: "first", revision: 4, token: op, ...more});
  p.frame.manualMergeAction = "Merge";
  p.frame.settingsActions.capabilities = [step("manual/build"), step("manual/build.from-scratch"), step("manual/build.skip-tests"),
    step("manual/review"), step("manual/accept-unreviewed"), step("manual/merge", {warning: "not reviewed"}), step("manual/build", {taskId: "T2"}),
    step("manual/close", {taskId: ""})];
  await open(p);
  p.all("ct-toggle").find(n => n.textContent.startsWith("T1 ")).click();
  const names = () => p.all("ct-actions").flatMap(box => Array.from(box.querySelectorAll("button"), b => b.textContent));
  assert.deepEqual(names(), ["Rebuild", "Build from scratch", "Build without tests", "Review", "Accept without review", "Merge · not reviewed"]);
  p.button("Review").click();
  await settle();
  assert.deepEqual([p.posts[0].op, p.posts[0].runId, p.posts[0].attemptId, p.posts[0].preview], ["manual/review", "RUN-1", "first", true]);
  p.frame.tasks[0].reviewWait = {runId: "RUN-1", description: "No reviewer has room.", merge: true, providers: []};
  p.show();
  await settle();
  assert.ok(!names().some(n => /not reviewed/.test(n)));
});

test("closed and read-only frames can identify evidence without granting actions", async () => {
  const p = board();
  delete p.frame.act;
  p.frame.tasks[0].state = "merged";
  p.frame.top.state = "Closed";
  await open(p, "Reviews");
  p.all("ct-toggle")[0].click();
  assert.match(p.slot.textContent, /Check input/);
  assert.equal(p.all("ct-actions")[0].children.length, 0);
  p.frame.settingsActions.capabilities = [];
  p.show();
  await settle();
  assert.match(p.slot.textContent, /Check input/);
  delete p.frame.currentRunId;
  p.show();
  assert.equal(p.all("ct-toggle").length, 0);
  assert.match(p.slot.textContent, /unavailable/);
  assert.deepEqual([...p.reads], ["/api/details?run=RUN-1"]);
  assert.equal(p.posts.length, 0);
});

test("conflicts, missing bindings, wrong response scope and duplicate evidence fail closed", async () => {
  const p = board();
  p.frame.currentRunId = "RUN-2";
  await open(p, "Reviews");
  assert.equal(p.reads.length, 0);
  delete p.frame.currentRunId;
  p.frame.settingsActions.capabilities.push({op: "run/chat.send", target: {kind: "run", id: "RUN-2"}, runId: "RUN-2"});
  p.show();
  assert.equal(p.reads.length, 0);
  p.frame.settingsActions.capabilities = [{op: "run/stop", target: {kind: "run", id: "session"}, runId: "session"}];
  p.show();
  assert.equal(p.reads.length, 0);
  p.frame.currentRunId = "RUN-1";
  for (const mismatch of [{run: "RUN-2"}, {scope: "RUN-2"}, {tasks: [details.tasks[0], details.tasks[0]]}]) {
    p.frame.tasks[0].note += ".";
    p.answer = p.reply({...details, ...mismatch});
    p.show();
    await settle();
    assert.match(p.slot.textContent, /unavailable/);
    assert.equal(p.all("ct-toggle").length, 0);
  }
  assert.equal(p.reads.length, 3);
});

test("replacement clears evidence immediately and discards late reads across runs and views", async () => {
  const p = board();
  p.frame.settingsActions.capabilities = [];
  await open(p, "Reviews");
  let release;
  p.answer = new Promise(resolve => { release = resolve; });
  p.frame.tasks[0].note = "Changed";
  p.show();
  await settle();
  assert.equal(p.all("ct-toggle").length, 0);
  p.frame.currentRunId = "RUN-2";
  p.frame.tasks = [{id: "T1", title: "Replacement", state: "building"}];
  p.answer = p.reply({run: "RUN-2", scope: "RUN-2", tasks: [{task: "T1", title: "Replacement", verdict: "accept"}]});
  p.show();
  await settle();
  release(p.reply(details));
  await settle();
  assert.equal(p.reads.at(-1), "/api/details?run=RUN-2");
  assert.equal(p.all("ct-name")[0].textContent, "T1 Replacement");
  assert.doesNotMatch(p.slot.textContent, /Parser/);
  p.frame.tasks = [{id: "T3", title: "New task", state: "waiting"}];
  p.show();
  await settle();
  assert.equal(p.all("ct-toggle").length, 0);
  p.answer = new Promise(resolve => { release = resolve; });
  p.frame.tasks[0].state = "building";
  p.show();
  await settle();
  p.view("Chat");
  release(p.reply({run: "RUN-2", scope: "RUN-2", tasks: [{task: "T3", verdict: "accept"}]}));
  await settle();
  assert.equal(p.slot.children.length, 0);
});

test("stale attempts, loss of authority and leaving the pane cancel confirmations", async () => {
  for (const change of [
    p => { p.action.attemptId = "second"; p.show(); },
    p => { delete p.action.token; p.show(); },
    p => { delete p.frame.act; p.show(); },
    p => { p.frame.settingsActions.projectId = "other"; p.show(); },
    p => { p.preference.advanced = false; p.show(); },
    p => p.view("Reviews"),
    p => p.go("#home"),
    p => p.env.disconnected("Offline"),
    p => p.env.loseSession(),
    p => p.env.window.dispatchEvent(new Event("pagehide"))
  ]) {
    const p = board();
    await open(p);
    p.all("ct-toggle").find(n => n.textContent.startsWith("T1 ")).click();
    const send = p.button("Return for rework");
    send.click();
    await settle();
    const confirm = p.button("Confirm");
    change(p);
    assert.equal(confirm.isConnected, false);
    confirm.click();
    send.click();
    await settle();
    assert.equal(p.posts.length, 1);
    assert.equal(p.posts[0].preview, true);
  }
});

test("unavailable Tasks module leaves Chat and Architecture available", async () => {
  const p = board();
  p.env.loadTasks = async () => { throw new Error("missing module"); };
  p.show();
  await settle();
  assert.deepEqual(Array.from(p.nav.querySelectorAll("button"), n => n.textContent), ["Chat", "Architecture"]);
  assert.ok(p.slot.hidden && !p.get("console-chat").hidden);
});

test("Review again asks in the Console and not on the old page", async () => {
  const p = board();
  p.frame.tasks[0].reviewWait = {description: "Review stopped", runId: "RUN-1", again: true};
  p.frame.settingsActions.capabilities.push({op: "manual/review", target: {kind: "run", id: "RUN-1"}, runId: "RUN-1",
    attemptId: "second", taskId: "T1", revision: 1, token: "again"});
  await open(p, "Reviews");
  p.all("ct-toggle")[0].click();
  await p.button("Review again").click();
  await settle();
  assert.equal(p.posts.length, 1);
  assert.deepEqual([p.posts[0].op, p.posts[0].preview, p.posts[0].attemptId], ["manual/review", true, "second"]);
  const confirm = p.button("Confirm");
  assert.ok(confirm && p.slot.contains(confirm), "the question is beside the task");
  assert.equal(p.doc.activeElement, confirm);
  assert.equal(p.get("console-shell").hidden, false);
  assert.equal(p.env.location.hash, "#console");
  await confirm.click();
  await settle();
  assert.equal(p.posts.length, 2);
  assert.deepEqual(JSON.parse(JSON.stringify(p.posts[1].confirmation)), {nonce: "confirmed"});
});
