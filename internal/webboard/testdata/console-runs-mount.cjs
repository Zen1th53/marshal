"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const vm = require("node:vm");
const read = path => fs.readFileSync(path, "utf8");

// Use the Functions fixture for the real page startup, stream, composer and
// receipt flow. Include the Board's own Work filters and task links.
const fixture = read("testdata/console-functions-mount.cjs");
const {page, html, settle} = vm.runInNewContext(fixture.slice(0, fixture.indexOf('test("'))
  .replace('read("page/app.js")', 'read("page/app.js").replace(\'import("/console-runs-adapter.js")\', "loadRuns()")')
  .replace("Object.assign(globalThis, {onFrame", `
    renderWork = f => { renderFilters(f); renderTasks(f); };
    Object.assign(globalThis, {onFrame`)
  .replace("return {get, env, dock", "return {events, get, env, dock") +
  "\n({page, html, settle})", {require, EventTarget, Event, performance, setImmediate});

const response = data => ({ok: true, status: 200, json: async () => data});
const details = result => response({scope: "run", tasks: [{task: "T1", result, checks: ["not run"]}]});

function board() {
  const p = page("#home");
  const {env, frame, get} = p;
  const host = get("console-runs"), trigger = get("console-open-runs");
  env.Element.prototype.ownerDocument = env.document;
  env.Element.prototype.scrollIntoView = function () {};
  env.Element.prototype.dataset = {};
  env.clearInterval ||= () => {};
  const reads = [], loads = [];
  env.loadRuns = async () => {
    loads.push("module");
    return vm.runInContext(read("page/console-runs-adapter.js").replace(/^export /gm, "") +
      "\n({mountConsoleRunsAdapter})", env);
  };
  const append = env.document.head.appendChild;
  env.document.head.appendChild = script => {
    if (script.src !== "/console-runs.js") return append(script);
    loads.push(script.src);
    assert.notEqual(script.type, "module");
    vm.runInContext(read("page/console-runs.js"), env);
    script.onload();
  };
  const fetch = env.fetch;
  env.fetch = async (path, options) => {
    if (!path.startsWith("/api/details")) return fetch(path, options);
    assert.equal(options.headers.Authorization, "Bearer fixture");
    assert.equal(options.cache, "no-store");
    reads.push(path);
    return p.read(path);
  };
  frame.top.project = "sample";
  frame.lanes = {items: []};
  frame.tasks = [
    {id: "T1", title: "Parser", state: "building",
      manualAttempts: [{requestId: "first", runId: "run", taskId: "T1", stage: "Build", outcome: "failed"}]},
    {id: "T2", title: "Scanner", state: "merged"}
  ];
  p.show();
  return Object.assign(p, {host, trigger, loads, reads, read: () => details("current"),
    async enter() { p.go("#console"); await p.load(); await settle(); },
    async open(detail = 0) {
      trigger.dispatchEvent({type: "click", detail});
      await settle();
      assert.equal(host.firstChild.hidden, false);
      return host.firstChild;
    },
    escape(init = {}) {
      const event = Object.assign(new Event("keydown", {cancelable: true}), {key: "Escape", ...init});
      p.events.dispatchEvent(event);
      return event.defaultPrevented;
    }});
}

test("Console loads once, preserves Work filters and leaves task addresses alone", async () => {
  assert.equal(html.split('href="/console-runs.css"').length, 2);
  assert.match(html, /id="console-shell"[^]*id="console-runs"[^]*id="console-status"[^]*id="console-open-runs"/);
  const p = board();
  p.go("#work");
  p.get("filters").children.find(b => b.textContent.startsWith("Merged")).click();
  const links = () => p.get("task-rows").querySelectorAll("a").map(a => a.href);
  assert.deepEqual(Array.from(links()), ["#work/T2"]);
  assert.deepEqual(p.loads, []);
  await p.enter();
  assert.equal(p.trigger.textContent, "Runs");
  assert.deepEqual(p.reads, []);
  const input = p.input(), thread = p.get("console-thread");
  input.type("keep this draft");
  thread.scrollTop = 75;
  const sheet = await p.open();
  assert.equal(sheet.getAttribute("aria-label"), "Runs");
  assert.ok(sheet.querySelector(".cr-foot").hidden);
  assert.equal(p.env.document.activeElement, sheet.querySelector(".cr-dismiss"));
  const row = sheet.querySelectorAll(".cr-row")[1];
  row.click();
  assert.equal(row.getAttribute("aria-expanded"), "true");
  row.click();
  assert.equal(p.env.document.activeElement, row);
  assert.equal(p.env.location.hash, "#console");
  assert.equal(p.escape({isComposing: true}), false);
  assert.equal(p.escape(), true);
  assert.equal(p.env.document.activeElement, p.trigger);
  assert.equal(input.value, "keep this draft");
  assert.equal(thread.scrollTop, 75);
  await p.open();
  p.go("#work/T2");
  assert.ok(!p.host.firstChild && p.trigger.hidden);
  assert.equal(links()[0], "#work/T2");
  assert.equal(p.get("task-rows").firstChild.className, "sel");
  assert.equal(links().length, 1);
  p.go("#console");
  assert.deepEqual(p.loads, ["module", "/console-runs.js"]);
  assert.equal(p.host.children.length, 1);
  p.env.window.dispatchEvent(new Event("pagehide"));
  assert.ok(!p.host.firstChild);
});

test("new attempt rejects stale details and preserves the focused row across frames", async () => {
  const p = board();
  await p.enter();
  let finish;
  p.read = () => new Promise(resolve => { finish = resolve; });
  const sheet = await p.open();
  const row = sheet.querySelector(".cr-row");
  row.click();
  assert.match(sheet.textContent, /failed/);
  row.focus();
  sheet.scrollTop = 85;
  p.chat.token = "rotated";
  p.show();
  assert.deepEqual(p.reads, ["/api/details?run=run"]);
  p.read = () => details("replacement");
  const attempts = p.frame.tasks[0].manualAttempts;
  attempts[0] = {...attempts[0], requestId: "second", outcome: "retrying"};
  p.show();
  await settle();
  finish(details("obsolete"));
  await settle();
  assert.match(sheet.textContent, /retrying.*not run.*Commits to replacemen/);
  assert.doesNotMatch(sheet.textContent, /obsolete|failed/);
  assert.equal(p.env.document.activeElement, row);
  assert.equal(sheet.scrollTop, 85);
  p.env.disconnected("Offline");
  assert.equal(p.get("console-offline").hidden, false);
  assert.match(sheet.textContent, /replacemen/);
  p.show();
  assert.equal(p.reads.length, 2);
  p.env.disconnected("Offline");
  assert.equal(p.escape(), true);
  assert.equal(p.env.document.activeElement, p.trigger);
  assert.equal(p.trigger.getAttribute("aria-disabled"), "true");
  p.trigger.click();
  assert.ok(sheet.hidden);
  assert.equal(p.reads.length, 2);
  p.show();
  await p.open();
  delete p.frame.act;
  p.frame.settingsActions.capabilities = [];
  p.show();
  assert.ok(!sheet.isConnected && p.host.firstChild.hidden);
  assert.deepEqual(Array.from(p.posts), []);
});

test("Auto opens Tasks, outside cancels a scope lookup and session loss retires the sheet", async () => {
  const p = board();
  p.frame.top.workMode = "auto";
  p.frame.settingsActions.capabilities = [];
  p.show();
  await p.enter();
  assert.equal(p.trigger.textContent, "Tasks");
  let finish;
  p.read = () => new Promise(resolve => { finish = resolve; });
  p.trigger.click();
  p.events.dispatchEvent(new Event("pointerdown"));
  finish(details("late"));
  await settle();
  assert.ok(p.host.firstChild.hidden);
  assert.deepEqual(p.reads, ["/api/details"]);
  p.read = () => details("reviewed");
  const sheet = await p.open(1);
  assert.match(sheet.textContent, /Tasks.*reviewed/);
  assert.doesNotMatch(sheet.textContent, /Attempts/);
  p.events.dispatchEvent(new Event("pointerdown"));
  assert.ok(sheet.hidden);
  await p.open();
  p.frame.settingsActions.projectId = "another";
  p.show();
  assert.ok(!sheet.isConnected);
  p.env.loseSession();
  assert.ok(!p.host.firstChild && p.trigger.hidden);
});

test("only a confirmed chat send dismisses Runs, without stealing editor focus", async () => {
  const p = board();
  await p.enter();
  const sheet = await p.open();
  const input = p.input();
  input.type("inspect");
  input.key("Enter");
  await settle();
  p.button("Cancel").click();
  await settle();
  assert.ok(!sheet.hidden);
  assert.equal(input.value, "inspect");
  input.key("Enter");
  await settle();
  input.focus();
  p.button("Confirm").click();
  await settle();
  assert.equal(p.posts.filter(body => !body.preview).length, 1);
  assert.ok(sheet.hidden);
  assert.equal(input.value, "");
  assert.equal(p.env.document.activeElement, input);
});

test("leaving during load cannot mount, and an undecided mode has no trigger", async () => {
  const p = board();
  p.go("#console");
  p.go("#home");
  await p.load();
  assert.ok(!p.host.firstChild);
  p.frame.top.chooseWorkMode = true;
  p.show();
  p.go("#console");
  assert.ok(!p.host.firstChild && p.trigger.hidden);
  assert.deepEqual(p.reads, []);
});
