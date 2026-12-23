"use strict";
// argv: the settings of a live server's frame, and where to leave the edits
// the page confirmed for the Go test to send to that server.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const vm = require("node:vm");
const read = path => fs.readFileSync(path, "utf8");
const [input, output] = process.argv.slice(2);
const edits = [];
const plain = value => JSON.parse(JSON.stringify(value));

const fixture = read("testdata/console-architecture-mount.cjs");
const {page, html, settle} = vm.runInNewContext(fixture.slice(0, fixture.indexOf('test("')) +
  "\n({page, html, settle})", {require, EventTarget, Event, performance, setImmediate});

function board() {
  const p = page();
  const {env, get, frame, reply} = p;
  const shell = get("console-shell"), toggle = get("console-advanced");
  shell.append(get("console-feedback"), toggle);
  frame.settingsActions = JSON.parse(read(input));
  const settings = frame.settingsActions, display = settings.console;
  const action = settings.capabilities.find(c => c.target.id === "console-display");
  const fetch = env.fetch;
  env.fetch = async (path, options) => {
    if (path.startsWith("/api/act/receipts/")) return reply({}, 404);
    if (path === "/api/board" && p.unavailable) return reply({}, 503);
    const result = await fetch(path, options);
    if (path === "/api/act") {
      const body = p.posts.at(-1);
      if (body.preview && p.pending) return p.pending;
      if (!body.preview && p.refuse) return reply({text: "Refresh before editing again."}, 409);
    }
    return result;
  };
  const views = () => Array.from(p.nav.querySelectorAll("button"), n => n.textContent);
  const confirm = () => env.button(shell, "Confirm");
  function visible(id) {
    assert.ok(get("console-feedback").contains(get(id)));
    for (let n = get(id); n; n = n.parentNode) assert.ok(!n.hidden, id);
    return get(id).textContent;
  }
  return Object.assign(p, {toggle, settings, display, action, views, confirm, visible,
    checked: () => toggle.getAttribute("aria-checked"),
    async press() { toggle.click(); await settle(); }});
}

test("off by default, on and off by confirmation, shown only as the Board reports it", async () => {
  assert.match(html, /<div class="console-status-row">[^]*id="console-advanced" role="switch" aria-checked="false" hidden>Advanced<\/button>\s*<button [^>]*id="console-look"[^]*id="console-open-runs"[^]*<div id="console-menu"/);
  const p = board();
  p.show();
  await settle();
  assert.equal(p.toggle.hidden, false);
  assert.equal(p.checked(), "false");
  assert.equal(p.views().length + p.posts.length + p.imports.length, 0);
  for (const on of [true, false]) {
    const before = plain(p.display), sent = p.posts.length;
    await p.press();
    assert.match(p.toggle.parentNode.textContent, on ? /Turn Advanced on in the Console\?/ : /Turn Advanced off in the Console\?/);
    assert.equal(p.doc.activeElement, p.confirm());
    p.action.token = "renewed";
    await p.confirm().click();
    await settle();
    const [preview, edit] = p.posts.slice(sent).map(plain);
    assert.equal(p.posts.length, sent + 2);
    assert.ok(preview.preview && !edit.preview && edit.token === "renewed");
    assert.deepEqual([edit.op, edit.target.id, edit.requestId], ["settings/set", "console-display", preview.requestId]);
    assert.deepEqual(JSON.parse(edit.payload.value),
      {revision: before.revision, preference: {...before.preference, advanced: on}});
    assert.match(p.visible("feedback"), /Done\./);
    assert.equal(p.doc.activeElement, p.toggle);
    assert.equal(p.confirm(), undefined);
    assert.equal(p.checked(), String(!on), "the switch waits for the Board");
    edits.push(edit);
    p.display.preference.advanced = on;
    p.display.revision++;
    p.show();
    await settle();
    assert.equal(p.checked(), String(on));
    assert.deepEqual(p.views().slice(0, 2), on ? ["Chat", "Architecture"] : []);
  }
  fs.writeFileSync(output, JSON.stringify(edits.map(({token, action, ...command}) => command)));
});

test("a refusal and a failed refresh stay visible and change nothing", async () => {
  const p = board();
  p.refuse = true;
  p.show();
  await p.press();
  await p.confirm().click();
  await settle();
  assert.match(p.visible("command-recovery"), /Refresh before editing again/);
  assert.equal(p.checked(), "false");
  const q = board();
  q.show();
  q.unavailable = true;
  await q.press();
  assert.match(q.visible("command-failure"), /Could not refresh/);
  assert.equal(q.posts.length, 0);
});

test("cancel, a moved preference, lost authority and leaving retire the confirmation", async () => {
  for (const change of [
    p => p.env.button(p.get("console-shell"), "Cancel").click(),
    p => { p.display.revision++; p.show(); assert.match(p.visible("command-failure"), /action changed/); },
    p => { delete p.action.token; p.show(); assert.ok(p.toggle.hidden); },
    p => { p.settings.capabilities = []; p.show(); assert.ok(p.toggle.hidden); },
    p => { p.settings.projectId = "other"; p.show(); },
    p => p.go("#home"),
    p => { p.env.disconnected("Offline"); assert.ok(p.toggle.disabled); },
    p => p.env.loseSession()
  ]) {
    const p = board();
    p.show();
    await p.press();
    const confirm = p.confirm();
    change(p);
    assert.equal(confirm.isConnected, false);
    await confirm.click();
    await settle();
    assert.equal(p.posts.length, 1);
    assert.equal(p.posts[0].preview, true);
  }
});

test("a preference that moves while the preview loads cannot be confirmed", async () => {
  const p = board();
  let release;
  p.pending = new Promise(resolve => { release = resolve; });
  p.show();
  await p.press();
  p.display.revision++;
  p.show();
  release(p.reply({confirmation: {nonce: "late"}}));
  await settle();
  assert.equal(p.confirm(), undefined);
  assert.match(p.visible("command-failure"), /action changed/);
});

test("a Board without settings turns Advanced on for its own page", async () => {
  const p = board();
  delete p.frame.settingsActions;
  delete p.frame.act;
  p.show();
  assert.deepEqual([p.toggle.hidden, p.checked()], [false, "false"]);
  await p.press();
  assert.equal(p.checked(), "true");
  assert.ok(p.views().includes("Architecture"));
  assert.equal(p.posts.length, 0);
  await p.press();
  assert.deepEqual([p.checked(), p.views().length], ["false", 0]);
});

test("a device with a wrong clock counts down by Marshal's", async () => {
  const p = board(), hour = 3600000;
  const answer = off => { p.env.fetch = async () => ({status: 200, headers: {get: () => new Date(Date.now() + off).toUTCString()}}); };
  const off = () => vm.runInContext("boardNow() - Date.now()", p.env);
  answer(hour);
  await p.env.boardFetch("/api/board");
  assert.ok(Math.abs(off() - hour) < 2000);
  answer(-5000);
  await p.env.boardFetch("/api/board");
  assert.equal(off(), 0);
});

test("read-only Boards and Boards without the preference offer no switch", async () => {
  for (const change of [p => { p.settings.capabilities = []; }, p => { delete p.settings.console; }]) {
    const p = board();
    change(p);
    p.show();
    assert.ok(p.toggle.hidden);
    await p.press();
    assert.equal(p.posts.length, 0);
  }
});
