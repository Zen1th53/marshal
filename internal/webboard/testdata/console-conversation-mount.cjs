"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const test = require("node:test");
const read = name => fs.readFileSync("page/" + name, "utf8");
const settle = () => new Promise(resolve => setImmediate(resolve));
const html = read("index.html");

function page(hash) {
  const scripts = [], posts = [], listeners = [];
  function events() {
    const target = new EventTarget();
    target.addEventListener = (name, fn) => {
      listeners.push(name);
      EventTarget.prototype.addEventListener.call(target, name, fn);
    };
    return target;
  }
  const window = Object.assign(events(), {scrollTo() {}, matchMedia: events});
  const location = {hash, search: ""};
  const storage = new Map([["marshal-board-session", "fixture"]]);
  const cap = {op: "run/chat.send", target: {kind: "run", id: "run"}, runId: "run",
    revision: 1, attemptId: "launch", token: "first"};
  const frame = {v: 1, top: {state: "Working"}, nowLine: {}, plan: {}, ready: {checks: []},
    console: {mode: "manual"}, act: {tokens: {}}, settingsActions: {projectId: "project", capabilities: [cap]},
    thread: {available: true, turns: [{id: "turn", state: "running", prompt: "start", blocks: []}]}};
  const response = data => ({ok: true, status: 200, json: async () => data, text: async () => JSON.stringify(data)});
  const env = vm.createContext({
    assert, window, location, performance, crypto: require("node:crypto").webcrypto,
    setInterval() {}, setTimeout() {}, clearTimeout() {},
    sessionStorage: {getItem: key => storage.get(key), setItem: (k, v) => storage.set(k, v), removeItem: k => storage.delete(k)},
    fetch: async (path, options) => {
      if (path === "/api/events") return new Promise(() => {});
      if (path === "/api/report/results") return response({results: []});
      if (path === "/api/board") return response(frame);
      assert.equal(options.headers.Authorization, "Bearer fixture");
      if (path === "/api/act") {
        const body = JSON.parse(options.body);
        posts.push(body);
        if (body.preview) return response({status: "preview", confirmation: {nonce: "confirm"}});
        if (body.op === "team/provider.check") return response({requestId: body.requestId, status: "applied"});
        throw new Error("lost response");
      }
      assert.equal(path, "/api/act/receipts/" + posts[1].requestId);
      return response({requestId: posts[1].requestId, status: "applied", code: "queued_for_chat"});
    }
  });

  // Reuse the transcript's geometry and observer model, with the actual shell IDs.
  const dom = fs.readFileSync("testdata/console-thread.cjs", "utf8");
  vm.runInContext(dom.slice(dom.indexOf("let selected;"), dom.indexOf("const script =")) + `
    Object.assign(Element.prototype, {
      value: "",
      removeAttribute(name) { delete this.attrs[name]; },
      removeEventListener(name) { delete this.events[name]; },
      addEventListener(name, fn) {
        const prev = this.events[name];
        this.events[name] = event => { prev?.(event); fn(event); };
      },
      replaceChildren(...nodes) {
        this.children = [];
        this.append(...nodes.map(n => typeof n === "string" ? new Text(n) : n));
      },
      querySelectorAll(tag) {
        return this.children.flatMap(n => n instanceof Element ?
          [...(n.tag === tag ? [n] : []), ...n.querySelectorAll(tag)] : []);
      },
      querySelector(tag) { return tag === ".dot" ? this.dot : this.querySelectorAll(tag)[0]; }
    });
    document.createElement = tag => {
      const node = new Element(tag);
      node.style = {};
      node.dataset = {};
      if (tag === "textarea") Object.defineProperty(node, "scrollHeight", {value: 44});
      return node;
    };
    Object.assign(globalThis, {doc: document, observers});
  `, env);
  const doc = env.doc, make = doc.createElement, ids = new Map(), eventsDoc = events();
  for (const [, tag, attrs, id] of html.matchAll(/<(\w+)([^>]*\bid="([^"]+)"[^>]*)>/g)) {
    if (id === "ar-review-frame") continue;
    ids.set(id, Object.assign(make(tag), {hidden: /\bhidden\b/.test(attrs), dot: make("span")}));
  }
  const get = id => ids.get(id);
  Object.assign(doc, {
    addEventListener: eventsDoc.addEventListener, getElementById: get, querySelectorAll: () => [],
    querySelector: () => make("a"), body: make("body"), documentElement: make("html"),
    head: {appendChild(script) { scripts.push(script); }}
  });
  // Paint the real header and Console, omitting unrelated Board sections.
  vm.runInContext(read("app.js").replace(/\}\)\(\);\s*$/, `
    render = renderConsole;
    Object.assign(globalThis, {onFrame, disconnected, loseSession, sending(value) { pending = value; }});
  })();`), env);
  eventsDoc.dispatchEvent(new Event("DOMContentLoaded"));
  const history = get("console-thread"), dock = get("console-composer");
  return {get, env, history, dock, frame, cap, posts, scripts, listeners, storage,
    go(next) { location.hash = next; window.dispatchEvent(new Event("hashchange")); },
    show() { env.onFrame(JSON.stringify(frame)); },
    input() { return dock.querySelector("textarea"); },
    async load() {
      assert.deepEqual(scripts.map(s => s.src).sort(), ["/console-composer.js", "/console-conversation.js", "/console-level.js", "/console-living.js", "/console-marks.js", "/console-particles.js", "/console-thread-turn.js", "/console-thread.js"]);
      for (const script of scripts) {
        vm.runInContext(read(script.src.slice(1)), env);
        script.onload();
      }
      await settle();
    }
  };
}

test("only Console mounts the current conversation, with no late mount or global input handlers", async () => {
  const p = page("#home");
  const initial = p.listeners.slice();
  p.show();
  assert.equal(p.scripts.length, 0);
  p.go("#console");
  p.go("#work");
  await p.load();
  assert.equal(p.input(), undefined);
  p.go("#console");
  assert.equal(p.get("board-shell").hidden, true);
  assert.match(p.history.textContent, /start/);
  const editor = p.input();
  editor.value = "draft";
  p.frame.thread.turns[0].prompt = "updated";
  p.cap.token = "rotated";
  p.show();
  assert.match(p.history.textContent, /updated/);
  assert.equal(p.input(), editor);
  assert.equal(p.dock.children.length, 1);
  p.env.disconnected("Offline");
  assert.ok(editor.readOnly);
  assert.equal(p.get("console-offline").hidden, false);
  p.show();
  assert.equal(p.input(), editor);
  assert.equal(editor.value, "draft");
  assert.equal(editor.readOnly, false);
  p.cap.attemptId = "next";
  p.show();
  assert.ok(p.env.observers[0].disconnected);
  assert.equal(p.input().value, "");
  const next = p.input();
  p.frame.settingsActions.projectId = "replacement";
  p.show();
  assert.notEqual(p.input(), next);
  p.frame.act = null;
  p.frame.settingsActions.capabilities = [];
  p.show();
  assert.ok(p.env.observers[2].disconnected);
  assert.ok(p.input().readOnly);
  assert.equal(p.dock.querySelectorAll("button").filter(b => !b.hidden).length, 0);
  p.go("#home");
  assert.equal(p.get("board-shell").hidden, false);
  assert.equal(p.get("s-home").hidden, false);
  assert.equal(p.history.children.length + p.dock.children.length, 0);
  assert.ok(p.env.observers.every(o => o.disconnected));
  assert.deepEqual(p.listeners, initial);
  assert.equal(p.scripts.length, 8);
  p.go("#console");
  p.env.window.dispatchEvent(new Event("pagehide"));
  p.show();
  assert.equal(p.input(), undefined);
});

test("direct entry uses Board preview and receipt recovery, then retires on session loss", async () => {
  const p = page("#console");
  p.show();
  await p.load();
  const input = p.input();
  input.value = "inspect";
  input.events.input();
  input.events.keydown({key: "Enter", preventDefault() {}});
  await settle();
  assert.equal(p.posts.length, 1);
  assert.ok(p.posts[0].preview);
  p.cap.token = "second";
  p.dock.querySelectorAll("button").find(b => b.textContent === "Confirm").onclick();
  await settle();
  assert.equal(p.posts.length, 2);
  assert.equal(p.posts[1].requestId, p.posts[0].requestId);
  assert.equal(p.posts[1].token, "second");
  assert.equal(p.posts[1].payload.text, "inspect");
  assert.match(p.dock.textContent, /Queued for chat/);
  assert.equal(input.value, "");
  assert.equal(p.storage.has("marshal-board-setting-request-submitted"), false);
  p.env.loseSession();
  assert.ok(p.env.observers[0].disconnected);
  assert.equal(p.input(), undefined);
  p.go("#home");
  p.go("#console");
  assert.equal(p.input(), undefined);
  for (const name of ["thread", "composer"]) {
    assert.equal(html.split('href="/console-' + name + '.css"').length, 2);
  }
});

test("the engine check becomes clickable after a refusal and keeps the draft", async () => {
  const p = page("#console");
  p.show();
  await p.load();
  const input = p.input();
  input.value = "first message";
  input.events.input();
  p.env.sending(true);
  p.frame.settingsActions.capabilities.push({op: "team/provider.check", target: {kind: "team", id: "claude"},
    token: "check", revision: 0, attemptId: "refusal", values: ["Check Claude now"]});
  p.show();
  p.env.sending(false);
  p.show();
  const check = p.get("console-planner").querySelector("button");
  assert.equal(check.textContent, "Check Claude now");
  assert.equal(check.disabled, false);
  check.focus();
  check.events.click();
  await settle();
  assert.equal(p.posts.length, 2);
  assert.equal(p.posts[1].op, "team/provider.check");
  assert.deepEqual(p.posts[1].payload, {provider: "claude"});
  assert.equal(p.posts[1].confirmation.nonce, "confirm");
  assert.equal(input.value, "first message");
  assert.ok(p.env.doc.activeElement === input);
});
