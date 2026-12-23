"use strict";
// Which question the Console shows, from frames as they follow one another in a
// run. Only the page's own two rules run here, without a page.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const source = fs.readFileSync("page/console-attention-adapter.js", "utf8")
  .replace(/^import .*$/gm, "").replace(/^export /gm, "");
const {attentionFrame, attentionLead} = new Function(source + "\nreturn {attentionFrame, attentionLead};")();
const stages = (...states) => ({stages: ["reqs", "arch", "build", "merge"].map((name, i) => ({name, state: states[i] || "todo"}))});

test("an order that is built stands quietly in the conversation, under its own headline", () => {
  const built = more => ({console: {mode: "manual", run: "needs-you", attention: {kind: "inbox", taskId: "order-1", resultId: "r1"}},
    inbox: {lines: ["order-1 is built: merge it with /marshal merge order-1 (a review first is optional)"]}, nowLine: {}, ...more});
  const quiet = attentionFrame(built());
  assert.equal(quiet.console.quietResult, true);
  assert.equal(attentionLead(quiet), "order-1 is built.");
  for (const [why, more] of [
    ["the agent asks something in the chat", {nowLine: {chatPrompt: true}}],
    ["the row opens something of its own", {inbox: {...built().inbox, open: ["x"]}}],
    ["another row waits too", {inbox: {lines: [...built().inbox.lines, "read a request"]}}],
    ["other words", {inbox: {lines: ["order-1 waits for its review"]}}],
    ["another task's words", {inbox: {lines: [built().inbox.lines[0].replaceAll("order-1", "order-2")]}}]
  ]) assert.equal(attentionFrame(built(more)).console.quietResult, undefined, why);
  const auto = built();
  auto.console.mode = "auto";
  assert.equal(attentionFrame(auto).console.quietResult, undefined, "in Auto it is a question");
});

test("a question that the run has passed is not asked again", () => {
  const asks = (kind, plan, more) => ({console: {mode: "auto", run: "needs-you", attention: {kind: "decision"}}, decision: {kind}, plan, tasks: [], nowLine: {}, ...more});
  const reqs = attentionFrame(asks("requirements", stages("done", "current")));
  assert.equal(reqs.decision, undefined);
  assert.equal(reqs.console.attention, undefined);
  const building = attentionFrame(asks("architecture", stages("done", "done", "done"), {tasks: [{state: "building"}]}));
  assert.equal(building.console.run, "working", "a task is building, so the run works");
  // Still open: nothing after it has begun, or a new revision waits.
  for (const f of [asks("requirements", stages("current")), asks("architecture", stages("done", "done", "current")),
    asks("architecture", stages("done", "done", "done"), {nowLine: {architecturePending: true}}),
    asks("architecture", stages("done", "done", "done"), {review: {readOnly: false}})])
    assert.equal(attentionFrame(f), f);
});

test("another request behind a passed question comes to the front with its own id", () => {
  const f = attentionFrame({console: {mode: "auto", attention: {kind: "decision", remaining: 1}}, decision: {kind: "requirements"}, plan: stages("done", "current"),
    inbox: {lines: ["check the requirements", "read outside the project"], open: ["a", "b"]}});
  assert.deepEqual([f.inbox.lines, f.inbox.open, f.console.attention], [["read outside the project"], ["b"], {kind: "inbox", remaining: 0}]);
});

test("the headline says how a run ended, and nothing while a question waits", () => {
  const lead = (c, kind) => attentionLead({console: c, decision: kind && {kind}});
  assert.equal(lead({run: "done-checked"}), "The run is finished and checked.");
  assert.equal(lead({run: "done-unchecked"}), "The run is finished.");
  assert.equal(lead({run: "done-checked", attention: {kind: "decision"}}, "finished"), "The run is finished.");
  assert.equal(lead({attention: {kind: "decision"}}, "limit-low"), "A limit is running low.");
  assert.equal(lead({run: "done-checked", attention: {kind: "inbox"}}), "");
  assert.equal(attentionLead(null), "");
});
