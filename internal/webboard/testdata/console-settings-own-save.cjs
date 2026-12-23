// The Console Settings adapter right after its own save, without a server: the
// host here is a small stand-in whose frames the test writes.
"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const vm = require("node:vm");

const harness = fs.readFileSync("testdata/console-settings-adapter.cjs", "utf8");
const from = harness.indexOf("const doc = {"), to = harness.indexOf("function part(");
assert.ok(from >= 0 && to > from, "the page elements of the live test moved");
const Element = vm.runInThisContext("(() => {" + harness.slice(from, to) + "return Element;})()");
const dataURL = text => "data:text/javascript;base64," + Buffer.from(text).toString("base64");
const component = fs.readFileSync("page/console-settings.js", "utf8").replace(/^import .*$/m, () => fs.readFileSync("page/console-engines.js", "utf8").replace(/^export /gm, ""));
const adapter = import(dataURL(fs.readFileSync("page/console-settings-adapter.js", "utf8")
  .replace('"./console-settings.js"', JSON.stringify(dataURL(component)))));

// board mounts the adapter. The token changes with every frame, as a real one
// does; revision(key) is what the next frame says about a setting.
async function board(revision) {
  const root = new Element("main"), posts = [];
  let serial = 0, saved = 0, seen = 0, trail = 0, ui;
  const values = {first: "a", second: "a"};
  const frame = () => ({
    settings: {revision: 1 + seen, rows: Object.keys(values).map(key => ({key, label: key, value: values[key], effective: values[key]}))},
    settingsActions: {projectId: "project", capabilities: Object.keys(values).map(key =>
      ({op: "settings/set", target: {kind: "setting", id: key}, values: ["a", "b"], revision: revision(key, seen), token: key + "-" + serial}))}
  });
  // One frame after a save still shows what was before it.
  const refresh = async () => { serial++; if (trail) trail--; else seen = saved; ui.update(frame()); };
  ui = (await adapter).mountConsoleSettingsAdapter(root, {
    refresh, receipt: async () => null, receiptMessage: r => r.result, settingMeta: row => ({label: row.key}),
    post: async (body, token) => {
      posts.push({key: body.payload.key, preview: !!body.preview, revision: body.revision, token, newest: body.payload.key + "-" + serial});
      if (body.preview) return {confirmation: {nonce: "n"}};
      values[body.payload.key] = body.payload.value;
      saved++;
      trail = 1;
      return {status: "applied", revision: 1 + saved, result: "Saved."};
    }
  });
  await refresh();
  const find = id => root.all().find(x => x.dataset.focus === id);
  const status = () => root.querySelector('[role="status"]')?.textContent || "";
  return {posts, status, async choose(key, option) {
    const count = posts.length;
    find(key + ":option-" + option).onclick();
    for (let i = 0; i < 200 && !(posts.length >= count + 2 && status() === "Saved."); i++) await new Promise(resolve => setImmediate(resolve));
    return posts.slice(count);
  }};
}

for (const [name, revision] of [
  ["the other setting keeps its revision", (key, seen) => key === "first" && seen ? 2 : 1],
  ["both settings carry the new revision", (_, seen) => 1 + seen]
]) {
  test("a change right after an own save goes out with the newest token: " + name, async () => {
    const p = await board(revision);
    assert.equal((await p.choose("first", 1)).length, 2);
    const sent = await p.choose("second", 1);
    assert.deepEqual(sent.map(b => [b.key, b.preview]), [["second", true], ["second", false]], p.status());
    for (const b of sent) assert.equal(b.token, b.newest);
    assert.equal(sent[0].revision, revision("second", 1));
    assert.equal(p.status(), "Saved.");
  });
}
