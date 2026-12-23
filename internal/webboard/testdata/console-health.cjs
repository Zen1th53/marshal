const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const plain = fs.readFileSync("page/console-health.js", "utf8");
const source = plain.replace(/^import .*$/m, fs.readFileSync("page/console-engines.js", "utf8").replace(/^export /gm, ""));
const frameCss = fs.readFileSync("page/console-tasks.css", "utf8");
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
    this.style = {};
  }
  get firstChild() { return this.children[0] || this.text; }
  append(...children) {
    for (const child of children) {
      child.remove?.();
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
  get textContent() { return this.hidden ? "" : [this.text, ...this.children.map(c => c.textContent)].filter(Boolean).join(" "); }
  all(tag) {
    return [...(!tag || this.tag === tag ? [this] : []), ...this.children.flatMap(c => c.all(tag))];
  }
  named(cls) { return this.all().filter(e => e.className?.split(" ").includes(cls)); }
  focus() { document.activeElement = this; }
  // Model native keyboard activation. No page-level key listeners.
  key(key) {
    if (document.activeElement !== this || !["Enter", " "].includes(key)) return;
    if (this.tag === "button") return this.onclick();
  }
}

global.document = {
  createElement: tag => new Element(tag),
  createElementNS: (_, tag) => new Element(tag)
};
async function mount(view, frame, callbacks = {}, at = now) {
  const slot = new Element("div");
  const {renderHealth} = await ready;
  const api = renderHealth(slot, {view, frame, now: at, ...callbacks});
  return {slot, ...api};
}

const windows = slot => slot.named("ch-window").map(w => w.textContent);
const pressed = (slot, text) => slot.all("button").find(b => b.textContent === text);

if (process.argv.includes("--frame")) {
  const frame = JSON.parse(fs.readFileSync(0, "utf8"));
  test("Board wire frame carries masked identity, verification, fractional limits and missing sensors", async () => {
    const {slot, tick} = await mount("limits", frame);
    assert.match(slot.textContent, /Team plan · sam…@example.invalid/);
    assert.match(slot.textContent, /read 2m ago/);
    assert.match(slot.textContent, /Codex runs low.*Runs low.*0\.9% left/);
    assert.match(slot.textContent, /2 limit resets can still be used\./);
    assert.deepEqual(slot.all("button").map(b => b.textContent), ["Details"]);
    assert.doesNotMatch(slot.textContent, /codex app-server/);
    pressed(slot, "Details").onclick();
    assert.match(slot.textContent, /5 hours · codex app-server/);
    assert.match(slot.textContent, /Checked by Marshal · .* · holds until/);
    tick(now + 1800000);
    assert.match(slot.textContent, /Old reading.*0\.9% left, by the old reading/);
    const host = await mount("host", frame);
    assert.match(host.slot.textContent, /Processor 0%/);
    assert.match(host.slot.textContent, /Temperature Unknown/);
  });
}

test("one account counts down to its reset and names only what the provider reported", async () => {
  const window = {window: "5h", percentLeft: 58, resetsAt: iso(3900), drives: true};
  const quota = {provider: "codex", room: {state: "room"}, plan: "Team", label: ".codex",
    email: "ab…@example.invalid", readAt: iso(-60), asOf: iso(0), from: "codex app-server",
    rows: [window], resetCredits: 1};
  const {slot, update, tick} = await mount("limits", {limits: [quota]});
  assert.match(slot.textContent, /read 1m ago.*Every engine has room\..*Codex Has room Team plan · ab…@example.invalid 5 hours 58% left/);
  assert.doesNotMatch(slot.textContent, /accounts|\.codex|next one|runs out first|used up/);
  assert.match(slot.textContent, /1 limit reset can still be used\./);
  const clock = new Date(iso(3900)).toTimeString().slice(0, 5);
  assert.match(windows(slot)[0], new RegExp("Full again in 1h 05m 00s .*" + clock + "$"));
  tick(now + 1000);
  assert.match(windows(slot)[0], /in 1h 04m 59s/);
  tick(now + 3895000);
  assert.match(windows(slot)[0], /in 5s/);
  for (const change of [{resetCredits: undefined}, {resetCredits: null}, {resetCredits: 0},
    {resetCredits: -1}, {provider: "claude"}, {stale: true}]) {
    update({limits: [{...quota, ...change}]}, now);
    assert.doesNotMatch(slot.textContent, /can still be used/);
  }
  update({limits: [{...quota, room: {state: "unknown"}, rows: [{...window, notStarted: true, resetsAt: "", percentLeft: 100}]}]}, now);
  assert.match(slot.textContent, /No reading yet.*100% left Starts with the next task/);
  assert.doesNotMatch(slot.textContent, /Has room/);
});

test("what is left is never shown as what is used, and a low or spent window says so", async () => {
  const limits = (left, state = "room") => ({limits: [{provider: "claude", room: {state, returnsAt: state === "limited" ? iso(3900) : ""}, asOf: iso(0),
    rows: [{window: "5h", percentLeft: left, resetsAt: iso(3900), drives: true}, {window: "weekly", percentLeft: 70, resetsAt: iso(273600)}]}]});
  const {slot, update, tick} = await mount("limits", limits(21));
  const state = () => slot.named("ch-engine")[0].attrs["data-state"];
  assert.match(windows(slot)[0], /^5 hours runs out first 21% left/);
  assert.match(windows(slot)[1], /^Week 70% left Full again in 3d 4h Dec \d+, \d\d:\d\d$/);
  assert.equal(state(), "room");
  assert.deepEqual(slot.named("ch-meter").map(m => m.children[0].style.transform), ["scaleX(0.21)", "scaleX(0.7)"]);
  update(limits(12), now);
  assert.equal(state(), "low");
  assert.match(slot.textContent, /Claude runs low: 12% of its 5 hours left\./);
  update(limits(0, "limited"), now);
  assert.equal(state(), "out");
  assert.match(slot.textContent, /Claude is at its limit\..*At its limit , back in 1h 05m 00s.*0% left/);
  tick(now + 3900000);
  assert.match(slot.textContent, /Old reading.*5 hours Unknown Reset, waits for a new reading/);
  assert.doesNotMatch(slot.textContent, /At its limit|Has room|Every engine has room|used/);
});

test("only comparable live windows show the Board's driving mark", async () => {
  const five = {window: "5h", percentLeft: 21, drives: true, resetsAt: iso(59)};
  const week = {window: "weekly", percentLeft: 70, resetsAt: iso(273600)};
  const frame = (row, first = five) => ({limits: [{provider: "codex", room: {state: "room"}, rows: [first, row]}]});
  const {slot, update} = await mount("limits", frame(week));
  assert.match(slot.textContent, /5 hours runs out first 21% left/);
  for (const change of [{otherModel: true}, {percentLeft: 21}, {percentLeft: -1}, {notStarted: true}, {resetsAt: iso(0)}]) {
    update(frame({...week, ...change}), now);
    assert.doesNotMatch(slot.textContent, /runs out first/);
  }
  update(frame(week, {...five, drives: false}), now);
  assert.doesNotMatch(slot.textContent, /runs out first/);
});

test("several accounts use only masked names and the supplied return and next flag", async () => {
  const first = {provider: "codex", dispatch: true, label: ".codex", readAt: iso(-480),
    room: {state: "limited", returnsAt: iso(3900), resetsNext: true, name: "Codex 1"},
    rows: [{window: "weekly", percentLeft: 0, resetsAt: iso(60)}]};
  const second = {provider: "codex", email: "raw@example.invalid", readAt: iso(-180),
    room: {state: "unknown", name: "raw@example.invalid"}, label: "/private/home"};
  const {slot, update} = await mount("limits", {limits: [second, first]});
  assert.match(slot.textContent, /read 3m ago.*2 accounts.*Codex 1 · \.codex · workers run here At its limit , back in 1h 05m 00s.*The next one to be full again/);
  assert.doesNotMatch(slot.textContent, /raw@|private|runs out first/);
  update({limits: [{...first, label: "~/.codex-2", plan: "Team/EU"}, second]}, now);
  assert.match(slot.textContent, /Team\/EU plan · Codex 1 · \.codex-2/);
  assert.doesNotMatch(slot.textContent, /~\//);
  for (const plan of ["/private/home", "~/private", "~private/x", "in /private", "private/home/x", "https://private"]) {
    update({limits: [{...first, plan}, second]}, now);
    assert.doesNotMatch(slot.textContent, /private/, plan);
  }
  update({limits: [first, {...second, provider: "claude"}]}, now);
  assert.doesNotMatch(slot.textContent, /next one|Codex 1|\.codex/);
});

test("every group of an engine stays, and only the spent window expires", async () => {
  const frame = {marshal: {provider: "agy", inUse: true}, limits: [{
    provider: "agy", dispatch: true, state: "out", from: "agy /usage", asOf: iso(0),
    rows: [
      {family: "Claude and GPT", window: "weekly", percentLeft: 0, resetsAt: iso(90), drives: true},
      {family: "Gemini", window: "5h", percentLeft: 71, otherModel: true, resetsAt: iso(7200)},
      {family: "Gemini", window: "weekly", percentLeft: -1}
    ]
  }]};
  const {slot, tick} = await mount("limits", frame);
  assert.match(slot.textContent, /Antigravity the Marshal runs on it At its limit/);
  assert.match(windows(slot)[0], /^Week · Claude and GPT 0% left Full again in 1m 30s/);
  assert.match(windows(slot)[2], /^Week · Gemini Unknown Reset not known$/);
  const title = slot.all("h2")[0];
  tick(now + 1000);
  assert.equal(slot.all("h2")[0], title);
  tick(now + 90000);
  assert.match(windows(slot)[0], /Unknown Reset, waits for a new reading/);
  assert.match(windows(slot)[1], /71% left/);
  assert.doesNotMatch(slot.textContent, /At its limit/);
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
  const {slot, update} = await mount("limits", frame);
  assert.equal(slot.named("ch-engine").length, 1);
  assert.match(slot.textContent, /a…@example.invalid · workers run here.*0\.9% left.*Week Unknown Starts with the next task.*the last one failed.*63% left, by the old reading/);
  assert.doesNotMatch(slot.textContent, /private|sensitive|raw@|88%/i);
  update(frame, now + 3000);
  pressed(slot, "Details").onclick();
  assert.match(slot.textContent, /too old, check it again/);
  assert.match(slot.textContent, /0\.9% left, by the old reading/);
});

test("an engine that is not signed in, not installed or silent says so plainly", async () => {
  const {slot, update} = await mount("limits", {limits: [{provider: "agy", state: "not signed in", rows: []},
    {provider: "opencode", state: "not installed", rows: []}, {provider: "claude", state: "not checked", rows: []}], workers: [{provider: "codex", installed: false}]});
  assert.match(slot.textContent, /Antigravity Not signed in It gets no task until you sign in/);
  assert.match(slot.textContent, /Claude No reading yet It has not said what is left/);
  assert.match(slot.textContent, /Not installed: Codex, OpenCode\.$/);
  assert.match(slot.textContent, /No engine has said what is left/);
  assert.doesNotMatch(slot.textContent, /%|Has room/);
  update({}, now);
  assert.match(slot.textContent, /No engine reported yet/);
});

test("how to sign in is answered in the engine's own row, with a command to copy, until it is signed in", async () => {
  const cap = {op: "team/provider.signin.start", target: {kind: "team", id: "agy"}};
  const frame = signedIn => ({workers: [{provider: "agy", installed: true, signedIn}, {provider: "codex", installed: true, signedIn: true}], settingsActions: {capabilities: signedIn ? [] : [cap]}});
  let receipt = {status: "refused", result: "No."}, asked = 0, once = 0;
  const {slot, update} = await mount("limits", frame(false), {answered: () => { once++; }, act: async () => { asked++; return receipt; }});
  const how = slot.named("ch-how")[0], show = pressed(slot, "Show how to sign in");
  await show.onclick({detail: 1});
  assert.deepEqual([how.hidden, once], [true, 0], "a refusal is the page's to tell");
  receipt = {status: "applied", result: "To sign in to agy, type  marshal agy login  in a terminal in this project's folder. Marshal checks agy again when it ends."};
  await show.onclick({detail: 1});
  await show.onclick({detail: 2});
  assert.equal(how.hidden, false, "the second click of a double-click does not close it");
  assert.equal(how.all("code")[0].textContent, "marshal agy login");
  assert.equal(once, 1, "the page does not say it a second time");
  assert.equal(show.attrs["aria-expanded"], "true");
  update(frame(false), now);
  assert.equal(how.hidden, false, "a new frame leaves it");
  const copied = [];
  Object.defineProperty(globalThis, "navigator", {configurable: true, value: {clipboard: {writeText: async text => { copied.push(text); }}}});
  await how.all("button")[0].onclick({detail: 1});
  assert.deepEqual([copied, how.all("button")[0].textContent], [["marshal agy login"], "Copied"]);
  update(frame(true), now);
  assert.equal(how.hidden, true);
  assert.equal(asked, 2);
});

test("what happens at a limit is said from the mode and the order that are set", async () => {
  const limits = [{provider: "claude", room: {state: "room"}, rows: []}];
  const settings = effective => ({rows: [{key: "failover-order", effective}]});
  const {slot, update} = await mount("limits", {limits, top: {workMode: "manual"}, settings: settings("codex,claude")});
  assert.match(slot.textContent, /At a limit Marshal starts nothing .* moves no task by itself/);
  update({limits, top: {workMode: "auto"}, settings: settings("codex,claude,agy")}, now);
  assert.match(slot.textContent, /in this order: Codex, Claude, Antigravity\./);
  for (const unknown of ["not available", "", "none"]) {
    update({limits, top: {workMode: "auto"}, settings: settings(unknown)}, now);
    assert.doesNotMatch(slot.textContent, /At a limit/);
  }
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
  assert.deepEqual(slot.all("button").map(b => b.textContent), ["Details"]);
  tick(now + 10000);
  assert.doesNotMatch(slot.textContent, /14%/);
  const team = await mount("limits", frame, {act: () => assert.fail("unexpected action")});
  assert.deepEqual(team.slot.all("button").map(b => b.textContent), ["Give its tasks to others", "Details"]);
});

test("one press acts once with the current capability, and buttons keep focus and place", async () => {
  const cap = {op: "team/provider.verify", target: {kind: "team", id: "agy"}};
  const frame = caps => ({workers: [{provider: "agy"}], settingsActions: {capabilities: caps}});
  const calls = [];
  let done;
  const api = await mount("limits", frame([cap, {...cap, op: "team/architecture.open"}]), {
    act: c => { calls.push(c); return new Promise(resolve => { done = resolve; }); },
    refreshLimits: () => { calls.push("refresh"); throw Error("sensitive"); }
  });
  const {slot} = api;
  const [refresh, check, more] = slot.all("button");
  assert.deepEqual([refresh, check, more].map(b => b.textContent), ["Refresh limits", "Check it again", "Details"]);
  assert.ok(slot.all("button").every(b => b.type === "button"));
  more.focus();
  await more.key("Enter");
  assert.equal(more.attrs["aria-expanded"], "true");
  await more.key(" ");
  assert.equal(more.attrs["aria-expanded"], "false");
  check.focus();
  const latest = {...cap, attemptId: "updated"};
  api.update(frame([latest]), now);
  api.tick(now + 10000);
  assert.deepEqual(calls, []);
  assert.equal(slot.all("button")[1], document.activeElement);
  const first = check.key(" ");
  check.key(" ");
  assert.deepEqual(calls, [latest]);
  done();
  await first;
  refresh.focus();
  await refresh.key("Enter");
  assert.deepEqual(calls, [latest, "refresh"]);
  assert.doesNotMatch(slot.textContent, /sensitive/);
  api.update(frame([]), now);
  assert.deepEqual(slot.all("button"), [refresh, more]);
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
  assert.match(slot.textContent, /It runs hot\. Marshal may start fewer workers until it cools\. 2 workers building\..*Temperature Unknown.*Disk 55%/);
  assert.doesNotMatch(slot.textContent, /°C/);
  vitals({...system, cpuPct: 20, tempC: 45}, now + 5000);
  assert.equal(slot.all("svg").length, 2);
  vitals({...system, tempC: null}, now + 10000);
  vitals({...system, tempC: 47}, now + 15000);
  assert.match(slot.textContent, /45 to 47 °C in 10 s/);
  assert.equal(slot.named("ch-gauge")[2].all("polyline").length, 0, "no line across a gap");
  tick(now + 136000);
  assert.doesNotMatch(slot.textContent, /45 to/);
  vitals({}, now + 137000);
  assert.doesNotMatch(slot.textContent, /°C|NaN|undefined/);
  destroy();
  vitals(system, now + 150000);
  assert.equal(slot.children.length, 0);
});

test("the trace fills its cell with what was really watched, and starts from the server's own two minutes", async () => {
  const system = {cpuPct: 20, memPct: 40, tempC: -1, diskPct: 55};
  const cells = async frame => {
    const page = await mount("host", frame);
    return {...page, cpu: () => page.slot.named("ch-gauge")[0]};
  };
  const line = cell => cell.all("polyline")[0].attrs.points.split(" ").map(p => +p.split(",")[0]);
  const short = await cells({now: iso(0), system});
  short.vitals({...system, cpuPct: 30}, now + 12000);
  assert.match(short.cpu().textContent, /20 to 30% in 12 s/);
  assert.deepEqual(line(short.cpu()), [0, 300]);
  short.tick(now + 40000);
  assert.match(short.cpu().textContent, /in 12 s/, "nothing was watched since the last reading");
  assert.deepEqual(line(short.cpu()), [0, 300]);
  short.vitals({...system, cpuPct: 25}, now + 80000);
  assert.match(short.cpu().textContent, /20 to 30% in 1 min 20 s/);

  const history = [-100, -60, -10].map((s, i) => ({at: iso(s), cpuPct: [11, -1, 15][i], memPct: 40, tempC: -1}));
  const long = await cells({now: iso(0), system: {...system, history}});
  assert.match(long.cpu().textContent, /11 to 20% in 1 min 40 s/);
  long.vitals(system, now + 15000);
  assert.match(long.cpu().textContent, /11 to 20% in 2 minutes/);
  assert.equal(long.cpu().all("polyline").length, 1, "an unknown reading leaves a gap");
});

test("a newer Marshal is installed by one press on the release that is named", async () => {
  const offer = {op: "team/update.install", target: {kind: "team", id: "marshal"}, values: ["v1.1.1"], token: "t"};
  const at = (seconds, caps) => ({now: iso(seconds), top: {version: "1.1.0"}, system: {cpuPct: 10, updateAvailable: "v1.1.1"}, settingsActions: {capabilities: caps}});
  const pressed = [];
  const {slot, update} = await mount("host", at(0, []), {act: cap => { pressed.push(cap); }});
  assert.match(slot.textContent, /Marshal 1\.1\.1 is available\. You have 1\.1\.0\./);
  assert.doesNotMatch(slot.textContent, /terminal/);
  assert.equal(slot.all("button").length, 0, "no button without the server's offer");
  update(at(1, [offer]), now + 1000);
  const [button] = slot.all("button");
  assert.equal(button.textContent, "Install 1.1.1");
  const later = {...offer, token: "t2"};
  update(at(2, [later]), now + 2000);
  assert.equal(slot.all("button")[0], button, "a new frame leaves the button where it is");
  await button.onclick();
  assert.deepEqual(pressed, [later]);
  update(at(3, []), now + 3000);
  assert.equal(slot.all("button").length, 0);
});

test("lost tools are connected again by one press, only while the server offers it", async () => {
  const offer = {op: "team/tools.reconnect", target: {kind: "team", id: "marshal-tools"}, token: "t"};
  const at = (seconds, mcpFailed, caps) => ({now: iso(seconds), system: {cpuPct: 10, mcpFailed, mcpFailure: mcpFailed ? "The connection was lost." : ""}, settingsActions: {capabilities: caps}});
  const pressed = [];
  const {slot, update} = await mount("host", at(0, true, []), {act: cap => { pressed.push(cap); }});
  assert.equal(slot.all("button").length, 0, "no button without the server's offer");
  update(at(1, true, [offer]), now + 1000);
  const [button] = slot.all("button");
  assert.equal(button.textContent, "Connect again");
  await button.onclick();
  assert.deepEqual(pressed, [offer]);
  update(at(2, false, []), now + 2000);
  assert.equal(slot.all("button").length, 0);
});

test("the computer's first sentence follows its guard, its cap and its disk", async () => {
  const system = {cpuPct: 10, memPct: 40, tempC: 50, diskPct: 55, disk: {used: 960e9, total: 1e12}};
  const {slot, update} = await mount("host", {now: iso(0), system});
  assert.match(slot.textContent, /Nothing here holds the work back\..*0\.96 of 1 TB/);
  update({now: iso(1), system: {...system, thermalGuard: true, thermalCap: 1, lowDisk: true}}, now + 1000);
  assert.match(slot.textContent, /starts no more than 1 worker until it cools\. The disk is nearly full/);
  update({now: iso(2), system: {cpuPct: -1, memPct: -1, tempC: -1, diskPct: -1}}, now + 2000);
  assert.match(slot.textContent, /no reading of this computer yet/);
});

test("the views load nothing, keep no timer of their own and follow the Console's tokens", () => {
  assert.doesNotMatch(plain, /fetch\(|XMLHttpRequest|EventSource|setInterval|setTimeout|requestAnimationFrame|addEventListener|innerHTML|localStorage|console\./);
  assert.doesNotMatch(css, /@import|url\(|@font-face|#[0-9a-f]{3,8}\b(?!-)/);
  for (const name of ["line", "text", "muted", "accent", "warn", "bad", "sans", "mono"]) assert.ok(css.includes("var(--" + name + ")"), name);
  // Only transforms, opacity and colour move, and none of it under Reduce motion.
  assert.doesNotMatch(css, /transition:[^;}]*(?:width|height|margin|left)/);
  assert.match(css, /prefers-reduced-motion:no-preference/);
  assert.match(frameCss, /\.cv :focus-visible \{ outline:2px solid var\(--accent\)/);
  assert.match(frameCss, /max-width:640px\), \(pointer:coarse\)[^}]*min-height:44px; min-width:44px/);
  assert.match(css, /@media \(max-width:640px\)[\s\S]*\.ch-gauge \{ grid-template-columns:minmax\(0,1fr\)/);
  assert.match(shell, /--radius:6px; --radius-sm:4px/);
});
