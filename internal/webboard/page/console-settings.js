// The Settings view: a chosen few in the order an owner changes them, the rest
// behind "More settings". Every value is one press, works at once and can be
// taken back. Mount once per Settings visit. Pass mergeChoiceRows and settingMeta from the
// Board, then call update(frame) on repaint and destroy() on route exit.
// submit(capability, value, projectId) runs the existing preview, confirmation
// and receipt flow for that exact snapshot. Return the receipt, never a link.
// Optional evidence(row) supplies only published facts, never inferred picks.
import { engineName, modelName, levelName, engineMark } from "./console-engines.js";

const displayKey = "console-display";
const claudeLimitsKey = "read-claude-limits";
const pinKey = "setting-pin";
const engineKey = "marshal-engine";
// What an owner changes most stands on top: who builds, who reviews, how many
// at once, the checks, what may run without a question, and the work mode.
// Each place takes the first of its keys that this edition lets the owner set.
const firstKeys = [
  ["failover-order", "codex-worker-choice", "claude-worker-choice", "agy-worker-choice", "opencode-worker-choice"],
  ["review-provider"],
  ["global-cap"],
  ["worker-test-command"],
  ["worker-allow-commands"],
  ["work-mode"]
];

function hasValue(value) {
  return value != null && String(value).trim() !== "";
}

// What Marshal would choose has lines of its own beside the source.
function sourceText(row) {
  return row.pick ? String(row.source || "").replace(/ · Marshal would .*$/, "") : row.source;
}

// What Marshal may send without a press: both are actions of their own.
const sends = {
  "team/crash-reports.choose": {name: "When Marshal crashes", hint: "A crash report holds Marshal’s own error, nothing of your project.", say: {always: "Always send it", never: "Never", ask: "Ask me"}},
  "team/telemetry.choose": {name: "Counts of what is used", hint: "How often a function is used, never what is in your project.", say: {keep: "Send counts", off: "Send nothing"}}
};
const sendsOf = (frame, host) => host.choose ? (frame.settingsActions?.capabilities || []).filter(c => sends[c.op] && c.token) : [];
// What is chosen now, or "" while nobody has answered.
function sendsNow(frame, op) {
  const ready = frame.ready || {};
  if (op === "team/crash-reports.choose") return (frame.settings?.rows || []).find(r => r.key === "crash-reports")?.value || "";
  return ready.telemetryAsk || !ready.checks?.length && !ready.defaults?.length ? "" : ready.telemetryOn ? "keep" : "off";
}

// Which engine a model row belongs to, and the models and thinking levels to
// choose from. The Settings list them for each engine; without that list only
// the engine of the Marshal's conversation has reported its own. Absent lists
// are not "none".
function modelsFor(frame, key) {
  const pair = /^(.*?)(?:-worker)?-choice$/.exec(key);
  if (!pair) return undefined;
  const facts = frame.conversation?.facts, chosen = frame.settings?.rows?.find(r => r.key === engineKey);
  const engine = pair[1] === "marshal" ? chosen?.next || chosen?.value || facts?.provider || frame.marshal?.provider || "" : pair[1];
  const known = frame.settings?.engines?.[engine] || (facts?.provider === engine ? facts : null);
  const list = choices => (choices?.options || []).map(o => ({value: o.id, name: o.name || o.id, meaning: o.meaning, forbidden: o.forbidden}));
  const worker = frame.workers?.find(w => w.provider === engine);
  return {engine, models: list(known?.model), levels: list(known?.level), installed: worker?.installed ?? !!known};
}

function settingsRows(frame, host) {
  const actions = frame.settingsActions || {};
  const source = frame.settings?.rows || [];
  const listed = (host.mergeChoiceRows ? host.mergeChoiceRows(source) : source)
    .filter(row => row.key !== displayKey && !(row.key === "crash-reports" && sendsOf(frame, host).some(c => c.op === "team/crash-reports.choose")));
  const first = firstKeys.map(keys => keys.map(key => listed.find(row => row.key === key && row.scope !== "build"))
    .find(Boolean)).filter(Boolean);
  const rows = first.concat(listed.filter(row => !first.includes(row)));
  return rows.map(row => {
    const claude = row.key === (host.claudeLimitsKey || claudeLimitsKey);
    const cap = actions.capabilities?.find(c => c.op === "settings/set" &&
      c.target.kind === "setting" && c.target.id === row.key);
    // Marshal may change these by itself until the owner pins the value.
    // A model and its effort are one row, and each half has its own pin.
    const source = String(row.source || "");
    const pinned = /-choice$/.test(row.key) ? /model: pinned: /.test(source) && /effort: pinned: /.test(source) : /pinned: /.test(source);
    const pin = pinned ? null : actions.capabilities?.find(c =>
      c.op === "settings/set" && c.target.kind === "setting" && c.target.id === pinKey &&
      c.token && host.submit && c.values?.includes(row.key));
    const outside = /changed outside Marshal[^·]*/.exec(source)?.[0].trim() || "";
    const meta = host.settingMeta?.(row);
    const facts = host.evidence?.(row) ||
      (row.pick ? {pick: row.pick, why: row.pickReason, observed: true} : {});
    // While Auto is locked the server offers only Manual. The other half stays
    // drawn with its lock, as in the bottom bar, and says why when pressed.
    const locked = row.key === "work-mode" && frame.top?.autoLocked, values = cap?.values || [];
    const writable = cap?.token && host.submit && (!claude || values.length);
    const lock = row.lockedReason || (writable ? "" : "Read only here.");
    const value = hasValue(row.value) ? row.value : row.effective;
    const current = hasValue(value) ? value : row.empty ? "Nothing set" : "Unknown";
    // The Board's read-only fallback explains editing, not a missing value.
    let reason = "";
    if (/^(unknown|not available)$/i.test(String(current).trim())) {
      reason = row.lockedReason?.trim() || facts.reason?.trim() ||
        (hasValue(value) ? "No reason provided." : "No value reported.");
    }
    const restart = row.key === "marshal-choice" && actions.capabilities?.find(c =>
      c.op === "settings/set" && c.target.kind === "setting" && c.target.id === "marshal-choice-restart" && c.token);
    return {row, cap, locked, restart, pin, pinned, outside, models: modelsFor(frame, row.key), lock, facts, values, claude, current, reason, label: meta?.label || row.key,
      help: (row.key === "marshal-choice" || row.key === "global-cap" || /^(claude|codex|agy|opencode)-limit$/.test(row.key)) && meta?.help || facts.reason || row.help || meta?.help,
      project: actions.projectId};
  });
}

// Only Board display text belongs here. Never render a capability, request,
// confirmation, raw transport exception or authenticated link.
function visible(value) {
  return String(value ?? "").replace(/\S*token(?:=|%3d)\S*/gi, "[hidden]");
}

// Every engine and model reaches the screen by the name people say.
const engines = ["claude", "codex", "agy", "opencode"];
// The catalogue's own words name one engine by its command.
const spoken = text => typeof text === "string" ? text.replace(/Antigravity \(agy\)|\bagy\b(?!-)/g, "Antigravity") : text;
const nameOf = id => engines.includes(id) ? engineName(id) : "";

// The short name and the one sentence of the settings that stand first. The
// others keep the words of the Board and of the catalogue.
const words = {
  "failover-order": ["Build engine", "Gets new work first. The others follow when it has no room."],
  "review-provider": ["Review engine", "Reads every finished task before it counts."],
  "global-cap": ["Workers at once", "How many tasks are built side by side."],
  "worker-test-command": ["Checks before hand-in", "The command a worker runs before it hands in a Manual task."],
  "worker-allow-commands": ["Allowed without asking", "Commands a Claude or Antigravity worker may run by itself."],
  "work-mode": ["Mode for a new goal", "In Manual the Marshal waits for you at each step."],
  [engineKey]: ["The Marshal", "Talks with you, plans and decides. Another engine takes over after the running step."],
  "marshal-choice": ["The Marshal’s model", "It applies from the next conversation."],
  "claude-worker-choice": ["Claude workers", "New Claude tasks start with it."], "codex-worker-choice": ["Codex workers", "New Codex tasks start with it."],
  "agy-worker-choice": ["Antigravity workers", "New Antigravity tasks start with it."], "opencode-worker-choice": ["OpenCode workers", "New OpenCode tasks start with it."],
  "claude-adapter": ["Claude Code adapter", "Conversations and workers use it where they can. Otherwise: Marshal’s own connection."],
  "claude-adapter-updates": ["New versions of the Claude Code adapter", "They count from the next conversation."],
  "claude-adapter-version": ["Installed Claude Code adapter", "It stands in Marshal’s own folder."],
  "codex-adapter": ["Codex adapter", "Conversations and workers use it where they can. Otherwise: Marshal’s own connection."],
  "codex-adapter-updates": ["New versions of the Codex adapter", "They count from the next conversation."],
  "codex-adapter-version": ["Installed Codex adapter", "It stands in Marshal’s own folder."]
};

// What can be pressed for a setting that is a number. Any other number is
// written under "Details". "default" takes the value back to the usual one.
const steps = {
  "global-cap": ["0", "1", "2", "3", "4", "6", "8"], "rework-limit": ["0", "1", "2", "3", "5"],
  "worker-stall-minutes": ["0", "15", "30", "60"], "manual-build-minutes": ["default", "15", "30", "120"],
  "infra-retry-limit": ["default", "3", "10", "0"], "infra-failover-streak": ["default", "1", "3", "0"],
  "infra-cooldown-seconds": ["default", "60", "1800", "0"], "verification-timeout-seconds": ["default", "900", "3600", "0"],
  "fresh-session-retry-limit": ["default", "0", "1", "3"]
};
const zeros = {"global-cap": "Automatic", "rework-limit": "None", "worker-stall-minutes": "Off", "infra-retry-limit": "No limit",
  "infra-failover-streak": "Off", "infra-cooldown-seconds": "Off", "verification-timeout-seconds": "No limit", "fresh-session-retry-limit": "Ask me"};

function amount(value, units) {
  const n = Number(value);
  const seconds = units === "seconds" ? n : units === "minutes" ? n * 60 : 0;
  if (seconds && seconds % 3600 === 0) return seconds / 3600 + " h";
  if (seconds && seconds % 60 === 0) return seconds / 60 + " min";
  return value + (units === "seconds" ? " s" : units === "°C" ? " °C" : "");
}

// The word of a choice stays the same whatever is set, so that no button moves
// when one is pressed. What "Automatic" means now is said by standing().
function numberWord(key, value, row) {
  if (value === "0" && (zeros[key] || /-limit$/.test(key))) return zeros[key] || "Automatic";
  return value === "default" ? "Usual" : amount(value, row.units);
}

function standing(row, pick) {
  const key = row.key, automatic = key === "global-cap" || /-limit$/.test(key) && !zeros[key];
  // The number Marshal chose is the one in force. Why it chose it stands in Details.
  if (automatic && String(row.value) === "0" && (pick || row.effective) > 0) return "Automatic is " + (pick || row.effective) + " now.";
  if (steps[key]?.includes("default") && !hasValue(row.value) && hasValue(row.effective)) return "Usual is " + amount(row.effective, row.units) + " now.";
  return "";
}

const levelWord = id => levelName(id).charAt(0).toUpperCase() + levelName(id).slice(1);
const half = value => !value || value === "default" ? "Default" : value === "none" ? "Engine’s own" : value;

// "opus-5.6" and "medium" are "Opus 5.6 · thinking medium".
function modelAndLevel(model, level, known = []) {
  const plain = /^(default|none|)$/, name = known.find(o => o.value === model && o.name !== model)?.name;
  return (name || (plain.test(model) ? half(model) : modelName(model))) + " · thinking " + (plain.test(level || "") ? half(level).toLowerCase() : levelName(level));
}

const engineOrder = value => String(value || "").split(",").map(v => v.trim()).filter(nameOf);
const orderOf = row => engineOrder(row.effective || row.value);

// What a row offers to press: groups of choices, each with the value that a
// press sends. Nothing here decides what is allowed; the server does.
// A choice keeps its place for as long as the page is open: "kept" holds what
// was offered, by setting.
function offers(item, kept) {
  const {row, facts, values, models} = item, key = row.key, value = String(row.value ?? "");
  const keep = (name, found) => {
    const all = kept.get(key + name) || [];
    for (const v of found) if (v && !all.includes(v)) all.push(v);
    kept.set(key + name, all);
    return all;
  };
  // These are done, not chosen: the row says what is there, the buttons change it.
  if (acts(key)) return {kind: "acts", groups: [], acts: values};
  if (values.length) {
    const all = item.locked && !values.includes("auto") ? ["auto", ...values] : values;
    const flip = values.length === 2 && values.includes("on") && values.includes("off");
    return {kind: flip ? "switch" : "row", groups: [{current: value, choices: all.map(v => ({value: v,
      name: (v === "any" ? "Any" : nameOf(v)) || item.options?.[v]?.[0] || v.charAt(0).toUpperCase() + v.slice(1),
      meaning: item.options?.[v]?.[1], engine: nameOf(v) && v, pick: v === facts.pick, soon: soon[key]?.[v] && (item.locked || soon[key][v])}))}]};
  }
  if (models) {
    const [model = "default", level = "default"] = value.split(/\s+/);
    const [pickModel, pickLevel] = String(facts.pick || "").split(/\s+/);
    // A list the engine did not report holds what is known: the value in use,
    // Marshal's pick and the two words that every engine takes.
    const list = (name, known, current, pick, word) => {
      const out = known.map(o => o.name === o.value ? {...o, name: word(o.value)} : o);
      const more = keep(name, [current, pick]);
      out.unshift(...more.filter(v => !["default", "none"].includes(v) && !out.some(o => o.value === v)).map(v => ({value: v, name: word(v)})));
      out.push({value: "default", name: "Default", meaning: "Marshal’s usual choice for this engine."});
      if (more.includes("none")) out.push({value: "none", name: "Engine’s own", meaning: "Whatever the engine itself starts with."});
      return out;
    };
    return {kind: "row", groups: [
      {label: "Model", current: model, choices: list(":model", models.models, model, pickModel, modelName).map(o => ({...o, send: o.value + " " + level, engine: models.engine, model: o.value, level, pick: o.value === pickModel}))},
      {label: "Thinking", current: level, choices: list(":level", models.levels, level, pickLevel, levelWord).map(o => ({...o, meaning: "", send: model + " " + o.value, pick: o.value === pickLevel}))}
    ]};
  }
  if (key === "failover-order") {
    const order = orderOf(row);
    if (order.length < 2) return {kind: "text", groups: []};
    const first = String(facts.pick || "").split(",")[0];
    return {kind: "row", numbered: true, groups: [{current: order[0], choices: keep(":order", order).filter(v => order.includes(v)).map(v => ({value: v, name: nameOf(v), engine: v,
      send: [v, ...order.filter(o => o !== v)].join(","), pick: v === first}))}]};
  }
  const list = steps[key] || (/^(codex|claude|agy|opencode)-limit$/.test(key) ? ["0", "1", "2", "3", "4"] : null);
  if (list) {
    const current = value === "" ? "default" : value, all = list.concat(keep(":value", [current, facts.pick]).filter(v => !list.includes(v)));
    return {kind: "row", groups: [{current, choices: all.map(v => ({value: v, name: numberWord(key, v, row), pick: v === facts.pick}))}]};
  }
  return {kind: "text", groups: []};
}

const acts = key => /-adapter-version$/.test(key);

// The value that takes a change back.
function before(row) {
  if (hasValue(row.value)) return String(row.value);
  if (row.key === "failover-order" || row.key === "worker-allow-commands" || row.key === "worker-read-dirs") return "";
  return row.key === "worker-test-command" ? "\"\"" : "default";
}

// What is drawn and not open yet, with the sentence a press on it gets.
const soon = {"work-mode": {auto: "Auto is locked in this version and comes back soon. In Manual you order each step of the same work."}};

const groupTitles = {mode: "Control", providers: "Engines and workers", review: "Review and checks", architecture: "Architecture",
  limits: "Rework", advanced: "Timing and recovery", computer: "This computer", build: "Fixed in this build"};

export function mountConsoleSettings(root, host) {
  const doc = root.ownerDocument;
  let items = [], signature, disposed = false, running = Promise.resolve(), pending = 0;
  let openKey, moreOpen = false, query = "", project, layout;
  const cells = new Map(), sections = [];
  // key → the value on its way; key → {text, tone, undo}; key → draft of a text.
  const wanted = new Map(), notes = new Map(), drafts = new Map(), kept = new Map();

  function add(parent, tag, text, cls) {
    const node = doc.createElement(tag);
    if (cls) node.className = cls;
    if (text != null) node.textContent = visible(text);
    parent.appendChild(node);
    return node;
  }
  function button(parent, label, id, click, cls) {
    const b = add(parent, "button", label, cls);
    b.type = "button";
    b.dataset.focus = id;
    b.onclick = click;
    return b;
  }
  const calm = () => typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
  // Movements take their time and curve from the page's tokens.
  function move(el, frames, token = "--motion-base") {
    if (typeof el.animate !== "function" || doc.hidden || calm()) return;
    const style = getComputedStyle(el);
    el.animate(frames, {duration: parseFloat(style.getPropertyValue(token)) || 180,
      easing: style.getPropertyValue("--motion-ease").trim() || "ease-out"});
  }
  const arrive = el => move(el, {opacity: [0, 1], transform: ["translateY(6px)", "none"]});

  root.replaceChildren();
  const view = add(root, "section", null, "cv console-settings");
  const top = add(view, "div", null, "cs-top");
  const words_ = add(top, "div", null, "cs-title");
  add(words_, "h1", "Settings");
  const says = add(words_, "p", "", "cv-says");
  const live = add(view, "p", "", "cs-live");
  live.setAttribute("role", "status");
  const few = add(view, "div", null, "cs-few");
  const more = button(view, null, "more", () => {
    moreOpen = !moreOpen;
    if (!moreOpen) query = find.value = "";
    filter();
    if (moreOpen) { arrive(rest); find.focus(); }
  }, "cv-act cs-more");
  const moreName = add(more, "span", "More settings"), moreCount = add(more, "small", "");
  const find = add(view, "input", null, "cv-find cs-find");
  find.type = "search";
  find.placeholder = "Find a setting";
  find.autocomplete = "off";
  find.dataset.focus = "find";
  find.setAttribute("aria-label", "Find a setting");
  find.oninput = () => {
    query = find.value.trim().toLowerCase();
    filter();
    find.scrollIntoView?.({block: "nearest"});
  };
  const rest = add(view, "div", null, "cs-rest");
  const past = add(view, "section", null, "cs-section");
  let told, sentKey = "[]";
  const sent = doc.createElement("section"), sentRows = new Map();
  sent.className = "cs-section";
  add(sent, "h2", "What Marshal may send");
  const sentCells = add(sent, "div", null, "cs-cells");
  const none = add(view, "p", "", "cs-none");
  const foot = add(view, "div", null, "cs-foot");
  if (host.docsURL) {
    const docs = add(foot, "a", "Documentation");
    docs.href = host.docsURL;
    docs.target = "_blank";
    docs.rel = "noopener noreferrer";
    docs.dataset.focus = "docs";
  }
  add(foot, "span", "This page is on this computer only, and its link acts for you: keep it private.");
  const format = add(foot, "span", "");

  const itemOf = key => items.find(x => x.row.key === key);

  function say(key, text, tone, undo, value) {
    live.textContent = visible(text);
    const note = {text, tone, undo, value};
    notes.set(key, note);
    if (undo) setTimeout(() => { if (notes.get(key) === note) { notes.delete(key); paint(key); } }, 9000)?.unref?.();
    paint(key);
  }

  // Changes go one after another. A second press on the same setting waits
  // its turn and is the one that counts.
  function send(key, value, shown, pin, restart) {
    if (disposed || !itemOf(key) || (!pin && itemOf(key).lock) || (restart && !itemOf(key).restart)) return;
    if (!pin && wanted.get(key)?.value === value) return;
    const request = {value, shown}, from = before(itemOf(key).row);
    if (!pin) wanted.set(key, request);
    pending++;
    say(key, acts(key) ? "Working on it…" : "Saving…", "wait");
    running = running.then(async () => {
      const item = itemOf(key);
      if (disposed || !item || (!pin && wanted.get(key) !== request) || (restart && !item.restart)) return;
      let note;
      try {
        const receipt = await host.submit(pin ? item.pin : restart ? item.restart : item.cap, value, item.project);
        const applied = receipt?.status === "applied";
        if (applied && drafts.get(key)?.value === value) drafts.delete(key);
        note = [receipt?.result || receipt?.text || (applied ? "Saved." : "Check the receipt before trying again."),
          applied ? "ok" : "bad", applied && !pin && !restart && !acts(key) && from !== value ? from : undefined, applied && !pin && !restart ? value : undefined];
      } catch (error) {
        note = [error?.message || "Could not check the change.", "bad"];
      }
      if (disposed) return;
      if (pin || wanted.get(key) === request) {
        wanted.delete(key);
        say(key, ...note);
      }
    }).finally(() => { pending--; });
  }

  // A press on the value that is set changes nothing. It reads the settings
  // again and says so, for instance after a change with an unknown outcome.
  async function recheck(item, value, name) {
    const key = item.row.key;
    if (disposed || pending) return;
    say(key, "Checking…", "wait");
    let now;
    try { now = await host.check?.(key); } catch { now = null; }
    if (disposed || pending) return;
    say(key, now === null ? "Could not check the current value." :
      now === undefined || now === value || now === item.row.value ? "Already set to " + name + "." : "It is now " + now + ".", now === null ? "bad" : "");
  }

  function press(key, choice) {
    const item = itemOf(key);
    if (!item || item.lock) return;
    if (choice.soon) return say(key, choice.soon);
    const value = choice.send ?? choice.value, on = wanted.has(key) ? wanted.get(key).value === value : choice.checked;
    if (on && !item.outside && !(choice.pick && item.facts.overridden && item.facts.restoreValue !== undefined)) return recheck(item, value, choice.name);
    send(key, choice.pick && item.facts.restoreValue !== undefined ? item.facts.restoreValue : value, value);
  }

  // ---- one setting
  function cell(parent, item) {
    const key = item.row.key;
    const el = add(parent, "section", null, "cs-cell");
    el.dataset.key = key;
    const head = button(el, null, "row-" + key, () => {
      const same = openKey === key, was = openKey;
      if (!same) reveal(key);
      openKey = same ? undefined : key;
      if (was) paint(was);
      paint(key);
      if (!same) arrive(cells.get(key).details);
    }, "cs-head");
    const name = add(head, "span", "", "cs-name");
    const tail = add(head, "span", "Details", "cs-tail");
    const c = {el, head, name, tail, control: add(el, "div", null, "cs-control"), lead: add(el, "p", "", "cs-lead"),
      note: add(el, "div", null, "cs-note"), details: add(el, "div", null, "cs-detail")};
    cells.set(key, c);
    return c;
  }

  // reveal shows a setting that is behind "More settings".
  function reveal(key) {
    if (!sections.some(s => s.rest && s.keys.includes(key)) || moreOpen) return;
    moreOpen = true;
    filter();
    cells.get(key).el.scrollIntoView?.({block: "center"});
  }

  function setText(node, text) {
    const shown = visible(text);
    if (node.textContent !== shown) node.textContent = shown;
  }

  let activeList;
  function closeList(focus = false) {
    if (!activeList) return;
    const {toggle, set} = activeList;
    activeList = undefined;
    set.hidden = true;
    toggle.setAttribute("aria-expanded", "false");
    if (focus) toggle.focus({preventScroll: true});
  }

  function group(c, item, offer, g, index, offset) {
    const key = item.row.key;
    const box = add(c.control, "div", null, "cs-group");
    if (g.label) add(box, "span", g.label, "cs-glabel");
    const listed = !!g.label || g.choices.length > 4 || g.choices.reduce((n, o) => n + o.name.length, 0) > 26;
    const title = item.label + (g.label ? ", " + g.label : "");
    const toggle = listed && button(box, "", key + ":list-" + index, () => {
      if (!set.hidden) return closeList(true);
      closeList();
      activeList = {toggle, set};
      toggle.setAttribute("aria-expanded", "true");
      set.hidden = false;
      const selected = made.find(m => !m.b.disabled && m.b.getAttribute("aria-checked") === "true") || made.find(m => !m.b.disabled);
      selected?.b.focus();
      arrive(set);
    }, "cs-list-toggle");
    if (toggle) toggle.setAttribute("aria-expanded", "false");
    const set = add(box, "div", null, "cs-options" + (offer.numbered ? " cs-numbered" : ""));
    set.setAttribute("role", "radiogroup");
    set.setAttribute("aria-label", title);
    if (listed) {
      set.className += " cs-list";
      set.hidden = true;
      box.onkeydown = event => {
        if (event.key !== "Escape" || set.hidden) return;
        event.stopPropagation();
        event.preventDefault();
        closeList(true);
      };
      box.onfocusout = event => {
        if (!box.contains(event.relatedTarget) && activeList?.set === set) closeList();
      };
    }
    const thumb = add(set, "i", null, "cs-thumb");
    const made = g.choices.map((choice, i) => {
      const b = button(set, null, key + ":option-" + (offset + i), () => {
        if (listed) closeList(true);
        press(key, c.offer.groups[index].choices[i]);
      });
      b.setAttribute("role", "radio");
      const rank = offer.numbered && add(b, "small", "", "cs-rank");
      if (choice.engine && !choice.model && !choice.level) engineMark(add(b, "i"), {provider: choice.engine});
      const label = add(b, "span", choice.name);
      if (choice.pick) {
        b.dataset.pick = "";
        b.title = "Marshal’s pick";
      }
      if (choice.soon) {
        b.setAttribute("aria-disabled", "true");
        b.className = "cs-soon";
        add(b, "small", "Soon");
      }
      if (choice.forbidden) b.disabled = true;
      if (choice.forbidden || choice.meaning) b.title = [b.title, visible(choice.forbidden || choice.meaning)].filter(Boolean).join(" · ");
      b.onkeydown = event => {
        const last = made.length - 1;
        const next = {ArrowLeft: i - 1, ArrowUp: i - 1, ArrowDown: i + 1, ArrowRight: i + 1, Home: 0, End: last}[event.key];
        if (typeof next !== "number") return; // Enter and Space press the choice.
        const step = ["ArrowLeft", "ArrowUp", "End"].includes(event.key) ? -1 : 1;
        let cursor = (next + made.length) % made.length;
        while (made[cursor].b.disabled && cursor !== i) cursor = (cursor + step + made.length) % made.length;
        const target = made[cursor].b;
        made.forEach(m => { m.b.tabIndex = m.b === target ? 0 : -1; });
        target.focus();
        event.preventDefault();
        event.stopPropagation();
      };
      return {b, label, rank};
    });
    return {set, thumb, made, toggle, title, at: null};
  }

  function flip(c, item, g) {
    const key = item.row.key;
    const on = g.choices.find(o => o.value === "on"), off = g.choices.find(o => o.value === "off");
    const b = button(c.control, null, key + ":switch", () => {
      const now = c.offer.groups[0].choices.find(o => o.checked)?.value;
      press(key, c.offer.groups[0].choices.find(o => o.value === (now === "on" ? "off" : "on")));
    }, "cv-switch");
    b.setAttribute("role", "switch");
    b.setAttribute("aria-label", item.label);
    add(b, "i");
    const word = add(b, "span", "");
    return {b, word, on, off};
  }

  function writer(parent, item) {
    const key = item.row.key;
    const form = add(parent, "form"), draft = drafts.get(key);
    const field = add(form, "input");
    field.type = "text";
    field.dataset.focus = key + ":value";
    field.setAttribute("aria-label", item.label);
    field.value = draft?.value ?? visible(item.row.value);
    field.oninput = () => { drafts.set(key, {value: field.value, revision: drafts.get(key)?.revision ?? itemOf(key).cap.revision}); };
    const stale = draft && draft.revision !== item.cap.revision;
    if (stale) {
      add(parent, "p", "Settings changed. Reload the current value before editing again.");
      button(form, "Reload", key + ":reload", () => { drafts.delete(key); cells.get(key).drawn = ""; paint(key); }, "cv-act");
    } else button(form, "Save", key + ":apply", null, "cv-act first").type = "submit";
    form.onsubmit = event => {
      event.preventDefault();
      const now = drafts.get(key);
      if (now && now.revision === itemOf(key).cap.revision) send(key, now.value);
    };
  }

  // The words under the control: what Marshal would choose and why when the
  // server says so, else what the setting is for.
  function lead(item, offer) {
    const {facts} = item;
    if (item.lock) return item.lock === "Read only here." ? "" : "Locked · " + item.lock;
    if (facts.pick) {
      const why = facts.why || facts.reason || item.sentence || "";
      const picked = offer.groups.flatMap(g => g.choices.filter(o => o.pick && !o.checked).map(o => o.name));
      // A reason that begins with the number it chose needs no number before it.
      if (picked.length === 1 && why.split(" ", 1)[0] === picked[0]) return why;
      return [picked.join(" · "), why].filter(Boolean).join(" — ");
    }
    if (item.claude) return "Marshal reads your Claude sign-in token only to show limits. Access is read-only.";
    const chosen = item.models && offer.groups[0]?.choices.find(o => o.checked)?.meaning;
    return item.sentence || chosen || item.help || "";
  }

  function paint(key) {
    const item = itemOf(key), c = cells.get(key);
    if (disposed || !item || !c) return;
    const {row, facts} = item, open = openKey === key;
    const sent = wanted.get(key);
    // A second click on Thinking must keep a model still being saved.
    const offer = c.offer = offers(sent && item.models ? {...item, row: {...row, value: sent.value}} : item, kept);
    for (const g of offer.groups) for (const o of g.choices) {
      const value = o.send ?? o.value;
      o.checked = sent && offer.groups.length === 1 ? sent.shown === value || sent.value === value :
        sent ? sent.value.split(" ")[offer.groups.indexOf(g)] === o.value : o.value === g.current;
    }
    const known = offer.groups.length ? "" : row.value || row.effective;
    setText(c.name, item.label);
    if (c.summary) setText(c.summary, row.value === "none none" ? "Engine’s own" : stillWord(item, offer));
    c.el.dataset.value = String(item.current);
    c.el.dataset.busy = sent ? "true" : "false";
    c.head.setAttribute("aria-expanded", String(open));
    c.tail.textContent = open ? "Close" : "Details";

    // The control is built again only when what it offers changes, so that a
    // press is seen as one movement.
    const shape = JSON.stringify([item.lock ? "locked" : offer.kind, item.lock ? [item.current, item.reason] : "", !offer.groups.length && known, offer.acts,
      offer.groups.map(g => [g.label, g.choices.map(o => [o.value, o.name, o.pick, o.forbidden, o.level])])]);
    if (shape !== c.shape) {
      const focus = c.control.contains(doc.activeElement) ? doc.activeElement.dataset.focus : "";
      const old = c.sets?.map(s => s.at);
      c.shape = shape;
      if (activeList && c.control.contains(activeList.set)) closeList();
      c.control.replaceChildren();
      c.sets = c.flip = undefined;
      if (item.lock) {
        const still = add(c.control, "p", null, "cs-still");
        add(still, "b", stillWord(item, offer));
        if (item.reason && item.reason !== item.lock) add(still, "span", item.reason, "cs-reason");
      } else if (offer.kind === "switch") c.flip = flip(c, item, offer.groups[0]);
      else if (offer.groups.length) {
        let offset = 0;
        c.sets = offer.groups.map((g, i) => { const made = group(c, item, offer, g, i, offset); offset += g.choices.length; if (old?.[i]) made.at = old[i]; return made; });
      } else {
        const still = add(c.control, "p", null, "cs-still");
        const act = offer.acts;
        add(still, hasValue(known) && !act ? "code" : "b", !hasValue(known) ? "Nothing set" : act ? known.charAt(0).toUpperCase() + known.slice(1) : known);
        if (act) for (const v of act) button(still, v, key + ":" + v, () => send(key, v), "cs-quiet");
        else button(still, hasValue(known) ? "Change" : "Write one", key + ":write", () => {
          if (openKey !== key) c.head.onclick();
          root.querySelectorAll("[data-focus]").forEach?.(n => { if (n.dataset.focus === key + ":value") n.focus(); });
        }, "cs-quiet");
        if (hasValue(known) && !act) button(still, "Clear", key + ":clear", () => send(key, key === "worker-test-command" ? "\"\"" : ""), "cs-quiet");
      }
      if (focus) Array.from(c.control.querySelectorAll("[data-focus]")).find(n => n.dataset.focus === focus)?.focus({preventScroll: true});
    }
    if (c.flip) {
      const on = offer.groups[0].choices.find(o => o.checked)?.value === "on";
      c.flip.b.setAttribute("aria-checked", String(on));
      setText(c.flip.word, on ? "On" : "Off");
    }
    c.sets?.forEach((s, i) => {
      const at = offer.groups[i].choices.findIndex(o => o.checked);
      const order = offer.numbered && (sent ? sent.value.split(",") : orderOf(row));
      s.made.forEach(({b, rank}, n) => {
        b.setAttribute("aria-checked", String(n === at));
        if (rank) setText(rank, String(order.indexOf(offer.groups[i].choices[n].value) + 1));
        if (!s.set.contains(doc.activeElement)) b.tabIndex = n === Math.max(0, at) ? 0 : -1;
      });
      if (s.toggle) {
        const current = offer.groups[i].choices[at];
        const name = current?.name || stillWord(item, offer);
        setText(s.toggle, name);
        s.toggle.setAttribute("aria-label", s.title + ", " + visible(name));
        s.toggle.title = current?.pick ? "Marshal’s pick" : "";
        if (current?.pick) s.toggle.dataset.pick = "";
        else delete s.toggle.dataset.pick;
      } else place(s, s.made[at]?.b);
    });
    const reason = lead(item, offer);
    const longHelp = !item.lock && !item.claude && reason.length > 90;
    const now = standing(row, item.facts.pick);
    setText(c.lead, [now, longHelp || now && item.facts.pick ? "" : reason].filter(Boolean).join(" "));
    c.lead.hidden = !c.lead.textContent;

    const note = notes.get(key), noteKey = JSON.stringify([note, !!item.restart, item.outside, item.cap?.warning]);
    if (noteKey !== c.noteKey) {
      c.noteKey = noteKey;
      c.note.replaceChildren();
      if (note) {
        const line = add(c.note, "p", null, "cs-said cs-" + (note.tone || "plain"));
        add(line, "span", note.text);
        if (note.undo !== undefined) button(line, "Undo", key + ":undo", () => { notes.delete(key); send(key, note.undo); }, "cs-quiet");
        if (note.value !== undefined && item.restart) button(line, "Restart the chat now", key + ":restart", () => send(key, note.value, undefined, false, true), "cs-quiet");
        if (note.tone !== "wait") arrive(line);
      }
      if (item.outside && !item.lock) add(c.note, "p", item.outside.replace(/^c/, "C").replace(/;.*$/, "") + ". Press the value to keep it.", "cs-said cs-warn");
      else if (item.outside) add(c.note, "p", "Changed outside Marshal.", "cs-said cs-warn");
      if (item.cap?.warning) add(c.note, "p", item.cap.warning, "cs-said");
    }

    const {cap, pin, restart, ...rest_} = item;
    const drawn = open ? JSON.stringify([rest_, cap?.revision, !!pin, !!restart, drafts.get(key)?.revision]) : "";
    if (drawn !== c.drawn) {
      const inside = c.details.contains(doc.activeElement) && doc.activeElement, focus = inside?.dataset?.focus, caret = inside?.selectionStart;
      c.drawn = drawn;
      c.details.replaceChildren();
      if (open) {
        const free = !item.lock && !item.values.length;
        if (free && (offer.kind === "text" || !item.models)) writer(c.details, item);
        else if (free) {
          if (key !== "marshal-choice" && row.value !== "none none") button(c.details, "Let the engine use its own", key + ":own", () => send(key, "none none"), "cv-act");
          add(c.details, "p", item.models.models.length ? "Another model of this engine:" : "Marshal has no list of this engine’s models here. One can be written, with a thinking level:");
          writer(c.details, item);
        }
        if (item.restart) button(c.details, "Restart the chat with this now", key + ":restart-now", () => send(key, String(row.value), undefined, false, true), "cv-act");
        if (longHelp && reason !== item.help) add(c.details, "p", reason);
        if (item.help && item.help !== c.lead.textContent) add(c.details, "p", item.help);
        const table = add(c.details, "dl", null, "cs-facts");
        const fact = (name, value) => { if (hasValue(value)) { add(table, "dt", name); add(table, "dd", value); } };
        fact("Now", hasValue(row.effective) ? shown(item, row.effective) : "");
        fact("Next", row.next !== row.effective && hasValue(row.next) ? shown(item, row.next) : "");
        fact("Applies", row.applies);
        fact("Set by", sourceText(row) || "Unknown");
        fact("Holds for", row.scope === "user" ? "you, in every project" : row.scope === "build" ? "this build" : row.scope);
        fact("Seen", facts.age);
        if (row.ownerOnly) add(c.details, "p", "Only you can change this, never the Marshal or a worker.");
        if (item.pin) {
          button(c.details, "Keep this value", key + ":pin", () => send(key, key, "", true), "cv-act");
          add(c.details, "p", "Then Marshal does not change it by itself.");
        } else if (item.pinned) add(c.details, "p", "You keep this value. Marshal does not change it by itself.");
      }
      if (focus) {
        const target = Array.from(c.details.querySelectorAll("[data-focus]")).find(n => n.dataset.focus === focus);
        target?.focus({preventScroll: true});
        if (caret != null) target?.setSelectionRange?.(caret, caret);
      }
    }
    c.details.hidden = !open;
  }

  // A value that cannot be pressed, in the words of its choices.
  function stillWord(item, offer) {
    if (item.reason) return item.current;
    if (item.models) {
      const [model, level] = String(item.row.value).split(/\s+/);
      return modelAndLevel(model, level, item.models.models);
    }
    if (offer.numbered) return orderOf(item.row).map(nameOf).join(", then ");
    const value = item.row.value === "" ? "default" : String(item.row.value ?? "");
    return offer.groups[0]?.choices.find(o => o.value === value)?.name || shown(item, value === "default" ? item.current : value);
  }

  // A value of the server in the words of the page.
  function shown(item, value) {
    const text = String(value), order = engineOrder(text), pair = item.models && /^(\S+) · effort (\S+)$/.exec(text);
    if (pair) return modelAndLevel(pair[1], pair[2], item.models.models);
    if (order.length && order.length === text.split(",").length) return order.map(nameOf).join(", then ");
    return (text === "any" ? "Any" : item.options?.[text]?.[0]) || amount(text, /^\d+$/.test(text) ? item.row.units : "");
  }

  // The lit field glides to the choice. It is placed at once and moved from
  // where it was, so nothing but a transform is animated.
  function place(s, b) {
    if (!b || typeof b.getBoundingClientRect !== "function" || !b.offsetWidth) { if (!b) s.thumb.hidden = true; return; }
    s.thumb.hidden = false;
    const at = {x: b.offsetLeft, y: b.offsetTop, w: b.offsetWidth, h: b.offsetHeight}, was = s.at;
    if (was && was.x === at.x && was.y === at.y && was.w === at.w && was.h === at.h) return;
    Object.assign(s.thumb.style, {left: at.x + "px", top: at.y + "px", width: at.w + "px", height: at.h + "px"});
    s.at = at;
    if (was) move(s.thumb, {transform: [`translate(${was.x - at.x}px, ${was.y - at.y}px) scaleX(${was.w / at.w})`, "none"]});
  }
  function replace() {
    for (const c of cells.values()) c.sets?.forEach(s => { if (s.toggle) return; s.at = null; place(s, s.made.find(({b}) => b.getAttribute?.("aria-checked") === "true")?.b); });
  }
  function replaceAll() {
    replace();
    for (const r of sentRows.values()) { r.at = null; place(r, r.made.get(r.chosen)); }
  }
  const watcher = typeof ResizeObserver === "function" ? new ResizeObserver(replaceAll) : null;
  watcher?.observe(view);

  // ---- the page
  function plan() {
    const left = items.map(i => i.row.key), take = keys => keys.filter(k => left.includes(k)).map(k => left.splice(left.indexOf(k), 1)[0]);
    const first = firstKeys.map(keys => keys.find(k => itemOf(k) && itemOf(k).row.scope !== "build")).filter(Boolean);
    const workers = engines.map(e => e + "-worker-choice");
    const out = [
      {title: "Work", keys: take(first.filter(k => !workers.includes(k)))},
      {title: "Models", keys: take([engineKey, "marshal-choice"])},
      {title: "Worker models", keys: take(workers), workers: true},
      {title: "Look", keys: [], status: !!host.editStatus, nav: !!items.length && !!host.sections}
    ];
    const groups = new Map(Object.keys(groupTitles).map(g => [g, []]));
    for (const key of left) groups.get(groupTitles[itemOf(key).group] ? itemOf(key).group : "advanced").push(key);
    for (const [g, keys] of groups) out.push({title: groupTitles[g], keys, rest: true});
    return out.filter(s => s.keys.length || s.status || s.nav);
  }

  // The shell owns navigation and remembers the choice across visits.
  let navigation;
  const phone = typeof matchMedia === "function" && matchMedia("(max-width:719px)");
  phone?.addEventListener?.("change", filter);
  function drawSections() {
    if (!navigation) return;
    const selected = host.sections.current();
    for (const [value, b] of navigation) b.setAttribute("aria-pressed", String(value === selected));
  }

  function build() {
    const next = plan(), key = JSON.stringify(next);
    if (key === layout) return;
    layout = key;
    cells.clear();
    few.replaceChildren();
    rest.replaceChildren();
    sections.length = 0;
    navigation = undefined;
    closeList();
    for (const s of next) {
      const box = add(s.rest ? rest : few, "section", null, "cs-section");
      add(box, "h2", s.title);
      const body = add(box, "div", null, "cs-cells");
      for (const k of s.keys) {
        if (!s.workers) { cell(body, itemOf(k)); continue; }
        const engine = itemOf(k).models.engine;
        const fold = button(body, null, k + ":fold", () => {
          c.el.hidden = !c.el.hidden;
          fold.setAttribute("aria-expanded", String(!c.el.hidden));
          if (!c.el.hidden) { arrive(c.el); replace(); }
        }, "cs-fold");
        fold.setAttribute("aria-expanded", "false");
        engineMark(add(fold, "i"), {provider: engine});
        add(fold, "span", nameOf(engine));
        const summary = add(fold, "span", "", "cs-summary");
        const c = cell(body, itemOf(k));
        c.fold = fold;
        c.summary = summary;
        c.el.hidden = true;
      }
      const look = [];
      if (s.nav) {
        const row = add(body, "section", null, "cs-cell cs-navigation");
        look.push({row, desktop: true, terms: "sections menu from the m rail of icons"});
        add(row, "span", "Sections", "cs-name");
        const options = add(row, "div", null, "cs-options");
        options.setAttribute("role", "group");
        options.setAttribute("aria-label", "Sections");
        navigation = new Map();
        for (const [value, name] of [["menu", "Menu from the M"], ["icons", "Rail of icons"]]) {
          const b = button(options, name, "sections:" + value, () => {
            host.sections.choose(value);
            drawSections();
          });
          navigation.set(value, b);
        }
      }
      if (s.status) {
        const row = add(body, "section", null, "cs-cell");
        look.push({row, terms: "status line"});
        const line = add(row, "div", null, "cs-head");
        add(line, "span", "Status line", "cs-name");
        button(line, "Choose what it shows", "status-line", host.editStatus, "cs-quiet");
      }
      sections.push({...s, box, look});
    }
    rest.appendChild(sent);
  }

  function filter() {
    let found = 0, behind = 0;
    for (const s of sections) {
      let any = false;
      for (const key of s.keys) {
        const item = itemOf(key), hit = !query || (item.label + " " + key + " " + (item.sentence || "") + " " + (item.help || "")).toLowerCase().includes(query);
        const c = cells.get(key);
        if (c.fold) c.fold.hidden = !hit;
        c.el.hidden = !hit || !!c.fold && c.fold.getAttribute("aria-expanded") !== "true";
        if (hit) { any = true; found++; }
        if (s.rest) behind++;
      }
      for (const {row, terms, desktop} of s.look) {
        row.hidden = !!(desktop && phone.matches) || !terms.includes(query);
        if (!row.hidden) { any = true; found++; }
      }
      s.box.hidden = !any;
    }
    rest.hidden = !moreOpen && !query;
    sent.hidden = !sentRows.size || !!query && !sent.textContent.toLowerCase().includes(query);
    past.hidden = !moreOpen || !!query;
    if (!sent.hidden) found++;
    more.hidden = !items.length && !sentRows.size && !past.textContent;
    more.setAttribute("aria-expanded", String(moreOpen));
    moreName.textContent = moreOpen ? "Fewer settings" : "More settings";
    moreCount.textContent = moreOpen || !behind ? "" : String(behind + sentRows.size);
    setText(none, !items.length ? "No settings reported yet." : query && !found ? "No setting is called that." : "");
    none.hidden = !none.textContent;
    find.hidden = !moreOpen;
    view.dataset.searching = String(!!query);
    setText(says, !items.length ? "" : items.every(i => i.lock) ? "Read only here. The values can be seen, not changed." :
      "One press changes a value, and it works at once.");
    replaceAll();
  }

  // The two choices of what is sent, each one press.
  function sending(frame) {
    const caps = sendsOf(frame, host);
    const key = JSON.stringify(caps.map(c => [c.op, c.values]));
    if (key !== sentKey) {
      sentKey = key;
      sentCells.replaceChildren();
      sentRows.clear();
      for (const {op, values} of caps) {
        const {name, hint, say} = sends[op], el = add(sentCells, "section", null, "cs-cell"), r = {made: new Map(), at: null};
        add(add(el, "div", null, "cs-head"), "span", name, "cs-name");
        r.set = add(add(el, "div", null, "cs-control"), "div", null, "cs-options");
        r.set.setAttribute("role", "group");
        r.set.setAttribute("aria-label", name);
        r.thumb = add(r.set, "i", null, "cs-thumb");
        for (const value of (values || []).filter(v => say[v])) r.made.set(value, button(r.set, say[value], op + ":" + value, async () => {
          if (r.busy || r.chosen === value) return;
          r.busy = true;
          try { await host.choose(r.cap, value, r.made.get(value)); } catch { /* The page says what went wrong. */ } finally { r.busy = false; }
        }));
        add(el, "p", hint, "cs-lead");
        sentRows.set(op, r);
      }
      filter();
    }
    for (const cap of caps) {
      const r = sentRows.get(cap.op);
      r.cap = cap;
      r.chosen = sendsNow(frame, cap.op);
      for (const [value, b] of r.made) b.setAttribute("aria-pressed", String(value === r.chosen));
      place(r, r.made.get(r.chosen));
    }
  }

  // What was changed, by whom and when, the newest first.
  function record(changes) {
    const list = (changes || []).filter(c => c.key !== displayKey).sort((a, b) => Date.parse(b.at) - Date.parse(a.at)).slice(0, 10);
    const key = JSON.stringify([list, items.map(i => i.label)]);
    if (key === told) return;
    told = key;
    past.replaceChildren();
    if (!list.length) return;
    add(past, "h2", "Recent changes");
    const lines = add(past, "ul", null, "cs-past");
    const today = new Date().toDateString();
    for (const c of list) {
      // A model and its thinking level are one row here and two in the record.
      const part = /^(marshal|.+-worker)-(model|effort)$/.exec(c.key), pair = part && itemOf(part[1] + "-choice");
      const item = itemOf(c.key), at = new Date(c.at), line = add(lines, "li");
      const say = value => part ? (!hasValue(value) || ["default", "none"].includes(value) ? half(value) : part[2] === "model" ? modelName(value) : levelWord(value)) :
        !hasValue(value) ? "nothing" : item && steps[c.key] ? numberWord(c.key, value, item.row) : item ? shown(item, value) : nameOf(value) || value;
      add(line, "b", pair && pair.label + (part[2] === "effort" ? ", thinking" : "") || item?.label || host.settingMeta?.({key: c.key})?.label || c.key);
      add(line, "span", say(c.old) + " → " + say(c.new));
      add(line, "small", [c.actor === "owner" ? "you" : c.actor === "marshal" ? "Marshal" : c.actor, isNaN(at) ? "" :
        (at.toDateString() === today ? "" : at.toLocaleDateString("en", {month: "short", day: "numeric"}) + ", ") + at.toTimeString().slice(0, 5)].filter(Boolean).join(" · "));
    }
  }

  return {
    update(frame) {
      if (disposed) return;
      setText(format, frame.v ? "Page format " + frame.v : "");
      const updated = settingsRows(frame, host);
      for (const item of updated) {
        const [name, sentence] = words[item.row.key] || [], meta = host.settingMeta?.(item.row);
        item.label = name || spoken(item.label);
        item.help = spoken(item.help);
        item.sentence = sentence;
        item.options = meta?.opts;
        item.group = ["user", "machine", "project file"].includes(item.row.scope) && !/^(claude-chat-services|codex-home|(claude|codex)-adapter(-updates|-version)?)$/.test(item.row.key) ? "computer" : meta?.g;
      }
      // Passive frames can rotate the command token during typing. Refresh
      // authority without replacing the input, caret or keyboard position.
      const now = JSON.stringify(updated.map(({cap, pin, restart, ...others}) => [others, restart?.attemptId, cap?.revision, cap?.warning, pin?.revision]));
      if (now === signature) {
        drawSections();
        record(frame.settings?.changes);
        sending(frame);
        updated.forEach((entry, i) => { items[i].cap = entry.cap; items[i].restart = entry.restart; items[i].pin = entry.pin; });
        return;
      }
      signature = now;
      items = updated;
      if (project !== items[0]?.project) {
        project = items[0]?.project;
        openKey = undefined;
        wanted.clear();
        notes.clear();
        kept.clear();
        drafts.clear();
      }
      for (const key of drafts.keys()) if (!itemOf(key) || itemOf(key).lock) drafts.delete(key);
      build();
      drawSections();
      for (const {row} of items) paint(row.key);
      record(frame.settings?.changes);
      sending(frame);
      filter();
    },
    destroy() {
      disposed = true;
      phone?.removeEventListener?.("change", filter);
      watcher?.disconnect();
      root.replaceChildren();
    }
  };
}
