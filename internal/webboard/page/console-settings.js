// The Settings view: a chosen few in the order an owner changes them, the rest
// behind "More settings". Every value is one press, works at once and can be
// taken back. Mount once per Settings visit. Pass mergeChoiceRows and settingMeta from the
// Board, then call update(frame) on repaint and destroy() on route exit.
// submit(capability, value, projectId) runs the existing preview, confirmation
// and receipt flow for that exact snapshot. Return the receipt, never a link.
// Optional evidence(row) supplies only published facts, never inferred picks.
// The retained router owns Memory, report preview, explicit Send and Back.
const displayKey = "console-display";
const claudeLimitsKey = "read-claude-limits";
const pinKey = "setting-pin";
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

// Which engine a model row belongs to, and the models and thinking levels that
// engine has reported. Only the engine of the Marshal's conversation reports
// them; for another one the lists are absent, which is not "none".
function modelsFor(frame, key) {
  const pair = /^(.*?)(?:-worker)?-choice$/.exec(key);
  if (!pair) return undefined;
  const facts = frame.conversation?.facts, own = facts?.provider || frame.marshal?.provider || "";
  const engine = pair[1] === "marshal" ? own : pair[1];
  const known = !!facts && facts.provider === engine;
  const list = choices => known ? (choices?.options || []).map(o => ({value: o.id, name: o.name || o.id, meaning: o.meaning, forbidden: o.forbidden})) : [];
  const worker = frame.workers?.find(w => w.provider === engine);
  return {engine, models: list(facts?.model), levels: list(facts?.level), installed: worker?.installed ?? known};
}

function settingsRows(frame, host) {
  const actions = frame.settingsActions || {};
  const source = frame.settings?.rows || [];
  const listed = (host.mergeChoiceRows ? host.mergeChoiceRows(source) : source)
    .filter(row => row.key !== displayKey);
  const first = firstKeys.map(keys => keys.map(key => listed.find(row => row.key === key && row.scope !== "build"))
    .find(Boolean)).filter(Boolean);
  const rows = first.concat(listed.filter(row => !first.includes(row)));
  const display = actions.console;
  if (display?.preference) {
    rows.push({
      key: displayKey, value: display.preference.hideDots ? "off" : "on",
      scope: "user", source: "Console preferences", ownerOnly: true,
      help: "Show faint dots in empty space on the welcome screen."
    });
  }
  return rows.map(row => {
    const dots = row.key === displayKey;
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
    const meta = dots ? {label: "Backdrop"} : host.settingMeta?.(row);
    const facts = dots ? {pick: "on", overridden: row.value === "off"} : host.evidence?.(row) ||
      (row.pick ? {pick: row.pick, why: row.pickReason, observed: true} : {});
    const values = dots ? ["on", "off"] : cap?.values || [];
    const writable = cap?.token && host.submit && (!claude || values.length);
    const lock = row.lockedReason || (writable ? "" : "Read only on this Board.");
    const value = hasValue(row.value) ? row.value : row.effective;
    const current = hasValue(value) ? value : "Unknown";
    // The Board's read-only fallback explains editing, not a missing value.
    let reason = "";
    if (/^(unknown|not available)$/i.test(String(current).trim())) {
      reason = row.lockedReason?.trim() || facts.reason?.trim() ||
        (hasValue(value) ? "No reason provided." : "No value reported.");
    }
    return {row, cap, pin, pinned, outside, models: modelsFor(frame, row.key), lock, facts, values, dots, claude, current, reason, label: meta?.label || row.key,
      help: facts.reason || row.help || meta?.help, project: actions.projectId,
      display: dots ? display : null};
  });
}

// Only Board display text belongs here. Never render a capability, request,
// confirmation, raw transport exception or authenticated link.
function visible(value) {
  return String(value ?? "").replace(/\S*token(?:=|%3d)\S*/gi, "[hidden]");
}

const engineNames = {any: "Any", claude: "Claude", codex: "Codex", agy: "agy", opencode: "OpenCode"};

// The short name and the one sentence of the settings that stand first. The
// others keep the words of the Board and of the catalogue.
const words = {
  "failover-order": ["Build engine", "Gets new work first. The others follow when it has no room."],
  "review-provider": ["Review engine", "Reads every finished task before it counts."],
  "global-cap": ["Workers at once", "How many tasks are built side by side."],
  "worker-test-command": ["Checks before hand-in", "The command a worker runs before it hands in a Manual task."],
  "worker-allow-commands": ["Allowed without asking", "Commands a Claude or agy worker may run by itself."],
  "work-mode": ["Mode for a new goal", "Auto goes from stage to stage by itself. Manual waits for you at each. A change starts a new conversation."],
  "marshal-choice": ["The Marshal", "The model that talks with you, plans and decides. It applies from the next conversation."],
  "claude-worker-choice": ["Claude workers", "New Claude tasks start with it."], "codex-worker-choice": ["Codex workers", "New Codex tasks start with it."],
  "agy-worker-choice": ["agy workers", "New agy tasks start with it."], "opencode-worker-choice": ["OpenCode workers", "New OpenCode tasks start with it."],
  [displayKey]: ["Backdrop", "Faint dots in the empty space of the first screen."]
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

function numberWord(key, value, row) {
  const limit = /-limit$/.test(key) && !zeros[key];
  if (value === "0" && (zeros[key] || limit)) {
    const automatic = limit || key === "global-cap";
    return (zeros[key] || "Automatic") + (automatic && row.value === "0" && row.effective > 0 ? " · " + row.effective : "");
  }
  if (value === "default") return "Usual" + (!hasValue(row.value) && hasValue(row.effective) ? " · " + amount(row.effective, row.units) : "");
  return amount(value, row.units);
}

// A model's id in the form people say it: "gpt-6.2-sol" is "GPT 6.2 Sol".
const modelWord = id => id.replace(/^gpt\b/, "GPT").split("-").map(w => w.charAt(0).toUpperCase() + w.slice(1)).join(" ");
const levelWord = id => ({xhigh: "Extra high"})[id] || id.charAt(0).toUpperCase() + id.slice(1);
const half = value => !value || value === "default" ? "Default" : value === "none" ? "Engine’s own" : value;

// drawModelMark is the one place that draws the mark of an engine or a model.
// The page's own particles take it over once consoleModelMark is there.
export function drawModelMark(el, facts) {
  el.dataset.engine = facts.engine || "";
  if (facts.level) el.dataset.level = facts.level;
  el.setAttribute("aria-hidden", "true");
  globalThis.consoleModelMark?.(el, facts);
}

// What a row offers to press: groups of choices, each with the value that a
// press sends. Nothing here decides what is allowed; the server does.
function offers(item) {
  const {row, facts, values, models} = item, key = row.key, value = String(row.value ?? "");
  if (item.dots || values.length) {
    const flip = values.length === 2 && values.includes("on") && values.includes("off");
    return {kind: flip ? "switch" : "row", groups: [{current: value, choices: values.map(v => ({value: v,
      name: engineNames[v] || item.options?.[v]?.[0] || v.charAt(0).toUpperCase() + v.slice(1),
      meaning: item.options?.[v]?.[1], engine: engineNames[v] && v !== "any" ? v : "", pick: v === facts.pick}))}]};
  }
  if (models) {
    const [model = "default", level = "default"] = value.split(/\s+/);
    const [pickModel, pickLevel] = String(facts.pick || "").split(/\s+/);
    // A list the engine did not report holds what is known: the value in use,
    // Marshal's pick and the two words that every engine takes.
    const list = (known, current, pick, word) => {
      const out = known.map(o => o.name === o.value ? {...o, name: word(o.value)} : o);
      for (const v of [current, pick]) if (v && !["default", "none"].includes(v) && !out.some(o => o.value === v)) out.unshift({value: v, name: word(v)});
      out.push({value: "default", name: "Default", meaning: "Marshal’s usual choice for this engine."});
      if (current === "none") out.push({value: "none", name: "Engine’s own", meaning: "Whatever the engine itself starts with."});
      return out;
    };
    return {kind: "row", groups: [
      {label: "Model", current: model, choices: list(models.models, model, pickModel, modelWord).map(o => ({...o, send: o.value + " " + level, engine: models.engine, model: o.value, level, pick: o.value === pickModel}))},
      {label: "Thinking", current: level, choices: list(models.levels, level, pickLevel, levelWord).map(o => ({...o, meaning: "", send: model + " " + o.value, pick: o.value === pickLevel}))}
    ]};
  }
  if (key === "failover-order") {
    const order = String(row.effective || value).split(",").map(v => v.trim()).filter(v => engineNames[v]);
    if (order.length < 2) return {kind: "text", groups: []};
    const first = String(facts.pick || "").split(",")[0];
    return {kind: "row", numbered: true, groups: [{current: order[0], choices: order.map(v => ({value: v, name: engineNames[v], engine: v,
      send: [v, ...order.filter(o => o !== v)].join(","), pick: v === first}))}]};
  }
  const list = steps[key] || (/^(codex|claude|agy|opencode)-limit$/.test(key) ? ["0", "1", "2", "3", "4"] : null);
  if (list) {
    const current = value === "" ? "default" : value, all = list.slice();
    for (const v of [current, facts.pick]) if (v && !all.includes(v)) all.push(v);
    return {kind: "row", groups: [{current, choices: all.map(v => ({value: v, name: numberWord(key, v, row), pick: v === facts.pick}))}]};
  }
  return {kind: "text", groups: []};
}

// The value that takes a change back.
function before(row) {
  if (hasValue(row.value)) return String(row.value);
  if (row.key === "failover-order" || row.key === "worker-allow-commands" || row.key === "worker-read-dirs") return "";
  return row.key === "worker-test-command" ? "\"\"" : "default";
}

const groupTitles = {mode: "Control", providers: "Engines and workers", review: "Review and checks", architecture: "Architecture",
  limits: "Rework", advanced: "Timing and recovery", computer: "This computer", build: "Fixed in this build"};

export function mountConsoleSettings(root, host) {
  const doc = root.ownerDocument;
  let items = [], signature, disposed = false, running = Promise.resolve(), pending = 0;
  let openKey, moreOpen = false, query = "", project, layout;
  const cells = new Map(), sections = [];
  // key → the value on its way; key → {text, tone, undo}; key → draft of a text.
  const wanted = new Map(), notes = new Map(), drafts = new Map();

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
    if (typeof el.animate !== "function" || doc.hidden) return;
    const style = getComputedStyle(el);
    el.animate(calm() ? {opacity: [0.4, 1]} : frames, {duration: parseFloat(style.getPropertyValue(token)) || 180,
      easing: style.getPropertyValue("--motion-ease").trim() || "ease-out"});
  }
  const arrive = el => move(el, {opacity: [0, 1], transform: ["translateY(6px)", "none"]});

  root.replaceChildren();
  const view = add(root, "section", null, "console-settings");
  const top = add(view, "div", null, "cs-top");
  const words_ = add(top, "div", null, "cs-title");
  add(words_, "h1", "Settings");
  add(words_, "p", "One press changes a value, and it works at once.");
  const find = add(top, "input", null, "cs-find");
  find.type = "search";
  find.placeholder = "Find a setting";
  find.autocomplete = "off";
  find.dataset.focus = "find";
  find.setAttribute("aria-label", "Find a setting");
  find.oninput = () => { query = find.value.trim().toLowerCase(); filter(); };
  const live = add(view, "p", "", "cs-live");
  live.setAttribute("role", "status");
  const few = add(view, "div", null, "cs-few");
  const more = button(view, null, "more", () => { moreOpen = !moreOpen; filter(); if (moreOpen) arrive(rest); }, "cs-more");
  const moreName = add(more, "span", "More settings"), moreCount = add(more, "small", "");
  const rest = add(view, "div", null, "cs-rest");
  const none = add(view, "p", "", "cs-none");
  const links = add(view, "nav", null, "cs-links");
  links.setAttribute("aria-label", "Related pages");
  for (const [name, hash] of [["Memory", "#console/memory"], ["Report a problem", "#console/report"]]) {
    if (!host.hasView?.(name)) continue;
    const link = add(links, "a", name);
    link.href = hash;
    link.dataset.focus = hash;
  }
  if (host.docsURL) {
    const docs = add(links, "a", "Documentation");
    docs.href = host.docsURL;
    docs.target = "_blank";
    docs.rel = "noopener noreferrer";
    docs.dataset.focus = "docs";
  }

  const itemOf = key => items.find(x => x.row.key === key);

  function say(key, text, tone, undo) {
    live.textContent = visible(text);
    const note = {text, tone, undo};
    notes.set(key, note);
    if (undo) setTimeout(() => { if (notes.get(key) === note) { notes.delete(key); paint(key); } }, 9000)?.unref?.();
    paint(key);
  }

  // Changes go one after another. A second press on the same setting waits
  // its turn and is the one that counts.
  function send(key, value, shown, pin) {
    if (disposed || !itemOf(key) || (!pin && itemOf(key).lock)) return;
    if (!pin && wanted.get(key)?.value === value) return;
    const request = {value, shown}, from = before(itemOf(key).row);
    if (!pin) wanted.set(key, request);
    pending++;
    say(key, "Checking change…", "wait");
    running = running.then(async () => {
      const item = itemOf(key);
      if (disposed || !item || (!pin && wanted.get(key) !== request)) return;
      let note;
      try {
        let body = value;
        if (item.dots) {
          const {revision, preference} = item.display;
          body = JSON.stringify({revision, preference: {...preference, hideDots: value === "off"}});
        }
        const receipt = await host.submit(pin ? item.pin : item.cap, body, item.project);
        const applied = receipt?.status === "applied";
        if (applied && drafts.get(key)?.value === value) drafts.delete(key);
        note = [receipt?.result || receipt?.text || (applied ? "Saved." : "Check the receipt before trying again."),
          applied ? "ok" : "bad", applied && !pin && from !== value ? from : undefined];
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

  function group(c, item, offer, g, index, offset) {
    const key = item.row.key;
    const box = add(c.control, "div", null, "cs-group");
    if (g.label) add(box, "span", g.label, "cs-glabel");
    const set = add(box, "div", null, "cs-options" + (offer.numbered ? " cs-numbered" : ""));
    set.setAttribute("role", "radiogroup");
    set.setAttribute("aria-label", item.label + (g.label ? ", " + g.label : ""));
    const thumb = add(set, "i", null, "cs-thumb");
    const made = g.choices.map((choice, i) => {
      const b = button(set, null, key + ":option-" + (offset + i), () => press(key, c.offer.groups[index].choices[i]));
      b.setAttribute("role", "radio");
      if (choice.engine) drawModelMark(add(b, "i", null, "cs-mark"), {engine: choice.engine, model: choice.model, level: choice.level});
      const label = add(b, "span", choice.name);
      if (choice.pick) {
        b.dataset.pick = "";
        add(b, "small", "Marshal’s pick");
      }
      if (choice.forbidden) b.disabled = true;
      if (choice.forbidden || choice.meaning) b.title = visible(choice.forbidden || choice.meaning);
      b.onkeydown = event => {
        const last = made.length - 1;
        const next = {ArrowLeft: i - 1, ArrowUp: i - 1, ArrowDown: i + 1, ArrowRight: i + 1, Home: 0, End: last}[event.key];
        if (typeof next !== "number") return; // Enter and Space press the choice.
        const target = made[(next + made.length) % made.length].b;
        made.forEach(m => { m.b.tabIndex = m.b === target ? 0 : -1; });
        target.focus();
        event.preventDefault();
        event.stopPropagation();
      };
      return {b, label};
    });
    return {set, thumb, made, at: null};
  }

  function flip(c, item, g) {
    const key = item.row.key;
    const on = g.choices.find(o => o.value === "on"), off = g.choices.find(o => o.value === "off");
    const b = button(c.control, null, key + ":switch", () => {
      const now = c.offer.groups[0].choices.find(o => o.checked)?.value;
      press(key, c.offer.groups[0].choices.find(o => o.value === (now === "on" ? "off" : "on")));
    }, "cs-switch");
    b.setAttribute("role", "switch");
    b.setAttribute("aria-label", item.label);
    add(b, "i", null, "cs-knob");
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
      button(form, "Reload", key + ":reload", () => { drafts.delete(key); cells.get(key).drawn = ""; paint(key); });
    } else button(form, "Save", key + ":apply").type = "submit";
    form.onsubmit = event => {
      event.preventDefault();
      const now = drafts.get(key);
      if (now && now.revision === itemOf(key).cap.revision) send(key, now.value);
    };
  }

  // The words under the control: what Marshal would choose and why when the
  // server says so, else what the setting is for.
  function lead(item, offer) {
    const {row, facts, current} = item;
    if (item.lock) return item.lock === "Read only on this Board." ? "" : "Locked · " + item.lock;
    if (facts.pick) {
      const names = offer.groups.map(g => g.choices.find(o => o.pick)?.name).filter(Boolean).join(" · ") || facts.pick;
      const same = offer.groups.length ? offer.groups.every(g => { const p = g.choices.find(o => o.pick); return !p || p.checked; }) : facts.pick === current;
      const why = facts.why || facts.reason;
      return (same ? "Marshal would choose the same. " : "Marshal would choose " + names + ". ") + (why || "");
    }
    if (item.claude) return "Marshal reads your Claude sign-in token only to show limits. Access is read-only.";
    const chosen = item.models && offer.groups[0]?.choices.find(o => o.checked)?.meaning;
    return item.sentence || chosen || item.help || "";
  }

  function paint(key) {
    const item = itemOf(key), c = cells.get(key);
    if (disposed || !item || !c) return;
    const {row, facts} = item, open = openKey === key;
    const offer = c.offer = offers(item), sent = wanted.get(key);
    for (const g of offer.groups) for (const o of g.choices) {
      const value = o.send ?? o.value;
      o.checked = sent && offer.groups.length === 1 ? sent.shown === value || sent.value === value :
        sent ? sent.value.split(" ")[offer.groups.indexOf(g)] === o.value : o.value === g.current;
    }
    const known = offer.groups.length ? "" : row.value || row.effective;
    setText(c.name, item.label);
    c.el.dataset.value = String(item.current);
    c.el.dataset.busy = sent ? "true" : "false";
    c.head.setAttribute("aria-expanded", String(open));
    c.tail.textContent = open ? "Close" : "Details";

    // The control is built again only when what it offers changes, so that a
    // press is seen as one movement.
    const shape = JSON.stringify([item.lock ? "locked" : offer.kind, item.lock ? [item.current, item.reason] : "", !offer.groups.length && known,
      offer.groups.map(g => [g.label, g.choices.map(o => [o.value, o.name, o.pick, o.forbidden, o.level])])]);
    if (shape !== c.shape) {
      const focus = c.control.contains(doc.activeElement) ? doc.activeElement.dataset.focus : "";
      const old = c.sets?.map(s => s.at);
      c.shape = shape;
      c.control.replaceChildren();
      c.sets = c.flip = undefined;
      if (item.lock) {
        const still = add(c.control, "p", null, "cs-still");
        add(still, "b", stillWord(item, offer));
        if (item.reason && item.reason !== item.lock) add(still, "span", item.reason, "cs-reason");
      } else if (offer.kind === "switch") c.flip = flip(c, item, offer.groups[0]);
      else if (offer.groups.length) {
        let offset = 0;
        if (key === "marshal-choice" && item.models.engine) {
          const line = add(c.control, "div", null, "cs-group");
          add(line, "span", "Engine", "cs-glabel");
          const now = add(line, "p", null, "cs-engine");
          drawModelMark(add(now, "i", null, "cs-mark"), {engine: item.models.engine});
          add(now, "b", engineNames[item.models.engine] || item.models.engine);
          add(now, "span", "It cannot be changed on this page yet.");
        }
        c.sets = offer.groups.map((g, i) => { const made = group(c, item, offer, g, i, offset); offset += g.choices.length; if (old?.[i]) made.at = old[i]; return made; });
      } else {
        const still = add(c.control, "p", null, "cs-still");
        add(still, hasValue(known) ? "code" : "b", hasValue(known) ? known : "Nothing set");
        button(still, hasValue(known) ? "Change" : "Write one", key + ":write", () => {
          if (openKey !== key) c.head.onclick();
          root.querySelectorAll("[data-focus]").forEach?.(n => { if (n.dataset.focus === key + ":value") n.focus(); });
        }, "cs-quiet");
        if (hasValue(known)) button(still, "Clear", key + ":clear", () => send(key, key === "worker-test-command" ? "\"\"" : ""), "cs-quiet");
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
      s.made.forEach(({b}, n) => {
        b.setAttribute("aria-checked", String(n === at));
        if (!s.set.contains(doc.activeElement)) b.tabIndex = n === Math.max(0, at) ? 0 : -1;
      });
      place(s, s.made[at]?.b);
    });
    setText(c.lead, lead(item, offer));
    c.lead.hidden = !c.lead.textContent;

    const note = notes.get(key), noteKey = JSON.stringify([note, item.outside, item.cap?.warning]);
    if (noteKey !== c.noteKey) {
      c.noteKey = noteKey;
      c.note.replaceChildren();
      if (note) {
        const line = add(c.note, "p", null, "cs-said cs-" + (note.tone || "plain"));
        add(line, "span", note.text);
        if (note.undo !== undefined) button(line, "Undo", key + ":undo", () => { notes.delete(key); send(key, note.undo); }, "cs-quiet");
        if (note.tone !== "wait") arrive(line);
      }
      if (item.outside && !item.lock) add(c.note, "p", item.outside.replace(/^c/, "C").replace(/;.*$/, "") + ". Press the value to keep it.", "cs-said cs-warn");
      else if (item.outside) add(c.note, "p", "Changed outside Marshal.", "cs-said cs-warn");
      if (item.cap?.warning) add(c.note, "p", item.cap.warning, "cs-said");
    }

    const {cap, pin, ...rest_} = item;
    const drawn = open ? JSON.stringify([rest_, cap?.revision, !!pin, drafts.get(key)?.revision]) : "";
    if (drawn !== c.drawn) {
      const inside = c.details.contains(doc.activeElement) && doc.activeElement, focus = inside?.dataset?.focus, caret = inside?.selectionStart;
      c.drawn = drawn;
      c.details.replaceChildren();
      if (open) {
        const free = !item.lock && !item.values.length && !item.dots;
        if (free && (offer.kind === "text" || !item.models)) writer(c.details, item);
        else if (free) {
          if (key !== "marshal-choice" && row.value !== "none none") button(c.details, "Let the engine use its own", key + ":own", () => send(key, "none none"), "cs-quiet");
          add(c.details, "p", item.models.models.length ? "Another model of this engine:" : "Marshal has no list of this engine’s models here. One can be written, with a thinking level:");
          writer(c.details, item);
        }
        if (item.help && item.help !== c.lead.textContent) add(c.details, "p", item.help);
        const table = add(c.details, "dl", null, "cs-facts");
        const fact = (name, value) => { if (hasValue(value)) { add(table, "dt", name); add(table, "dd", value); } };
        fact("Now", hasValue(row.effective) ? row.effective : "");
        fact("Next", row.next !== row.effective ? row.next : "");
        fact("Applies", row.applies);
        fact("Set by", sourceText(row) || "Unknown");
        fact("Holds for", row.scope === "user" ? "you, in every project" : row.scope === "build" ? "this build" : row.scope);
        fact("Seen", facts.age);
        fact("Name", key === displayKey ? "" : key);
        if (row.ownerOnly) add(c.details, "p", "Only you can change this, never the Marshal or a worker.");
        if (item.pin) {
          button(c.details, "Keep this value", key + ":pin", () => send(key, key, "", true), "cs-quiet");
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
      const name = item.models.models.find(o => o.value === model)?.name || (/^(default|none|)$/.test(model) ? half(model) : modelWord(model));
      return name + " · thinking " + (/^(default|none|)$/.test(level || "") ? half(level) : levelWord(level)).toLowerCase();
    }
    const shown = item.row.value === "" ? "default" : String(item.row.value ?? "");
    const word = offer.groups[0]?.choices.find(o => o.value === shown)?.name || item.options?.[shown]?.[0] || engineNames[shown];
    return word || amount(item.current, /^\d+$/.test(item.current) ? item.row.units : "");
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
    for (const c of cells.values()) c.sets?.forEach(s => { s.at = null; place(s, s.made.find(({b}) => b.getAttribute?.("aria-checked") === "true")?.b); });
  }
  const watcher = typeof ResizeObserver === "function" ? new ResizeObserver(replace) : null;
  watcher?.observe(view);

  // ---- the page
  function plan() {
    const left = items.map(i => i.row.key), take = keys => keys.filter(k => left.includes(k)).map(k => left.splice(left.indexOf(k), 1)[0]);
    const first = firstKeys.map(keys => keys.find(k => itemOf(k) && itemOf(k).row.scope !== "build")).filter(Boolean);
    const models = ["marshal-choice", ...["claude", "codex", "agy", "opencode"].filter(e => itemOf(e + "-worker-choice")?.models.installed).map(e => e + "-worker-choice")];
    const out = [
      {title: "Work", keys: take(first)},
      {title: "Models", keys: take(models)},
      {title: "Look", keys: take([displayKey]), status: !!host.editStatus}
    ];
    const groups = new Map(Object.keys(groupTitles).map(g => [g, []]));
    for (const key of left) groups.get(groupTitles[itemOf(key).group] ? itemOf(key).group : "advanced").push(key);
    for (const [g, keys] of groups) out.push({title: groupTitles[g], keys, rest: true});
    return out.filter(s => s.keys.length || s.status);
  }

  function build() {
    const next = plan(), key = JSON.stringify(next);
    if (key === layout) return;
    layout = key;
    cells.clear();
    few.replaceChildren();
    rest.replaceChildren();
    sections.length = 0;
    const columns = [add(few, "div", null, "cs-column"), add(few, "div", null, "cs-column")];
    for (const s of next) {
      const box = add(s.rest ? rest : columns[s.title === "Work" ? 0 : 1], "section", null, "cs-section");
      add(box, "h2", s.title);
      const body = add(box, "div", null, "cs-cells");
      for (const k of s.keys) cell(body, itemOf(k));
      if (s.status) {
        const row = add(body, "section", null, "cs-cell");
        const line = add(row, "div", null, "cs-head");
        add(line, "span", "Status line", "cs-name");
        button(line, "Choose what it shows", "status-line", host.editStatus, "cs-quiet");
      }
      sections.push({...s, box});
    }
  }

  function filter() {
    let found = 0, behind = 0;
    for (const s of sections) {
      let any = false;
      for (const key of s.keys) {
        const item = itemOf(key), hit = !query || (item.label + " " + key + " " + (item.sentence || "") + " " + (item.help || "")).toLowerCase().includes(query);
        cells.get(key).el.hidden = !hit;
        if (hit) { any = true; found++; }
        if (s.rest) behind++;
      }
      if (s.status && query) any = any || "status line".includes(query);
      s.box.hidden = !any && !(s.status && !query);
    }
    rest.hidden = !moreOpen && !query;
    more.hidden = !behind || !!query;
    more.setAttribute("aria-expanded", String(moreOpen));
    moreName.textContent = moreOpen ? "Fewer settings" : "More settings";
    moreCount.textContent = moreOpen ? "" : String(behind);
    setText(none, !items.length ? "No settings reported yet." : query && !found ? "No setting is called that." : "");
    none.hidden = !none.textContent;
    find.hidden = !items.length;
    replace();
  }

  return {
    update(frame) {
      if (disposed) return;
      const updated = settingsRows(frame, host);
      for (const item of updated) {
        const [name, sentence] = words[item.row.key] || [], meta = host.settingMeta?.(item.row);
        item.label = name || item.label;
        item.sentence = sentence;
        item.options = meta?.opts;
        item.group = ["user", "machine", "project file"].includes(item.row.scope) && !["claude-chat-services", "codex-home"].includes(item.row.key) ? "computer" : meta?.g;
      }
      // Passive frames can rotate the command token during typing. Refresh
      // authority without replacing the input, caret or keyboard position.
      const now = JSON.stringify(updated.map(({cap, pin, ...others}) => [others, cap?.revision, cap?.warning, pin?.revision]));
      if (now === signature) {
        updated.forEach((entry, i) => { items[i].cap = entry.cap; items[i].pin = entry.pin; });
        return;
      }
      signature = now;
      items = updated;
      if (project !== items[0]?.project) {
        project = items[0]?.project;
        openKey = undefined;
        wanted.clear();
        notes.clear();
        drafts.clear();
      }
      for (const key of drafts.keys()) if (!itemOf(key) || itemOf(key).lock) drafts.delete(key);
      build();
      for (const {row} of items) paint(row.key);
      filter();
    },
    destroy() {
      disposed = true;
      watcher?.disconnect();
      root.replaceChildren();
    }
  };
}
