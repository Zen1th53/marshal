"use strict";
// Drives the Console functions adapter against the page's real work and
// setting controller (app.js slices: newWorkRequest, newSettingRequest,
// previewSetting, settingPost, showSettingReceipt, recoverSetting, feedback)
// with the production composer and functions components. Only the network
// (boardFetch), the frame source (refresh) and the DOM are stand-ins.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

const app = fs.readFileSync("page/app.js", "utf8");
const page = name => fs.readFileSync("page/" + name, "utf8");

function board() {
  const elements = new Map(), stored = new Map(), posts = [], reads = [], receipts = new Map();
  const document = {activeElement: null, body: null, addEventListener() {}, removeEventListener() {}};
  class Element {
    constructor(tag, id = "") {
      this.tag = tag; this.tagName = tag.toUpperCase(); this.id = id;
      this.children = []; this.listeners = {}; this.attrs = {}; this.style = {};
      this.hidden = false; this.disabled = false; this.value = ""; this.text = "";
      this.className = ""; this.scrollHeight = 44;
      if (id) elements.set(id, this);
    }
    set innerHTML(_) { assert.fail("HTML rendering"); }
    set textContent(text) { this.children.forEach(c => { c.parentNode = null; }); this.children = []; this.text = String(text); }
    get textContent() { return this.text + this.children.map(c => c.textContent).join(""); }
    get firstChild() { return this.children[0]; }
    get isConnected() { return this === root || !!this.parentNode?.isConnected; }
    get parentElement() { return this.parentNode; }
    get nextSibling() { return this.parentNode?.children[this.parentNode.children.indexOf(this) + 1]; }
    appendChild(child) { return this.insertBefore(child, null); }
    append(...nodes) { for (const n of nodes) this.appendChild(n); }
    insertBefore(child, next) {
      child.remove();
      this.children.splice(next ? this.children.indexOf(next) : this.children.length, 0, child);
      child.parentNode = this;
      return child;
    }
    after(child) { this.parentNode.insertBefore(child, this.nextSibling || null); }
    removeChild(child) {
      if (child.contains(document.activeElement)) document.activeElement = null; // as browsers do
      this.children.splice(this.children.indexOf(child), 1); child.parentNode = null;
    }
    remove() { this.parentNode?.removeChild(this); }
    replaceChildren() {
      if (document.activeElement !== this && this.contains(document.activeElement)) document.activeElement = null;
      this.children.forEach(c => { c.parentNode = null; });
      this.children = [];
    }
    contains(el) { return this === el || this.children.some(c => c.contains(el)); }
    closest(selector) {
      for (let n = this; n; n = n.parentNode) if (selector === "[id]" && n.id) return n;
      return null;
    }
    querySelectorAll(selector) {
      return this.children.flatMap(c => [
        ...(c.tag === selector || c.className.split(" ").some(k => "." + k === selector) ? [c] : []),
        ...c.querySelectorAll(selector)]);
    }
    querySelector(selector) { return this.querySelectorAll(selector)[0]; }
    setAttribute(k, v) { this.attrs[k] = String(v); }
    getAttribute(k) { return this.attrs[k]; }
    removeAttribute(k) { delete this.attrs[k]; }
    addEventListener(type, fn, capture = false) { (this.listeners[type] ||= []).push([fn, capture]); }
    removeEventListener(type, fn) { this.listeners[type] = (this.listeners[type] || []).filter(([f]) => f !== fn); }
    dispatchEvent(e) {
      e.target ||= this;
      e.preventDefault ||= function () { this.defaultPrevented = true; };
      const path = [];
      for (let n = this; n; n = e.bubbles ? n.parentNode : null) path.push(n);
      let result;
      for (const n of [...path].reverse()) for (const [fn, capture] of n.listeners[e.type] || []) if (capture) fn(e);
      for (const n of path) {
        if (e.type === "click" && n.onclick) { const r = n.onclick(e); if (n === this) result = r; }
        for (const [fn, capture] of n.listeners[e.type] || []) if (!capture) fn(e);
      }
      return e.type === "click" ? result : !!e.defaultPrevented;
    }
    key(key, extra = {}) { return this.dispatchEvent({type: "keydown", bubbles: true, key, ...extra}); }
    type(value) { this.value = value; this.dispatchEvent({type: "input", bubbles: true}); }
    click() { if (!this.disabled) return this.dispatchEvent({type: "click", bubbles: true}); }
    setSelectionRange() {}
    focus() { document.activeElement = this; this.dispatchEvent({type: "focus"}); }
    showModal() { assert.ok(!this.open); this.open = true; }
    close() { this.open = false; }
  }
  document.createElement = tag => new Element(tag);
  const root = new Element("div", "root");
  const $ = id => elements.get(id) || root.appendChild(new Element("div", id));
  const response = (status, value) => ({status, ok: status < 400, json: async () => value});
  const context = vm.createContext({
    $, document, window: {addEventListener() {}}, SETTING_META: {}, crypto: require("node:crypto").webcrypto, Uint8Array,
    Event: class { constructor(type, init = {}) { this.type = type; this.bubbles = !!init.bubbles; } },
    location: {hash: "#console"}, route: {name: "console", task: ""}, sigs: {},
    auth: () => ({Authorization: "Bearer fixture"}),
    sessionStorage: {getItem: k => stored.get(k) ?? null, setItem: (k, v) => stored.set(k, v), removeItem: k => stored.delete(k)},
    boardFetch: async (path, options) => {
      assert.equal(options.headers.Authorization, "Bearer fixture");
      if (path.startsWith("/api/act/receipts/")) {
        const id = path.split("/").at(-1);
        reads.push(id);
        return receipts.has(id) ? response(200, receipts.get(id)) : response(404);
      }
      assert.equal(path, "/api/act");
      const body = JSON.parse(options.body);
      posts.push(body);
      return context.reply(body);
    },
    reply: body => body.preview ? response(200, {status: "preview", confirmation: {digest: "d"}}) :
      response(200, {requestId: body.requestId, status: "applied", result: "Done"}),
    refresh: async () => { context.deliver(); },
    render: () => {}, changed: () => true, asksOwner: () => false, renderPlanPreview: () => {},
    cap: v => v.charAt(0).toUpperCase() + v.slice(1),
    clearTimeout: () => {}, setTimeout: (fn, ms) => { if (ms === 4000) context.fade = fn; else context.poll = fn; },
  });
  for (const [start, end] of [
    ["  function el(", "  function pad("],
    ["  var terminalOnly", "  // ---- header and nav"],
    ["  var settingStorage", "  // ---- render"],
    ["  function postBoardStatus(", "  function refreshLimits("],
    ["  var boardFailureSequence", "  // refresh reads"],
    ["  // act sends", "  function tick("],
  ]) {
    const from = app.indexOf(start), to = app.indexOf(end, from);
    assert.ok(from >= 0 && to > from, start);
    vm.runInContext(app.slice(from, to), context);
  }
  for (const file of ["console-composer.js", "console-functions.js", "console-functions-adapter.js"]) {
    vm.runInContext(page(file), context, {filename: file});
  }
  const run = code => vm.runInContext(code, context);
  return {context, $, root, document, posts, reads, receipts, run, response};
}

const work = ["manual/build", "manual/review", "manual/merge"].map((op, i) => ({
  op, revision: 7, runId: "run-a", attemptId: "attempt-" + i, token: op + "-token",
  target: {kind: "run", id: "run-a"}, taskId: "T2"}));
const modes = {op: "settings/set", revision: 4, token: "mode-token", target: {kind: "setting", id: "work-mode"}, values: ["manual", "auto"]};
const choice = {op: "settings/set", revision: 4, token: "choice-token", target: {kind: "setting", id: "marshal-choice"}};
function newFrame(extra = {}) {
  return {v: 1, top: {workMode: "manual", workers: 0}, nowLine: {}, inbox: {}, keys: [], tasks: [], lanes: {items: []},
    act: {card: "c", sayMax: 2000, tokens: {}}, marshal: {provider: "codex", model: "gpt"},
    workers: [{provider: "claude", installed: true}, {provider: "opencode", installed: true}],
    settings: {rows: []},
    settingsActions: {projectId: "demo", capabilities: [...work, modes, choice]}, ...extra};
}
const flush = async () => { for (let i = 0; i < 6; i++) await new Promise(r => setImmediate(r)); };

// The shell's side, as its owner will write it: one composer from the
// conversation patch, one adapter, frames delivered through update.
function shell(b, controller) {
  const {context, $, run} = b;
  context.frame = newFrame();
  const composer = run("createConsoleComposer()");
  const slot = $("console-functions-slot");
  slot.appendChild(composer.element);
  const adapter = context.createConsoleFunctionsAdapter(controller || {
    newWorkRequest: context.newWorkRequest, newSettingRequest: context.newSettingRequest,
    previewSetting: context.previewSetting, sendNow: context.sendCommandNow,
    message: () => $("feedback").textContent,
    failure: () => $("command-failure").textContent,
  });
  const functions = adapter.mount(slot, composer);
  const chat = [];
  const state = {send: text => { chat.push(text); return {accepted: true}; }};
  context.deliver = () => adapter.update(context.frame, state);
  context.deliver();
  const input = composer.element.querySelector(".cc-input");
  const trigger = composer.element.querySelector(".cc-functions");
  const feedback = composer.element.querySelector(".cc-feedback");
  // The provider's part of the box has a line of the same kind above it.
  const other = context.document.createElement("div");
  other.className = "cc-feedback cp-said";
  composer.element.insertBefore(other, feedback);
  const dialog = functions.element.querySelector("dialog");
  const host = slot.querySelector(".console-functions-host");
  const anchor = host.querySelector(".cf-anchor");
  const status = host.querySelector(".cf-status");
  const find = label => dialog.querySelectorAll("button").find(x => x.textContent.startsWith(label));
  const panel = () => anchor.nextSibling?.className === "command-confirm" ? anchor.nextSibling : undefined;
  const button = label => panel()?.children.find(c => c.tag === "button" && c.textContent === label);
  return {composer, adapter, functions, slot, chat, state, input, trigger, feedback, dialog, host, anchor, status, find, panel, button};
}

const cases = {
  // A typed command goes through the real preview, its Confirm panel and an
  // applied receipt; only that receipt clears the unchanged draft.
  async typedBuildApplied() {
    const b = board(), s = shell(b);
    s.input.type("/marshal build T2");
    s.input.key("Enter");
    await flush();
    assert.equal(b.posts.length, 1);
    assert.equal(b.posts[0].preview, true);
    assert.equal(b.posts[0].op, "manual/build");
    assert.equal(b.posts[0].runId, "run-a");
    assert.equal(b.posts[0].attemptId, "attempt-0");
    assert.equal(b.posts[0].token, "manual/build-token");
    assert.equal(b.posts[0].projectId, "demo");
    assert.ok(s.panel(), "the controller's Confirm panel sits by the adapter");
    assert.match(s.panel().textContent, /Build task T2\?/);
    assert.equal(s.feedback.textContent, "Confirm or cancel below.");
    assert.equal(s.input.value, "/marshal build T2", "staging is not acceptance");
    await s.button("Confirm").click();
    await flush();
    assert.equal(b.posts.length, 2);
    assert.equal(b.posts[1].preview, undefined);
    assert.equal(b.posts[1].requestId, b.posts[0].requestId);
    assert.equal(s.input.value, "", "applied receipt clears the unchanged draft");
    assert.equal(s.status.textContent, "Done");
    assert.equal(s.feedback.textContent, "", "nothing is left to confirm");
    assert.equal(s.panel(), undefined);
    assert.equal(b.document.activeElement, s.input, "focus leaves the closed panel for the composer");
  },

  // An entry of the list is the same action as the card's button: one press,
  // no question, and the message box is left alone.
  async paletteOnePress() {
    for (const outcome of ["applied", "queued", "refused"]) {
      const b = board(), s = shell(b);
      b.context.reply = body => body.preview ? b.response(200, {status: "preview", confirmation: {digest: "d"}}) :
        b.response(200, {requestId: body.requestId, status: outcome, result: outcome === "queued" ? "" : "Said by Marshal."});
      s.input.type("my next thought");
      s.trigger.click();
      s.find("Review").click();
      await flush();
      assert.deepEqual(b.posts.map(p => [p.op, !!p.preview]), [["manual/review", true], ["manual/review", false]]);
      assert.equal(b.posts[1].requestId, b.posts[0].requestId);
      assert.deepEqual(b.posts[1].confirmation, {digest: "d"});
      assert.equal(s.panel(), undefined);
      assert.equal(s.input.value, "my next thought");
      assert.equal(s.status.textContent + s.feedback.textContent, "", "the page's own line says it");
      if (outcome === "queued") {
        const id = b.posts[1].requestId;
        assert.match(b.$("feedback").textContent, /Waiting to start/);
        b.receipts.set(id, {requestId: id, status: "applied", result: "Said by Marshal."});
        await b.context.poll();
        await flush();
      }
      assert.equal(b.$("feedback").textContent + b.$("command-failure").textContent, "Said by Marshal.");
      assert.equal(b.posts.length, 2, "no retry");
    }
  },

  // A press takes the place of a typed command that still waits for its answer.
  async pressReplacesQuestion() {
    const b = board(), s = shell(b);
    s.input.type("/marshal merge T2");
    s.input.key("Enter");
    await flush();
    assert.ok(s.panel());
    s.trigger.click();
    s.find("Build").click();
    await flush();
    assert.equal(s.panel(), undefined);
    assert.equal(s.status.textContent, "");
    assert.deepEqual(b.posts.filter(p => !p.preview).map(p => p.op), ["manual/build"]);
  },

  // Cancel leaves nothing sent, keeps the draft and returns focus to the composer.
  async cancelKeepsDraft() {
    const b = board(), s = shell(b);
    s.input.type("/marshal merge T2");
    s.input.key("Enter");
    await flush();
    s.button("Cancel").click();
    assert.equal(b.document.activeElement, s.input);
    assert.equal(s.feedback.textContent, "", "Cancel needs no frame to take the prompt back");
    b.context.deliver();
    assert.equal(s.status.textContent, "");
    assert.equal(s.input.value, "/marshal merge T2");
    assert.equal(b.posts.length, 1);
    s.input.key("Enter");
    await flush();
    assert.equal(b.posts.length, 2, "a new preview is possible after Cancel");
    assert.notEqual(b.posts[1].requestId, b.posts[0].requestId);
  },

  // The server's refusal of the preview is shown in the Console; nothing retries.
  async previewRefused() {
    const b = board(), s = shell(b);
    b.context.reply = () => b.response(409, {text: "The run changed. Look it over again."});
    s.input.type("/marshal build T2");
    s.input.key("Enter");
    await flush();
    assert.equal(s.panel(), undefined);
    assert.equal(s.feedback.textContent, "The run changed. Look it over again.");
    assert.equal(s.input.value, "/marshal build T2");
    assert.equal(b.posts.length, 1);
  },

  // A refused receipt after Confirm keeps the draft and shows the reason.
  async receiptRefused() {
    const b = board(), s = shell(b);
    b.context.reply = body => body.preview ? b.response(200, {status: "preview"}) :
      b.response(200, {requestId: body.requestId, status: "refused", result: "Merge refused: conflicts."});
    s.input.type("/marshal merge T2");
    s.input.key("Enter");
    await flush();
    await s.button("Confirm").click();
    await flush();
    assert.equal(s.input.value, "/marshal merge T2");
    assert.equal(s.status.textContent, "Merge refused: conflicts.");
    assert.equal(b.posts.length, 2);
  },

  // A changed capability closes the old preview (the controller's own check)
  // and the adapter says so; the old binding can no longer be confirmed.
  async staleCapability() {
    const b = board(), s = shell(b);
    s.input.type("/marshal build T2");
    s.input.key("Enter");
    await flush();
    const old = s.button("Confirm");
    b.context.frame = newFrame();
    b.context.frame.settingsActions.capabilities[0] = {...work[0], attemptId: "attempt-new"};
    b.run("checkCommandPreview()");
    b.context.deliver();
    assert.equal(s.panel(), undefined);
    assert.match(s.status.textContent, /This action changed/);
    assert.equal(s.feedback.textContent, "");
    await old.click();
    await flush();
    assert.equal(b.posts.length, 1, "a stale preview never submits");
  },

  // An unresolved earlier request blocks a new preview; the controller checks it.
  async unresolvedEarlierRequest() {
    const b = board();
    b.context.sessionStorage.setItem("marshal-board-setting-request-submitted", "f".repeat(32));
    const s = shell(b);
    s.input.type("/marshal build T2");
    s.input.key("Enter");
    await flush();
    assert.equal(b.posts.length, 0);
    assert.equal(s.panel(), undefined);
    assert.ok(s.feedback.textContent);
    assert.equal(s.input.value, "/marshal build T2");
  },

  // A second action while the first is still running does not take over the
  // first one's draft or outcome.
  async secondActionWhileRunning() {
    const b = board(), s = shell(b);
    b.context.reply = body => body.preview ? b.response(200, {status: "preview"}) :
      b.response(200, {requestId: body.requestId, status: "applying"});
    s.input.type("/marshal build T2");
    s.input.key("Enter");
    await flush();
    await s.button("Confirm").click();
    await flush();
    const id = b.posts.at(-1).requestId;
    b.receipts.set(id, {requestId: id, status: "applying"});
    s.functions.modeButton.click();
    s.find("Auto").click();
    await flush();
    assert.equal(b.posts.length, 2, "nothing new is sent while the outcome is open");
    assert.equal(s.panel(), undefined);
    b.receipts.set(id, {requestId: id, status: "applied", result: "Build finished."});
    await b.context.poll();
    await flush();
    assert.equal(s.input.value, "", "the first action still clears its own draft");
    assert.equal(s.status.textContent, "Build finished.");
  },

  // The reply to a confirmed action is lost and the server has no receipt:
  // the Console says so, points to the controller's choice, sends nothing.
  async lostReply() {
    const b = board(), s = shell(b);
    b.context.reply = body => {
      if (body.preview) return b.response(200, {status: "preview"});
      throw new Error("connection lost");
    };
    s.input.type("/marshal merge T2");
    s.input.key("Enter");
    await flush();
    await s.button("Confirm").click();
    await flush();
    b.context.deliver();
    // The page's own question stands beside the message box.
    assert.match(b.$("command-recovery").textContent, /connection lost/);
    assert.equal(s.status.querySelector("a"), undefined);
    assert.equal(b.posts.length, 2, "no automatic resend");
    assert.equal(s.input.value, "/marshal merge T2");
    // The controller's own recovery previews the same request again.
    b.context.reply = body => body.preview ? b.response(200, {status: "preview"}) :
      b.response(200, {requestId: body.requestId, status: "applied", result: "Merged."});
    const recovery = b.$("command-recovery");
    recovery.querySelector("button").click();
    await flush();
    await recovery.querySelectorAll("button").find(x => x.textContent === "Confirm").click();
    await flush();
    assert.equal(b.posts.at(-1).requestId, b.posts[1].requestId);
    assert.equal(s.status.textContent, "Merged.");
    assert.equal(s.input.value, "");
  },

  // The server refused the confirmation itself, so there is no receipt: the
  // Console shows that reason, not an unknown outcome.
  async expiredConfirmation() {
    const b = board(), s = shell(b);
    b.context.reply = body => body.preview ? b.response(200, {status: "preview"}) :
      b.response(409, {text: "The confirmation expired or the change differs from its preview."});
    s.input.type("/marshal merge T2");
    s.input.key("Enter");
    await flush();
    await s.button("Confirm").click();
    await flush();
    b.context.deliver();
    assert.match(b.$("command-failure").textContent, /confirmation expired/);
    assert.equal(b.$("command-recovery").textContent, "", "what was refused is not open any more");
    assert.equal(b.posts.length, 2);
    assert.equal(s.input.value, "/marshal merge T2");
  },

  // Refused before anything started: other actions go on, and this one can be
  // previewed again. A second try of a request whose first got no answer
  // stays protected.
  async expiredConfirmationReleasesThePage() {
    const submitted = "marshal-board-setting-request-submitted";
    const expired = b => b.response(409, {status: "refused", code: "not_started", text: "The confirmation expired."});
    const send = async (b, s) => {
      s.input.type("/marshal merge T2");
      s.input.key("Enter");
      await flush();
      await s.button("Confirm").click();
      await flush();
    };
    const recovery = b => b.context.$("command-recovery");
    const named = (b, label) => Array.from(recovery(b).querySelectorAll("button")).find(x => x.textContent === label);
    let b = board(), s = shell(b);
    b.context.reply = body => body.preview ? b.response(200, {status: "preview"}) : expired(b);
    await send(b, s);
    assert.match(recovery(b).textContent, /Not done\. The confirmation expired\./);
    assert.equal(b.context.sessionStorage.getItem(submitted), null);
    assert.ok(named(b, "Preview again"));
    named(b, "Dismiss").click();
    assert.equal(recovery(b).textContent, "");
    await send(b, s);
    assert.equal(b.posts.length, 4, "the next action was held back");

    b = board(); s = shell(b);
    b.context.reply = body => { if (body.preview) return b.response(200, {status: "preview"}); throw new Error("offline"); };
    await send(b, s);
    const id = b.context.sessionStorage.getItem(submitted);
    assert.ok(id);
    b.context.reply = body => body.preview ? b.response(200, {status: "preview"}) : expired(b);
    await named(b, "Preview previous action").click();
    await flush();
    const confirm = Array.from(recovery(b).querySelectorAll("button")).find(x => x.textContent === "Confirm") || s.button("Confirm");
    await confirm.click();
    await flush();
    assert.equal(b.context.sessionStorage.getItem(submitted), id, "the first try can still arrive");
  },

  // A frame without settings while an action is open is not a new project.
  async frameWithoutSettings() {
    const b = board(), s = shell(b);
    b.context.reply = body => body.preview ? b.response(200, {status: "preview"}) :
      b.response(200, {requestId: body.requestId, status: "queued"});
    s.input.type("/marshal build T2");
    s.input.key("Enter");
    await flush();
    await s.button("Confirm").click();
    await flush();
    const full = b.context.frame, id = b.posts.at(-1).requestId;
    b.context.frame = newFrame({settingsActions: undefined});
    b.context.deliver();
    b.context.frame = full;
    b.receipts.set(id, {requestId: id, status: "applied", result: "Build finished."});
    await b.context.poll();
    await flush();
    assert.equal(s.input.value, "");
    assert.equal(s.status.textContent, "Build finished.");
  },

  // Closing the view closes its preview, ready or still being prepared.
  async disposeClosesPreview() {
    for (const early of [false, true]) {
      const b = board(), s = shell(b);
      s.input.type("/marshal build T2");
      s.input.key("Enter");
      if (!early) { await flush(); assert.ok(s.panel()); }
      const elsewhere = b.$("elsewhere");
      elsewhere.focus();
      s.adapter.dispose();
      await flush();
      if (!early) assert.equal(b.document.activeElement, elsewhere, "closing does not take the focus");
      b.run("checkCommandPreview()");
      assert.equal(b.root.querySelectorAll(".command-confirm").length, 0);
      assert.equal(b.posts.filter(p => !p.preview).length, 0);
    }
  },

  // Work mode goes through settings/set with the advertised capability.
  async workMode() {
    const b = board(), s = shell(b);
    s.functions.modeButton.click();
    s.find("Auto").click();
    await flush();
    const preview = b.posts[0];
    assert.equal(preview.op, "settings/set");
    assert.deepEqual(preview.payload, {key: "work-mode", value: "auto"});
    assert.equal(preview.token, "mode-token");
    assert.equal(b.posts.length, 2);
    assert.deepEqual([b.posts[1].preview, b.posts[1].requestId], [undefined, preview.requestId]);
    assert.equal(s.panel(), undefined, "one press, no second question");
    assert.equal(b.$("feedback").textContent, "Done");
    assert.doesNotMatch(s.functions.element.textContent, /Confirm or cancel/);
  },

  // Real frames: Manual withholds task/return and no capability means no row.
  async onlyAdvertisedActions() {
    const b = board(), s = shell(b);
    b.context.frame = newFrame({settingsActions: {projectId: "demo", capabilities: []}});
    b.context.deliver();
    s.trigger.click();
    assert.equal(s.find("Build"), undefined);
    assert.equal(s.find("Return"), undefined);
    s.functions.dismiss();
    s.input.type("/marshal return T2 please fix");
    s.input.key("Enter");
    await flush();
    assert.equal(b.posts.length, 0);
    assert.match(s.feedback.textContent, /unavailable/);
    // Without the controller nothing is offered at all.
    const c = board(), t = shell(c, {});
    t.trigger.click();
    assert.equal(t.find("Build"), undefined);
    t.find("Work mode").click();
    assert.equal(t.find("Auto"), undefined, "no setting callback, no mode change");
    // Auto: no Functions, ordinary chat still goes to the composer's send.
    c.context.frame = newFrame({top: {workMode: "auto", workers: 0}});
    t.functions.dismiss();
    c.context.deliver();
    assert.equal(t.trigger.hidden, true);
    t.input.type("hello");
    t.input.key("Enter");
    await flush();
    assert.deepEqual(t.chat, ["hello"]);
  },

  // Empty and stale snapshots: no frame or no settings stream does nothing.
  async emptyAndStale() {
    const b = board(), s = shell(b);
    s.adapter.update(null, s.state);
    b.context.frame = newFrame({settingsActions: undefined});
    b.context.deliver();
    s.trigger.click();
    assert.equal(s.find("Build"), undefined);
    assert.ok(s.find("Keys"));
    s.functions.dismiss();
  },

  // Project replacement drops the old preview's late outcome; disposal
  // removes the adapter, its listeners and ignores later frames.
  async replacementAndDisposal() {
    const b = board(), s = shell(b);
    s.input.type("/marshal build T2");
    s.input.key("Enter");
    await flush();
    const confirm = s.button("Confirm");
    b.context.frame = newFrame({settingsActions: {projectId: "other", capabilities: [...work]}});
    b.context.deliver();
    b.run("checkCommandPreview()");
    assert.equal(s.panel(), undefined);
    assert.equal(s.status.textContent, "");
    await confirm.click();
    await flush();
    assert.equal(b.posts.length, 1, "the old project's preview never submits");
    assert.equal(s.input.value, "/marshal build T2");

    s.trigger.click();
    assert.equal(s.dialog.open, true);
    s.adapter.dispose();
    assert.equal(s.dialog.open, false);
    assert.equal(s.host.isConnected, false);
    assert.equal((s.host.listeners.click || []).length, 0);
    assert.equal(s.adapter.functions, null);
    s.adapter.update(b.context.frame, s.state);
    assert.ok(s.composer.element.isConnected, "the composer belongs to the conversation adapter");
    // Mount again for a new thread: one host, fresh functions.
    const composer = b.run("createConsoleComposer()");
    s.slot.appendChild(composer.element);
    s.adapter.mount(s.slot, composer);
    s.adapter.mount(s.slot, composer);
    assert.equal(s.slot.querySelectorAll(".console-functions-host").length, 1);
  },

  // The adapter keeps Board links and secrets out of what it shows.
  async noPrivateText() {
    const src = page("console-functions-adapter.js");
    assert.doesNotMatch(src, /innerHTML|console\.log|setInterval|\?t=|localStorage/);
    assert.doesNotMatch(src, /fetch\(/, "the adapter uses the controller, not the network");
  },
};

// The same controller against a running Board: real frame, capabilities,
// signed tokens, preview confirmation and receipt. The address and token
// arrive on stdin and are never printed.
async function live({addr, token}) {
  const http = require("node:http");
  const call = (path, options = {}) => new Promise((resolve, reject) => {
    const req = http.request("http://" + addr + path, {method: options.method || "GET", headers: {
      ...options.headers, Origin: "http://" + addr, "Sec-Fetch-Site": "same-origin"}}, res => {
      let text = "";
      res.setEncoding("utf8");
      res.on("data", part => { text += part; });
      res.on("end", () => resolve({status: res.statusCode, ok: res.statusCode < 400, json: async () => JSON.parse(text)}));
    });
    req.on("error", reject);
    req.end(options.body);
  });
  const b = board();
  const headers = {Authorization: "Bearer " + token};
  const frame = async () => (await call("/api/board", {headers})).json();
  const posts = [];
  b.context.auth = () => ({...headers});
  b.context.boardFetch = (path, options) => {
    if (options.method === "POST") posts.push(JSON.parse(options.body));
    return call(path, options);
  };
  const s = shell(b);
  b.context.refresh = async () => {
    b.context.frame = await frame();
    b.run("checkCommandPreview()");
    b.context.deliver();
  };
  const until = async (ok, what) => {
    for (let i = 0; i < 500; i++) { if (ok()) return; await new Promise(r => setTimeout(r, 10)); }
    assert.fail(what);
  };
  await b.context.refresh();
  assert.equal(s.functions.modeButton.textContent, "Manual");
  s.trigger.click();
  s.find("Build").click();
  await until(() => b.$("feedback").textContent === "Build finished.", "build receipt");
  assert.equal(s.input.value, "");
  s.functions.modeButton.click();
  s.find("Auto").click();
  await until(() => s.functions.modeButton.textContent === "Auto", "the saved mode arrives in the next frame");
  assert.deepEqual(posts.map(p => [p.op, !!p.preview]),
    [["manual/build", true], ["manual/build", false], ["settings/set", true], ["settings/set", false]]);
}

(async () => {
  if (process.argv[2] === "--live") return live(JSON.parse(fs.readFileSync(0, "utf8")));
  for (const name of process.argv[2] ? [process.argv[2]] : Object.keys(cases)) await cases[name]();
})().catch(error => { console.error(error); process.exitCode = 1; });
