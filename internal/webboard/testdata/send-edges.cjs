"use strict";
// Which way a message goes, and that what was typed stays until it arrived.
// The Board, its requests and the DOM are those of console-conversation.cjs.
const fs = require("node:fs");
const harness = fs.readFileSync("testdata/console-conversation.cjs", "utf8");
new Function("require", "process", harness.slice(0, harness.indexOf('\ntest("'))
  .replace("say: globalThis.say,", "say: globalThis.say, draft: (...args) => globalThis.draft(...args),") + "\n(" + edges + ")();")(require, process);

function edges() {
  const open = (say = {accepted: true}, kept = new Map()) => {
    const sent = [], b = board(async text => {
      sent.push(text);
      if (say instanceof Error) throw say;
      return say;
    });
    b.env.draft = (project, text) => text === undefined ? kept.get(project) || "" : kept.set(project, text);
    Object.assign(b.env, {Blob, Event});
    vm.runInContext(`Object.assign(Element.prototype, {setSelectionRange() {}, dispatchEvent(e) { this.events[e.type]?.(e); }});`, b.env);
    return Object.assign(b, {sent, kept, box: () => b.input().value});
  };
  const frame = (mode, more = {}) => ({v: 1, console: {mode}, marshal: {provider: "claude"}, settingsActions: {projectId: "project"},
    act: {tokens: {say: "fixture"}}, ...more});
  const words = b => b.dock.textContent;

  test("a Board that takes no message says why, and keeps the draft", async () => {
    const b = open();
    b.show(frame("manual"));
    b.edit("half a sentence");
    for (const [f, why] of [
      [frame("manual", {act: {tokens: {}}}), /The conversation is closed/],
      [frame("manual", {act: undefined}), /This page can only be read\./],
      [frame(undefined), /Choose Auto or Manual first\./],
      [frame("manual", {act: {tokens: {}}, marshal: {provider: "claude", inUse: true}}), /Sending is unavailable for this conversation\./]
    ]) {
      b.show(f);
      assert.match(words(b), why);
      assert.equal(b.input().readOnly, true);
      assert.equal(b.key("Enter"), true);
      await settle();
      assert.deepEqual([b.box(), b.sent], ["half a sentence", []]);
    }
    b.env.api.update(null);
    assert.match(words(b), /Not connected to Marshal\./);
    b.show(frame("auto"));
    assert.deepEqual([b.box(), b.input().readOnly, b.input().placeholder], ["half a sentence", false, "Add a note for Marshal"]);
    b.key("Enter");
    await settle();
    assert.deepEqual([b.box(), b.sent, b.kept.get("project")], ["", ["half a sentence"], ""]);
  });

  test("a message that was refused, went stale or got no answer stays in the box", async () => {
    for (const [answer, words] of [
      [{message: "Marshal is busy."}, /Marshal is busy\./],
      [{accepted: false}, /Check the result before trying again\./],
      [undefined, /Check the result before trying again\.|Could not confirm/],
      [new Error("offline"), /Could not confirm\. Check the result before trying again\./]
    ]) {
      const b = open(answer === undefined ? null : answer);
      b.show(frame("manual"));
      b.edit("keep me");
      b.key("Enter");
      await settle();
      assert.deepEqual([b.box(), b.kept.get("project"), b.sent.length], ["keep me", "keep me", 1]);
      assert.match(b.dock.textContent, words);
      assert.equal(b.input().readOnly, false);
    }
  });

  test("an open chat takes the message even where the Home box would", async () => {
    const b = open();
    b.show({...manual, act: {tokens: {say: "fixture"}}});
    b.edit("to the chat");
    b.key("Enter");
    await settle();
    assert.equal(b.posts.length, 1);
    assert.equal(b.posts[0].op, "run/chat.send");
    assert.deepEqual(b.sent, []);
  });

  test("the draft of a project comes back with it, and words added while sending stay", async () => {
    const b = open(undefined, new Map([["project", "kept from before"]]));
    b.show(frame("manual"));
    assert.equal(b.box(), "kept from before");
    b.show(frame("manual", {settingsActions: {projectId: "other"}}));
    assert.equal(b.box(), "");
    b.show(frame("manual"));
    assert.equal(b.box(), "kept from before");
    b.key("Enter");
    b.edit("kept from before and more");
    await settle();
    assert.equal(b.box(), "kept from before and more");
  });

  test("a message given back joins what is there", () => {
    const kept = new Map(), b = open(undefined, kept);
    b.show(frame("manual"));
    b.edit("mine");
    b.dock.events["marshal-draft"]({detail: {text: "given back"}});
    assert.match(b.box(), /mine\s+given back|given back\s+mine/);
    const now = b.box();
    assert.equal(kept.get("project"), now, "leaving the Console would lose it");
    for (const detail of [undefined, {}, {text: 5}, {text: "  "}]) b.dock.events["marshal-draft"]({detail});
    assert.equal(b.box(), now);
    assert.equal(b.dock.attrs["data-takes-draft"], "true");
    b.show(frame("manual", {act: undefined}));
    assert.equal(b.dock.attrs["data-takes-draft"], undefined);
  });

  test("Up brings back only messages that are whole", async () => {
    const b = open();
    const turns = ["first words", "with a [redacted] part", "x".repeat(4095), "a longer one of this page", "from the terminal"]
      .map((prompt, i) => ({id: String(i), prompt, state: "complete", blocks: []}));
    b.show(frame("manual", {thread: {available: true, turns: turns.slice(0, 3)}}));
    b.edit("a  longer one\nof this page");
    b.key("Enter");
    await settle();
    b.edit("on its way");
    b.key("Enter");
    await settle();
    b.show(frame("manual", {thread: {available: true, turns}}));
    const up = () => { b.key("ArrowUp"); return b.box(); };
    // Sent from here and not told yet, the terminal's, this page's own word for word.
    assert.deepEqual([up(), up(), up(), up(), up()],
      ["on its way", "from the terminal", "a  longer one\nof this page", "first words", "first words"]);
    b.key("ArrowDown");
    assert.equal(b.box(), "a  longer one\nof this page");
  });
}
