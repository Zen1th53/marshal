const labels = {
  mode: "Mode", engine: "Engine and model", path: "Folder", branch: "Branch and dirty count",
  plan: "Account plan", task: "Task progress", ctx: "Context gauge", tokens: "Tokens",
  limits: "Limits", host: "CPU and temperature", time: "Time"
};
const dropOrder = ["time", "tokens", "plan", "path", "branch", "ctx", "task", "limits", "engine", "host"];
const enabled = layout => layout.filter(item => item.enabled).map(item => item.id);
const count = n => Number.isSafeInteger(n) && n >= 0;
const percent = n => count(n) && n <= 100;

function readings(frame, repository) {
  const { mode, status = {} } = frame.console || {};
  const { tasks, tokens, contextPct, thermalGuard, limitsStale } = status;
  const { cpuPct, tempC } = frame.system || {};
  const { provider, model, modelDefault, weeklyPct, limit5hPct, inUse } = frame.marshal || {};
  const accounts = frame.limits?.filter(entry => provider && entry.provider === provider) || [];
  const account = accounts.find(entry => entry.dispatch) || accounts[0];
  const modelLabel = modelDefault ? (model ? model + " (default)" : "default (model unknown)") : model;
  const host = [];
  if (percent(cpuPct) && (inUse || frame.console?.run === "working" || thermalGuard)) host.push("cpu " + cpuPct + "%");
  if (thermalGuard) host.push(count(tempC) ? tempC + "°C" : "Thermal guard");
  const limits = [];
  if (percent(limit5hPct)) limits.push("5h " + limit5hPct + "%");
  if (percent(weeklyPct)) limits.push("wk " + weeklyPct + "%");
  if (limits.length && (limitsStale || account?.stale)) limits.push("stale");
  const clock = (frame.top?.clock || frame.now)?.match(/T(\d\d:\d\d):/);
  return {
    mode: mode === "auto" ? "Auto" : mode === "manual" ? "Manual" : "Mode",
    engine: [provider, modelLabel].filter(Boolean).join(" "),
    path: repository?.path,
    branch: repository?.branch && repository.branch + (count(repository.dirty) ? " ?" + repository.dirty : ""),
    plan: account?.plan,
    task: tasks?.total > 0 && count(tasks.done) && tasks.done <= tasks.total && tasks.done + "/" + tasks.total,
    ctx: percent(contextPct) && "ctx " + contextPct + "%",
    tokens: count(tokens) && String(tokens),
    limits: limits.join(" "),
    host: host.join(" "),
    time: clock?.[1]
  };
}

function node(tag, className, text) {
  const el = document.createElement(tag);
  if (className) el.className = className;
  if (text) el.textContent = text;
  return el;
}

function button(className, text, action) {
  const el = node("button", className, text);
  el.type = "button";
  el.onclick = action;
  return el;
}

// Import /console-status.js and mount once in an empty slot under #console-shell.
// Pass {snapshot: Frame, preference: ConsolePreference, presets: StatusPreset[],
// repository?: {path, branch, dirty}, callbacks: {change?, engine?, details?}}.
// Use validated preference JSON and the VM's ID/Name/Suggested/Layout presets.
// Only pass display-safe repository data when available. Callbacks are capabilities:
// change(nextPreference) receives local edits, engine(anchor) opens the authorized
// menu, details[id](anchor) opens a read-only panel. No callback changes goal mode.
// update(options) replaces all inputs on refresh. open() edits locally, destroy()
// releases the slot. The caller owns preferences, routing and Functions access.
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

  let preference, presets, callbacks, values, drag;
  const items = new Map();
  const rows = new Map();
  const alternate = button("cs-alternate", "Engine", () => callbacks.engine?.(alternate));
  alternate.setAttribute("aria-label", "Switch engine");

  function fit() {
    const focused = document.activeElement;
    const mode = items.get("mode");
    mode.dataset.compact = String(!enabled(preference.layout).includes("mode"));
    for (const el of items.values()) el.hidden = false;
    const engine = items.get("engine");
    alternate.hidden = !callbacks.engine || !!engine;
    for (const id of dropOrder) {
      if (line.scrollWidth <= line.clientWidth) break;
      const el = items.get(id);
      if (!el) continue;
      el.hidden = true;
      if (id === "engine" && callbacks.engine) alternate.hidden = false;
    }
    if (line.scrollWidth > line.clientWidth) mode.dataset.compact = "true";
    if (line.contains(focused) && focused.hidden) {
      (focused === alternate ? engine : focused === engine && !alternate.hidden ? alternate : mode).focus();
    }
  }

  function paintLine(ids) {
    const focused = document.activeElement;
    const hadFocus = line.contains(focused);
    info.hidden = true;
    items.clear();
    const order = ids.includes("mode") ? ids : ["mode", ...ids];
    for (const id of order) {
      const text = values[id];
      if (!text) continue;
      const el = node("button", "cs-item");
      el.type = "button";
      el.dataset.id = id;
      const label = id === "mode" ? (text === "Mode" ? "Mode unavailable" :
        text + " is fixed for this goal. Choose a mode at the next goal.") :
        (id === "limits" ? "Limits remaining" : labels[id]) + " · " + text;
      el.setAttribute("aria-label", label);
      const show = () => { info.textContent = label; info.hidden = false; };
      const hide = () => { info.hidden = true; };
      el.onfocus = el.onmouseenter = show;
      el.onblur = el.onmouseleave = hide;
      el.onkeydown = event => { if (event.key === "Escape") hide(); };
      el.onclick = () => {
        const action = id === "engine" ? callbacks.engine : callbacks.details?.[id];
        if (!action || id === "mode") return show();
        hide();
        action(el);
      };
      if (id === "mode" && text !== "Mode") {
        for (const name of ["Auto", "Manual"]) el.append(node("span", name === text ? "cs-active" : "cs-other", name));
        el.append(node("span", "cs-swap", "⇄"));
      } else {
        if (id === "ctx") {
          const gauge = node("progress");
          gauge.max = 100;
          gauge.value = options.snapshot.console.status.contextPct;
          el.append(gauge);
        }
        el.append(node("span", "", text));
      }
      items.set(id, el);
    }
    line.replaceChildren(...items.values(), alternate);
    fit();
    if (hadFocus) {
      const next = items.get(focused.dataset.id || "engine");
      if (next && !next.hidden) next.focus();
      else if ((focused === alternate || focused.dataset.id === "engine") && !alternate.hidden) alternate.focus();
      else items.get("mode").focus();
    }
  }

  function sampleText(id) {
    const { tasks, contextPct, tokens } = options.snapshot.console?.status || {};
    if (id === "task") {
      const done = Math.round(5 * tasks.done / tasks.total);
      return values.task + " " + "█".repeat(done) + "░".repeat(5 - done);
    }
    if (id === "ctx") {
      const used = Math.round(6 * contextPct / 100);
      return "━".repeat(used) + contextPct + "%" + "━".repeat(6 - used);
    }
    if (id === "tokens" && tokens >= 1000 && tokens % 1000 === 0) return tokens / 1000 + "K";
    if (id === "mode" && values.mode !== "Mode") return values.mode.toLowerCase();
    return values[id];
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
    values = readings(next.snapshot, next.repository);
    paint();
  }

  update(options);
  const resize = new ResizeObserver(fit);
  resize.observe(line);
  return {
    update,
    open() { editor.showModal(); close.focus(); },
    destroy() { resize.disconnect(); editor.close(); root.replaceChildren(); }
  };
}
