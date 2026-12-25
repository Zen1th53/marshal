import { engineName, modelName } from "./console-engines.js";

const labels = {
  engine: "Engine and model", path: "Folder", branch: "Branch and changed files",
  workers: "At work", ctx: "Context gauge", tokens: "Tokens of the last reply",
  limits: "Limits", resets: "Limits come back", rate: "Speed of the last reply", turn: "Turn time", time: "Time"
};
const dropOrder = ["rate", "time", "turn", "tokens", "path", "branch", "ctx", "workers", "resets", "limits", "engine"];
const changing = ["ctx", "tokens", "limits"]; // whose figure shows that it moved
const svgNS = "http://www.w3.org/2000/svg";
const count = n => Number.isSafeInteger(n) && n >= 0;
const percent = n => count(n) && n <= 100;
const pad2 = n => String(n).padStart(2, "0");
const toneFor = pct => pct >= 90 ? "bad" : pct >= 75 ? "warn" : "";

const formatClock = date => pad2(date.getHours()) + ":" + pad2(date.getMinutes());

// 812, 12.3k, 200k, 1.2M.
function shortCount(n) {
  if (n < 1000) return String(n);
  const [size, unit] = n < 999950 ? [n / 1e3, "k"] : [n / 1e6, "M"];
  return size.toFixed(1).replace(/\.0$/, "") + unit;
}

// The time until end as the server writes it: whole units, rounded down.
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
  return short;
}

// The server writes what is used. The page says what is left, everywhere.
const asLeft = text => text.replace(/(\d+)% used/g, (_, used) => Math.max(0, 100 - used) + "% left");

// text with its countdown to end, written at sent, moved on to now.
function countdown(text, end, sent, now) {
  if (!Number.isFinite(end) || !Number.isFinite(sent)) return text;
  const was = left(end, sent), is = left(end, now);
  return text.includes("(" + was + ")") ? text.replace("(" + was + ")", "(" + is + ")") : text.replace(" " + was, " " + is);
}

// The server writes the limits and resets texts, and sends no frame because a
// minute passed. In between the page moves the countdowns, ages the reading
// and takes back a figure whose reset has come: that is no fresh limit until
// the provider reports again.
function liveLimits(limits, sent, now, aged) {
  if (!limits?.full) return null;
  const stale = Boolean(limits.stale || aged);
  const mark = text => text.replace(/ stale$/, "") + (stale ? " stale" : "");
  const full = limits.full.replace(/ stale$/, "");
  // An engine without the two usual windows names the one it has.
  const own = limits.name || "", week = own ? -1 : full.search(/\bwk /);
  // Each window apart: both can have the same time left.
  const windows = [
    [own || "5h", week < 0 ? full : full.slice(0, week).replace(/ · $/, ""), limits.reset5h],
    ["wk", week < 0 ? "" : full.slice(week), limits.resetWk]
  ].filter(([, text]) => text).map(([name, text, at]) => {
    const end = Date.parse(at);
    const used = text.match(/(\d+)% used/);
    if (end <= now || !used) {
      const awaiting = (name === "wk" ? "week" : name) + " reset, no new figure yet";
      return { full: awaiting, brief: awaiting, used: -1, passed: end <= now };
    }
    return { full: countdown(text, end, sent, now), brief: name + " " + used[0], used: Number(used[1]), timed: end > now };
  });
  const tighter = windows.reduce((a, b) => b.used > a.used ? b : a);
  const passed = windows.some(w => w.passed);
  return {
    full: mark(windows.map(w => w.full).join(" · ")),
    medium: mark(passed ? windows.map(w => w.brief).join(" · ") : limits.medium),
    short: mark(passed ? tighter.brief : limits.short),
    timed: windows.some(w => w.timed),
    peak: tighter.used < 0 ? null : tighter.used,
    stale
  };
}

function liveResets(resets, sent, now, aged) {
  const end = Date.parse(resets?.at);
  // An old reading says nothing about an only account's reset.
  if (!resets?.full || end <= now || aged && resets.full.startsWith("resets ")) return null;
  const move = text => countdown(text, end, sent, now);
  return { full: move(resets.full), medium: move(resets.medium), short: move(resets.short) };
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
      back <= now ? "has reset, no new figure yet" :
      "limit reached" + (back > now ? " · back " + resetClock(back, now) + " (" + left(back, now) + ")" : "");
    return room.name + " · " + state;
  });
}

function readings({ snapshot: frame, repository, lost }, now, received) {
  const { status = {} } = frame?.console || {};
  const { tokens, contextPct, rate } = status;
  const { provider, model, effort, contextUsed, contextWindow } = frame?.marshal || {};
  const accounts = frame?.limits?.filter(entry => provider && entry.provider === provider) || [];
  const account = accounts.find(entry => entry.dispatch) || accounts[0];
  const modelLabel = [modelName(model), modelName(model) && effort].filter(Boolean).join(" · ");
  // The second of two models stands behind the lead.
  const second = frame?.marshal?.second, besides = second ? [modelName(second.model), second.effort].filter(Boolean).join(" · ") : "", beside = second ? "+ " + engineName(second.provider) : "";
  const engineText = [engineName(provider), modelLabel, beside, besides].filter(Boolean).join(" ");

  const figure = n => count(n) ? n : 0;
  const dirty = figure(repository?.dirty), added = figure(repository?.added), removed = figure(repository?.removed), pull = figure(repository?.pullRequest);

  // Match the quota deadline even when there is no new frame.
  const aged = now - Date.parse(account?.asOf) >= (account?.freshForSec || 1800) * 1000;
  const sent = Date.parse(frame?.now);
  const resets = liveResets(status.resets, sent, now, aged);

  return {
    engine: engineText ? { provider: engineName(provider), model: modelLabel, ...(second && { second: beside, besides, both: engineName(provider) + " + " + engineName(second.provider) }), text: engineText } : null,
    path: repository?.path || "",
    branch: repository?.branch ? { name: repository.branch, dirty, added, removed, pull } : null,
    workers: status.workers > 0 ? status.workers + " at work" : "",
    ctx: percent(contextPct) ? {
      pct: contextPct,
      detail: contextUsed > 0 && contextWindow > 0 ? shortCount(contextUsed) + " of " + shortCount(contextWindow) + " tokens" : ""
    } : null,
    tokens: count(tokens) && tokens > 0 ? shortCount(tokens) + " tokens" : "",
    limits: liveLimits(status.limits, sent, now, aged),
    resets: resets && { ...resets, accounts: accountLines(frame, now) },
    turn: turnReading(status.turn, sent, lost ? Math.min(now, lost) : now, received) || "",
    rate: count(rate) ? (rate || "<1") + " tokens/s" : "",
    time: formatClock(new Date(now))
  };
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

function branchIcon() {
  return svgIcon("cs-ic cs-br-ic", "0 0 16 16", [
    ["path", { d: "M4.5 3.5v9M4.5 9.5c3.5 0 6-1.5 6-4.5", fill: "none", stroke: "currentColor", "stroke-width": "1.4", "stroke-linecap": "round" }],
    ["circle", { cx: "4.5", cy: "3.5", r: "1.5", fill: "currentColor" }],
    ["circle", { cx: "10.5", cy: "5", r: "1.5", fill: "currentColor" }],
    ["circle", { cx: "4.5", cy: "12.5", r: "1.5", fill: "currentColor" }]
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

function branchLabel(val) {
  const files = val.dirty && val.dirty + (val.dirty === 1 ? " changed file" : " changed files");
  const lines = (val.added || val.removed) && "lines +" + val.added + " −" + val.removed + " since the last commit";
  return ["Branch · " + val.name, files, lines, val.pull && "open pull request #" + val.pull].filter(Boolean).join(" · ");
}

function itemLabel(id, val) {
  if (id === "ctx") return [labels.ctx, val.pct + "% used", val.detail].filter(Boolean).join(" · ");
  if (id === "branch") return branchLabel(val);
  if (id === "limits") return labels.limits + " · " + asLeft(val.full);
  if (id === "resets") return [labels.resets + " · " + val.full, ...val.accounts].join("\n");
  if (id === "rate") return labels.rate + " · " + val;
  const text = typeof val === "string" ? val : val.text;
  return labels[id] + " · " + text;
}

// renderStatus draws the line into an empty slot. options: snapshot, the frame;
// repository {path, branch, dirty, added, removed, pullRequest}; layout, the IDs of what
// stands on the line, in order; lost, when the connection went; now(), the clock.
// engine() opens the model window and returns false when there is none. Between frames
// tick() moves the clocks.
export function renderStatus(root, options) {
  const line = node("div", "cs-line");
  const info = node("div", "cs-info");
  info.hidden = true;
  info.setAttribute("role", "status");
  const dock = node("div", "cs-dock");
  dock.append(line, info);
  root.replaceChildren(dock);

  let values;
  let received, receivedAt; // when the frame of that time came
  let disclosed;
  const items = new Map();
  const painted = new WeakMap();
  const alternate = node("button", "cs-alternate", "Engine");
  alternate.type = "button";
  alternate.onclick = () => options.engine();
  alternate.setAttribute("aria-label", "Switch engine");
  alternate.setAttribute("aria-haspopup", "menu");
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
  // them. Beside limits that show their times the resets have no more to say.
  function shorten(tier) {
    const { limits, resets } = values;
    const beside = items.get("limits"), el = items.get("resets");
    if (beside) writeValue(beside, asLeft(limits[tier]));
    if (!el) return;
    el.hidden = !!beside && limits.timed && tier === "full";
    if (!el.hidden) writeValue(el, resets[tier]);
  }

  function fit() {
    const focused = document.activeElement;
    const width = line.clientWidth;
    const compact = on => { line.dataset.phone = String(on); };
    compact(false);
    line.dataset.bars = line.dataset.more = "true";
    for (const el of items.values()) el.hidden = false;
    shorten("full");
    const engine = items.get("engine");
    alternate.textContent = "Engine";
    alternate.title = "Switch engine";
    // An explicit opt-out leaves engine selection to Functions.
    alternate.hidden = !!engine || !options.layout.includes("engine");
    if (width > 0) {
      // The steps are the same at every width and the first that fits is
      // taken, so a narrower line never brings an item back: the speed and the
      // time go first, then the turn time, then the bars, the tokens, the changed lines and the pull request, the reset times,
      // the longer words and the second limit, then whole items by priority.
      // Only the resets element can appear on the way, when the limits beside
      // it lose their times.
      for (const id of dropOrder) {
        if (line.scrollWidth <= width) break;
        if (id === "tokens") {
          line.dataset.bars = "false";
          if (line.scrollWidth <= width) break;
        } else if (!["rate", "time", "turn"].includes(id) && line.dataset.phone === "false") {
          const steps = [() => { line.dataset.more = "false"; }, () => shorten("medium"), () => compact(true), () => shorten("short")];
          if (steps.some(step => { step(); return line.scrollWidth <= width; })) break;
        }
        const el = items.get(id);
        if (!el) continue;
        el.hidden = true;
        if (id === "engine") {
          // The switch takes the place of the element and keeps its name.
          alternate.textContent = values.engine.both || values.engine.provider || "Engine";
          alternate.hidden = false;
        }
      }
      if (line.scrollWidth > width && !alternate.hidden) alternate.textContent = "⚙";
    }
    if (disclosed?.hidden) hideInfo();
    if (line.contains(focused) && focused.hidden) {
      if (focused === alternate && engine && !engine.hidden) engine.focus();
      else if (focused === engine && !alternate.hidden) alternate.focus();
    }
  }

  function populateItem(el, id, val) {
    if (id === "engine") {
      const chip = node("span", "cs-chip");
      if (val.provider) chip.append(node("span", "cs-provider", val.provider));
      if (val.model) chip.append(node("span", val.provider ? "cs-model" : "cs-provider", val.model));
      if (val.second) {
        const second = node("span", "cs-second", val.second);
        if (val.besides) second.append(node("span", "cs-besides", " " + val.besides));
        chip.append(second);
      }
      chip.append(svgIcon("cs-chevron", "0 0 12 12", [
        ["path", { d: "M2 4l4 4 4-4", fill: "none", stroke: "currentColor", "stroke-width": "1.5" }]
      ]));
      el.append(chip);
      return;
    }
    if (id === "path") {
      const chip = node("span", "cs-chip");
      const end = val.lastIndexOf("/");
      if (end >= 0 && end < val.length - 1) {
        chip.append(node("span", "cs-dir", val.slice(0, end + 1)), node("span", "cs-leaf", val.slice(end + 1)));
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
      return;
    }
    el.append(node("span", "cs-val", typeof val === "string" ? val : val.full)); // fit() picks the form of the resets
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
      if (id !== "engine") return show();
      hideInfo();
      if (options.engine() === false) show();
    };
    return el;
  }

  // Animate from the previous reading only. The new values and labels
  // are already in place, and the previous text takes no space in fit().
  function showChange(el, id, previous, val, before) {
    if (el.hidden || document.hidden || globalThis.matchMedia?.("(prefers-reduced-motion: reduce)").matches) return;
    const limits = id === "limits";
    if (limits && (previous.peak === null || val.peak === null || previous.medium === val.medium)) return;
    const current = el.querySelector(".cs-val");
    if (before && before !== current.textContent) {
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
    }
  }

  function paintLine(ids) {
    const focused = document.activeElement;
    const hadFocus = line.contains(focused);
    const changes = [];
    const order = ids.filter(id => labels[id] && values[id]);
    for (const [id, el] of items) {
      if (order.includes(id)) continue;
      if (disclosed === el) hideInfo();
      line.removeChild(el);
      items.delete(id);
    }
    order.forEach((id, i) => {
      const el = items.get(id) || createItem(id);
      items.set(id, el);
      if (line.children[i] !== el) line.insertBefore(el, line.children[i]);
      if (id === "engine") el.setAttribute("aria-haspopup", "menu");
      const val = values[id];
      const label = itemLabel(id, val);
      if (el.getAttribute("aria-label") !== label) {
        el.setAttribute("aria-label", label);
        if (disclosed === el) info.textContent = label;
      }
      // Labels can change alone, and fit chooses the reset form below.
      const key = JSON.stringify(id === "ctx" ? val.pct : id === "resets" ? val.full : val);
      const previous = painted.get(el);
      if (previous?.key === key) return;
      painted.set(el, { key, val });
      delete el.dataset.changed;
      delete el.dataset.crossed;
      if (previous && !el.hidden && changing.includes(id)) {
        const before = el.querySelector(".cs-val")?.textContent;
        changes.push(() => showChange(el, id, previous.val, val, before));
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
    }
  }

  function update(next) {
    options = next;
    const now = options.now();
    if (received === undefined || next.snapshot?.now !== receivedAt) {
      receivedAt = next.snapshot?.now;
      received = now;
    }
    values = readings(options, now, received);
    paintLine(options.layout);
  }

  function tick() {
    const next = readings(options, options.now(), received);
    if (JSON.stringify(next) === JSON.stringify(values)) return;
    values = next;
    paintLine(options.layout);
  }

  update(options);
  const resize = new ResizeObserver(fit);
  resize.observe(line);
  return {
    update,
    tick,
    destroy() { hideInfo(); resize.disconnect(); root.replaceChildren(); }
  };
}
