"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

// Model the DOM operations the transcript uses. Moving a focused subtree
// loses focus, replacing a selected node or its characters collapses that
// selection, and live-region writes are logged to detect duplicate announcements.
let selected;
let reflow = 1;
class Text {
  constructor(data) { this.data = data; }
  get textContent() { return this.data; }
  replaceData(start, length, value) {
    if (selected?.node === this && start < selected.end) selected = null;
    this.data = this.data.slice(0, start) + value + this.data.slice(start + length);
  }
}
class Element {
  constructor(tag) {
    this.tag = tag;
    this.children = [];
    this.attrs = {};
    this.events = {};
    this.writes = [];
    this.clientHeight = 80;
    this.offset = 0;
    this.classes = new Set();
    this.classList = {toggle: (c, on) => on ? this.classes.add(c) : this.classes.delete(c)};
  }
  set innerHTML(_) { assert.fail("used HTML rendering"); }
  get textContent() { return this.children.map(c => c.textContent).join(""); }
  set textContent(value) {
    if (selected && this.contains(selected.node)) selected = null;
    this.writes.push(value);
    this.children = [];
    this.append(new Text(value));
  }
  get firstChild() { return this.children[0] || null; }
  get nextSibling() {
    const all = this.parentNode.children;
    return all[all.indexOf(this) + 1] || null;
  }
  getAttribute(k) { return this.attrs[k] ?? null; }
  setAttribute(k, v) { this.attrs[k] = v; }
  addEventListener(k, fn) { this.events[k] = fn; }
  removeEventListener(k) { delete this.events[k]; }
  removeAttribute(k) { delete this.attrs[k]; }
  focus() { document.activeElement = this; }
  key(k) {
    assert.equal(document.activeElement, this);
    assert.equal(this.tag, "button");
    assert.equal(this.type, "button");
    if (k === "Enter" || k === " ") this.events.click();
  }
  contains(node) {
    for (; node; node = node.parentNode) if (node === this) return true;
    return false;
  }
  append(...nodes) { for (const n of nodes) this.insertBefore(n, null); }
  insertBefore(n, before) {
    if (n.parentNode) n.remove();
    this.children.splice(before ? this.children.indexOf(before) : this.children.length, 0, n);
    n.parentNode = this;
  }
  remove() {
    if (this.contains(document.activeElement)) document.activeElement = null;
    if (selected && this.contains(selected.node)) selected = null;
    const all = this.parentNode.children;
    all.splice(all.indexOf(this), 1);
    this.parentNode = null;
  }
  visibleText() {
    if (this.hidden) return "";
    return this.children.map(c => c instanceof Element ? c.visibleText() : c.textContent).join("");
  }
  get height() { return 20 + 20 * reflow * this.visibleText().split("\n").length; }
  get scrollHeight() { return this.firstChild.firstChild.children.reduce((h, n) => h + n.height, 0); }
  get scrollTop() { return this.offset; }
  set scrollTop(n) { this.offset = Math.max(0, Math.min(n, Math.max(0, this.scrollHeight - this.clientHeight))); }
  getBoundingClientRect() {
    if (this.tag !== "li") return {top: 0};
    let top = -this.parentNode.parentNode.parentNode.scrollTop;
    for (const row of this.parentNode.children) {
      if (row === this) break;
      top += row.height;
    }
    return {top, bottom: top + this.height};
  }
}
const document = {createElement: tag => new Element(tag), createTextNode: s => new Text(s)};
const observers = [];
class ResizeObserver {
  constructor(cb) {
    this.cb = cb;
    this.targets = [];
    observers.push(this);
  }
  observe(el) { this.targets.push(el); }
  disconnect() { this.disconnected = true; }
}
const script = fs.readFileSync("page/console-thread.js", "utf8");
const {element, update, dispose} = vm.runInNewContext(script + "\ncreateConsoleThread()", {document, ResizeObserver});
const [notice, viewport, jump, live] = element.children;
const list = viewport.firstChild.firstChild;

function resizeViewport(clientHeight, nextReflow = reflow, fireObserver = true) {
  viewport.clientHeight = clientHeight;
  reflow = nextReflow;
  const max = Math.max(0, viewport.scrollHeight - viewport.clientHeight);
  if (viewport.offset > max) {
    viewport.offset = max;
    viewport.events.scroll();
  }
  if (fireObserver) {
    for (const obs of observers) obs.cb();
  }
}

assert.equal(list.attrs.role, "log");
assert.equal(list.attrs["aria-label"], "Conversation");
assert.equal(list.attrs["aria-live"], "off");
assert.equal(list.attrs["aria-busy"], "false");
assert.equal(live.attrs.role, "status");
assert.equal(live.attrs["aria-live"], "polite");
assert.equal(live.attrs["aria-atomic"], "true");
assert.equal(live.writes.length, 0);
assert.ok(observers.length === 1 && observers[0].targets.includes(viewport) && observers[0].targets.includes(list));

const injection = "<img src=x onerror=alert(1)> [link](javascript:void(0))";
const tool = {id: "9007199254740993", kind: "tool_use", text: injection, state: "running",
  arguments: "private-args", output: "private-output", duration: "private-duration"};
const reply = {id: "9007199254740992", kind: "text", text: "hello", state: "streaming"};
const turn = {id: "private-turn", state: "running", prompt: injection, blocks: [
  reply, tool, {kind: "diagnostic", text: "private-error"}, {id: "4", kind: "text", text: injection, state: "complete"}
]};
const older = {id: "older", state: "complete", prompt: "Earlier"};
const snapshot = {available: true, turns: [older, turn]};
update(snapshot);
assert.equal(list.children.length, 5);
const [, prompt, message, fold, final] = list.children;
assert.equal(prompt.children[1].textContent, injection);
assert.equal(final.children[1].textContent, injection);
assert.equal(message.classes.has("ct-streaming"), true);
assert.equal(list.attrs["aria-busy"], "true");
assert.equal(prompt.children[0].children[1].attrs.role, undefined);
assert.equal(message.children[0].children[1].attrs.role, undefined);
assert.equal(live.writes.length, 1);
assert.ok(live.textContent.includes("Tool " + injection + ": Running"));
assert.ok(live.textContent.includes("Marshal: " + injection));
assert.ok(!live.textContent.includes("hello"));
assert.ok(jump.hidden);
assert.equal(viewport.scrollTop, viewport.scrollHeight - viewport.clientHeight);
const [button, detail] = fold.children;
assert.equal(button.children[1].attrs.role, undefined);
assert.equal(button.attrs["aria-expanded"], "false");
assert.ok(detail.hidden);
button.focus();
button.key("Enter");
assert.equal(button.attrs["aria-expanded"], "true");
assert.equal(detail.hidden, false);
assert.ok(detail.textContent.includes(injection));
assert.equal(live.writes.length, 1);
assert.doesNotMatch(JSON.stringify(element, (k, v) => k === "parentNode" ? undefined : v), /private-|9007199/);

const text = message.children[1].firstChild;
selected = {node: text, end: 4};
viewport.scrollTop = 85;
viewport.events.scroll();
assert.equal(jump.hidden, false);
const top = message.getBoundingClientRect().top;
older.prompt += "\nmore";
reply.text += "\nhello";
update(snapshot);
update(structuredClone(snapshot));
assert.equal(live.writes.length, 1);
assert.equal(text.data, "hello\nhello");
assert.equal(message.getBoundingClientRect().top, top);
assert.equal(list.children.length, 5);
assert.equal(list.children[2], message);
assert.equal(message.children[1].firstChild, text);
assert.equal(selected.node, text);
assert.equal(document.activeElement, button);
assert.equal(detail.hidden, false);

// Selection inside an expanded tool's name survives outcome transitions.
const detailName = detail.children[1];
assert.equal(detailName.data, injection);
selected = {node: detailName, end: 10};

snapshot.turns.shift();
snapshot.truncated = true;
snapshot.resync = true;
update(snapshot);
assert.match(notice.textContent, /missing.*shortened/);
assert.equal(notice.attrs.role, "status");
assert.equal(list.attrs["aria-busy"], "false");
// The tool's earlier Running statement is obsolete after the gap.
assert.equal(live.writes.length, 2);
assert.equal(live.textContent, "");
assert.equal(message.getBoundingClientRect().top, top);
assert.equal(message.classes.has("ct-streaming"), false);
assert.match(button.textContent, /Outcome unavailable/);
assert.match(detail.textContent, /Outcome\nOutcome unavailable/);
assert.equal(detail.children[1], detailName);
assert.equal(selected.node, detailName);
assert.equal(document.activeElement, button);

snapshot.resync = false;
tool.state = "private-unknown";
update(snapshot);
assert.doesNotMatch(button.textContent, /private-|Complete/);
assert.match(button.textContent, /Outcome unavailable/);
assert.equal(selected.node, detailName);
assert.equal(live.writes.length, 3);
assert.ok(live.textContent.includes("Tool " + injection + ": Outcome unavailable"));
assert.doesNotMatch(live.textContent, /private-/);

tool.state = "failed";
update(snapshot);
assert.equal(selected.node, detailName);
assert.equal(detail.children[1], detailName);
assert.match(detail.textContent, /Outcome\nFailed/);
assert.equal(live.writes.length, 4);
assert.ok(live.textContent.includes("Tool " + injection + ": Failed"));

tool.state = "complete";
update(snapshot);
assert.equal(selected.node, detailName);
assert.equal(detail.children[1], detailName);
assert.match(detail.textContent, /Outcome\nComplete/);
assert.equal(live.writes.length, 5);
assert.ok(live.textContent.includes("Tool " + injection + ": Complete"));

button.key(" ");
assert.ok(detail.hidden);
assert.equal(live.writes.length, 5);

jump.focus();
jump.key("Enter");
assert.ok(jump.hidden);
assert.equal(document.activeElement, viewport);
selected = {node: text, end: 4};
reply.text = "hello corrected\nfinal\nanswer";
reply.state = "complete";
tool.state = "failed";
turn.state = "complete";
update(snapshot);
assert.equal(text.data, reply.text);
assert.equal(selected.node, text);
assert.equal(viewport.scrollTop, viewport.scrollHeight - viewport.clientHeight);
assert.match(button.textContent, /Failed/);
assert.equal(list.attrs["aria-busy"], "false");
assert.equal(live.writes.length, 6);
assert.ok(live.textContent.includes("Marshal: " + reply.text));
assert.ok(live.textContent.includes("Tool " + injection + ": Failed"));

// Replay of identical snapshot produces no duplicate announcements.
update(structuredClone(snapshot));
assert.equal(live.writes.length, 6);

// Newly appended streaming reply (same final text on completion),
// newly appended tool (running -> complete), distinct duplicate tool name,
// and reconnect replay without duplicate announcements.
const liveReply = {id: "10", kind: "text", text: "streamed once", state: "streaming"};
const liveTool = {id: "11", kind: "tool_use", text: "read_file", state: "running"};
const followTurn = {id: "t2", state: "running", prompt: "Check", blocks: [liveReply, liveTool]};
snapshot.turns.push(followTurn);
update(snapshot);
assert.equal(list.attrs["aria-busy"], "true");
assert.equal(live.writes.length, 7);
assert.equal(live.textContent, "Tool read_file: Running");

// Additional streaming update with no completion stays silent.
liveReply.text = "streamed once, settled";
update(snapshot);
update(structuredClone(snapshot));
assert.equal(live.writes.length, 7);

// Completing with unchanged final text still announces the reply once.
liveReply.state = "complete";
liveTool.state = "complete";
followTurn.state = "complete";
update(snapshot);
assert.equal(list.attrs["aria-busy"], "false");
assert.equal(live.writes.length, 8);
assert.equal(live.textContent, "Marshal: streamed once, settled. Tool read_file: Complete");

// Replay stays silent.
update(structuredClone(snapshot));
assert.equal(live.writes.length, 8);

// A second distinct tool with the same name and outcome still triggers a new write.
followTurn.blocks.push({id: "12", kind: "tool_use", text: "read_file", state: "complete"});
update(snapshot);
assert.equal(live.writes.length, 9);
assert.equal(live.textContent.trim(), "Tool read_file: Complete");
const prevLive = live.textContent;
followTurn.blocks.push({id: "13", kind: "tool_use", text: "read_file", state: "complete"});
update(snapshot);
assert.equal(live.writes.length, 10);
assert.notEqual(live.textContent, prevLive);
assert.equal(live.textContent.trim(), "Tool read_file: Complete");

// Shrinking and widening viewport while following and while manually scrolled.
assert.ok(jump.hidden);
assert.equal(viewport.scrollTop, viewport.scrollHeight - viewport.clientHeight);

// Shrink viewport and increase reflow while following: stays pinned to tail.
resizeViewport(40, 2, true);
assert.equal(viewport.scrollTop, viewport.scrollHeight - viewport.clientHeight);
assert.ok(jump.hidden);

// Shrink without observer firing yet: next update still follows rather than treating as manual scroll.
resizeViewport(30, 3, false);
assert.ok(viewport.scrollTop < viewport.scrollHeight - viewport.clientHeight);
followTurn.blocks.push({id: "14", kind: "text", text: "tail after shrink", state: "complete"});
update(snapshot);
assert.equal(viewport.scrollTop, viewport.scrollHeight - viewport.clientHeight);
assert.ok(jump.hidden);

// Widen viewport and reduce reflow while following (browser clamps scrollTop and fires scroll): still follows.
resizeViewport(120, 1, true);
assert.equal(viewport.scrollTop, viewport.scrollHeight - viewport.clientHeight);
assert.ok(jump.hidden);
followTurn.blocks.push({id: "15", kind: "text", text: "tail after widen", state: "complete"});
update(snapshot);
assert.equal(viewport.scrollTop, viewport.scrollHeight - viewport.clientHeight);
assert.ok(jump.hidden);

// Manually scroll up, then shrink viewport: stays manually scrolled and jump remains visible.
viewport.scrollTop = 40;
viewport.events.scroll();
assert.equal(jump.hidden, false);
resizeViewport(50, 2, true);
assert.equal(viewport.scrollTop, 40);
assert.equal(jump.hidden, false);
const manualAnchor = list.children[1];
const manualTop = manualAnchor.getBoundingClientRect().top;
followTurn.blocks.push({id: "16", kind: "text", text: "below manual fold", state: "complete"});
update(snapshot);
assert.equal(manualAnchor.getBoundingClientRect().top, manualTop);
assert.equal(jump.hidden, false);

// Partial widen while manually scrolled: stays manually scrolled, jump remains visible.
resizeViewport(90, 1, true);
assert.equal(viewport.scrollTop, 40);
assert.equal(jump.hidden, false);

// Full widen while manually scrolled (everything fits, scrollTop clamps to 0):
// jump hides and releases focus to viewport, while manual intent survives re-shrinking.
jump.focus();
resizeViewport(2000, 1, true);
assert.equal(viewport.scrollTop, 0);
assert.ok(jump.hidden);
assert.equal(document.activeElement, viewport);

resizeViewport(60, 1, true);
assert.equal(viewport.scrollTop, 0);
assert.equal(jump.hidden, false);
followTurn.blocks.push({id: "17", kind: "text", text: "still not stolen", state: "complete"});
update(snapshot);
assert.equal(viewport.scrollTop, 0);
assert.equal(jump.hidden, false);

// Scrolling down to the end by hand resumes automatic following.
viewport.scrollTop = viewport.scrollHeight - viewport.clientHeight;
viewport.events.scroll();
assert.ok(jump.hidden);
followTurn.blocks.push({id: "18", kind: "text", text: "following resumed", state: "complete"});
update(snapshot);
assert.equal(viewport.scrollTop, viewport.scrollHeight - viewport.clientHeight);
assert.ok(jump.hidden);

// A manual scroll whose event is still queued when a streaming update
// arrives keeps its position; the late event does not resume following.
const streamTail = {id: "19", kind: "text", text: "streaming tail", state: "streaming"};
followTurn.blocks.push(streamTail);
update(snapshot);
assert.equal(viewport.scrollTop, viewport.scrollHeight - viewport.clientHeight);
const raceTop = viewport.scrollTop - 30;
assert.ok(raceTop > 0);
viewport.offset = raceTop;
streamTail.text += "\nmore\nlines";
update(snapshot);
assert.equal(viewport.scrollTop, raceTop);
assert.equal(jump.hidden, false);
viewport.events.scroll();
assert.equal(viewport.scrollTop, raceTop);
assert.equal(jump.hidden, false);
streamTail.text += "\nagain";
update(snapshot);
assert.equal(viewport.scrollTop, raceTop);
assert.equal(jump.hidden, false);
jump.focus();
jump.key("Enter");
assert.ok(jump.hidden);
streamTail.state = "complete";
update(snapshot);
assert.equal(viewport.scrollTop, viewport.scrollHeight - viewport.clientHeight);

// Fallback when ResizeObserver is unavailable uses window resize, and
// disposing a session view releases that listener.
{
  const resizeListeners = new Set();
  const win = {
    addEventListener: (k, fn) => { if (k === "resize") resizeListeners.add(fn); },
    removeEventListener: (k, fn) => { if (k === "resize") resizeListeners.delete(fn); },
  };
  const winEvents = {resize: () => { for (const fn of [...resizeListeners]) fn(); }};
  const fallback = vm.runInNewContext(script + "\ncreateConsoleThread()", {document, window: win});
  const [, fViewport, fJump] = fallback.element.children;
  fallback.update(structuredClone(snapshot));
  assert.equal(fViewport.scrollTop, fViewport.scrollHeight - fViewport.clientHeight);
  assert.ok(fJump.hidden);
  fViewport.clientHeight = 35;
  assert.ok(fViewport.scrollTop < fViewport.scrollHeight - fViewport.clientHeight);
  winEvents.resize();
  assert.equal(fViewport.scrollTop, fViewport.scrollHeight - fViewport.clientHeight);
  assert.ok(fJump.hidden);
  assert.equal(resizeListeners.size, 1);
  fallback.dispose();
  assert.equal(resizeListeners.size, 0);
  for (let i = 0; i < 3; i++) {
    const view = vm.runInNewContext(script + "\ncreateConsoleThread()", {document, window: win});
    view.update(structuredClone(snapshot));
    assert.equal(resizeListeners.size, 1);
    view.dispose();
    view.dispose();
    assert.equal(resizeListeners.size, 0);
  }
}

for (const state of ["queued", "running", "refused", "interrupted", "failed", "unavailable"]) {
  turn.state = state;
  update(snapshot);
  assert.ok(prompt.textContent.toLowerCase().includes(state));
}

// Reconnect replay after unavailable does not re-announce already settled rows.
const writesBeforeDisconnect = live.writes.length;
button.focus();
update({available: false});
assert.equal(document.activeElement, viewport);
assert.equal(list.children.length, 0);
assert.equal(list.attrs["aria-busy"], "false");
assert.match(notice.textContent, /cannot be shown now/);
// The last statement described rows that are gone.
assert.equal(live.writes.length, writesBeforeDisconnect + 1);
assert.equal(live.textContent, "");
update(structuredClone(snapshot));
assert.equal(live.writes.length, writesBeforeDisconnect + 1);
assert.equal(live.textContent, "");
assert.doesNotMatch(JSON.stringify(element, (k, v) => k === "parentNode" ? undefined : v), /private-|9007199/);

// A proposal-only reply is projected as an empty complete text block while
// the turn is still running. It gets no row and announces no completion.
{
  const view = vm.runInNewContext(script + "\ncreateConsoleThread()", {document, ResizeObserver});
  const [, pViewport, , pLive] = view.element.children;
  const pList = pViewport.firstChild.firstChild;
  const proposal = {available: true, turns: [{id: "p", state: "running", prompt: "Plan the change",
    blocks: [{id: "2", kind: "text", text: "", state: "complete"}]}]};
  view.update(proposal);
  assert.equal(pList.children.length, 1);
  assert.equal(pLive.writes.length, 0);
  proposal.turns[0].blocks.push({id: "3", kind: "tool_use", text: "read_file", state: "running"});
  view.update(proposal);
  assert.equal(pList.children.length, 2);
  assert.equal(pLive.textContent, "Tool read_file: Running");
  assert.doesNotMatch(pLive.writes.join("\n"), /Marshal/);
  view.dispose();
}

// Inline code in a reply is code. The rest of the text, the prompt and what
// a screen reader hears stay as written.
{
  Text.prototype.remove = Element.prototype.remove;
  Text.prototype.contains = function (n) { return n === this; };
  const view = vm.runInNewContext(script + "\ncreateConsoleThread()", {document, ResizeObserver});
  const [, cViewport, , cLive] = view.element.children;
  const block = {id: "1", kind: "text", text: "Run `go te", state: "streaming"};
  const chat = {available: true, turns: [{id: "c", state: "running", prompt: "see `app.js`", blocks: [block]}]};
  view.update(chat);
  const [prompt, answer] = cViewport.firstChild.firstChild.children.map(row => row.children[1]);
  const shape = () => answer.children.map(n => (n.tag === "code" ? "<" + n.textContent + ">" : n.textContent));
  assert.equal(prompt.textContent, "see `app.js`");
  assert.deepEqual(shape(), ["Run `go te"]);
  const start = answer.firstChild;
  block.text = "Run `go test ./...` first, then `x";
  view.update(chat);
  assert.deepEqual(shape(), ["Run ", "<go test ./...>", " first, then `x"]);
  assert.equal(answer.firstChild, start, "the unchanged start was rebuilt");
  block.text = "Run `go test ./...` first, then `x`.\n```\nlet a = `b`;\n```\n``c`` and a ` alone";
  block.state = "complete";
  view.update(chat);
  assert.deepEqual(shape(), ["Run ", "<go test ./...>", " first, then ", "<x>", ".", "let a = `b`;", "<c>", " and a ` alone"]);
  assert.equal(answer.children[1].className, "ct-code");
  assert.equal(cLive.textContent, "Marshal: " + block.text);
  block.text = "plain";
  view.update(chat);
  assert.deepEqual(shape(), ["plain"]);
  view.dispose();
}

// Only a turn sent from this page has a clock. It runs from the send time,
// stops with the reply, and never states a time the page did not see.
function timed(first) {
  const env = {document, ResizeObserver, now: 1000000, ticks: new Map(), ids: 0};
  env.Date = {now: () => env.now};
  env.setInterval = (fn, ms) => { assert.equal(ms, 1000); env.ticks.set(++env.ids, fn); return env.ids; };
  env.clearInterval = id => { assert.ok(env.ticks.delete(id)); };
  const view = vm.runInNewContext(script + "\ncreateConsoleThread()", env);
  const rows = view.element.children[1].firstChild.firstChild;
  const turns = [];
  const at = {...view, env, turns, live: view.element.children[3],
    show: (extra = {}) => view.update({available: true, turns, ...extra}),
    pass(seconds) { env.now += seconds * 1000; for (const fn of [...env.ticks.values()]) fn(); },
    times: () => rows.children.filter(r => r.className === "ct-time").map(r => r.children.find(c => c.className === "ct-said").textContent)};
  if (first) turns.push(first);
  return at;
}
const say = (id, prompt, state = "running") => ({id, prompt, state});
{
  const t = timed(say("old", "go on", "complete"));
  t.show();
  t.pass(60);
  assert.deepEqual(t.times(), [], "a turn from before a reload has no time");
  t.sent("  go\n on ");
  t.pass(3);
  t.show();
  assert.equal(t.env.ticks.size, 0, "nothing to count before the reply");
  const mine = say("mine", "go on", "queued");
  t.turns.push(mine);
  t.show();
  assert.deepEqual(t.times(), []);
  mine.state = "running";
  t.show();
  assert.deepEqual(t.times(), ["Working 00:03"], "counted from the send, not from the first frame");
  t.pass(4);
  assert.deepEqual(t.times(), ["Working 00:07"]);
  mine.blocks = [{id: "1", kind: "text", text: "Hi", state: "streaming"}];
  t.show();
  t.show();
  assert.equal(t.env.ticks.size, 1, "one timer, however many frames");
  t.pass(58);
  assert.deepEqual(t.times(), ["Working 01:05"]);
  t.pass(3600);
  assert.deepEqual(t.times(), ["Working 1:01:05"]);
  mine.state = mine.blocks[0].state = "complete";
  t.show();
  assert.equal(t.env.ticks.size, 0);
  t.pass(30);
  t.show();
  assert.deepEqual(t.times(), ["Took 1:01:05"]);
  assert.doesNotMatch(t.live.writes.join(), /Working|Took/, "a clock is not read aloud");
  // A later reply does not touch it, and its own failure is timed as well.
  t.sent("next");
  t.turns.push(say("next", "next"));
  t.show();
  t.pass(2);
  t.turns.at(-1).state = "failed";
  t.show();
  assert.deepEqual(t.times(), ["Took 1:01:05", "The engine stopped before it was done. Send your message again.", "Took 00:02"]);
  t.turns.shift();
  t.turns.shift();
  t.show();
  assert.deepEqual(t.times(), ["The engine stopped before it was done. Send your message again.", "Took 00:02"]);
}
{
  // The first message of a chat, before any conversation exists.
  const t = timed();
  t.show({available: false});
  t.sent("hello");
  t.show({available: false});
  t.pass(5);
  t.turns.push(say("a", "hello", "complete"), say("b", "hello"));
  t.show();
  assert.deepEqual(t.times(), ["Working 00:05"]);
  t.dispose();
  assert.equal(t.env.ticks.size, 0, "disposal left a timer");
}
{
  // Not taken, somebody else's turn, or masked words: no time.
  const t = timed(say("old", "x", "complete"));
  t.show();
  t.sent("mine")();
  t.turns.push(say("1", "mine"));
  t.show();
  t.sent("mine");
  t.turns.push(say("2", "from the terminal", "complete"), say("3", "mine"));
  t.show();
  t.sent("token secret");
  t.turns.push(say("4", "token ***"));
  t.show();
  assert.deepEqual(t.times(), []);
  // A message that never became a turn does not cost the next one its time.
  t.sent("a step");
  t.pass(100);
  t.sent("plain");
  t.pass(1);
  t.turns.push(say("5", "plain", "complete"));
  t.show();
  assert.deepEqual(t.times(), ["Took 00:01"]);
  t.turns.pop();
  t.show();
  // The same words twice, the first still missing: either could be it.
  t.sent("again");
  t.pass(100);
  t.sent("again")();
  t.turns.push(say("6", "again"));
  t.show();
  assert.deepEqual(t.times(), []);
  // Refused, or an outcome that is not known.
  for (const state of ["refused", "unavailable"]) {
    t.sent(state);
    t.turns.push(say(state, state));
    t.show();
    assert.equal(t.times().length, 1);
    t.turns.at(-1).state = state;
    t.show();
    assert.deepEqual(t.times(), []);
  }
}
{
  // A notice of Marshal starts a turn between two messages of the owner: it has
  // no clock, and both messages keep theirs.
  const t = timed(say("old", "x", "complete"));
  t.show();
  t.sent("one");
  t.sent("two");
  t.pass(2);
  t.turns.push(say("1", "one"));
  t.show();
  t.turns.at(-1).state = "complete";
  t.turns.push({id: "n", state: "running", fromMarshal: true});
  t.show();
  assert.deepEqual(t.times(), ["Took 00:02"]);
  assert.equal(t.env.ticks.size, 0, "a notice is not counted");
  t.pass(3);
  t.turns.at(-1).state = "complete";
  t.turns.push(say("2", "two"));
  t.show();
  assert.deepEqual(t.times(), ["Took 00:02", "Working 00:05"]);
  t.dispose();
}
for (const gap of ["lost", "resync", "unavailable"]) {
  const t = timed(say("old", "x", "complete"));
  t.show();
  const drop = () => gap === "lost" ? t.lost() : t.show(gap === "resync" ? {resync: true} : {available: false});
  t.sent("one");
  t.turns.push(say("one", "one"));
  t.show();
  t.pass(2);
  drop();
  assert.deepEqual(t.times(), [], gap);
  assert.equal(t.env.ticks.size, 0, gap);
  t.pass(8);
  t.show();
  assert.deepEqual(t.times(), ["Working 00:10"], "still running after " + gap);
  drop();
  t.pass(8);
  t.turns.at(-1).state = "complete";
  t.show();
  assert.deepEqual(t.times(), [], "the end passed unseen: " + gap);
}

// Bold, lists and tables, as elements around text nodes and never as HTML.
{
  const {element, update, dispose} = vm.runInNewContext(script + "\ncreateConsoleThread()", {document, ResizeObserver});
  const rows = element.children[1].firstChild.firstChild;
  const outline = n => n instanceof Text ? n.data : n.tag + "(" + n.children.map(outline).join("|") + ")";
  const show = (text, state = "complete") => {
    update({available: true, turns: [{id: "t", state: "running", prompt: "**as typed**", blocks: [{id: "r", kind: "text", text, state}]}]});
    return rows.children[1].children[1];
  };
  const shown = (text, state) => show(text, state).children.map(outline).join("");
  const li = (...body) => "li(span(•)|span(" + body.join("|") + "))";
  assert.equal(shown("Both are building.\n\n- **`order-2`, `tack.py`:** a worker\n  goes on\n  - deeper\n- plain\n\nDone."),
    "Both are building." + "ul(" + [li("strong(code(order-2)|, |code(tack.py)|:)", " a worker\ngoes on"), li("deeper"), li("plain")].join("|") + ")Done.");
  assert.equal(rows.children[0].children[1].textContent, "**as typed**");
  assert.equal(shown("1. one\n2. two"), "ol(li(span(1.)|span(one))|li(span(2.)|span(two)))");
  const table = "| Task | Check |\n|---|:-:|\n| `order-1` | `a | b` |\n| **two** | c \\| d |\n| three |";
  assert.equal(shown("Now:\n\n" + table + "\n\nAfter"), "Now:div(table(thead(tr(th(Task)|th(Check)))|tbody(" + [
    "tr(td(code(order-1))|td(code(a | b)))", "tr(td(strong(two))|td(c | d))", "tr(td(three)|td())"].join("|") + ")))After");
  // Not Markdown: kept to the character.
  for (const text of ["2 * 3 ** 4 ** 5", "a | b\nc | d", "**open", "** no **", "-no\n--flag x", injection, "``open",
    "one\n\n\ntwo\n"]) assert.equal(shown(text), text, text);
  assert.equal(shown("```go\n- a **b**\n| x | y |\n|---|---|\n```"), "pre(- a **b**\n| x | y |\n|---|---|)");
  assert.equal(shown("- one:\n  ~~~\n  if x {\n    y\n  ~~~\nAfter ``a`b`` and `` ` ``"),
    "ul(" + li("one:") + ")pre(if x {\n  y)After code(a`b) and code(`)");
  assert.equal(shown("```\nstill `open", "streaming"), "pre(still `open)");
  assert.equal(shown("- " + injection), "ul(" + li(injection) + ")");
  // A growing reply keeps the nodes, and the selection, of what is written.
  const body = show("Start\n\n- one\n- tw", "streaming"), list = body.children[1], start = list.children[0].children[1].firstChild;
  selected = {node: start, start: 0, end: 3};
  show("Start\n\n- one\n- two **bo", "streaming");
  show("Start\n\n- one\n- two **bold**\n\n" + table);
  assert.equal(body.children[1], list);
  assert.equal(selected?.node, start);
  // The margin next to text stays, the one at the reply's own edge goes.
  assert.equal(list.className, "ct-items");
  assert.equal(body.children[2].className, "ct-table ct-last");
  assert.equal(body.children.length, 3);
  show("Start");
  assert.equal(body.children.length, 1);
  selected = null;
  dispose();
}

dispose();
assert.ok(observers[0].disconnected);

// A cut answer has its advice in one row of its own, below the answer, and
// only a cut one.
{
  const {update, element, dispose} = vm.runInNewContext(script + "\ncreateConsoleThread()", {document, ResizeObserver});
  const turn = more => update({available: true, turns: [{id: "a", state: "interrupted", prompt: "Go", blocks:
    [{id: "1", kind: "text", state: "interrupted", text: "Half an"}], ...more}]});
  const text = "Send the message again to go on.";
  const rows = () => element.visibleText().split(text).length - 1;
  turn({advice: text});
  assert.equal(rows(), 0, "advice without a cut");
  turn({cut: "Cut off by the mode change"});
  assert.equal(rows(), 0);
  turn({cut: "Cut off by the mode change", advice: text});
  assert.equal(rows(), 1);
  assert.ok(element.visibleText().indexOf(text) > element.visibleText().indexOf("Half an"));
  turn({cut: "Cut off by the mode change", advice: text});
  assert.equal(rows(), 1, "a repaint does not repeat it");
  turn({cut: "Cut off by the mode change", advice: injection});
  assert.ok(element.visibleText().includes(injection), "it is text");
  turn({});
  assert.equal(rows(), 0);
  dispose();
}
