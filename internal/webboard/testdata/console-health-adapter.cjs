// Console Limits and Host adapter against a running Board server. Frames,
// gauges, previews and the limits read come from the server's own endpoints;
// the stream reader and the action functions are the page's own from app.js.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

const cfg = JSON.parse(process.argv[2]);
const dataURL = text => "data:text/javascript;base64," + Buffer.from(text).toString("base64");
const component = fs.readFileSync("page/console-health.js", "utf8").replace(/^import .*$/m, fs.readFileSync("page/console-engines.js", "utf8").replace(/^export /gm, ""));
const adapterSource = fs.readFileSync("page/console-health-adapter.js", "utf8");
assert.ok(adapterSource.includes('from "./console-health.js"'));
assert.doesNotMatch(adapterSource, /fetch\(|setTimeout|addEventListener|localStorage|console\.log/);
const adapter = import(dataURL(adapterSource.replace('"./console-health.js"', JSON.stringify(dataURL(component)))));

class Element {
  constructor(tag) { Object.assign(this, {tag, children: [], attrs: {}, style: {}, text: "", hidden: false, parentNode: null}); }
  get ownerDocument() { return document; }
  get firstChild() { return this.children[0] || this.text || null; }
  get isConnected() { return this === document.body || !!this.parentNode?.isConnected; }
  setAttribute(name, value) { this.attrs[name] = String(value); }
  getAttribute(name) { return this.attrs[name] ?? null; }
  removeAttribute(name) { delete this.attrs[name]; }
  addEventListener() { throw new Error("no listeners expected on " + this.tag); }
  contains(child) { return child === this || this.children.some(c => c.contains(child)); }
  focus() { document.activeElement = this; }
  append(...children) {
    for (const child of children) {
      child.remove();
      child.parentNode = this;
      this.children.push(child);
    }
  }
  appendChild(child) { this.append(child); return child; }
  after(child) {
    child.remove();
    child.parentNode = this.parentNode;
    this.parentNode.children.splice(this.parentNode.children.indexOf(this) + 1, 0, child);
  }
  get parentElement() { return this.parentNode; }
  closest() { return null; }
  remove() {
    if (!this.parentNode) return;
    if (this.contains(document.activeElement)) document.activeElement = document.body;
    this.parentNode.children.splice(this.parentNode.children.indexOf(this), 1);
    this.parentNode = null;
  }
  replaceChildren(...children) {
    for (const c of [...this.children]) c.remove();
    this.append(...children);
  }
  set textContent(s) { this.replaceChildren(); this.text = String(s); }
  get textContent() { return this.hidden ? "" : [this.text, ...this.children.map(c => c.textContent)].filter(Boolean).join(" "); }
  tags(tag) { return [this, ...this.children.flatMap(c => c.tags(tag))].filter(c => c.tag === tag); }
  all(cls) { return [this, ...this.children.flatMap(c => c.all(cls))].filter(c => (c.className || "").split(" ").includes(cls)); }
}
global.document = {createElement: tag => new Element(tag), createElementNS: (_, tag) => new Element(tag)};
document.body = new Element("body");
document.activeElement = document.body;

const script = fs.readFileSync("page/app.js", "utf8");
function load(context, ranges) {
  for (const [start, end] of ranges) {
    const from = script.indexOf(start), to = script.indexOf(end, from);
    assert.ok(from >= 0 && to > from, start);
    vm.runInContext(script.slice(from, to), context);
  }
}

function page(base = cfg.board, token = cfg.token) {
  const requests = [], said = [], sent = [];
  const context = vm.createContext({
    crypto: require("node:crypto").webcrypto, Uint8Array, frame: null, token,
    frameAt: 0, lastOK: null, retry: 0, downAt: 0, performance, render() {},
    $: () => ({}), live() {}, feedback: (kind, text) => { if (text) said.push(text); },
    document, route: {name: "console"}, commandPreview: null,
    sessionStorage: {getItem: () => null}, settingSubmitted: "submitted", SETTING_META: {},
    refresh: () => Promise.resolve(), disconnected: why => { throw new Error(why); },
    auth: () => ({Authorization: "Bearer " + token}),
    // A browser names the page's own origin on every POST.
    boardFetch: (path, options) => { requests.push(path); return fetch(base + path, {...options, headers: {...options.headers, Origin: base}}); }
  });
  load(context, [
    ["  function el(", "  function clear("],
    ["  function newWorkRequest(", "  function renderWorkControls("],
    ["  function teamPayload(", "  function teamButton("],
    ["  function newSettingRequest(", "  function settingPost("],
    ["  function settingPost(", "  function settingReceipt("],
    ["  function commandQuestion(", "  function scheduleSettingReceipt("],
    ["  function postBoardStatus(", "  function reportCardRefusal("],
    ["  function onFrame(", "  // connect reads"]
  ]);
  const controller = {
    // The first half of the page's doNow: the server binds the request it is given.
    act: async cap => {
      const body = context.newWorkRequest(cap, context.teamPayload(cap));
      try { sent.push({...body, confirmation: (await context.settingPost({...body, preview: true})).confirmation}); } catch (e) { said.push(e.message); }
    },
    postBoardStatus: context.postBoardStatus
  };
  const slot = new Element("div");
  document.body.append(slot);
  return {slot, context, controller, requests, said, sent};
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
  return r.text();
}
const asked = async () => Number(await step("asked"));
const card = (slot, provider) => slot.tags("section").find(s => s.attrs["aria-label"] === provider);
const button = (box, text) => box.tags("button").find(b => b.textContent === text);

(async () => {
  const {mountConsoleHealth} = await adapter;

  // --- Limits: accounts, plans and resets from the real frame.
  {
    const p = page();
    const opener = new Element("button");
    document.body.append(opener);
    opener.focus();
    const pane = mountConsoleHealth(p.slot, "limits", p.controller);
    assert.equal(p.slot.children.length, 0, "nothing is drawn before a frame");
    let frame = await boardFrame();
    p.context.frame = frame;
    const now = Date.now(), before = JSON.stringify(frame);
    pane.update(frame, now);
    const codex = card(p.slot, "Codex"), accounts = codex.all("ch-account");
    assert.equal(accounts.length, 2);
    assert.match(accounts[0].textContent, /^Team plan · Codex 1 · \.codex · workers run here .*At its limit , back in \d+m \d\ds/);
    assert.match(accounts[0].textContent, /Week 0% left Full again in \d+m \d\ds .*\d\d:\d\d.*The next one to be full again/);
    assert.match(accounts[1].textContent, /^Plus plan · Codex 2 · \.codex-2 Has room .*63% left Full again in 2h \d\dm \d\ds/);
    assert.match(card(p.slot, "Claude").textContent, /Max plan · sam…@example\.invalid.*40% left/);
    // Neither the whole address nor a path reaches the pane.
    assert.doesNotMatch(p.slot.textContent, /sample\.person|~\/|\/home|private-account/);
    assert.equal(JSON.stringify(frame), before, "the page's frame is not changed");
    // Absent programs are one quiet line, whatever an earlier reading left.
    assert.match(p.slot.textContent, /Not installed: .*Antigravity/);
    assert.match(p.slot.textContent, /Not installed: .*OpenCode/);
    assert.equal(card(p.slot, "Antigravity") || card(p.slot, "OpenCode"), undefined);
    // Accounts are only shown: nothing on the pane switches one.
    assert.deepEqual(p.slot.tags("button").map(b => b.textContent), ["Refresh limits", "Check it again", "Details", "Details"]);

    // The clock passes the reset: the old figure is no longer used, and the
    // account waits for a new reading instead of counting as free again.
    pane.tick(now + 11 * 60000);
    assert.match(accounts[0].textContent, /Reset, waits for a new reading/);
    assert.doesNotMatch(accounts[0].textContent, /At its limit|100% left|Has room|next one|used/);
    // An hour without an answer: every reading is old, and says so.
    pane.tick(now + 3600000);
    assert.match(accounts[1].textContent, /Old reading.*63% left, by the old reading/);
    assert.deepEqual(p.requests, [], "opening, frames and the clock send nothing");
    assert.equal(await asked(), 0);

    // The new reading arrives: only then does the account have room.
    await step("read");
    frame = await boardFrame();
    p.context.frame = frame;
    pane.update(frame, Date.now());
    assert.equal(card(p.slot, "Codex"), codex, "a new frame keeps the cards");
    assert.match(codex.all("ch-account")[0].textContent, /Codex 1 · \.codex · workers run here Has room.*100% left/);

    // Recheck goes through the page's own request and the server's preview,
    // bound to the state on screen now, and keeps focus over a new binding.
    const recheck = button(codex, "Check it again");
    recheck.focus();
    await step("rebind");
    frame = await boardFrame();
    p.context.frame = frame;
    pane.update(frame, Date.now());
    assert.equal(document.activeElement, recheck);
    await recheck.onclick();
    // One press is one request, bound to what the server says now.
    assert.equal(p.sent.length, 1, p.said.join(" / "));
    const [body] = p.sent;
    assert.deepEqual([body.op, body.target.id, body.attemptId, body.projectId, body.payload.provider],
      ["team/provider.verify", "codex", "state-2", "project", "codex"]);
    assert.ok(body.confirmation.digest);
    pane.update(await boardFrame(), Date.now());
    pane.tick(Date.now());
    assert.equal(document.activeElement, recheck);

    // The state changes before the page hears of it: the server refuses and
    // nothing is carried out.
    await step("rebind");
    const heard = p.said.length;
    await recheck.onclick();
    assert.equal(p.sent.length, 1);
    assert.ok(p.said.length > heard);
    assert.match(p.said.at(-1), /settings or session changed/);

    // Refresh limits asks once, on the owner's click, and shows the answer.
    const refresh = button(p.slot, "Refresh limits"), note = p.slot.all("ch-feedback")[0];
    await refresh.onclick();
    assert.equal(await asked(), 1);
    assert.match(note.textContent, /~\/\.codex-2: limits read completed\./);
    await refresh.onclick();
    assert.equal(await asked(), 2);
    assert.match(note.textContent, /limits read failed/);
    // The Board is gone: said here, and the figures stay.
    const post = p.context.boardFetch;
    p.context.boardFetch = () => Promise.reject(new Error("offline"));
    await refresh.onclick();
    assert.equal(note.textContent, "Marshal is not answering. Try again in a moment.");
    p.context.boardFetch = post;

    // An action the server no longer offers goes away.
    await step("no-actions");
    frame = await boardFrame();
    pane.update(frame, Date.now());
    assert.equal(button(codex, "Check it again"), undefined);

    // Leaving returns focus to the opener and leaves nothing behind.
    refresh.focus();
    pane.dispose();
    assert.equal(document.activeElement, opener);
    assert.equal(p.slot.children.length, 0);
    pane.update(frame);
    pane.tick(now);
    pane.dispose();
    assert.equal(p.slot.children.length, 0);
  }

  // --- Host: the real stream, read by the page's own reader.
  {
    const p = page();
    const pane = mountConsoleHealth(p.slot, "host", p.controller);
    let blocks = 0, vitals = 0;
    p.context.render = f => pane.update(f);
    const stop = new AbortController();
    const until = async (what, done) => {
      const reader = (await fetch(cfg.board + "/api/events", {headers: {Authorization: "Bearer " + cfg.token}, signal: stop.signal})).body.getReader();
      const text = new TextDecoder();
      let rest = "", timer = setTimeout(() => stop.abort(new Error("no " + what)), 20000);
      for (;;) {
        const {value} = await reader.read();
        rest += text.decode(value, {stream: true});
        const parts = rest.split("\n\n");
        rest = parts.pop();
        for (const block of parts) {
          blocks++;
          if (block.startsWith("event: vitals")) vitals++;
          p.context.onBlock(block);
          if (await done(block)) { clearTimeout(timer); await reader.cancel(); return; }
        }
      }
    };
    let moved = false;
    await until("vitals", async block => {
      if (block.includes("event: board") && !moved) {
        moved = true;
        // A sensor the host does not have is unknown, not 0 and not a guess.
        assert.match(p.slot.textContent, /Processor 10%.*Temperature Unknown.*Disk 55%/);
        assert.equal(p.slot.tags("svg").length, 0, "one reading is no history");
        await step("gauges");
      }
      return p.context.frame?.system.cpuPct === 20;
    });
    assert.ok(vitals > 0 && blocks > vitals);
    const cards = p.slot.all("ch-gauge");
    assert.match(cards[0].textContent, /Processor 20%.*10 to 20% in 2 minutes/);
    assert.match(cards[2].textContent, /Temperature 45 °C watched from now on/);

    // The clock draws the same frame again: no reading is made up from it.
    const line = cards[0].tags("polyline")[0].attrs.points;
    const seen = p.context.frame;
    pane.update(seen);
    pane.update(seen);
    assert.equal(p.slot.all("ch-gauge")[0].tags("polyline")[0].attrs.points.split(" ").length, line.split(" ").length);
    // Nothing heard for over two minutes: the history is gone, not flat.
    pane.tick(Date.now() + 130000);
    assert.equal(p.slot.tags("svg").length, 0);

    // A new stream after a dropped one carries on with a whole frame.
    await until("frame", block => block.includes("event: board"));
    assert.match(p.slot.textContent, /Processor 20%/);
    assert.deepEqual(p.requests, [], "the pane reads nothing itself");
    assert.equal(p.slot.tags("button").length, 0);
    pane.dispose();
    assert.equal(p.slot.children.length, 0);
    p.context.onBlock("event: vitals\ndata: {\"cpuPct\":90}");
    assert.equal(p.slot.children.length, 0);
  }

  // --- A read-only Board with nothing reported: no actions, nothing made up.
  {
    const p = page();
    const frame = await get(cfg.readOnly, cfg.readOnlyToken, "/api/board");
    const pane = mountConsoleHealth(p.slot, "limits", {});
    pane.update(frame);
    assert.match(p.slot.textContent, /^Limits No engine reported yet\./);
    assert.equal(p.slot.tags("button").length, 0);
    pane.dispose();
  }
  console.log("console health adapter: ok");
})().catch(error => {
  console.error(error);
  process.exit(1);
});
