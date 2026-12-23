const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const source = fs.readFileSync("page/console-health.js", "utf8").replace('import "./console-marks.js";', fs.readFileSync("page/console-marks.js", "utf8"));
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
    assert.match(slot.textContent, /Updated 2m ago/);
    assert.match(slot.textContent, /Dispatch · Has room now.*99\.1% used/);
    assert.match(slot.textContent, /2 limit resets available\. Use one in Codex with \/usage\./);
    assert.equal(slot.all("button").length, 0);
    assert.match(slot.textContent, /codex app-server/);
    assert.match(slot.textContent, /Harness verification · current/);
    tick(now + 1800000);
    assert.match(slot.textContent, /\? unknown: stale, read 32m ago.*Stale · 99\.1% used/);
    const host = await mount("host", frame);
    assert.match(host.slot.textContent, /CPU 0%/);
    assert.match(host.slot.textContent, /Temperature unknown/);
  });
}

test("one account shows local resets, dated sources and only reported Codex credits", async () => {
  const window = {window: "5h", percentLeft: 58, resetsAt: iso(3900), drives: true};
  const quota = {provider: "codex", room: {state: "room"}, plan: "Team", label: ".codex",
    email: "ab…@example.invalid", readAt: iso(-60), asOf: iso(0), from: "codex app-server",
    rows: [window], resetCredits: 1};
  const {slot, update, tick} = await mount("limits", {limits: [quota]});
  assert.match(slot.textContent, /Updated 1m ago.*Team · ab…@example.invalid Has room now 5h 42% used/);
  assert.doesNotMatch(slot.textContent, /Account|\.codex|Resets next|Runs out first/);
  assert.match(slot.textContent, /1 limit reset available\. Use it in Codex with \/usage\./);
  assert.equal(slot.all("button").length, 0);
  const reset = new Date(iso(3900));
  const clock = reset.toTimeString().slice(0, 5);
  const date = reset.toDateString() === new Date(now).toDateString() ? "" :
    reset.toLocaleDateString("en-US", {month: "short", day: "numeric"}) + " ";
  const line = slot.all("p").find(p => p.textContent.startsWith("Resets "));
  assert.equal(line.textContent, "Resets " + date + clock + " (in 1h 05m)");
  assert.ok(slot.all("p").some(p => p.textContent ===
    "codex app-server · 2026-12-01 12:00:00 UTC · Reset 2026-12-01 13:05:00 UTC"));
  tick(now + 60000);
  assert.equal(line.textContent, "Resets " + date + clock + " (in 1h 04m)");
  assert.match(slot.textContent, /Updated 2m ago/);
  for (const change of [{resetCredits: undefined}, {resetCredits: null}, {resetCredits: 0},
    {resetCredits: -1}, {provider: "claude"}, {stale: true}]) {
    update({limits: [{...quota, ...change}]}, now);
    assert.doesNotMatch(slot.textContent, /limit resets? available|\/usage/);
  }
  update({limits: [{...quota, room: {state: "unknown"}, readAt: "", rows: [
    {...window, notStarted: true, resetsAt: "", percentLeft: 100}
  ]}]}, now);
  assert.match(slot.textContent, /\? unknown: awaiting new reading/);
  assert.doesNotMatch(slot.textContent, /% used|Updated|Has room now/);
});

test("only comparable live windows show the Board's driving mark", async () => {
  const five = {window: "5h", percentLeft: 21, drives: true, resetsAt: iso(59)};
  const week = {window: "weekly", percentLeft: 70, resetsAt: iso(273600)};
  const frame = (row, first = five) => ({limits: [{provider: "codex", room: {state: "room"}, rows: [first, row]}]});
  const {slot, update, tick} = await mount("limits", frame(week));
  assert.match(slot.textContent, /5h 79% used Runs out first Resets .*\(in <1m\)/);
  assert.match(slot.textContent, /weekly 30% used Resets Dec \d+ \d\d:\d\d \(in 3d 4h\)/);
  tick(now + 59000);
  assert.match(slot.textContent, /\? unknown: awaiting new reading/);
  assert.doesNotMatch(slot.textContent, /Runs out first|79% used|Has room now/);
  for (const change of [{otherModel: true}, {percentLeft: 21}, {percentLeft: -1}, {notStarted: true}, {resetsAt: iso(0)}]) {
    update(frame({...week, ...change}), now);
    assert.doesNotMatch(slot.textContent, /Runs out first/);
  }
  update(frame(week, {...five, drives: false}), now);
  assert.doesNotMatch(slot.textContent, /Runs out first/);
});

test("several accounts use only masked names and the supplied return and next flag", async () => {
  const first = {provider: "codex", dispatch: true, label: ".codex", readAt: iso(-480),
    room: {state: "limited", returnsAt: iso(3900), resetsNext: true, name: "Codex 1"},
    rows: [{window: "weekly", percentLeft: 0, resetsAt: iso(60)}]};
  const second = {provider: "codex", email: "raw@example.invalid", readAt: iso(-180),
    room: {state: "unknown", name: "raw@example.invalid"}, label: "/private/home"};
  const {slot, tick, update} = await mount("limits", {limits: [second, first]});
  assert.match(slot.textContent, /Updated 3m ago.*Codex 1 Dispatch · Limit reached · back .*\(in 1h 05m\).*Resets next/);
  assert.doesNotMatch(slot.textContent, /raw@|private|Runs out first/);
  tick(now + 60000);
  assert.match(slot.textContent, /Limit reached · back .*\(in 1h 04m\)/);
  tick(now + 3900000);
  assert.doesNotMatch(slot.textContent, /Resets next|Limit reached|Has room now/);
  update({limits: [{...first, label: "~/.codex-2", plan: "Team/EU"}, second]}, now);
  assert.match(slot.textContent, /Team\/EU · Codex 1.*\.codex-2/);
  assert.doesNotMatch(slot.textContent, /~\//);
  for (const plan of ["/private/home", "~/private", "~private/x", "in /private", "private/home/x", "https://private"]) {
    update({limits: [{...first, plan}, second]}, now);
    assert.doesNotMatch(slot.textContent, /private/, plan);
  }
  update({limits: [first, {...second, provider: "claude"}]}, now);
  assert.doesNotMatch(slot.textContent, /Resets next|Codex 1|\.codex/);
});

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
  assert.match(slot.textContent, /Resets .*\d\d:\d\d \(in 1m\).*Reset 2026-12-01 12:01:30 UTC/);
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
  assert.doesNotMatch(slot.textContent, /Last 7 days/);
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
  assert.match(slot.textContent, /Temperature unknown.*Disk 55% used.*2 building/);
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
