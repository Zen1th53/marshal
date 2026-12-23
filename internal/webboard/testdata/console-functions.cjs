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
  click(detail = 1) { if (!this.disabled) this.dispatchEvent({type:"click", detail}); }
  focus() { document.activeElement = this; }
  showModal() { assert.ok(!this.open); this.open = true; }
  close() { this.open = false; }
}
const strays = [];
const document = {addEventListener(type, fn) { strays.push(fn); }, removeEventListener(type, fn) { strays.splice(strays.indexOf(fn), 1); }, createElement: tag => new Element(tag), createElementNS: (_, tag) => new Element(tag)};
const read = file => fs.readFileSync("page/console-" + file, "utf8");
const context = {document, setTimeout() {}, Event:class { constructor(type) { this.type = type; } }};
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
const calls = [], chat = [], changes = [], pressed = [];
let receipt = () => ({accepted:true});
const state = {send(text) { chat.push(text); return {accepted:true}; }};
const actions = {
  work(cap, payload, line) { calls.push({cap, payload, line}); return receipt(); },
  press(cap, payload, button) { pressed.push({cap, payload, button}); },
  choose(cap, value) { changes.push([cap, value]); },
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
  // One press on an entry does it, once, and leaves the message box alone.
  trigger.focus();
  trigger.click();
  find("Build").click(2);
  assert.equal(pressed.length, 0, "the second click of a double-click chooses nothing");
  const build = find("Build");
  build.click();
  build.click(2);
  assert.deepEqual([pressed.length, pressed[0].cap, dialog.open, input.value], [1, work[0], false, "literal ?"]);
  assert.equal(calls.length, 0);
  // The page below the list does not get that second click either.
  let eaten = 0;
  const stray = detail => strays.at(-1)({detail, preventDefault() { eaten++; }, stopPropagation() { eaten++; }});
  stray(1);
  assert.equal(eaten, 0);
  stray(2);
  assert.equal(eaten, 2);
  input.key("Enter");
  await tick();
  assert.deepEqual(chat, ["literal ?"]);

  for (const [i, verb] of ["build", "review", "merge", "return"].entries()) {
    const prefix = "/marshal " + verb + " ";
    const note = verb === "return" ? " fix  both\nlines?" : "";
    const before = calls.length, done = pressed.length;
    for (const target of ["T2", "run-a/T2"]) {
      input.type(prefix + target + note);
      input.key("Enter");
      await tick();
      assert.equal(input.value, "");
    }
    assert.equal(calls.length, before + 2);
    for (const call of calls.slice(before)) {
      assert.equal(call.cap, work[i]);
      assert.deepEqual({...call.payload}, note ? {reason:note.trim()} : {});
    }
    input.type("half a thought");
    assert.equal(input.key("K", {metaKey:true}), true);
    assert.doesNotMatch(dialog.textContent, /\/marshal|Commands|Terminal only/);
    filter.type(verb);
    filter.key("Enter");
    if (note) {
      const field = dialog.querySelector("textarea"), go = find("Return the task");
      assert.equal(document.activeElement, field);
      go.click();
      assert.equal(pressed.length, done, "an empty note is not sent");
      field.type(" fix  both\nlines? ");
      update([{...work[i], token:"renewed", revision:8}]);
      assert.equal(dialog.querySelector("textarea"), field, "what is typed outlives a frame");
      update([]);
      assert.ok(go.disabled);
      assert.match(dialog.textContent, /cannot be done now\. Your words stay here/);
      ui.update({}, state, actions);
      assert.ok(dialog.open, "a lost connection keeps the words");
      update([{...work[i], attemptId:"another"}]);
      assert.ok(go.disabled, "the note was meant for the hand-in before this one");
      const renewed = {...work[i], token:"renewed", revision:8};
      update([renewed]);
      assert.equal(field.key("Enter", {shiftKey:true}), false);
      go.click(2);
      assert.equal(pressed.length, done);
      field.key("Enter");
      assert.equal(pressed.at(-1).cap, renewed);
      update();
    } else assert.equal(pressed.at(-1).cap, work[i]);
    assert.equal(pressed.length, done + 1);
    assert.deepEqual({...pressed.at(-1).payload}, note ? {reason:"fix  both\nlines?"} : {});
    assert.deepEqual([dialog.open, input.value], [false, "half a thought"]);
    input.type("");
  }

  let finish;
  receipt = () => new Promise(resolve => { finish = resolve; });
  input.type("/marshal review run-a/T2");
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
  assert.equal(pressed.at(-1).cap, checkRun);
  assert.equal(calls.length, last + 1);
  input.type("/marshal close");
  input.key("Enter");
  await tick();
  assert.deepEqual([calls.length, chat.slice(said)], [last + 1, ["/marshal close"]]);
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
  assert.equal(input.value, "");
  assert.equal(calls.length, 12);
  input.type("draft");

  // The steps before the first task, as the Board offers them in Manual.
  const goal = {op:"manual/goal", revision:0, attemptId:"b", target:{kind:"project", id:"demo"}};
  const planning = ["goal", "architecture", "plan", "tasks", "tasks.import", "use-plan"].map(op => ({...goal, op:"manual/" + op, target:{kind:"goal", id:"g"}}));
  const approve = {op:"manual/approve", revision:2, runId:"run-a", attemptId:"b", target:{kind:"run", id:"run-a"}};
  update([goal, ...planning.slice(1), approve]);
  trigger.click();
  assert.deepEqual(dialog.querySelectorAll("button").map(b => b.text).slice(1, 8), ["Save the goal", "Write the requirements and the design",
    "Draw the architecture", "Prepare the tasks", "Import the published tasks", "Approve the plan", "Use the approved plan"]);
  for (const [name, cap] of [["Prepare the tasks", planning[3]], ["Use the approved", planning[5]], ["Approve", approve]]) {
    if (!dialog.open) trigger.click();
    find(name).click();
    assert.equal(pressed.at(-1).cap, cap);
    assert.deepEqual({...pressed.at(-1).payload}, {});
  }
  trigger.click();
  find("Save the goal").click();
  dialog.querySelector("textarea").type("A tide table");
  find("Save the goal").click();
  assert.equal(pressed.at(-1).cap, goal);
  assert.deepEqual({...pressed.at(-1).payload}, {text:"A tide table"});
  assert.equal(input.value, "draft");
  update([goal], {top:{workMode:"auto"}});
  assert.equal(trigger.hidden, true);
  // Alone they do not open a box that has no chat.
  ui.update({...frame, settingsActions:{projectId:"demo", capabilities:[goal]}}, {}, actions);
  assert.equal(input.readOnly, true);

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

  assert.equal(ui.engineButton, undefined);

  const css = read("functions.css");
  for (const token of ["text", "accent", "muted", "panel-2"]) {
    assert.ok(css.includes("var(--" + token + ")"), token);
  }
  for (const rule of ["var(--radius-lg)", "var(--radius-md)", ":focus-visible", "min-height:44px",
    "calc(100vw - 24px)", "max-width:640px", "overflow-wrap:anywhere", "var(--mono)", "var(--sans)"]) {
    assert.ok(css.includes(rule), rule);
  }
  assert.doesNotMatch(css, /@import|url\(|@font-face/);
}
check().catch(error => { console.error(error); process.exitCode = 1; });
