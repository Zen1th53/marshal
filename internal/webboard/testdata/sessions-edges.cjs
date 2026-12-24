"use strict";
// The list of conversations, the notes to Marshal in Auto, and the panel of an
// architecture review that moves into the Console. A few elements stand in for
// the page.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const read = name => fs.readFileSync(name, "utf8");
const tick = () => new Promise(resolve => setImmediate(resolve));

class El {
  constructor(tag, cls, text) { Object.assign(this, {tag, className: cls || "", own: text || "", children: [], dataset: {}, attributes: {}, handlers: {}, disabled: false}); }
  set textContent(v) { this.own = v; this.children = []; }
  get textContent() { return this.own + this.children.map(c => c.textContent).join(""); }
  append(...nodes) { for (const n of nodes) { n.parent = this; this.children.push(n); } }
  replaceChildren(...nodes) { this.own = ""; this.children = []; this.append(...nodes); }
  replaceWith(node) { const all = this.parent.children; node.parent = this.parent; all[all.indexOf(this)] = node; }
  setAttribute(k, v) { this.attributes[k] = v; }
  addEventListener(type, f) { this.handlers[type] = f; }
  all(...tags) { return this.children.flatMap(c => [...(tags.includes(c.tag) ? [c] : []), ...c.all(...tags)]); }
  querySelectorAll(selector) { return this.all(...selector.split(", ")); }
  querySelector(selector) { return this.querySelectorAll(selector)[0] || null; }
  focus() { El.focused = this; }
  select() { El.focused = this; }
  showModal() { this.open = true; }
  close() { this.open = false; }
}

function sessions(answers, begin) {
  const create = new Function(read("page/console-sessions.js").replace("export function", "function").replace(/^import .*$/m, "const engineName = id => ({claude: 'Claude', codex: 'Codex'})[id] || id || '';") + "\nreturn createConsoleSessions;")();
  const asked = [], parent = new El("main"), make = (tag, cls, text) => new El(tag, cls, text);
  const button = (label, click) => Object.assign(new El("button", "", label), {click});
  const view = create(parent, make, button, body => { asked.push(body); return answers(body); }, begin);
  const dialog = parent.children[0];
  return {view, asked, dialog, status: () => dialog.children[1].textContent, names: () => dialog.children[2].all("button").map(b => b.textContent),
    press: name => dialog.children[2].all("button").find(b => b.textContent === name).click()};
}
const entries = [{id: "a", title: "Garden", provider: "Codex", back: true}, {id: "b", title: "Shed", provider: "Claude", pinned: true}, {id: "c", provider: "Claude", own: true}];

test("only the conversation on screen offers to go back, and an own one opens in the terminal", async () => {
  const p = sessions(async () => ({status: "done", sessions: entries, more: true}));
  p.view.open("a");
  await tick();
  assert.deepEqual(p.names(), ["Go back…", "Pin", "Rename", "Open with Claude", "Unpin", "Rename", "Pin", "Rename"]);
  assert.match(p.dialog.textContent, /GardenCodexCurrent/);
  assert.match(p.dialog.textContent, /Pinned · Shed/);
  assert.match(p.dialog.textContent, /Without a titleClaudeMarshal’s own\. It opens in Marshal’s window on the computer\./);
  assert.equal(p.status(), "Older conversations are not shown.");
});

test("one of another engine says so on its button, and a new conversation begins with one press", async () => {
  let begun = 0;
  const p = sessions(async () => ({status: "done", sessions: [{id: "a", title: "Garden", provider: "codex"}, {id: "b", title: "Shed", provider: "claude"}]}), () => () => { begun++; });
  p.view.open("a");
  await tick();
  assert.deepEqual(p.names(), ["Pin", "Rename", "Open with Claude", "Pin", "Rename", "New conversation"]);
  p.press("New conversation");
  assert.equal(begun, 1);
  assert.equal(p.dialog.open, false);
});

test("going back names the message, and closes the list only when it was done", async () => {
  let refuse = true;
  const p = sessions(async body => {
    if (body.action === "messages") return {status: "done", past: [{id: "m2", text: "second words"}, {id: "m3", text: "third words"}]};
    if (body.action === "back") return refuse ? {status: "refused", text: "The agent is still working."} : {status: "done"};
    return {status: "done", sessions: entries};
  });
  p.view.open("a");
  await tick();
  p.press("Go back…");
  await tick();
  assert.match(p.status(), /^Choose a message to go on from before it\. Files stay as they are/);
  assert.deepEqual(p.dialog.children[2].all("button").map(b => b.attributes["aria-label"]).slice(1), ["Go back to before: second words", "Go back to before: third words"]);
  const third = () => p.dialog.children[2].all("button")[2];
  third().click();
  await tick();
  assert.equal(p.status(), "The agent is still working.");
  assert.equal(p.dialog.open, true);
  assert.equal(third().disabled, false, "it can be tried again");
  refuse = false;
  third().click();
  await tick();
  assert.equal(p.dialog.open, false);
  assert.deepEqual(p.asked.at(-1), {action: "back", target: "a", message: "m3"});
});

test("a conversation with nothing to go back to says so and leads back to the list", async () => {
  const p = sessions(async body => body.action === "messages" ? {status: "done"} : {status: "done", sessions: entries});
  p.view.open("a");
  await tick();
  p.press("Go back…");
  await tick();
  assert.equal(p.status(), "This conversation has no message to go back to.");
  p.press("All conversations");
  await tick();
  assert.ok(p.names().includes("Open with Claude"));
});

test("a second press while Marshal answers does nothing, and a late answer draws nothing", async () => {
  const waiting = [];
  const p = sessions(() => new Promise(resolve => waiting.push(resolve)));
  p.view.open("a");
  waiting[0]({status: "done", sessions: entries});
  await tick();
  p.press("Open with Claude");
  assert.equal(p.status(), "Waiting for Marshal…");
  p.press("Unpin");
  assert.equal(p.asked.length, 2);
  p.view.close();
  p.view.open("b");
  waiting[1]({status: "refused", text: "a late refusal"});
  await tick();
  assert.equal(p.status(), "Waiting for Marshal…");
  waiting[2]({status: "done", sessions: entries.slice(1, 2)});
  await tick();
  assert.deepEqual(p.names(), ["Unpin", "Rename"]);
});

test("a new name is sent as typed, once, and Cancel sends nothing", async () => {
  const p = sessions(async () => ({status: "done", sessions: entries}));
  p.view.open("a");
  await tick();
  p.press("Rename");
  assert.equal(El.focused.value, "Garden");
  p.press("Cancel");
  assert.equal(p.asked.length, 1);
  p.press("Rename");
  const input = El.focused;
  input.value = "  Porch ";
  input.handlers.keydown({key: "Enter", isComposing: true});
  assert.equal(p.asked.length, 1, "the input method's own Enter");
  input.handlers.keydown({key: "Enter"});
  await tick();
  assert.deepEqual(p.asked.slice(1), [{action: "rename", target: "a", text: "Porch"}, {action: "sessions"}]);
});

test("a note goes as a chat command only where the Board offers one", () => {
  const source = read("page/console-auto-adapter.js");
  const route = new Function(source.slice(source.indexOf("const typedCommand"), source.indexOf("// board holds")).replace("export ", "") + "\nreturn autoNoteRoute;")();
  const cap = {op: "run/chat.send", token: "t", target: {kind: "run"}}, offers = c => ({act: {sayMax: 10}, settingsActions: {capabilities: [c]}});
  assert.equal(route("  ", offers(cap)).kind, "empty");
  assert.deepEqual(route(" hello ", offers(cap)), {kind: "command", cap, text: "hello"});
  assert.deepEqual(route("12345678901", offers(cap)), {kind: "too-long", max: 10});
  assert.equal(route("/goal x", offers(cap)).kind, "say", "an order to Marshal stays one");
  assert.equal(route("/goals x", offers(cap)).kind, "command");
  for (const other of [{...cap, token: ""}, {...cap, target: {kind: "task"}}, {...cap, op: "run/pause"}])
    assert.equal(route("hello", offers(other)).kind, "say");
  assert.equal(route("x".repeat(2000), null).kind, "say");
  assert.equal(route("x".repeat(2001), null).kind, "too-long");
});

test("a review that would load again moves only when its own view is opened", () => {
  const app = read("page/app.js"), from = app.indexOf("  function moveReview("), take = app.indexOf("  function takeReview(");
  const source = app.slice(from, app.indexOf("\n  }\n", take) + 5);
  const run = (safe, open) => {
    const moved = [], place = name => ({name, insertBefore(p) { p.parentNode = this; moved.push("reload"); }, ...(safe && {moveBefore(p) { p.parentNode = this; moved.push("kept"); }})});
    const board = place("board"), host = place("console"), panel = {parentNode: board}, ids = {"ar-review": panel, "console-parked": board};
    new Function("$", "consoleArchitecture", "architectureOpen", "arvTheme", "arvRenderAccept", "arvTellMirror",
      "let arvConsole, arvAccept;" + source + "\ntakeReview(); takeReview();")(id => ids[id], {reviewHost: host}, open, () => {}, () => {}, () => {});
    return [panel.parentNode.name, moved];
  };
  assert.deepEqual(run(true, false), ["console", ["kept"]]);
  assert.deepEqual(run(false, false), ["board", []]);
  assert.deepEqual(run(false, true), ["console", ["reload"]], "once, and not again when it is there");
});

test("the card's Build button follows the words, and only what the Board offers", () => {
  const page = read("page/console-attention.js"), at = page.indexOf("function runOffer(");
  const runOffer = new Function(page.slice(at, page.indexOf("\n}\n", at) + 3) + "\nreturn runOffer;")();
  const build = (taskId, more) => ({op: "manual/build", token: "t", taskId, runId: "R", target: {kind: "run", id: "R"}, ...more});
  const offer = (words, caps, run = "R", work = () => {}) => runOffer({act: {card: "c"}, settingsActions: {capabilities: caps}}, words, run, {work})?.label;
  for (const words of ["order-1 is ready to build", "order-1 was stopped. Build it again", "order-1: the build ended without a result."])
    assert.equal(offer(words, [build("order-1"), build("order-10")]), "Build order-1", words);
  assert.equal(offer("ready to build: order-1 and order-10", [build("order-1"), build("order-10")]), undefined, "two could be meant");
  assert.equal(offer("order-2 is ready to build", [build("order-1")]), undefined);
  assert.equal(offer("order-1 waits for your merge", [build("order-1")]), undefined);
  assert.equal(offer("order-1 is ready to build", [build("order-1", {token: ""})]), undefined);
  assert.equal(offer("order-1 is ready to build", [build("order-1")], "another"), undefined);
  assert.equal(offer("order-1 is ready to build", [build("order-1")], "R", null), undefined);
});
