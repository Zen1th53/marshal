// Limits and "This computer" of the Console. Mount in a dedicated slot under
// #console-shell with renderHealth(slot, {view, frame, now, act, refreshLimits}).
// Pass update(frame, now) on snapshot changes, vitals(eventData, receivedAt) on
// existing parsed vitals events and tick(now) from the shared clock. Times are
// epoch ms. Destroy on leaving the view. Only supply callbacks the controller
// supports: act(capability, button) carries an action out with one press and
// resolves with its receipt, and
// refreshLimits(button, status) asks the engines for their limits. Both can
// return promises.
import { engineName, modelName, engineMark } from "./console-engines.js";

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
// and reasons can contain arbitrary provider output. A slash alone is no
// path: "Team/EU" is a name. The Board labels a second account by its folder
// in the home directory ("~/.codex-2"), which is shown as the folder's name.
function label(value) {
  if (typeof value !== "string") return "";
  const text = value.replace(/^~\/(\.[\w…-]+)$/u, "$1");
  return /[@\\=?#]|\bbearer\b|:\/\/|(?:^|\s)~|(?:^|[\s"'(:])(?:\.{1,2})?\/(?!usage$)|\/.*\/|\/$/i.test(text) ? "" : text;
}

const day = new Intl.DateTimeFormat("en-US", {month: "short", day: "numeric"});

// "21:40" today, "Dec 24, 09:00" on another day.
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
  const left = row.exactLeft ?? row.percentLeft;
  const observed = Date.parse(row.observedAt || quota.asOf);
  const passed = reset <= now;
  const family = label(row.family), title = windowName(label(row.label) || label(row.window)) || "Limit";
  const stale = staleAccount(quota, now) || passed;
  return {
    name: family && !title.includes(family) ? title + " · " + family : title,
    left: percent(left) && !passed ? left : null, stale, passed, reset: Number.isFinite(reset) && !passed ? reset : 0,
    notStarted: !!row.notStarted && !passed, drives: !!row.drives, otherModel: !!row.otherModel,
    comparable: !stale && !row.otherModel && !row.notStarted && percent(left),
    source: join(windowName(label(row.label) || label(row.window)), label(row.source) || label(quota.from) || "source unknown",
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
  const state = label(quota.state);
  let kind = "unknown", says = "No reading yet";
  if (state === "not installed") [kind, says] = ["absent", "Not installed"];
  else if (state === "not signed in") [kind, says] = ["signin", "Not signed in"];
  else if (stale && rows.length) says = join("Old reading", age(Date.parse(quota.readAt), now), quota.err && "the last one failed");
  else if (quota.err) says = "It could not be read";
  else if (expired) says = "Reset, waits for a new reading";
  else if (room?.state === "limited" || (!room && state === "out")) [kind, says] = ["out", "At its limit"];
  else if (room?.state === "room" || (!room && state === "usable")) [kind, says] = ["room", "Has room"];

  // The Board marks the driving window. Never predict consumption from a reset date.
  const comparable = rows.filter(row => row.comparable), driving = comparable.filter(row => row.drives);
  const least = driving.length === 1 ? driving[0] : null;
  if (kind === "room" && least && comparable.length > 1 && least.left < 100 &&
      !comparable.some(row => row !== least && row.left === least.left)) least.first = true;
  if (kind === "room" && comparable.some(row => row.left < low && (row === least || !least))) [kind, says] = ["low", "Runs low"];
  const count = quota.resetCredits;
  return {
    kind, says, back: kind === "out" && returning ? back : 0, rows, least,
    who: join(label(quota.plan) && label(quota.plan) + " plan", name || email, name && name !== email && email, folder),
    does: join(quota.dispatch && many && "workers run here", quota.dispatch && label(quota.model) && modelName(label(quota.model))),
    next: many && returning && !!room.resetsNext && !stale,
    credits: quota.provider === "codex" && !stale && known(count) && count > 0 ?
      (count === 1 ? "1 limit reset can still be used." : count + " limit resets can still be used.") : ""
  };
}

function providerData(frame, provider, now) {
  const quotas = (frame.limits || []).filter(q => q.provider === provider);
  quotas.sort((a, b) => Number(!!b.dispatch) - Number(!!a.dispatch));
  const worker = frame.workers?.find(w => w.provider === provider), facts = worker?.facts || {};
  const accounts = quotas.map(q => account(q, quotas.length > 1, now)), main = frame.marshal;
  // The Marshal projection is provider-level. Never lend it to a missing
  // account window or use another home's readings for dispatch.
  if (!accounts.length && main?.provider === provider) {
    const quota = {provider, asOf: new Date(now).toISOString(), stale: frame.console?.status?.limitsStale, rows: []};
    for (const [name, pct, resets] of [["5h", main.limit5hPct, main.limit5hResets], ["weekly", main.weeklyPct, main.weeklyResets]]) {
      if (!percent(pct)) continue;
      const next = resets?.find(r => Date.parse(r.at) > now) || resets?.[0];
      quota.rows.push({label: name, percentLeft: pct, resetsAt: next?.at, source: "Marshal"});
    }
    if (quota.rows.length) accounts.push(account(quota, false, now));
  }
  const till = Date.parse(facts.verifiedTill), at = Date.parse(facts.verifiedAt);
  // An engine with a reading is here, whatever the last look for its program said.
  const told = accounts.some(a => a.rows.length);
  const missing = accounts.length > 0 && accounts.every(a => a.kind === "absent") || worker?.installed === false && !told;
  const signedOut = !missing && worker?.signedIn === false && !told;
  if (signedOut) for (const a of accounts) [a.kind, a.says] = ["signin", "Not signed in"];
  return {
    provider, missing, accounts, active: main?.provider === provider && !!main.inUse,
    kind: signedOut ? "signin" : accounts.find(a => ["room", "low"].includes(a.kind))?.kind || accounts[0]?.kind || "unknown",
    facts: [
      join("Program", label(facts.installation) || (worker?.installed ? "installed" : "unknown"), label(facts.version)),
      join("Sign-in", label(facts.signIn) || (worker?.signedIn ? "signed in" : "unknown"), label(facts.authSource)),
      join("Checked by Marshal", Number.isFinite(at) && clock(at, now), Number.isFinite(till) ? (till > now ? "holds until " + clock(till, now) : "too old, check it again") : !Number.isFinite(at) && "not yet"),
      ...accounts.flatMap(a => a.rows.map(r => r.source))
    ]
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
    const waits = !item.passed && !item.notStarted && item.reset > now;
    setText(time, item.passed ? "Reset, waits for a new reading" : item.notStarted ? "Starts with the next task" :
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

const actions = new Map([
  ["team/provider.signin.start", "Show how to sign in"],
  ["team/provider.verify", "Check it again"],
  ["team/provider.route-around", "Give its tasks to others"]
]);

function engineRow(provider, act, answered) {
  const el = node("section", "ch-engine"), head = node("div", "ch-head"), mark = node("i"), name = node("h2", "ch-name", engineName(label(provider)) || "Engine");
  const badge = node("span", "ch-badge"), says = node("span", "ch-says"), word = node("span"), back = node("span", "ch-time");
  const body = node("div", "ch-accounts"), acts = node("div", "ch-acts"), how = node("div", "ch-how"), more = node("div", "ch-more");
  el.setAttribute("aria-label", name.textContent);
  says.append(word, back);
  head.append(mark, name, badge, says);
  more.hidden = how.hidden = true;
  how.setAttribute("role", "status");
  el.append(head, body, acts, how, more);
  const controls = new Map();
  const open = press("Details", button => {
    more.hidden = !more.hidden;
    button.setAttribute("aria-expanded", String(!more.hidden));
  }, "cv-act quiet");
  open.setAttribute("aria-expanded", "false");
  acts.append(open);
  let groups = [], data, look = null;

  // How to sign in is answered here, under the button, and stays until the
  // engine is signed in or the button is pressed again. The words are the
  // server's; only a command is there to be copied.
  async function signIn(cap, button) {
    if (!how.hidden) return answer("");
    const receipt = await act(cap, button);
    if (receipt?.status === "applied" && typeof receipt.result === "string") {
      answer(receipt.result);
      answered?.(); // Not said a second time under the page.
    }
  }
  function answer(text) {
    const command = (/\btype {2}(\S.*?) {2}in a terminal/.exec(text) || [])[1];
    how.hidden = !text;
    controls.get("team/provider.signin.start")?.button.setAttribute("aria-expanded", String(!!text));
    if (!command) return how.replaceChildren(...text ? [node("p", "", text)] : []);
    const line = node("div", "ch-command"), code = node("code", "", command);
    const copy = press("Copy", async () => {
      try {
        await navigator.clipboard.writeText(command);
        setText(copy, "Copied");
      } catch {
        getSelection()?.selectAllChildren(code);
        setText(copy, "Selected");
      }
    });
    copy.setAttribute("aria-label", "Copy the command for " + name.textContent);
    line.append(code, copy);
    how.replaceChildren(node("p", "", "Sign in once, in a terminal in this project’s folder:"), line, node("p", "", "Marshal looks again by itself when it ends."));
  }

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
    const model = data.active ? frame.marshal?.model : frame.limits?.find(q => q.provider === provider)?.model;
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
        join(a.next && "The next one to be full again.", a.credits, !a.rows.length && a.kind !== "absent" && "It has not said what is left."));
    });
    if (data.kind !== "signin" && !how.hidden) answer("");
    const facts = data.facts;
    if (more.children.length !== facts.length) more.replaceChildren(...facts.map(() => node("p")));
    facts.forEach((text, i) => setText(more.children[i], text));
    if (act) {
      const caps = frame.settingsActions?.capabilities || [];
      for (const [op, text] of actions) {
        const cap = caps.find(c => c.op === op && c.target?.kind === "team" && c.target.id === provider), old = controls.get(op);
        if (old && cap) old.cap = cap;
        else if (old) {
          old.button.remove();
          controls.delete(op);
        } else if (cap) {
          const control = {cap};
          control.button = press(text, button => op.endsWith("signin.start") ? signIn(control.cap, button) : act(control.cap, button), op.endsWith("signin.start") ? "cv-act first" : "cv-act");
          if (op.endsWith("signin.start")) control.button.setAttribute("aria-expanded", String(!how.hidden));
          control.button.setAttribute("aria-label", join(text, name.textContent));
          controls.set(op, control);
        }
      }
      // Details stays last, whichever action came late.
      const wanted = [...[...actions.keys()].map(op => controls.get(op)?.button).filter(Boolean), open];
      if (wanted.length !== acts.children.length || wanted.some((b, i) => acts.children[i] !== b)) acts.replaceChildren(...wanted);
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

// What Marshal does at a limit, from the mode and the order that are really set.
function atLimit(frame) {
  const mode = String(frame.top?.workMode || "").toLowerCase();
  if (mode === "manual") return "Marshal starts nothing on an engine that is at its limit and moves no task by itself. The task waits, and you give it to another engine with one press in Tasks.";
  const row = (frame.settings?.rows || []).find(r => r.key === "failover-order"), order = String(row?.effective || "");
  if (mode !== "auto" || !/^(?:claude|codex|agy|opencode)(?:,(?:claude|codex|agy|opencode))*$/.test(order)) return "";
  return "Marshal gives the task to the next engine with room, in this order: " + order.split(",").map(engineName).join(", ") + ".";
}

function limitsPanel(root, act, refreshLimits, answered) {
  const top = node("div", "ch-top"), title = node("h1", "", "Limits"), read = node("div", "ch-read"), status = node("span", "ch-feedback"), updated = node("span");
  const says = node("p", "cv-says"), engines = node("div", "ch-engines"), absent = node("p", "ch-absent");
  const none = node("div", "cv-none"), rule = node("section", "ch-rule"), ruleText = node("p");
  status.setAttribute("role", "status");
  read.append(updated);
  if (refreshLimits) read.append(press("Refresh limits", button => refreshLimits(button, status)));
  top.append(title, read);
  none.append(node("b", "", "No engine reported yet."), node("p", "", "As soon as Marshal finds Claude, Codex, Antigravity or OpenCode on this computer, what is left of each stands here."));
  rule.append(node("h2", "", "At a limit"), ruleText);
  root.append(top, says, status, none, engines, rule, absent);
  const rows = new Map();
  let last, lastAt;
  function update(frame, now) {
    last = frame;
    lastAt = now;
    let newest = -Infinity;
    for (const quota of frame.limits || []) {
      const at = Date.parse(quota.readAt);
      if (at <= now && at > newest) newest = at;
    }
    setText(updated, Number.isFinite(newest) ? "read " + age(newest, now) : "");
    const names = [...new Set([frame.marshal?.provider, ...(frame.workers || []).map(w => w.provider), ...(frame.limits || []).map(q => q.provider)].filter(Boolean))];
    const all = names.map(provider => {
      const data = providerData(frame, provider, now);
      return data.missing ? data : (rows.get(provider) || rows.set(provider, engineRow(provider, act, answered)).get(provider)).update(frame, now);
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
    rule.hidden = !shown.length || !ruleText.textContent;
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
      const hot = metric.key === "tempC" && !!current.thermalGuard || metric.key === "diskPct" && !!current.lowDisk;
      el.setAttribute("data-state", !is ? "unknown" : hot ? "low" : "ok");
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

function hostSay(current, top, any) {
  if (!any && !current.mcpFailed) return "Marshal has no reading of this computer yet.";
  const cap = known(current.thermalCap) && current.thermalCap > 0 && current.thermalCap;
  return [
    current.thermalGuard && "It runs hot. " + (cap ? "Marshal starts no more than " + cap + (cap === 1 ? " worker" : " workers") + " until it cools." : "Marshal may start fewer workers until it cools."),
    current.lowDisk && "The disk is nearly full. Free some space before the next build.",
    current.mcpFailed && "Marshal lost the connection to its own tools.",
    !current.thermalGuard && !current.lowDisk && !current.mcpFailed && "Nothing here holds the work back."
  ].filter(Boolean).join(" ");
}

function hostPanel(root, act) {
  const says = node("p", "cv-says"), work = node("p", "ch-work"), list = node("ul", "ch-gauges"), source = node("p", "ch-source");
  const about = node("p", "ch-source"), fault = node("p", "ch-work");
  const news = node("div", "ch-news"), mend = node("div", "ch-news");
  const buttons = {}, offered = {};
  // A button of the server's own offer: there while it is offered, and in the
  // same place with every new frame.
  function offerButton(op, holder, wanted, words) {
    const cap = offered[op] = act && wanted && offers.find(c => c.op === op && c.token);
    if (!cap) {
      buttons[op]?.remove();
      delete buttons[op];
      return;
    }
    if (!buttons[op]) holder.append(buttons[op] = press("", button => act(offered[op], button), "cv-act first"));
    setText(buttons[op], words(cap));
  }
  const gauges = metrics.map(gauge);
  list.append(...gauges.map(g => g.el));
  root.append(node("h1", "", "This computer"), says, fault, mend, work, list, source, news);
  news.append(about);
  let samples = [], current = {}, top = {}, offers = [], lastAt = -Infinity;
  function draw(now) {
    // The point just before the two minutes stays, so the line enters from the edge.
    while (samples.length > 1 && now - samples[1].at > windowMs) samples.shift();
    const any = metrics.some(m => m.valid(current[m.key]));
    setText(says, hostSay(current, top, any));
    root.setAttribute("data-state", current.thermalGuard || current.lowDisk || current.mcpFailed ? "low" : "ok");
    setText(fault, current.mcpFailed && current.mcpFailure || "");
    fault.hidden = !fault.textContent;
    const own = top.version && "Marshal " + top.version;
    setText(about, current.updateAvailable ? "Marshal " + current.updateAvailable.replace(/^v/, "") + " is available." + (own ? " You have " + top.version + "." : "") : own ? own + "." : "");
    // The offer holds the release it was made for; its button goes with it.
    offerButton("team/update.install", news, current.updateAvailable, cap => "Install " + (cap.values?.[0] || current.updateAvailable).replace(/^v/, ""));
    offerButton("team/tools.reconnect", mend, current.mcpFailed, () => "Connect again");
    mend.hidden = !mend.firstChild;
    const jobs = [known(top.workers) && top.workers + (top.workers === 1 ? " worker" : " workers") + " building",
      known(top.reviewing) && top.reviewing > 0 && top.reviewing + " reviewing"].filter(Boolean).join(", ");
    setText(work, jobs && jobs + ".");
    for (const g of gauges) g.draw(current, samples, now);
    setText(source, any && Number.isFinite(lastAt) ? "Measured " + new Date(lastAt).toTimeString().slice(0, 8) : "");
  }
  function record(data, at, now) {
    if (Number.isFinite(at) && at <= now && at > lastAt) {
      lastAt = at;
      samples.push({at, cpuPct: data.cpuPct, memPct: data.memPct, tempC: data.tempC});
      samples = samples.slice(-120);
    }
    draw(now);
  }
  return {
    update(frame, now) {
      const at = Date.parse(frame.now);
      top = frame.top || {};
      offers = frame.settingsActions?.capabilities || [];
      // What the server watched before this view was open comes first.
      const first = samples.length ? samples[0].at : at;
      samples = (frame.system?.history || []).map(s => ({...s, at: Date.parse(s.at)})).filter(s => s.at < first).concat(samples);
      if (at < lastAt) {
        // Frame timestamps have second precision. Retain a newer event's
        // gauges but still accept guard and disk flags from the frame.
        const {cpuPct, memPct, diskPct, tempC, memory, disk} = current;
        current = {...frame.system, cpuPct, memPct, diskPct, tempC, memory, disk};
        return draw(now);
      }
      current = frame.system || {};
      record(current, at, now);
    },
    vitals(data, at) {
      if (!Number.isFinite(at) || at <= lastAt) return;
      const {cpuPct, memPct, tempC, diskPct, memory, disk} = data;
      current = {...current, cpuPct, memPct, tempC, diskPct, memory, disk};
      record(current, at, at);
    },
    tick(now) { if (samples.length > 1) draw(now); }
  };
}

export function renderHealth(slot, {view, frame, now = Date.now(), act, answered, refreshLimits}) {
  const root = node("div", "cv ch-view");
  const panel = view === "host" ? hostPanel(root, act) : limitsPanel(root, act, refreshLimits, answered);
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
