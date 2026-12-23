"use strict";
// Drives the page's conversation with frames a running server sent, in this
// order: no chat, an open chat before its first message, a streaming reply,
// the finished reply, and the first frame of a new connection.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

const [none, empty, streaming, done, again] = JSON.parse(fs.readFileSync(0, "utf8"));
const dom = fs.readFileSync("testdata/console-thread.cjs", "utf8");
const context = {assert};
vm.createContext(context);
vm.runInContext(dom.slice(dom.indexOf("let selected;"), dom.indexOf("const script =")) +
  fs.readFileSync("page/console-thread.js", "utf8") +
  "\nObject.assign(globalThis, {view: createConsoleThread()});", context);
const {element, update} = context.view;
const [notice, viewport] = element.children;
const rows = () => viewport.firstChild.firstChild.children;
// The same fallback the conversation mount uses for a frame without a thread.
const show = frame => update(frame.thread || {available: false});

show(none);
assert.equal(notice.textContent, "This conversation cannot be shown now. Open it again under Conversations.");
assert.equal(rows().length, 0);

show(empty);
assert.equal(notice.textContent, "");
assert.equal(rows().length, 0);

show(streaming);
assert.equal(notice.textContent, "");
assert.deepEqual([...rows()].map(r => r.textContent.trim()), ["youRunninghello from the page", "marshalStreamingLooking at"]);

show(done);
const kept = [...rows()];
assert.equal(kept.length, 2);
assert.match(kept[0].textContent, /^youCompletehello from the page$/);
assert.match(kept[1].textContent, /^marshalCompleteLooking at it now\./);

show(again);
assert.equal(rows().length, 2);
rows().forEach((row, i) => assert.equal(row, kept[i]));
