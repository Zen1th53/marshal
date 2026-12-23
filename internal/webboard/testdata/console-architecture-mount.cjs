"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const vm = require("node:vm");
const read = path => fs.readFileSync(path, "utf8");
const html = read("page/index.html");
const settle = () => new Promise(resolve => setImmediate(resolve));
const accepted = "Show the accepted architecture map (read only)";

// Use the adapter tests' DOM and the review tests' synthetic address.
const adapter = read("testdata/console-architecture-adapter.cjs");
const dom = adapter.slice(adapter.indexOf("class Node {"), adapter.indexOf("// The page's own reader"));
const address = vm.runInNewContext(read("testdata/architecture-review.cjs").match(/^const address = .*$/m)[0] + "\naddress");

function page(hash = "#console") {
  const storage = new Map([["marshal-board-session", "fixture"]]);
  const reads = [], posts = [], imports = [];
  const note = {op: "architecture/note.add", target: {kind: "architecture-element", id: "part"},
    revision: 2, token: "first"};
  const open = {op: "team/architecture.open", target: {kind: "team", id: "architecture"},
    revision: 2, attemptId: "accepted", token: "map"};
  const preference = {advanced: true};
  const frame = {v: 1, top: {project: "sample", state: "Working"}, nowLine: {}, act: {tokens: {}},
    settingsActions: {projectId: "sample", capabilities: [note, open], console: {preference}}};
  const snapshot = {notice: "", history: [{kind: "THEN", revision: 1}],
    records: {revision: 2, elements: {part: {id: "part", key: "Service"}}},
    layouts: {main: {width: 200, height: 100, nodes: [{id: "Service", x: 0, y: 0, width: 120, height: 60}]}}};
  const reply = (data, status = 200) => ({ok: status < 400, status, json: async () => data,
    text: async () => JSON.stringify(data)});
  const window = Object.assign(new EventTarget(), {scrollTo() {}, matchMedia: () => new EventTarget()});
  const env = vm.createContext({
    assert, window, location: {hash, search: ""}, performance, crypto: require("node:crypto").webcrypto,
    setTimeout() {}, clearTimeout() {}, setInterval() {},
    sessionStorage: {getItem: k => storage.get(k), setItem: (k, v) => storage.set(k, v), removeItem: k => storage.delete(k)},
    async fetch(path, options) {
      assert.equal(options.headers.Authorization, "Bearer fixture");
      if (path === "/api/events") return new Promise(() => {});
      if (path === "/api/report/results") return reply({results: []});
      if (path === "/api/board") return reply(frame);
      if (path === "/api/act") {
        const body = JSON.parse(options.body);
        posts.push(body);
        if (body.preview) return reply({status: "preview", confirmation: {nonce: "confirmed"}});
        return reply({requestId: body.requestId, status: "applied"});
      }
      if (path === "/api/act/receipts/restored") return reply({requestId: "restored", status: "applied"});
      reads.push(path);
      if (path === "/api/architecture/review") return reply({key: frame.review.key, url: address});
      if (path === "/api/architecture?kind=THEN&revision=1") return reply({...snapshot, selected: snapshot.history[0]});
      assert.equal(path, "/api/architecture");
      return env.pending || reply(snapshot, env.empty ? 204 : 200);
    }
  });
  env.global = env;
  vm.runInContext(dom + `
    Object.assign(Node.prototype, {
      addEventListener() {}, removeEventListener() {}, removeAttribute(key) { delete this.attrs[key]; },
      insertBefore(child, before) {
        child.remove();
        child.parentNode = this;
        this.children.splice(before ? this.children.indexOf(before) : this.children.length, 0, child);
      }
    });
    Object.defineProperty(Node.prototype, "nextSibling", {get() {
      return this.parentNode?.children[this.parentNode.children.indexOf(this) + 1] || null;
    }});
    Object.assign(globalThis, {label, button});
  `, env);
  const doc = env.document, events = new EventTarget(), ids = new Map();
  // The composer creates its controls after the shell has been parsed.
  const createElement = doc.createElement;
  const make = tag => {
    const node = Object.assign(createElement(tag), {
      dataset: {}, style: {}, classList: {toggle() {}},
      scrollTop: 0, clientHeight: 0, scrollHeight: tag === "textarea" ? 44 : 0
    });
    if (["input", "textarea", "select", "button"].includes(tag)) {
      node.value = "";
      node.disabled = false;
    }
    return node;
  };
  doc.createElement = make;
  for (const [, tag, attrs, id] of html.matchAll(/<(\w+)([^>]*\bid="([^"]+)"[^>]*)>/g)) {
    if (id === "ar-review-frame") continue;
    const node = Object.assign(make(tag), {id, hidden: /\bhidden\b/.test(attrs)});
    if (attrs.includes("tabindex")) node.setAttribute("tabindex", "-1");
    ids.set(id, node);
    doc.body.append(node);
  }
  const get = id => id === "ar-review-frame" ? get("ar-review-viewport").querySelector("iframe") : ids.get(id);
  doc.body.classList = {toggle() {}};
  Object.assign(doc, {head: make("head"), documentElement: make("html"), getElementById: get,
    querySelectorAll: () => [], querySelector: () => make("a"), addEventListener: events.addEventListener.bind(events)});
  get("s-architecture").append(get("ar-open"), get("ar-review"), get("h-now"));
  get("ar-review").append(get("ar-review-note"), get("ar-review-viewport"));
  get("ar-review-template").content = {firstElementChild: {cloneNode: () => make("iframe")}};
  const nav = get("console-views"), map = get("console-map");
  get("console-shell").append(nav, map, get("console-chat"), get("console-composer"));
  get("console-chat").append(get("console-lead"), get("console-thread"));

  // Load each module in the page's own realm. Keep the actual hash, frame,
  // review, command and recovery paths, skipping unrelated Board paints.
  env.load = path => {
    imports.push(path);
    const source = read("page" + path).replace(/^export /gm, "");
    const names = path.endsWith("-adapter.js") ? "mountConsoleArchitecture" : "advancedNavigation, architecture";
    return Promise.resolve(vm.runInContext("(() => {" + source + "\nreturn {" + names + "};})()", env));
  };
  for (const name of ["marks", "thread-turn", "thread", "composer", "conversation"]) vm.runInContext(read("page/console-" + name + ".js"), env);
  vm.runInContext(read("page/app.js").replaceAll('import("/console-architecture', 'load("/console-architecture')
    .replace(/\}\)\(\);\s*$/, `
      updateConsoleStatus = function () {};
      render = function (f) {
        renderReview(f);
        if (route.name === "console") renderConsole(f);
        checkCommandPreview();
      };
      Object.assign(globalThis, {onFrame, boardFetch, boardNow, disconnected, recoverSetting, loseSession,
        activate: id => consoleArchitecture.activate(id)});
    })();`), env);
  events.dispatchEvent(new Event("DOMContentLoaded"));
  return {env, doc, get, nav, map, frame, preference, note, storage, reads, posts, imports, reply, snapshot,
    show() { env.onFrame(JSON.stringify(frame)); },
    go(hash) { env.location.hash = hash; window.dispatchEvent(new Event("hashchange")); },
    view(name) { env.button(nav, name).click(); },
    find(name) { return env.label(map, name); }};
}

test("Advanced only, no Security action or route, no late mount, reversible Chat", async () => {
  const p = page("#home");
  p.preference.advanced = false;
  p.show();
  p.go("#console");
  assert.deepEqual(p.imports, []);
  p.preference.advanced = true;
  p.show();
  p.go("#work");
  await settle();
  assert.equal(p.nav.children.length, 0);
  p.go("#console");
  const editor = p.get("console-composer").querySelector("textarea");
  editor.value = "draft";
  assert.deepEqual(p.imports.sort(), ["/console-architecture-adapter.js", "/console-architecture.js"]);
  assert.equal(html.split('href="/console-architecture.css"').length, 2);
  assert.deepEqual(Array.from(p.nav.querySelectorAll("button"), b => b.textContent), ["Chat", "Architecture"]);
  const soon = p.env.label(p.nav, "Security, unavailable, soon");
  assert.equal(soon.tag, "span");
  assert.equal(soon.textContent, "Security soon");
  assert.equal(soon.attrs.role, "note");
  assert.equal(soon.attrs["aria-disabled"], "true");
  assert.equal(soon.tabIndex, undefined);
  assert.equal(soon.onclick, undefined);
  for (const key of ["href", "tabindex", "data-route", "accesskey"]) assert.equal(soon.getAttribute(key), null);
  soon.focus();
  assert.notEqual(p.doc.activeElement, soon);
  soon.click();
  assert.equal(soon.key("Enter"), false);
  assert.equal(p.env.activate("security"), false);
  assert.equal(p.env.location.hash, "#console");
  assert.equal(p.reads.length + p.posts.length, 0);
  p.view("Architecture");
  await settle();
  assert.equal(p.map.hidden, false);
  assert.equal(p.get("console-composer").hidden, true);
  p.show();
  assert.deepEqual(p.reads, ["/api/architecture"]);
  p.view("Chat");
  assert.equal(p.map.hidden, true);
  assert.equal(p.get("console-composer").querySelector("textarea"), editor);
  assert.equal(editor.value, "draft");
  p.view("Architecture");
  p.find("Fit").focus();
  p.preference.advanced = false;
  p.show();
  assert.equal(p.doc.activeElement, p.get("console-lead"));
  assert.equal(p.nav.children.length + p.map.children.length, 0);
  for (const hash of ["#security", "#console/security"]) {
    p.go(hash);
    assert.equal(p.get("s-home").hidden, false);
  }
});

async function opened(empty = false) {
  const p = page();
  p.env.empty = empty;
  p.show();
  await settle();
  p.view("Architecture");
  await settle();
  return p;
}

test("notes use live authority and matching receipts, leaving cancels confirmation", async () => {
  const p = await opened();
  p.find("Service").click();
  const input = p.find("Owner note");
  input.value = "Check this";
  input.oninput();
  const preview = p.find("Save note");
  preview.click();
  await settle();
  const stale = p.env.button(p.map, "Confirm");
  p.view("Chat");
  stale.click();
  assert.equal(p.posts.length, 1);
  p.view("Architecture");
  await settle();
  assert.equal(p.find("Owner note").value, "Check this");
  preview.click();
  await settle();
  p.note.token = "rotated";
  p.show();
  const before = p.reads.length;
  await p.env.button(p.map, "Confirm").click();
  await settle();
  assert.equal(p.posts[2].token, "rotated");
  assert.equal(p.posts[2].requestId, p.posts[1].requestId);
  assert.equal(p.posts[2].payload.text, "Check this");
  assert.equal(p.reads.length, before + 1);
  assert.equal(p.find("Owner note").value, "");
  p.storage.set("marshal-board-setting-request", JSON.stringify({...p.posts[2], requestId: "restored"}));
  await p.env.recoverSetting();
  assert.equal(p.reads.length, before + 2);
  p.find("Owner note").value = "Another note";
  p.find("Owner note").oninput();
  const revoked = p.find("Save note");
  revoked.click();
  await settle();
  const confirm = p.env.button(p.map, "Confirm");
  p.frame.settingsActions.capabilities = [];
  p.show();
  confirm.click();
  assert.equal(p.find("Owner note"), undefined);
  assert.equal(p.find(accepted), undefined);
  revoked.click();
  await settle();
  assert.equal(p.posts.length, 4);
  assert.equal(p.posts[3].preview, true);
});

test("accepted fallback, live review and revision survive frame and view changes", async () => {
  const p = page();
  p.env.empty = true;
  p.frame.review = {key: "review", readOnly: true};
  p.show();
  await settle();
  assert.deepEqual(p.reads, []);
  p.view("Architecture");
  await settle();
  const iframe = p.get("ar-review-frame");
  assert.ok(iframe && p.map.contains(iframe));
  assert.ok(!p.map.textContent.includes(address));
  await p.find(accepted).click();
  assert.deepEqual(p.posts.map(b => b.op), ["team/architecture.open", "team/architecture.open"]);
  assert.ok(p.posts[0].preview && p.posts[1].confirmation);
  p.env.empty = false;
  p.frame.architecture = {accepted: true, revision: 3};
  p.show();
  await settle();
  p.find("History").click();
  p.find("Before · revision 1").click();
  await settle();
  const history = "/api/architecture?kind=THEN&revision=1";
  assert.equal(p.reads.at(-1), history);
  p.view("Chat");
  p.view("Architecture");
  await settle();
  assert.equal(p.reads.at(-1), history);
  assert.equal(p.get("ar-review-frame"), iframe);
  assert.equal(p.reads.filter(r => r.endsWith("/review")).length, 1);
  for (const hash of ["#arch-part", "#architecture/r=review", "#architecture"]) {
    p.go(hash);
    assert.equal(p.get("s-architecture").hidden, false);
    assert.equal(p.get("ar-open").nextSibling, p.get("ar-review"));
    assert.equal(p.get("ar-review-frame"), iframe);
    assert.equal(p.map.children.length, 0);
  }
});

test("reconnect reads once, project and session changes retire pending work", async () => {
  const p = await opened();
  p.env.disconnected("Offline");
  assert.equal(p.map.hidden, false, "the map stays to be read");
  p.show();
  await settle();
  assert.deepEqual(p.reads, ["/api/architecture", "/api/architecture"]);
  let release;
  p.env.pending = new Promise(resolve => { release = resolve; });
  p.frame.architecture = {accepted: true, revision: 4};
  p.show();
  assert.equal(p.reads.length, 3);
  p.find("Service").click();
  p.find("Owner note").value = "Check this";
  p.find("Owner note").oninput();
  const old = p.find("Save note");
  p.frame.settingsActions.projectId = "other";
  p.show();
  release(p.reply({...p.snapshot, notice: "obsolete"}));
  await settle();
  old.click();
  assert.equal(p.posts.length, 0);
  assert.equal(p.map.hidden, true);
  assert.doesNotMatch(p.map.textContent, /obsolete/);
  p.view("Architecture");
  p.frame.act = null;
  p.frame.settingsActions.capabilities = [];
  p.show();
  assert.equal(p.map.hidden, true);
  p.env.loseSession();
  p.show();
  assert.equal(p.nav.children.length + p.map.children.length, 0);
  assert.equal(p.get("ar-open").nextSibling, p.get("ar-review"));
});

test("leaving during an accepted preview prevents dispatch and teardown restores the panel", async () => {
  const p = await opened(true);
  const pending = p.find(accepted).click();
  p.view("Chat");
  await pending;
  assert.equal(p.posts.length, 1);
  assert.equal(p.posts[0].preview, true);
  p.view("Architecture");
  p.env.window.dispatchEvent(new Event("pagehide"));
  p.show();
  assert.equal(p.get("ar-open").nextSibling, p.get("ar-review"));
  assert.equal(p.map.children.length + p.nav.children.length, 0);
});

test("going from the Console to a review while a question is open sends nothing and shows the review", async () => {
  const p = await opened();
  p.find("Service").click();
  const input = p.find("Owner note");
  input.value = "Check this";
  input.oninput();
  p.find("Save note").click();
  await settle();
  const confirm = p.env.button(p.map, "Confirm");
  assert.ok(confirm);
  p.frame.review = {key: "review", readOnly: false};
  p.show();
  await settle();
  p.go("#architecture");
  await settle();
  assert.equal(p.get("console-shell").hidden, true);
  assert.equal(p.get("s-architecture").hidden, false);
  assert.equal(p.get("ar-review").hidden, false);
  assert.ok(p.get("s-architecture").contains(p.get("ar-review-frame")));
  confirm.click();
  await settle();
  assert.deepEqual(p.posts.map(b => !!b.preview), [true], "only the question was asked");
  assert.equal(p.env.button(p.get("board-shell"), "Confirm"), undefined);
});

for (const advanced of [false, true]) {
  test("Marshal's link opens the review in the Console, Advanced " + (advanced ? "on" : "off"), async () => {
    const p = page("#console/architecture");
    p.preference.advanced = advanced;
    p.frame.review = {key: "review", readOnly: false};
    p.frame.decision = {kind: "architecture", lines: [], nodes: [], actions: [], choices: []};
    p.show();
    await settle();
    await settle();
    const looks = () => {
      assert.equal(p.get("console-shell").hidden, false);
      assert.equal(p.get("s-architecture").hidden, true);
      assert.ok(!p.map.hidden && p.get("console-chat").hidden);
      assert.ok(p.map.contains(p.get("ar-review-frame")));
    };
    looks();
    p.show();
    looks();
    p.view("Chat");
    assert.equal(p.get("console-chat").hidden, false);
    assert.equal(p.nav.children.length > 0, advanced, "the saved switch decides again");
    p.show();
    assert.equal(p.get("console-chat").hidden, false, "a frame does not open the view again");
    // The card's own button, as often as it is pressed.
    p.go("#console/architecture");
    await settle();
    looks();
    assert.equal(p.preference.advanced, advanced);
    assert.equal(p.posts.length, 0);
  });
}

test("a linked view stays when the settings come after the first frame", async () => {
  const p = page("#console/architecture"), settings = p.frame.settingsActions;
  settings.projectId = "another-name";
  p.preference.advanced = false;
  p.frame.review = {key: "review", readOnly: false};
  delete p.frame.settingsActions;
  p.show();
  await settle();
  assert.equal(p.map.hidden, false);
  p.frame.settingsActions = settings;
  p.show();
  await settle();
  assert.equal(p.map.hidden, false);
  assert.ok(p.get("console-chat").hidden && p.map.contains(p.get("ar-review-frame")));
});

test("a link that comes before its review shows the waiting card", async () => {
  const p = page("#console/architecture");
  p.preference.advanced = false;
  p.frame.decision = {kind: "architecture", lines: [], nodes: [], actions: [], choices: []};
  p.show();
  await settle();
  assert.equal(p.get("console-shell").hidden, false);
  assert.ok(!p.get("console-chat").hidden && p.nav.children.length === 0);
});
