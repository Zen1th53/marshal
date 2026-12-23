"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const test = require("node:test");
const page = name => fs.readFileSync("page/" + name, "utf8");
const settle = () => new Promise(resolve => setImmediate(resolve));

// Standalone Web checks use the same shape as the Go wrapper's encoded frames.
function fixtures() {
  const base = {v: 1, console: {mode: "manual"}, marshalSays: {text: "legacy summary"},
    settingsActions: {projectId: "project", capabilities: [
      {op: "run/chat.send", target: {kind: "run", id: "run"}, revision: 0, runId: "run", attemptId: "launch", token: "one"},
      {op: "run/stop", target: {kind: "run", id: "session"}, runId: "session", attemptId: "board-work-control", token: "work"}
    ]}};
  const replay = {...base, thread: {available: true, turns: [{id: "a", prompt: "inspect", state: "running", blocks: [
    {id: "b", kind: "tool_use", state: "running", text: "Read"},
    {id: "c", kind: "text", state: "streaming", text: "working"}
  ]}]}};
  const rotated = structuredClone(replay);
  rotated.console.mode = "auto";
  rotated.settingsActions.capabilities[0].token = "two";
  return [base, replay, rotated];
}
const [legacy, manual, auto] = process.argv.includes("--frames") ? JSON.parse(fs.readFileSync(0, "utf8")) : fixtures();

function board(say) {
  const storage = new Map([["marshal-board-session", "fixture"]]);
  const posts = [], reads = [], requests = [], timers = [];
  const state = {posts, reads, requests, storage, timers, now: 0, frame: manual};
  function response(value) {
    return {status: value ? 200 : 204, ok: true, json: async () => value, text: async () => JSON.stringify(value)};
  }
  const env = vm.createContext({
    say, assert, performance, URLSearchParams, crypto: require("node:crypto").webcrypto,
    window: {addEventListener() {}}, location: {hash: "#console", search: ""},
    Date: class extends Date { static now() { return state.now; } }, clearInterval: () => timers.pop(),
    setInterval: () => timers.push("interval"), setTimeout: () => timers.push("timeout"), clearTimeout() {},
    sessionStorage: {getItem: k => storage.get(k) ?? null, setItem: (k, v) => storage.set(k, v), removeItem: k => storage.delete(k)},
    fetch: async (path, options) => {
      const refusal = text => ({status: 409, ok: false, json: async () => ({status: "refused", code: "not_started", text})});
      requests.push({path, options});
      if (path === "/api/board") return response(state.frame);
      if (path === "/api/act") {
        const body = JSON.parse(options.body);
        posts.push(body);
        if (body.preview) return response({status: "preview", confirmation: {nonce: "preview", revision: body.revision}});
        const answer = await state.apply(body);
        return answer.unstarted ? refusal(answer.unstarted) : response(answer);
      }
      reads.push(path);
      return response(state.receipt);
    }
  });
  // Reuse the thread suite's scroll geometry, text nodes and observer model.
  const dom = fs.readFileSync("testdata/console-thread.cjs", "utf8");
  vm.runInContext(dom.slice(dom.indexOf("let selected;"), dom.indexOf("const script =")) + `
    Object.assign(Element.prototype, {
      value: "",
      addEventListener(type, fn) {
        const previous = this.events[type];
        this.events[type] = event => { previous?.(event); fn(event); };
      },
      replaceChildren(...nodes) {
        this.children = [];
        this.append(...nodes.map(n => typeof n === "string" ? new Text(n) : n));
      },
      querySelectorAll(tag) {
        return this.children.flatMap(n => n instanceof Element ?
          [...(n.tag === tag ? [n] : []), ...n.querySelectorAll(tag)] : []);
      },
      querySelector(tag) { return this.querySelectorAll(tag)[0]; }
    });
    const make = document.createElement;
    document.createElement = tag => {
      const el = make(tag);
      el.style = {};
      if (tag === "textarea") Object.defineProperty(el, "scrollHeight", {value: 44});
      return el;
    };
    document.getElementById = () => make("div");
    document.addEventListener = () => {};
    const historySlot = make("div"), dockSlot = make("div");
    Object.assign(globalThis, {historySlot, dockSlot, observers, doc: document});
  `, env);
  for (const name of ["console-thread", "console-composer", "console-conversation"]) {
    vm.runInContext(page(name + ".js"), env);
  }
  // Use the actual IIFE, authentication, refresh/onFrame, request construction,
  // capability lookup, persistence and receipt reader. Only replace shell paint.
  vm.runInContext(page("app.js").replace(/\}\)\(\);\s*$/, `
    const api = mountConsoleConversation(historySlot, dockSlot, {
      say: globalThis.say, composerCapabilities, newWorkRequest, commandCapability, commandQuestion, refresh,
      settingPost, settingReceipt, settingSubmitted, rememberSetting, savedSetting,
      forgetSetting, saveInterruptedReceipt, receiptMessage
    });
    live = function () {};
    render = api.update;
    Object.assign(globalThis, {api, onFrame, readRoute, settingSubmitted});
  })();`), env);
  const dock = env.dockSlot, history = env.historySlot;
  return Object.assign(state, {env, dock, history,
    show(f) { state.frame = f; env.onFrame(JSON.stringify(f)); },
    input: () => dock.querySelector("textarea"),
    button: label => dock.querySelectorAll("button").find(b => b.textContent === label && !b.hidden),
    edit(text) { const box = this.input(); box.value = text; box.events.input(); },
    key(key, extra) {
      let used = false;
      this.input().events.keydown({key, preventDefault() { used = true; }, ...extra});
      return used;
    },
    async preview(text) {
      this.edit(text);
      assert.ok(this.key("Enter"));
      await settle();
      assert.ok(this.button("Confirm"));
    }
  });
}

test("Auto sends the first sentence through say before a run exists", async () => {
  const sent = [];
  const b = board(async text => { sent.push(text); return {accepted: true}; });
  b.show({v: 1, console: {mode: "auto"}, settingsActions: {projectId: "project"}, act: {tokens: {say: "fixture"}}});
  b.edit("Make a greeting file.");
  b.key("Enter");
  await settle();
  assert.deepEqual(sent, ["Make a greeting file."]);
  assert.equal(b.input().value, "");
});

test("only masked replay populates the log, with one editor and pinned scroll intent across reconnect", () => {
  const b = board();
  b.show(legacy);
  const box = b.input();
  box.focus();
  b.edit("draft");
  assert.equal(b.history.querySelectorAll("li").length, 0);
  assert.doesNotMatch(b.history.textContent, /legacy summary/);
  b.show(manual);
  const rows = b.history.querySelectorAll("li");
  assert.equal(rows.length, 3);
  assert.match(b.history.textContent, /Streaming/);
  assert.doesNotMatch(b.history.textContent, /private-value/);
  assert.equal(b.button("■"), undefined);
  const revoked = structuredClone(manual);
  revoked.settingsActions.capabilities.shift();
  b.show(revoked);
  assert.ok(box.readOnly);
  assert.equal(b.button("↑"), undefined);
  b.show(manual);
  assert.equal(b.button("Remove"), undefined);
  const viewport = b.history.firstChild.children[1];
  viewport.scrollTop = 7;
  viewport.events.scroll();
  box.events.compositionstart();
  b.env.api.update(null);
  assert.ok(box.readOnly);
  for (const width of [390, 1440]) {
    b.env.window.innerWidth = width;
    vm.runInContext("reflow = window.innerWidth < 640 ? 2 : 1", b.env);
    b.env.observers[0].cb();
    b.show(auto);
    assert.equal(b.input(), box);
    assert.equal(box.placeholder, "Add a note for Marshal");
    assert.equal(b.env.doc.activeElement, box);
    assert.equal(box.value, "draft");
    assert.equal(viewport.scrollTop, 7);
    assert.equal(b.history.querySelectorAll("li").length, 3);
    assert.equal(b.history.querySelector("li"), rows[0]);
    assert.equal(b.key("Enter"), false);
  }
  box.events.compositionend();
  for (const key of ["?", "y", "n", "X"]) assert.equal(b.key(key), false);
  assert.equal(b.key("Enter", {shiftKey: true}), false);
  assert.equal(b.requests.length, 0);
  assert.deepEqual(b.timers, []);
  assert.match(page("console-thread.css"), /@media \(max-width: 640px\)[\s\S]*minmax\(0, 1fr\)/);
  assert.match(page("console-composer.css"), /\.cc-input \{ grid-area:1 \/ 2 \/ auto \/ 7; min-width:0;/);
});

test("authenticated preview and apply retain identity, rotate token and preserve edits", async () => {
  const b = board();
  b.show(manual);
  await b.preview("first");
  b.edit("changed");
  await settle();
  assert.equal(b.button("Confirm"), undefined);
  await b.preview("next");
  let finish;
  b.apply = () => new Promise(resolve => { finish = resolve; });
  b.frame = auto;
  b.button("Confirm").focus();
  b.button("Confirm").onclick();
  await settle();
  assert.equal(b.env.doc.activeElement, b.input());
  const [first, preview, apply] = b.posts;
  assert.notEqual(first.requestId, preview.requestId);
  assert.equal(apply.requestId, preview.requestId);
  assert.equal(apply.op, "run/chat.send");
  assert.equal(apply.attemptId, "launch");
  assert.equal(apply.payload.text, "next");
  assert.ok(apply.token !== preview.token && apply.token === auto.settingsActions.capabilities[0].token);
  assert.equal(apply.confirmation.nonce, "preview");
  assert.equal(b.storage.get(b.env.settingSubmitted), apply.requestId);
  b.edit("later");
  b.key("Enter");
  b.env.api.update(null);
  b.show(auto);
  finish({requestId: apply.requestId, status: "applied", result: "private-value"});
  await settle();
  assert.equal(b.input().value, "later");
  assert.equal(b.storage.has(b.env.settingSubmitted), false);
  assert.equal(b.posts.length, 3);
  assert.doesNotMatch(b.dock.textContent, /private-value/);
  assert.ok(b.requests.every(({options}) => options.headers.Authorization === "Bearer fixture" && options.credentials === "omit"));
  assert.deepEqual(b.timers, []);
});

test("unknown and stale results require the exact receipt without resubmission or polling", async () => {
  const b = board();
  b.show(manual);
  b.apply = async () => { throw Error("lost reply"); };
  await b.preview("once");
  b.button("Confirm").onclick();
  await settle();
  const id = b.posts[1].requestId;
  assert.deepEqual(b.reads, ["/api/act/receipts/" + id]);
  for (const receipt of [{requestId: "other", status: "applied"}, {requestId: id, status: "applying"}]) {
    b.receipt = receipt;
    b.button("Check previous outcome").onclick();
    await settle();
    assert.equal(b.input().value, "once");
    assert.equal(b.storage.get(b.env.settingSubmitted), id);
    b.key("Enter");
  }
  b.receipt = {requestId: id, status: "applied", code: "queued_for_chat"};
  b.button("Check previous outcome").onclick();
  await settle();
  assert.equal(b.input().value, "");
  assert.match(b.dock.textContent, /Queued for chat/);
  assert.equal(b.posts.length, 2);
  assert.deepEqual(b.timers, []);
});

test("a confirmation refused before anything started leaves nothing open", async () => {
  const b = board();
  b.show(manual);
  b.apply = async () => ({unstarted: "The confirmation expired."});
  await b.preview("drop order-3");
  b.button("Confirm").onclick();
  await settle();
  assert.match(b.dock.textContent, /Not sent\. The confirmation expired\./);
  assert.equal(b.button("Check previous outcome"), undefined);
  assert.equal(b.input().value, "drop order-3");
  assert.equal(b.storage.has(b.env.settingSubmitted), false);
  assert.deepEqual(b.reads, [], "its outcome is known");
  b.apply = async body => ({requestId: body.requestId, status: "applied"});
  await b.preview("something else");
  b.button("Confirm").onclick();
  await settle();
  assert.equal(b.posts.length, 4);
  assert.equal(b.posts[3].payload.text, "something else");
  assert.equal(b.input().value, "");
});

test("replacement invalidates old controls and a late apply cannot clear another request", async () => {
  const b = board();
  b.show(manual);
  let finish;
  b.apply = () => new Promise(resolve => { finish = resolve; });
  await b.preview("old");
  b.button("Confirm").onclick();
  await settle();
  const prior = b.input(), next = structuredClone(manual);
  next.settingsActions.capabilities[0].attemptId = "new";
  delete next.thread;
  b.show(next);
  assert.ok(b.env.observers[0].disconnected && prior.readOnly);
  assert.notEqual(b.input(), prior);
  assert.equal(b.input().value, "");
  assert.equal(b.history.querySelectorAll("li").length, 0);
  b.edit("new");
  b.storage.set(b.env.settingSubmitted, "replacement");
  finish({requestId: b.posts[1].requestId, status: "applied"});
  await settle();
  assert.equal(b.input().value, "new");
  assert.equal(b.storage.get(b.env.settingSubmitted), "replacement");
  b.key("Enter");
  await settle();
  assert.equal(b.posts.length, 2);
  next.settingsActions.projectId = "different";
  b.show(next);
  assert.equal(b.input().value, "");
  b.env.api.dispose();
  b.show(manual);
  assert.equal(b.dock.firstChild, null);
  assert.equal(b.history.firstChild, null);
  for (const [hash, view] of [["#console", undefined], ["#console/extra", undefined], ["#console/tasks/T1", "tasks"], ["#work/task", undefined]]) {
    b.env.location.hash = hash;
    assert.equal(b.env.readRoute().view, view);
  }
});

test("a changed launch during confirmation and a refused receipt never clear a live draft", async () => {
  const b = board();
  b.show(manual);
  await b.preview("old");
  const next = structuredClone(manual);
  next.settingsActions.capabilities[0].attemptId = "another";
  b.frame = next;
  b.button("Confirm").onclick();
  await settle();
  assert.equal(b.posts.length, 1);
  assert.equal(b.input().value, "");
  b.apply = async body => ({requestId: body.requestId, status: "refused", result: "private-value"});
  await b.preview("keep");
  b.button("Confirm").onclick();
  await settle();
  assert.equal(b.input().value, "keep");
  assert.match(b.dock.textContent, /refused/);
  assert.doesNotMatch(b.dock.textContent, /private-value/);
  assert.equal(b.storage.has(b.env.settingSubmitted), false);
});

test("a reply is timed from the confirmed send, and not when it was refused", async () => {
  const b = board();
  b.show(manual);
  const withTurn = (state, prompt) => {
    const f = structuredClone(manual);
    f.thread.turns.push({id: "sent", prompt, state, blocks: []});
    return f;
  };
  const time = () => /(Working|Took) [\d:]+/.exec(b.history.textContent)?.[0];
  let finish;
  b.apply = body => new Promise(resolve => { finish = status => resolve({requestId: body.requestId, status}); });
  await b.preview("build it");
  b.now += 60000; // reading the confirmation is not the reply's time
  b.button("Confirm").onclick();
  await settle();
  b.now += 2000;
  b.show(withTurn("running", "build it")); // before the receipt
  assert.equal(time(), "Working 00:02");
  finish("applied");
  await settle();
  assert.equal(time(), "Working 00:02");
  b.env.api.update(null);
  assert.equal(time(), undefined);
  assert.deepEqual(b.timers, []);
  b.show(withTurn("running", "build it"));
  b.now += 3000;
  b.show(withTurn("complete", "build it"));
  assert.equal(time(), undefined, "a finished reply has no line under it");
  assert.deepEqual(b.timers, []);

  // A message Marshal took as a step has no reply. Its words, sent again
  // later as a message, are timed from then.
  const m = board();
  m.show(manual);
  for (const effects of [["owner-message", "manual-request:" + "a".repeat(32)], ["credential-revoked"], [], ["owner-message"]]) {
    m.apply = async body => ({requestId: body.requestId, status: "applied", effects});
    await m.preview("go on");
    m.button("Confirm").onclick();
    await settle();
    m.now += 5000;
  }
  m.show(withTurn("running", "go on"));
  assert.match(m.history.textContent, /Working 00:05/);

  const r = board();
  r.show(manual);
  r.apply = async body => ({requestId: body.requestId, status: "refused"});
  await r.preview("no");
  r.button("Confirm").onclick();
  await settle();
  const f = structuredClone(manual);
  f.thread.turns.push({id: "later", prompt: "no", state: "running", blocks: []});
  r.show(f);
  assert.doesNotMatch(r.history.textContent, /Working/);
  assert.deepEqual(r.timers, []);
});

test("the box stays while another engine chosen in it takes over, in every order", () => {
  function run(frames, follows) {
    const el = () => ({append() {}, addEventListener() {}, removeEventListener() {}, setAttribute() {}, removeAttribute() {}, remove() {}, querySelector: el});
    let made = 0;
    const part = () => ({element: el(), update() {}, dispose() {}, fit() {}, text: () => ""});
    const env = vm.createContext({document: {createElement: el}, el,
      createConsoleThread: part, createConsoleComposer: part,
      createConsoleProvider() { made++; return {update() {}, dispose() {}, follows}; }});
    vm.runInContext(page("console-conversation.js"), env);
    const api = env.mountConsoleConversation(el(), el(), {provider: {}, composerCapabilities: f => f.settingsActions.capabilities});
    for (const [id, launch] of frames) api.update({conversation: {id}, act: {tokens: {}}, settingsActions: {projectId: "project", capabilities: launch ?
      [{op: "run/chat.send", target: {id: "run"}, runId: "run", attemptId: launch, token: "t"}] : []}});
    return made;
  }
  const chosen = frame => frame.conversation.id === "new";
  let settled = 0;
  assert.equal(run([["old", "a"], ["new", "b"]], chosen), 1);
  assert.equal(run([["old", "a"], ["new"], ["new", "b"]], () => settled++ < 1), 1, "the launch comes after the choice is settled");
  settled = 0;
  assert.equal(run([["old", "a"], ["new", "a"], ["new", "b"]], () => settled++ < 1), 1);
  assert.equal(run([["old", "a"], ["new", "b"]], () => false), 2, "any other change begins a new box");
  settled = 0;
  assert.equal(run([["old", "a"], ["new"], ["new", "b"], ["new", "c"]], () => settled++ < 1), 2);
});
