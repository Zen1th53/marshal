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
  .replace("{onFrame, ", "{onFrame, onBlock, tick, ")
  + "\n({page, html, settle})", {require, EventTarget, Event, performance, setImmediate});

function board(hash) {
  const p = page(hash);
  const {env, get, frame, reply} = p;
  const slot = get("console-health"), shell = get("console-shell");
  shell.insertBefore(slot, get("console-chat"));
  shell.insertBefore(get("console-feedback"), get("console-composer"));
  env.setInterval ||= () => 0;
  env.clearInterval = () => {};
  env.loadHealth = async path => {
    p.imports.push(path);
    const component = read("page/console-health.js").replace(/^import .*$/m, read("page/console-engines.js")).replace(/^export /gm, "");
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
  assert.equal(p.slot.querySelector("h1").textContent, view === "Host" ? "This computer" : view);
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
  assert.match(p.slot.textContent, /Pro plan · ad…@example.com/);
  assert.match(p.slot.textContent, /Week · Claude and GPT0%left/);
  assert.match(p.slot.textContent, /5 hours · Gemini71%left/);
  assert.match(p.slot.textContent, /Week · GeminiUnknown/);
  assert.doesNotMatch(p.slot.textContent, /initial|Switch|Give its tasks/);
  p.doc.hidden = true;
  p.advance(91);
  assert.match(p.slot.textContent, /At its limit/);
  p.doc.hidden = false;
  p.advance(1);
  assert.match(p.slot.textContent, /Reset, waits for a new reading/);
  assert.equal(p.posts.length + p.reads.length, 0);
  await p.button("Refresh limits").click();
  assert.equal(p.posts.length, 1);
  assert.equal(JSON.stringify(p.posts[0]), '{"action":"refresh-limits"}');
  assert.match(p.slot.textContent, /Refresh requested/);
  const quota = p.frame.limits[0];
  quota.state = "usable";
  Object.assign(quota.rows[0], {percentLeft: 64, resetsAt: quota.rows[1].resetsAt});
  p.show();
  assert.match(p.slot.textContent, /Week · Claude and GPT64%left/);
  p.go("#home");
  assert.ok(p.slot.hidden && !p.slot.children.length);
});

test("Host records only delivered gauges, ages history and disposes on transitions", async () => {
  const p = board();
  await open(p, "Host");
  assert.match(p.slot.textContent, /TemperatureUnknown/);
  assert.match(p.slot.textContent, /DiskUnknown/);
  p.advance(5);
  assert.doesNotMatch(p.slot.textContent, /12 to/);
  p.env.onBlock('event: vitals\ndata: {"cpuPct":36,"diskPct":50}');
  assert.match(p.slot.textContent, /12 to 36% in 2 minutes/);
  assert.match(p.slot.textContent, /Disk50%/);
  p.doc.hidden = true;
  p.advance(5);
  p.env.onBlock('event: vitals\ndata: {"cpuPct":70}');
  p.doc.hidden = false;
  assert.match(p.slot.textContent, /12 to 70% in 2 minutes/);
  p.advance(121);
  assert.doesNotMatch(p.slot.textContent, /12 to/);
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

const names = {"team/provider.verify": "Check it again", "team/provider.route-around": "Give its tasks to others", "team/provider.signin.start": "Show how to sign in"};
for (const op of Object.keys(names)) for (const refuse of [false, true]) {
  test(names[op] + ": one press posts it once and shows its " + (refuse ? "refusal" : "receipt"), async () => {
    const p = board();
    p.refuse = refuse;
    p.action.op = op;
    await open(p);
    const button = p.button(names[op]);
    const sent = [button.click(), button.click()];
    await Promise.all(sent);
    await settle();
    assert.equal(p.posts.length, 2, "a double press counts once");
    const [preview, commit] = JSON.parse(JSON.stringify(p.posts));
    assert.deepEqual(preview, {action: "cmd", requestId: preview.requestId, op,
      target: {kind: "team", id: "agy"}, projectId: "sample", revision: 3, attemptId: "binding",
      payload: {provider: "agy"}, preview: true, token: "initial"});
    assert.ok(preview.requestId);
    const {preview: ignored, ...body} = preview;
    assert.deepEqual(commit, {...body, confirmation: {nonce: "confirmed"}});
    // How to sign in is answered in the engine's row, and only there.
    if (!refuse && op.endsWith("signin.start")) {
      assert.match(p.slot.textContent, /Done\./);
      assert.equal(p.get("feedback").textContent, "");
    } else assert.match(p.visible(refuse ? "command-recovery" : "feedback"), refuse ? /Provider changed/ : /Done\./);
    assert.equal(p.button("Confirm"), undefined);
  });
}

test("a button of a view that was left, or without authority, sends nothing", async () => {
  for (const change of [
    p => { delete p.action.token; p.show(); assert.equal(p.button("Check it again"), undefined); },
    p => { p.frame.settingsActions.capabilities = []; p.show(); },
    p => { p.preference.advanced = false; p.show(); },
    p => p.view("Host"),
    p => p.go("#home"),
    p => p.env.disconnected("Offline"),
    p => p.env.loseSession(),
    p => p.env.window.dispatchEvent(new Event("pagehide"))
  ]) {
    const p = board();
    await open(p);
    const button = p.button("Check it again");
    change(p);
    await button.click();
    await settle();
    assert.equal(p.posts.length, 0, String(change));
  }
});

test("offline readings age on the visible page clock without permitting actions", async () => {
  const p = board();
  await open(p);
  p.env.disconnected("Offline");
  assert.equal(p.slot.hidden, false);
  assert.ok(p.slot.querySelectorAll("button").every(b => b.hidden));
  await p.button("Check it again").click();
  await p.button("Refresh limits").click();
  p.doc.hidden = true;
  p.advance(100);
  assert.match(p.slot.textContent, /At its limit/);
  p.doc.hidden = false;
  p.advance(1);
  assert.match(p.slot.textContent, /Reset, waits for a new reading/);
  p.show();
  assert.equal(p.button("Check it again").hidden, false);
  assert.equal(p.posts.length + p.reads.length, 0);
});

test("read-only reports and a missing optional module expose no unsupported controls", async () => {
  const p = board();
  delete p.frame.act;
  await open(p);
  assert.deepEqual(Array.from(p.slot.querySelectorAll("button"), b => b.textContent), ["Details"]);
  assert.match(p.slot.textContent, /At its limit/);
  const q = board();
  q.env.loadHealth = async () => { throw new Error("missing module"); };
  q.show();
  await settle();
  assert.deepEqual(Array.from(q.nav.querySelectorAll("button"), n => n.textContent), ["Chat", "Architecture"]);
  assert.ok(q.slot.hidden && !q.get("console-chat").hidden);
});
