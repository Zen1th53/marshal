"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const vm = require("node:vm");
const read = file => fs.readFileSync(file, "utf8");
const html = read("page/index.html");
const fixture = read("testdata/console-attention-adapter.cjs");
const dom = fixture.slice(fixture.indexOf("  const elements ="), fixture.indexOf("  const $ ="));
const settle = () => new Promise(resolve => setImmediate(resolve));
const reply = (data, status = 200) => ({status, ok: status === 200,
  json: async () => data, text: async () => JSON.stringify(data)});
const choice = "choice:from-you.decide/allow";

// Share the adapter's DOM, including bubbling and focus. Run app startup,
// routing, render, frame acceptance and both action paths. Skip unrelated paints.
function page(hash = "#console", legacy = false) {
  const window = Object.assign(new EventTarget(), {matchMedia: () => new EventTarget(), scrollTo() {}});
  const events = new EventTarget(), imports = [], posts = [], reads = [];
  const frame = {v: 1, top: {project: "sample", state: "Waiting"}, nowLine: {},
    console: {mode: "auto", attention: {kind: "decision", remaining: 1}},
    act: {card: "card", tokens: {[choice]: "first"}},
    inbox: {open: ["", ""], lines: ["Review plan", "order-2 waits for your merge"]},
    decision: {title: "Review plan", revision: "rev", plan: {id: "P", version: 1, digest: "plan"},
      choices: [{id: "from-you.decide", value: "allow", label: "Approve"}]},
    settingsActions: {projectId: "sample", capabilities: []}};
  const env = vm.createContext({
    assert, window, location: {hash, search: ""}, crypto: require("node:crypto").webcrypto, Uint8Array,
    now: 1, performance: {now: () => env.now}, setTimeout() {}, clearTimeout() {}, setInterval() {},
    async loadReturn() { return {update() {}}; },
    async load(path) {
      imports.push(path);
      const source = read("page/console-engines.js") + "\n" + read("page/console-diff.js") + "\n" + read("page/console-attention.js") + "\n" + read("page" + path);
      return vm.runInContext("(() => {" + source.replace(/^import .*$/gm, "").replace(/^export /gm, "") +
        "\nreturn {mountConsoleAttention, attentionFrame, attentionLead};})()", env);
    },
    async fetch(path, options) {
      assert.equal(options.headers.Authorization, "Bearer fixture");
      if (path === "/api/events") return new Promise((_, reject) => { env.dropStream = reject; });
      if (path === "/api/report/results") return reply({});
      if (path === "/api/board") return reply(frame);
      if (path.startsWith("/api/details") || path.startsWith("/api/act/receipts/")) {
        reads.push(path);
        return env.read(path);
      }
      assert.equal(path, "/api/act");
      assert.equal(options.method, "POST");
      const body = JSON.parse(options.body);
      posts.push(body);
      return env.post(body);
    }
  });
  vm.runInContext(dom + "\nObject.assign(globalThis, {elements, stored, document, root, Element});", env);
  const {document, elements, stored, root, Element} = env;
  stored.set("marshal-board-session", "fixture");
  env.sessionStorage = {getItem: k => stored.get(k) ?? null, setItem: (k, v) => stored.set(k, v),
    removeItem: k => stored.delete(k)};
  Element.prototype.classList = {toggle() {}};
  Object.assign(document, {body: root, documentElement: {dataset: {}}, getElementById: id => elements.get(id),
    addEventListener: events.addEventListener.bind(events), querySelectorAll: () => [],
    querySelector: () => new Element("a")});
  for (const [, tag, attrs, id] of html.matchAll(/<(\w+)([^>]*\bid="([^"]+)"[^>]*)>/g)) {
    if (id === "ar-review-frame" || (legacy && id === "console-attention")) continue;
    root.append(Object.assign(new Element(tag, id), {hidden: /\bhidden\b/.test(attrs), dataset: {}}));
  }
  vm.runInContext(read("page/app.js")
    .replace('import("/console-return.js")', 'loadReturn()')
    .replace('import("/console-attention-adapter.js")', 'load("/console-attention-adapter.js")')
    .replace(/\}\)\(\);\s*$/, `
      renderReview = function () {};
      Object.assign(globalThis, {onFrame, disconnected, loseSession});
    })();`), env);
  events.dispatchEvent(new Event("DOMContentLoaded"));
  const slot = elements.get("console-attention");
  return {frame, slot, env, imports, posts, reads, events,
    card: () => slot.querySelector(".ca-card"),
    button: label => slot.all("button").find(b => b.textContent === label),
    go(next) { env.location.hash = next; window.dispatchEvent(new Event("hashchange")); },
    show() { env.onFrame(JSON.stringify(frame)); },
    async ready() { await settle(); env.now += 500; }};
}

test("it mounts once, using the current frame after import", async () => {
  assert.match(html, /href="\/app.css"[^]*href="\/console-attention.css"/);
  assert.match(html, /class="console-column">[^]*id="console-thread"[^]*id="console-attention"/);
  const p = page();
  assert.deepEqual(p.imports, []);
  p.show();
  p.frame.decision.title = p.frame.inbox.lines[0] = "Updated";
  p.show();
  await p.ready();
  assert.match(p.slot.textContent, /Updated.*1 of 2/);
  assert.deepEqual(p.imports, ["/console-attention-adapter.js"]);
  assert.equal(p.slot.children.length, 1);
  p.env.window.dispatchEvent(new Event("pagehide"));
  assert.ok(!p.slot.firstChild);
  const legacy = page("#console", true);
  legacy.show();
  assert.deepEqual(legacy.imports, []);
  const empty = page();
  delete empty.frame.console;
  empty.show();
  assert.deepEqual(empty.imports, []);
});

test("plain Enter is inert, double activation spends only the latest choice token", async () => {
  const p = page();
  p.show();
  await p.ready();
  const card = p.card(), approve = p.button("Approve");
  card.focus();
  card.key("Enter");
  // On a button Enter is the browser's own click, but a held key is not.
  assert.ok(!approve.key("Enter"));
  assert.ok(approve.key("Enter", {repeat: true}));
  card.focus();
  card.key("y");
  p.frame.act.tokens[choice] = "latest";
  p.frame.console.attention.remaining = 3;
  p.frame.inbox.lines.push("order-3 waits for your merge", "check the requirements");
  p.show();
  assert.equal(p.card(), card);
  assert.match(card.textContent, /1 of 4/);
  card.key("Enter");
  assert.deepEqual(p.posts, []);
  p.env.post = () => {
    p.frame.decision.revision = "replacement";
    p.frame.decision.title = "Another decision";
    return reply({status: "stale", text: "Old answer"}, 409);
  };
  approve.click();
  approve.click();
  await p.ready();
  assert.deepEqual(p.posts, [{action: "decide", choice: "from-you.decide", value: "allow",
    card: "card", cardRevision: "rev", planDigest: "plan", token: "latest"}]);
  assert.match(p.slot.textContent, /Another decision/);
  assert.doesNotMatch(p.slot.textContent, /Old answer/);
  p.frame.act.tokens = {};
  p.show();
  assert.ok(!p.button("Approve"));
  delete p.frame.console.attention;
  p.show();
  assert.ok(!p.card());
});

test("thread, project and session changes retire the previous mount", async () => {
  const p = page();
  const chat = {op: "run/chat.send", target: {kind: "run", id: "chat"}, runId: "chat", attemptId: "a", token: "one"};
  p.frame.settingsActions.capabilities.push(chat);
  p.show();
  await p.ready();
  const first = p.slot.firstChild;
  chat.token = "two";
  p.show();
  assert.equal(p.slot.firstChild, first);
  chat.attemptId = "b";
  p.show();
  assert.equal(first.isConnected, false);
  const next = p.slot.firstChild;
  p.frame.settingsActions.projectId = "another";
  p.show();
  assert.equal(next.isConnected, false);
  const old = p.button("Approve");
  p.env.disconnected("Offline");
  assert.ok(!p.card());
  p.show();
  await p.ready();
  old.click();
  assert.ok(p.card());
  p.env.loseSession();
  p.show();
  assert.ok(!p.slot.firstChild);
  assert.deepEqual(p.posts, []);
});

const result = "a".repeat(40);
const evidence = title => ({run: "run", tasks: [{task: "T1", result, title, diffId: "signed/page"}]});
function linked(kind = "owner") {
  const p = page();
  if (kind !== "decision") delete p.frame.decision;
  p.frame.nowLine.fromYou = "Review T1";
  p.frame.inbox = {lines: []};
  p.frame.console.attention = {kind, runId: "run", taskId: "T1", attemptId: "one", resultId: result};
  p.frame.settingsActions.capabilities.push({op: "task/accept", target: {kind: "task", id: "T1"},
    runId: "run", attemptId: "one", revision: 2, token: "accept"});
  p.env.read = () => reply(evidence("Checked work"));
  return p;
}

// Four rows wait in Manual, as the Board lists them.
function queue() {
  const p = page();
  delete p.frame.decision;
  p.frame.console = {mode: "manual", run: "needs-you", attention: {kind: "inbox", remaining: 3, runId: "R1"}};
  p.frame.inbox = {open: ["", "", "ask-1", ""], lines: ["order-1 waits for your merge", "order-2 waits for your merge",
    "check the requirements", "order-4: its check did not run"]};
  p.frame.act.tokens = {"choice:card/open/ask-1": "open-token"};
  const merge = {op: "manual/merge", target: {kind: "run", id: "R1"}, runId: "R1", revision: 3};
  p.frame.settingsActions.capabilities = ["order-1", "order-2"].map(taskId => ({...merge, taskId, attemptId: "attempt-" + taskId, token: "merge-" + taskId}));
  p.env.read = () => reply({}, 404);
  p.move = label => p.slot.all("button").find(b => b.getAttribute("aria-label") === label).click();
  p.labels = () => [".ca-answers", ".ca-tools"].flatMap(k => p.slot.querySelector(k).children).map(b => b.textContent).filter(Boolean).join();
  return p;
}

test("a finished order is shown before the card about a missing adapter, which stays one press away", async () => {
  const p = queue();
  p.frame.decision = {kind: "adapter", title: "The Claude Code adapter needs Node.js", revision: "adapter:claude:1",
    choices: [{id: "adapter.later", label: "Not now"}]};
  p.frame.console.attention = {kind: "decision", remaining: 0};
  p.frame.inbox = {open: [], lines: []};
  p.show();
  await p.ready();
  assert.match(p.card().textContent, /needs Node\.js/);
  Object.assign(p.frame, {inbox: {open: [""], lines: ["order-1 waits for your merge"]}, console: {...p.frame.console, attention: {kind: "decision", remaining: 1}}});
  p.show();
  assert.match(p.card().textContent, /order-1 waits for your merge/);
  assert.equal(p.labels(), "Merge order-1");
  p.move("Next");
  assert.match(p.card().textContent, /needs Node\.js/);
  p.show();
  assert.match(p.card().textContent, /needs Node\.js/, "a new frame does not take the owner back");
});

test("every counted row can be reached, by button and by key, with its own actions only", async () => {
  const p = queue();
  p.show();
  await p.ready();
  assert.match(p.card().textContent, /order-1 waits for your merge/);
  assert.match(p.card().textContent, /1 of 4/);
  assert.equal(p.labels(), "Merge order-1");
  p.move("Next");
  assert.match(p.card().textContent, /2 of 4/);
  assert.match(p.card().textContent, /order-2 waits for your merge/);
  assert.doesNotMatch(p.card().textContent, /order-1/);
  assert.equal(p.labels(), "Merge order-2");
  assert.equal(p.env.document.activeElement.getAttribute("aria-label"), "Next");
  p.card().focus();
  p.card().key("ArrowRight");
  assert.match(p.card().textContent, /3 of 4/);
  assert.match(p.card().textContent, /check the requirements/);
  assert.equal(p.labels(), "Inspect request");
  assert.equal(p.env.document.activeElement, p.card());
  // A frame with fresh tokens keeps the place.
  const card = p.card();
  p.frame.act.tokens = {"choice:card/open/ask-1": "newer"};
  p.show();
  assert.equal(p.card(), card);
  p.card().key("ArrowRight");
  assert.match(p.card().textContent, /order-4: its check did not run/);
  assert.equal(p.labels(), "");
  p.move("Next");
  assert.match(p.card().textContent, /1 of 4/);
  p.move("Previous");
  assert.match(p.card().textContent, /4 of 4/);
  assert.deepEqual(p.posts, [], "stepping sent something");
  // The first row was answered: the view returns to the card itself.
  p.frame.inbox.lines.shift();
  p.frame.inbox.open.shift();
  p.frame.console.attention.remaining = 2;
  p.show();
  assert.match(p.card().textContent, /order-2 waits for your merge/);
  assert.match(p.card().textContent, /1 of 3/);
});

test("the next step in Manual is counted once, beside its own row", async () => {
  const p = queue();
  const typed = "order-1 is accepted and is not merged yet · say “merge order-1” in chat";
  p.frame.console.attention.kind = "owner";
  p.frame.nowLine.fromYou = typed;
  p.frame.inbox = {lines: [typed, "order-2 waits for your merge", "order-3: its check did not run"]};
  p.show();
  await p.ready();
  assert.match(p.card().textContent, /order-1 is accepted and is not merged yet/);
  assert.match(p.card().textContent, /1 of 3/);
  assert.equal(p.labels(), "Merge order-1");
  p.move("Next");
  assert.match(p.card().textContent, /order-2 waits.*/);
  assert.equal(p.labels(), "Merge order-2");
  p.move("Next");
  assert.match(p.card().textContent, /order-3: its check did not run/);
  p.move("Next");
  assert.match(p.card().textContent, /1 of 3/);
});

test("the step after the last merge has its button", async () => {
  for (const [words, op, label] of [
    ["every task is merged: run the final check · type /marshal check", "manual/check", "Run the final check"],
    ["every task is merged: close the run to deliver it · type /marshal close", "manual/close", "Deliver the run"]]) {
    const p = queue();
    p.frame.console.attention = {kind: "owner", remaining: 1, runId: "R1"};
    p.frame.nowLine.fromYou = words;
    p.frame.inbox = {lines: [words]};
    p.frame.settingsActions.capabilities = [{op, target: {kind: "run", id: "R1"}, runId: "R1", revision: 3, token: "step"}];
    p.show();
    await p.ready();
    assert.equal(p.labels(), label);
    p.frame.settingsActions.capabilities = [];
    p.show();
    await p.ready();
    assert.equal(p.labels(), "");
  }
});

test("a row's action names its own task and request", async () => {
  const p = queue();
  p.env.post = body => reply(body.preview ? {confirmation: {nonce: "n"}} : {status: "done", text: "Opened."});
  p.show();
  await p.ready();
  p.move("Next");
  await p.ready();
  p.button("Merge order-2").click();
  await settle();
  assert.deepEqual([p.posts[0].op, p.posts[0].attemptId, p.posts[0].token, p.posts[0].preview], ["manual/merge", "attempt-order-2", "merge-order-2", true]);
  // The sign leads straight into a request that the Board can open.
  p.slot.all("button").find(b => /3 wait for you|4 wait for you/.test(b.textContent)).click();
  await settle();
  const {choice, value, token} = p.posts.at(-1);
  assert.deepEqual([choice, value, token], ["card/open", "ask-1", "open-token"]);
});

test("a count that cannot be stepped through still shows and opens the rest", async () => {
  for (const [lines, remaining] of [[["Review plan"], 3], [[], 1], [["a", "b"], 1], [["Review plan", "b", "b"], 2], [["Review plan", "b"], undefined]]) {
    const p = page();
    p.frame.inbox = {lines};
    p.frame.console.attention.remaining = remaining;
    p.show();
    await p.ready();
    assert.doesNotMatch(p.slot.textContent, /\d of \d/);
    assert.ok(!p.slot.all("button").some(b => b.getAttribute("aria-label") === "Next"));
    assert.ok(p.button("Approve"));
    const sign = p.slot.all("button").find(b => /wait for you$/.test(b.textContent));
    assert.equal(sign?.textContent, remaining && remaining + 1 + " wait for you");
    if (!sign) continue;
    sign.click();
    for (const line of lines) assert.ok(p.slot.textContent.includes(line));
    assert.ok(!p.button("Approve"));
    p.button("Back to the first card").click();
    assert.ok(p.button("Approve"));
  }
  // The card's own row is not counted twice.
  const p = page();
  p.show();
  await p.ready();
  p.slot.all("button").find(b => b.getAttribute("aria-label") === "Next").click();
  assert.match(p.slot.textContent, /order-2 waits/);
  assert.ok(!p.button("Approve"), "the plan's answer is offered on another row");
});

test("an inspected request can go back to the first card", async () => {
  const p = page();
  p.frame.inbox = {lines: ["Review plan"], inspecting: true};
  p.frame.act.tokens["choice:card/primary/"] = "back";
  p.env.post = () => reply({status: "done", text: "Back."});
  p.show();
  await p.ready();
  p.button("Back to the first card").click();
  await settle();
  assert.deepEqual([p.posts[0].choice, p.posts[0].token], ["card/primary", "back"]);
});

test("no guessed links, ambiguous evidence or implicit authority", async () => {
  for (const key of ["runId", "taskId", "attemptId", "resultId"]) {
    const p = linked();
    delete p.frame.console.attention[key];
    p.show();
    await p.ready();
    assert.match(p.slot.textContent, /Review T1/);
    assert.deepEqual(p.reads, []);
    assert.equal(p.slot.all("button").length, 0);
  }
  const good = evidence("Unrelated");
  for (const data of [{...good, run: "other"}, {...good, tasks: good.tasks.concat(good.tasks)},
    {...good, tasks: [{...good.tasks[0], task: "other"}]}, {...good, tasks: [{...good.tasks[0], result: "other"}]}]) {
    const p = linked("decision");
    p.env.read = () => reply(data);
    p.show();
    await p.ready();
    assert.ok(p.button("Approve"));
    assert.doesNotMatch(p.slot.textContent, /Unrelated|Open diff|Accept task/);
  }
  const p = linked("inbox");
  p.frame.settingsActions.capabilities[0].attemptId = "other";
  p.show();
  await p.ready();
  assert.ok(p.button("Open diff"));
  assert.ok(!p.button("Accept task"));
});

test("nothing to wait for is no card, and an accepted task offers its merge", async () => {
  const p = page();
  const caps = p.frame.settingsActions.capabilities;
  p.frame.decision = null;
  p.frame.console = {mode: "manual", run: "needs-you", attention: {kind: "owner", remaining: 0, runId: "R1", taskId: "order-1"}};
  p.frame.nowLine.fromYou = "order-1 is accepted and is not merged yet · say “merge order-1” in chat";
  p.show();
  await p.ready();
  // Without the action, the card does not ask for typing either.
  assert.match(p.slot.textContent, /order-1 is accepted and is not merged yet/);
  assert.doesNotMatch(p.slot.textContent, /in chat|say “/);
  assert.ok(!p.button("Merge order-1"));

  const merge = {op: "manual/merge", target: {kind: "run", id: "R1"}, runId: "R1", taskId: "order-1",
    attemptId: "own", revision: 3, token: "merge-token"};
  caps.push({...merge, taskId: "order-2", attemptId: "other"}, {...merge, runId: "R2", target: {kind: "run", id: "R2"}}, merge);
  p.env.post = body => reply(body.preview ? {confirmation: {nonce: "n"}} : {requestId: body.requestId, status: "applied", result: "Merged."});
  p.env.read = () => reply({}, 404);
  p.show();
  await p.ready();
  assert.equal(p.slot.all("button").filter(b => /^Merge/.test(b.textContent)).length, 1);
  p.button("Merge order-1").click();
  await settle();
  // The button says it all: one press is previewed and carried out.
  assert.equal(p.posts.length, 2);
  assert.equal(p.posts[0].preview, true, "merged without a preview");
  assert.deepEqual([p.posts[0].op, p.posts[0].runId, p.posts[0].attemptId, p.posts[0].token], ["manual/merge", "R1", "own", "merge-token"]);
  assert.ok(!p.button("Confirm"));
  assert.ok(!p.posts[1].preview && p.posts[1].confirmation);

  // For a moment after the merge the frame names the owner and says nothing.
  caps.length = 0;
  for (const kind of ["owner", "chat"]) {
    p.frame.console.attention.kind = kind;
    p.frame.nowLine.fromYou = "nothing";
    p.show();
    await p.ready();
    assert.ok(!p.card());
    assert.doesNotMatch(p.slot.textContent, /Waiting on you|nothing/i);
  }
  p.frame.nowLine.fromYou = "order-2 is ready to build";
  p.show();
  await p.ready();
  assert.match(p.card().textContent, /order-2 is ready to build/);
});

test("late details cannot follow a changed selection or a withdrawn and restored link", async () => {
  for (const field of ["runId", "taskId", "attemptId", "resultId", "kind", "revision", "card", "withdraw"]) {
    const p = linked("decision"), link = p.frame.console.attention;
    let respond;
    p.env.read = () => new Promise(resolve => { respond = resolve; });
    p.show();
    await p.ready();
    assert.deepEqual(p.reads, ["/api/details?run=run"]);
    const old = respond;
    if (field === "revision") p.frame.decision.revision = "new";
    else if (field === "card") p.frame.act.card = "new";
    else if (field === "withdraw") {
      delete p.frame.console.attention;
      p.show();
      p.frame.console.attention = link;
    } else link[field] = field === "kind" ? "owner" : "new";
    p.show();
    assert.equal(p.reads.length, 2, field);
    old(reply(evidence("Wrong attempt")));
    await p.ready();
    assert.doesNotMatch(p.slot.textContent, /Wrong attempt|Open diff|Accept task/, field);
  }
});

test("same task and result, new attempt discards open diff and late page", async () => {
  const p = linked();
  p.show();
  await p.ready();
  assert.ok(p.button("Accept task"));
  let finish;
  p.env.read = path => path.includes("/page?") ? new Promise(resolve => { finish = resolve; }) :
    reply(evidence("Replacement"));
  p.button("Open diff").click();
  assert.equal(p.reads[1], "/api/details/page?id=signed%2Fpage");
  p.frame.console.attention.attemptId = "two";
  p.show();
  assert.doesNotMatch(p.slot.textContent, /Checked work|Open diff|Accept task/);
  await p.ready();
  finish(reply({text: "Old diff"}));
  await p.ready();
  assert.match(p.slot.textContent, /Replacement/);
  assert.doesNotMatch(p.slot.textContent, /Old diff|Accept task/);
  delete p.frame.console.attention.resultId;
  p.show();
  assert.doesNotMatch(p.slot.textContent, /Replacement|Open diff/);
});

test("task confirmation uses the existing preview and receipt with refreshed authority", async () => {
  const p = linked();
  let receipt;
  p.env.post = body => {
    if (body.preview) return reply({status: "preview", confirmation: {digest: "checked"}});
    receipt = {requestId: body.requestId, status: "applied", result: "Accepted by owner"};
    return reply(receipt);
  };
  p.show();
  await p.ready();
  const accept = p.button("Accept task"), post = p.env.post;
  p.env.post = body => {
    if (body.preview) p.frame.settingsActions.capabilities[0].token = "renewed";
    return post(body);
  };
  p.env.read = () => reply(receipt);
  // One press is previewed and carried out, and the second is not another.
  accept.click();
  accept.click();
  await p.ready();
  assert.equal(p.posts[0].preview, true);
  assert.equal(p.posts[0].attemptId, "one");
  assert.equal(p.posts.length, 2);
  assert.equal(p.posts[1].token, "renewed");
  assert.deepEqual(p.posts[1].confirmation, {digest: "checked"});
  assert.equal(p.posts[1].requestId, p.posts[0].requestId);
  assert.equal(p.reads.at(-1), "/api/act/receipts/" + p.posts[0].requestId);
  assert.match(p.slot.textContent, /Accepted by owner/);
});

test("a stale confirmation cannot submit after authority loss or disconnect", async () => {
  for (const loss of ["capability", "offline", "session"]) {
    const p = linked();
    let preview;
    p.env.post = () => new Promise(resolve => { preview = resolve; });
    p.show();
    await p.ready();
    p.button("Accept task").click();
    await p.ready();
    if (loss === "session") p.env.loseSession();
    if (loss === "offline") p.env.disconnected("Offline");
    if (loss === "capability") {
      p.frame.settingsActions.capabilities = [];
      p.show();
    }
    preview(reply({status: "preview", confirmation: {digest: "checked"}}));
    await p.ready();
    assert.equal(p.posts.length, 1, loss);
  }
});

test("a changed result during the confirmation refresh stops submission", async () => {
  const p = linked();
  p.env.post = () => {
    p.frame.console.attention.resultId = "b".repeat(40);
    return reply({status: "preview", confirmation: {digest: "checked"}});
  };
  p.show();
  await p.ready();
  p.button("Accept task").click();
  await p.ready();
  assert.equal(p.posts.length, 1);
  assert.ok(!p.button("Confirm"));
  assert.ok(!p.button("Accept task"));
});

// ---- the delivery card.

const intake = {op: "run/goal.intake", target: {kind: "run", id: "RUN-1"}, runId: "RUN-1", attemptId: "goal", revision: 7, token: "intake"};
const merged = (task, extra) => ({task, title: "Title of " + task, state: "merged", result, diffId: "diff/" + task, ...extra});
function delivery(tasks, choices = [["from-you.decide", "allow", "Deliver"], ["from-you.decide", "deny", "Not now"]]) {
  const p = page();
  p.frame.currentRunId = "RUN-1";
  p.frame.decision = {kind: "delivery", title: "Deliver to main", summary: "What changed · 2 files changed", revision: "d1",
    choices: choices.map(([id, value, label]) => ({id, value, label}))};
  p.frame.act.tokens = Object.fromEntries(choices.map(([id, value]) => ["choice:" + id + "/" + value, id + value]));
  p.frame.inbox = {lines: ["Deliver to main"]};
  p.frame.console.attention.remaining = 0;
  p.frame.settingsActions.capabilities = [
    {...intake, op: "run/goal.amend.propose", attemptId: "amend", token: "amend"}, intake];
  p.env.read = path => path.includes("/page?") ? reply({text: "diff --git a/a.py b/a.py\n@@ -1 +1 @@\n-old\n+new " + path.split("%2F")[1] +
    "\ndiff --git a/b.py b/b.py\n@@ -0,0 +1 @@\n+second"}) : reply({run: "RUN-1", tasks});
  p.labels = () => [".ca-answers", ".ca-tools"].flatMap(k => p.slot.querySelector(k).children).map(b => b.textContent).filter(Boolean).join();
  return p;
}

test("the delivery card opens what it delivers, task by task and file by file", async () => {
  const p = delivery([merged("T1"), merged("T2"), merged("T3", {state: "cancelled"}), merged("T4", {diffId: ""}), merged("OLD-RUN/T1")]);
  p.show();
  await p.ready();
  assert.deepEqual(p.reads, ["/api/details?run=RUN-1"]);
  assert.equal(p.labels(), "Deliver,Not now,Ask for changes,Open diff");
  assert.equal(p.button("Deliver").className, "ca-primary");
  assert.equal(p.button("Open diff").className, "ca-look");
  p.card().focus();
  p.button("Open diff").click();
  await settle();
  assert.equal(p.reads.at(-1), "/api/details/page?id=diff%2FT1");
  assert.match(p.slot.textContent, /Each task's own changes, as handed in/);
  const code = () => p.slot.querySelector(".cd-code");
  assert.equal(code().querySelector(".cd-add").textContent, "new T1\n");
  assert.equal(code().querySelector(".cd-del").textContent, "old\n");
  assert.equal(p.env.document.activeElement, p.button("a.py+1−1"));
  p.button("b.py+1").click();
  assert.equal(code().querySelector(".cd-add").textContent, "second\n");
  const pick = () => p.slot.querySelector(".cd-from").children;
  assert.equal(pick().map(o => o.textContent).join("|"), "T1 · Title of T1|T2 · Title of T2");
  pick()[1].focus();
  pick()[1].click();
  await settle();
  assert.equal(code().querySelector(".cd-add").textContent, "new T2\n");
  assert.equal(pick().map(o => o.getAttribute("aria-pressed")).join(), "false,true");
  assert.equal(p.env.document.activeElement, pick()[1]);
  // Delivery can still be answered beside the open diff.
  p.env.post = () => reply({status: "started", text: "Delivering."});
  p.button("Deliver").click();
  await settle();
  assert.deepEqual([p.posts[0].choice, p.posts[0].value, p.posts[0].cardRevision], ["from-you.decide", "allow", "d1"]);
});

test("a press on an answer counts only where its button stood still, and once", async () => {
  const p = delivery([merged("T1")]);
  p.env.post = () => reply({status: "started", text: "Delivering."});
  p.show();
  await p.ready();
  const press = (label, detail) => {
    const b = p.button(label);
    b.dispatchEvent({type: "pointerdown", timeStamp: p.env.now});
    b.onclick({detail});
  };
  press("Open diff", 1);
  await settle();
  // The answers stand where they stood, so the end of a double-click on the
  // diff's button reaches none of them.
  assert.equal(p.labels(), "Deliver,Not now,Ask for changes,Close diff");
  press("Close diff", 2);
  assert.ok(p.button("Close diff"));
  press("Deliver", 2);
  // A line above the card moves it. Its answers wait until they stand still.
  p.frame.console.status = {coreCopyNotice: "A file was changed"};
  p.show();
  press("Deliver", 1);
  p.env.now += 499;
  press("Deliver", 1);
  assert.deepEqual(p.posts, []);
  p.env.now += 2;
  press("Deliver", 1);
  press("Deliver", 1);
  await settle();
  assert.equal(p.posts.length, 1);
  assert.equal(p.posts[0].value, "allow");
});

test("a set-aside delivery shows the same, and evidence of another run is not used", async () => {
  const p = delivery([merged("T1")], [["delivery.show", "", "Show delivery actions"]]);
  p.show();
  await p.ready();
  assert.equal(p.labels(), "Show delivery actions,Ask for changes,Open diff");
  p.button("Open diff").click();
  await settle();
  assert.match(p.slot.textContent, /The task's changes, as handed in/);
  assert.equal(p.slot.querySelector(".cd-from").children.length, 0);
  for (const change of [
    q => { q.env.read = () => reply({run: "RUN-2", tasks: [merged("T1")]}); },
    q => { q.env.read = () => reply({}, 404); },
    q => { delete q.frame.currentRunId; },
    q => { q.frame.settingsActions.capabilities = [{...intake, runId: "RUN-2", target: {kind: "run", id: "RUN-2"}}]; q.env.read = () => reply({}, 404); }
  ]) {
    const q = delivery([merged("T1")]);
    change(q);
    q.show();
    await q.ready();
    assert.ok(q.button("Deliver"));
    assert.ok(!q.button("Open diff"));
    if (!q.frame.currentRunId || q.frame.settingsActions.capabilities.length === 1) assert.ok(!q.button("Ask for changes"));
  }
});

test("a delivery that is set aside can be taken back in the same place for a moment", async () => {
  for (const back of [true, false]) {
    const answers = [["from-you.decide", "allow", "Deliver"], ["from-you.decide", "defer", "Not now"]];
    const p = delivery([merged("T1")], answers);
    const set = (revision, choices) => {
      Object.assign(p.frame.decision, {revision, choices: choices.map(([id, value, label]) => ({id, value, label}))});
      p.frame.act.tokens = Object.fromEntries(choices.map(([id, value]) => ["choice:" + id + "/" + value, id + value + revision]));
    };
    p.show();
    await p.ready();
    const card = p.card(), later = p.button("Not now");
    p.env.post = body => {
      if (body.choice === "delivery.show") set("d1", answers);
      else set("d1:deferred", [["delivery.show", "", "Show delivery actions"]]);
      return reply({status: "done", text: "Set aside."});
    };
    later.click();
    await settle();
    assert.equal(p.card(), card);
    assert.equal(later.textContent, "Undo");
    assert.equal(p.button("Deliver").getAttribute("aria-disabled"), "true");
    if (back) {
      later.click();
      await settle();
      assert.equal(p.posts.at(-1).choice, "delivery.show");
      assert.ok(p.button("Not now") && !p.button("Undo"));
      assert.equal(p.button("Deliver").getAttribute("aria-disabled"), undefined);
    } else {
      p.env.now += 7000;
      p.show();
      assert.ok(p.button("Show delivery actions") && !p.button("Undo"));
      assert.equal(p.posts.length, 1);
    }
  }
});

test("asking for changes sends the reason to the Marshal and delivers nothing", async () => {
  const p = delivery([merged("T1")]);
  p.show();
  await p.ready();
  p.button("Ask for changes").click();
  const note = p.slot.all("textarea")[0];
  assert.equal(p.env.document.activeElement, note);
  note.value = "   ";
  p.button("Send").click();
  await settle();
  assert.deepEqual(p.posts, [], "an empty reason was sent");
  note.value = "Add a --version option ";
  note.oninput();
  let receipt;
  p.env.post = body => {
    if (body.preview) return reply({status: "preview", confirmation: {nonce: "n"}});
    receipt = {requestId: body.requestId, status: "applied", result: "Sent to the Marshal."};
    return reply(receipt);
  };
  p.env.read = () => reply(receipt);
  p.button("Send").click();
  await settle();
  await p.ready();
  assert.equal(p.posts.length, 2);
  for (const body of p.posts) {
    assert.deepEqual([body.op, body.runId, body.attemptId, body.revision, body.token], ["run/goal.intake", "RUN-1", "goal", 7, "intake"]);
    assert.deepEqual({...body.payload}, {text: "Do not deliver this result yet. It needs changes first: Add a --version option"});
  }
  assert.match(p.slot.textContent, /Sent to the Marshal\. Nothing is delivered until you choose Deliver\./);
  // The card is still the owner's to answer.
  p.env.post = () => reply({status: "started"});
  p.button("Deliver").click();
  await settle();
  assert.equal(p.posts.at(-1).choice, "from-you.decide");
});

test("asking for changes in Manual goes to the open chat, and is absent without one", async () => {
  const p = delivery([merged("T1")]);
  p.frame.console.mode = "manual";
  p.frame.settingsActions.capabilities = [];
  p.show();
  await p.ready();
  assert.doesNotMatch(p.labels(), /Ask for changes/);
  p.frame.settingsActions.capabilities = [{...intake, op: "run/chat.send", token: "chat"}];
  p.show();
  await p.ready();
  p.env.post = () => reply({status: "preview", confirmation: {nonce: "n"}});
  p.button("Ask for changes").click();
  const note = p.slot.all("textarea")[0];
  note.value = "Shorter";
  note.oninput();
  p.button("Send").click();
  await settle();
  assert.equal(p.posts[0].op, "run/chat.send");
  assert.equal(p.posts[0].payload.text, "Do not deliver this result yet. It needs changes first: Shorter");
});

test("a card that leaves takes its open question with it", async () => {
  const p = linked();
  p.env.Element.prototype.cloneNode = function () {
    const copy = new p.env.Element(this.tag);
    copy.append(...this.children.map(c => c.cloneNode()));
    copy.text = this.text;
    return copy;
  };
  let preview;
  p.env.post = () => new Promise(resolve => { preview = resolve; });
  p.show();
  await p.ready();
  p.button("Accept task").click();
  await p.ready();
  p.card().offsetHeight = 100;
  p.frame.console.attention = {kind: "owner", remaining: 0};
  p.frame.nowLine.fromYou = "Something else";
  p.show();
  const gone = p.slot.querySelector(".ca-ghost");
  assert.ok(gone, "the old card did not leave");
  assert.equal(p.slot.querySelectorAll(".ca-card").length, 1);
  assert.match(p.card().textContent, /Something else/);
  preview(reply({status: "preview", confirmation: {digest: "checked"}}));
  await p.ready();
  gone.all("button").forEach(b => b.click());
  await p.ready();
  assert.equal(p.posts.length, 1);
});

// ---- browser notices.
function notifying(permission = "granted", stored = "on") {
  const p = page(), {env} = p, storage = new Map(stored ? [["marshal-board-notify", stored]] : []);
  const notes = [], asked = [];
  Object.defineProperty(env.Element.prototype, "lastElementChild", {get() { return this.children.at(-1); }});
  env.localStorage = {getItem: k => storage.get(k) ?? null, setItem: (k, v) => storage.set(k, v), removeItem: k => storage.delete(k)};
  env.window.focus = () => { p.focused = true; };
  env.Notification = class {
    static permission = permission;
    static requestPermission() {
      asked.push(true);
      return new Promise(resolve => { p.answer = value => { env.Notification.permission = value; resolve(value); }; });
    }
    constructor(title, options) { notes.push(Object.assign(this, {title}, options)); }
    close() { this.closed = true; }
  };
  const menu = env.elements.get("console-menu"), back = new env.Element("a");
  menu.append(back);
  delete p.frame.console.attention;
  const ask = (title, revision) => {
    p.frame.console.attention = {kind: "decision", remaining: 0};
    Object.assign(p.frame.decision, {title, revision});
  };
  return Object.assign(p, {storage, notes, asked, menu, back, ask,
    hide(value) { env.document.hidden = value; },
    toggle: () => menu.querySelector(".ca-notify")});
}

test("the switch is there before any card, asks only on a click and never again after a refusal", async () => {
  const p = notifying("default", "");
  p.show();
  await p.ready();
  const toggle = p.toggle();
  assert.equal(toggle.tagName, "BUTTON");
  assert.equal(toggle.nextSibling, p.back);
  assert.equal(toggle.getAttribute("role"), "switch");
  assert.equal(toggle.getAttribute("aria-checked"), "false");
  p.hide(true);
  p.ask("Plan", "1");
  p.show();
  p.go("#console");
  assert.equal(p.menu.all("button").filter(b => /ca-notify/.test(b.className)).length, 1);
  assert.deepEqual([p.asked.length, p.notes.length], [0, 0]);
  toggle.click();
  toggle.click();
  assert.equal(p.asked.length, 1);
  p.answer("denied");
  await settle();
  assert.equal(toggle.getAttribute("aria-disabled"), "true");
  assert.match(toggle.textContent, /blocked by the browser/);
  toggle.click();
  p.ask("Plan", "2");
  p.show();
  assert.deepEqual([p.asked.length, p.notes.length, p.storage.size], [1, 0, 0]);

  // Allowed again in the browser's own settings, then on and off.
  p.env.Notification.permission = "granted";
  toggle.click();
  assert.equal(toggle.getAttribute("aria-checked"), "true");
  assert.equal(toggle.getAttribute("aria-disabled"), undefined);
  assert.equal(p.storage.get("marshal-board-notify"), "on");
  toggle.click();
  assert.equal(toggle.getAttribute("aria-checked"), "false");
  p.ask("Plan", "3");
  p.show();
  assert.deepEqual([p.asked.length, p.notes.length, p.storage.size], [1, 0, 0]);

  // A closed question is no answer and stores nothing. No support, no switch.
  const closed = notifying("default", "");
  closed.show();
  await closed.ready();
  closed.toggle().click();
  closed.answer("default");
  await settle();
  assert.equal(closed.toggle().getAttribute("aria-checked"), "false");
  assert.equal(closed.storage.size, 0);
  const none = page();
  none.show();
  await none.ready();
  assert.ok(none.card());
  assert.ok(!none.env.elements.get("console-menu").querySelector(".ca-notify"));
});

test("a new card in a hidden tab gives one notice, and a click opens the card", async () => {
  const p = notifying();
  p.hide(true);
  p.show();
  await p.ready();
  p.ask("Review plan", "1");
  p.show();
  assert.equal(p.notes.length, 1);
  const [first] = p.notes;
  assert.equal(first.title, "sample: Marshal waits for your answer");
  assert.equal(first.body, "Review plan");
  assert.equal(first.silent, true);
  assert.match(first.tag, /^marshal-[a-z0-9]+$/);

  // Fresh tokens, reworded facts, a new chat or a reconnect: the same card.
  p.frame.act.tokens[choice] = "second";
  p.frame.decision.summary = "Changed words";
  p.show();
  p.frame.decision.title = "Review plan · 2 of 5";
  p.show();
  p.env.disconnected("Offline");
  p.show();
  p.frame.settingsActions.capabilities.push({op: "run/chat.send", target: {kind: "run", id: "c"}, runId: "c", attemptId: "a", token: "t"});
  p.show();
  p.frame.settingsActions.capabilities[0].attemptId = "b";
  p.show();
  assert.equal(p.notes.length, 1);

  // The conversation can be covered by another view.
  const views = p.env.elements.get("console-views"), chat = new p.env.Element("button");
  chat.textContent = "Chat";
  chat.onclick = () => { p.slot.hidden = false; };
  views.append(chat);
  p.slot.hidden = true;
  p.hide(false);
  first.onclick();
  assert.ok(p.focused && first.closed && !p.slot.hidden);
  assert.equal(p.env.document.activeElement, p.card());

  // Seen on the screen first, then hidden: not new.
  p.ask("Seen", "2");
  p.show();
  p.hide(true);
  p.show();
  assert.equal(p.notes.length, 1);
  p.ask("Next", "3");
  p.show();
  assert.equal(p.notes.length, 2);
  // Answered elsewhere: the notice goes, and the same card later is new again.
  delete p.frame.console.attention;
  p.show();
  assert.ok(p.notes[1].closed);
  p.ask("Next", "3");
  p.show();
  assert.equal(p.notes.length, 3);
  p.frame.decision.answerPending = true;
  p.show();
  assert.equal(p.notes.length, 3, "an answered decision is not a card");
});

test("a notice carries one line and the title, never a link or the card's contents", async () => {
  const p = notifying();
  p.hide(true);
  p.frame.top.project = "two\nlines";
  p.frame.decision.summary = "file contents";
  p.ask("Open http://127.0.0.1:1/#key", "1");
  p.show();
  await p.ready();
  p.frame.top.project = "";
  p.ask("x".repeat(500), "2");
  p.show();
  assert.deepEqual(p.notes.map(n => [n.title, n.body.length]),
    [["two lines: Marshal waits for your answer", 0], ["Marshal waits for your answer", 120]]);
  assert.doesNotMatch(JSON.stringify(p.notes), /http|key|contents|first/);
  // A browser without page notices, or without storage, keeps the card.
  p.env.Notification = class { static permission = "granted"; constructor() { throw new TypeError("Illegal constructor"); } };
  p.ask("Third", "3");
  p.show();
  assert.match(p.card().textContent, /Third/);
  p.env.localStorage = {getItem() { throw new Error("denied"); }};
  p.ask("Fourth", "4");
  p.show();
  assert.match(p.card().textContent, /Fourth/);
});

test("a pause is told once, whatever its words do", async () => {
  const p = notifying();
  p.hide(true);
  p.frame.decision = null;
  p.frame.paused = {kind: "limit", binding: "run/1", title: "Paused", revision: "1", actions: []};
  p.frame.console.attention = {kind: "pause", remaining: 0};
  p.show();
  await p.ready();
  Object.assign(p.frame.paused, {title: "Paused · 4 min", revision: "2", cause: "later"});
  p.show();
  assert.equal(p.notes.length, 1);
  p.frame.paused.binding = "run/2";
  p.show();
  assert.equal(p.notes.length, 2);
});

test("a module that failed to load before any card still says so when a card comes", async () => {
  const p = page();
  let loads = 0;
  p.env.load = async () => { loads++; throw new Error("offline"); };
  const {attention} = p.frame.console;
  delete p.frame.console.attention;
  p.show();
  await p.ready();
  assert.equal(p.slot.textContent, "");
  p.frame.console.attention = attention;
  p.show();
  p.show();
  assert.match(p.slot.textContent, /Could not load this card/);
  delete p.frame.console.attention;
  p.show();
  assert.equal(p.slot.textContent, "");
  assert.equal(loads, 1);
});

test("returning to the page shows progress and lets the owner retry the stream", async () => {
  const p = notifying(), {env, frame} = p, get = id => env.elements.get(id);
  get("console-inbox").append(new env.Element("span"));
  get("console-return").append(new env.Element("span"), new env.Element("button"));
  const news = new env.Element("span");
  news.append(new env.Element("strong"));
  get("console-news").append(news, new env.Element("button"));
  env.loadReturn = async () => {
    const source = read("page/console-engines.js") + "\n" + read("page/console-diff.js") + "\n" + read("page/console-attention.js") + "\n" + read("page/console-return.js");
    return vm.runInContext("(() => {" + source.replace(/^import .*$/gm, "").replace(/^export /gm, "") +
      "\nreturn {update};})()", env);
  };
  frame.top.version = "1.2.3";
  frame.top.releaseNote = "One press saves.";
  frame.now = "2026-01-01T12:00:00Z";
  frame.plan = {done: 0};
  p.show();
  await p.ready();
  assert.equal(get("console-news").hidden, false);
  get("console-news").querySelector("button").click();
  p.hide(true);
  p.events.dispatchEvent(new Event("visibilitychange"));
  frame.plan.done++;
  frame.console.attention = {kind: "decision", remaining: 1};
  frame.tasks = [{id: "second", state: "waiting", note: "check failed · your call"}];
  frame.activity = [{kind: "merge", text: "first merged", at: frame.now}];
  p.show();
  await p.ready();
  // The question is announced once.
  assert.equal(p.notes.length, 3);
  const question = p.notes.find(n => /waits for your answer/.test(n.title));
  p.show();
  assert.equal(p.notes.length, 3);
  question.onclick();
  assert.equal(env.location.hash, "#console");
  p.hide(false);
  p.events.dispatchEvent(new Event("visibilitychange"));
  assert.match(get("console-return").textContent, /1 task finished.*1 task failed.*2 decisions wait/);

  let streams = 0;
  env.fetch = path => {
    assert.equal(path, "/api/events");
    streams++;
    return new Promise(() => {});
  };
  env.setTimeout = () => 1;
  env.dropStream(new Error("offline"));
  await p.ready();
  assert.equal(get("console-retry-now").hidden, false);
  get("console-retry-now").click();
  assert.equal(streams, 1);
  assert.equal(get("console-retry-now").hidden, true);
});

test("a finished run opens its retained diff and spends only the seen choice", async () => {
  const p = delivery([merged("T1")], [["finished.seen", "", "Mark as seen"]]);
  Object.assign(p.frame.decision, {kind: "finished", title: "Run finished"});
  p.frame.console.run = "done-unchecked";
  p.env.post = () => {
    delete p.frame.console.attention;
    delete p.frame.decision;
    return reply({status: "done"});
  };
  p.show();
  await p.ready();
  p.button("Open diff").click();
  await settle();
  assert.equal(p.reads.at(-1), "/api/details/page?id=diff%2FT1");
  assert.equal(p.card().querySelector(".cd-add").textContent, "new T1\n");
  assert.deepEqual(p.posts, []);
  p.button("Mark as seen").click();
  await p.ready();
  assert.equal(p.posts.length, 1);
  assert.equal(p.posts[0].choice, "finished.seen");
  assert.ok(!p.card());
});

test("an unsuccessful review offers only the actions for this hand-in", async () => {
  const p = page();
  p.frame.decision = null;
  p.frame.console = {mode: "manual", run: "needs-you", attention: {kind: "owner", runId: "R1", taskId: "docs", resultId: "result", attemptId: "attempt"}};
  p.frame.nowLine.fromYou = "Not reviewed: the reviewer stopped · docs";
  const review = {op: "manual/review", target: {kind: "run", id: "R1"}, runId: "R1", taskId: "docs",
    attemptId: "attempt", revision: 3, token: "review-token"};
  p.frame.settingsActions.capabilities = [review, {...review, op: "manual/merge", token: "merge-token"},
    {...review, op: "task/return", target: {kind: "task", id: "docs"}, token: "return-token"}];
  p.show();
  await p.ready();
  for (const label of ["Review again", "Merge without a review", "Return"]) assert.ok(p.button(label), p.slot.textContent);
  review.attemptId = "old";
  p.show();
  await p.ready();
  assert.ok(!p.button("Review again"));
});
