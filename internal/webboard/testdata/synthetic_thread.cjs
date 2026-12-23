"use strict";
// One loaded, masked earlier turn through the real thread and its two helpers.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const test = require("node:test");
const read = name => fs.readFileSync(name, "utf8");
const dom = read("testdata/console-thread.cjs");
const settle = () => new Promise(resolve => setImmediate(resolve));

test("find, copy and disclose a loaded turn", async () => {
  let copied, requested;
  const context = vm.createContext({assert, URLSearchParams,
    navigator: {clipboard: {writeText(text) { copied = text; }}},
    setTimeout() {}, clearTimeout() {}});
  vm.runInContext(dom.slice(dom.indexOf("let selected;"), dom.indexOf("const script =")) +
    '\nElement.prototype.value = "";\n' + read("page/console-thread-turn.js") + "\n" +
    read("page/console-thread-find.js").replace("export ", "") + "\n" +
    read("page/console-thread.js").replace('import("./console-thread-find.js")', 'Promise.resolve({mountThreadFind})'), context);

  const view = context.createConsoleThread();
  context.consoleMarks = {of: () => ({glyph: "✓", word: "done"})};
  context.createConsoleThread.readOutput = (id, turn) => context.readConsoleToolOutput(path => {
    requested = path;
    return {ok: true, d: {text: "masked output", cut: true}};
  }, "chat", id, turn);
  view.update({available: true, earlier: 1, turns: [{
    id: "1", prompt: "Check [masked]", state: "complete", startedAt: "2026-01-01T10:00:00Z",
    finishedAt: "2026-01-01T10:01:02Z", engine: "claude", model: "small", firstWordsMs: 2100,
    outputTokens: 6200, modelMs: 50000, blocks: [
      {id: "n", kind: "note", note: "retry", detail: "Trying again", count: 2},
      {id: "g", kind: "tool_group", state: "complete", text: "read 6 files, 2 searches", count: 8},
      {id: "a", kind: "tool_use", state: "complete", text: "command", detail: "go test", tookMs: 23000, hasOutput: true},
      {id: "r", kind: "text", state: "complete", text: "Checked"}]
  }]});
  await settle();
  const [, bar, viewport] = view.element.children;
  const list = viewport.firstChild.firstChild;
  assert.doesNotMatch(list.textContent, /tok\/s|Took|small/);
  assert.equal(bar.hidden, true, "the search waits until it is asked for");
  bar.open();
  assert.equal(bar.hidden, false);
  const query = bar.firstChild;
  query.value = "check";
  query.events.input();
  assert.ok(list.firstChild.classes.has("ct-match"));
  bar.children.find(el => el.className === "ct-copy").events.click();
  assert.match(copied, /\[masked\][^]*go test[^]*Checked/);
  assert.equal(requested, undefined);
  const tool = list.children[3];
  tool.firstChild.events.click();
  await settle();
  assert.equal(requested, "/api/conversation/output?conversation=chat&block=a&turn=1");
  assert.match(tool.visibleText(), /masked output/);
  view.dispose();
});
