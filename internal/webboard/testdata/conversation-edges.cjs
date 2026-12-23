"use strict";
// The rows of a conversation: figures under a reply, notes, tool output, search
// and copying. The DOM is the one of console-thread.cjs.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const test = require("node:test");
const read = name => fs.readFileSync(name, "utf8");
const dom = read("testdata/console-thread.cjs");
const settle = () => new Promise(resolve => setImmediate(resolve));

function conversation({clipboard} = {}) {
  const page = {copied: [], reads: [], timers: new Map(), now: Date.parse("2026-01-01T10:02:00Z"), answer: async () => ({text: "output"})};
  let ids = 0;
  const context = page.context = vm.createContext({assert, URLSearchParams,
    navigator: {clipboard: {writeText: async text => { if (clipboard === false) throw new Error("denied"); page.copied.push(text); }}},
    Date: class extends Date { constructor(...a) { super(...(a.length ? a : [page.now])); } static now() { return page.now; } },
    setTimeout() {}, clearTimeout() {},
    setInterval: fn => { page.timers.set(++ids, fn); return ids; }, clearInterval: id => page.timers.delete(id)});
  vm.runInContext(dom.slice(dom.indexOf("let selected;"), dom.indexOf("const script =")) +
    '\nElement.prototype.value = "";\nglobalThis.doc = document; globalThis.setReflow = n => { reflow = n; };\n' +
    read("page/console-marks.js") + read("page/console-thread-turn.js") + "\n" +
    read("page/console-thread-find.js").replace("export ", "") + "\n" +
    read("page/console-thread.js").replace('import("./console-thread-find.js")', 'Promise.resolve({mountThreadFind})'), context);
  const view = page.view = context.createConsoleThread();
  context.createConsoleThread.readOutput = (...args) => { page.reads.push(args); return page.answer(...args); };
  page.show = async (turns, more = {}) => {
    view.update({available: true, turns, ...more});
    await settle();
    page.bar = view.element.children.find(el => el.className === "ct-find");
    page.viewport = view.element.children.find(el => el.className === "ct-viewport");
    page.list = page.viewport.firstChild.firstChild;
    page.query = page.bar.firstChild;
    page.count = page.bar.children.find(el => el.className === "ct-count");
  };
  page.type = text => { page.query.value = text; page.query.events.input(); };
  page.press = (key, extra = {}) => page.query.events.keydown({key, preventDefault() {}, stopPropagation() {}, ...extra});
  page.nav = name => page.bar.children.find(el => el.attrs["aria-label"] === name);
  page.matched = () => page.list.children.filter(r => r.classes.has("ct-match"));
  page.rows = () => page.list.children.map(r => r.visibleText());
  return page;
}
const text = (id, words, state = "complete") => ({id, kind: "text", state, text: words});
const turn = (id, prompt, blocks, more = {}) => ({id, prompt, state: "complete", blocks, ...more});

test("the figures under a reply are only what is known", () => {
  const {context} = conversation();
  const ui = context.createConsoleThreadTurn(() => ({}), () => {}, () => {}, () => {});
  const start = "2026-01-01T10:00:00Z", end = "2026-01-01T10:01:02Z";
  const figures = (t, local) => ui.footer({state: "complete", ...t}, local, false)?.text;
  const finished = "finished " + String(new Date(end).getHours()).padStart(2, "0") + ":01";
  for (const [name, t, want] of [
    ["nothing", {}, undefined],
    ["only the end", {finishedAt: end}, finished],
    ["only the start", {startedAt: start}, undefined],
    ["both", {startedAt: start, finishedAt: end}, "Took 1m 02s · " + finished],
    ["an end before the start", {startedAt: end, finishedAt: start}, finished.replace(":01", ":00")],
    ["no model time", {outputTokens: 6200, engine: "claude", model: "small"}, "6.2k out · claude / small"],
    ["zero", {outputTokens: 0, firstWordsMs: 0, modelMs: 0}, "0 out · first words 0 ms"],
    ["zero tokens in some time", {outputTokens: 0, modelMs: 1000}, "0 out · 0 tok/s"],
    ["a rate", {outputTokens: 100, modelMs: 2000, engine: "claude"}, "100 out · 50 tok/s · claude"],
    ["Codex gives no model time of its own", {outputTokens: 100, modelMs: 2000, engine: "Codex"}, "100 out · Codex"],
    ["broken figures", {outputTokens: -1, firstWordsMs: 1.5, startedAt: "x", finishedAt: "y"}, undefined]
  ]) assert.equal(figures(t), want, name);
  // The page's own clock stands in for a start that is not recorded.
  assert.equal(figures({}, {state: "", text: "Took 01:05"}), "Took 01:05");
  assert.equal(figures({startedAt: start, finishedAt: end}, {state: "", text: "Took 01:05"}), "Took 1m 02s · " + finished);
});

test("a running reply counts from its recorded start, also after a reconnect", async () => {
  const p = conversation(), running = turn("1", "go", [text("a", "hel", "streaming")], {state: "running", startedAt: "2026-01-01T10:00:00Z"});
  await p.show([running]);
  assert.match(p.list.textContent, /Working 02:00/);
  p.view.lost();
  assert.doesNotMatch(p.list.textContent, /Working/);
  assert.equal(p.timers.size, 0, "a clock runs without a connection");
  p.now += 60000;
  await p.show([running]);
  assert.match(p.list.textContent, /Working 03:00/);
  p.now += 1000;
  for (const fn of [...p.timers.values()]) fn();
  assert.match(p.list.textContent, /Working 03:01/);
  p.view.dispose();
  assert.equal(p.timers.size, 0);
});

test("a device with a clock of its own shows the host's running times", async () => {
  for (const off of [180000, -180000]) {
    const p = conversation();
    const host = p.now;
    p.context.createConsoleThread.now = () => p.now - off;
    p.now += off;
    const startedAt = new Date(host - 5000).toISOString();
    await p.show([turn("1", "go", [text("a", "hel", "streaming"),
      {id: "t", kind: "tool_use", text: "make check", state: "running", at: startedAt}], {state: "running", startedAt})]);
    assert.match(p.list.textContent, /Working 00:05/);
    assert.match(p.list.textContent, /running · 5 s/);
    p.now += 60000;
    for (const fn of [...p.timers.values()]) fn();
    assert.match(p.list.textContent, /Working 01:05/);
    assert.match(p.list.textContent, /running · 1m 05s/);
    // What this page sent is timed by the page alone.
    p.view.sent("next");
    p.now += 7000;
    await p.show([turn("1", "go", []), turn("2", "next", [], {state: "running"})]);
    assert.match(p.list.textContent, /Working 00:07/);
    p.view.dispose();
  }
});

test("notes and groups say what happened, and how often", () => {
  const {context} = conversation(), ui = context.createConsoleThreadTurn(() => ({}), () => {}, () => {}, () => {});
  for (const [block, want] of [
    [{kind: "note", note: "retry", detail: "Trying again", count: 3}, "Retrying · Trying again ×3"],
    [{kind: "note", note: "retry", detail: "Codex tries again: x", count: 1}, "Codex tries again: x"],
    [{kind: "note", note: "model"}, "Model changed"],
    [{kind: "note", note: "compacted", detail: "Context compacted by half"}, "Context compacted by half"],
    [{kind: "note", note: "synthetic", detail: "words"}, "words"],
    [{kind: "tool_group", text: "Explored: read 6 files, 2 searches", count: 8}, "Explored: read 6 files, 2 searches"],
    [{kind: "tool_group", count: 8}, "Explored · 8 calls"],
    [{kind: "tool_use", text: "command", detail: "go test"}, "go test"],
    [{kind: "tool_use", text: "command"}, "command"]
  ]) assert.equal(ui.summary(block), want);
});

test("a tool's output is read when it is opened, and once more after a refusal", async () => {
  const p = conversation(), block = more => ({id: "a", kind: "tool_use", state: "complete", text: "command", hasOutput: true, ...more});
  await p.show([turn("1", "go", [block({outputCut: true})])]);
  const tool = p.list.children[1], toggle = tool.firstChild;
  assert.equal(p.reads.length, 0);
  p.answer = async () => { throw new Error("offline"); };
  toggle.events.click();
  await settle();
  assert.match(tool.visibleText(), /Output unavailable\. Reopen to try again\./);
  p.answer = async () => ({text: "the last lines"});
  toggle.events.click();
  toggle.events.click();
  await settle();
  assert.equal(p.reads.length, 2);
  assert.match(tool.visibleText(), /Earlier output omitted\.\nthe last lines/);
  toggle.events.click();
  toggle.events.click();
  await settle();
  assert.equal(p.reads.length, 2, "what is there is not read again");
  // A row of an earlier page asks for its own turn.
  await p.show([turn("0", "before", [block()]), turn("1", "go", [block({outputCut: true})])], {earlier: 1});
  p.list.children[1].firstChild.events.click();
  await settle();
  assert.deepEqual(p.reads.at(-1), ["a", "0"]);
});

test("an answer that comes after the conversation is gone is shown nowhere", async () => {
  const p = conversation();
  let release;
  p.answer = () => new Promise(resolve => { release = resolve; });
  await p.show([turn("1", "go", [{id: "a", kind: "tool_use", state: "complete", text: "command", hasOutput: true}])]);
  const tool = p.list.children[1];
  tool.firstChild.events.click();
  p.view.update({available: false});
  await p.show([turn("9", "another", [text("b", "reply")])]);
  release({text: "late words"});
  await settle();
  assert.doesNotMatch(p.view.element.textContent, /late words/);
});

test("the search goes round, over earlier pages, and forgets rows that left", async () => {
  const p = conversation();
  const now = [turn("2", "find me too", [text("b", "nothing")]), turn("3", "other", [text("c", "FIND ME last")])];
  await p.show(now);
  p.type("find me");
  assert.equal(p.count.textContent, "1/2");
  const at = () => p.matched().map(r => r.textContent).join("|");
  assert.match(at(), /find me too/);
  p.press("Enter");
  assert.match(at(), /FIND ME last/);
  p.press("Enter");
  assert.match(at(), /find me too/, "after the last comes the first");
  p.press("Enter", {shiftKey: true});
  assert.match(at(), /FIND ME last/);
  // An earlier page comes in: the marked row stays marked.
  await p.show([turn("1", "find me first", [text("a", "x")]), ...now], {earlier: 1});
  assert.equal(p.count.textContent, "3/3");
  assert.match(at(), /FIND ME last/);
  // The marked row leaves the page.
  await p.show([turn("1", "find me first", [text("a", "x")]), now[0]], {earlier: 1});
  assert.equal(p.count.textContent, "1/2");
  await p.show([turn("4", "none", [text("d", "x")])]);
  assert.equal(p.count.textContent, "No matches");
  assert.equal(p.nav("Next match").disabled, true);
  p.press("Enter");
  p.press("Escape");
  assert.deepEqual([p.query.value, p.count.textContent, p.context.doc.activeElement === p.viewport], ["", "", true]);
  // An input method's Enter is not a step.
  await p.show(now);
  p.type("find me");
  p.press("Enter", {isComposing: true});
  assert.equal(p.count.textContent, "1/2");
});

test("the prompt of what is read stays in view", async () => {
  const p = conversation();
  const long = Array.from({length: 40}, (_, i) => "line " + i).join("\n");
  const turns = [turn("1", "first question", [text("a", long)]), turn("2", "second question", [text("b", long, "streaming")], {state: "running"})];
  await p.show(turns);
  const sticky = p.bar.children.find(el => el.className === "ct-pinned");
  assert.deepEqual([sticky.hidden, sticky.textContent], [false, "second question"], "the end of a long reply");
  p.viewport.scrollTop = 300;
  p.viewport.events.scroll();
  assert.equal(sticky.textContent, "first question");
  const place = p.viewport.scrollTop;
  turns[1].blocks[0] = text("b", long + "\nmore\nmore", "streaming");
  await p.show(turns);
  assert.equal(p.viewport.scrollTop, place, "the reply that grows below moves nothing");
  assert.equal(sticky.textContent, "first question");
  sticky.events.click();
  assert.equal(p.viewport.scrollTop, 0);
  assert.equal(sticky.hidden, true, "the prompt itself is in view");
  p.nav("Next prompt").events.click();
  assert.equal(p.list.children[2].getBoundingClientRect().top, 0);
  p.nav("Previous prompt").events.click();
  assert.equal(p.viewport.scrollTop, 0);
});

test("copying says what was copied, and that it could not", async () => {
  const turns = [turn("1", "Check [masked]", [{id: "n", kind: "note", note: "model", detail: "a → b"}, text("r", "**Bold** and\n- a [masked] item")],
    {cut: "Cut off: the engine ended", advice: "Send it again."}), turn("2", "next", [text("s", "ok")], {after: "Codex goes on from here"})];
  const p = conversation();
  await p.show(turns, {earlier: 1});
  const all = p.bar.children.find(el => el.className === "ct-copy");
  assert.equal(all.textContent, "Copy conversation (2 loaded)");
  all.events.click();
  await settle();
  assert.equal(p.copied[0], ["You: Check [masked]", "Model changed · a → b", "Marshal: **Bold** and\n- a [masked] item", "Cut off: the engine ended",
    "Send it again.", "You: next", "Marshal: ok", "Codex goes on from here"].join("\n\n"));
  assert.equal(p.bar.children.find(el => el.className === "ct-copied").textContent, "Copied 2 loaded turns");
  await p.show(turns);
  assert.equal(all.textContent, "Copy conversation");
  // One reply alone, as it was written.
  const reply = p.list.children.find(r => /Bold/.test(r.textContent)).children[0].children.find(el => el.className === "ct-copy");
  reply.events.click();
  await settle();
  assert.equal(p.copied[1], "**Bold** and\n- a [masked] item");
  const denied = conversation({clipboard: false});
  await denied.show(turns);
  denied.bar.children.find(el => el.className === "ct-copy").events.click();
  await settle();
  assert.equal(denied.bar.children.find(el => el.className === "ct-copied").textContent, "Could not copy");
});

test("a row keeps the keyboard and is read out once", async () => {
  const p = conversation(), tool = state => ({id: "a", kind: "tool_use", state, text: "go test"});
  await p.show([turn("1", "go", [tool("running")], {state: "running"})]);
  const toggle = p.list.children[1].firstChild;
  toggle.focus();
  toggle.events.click();
  const live = p.view.element.children.find(el => el.className === "ct-live"), said = live.writes.length;
  await p.show([turn("1", "go", [tool("running")], {state: "running"})]);
  assert.equal(live.writes.length, said, "nothing new was said again");
  await p.show([turn("1", "go", [tool("complete"), text("b", "Done.")])]);
  assert.match(live.textContent, /Tool go test: Complete.*Marshal: Done\./);
  assert.equal(p.context.doc.activeElement, toggle);
  assert.equal(toggle.attrs["aria-expanded"], "true");
  // The row leaves: the keyboard stays in the conversation.
  await p.show([turn("2", "next", [])]);
  assert.equal(p.context.doc.activeElement, p.viewport);
});
