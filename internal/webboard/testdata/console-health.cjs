const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const source = fs.readFileSync("page/console-health.js", "utf8");
const css = fs.readFileSync("page/console-health.css", "utf8");
const shell = fs.readFileSync("page/app.css", "utf8");
const ready = import("data:text/javascript;base64," + Buffer.from(source).toString("base64"));
const now = Date.parse("2026-12-01T12:00:00Z");
const iso = seconds => new Date(now + seconds * 1000).toISOString();

class Element {
  constructor(tag) {
    this.tag = tag;
    this.children = [];
    this.attrs = {};
    this.text = "";
  }
  append(...children) {
    for (const child of children) {
      child.remove();
      this.children.push(child);
      child.parent = this;
    }
  }
  remove() {
    if (!this.parent) return;
    this.parent.children.splice(this.parent.children.indexOf(this), 1);
    this.parent = null;
  }
  replaceChildren(...children) {
    for (const child of [...this.children]) child.remove();
    this.append(...children);
  }
  setAttribute(key, value) { this.attrs[key] = String(value); }
  getAttribute(key) { return this.attrs[key]; }
  removeAttribute(key) { delete this.attrs[key]; }
  set textContent(text) { this.replaceChildren(); this.text = String(text); }
  get textContent() { return [this.text, ...this.children.map(c => c.textContent)].filter(Boolean).join(" "); }
  all(tag) {
    return [...(this.tag === tag ? [this] : []), ...this.children.flatMap(c => c.all(tag))];
  }
  focus() { document.activeElement = this; }
  // Model native keyboard activation. No page-level key listeners.
  key(key) {
    if (document.activeElement !== this || !["Enter", " "].includes(key)) return;
    if (this.tag === "summary") this.parent.open = !this.parent.open;
    if (this.tag === "button") return this.onclick();
  }
}

global.document = {
  createElement: tag => new Element(tag),
  createElementNS: (_, tag) => new Element(tag)
};
async function mount(view, frame, callbacks = {}) {
  const slot = new Element("div");
  const {renderHealth} = await ready;
  const api = renderHealth(slot, {view, frame, now, ...callbacks});
  return {slot, ...api};
}

if (process.argv.includes("--frame")) {
  const frame = JSON.parse(fs.readFileSync(0, "utf8"));
  test("Board wire frame carries masked identity, verification, fractional limits and missing sensors", async () => {
    const {slot, tick} = await mount("limits", frame);
    assert.match(slot.textContent, /Team · sam…@example.invalid/);
    assert.match(slot.textContent, /0.9% left/);
    assert.match(slot.textContent, /codex app-server/);
    assert.match(slot.textContent, /Harness verification · current/);
    tick(now + 1800000);
    assert.match(slot.textContent, /Stale · 0.9% left/);
    const host = await mount("host", frame);
    assert.match(host.slot.textContent, /CPU 0%/);
    assert.match(host.slot.textContent, /Temperature unknown/);
  });
}

test("P29 keeps every agy group and expires only the spent window", async () => {
  const frame = { marshal: {provider: "agy", inUse: true}, limits: [{
    provider: "agy", dispatch: true, state: "out", from: "agy /usage", asOf: iso(0),
    rows: [
      {family: "Claude and GPT", window: "weekly", percentLeft: 0, resetsAt: iso(90), drives: true},
      {family: "Gemini", window: "5h", percentLeft: 71, otherModel: true, resetsAt: iso(7200)},
      {family: "Gemini", window: "weekly", percentLeft: -1}
    ]
  }] };
  const {slot, tick, update} = await mount("limits", frame);
  assert.match(slot.textContent, /in use/);
  assert.match(slot.textContent, /Claude and GPT · weekly out of limit/);
  assert.match(slot.textContent, /Resets in 1m · 2026-12-01 12:01:30 UTC/);
  assert.match(slot.textContent, /Gemini · weekly unknown/);
  assert.match(slot.textContent, /agy \/usage/);
  assert.equal(slot.all("button").length, 0);
  const title = slot.all("h2")[0];
  tick(now + 1000);
  assert.equal(slot.all("h2")[0], title);
  const q = frame.limits[0];
  update({limits: [{...q, state: "usable", rows: q.rows.map(r => ({...r, otherModel: !r.otherModel}))}]}, now);
  assert.match(slot.textContent, /Claude and GPT · weekly out of limit/);
  tick(now + 90000);
  assert.doesNotMatch(slot.textContent, /out of limit/i);
  assert.match(slot.textContent, /Reset passed/);
  assert.match(slot.textContent, /Dispatch · usable/);
  update(frame, now + 90000);
  assert.match(slot.textContent, /Awaiting new reading/);
  assert.doesNotMatch(slot.textContent, /Limit reached/);
  assert.deepEqual(slot.all("rect").map(el => el.attrs.width), ["71"]);
});

test("accounts stay separate, masked and source-specific, no synthetic week", async () => {
  const frame = {
    marshal: {provider: "codex", limit5hPct: 88},
    workers: [{provider: "codex", facts: {verifiedAt: iso(-20), verifiedTill: iso(3)}}],
    limits: [
      {provider: "codex", email: "raw@example.invalid", label: "private/home", account: "private-id",
        err: "sensitive", rows: [{percentLeft: 63, source: "codex session log"}]},
      {provider: "codex", email: "a…@example.invalid", dispatch: true, asOf: iso(0), freshForSec: 3,
        rows: [{label: "Daily", percentLeft: 0, exactLeft: 0.9, source: "codex app-server"},
          {label: "Week", percentLeft: -1, notStarted: true}]}
    ]
  };
  const {slot, tick} = await mount("limits", frame);
  assert.equal(slot.all("section").length, 1);
  assert.match(slot.textContent, /a…@example.invalid.*Dispatch.*0.9% left.*codex app-server.*Week unknown Not started.*Read failed.*Stale · 63% left/);
  assert.doesNotMatch(slot.textContent, /private|sensitive|raw@|88%|out of limit/i);
  assert.match(slot.textContent, /Last 7 days · history unknown/);
  assert.equal(slot.all("rect").length, 1);
  tick(now + 3000);
  assert.match(slot.textContent, /Harness verification · expired/);
  assert.equal(slot.all("rect").length, 0);
});

test("planner fallback is isolated, provider actions need both team target and controller", async () => {
  const frame = {
    marshal: {provider: "claude", limit5hPct: 14, weeklyPct: -1, limit5hResets: [{at: iso(10), percentLeft: 100}]},
    settingsActions: {capabilities: [
      {op: "team/provider.route-around", target: {kind: "team", id: "claude"}},
      {op: "team/provider.verify", target: {kind: "team", id: "agy"}},
      {op: "team/provider.signin.start", target: {kind: "worker", id: "claude"}}
    ]}
  };
  const {slot, tick} = await mount("limits", frame);
  assert.match(slot.textContent, /5 hours 14% left/);
  assert.equal(slot.all("button").length, 0);
  tick(now + 10000);
  assert.equal(slot.all("rect").length, 0);
  const team = await mount("limits", frame, {previewTeam: () => assert.fail("unexpected action")});
  assert.deepEqual(team.slot.all("button").map(b => b.textContent), ["Route its tasks around it"]);
});

test("native controls retain focus and use only current team capabilities on activation", async () => {
  const cap = {op: "team/provider.verify", target: {kind: "team", id: "agy"}};
  const frame = caps => ({workers: [{provider: "agy"}], settingsActions: {capabilities: caps}});
  const calls = [];
  const api = await mount("limits", frame([cap, {...cap, op: "team/architecture.open"}]), {
    previewTeam: (c, el, status) => { calls.push(c); status.textContent = "Preview"; },
    refreshLimits: () => { calls.push("refresh"); throw Error("sensitive"); }
  });
  const {slot} = api;
  const [refresh, check] = slot.all("button");
  assert.equal(slot.all("button").length, 2);
  const summary = slot.all("summary")[0];
  summary.focus();
  summary.key("Enter");
  assert.ok(summary.parent.open);
  summary.key(" ");
  assert.equal(summary.parent.open, false);
  check.focus();
  const latest = {...cap, attemptId: "updated"};
  api.update(frame([latest]), now);
  api.tick(now + 10000);
  assert.deepEqual(calls, []);
  assert.equal(slot.all("button")[1], document.activeElement);
  await check.key(" ");
  assert.equal(calls[0], latest);
  assert.match(slot.textContent, /Preview/);
  refresh.focus();
  await refresh.key("Enter");
  assert.deepEqual(calls, [latest, "refresh"]);
  assert.match(slot.textContent, /Request failed/);
  assert.doesNotMatch(slot.textContent, /sensitive/);
  api.update(frame([]), now);
  assert.deepEqual(slot.all("button"), [refresh]);
  api.destroy();
  api.tick(now + 20000);
  assert.equal(slot.children.length, 0);
});

test("host history uses only observations, preserves gaps, ages out and never converts pressure", async () => {
  const system = {cpuPct: 0, memPct: 40, tempC: -1, diskPct: 55, thermalGuard: true};
  const frame = {now: iso(0), system, top: {workers: 2, reviewing: 0}};
  const {slot, vitals, update, tick, destroy} = await mount("host", frame);
  update(frame, now + 1000);
  tick(now + 2000);
  assert.equal(slot.all("svg").length, 0);
  assert.match(slot.textContent, /Temperature unknown.*Load unknown.*Disk 55% used.*2 building/);
  assert.doesNotMatch(slot.textContent, /°C/);
  vitals({...system, cpuPct: 20, tempC: 45}, now + 5000);
  assert.equal(slot.all("svg").length, 2);
  vitals({...system, tempC: null}, now + 10000);
  vitals({...system, tempC: 47}, now + 15000);
  assert.match(slot.textContent, /Low 45 °C, high 47 °C/);
  assert.equal(slot.all("circle").length, 2);
  tick(now + 136000);
  assert.equal(slot.all("svg").length, 0);
  vitals({}, now + 137000);
  assert.doesNotMatch(slot.textContent, /°C|NaN|undefined/);
  destroy();
  vitals(system, now + 150000);
  assert.equal(slot.children.length, 0);
});

test("offline Console palettes, focus and narrow phone layout without polling or global bindings", () => {
  assert.doesNotMatch(source, /fetch\(|XMLHttpRequest|EventSource|setInterval|setTimeout|requestAnimationFrame|addEventListener|innerHTML|localStorage|console\./);
  assert.doesNotMatch(css, /@import|url\(|@font-face|animation:|transition:/);
  for (const name of ["panel", "line", "text", "muted", "accent", "warn", "sans", "mono", "radius", "radius-sm"]) {
    assert.ok(css.includes("var(--" + name + ")"));
  }
  for (const [theme, panel, accent] of [["", "#111318", "#41b8ee"], ['[data-theme="light"] ', "#ffffff", "#09608f"]]) {
    const block = shell.split(theme + "#console-shell {")[1].split("}")[0];
    assert.ok(block.includes("--panel:" + panel) && block.includes("--accent:" + accent));
  }
  assert.match(shell, /--radius:6px; --radius-sm:4px/);
  assert.match(shell, /--sans:-apple-system/);
  assert.match(shell, /--mono:ui-monospace/);
  assert.match(css, /:focus-visible.*outline:2px solid var\(--accent\)/);
  assert.match(css, /min-width:44px; min-height:44px/);
  assert.match(css, /overflow-wrap:anywhere/);
  assert.match(css, /@media \(max-width:640px\)[\s\S]*\.ch-grid \{ grid-template-columns:minmax\(0,1fr\)/);
});
