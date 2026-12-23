"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const vm = require("node:vm");
const read = file => fs.readFileSync(file, "utf8");

// The Functions fixture runs the page with its real status line, composer and
// mode choice. The Auto view is added, so all three share one frame.
const fixture = read("testdata/console-functions-mount.cjs");
const {page, settle} = vm.runInNewContext(fixture.slice(0, fixture.indexOf('test("'))
  .replace('read("page/app.js")', 'read("page/app.js").replace(\'import("/console-auto-adapter.js")\', "loadAuto()")') +
  "\n({page, settle})", {require, EventTarget, Event, performance, setImmediate});

test("after a delivery the status line offers the mode for the next goal, as the Auto view does", async () => {
  const p = page("#home"), {env, frame} = p;
  env.document.createElement = tag => Object.assign(new env.Element(tag), {dataset: {}});
  env.document.createElementNS = (_, tag) => env.document.createElement(tag);
  env.ResizeObserver = class { observe() {} disconnect() {} };
  Object.defineProperty(env.Element.prototype, "childElementCount", {get() { return this.children.length; }});
  Object.defineProperty(env.Element.prototype, "ownerDocument", {get: () => env.document});
  env.loadAuto = async () => vm.runInContext("(() => {" + (read("page/console-auto.js").replace('import "./console-marks.js";', read("page/console-marks.js")) + "\n" +
    read("page/console-auto-adapter.js")).replace(/^import .*$/m, "").replace(/^export /gm, "") +
    "\nreturn {mountConsoleAutoAdapter};})()", env);
  frame.top = {workMode: "auto", state: "RUNNING", run: "run"};
  frame.console = {mode: "auto", run: "working", status: {}};
  frame.plan = {title: "1 task", stages: []};
  frame.act = {card: "card", sayMax: 100, tokens: {say: "say"}};
  frame.settings = {rows: [{key: "work-mode", value: "auto", lockedReason: "work mode is locked"}]};
  frame.settingsActions.capabilities = [];
  frame.settingsActions.console = {revision: 1, presets: [], preference: {version: 1,
    layout: [{id: "mode", enabled: true}]}};
  p.show();
  p.go("#console");
  await p.load();
  await settle();
  p.show();
  const status = p.get("console-status"), auto = p.get("console-auto");
  const mode = () => status.querySelectorAll(".cs-item").find(b => b.dataset.id === "mode");
  const dialog = () => p.dock.querySelectorAll("dialog").find(d => d.open);
  const manual = () => auto.querySelectorAll("button").find(b => b.textContent === "Manual");
  mode().click();
  assert.equal(dialog(), undefined);
  assert.match(mode().getAttribute("aria-label"), /fixed for this goal/);
  assert.match(auto.querySelector(".auto-mode").textContent, /Change mode at the next goal/);
  assert.ok(!manual());

  frame.top.state = "DONE";
  frame.console.run = "done-unchecked";
  delete frame.settings.rows[0].lockedReason;
  frame.settingsActions.capabilities = [{op: "settings/set", target: {kind: "setting", id: "work-mode"},
    revision: 3, token: "mode", values: ["auto", "manual"]}];
  p.show();
  assert.ok(manual());
  assert.match(auto.querySelector(".auto-mode").textContent, /Choose the mode for the next goal/);
  assert.doesNotMatch(mode().getAttribute("aria-label"), /fixed for this goal/);
  mode().click();
  assert.ok(dialog(), "the status line opened no choice");
  dialog().querySelectorAll("button").find(b => b.textContent.startsWith("Manual")).click();
  await settle();
  assert.deepEqual({...p.posts[0].payload}, {key: "work-mode", value: "manual"});
  assert.ok(p.posts[0].preview);
});
