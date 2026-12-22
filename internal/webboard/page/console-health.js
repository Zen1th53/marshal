// Mount in a dedicated slot under #console-shell with renderHealth(slot,
// {view, frame, now, previewTeam, refreshLimits}). Pass update(frame, now)
// on snapshot changes, vitals(eventData, receivedAt) on existing parsed
// vitals events and tick(now) from the shared clock. Times are epoch ms.
// Destroy on leaving the view. Only supply callbacks the controller supports.
// previewTeam(capability, button, status) owns preview, confirmation and
// receipts. refreshLimits(button, status) owns the explicit read. Both can
// return promises and put owner-safe feedback in their local status node.
const percent = value => Number.isFinite(value) && value >= 0 && value <= 100;
const known = value => Number.isSafeInteger(value) && value >= 0;
const join = (...parts) => parts.filter(Boolean).join(" · ");
const windowMs = 120000;

function node(tag, className, text) {
  const el = document.createElement(tag);
  if (className) el.className = className;
  if (text !== undefined) el.textContent = text;
  return el;
}

function svg(tag, attrs) {
  const el = document.createElementNS("http://www.w3.org/2000/svg", tag);
  for (const [key, value] of Object.entries(attrs)) el.setAttribute(key, String(value));
  return el;
}

// Use display fields only. Account IDs can be filesystem paths, and errors
// and reasons can contain arbitrary provider output.
function label(value) {
  if (value === "agy /usage") return value;
  return typeof value === "string" && !/[@/\\=?#]|\bbearer\b/i.test(value) ? value : "";
}

function stamp(ms) {
  return new Date(ms).toISOString().slice(0, 19).replace("T", " ") + " UTC";
}

function resetText(reset, now) {
  if (!Number.isFinite(reset)) return "Reset unknown";
  const delta = reset - now;
  if (delta <= 0) return "Reset passed · " + stamp(reset);
  const minutes = Math.floor(delta / 60000);
  const left = minutes >= 1440 ? Math.floor(minutes / 60) + "h" :
    minutes >= 60 ? Math.floor(minutes / 60) + "h " + minutes % 60 + "m" :
    minutes ? minutes + "m" : "<1m";
  return "Resets in " + left + " · " + stamp(reset);
}

function staleAccount(quota, now) {
  return !!(quota.stale || quota.err ||
    now - Date.parse(quota.asOf) >= (quota.freshForSec || 1800) * 1000);
}

function reading(row, quota, now) {
  const reset = Date.parse(row.resetsAt);
  const left = row.exactLeft ?? row.percentLeft;
  const observed = Date.parse(row.observedAt || quota.asOf);
  const stale = staleAccount(quota, now) || reset <= now;
  const family = label(row.family);
  const title = label(row.label) || label(row.window);
  const name = (family && !title.includes(family) ? join(family, title) : title) || "Limits";
  return {
    name, left: percent(left) ? left : null, stale,
    reset: row.notStarted ? "Not started" : resetText(reset, now),
    source: join(label(row.source) || label(quota.from) || "Source unknown",
      Number.isFinite(observed) && stamp(observed), row.otherModel && "Other model")
  };
}

function setText(el, text) {
  if (el.textContent !== text) el.textContent = text;
}

function meter(group) {
  const box = node("div", "ch-reading");
  const line = node("div", "ch-row");
  const reset = node("p");
  const source = node("p");
  group.append(box);
  let previous;
  return item => {
    // A countdown can cross a minute independently of every other window.
    setText(reset, item.reset);
    setText(source, item.source);
    const { name, left, stale } = item;
    if (previous && previous.name === name && previous.left === left && previous.stale === stale) return;
    previous = item;
    const spent = left === 0 && !stale;
    box.className = spent || stale ? "ch-reading ch-warning" : "ch-reading";
    line.replaceChildren(node("span", "", name));
    if (left !== null && !stale) {
      const track = svg("svg", { viewBox: "0 0 100 6", preserveAspectRatio: "none", "aria-hidden": true });
      track.append(svg("rect", { width: left, height: 6 }));
      line.append(track);
    }
    const value = left === null ? "unknown" : left > 0 && left < 0.05 ? "<0.1% left" :
      Number(left.toFixed(1)) + "% left";
    line.append(node("b", "", join(stale && "Stale", value)));
    box.replaceChildren(line);
    if (spent) box.append(node("strong", "", name + " out of limit"));
    box.append(reset, source);
  };
}

function account(quota, index, now) {
  const email = /^([^@\s/\\]{0,3})…@[\p{L}\p{N}.-]+$/u.test(quota.email) ? quota.email : "";
  const rows = (quota.rows || []).map(row => reading(row, quota, now));
  const identity = label(quota.label) || email || "Account " + (index + 1);
  const expired = quota.rows?.some(r => !r.otherModel && (r.drives || quota.state === "out") &&
    Date.parse(r.resetsAt) <= now);
  // Nothing can be read from a program that is not there. An old reading does
  // not make it look different from another absent one.
  const absent = quota.state === "not installed";
  const state = absent ? quota.state : staleAccount(quota, now) ? "Stale" : expired ? "Awaiting new reading" :
    quota.state === "out" ? "Limit reached" : label(quota.state);
  return {
    heading: join(label(quota.plan) || "Plan unknown", identity, identity !== email && email),
    note: join(quota.dispatch && "Dispatch", !absent && label(quota.model), state, quota.err && "Read failed"),
    rows
  };
}

function providerData(frame, provider, now) {
  const quotas = (frame.limits || []).filter(q => q.provider === provider);
  quotas.sort((a, b) => Number(!!b.dispatch) - Number(!!a.dispatch));
  const worker = frame.workers?.find(w => w.provider === provider);
  const facts = worker?.facts || {};
  const until = Date.parse(facts.verifiedTill);
  const verified = Date.parse(facts.verifiedAt);
  const accounts = quotas.map((q, i) => account(q, i, now));
  const main = frame.marshal;
  // The Marshal projection is provider-level. Never lend it to a missing
  // account window or use another home's readings for dispatch.
  if (!accounts.length && main?.provider === provider) {
    const rows = [];
    for (const [name, pct, resets] of [["5 hours", main.limit5hPct, main.limit5hResets],
      ["Week", main.weeklyPct, main.weeklyResets]]) {
      if (!percent(pct)) continue;
      const next = resets?.find(r => Date.parse(r.at) > now);
      rows.push(reading({ label: name, percentLeft: pct, resetsAt: next?.at, source: "Marshal" },
        { stale: frame.console?.status?.limitsStale || resets?.some(r => Date.parse(r.at) <= now) }, now));
    }
    if (rows.length) accounts.push({ heading: "Marshal", rows });
  }
  return {
    active: main?.provider === provider && main.inUse,
    accounts,
    facts: [
      join("Installed", label(facts.installation) || (worker?.installed ? "Yes" : "unknown"), label(facts.version)),
      join("Signed in", label(facts.signIn) || (worker?.signedIn ? "Yes" : "unknown"), label(facts.authSource)),
      join("Harness verification", Number.isFinite(until) ? (until > now ? "current" : "expired") : "unknown",
        Number.isFinite(verified) && stamp(verified), Number.isFinite(until) && "Expires " + stamp(until))
    ]
  };
}

function buttonFor(text, run) {
  const button = node("button", "", text);
  button.type = "button";
  const status = node("span", "ch-feedback");
  status.setAttribute("role", "status");
  button.onclick = async () => {
    if (button.getAttribute("aria-busy") === "true") return;
    button.setAttribute("aria-busy", "true");
    status.textContent = "";
    try {
      await run(button, status);
    } catch {
      status.textContent = "Request failed.";
    } finally {
      button.removeAttribute("aria-busy");
    }
  };
  return { button, status };
}

const teamLabels = new Map([
  ["team/provider.verify", "Recheck"],
  ["team/provider.route-around", "Route its tasks around it"],
  ["team/provider.signin.start", "Open its sign-in window"]
]);

function providerCard(provider, previewTeam) {
  const el = node("section", "ch-card");
  el.setAttribute("aria-label", label(provider) || "Provider");
  const title = node("h2", "", label(provider) || "Provider");
  const badge = node("span", "", "in use");
  const body = node("div");
  const details = node("details");
  const facts = node("div");
  const summary = node("summary", "", "Verification");
  summary.setAttribute("aria-label", "Verification " + label(provider));
  details.append(summary, facts);
  const actions = node("div", "ch-actions");
  el.append(title, body, node("p", "ch-week", "Last 7 days · history unknown"), details, actions);
  const controls = new Map();
  let active = false;
  let groups;
  function update(frame, now) {
    const data = providerData(frame, provider, now);
    if (active !== !!data.active) {
      active = !!data.active;
      el.className = "ch-card" + (active ? " ch-active" : "");
      if (active) title.append(badge);
      else badge.remove();
    }
    // Only a change in account or window count needs a new layout.
    if (!groups || groups.length !== data.accounts.length ||
        groups.some((g, i) => g.meters.length !== data.accounts[i].rows.length)) {
      body.replaceChildren();
      if (!data.accounts.length) body.append(node("p", "", "Limits unknown"));
      groups = data.accounts.map(a => {
        const group = node("div", "ch-account");
        const heading = node("p");
        const note = node("p");
        group.append(heading, note);
        if (!a.rows.length) group.append(node("p", "", "Limits unknown"));
        body.append(group);
        return { heading, note, meters: a.rows.map(() => meter(group)) };
      });
    }
    data.accounts.forEach((a, i) => {
      const group = groups[i];
      setText(group.heading, a.heading);
      setText(group.note, a.note || "");
      if (group.note.hidden !== !a.note) group.note.hidden = !a.note;
      a.rows.forEach((row, j) => group.meters[j](row));
    });
    data.facts.forEach((text, i) => {
      if (facts.children[i]) setText(facts.children[i], text);
      else facts.append(node("p", "", text));
    });
    if (!previewTeam) return;
    const caps = frame.settingsActions?.capabilities || [];
    for (const [op, text] of teamLabels) {
      const cap = caps.find(c => c.op === op && c.target?.kind === "team" && c.target.id === provider);
      const old = controls.get(op);
      if (old && !cap) {
        old.button.remove();
        old.status.remove();
        controls.delete(op);
      } else if (old) {
        old.cap = cap;
      } else if (cap) {
        const control = buttonFor(text, (button, status) => previewTeam(control.cap, button, status));
        control.button.setAttribute("aria-label", join(text, label(provider)));
        control.cap = cap;
        controls.set(op, control);
        actions.append(control.button, control.status);
      }
    }
  }
  return { el, update };
}

const metrics = [
  ["CPU", "cpuPct", "%"], ["Memory", "memPct", "%"], ["Temperature", "tempC", " °C"]
];

function hostCard(name, key, unit, current, samples, now) {
  const card = node("section", "ch-card");
  const title = node("h2", "ch-vital", name);
  const valid = key === "tempC" ? known : percent;
  const value = current[key];
  const warning = key === "tempC" && current.thermalGuard;
  title.append(node("b", warning ? "ch-warning" : "", valid(value) ? value + unit : "unknown"));
  card.append(title);
  const values = samples.map(s => s[key]).filter(valid);
  if (values.length < 2) {
    card.append(node("p", "ch-empty", "2-minute history unknown"));
    return card;
  }
  const low = Math.min(...values), high = Math.max(...values);
  const graph = svg("svg", { viewBox: "0 0 300 64", preserveAspectRatio: "none",
    "aria-hidden": true, class: warning ? "ch-chart ch-warning" : "ch-chart" });
  // Preserve actual spacing and break the trace at missing observations.
  let points = [];
  function flush() {
    if (points.length === 1) {
      graph.append(svg("circle", { cx: points[0][0], cy: points[0][1], r: 2 }));
    } else if (points.length) {
      graph.append(svg("polygon", { points: [[points[0][0], 64], ...points, [points.at(-1)[0], 64]].join(" ") }),
        svg("polyline", { points: points.join(" ") }));
    }
    points = [];
  }
  for (const s of samples) {
    if (!valid(s[key])) {
      flush();
      continue;
    }
    const x = 300 * (1 - (now - s.at) / windowMs);
    const y = low === high ? 32 : 60 - 56 * (s[key] - low) / (high - low);
    points.push([x, y]);
  }
  flush();
  card.append(graph, node("p", "", "Low " + low + unit + ", high " + high + unit + " in the last 2 minutes"));
  return card;
}

function hostPanel(panel) {
  const grid = node("div", "ch-grid");
  const facts = node("dl", "ch-facts");
  const source = node("p", "ch-source");
  panel.append(grid, facts, source);
  let samples = [];
  let current = {};
  let top = {};
  let lastAt = -Infinity;
  function draw(now) {
    samples = samples.filter(s => now - s.at <= windowMs);
    grid.replaceChildren(...metrics.map(m => hostCard(...m, current, samples, now)));
    facts.replaceChildren();
    const jobs = join(known(top.workers) && top.workers + " building", known(top.reviewing) && top.reviewing + " reviews");
    for (const [key, text] of [
      ["Load", "unknown"],
      ["Memory", percent(current.memPct) ? current.memPct + "% used" : "unknown"],
      ["Disk", join(percent(current.diskPct) ? current.diskPct + "% used" : "unknown", current.lowDisk && "Low disk")],
      ["Jobs", jobs || "unknown"]
    ]) {
      const item = node("div");
      item.append(node("dt", "", key), node("dd", "", text));
      facts.append(item);
    }
    source.textContent = join("Marshal host watcher", Number.isFinite(lastAt) ? "Snapshot " + stamp(lastAt) : "Time unknown",
      current.thermalGuard && "Thermal guard", known(current.thermalCap) && current.thermalCap > 0 && "Worker cap " + current.thermalCap);
  }
  function record(data, at, now) {
    if (Number.isFinite(at) && at <= now && at > lastAt) {
      lastAt = at;
      samples.push({ at, cpuPct: data.cpuPct, memPct: data.memPct, tempC: data.tempC });
      samples = samples.slice(-120);
    }
    draw(now);
  }
  return {
    update(frame, now) {
      const at = Date.parse(frame.now);
      top = frame.top || {};
      if (at < lastAt) {
        // Frame timestamps have second precision. Retain a newer event's
        // gauges but still accept guard and disk flags from the frame.
        const { cpuPct, memPct, diskPct, tempC } = current;
        current = { ...frame.system, cpuPct, memPct, diskPct, tempC };
        return draw(now);
      }
      current = frame.system || {};
      record(current, at, now);
    },
    vitals(data, at) {
      if (!Number.isFinite(at) || at <= lastAt) return;
      const { cpuPct, memPct, tempC, diskPct } = data;
      current = { ...current, cpuPct, memPct, tempC, diskPct };
      record(current, at, at);
    },
    tick(now) {
      if (samples.length && now - samples[0].at > windowMs) draw(now);
    }
  };
}

export function renderHealth(slot, {view, frame, now = Date.now(), previewTeam, refreshLimits}) {
  const host = view === "host";
  const root = node("div", "ch-view");
  const header = node("div", "ch-header");
  header.append(node("h1", "", host ? "Host" : "Limits"));
  const panel = node("div", "ch-panel");
  root.append(header, panel);
  const gauges = host && hostPanel(panel);
  const cards = new Map();
  const empty = node("p", "ch-source", "No provider reported yet");
  let closed = false;
  if (!host) {
    panel.className += " ch-grid";
    if (refreshLimits) {
      const refresh = buttonFor("Refresh limits", refreshLimits);
      header.append(refresh.button, refresh.status);
    }
  }

  function update(next, at = Date.now()) {
    if (closed) return;
    frame = next;
    if (host) return gauges.update(frame, at);
    const names = new Set([frame.marshal?.provider, ...(frame.workers || []).map(w => w.provider),
      ...(frame.limits || []).map(q => q.provider)].filter(Boolean));
    for (const [name, card] of cards) {
      if (!names.has(name)) {
        card.el.remove();
        cards.delete(name);
      }
    }
    if (names.size) empty.remove();
    else panel.replaceChildren(empty);
    for (const name of names) {
      if (!cards.has(name)) {
        const card = providerCard(name, previewTeam);
        cards.set(name, card);
        panel.append(card.el);
      }
      cards.get(name).update(frame, at);
    }
  }

  slot.replaceChildren(root);
  update(frame, now);
  return {
    update,
    vitals(data, at = Date.now()) {
      if (!closed && host) gauges.vitals(data, at);
    },
    tick(at = Date.now()) {
      if (closed) return;
      if (host) gauges.tick(at);
      else update(frame, at);
    },
    destroy() {
      closed = true;
      root.remove();
      cards.clear();
    }
  };
}
