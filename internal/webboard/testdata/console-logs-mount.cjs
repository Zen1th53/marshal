"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const vm = require("node:vm");
const read = path => fs.readFileSync(path, "utf8");

// Reuse the real page startup, hash changes, frame delivery and review flow.
// Add the Logs modules to the fixture's loader and model its scrollport.
const fixture = read("testdata/console-architecture-mount.cjs");
const {page, html, settle} = vm.runInNewContext(fixture.slice(0, fixture.indexOf('test("'))
  .replace('read("page/app.js")', 'read("page/app.js").replaceAll(\'import("/console-logs\', \'loadLogs("/console-logs\')')
  + "\n({page, html, settle})", {require, EventTarget, Event, performance, setImmediate});

const entry = n => ({text: "line " + n, at: new Date(1000 * n).toISOString(), tone: "info"});

function board(hash) {
  const p = page(hash);
  const {env, frame, get, doc} = p;
  const logs = get("console-logs");
  const all = cls => Array.from(logs.querySelectorAll("*")).filter(n => n.className?.split(" ").includes(cls));
  const one = cls => all(cls)[0];
  get("console-shell").insertBefore(get("console-offline"), get("console-chat"));
  get("console-shell").insertBefore(logs, get("console-chat"));
  const create = doc.createElement;
  doc.createElement = tag => {
    const node = create(tag);
    node.addEventListener = (type, listener) => { node["on" + type] = listener; };
    if (tag === "div") {
      node.clientHeight = 20;
      Object.defineProperty(node, "scrollHeight", {get: () => 10 * all("cl-line").length});
      let y = 0;
      Object.defineProperty(node, "scrollTop", {
        get: () => y,
        set: value => { y = Math.max(0, Math.min(value, node.scrollHeight - node.clientHeight)); }
      });
    }
    if (tag === "li") node.getBoundingClientRect = () => {
      const top = 10 * all("cl-line").indexOf(node) - one("cl-scroll").scrollTop;
      return {top, bottom: top + 10};
    };
    return node;
  };
  const lifecycle = [];
  env.loadLogs = async path => {
    p.imports.push(path);
    const adapter = path.endsWith("-adapter.js");
    const name = adapter ? "mountConsoleLogsView" : "mountConsoleLogs";
    const source = read("page" + path).replace('import "./console-marks.js";', read("page/console-marks.js")).replace(/^export /gm, "");
    const mount = vm.runInContext("(() => {" + source + "\nreturn " + name + ";})()", env);
    if (!adapter) return {mountConsoleLogs: mount};
    return {mountConsoleLogsView(...args) {
      lifecycle.push("mount");
      const view = mount(...args);
      return {
        update(f, state) { lifecycle.push(state.current); view.update(f, state); },
        dispose() { lifecycle.push("dispose"); view.dispose(); }
      };
    }};
  };
  frame.top.run = "run";
  frame.activity = [5, 4, 3, 2, 1].map(entry);
  return {...p, logs, all, one, lifecycle};
}

async function opened() {
  const p = board();
  p.show();
  await settle();
  p.view("Logs");
  return p;
}

test("Advanced alone offers Logs, with no new route or late mount", async () => {
  assert.equal(html.split('href="/console-logs.css"').length, 2);
  assert.match(html, /id="console-shell"[^]*id="console-offline"[^]*id="console-logs" hidden><\/div>\s*<div id="console-chat"/);
  assert.match(read("page/app.css"), /#console-logs:not\(\[hidden\]\).*display:flex.*min-height:0/);
  const p = board("#activity");
  p.preference.advanced = false;
  p.show();
  assert.equal(p.get("s-activity").hidden, false);
  p.go("#console");
  assert.equal(p.imports.length, 0);
  p.preference.advanced = true;
  p.show();
  p.go("#console/logs");
  await settle();
  assert.equal(p.get("s-home").hidden, false);
  assert.deepEqual(p.lifecycle, []);
  p.go("#console");
  assert.deepEqual(Array.from(p.nav.querySelectorAll("button"), b => b.textContent), ["Chat", "Architecture", "Logs"]);
  const editor = p.get("console-composer").querySelector("textarea");
  editor.value = "draft";
  p.view("Logs");
  assert.equal(p.env.location.hash, "#console");
  assert.ok(!p.logs.hidden && p.map.hidden && p.get("console-chat").hidden && p.get("console-composer").hidden);
  assert.deepEqual(p.all("cl-source").filter(b => !b.hidden).map(b => b.textContent), ["event"]);
  assert.equal(p.all("cl-branch").length, 0);
  p.one("cl-toggle").focus();
  p.view("Chat");
  assert.equal(p.doc.activeElement, p.env.button(p.nav, "Chat"));
  assert.equal(p.logs.children.length, 0);
  assert.equal(p.get("console-composer").querySelector("textarea").value, "draft");
  p.frame.activity.unshift(entry(6));
  p.show();
  assert.equal(p.logs.children.length, 0);
  p.view("Logs");
  assert.equal(p.all("cl-message").at(-1).textContent, "line 6");
  assert.equal(p.lifecycle.filter(x => x === "mount").length, 1);
  assert.equal(p.reads.length + p.posts.length, 0);
});

test("unavailable Logs assets leave Chat and Architecture usable", async () => {
  const p = board();
  p.env.loadLogs = async () => { throw new Error("unavailable"); };
  p.show();
  await settle();
  assert.equal(p.env.button(p.nav, "Logs"), undefined);
  assert.ok(p.logs.hidden);
  p.view("Architecture");
  await settle();
  assert.ok(!p.map.hidden);
  p.view("Chat");
  assert.ok(!p.get("console-chat").hidden);
});

test("Logs that did not load are asked for again and join the navigation from the conversation", async () => {
  const p = board(), load = p.env.loadLogs, asked = [];
  let down = true;
  p.env.loadLogs = async path => {
    asked.push(path);
    if (down) throw new Error("unavailable");
    return load(path.split("?")[0]);
  };
  p.show();
  await settle();
  p.show();
  await settle();
  assert.equal(asked.length, 2, "not with every frame");
  down = false;
  p.view("Architecture");
  vm.runInContext("{ const now = Date.now; Date.now = () => now() + 10000; }", p.env);
  p.show();
  await settle();
  assert.match(asked.at(-1), /-adapter\.js\?again=1$/);
  assert.ok(!p.map.hidden, "the open view stays");
  p.view("Chat");
  p.doc.activeElement?.blur?.();
  p.doc.activeElement = null;
  p.show();
  p.view("Logs");
  assert.ok(!p.logs.hidden);
});

test("same-run reconnect retains the paused search, expanded line, focus and reading position", async () => {
  const p = await opened();
  const scroll = p.one("cl-scroll"), tail = p.one("cl-tail");
  assert.equal(scroll.scrollTop, 30);
  p.frame.activity.unshift(entry(6));
  p.show();
  assert.equal(scroll.scrollTop, 40);
  const search = p.logs.querySelector("input");
  search.value = "line";
  search.oninput();
  const level = p.logs.querySelector("select");
  level.value = "info";
  level.onchange();
  tail.click();
  scroll.scrollTop = 10;
  scroll.onscroll();
  p.all("cl-toggle")[1].focus();
  p.all("cl-toggle")[1].click();
  const selected = p.doc.activeElement;
  p.env.disconnected("Offline");
  assert.ok(!p.logs.hidden && !p.get("console-offline").hidden && p.get("console-chat").hidden);
  assert.match(p.get("console-offline").textContent, /Offline/);
  p.frame.activity.unshift(entry(7));
  p.show();
  assert.ok(p.get("console-offline").hidden);
  assert.equal(p.logs.querySelector("input"), search);
  assert.equal(search.value, "line");
  assert.equal(p.logs.querySelector("select").value, "info");
  assert.equal(p.doc.activeElement, selected);
  assert.equal(selected.attrs["aria-expanded"], "true");
  assert.equal(scroll.scrollTop, 10);
  assert.equal(tail.textContent, "↓ 1 new");
  tail.click();
  assert.equal(scroll.scrollTop, 50);
  scroll.scrollTop = 10;
  scroll.onscroll();
  p.frame.activity.unshift(entry(8));
  p.show();
  assert.equal(scroll.scrollTop, 10);
  assert.equal(p.doc.activeElement, p.all("cl-toggle")[1]);
  assert.equal(p.doc.activeElement.attrs["aria-expanded"], "true");
  assert.equal(p.reads.length + p.posts.length, 0);
});

test("updates are bounded, equal frames keep nodes and a new run clears the list", async () => {
  const p = await opened();
  p.frame.activity = Array.from({length: 300}, (_, i) => entry(300 - i));
  p.frame.activity[0].detail = "?token=" + "synthetic";
  p.show();
  assert.equal(p.all("cl-line").length, 240);
  assert.equal(p.one("cl-message").textContent, "line 61");
  p.all("cl-toggle").at(-1).click();
  assert.doesNotMatch(p.logs.textContent, /synthetic/);
  assert.match(p.logs.querySelector("pre").textContent, /redacted/);
  const first = p.one("cl-toggle");
  p.show();
  assert.equal(p.one("cl-toggle"), first);
  p.frame.top.run = "next";
  p.frame.activity = [];
  p.show();
  assert.equal(p.all("cl-line").length, 0);
  assert.ok(!first.isConnected);
});

test("changing project, authority or Advanced retires stale controls and returns focus", async () => {
  const p = await opened();
  for (const revoke of [() => { p.frame.settingsActions.projectId = "other"; },
    () => { p.frame.act = null; p.frame.settingsActions.capabilities = []; },
    () => { p.preference.advanced = false; }]) {
    const old = p.env.button(p.nav, "Logs");
    p.one("cl-toggle").focus();
    revoke();
    p.show();
    old.click();
    assert.equal(p.doc.activeElement, p.get("console-lead"));
    assert.ok(p.logs.hidden && !p.get("console-chat").hidden);
    assert.equal(p.logs.children.length, 0);
    if (p.preference.advanced) p.view("Logs");
  }
  assert.equal(p.nav.children.length, 0);
  assert.equal(p.posts.length, 0);
});

test("leaving Logs restores classic review and disposes on exit, session loss or page teardown", async () => {
  for (const exit of [p => p.go("#architecture"), p => p.env.loseSession(),
    p => p.env.window.dispatchEvent(new Event("pagehide"))]) {
    const p = await opened();
    p.frame.review = {key: "review", readOnly: true};
    p.show();
    p.view("Architecture");
    await settle();
    assert.equal(p.logs.children.length, 0);
    const review = p.get("ar-review-frame");
    assert.ok(review && p.map.contains(review));
    p.view("Logs");
    assert.ok(p.map.hidden);
    assert.ok(!p.logs.contains(review));
    exit(p);
    assert.deepEqual(p.lifecycle.slice(-2), ["", "dispose"]);
    assert.equal(p.get("ar-open").nextSibling, p.get("ar-review"));
    assert.ok(p.logs.hidden && !p.logs.children.length);
    p.show();
    assert.equal(p.nav.children.length, 0);
    if (p.env.location.hash === "#architecture") {
      assert.equal(p.get("ar-review-frame"), review);
      assert.equal(p.reads.filter(path => path.endsWith("/review")).length, 1);
      p.go("#console");
      p.view("Logs");
      assert.equal(p.all("cl-line").length, 5);
      assert.equal(p.imports.filter(x => x === "/console-logs.js").length, 1);
    }
  }
});
