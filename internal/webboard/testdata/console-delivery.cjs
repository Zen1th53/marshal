"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

class Element {
  constructor(tag) { Object.assign(this, {tag, children: [], attrs: {}, events: {}, value: "", own: ""}); }
  set innerHTML(_) { assert.fail("used HTML rendering"); }
  get textContent() { return this.own + this.children.map(c => c.textContent).join(""); }
  set textContent(v) { this.own = v; this.children = []; }
  getAttribute(k) { return this.attrs[k] ?? null; }
  setAttribute(k, v) { this.attrs[k] = v; }
  addEventListener(k, fn) { this.events[k] = fn; }
  append(...nodes) { for (const n of nodes) { n.parent = this; this.children.push(n); } }
  replaceChildren(...nodes) { this.children = []; this.append(...nodes); }
  before(n) { this.above = n; }
  after(n) { this.below = n; }
  remove() { this.removed = true; }
  focus() { document.activeElement = this; }
  contains(n) { for (; n; n = n.parent) if (n === this) return true; return false; }
  querySelectorAll(tag) { return this.children.flatMap(c => [...(c.tag === tag ? [c] : []), ...c.querySelectorAll(tag)]); }
}
const document = {createElement: tag => new Element(tag), activeElement: null};
const settle = () => new Promise(resolve => setImmediate(resolve));

(async () => {
  const thread = new Element("section"), posts = [];
  let answer = () => ({status: "done"}), ids = 0, frame, drawn;
  const create = vm.runInNewContext(fs.readFileSync("page/console-delivery.js", "utf8") + "\ncreateConsoleDelivery", {document});
  const ui = create(thread, {
    post: async body => { posts.push(body); return answer(body); },
    id: () => "id-" + ++ids,
    again: async () => {},
    redraw: () => { drawn = ui.update(frame); },
  });
  const find = label => thread.below.querySelectorAll("button").find(b => (b.getAttribute("aria-label") || b.textContent).startsWith(label));
  const press = async label => {
    const el = find(label);
    assert.ok(el && !el.disabled, label);
    el.events.click();
    await settle();
  };
  const show = (queue, turns = [], truncated = false) => {
    frame = {act: {}, conversation: {id: "chat-1", oldest: 1, queue}, thread: {available: true, truncated, turns: turns.map(id => ({id}))}};
    drawn = ui.update(frame);
  };

  // A lost answer is asked for again under the same request.
  const lost = {id: "m1", state: "uncertain", text: "<b>first</b>", revision: 1};
  show([lost]);
  assert.match(thread.below.textContent, /Did this message arrive\?<b>first<\/b>/);
  let failed = false;
  answer = () => {
    if (failed) return {status: "done", text: "Noted: it arrived."};
    failed = true;
    throw new Error("lost");
  };
  await press("It arrived");
  assert.equal(posts.length, 2);
  assert.equal(posts[0].request, posts[1].request);
  assert.equal(posts[1].action, "arrived");
  show([]);
  assert.doesNotMatch(thread.below.textContent, /Did this message arrive/);
  show([lost]);
  await press("Send again");
  assert.equal(posts.at(-1).action, "send-again");
  assert.ok(posts.at(-1).newId);

  // Waiting messages: sent now, removed with two presses, edited.
  const waits = {id: "m2", state: "intent", text: "second", revision: 4, held: true};
  show([waits]);
  await press("Send now");
  assert.equal(posts.at(-1).revision, 4);
  let n = posts.length;
  find("Remove").events.click({detail: 2});
  assert.ok(!find("Remove for good"), "the second click of a double-click asks nothing");
  await press("Remove");
  assert.equal(posts.length, n);
  await press("Remove for good");
  assert.equal(posts.length, n, "right after it came it takes no press");
  assert.equal(document.activeElement.textContent, "Keep");
  await new Promise(resolve => setTimeout(resolve, 510));
  await press("Remove for good");
  assert.equal(posts.at(-1).action, "remove");
  await press("Let the held");
  assert.deepEqual([...posts.at(-1).held], ["m2"]);
  answer = body => body.action === "text" ? {status: "done", message: "second", revision: 4} : {status: "refused", text: "The message changed."};
  await press("Edit");
  const input = thread.below.querySelectorAll("textarea")[0];
  assert.equal(input.value, "second");
  input.value = "second, better";
  await press("Save");
  assert.equal(posts.at(-1).text, "second, better");
  assert.equal(thread.below.querySelectorAll("textarea")[0].value, "second, better");
  assert.match(thread.below.textContent, /The message changed\./);
  await press("Cancel");

  // Earlier turns stay in front while the live window moves on.
  show([], ["c", "d"], true);
  const older = thread.above.querySelectorAll("button")[0];
  answer = () => ({status: "done", turns: [{id: "a"}, {id: "b"}], more: false, cut: true});
  ui.lost();
  assert.equal(older.disabled, true);
  show([], ["c", "d"], true);
  assert.equal(older.disabled, false);
  older.events.click();
  await settle();
  assert.equal(posts.at(-1).turn, "c");
  assert.deepEqual(Array.from(drawn.thread.turns, t => t.id), ["a", "b", "c", "d"]);
  assert.match(thread.above.textContent, /Cut here: earlier history is not kept\./);
  assert.equal(older.hidden, true);
  show([], ["d", "e"], true);
  assert.deepEqual(Array.from(drawn.thread.turns, t => t.id), ["a", "b", "c", "d", "e"]);

  // With the beginning loaded nothing is omitted, unless a turn is at its limit.
  frame = {act: {}, conversation: {id: "chat-3", oldest: 1, queue: []}, thread: {available: true, truncated: true, turns: [{id: "z", blocks: []}]}};
  drawn = ui.update(frame);
  assert.equal(drawn.thread.truncated, true);
  answer = () => ({status: "done", turns: [{id: "y"}], more: false});
  thread.above.querySelectorAll("button")[0].events.click();
  await settle();
  assert.deepEqual([drawn.thread.truncated, thread.above.textContent.includes("The conversation begins here.")], [false, true]);
  frame.thread.turns[0].blocks = Array(16).fill({});
  assert.equal(ui.update(frame).thread.truncated, true);

  // A change of the work mode begins a new conversation; the page says where the other is.
  const inMode = (mode, id) => ui.update({act: {}, console: {mode}, conversation: {id, queue: []}, thread: {available: true, turns: []}});
  inMode("manual", "chat-4");
  inMode("manual", "chat-5");
  assert.doesNotMatch(thread.above.textContent, /kept under Conversations/);
  inMode("auto", "chat-6");
  assert.match(thread.above.textContent, /The earlier one is kept under Conversations\./);

  // A reset that has passed is not announced as one to come.
  const limitedUntil = until => ui.update({act: {}, conversation: {id: "chat-1", limit: {until}, queue: [{...waits, held: false}]},
    thread: {available: true, turns: []}});
  limitedUntil(new Date(Date.now() + 3600000).toISOString());
  assert.match(thread.below.textContent, /goes out by itself after the reset at/);
  limitedUntil(new Date(Date.now() - 60000).toISOString());
  assert.match(thread.below.textContent, /was due to reset at .*goes out by itself shortly\./);

  // What waits for a limit says when it goes on, next to what is held and with
  // the list of messages open for an edit.
  const limited = (queue, limit) => { frame = {act: {}, conversation: {id: "chat-1", oldest: 1, queue, limit}, thread: {available: true, turns: []}}; ui.update(frame); };
  const held = {id: "h1", state: "intent", text: "held one", revision: 1, held: true};
  const free = {id: "f1", state: "intent", text: "free one", revision: 1};
  const byItself = /The provider's limit is reached\. What waits goes out by itself after the reset at [^.]*\d\d[:.]\d\d/;
  const until = new Date(Date.now() + 36e5).toISOString();
  limited([held, free], {until});
  assert.match(thread.below.textContent, /2 messages wait/);
  assert.match(thread.below.textContent, byItself);
  assert.match(thread.below.textContent, /What is held goes out when you let it go on\./);
  limited([held], {until});
  assert.doesNotMatch(thread.below.textContent, /limit is reached/, "a held message does not wait for the limit");
  limited([free], {});
  assert.match(thread.below.textContent, /it did not say when it resets\. What waits stays here until you send it\./);
  answer = () => ({status: "done", message: "free one", revision: 1});
  await press("Edit");
  limited([free], {until});
  assert.match(thread.below.textContent, byItself);
  assert.equal(thread.below.querySelectorAll("textarea")[0].value, "free one", "the open edit stays");
  await press("Cancel");
  limited([free], null);
  assert.doesNotMatch(thread.below.textContent, /limit is reached/);

  // A read-only page shows the message and offers nothing.
  frame = {conversation: {id: "chat-1", queue: [lost, waits]}, thread: {available: true, turns: []}};
  ui.update(frame);
  assert.equal(thread.below.querySelectorAll("button").length, 0);
  ui.dispose();
  assert.ok(thread.above.removed && thread.below.removed);
})().catch(err => { console.error(err); process.exit(1); });
