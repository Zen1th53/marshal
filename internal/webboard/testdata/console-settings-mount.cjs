"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const vm = require("node:vm");
const read = path => fs.readFileSync(path, "utf8");
const plain = value => JSON.parse(JSON.stringify(value));
const pending = "marshal-board-setting-request";

// Share the Advanced shell fixture. Run the component and its adapter in the
// controller's realm, with its real frames, requests and saved requests.
const fixture = read("testdata/console-architecture-mount.cjs");
const {page, html, settle} = vm.runInNewContext(fixture.slice(0, fixture.indexOf('test("'))
  .replace('read("page/app.js")', 'read("page/app.js").replaceAll(\'import("/console-settings\', \'loadSettings("/console-settings\')')
  + "\n({page, html, settle})", {require, EventTarget, Event, performance, setImmediate});

function board(hash) {
  const p = page(hash);
  const {env, get, frame, reply} = p;
  const slot = get("console-settings"), shell = get("console-shell");
  shell.insertBefore(slot, get("console-chat"));
  shell.append(get("console-feedback"));
  // The component also looks its parts up by class and by focus key.
  vm.runInContext(`{
    const {querySelector, querySelectorAll} = Node.prototype;
    Node.prototype.querySelectorAll = function (selector) {
      const all = querySelectorAll.call(this, "*");
      return selector === "[data-focus]" ? all.filter(n => n.dataset?.focus) : selector.startsWith(".") ?
        all.filter(n => n.className === selector.slice(1)) : querySelectorAll.call(this, selector);
    };
    Node.prototype.querySelector = function (selector) {
      return selector.startsWith(".") ? this.querySelectorAll(selector)[0] || null : querySelector.call(this, selector);
    };
  }`, env);
  env.loadSettings = async path => {
    p.imports.push(path);
    const component = (read("page/console-engines.js") + read("page/console-settings.js").replace(/^import .*$/m, "")).replace(/^export /gm, "");
    const adapter = read("page" + path).replace(/^import .*$/m, "").replace(/^export /gm, "");
    return vm.runInContext("(() => {" + component + "\n" + adapter + "\nreturn {mountConsoleSettingsAdapter};})()", env);
  };
  const target = id => ({kind: "setting", id});
  const review = {op: "settings/set", target: target("review-provider"), revision: 2, token: "initial", values: ["any", "claude", "codex"]};
  const limit = {op: "settings/set", target: target("rework-limit"), revision: 2, token: "limit"};
  frame.settingsActions.capabilities = [review, limit];
  frame.settings = {revision: 2, rows: [
    {key: "work-mode", value: "auto", applies: "between goals", lockedReason: "work mode is locked"},
    {key: "review-provider", value: "codex"},
    {key: "rework-limit", value: "2"}
  ]};
  const fetch = env.fetch;
  p.receipts = [];
  env.fetch = async (path, options) => {
    if (path.startsWith("/api/act/receipts/")) {
      p.receipts.push(path.split("/").at(-1));
      if (p.offline) throw new TypeError("Failed to fetch");
      return p.receipt ? reply(p.receipt) : reply({}, 404);
    }
    const result = await fetch(path, options);
    if (path === "/api/act") {
      assert.equal(options.method, "POST");
      const {preview} = p.posts.at(-1);
      if (preview) review.token = limit.token = "renewed";
      else if (p.offline) throw new TypeError("Failed to fetch");
      else if (p.answer) return p.answer;
      else if (p.refuse) return reply({text: "Settings changed elsewhere."}, 409);
      else return reply({requestId: p.posts.at(-1).requestId, status: "applied", result: "Saved."});
    }
    return result;
  };
  const find = key => slot.querySelectorAll("[data-focus]").find(n => n.dataset.focus === key);
  return Object.assign(p, {slot, find,
    status: () => slot.querySelector('[role="status"]').textContent,
    async press(key) {
      const node = find(key);
      node.focus();
      node.click();
      for (let i = 0; i < 20; i++) await settle();
    }});
}

async function open(p) {
  p.show();
  await settle();
  p.view("Settings");
  assert.equal(p.slot.hidden, false);
  assert.equal(p.slot.querySelector("h1").textContent, "Settings");
  assert.ok(p.get("console-chat").hidden && p.get("console-composer").hidden);
}

test("Advanced only, classic Settings kept, locked work mode, no unsourced switch", async () => {
  assert.equal(html.split('href="/console-settings.css"').length, 2);
  assert.match(html, /id="console-shell"[^]*id="console-settings" hidden><\/div>[^]*id="console-chat"/);
  const p = board("#settings");
  p.preference.advanced = false;
  p.show();
  assert.equal(p.get("s-settings").hidden, false);
  p.go("#console");
  await settle();
  assert.equal(p.imports.length, 0);
  p.preference.advanced = true;
  await open(p);
  assert.equal(p.env.location.hash, "#console");
  assert.equal(p.slot.querySelectorAll("a").length, 1, "no way leads to a page with the old look");
  assert.match(p.slot.querySelectorAll("a")[0].href, /^https:.*\/docs\/$/);
  await p.press("row-work-mode");
  assert.match(p.slot.textContent, /Locked · Work mode changes between goals\. Finish or close the current goal first\./);
  assert.doesNotMatch(p.slot.textContent, /Claude sign-in|initial|token/);
  assert.equal(p.posts.length + p.reads.length, 0);
  p.find("row-work-mode").focus();
  p.view("Chat");
  assert.equal(p.doc.activeElement, p.env.button(p.nav, "Chat"));
  assert.ok(p.slot.hidden && !p.slot.children.length && !p.get("console-chat").hidden);
  p.view("Settings");
  p.go("#settings");
  assert.equal(p.get("s-settings").hidden, false);
  assert.ok(p.slot.hidden && !p.slot.children.length);
  assert.equal(p.imports.filter(x => x === "/console-settings-adapter.js").length, 1);
  p.go("#console/settings");
  await settle();
  assert.ok(!p.slot.hidden && p.get("s-home").hidden, "the address of a section opens it in the Console");
});

test("a choice saves with renewed authority, in a hidden tab too, and shows its receipt", async () => {
  const p = board();
  await open(p);
  p.doc.hidden = true;
  await p.press("review-provider:option-1");
  assert.equal(p.posts.length, 2);
  const [preview, edit] = plain(p.posts);
  assert.ok(preview.preview && preview.token === "initial");
  assert.ok(!edit.preview && edit.token === "renewed" && edit.requestId === preview.requestId);
  assert.deepEqual(edit.confirmation, {nonce: "confirmed"});
  assert.deepEqual(edit.payload, {key: "review-provider", value: "claude"});
  assert.equal(p.status(), "Saved.");
  assert.equal(p.storage.has(pending), false);
});

test("a refusal is shown in the pane and leaves nothing to recover", async () => {
  const p = board();
  p.refuse = true;
  await open(p);
  await p.press("review-provider:option-1");
  assert.equal(p.status(), "Settings changed elsewhere.");
  assert.equal(p.find("review-provider:option-2").attrs["aria-checked"], "true");
  assert.equal(p.storage.has(pending), false);
});

test("a change left unanswered by an earlier visit is settled before another", async () => {
  const p = board();
  await open(p);
  p.offline = true;
  await p.press("review-provider:option-1");
  assert.match(p.status(), /outcome of this change is unknown/);
  const first = p.posts.at(-1).requestId;
  assert.equal(JSON.parse(p.storage.get(pending)).requestId, first);
  p.view("Chat");
  p.view("Settings");
  await p.press("review-provider:option-1");
  assert.match(p.status(), /outcome of this change is unknown/);
  assert.equal(p.posts.length, 2, "nothing new is sent while the outcome is unknown");
  p.offline = false;
  p.receipt = {requestId: first, status: "applied", result: "Saved."};
  p.receipts.length = 0;
  await p.press("review-provider:option-1");
  assert.deepEqual(plain(p.receipts), [first]);
  assert.match(p.status(), /^Previous change: Saved\./);
  assert.equal(p.posts.length, 2);
  assert.equal(p.storage.has(pending), false);
  await p.press("review-provider:option-1");
  assert.equal(p.posts.length, 4);
  assert.equal(p.status(), "Saved.");
});

test("an unresolved action of another view blocks a change instead of being replaced", async () => {
  const p = board();
  await open(p);
  const other = JSON.stringify({requestId: "other", op: "task/return", target: {kind: "task", id: "T1"}});
  p.storage.set(pending, other);
  p.storage.set(pending + "-submitted", "other");
  await p.press("review-provider:option-1");
  assert.match(p.status(), /An earlier change has no answer yet/);
  assert.equal(p.posts.length, 0);
  assert.equal(p.storage.get(pending), other);
});

test("leaving during a change draws nothing later and keeps the change to look up", async () => {
  const p = board();
  await open(p);
  let release;
  p.answer = new Promise(resolve => { release = resolve; });
  await p.press("review-provider:option-1");
  assert.match(p.status(), /Checking change/);
  p.view("Chat");
  release(p.reply({requestId: p.posts.at(-1).requestId, status: "queued"}));
  await settle();
  assert.equal(p.slot.children.length, 0);
  assert.ok(p.storage.has(pending));
});

test("a lost connection keeps the pane and its draft", async () => {
  const p = board();
  await open(p);
  await p.press("row-rework-limit");
  const field = p.find("rework-limit:value");
  field.value = "4";
  field.oninput();
  p.env.disconnected("Offline");
  assert.ok(!p.slot.hidden && p.get("console-chat").hidden && p.nav.hidden);
  p.show();
  assert.equal(p.find("rework-limit:value"), field);
  assert.equal(field.value, "4");
  assert.ok(p.get("console-chat").hidden && !p.nav.hidden);
  assert.equal(p.env.button(p.nav, "Settings").attrs["aria-current"], "page");
});

test("lost authority, another project, Advanced off and teardown close the pane", async () => {
  for (const change of [
    p => { delete p.frame.act; p.show(); },
    p => { p.frame.settingsActions.projectId = "other"; p.show(); },
    p => { p.preference.advanced = false; p.show(); },
    p => p.view("Architecture"),
    p => p.env.loseSession(),
    p => p.env.window.dispatchEvent(new Event("pagehide"))
  ]) {
    const p = board();
    await open(p);
    const option = p.find("review-provider:option-1");
    change(p);
    assert.ok(p.slot.hidden && !p.slot.children.length);
    option.click();
    await settle();
    assert.equal(p.posts.length, 0);
  }
});

test("read-only Boards show values only, and a missing module leaves the other views", async () => {
  const p = board();
  delete p.frame.act;
  p.frame.settingsActions.capabilities = [];
  await open(p);
  assert.match(p.slot.textContent, /Read only here\. The values can be seen, not changed\./);
  assert.equal(p.find("review-provider:option-0"), undefined);
  const q = board();
  q.env.loadSettings = async () => { throw new Error("missing module"); };
  q.show();
  await settle();
  assert.deepEqual(Array.from(q.nav.querySelectorAll("button"), n => n.textContent), ["Chat", "Architecture"]);
  assert.ok(q.slot.hidden && !q.get("console-chat").hidden);
});
