"use strict";
// Drives the Console attention adapter against the page's real controller
// (app.js slices: cardButtons, postBoardStatus, evGet, newWorkRequest,
// previewSetting, showSettingReceipt, settingReceipt, recoverSetting) with
// the production card. Only the network, the frame source and the DOM are
// stand-ins. With --live, the network and frames are a running Board's.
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
      this.className = ""; this.ownerDocument = document;
      if (id) elements.set(id, this);
    }
    set innerHTML(_) { assert.fail("HTML rendering"); }
    set textContent(text) { this.children.forEach(c => { c.parentNode = null; }); this.children = []; this.text = String(text); }
    get textContent() { return this.text + this.children.map(c => c.textContent).join(""); }
    get firstChild() { return this.children[0]; }
    get lastChild() { return this.children.at(-1); }
    get isConnected() { return this === root || !!this.parentNode?.isConnected; }
    get parentElement() { return this.parentNode; }
    get nextSibling() { return this.parentNode?.children[this.parentNode.children.indexOf(this) + 1]; }
    appendChild(child) { return this.insertBefore(child, null); }
    all(tag) { return this.querySelectorAll(tag.toLowerCase()); }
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
    replaceChildren(...nodes) {
      if (document.activeElement !== this && this.contains(document.activeElement)) document.activeElement = null;
      this.children.forEach(c => { c.parentNode = null; });
      this.children = [];
      this.append(...nodes);
    }
    contains(el) { return this === el || this.children.some(c => c.contains(el)); }
    closest(selector) {
      for (let n = this; n; n = n.parentNode) if (selector === "[id]" ? n.id : selector === "button" ? n.tag === "button" : n.hidden) return n;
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
      e.stopPropagation ||= function () {};
      const path = [];
      for (let n = this; n; n = e.bubbles ? n.parentNode : null) path.push(n);
      let result;
      for (const n of [...path].reverse()) for (const [fn, capture] of n.listeners[e.type] || []) if (capture) fn(e);
      for (const n of path) {
        const on = n["on" + e.type];
        if (on) { const r = on.call(n, e); if (n === this) result = r; }
        for (const [fn, capture] of n.listeners[e.type] || []) if (!capture) fn(e);
      }
      return e.type === "click" ? result : !!e.defaultPrevented;
    }
    key(key, extra = {}) { return this.dispatchEvent({type: "keydown", bubbles: true, key, ...extra}); }
    type(value) { this.value = value; this.dispatchEvent({type: "input", bubbles: true}); }
    click() { if (!this.disabled) return this.dispatchEvent({type: "click", bubbles: true}); }
    focus() {
      const old = document.activeElement;
      if (old && old !== this) old.dispatchEvent({type: "focusout", bubbles: true});
      document.activeElement = this; this.dispatchEvent({type: "focus"});
    }
  }
  document.createElement = tag => new Element(tag);
  document.getElementById = id => elements.get(id) || null;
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
      if (path.startsWith("/api/details")) { reads.push(path); return context.details(path); }
      if (path === "/api/board") return {ok: true, text: async () => { context.deliver(); return ""; }};
      assert.equal(path, "/api/act");
      const body = JSON.parse(options.body);
      posts.push(body);
      return context.reply(body);
    },
    reply: body => body.preview ? response(200, {status: "preview", confirmation: {digest: "d"}}) :
      response(200, {requestId: body.requestId, status: "applied", result: "Done"}),
    performance: {now: () => context.now}, now: 0,
    details: () => response(404, {}),
    refresh: async () => { context.deliver(); },
    render: () => {}, changed: () => true, asksOwner: () => false, renderPlanPreview: () => {},
    cap: v => v.charAt(0).toUpperCase() + v.slice(1),
    clearTimeout: () => {}, setTimeout: (fn, ms) => { if (ms === 4000) context.fade = fn; else context.poll = fn; },
  });
  for (const [start, end] of [
    ["  function el(", "  function pad("],
    ["  function cardButtons(", "  // decide sends"],
    ["  function cardBinding(", "  function sameCardBinding("],
    ["  function evGet(", "  function drawDiffLines("],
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
  // The page loads these as modules. Here they share one scope.
  const source = (page("console-engines.js") + page("console-diff.js") + page("console-attention.js")).replace(/^import .*$/gm, "").replace(/^export /gm, "") + "\n" +
    page("console-attention-adapter.js").replace(/^import .*$/gm, "").replace(/^export /gm, "");
  vm.runInContext(source + "\nthis.mountConsoleAttention = mountConsoleAttention;", context, {filename: "console-attention-adapter.js"});
  const run = code => vm.runInContext(code, context);
  return {context, $, root, document, posts, reads, receipts, run, response};
}

const flush = async () => { for (let i = 0; i < 8; i++) await new Promise(r => setImmediate(r)); };
const copy = value => JSON.parse(JSON.stringify(value));

// The shell's side, as its owner will write it.
function shell(b, frame, without = []) {
  const {context, $} = b;
  context.frame = frame;
  const hooks = {
    send: context.postBoardStatus, refresh: () => context.refresh(), compose: () => { context.composed = 1; return true; }, evGet: context.evGet, cardButtons: context.cardButtons,
    newWorkRequest: context.newWorkRequest, previewSetting: context.previewSetting, settingReceipt: context.settingReceipt,
    message: () => $("feedback").textContent, failure: () => $("command-failure").textContent,
    recovery: () => $("command-recovery").querySelector("p")?.textContent || "",
  };
  for (const name of without) delete hooks[name];
  const slot = $("console-attention-slot");
  const view = context.mountConsoleAttention(slot, hooks);
  context.deliver = () => { b.run("checkCommandPreview()"); view.update(context.frame); };
  context.deliver();
  context.now += 500; // past the card's arrival guard
  const card = () => slot.querySelector(".ca-card");
  const buttons = () => slot.all("BUTTON").map(x => x.textContent);
  const button = label => {
    const found = slot.all("BUTTON").find(x => x.textContent === label);
    assert.ok(found, "missing " + label + " in " + buttons());
    return found;
  };
  const panel = () => slot.querySelector(".command-confirm");
  return {view, slot, card, buttons, button, panel, text: () => slot.textContent,
    status: () => slot.querySelector(".ca-status").textContent, outcome: () => slot.querySelector(".ca-outcome")};
}

let minted = 0;
function mint(f, ...names) {
  minted++;
  f.act = {card: f.act?.card || "card-1", sayMax: 2000, tokens: Object.fromEntries(names.map(n => ["choice:" + n, n + "#" + minted]))};
  return f;
}
const base = (kind, extra) => ({v: 1, now: "2026-01-02T10:00:00Z", top: {}, nowLine: {}, inbox: {open: [], lines: []}, approvals: [], tasks: [],
  console: {mode: "auto", attention: {kind, remaining: 1}}, settingsActions: {projectId: "demo", capabilities: []}, ...extra});
const names = ["from-you.decide/allow", "from-you.decide/deny"];
const planFrame = () => mint(base("decision", {inbox: {open: ["", ""], lines: ["Approve plan?", "check the requirements"]}, decision: {
  title: "Approve plan?", kind: "plan", revision: "plan:1", summary: "Two tasks", actions: [], nodes: [], lines: [],
  plan: {id: "P", version: 1, digest: "digest-1", tasks: [{id: "T1", title: "Docs", checks: ["Check links"]}]},
  choices: [{id: "from-you.decide", value: "allow", label: "Approve"}, {id: "from-you.decide", value: "deny", label: "Not now"}]}}), ...names);
const approve = {op: "task/approve-task", target: {kind: "task", id: "T1"}, revision: 3, runId: "run-a", attemptId: "digest-a", approvalId: "ap-1", token: "approve-token"};
const approvalFrame = () => mint(base("approval", {
  approvals: [{id: "ap-1", taskId: "T1", awaiting: "owner", status: "requested", reason: "Needs the network"}],
  tasks: [{id: "T1", state: "building"}], settingsActions: {projectId: "demo", capabilities: [copy(approve)]}}));
const evidence = (diffId = "page-1") => ({run: "run-a", scope: "s", tasks: [{task: "T1", title: "Docs", checks: ["Check links"], result: "r1", diffId}]});
const pauseFrame = (kind, actions, ...tokens) => mint(base("pause", {paused: {kind, title: "Paused", cause: "Limit reached",
  binding: "final-binding", actions, tasks: []}}), ...tokens);

const cases = {
  async signals() {
    const b = board();
    const frame = mint(base("decision", {decision: {title: "2 imported memories to review", kind: "imported-memories",
      revision: "imported-memories", actions: [], nodes: [], lines: [], choices: [
        {id: "from-you.decide", value: "allow", label: "Review"}, {id: "from-you.decide", value: "deny", label: "Not now"}]}}), ...names);
    frame.console.mode = "manual";
    const hot = {rule: "thermal_package_temp", reason: "The machine is hot", reading: "CPU at 91 °C", suggestion: "Consider fewer workers until it cools"};
    const warn = warnings => { frame.conversation = {facts: {signals: {warnings}}}; };
    const s = shell(b, frame), line = () => s.slot.querySelector(".ca-warning").textContent;
    assert.equal(line(), "");
    warn([{rule: "", reason: "A note", reading: "", suggestion: ""}, hot]);
    b.context.deliver();
    assert.equal(line(), "The machine is hot · CPU at 91 °C · Consider fewer workers until it cools");
    warn([]);
    b.context.deliver();
    assert.equal(line(), "");
    s.button("Review").click();
    await flush();
    assert.equal(b.context.location.hash, "#console/memory/proposed");
    assert.equal(b.posts.length, 0);
  },
  // One choice, one request with the shown card's binding and token; the
  // card stays until the next frame replaces it.
  async decideOnce() {
    const b = board(), s = shell(b, planFrame());
    b.context.reply = () => {
      const next = mint(copy(b.context.frame), ...names); // spent: every token is new
      b.context.frame = next;
      return b.response(200, {status: "done", text: "Approved.", link: "http://127.0.0.1/private"});
    };
    assert.match(s.text(), /1 of 2/);
    const token = b.context.frame.act.tokens["choice:from-you.decide/allow"];
    s.button("Approve").click();
    assert.equal(s.button("Approve").getAttribute("data-state"), "sending");
    s.button("Approve").click();
    await flush();
    assert.deepEqual(b.posts, [{action: "decide", choice: "from-you.decide", value: "allow",
      card: "card-1", cardRevision: "plan:1", planDigest: "digest-1", token}]);
    assert.equal(s.status(), "Approved.");
    assert.doesNotMatch(s.text(), /private/);
    assert.ok(s.card());
    s.button("Not now").click();
    await flush();
    assert.equal(b.posts.length, 1);
    b.context.frame = base(null, {console: {mode: "auto"}});
    b.context.deliver();
    assert.equal(s.card(), undefined);
  },

  // The card about an ACP adapter: a click for the Board, a page that only the
  // owner's browser can open, and progress that asks nothing.
  async adapter() {
    const card = (summary, ...choices) => mint(base("decision", {decision: {title: "Codex adapter", kind: "adapter", revision: "adapter:codex:7",
      summary, nodes: [], lines: [], actions: [], choices}}), ...choices.map(c => c.id + "/" + c.value));
    const page = "https://marshal.blackhat.uz/docs/installation/#nodejs-for-the-acp-adapters";
    let b = board(), s = shell(b, card("Not downloaded.", {id: "adapter.fetch", value: "codex", label: "Try again"}, {id: "adapter.close", value: "codex", label: "close"}));
    b.context.reply = () => b.response(200, {status: "done", text: ""});
    s.button("Try again").click();
    await flush();
    assert.deepEqual(b.posts.map(p => [p.action, p.choice, p.value, p.cardRevision]), [["decide", "adapter.fetch", "codex", "adapter:codex:7"]]);

    b = board();
    s = shell(b, card("Node.js 22 or newer is needed.", {id: "adapter.node", value: page, label: "How to get Node.js"}));
    const opened = [];
    s.slot.ownerDocument.defaultView = {open: (...args) => { opened.push(args); }};
    s.button("How to get Node.js").click();
    assert.deepEqual(opened, [[page, "_blank", "noopener"]], "within the click, or the browser blocks it");
    await flush();
    assert.equal(b.posts.length, 0);

    b = board();
    s = shell(b, card("Installing @agentclientprotocol/codex-acp 2.17.0."));
    assert.match(s.text(), /Installing @agentclientprotocol\/codex-acp 2\.17\.0/);
  },

  // The server's second step opens in the card and carries the note.
  async confirmStep() {
    const f = mint(base("decision", {decision: {title: "Request", kind: "inbox", revision: "in:1", summary: "Read a file",
      nodes: [], lines: [], actions: [], choices: [{id: "inbox.return", label: "Return"}]}}), "inbox.return/", "card/dismiss/");
    const b = board(), s = shell(b, f);
    b.context.reply = body => {
      b.context.frame = mint(copy(b.context.frame), "inbox.return/", "card/dismiss/");
      return b.response(200, body.confirmed ? {status: "done", text: "Returned."} :
        body.choice === "card/dismiss" ? {status: "done", text: ""} :
        {status: "done", confirm: {label: "Send back", prompt: "Reason", text: true}});
    };
    s.button("Return").click();
    await flush();
    s.button("Cancel").click();
    await flush();
    assert.equal(b.posts.at(-1).choice, "card/dismiss");
    s.button("Return").click();
    await flush();
    const note = s.slot.all("TEXTAREA")[0];
    note.value = "Too broad";
    s.button("Send back").click();
    await flush();
    const last = b.posts.at(-1);
    assert.equal(last.confirmed, true);
    assert.equal(last.text, "Too broad");
    assert.equal(s.status(), "Returned.");
    assert.equal(new Set(b.posts.map(p => p.token)).size, b.posts.length, "every request spends a fresh token");
  },

  // Conflict: the same card may be tried again with its new token, a changed
  // card may not, and a frame that moved on refuses before sending.
  async conflicts() {
    const b = board(), s = shell(b, planFrame());
    b.context.reply = () => {
      b.context.frame = mint(copy(b.context.frame), ...names);
      return b.response(409, {status: "refused", text: "This action was already sent or the page is out of date; look again."});
    };
    s.button("Approve").click();
    await flush();
    assert.match(s.status(), /look again/);
    b.context.reply = () => {
      b.context.frame = mint(copy(b.context.frame), ...names);
      b.context.frame.decision.revision = "plan:2";
      return b.response(409, {status: "stale", text: "The plan changed."});
    };
    s.button("Approve").click();
    await flush();
    assert.equal(b.posts.length, 2);
    b.context.now += 500;
    assert.notEqual(b.posts[1].token, b.posts[0].token);
    assert.equal(s.status(), "", "the new revision is a new card");
    s.button("Not now").click();
    await flush();
    assert.equal(b.posts[2].cardRevision, "plan:2");
  },

  // A lost connection leaves the outcome open and sends nothing again.
  async lostConnection() {
    const b = board(), s = shell(b, planFrame());
    b.context.reply = () => { throw new Error("offline"); };
    s.button("Approve").click();
    await flush();
    assert.match(s.status(), /Nobody knows yet whether this was done/);
    s.button("Approve").click();
    s.view.update(null);
    assert.equal(s.card(), undefined);
    b.context.deliver();
    await flush();
    assert.equal(b.posts.length, 1);
    assert.ok(s.button("Approve"), "the Board's next frame offers the open decision again");
  },

  // A reconnect while the first reply is open redraws the card; a second
  // choice waits for that reply.
  async reconnectWhileSending() {
    const b = board(), s = shell(b, planFrame());
    let answer;
    b.context.reply = () => new Promise(resolve => { answer = resolve; });
    s.button("Approve").click();
    await flush();
    s.view.update(null);
    b.context.deliver();
    b.context.now += 500;
    s.button("Not now").click();
    await flush();
    assert.equal(b.posts.length, 1);
    assert.match(s.status(), /previous action/);
    answer(b.response(200, {status: "done"}));
    await flush();
    b.context.frame = mint(copy(b.context.frame), ...names);
    b.context.deliver();
    b.context.reply = () => b.response(200, {status: "done"});
    s.button("Not now").click();
    await flush();
    assert.equal(b.posts.length, 2, "and is possible again after it");
  },

  // The server refused the confirmation itself: its reason is shown.
  async expiredConfirmation() {
    const b = board(), s = shell(b, approvalFrame());
    await flush();
    b.context.reply = body => body.preview ? b.response(200, {status: "preview"}) :
      b.response(409, {text: "The confirmation expired or the change differs from its preview."});
    s.button("Approve").click();
    await flush();
    b.context.deliver();
    await flush();
    assert.match(s.status(), /confirmation expired/);
    assert.equal(b.posts.length, 2);
    assert.equal(b.context.$("command-recovery").textContent, "", "what was refused is not open any more");
  },

  // An approval names its task and attempt: its evidence and diff are read
  // from the same run, and approving runs the full command flow.
  async approvalWithDiff() {
    const b = board();
    b.context.details = path => path.startsWith("/api/details/page") ?
      b.response(200, {text: "diff --git a/a b/a\n@@ -1 +1 @@\n-before\n+after"}) : b.response(200, evidence());
    const s = shell(b, approvalFrame());
    await flush();
    b.context.now += 500;
    assert.deepEqual(b.reads, ["/api/details?run=run-a"]);
    assert.match(s.text(), /Check links/);
    s.button("Open diff").click();
    await flush();
    assert.equal(b.reads[1], "/api/details/page?id=page-1");
    assert.match(s.slot.all("PRE")[0].textContent, /after/);
    b.context.deliver();
    await flush();
    assert.equal(b.reads.length, 2, "repeated frames read nothing");
    b.context.reply = body => body.preview ? b.response(200, {status: "preview", confirmation: {digest: "d"}}) :
      b.response(200, {requestId: body.requestId, status: "queued"});
    const trigger = s.button("Approve");
    trigger.click();
    await flush();
    assert.equal(b.posts[0].preview, true);
    assert.equal(b.posts[0].payload.approvalId, "ap-1");
    const id = b.posts[1].requestId;
    assert.equal(s.panel(), undefined);
    assert.equal(b.document.activeElement, trigger);
    assert.equal(trigger.getAttribute("data-state"), "sending", "a queued receipt is not an outcome");
    b.receipts.set(id, {requestId: id, status: "applied", result: "Task approved."});
    await b.context.poll();
    await flush();
    assert.equal(s.status(), "Task approved.");
    assert.equal(b.posts.length, 2);
  },

  // Evidence of another run, a failed read or a missing binding shows none.
  async evidenceIsNeverGuessed() {
    for (const reply of [b => b.response(409, {}), b => b.response(200, {...evidence(), run: "run-b"})]) {
      const b = board();
      b.context.details = () => reply(b);
      const s = shell(b, approvalFrame());
      await flush();
      assert.deepEqual(s.buttons(), ["2 wait for you", "Approve"]);
      b.context.deliver();
      await flush();
      assert.equal(b.reads.length, 1);
    }
    const b = board();
    const f = mint(base("owner", {nowLine: {fromYou: "Review T1"}, tasks: [{id: "T1", state: "review"}],
      settingsActions: {projectId: "demo", capabilities: [{...copy(approve), op: "task/accept", approvalId: undefined}]}}));
    const s = shell(b, f);
    await flush();
    assert.equal(b.reads.length, 0);
    assert.deepEqual(s.buttons(), ["2 wait for you"]);
    assert.match(s.text(), /Review T1/);
    // A late read for a replaced approval is dropped.
    const c = board();
    let answer;
    c.context.details = () => new Promise(resolve => { answer = resolve; });
    const t = shell(c, approvalFrame());
    c.context.frame = planFrame();
    c.context.deliver();
    answer(c.response(200, evidence()));
    await flush();
    assert.doesNotMatch(t.text(), /Open diff/);
  },

  // A capability or a card that changes while the action is prepared sends nothing.
  async previewWithdrawn() {
    const open = async () => {
      const b = board(), s = shell(b, approvalFrame());
      await flush();
      let answer;
      b.context.reply = () => new Promise(resolve => { answer = resolve; });
      s.button("Approve").click();
      await flush();
      return {b, s, go: async () => { answer(b.response(200, {status: "preview"})); await flush(); }};
    };
    let {b, s, go} = await open();
    b.context.frame = approvalFrame();
    b.context.frame.settingsActions.capabilities = [];
    b.context.deliver();
    await go();
    assert.equal(s.panel(), undefined);
    assert.equal(b.posts.length, 1);

    ({b, s, go} = await open());
    const plan = planFrame();
    plan.settingsActions = approvalFrame().settingsActions; // still offered, no longer shown
    b.context.frame = plan;
    const elsewhere = b.$("elsewhere");
    elsewhere.focus();
    b.context.deliver();
    await go();
    assert.equal(b.document.activeElement, elsewhere, "a replaced card does not take the focus");
    assert.equal(s.panel(), undefined, "a prepared answer does not outlive its card");
    assert.equal(b.posts.length, 1);
    assert.ok(s.button("Approve"));
  },

  // The reply to a confirmed command is lost: the card says so and points to
  // the controller's recovery, which finishes the same request.
  async lostReply() {
    const b = board(), s = shell(b, approvalFrame());
    await flush();
    b.context.reply = body => {
      if (body.preview) return b.response(200, {status: "preview"});
      throw new Error("offline");
    };
    s.button("Approve").click();
    await flush();
    b.context.deliver();
    assert.match(s.outcome().textContent, /offline/);
    assert.equal(s.outcome().querySelector("a"), undefined, "no way out to the old pages");
    assert.equal(b.posts.length, 2);
    b.context.reply = body => {
      if (body.preview) return b.response(200, {status: "preview"});
      const receipt = {requestId: body.requestId, status: "applied", result: "Task approved."};
      b.receipts.set(body.requestId, receipt);
      return b.response(200, receipt);
    };
    const recovery = b.$("command-recovery");
    recovery.querySelector("button").click();
    await flush();
    await recovery.querySelectorAll("button").find(x => x.textContent === "Confirm").click();
    await flush();
    assert.equal(b.posts.at(-1).requestId, b.posts[1].requestId);
    assert.equal(s.status(), "Task approved.");
    assert.equal(s.outcome().textContent, "");
  },

  // Paused: each button is bound to the card, and one press answers.
  async pauseActions() {
    let b = board(), s = shell(b, pauseFrame("final_check", [{key: "y", label: "continue"}], "pause/continue/"));
    b.context.reply = () => b.response(200, {status: "done", text: "Continuing."});
    s.button("Continue").click();
    await flush();
    assert.equal(b.posts[0].choice, "pause/continue");
    assert.equal(b.posts[0].cardRevision, "final-binding");
    assert.equal(b.posts[0].confirmed, undefined);

    const keep = pauseFrame("final_check", [{key: "b", label: "Keep branch and close run"}], "pause/keep/");
    b = board();
    s = shell(b, keep);
    b.context.reply = () => b.response(200, {status: "done", text: "Closed without delivery."});
    s.button("Keep branch and close run").click();
    await flush();
    assert.equal(b.posts[0].choice, "pause/keep");
    assert.equal(b.posts[0].cardRevision, keep.act.card);

    for (const [label, choice] of [["Approve amended plan and resume", "continue"], ["Tell the Marshal what to change", "change"], ["Full reason", "details"]]) {
      b = board();
      s = shell(b, pauseFrame("rework", [{key: "y", label: "Approve amended plan and resume"},
        {key: "t", label: "Tell the Marshal what to change"}, {key: "k", label: "Drop task"},
        {key: "d", label: "Full reason"}, {key: "x", label: "Stop"}],
        "pause/continue/", "pause/change/", "pause/drop-task/", "pause/details/", "pause/stop/"));
      b.context.reply = () => b.response(200, {status: "done", text: "Missing examples."});
      s.button("Drop task");
      s.button("Stop");
      s.button(label).click();
      await flush();
      assert.deepEqual(b.posts.map(p => [p.choice, p.cardRevision]), [["pause/" + choice, "card-1"]]);
      assert.equal(b.context.composed || 0, choice === "change" ? 1 : 0);
    }
    b = board();
    s = shell(b, pauseFrame("final_check", [{key: "1", label: "Check with Claude"}], "pause/check-1/"));
    b.context.reply = () => b.response(200, {status: "done"});
    s.button("Check with Claude").click();
    await flush();
    assert.equal(b.posts[0].choice, "pause/check-1");

    // A refused final check has two ways out: its own choice and the run's Stop,
    // which is previewed and carries the revision that was shown.
    const stopRun = {op: "run/stop", target: {kind: "run", id: "session"}, revision: 4, runId: "session", attemptId: "board-work-control", token: "stop-token"};
    const refusedCheck = () => {
      const f = pauseFrame("final_check", [{key: "y", label: "deliver anyway"}, {key: "x", label: "stop"}], "pause/continue/");
      f.settingsActions.capabilities = [copy(stopRun)];
      return f;
    };
    b = board();
    s = shell(b, refusedCheck());
    assert.equal(s.buttons().filter(x => x === "Stop").length, 1);
    b.context.reply = body => b.response(200, body.preview ? {status: "preview"} : {requestId: body.requestId, status: "applied", result: "Stopped."});
    s.button("Stop").click();
    await flush();
    assert.deepEqual([b.posts[0].op, b.posts[0].preview, b.posts[0].revision], ["run/stop", true, 4], "nothing stops without a preview");
    assert.deepEqual([b.posts.length, b.posts[1].op, b.posts[1].revision, b.posts[1].runId], [2, "run/stop", 4, "session"]);

    // Without the Board's Stop there is no such button. With it every pause has one.
    const without = refusedCheck();
    without.settingsActions.capabilities = [];
    assert.ok(!shell(board(), without).buttons().includes("Stop"));
    const lane = refusedCheck();
    lane.paused.kind = "lane_admission";
    assert.ok(shell(board(), lane).buttons().includes("Stop"));

    // The words that add the fix of a refused check have a button, when the chat takes them.
    const fixable = chat => {
      const f = refusedCheck();
      f.currentRunId = "session";
      f.paused.will = "In chat, say “Fix the points” to add a Final check fix task. Press y to check the same result again.";
      if (chat) f.settingsActions.capabilities.push({op: "run/chat.send", target: {kind: "run", id: "session"}, revision: 0, runId: "session", attemptId: "chat-1", token: "chat-token"});
      return f;
    };
    b = board();
    s = shell(b, fixable(true));
    assert.doesNotMatch(s.card().textContent, /In chat, say|Press y/);
    b.context.reply = body => b.response(200, body.preview ? {status: "preview"} : {requestId: body.requestId, status: "applied", result: "Added."});
    s.button("Add a fix task").click();
    await flush();
    assert.deepEqual([b.posts[0].op, b.posts[0].payload.text], ["run/chat.send", "Fix the points"]);
    s = shell(board(), fixable(false));
    assert.ok(!s.buttons().includes("Add a fix task"));
    assert.match(s.card().textContent, /In chat, say “Fix the points”/);

    // A pause that needs the owner's words leads to the message box.
    b = board();
    s = shell(b, pauseFrame("new_plan", [{key: "y", label: "continue"}], "pause/continue/"));
    b.context.reply = () => b.response(200, {status: "done", text: "Continuing."});
    s.button("Continue").click();
    await flush();
    assert.equal(b.context.composed, 1);
    assert.match(s.card().textContent, /Write what to change in the message box/);

    b = board();
    s = shell(b, pauseFrame("safety", [{key: "x", label: "stop"}], "pause/stop/"));
    b.context.reply = () => b.response(200, {status: "done", text: "Stopped."});
    s.button("Stop").click();
    await flush();
    assert.equal(b.posts[0].choice, "pause/stop");
    assert.equal(b.posts[0].cardRevision, "card-1");
    assert.equal(b.posts[0].confirmed, true);

    b = board();
    s = shell(b, pauseFrame("lane_admission", [{key: "k", label: "drop the task"}], "pause/drop-task/"));
    s.button("Drop the task").click();
    await flush();
    assert.deepEqual([b.posts.length, b.posts[0].choice, b.posts[0].confirmed], [1, "pause/drop-task", true]);
  },

  async inboxAndLinks() {
    let b = board(), s = shell(b, mint(base("inbox", {inbox: {open: ["req-1"], lines: ["Read a file"]}}), "card/open/req-1"));
    b.context.reply = () => b.response(200, {status: "done"});
    s.button("Inspect request").click();
    await flush();
    assert.equal(b.posts[0].choice, "card/open");
    assert.equal(b.posts[0].value, "req-1");

    b = board();
    const f = mint(base("decision", {review: {readOnly: false}, decision: {title: "Architecture", kind: "architecture", revision: "a:1",
      summary: "Review it", nodes: [], lines: [], actions: [], choices: [{id: "architecture.open", label: "Open the review"}]}}), "architecture.open/");
    s = shell(b, f);
    s.button("Open the review").click();
    await flush();
    assert.equal(b.context.location.hash, "#console/architecture");
    assert.equal(b.posts.length, 0, "an open review needs no second handoff");
  },

  // Empty frames, missing hooks and the Manual host guard without its facts.
  async emptyAndMissing() {
    const b = board(), s = shell(b, base(null, {console: {mode: "manual", status: {thermalGuard: true}}}));
    assert.equal(s.text(), "");
    s.view.update(null);
    s.view.update(undefined);
    assert.equal(s.text(), "");
    const c = board(), t = shell(c, approvalFrame(), ["newWorkRequest"]);
    await flush();
    assert.deepEqual(t.buttons(), ["2 wait for you"], "no command flow, no command");
    assert.match(t.text(), /Needs the network/);
  },

  async disposal() {
    for (const early of [false, true]) {
      const b = board(), s = shell(b, approvalFrame());
      await flush();
      let answer;
      b.context.reply = () => new Promise(resolve => { answer = resolve; });
      s.button("Approve").click();
      if (!early) await flush();
      const host = s.slot.children[0];
      s.view.dispose();
      s.view.dispose();
      await flush();
      answer?.(b.response(200, {status: "preview"}));
      await flush();
      b.context.deliver();
      assert.equal(b.root.querySelectorAll(".command-confirm").length, 0);
      assert.equal(s.slot.children.length, 0);
      assert.equal(host.listeners.click.length, 0);
      assert.equal(b.posts.filter(p => !p.preview).length, 0);
      const again = shell(b, planFrame());
      assert.equal(again.slot.querySelectorAll(".ca-card").length, 1);
    }
  },

  async source() {
    const src = page("console-attention-adapter.js");
    assert.doesNotMatch(src, /innerHTML|console\.log|setInterval|setTimeout|\?t=|localStorage|fetch\(/);
  },
};

// The same page code against a running Board: real frames, one-use tokens,
// signed diff pages, preview confirmation and journal receipt. The address
// and token arrive on stdin and are never printed.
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
  b.context.auth = () => ({...headers});
  b.context.boardFetch = call;
  const s = shell(b, await frame());
  b.context.refresh = async () => { b.context.frame = await frame(); b.context.deliver(); };
  const until = async (ok, what) => {
    for (let i = 0; i < 500; i++) { if (ok()) return; await new Promise(r => setTimeout(r, 10)); }
    assert.fail(what + ": " + s.text());
  };
  assert.match(s.text(), /Approve plan\?/);
  b.context.frame.act.tokens["choice:from-you.decide/allow"] = "spent";
  s.button("Approve").click();
  await until(() => /out of date/.test(s.status()), "a spent token is refused and the card stays");
  s.button("Approve").click();
  await until(() => /The worker of T1 asks for your approval/.test(s.text()), "the approval follows the plan");
  await until(() => s.buttons().includes("Open diff"), "evidence of the approval's task");
  b.context.now += 500;
  s.button("Open diff").click();
  await until(() => s.slot.all("PRE")[0]?.textContent, "diff page");
  assert.match(s.slot.all("PRE")[0].textContent, /one/);
  s.button("Approve").click();
  await until(() => !s.card(), "the approved item leaves with the next frame");
}

(async () => {
  if (process.argv[2] === "--live") return live(JSON.parse(fs.readFileSync(0, "utf8")));
  for (const name of process.argv[2] ? [process.argv[2]] : Object.keys(cases)) await cases[name]();
})().catch(error => { console.error(error.stack || error); process.exitCode = 1; });
