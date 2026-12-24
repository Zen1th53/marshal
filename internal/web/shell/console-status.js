import { engineName, modelName } from "./console-engines.js";

const labels = {
  mode: "Mode", engine: "Engine and model", path: "Folder", branch: "Branch and changed files",
  plan: "Account plan", task: "Task progress", ctx: "Context gauge", tokens: "Tokens in context",
  limits: "Limits", resets: "Who resets next", rate: "Model speed (t/s)", turn: "Turn time", host: "CPU and temperature", time: "Time"
};
const dropOrder = ["rate", "time", "turn", "tokens", "plan", "path", "branch", "ctx", "task", "resets", "limits", "engine", "host"];
const changingText = {
  task: [".cs-val", ".cs-workers"], ctx: [".cs-val"], tokens: [".cs-val"],
  limits: [".cs-val"], host: [".cs-cpu-val", ".cs-temp-val"]
};
const svgNS = "http://www.w3.org/2000/svg";
const cpuLevels = [28, 46, 64, 82, 100];
const enabled = layout => layout.filter(item => item.enabled).map(item => item.id);
const count = n => Number.isSafeInteger(n) && n >= 0;
const percent = n => count(n) && n <= 100;
const pad2 = n => String(n).padStart(2, "0");
const toneFor = pct => pct >= 90 ? "bad" : pct >= 75 ? "warn" : "";

function formatClock(value) {
  if (value instanceof Date) {
    return Number.isFinite(value.getTime()) ? pad2(value.getHours()) + ":" + pad2(value.getMinutes()) : "";
  }
  if (typeof value === "number" && Number.isFinite(value)) {
    const date = new Date(value);
    return pad2(date.getHours()) + ":" + pad2(date.getMinutes());
  }
  if (typeof value !== "string") return "";
  const trimmed = value.trim();
  if (/^\d\d:\d\d$/.test(trimmed)) return trimmed;
  const iso = trimmed.match(/T(\d\d:\d\d):/);
  return iso ? iso[1] : "";
}

function displayClock(frame, fallback) {
  const shared = formatClock(document.getElementById?.("t-clock")?.textContent);
  if (shared) return shared;
  if (fallback !== undefined) return fallback;
  return formatClock(frame?.top?.clock || frame?.now);
}

function timestamp(now) {
  const ms = typeof now === "string" ? Date.parse(now) : Number(now);
  return Number.isFinite(ms) ? ms : Date.now();
}

// 812, 12.3k, 200k, 1.2M.
function shortCount(n) {
  if (n < 1000) return String(n);
  const [size, unit] = n < 999950 ? [n / 1e3, "k"] : [n / 1e6, "M"];
  return size.toFixed(1).replace(/\.0$/, "") + unit;
}

// The time until end as the Board writes it: whole units, rounded down.
function left(end, now) {
  const secs = Math.floor(end / 1000) - Math.floor(now / 1000);
  if (secs <= 0) return "now";
  const days = Math.floor(secs / 86400), hours = Math.floor(secs % 86400 / 3600), minutes = Math.floor(secs % 3600 / 60);
  if (days) return days + "d" + (hours ? hours + "h" : "");
  if (hours) return hours + "h" + (minutes ? pad2(minutes) + "m" : "");
  return minutes ? minutes + "m" : "<1m";
}

// 5s, 1m 05s or 1h 02m 05s.
function turnLength(ms) {
  const secs = Math.max(0, Math.floor(ms / 1000));
  const hours = Math.floor(secs / 3600), minutes = Math.floor(secs % 3600 / 60), rest = secs % 60;
  if (hours) return hours + "h " + pad2(minutes) + "m " + pad2(rest) + "s";
  return minutes ? minutes + "m " + pad2(rest) + "s" : rest + "s";
}

// A running turn goes on from the frame's own time by what has passed on this
// page since the frame came, so the clock of another device does not matter.
// Once the connection is lost nobody knows whether it still runs: now is then
// the time of the disconnect.
function turnReading(turn, sent, now, received) {
  const start = Date.parse(turn?.startedAt), end = Date.parse(turn?.endedAt);
  if (!Number.isFinite(start) || turn.endedAt && !Number.isFinite(end)) return null;
  const at = turn.endedAt ? end : Number.isFinite(sent) ? sent + Math.max(0, now - received) : now;
  const short = turnLength(at - start);
  return { short, text: [short, turn.firstWords].filter(Boolean).join(" · ") };
}

// The Board writes what is used. The page says what is left, everywhere.
const asLeft = text => text.replace(/(\d+)% used/g, (_, used) => Math.max(0, 100 - used) + "% left");

// text with its countdown to end, written at sent, moved on to now.
function countdown(text, end, sent, now) {
  if (!Number.isFinite(end) || !Number.isFinite(sent)) return text;
  const was = left(end, sent), is = left(end, now);
  return text.includes("(" + was + ")") ? text.replace("(" + was + ")", "(" + is + ")") : text.replace(" " + was, " " + is);
}

// The Board writes the limits and resets texts, and sends no frame because a
// minute passed. In between the page moves the countdowns, ages the reading
// and takes back a figure whose reset has come: that is no fresh limit until
// the provider reports again.
function liveLimits(limits, sent, now, aged) {
  if (!limits?.full) return null;
  const stale = Boolean(limits.stale || aged);
  const mark = text => text.replace(/ stale$/, "") + (stale ? " stale" : "");
  const full = limits.full.replace(/ stale$/, "");
  const week = full.search(/\bwk /);
  // Each window apart: both can have the same time left.
  const windows = [
    ["5h", week < 0 ? full : full.slice(0, week).replace(/ · $/, ""), limits.reset5h],
    ["wk", week < 0 ? "" : full.slice(week), limits.resetWk]
  ].filter(([, text]) => text).map(([name, text, at]) => {
    const end = Date.parse(at);
    const used = text.match(/(\d+)% used/);
    if (end <= now || !used) {
      const awaiting = name + " reset · awaiting reading";
      return { full: awaiting, brief: awaiting, used: -1, passed: end <= now };
    }
    return { full: countdown(text, end, sent, now), brief: name + " " + used[0], used: Number(used[1]), timed: end > now };
  });
  const tighter = windows.reduce((a, b) => b.used > a.used ? b : a);
  const passed = windows.some(w => w.passed);
  // One figure says enough: the week, or the five hours when they run out first.
  const [short, long] = ["5h", "wk"].map(name => windows.find(w => w.used >= 0 && w.brief.startsWith(name)));
  const one = short && (!long || short.used >= 80 && short.used > long.used) ? short : long;
  return {
    full: mark(windows.map(w => w.full).join(" · ")),
    medium: mark(passed ? windows.map(w => w.brief).join(" · ") : limits.medium),
    short: mark(passed ? tighter.brief : limits.short),
    timed: windows.some(w => w.timed),
    left: one && !stale ? { word: one === long ? "week" : "5 hours", pct: Math.max(0, 100 - one.used) } : null,
    peak: tighter.used < 0 ? null : tighter.used,
    stale
  };
}

function liveResets(resets, sent, now, aged) {
  const end = Date.parse(resets?.at);
  // An old reading says nothing about an only account's reset.
  if (!resets?.full || end <= now || aged && resets.full.startsWith("resets ")) return null;
  const move = form => form && {
    full: countdown(form.full, end, sent, now),
    medium: countdown(form.medium, end, sent, now),
    short: countdown(form.short, end, sent, now),
    tone: form.tone || ""
  };
  return { alone: move(resets), beside: move(resets.besideLimits) };
}

// The form of the resets element next to the limits element as drawn, so that
// no reset time is on the line twice. Nothing: the element has no more to say.
function resetsForm(resets, limits, tier) {
  return limits?.timed && tier === "full" ? resets.beside : resets.alone;
}

function resetClock(end, now) {
  const at = new Date(end), clock = formatClock(at);
  return at.toDateString() === new Date(now).toDateString() ? clock :
    at.toLocaleString("en-US", { month: "short", day: "numeric" }) + " " + clock;
}

// One line for each account the resets element counts. Only a provider with
// several accounts has names for them.
function accountLines(frame, now) {
  const named = frame?.limits?.filter(entry => entry.room?.name) || [];
  const own = named.filter(entry => entry.provider === frame.marshal?.provider);
  return named.filter(entry => entry.provider === (own[0] || named[0]).provider).map(({ room }) => {
    const back = Date.parse(room.returnsAt);
    const state = room.state === "room" ? "has room now" : room.state !== "limited" ? "unknown" :
      back <= now ? "awaiting reading" :
      "limit reached" + (back > now ? " · back " + resetClock(back, now) + " (" + left(back, now) + ")" : "");
    return room.name + " · " + state;
  });
}

function readings(options, source = options.now ?? options.clock, fallback, received) {
  const { snapshot: frame } = options;
  const repository = options.repository || frame?.console?.status?.repository;
  const instant = typeof source === "function" ? source() : source;
  const clock = source === undefined ? displayClock(frame, fallback) : formatClock(instant);
  const now = timestamp(instant);
  const { mode, status = {} } = frame?.console || {};
  const { tasks, tokens, answer, contextPct, rate } = status;
  const { cpuPct, tempC } = frame?.system || {};
  const thermalGuard = Boolean(status.thermalGuard || frame?.system?.thermalGuard);
  const { provider, model, modelDefault, effort, connection, contextUsed, contextWindow } = frame?.marshal || {};
  const accounts = frame?.limits?.filter(entry => provider && entry.provider === provider) || [];
  const account = accounts.find(entry => entry.dispatch) || accounts[0];
  const facts = frame?.conversation?.facts;
  const sessionPlan = provider && facts?.provider?.toLowerCase() === provider.toLowerCase() &&
    facts.signedIn !== false && accounts.length <= 1 ? facts.plan : "";
  const named = modelName(model), modelWords = modelDefault ? (named ? named + " (default)" : "default (model unknown)") : named;
  const modelLabel = [modelWords, modelWords && effort, connection].filter(Boolean).join(" · ");
  const engineText = [engineName(provider), modelLabel].filter(Boolean).join(" ");

  const dirty = count(repository?.dirty) && repository.dirty > 0 ? repository.dirty : 0;
  const figure = n => count(n) ? n : 0;
  const added = figure(repository?.added), removed = figure(repository?.removed), pull = figure(repository?.pullRequest);
  const branchText = repository?.branch ? [repository.branch, dirty && "?" + dirty, added && "+" + added,
    removed && "−" + removed, pull && "· PR #" + pull].filter(Boolean).join(" ") : "";

  const taskValid = tasks?.total > 0 && count(tasks.done) && tasks.done <= tasks.total;
  const taskFailed = count(tasks?.failed) ? tasks.failed : 0;

  const { workers } = frame?.top || {}, { max } = frame?.lanes || {};
  const workersText = workers > 0 && max > 0 ? "workers " + workers + "/" + max : "";

  // Match the Board quota deadline even when there is no new frame.
  const aged = now - Date.parse(account?.asOf) >= (account?.freshForSec || 1800) * 1000;
  const sent = Date.parse(frame?.now);
  const limits = liveLimits(status.limits, sent, now, aged);
  const resets = liveResets(status.resets, sent, now, aged);

  const showCpu = percent(cpuPct) && Boolean(frame?.console?.run === "working" || thermalGuard);
  const hostParts = [];
  if (showCpu) hostParts.push("cpu " + cpuPct + "%");
  if (thermalGuard) hostParts.push(count(tempC) ? tempC + "°C" : "Thermal guard");
  const cap = frame?.system?.thermalCap;
  if (thermalGuard && count(cap) && cap > 0) {
    hostParts.push("Starting at most " + cap + (cap === 1 ? " worker" : " workers") + " until the host cools.");
  }

  return {
    mode: mode === "auto" ? "Auto" : mode === "manual" ? "Manual" : "Mode",
    engine: engineText ? { provider: engineName(provider), model: modelLabel, text: engineText } : null,
    path: repository?.path || "",
    branch: branchText ? { name: repository.branch, dirty, added, removed, pull, text: branchText } : null,
    plan: account?.plan || sessionPlan || "",
    modeChange: workModeChange(frame),
    autoLocked: frame?.top?.autoLocked || "",
    task: taskValid ? {
      done: tasks.done,
      total: tasks.total,
      failed: taskFailed,
      workers: workersText,
      full: Boolean(workersText) && workers >= max,
      text: tasks.done + "/" + tasks.total
    } : null,
    ctx: percent(contextPct) ? {
      pct: contextPct,
      detail: contextUsed > 0 && contextWindow > 0 ? shortCount(contextUsed) + " of " + shortCount(contextWindow) + " tokens" : ""
    } : null,
    tokens: count(tokens) && tokens > 0 ? { text: shortCount(tokens) + " tok", answer: answer || "" } : null,
    limits,
    resets: resets && { ...resets, accounts: accountLines(frame, now) },
    turn: turnReading(status.turn, sent, options.lost ? Math.min(now, options.lost) : now, received ?? now),
    rate: count(rate) ? (rate || "<1") + " t/s" : "",
    host: hostParts.length ? {
      cpuPct: showCpu ? cpuPct : null,
      thermalGuard,
      tempC: thermalGuard && count(tempC) ? tempC : null,
      text: hostParts.join(" ")
    } : null,
    time: clock || ""
  };
}

// The Board withdraws the work-mode action while a goal is open and gives the
// row a reason. "" means the frame says neither: a read-only page.
function workModeChange(frame) {
  const row = frame?.settings?.rows?.find(r => r.key === "work-mode");
  if (row?.lockedReason) return "locked";
  return frame?.settingsActions?.capabilities?.some(c => c.op === "settings/set" && c.token &&
    c.target.kind === "setting" && c.target.id === "work-mode") ? "open" : "";
}

function node(tag, className, text) {
  const el = document.createElement(tag);
  if (className) el.className = className;
  if (text) el.textContent = text;
  return el;
}

function svgIcon(className, viewBox, shapes) {
  const el = document.createElementNS(svgNS, "svg");
  el.setAttribute("class", className);
  el.setAttribute("viewBox", viewBox);
  el.setAttribute("aria-hidden", "true");
  el.setAttribute("focusable", "false");
  for (const [tag, attrs] of shapes) {
    const child = document.createElementNS(svgNS, tag);
    for (const [key, val] of Object.entries(attrs)) child.setAttribute(key, String(val));
    el.append(child);
  }
  return el;
}

function lockIcon() {
  return svgIcon("cs-lock", "0 0 16 16", [
    ["path", { d: "M3.5 7.5h9v6h-9zM5.5 7.5V5a2.5 2.5 0 0 1 5 0v2.5", fill: "none", stroke: "currentColor", "stroke-width": "1.4", "stroke-linejoin": "round" }]
  ]);
}

function branchIcon() {
  return svgIcon("cs-ic cs-br-ic", "0 0 16 16", [
    ["path", { d: "M4.5 3.5v9M4.5 9.5c3.5 0 6-1.5 6-4.5", fill: "none", stroke: "currentColor", "stroke-width": "1.4", "stroke-linecap": "round" }],
    ["circle", { cx: "4.5", cy: "3.5", r: "1.5", fill: "currentColor" }],
    ["circle", { cx: "10.5", cy: "5", r: "1.5", fill: "currentColor" }],
    ["circle", { cx: "4.5", cy: "12.5", r: "1.5", fill: "currentColor" }]
  ]);
}

function accountIcon() {
  return svgIcon("cs-ic cs-acct-ic", "0 0 16 16", [
    ["circle", { cx: "8", cy: "5.4", r: "2.4", fill: "none", stroke: "currentColor", "stroke-width": "1.35" }],
    ["path", { d: "M3.2 13.4c.7-2.2 2.5-3.4 4.8-3.4s4.1 1.2 4.8 3.4", fill: "none", stroke: "currentColor", "stroke-width": "1.35", "stroke-linecap": "round" }]
  ]);
}

function thermoIcon() {
  return svgIcon("cs-ic cs-thermo", "0 0 12 20", [
    ["path", { d: "M6 2.5a1.8 1.8 0 0 1 1.8 1.8v7.6a3.4 3.4 0 1 1-3.6 0V4.3A1.8 1.8 0 0 1 6 2.5z", fill: "none", stroke: "currentColor", "stroke-width": "1.4" }],
    ["path", { d: "M6 7.5v6.8", stroke: "currentColor", "stroke-width": "1.8", "stroke-linecap": "round" }],
    ["circle", { cx: "6", cy: "14.7", r: "1.8", fill: "currentColor" }]
  ]);
}

function barGauge(className, pct, tone) {
  const wrap = node("span", "cs-viz");
  const track = node("span", className + (tone ? " cs-" + tone : ""));
  track.setAttribute("aria-hidden", "true");
  const fill = node("i");
  fill.style.transform = "scaleX(" + pct / 100 + ")";
  track.append(fill);
  wrap.append(track);
  return wrap;
}

function litTicks(done, total) {
  if (total <= 5) return done;
  return done === total ? 5 : Math.min(4, Math.round(5 * done / total));
}

function taskTicks(done, total, tone) {
  const totalTicks = Math.min(total, 5);
  const lit = litTicks(done, total);
  const wrap = node("span", "cs-viz");
  const ticks = node("span", "cs-ticks" + (tone ? " cs-" + tone : ""));
  ticks.setAttribute("aria-hidden", "true");
  for (let i = 0; i < totalTicks; i++) {
    const tick = node("i", i < lit ? "cs-tick cs-on" : "cs-tick");
    const fill = node("span");
    fill.style.transform = i < lit ? "scaleX(1)" : "scaleX(0)";
    tick.append(fill);
    ticks.append(tick);
  }
  wrap.append(ticks);
  return wrap;
}

function cpuBars(pct, tone) {
  const lit = pct === 0 ? 0 : Math.min(cpuLevels.length, Math.max(1, Math.ceil(pct / 20)));
  const wrap = node("span", "cs-viz");
  const bars = node("span", "cs-bars" + (tone ? " cs-" + tone : ""));
  bars.setAttribute("aria-hidden", "true");
  bars.dataset.value = String(pct);
  for (let i = 0; i < cpuLevels.length; i++) {
    const bar = node("i", i < lit ? "cs-bar cs-on" : "cs-bar");
    bar.style.height = cpuLevels[i] + "%";
    bars.append(bar);
  }
  wrap.append(bars);
  return wrap;
}

function button(className, text, action) {
  const el = node("button", className, text);
  el.type = "button";
  el.onclick = action;
  return el;
}

function branchLabel(val) {
  const files = val.dirty && val.dirty + (val.dirty === 1 ? " changed file" : " changed files");
  const lines = (val.added || val.removed) && "lines +" + val.added + " −" + val.removed + " since the last commit";
  return ["Branch · " + val.name, files, lines, val.pull && "open pull request #" + val.pull].filter(Boolean).join(" · ");
}

function itemLabel(id, val, change, autoLocked) {
  if (id === "mode") {
    if (autoLocked && val !== "Mode") return val + ". " + autoLocked;
    if (autoLocked && change === "open") return "Choose the work mode";
    if (val === "Mode") return change === "open" ? "Choose Auto or Manual" : "Mode unavailable";
    return val + (change === "open" ? ". You can change the mode now; it stays fixed once a goal starts." :
      change === "locked" ? " is fixed for this goal. Finish or close it to choose a mode for the next goal." :
      ". The mode is fixed during a goal and can change between goals.");
  }
  if (id === "ctx") return [labels.ctx, val.pct + "% used", val.detail].filter(Boolean).join(" · ");
  if (id === "branch") return branchLabel(val);
  if (id === "tokens") return [labels.tokens + " · " + val.text, val.answer && "Last answer · " + val.answer].filter(Boolean).join("\n");
  if (id === "task") {
    return labels.task + " · " + [val.text, val.failed > 0 && val.failed + " failed", val.workers && val.workers + (val.full ? " (no place free)" : "")].filter(Boolean).join(", ");
  }
  if (id === "limits") return labels.limits + " · " + asLeft(val.full);
  if (id === "resets") return [labels.resets + " · " + val.alone.full, ...val.accounts].join("\n");
  if (id === "rate") return labels.rate + " · " + val + ". Output tokens per second of model time, over the last 10 replies.";
  const text = typeof val === "string" ? val : val.text;
  return labels[id] + " · " + text;
}

// Import /console-status.js and mount once in an empty slot under #console-shell.
// Pass {snapshot: Frame, preference: ConsolePreference, presets: StatusPreset[],
// repository?: {path, branch, dirty, added, removed, pullRequest}, now?: Date|number|string|(() => ...),
// callbacks: {change?, engine?, mode?, details?}}.
// Use validated preference JSON and the VM's ID/Name/Suggested/Layout presets.
// Without repository the frame's own console.status.repository is shown. The limits, resets and
// speed come ready from the Board; between frames only their clock moves here.
// Pass now on updates or call tick(now) from the page's shared clock (or rely on
// #t-clock) so idle boards advance the clock without an extra polling loop.
// Callbacks are capabilities: change(nextPreference) receives local edits,
// engine(anchor) and mode(anchor) open the authorized menus and return false
// when there is none, details[id](anchor) opens a read-only panel. mode is
// called only while the frame offers the change. update(options) replaces inputs on refresh,
// tick(now?) samples the supplied instant or configured clock once for both
// display and quota deadlines without a new frame, open() edits locally,
// destroy() releases the slot. The caller owns preferences, routing and Functions.
export function renderStatus(root, options) {
  const line = node("div", "cs-line");
  const info = node("div", "cs-info");
  info.hidden = true;
  info.setAttribute("role", "status");
  const editor = node("dialog", "cs-editor");
  editor.setAttribute("aria-label", "Status line");
  const header = node("div", "cs-header");
  const intro = node("div");
  intro.append(node("h2", "", "Status line"), node("p", "",
    "Choose what the line shows and in what order. Each choice is kept at once."));
  const close = button("cs-close", "×", () => editor.close());
  close.setAttribute("aria-label", "Close");
  header.append(intro, close);
  const cards = node("div", "cs-cards");
  const title = node("h3", "", "Your arrangement");
  const custom = node("small", "", "custom");
  title.append(custom);
  const current = node("div", "cs-preview");
  const list = node("ol");
  editor.append(header, cards, title, current, list);
  const dock = node("div", "cs-dock");
  dock.append(line, info);
  root.replaceChildren(dock, editor);

  // quiet: what the message box already shows. brief: the line leaves that out.
  let quiet = [], brief = false, preference, presets, callbacks, values, drag, ticked, prevSnapshot;
  let received, receivedAt; // when the frame of that time came
  let disclosed;
  const items = new Map();
  const painted = new WeakMap();
  const rows = new Map();
  const alternate = button("cs-alternate", "Engine", () => callbacks.engine?.(alternate));
  alternate.setAttribute("aria-label", "Switch engine");
  line.append(alternate);

  function dismissInfo(event) {
    if (event.key === "Escape" && !event.isComposing) hideInfo();
  }

  function hideInfo() {
    document.removeEventListener("keydown", dismissInfo, true);
    disclosed = null;
    info.hidden = true;
  }

  function writeValue(el, text) {
    const span = el.querySelector(".cs-val");
    if (span.textContent === text) return;
    if (span.firstChild) span.firstChild.data = text;
    else span.textContent = text;
  }

  // The limits and resets elements shorten before anything is given up for
  // them. The resets element depends on the limits form beside it.
  function shorten(tier) {
    const { limits, resets } = values;
    const beside = items.get("limits"), el = items.get("resets");
    if (beside) writeValue(beside, asLeft(limits[tier]));
    if (!el) return;
    const form = resetsForm(resets, beside && limits, tier);
    el.hidden = !form;
    if (!form) return;
    writeValue(el, form[tier]);
    el.className = "cs-item" + (form.tone ? " cs-" + form.tone : "");
  }

  function fit() {
    const focused = document.activeElement;
    const mode = items.get("mode");
    const width = line.clientWidth;
    const compact = on => {
      line.dataset.phone = String(on);
      mode.dataset.compact = String(on || !enabled(preference.layout).includes("mode"));
    };
    compact(false);
    line.dataset.bars = line.dataset.more = line.dataset.workers = "true";
    for (const el of items.values()) el.hidden = false;
    shorten(line.dataset.quiet === "true" ? "short" : "full");
    const turn = items.get("turn");
    if (turn) writeValue(turn, values.turn.text);
    const engine = items.get("engine");
    mode.dataset.narrow = "false";
    alternate.textContent = "Engine";
    alternate.title = "Switch engine";
    // An explicit opt-out leaves engine selection to Functions.
    alternate.hidden = !callbacks.engine || !!engine || !enabled(preference.layout).includes("engine");
    if (width > 0) {
      // The steps are the same at every width and the first that fits is
      // taken, so a narrower line never brings an item back: the speed and the
      // time go first, then the first words and the turn time, then the bars, the tokens, the changed lines and the pull request, the workers, the reset times,
      // the longer words and the second limit, then whole items by priority.
      // Only the resets element can appear on the way, when the limits beside
      // it lose their times.
      for (const id of dropOrder) {
        if (line.scrollWidth <= width) break;
        if (id === "turn") {
          if (turn) writeValue(turn, values.turn.short);
          if (line.scrollWidth <= width) break;
        } else if (id === "tokens") {
          line.dataset.bars = "false";
          if (line.scrollWidth <= width) break;
        } else if (id !== "rate" && id !== "time" && line.dataset.phone === "false") {
          const steps = [() => { line.dataset.more = "false"; }, () => { line.dataset.workers = "false"; }, () => shorten("medium"), () => compact(true), () => shorten("short")];
          if (steps.some(step => { step(); return line.scrollWidth <= width; })) break;
        }
        const el = items.get(id);
        if (!el) continue;
        el.hidden = true;
        if (id === "engine" && callbacks.engine) {
          // The switch takes the place of the element and keeps its name.
          alternate.textContent = values.engine.provider || "Engine";
          alternate.hidden = false;
        }
      }
      if (line.scrollWidth > width) {
        mode.dataset.compact = "true";
        mode.dataset.narrow = "true";
        if (!alternate.hidden) alternate.textContent = "⚙";
      }
    }
    if (disclosed?.hidden) hideInfo();
    if (line.contains(focused) && focused.hidden) {
      if (focused === alternate && engine && !engine.hidden) engine.focus();
      else if (focused === engine && !alternate.hidden) alternate.focus();
      else mode.focus();
    }
  }

  // With Auto locked nothing is left to change, once a mode is chosen.
  function modeLocked() { return values.autoLocked && values.mode !== "Mode"; }

  function populateItem(el, id, val, one = brief) {
    if (id === "mode") {
      if (val === "Mode") {
        el.append(node("span", "", val));
        return;
      }
      for (const name of ["Auto", "Manual"]) el.append(node("span", name === val ? "cs-active" : "cs-other", name));
      if (values.autoLocked) {
        el.dataset.locked = "";
        el.firstChild.append(svgIcon("cs-lock", "0 0 12 12", [["path", { d: "M2.5 5.5h7v5h-7zM4 5.500v-1.500a2 2 0 0 1 4 0v1.500", fill: "none", stroke: "currentColor", "stroke-width": "1.2", "stroke-linejoin": "round" }]]), node("i", "cs-soon", "Soon"));
        return;
      }
      delete el.dataset.locked;
      const swap = node("span", "cs-swap", "⇄");
      swap.setAttribute("aria-hidden", "true");
      el.append(swap);
      return;
    }
    if (id === "engine") {
      const chip = node("span", "cs-chip");
      if (val.provider) chip.append(node("span", "cs-provider", val.provider));
      if (val.model) chip.append(node("span", val.provider ? "cs-model" : "cs-provider", val.model));
      if (callbacks.engine) {
        chip.append(svgIcon("cs-chevron", "0 0 12 12", [
          ["path", { d: "M2 4l4 4 4-4", fill: "none", stroke: "currentColor", "stroke-width": "1.5" }]
        ]));
      }
      el.append(chip);
      return;
    }
    if (id === "path") {
      const chip = node("span", "cs-chip");
      const slash = val.lastIndexOf("/");
      if (slash >= 0 && slash < val.length - 1) {
        chip.append(node("span", "cs-dir", val.slice(0, slash + 1)), node("span", "cs-leaf", val.slice(slash + 1)));
      } else {
        chip.append(node("span", "cs-leaf", val));
      }
      el.append(chip);
      return;
    }
    if (id === "branch") {
      const chip = node("span", "cs-chip");
      chip.append(branchIcon(), node("span", "cs-branch-name", val.name));
      if (val.dirty) chip.append(node("span", "cs-dirty", "?" + val.dirty));
      if (val.added) chip.append(node("span", "cs-more cs-added", "+" + val.added));
      if (val.removed) chip.append(node("span", "cs-more cs-removed", "−" + val.removed));
      if (val.pull) chip.append(node("span", "cs-more cs-pull", "· PR #" + val.pull));
      el.append(chip);
      return;
    }
    if (id === "plan") {
      el.append(accountIcon(), node("span", "cs-val", val));
      return;
    }
    if (id === "task") {
      const tone = val.failed > 0 ? "warn" : val.done === val.total ? "ok" : "";
      if (tone) el.className += " cs-" + tone;
      el.append(node("span", "cs-sk", "task"), taskTicks(val.done, val.total, tone), node("span", "cs-val", val.text));
      if (val.workers) el.append(node("span", "cs-workers" + (val.full ? " cs-full" : ""), "· " + val.workers));
      return;
    }
    if (id === "ctx") {
      const tone = toneFor(val.pct);
      if (tone) el.className += " cs-" + tone;
      el.append(node("span", "cs-sk", "ctx"), barGauge("cs-gauge", val.pct, tone), node("span", "cs-val", val.pct + "%"));
      return;
    }
    if (id === "limits") {
      const tone = toneFor(val.peak);
      if (tone) el.className += " cs-" + tone;
      if (val.stale) el.dataset.stale = "true";
      el.append(node("span", "cs-sk", "limits"));
      if (val.peak !== null) el.append(barGauge("cs-meter", 100 - val.peak, tone));
      el.append(node("span", "cs-val", asLeft(val.full)));
      if (one && val.left) {
        const one = node("span", "cs-left");
        const share = node("b", "", val.left.pct + "%");
        share.append(node("span", "cs-more", " left"));
        one.append(node("span", "", val.left.word), barGauge("cs-meter", val.left.pct, tone), share);
        el.append(one);
      }
      return;
    }
    if (id === "resets") {
      el.append(node("span", "cs-val", val.alone.full)); // fit() picks the form
      return;
    }
    if (id === "host") {
      const cpuTone = val.cpuPct !== null ? toneFor(val.cpuPct) : "";
      const itemTone = cpuTone === "bad" ? "bad" : (val.thermalGuard || cpuTone === "warn") ? "warn" : "";
      if (itemTone) el.className += " cs-" + itemTone;
      if (val.cpuPct !== null) {
        const cpu = node("span", "cs-host-cpu" + (cpuTone ? " cs-" + cpuTone : ""));
        cpu.append(node("span", "cs-sk", "cpu"), cpuBars(val.cpuPct, cpuTone), node("span", "cs-val cs-cpu-val", val.cpuPct + "%"));
        el.append(cpu);
      }
      if (val.thermalGuard) {
        const temp = node("span", "cs-host-temp cs-warn");
        temp.append(node("span", "cs-sk", "temp"), thermoIcon(),
          node("span", "cs-val cs-temp-val", val.tempC !== null ? val.tempC + "°C" : "Thermal guard"));
        el.append(temp);
      }
      return;
    }
    el.append(node("span", "cs-val", typeof val === "string" ? val : val.text));
  }

  function createItem(id) {
    const el = node("button", "cs-item");
    el.type = "button";
    el.dataset.id = id;
    const show = () => {
      // Hover leaves focus in the composer. Observe Escape without consuming it.
      if (!disclosed) document.addEventListener("keydown", dismissInfo, true);
      disclosed = el;
      info.textContent = el.getAttribute("aria-label");
      info.hidden = false;
    };
    el.onfocus = el.onmouseenter = show;
    el.onblur = el.onmouseleave = () => { if (disclosed === el) hideInfo(); };
    el.onkeydown = dismissInfo;
    el.onclick = () => {
      const action = id === "engine" ? callbacks.engine :
        id === "mode" ? !modeLocked() && values.modeChange === "open" && callbacks.mode : callbacks.details?.[id];
      if (!action) return show();
      hideInfo();
      if (action(el) === false) show();
    };
    return el;
  }

  function menuHint(el) {
    if (callbacks.engine) el.setAttribute("aria-haspopup", "menu");
    else el.removeAttribute("aria-haspopup");
  }

  // Animate from the previous reading only. The new values and labels
  // are already in place, and the previous text takes no space in fit().
  function showChange(el, id, previous, val, oldText) {
    if (el.hidden || document.hidden || globalThis.matchMedia?.("(prefers-reduced-motion: reduce)").matches) return;
    const limits = id === "limits";
    if (limits && (previous.peak === null || val.peak === null || previous.medium === val.medium)) return;
    for (const [selector, before] of oldText) {
      if (selector === ".cs-workers" && line.dataset.workers === "false") continue;
      const current = el.querySelector(selector);
      if (!current || !before || before === current.textContent) continue;
      el.dataset.changed = "true";
      if (limits && toneFor(previous.peak) !== toneFor(val.peak)) el.dataset.crossed = "true";
      const layer = node("span", "cs-change");
      layer.dataset.before = before;
      current.replaceWith(layer);
      layer.append(current);
      const settle = () => {
        if (el.contains(layer)) {
          layer.replaceWith(current);
          delete el.dataset.changed;
          delete el.dataset.crossed;
        }
      };
      current.onanimationend = settle;
      // Not every browser has a property for this event.
      current.addEventListener("animationcancel", settle);
    }

    if (line.dataset.bars === "false") return;
    function fillFrom(fill, from) {
      const transform = "scaleX(" + from + ")";
      if (fill.style.transform !== transform) {
        fill.animate?.([{ transform }, { transform: fill.style.transform }], { duration: 400, easing: "ease-out" });
      }
    }
    if (id === "ctx" || limits) {
      fillFrom(el.querySelector(limits ? ".cs-meter" : ".cs-gauge").firstChild, (limits ? 100 - previous.peak : previous.pct) / 100);
    } else if (id === "task") {
      const lit = litTicks(previous.done, previous.total);
      Array.from(el.querySelector(".cs-ticks").children).forEach((tick, i) => fillFrom(tick.firstChild, i < lit ? 1 : 0));
    }
  }

  function paintLine(ids) {
    const focused = document.activeElement;
    const hadFocus = line.contains(focused);
    const changes = [];
    const order = (ids.includes("mode") ? ids : ["mode", ...ids]).filter(id => values[id]);
    for (const [id, el] of items) {
      if (order.includes(id)) continue;
      if (disclosed === el) hideInfo();
      line.removeChild(el);
      items.delete(id);
    }
    menuHint(alternate);
    order.forEach((id, i) => {
      const el = items.get(id) || createItem(id);
      items.set(id, el);
      if (line.children[i] !== el) line.insertBefore(el, line.children[i]);
      if (id === "engine") menuHint(el);
      if (id === "mode") {
        if (!modeLocked() && values.modeChange === "open" && callbacks.mode) el.setAttribute("aria-haspopup", "dialog");
        else el.removeAttribute("aria-haspopup");
      }
      const val = values[id];
      const label = itemLabel(id, val, values.modeChange, values.autoLocked);
      if (el.getAttribute("aria-label") !== label) {
        el.setAttribute("aria-label", label);
        if (disclosed === el) info.textContent = label;
      }
      // Compare display content, independent of frame and callback identity.
      // Labels can change alone, and fit chooses the reset form below.
      const content = id === "mode" ? [val, values.autoLocked] : id === "limits" ? [val, brief] : id === "engine" ? [val, Boolean(callbacks.engine)] :
        id === "ctx" ? val.pct : id === "tokens" ? val.text : id === "resets" ? [val.alone, val.beside] : val;
      const key = JSON.stringify(content);
      const previous = painted.get(el);
      if (previous?.key === key) return;
      painted.set(el, { key, val });
      delete el.dataset.changed;
      delete el.dataset.crossed;
      if (previous && !el.hidden && changingText[id]) {
        const oldText = changingText[id].map(selector => [selector, el.querySelector(selector)?.textContent]);
        changes.push(() => showChange(el, id, previous.val, val, oldText));
      }
      el.className = "cs-item";
      delete el.dataset.stale;
      el.replaceChildren();
      populateItem(el, id, val);
    });
    fit();
    for (const change of changes) change();
    if (hadFocus && !line.contains(document.activeElement)) {
      const next = items.get(focused.dataset.id || "engine");
      if (next && !next.hidden) next.focus();
      else if ((focused === alternate || focused.dataset.id === "engine") && !alternate.hidden) alternate.focus();
      else items.get("mode").focus();
    }
  }

  // An example is drawn by the same hand as the line itself.
  function preview(el, ids, one) {
    const parts = ids.filter(id => values[id]).flatMap(id => {
      const part = node("span", "cs-item");
      part.dataset.id = id;
      populateItem(part, id, values[id], one);
      if (id === "resets") {
        const form = resetsForm(values.resets, ids.includes("limits") && values.limits, "full");
        if (!form) return [];
        part.firstChild.textContent = form.full;
      }
      return [part];
    });
    el.replaceChildren(...(parts.length ? parts : [node("span", "", "Nothing shown")]));
  }

  function edit(layout) {
    preference = { ...preference, layout: layout.map(item => ({ ...item })) };
    paint();
    callbacks.change?.(preference);
  }

  function move(id, to) {
    const layout = preference.layout.slice();
    const from = layout.findIndex(item => item.id === id);
    if (from < 0 || to < 0 || to >= layout.length || from === to) return;
    const row = rows.get(id);
    const focus = row.contains(document.activeElement) ? document.activeElement : row.firstChild;
    layout.splice(to, 0, ...layout.splice(from, 1));
    edit(layout);
    (focus.disabled ? row.firstChild : focus).focus();
  }

  // A browser starts no drag of its own by touch. A finger held on a row takes
  // it along; a finger that moves at once scrolls the list as before.
  function fingerDrag(row, id) {
    let hold, from, held = false;
    const end = () => { clearTimeout(hold); held = false; };
    row.addEventListener("touchstart", event => {
      end();
      if (event.touches.length !== 1) return;
      from = event.touches[0];
      hold = setTimeout(() => { held = true; }, 300);
    }, { passive: true });
    row.addEventListener("touchmove", event => {
      const at = event.touches[0];
      if (!held) {
        if (Math.hypot(at.clientX - from.clientX, at.clientY - from.clientY) > 8) clearTimeout(hold);
        return;
      }
      event.preventDefault();
      const over = document.elementFromPoint(at.clientX, at.clientY)?.closest("li");
      const target = [...rows].find(([, el]) => el === over)?.[0];
      if (target && target !== id) move(id, preference.layout.findIndex(item => item.id === target));
    }, { passive: false });
    row.addEventListener("touchend", event => {
      // The finger that moved a row does not press the switch under it.
      if (held && event.cancelable) event.preventDefault();
      end();
    });
    row.addEventListener("touchcancel", end);
  }

  function createRow(id) {
    const row = node("li");
    const index = () => preference.layout.findIndex(item => item.id === id);
    row.draggable = true;
    row.ondragstart = event => {
      drag = id;
      event.dataTransfer.setData("text/plain", id);
    };
    row.ondragend = () => { drag = null; };
    row.ondragover = event => { if (drag) event.preventDefault(); };
    row.ondrop = event => {
      if (!drag) return;
      event.preventDefault();
      move(drag, index());
      drag = null;
    };
    fingerDrag(row, id);
    const toggle = button("cv-switch cs-toggle", labels[id], () => edit(preference.layout.map(item =>
      item.id === id ? { ...item, enabled: !item.enabled } : item)));
    toggle.setAttribute("role", "switch");
    toggle.append(node("i"));
    row.append(toggle);
    for (const delta of [-1, 1]) {
      const arrow = button("cs-arrow", delta < 0 ? "↑" : "↓", () => move(id, index() + delta));
      arrow.setAttribute("aria-label", "Move " + labels[id] + (delta < 0 ? " earlier" : " later"));
      row.append(arrow);
    }
    if (id === "resets") {
      const why = node("small", "", "Limits already shows this time.");
      why.hidden = true;
      row.append(why);
    }
    return row;
  }

  function paint() {
    // What the message box already says is not said twice, until the owner
    // arranges the line.
    const asked = enabled(preference.layout);
    const active = layout => enabled(layout).join();
    const suggested = presets.find(preset => preset.Suggested) || presets[0];
    const calm = layout => quiet.length > 0 && Boolean(suggested) && active(layout) === active(suggested.Layout);
    const drawn = layout => enabled(layout).filter(id => !calm(layout) || !quiet.includes(id));
    brief = calm(preference.layout);
    const ids = drawn(preference.layout);
    line.dataset.quiet = String(brief);
    paintLine(ids);
    preview(current, ids, brief);
    custom.hidden = false;
    presets.forEach((preset, i) => {
      const selected = active(preset.Layout) === asked.join();
      if (selected) custom.hidden = true;
      let card = cards.children[i];
      if (!card) {
        card = button("cs-card", "", () => edit(presets[i].Layout));
        cards.append(card);
      }
      const heading = node("span", "cs-name", preset.Name);
      if (preset.Suggested) heading.append(node("small", "", "Marshal’s pick"));
      if (selected) heading.append(node("span", "cs-check", "✓"));
      const sample = node("span", "cs-preview");
      preview(sample, drawn(preset.Layout), calm(preset.Layout));
      // The preview is not part of the name. A hint would only repeat the name,
      // over the preset above.
      card.dataset.hint = "none";
      card.setAttribute("aria-label", preset.Name + (preset.Suggested ? ", Marshal’s pick" : ""));
      card.setAttribute("aria-pressed", String(selected));
      card.replaceChildren(heading, sample);
    });
    preference.layout.forEach(({ id, enabled }, i) => {
      if (!rows.has(id)) rows.set(id, createRow(id));
      const row = rows.get(id);
      row.firstChild.setAttribute("aria-checked", String(enabled));
      row.children[1].disabled = i === 0;
      row.children[2].disabled = i === preference.layout.length - 1;
      if (id === "resets") {
        // With one account per provider the element stays empty beside Limits.
        row.children[3].hidden = !(enabled && values?.resets && ids.includes("limits") &&
          !resetsForm(values.resets, values.limits, "full"));
      }
      if (list.children[i] !== row) list.insertBefore(row, list.children[i] || null);
    });
  }

  function update(next) {
    options = next;
    ({ preference, presets, callbacks = {}, quiet = [] } = next);
    const sameFrame = next.snapshot === prevSnapshot;
    if ("now" in next || "clock" in next || !sameFrame) ticked = undefined;
    prevSnapshot = next.snapshot;
    const source = next.now ?? next.clock, now = typeof source === "function" ? source() : source;
    if (received === undefined || next.snapshot?.now !== receivedAt) {
      receivedAt = next.snapshot?.now;
      received = timestamp(now);
    }
    values = readings(next, now, ticked, received);
    paint();
  }

  function tick(now) {
    const next = readings(options, now, undefined, received);
    if (now !== undefined) ticked = next.time;
    if (JSON.stringify(next) === JSON.stringify(values)) return;
    values = next;
    paint();
  }

  // The editor closes at once, whoever closes it. A picture of it, which nobody
  // can reach, slides away before the next paint shows it gone.
  let ghost;
  function leave() {
    ghost?.remove();
    if (editor.open || document.hidden || typeof editor.animate !== "function" || !root.getClientRects().length ||
      matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    const picture = ghost = editor.cloneNode(true);
    picture.classList.add("cs-ghost");
    picture.inert = true;
    picture.setAttribute("aria-hidden", "true");
    editor.after(picture);
    picture.scrollTop = scrolled;
    picture.animate({ transform: ["none", "translateX(100%)"] }, { duration: 180, easing: "cubic-bezier(.25,1,.5,1)", fill: "forwards" })
      .onfinish = () => picture.remove();
  }
  // A closed dialog no longer knows how far it was scrolled.
  let scrolled = 0;
  editor.onscroll = () => { scrolled = editor.scrollTop; };
  const closing = typeof MutationObserver === "function" ? new MutationObserver(leave) : null;
  closing?.observe(editor, { attributes: true, attributeFilter: ["open"] });

  update(options);
  const resize = new ResizeObserver(fit);
  resize.observe(line);
  return {
    update,
    tick,
    // Functions can use this action even with the engine segment off.
    switchEngine(anchor) { callbacks.engine?.(anchor); },
    open() { editor.showModal(); scrolled = editor.scrollTop; close.focus(); },
    destroy() { hideInfo(); resize.disconnect(); closing?.disconnect(); editor.close(); root.replaceChildren(); }
  };
}
