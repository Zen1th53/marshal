"use strict";
// The page's own frame around the Console: a lost connection, trying again and
// the attempts of a task. The page is the one of console-attention-mount.cjs.
const fs = require("node:fs");
const harness = fs.readFileSync("testdata/console-attention-mount.cjs", "utf8");
new Function("require", harness.slice(0, harness.indexOf('\ntest("'))
  .replace("{onFrame, disconnected, loseSession}", "{onFrame, disconnected, loseSession, feedback, renderDrawer, takeReview}") + "\n(" + edges + ")();")(require);

function edges() {
  const text = (p, id) => p.env.elements.get(id).textContent;

  test("a connection lost while an action is sent says so, and leaves other words alone", async () => {
    const p = page("#home");
    p.show();
    p.env.feedback("wait", "Sending the action…");
    p.env.disconnected("Marshal is not answering.");
    assert.equal(text(p, "feedback"), "The connection was lost while the action was sent. Marshal's answer is asked for as soon as it is back.");
    for (const [kind, words] of [["ok", "Saved."], ["wait", "Waiting for confirmation…"], ["", ""]]) {
      const q = page("#home");
      q.show();
      q.env.feedback(kind, words);
      q.env.disconnected("Marshal is not answering.");
      assert.equal(text(q, "feedback"), words);
      assert.match(text(q, "offline"), /^Disconnected from the Marshal Board\. Marshal is not answering\./);
      assert.equal(q.env.elements.get("offline").hidden, false);
    }
  });

  test("the page waits longer each time, and Retry now opens one stream", async () => {
    const p = page("#home"), get = id => p.env.elements.get(id), timers = new Map(), streams = [];
    let ids = 0;
    p.env.setTimeout = (fn, ms) => { timers.set(++ids, {fn, ms}); return ids; };
    p.env.clearTimeout = id => timers.delete(id);
    p.env.fetch = path => {
      assert.equal(path, "/api/events");
      return new Promise((_, reject) => streams.push(reject));
    };
    const retry = () => [...timers].filter(([, t]) => t.fn.name === "connect");
    p.show();
    p.env.dropStream(new Error("offline"));
    await settle();
    const waits = [];
    for (let i = 0; i < 7; i++) {
      const [[id, timer], ...more] = retry();
      assert.deepEqual(more, [], "one retry at a time");
      waits.push(timer.ms / 1000);
      timers.delete(id);
      timer.fn();
      streams.at(-1)(new Error("offline"));
      await settle();
    }
    assert.deepEqual(waits, [1, 2, 4, 8, 16, 30, 30]);
    const before = streams.length;
    get("retry-now").onclick();
    get("retry-now").onclick();
    get("console-retry-now").onclick();
    assert.equal(streams.length, before + 1);
    assert.equal(retry().length, 0);
    assert.ok(get("retry-now").hidden && get("console-retry-now").hidden);
    assert.match(text(p, "offline"), /Reconnecting…$/);
    // Signed out meanwhile: nothing is asked any more.
    streams.at(-1)(new Error("offline"));
    await settle();
    p.env.loseSession();
    get("retry-now").onclick();
    assert.equal(streams.length, before + 1);
  });

  test("a task says how often it was sent back, or else how often it was started", () => {
    const p = page("#work/T1"), data = new WeakMap();
    Object.defineProperty(p.env.Element.prototype, "dataset", {get() {
      if (!data.has(this)) data.set(this, {});
      return data.get(this);
    }});
    p.env.Node = p.env.Element;
    p.env.document.createTextNode = words => Object.assign(new p.env.Element("span"), {textContent: words});
    const attempt = task => {
      p.env.renderDrawer({...p.frame, lanes: {items: []}, tasks: [{id: "T1", title: "Parser", state: "building", ...task}]});
      const all = [];
      (function walk(n) { all.push(n); (n.children || []).forEach(walk); })(p.env.elements.get("dr-facts"));
      const name = all.findIndex(n => n.tagName === "DT" && n.textContent === "Attempt");
      return name < 0 ? "" : all.slice(name).find(n => n.tagName === "DD").textContent;
    };
    for (const [task, want] of [
      [{}, "first attempt"],
      [{starts: 1}, "first attempt"],
      [{starts: 3}, "a worker was started 3 times"],
      [{returns: 1, starts: 2}, "attempt 2: the reviewer sent it back 1 time"],
      [{returns: 2}, "attempt 3: the reviewer sent it back 2 times"],
      [{returns: 0, starts: 2, note: "rework 4"}, "a worker was started 2 times"],
      [{state: "todo"}, ""],
      [{state: "merged", starts: 2}, "a worker was started 2 times"]
    ]) assert.equal(attempt(task), want, JSON.stringify(task));
  });
}
