// Limits and "This computer" of the Console. Mount in a dedicated slot under
// #console-shell with renderHealth(slot, {view, frame, now, press, show}).
// Pass update(frame, now) on snapshot changes, vitals(reading, now) on a new
// reading of this computer and tick(now) from the shared clock. Times are epoch
// ms. Destroy on leaving the view. press(button, place, action, fields) carries a
// button out, show(section, detail) opens another section; both may be missing.
import { engineName, modelName, engineMark } from "./console-engines.js";
import { span, plural } from "./console-places.js";

const percent = value => Number.isFinite(value) && value >= 0 && value <= 100;
const known = value => Number.isSafeInteger(value) && value >= 0;
const join = (...parts) => parts.filter(Boolean).join(" · ");
const windowMs = 120000;
const low = 20;

// "21.4 of 64 GB"; "" while a size is not known.
function space(size) {
  if (!known(size?.used) || !known(size?.total) || !size.total || size.used > size.total) return "";
  const [unit, name] = size.total >= 1e12 ? [1e12, "TB"] : [1e9, "GB"];
  const figure = bytes => Number((bytes / unit).toFixed(name === "TB" ? 2 : 1));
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

function setText(el, text) {
  if (el.textContent !== text) el.textContent = text;
}

// Use display fields only. Account IDs can be filesystem paths, and errors
// and reasons can contain arbitrary provider output. One "/" alone is no
// path: "Team/EU" is a name. Marshal labels a second account by its folder
// in the home directory ("~/.codex-2"), which is shown as the folder's name.
function label(value) {
  if (typeof value !== "string") return "";
  const text = value.replace(/^~\/(\.[\w…-]+)$/u, "$1");
  return /[@\\=?#]|\bbearer\b|:\/\/|(?:^|\s)~|(?:^|[\s"'(:])(?:\.{1,2})?\/(?!usage$)|\/.*\/|\/$/i.test(text) ? "" : text;
}

const day = new Intl.DateTimeFormat("en-US", {month: "short", day: "numeric"});

// "21:40" today, "Jan 2, 09:00" on another day.
function clock(at, now) {
  const date = new Date(at), time = date.toTimeString().slice(0, 5);
  return date.toDateString() === new Date(now).toDateString() ? time : day.format(date) + ", " + time;
}

const two = n => String(n).padStart(2, "0");
// What is left until a moment: "2d 4h", "2h 05m 09s", "9s".
function until(at, now) {
  const all = Math.max(0, Math.ceil((at - now) / 1000));
  const d = Math.floor(all / 86400), h = Math.floor(all / 3600) % 24, m = Math.floor(all / 60) % 60, s = all % 60;
  if (d) return d + "d" + (h ? " " + h + "h" : "");
  return h ? h + "h " + two(m) + "m " + two(s) + "s" : m ? m + "m " + two(s) + "s" : s + "s";
}

function age(at, now) {
  if (!Number.isFinite(at) || at > now) return "";
  const minutes = Math.floor((now - at) / 60000), hours = Math.floor(minutes / 60);
  return !minutes ? "just now" : hours >= 48 ? Math.floor(hours / 24) + " days ago" : hours ? hours + "h ago" : minutes + "m ago";
}

const windowNames = {"5h": "5 hours", weekly: "Week"};
const windowName = text => windowNames[text] || text;

function staleAccount(quota, now) {
  return !!(quota.stale || quota.err ||
    now - Date.parse(quota.asOf) >= (quota.freshForSec || 1800) * 1000);
}

// One window as it is drawn. left is null while nobody knows it: a window whose
// reset has passed waits for a new reading and never counts as room.
function reading(row, quota, now) {
  const reset = Date.parse(row.resetsAt);
  const left = row.percentLeft;
  const observed = Date.parse(quota.asOf);
  const passed = reset <= now;
  const family = label(row.family), title = windowName(label(row.label)) || "Limit";
  const stale = staleAccount(quota, now) || passed;
  return {
    name: family && !title.includes(family) ? title + " · " + family : title,
    left: percent(left) && !passed ? left : null, stale, passed, reset: Number.isFinite(reset) && !passed ? reset : 0,
    drives: !!row.drives, otherModel: !!row.otherModel,
    comparable: !stale && !row.otherModel && percent(left),
    source: join(windowName(label(row.label)), label(row.source) || label(quota.from) || "source unknown",
      Number.isFinite(observed) && "read " + clock(observed, now), row.otherModel && "for another model than its workers use")
  };
}

function figure(left) {
  return left > 0 && left < 0.05 ? "<0.1%" : left > 99.95 && left < 100 ? ">99.9%" : Number(left.toFixed(1)) + "%";
}

function account(quota, many, now) {
  const masked = value => /^([^@\s/\\]{0,3})…@[\p{L}\p{N}.-]+$/u.test(value) ? value : "";
  const room = quota.room, email = masked(quota.email);
  const name = many && (masked(room?.name) || (/^Codex [1-9]\d*$/.test(room?.name) && room.name));
  const place = label(quota.label), folder = many && /^\.codex(?:-\d+)?$/.test(place) && place;
  const rows = (quota.rows || []).map(row => reading(row, quota, now));
  const back = Date.parse(room?.returnsAt), stale = staleAccount(quota, now);
  // A later exhausted window can still be limiting after an earlier reset.
  const returning = room?.state === "limited" && back > now;
  const expired = back <= now || (!returning && rows.some(row => row.passed && !row.otherModel));
  const why = label(quota.err).replace(/[.\s]+$/, ""), short = why && why.length <= 60;
  let kind = "unknown", says = "No reading yet";
  if (stale && rows.length) says = join("Old reading", age(Date.parse(quota.readAt), now), quota.err && "the last one failed");
  // What Marshal knows of the reason is said in its own words.
  else if (quota.err) says = short ? why : "No figures now";
  else if (expired) says = "Reset, waits for a new reading";
  else if (room?.state === "limited") [kind, says] = ["out", "At its limit"];
  else if (room?.state === "room") [kind, says] = ["room", "Has room"];

  // Marshal marks the driving window. Never predict consumption from a reset date.
  const comparable = rows.filter(row => row.comparable), driving = comparable.filter(row => row.drives);
  const least = driving.length === 1 ? driving[0] : null;
  if (kind === "room" && least && comparable.length > 1 && least.left < 100 &&
      !comparable.some(row => row !== least && row.left === least.left)) least.first = true;
  if (kind === "room" && comparable.some(row => row.left < low && (row === least || !least))) [kind, says] = ["low", "Runs low"];
  return {
    kind, says, back: kind === "out" && returning ? back : 0, rows, least,
    who: join(label(quota.plan) && label(quota.plan) + " plan", name || email, name && name !== email && email, folder),
    does: quota.dispatch && many ? "workers run here" : "",
    why: why && !short ? why + "." : "", silent: !rows.length && !why,
    untold: quota.untold?.length ? "Not told this time: " + quota.untold.map(windowName).map(w => w.toLowerCase()).join(", ") + "." : ""
  };
}

function providerData(frame, provider, now) {
  const quotas = (frame.limits || []).filter(q => q.provider === provider);
  quotas.sort((a, b) => Number(!!b.dispatch) - Number(!!a.dispatch));
  const worker = frame.workers?.find(w => w.provider === provider), facts = worker?.facts || {};
  const accounts = quotas.map(q => account(q, quotas.length > 1, now)), main = frame.marshal;
  const at = Date.parse(facts.verifiedAt);
  // An engine with a reading is here, whatever the last look for its program said.
  const told = accounts.some(a => a.rows.length);
  const missing = worker?.installed === false && !told;
  const signedOut = !missing && worker?.signedIn === false && facts.signIn !== "unknown" && !told;
  if (signedOut) for (const a of accounts) [a.kind, a.says] = ["signin", "Not signed in"];
  return {
    provider, missing, accounts, active: main?.provider === provider && !!main.inUse,
    kind: signedOut ? "signin" : accounts.find(a => ["room", "low"].includes(a.kind))?.kind || accounts[0]?.kind || "unknown",
    facts: [
      join("Program", label(facts.installation) || "not known", label(facts.version)),
      facts.adapter && join("Connection", label(facts.adapter)),
      join("Sign-in", /^unknown$/.test(facts.signIn || "unknown") ? "not known" : label(facts.signIn)),
      join("Checked by Marshal", Number.isFinite(at) ? clock(at, now) : "not yet"),
      ...accounts.flatMap(a => a.rows.map(r => r.source))
    ].filter(Boolean)
  };
}

// ---- one window: its name, what is left, a quiet meter and the way to its reset
function meter() {
  const el = node("div", "ch-window"), name = node("h3"), first = node("small", "ch-first", "runs out first");
  const line = node("p", "ch-left"), value = node("b"), word = node("span", "", "left");
  const track = node("div", "ch-meter"), fill = node("i"), foot = node("p", "ch-reset"), time = node("span", "ch-time"), at = node("span", "ch-at");
  line.append(value, word);
  track.append(fill);
  track.setAttribute("aria-hidden", "true");
  foot.append(time, at);
  el.append(name, line, track, foot);
  let item, shape;
  function tick(now) {
    const waits = !item.passed && item.reset > now;
    setText(time, item.passed ? "Reset, waits for a new reading" :
      waits ? "Full again in " + until(item.reset, now) : "Reset not known");
    setText(at, waits ? clock(item.reset, now) : "");
  }
  return {
    el, tick,
    update(next, now) {
      item = next;
      const unknown = item.left === null, state = unknown ? "unknown" : item.stale ? "old" : item.left === 0 ? "out" : item.left < low ? "low" : "ok";
      const now_ = JSON.stringify([item.name, item.left, state, item.first]);
      if (now_ !== shape) {
        shape = now_;
        el.setAttribute("data-state", state);
        setText(name, item.name);
        if (item.first) name.append(first);
        setText(value, unknown ? "Unknown" : figure(item.left));
        setText(word, unknown ? "" : item.stale ? "left, by the old reading" : "left");
        fill.style.transform = "scaleX(" + (unknown ? 0 : item.left / 100) + ")";
      }
      tick(now);
    }
  };
}

function press(text, run, className = "cv-act") {
  const button = node("button", className, text);
  button.type = "button";
  button.onclick = async event => {
    if (event?.detail > 1 || button.getAttribute("aria-busy") === "true") return;
    button.setAttribute("aria-busy", "true");
    try { await run(button); } catch { /* The page says what went wrong. */ } finally { button.removeAttribute("aria-busy"); }
  };
  return button;
}

function engineRow(provider, act, show) {
  const el = node("section", "ch-engine"), head = node("div", "ch-head"), mark = node("i"), name = node("h2", "ch-name", engineName(label(provider)) || "Engine");
  const badge = node("span", "ch-badge"), says = node("span", "ch-says"), word = node("span"), back = node("span", "ch-time");
  const body = node("div", "ch-accounts"), acts = node("div", "ch-acts"), more = node("div", "ch-more");
  el.setAttribute("aria-label", name.textContent);
  says.append(word, back);
  head.append(mark, name, badge, says);
  more.hidden = true;
  el.append(head, body, acts, more);
  const open = press("Details", button => {
    more.hidden = !more.hidden;
    button.setAttribute("aria-expanded", String(!more.hidden));
  }, "cv-act quiet");
  open.setAttribute("aria-expanded", "false");
  const check = act && press("Check it again", button => act(button, "team", "check", {engine: provider}));
  const team = show && press("Sign in under Team", () => show("team", provider), "cv-act first");
  if (team) acts.append(team);
  if (check) {
    check.setAttribute("aria-label", "Check it again: " + name.textContent);
    acts.append(check);
  }
  acts.append(open);
  let groups = [], data, look = null;

  function tick(now) {
    const first = data.accounts.length === 1 && data.accounts[0];
    setText(back, first && first.back ? ", back in " + until(first.back, now) : "");
    data.accounts.forEach((a, i) => {
      setText(groups[i].back, !first && a.back ? ", back in " + until(a.back, now) : "");
      for (const m of groups[i].meters) m.tick(now);
    });
  }
  function update(frame, now) {
    data = providerData(frame, provider, now);
    el.setAttribute("data-state", data.kind);
    setText(badge, data.active ? "the Marshal runs on it" : "");
    const model = data.active ? frame.marshal?.model : undefined;
    if (model !== look) {
      look = model;
      engineMark(mark, {provider, model});
    }
    const one = data.accounts.length === 1;
    setText(word, one ? data.accounts[0].says : data.kind === "signin" ? "Not signed in" : data.accounts.length ? data.accounts.length + " accounts" : "No reading yet");
    if (groups.length !== data.accounts.length || groups.some((g, i) => g.meters.length !== data.accounts[i].rows.length)) {
      groups = data.accounts.map(a => {
        const box = node("div", "ch-account"), who = node("p", "ch-who"), whose = node("span"), state = node("span", "ch-state");
        const stateWord = node("span"), stateBack = node("span", "ch-time"), windows = node("div", "ch-windows"), note = node("p", "ch-note");
        state.append(stateWord, stateBack);
        who.append(whose, state);
        const meters = a.rows.map(meter);
        windows.append(...meters.map(m => m.el));
        box.append(who, windows, note);
        return {box, whose, state, word: stateWord, back: stateBack, meters, note};
      });
      body.replaceChildren(...groups.map(g => g.box));
    }
    data.accounts.forEach((a, i) => {
      const g = groups[i];
      setText(g.whose, join(a.who, a.does));
      setText(g.word, one ? "" : a.says);
      g.state.setAttribute("data-state", a.kind);
      a.rows.forEach((row, j) => g.meters[j].update(row, now));
      setText(g.note, a.kind === "signin" ? "It gets no task until you sign in to it once." :
        join(a.why, a.untold, a.silent && "It has not said what is left."));
    });
    const facts = data.facts;
    if (more.children.length !== facts.length) more.replaceChildren(...facts.map(() => node("p")));
    facts.forEach((text, i) => setText(more.children[i], text));
    if (team) team.hidden = data.kind !== "signin";
    if (check) {
      const worker = frame.workers?.find(w => w.provider === provider);
      check.hidden = !worker || !frame.places?.team?.can?.check;
      check.disabled = !!(worker?.checking || worker?.signing);
      setText(check, worker?.checking ? "Looking…" : "Check it again");
    }
    tick(now);
    return data;
  }
  return {el, update, tick, get data() { return data; }};
}

// The first sentence: what a person wants to know before any figure.
function limitsSay(all) {
  const here = all.filter(d => !d.missing), names = list => list.map(d => engineName(d.provider)).join(" and ");
  const out = here.filter(d => d.kind === "out"), few = here.filter(d => d.kind === "low"), room = here.filter(d => d.kind === "room");
  const least = few.length === 1 && few[0].accounts.map(a => a.least).find(r => r && r.left < low);
  return [
    out.length && names(out) + (out.length > 1 ? " are at their limit." : " is at its limit."),
    few.length && (least ? names(few) + " runs low: " + figure(least.left) + " of its " + least.name.toLowerCase() + " left." : names(few) + (few.length > 1 ? " run low." : " runs low.")),
    room.length && (room.length === here.length ? "Every engine has room." : names(room) + (room.length > 1 ? " have room." : " has room."))
  ].filter(Boolean).join(" ") || (!here.length ? "" : here.some(d => d.accounts.some(a => a.rows.length)) ? "No engine has a fresh reading." : "No engine has said what is left.");
}

// What Marshal does at a limit.
function atLimit(frame) {
  return "Marshal moves no work by itself. An engine at its limit says so in its answer; choose another one under the message box or in Tasks.";
}

function limitsPanel(root, act, show) {
  const top = node("div", "ch-top"), title = node("h1", "", "Limits"), read = node("div", "ch-read"), status = node("span", "ch-feedback"), updated = node("span");
  const says = node("p", "cv-says"), engines = node("div", "ch-engines"), absent = node("p", "ch-absent");
  const none = node("div", "cv-none"), rule = node("section", "ch-rule"), ruleText = node("p");
  status.setAttribute("role", "status");
  read.append(updated);
  const again = act && press("Refresh limits", button => act(button, "limits", "refresh"));
  if (again) read.append(again);
  top.append(title, read);
  none.append(node("b", "", "No engine reported yet."), node("p", "", "As soon as Marshal finds Claude, Codex or Antigravity on this computer, what is left of each stands here."));
  rule.append(node("h2", "", "At a limit"), ruleText);
  root.append(top, says, status, none, engines, rule, absent);
  const rows = new Map();
  let last, lastAt;
  function update(frame, now) {
    last = frame;
    lastAt = now;
    const place = frame.places?.limits || {};
    if (again) {
      again.hidden = !place.ready;
      again.disabled = !!place.reading;
    }
    setText(status, place.reading ? "Asking the engines…" : place.trouble || "");
    let newest = -Infinity;
    for (const quota of frame.limits || []) {
      // Where nothing was told, nothing was read either.
      const at = quota.rows?.length ? Date.parse(quota.readAt) : NaN;
      if (at <= now && at > newest) newest = at;
    }
    setText(updated, Number.isFinite(newest) ? "read " + age(newest, now) : "");
    const names = [...new Set([frame.marshal?.provider, ...(frame.workers || []).map(w => w.provider), ...(frame.limits || []).map(q => q.provider)].filter(Boolean))];
    const all = names.map(provider => {
      const data = providerData(frame, provider, now);
      return data.missing ? data : (rows.get(provider) || rows.set(provider, engineRow(provider, act, show)).get(provider)).update(frame, now);
    });
    const shown = all.filter(d => !d.missing).map(d => d.provider);
    for (const [name] of rows) if (!shown.includes(name)) rows.delete(name);
    const wanted = shown.map(name => rows.get(name).el);
    if (wanted.length !== engines.children.length || wanted.some((el, i) => engines.children[i] !== el)) engines.replaceChildren(...wanted);
    setText(says, limitsSay(all));
    const missing = all.filter(d => d.missing).map(d => engineName(d.provider));
    setText(absent, missing.length ? "Not installed: " + missing.join(", ") + "." : "");
    none.hidden = names.length > 0;
    setText(ruleText, atLimit(frame));
    rule.hidden = !(frame.limits || []).length || !ruleText.textContent;
  }
  // Every second only the countdowns move. A reset that passes changes what is
  // known, and a reading grows old: then everything is drawn again.
  function tick(now) {
    const passed = [...rows.values()].some(r => r.data.accounts.some(a => a.back && a.back <= now || a.rows.some(w => w.reset && w.reset <= now)));
    if (passed || now - lastAt >= 30000) return update(last, now);
    for (const row of rows.values()) row.tick(now);
  }
  return {update, tick, vitals() {}};
}

// ---- this computer
const metrics = [
  {name: "Processor", key: "cpuPct", unit: "%", valid: percent},
  {name: "Memory", key: "memPct", unit: "%", valid: percent, size: "memory"},
  {name: "Temperature", key: "tempC", unit: " °C", valid: known},
  {name: "Disk", key: "diskPct", unit: "%", valid: percent, size: "disk", still: true}
];

function lasted(ms) {
  const s = Math.max(1, Math.floor(ms / 1000));
  return s >= 120 ? "2 minutes" : s >= 60 ? "1 min" + (s > 60 ? " " + (s - 60) + " s" : "") : s + " s";
}

function gauge(metric) {
  const el = node("li", "ch-gauge"), name = node("h2", "", metric.name), value = node("b"), fact = node("p");
  const picture = node("div", metric.still ? "ch-meter" : "ch-trace");
  picture.setAttribute("aria-hidden", "true");
  el.append(name, value, picture, fact);
  let fill;
  if (metric.still) picture.append(fill = node("i"));
  return {
    el,
    draw(current, samples, now) {
      const at = current[metric.key], is = metric.valid(at);
      const hot = metric.key === "tempC" && !!current.thermalGuard || metric.key === "memPct" && !!current.lowMemory || metric.key === "diskPct" && !!current.lowDisk;
      el.setAttribute("data-state", !is ? "unknown" : hot ? "low" : "ok");
      const heat = metric.key === "tempC" && !is && {normal: "Normal", raised: "Raised", high: "High"}[current.heat];
      if (heat) {
        el.setAttribute("data-state", hot || current.heat === "high" ? "low" : "ok");
        setText(value, heat);
        picture.replaceChildren();
        return setText(fact, "This computer tells no degrees");
      }
      setText(value, is ? at + metric.unit : "Unknown");
      const size = metric.size && space(current[metric.size]);
      if (metric.still) {
        fill.style.transform = "scaleX(" + (is ? at / 100 : 0) + ")";
        return setText(fact, join(size, hot && "nearly full") || (is ? "in use" : "This computer does not say"));
      }
      const read = samples.filter(s => metric.valid(s[metric.key])), seen = read.map(s => s[metric.key]);
      if (seen.length < 2) {
        picture.replaceChildren();
        return setText(fact, size || (is ? "watched from now on" : "This computer does not say"));
      }
      const least = Math.min(...seen), most = Math.max(...seen);
      // Until two minutes were watched, what there is fills the cell, from the
      // first reading to the last, and the words give its true length. The
      // gauges come every few seconds, so a full window may lack a few.
      const measured = read.at(-1).at - read[0].at, full = measured >= windowMs - 10000;
      const watched = full ? windowMs : measured, end = full ? now : read.at(-1).at;
      setText(fact, size || (least === most ? "steady for " : least + " to " + most + metric.unit + " in ") + lasted(watched));
      // Real spacing in time, and a gap where nothing was measured. A small
      // change stays small: the scale never covers fewer than ten steps.
      const middle = (least + most) / 2, span = Math.max(10, most - least);
      const graph = svg("svg", {viewBox: "0 0 300 40", preserveAspectRatio: "none"});
      let points = [];
      const flush = () => {
        if (points.length > 1) graph.append(svg("polyline", {points: points.join(" ")}));
        points = [];
      };
      for (const s of samples) {
        if (!metric.valid(s[metric.key])) { flush(); continue; }
        points.push([(300 * (1 - (end - s.at) / watched)).toFixed(1), (20 - 34 * (s[metric.key] - middle) / span).toFixed(1)]);
      }
      flush();
      picture.replaceChildren(graph);
    }
  };
}

function hostSay(current, any) {
  if (!any) return current.trouble || "Marshal has no reading of this computer yet.";
  const sentence = text => text ? text.replace(/[.\s]*$/, ".") : "";
  const told = (current.warnings || []).map(w => [sentence([w.reason, w.reading].filter(Boolean).join(": ")), sentence(w.advice)].filter(Boolean).join(" "));
  if (told.length) return told.join(" ");
  return [
    current.thermalGuard && "It runs hot. Give it a pause before the next worker starts.",
    current.lowMemory && "Little memory is free. Another worker would slow everything down.",
    current.lowDisk && "The disk is nearly full. Free some space before the next build.",
    !current.thermalGuard && !current.lowMemory && !current.lowDisk && "Nothing here holds the work back."
  ].filter(Boolean).join(" ");
}

// What stands before each kind of figure of the project, and how long one is told.
const figureNames = {check: "Check", silence: "Longest silence of a worker", limit: "Waiting for a limit", memory: "Most memory at once"};
const measured = (kind, value) => kind !== "memory" ? span(value / 1e9) : value >= 1e9 ? Number((value / 1e9).toFixed(1)) + " GB" : Math.round(value / 1e6) + " MB";

// A small list under a heading, drawn again only when it says something else. An item is
// its name and what is said of it.
function shortList(title) {
  const box = node("section", "ch-short"), list = node("ul", "ch-devices");
  box.append(node("h2", "", title), list);
  let key;
  return {box, draw(items) {
    box.hidden = !items.length;
    const next = JSON.stringify(items);
    if (key === next) return;
    key = next;
    list.replaceChildren(...items.map(([name, says]) => {
      const line = node("li");
      line.append(node("b", "", name), node("span", "", says));
      return line;
    }));
  }};
}

function hostPanel(root, act, show) {
  const says = node("p", "cv-says"), work = node("p", "ch-work"), list = node("ul", "ch-gauges"), devices = node("ul", "ch-devices"), source = node("p", "ch-source");
  const about = node("p", "ch-source"), news = node("div", "ch-news");
  const more = show && press("See what is new", () => show("report"), "cv-act first");
  const gauges = metrics.map(gauge);
  list.append(...gauges.map(g => g.el));
  const running = shortList("Marshals that run now"), figures = shortList("Measured in this project"), unread = node("p", "ch-source");
  root.append(node("h1", "", "This computer"), says, work, list, devices, source, running.box, figures.box, unread, news);
  devices.setAttribute("aria-label", "Disks and graphics cards");
  news.append(about);
  if (more) news.append(more);
  let samples = [], current = {}, frame = {}, lastAt = -Infinity;
  function draw(now) {
    // The point just before the two minutes stays, so the line enters from the edge.
    while (samples.length > 1 && now - samples[1].at > windowMs) samples.shift();
    const any = metrics.some(m => m.valid(current[m.key])) || !!current.heat;
    setText(says, hostSay(current, any));
    list.hidden = !any; // Without a reading there is nothing to draw.
    root.setAttribute("data-state", current.thermalGuard || current.lowMemory || current.lowDisk || current.warnings?.length ? "low" : "ok");
    const {version, update} = frame.places?.install || {};
    setText(about, update?.newer ? "Marshal " + update.version + " is available." + (version ? " You have " + version + "." : "") : version ? "Marshal " + version + "." : "");
    if (more) more.hidden = !update?.newer;
    const jobs = (frame.places?.work?.jobs || []).filter(j => j.state === "running"), builds = jobs.filter(j => j.kind === "build").length, reviews = jobs.filter(j => j.kind === "review").length;
    setText(work, [builds && builds + (builds === 1 ? " worker builds" : " workers build"), reviews && reviews + (reviews === 1 ? " reviews" : " review")].filter(Boolean).join(", ") + (builds || reviews ? "." : ""));
    const others = current.devices || [], key = JSON.stringify(others);
    devices.hidden = !others.length;
    if (devices.dataset.key !== key) {
      devices.dataset.key = key;
      devices.replaceChildren(...others.map(d => {
        const line = node("li"), size = space(d.space);
        line.append(node("b", "", d.name), node("span", "", join(known(d.tempC) && d.tempC + " °C", percent(d.busyPct) && d.busyPct + "% in use", size, d.note) || "It does not say more"));
        return line;
      }));
    }
    // This one alone is nothing to tell.
    const open = (current.running || []).some(m => !m.self) ? current.running : [];
    running.draw(open.map(m => [m.name, join(m.self ? "this one" : m.same && "the same project", m.folder, m.background && "in the background", m.version && "version " + m.version, Date.parse(m.started) > 0 && "for " + span((now - Date.parse(m.started)) / 1000))]));
    figures.draw((current.figures || []).map(f => [join(figureNames[f.kind], f.about),
      f.count > 1 ? join("usually " + measured(f.kind, f.usual), "at most " + measured(f.kind, f.most), plural(f.count, "time", "times")) : measured(f.kind, f.most) + ", once"]));
    unread.hidden = !current.unread;
    setText(unread, current.unread || "");
    for (const g of gauges) g.draw(current, samples, now);
    setText(source, any && Number.isFinite(lastAt) ? join("Measured " + new Date(lastAt).toTimeString().slice(0, 8), label(current.source)) : "");
  }
  // Every reading brings those of the last two minutes with it.
  function take(system, now) {
    const at = Date.parse(system?.at);
    if (at < lastAt) return draw(now); // The open page has asked since.
    current = system || {};
    lastAt = Number.isFinite(at) ? at : -Infinity;
    samples = (current.history || []).map(s => ({...s, at: Date.parse(s.at)}));
    draw(now);
  }
  return {
    update(next, now) { frame = next; take(next.system, now); },
    vitals(reading, now) { take(reading, now); },
    tick(now) { if (samples.length > 1) draw(now); }
  };
}

export function renderHealth(slot, {view, frame, now = Date.now(), press: act, show}) {
  const root = node("div", "cv ch-view");
  const panel = view === "host" ? hostPanel(root, act, show) : limitsPanel(root, act, show);
  let closed = false;
  slot.replaceChildren(root);
  panel.update(frame, now);
  return {
    update(next, at = Date.now()) { if (!closed) panel.update(next, at); },
    vitals(data, at = Date.now()) { if (!closed) panel.vitals(data, at); },
    tick(at = Date.now()) { if (!closed) panel.tick(at); },
    destroy() {
      closed = true;
      root.remove();
    }
  };
}
