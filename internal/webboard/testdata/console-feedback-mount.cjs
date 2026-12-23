"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const test = require("node:test");

// Use the attention mount's page, including startup, hash changes, frame
// delivery and the production controller. Expose the same calls as a view.
const fixture = fs.readFileSync("testdata/console-attention-mount.cjs", "utf8");
const {page, reply, html} = vm.runInNewContext(fixture.slice(0, fixture.indexOf('test("'))
  .replace("renderReview = function () {};", "renderReview = function () { globalThis.redraw?.(); };")
  .replace("onFrame, disconnected, loseSession", "onFrame, disconnected, loseSession, act, previewSetting, newWorkRequest") +
  "\n({page, reply, html})", {require, EventTarget, Event, setImmediate});

const ids = ["command-failure", "run-confirm", "feedback", "command-recovery", "command-receipts"];
const cap = {op: "run/stop", target: {kind: "run", id: "run"}, runId: "run", revision: 2, token: "stop"};
const preview = () => reply({status: "preview", confirmation: {digest: "reviewed"}});

function board() {
  const p = page("#home");
  const {env, frame} = p;
  const get = id => env.elements.get(id);
  const shell = get("console-shell"), host = get("console-feedback"), main = get("main");
  // Give the flat fixture the real moving nodes' parents and neighbours.
  const header = new env.Element("header");
  header.append(get("provider-home-notice"), get("command-failure"));
  main.append(get("feedback"), get("command-recovery"), get("command-receipts"), get("s-home"));
  get("board-shell").append(header, get("manual-planning-controls"), get("run-confirm"), get("team-confirm"), main);
  shell.append(get("console-attention"), host, get("console-composer"));
  const homes = ids.map(get).map(node => [node, node.parentNode, node.nextSibling]);
  const trigger = new env.Element("button");
  get("console-composer").append(trigger);
  delete frame.console;
  frame.act.tokens.say = "send";
  frame.settingsActions.capabilities.push(cap);
  p.show();
  const button = label => host.all("button").find(b => b.textContent === label);
  return Object.assign(p, {host, get, homes, trigger, button,
    enter() { p.go("#console"); },
    start(source) { return env.previewSetting(env.newWorkRequest(cap, {}), source); },
    send() { return env.act({action: "say", text: "Hello"}); }});
}

test("one accessible set moves on entry and returns to the exact classic positions", () => {
  assert.match(html, /id="console-feedback" aria-label="[^"]+"><\/section>\s*<div id="console-composer"/);
  const p = board();
  for (const id of ids) assert.equal(html.split('id="' + id + '"').length, 2);
  for (const hash of ["#home", "#settings", "#work"]) {
    p.enter();
    assert.equal(p.env.document.activeElement, p.get("console-lead"));
    assert.equal(p.get("board-shell").hidden, true);
    assert.equal(p.host.closest("[hidden]"), null);
    assert.equal(p.host.children.length, ids.length);
    for (const [node] of p.homes) assert.equal(node.parentNode, p.host);
    p.show();
    p.go(hash);
    assert.equal(p.env.document.activeElement, p.get("main"));
    assert.equal(p.host.children.length, 0);
    for (const [node, parent, next] of p.homes) {
      assert.equal(node.parentNode, parent);
      assert.equal(node.nextSibling, next);
    }
  }
  assert.equal(p.posts.length, 0);
});

test("only an exact adapter echo is suppressed, including after dismissal", async () => {
  const p = board();
  const source = p.get("console-composer");
  const line = new p.env.Element("p");
  line.className = "cc-feedback";
  source.append(line);
  const query = source.querySelectorAll.bind(source);
  source.querySelectorAll = selector => selector.split(", ").flatMap(query);
  let flush;
  const observed = new Set();
  p.env.MutationObserver = class {
    constructor(callback) { flush = callback; }
    observe(node) { observed.add(node); }
    disconnect() { observed.clear(); }
  };
  p.enter();
  assert.ok(observed.has(source) && observed.has(p.host));
  p.env.post = () => reply({status: "refused", text: "No longer available"}, 403);
  await p.send();
  line.textContent = "No longer available";
  flush();
  assert.equal(line.hidden, true);
  p.get("command-failure").key("Escape");
  flush();
  assert.equal(p.get("command-failure").hidden, true);
  assert.equal(line.hidden, true);
  line.textContent = "Review the replacement.";
  flush();
  assert.equal(line.hidden, false);
  p.go("#home");
  assert.equal(observed.size, 0);
});

test("pending and completed actions survive redraw and the same refusal dismisses by keyboard", async () => {
  const p = board();
  p.enter();
  let finish;
  p.env.post = () => new Promise(resolve => { finish = resolve; });
  const sent = p.send();
  await p.send();
  p.show();
  assert.equal(p.posts.length, 1);
  assert.match(p.host.textContent, /Sending/);
  finish(reply({status: "done", text: "Saved"}));
  await sent;
  assert.match(p.host.textContent, /Done: Saved/);
  p.env.post = () => reply({status: "refused", text: "Owner only", commandFailureSequence: 7}, 403);
  await p.send();
  const failure = p.get("command-failure");
  assert.equal(failure.hidden, false);
  assert.equal(failure.textContent, "Owner only");
  p.frame.commandFailureSequence = 7;
  p.frame.commandFailure = "Owner only";
  p.show();
  assert.equal(p.host.textContent, "Owner only");
  p.env.post = () => { p.frame.commandFailure = ""; return reply({}); };
  failure.focus();
  assert.equal(failure.key("Enter"), true);
  await p.ready();
  assert.equal(failure.hidden, true);
  assert.equal(p.posts.length, 3);
  assert.equal(p.posts[2].action, "dismiss-command-failure");
  assert.equal(p.posts[2].commandFailureSequence, 7);
});

test("inline preview retains keyboard focus after redraw and Cancel returns to its trigger", async () => {
  const p = board();
  p.enter();
  p.env.post = preview;
  await p.start(p.trigger);
  const panel = p.trigger.nextSibling;
  assert.equal(p.env.document.activeElement, panel.firstChild.nextSibling);
  const cancel = panel.lastChild;
  cancel.focus();
  p.env.redraw = () => panel.remove();
  p.show();
  assert.equal(p.trigger.nextSibling, panel);
  assert.equal(p.env.document.activeElement, cancel);
  cancel.click();
  assert.equal(panel.isConnected, false);
  assert.equal(p.env.document.activeElement, p.trigger);
  assert.equal(p.posts.length, 1);
});

test("run fallback confirms once, follows a queued receipt and leaves interrupted checks usable", async () => {
  const p = board();
  p.enter();
  p.env.post = body => body.preview ? preview() : reply({requestId: body.requestId, status: "queued"});
  await p.start();
  const confirm = p.button("Confirm");
  assert.ok(p.get("run-confirm").contains(confirm));
  p.show();
  const submitted = confirm.click();
  confirm.click();
  await submitted;
  assert.equal(p.posts.length, 2);
  const id = p.posts[0].requestId;
  assert.equal(p.posts[1].requestId, id);
  assert.equal(p.posts[1].confirmation.digest, "reviewed");
  assert.match(p.host.textContent, /Waiting to start/);
  p.env.read = () => reply({requestId: id, status: "interrupted", result: "Stopped early"});
  await p.start();
  const check = p.button("Check previous outcome");
  assert.ok(p.get("command-receipts").contains(check));
  p.show();
  assert.equal(p.button("Check previous outcome"), check);
  p.env.read = () => reply({requestId: id, status: "applied", result: "Stopped safely"});
  await check.click();
  assert.match(p.get("command-receipts").textContent, /Stopped safely/);
  assert.equal(p.button("Check previous outcome"), undefined);
  assert.equal(p.reads.length, 2);
  assert.equal(p.posts.length, 2);
});

test("lost response recovers in place with the original request and no automatic resubmission", async () => {
  const p = board();
  p.enter();
  p.env.post = body => body.preview ? preview() : Promise.reject(new Error("Reply lost"));
  p.env.read = () => reply({}, 404);
  await p.start();
  await p.button("Confirm").click();
  p.show();
  assert.match(p.host.textContent, /Reply lost/);
  assert.equal(p.get("feedback").hidden, true);
  assert.equal(p.env.consoleRecovery(), "");
  const recover = p.button("Preview previous action");
  recover.click();
  await p.ready();
  assert.equal(p.posts.length, 3);
  assert.ok(p.posts[2].preview);
  assert.equal(p.posts[2].requestId, p.posts[0].requestId);
  assert.equal(p.reads.length, 2);
  assert.ok(p.get("command-recovery").contains(p.button("Confirm")));
  p.button("Cancel").click();
  assert.equal(p.env.document.activeElement, recover);
  p.go("#home");
  assert.ok(p.get("main").contains(recover));
});

test("unknown outcome can be checked after returning to the Board without a second send", async () => {
  const p = board();
  p.enter();
  p.env.post = body => body.preview ? preview() : Promise.reject(new Error("Lost reply"));
  p.env.read = () => reply({}, 409);
  await p.start();
  await p.button("Confirm").click();
  const check = p.button("Check previous outcome");
  assert.match(p.host.textContent, /outcome is unknown/);
  p.go("#work");
  assert.ok(p.get("main").contains(check));
  p.env.read = () => reply({requestId: p.posts[0].requestId, status: "applied", result: "Stopped"});
  check.click();
  await p.ready();
  assert.equal(p.get("feedback").textContent, "Stopped");
  assert.equal(check.isConnected, false);
  assert.equal(p.posts.length, 2);
  assert.equal(p.reads.length, 2);
});

test("session loss and route exit retire an open fallback without spending it", async () => {
  for (const loss of ["session", "route"]) {
    const p = board();
    p.enter();
    p.env.post = preview;
    await p.start();
    const confirm = p.button("Confirm");
    if (loss === "session") p.env.loseSession();
    else p.go("#home");
    assert.equal(confirm.isConnected, false);
    confirm.click();
    await p.ready();
    assert.equal(p.posts.length, 1);
  }
});
