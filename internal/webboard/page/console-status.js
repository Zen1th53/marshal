const labels = {
  mode: "Mode", engine: "Engine and model", path: "Folder", branch: "Branch and dirty count",
  plan: "Account plan", task: "Task progress", ctx: "Context gauge", tokens: "Tokens",
  limits: "Limits", host: "CPU and temperature", time: "Time"
};
const dropOrder = ["time", "tokens", "plan", "path", "branch", "ctx", "task", "limits", "engine", "host"];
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

function readings(options, source = options.now ?? options.clock, fallback) {
  const { snapshot: frame, repository } = options;
  const instant = typeof source === "function" ? source() : source;
  const clock = source === undefined ? displayClock(frame, fallback) : formatClock(instant);
  const now = timestamp(instant);
  const { mode, status = {} } = frame?.console || {};
  const { tasks, tokens, contextPct, limitsStale } = status;
  const { cpuPct, tempC } = frame?.system || {};
  const thermalGuard = Boolean(status.thermalGuard || frame?.system?.thermalGuard);
  const { provider, model, modelDefault, weeklyPct, limit5hPct } = frame?.marshal || {};
  const accounts = frame?.limits?.filter(entry => provider && entry.provider === provider) || [];
  const account = accounts.find(entry => entry.dispatch) || accounts[0];
  const modelLabel = modelDefault ? (model ? model + " (default)" : "default (model unknown)") : (model || "");
  const engineText = [provider, modelLabel].filter(Boolean).join(" ");

  const dirty = count(repository?.dirty) && repository.dirty > 0 ? repository.dirty : 0;
  const branchText = repository?.branch ? repository.branch + (dirty ? " ?" + dirty : "") : "";

  const taskValid = tasks?.total > 0 && count(tasks.done) && tasks.done <= tasks.total;
  const taskFailed = count(tasks?.failed) ? tasks.failed : 0;

  // Limits rows also include worker models. Only the planner projection
  // can advance a headline, even if another bucket has the same percentage.
  function used(left, resets) {
    if (!percent(left)) return null;
    for (const reset of resets || []) {
      if (Date.parse(reset.at) <= now && percent(reset.percentLeft)) left = reset.percentLeft;
    }
    return 100 - left;
  }
  const used5h = used(limit5hPct, frame?.marshal?.limit5hResets);
  const usedWk = used(weeklyPct, frame?.marshal?.weeklyResets);
  // Match the Board quota deadline even when there is no new frame.
  const stale = Boolean(limitsStale || account?.stale || account?.err ||
    now - Date.parse(account?.asOf) >= (account?.freshForSec || 1800) * 1000);
  const limitParts = [];
  if (used5h !== null) limitParts.push("5h " + used5h + "% used");
  if (usedWk !== null) limitParts.push("wk " + usedWk + "% used");
  const limitText = limitParts.length ? limitParts.join(" · ") + (stale ? " stale" : "") : "";
  const limitPeak = limitParts.length ? Math.max(used5h ?? -1, usedWk ?? -1) : null;

  const showCpu = percent(cpuPct) && Boolean(frame?.console?.run === "working" || thermalGuard);
  const hostParts = [];
  if (showCpu) hostParts.push("cpu " + cpuPct + "%");
  if (thermalGuard) hostParts.push(count(tempC) ? tempC + "°C" : "Thermal guard");

  return {
    mode: mode === "auto" ? "Auto" : mode === "manual" ? "Manual" : "Mode",
    engine: engineText ? { provider: provider || "", model: modelLabel, text: engineText } : null,
    path: repository?.path || "",
    branch: branchText ? { name: repository.branch, dirty, text: branchText } : null,
    plan: account?.plan || "",
    modeChange: workModeChange(frame),
    task: taskValid ? {
      done: tasks.done,
      total: tasks.total,
      failed: taskFailed,
      text: tasks.done + "/" + tasks.total
    } : null,
    ctx: percent(contextPct) ? { pct: contextPct, text: "ctx " + contextPct + "%" } : null,
    tokens: count(tokens) ? { count: tokens, text: String(tokens) } : null,
    limits: limitText ? {
      used5h,
      usedWk,
      peak: limitPeak,
      // The tighter window, for the compact line.
      short: (used5h !== null && used5h === limitPeak ? "5h " : "wk ") + limitPeak + "% used" + (stale ? " stale" : ""),
      stale,
      text: limitText
    } : null,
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
  fill.style.width = pct + "%";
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
    ticks.append(node("i", i < lit ? "cs-tick cs-on" : "cs-tick"));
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

function itemLabel(id, val, change) {
  if (id === "mode") {
    if (val === "Mode") return change === "open" ? "Choose Auto or Manual" : "Mode unavailable";
    return val + (change === "open" ? ". You can change the mode now; it stays fixed once a goal starts." :
      change === "locked" ? " is fixed for this goal. Finish or close it to choose a mode for the next goal." :
      ". The mode is fixed during a goal and can change between goals.");
  }
  if (id === "ctx") return labels.ctx + " · " + val.pct + "% used";
  if (id === "task" && val.failed > 0) return labels.task + " · " + val.text + ", " + val.failed + " failed";
  const text = typeof val === "string" ? val : val.text;
  return labels[id] + " · " + text;
}

// Import /console-status.js and mount once in an empty slot under #console-shell.
// Pass {snapshot: Frame, preference: ConsolePreference, presets: StatusPreset[],
// repository?: {path, branch, dirty}, now?: Date|number|string|(() => ...),
// callbacks: {change?, engine?, mode?, details?}}.
// Use validated preference JSON and the VM's ID/Name/Suggested/Layout presets.
// Only pass display-safe repository data when available. Quota values from the VM
// are remaining percentages and are converted to unambiguous % used everywhere.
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
    "One line. Choose what it shows and in what order. Marshal suggests an arrangement, and yours always wins."));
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

  let preference, presets, callbacks, values, drag, ticked, prevSnapshot;
  let disclosed;
  const items = new Map();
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

  function fit() {
    const focused = document.activeElement;
    const mode = items.get("mode");
    const width = line.clientWidth;
    const compact = on => {
      line.dataset.phone = String(on);
      mode.dataset.compact = String(on || !enabled(preference.layout).includes("mode"));
    };
    compact(false);
    line.dataset.bars = "true";
    for (const el of items.values()) el.hidden = false;
    const engine = items.get("engine");
    mode.dataset.narrow = "false";
    alternate.textContent = "Engine";
    alternate.title = "Switch engine";
    // An explicit opt-out leaves engine selection to Functions.
    alternate.hidden = !callbacks.engine || !!engine || !enabled(preference.layout).includes("engine");
    if (width > 0) {
      // Each step is narrower than the one before, so a narrower line never
      // brings an item back: the time goes first, then the bars, the tokens
      // and the longer words, then whole items by priority.
      for (const id of dropOrder) {
        if (line.scrollWidth <= width) break;
        if (id === "tokens") {
          line.dataset.bars = "false";
          if (line.scrollWidth <= width) break;
        } else if (id !== "time" && line.dataset.phone === "false") {
          compact(true);
          if (line.scrollWidth <= width) break;
        }
        const el = items.get(id);
        if (!el) continue;
        el.hidden = true;
        if (id === "engine" && callbacks.engine) alternate.hidden = false;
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

  function populateItem(el, id, val) {
    if (id === "mode") {
      if (val === "Mode") {
        el.append(node("span", "", val));
        return;
      }
      for (const name of ["Auto", "Manual"]) el.append(node("span", name === val ? "cs-active" : "cs-other", name));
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
      el.append(node("span", "cs-sk", "limits"), barGauge("cs-meter", val.peak, tone), node("span", "cs-val", val.text),
        node("span", "cs-short", val.short));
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
        id === "mode" ? values.modeChange === "open" && callbacks.mode : callbacks.details?.[id];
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

  function paintLine(ids) {
    const focused = document.activeElement;
    const hadFocus = line.contains(focused);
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
        if (values.modeChange === "open" && callbacks.mode) el.setAttribute("aria-haspopup", "dialog");
        else el.removeAttribute("aria-haspopup");
      }
      const label = itemLabel(id, values[id], values.modeChange);
      el.setAttribute("aria-label", label);
      if (disclosed === el) info.textContent = label;
      el.className = "cs-item";
      delete el.dataset.stale;
      el.replaceChildren();
      populateItem(el, id, values[id]);
    });
    fit();
    if (hadFocus && !line.contains(document.activeElement)) {
      const next = items.get(focused.dataset.id || "engine");
      if (next && !next.hidden) next.focus();
      else if ((focused === alternate || focused.dataset.id === "engine") && !alternate.hidden) alternate.focus();
      else items.get("mode").focus();
    }
  }

  function sampleText(id) {
    const val = values[id];
    if (!val) return "";
    if (id === "task") {
      const totalTicks = Math.min(val.total, 5);
      const lit = litTicks(val.done, val.total);
      return val.text + " " + "█".repeat(lit) + "░".repeat(totalTicks - lit);
    }
    if (id === "ctx") {
      const used = Math.round(6 * val.pct / 100);
      return "━".repeat(used) + val.pct + "%" + "━".repeat(6 - used);
    }
    if (id === "tokens") {
      return val.count >= 1000 && val.count % 1000 === 0 ? val.count / 1000 + "K" : val.text;
    }
    if (id === "mode" && val !== "Mode") return val.toLowerCase();
    return typeof val === "string" ? val : val.text;
  }

  function preview(el, ids) {
    const parts = ids.filter(id => values[id]).map(id => node("span", "", sampleText(id)));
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
    const toggle = button("cs-toggle", labels[id], () => edit(preference.layout.map(item =>
      item.id === id ? { ...item, enabled: !item.enabled } : item)));
    toggle.setAttribute("role", "switch");
    row.append(toggle);
    for (const delta of [-1, 1]) {
      const arrow = button("cs-arrow", delta < 0 ? "↑" : "↓", () => move(id, index() + delta));
      arrow.setAttribute("aria-label", "Move " + labels[id] + (delta < 0 ? " earlier" : " later"));
      row.append(arrow);
    }
    return row;
  }

  function paint() {
    const ids = enabled(preference.layout);
    paintLine(ids);
    preview(current, ids);
    custom.hidden = false;
    presets.forEach((preset, i) => {
      const active = enabled(preset.Layout);
      const selected = active.join() === ids.join();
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
      preview(sample, active);
      card.setAttribute("aria-pressed", String(selected));
      card.replaceChildren(heading, sample);
    });
    preference.layout.forEach(({ id, enabled }, i) => {
      if (!rows.has(id)) rows.set(id, createRow(id));
      const row = rows.get(id);
      row.firstChild.setAttribute("aria-checked", String(enabled));
      row.children[1].disabled = i === 0;
      row.children[2].disabled = i === preference.layout.length - 1;
      if (list.children[i] !== row) list.insertBefore(row, list.children[i] || null);
    });
  }

  function update(next) {
    options = next;
    ({ preference, presets, callbacks = {} } = next);
    const sameFrame = next.snapshot === prevSnapshot;
    if ("now" in next || "clock" in next || !sameFrame) ticked = undefined;
    prevSnapshot = next.snapshot;
    values = readings(next, undefined, ticked);
    paint();
  }

  function tick(now) {
    const next = readings(options, now);
    if (now !== undefined) ticked = next.time;
    if (next.time === values.time && next.limits?.text === values.limits?.text) return;
    values = next;
    paint();
  }

  update(options);
  const resize = new ResizeObserver(fit);
  resize.observe(line);
  return {
    update,
    tick,
    // Functions can use this action even with the engine segment off.
    switchEngine(anchor) { callbacks.engine?.(anchor); },
    open() { editor.showModal(); close.focus(); },
    destroy() { hideInfo(); resize.disconnect(); editor.close(); root.replaceChildren(); }
  };
}
