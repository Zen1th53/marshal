"use strict";
// The page's own frame around the Console: a lost connection and trying
// again. The page is the one of console-attention-mount.cjs.
const fs = require("node:fs");
const harness = fs.readFileSync("testdata/console-attention-mount.cjs", "utf8");
new Function("require", harness.slice(0, harness.indexOf('\ntest("'))
  .replace("{onFrame, disconnected, loseSession}", "{onFrame, disconnected, loseSession, feedback, takeReview}") + "\n(" + edges + ")();")(require);

function edges() {
  const text = (p, id) => p.env.elements.get(id).textContent;

  test("a connection lost while an action is sent says so, and leaves other words alone", async () => {
    const p = page();
    p.show();
    p.env.feedback("wait", "Sending the action…");
    p.env.disconnected("Marshal is not answering.");
    assert.equal(text(p, "feedback"), "The connection was lost while the action was sent. Marshal's answer is asked for as soon as it is back.");
    for (const [kind, words] of [["ok", "Saved."], ["wait", "Waiting for confirmation…"], ["", ""]]) {
      const q = page();
      q.show();
      q.env.feedback(kind, words);
      q.env.disconnected("Marshal is not answering.");
      assert.equal(text(q, "feedback"), words);
      assert.match(text(q, "offline"), /^Disconnected from Marshal\. Marshal is not answering\./);
      assert.equal(q.env.elements.get("offline").hidden, false);
    }
  });

  test("the page waits longer each time, and Retry now opens one stream", async () => {
    const p = page(), get = id => p.env.elements.get(id), timers = new Map(), streams = [];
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
    get("console-retry-now").onclick();
    get("console-retry-now").onclick();
    assert.equal(streams.length, before + 1);
    assert.equal(retry().length, 0);
    assert.ok(get("console-retry-now").hidden);
    assert.match(text(p, "offline"), /Reconnecting…$/);
    // Signed out meanwhile: nothing is asked any more.
    streams.at(-1)(new Error("offline"));
    await settle();
    p.env.loseSession();
    get("console-retry-now").onclick();
    assert.equal(streams.length, before + 1);
  });
}
