"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

// Small event DOM. Use the production composer, including its pending and
// generation guards, for both keyboard and button submissions.
class Element {
  constructor(tag) {
    this.tag = tag;
    this.style = {};
    this.attrs = {};
    this.events = {};
    this.children = [];
    this.value = this.text = "";
    this.scrollHeight = 44;
    this.isConnected = true;
  }
  set innerHTML(_) { assert.fail("HTML rendering"); }
  set textContent(text) { this.replaceChildren(); this.text = text; }
  get textContent() { return this.text + this.children.map(c => c.textContent).join(""); }
  append(...nodes) {
    for (const child of nodes) {
      child.parent = this;
      this.children.push(child);
    }
  }
  replaceChildren() {
    if (document.activeElement !== this && this.contains(document.activeElement)) document.activeElement = null;
    this.children = [];
  }
  contains(el) { return this === el || this.children.some(child => child.contains(el)); }
  querySelectorAll(selector) {
    return this.children.flatMap(c => [
      ...(c.tag === selector || "." + c.className === selector ? [c] : []),
      ...c.querySelectorAll(selector)
    ]);
  }
  querySelector(selector) { return this.querySelectorAll(selector)[0]; }
  setAttribute(key, value) { this.attrs[key] = value; }
  getAttribute(key) { return this.attrs[key]; }
  addEventListener(type, fn) { (this.events[type] ||= []).push(fn); }
  dispatchEvent(e) {
    for (let el = this; el; el = e.bubbles && el.parent) {
      for (const fn of el.events[e.type] || []) fn(e);
    }
    return e.defaultPrevented;
  }
  key(key, extra = {}) {
    return this.dispatchEvent({type:"keydown", target:this, bubbles:true, key, defaultPrevented:false,
      preventDefault() { this.defaultPrevented = true; }, ...extra});
  }
  type(value) { this.value = value; this.dispatchEvent({type:"input"}); }
  click() { if (!this.disabled) this.dispatchEvent({type:"click"}); }
  focus() { document.activeElement = this; }
  showModal() { assert.ok(!this.open); this.open = true; }
  close() { this.open = false; }
}
const document = {createElement: tag => new Element(tag), createElementNS: (_, tag) => new Element(tag)};
const read = file => fs.readFileSync("page/console-" + file, "utf8");
const context = {document, Event:class { constructor(type) { this.type = type; } }};
const {composer, ui} = vm.runInNewContext(read("composer.js") + "\n" + read("functions.js") +
  "\nconst composer = createConsoleComposer(); ({composer, ui:createConsoleFunctions(composer)})", context);
const tick = () => new Promise(resolve => setImmediate(resolve));
const input = composer.element.querySelector("textarea");
const trigger = composer.element.querySelector(".cc-functions");
const submit = composer.element.querySelector(".cc-submit");
const feedback = composer.element.querySelector(".cc-feedback");
const dialog = ui.element.querySelector("dialog");
const filter = dialog.querySelector("input");
const find = label => dialog.querySelectorAll("button").find(b => b.textContent.startsWith(label));
const work = ["manual/build", "manual/review", "manual/merge", "task/return"].map((op, i) => ({
  op, revision:7, runId:"run-a", attemptId:"attempt-" + i,
  ...(op === "task/return" ? {target:{kind:"task", id:"T2"}} : {target:{kind:"run", id:"run-a"}, taskId:"T2"})
}));
work[2].warning = "Check the changes";
const frame = {top:{workMode:"manual", run:"A goal"}, marshal:{provider:"codex", model:"current"},
  workers:[{provider:"opencode", installed:true}, {provider:"claude", installed:true}],
  settingsActions:{projectId:"demo", capabilities:work}};
const calls = [], chat = [], changes = [];
let receipt = () => ({accepted:true});
const state = {send(text) { chat.push(text); return {accepted:true}; }};
const actions = {
  work(cap, payload, line) { calls.push({cap, payload, line}); return receipt(); },
  setting(cap, value) { changes.push([cap, value]); return {accepted:true}; },
};
function update(caps = work, extra = {}, callbacks = actions) {
  ui.update({...frame, ...extra, settingsActions:{...frame.settingsActions, capabilities:caps}}, state, callbacks);
}
async function check() {
  update();
  input.focus();
  for (const key of ["?", "/", "x", "ArrowDown"]) assert.equal(input.key(key), false);
  input.type("literal ?");
  input.dispatchEvent({type:"compositionstart"});
  assert.equal(input.key("k", {ctrlKey:true}), false);
  assert.equal(input.key("Enter"), false);
  input.dispatchEvent({type:"compositionend"});
  assert.equal(input.key("k", {keyCode:229, metaKey:true}), false);
  assert.equal(input.key("k", {ctrlKey:true}), true);
  assert.equal(document.activeElement, filter);
  assert.equal(filter.key("Enter", {isComposing:true}), false);
  assert.equal(filter.key("?"), false);
  filter.type("merge");
  filter.key("ArrowDown");
  assert.equal(document.activeElement, find("Merge"));
  assert.match(dialog.textContent, /Check the changes/);
  document.activeElement.key("ArrowUp");
  assert.equal(document.activeElement, filter);
  filter.key("Escape");
  assert.equal(document.activeElement, input);
  assert.equal(input.value, "literal ?");
  trigger.focus();
  trigger.click();
  find("Build").click();
  assert.equal(input.value, "literal ?");
  assert.equal(calls.length, 0);
  input.key("Enter");
  await tick();
  assert.deepEqual(chat, ["literal ?"]);

  for (const [i, verb] of ["build", "review", "merge", "return"].entries()) {
    const prefix = "/marshal " + verb + " ";
    const note = verb === "return" ? " fix  both\nlines?" : "";
    const qualified = prefix + "run-a/T2" + note;
    const before = calls.length;
    input.type(prefix + "T2" + note);
    input.key("Enter");
    await tick();
    assert.equal(input.value, "");
    input.focus();
    assert.equal(input.key("K", {metaKey:true}), true);
    filter.type(verb);
    filter.key("Enter");
    if (note) {
      assert.equal(calls.length, before + 1);
      assert.equal(input.value, prefix + "run-a/T2 ");
      assert.equal(document.activeElement, input);
      input.key("Enter");
      await tick();
      assert.match(feedback.textContent, /Add a note/);
      input.type(qualified);
      input.key("Enter");
    }
    await tick();
    assert.equal(calls.length, before + 2);
    assert.equal(calls[before].line, prefix + "T2" + note);
    assert.equal(calls[before + 1].line, qualified);
    for (const call of calls.slice(before)) {
      assert.equal(call.cap, work[i]);
      assert.deepEqual({...call.payload}, note ? {reason:note.trim()} : {});
    }
    assert.equal(input.value, "");
  }

  let finish;
  receipt = () => new Promise(resolve => { finish = resolve; });
  trigger.click();
  find("Review").click();
  submit.click();
  input.key("Enter");
  assert.equal(calls.length, 9);
  finish({message:"Review refused"});
  await tick();
  assert.equal(input.value, "/marshal review run-a/T2");
  assert.equal(feedback.textContent, "Review refused");
  receipt = () => undefined;
  input.key("Enter");
  await tick();
  update();
  await tick();
  assert.equal(calls.length, 10);
  assert.match(feedback.textContent, /Check the result/);
  assert.equal(input.value, "/marshal review run-a/T2");
  receipt = () => { throw Error("untrusted detail"); };
  input.key("Enter");
  await tick();
  assert.doesNotMatch(feedback.textContent, /untrusted/);
  assert.equal(input.value, "/marshal review run-a/T2");

  // The steps of the whole run have no task. Without a button Marshal answers the typed command.
  receipt = () => ({accepted:true});
  const last = calls.length, said = chat.length;
  const checkRun = {op:"manual/check", revision:7, runId:"run-a", attemptId:"whole", target:{kind:"run", id:"run-a"}};
  update([checkRun]);
  input.type("/marshal check");
  input.key("Enter");
  await tick();
  assert.deepEqual([calls.length, calls[last].cap, calls[last].line], [last + 1, checkRun, "/marshal check"]);
  trigger.click();
  find("Run the final check").click();
  await tick();
  assert.equal(calls.length, last + 2);
  input.type("/marshal close");
  input.key("Enter");
  await tick();
  assert.deepEqual([calls.length, chat.slice(said)], [last + 2, ["/marshal close"]]);
  chat.length = said;
  calls.length = last;

  const option = {...work[0], op:"manual/build.from-scratch", attemptId:"another"};
  receipt = () => ({accepted:true});
  update([option]);
  for (const line of ["build T2", "build T2 --skip-tests", "build other/T2 --from-scratch", "merge T2", "return T2 why"]) {
    input.type("/marshal " + line);
    input.key("Enter");
    await tick();
    assert.equal(feedback.textContent.includes("unavailable"), true);
    assert.ok(input.value);
  }
  assert.equal(calls.length, 11);
  input.type("/marshal build T2 --from-scratch");
  input.key("Enter");
  await tick();
  assert.equal(calls.at(-1).cap, option);
  trigger.focus();
  trigger.click();
  // Two ways to build one task have two names.
  const skip = {...option, op:"manual/build.skip-tests", attemptId:"third"}, plain = {...option, op:"manual/build", attemptId:"fourth"};
  update([plain, option, skip]);
  assert.equal(dialog.querySelectorAll("button").map(b => b.text).filter(text => /T2/.test(text)).join(),
    "Build task T2,Build task T2 from scratch,Build task T2 without tests");
  update([option]);
  const stale = find("Build");
  stale.focus();
  update([]);
  assert.equal(document.activeElement, filter);
  assert.equal(find("Build"), undefined);
  stale.click();
  assert.equal(calls.length, 12);
  filter.key("Escape");
  assert.equal(document.activeElement, trigger);
  update(work, {}, {});
  trigger.click();
  assert.equal(find("Merge"), undefined);
  ui.dismiss();
  update(work, {top:{workMode:"auto"}});
  assert.equal(trigger.hidden, true);
  assert.equal(input.key("k", {ctrlKey:true}), false);
  input.type("/marshal merge T2");
  input.key("Enter");
  await tick();
  assert.equal(calls.length, 12);
  assert.deepEqual(chat, ["literal ?"]);

  let stops = 0;
  ui.update(frame, {...state, streaming:true, stop:() => { stops++; }}, actions);
  input.type("");
  trigger.click();
  find("Build").click();
  assert.equal(stops, 0);
  assert.equal(input.value, "/marshal build run-a/T2");
  assert.equal(calls.length, 12);
  input.type("draft");

  const setting = id => ({op:"settings/set", revision:4, target:{kind:"setting", id}});
  const modes = {...setting("work-mode"), values:["manual", "auto"]};
  update();
  ui.modeButton.click();
  assert.match(dialog.textContent, /Manual · current.*next goal/);
  assert.equal(find("Auto"), undefined);
  update([modes], {settings:{rows:[{key:"work-mode", lockedReason:"locked"}]}});
  assert.equal(find("Auto"), undefined);
  update([modes], {lastRun:true});
  find("Auto").click();
  await tick();
  assert.deepEqual(changes, [[modes, "auto"]]);
  update([modes], {top:{chooseWorkMode:true}});
  ui.modeButton.click();
  assert.ok(find("Auto") && find("Manual"));
  ui.dismiss();

  // While Auto is locked it stays in the list, and choosing it only says why.
  const sentence = "Auto is locked for now.";
  update([], {top:{workMode:"manual", autoLocked:sentence}});
  ui.modeButton.click();
  assert.match(dialog.textContent, /Manual · current/);
  assert.doesNotMatch(dialog.textContent, /next goal|locked for now/);
  assert.match(find("Auto").textContent, /Auto.*Soon/);
  assert.equal(find("Auto").querySelectorAll("svg").length, 1, "the lock is drawn");
  assert.equal(find("Auto").getAttribute("aria-disabled"), "true");
  find("Auto").click();
  await tick();
  assert.match(dialog.textContent, /locked for now/);
  update([], {top:{workMode:"manual", autoLocked:sentence}});
  assert.match(dialog.textContent, /locked for now/, "a new frame keeps the answer");
  assert.equal(changes.length, 1);
  ui.dismiss();
  ui.modeButton.click();
  assert.doesNotMatch(dialog.textContent, /locked for now/);
  ui.dismiss();
  update([{...modes, values:["manual"]}], {top:{chooseWorkMode:true, autoLocked:sentence}});
  ui.modeButton.click();
  assert.ok(find("Auto") && find("Manual"));
  ui.dismiss();

  const choice = setting("marshal-choice");
  for (const provider of ["OpenCode", "agy"]) {
    update([choice], {marshal:{provider, model:"old"}});
    ui.engineButton.click();
    assert.match(dialog.textContent, /OpenCode · worker only/);
    assert.equal(find("Change model"), undefined);
    if (provider === "agy") assert.match(dialog.textContent, /offers no model choice/);
    else assert.doesNotMatch(dialog.textContent, /old/);
    ui.dismiss();
    assert.equal(document.activeElement, ui.engineButton);
  }
  update([setting("claude-worker-choice")]);
  ui.engineButton.click();
  assert.equal(find("Change model"), undefined);
  assert.match(dialog.textContent, /claude · installed/);
  assert.equal(find("claude"), undefined);
  update([choice], {settings:{rows:[{key:"marshal-model", lockedReason:"locked"}]}});
  assert.equal(find("Change model"), undefined);
  update([choice]);
  assert.match(dialog.textContent, /codex · current/);
  // The choice is made here, and a new snapshot leaves the typed text alone.
  update([choice], {settings:{rows:[{key:"marshal-choice", value:"gpt-6 high"}]}});
  find("Change model").click();
  const [model, effort] = dialog.querySelectorAll("input").slice(1);
  assert.deepEqual([model.value, effort.value, document.activeElement === model], ["gpt-6", "high", true]);
  assert.match(dialog.textContent, /next start of the Marshal chat/);
  assert.equal(find("Save and restart").hidden, true);
  const restart = {...setting("marshal-choice-restart"), attemptId:"first"};
  update([choice, restart]);
  assert.equal(find("Save and restart").hidden, false);
  model.type("two words");
  const save = () => dialog.querySelector("form").dispatchEvent({type:"submit", preventDefault() {}});
  save();
  assert.match(dialog.textContent, /without spaces/);
  model.type("gpt-7");
  const newer = {...choice, revision:5};
  update([newer]);
  assert.equal(find("Save and restart").hidden, true);
  assert.equal(model.value, "gpt-7");
  save();
  await tick();
  assert.deepEqual(changes, [[modes, "auto"], [newer, "gpt-7 high"]]);
  assert.equal(dialog.open, false);
  assert.equal(input.value, "draft");

  update([choice, restart]);
  ui.engineButton.click();
  find("Change model").click();
  const [nextModel, nextEffort] = dialog.querySelectorAll("input").slice(1);
  nextModel.type("gpt-7");
  nextEffort.type("low");
  dialog.querySelector("form").dispatchEvent({type:"submit", submitter:find("Save and restart"), preventDefault() {}});
  await tick();
  assert.deepEqual(changes.at(-1), [restart, "gpt-7 low"]);

  const css = read("functions.css");
  for (const pair of ["#14171c,#dfe5ec", "#09608f,#41b8ee", "#586070,#9ba0aa", "#fff,#181a1e"]) {
    assert.ok(css.includes("light-dark(" + pair + ")"));
  }
  for (const rule of ["border-radius:6px", "border-radius:4px", ":focus-visible", "min-height:44px",
    "calc(100vw - 24px)", "max-width:640px", "overflow-wrap:anywhere", "var(--mono)", "var(--sans)"]) {
    assert.ok(css.includes(rule), rule);
  }
  assert.doesNotMatch(css, /@import|url\(|@font-face/);
}
check().catch(error => { console.error(error); process.exitCode = 1; });
