"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const vm = require("node:vm");
const read = path => fs.readFileSync(path, "utf8");
const html = read("page/index.html");
const settle = () => new Promise(resolve => setImmediate(resolve));
const action = "first-use/recheck";
const authority = key => ({card: "screen-" + key, tokens: {[action]: key}});
const reply = (data, status = 200) => ({ok: status === 200, status,
  json: async () => data, text: async () => JSON.stringify(data)});

// Share the composer's DOM fixture. Use the page's hash, connection, frame,
// conversation and action paths with a controlled module loader and network.
const fixture = read("testdata/console-functions-adapter.cjs");
const dom = fixture.slice(fixture.indexOf("  const elements ="), fixture.indexOf("  const response ="));

function page(hash = "#console", legacy = false) {
  const imports = [], posts = [], reads = [], copies = [];
  const window = Object.assign(new EventTarget(), {matchMedia: () => new EventTarget(), scrollTo() {}});
  const frame = {v: 1, screen: "ready", top: {project: "sample", state: "Ready"}, nowLine: {},
    act: authority("initial"), settingsActions: {projectId: "sample", capabilities: []},
    firstUse: {engines: [{label: "Codex", state: "missing"}, {label: "OpenCode (worker only)", state: "unknown"}]}};
  const env = vm.createContext({
    assert, window, location: {hash, search: ""}, performance,
    setTimeout() {}, clearTimeout() {}, setInterval() {},
    sessionStorage: {getItem: k => k === "marshal-board-session" ? "fixture" : null, removeItem() {}},
    navigator: {clipboard: {writeText: async text => copies.push(text)}},
    async fetch(path, options) {
      assert.equal(options.headers.Authorization, "Bearer fixture");
      if (path === "/api/events") return new Promise(() => {});
      if (path === "/api/board") { reads.push(path); return reply(frame); }
      assert.equal(path, "/api/act");
      assert.equal(options.method, "POST");
      assert.equal(options.headers["Content-Type"], "application/json");
      posts.push(JSON.parse(options.body));
      return env.respond();
    },
    async load(path) {
      imports.push(path);
      if (path === "/console-attention-adapter.js") {
        const plain = name => read("page/" + name).replace(/^import .*$/gm, "").replace(/^export /gm, "");
        return vm.runInContext("(() => {" + plain("console-attention.js") + "\n" + plain("console-attention-adapter.js") +
          "\nreturn {mountConsoleAttention};})()", env);
      }
      const source = read("page" + path).replace('import "./console-first.js";', () => read("page/console-first.js"))
        .replace("export function", "function");
      return vm.runInContext("(() => {" + source + "\nreturn {mountConsoleFirstAdapter};})()", env);
    }
  });
  vm.runInContext(dom + "\nObject.assign(globalThis, {document, root, Element, elements});", env);
  const {document, root, Element, elements} = env;
  const get = id => elements.get(id);
  const events = new EventTarget();
  Element.prototype.classList = {toggle() {}};
  Element.prototype.ownerDocument = document;
  const empty = Element.prototype.replaceChildren;
  Element.prototype.replaceChildren = function (...nodes) { empty.call(this); this.append(...nodes); };
  document.createTextNode = data => Object.assign(new Element("text"), {
    data, replaceData(start, count, value) {
      this.data = this.data.slice(0, start) + value + this.data.slice(start + count);
    }
  });
  Object.assign(document, {body: root, head: {}, documentElement: {dataset: {}}, getElementById: get,
    addEventListener: events.addEventListener.bind(events), querySelectorAll: () => [],
    querySelector: () => new Element("a")});
  for (const [, tag, attrs, id] of html.matchAll(/<(\w+)([^>]*\bid="([^"]+)"[^>]*)>/g)) {
    if (id === "ar-review-frame" || (legacy && id === "console-first")) continue;
    root.append(Object.assign(new Element(tag, id), {ownerDocument: document, hidden: /\bhidden\b/.test(attrs),
      dataset: {}, classList: {toggle() {}}}));
  }
  for (const name of ["marks", "thread-turn", "thread", "composer", "conversation"]) vm.runInContext(read("page/console-" + name + ".js"), env);
  vm.runInContext(read("page/app.js").replace('import("/console-first-adapter.js")', 'load("/console-first-adapter.js")')
    .replace('import("/console-attention-adapter.js")', 'load("/console-attention-adapter.js")')
    .replace(/\}\)\(\);\s*$/, `
      updateConsoleStatus = function () {};
      render = function (f) { renderConsole(f); };
      Object.assign(globalThis, {onFrame, disconnected, loseSession, updateConsoleAttention});
    })();`), env);
  events.dispatchEvent(new Event("DOMContentLoaded"));
  const slot = get("console-first");
  return {env, frame, slot, get, imports, posts, reads, copies, document,
    check: () => slot.querySelectorAll("button").find(b => b.className !== "first-copy" && b.className !== "first-continue"),
    show() { env.onFrame(JSON.stringify(frame)); },
    go(hash) { env.location.hash = hash; window.dispatchEvent(new Event("hashchange")); }};
}

test("opt-in slot, late import and a page without it", async () => {
  assert.match(html, /href="\/app.css"[\s\S]*href="\/console-first.css"/);
  assert.match(html, /class="console-column">[^]*?<div id="console-first" hidden><\/div>/);
  const p = page();
  assert.deepEqual(p.imports, []);
  p.show();
  await settle();
  assert.deepEqual(p.imports, ["/console-first-adapter.js"]);
  assert.equal(p.slot.children.length, 1);
  p.env.window.dispatchEvent(new Event("pagehide"));
  assert.ok(p.slot.hidden);
  p.show();
  assert.ok(p.slot.hidden);
  const legacy = page("#console", true);
  legacy.show();
  assert.deepEqual(legacy.imports, []);
  assert.equal(legacy.get("console-lead").textContent, "What should Marshal build?");
});

test("read-only guidance, withdrawal, connection changes, focus and empty backdrop", async () => {
  const p = page(), {frame, slot, get} = p;
  delete frame.act;
  p.show();
  await settle();
  assert.match(slot.textContent, /Codexmissing.*OpenCode \(worker only\)unknown/);
  assert.equal(slot.querySelectorAll("button").length, 0);
  assert.ok(get("console-lead").hidden);
  frame.firstUse.guidance = {label: "Codex", reason: "Codex is missing.", copyCommand: "npm i -g @openai/codex"};
  p.show();
  assert.match(slot.textContent, /Codex is missing\./);
  await slot.querySelector(".first-copy").click();
  assert.deepEqual(p.copies, [frame.firstUse.guidance.copyCommand]);
  assert.equal(p.check(), undefined);
  frame.act = authority("owner");
  p.show();
  const retired = p.check();
  retired.focus();
  frame.act.tokens = {};
  p.show();
  assert.equal(p.check(), undefined);
  await retired.click();
  frame.act = authority("again");
  p.show();
  const previous = p.check();
  p.env.disconnected("Offline");
  assert.ok(slot.hidden && !get("console-offline").hidden);
  await previous.click();
  p.show();
  assert.equal(slot.children.length, 1);
  assert.ok(get("console-offline").hidden);
  p.check().focus();
  frame.firstUse.engines[0].state = "unknown";
  p.show();
  assert.equal(p.document.activeElement, get("console-lead"));
  assert.ok(slot.hidden);
  assert.equal(get("console-lead").textContent, "What should Marshal build?");
  delete frame.firstUse;
  p.show();
  assert.deepEqual(p.posts, []);
});

test("latest authority, one click in flight, one refresh and preserved conversation", async () => {
  const p = page();
  p.show();
  await settle();
  const button = p.check(), editor = p.get("console-composer").querySelector("textarea");
  editor.value = "draft";
  editor.focus();
  p.frame.act = authority("latest");
  p.show();
  assert.equal(p.check(), button);
  let finish;
  p.env.respond = () => new Promise(resolve => { finish = resolve; });
  const pending = button.click();
  p.show();
  await button.click();
  assert.deepEqual(p.posts, [{action, card: "screen-latest", token: "latest"}]);
  assert.equal(p.reads.length, 0);
  finish(reply({status: "done"}));
  await pending;
  assert.equal(p.reads.length, 1);
  assert.equal(p.check(), button);
  await button.click();
  assert.equal(p.posts.length, 1);
  p.frame.top.run = "active";
  p.show();
  assert.ok(p.slot.hidden);
  assert.equal(p.document.activeElement, editor);
  assert.equal(editor.value, "draft");
  delete p.frame.top.run;
  p.frame.thread = {available: true, turns: [{id: "one", state: "complete", prompt: "Earlier message"}]};
  p.show();
  assert.ok(p.slot.hidden);
  assert.equal(p.document.activeElement, editor);
  delete p.frame.thread;
  p.show();
  p.env.loseSession();
  assert.ok(p.slot.hidden);
});

test("only the refreshed frame clears the card and restores the empty screen", async () => {
  const p = page();
  p.show();
  await settle();
  p.env.respond = () => {
    p.frame.firstUse.engines[0].state = "ready";
    delete p.frame.act.tokens[action];
    return reply({status: "done"});
  };
  p.check().focus();
  await p.check().click();
  assert.equal(p.posts.length, 1);
  assert.equal(p.reads.length, 1);
  assert.ok(p.slot.hidden && !p.get("console-lead").hidden);
  assert.equal(p.document.activeElement, p.get("console-lead"));
});

test("choosing an engine answers the card when only an optional one is missing", async () => {
  const p = page();
  p.frame.firstUse.engines = [{label: "Claude", state: "unknown"}, {label: "OpenCode (worker only)", state: "missing"}];
  p.show();
  await settle();
  assert.equal(p.slot.hidden, false);
  assert.match(p.slot.textContent, /Continue without/, "also before an engine was checked");
  p.frame.marshal = {provider: "claude"};
  p.show();
  assert.equal(p.slot.hidden, true);
  p.show();
  assert.equal(p.slot.hidden, true);
});

test("stale refresh never replays, refusal and transport failure never claim success", async () => {
  const p = page();
  p.show();
  await settle();
  p.env.respond = () => reply({status: "stale"}, 409);
  p.frame.act = authority("next");
  await p.check().click();
  assert.match(p.check().textContent, /failed/);
  assert.equal(p.reads.length, 1);
  assert.equal(p.posts.length, 1);
  p.env.respond = () => reply({status: "refused"});
  await p.check().click();
  assert.match(p.check().textContent, /failed/);
  p.frame.act = authority("last");
  p.show();
  p.env.respond = () => { throw new Error("offline"); };
  await p.check().click();
  assert.match(p.check().textContent, /failed/);
  assert.deepEqual(p.posts.map(body => body.token), ["initial", "next", "last"]);
  assert.equal(p.reads.length, 1);
});

test("the engine card replaces the missing-program notice, not another item", async () => {
  const p = page(), {frame} = p, card = p.get("console-attention");
  const notice = "No coding CLI is installed";
  const draw = async () => {
    p.show();
    p.env.updateConsoleAttention(frame);
    await settle();
    await settle();
  };
  frame.top.inbox = 1;
  frame.inbox = {setup: true, count: 1, lines: [notice], open: [""]};
  frame.console = {mode: "manual", attention: {kind: "inbox"}};
  // After a run the card cannot show, so the notice does, with no button for
  // a request that does not exist.
  frame.lastRun = true;
  await draw();
  assert.ok(p.slot.hidden);
  assert.match(card.textContent, new RegExp(notice));
  assert.doesNotMatch(card.textContent, /Inspect request/);
  frame.lastRun = false;
  await draw();
  assert.ok(!p.slot.hidden && p.check());
  assert.doesNotMatch(card.textContent, new RegExp(notice), "the notice stayed beside the card");
  frame.top.inbox = 2;
  await draw();
  assert.ok(p.slot.hidden);
  assert.match(card.textContent, new RegExp(notice));

  // The cards load late: a notice that came first must not stay either.
  const late = page();
  Object.assign(late.frame, frame, {top: {...frame.top, inbox: 1}});
  late.show();
  late.env.updateConsoleAttention(late.frame);
  await settle();
  await settle();
  assert.ok(!late.slot.hidden);
  assert.doesNotMatch(late.get("console-attention").textContent, new RegExp(notice));
});
