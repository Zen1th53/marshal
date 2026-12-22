"use strict";
// One loaded, masked turn exercised through the same DOM as the thread.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const read = name => fs.readFileSync(name, "utf8");
const dom = read("testdata/console-thread.cjs");
let copied, requested;
const context = vm.createContext({assert, navigator: {clipboard: {writeText(text) { copied = text; }}},
  setTimeout() {}, clearTimeout() {}});
vm.runInContext(dom.slice(dom.indexOf("let selected;"), dom.indexOf("const script =")) +
  read("page/console-thread-turn.js") + "\n" + read("page/console-thread-find.js").replace("export ", "") +
  "\nglobalThis.node = (tag, cls, text) => { const el = document.createElement(tag); el.className = cls; if (text) el.textContent = text; return el; };", context);
const {node, createConsoleThreadTurn, mountThreadFind} = context;
const label = (el, text) => { el.textContent = text; };
const turn = createConsoleThreadTurn(node, label, () => {}, id => { requested = id; return "ok"; },
  () => ({mark: "✓", word: "done"}));
const tool = {id: "a", kind: "tool_use", text: "command", detail: "go test", tookMs: 23000, hasOutput: true};
const sample = {id: "1", prompt: "Check [masked]", state: "complete", startedAt: "2026-01-01T10:00:00Z",
  finishedAt: "2026-01-01T10:01:02Z", engine: "claude", model: "small", firstWordsMs: 2100,
  outputTokens: 6200, modelMs: 50000, blocks: [
    {kind: "note", note: "retry", detail: "Trying again"},
    {kind: "tool_group", text: "read 6 files, 2 searches", count: 8}, tool,
    {kind: "text", text: "Checked"}]};
assert.match(turn.footer(sample).text, /124 tok\/s/);
const detail = node("div"), toggle = node("button");
detail.hidden = true;
const render = turn.tool(toggle, node("span"), detail, node("span"));
render(tool, "Complete");
assert.equal(requested, undefined);
detail.hidden = false;
toggle.events.click();
assert.equal(requested, tool.id);
const element = node("div"), viewport = node("div"), list = node("ol"), row = node("li");
element.append(viewport);
viewport.append(list);
list.append(row);
const find = mountThreadFind({element, viewport, node, label, turn, jump() {}});
find.update({available: true, turns: [sample]}, [{kind: "prompt", view: {row, text: () => sample.prompt}}]);
const bar = element.firstChild, query = bar.firstChild;
query.value = "check";
query.events.input();
assert.ok(row.classes.has("ct-match"));
bar.children.find(el => el.className === "ct-copy" || el.textContent === "Copy conversation").events.click();
assert.match(copied, /\[masked\][^]*go test[^]*Checked/);
