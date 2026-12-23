// Mount in a dedicated slot under #console-shell with renderHealth(slot,
// {view, frame, now, previewTeam, refreshLimits}). Pass update(frame, now)
// on snapshot changes, vitals(eventData, receivedAt) on existing parsed
// vitals events and tick(now) from the shared clock. Times are epoch ms.
// Destroy on leaving the view. Only supply callbacks the controller supports.
// previewTeam(capability, button, status) owns preview, confirmation and
// receipts. refreshLimits(button, status) owns the explicit read. Both can
// return promises and put owner-safe feedback in their local status node.
import "./console-marks.js";

const percent = value => Number.isFinite(value) && value >= 0 && value <= 100;
const known = value => Number.isSafeInteger(value) && value >= 0;
const join = (...parts) => parts.filter(Boolean).join(" · ");
const windowMs = 120000;

// "21.4 of 64 GB"; "" while a size is not known.
function space(size) {
  if (!known(size?.used) || !known(size?.total) || !size.total || size.used > size.total) return "";
  const [unit, name] = size.total >= 1e12 ? [1e12, "TB"] : [1e9, "GB"];
  const figure = bytes => Number((bytes / unit).toFixed(1));
  return figure(size.used) + " of " + figure(size.total) + " " + name;
}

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
// and reasons can contain arbitrary provider output. A slash alone is no
// path: "Team/EU" is a name. The Board labels a second account by its folder
// in the home directory ("~/.codex-2"), which is shown as the folder's name.
function label(value) {
  if (typeof value !== "string") return "";
  const text = value.replace(/^~\/(\.[\w…-]+)$/u, "$1");
  return /[@\\=?#]|\bbearer\b|:\/\/|(?:^|\s)~|(?:^|[\s"'(:])(?:\.{1,2})?\/(?!usage$)|\/.*\/|\/$/i.test(text) ? "" : text;
}

function stamp(ms) {
  return new Date(ms).toISOString().slice(0, 19).replace("T", " ") + " UTC";
}

function age(at, now) {
  if (!Number.isFinite(at) || at > now) return "";
  const minutes = Math.floor((now - at) / 60000);
  return minutes ? minutes + "m ago" : "just now";
}

const resetDay = new Intl.DateTimeFormat("en-US", {month: "short", day: "numeric"});

function resetTime(reset, now) {
  const date = new Date(reset);
  const day = date.toDateString() === new Date(now).toDateString() ? "" :
    resetDay.format(date) + " ";
  const minutes = Math.floor((reset - now) / 60000);
  const hours = Math.floor(minutes / 60);
  const left = hours >= 24 ? Math.floor(hours / 24) + "d" + (hours % 24 ? " " + hours % 24 + "h" : "") :
    hours ? hours + "h" + (minutes % 60 ? " " + String(minutes % 60).padStart(2, "0") + "m" : "") :
    minutes ? minutes + "m" : "<1m";
  return day + date.toTimeString().slice(0, 5) + " (in " + left + ")";
}

function resetText(reset, now, passed, notStarted) {
  if (passed) return "Reset passed";
  if (notStarted) return "Not started";
  return Number.isFinite(reset) ? "Resets " + resetTime(reset, now) : "Reset unknown";
}

function staleAccount(quota, now) {
  return !!(quota.stale || quota.err ||
    now - Date.parse(quota.asOf) >= (quota.freshForSec || 1800) * 1000);
}

function reading(row, quota, now) {
  const reset = Date.parse(row.resetsAt);
  const left = row.exactLeft ?? row.percentLeft;
  const observed = Date.parse(row.observedAt || quota.asOf);
  const passed = reset <= now || (row.notStarted && !Number.isFinite(reset) && percent(left));
  const stale = staleAccount(quota, now) || passed;
  const family = label(row.family);
  const title = label(row.label) || label(row.window);
  const name = (family && !title.includes(family) ? join(family, title) : title) || "Limits";
  return {
    name, left: percent(left) && !passed ? left : null, stale, passed,
    // Older frames and the provider-only fallback report remaining quota.
    used: !!quota.room,
    comparable: !stale && !row.otherModel && !row.notStarted && percent(left),
    drives: row.drives, otherModel: row.otherModel,
    reset: resetText(reset, now, passed, row.notStarted),
    source: join(label(row.source) || label(quota.from) || "Source unknown",
      Number.isFinite(observed) && stamp(observed),
      Number.isFinite(reset) && "Reset " + stamp(reset), row.otherModel && "Other model")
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
    if (previous && previous.name === name && previous.left === left && previous.stale === stale &&
        previous.used === item.used && previous.first === item.first) return;
    previous = item;
    const spent = left === 0 && !stale;
    box.className = spent || stale || item.first ? "ch-reading ch-warning" : "ch-reading";
    line.replaceChildren(node("span", "", name));
    const amount = item.used && left !== null ? 100 - left : left;
    if (left !== null && !stale) {
      const track = svg("svg", { viewBox: "0 0 100 6", preserveAspectRatio: "none", "aria-hidden": true });
      track.append(svg("rect", { width: amount, height: 6 }));
      line.append(track);
    }
    const figure = amount === null ? "" : amount > 0 && amount < 0.05 ? "<0.1" :
      amount > 99.95 && amount < 100 ? ">99.9" : Number(amount.toFixed(1));
    const value = amount === null ? "unknown" : figure + (item.used ? "% used" : "% left");
    line.append(node("b", "", join(stale && "Stale", value)));
    box.replaceChildren(line);
    if (item.first) box.append(node("strong", "", "Runs out first"));
    if (spent) box.append(node("strong", "", name + " out of limit"));
    box.append(reset, source);
  };
}

function account(quota, many, now) {
  const masked = value => /^([^@\s/\\]{0,3})…@[\p{L}\p{N}.-]+$/u.test(value) ? value : "";
  const email = masked(quota.email);
  const room = quota.room;
  const name = many && (masked(room?.name) || (/^Codex [1-9]\d*$/.test(room?.name) && room.name));
  const place = label(quota.label);
  const folder = many && /^\.codex(?:-\d+)?$/.test(place) && place;
  const rows = (quota.rows || []).map(row => reading(row, quota, now));
  const back = Date.parse(room?.returnsAt);
  // A later exhausted window can still be limiting after an earlier reset.
  const returning = room?.state === "limited" && back > now;
  const expired = back <= now || (!returning && rows.some(row =>
    row.passed && !row.otherModel && (room || row.drives || quota.state === "out")));
  const absent = quota.state === "not installed";
  const stale = staleAccount(quota, now);
  const read = age(Date.parse(quota.readAt), now);
  const unknown = consoleMarks.unknown.glyph + " " + consoleMarks.unknown.word;
  let state = label(quota.state);
  if (absent) state = quota.state;
  else if (stale) state = unknown + ": stale" + (read ? ", read " + read : "");
  else if (expired) state = room ? unknown + ": awaiting new reading" : "Awaiting new reading";
  else if (room?.state === "limited") state = join("Limit reached", back > now && "back " + resetTime(back, now));
  else if (room?.state === "room") state = "Has room now";
  else if (room) state = join(unknown, ["not signed in", "not checked"].includes(state) && state);
  else if (quota.state === "out") state = "Limit reached";

  // The Board marks the driving window. Never predict consumption from a reset date.
  const comparable = rows.filter(row => row.comparable);
  if (room?.state === "room" && !expired && comparable.length >= 2) {
    const driving = comparable.filter(row => row.drives);
    if (driving.length === 1 && driving[0].left < 100 &&
        !comparable.some(row => row !== driving[0] && row.left === driving[0].left)) {
      driving[0].first = true;
    }
  }
  const count = quota.resetCredits;
  const credits = quota.provider === "codex" && !absent && !stale && known(count) && count > 0 ?
    (count === 1 ? "1 limit reset available. Use it" : count + " limit resets available. Use one") +
      " in Codex with /usage." : "";
  return {
    heading: join(label(quota.plan) || "Plan unknown", name, name !== email && email),
    note: join(quota.dispatch && "Dispatch", !absent && label(quota.model), state, quota.err && "Read failed", folder),
    next: many && returning && room.resetsNext && !stale && !absent,
    credits, rows
  };
}

function providerData(frame, provider, now) {
  const quotas = (frame.limits || []).filter(q => q.provider === provider);
  quotas.sort((a, b) => Number(!!b.dispatch) - Number(!!a.dispatch));
  const worker = frame.workers?.find(w => w.provider === provider);
  const facts = worker?.facts || {};
  const until = Date.parse(facts.verifiedTill);
  const verified = Date.parse(facts.verifiedAt);
  const accounts = quotas.map(q => account(q, quotas.length > 1, now));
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
  ["team/provider.signin.start", "Show the sign-in command"]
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
  el.append(title, body, details, actions);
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
        const next = node("span", "ch-next");
        const credits = node("p", "ch-credits");
        group.append(heading, note, next);
        if (!a.rows.length) group.append(node("p", "", "Limits unknown"));
        body.append(group);
        const meters = a.rows.map(() => meter(group));
        group.append(credits);
        return { heading, note, next, meters, credits };
      });
    }
    data.accounts.forEach((a, i) => {
      const group = groups[i];
      setText(group.heading, a.heading);
      setText(group.next, a.next ? "Resets next" : "");
      setText(group.credits, a.credits || "");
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
      ["Memory", join(percent(current.memPct) ? current.memPct + "% used" : "unknown", space(current.memory))],
      ["Disk", join(percent(current.diskPct) ? current.diskPct + "% used" : "unknown", space(current.disk), current.lowDisk && "Low disk")],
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
        const { cpuPct, memPct, diskPct, tempC, memory, disk } = current;
        current = { ...frame.system, cpuPct, memPct, diskPct, tempC, memory, disk };
        return draw(now);
      }
      current = frame.system || {};
      record(current, at, now);
    },
    vitals(data, at) {
      if (!Number.isFinite(at) || at <= lastAt) return;
      const { cpuPct, memPct, tempC, diskPct, memory, disk } = data;
      current = { ...current, cpuPct, memPct, tempC, diskPct, memory, disk };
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
  const updated = node("span");
  const panel = node("div", "ch-panel");
  root.append(header, panel);
  const gauges = host && hostPanel(panel);
  const cards = new Map();
  const empty = node("p", "ch-source", "No provider reported yet");
  let closed = false;
  if (!host) {
    header.append(updated);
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
    let newest = -Infinity;
    for (const quota of frame.limits || []) {
      const read = Date.parse(quota.readAt);
      if (read <= at && read > newest) newest = read;
    }
    setText(updated, Number.isFinite(newest) ? "Updated " + age(newest, at) : "");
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
