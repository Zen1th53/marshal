"use strict";
// The edges of the message box: folded pastes, drafts, a mistyped command and
// what is left of an account's limits. The page is the one of console-provider.cjs.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const source = fs.readFileSync("testdata/console-provider.cjs", "utf8");
const {Element, document, setup, settle, place, full} = new Function("require",
  source.slice(0, source.indexOf("(async () => {")) + "\nreturn {Element, document, setup, settle, place, full};")(require);

const known = body => body.action === "here" ? {status: "done", place} : {status: "done", text: "Sent."};
const lines = n => Array.from({length: n}, (_, i) => "line " + i).join("\n");
const open = () => { const p = setup(known); p.show(full()); return p; }; // a box that takes text
const paste = (p, text) => p.input.fire("paste", {clipboardData: {files: [], getData: () => text}});

test("two equal pastes are two folds and both go out", async () => {
  const p = setup(known);
  p.show(full(), {act: {sayMax: 10}});
  await settle();
  paste(p, lines(5));
  p.input.setSelectionRange(p.input.value.length, p.input.value.length);
  paste(p, lines(5));
  assert.equal(p.input.value, "[Pasted 5 lines][Pasted 5 lines, no. 2]");
  assert.equal(p.composer.text(), lines(5) + lines(5));
  // The first one goes as one piece; the second keeps its name and its text.
  p.input.setSelectionRange(16, 16);
  p.key("Backspace");
  assert.deepEqual([p.input.selectionStart, p.input.selectionEnd], [0, 16]);
  p.input.value = p.input.value.slice(16);
  p.input.setSelectionRange(0, 0);
  p.input.fire("input");
  assert.equal(p.composer.text(), lines(5));
});

test("the limits of a fold are those of the terminal", () => {
  for (const [text, folds] of [[lines(3), false], [lines(3) + "\n", false], [lines(4), true], ["x".repeat(800), false], ["x".repeat(801), true]]) {
    const p = setup(known);
    const e = paste(p, text);
    assert.equal(e.defaultPrevented, folds, JSON.stringify(text.slice(0, 10)) + " " + text.length);
    if (folds) assert.equal(p.composer.text(), text);
  }
});

test("a selection across a part of a fold takes the whole of it", () => {
  const p = open();
  p.type("ab ");
  paste(p, lines(5));
  const fold = "[Pasted 5 lines]";
  p.input.value += " cd";
  p.input.fire("input");
  for (const [from, to, want] of [[1, 8, [1, 3 + fold.length]], [8, 21, [3, 21]], [6, 9, [3, 3 + fold.length]], [0, 2, [0, 2]]]) {
    p.input.setSelectionRange(from, to);
    p.key("x");
    assert.deepEqual([p.input.selectionStart, p.input.selectionEnd], want, from + " to " + to);
  }
  // A letter with the caret inside goes behind the fold.
  p.input.setSelectionRange(7, 7);
  p.key("x");
  assert.deepEqual([p.input.selectionStart, p.input.selectionEnd], [3 + fold.length, 3 + fold.length]);
});

test("a phone's keyboard that bites into a fold takes the rest of it along", () => {
  const p = open();
  p.type("ab ");
  paste(p, lines(5));
  p.input.value += " cd";
  p.input.fire("input");
  // It names no key: only the text without the last bracket arrives.
  p.input.value = "ab [Pasted 5 lines cd";
  p.input.setSelectionRange(18, 18);
  p.input.fire("input");
  assert.equal(p.input.value, "ab  cd");
  assert.equal(p.composer.text(), "ab  cd");
  assert.equal(p.input.selectionStart, 3);
});

test("an input method's keys are its own", async () => {
  const p = setup(known);
  p.show(full());
  await settle();
  p.input.focus();
  paste(p, lines(5));
  const end = p.input.value.length;
  p.input.setSelectionRange(end, end);
  p.input.fire("compositionstart");
  p.key("Backspace");
  p.key("Enter");
  assert.deepEqual([p.input.selectionStart, p.input.selectionEnd], [end, end]);
  p.input.fire("compositionend");
  p.key("Enter", {isComposing: true});
  p.key("Enter", {keyCode: 229});
  await settle();
  assert.equal(p.plain.length, 0);
  p.key("Enter");
  await settle();
  assert.deepEqual(p.plain, [lines(5)]);
});

// Drafts.

function draftsPage() {
  const own = Element.prototype.matches;
  Element.prototype.matches = function (s) {
    const label = /^\[aria-label\^='(.*)'\]$/.exec(s);
    return label ? (this.attrs["aria-label"] || "").startsWith(label[1]) : own.call(this, s);
  };
  const store = new Map(), page = {store, full: false};
  const localStorage = {
    getItem: k => { if (page.blocked) throw new Error("blocked"); return store.get(k) ?? null; },
    setItem: (k, v) => { if (page.blocked || page.full) throw new Error("full"); store.set(k, v); },
    removeItem: k => { if (page.blocked) throw new Error("blocked"); store.delete(k); }
  };
  const listeners = new Set();
  const window = {addEventListener: (_, fn) => listeners.add(fn), removeEventListener: (_, fn) => listeners.delete(fn)};
  const create = new Function("document", "window", "localStorage",
    fs.readFileSync("page/console-drafts.js", "utf8").replace("export ", "") + "\nreturn createConsoleDrafts;")(document, window, localStorage);
  page.tab = (project = "shop") => {
    const tab = {box: "", says: ""};
    const ui = create(project, {text: () => tab.box, fill: t => { tab.box = t; }, focus() { tab.focused = true; }, say: t => { tab.says = t; }});
    ui.update(true);
    const [keep, show] = ui.buttons;
    return Object.assign(tab, {ui, keep, show, list: ui.list,
      write(text) { tab.box = text; ui.update(true); },
      // Another tab of the browser hears of a change with this event.
      hear() { for (const fn of listeners) fn({key: "marshal-board-drafts-" + project}); },
      press(name) { const b = ui.list.querySelectorAll("button").find(x => x.textContent === name); assert.ok(b, "no button " + name); b.fire("click"); },
      rows: () => ui.list.children.map(r => r.children[0].textContent)});
  };
  return page;
}

test("twenty drafts are kept, and the next message stays in the box", () => {
  const page = draftsPage(), a = page.tab();
  for (let i = 1; i <= 20; i++) {
    a.write("draft " + i);
    a.keep.fire("click");
    assert.equal(a.box, "");
  }
  assert.equal(a.show.textContent, "Drafts (20)");
  a.write("one more");
  a.keep.fire("click");
  assert.equal(a.box, "one more");
  assert.match(a.says, /There are 20 drafts already/);
  a.show.fire("click");
  assert.deepEqual([a.rows().length, a.rows()[0], a.rows()[19]], [20, "draft 20", "draft 1"]);
  // Changing places needs no room for one more.
  a.press("Use");
  assert.deepEqual([a.box, a.show.textContent], ["draft 20", "Drafts (20)"]);
});

test("a full or blocked storage loses no message", () => {
  const page = draftsPage(), a = page.tab();
  a.write("kept");
  a.keep.fire("click");
  page.full = true;
  a.write("mine");
  a.keep.fire("click");
  assert.equal(a.box, "mine");
  assert.match(a.says, /could not keep the draft/);
  a.show.fire("click");
  a.press("Use");
  assert.equal(a.box, "mine", "the message in the box had no place to go");
  page.blocked = true;
  const b = page.tab();
  b.write("other");
  assert.equal(b.show.hidden, true);
  b.keep.fire("click");
  assert.equal(b.box, "other");
  page.blocked = false;
  page.store.set("marshal-board-drafts-shop", "{broken");
  assert.equal(page.tab().show.hidden, true, "a broken entry is no draft");
});

test("two tabs see each other's drafts, two projects do not", () => {
  const page = draftsPage(), a = page.tab(), b = page.tab(), other = page.tab("else");
  a.write("from a");
  a.keep.fire("click");
  b.hear();
  assert.equal(b.show.textContent, "Drafts (1)");
  assert.equal(other.show.hidden, true);
  b.write("from b");
  b.keep.fire("click");
  // Without the event a still reads what is there now, and overwrites nothing.
  a.write("again a");
  a.keep.fire("click");
  a.show.fire("click");
  assert.deepEqual(a.rows(), ["again a", "from b", "from a"]);
  // A draft that the other tab has used meanwhile is gone, and says no lie.
  b.show.fire("click");
  b.press("Use");
  a.box = "in the box";
  a.press("Use");
  assert.deepEqual([a.box, a.rows()], ["in the box", ["from b", "from a"]]);
});

test("a draft goes only after the second word for it", () => {
  const page = draftsPage(), a = page.tab();
  a.write("<b>text</b>\nsecond line");
  a.keep.fire("click");
  a.show.fire("click");
  assert.deepEqual(a.rows(), ["<b>text</b> second line"]);
  a.press("Delete");
  assert.equal(document.activeElement.textContent, "Delete for good");
  a.press("Keep");
  assert.equal(a.show.textContent, "Drafts (1)");
  a.press("Delete");
  a.press("Delete for good");
  assert.equal(a.show.hidden, true);
  assert.equal(page.store.size, 0);
  assert.equal(a.focused, true);
  // A Board that cannot send offers no draft for sending.
  a.write("x");
  a.keep.fire("click");
  a.ui.update(false);
  a.show.fire("click");
  assert.equal(a.list.querySelectorAll("button").find(b => b.textContent === "Use").disabled, true);
});

// Commands.

test("a mistyped command names the one that was meant", async () => {
  const facts = full();
  facts.commands = [{name: "compact", kind: "command"}, {name: "status", kind: "command"}, {name: "review", kind: "command"}];
  for (const [typed, near] of [
    ["statsu", "status"], ["goa", "goal"], ["go", ""], ["compcat", "compact"], ["revie", "review"],
    ["claude:reveiw", "claude:review"], ["marsh", "marshal"], ["xy", ""], ["synthetic", ""], ["CompCat", "compact"]
  ]) {
    const p = setup(known);
    p.show(facts);
    await settle();
    p.type("/" + typed);
    p.key("Escape");
    p.key("Enter");
    await settle();
    if (typed.startsWith("claude:")) {
      assert.match(p.text(), /Claude has no command \/reveiw/);
      assert.equal(p.plain.length, 0);
    } else if (near) {
      assert.match(p.text(), new RegExp("Did you mean /" + near + "\\?"), typed);
      assert.equal(p.plain.length, 0, typed);
    } else assert.deepEqual(p.plain, ["/" + typed]);
  }
});

test("a whole message whose answer was lost goes out once more under the same ID", async () => {
  let answers = 0;
  const p = setup(body => {
    if (body.action === "here") return {status: "done", place};
    if (++answers <= 21) throw new Error("offline");
    return {status: "done", text: "Sent."};
  });
  p.show(full(), {act: {sayMax: 10}});
  await settle();
  p.type("a message over the limit");
  p.key("Enter");
  await settle(20);
  assert.match(p.text(), /Not known whether this was done/);
  assert.deepEqual([p.input.value, p.sent.length], ["a message over the limit", 0]);
  p.key("Enter");
  await settle(20);
  const sends = p.posts.filter(b => b.action === "send");
  assert.equal(sends.length, 22);
  assert.equal(new Set(sends.map(b => b.request)).size, 1, "one message, one ID");
  assert.equal(p.input.value, "");
  // The same words after an answer are a new message.
  p.type("a message over the limit");
  p.key("Enter");
  await settle(20);
  assert.notEqual(p.posts.at(-1).request, sends[0].request);
});

// Modes, models and limits.

test("a mode the provider confirms is shown without a new turn", async () => {
  const p = setup(body => body.action === "here" ? {status: "done", place} : {status: "done", current: body.value});
  const mode = (current, options) => ({...full(), mode: {current, chosenBy: "default", options}});
  p.show(mode("", null));
  await settle();
  assert.doesNotMatch(p.text(), /Mode: \?/);
  p.show(mode("", []));
  assert.doesNotMatch(p.text(), /Mode: not offered/);
  const two = [{id: "ask", name: "Ask"}, {id: "free", name: "Free"}];
  p.show(mode("", two));
  assert.doesNotMatch(p.text(), /to choose from/);
  p.button("Mode:").fire("click");
  p.key("ArrowDown");
  p.key("Enter");
  await settle();
  assert.match(p.text(), /Mode: setting…/);
  p.show(mode("free", two));
  assert.match(p.text(), /Mode: Free/);
});

test("a filter of the models outlives a new list, and a read-only Board chooses nothing", async () => {
  const p = setup(known), model = options => ({...full(), model: {current: "big", chosenBy: "default", options}});
  p.show(model([{id: "big", name: "Big"}, {id: "small", name: "Small"}, {id: "smaller", name: "Smaller"}]));
  await settle();
  p.button("Model").fire("click");
  const filter = p.dialog.querySelector("input");
  filter.value = "small";
  filter.fire("input");
  const options = () => p.dialog.querySelector(".cp-list-model")?.children.map(o => o.children[0].textContent);
  assert.deepEqual(options(), ["Small", "Smaller"]);
  p.show(model([{id: "big", name: "Big"}, {id: "tiny", name: "Tiny small"}, {id: "smaller", name: "Smaller"}]));
  assert.deepEqual(options(), ["Tiny small", "Smaller"]);
  assert.equal(p.dialog.querySelector("input").value, "small");
  filter.value = "none of them";
  filter.fire("input");
  assert.match(p.dialog.textContent, /No matching models/);
  p.key("Escape");
  const posts = p.posts.length;
  p.show(model([{id: "big", name: "Big"}, {id: "small", name: "Small"}]), {act: null});
  p.button("Model").fire("click");
  assert.match(p.dialog.textContent, /This page can only be read/);
  assert.ok(p.dialog.querySelector(".cp-list-model").children.every(o => o.attrs["aria-disabled"] === "true"));
  p.key("ArrowDown");
  p.key("Enter");
  await settle();
  assert.equal(p.posts.length, posts);
});

test("the account's limits are its own, and none after their reset", async () => {
  const soon = new Date(Date.now() + 3600e3).toISOString(), over = new Date(Date.now() - 1000).toISOString();
  const quota = (email, percentLeft, more = {}) => ({provider: "claude", email, rows: [{window: "weekly", percentLeft, resetsAt: soon}], ...more});
  const mine = "o***@e***";
  for (const [name, limits, want, not] of [
    ["one account", [quota(mine, 40)], /Account limits weekly: 40% left, resets /],
    ["two accounts", [quota("x***@e***", 10), quota(mine, 40)], /weekly: 40% left/, /10% left/],
    ["another account", [quota("x***@e***", 10)], /Not known yet .*Account limits/, /10% left/],
    ["another provider", [{...quota(mine, 40), provider: "codex"}], /Not known yet .*Account limits/, /40% left/],
    ["after the reset", [{...quota(mine, 0), rows: [{window: "weekly", percentLeft: 0, resetsAt: over}]}], /Not known yet .*Account limits/, /0% left/],
    ["an old reading", [quota(mine, 40, {stale: true})], /40% left.*This is an older reading\./s],
    ["almost nothing", [quota(mine, 0.4)], /less than 1% left/],
    ["nothing", [quota(mine, 0)], /: 0% left/],
    ["of another model", [{...quota(mine, 40), rows: [{label: "Other", percentLeft: 5, resetsAt: soon, otherModel: true}]}], /Not known yet .*Account limits/, /5% left/]
  ]) {
    const p = setup(known);
    p.show(full(), {limits});
    await settle();
    p.composer.element.querySelector(".cp-facts").fire("click");
    const text = p.dialog.textContent;
    assert.match(text, want, name);
    if (not) assert.doesNotMatch(text, not, name);
  }
});

test("the context is shown as it is known", async () => {
  const p = setup(known), show = (id, context, status) =>
    p.show({...full(), context}, {conversation: {id, queue: [], facts: {...full(), context}}, console: {mode: "manual", status: {contextPct: status}}});
  const meter = () => p.composer.element.querySelector(".cc-context");
  show("chat-1", {used: 0, size: 200000}, 70);
  await settle();
  assert.deepEqual([meter().hidden, meter().attrs["aria-valuenow"]], [false, "0"], "nothing used is a reading");
  show("chat-1", null, 70);
  assert.equal(meter().attrs["aria-valuenow"], "70", "the status line's figure stands in");
  show("chat-1", null, undefined);
  assert.equal(meter().hidden, true, "unknown is no zero");
  show("chat-1", {used: 171000, size: 200000}, undefined);
  assert.equal(meter().attrs["aria-valuenow"], "86");
  show("chat-2", null, undefined);
  assert.equal(meter().hidden, true, "another conversation does not take the old figure over");
});

test("a place of the architecture is one piece with its name, and the words follow", () => {
  const p = open(), place = "This place in the architecture (revision 2):\n- part api\n";
  p.type("see [");
  paste(p, lines(5));
  assert.equal(p.composer.text(), "see [" + lines(5), "an open bracket before a fold does not hide it");
  p.composer.add(place, "Architecture: [api]\n→ tasks");
  assert.equal(p.input.value, "see [[Pasted 5 lines]\n\n[Architecture: api → tasks] ");
  p.input.value += "why is it slow? [";
  p.input.fire("input");
  assert.equal(p.composer.text(), "see [" + lines(5) + "\n\n" + place.trimEnd() + " why is it slow? [");
  p.composer.add(place, "Architecture: api");
  p.composer.add("plain words");
  assert.match(p.input.value, /\[Architecture: api\]\n\nplain words$/);
});
