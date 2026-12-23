"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const vm = require("node:vm");
const read = path => fs.readFileSync(path, "utf8");

// Share the Advanced shell fixture. Run both health modules in the controller's
// realm, with its real frame, vitals, clock, confirmation and receipt paths.
const fixture = read("testdata/console-architecture-mount.cjs");
const {page, html, settle} = vm.runInNewContext(fixture.slice(0, fixture.indexOf('test("'))
  .replace('read("page/app.js")', 'read("page/app.js").replaceAll(\'import("/console-health\', \'loadHealth("/console-health\')')
  // Keep render() so a regression in the classic Team refresh guard is observable.
  .replace(/render = function \(f\) \{[^]*?\n      \};/, `
      renderTop = function (f) { if (route.name === "console") renderConsole(f); };
      renderHeaderLimits = renderCard = renderInbox = renderHome = renderWork = renderArchitecture =
        renderMemory = renderTeam = renderTeamActions = renderActivity = renderSettings = renderRunControls =
        renderManualPlanning = function () {};`)
  .replace("{onFrame, disconnected", "{onFrame, onBlock, tick, disconnected")
  + "\n({page, html, settle})", {require, EventTarget, Event, performance, setImmediate});

function board(hash) {
  const p = page(hash);
  const {env, get, frame, reply} = p;
  const slot = get("console-health"), shell = get("console-shell");
  shell.insertBefore(slot, get("console-chat"));
  shell.insertBefore(get("console-feedback"), get("console-composer"));
  env.loadHealth = async path => {
    p.imports.push(path);
    const component = read("page/console-health.js").replace('import "./console-marks.js";', read("page/console-marks.js")).replace(/^export /gm, "");
    const adapter = read("page" + path).replace(/^import .*$/m, "").replace(/^export /gm, "");
    return vm.runInContext("(() => {" + component + "\n" + adapter + "\nreturn {mountConsoleHealth};})()", env);
  };
  let now = Date.UTC(2026, 11, 1, 12);
  env.Date = class extends Date {
    constructor(...args) { super(...(args.length ? args : [now])); }
    static now() { return now; }
  };
  const at = seconds => new Date(now + seconds * 1000).toISOString();
  const advance = seconds => { now += seconds * 1000; env.tick(); };
  frame.now = at(-5);
  frame.system = {cpuPct: 12, memPct: 40, tempC: -1, diskPct: -1};
  frame.limits = [{provider: "agy", email: "ad…@example.com", plan: "Pro", state: "out",
    dispatch: true, asOf: at(0), from: "agy /usage", rows: [
      {family: "Claude and GPT", window: "weekly", percentLeft: 0, drives: true, resetsAt: at(90)},
      {family: "Gemini", window: "5h", percentLeft: 71, otherModel: true, resetsAt: at(7200)},
      {family: "Gemini", window: "weekly", percentLeft: -1}
    ]}];
  const action = {op: "team/provider.verify", target: {kind: "team", id: "agy"},
    attemptId: "binding", revision: 3, token: "initial"};
  frame.settingsActions.capabilities = [action];
  const fetch = env.fetch;
  env.fetch = async (path, options) => {
    if (path.startsWith("/api/act/receipts/")) {
      assert.equal(path, "/api/act/receipts/" + p.posts.at(-1).requestId);
      return reply({}, 404);
    }
    if (path === "/api/board" && p.unavailable) return reply({}, 503);
    const result = await fetch(path, options);
    if (path === "/api/act") {
      assert.equal(options.method, "POST");
      const body = p.posts.at(-1);
      if (body.action === "refresh-limits") return reply({text: "Refresh requested."});
      if (body.preview && p.pending) return p.pending;
      if (!body.preview && p.refuse) return reply({text: "Provider changed."}, 409);
    }
    return result;
  };
  const button = name => env.button(slot, name);
  function visible(id) {
    const node = get(id);
    assert.ok(get("console-feedback").contains(node) && shell.contains(node));
    for (let n = node; n; n = n.parentNode) assert.ok(!n.hidden, id);
    return node.textContent;
  }
  return Object.assign(p, {slot, action, button, visible, advance});
}

async function open(p, view = "Limits") {
  p.show();
  await settle();
  p.view(view);
  assert.equal(p.slot.hidden, false);
  assert.equal(p.slot.querySelector("h1").textContent, view);
  assert.ok(p.get("console-chat").hidden && p.get("console-composer").hidden);
}

test("Advanced only, P29 groups, masked account, reset and explicit refresh", async () => {
  assert.equal(html.split('href="/console-health.css"').length, 2);
  assert.match(html, /id="console-shell"[^]*id="console-health" hidden><\/div>[^]*id="console-chat"/);
  const p = board("#team");
  p.preference.advanced = false;
  p.show();
  assert.equal(p.get("s-team").hidden, false);
  await settle();
  assert.equal(JSON.stringify(p.posts), '[{"action":"refresh-limits"}]');
  p.posts.length = 0;
  p.go("#console");
  await settle();
  assert.equal(p.imports.length, 0);
  p.preference.advanced = true;
  await open(p);
  assert.equal(p.env.location.hash, "#console");
  assert.match(p.slot.textContent, /Pro · ad…@example.com/);
  assert.match(p.slot.textContent, /Claude and GPT · weekly out of limit/);
  assert.match(p.slot.textContent, /Gemini · 5h71% left/);
  assert.match(p.slot.textContent, /Gemini · weeklyunknown/);
  assert.doesNotMatch(p.slot.textContent, /initial|Switch|Route its tasks/);
  p.doc.hidden = true;
  p.advance(91);
  assert.match(p.slot.textContent, /out of limit/);
  p.doc.hidden = false;
  p.advance(1);
  assert.match(p.slot.textContent, /Awaiting new reading/);
  assert.equal(p.posts.length + p.reads.length, 0);
  await p.button("Refresh limits").click();
  assert.equal(p.posts.length, 1);
  assert.equal(JSON.stringify(p.posts[0]), '{"action":"refresh-limits"}');
  assert.match(p.slot.textContent, /Refresh requested/);
  const quota = p.frame.limits[0];
  quota.state = "usable";
  Object.assign(quota.rows[0], {percentLeft: 64, resetsAt: quota.rows[1].resetsAt});
  p.show();
  assert.match(p.slot.textContent, /weekly64% left/);
  p.go("#console/limits");
  assert.equal(p.get("s-home").hidden, false);
  assert.ok(p.slot.hidden && !p.slot.children.length);
});

test("Host records only delivered gauges, ages history and disposes on transitions", async () => {
  const p = board();
  await open(p, "Host");
  assert.match(p.slot.textContent, /Temperatureunknown/);
  assert.match(p.slot.textContent, /Diskunknown/);
  p.advance(5);
  assert.doesNotMatch(p.slot.textContent, /Low 12%/);
  p.env.onBlock('event: vitals\ndata: {"cpuPct":36,"diskPct":50}');
  assert.match(p.slot.textContent, /Low 12%, high 36%/);
  assert.match(p.slot.textContent, /Disk50% used/);
  p.doc.hidden = true;
  p.advance(5);
  p.env.onBlock('event: vitals\ndata: {"cpuPct":70}');
  p.doc.hidden = false;
  assert.match(p.slot.textContent, /Low 12%, high 70%/);
  p.advance(121);
  assert.doesNotMatch(p.slot.textContent, /Low 12%/);
  p.view("Limits");
  const old = p.button("Refresh limits");
  old.focus();
  p.view("Host");
  assert.equal(p.doc.activeElement, p.env.button(p.nav, "Host"));
  assert.equal(old.isConnected, false);
  await old.click();
  p.view("Chat");
  p.advance(1);
  assert.ok(p.slot.hidden && !p.slot.children.length && !p.get("console-chat").hidden);
  assert.equal(p.posts.length + p.reads.length, 0);
  assert.equal(p.imports.filter(x => x === "/console-health-adapter.js").length, 1);
});

for (const refuse of [false, true]) {
  test("Confirm posts the reviewed team action and shows " + (refuse ? "refusal" : "receipt"), async () => {
    const p = board();
    p.refuse = refuse;
    await open(p);
    await p.button("Recheck").click();
    const confirm = p.button("Confirm");
    assert.equal(p.doc.activeElement, confirm);
    assert.equal(p.posts.length, 1);
    const preview = JSON.parse(JSON.stringify(p.posts[0]));
    assert.deepEqual(preview, {action: "cmd", requestId: preview.requestId, op: "team/provider.verify",
      target: {kind: "team", id: "agy"}, projectId: "sample", revision: 3, attemptId: "binding",
      payload: {provider: "agy"}, preview: true, token: "initial"});
    assert.ok(preview.requestId);
    p.action.token = "renewed";
    await confirm.click();
    await settle();
    assert.equal(p.posts.length, 2);
    const {preview: ignored, ...body} = preview;
    assert.deepEqual(JSON.parse(JSON.stringify(p.posts[1])), {...body, token: "renewed", confirmation: {nonce: "confirmed"}});
    assert.match(p.visible(refuse ? "command-recovery" : "feedback"), refuse ? /Provider changed/ : /Done\./);
    assert.equal(p.button("Confirm"), undefined);
  });
}

test("a pending preview cannot follow the slot into Host or a new Limits pane", async () => {
  const p = board();
  await open(p);
  let release;
  p.pending = new Promise(resolve => { release = resolve; });
  const request = p.button("Recheck").click();
  await settle();
  assert.equal(p.posts.length, 1);
  assert.match(p.visible("feedback"), /Preparing/);
  p.view("Host");
  p.view("Limits");
  release(p.reply({confirmation: {nonce: "late"}}));
  await request;
  assert.equal(p.get("console-shell").querySelectorAll("button").some(b => b.textContent === "Confirm"), false);
  assert.equal(p.get("feedback").textContent, "");
  assert.equal(p.posts.length, 1);
});

test("stale or missing authority and teardown retire the old confirmation", async () => {
  for (const change of [
    p => { p.action.attemptId = "other"; p.show(); },
    p => { delete p.action.token; p.show(); assert.equal(p.button("Recheck"), undefined); },
    p => { p.frame.settingsActions.capabilities = []; p.show(); },
    p => { delete p.frame.act; p.show(); },
    p => { p.frame.settingsActions.projectId = "other"; p.show(); },
    p => { p.preference.advanced = false; p.show(); },
    p => p.view("Host"),
    p => p.go("#home"),
    p => p.env.disconnected("Offline"),
    p => p.env.loseSession(),
    p => p.env.window.dispatchEvent(new Event("pagehide"))
  ]) {
    const p = board();
    await open(p);
    await p.button("Recheck").click();
    const confirm = p.button("Confirm");
    change(p);
    assert.equal(confirm.isConnected, false);
    await confirm.click();
    assert.equal(p.posts.length, 1);
    assert.equal(p.posts[0].preview, true);
  }
});

test("Confirm requires a fresh matching frame even before a stream update arrives", async () => {
  for (const unavailable of [false, true]) {
    const p = board();
    await open(p);
    await p.button("Recheck").click();
    p.unavailable = unavailable;
    p.action.revision++;
    await p.button("Confirm").click();
    assert.equal(p.posts.length, 1);
    assert.equal(p.button("Confirm"), undefined);
    assert.match(p.visible("command-failure"), unavailable ? /Could not refresh/ : /action changed/);
  }
});

test("offline readings age on the visible page clock without permitting actions", async () => {
  const p = board();
  await open(p);
  p.env.disconnected("Offline");
  assert.equal(p.slot.hidden, false);
  assert.ok(p.slot.querySelectorAll("button").every(b => b.hidden));
  await p.button("Recheck").click();
  await p.button("Refresh limits").click();
  p.doc.hidden = true;
  p.advance(100);
  assert.match(p.slot.textContent, /out of limit/);
  p.doc.hidden = false;
  p.advance(1);
  assert.match(p.slot.textContent, /Awaiting new reading/);
  p.show();
  assert.equal(p.button("Recheck").hidden, false);
  assert.equal(p.posts.length + p.reads.length, 0);
});

test("read-only reports and a missing optional module expose no unsupported controls", async () => {
  const p = board();
  delete p.frame.act;
  await open(p);
  assert.equal(p.slot.querySelectorAll("button").length, 0);
  assert.match(p.slot.textContent, /out of limit/);
  const q = board();
  q.env.loadHealth = async () => { throw new Error("missing module"); };
  q.show();
  await settle();
  assert.deepEqual(Array.from(q.nav.querySelectorAll("button"), n => n.textContent), ["Chat", "Architecture"]);
  assert.ok(q.slot.hidden && !q.get("console-chat").hidden);
});

for (const [op, name] of [["team/provider.route-around", "Route its tasks around it"], ["team/provider.signin.start", "Show the sign-in command"]]) {
  test(name + ": Confirm posts it once and the page shows its receipt", async () => {
    const p = board();
    p.action.op = op;
    await open(p);
    await p.button(name).click();
    assert.equal(p.posts.length, 1);
    assert.deepEqual([p.posts[0].op, p.posts[0].preview, p.posts[0].target.id], [op, true, "agy"]);
    await p.button("Confirm").click();
    await settle();
    assert.equal(p.posts.length, 2);
    assert.equal(p.posts[1].requestId, p.posts[0].requestId);
    assert.deepEqual(JSON.parse(JSON.stringify(p.posts[1].confirmation)), {nonce: "confirmed"});
    assert.equal(p.posts[1].preview, undefined);
    assert.match(p.visible("feedback"), /Done\./);
    assert.equal(p.button("Confirm"), undefined);
  });
}
