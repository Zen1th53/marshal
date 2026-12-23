"use strict";
// What the page says when the owner comes back to it, and the notices of a
// hidden tab. The storage is the browser's: it outlives a page.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const test = require("node:test");
const read = name => fs.readFileSync(name, "utf8");

function visit(storage = new Map(), hidden = false) {
  const p = {told: [], events: {}};
  const elements = new Map();
  const make = () => ({hidden: true, textContent: "", attrs: {}, parts: {}, focus() { p.focused = this; },
    replaceChildren(...parts) { this.said = parts.map(x => x.textContent).join(""); },
    setAttribute(k, v) { this.attrs[k] = v; },
    querySelector(s) { return this.parts[s] ||= make(); }, querySelectorAll: () => [], click() {}});
  const get = id => { if (!elements.has(id)) elements.set(id, make()); return elements.get(id); };
  const document = {hidden, getElementById: get, createElement: make, addEventListener: (k, fn) => { p.events[k] = fn; }};
  const localStorage = storage ? {getItem: k => storage.get(k) ?? null, setItem: (k, v) => storage.set(k, v)} :
    {getItem() { throw new Error("denied"); }, setItem() { throw new Error("denied"); }};
  const location = {hash: "#console"};
  const context = vm.createContext({document, localStorage, location,
    notifyActivity: (kind, key) => p.told.push([kind, key])});
  vm.runInContext(read("page/console-return.js").replace(/^import .*$/m, "").replace("export ", "") + "\nglobalThis.update = update;", context);
  return Object.assign(p, {get, hash: () => location.hash, show: context.update,
    hide(value) { document.hidden = value; p.events.visibilitychange(); },
    summary: () => get("console-return").hidden ? "" : get("console-return").querySelector("span").textContent,
    news: () => get("console-news").hidden ? "" : get("console-news").querySelector("span").said,
    kinds: () => p.told.map(t => t[0]).join(" ")});
}
const at = "2026-01-01T12:00:00Z";
const frame = more => ({now: at, top: {project: "sample", version: "dev"}, currentRunId: "run", plan: {done: 0}, tasks: [], activity: [], ...more});
const merge = (text, when = at, more = {}) => ({kind: "merge", text, at: when, ...more});

test("two events of one second are two, and a replay is none", () => {
  const p = visit();
  p.show(frame({activity: [merge("order-1 merged")]}));
  assert.equal(p.summary(), "");
  p.hide(true);
  const two = frame({activity: [merge("order-2 merged"), {kind: "error", text: "A worker could not start", at}, merge("order-1 merged")]});
  p.show(two);
  assert.equal(p.kinds(), "done error");
  p.show(two); // the stream came back and says it all again
  p.show(two);
  assert.equal(p.told.length, 2);
  // One event more in the same row counts again.
  p.show(frame({activity: [merge("order-2 merged", at, {count: 2, last: at}), ...two.activity.slice(1)]}));
  assert.equal(p.kinds(), "done error done");
  assert.notEqual(p.told[0][1], p.told[2][1], "a notice of its own");
  assert.doesNotMatch(JSON.stringify(p.told), /order|worker|sample/);
});

test("the first look of a hidden tab tells nothing, and a short history stays quiet", () => {
  const p = visit(new Map(), true);
  p.show(frame({activity: [merge("order-1 merged")]}));
  assert.deepEqual(p.told, []);
  // Older rows can come into the window when it is read again.
  p.show(frame({activity: [merge("order-1 merged"), merge("order-0 merged", "2026-01-01T11:00:00Z")]}));
  p.show(frame({activity: undefined}));
  p.show(frame({activity: [{kind: "merge", text: "no time"}, {kind: "note", text: "x", at}]}));
  assert.deepEqual(p.told, []);
});

test("a reload finds the last visit, and another run or project does not", () => {
  const storage = new Map();
  visit(storage).show(frame());
  const later = frame({now: "2026-01-01T13:00:00Z", plan: {done: 2},
    tasks: [{id: "order-3", state: "waiting", note: "does not compile · your call"}, {id: "order-4", state: "waiting", note: "check failed · your call"}],
    activity: [{kind: "error", text: "order-3 build failed: x", at: "2026-01-01T12:30:00Z"}],
    console: {attention: {remaining: 0}}});
  const back = visit(storage);
  back.show(later);
  assert.equal(back.summary(), "While you were away: 2 tasks finished, 2 tasks failed, 1 decision waits.");
  // What no longer waits is not said any more.
  back.show({...later, console: {attention: undefined}});
  assert.equal(back.summary(), "While you were away: 2 tasks finished, 2 tasks failed.");
  back.get("console-return").querySelector("button").onclick();
  back.show(later);
  assert.equal(back.summary(), "", "said once");
  // The visit of one run says nothing of another.
  for (const more of [{currentRunId: "next"}, {top: {project: "other", version: "dev"}}]) {
    const p = visit(storage);
    p.show({...later, ...more});
    assert.equal(p.summary(), "");
  }
  assert.doesNotMatch([...storage].join(), /order-|sample|build failed/);
  // Damaged or missing records are no visit.
  for (const key of storage.keys()) storage.set(key, "{");
  const fresh = visit(storage);
  fresh.show(later);
  assert.equal(fresh.summary(), "");
});

test("what is not counted is not said", () => {
  const p = visit();
  p.show(frame({plan: undefined}));
  p.hide(true);
  p.show(frame({plan: undefined, console: {attention: {}}}));
  p.hide(false);
  assert.equal(p.summary(), "");
  assert.equal(p.get("console-inbox").hidden, true);
  p.show(frame({inbox: {count: 3}}));
  assert.equal(p.get("console-inbox").querySelector("span").textContent, 3);
});

test("news of a version is closed for that version only, for every project", () => {
  const storage = new Map(), note = "One press saves.",
    at = version => frame({top: {project: "sample", version, releaseNote: note}});
  const p = visit(storage);
  p.show(at("v2.0.0"));
  assert.equal(p.news(), "New in 2.0.0: One press saves.");
  p.get("console-news").querySelector("button").onclick();
  p.show(at("v2.0.0"));
  assert.equal(p.news(), "");
  p.show(at("v2.1.0"));
  assert.equal(p.news(), "New in 2.1.0: One press saves.");
  const other = visit(storage);
  other.show(frame({top: {project: "other", version: "v2.0.0", releaseNote: note}}));
  assert.equal(other.news(), "");
  other.show(at("dev"));
  assert.equal(other.news(), "");
});

test("a version without words about it shows no bar, and words that come later do", () => {
  const p = visit(), top = {project: "sample", version: "v2.0.0"};
  for (const releaseNote of [undefined, "", "  ", 5]) {
    p.show(frame({top: {...top, releaseNote}}));
    assert.equal(p.get("console-news").hidden, true);
  }
  p.show(frame({top: {...top, releaseNote: "One press saves."}}));
  assert.equal(p.news(), "New in 2.0.0: One press saves.");
});

test("Inbox with no card leads to the heading, never to an old address", () => {
  const p = visit();
  p.get("console-attention").querySelector = () => null;
  p.get("console-inbox").onclick();
  assert.equal(p.hash(), "#console");
  assert.ok(p.focused === p.get("console-lead"));
});

test("without storage the page works, for as long as it is open", () => {
  const p = visit(null);
  p.show(frame({top: {project: "sample", version: "v2.0.0", releaseNote: "One press saves."}}));
  assert.equal(p.news(), "New in 2.0.0: One press saves.");
  p.get("console-news").querySelector("button").onclick();
  assert.equal(p.news(), "");
  p.hide(true);
  p.show(frame({plan: {done: 1}, top: {project: "sample", version: "v2.0.0", releaseNote: "One press saves."}}));
  p.hide(false);
  assert.equal(p.summary(), "While you were away: 1 task finished.");
});

test("each kind of notice has its own switch, and sound is off until asked for", () => {
  const storage = new Map([["marshal-board-notify", "on"]]), notes = [];
  const document = {hidden: true}, location = {}, window = {focus() { window.focused = true; }};
  const context = vm.createContext({document, location, window,
    localStorage: {getItem: k => storage.get(k) ?? null},
    Notification: class { static permission = "granted"; constructor(title, options) { notes.push(Object.assign(this, {title}, options)); } close() { this.closed = true; } }});
  vm.runInContext(read("page/console-attention.js").replace(/^import .*$/gm, "").replace(/^export /gm, "") + "\nglobalThis.tell = notifyActivity;", context);
  context.tell("done", "a", "Work finished.");
  assert.deepEqual([notes[0].title, notes[0].body, notes[0].silent], ["Marshal", "Work finished.", true]);
  storage.set("marshal-board-notify-done", "off");
  context.tell("done", "b", "Work finished.");
  assert.equal(notes.length, 1);
  storage.set("marshal-board-notify-sound", "on");
  context.tell("error", "b", "An error was reported.");
  assert.equal(notes[1].silent, false);
  assert.notEqual(notes[0].tag, notes[1].tag);
  document.hidden = false;
  context.tell("error", "c", "x");
  document.hidden = true;
  context.Notification.permission = "denied";
  context.tell("error", "d", "x");
  assert.equal(notes.length, 2);
  notes[1].onclick();
  assert.deepEqual([window.focused, notes[1].closed, location.hash], [true, true, "#console/activity"]);
});
