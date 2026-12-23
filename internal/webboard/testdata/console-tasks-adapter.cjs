// Console Tasks and Reviews adapter against a running Board server. The
// frame and the details come from the server's own endpoints; the task and
// review-wait actions are drawn by the page's own renderers from app.js.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

const cfg = JSON.parse(process.argv[2]);
const dataURL = text => "data:text/javascript;base64," + Buffer.from(text).toString("base64");
const component = fs.readFileSync("page/console-tasks.js", "utf8");
const adapterSource = fs.readFileSync("page/console-tasks-adapter.js", "utf8");
assert.ok(adapterSource.includes('from "./console-tasks.js"'));
const adapter = import(dataURL(adapterSource.replace('"./console-tasks.js"', JSON.stringify(dataURL(component)))));

class Element {
  constructor(tag, doc) {
    Object.assign(this, {tag, ownerDocument: doc, children: [], attrs: {}, text: "", hidden: false, value: "", parentNode: null});
  }
  get tagName() { return this.tag.toUpperCase(); }
  setSelectionRange(start, end) { this.selectionStart = start; this.selectionEnd = end; }
  get firstChild() { return this.children[0]; }
  get parentElement() { return this.parentNode; }
  get isConnected() { return this === this.ownerDocument.body || !!this.parentNode?.isConnected; }
  get lastChild() { return this.children.at(-1); }
  get nextSibling() { return this.parentNode?.children[this.parentNode.children.indexOf(this) + 1]; }
  setAttribute(name, value) { this.attrs[name] = String(value); }
  getAttribute(name) { return this.attrs[name] ?? null; }
  addEventListener() { throw new Error("no listeners expected on " + this.tag); }
  contains(child) { return child === this || this.children.some(c => c.contains(child)); }
  closest() { return null; }
  focus() { this.ownerDocument.activeElement = this; }
  remove() { this.parentNode?.removeChild(this); }
  removeChild(child) {
    if (child.contains(this.ownerDocument.activeElement)) this.ownerDocument.activeElement = this.ownerDocument.body;
    this.children.splice(this.children.indexOf(child), 1);
    child.parentNode = null;
    return child;
  }
  insertBefore(child, before) {
    child.remove();
    child.parentNode = this;
    this.children.splice(before ? this.children.indexOf(before) : this.children.length, 0, child);
    return child;
  }
  appendChild(child) { return this.insertBefore(child, null); }
  after(child) { this.parentNode.insertBefore(child, this.nextSibling || null); }
  replaceChildren() { for (const c of [...this.children]) c.remove(); }
  set textContent(s) { this.replaceChildren(); this.text = String(s); }
  get textContent() { return this.text + this.children.map(c => c.textContent).join(""); }
  all(cls) { return [this, ...this.children.flatMap(c => c.all(cls))].filter(c => (c.className || "").split(" ").includes(cls)); }
  one(cls) { return this.all(cls)[0]; }
  tags(tag) { return [this, ...this.children.flatMap(c => c.tags(tag))].filter(c => c.tag === tag); }
  visible() { return this.hidden ? "" : [this.text, ...this.children.map(c => c.visible())].join(" "); }
}

function page() {
  const doc = {getElementById: () => null, createElement: tag => new Element(tag, doc)};
  doc.body = new Element("body", doc);
  doc.activeElement = doc.body;
  const previews = [], reads = [], said = [];
  // The page's own functions, as app.js defines them.
  const context = vm.createContext({
    document: doc, $: id => doc.getElementById(id), crypto: require("node:crypto").webcrypto, Uint8Array, frame: null,
    auth: () => ({Authorization: "Bearer " + cfg.token}),
    // A browser names the page's own origin on every POST.
    boardFetch: (path, options) => fetch(cfg.board + path, {...options, headers: {...options.headers, Origin: cfg.board}}),
    feedback: (kind, text) => { if (text) said.push(text); },
    route: {name: "console"}, commandPreview: null, refresh: () => Promise.resolve(),
    sessionStorage: {getItem: () => null}, settingSubmitted: "submitted", SETTING_META: {}
  });
  const script = fs.readFileSync("page/app.js", "utf8");
  for (const [start, end] of [
    ["  function el(", "  function clear("],
    ["  function reviewMergeCapability(", "  function modelChoiceNotice("],
    ["  function workCapabilities(", "  var composerOps"],
    ["  function settingCapability(", "  // memDraft"],
    ["  function settingPost(", "  function settingReceipt("],
    ["  function commandQuestion(", "  function scheduleSettingReceipt("],
    ["  function evGet(", "  function evStatus("]
  ]) {
    const from = script.indexOf(start), to = script.indexOf(end, from);
    assert.ok(from >= 0 && to > from, start);
    vm.runInContext(script.slice(from, to), context);
  }
  // Every request goes on to the page's own confirmation and is noted here.
  const confirm = context.previewSetting;
  context.previewSetting = (body, trigger) => {
    const opened = confirm(body, trigger);
    previews.push({body, trigger, opened});
    return opened;
  };
  // Reads pass through here so the test can count, hold or drop them.
  let hold = null, drop = 0;
  const controller = {
    evGet: path => {
      reads.push(path);
      if (drop > 0) { drop--; return Promise.reject(new Error("The Board is not answering.")); }
      const answer = () => context.evGet(path);
      return hold ? hold.then(answer) : answer();
    },
    renderWorkControls: context.renderWorkControls,
    renderReviewWaitActions: context.renderReviewWaitActions
  };
  const slot = doc.body.appendChild(doc.createElement("div"));
  return {doc, slot, context, controller, previews, reads, said,
    holdReads(p) { hold = p; }, dropReads(n) { drop = n; }};
}

async function get(base, token, path) {
  const r = await fetch(base + path, {headers: {Authorization: "Bearer " + token}, cache: "no-store"});
  assert.equal(r.status, 200, path);
  return r.json();
}
const boardFrame = () => get(cfg.board, cfg.token, "/api/board");
async function step(name) {
  const r = await fetch(cfg.control + "/?step=" + name);
  assert.equal(r.status, 200, name);
}
const settle = () => new Promise(resolve => setTimeout(resolve, 20));

function toggleFor(slot, id) {
  return slot.all("ct-toggle").find(b => b.one("ct-name").textContent.startsWith(id + " "));
}
function laneOf(slot, id) {
  const lane = slot.all("ct-lane").find(l => l.contains(toggleFor(slot, id)));
  return lane && lane.attrs["aria-label"];
}

(async () => {
  const {mountConsoleTasks, trustedRunId} = await adapter;

  // --- Tasks: the real frame, the real details, the page's own actions.
  {
    const p = page();
    const opener = p.doc.body.appendChild(p.doc.createElement("button"));
    opener.focus();
    const pane = mountConsoleTasks(p.slot, "tasks", p.controller);
    let frame = await boardFrame();
    // The session-bound Stop is not a run; the task actions name the run.
    assert.equal(trustedRunId(frame), "run-1");
    p.context.frame = frame;
    await pane.update(frame);
    assert.deepEqual(p.reads, ["/api/details?run=run-1"]);
    assert.equal(laneOf(p.slot, "T1"), "Waiting");
    assert.equal(laneOf(p.slot, "T2"), "Done");
    toggleFor(p.slot, "T1").onclick();
    const open = p.slot.one("ct-open");
    // The worker's exact sentence, the review findings and the check line stay apart.
    assert.equal(open.one("ct-last").textContent, "I cannot proceed because the required fixture is missing.");
    assert.equal(open.one("ct-findings").textContent, "Handle empty input.");
    assert.equal(open.one("ct-checks").textContent, "go test ./... — failed");
    // The page's own renderer draws Return for rework, bound to this task.
    const reason = open.one("ct-actions").tags("input")[0];
    assert.equal(reason.attrs["aria-label"], "Action reason");
    reason.value = "half-typed reason";
    const button = open.one("ct-actions").tags("button")[0];
    assert.equal(button.textContent, "Return for rework");
    button.onclick();
    assert.equal(p.previews.length, 1);
    const body = p.previews[0].body;
    assert.deepEqual([body.op, body.target.id, body.runId, body.attemptId, body.projectId, body.payload.reason],
      ["task/return", "T1", "run-1", "a1-T1", "project", "half-typed reason"]);

    // The same frame again (a background refresh): no new read, the row stays
    // open and the typed reason stays in its field.
    for (let i = 0; i < 3; i++) {
      frame = await boardFrame();
      p.context.frame = frame;
      await pane.update(frame);
    }
    assert.equal(p.reads.length, 1, "no read without a change");
    assert.equal(p.slot.one("ct-open"), open);
    assert.equal(open.one("ct-actions").tags("input")[0], reason);
    assert.equal(reason.value, "half-typed reason");

    // The run's revision moves while the attempt stays (another task went on):
    // the actions are redrawn for the new revision, and the text, the focus and
    // the caret stay with the owner.
    reason.focus();
    reason.setSelectionRange(4, 9);
    await step("revision");
    frame = await boardFrame();
    p.context.frame = frame;
    await pane.update(frame);
    const redrawn = open.one("ct-actions").tags("input")[0];
    assert.notEqual(redrawn, reason);
    assert.equal(redrawn.value, "half-typed reason");
    assert.equal(p.doc.activeElement, redrawn);
    assert.deepEqual([redrawn.selectionStart, redrawn.selectionEnd], [4, 9]);
    open.one("ct-actions").tags("button")[0].onclick();
    const {body: fresh, opened} = p.previews.pop();
    assert.deepEqual([fresh.revision, fresh.attemptId], [body.revision + 1, "a1-T1"]);

    // The page's own confirmation opens in the row over a request the server
    // accepted. That spends the action's token; the frame with the new one
    // leaves the confirmation, its focus and the typed reason alone.
    await opened;
    const {panel} = p.context.commandPreview;
    assert.equal(panel.parentNode, redrawn.parentNode);
    assert.match(panel.textContent, /^Return task T1 for rework.*half-typed reason/);
    const confirm = p.doc.activeElement, token = frame.settingsActions.capabilities[0].token;
    assert.equal(confirm.textContent, "Confirm");
    frame = await boardFrame();
    assert.notEqual(frame.settingsActions.capabilities[0].token, token);
    p.context.frame = frame;
    await pane.update(frame);
    assert.equal(p.doc.activeElement, confirm);
    assert.equal(open.one("ct-actions").tags("input")[0], redrawn);
    panel.lastChild.onclick(); // Cancel

    // The attempt changes before the page hears of it: the server refuses the
    // action, and the refusal leaves the open row and the typed reason alone.
    const seen = p.reads.length;
    await step("attempt2");
    open.one("ct-actions").tags("button")[0].onclick();
    await p.previews.pop().opened;
    assert.equal(p.context.commandPreview, null);
    assert.match(p.said.at(-1), /settings or session changed/);
    assert.equal(p.slot.one("ct-open"), open);
    assert.equal(redrawn.value, "half-typed reason");

    // A new attempt: one read, the new verdict, actions bound to the new attempt.
    frame = await boardFrame();
    p.context.frame = frame;
    await pane.update(frame);
    assert.equal(p.reads.length, seen + 1);
    assert.equal(laneOf(p.slot, "T1"), "Review");
    const reopened = toggleFor(p.slot, "T1").parentNode;
    assert.equal(reopened.className, "ct-row ct-open", "the open row follows its task across lanes");
    assert.match(reopened.one("ct-verdict").textContent, /Accepted/);
    assert.equal(reopened.one("ct-findings"), undefined);
    // Checked and skipped stay what the source says: a skipped check is not a pass.
    assert.deepEqual(reopened.one("ct-checks").children.map(c => c.textContent), ["go test ./... — passed", "go vet ./... — not run"]);
    assert.equal(reopened.one("ct-actions").tags("input")[0].value, "", "a reason for the old attempt is not carried over");
    reopened.one("ct-actions").tags("button")[0].onclick();
    assert.equal(p.previews[1].body.attemptId, "a2-T1");

    // Leaving the view returns focus to its opener and leaves nothing behind.
    toggleFor(p.slot, "T1").focus();
    const settled = p.reads.length;
    pane.dispose();
    assert.equal(p.doc.activeElement, opener);
    assert.equal(p.slot.children.length, 0);
    pane.update(frame);
    assert.equal(p.slot.children.length, 0);
    assert.equal(p.reads.length, settled);
  }

  // --- Reviews: stale replies, a run that moved on, a dropped connection.
  {
    const p = page();
    const pane = mountConsoleTasks(p.slot, "reviews", p.controller);
    let frame = await boardFrame();
    p.context.frame = frame;
    await pane.update(frame);
    assert.deepEqual(p.slot.all("ct-name").map(n => n.textContent), ["T1 Parse input", "T2 Format output"]);
    assert.deepEqual(p.slot.all("ct-result").map(n => n.textContent), ["Accepted", "Accepted"]);

    // A slow read for an older frame must not overwrite a newer one.
    let release;
    p.holdReads(new Promise(resolve => { release = resolve; }));
    const older = {...frame, tasks: frame.tasks.map(t => ({...t, note: "older"}))};
    const slow = pane.update(older);
    await settle();
    p.holdReads(null);
    await pane.update(frame);
    release();
    await slow;
    await settle();
    assert.deepEqual(p.slot.all("ct-result").map(n => n.textContent), ["Accepted", "Accepted"]);

    // The details source moved to the next run before the frame did: the
    // server refuses the old run and nothing is guessed.
    await step("details-ahead");
    const reads = p.reads.length;
    frame = {...frame, tasks: frame.tasks.map(t => ({...t, note: "changed"}))};
    await pane.update(frame);
    assert.equal(p.reads.length, reads + 1);
    assert.equal(p.slot.one("ct-status").textContent, "Review details are unavailable.");
    assert.equal(p.slot.one("ct-reviews").hidden, true);

    // The new run arrives: its own tasks only, nothing carried from the old run.
    await step("run2");
    frame = await boardFrame();
    p.context.frame = frame;
    assert.equal(trustedRunId(frame), "run-2");
    await pane.update(frame);
    assert.equal(p.reads.at(-1), "/api/details?run=run-2");
    assert.equal(p.slot.one("ct-status").textContent, "No reviews recorded.");
    assert.doesNotMatch(p.slot.visible(), /Parse input|Format output/);

    // A dropped connection: unavailable, then one fresh read with the next frame.
    frame = {...frame, tasks: frame.tasks.map(t => ({...t, note: "after reconnect"}))};
    p.dropReads(1);
    await pane.update(frame);
    assert.equal(p.slot.one("ct-status").textContent, "Review details are unavailable.");
    const before = p.reads.length;
    await pane.update(frame);
    assert.equal(p.reads.length, before + 1);
    assert.equal(p.slot.one("ct-status").textContent, "No reviews recorded.");
    await pane.update(frame);
    assert.equal(p.reads.length, before + 1, "a success is not read again");

    // Two quick failures: later frames wait a little and then read again.
    const now = Date.now;
    try {
      frame = {...frame, tasks: frame.tasks.map(t => ({...t, note: "still failing"}))};
      p.dropReads(2);
      await pane.update(frame);
      await pane.update(frame);
      const failed = p.reads.length;
      await pane.update(frame);
      assert.equal(p.reads.length, failed, "no read with every frame");
      Date.now = () => now() + 5000;
      await pane.update(frame);
      assert.equal(p.reads.length, failed + 1);
      assert.equal(p.slot.one("ct-status").textContent, "No reviews recorded.");
    } finally { Date.now = now; }

    // A read still in flight when the view closes paints nothing.
    p.holdReads(new Promise(resolve => { release = resolve; }));
    const late = pane.update({...frame, tasks: frame.tasks.map(t => ({...t, note: "late"}))});
    pane.dispose();
    release();
    await late;
    await settle();
    assert.equal(p.slot.children.length, 0);
  }

  // --- A read-only Board offers no actions: no run is trusted, no details are read.
  {
    const p = page();
    const frame = await get(cfg.readOnly, cfg.readOnlyToken, "/api/board");
    assert.equal(frame.settingsActions, undefined);
    const tasks = mountConsoleTasks(p.slot, "tasks", p.controller);
    tasks.update(frame);
    assert.deepEqual(p.slot.all("ct-lane").map(l => l.one("ct-muted").hidden), [false, false, false, false]);
    const reviews = mountConsoleTasks(p.slot, "reviews", p.controller);
    reviews.update(frame);
    assert.equal(p.reads.length, 0);
    assert.equal(p.slot.all("ct-status")[1].textContent, "Review details are unavailable.");
    tasks.dispose();
    reviews.dispose();
    assert.equal(p.slot.children.length, 0);
  }

  // --- Without the page's details read the pane still lists tasks, and shows no evidence.
  {
    const p = page();
    const pane = mountConsoleTasks(p.slot, "tasks", {renderWorkControls: p.controller.renderWorkControls});
    const frame = await boardFrame();
    pane.update(frame);
    assert.equal(laneOf(p.slot, "T5"), "Building");
    toggleFor(p.slot, "T5").onclick();
    assert.equal(p.slot.one("ct-record").children.length, 0);
    pane.dispose();
  }
  console.log("console tasks adapter: ok");
})().catch(error => {
  console.error(error);
  process.exit(1);
});
