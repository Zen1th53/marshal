"use strict";
// The first rows of the Settings list are what an owner changes most, in one
// order. A place takes the first of its keys that this edition lets him set.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const page = fs.readFileSync("page/console-settings.js", "utf8").replace(/^import .*$/gm, "").replace(/^export (default )?/gm, "");
const settingsRows = new Function(page + "\nreturn settingsRows;")();
const list = (...rows) => settingsRows({settings: {rows: rows.map(r => typeof r === "string" ? {key: r, value: "x", scope: "project"} : r)}}, {}).map(r => r.row.key);

test("where every row can be set they stand in the chosen order", () => {
  assert.deepEqual(
    list("zeta", "work-mode", "codex-worker-choice", "worker-allow-commands", "worker-test-command", "global-cap", "review-provider", "failover-order", "alpha"),
    ["failover-order", "review-provider", "global-cap", "worker-test-command", "worker-allow-commands", "work-mode", "zeta", "codex-worker-choice", "alpha"]);
});

test("a row that the edition fixes gives its place to the next key, or to nobody", () => {
  const fixed = key => ({key, value: "not available", scope: "build"});
  assert.deepEqual(
    list(fixed("failover-order"), fixed("global-cap"), "work-mode", "claude-worker-choice", "codex-worker-choice", "review-provider"),
    ["codex-worker-choice", "review-provider", "work-mode", "failover-order", "global-cap", "claude-worker-choice"]);
});

test("no row is lost, doubled or made up", () => {
  const all = ["alpha", "work-mode", "beta"];
  assert.deepEqual(list(...all).sort(), [...all].sort());
  assert.deepEqual(list(), []);
});
