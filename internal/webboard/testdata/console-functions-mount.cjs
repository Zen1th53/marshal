"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const vm = require("node:vm");
const read = path => fs.readFileSync(path, "utf8");
const html = read("page/index.html");
const settle = () => new Promise(resolve => setImmediate(resolve));

// Reuse the adapter's event propagation and focus model, with the real page
// controller, script loader, conversation and command receipt flow.
const fixture = read("testdata/console-functions-adapter.cjs");
const dom = fixture.slice(fixture.indexOf("  const elements ="), fixture.indexOf("  const response ="));

function page(hash = "#console", legacy = false, storage = new Map([["marshal-board-session", "fixture"]])) {
  const scripts = [], posts = [], state = {};
  const window = Object.assign(new EventTarget(), {scrollTo() {}, matchMedia: () => new EventTarget()});
  const chat = {op: "run/chat.send", target: {kind: "run", id: "run"}, runId: "run",
    attemptId: "launch", revision: 2, token: "chat"};
  const build = {...chat, op: "manual/build", taskId: "T2", attemptId: "task", token: "build"};
  const frame = {v: 1, top: {workMode: "manual"}, nowLine: {}, plan: {}, ready: {checks: []},
    act: {tokens: {}}, settingsActions: {projectId: "sample", capabilities: [chat, build]}};
  const reply = data => ({ok: true, status: 200, json: async () => data, text: async () => JSON.stringify(data)});
  const env = vm.createContext({
    assert, window, location: {hash, search: ""}, performance, crypto: require("node:crypto").webcrypto,
    setTimeout() {}, clearTimeout() {}, setInterval() {},
    Event: class { constructor(type, init) { this.type = type; Object.assign(this, init); } },
    sessionStorage: {getItem: k => storage.get(k) ?? null, setItem: (k, v) => storage.set(k, v),
      removeItem: k => storage.delete(k)},
    async fetch(path, options) {
      assert.equal(options.headers.Authorization, "Bearer fixture");
      if (path === "/api/events") return new Promise(() => {});
      if (path === "/api/report/results") return reply({results: []});
      if (path === "/api/board") return reply(frame);
      if (path.startsWith("/api/act/receipts/")) return reply({requestId: path.slice(18), status: "applied"});
      assert.equal(path, "/api/act");
      const body = JSON.parse(options.body);
      posts.push(body);
      if (body.action === "say") return reply(state.say);
      if (body.preview) return reply({status: "preview", confirmation: {nonce: "confirmed"}});
      return state.receipt === null ? new Promise(() => {}) :
        reply({requestId: body.requestId, status: "applied", result: "Done"});
    }
  });
  vm.runInContext(dom + `
    Object.assign(globalThis, {document, root, elements, Element});
    const clearChildren = Element.prototype.replaceChildren;
    Element.prototype.replaceChildren = function (...nodes) {
      clearChildren.call(this);
      for (const node of nodes) {
        if (typeof node !== "string") this.append(node);
        else { const text = new Element("text"); text.textContent = node; this.append(text); }
      }
    };
  `, env);
  const {document, root, elements, Element} = env;
  const get = id => elements.get(id);
  const events = new EventTarget();
  root.classList = {toggle() {}};
  Object.assign(document, {body: root, documentElement: {dataset: {}}, getElementById: get,
    addEventListener: events.addEventListener.bind(events), removeEventListener: events.removeEventListener.bind(events),
    querySelectorAll: () => [],
    querySelector: () => new Element("a"), head: {appendChild(script) { scripts.push(script); }}});
  for (const [, tag, attrs, id] of html.matchAll(/<(\w+)([^>]*\bid="([^"]+)"[^>]*)>/g)) {
    if (id === "ar-review-frame" || (legacy && id === "console-functions")) continue;
    const node = new Element(tag, id);
    root.append(Object.assign(node, {hidden: /\bhidden\b/.test(attrs), dataset: {}, classList: {toggle() {}}}));
    if (id.startsWith("n-")) node.append(Object.assign(new Element("span"), {className: "dot"}));
  }
  const dock = get("console-composer");
  if (!legacy) {
    assert.match(html, /id="console-composer">\s*<div id="console-functions">/);
    dock.append(get("console-functions"));
  }
  // Omit unrelated Board paints. Keep render(), including preview checks.
  // The status line's own modules, in this DOM.
  env.load = async () => vm.runInContext("(() => {" + read("page/console-engines.js").replace(/^export /gm, "") +
    read("page/console-status.js").replace(/^import .*$/m, "").replace(/^export /gm, "") +
    read("page/console-status-controller.js").replace(/^import .*$/m, "").replace(/^export /gm, "") +
    "\nreturn {mountStatus};})()", env);
  vm.runInContext(read("page/app.js").replace('import("/console-status-controller.js")', "load()").replace(/\}\)\(\);\s*$/, `
    renderReview = renderHeaderLimits = renderCard = renderInbox = renderHome = renderWork =
      renderArchitecture = renderMemory = renderTeam = renderTeamActions = renderActivity =
      renderSettings = renderRunControls = renderManualPlanning = function () {};
    Object.assign(globalThis, {onFrame, disconnected, loseSession, showConsoleView});
  })();`), env);
  events.dispatchEvent(new Event("DOMContentLoaded"));
  return {get, env, dock, frame, chat, build, posts, scripts, storage, state,
    input: () => dock.querySelector("textarea"),
    button: label => dock.querySelectorAll("button").find(b => b.textContent.startsWith(label)),
    show() { env.onFrame(JSON.stringify(frame)); },
    go(next) { env.location.hash = next; window.dispatchEvent(new Event("hashchange")); },
    async load() {
      const names = ["marks", "particles", "living", "level", "thread-turn", "thread", "composer", "conversation"];
      if (!legacy) names.push("functions", "functions-adapter");
      for (const [i, name] of names.entries()) {
        assert.equal(scripts[i].src, "/console-" + name + ".js");
        vm.runInContext(read("page" + scripts[i].src), env);
        scripts[i].onload();
        await settle();
      }
      assert.equal(scripts.length, names.length);
    }};
}

test("opt-in loading, no late mount, one composer per launch, disposal on exit", async () => {
  assert.equal(html.split('href="/console-functions.css"').length, 2);
  const p = page("#home");
  p.show();
  assert.equal(p.scripts.length, 0);
  p.go("#console");
  p.go("#work");
  await p.load();
  assert.equal(p.input(), undefined);
  p.go("#console");
  const editor = p.input();
  editor.type("keep");
  p.chat.token = "fresh";
  p.show();
  assert.equal(p.input(), editor);
  assert.equal(p.dock.querySelectorAll("textarea").length, 1);
  assert.equal(p.dock.querySelectorAll(".console-functions-host").length, 1);
  p.env.disconnected("Offline");
  assert.ok(editor.readOnly && p.button("Functions").hidden);
  p.show();
  assert.equal(p.input().value, "keep");
  assert.ok(!editor.readOnly);
  editor.key("k", {ctrlKey: true});
  const dialog = p.dock.querySelector("dialog");
  assert.ok(dialog.open);
  assert.match(dialog.textContent, /Build task T2/);
  assert.doesNotMatch(dialog.textContent, /Return task|Review task|Engine and model|\/marshal/);
  p.chat.attemptId = "next";
  p.show();
  assert.ok(!dialog.open && !dialog.isConnected);
  assert.notEqual(p.input(), editor);
  const host = p.dock.querySelector(".console-functions-host");
  p.frame.settingsActions.projectId = "next";
  p.show();
  assert.ok(!host.isConnected);
  p.go("#home");
  assert.equal(p.dock.querySelectorAll("textarea").length, 0);
  assert.equal(p.get("console-functions").children.length, 0);
  assert.equal(p.get("board-shell").hidden, false);
  p.go("#console");
  assert.equal(p.scripts.length, 10);
  p.env.loseSession();
  assert.equal(p.get("console-functions").children.length, 0);
});

test("preview is withdrawn before the same frame updates Functions", async () => {
  const p = page();
  p.show();
  await p.load();
  const editor = p.input();
  editor.type("/marshal build T2");
  editor.key("Enter");
  await settle();
  const confirm = p.button("Confirm");
  p.frame.settingsActions.capabilities = [p.chat];
  p.show();
  assert.ok(!confirm.isConnected);
  assert.match(p.dock.querySelector(".cf-status").textContent, /action changed/);
  assert.equal(editor.value, "/marshal build T2");
  confirm.click();
  editor.key("Enter");
  await settle();
  assert.equal(p.posts.length, 1);
  p.frame.top.workMode = "auto";
  p.show();
  assert.ok(p.button("Functions").hidden);
  assert.equal(editor.key("k", {ctrlKey: true}), false);
});

test("an entry of the list is carried out by its one press, and the box keeps its words", async () => {
  const p = page();
  p.show();
  await p.load();
  p.input().type("half a thought");
  p.button("Functions").click();
  p.button("Build task").click();
  await settle();
  assert.deepEqual(p.posts.map(b => [b.op, !!b.preview, b.token]), [["manual/build", true, "build"], ["manual/build", false, "build"]]);
  assert.equal(p.posts[1].requestId, p.posts[0].requestId);
  assert.equal(p.posts[1].confirmation.nonce, "confirmed");
  assert.equal(p.button("Confirm"), undefined);
  assert.equal(p.input().value, "half a thought");
  assert.equal(p.get("feedback").textContent, "Done");
});

test("a typed command keeps its preview across a renewed token and leaves the box only when applied", async () => {
  const stored = new Map([["marshal-board-session", "fixture"]]), p = page("#console", false, stored);
  p.show();
  await p.load();
  p.input().type("/marshal build run/T2");
  p.input().key("Enter");
  await settle();
  const draft = [...stored.keys()].find(key => key.startsWith("marshal-board-draft-"));
  assert.equal(stored.get(draft), "/marshal build run/T2");
  const confirm = p.button("Confirm");
  p.build.token = "rotated";
  p.show();
  assert.equal(p.button("Confirm"), confirm);
  await confirm.click();
  await settle();
  assert.equal(p.posts.length, 2);
  assert.equal(p.posts[1].requestId, p.posts[0].requestId);
  assert.equal(p.posts[1].token, "rotated");
  assert.equal(p.input().value, "");
  assert.equal(stored.get(draft), undefined, "a reload offers the finished command again");
  assert.equal(p.dock.querySelector(".cf-status").textContent, "Done");
});

test("the status line is the one place for mode and engine, and opens both from any view", async () => {
  const p = page();
  p.env.document.createElement = tag => Object.assign(new p.env.Element(tag), {dataset: {}});
  p.env.document.createElementNS = (_, tag) => p.env.document.createElement(tag);
  p.env.ResizeObserver = class { observe() {} disconnect() {} };
  const status = p.get("console-status");
  p.frame.marshal = {provider: "claude", model: "opus"};
  p.frame.console = {mode: "manual", run: "ready", status: {}};
  p.frame.settings = {rows: [{key: "work-mode", value: "manual"}]};
  p.frame.settingsActions.console = {revision: 1, presets: [], preference: {version: 1,
    layout: [{id: "mode", enabled: true}, {id: "engine", enabled: true}]}};
  const cap = {op: "settings/set", target: {kind: "setting", id: "work-mode"},
    revision: 3, token: "mode", values: ["manual", "auto"]};
  p.frame.settingsActions.capabilities.push(cap);
  p.show();
  await p.load();
  p.show();
  const item = id => status.querySelectorAll(".cs-item").find(b => b.dataset.id === id);
  const dialog = () => p.dock.querySelectorAll("dialog").find(d => d.open);
  assert.match(item("mode").getAttribute("aria-label"), /You can change the mode now/);
  item("mode").click();
  assert.match(dialog().textContent, /Work mode.*Auto/);
  p.button("Auto").click();
  await settle();
  assert.deepEqual(p.posts.map(b => [b.payload.value, !!b.preview]), [["auto", true], ["auto", false]], "one press");

  // The engine opens the model window, also from another section.
  const pick = p.env.document.createElement("button");
  let picked = 0;
  pick.className = "cp-pick-model";
  pick.getClientRects = () => [{}];
  pick.addEventListener("click", () => picked++);
  p.get("console-composer").append(pick);
  item("engine").click();
  p.env.showConsoleView("settings");
  assert.equal(p.get("console-composer").hidden, true);
  item("engine").click();
  assert.equal(p.get("console-composer").hidden, false);
  assert.equal(picked, 2);
  assert.equal(dialog(), undefined);
  assert.equal(p.posts.length, 2, "nothing more was sent");

  // During a goal the press explains when, and opens nothing.
  p.frame.settings.rows[0].lockedReason = "work mode is locked";
  p.frame.settingsActions.capabilities.pop();
  p.show();
  item("mode").click();
  assert.equal(dialog(), undefined);
  assert.match(status.querySelector(".cs-info").textContent, /fixed for this goal\. Finish or close it/);
});

test("mode is one press, and nothing is asked after it", async () => {
  const p = page();
  p.show();
  await p.load();
  p.dock.querySelector(".cf-mode").click();
  assert.match(p.dock.querySelector("dialog").textContent, /next goal/);
  p.frame.settingsActions.capabilities.push({op: "settings/set", target: {kind: "setting", id: "work-mode"},
    revision: 3, token: "mode", values: ["manual", "auto"]});
  p.show();
  p.button("Auto").click();
  await settle();
  assert.equal(p.posts[0].op, "settings/set");
  assert.deepEqual(p.posts[1].payload, {key: "work-mode", value: "auto"});
  assert.equal(p.posts[1].requestId, p.posts[0].requestId);
  assert.equal(p.posts.length, 2);
  assert.equal(p.button("Confirm"), undefined);
});

for (const legacy of [false, true]) {
  test("one chat send with " + (legacy ? "legacy fallback" : "Functions"), async () => {
    const p = page("#console", legacy);
    p.show();
    await p.load();
    assert.equal(p.button("Functions").hidden, legacy);
    const editor = p.input();
    editor.type("inspect");
    editor.key("Enter");
    editor.key("Enter");
    await settle();
    assert.equal(p.posts.length, 1);
    assert.equal(p.posts[0].op, "run/chat.send");
    assert.equal(p.posts[0].payload.text, "inspect");
    p.button("Confirm").click();
    await settle();
    assert.equal(p.posts.length, 2);
    assert.equal(p.posts[1].requestId, p.posts[0].requestId);
    assert.equal(editor.value, "");
  });
}

// The states in which Home's own box takes an order and no chat is bound to a
// run: no run yet, a saved goal, a delivered run.
const unbound = [
  ["no run", f => { f.console = {mode: "manual", run: "ready"}; }],
  ["a saved goal", f => {
    f.console = {mode: "manual", run: "needs-you", attention: {kind: "owner"}};
    f.nowLine = {fromYou: "the next step is yours: /marshal plan, /marshal architecture or /marshal tasks"};
  }],
  ["a delivered run", f => {
    f.lastRun = true;
    f.console = {mode: "manual", run: "done-unchecked"};
    f.settingsActions.capabilities = [{op: "run/stop", target: {kind: "run", id: "session"}, runId: "session", attemptId: "board", token: "stop"}];
  }]
];
for (const [name, shape] of unbound) {
  test("Manual takes an order with " + name + ", through the same action as Home", async () => {
    const p = page();
    p.frame.settingsActions.capabilities = [];
    p.frame.act = {card: "screen", tokens: {say: "one"}, sayMax: 60};
    shape(p.frame);
    p.show();
    await p.load();
    const editor = p.input(), reason = p.dock.querySelector(".cc-reason");
    assert.equal(editor.readOnly, false);
    assert.ok(reason.hidden);
    p.state.say = {status: "sent", text: "Sent to the Marshal."};
    editor.type("Add tide.py, then build it");
    editor.key("Enter");
    editor.key("Enter");
    p.frame.act.tokens.say = "two";
    await settle();
    assert.deepEqual(p.posts, [{action: "say", text: "Add tide.py, then build it", card: "screen", token: "one"}]);
    assert.equal(editor.value, "");
    assert.equal(p.dock.querySelector(".cc-feedback").textContent, "Sent to the Marshal.");

    p.state.say = {status: "refused", text: "No Marshal chat is open."};
    editor.type("/marshal plan");
    editor.key("Enter");
    await settle();
    assert.equal(p.posts[1].text, "/marshal plan");
    assert.equal(p.posts[1].token, "two");
    assert.equal(editor.value, "/marshal plan");
    assert.equal(p.dock.querySelector(".cc-feedback").textContent, "No Marshal chat is open.");

    editor.type("x".repeat(61));
    editor.key("Enter");
    await settle();
    assert.equal(p.posts.length, 2);
    assert.match(p.dock.querySelector(".cc-feedback").textContent, /at most 60 characters/);
  });
}

test("a box that cannot send says why in one line", async () => {
  const p = page();
  p.frame.settingsActions.capabilities = [];
  p.frame.console = {mode: "manual", run: "ready"};
  p.frame.act = null;
  p.show();
  await p.load();
  const why = () => {
    const line = p.dock.querySelector(".cc-reason");
    assert.equal(p.input().readOnly, !line.hidden);
    return line.hidden ? "" : line.textContent;
  };
  assert.equal(why(), "This page can only be read.");
  p.frame.act = {card: "screen", tokens: {say: "one"}, sayMax: 60};
  p.show();
  assert.equal(why(), "");
  p.env.disconnected("Offline");
  assert.equal(why(), "Not connected to Marshal. The page tries again by itself.");
  p.frame.console.mode = "auto";
  delete p.frame.act.tokens.say;
  p.show();
  assert.match(why(), /^The conversation is closed\. Open Chat in Marshal’s window on the computer, then write here\.$/);
  delete p.frame.console.mode;
  p.show();
  assert.equal(why(), "Choose Auto or Manual first.");
  p.frame.settingsActions.capabilities = [p.chat];
  p.show();
  assert.equal(why(), "");
});

test("a draft survives a reload in its own project, and a sent message does not", async () => {
  const first = page();
  first.show();
  await first.load();
  first.input().type("half a thought");
  const p = page("#console", false, first.storage);
  p.show();
  await p.load();
  assert.equal(p.input().value, "half a thought");
  assert.equal(p.button("↑").disabled, false);
  p.frame.settingsActions.projectId = "other";
  p.show();
  assert.equal(p.input().value, "");
  p.input().type("elsewhere");
  p.frame.settingsActions.projectId = "sample";
  p.show();
  assert.equal(p.input().value, "half a thought");
  p.input().key("Enter");
  await settle();
  p.button("Confirm").click();
  await settle();
  assert.equal(p.input().value, "");
  const after = page("#console", false, p.storage);
  after.show();
  await after.load();
  assert.equal(after.input().value, "");
  after.frame.settingsActions.projectId = "other";
  after.show();
  assert.equal(after.input().value, "elsewhere");
  after.input().type("");
  assert.deepEqual([...after.storage.keys()].filter(k => k.includes("draft")), []);
});

test("a message confirmed after a reload or in a new chat leaves no draft to send twice", async () => {
  const first = page();
  first.show();
  await first.load();
  first.state.receipt = null; // the reply never comes
  first.input().type("only once");
  first.input().key("Enter");
  await settle();
  first.button("Confirm").click();
  await settle();
  assert.equal(first.posts.length, 2);
  const p = page("#console", false, first.storage);
  p.show();
  await p.load();
  await settle();
  assert.equal(p.input().value, "");
  assert.deepEqual([...p.storage.keys()].filter(k => k.includes("draft")), []);

  const q = page();
  q.frame.console = {mode: "manual", run: "ready"};
  q.frame.act = {card: "screen", tokens: {say: "one"}, sayMax: 60};
  q.show();
  await q.load();
  const old = q.input();
  q.frame.settingsActions.capabilities = [];
  q.show();
  q.state.say = {status: "sent", text: "Sent."};
  old.type("a new goal");
  old.key("Enter");
  // The order opens a chat with another launch while it is being taken.
  q.frame.settingsActions.capabilities = [{...q.chat, runId: "next", target: {kind: "run", id: "next"}, attemptId: "next"}];
  await settle();
  assert.notEqual(q.input(), old);
  assert.equal(q.input().value, "");
  assert.deepEqual([...q.storage.keys()].filter(k => k.includes("draft")), []);
});
