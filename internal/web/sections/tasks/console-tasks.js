// Mount once per view. The controller supplies immutable Frame and
// DetailsReply snapshots from the same refresh. top.run is a display label.
// const tasks = createConsoleTasks(root, "tasks" | "reviews", {press, renderDiff, figures, now});
// tasks.update(frame, runId, details);  // or a Promise for that reply
// tasks.open(id);                       // open one task by its address
// tasks.destroy();                      // on unmount
// press(capability, payload, button) carries an action out; without it the
// view only shows. No transport here.
import { engineName, modelName, levelName, engineMark } from "./console-engines.js";

const groups = {
  tasks: ["Waits for you", "Building", "In review", "Waiting", "Done"],
  reviews: ["Now", "Reviewed", "Not reviewed"]
};
const verdicts = new Map([
  ["accept", "Accepted"], ["return", "Sent back"],
  ["reassign", "Reassigned"], ["escalate", "Needs your attention"]
]);

function words(...parts) {
  return parts.filter(Boolean).join(" · ");
}

function node(parent, tag, cls, text) {
  const child = parent.ownerDocument.createElement(tag);
  child.className = cls;
  if (text) child.textContent = text;
  return parent.appendChild(child);
}

function setText(element, text) {
  if (element.textContent !== text) element.textContent = text;
}

const plural = (n, one, many = one + "s") => n + " " + (n === 1 ? one : many);
const sentence = text => text ? text.charAt(0).toUpperCase() + text.slice(1) : "";
// "marshal:codex" and "codex-1" are both Codex.
const reviewerEngine = name => (name || "").replace(/^marshal:/, "").replace(/-\d+$/, "").split(" ")[0];

// The lanes that work on a task: its builder, or its reviewer.
function lanesOf(frame, id) {
  return (frame.lanes?.items || []).map((lane, index) => ({lane, index})).filter(({lane}) => {
    const subject = lane.reviewing ? (lane.task || "").replace(/^review /, "") : lane.task || "";
    return id && (subject === id || subject.startsWith(id + " "));
  });
}

const reviewing = (frame, t) => t.reviewQueued || lanesOf(frame, t.id).some(({lane}) => lane.reviewing);
const openWait = t => t?.reviewWait && !t.reviewWait.historical;

function groupOf(frame, t) {
  if (["merged", "cancelled", "dropped"].includes(t.state)) return 4;
  if (reviewing(frame, t)) return 2;
  if (t.waiting?.code === "owner" || openWait(t)) return 0;
  return t.state === "building" ? 1 : t.state === "review" ? 2 : 3;
}

// The state of a task as a mark: run, look (a review runs), you, ok, stop, wait.
const stateMarks = ["you", "run", "look", "wait", "ok"];
const taskMark = (group, t) => ["cancelled", "dropped"].includes(t.state) ? "stop" : stateMarks[group];
const lineOrder = ["ok", "look", "run", "you", "wait", "stop"];
const verdictMarks = {accept: "ok", return: "back", reassign: "back", escalate: "you"};

function group(box, label, lines, cls = "") {
  if (!lines?.length) return;
  const part = node(box, "div", "ct-part");
  node(part, "h3", "", label);
  const list = node(part, "ul", cls);
  for (const line of lines) node(list, "li", "", line);
}

// A review names its findings once more in one long line. That line says
// nothing new when each of its parts already stands by itself.
function findings(reasons = []) {
  return reasons.filter(r => {
    const all = /^Independent review \(\w+\): (.*)$/s.exec(r);
    return !all || !all[1].split("; ").every(p => reasons.includes(p));
  });
}

// Checks are already formatted by the details source. Keep each complete
// line, including commands without results and the worker's failure text.
function evidence(box, e, hooks) {
  if (!e) return;
  if (e.diffId && hooks.renderDiff) hooks.renderDiff(e.diffId, node(box, "div", "ct-diff"));
  if (e.verdict || e.reasons?.length) {
    const part = node(box, "div", "ct-part ct-wide");
    node(part, "h3", "ct-verdict", words("Review", verdicts.get(e.verdict) || e.verdict, engineName(reviewerEngine(e.reviewer)), modelName(e.reviewerModel)));
    const reasons = findings(e.reasons);
    if (reasons.length) {
      const list = node(part, "ul", "ct-findings");
      for (const line of reasons) node(list, "li", "", line);
    } else node(part, "p", "ct-muted", "The reviewer wrote no reason.");
  }
  if (e.returned) group(box, "Why it was sent back", [e.returned], "ct-findings");
  for (const old of e.earlier || []) {
    const part = node(box, "div", "ct-part ct-wide");
    node(part, "h3", "ct-verdict", words("Earlier review", "attempt " + old.attempt,
      verdicts.get(old.verdict) || old.verdict, engineName(reviewerEngine(old.reviewer)), modelName(old.reviewerModel)));
    const list = node(part, "ul", "ct-findings");
    for (const line of findings(old.reasons)) node(list, "li", "", line);
  }
  group(box, "Checks", e.checks, "ct-checks");
  group(box, "Changed files", e.changed, "ct-paths");
  if (e.claimsRefusal) group(box, "What the hand-in claimed", [e.claimsRefusal]);
  group(box, "Files it may change", e.scope, "ct-paths");
  group(box, "Limits", e.limits);
  const commits = [e.base && "from " + e.base.slice(0, 10), e.result && "to " + e.result.slice(0, 10)].filter(Boolean).join(" ");
  group(box, "Kept for you", [commits && "Commits " + commits, e.startEffort && "Started with thinking " + levelName(e.startEffort), e.retainedPath].filter(Boolean), "ct-paths");
}

function taskFacts(box, t, steps) {
  if (!t) return;
  // The worker's own last sentence, unless the row says it already.
  if (t.note && ![t.state, "built", "accepted"].includes(t.note) && !whyLine(t).includes(sentence(t.note))) node(box, "p", "ct-last", t.note);
  if (t.check && !t.waiting?.label?.includes(t.check)) node(box, "p", "", sentence(t.check));
  if (t.wait) node(box, "p", "", t.wait);
  if (t.reviewWait?.historical) node(box, "p", "ct-muted", words("Earlier request", t.reviewWait.description));
  if (steps.length) group(box, "Steps so far", steps, "ct-steps");
}

// One line that says why a task stands where it stands, in the row itself.
function whyLine(t, titles) {
  if (["cancelled", "dropped"].includes(t.state)) return sentence(t.note || t.state);
  if (t.reviewQueued) return "Waits for a free reviewer";
  const blocker = t.waiting?.code === "dependency" && titles?.get(t.waiting.blockerId)?.title;
  if (blocker) return "Starts after “" + blocker + "”";
  const label = t.waiting?.label || "";
  // The buttons stand under the row, so no command is named, nor the task again.
  const failed = /^\S+: (check failed: [^]*?) — not offered for merge\b/i.exec(label);
  if (failed) return sentence(failed[1]);
  if (label && label !== t.note) return sentence(label.replace(/^waits for you: /, "").replace(/ \(\/marshal [^)]*\)/g, ""));
  if (openWait(t)) return sentence(t.reviewWait.description);
  return t.note && t.note !== t.state ? sentence(t.note) : "";
}

// ---- what can be done with a task, each as one press
const labels = {
  "manual/merge": "Merge", "manual/review": "Review", "manual/accept-unreviewed": "Accept without review",
  "manual/build": "Build", "manual/build.from-scratch": "Build from scratch", "manual/build.skip-tests": "Build without tests",
  "manual/drop": "Drop", "task/accept": "Accept", "task/return": "Send back…",
  "task/retry": "Try again in a new session", "task/retry.debug": "Try again in a new session",
  "task/reassign": "Give it to…", "task/model.set": "Give it to…", "task/skip": "Skip it and revise the plan",
  "lane/restart": "Restart this worker"
};
const order = Object.keys(labels);
const quiet = new Set(["manual/drop", "task/skip", "manual/build.skip-tests", "manual/build.from-scratch", "lane/restart"]);

function capabilitiesOf(frame, t, runId) {
  const wait = t?.reviewWait;
  return (frame.settingsActions?.capabilities || []).filter(c => {
    if (!t || !runId) return false;
    if (c.runId && c.runId !== runId) return false;
    if (c.target.kind === "task") return c.target.id === t.id;
    if (c.target.kind === "lane" || c.op.startsWith("manual/")) return c.taskId === t.id;
    return wait && !wait.historical && c.target.id === "review-provider";
  });
}

function controls(row, frame, t, runId, press) {
  if (!press) return;
  const caps = capabilitiesOf(frame, t, runId), wait = openWait(t) ? t.reviewWait : null;
  const engines = (frame.workers || []).filter(w => w.installed && w.signedIn).map(w => w.provider);
  const key = JSON.stringify([frame.settingsActions?.projectId, caps, wait, t?.waiting?.label, frame.manualMergeAction, engines]);
  if (key === row.controlsKey) return;
  const binding = JSON.stringify(caps.map(c => [c.op, c.target.id, c.runId, c.attemptId]));
  if (binding !== row.binding) row.draft = undefined;
  row.binding = binding;
  row.controlsKey = key;
  const active = row.item.ownerDocument.activeElement;
  const at = row.actions.contains(active) ? active.dataName : "";
  row.actions.replaceChildren();
  const line = node(row.actions, "div", "ct-acts"), more = node(row.actions, "div", "ct-ask");
  more.hidden = true;
  const buttons = row.buttons = new Map();
  function button(parent, name, text, run, cls = "") {
    const b = node(parent, "button", "cv-act" + cls, text);
    b.type = "button";
    b.dataName = name;
    // The second click of a double-click is no second answer.
    b.onclick = event => { if (!(event?.detail > 1)) return run(b); };
    buttons.set(name, b);
    return b;
  }
  // A question that needs more than a press opens under the buttons, so none
  // of them moves.
  function ask(name, draw) {
    const same = row.asking === name && !more.hidden;
    more.replaceChildren();
    more.hidden = same;
    row.asking = same ? "" : name;
    for (const [n, b] of buttons) if (n === "task/return" || n === "engine") b.setAttribute("aria-expanded", String(n === row.asking));
    if (!same) draw();
  }
  const has = op => caps.some(c => c.op === op);
  // After a failed check the build comes first, not the merge.
  const failed = /^\S+: check failed\b/i.test(t.waiting?.label || "");
  const shown = caps.filter(c => labels[c.op] &&
    !(c.op === "task/retry.debug" && has("task/retry")) && !(c.op === "task/model.set" && has("task/reassign")) &&
    !(c.op === "manual/merge" && wait?.merge) && !(c.op === "manual/review" && wait?.again))
    .sort((a, b) => quiet.has(a.op) - quiet.has(b.op) || failed && (b.op === "manual/build") - (a.op === "manual/build") || order.indexOf(a.op) - order.indexOf(b.op));
  const accepted = t.note === "accepted" || t.state === "accepted";
  let first = true;
  const lead = cls => { const out = first && !cls ? " first" : cls; first = false; return out; };

  if (wait) {
    const again = wait.again && caps.find(c => c.op === "manual/review" && c.runId === wait.runId);
    const setting = caps.find(c => c.target.id === "review-provider");
    const merge = wait.merge && caps.find(c => c.op === "manual/merge" && c.runId === wait.runId);
    if (again) button(line, "again", "Review again", b => press(again, {}, b), lead(""));
    else if (setting && !wait.again) for (const p of wait.providers || []) {
      button(line, "switch-" + p, "Let " + engineName(p) + " review", b => press(setting, {value: p}, b), lead(""));
    }
    if (merge) button(line, "own", "Merge without a review", b => press(merge, {}, b), lead(""));
  }
  for (const c of shown) {
    if (c.op === "task/reassign" || c.op === "task/model.set") {
      const others = engines.filter(p => p !== t.writer);
      if (!others.length) continue;
      button(line, "engine", labels[c.op], () => ask("engine", () => {
        for (const p of others) {
          const b = button(more, "to-" + p, "", self => press(c, {provider: p}, self));
          engineMark(node(b, "i", ""), {provider: p});
          node(b, "span", "", engineName(p));
        }
      })).setAttribute("aria-expanded", "false");
      continue;
    }
    if (c.op === "task/return") {
      const write = () => {
        const field = node(more, "input", "ct-field");
        field.placeholder = "What should be different?";
        field.maxLength = 2000;
        field.setAttribute("aria-label", "What should be different?");
        field.dataName = "reason";
        field.value = row.draft || "";
        field.oninput = () => { row.draft = field.value; };
        const go = button(more, "send", "Send back", b => {
          if (!field.value.trim()) return field.focus();
          return press(c, {reason: field.value.trim()}, b);
        }, " first");
        field.onkeydown = event => { if (event.key === "Enter" && !event.isComposing) { event.preventDefault?.(); go.onclick(); } };
        buttons.set("reason", field);
        if (at !== "reason") field.focus();
      };
      button(line, "task/return", labels[c.op], () => ask("task/return", write)).setAttribute("aria-expanded", "false");
      if (row.draft || at === "reason") ask("task/return", write);
      continue;
    }
    let text = labels[c.op];
    if (c.op === "manual/build" && has("manual/build.from-scratch")) text = "Build again";
    if (c.op === "manual/merge" && c.warning) text += " · " + c.warning;
    if (c.op === "manual/review" && accepted) text = "Review once more";
    const made = button(line, c.op, text, b => press(c, c.approvalId ? {approvalId: c.approvalId} : {}, b), lead(quiet.has(c.op) ? " quiet" : ""));
    if (c.op === "manual/merge" && frame.manualMergeAction) made.title = sentence(frame.manualMergeAction);
  }
  row.actions.hidden = !buttons.size;
  if (at) (buttons.get(at) || row.toggle).focus({preventScroll: true});
}

export function createConsoleTasks(root, view, hooks = {}) {
  const reviews = view === "reviews", doc = root.ownerDocument;
  const panel = node(root, "section", "ct-panel cv");
  const title = node(panel, "h1", "", reviews ? "Reviews" : "Tasks");
  title.tabIndex = -1;
  const says = node(panel, "p", "cv-says");
  const line = node(panel, "div", "ct-line");
  line.setAttribute("aria-hidden", "true");
  const filters = node(panel, "div", "cv-filters");
  filters.setAttribute("role", "group");
  filters.setAttribute("aria-label", "Show");
  const status = node(panel, "p", "ct-status");
  status.setAttribute("role", "status");
  const body = node(panel, "div", "ct-lanes");
  let only = -1;
  const names = groups[view] || groups.tasks;
  const chip = (text, index) => {
    const b = node(filters, "button", "cv-filter");
    b.type = "button";
    node(b, "span", "", text);
    const count = node(b, "small", "");
    b.onclick = () => { only = only === index ? -1 : index; if (last) shiftRows(() => showGroups()); };
    return {b, count};
  };
  const all = chip("All", -1);
  const columns = names.map((label, i) => {
    const section = node(body, "section", "ct-lane");
    section.setAttribute("aria-label", label);
    node(section, "h2", "", label);
    return {section, list: node(section, "ul", ""), chip: chip(label, i), size: 0};
  });
  const none = node(panel, "div", "cv-none");
  node(none, "b", "", reviews ? "No reviews yet." : "No tasks yet.");
  node(none, "p", "", reviews ? "When a worker hands in its work, another engine can read it. What it says stands here." :
    "Say in the conversation what you want built. Every piece of work then stands here, with who builds it and what came out.");
  // Before there are tasks the planning steps that Marshal offers stand here.
  const begin = node(none, "div", "ct-acts ct-begin");
  let beginKey;
  function beginnings() {
    const steps = !reviews && hooks.steps?.() || [], key = JSON.stringify(steps.map(s => [s.key, s.label]));
    if (key === beginKey) return;
    beginKey = key;
    begin.replaceChildren();
    begin.hidden = !steps.length;
    steps.forEach((s, i) => {
      const b = node(begin, "button", "cv-act" + (i ? "" : " first"), s.label);
      b.type = "button";
      b.onclick = event => { if (!(event?.detail > 1)) s.run(b); };
    });
  }
  const rows = new Map();
  let cached, last = false, wish = "";
  let open, generation = 0, destroyed = false;
  // What this view has shown of one run: each row's state, and where the rows
  // stood. The first list of a run is where motion starts from.
  let seen = null, seenScope, placeKey, lineKey;

  // ---- motion: only what is new or changed moves. Under Reduce motion a short
  // fade stays and nothing travels.
  const calm = () => typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
  const moves = el => !doc.hidden && typeof el.animate === "function";
  const token = (name, fallback) => {
    const value = typeof getComputedStyle === "function" ? getComputedStyle(panel).getPropertyValue(name).trim() : "";
    return value || fallback;
  };
  const timing = (name, fallback) => ({duration: parseFloat(token(name, fallback)), easing: token("--motion-arrive", "ease-out")});
  function appear(el) {
    if (moves(el)) el.animate(...(calm() ? [{opacity: [0, 1]}, {duration: 150, easing: "ease-out"}] :
      [{opacity: [0, 1], transform: ["translateY(8px)", "none"]}, timing("--motion-panel", 240)]));
  }
  function blink(el) {
    if (moves(el)) el.animate({opacity: [1, 0]}, {duration: calm() ? 150 : 600, easing: "ease-out", pseudoElement: "::after"});
  }
  // shiftRows does a change of the list and lets everything that stood
  // elsewhere before travel to its new place.
  function shiftRows(change) {
    const movers = calm() || rows.size > 40 ? [] : [...columns.map(c => c.section.children[0]), ...[...rows.values()].map(r => r.item)]
      .filter(el => moves(el) && el.getClientRects().length);
    const was = movers.map(el => el.getBoundingClientRect());
    change();
    movers.forEach((el, i) => {
      if (!el.isConnected || !el.getClientRects().length) return;
      const now = el.getBoundingClientRect(), x = was[i].left - now.left, y = was[i].top - now.top;
      if (Math.abs(x) + Math.abs(y) < 1) return;
      el.animate({transform: [`translate(${x}px, ${y}px)`, "none"]}, timing("--motion-panel", 240));
    });
  }

  function expand(row, on) {
    row.toggle.setAttribute("aria-expanded", String(on));
    row.fold.hidden = !on;
    row.item.className = on ? "ct-row ct-open" : "ct-row";
    if (on) {
      open = row;
      fill(row);
      appear(row.fold);
    } else {
      open = undefined;
      row.facts.replaceChildren();
      row.record.replaceChildren();
      row.factsKey = row.detailKey = null;
      act(row);
    }
  }

  function makeRow(list, key) {
    const item = node(list, "li", "ct-row");
    const toggle = node(item, "button", "ct-toggle");
    toggle.type = "button";
    const mark = node(toggle, "i", "ct-mark");
    mark.setAttribute("aria-hidden", "true");
    const name = node(toggle, "span", "ct-name");
    const result = node(toggle, "span", "ct-result");
    const why = node(toggle, "span", "ct-why");
    const live = node(toggle, "span", "ct-live");
    live.hidden = true;
    const who = node(toggle, "span", "ct-who");
    const engine = node(who, "i", "cv-engine");
    const meta = node(who, "span", "ct-meta");
    const actions = node(item, "div", "ct-actions");
    const fold = node(item, "div", "ct-fold");
    const facts = node(fold, "div", "ct-facts");
    const record = node(fold, "div", "ct-record");
    // The address of this task alone. It opens on this computer.
    const link = node(node(fold, "div", "ct-link"), "button", "ct-copylink", "Copy link");
    link.type = "button";
    link.setAttribute("aria-live", "polite");
    link.onclick = async () => {
      const url = location.origin + location.pathname + "#console/" + view + "/" + encodeURIComponent(row.id);
      try {
        await navigator.clipboard.writeText(url);
        setText(link, "Copied");
      } catch {
        // The address stands there selected, to be copied by the keyboard.
        setText(link, url);
        globalThis.getSelection?.()?.selectAllChildren(link);
        clearTimeout(linkTimer);
        return;
      }
      clearTimeout(linkTimer);
      linkTimer = setTimeout(() => setText(link, "Copy link"), 4000);
      linkTimer?.unref?.();
    };
    let linkTimer;
    const row = {key, item, toggle, mark, name, result, why, who, engine, meta, live, fold, facts, record, actions};
    toggle.setAttribute("aria-expanded", "false");
    item.onpointerleave = () => { if (held?.row === row) release(); };
    fold.hidden = true;
    toggle.onclick = () => {
      if (rows.get(key) !== row) return;
      shiftRows(() => {
        const previous = open;
        if (previous) expand(previous, false);
        if (previous !== row) expand(row, true);
      });
    };
    toggle.onkeydown = event => {
      if (event.key === "Escape" && open === row) {
        event.stopPropagation();
        shiftRows(() => expand(row, false));
      }
    };
    return row;
  }

  // tickLanes updates el and sig in place by frame index. Keep those
  // nodes across idle redraws so they never jump back to the snapshot.
  function workerMeta(row, text, lanes) {
    const parts = [];
    for (const {lane, index} of lanes) {
      const signal = lane.signal;
      const elapsed = lane.elapsedSec > 0 && signal?.state !== "exited";
      const beat = signal?.at && ["live", "quiet"].includes(signal.state) && lane.lastSignalSec >= 0;
      if (!elapsed && !beat) continue;
      const sep = () => (text || parts.length) ? " · " : "";
      if (elapsed) parts.push([sep(), "el", index, lane.elapsedSec]);
      if (signal?.state === "quiet" && beat) parts.push([sep() + "last sign ", "sig", index, lane.lastSignalSec]);
    }
    const key = JSON.stringify([text, parts]);
    if (row.metaKey === key) return;
    row.metaKey = key;
    row.meta.textContent = text;
    for (const [prefix, cls, index, seconds] of parts) {
      if (prefix) node(row.meta, "span", "", prefix);
      const value = (seconds >= 60 ? Math.floor(seconds / 60) + "m " : "") + seconds % 60 + "s";
      node(row.meta, "span", cls, value + (cls === "sig" ? " ago" : "")).setAttribute("data-lane", String(index));
    }
  }

  // What the workers of a task do now, in the words of the Runs sheet. The
  // sheet's own script has them and may arrive after this view, so ask each
  // time; without it there is no such line.
  function liveLines(row, lanes) {
    const live = globalThis.createConsoleRuns?.live;
    const lines = !live ? [] : lanes.flatMap(({lane}) => live.activity(lane));
    const key = JSON.stringify(lines);
    if (row.liveKey === key) return;
    row.liveKey = key;
    row.live.replaceChildren();
    row.clocks = [];
    for (const [before, at, after] of lines) {
      const part = node(row.live, "span", "", before === "retry" ? "" : sentence(before));
      if (!at) continue;
      row.clocks.push([node(part, "span", "ct-clock", live.clock(before, at)), before, at]);
      node(part, "span", "", after);
      ticking ||= setInterval(tick, 1000);
    }
    row.live.hidden = !lines.length;
  }
  let ticking = 0;
  function tick() {
    if (doc.hidden) return;
    const live = globalThis.createConsoleRuns.live;
    for (const row of rows.values()) {
      for (const [span, before, at] of row.clocks || []) setText(span, live.clock(before, at));
    }
  }

  function fill(row) {
    const {frame, task, detail, runId} = row;
    const steps = [];
    if (task && !reviews) {
      for (const {lane} of lanesOf(frame, task.id)) {
        const step = words(lane.name, lane.step, lane.note);
        if (step) steps.push(step);
      }
      for (const a of task.manualAttempts || []) {
        if (a.runId !== runId || a.taskId !== task.id) continue;
        steps.push(words(a.stage, a.phase, a.outcome));
      }
    }
    const factsKey = JSON.stringify([task, steps]);
    if (factsKey !== row.factsKey) {
      row.factsKey = factsKey;
      row.facts.replaceChildren();
      taskFacts(row.facts, task, steps);
    }
    const detailKey = JSON.stringify(detail);
    if (detailKey !== row.detailKey) {
      row.detailKey = detailKey;
      row.record.replaceChildren();
      evidence(row.record, detail, hooks);
    }
    act(row);
  }

  // One action at a time: a double press counts once. A task that was answered
  // keeps its place, with its buttons off, until the pointer has left it or a
  // moment has passed: the next task's button must not slide under a second
  // click. The list stands still for as long, and is then drawn from the newest
  // frame, which also gives the buttons back when the task still waits.
  let held = null, sending = false;
  async function once(row, ...args) {
    if (sending || held?.row === row) return;
    release();
    const mine = held = {row, later: null};
    sending = true;
    dim(row);
    try { return await hooks.press(...args); } finally {
      sending = false;
      if (held === mine && !destroyed) {
        dim(row); // The page has switched its button on again.
        mine.timer = setTimeout(release, 2600);
        mine.timer?.unref?.();
      }
    }
  }
  function dim(row) {
    for (const b of row.buttons.values()) b.disabled = true;
  }
  function release() {
    if (!held || sending || destroyed) return;
    const {row, later, timer} = held;
    clearTimeout(timer);
    held = null;
    row.controlsKey = null;
    if (later) later();
    if (rows.get(row.key) === row) act(row);
  }

  // A task that waits for the owner has its buttons in the list. Any other
  // task has them when it is open. Opening moves none of them.
  function act(row) {
    if (held?.row === row) return;
    if (row === open || row.index === 0) return controls(row, row.frame, row.task, row.runId, hooks.press && ((...args) => once(row, ...args)));
    row.actions.replaceChildren();
    row.controlsKey = null;
    row.asking = "";
  }

  // What a review row says: who reads or read it, and what they said.
  function reviewRow(frame, id, t, e, read) {
    const lane = lanesOf(frame, id).find(({lane}) => lane.reviewing)?.lane;
    if (t && reviewing(frame, t) || openWait(t)) {
      const provider = lane?.provider || reviewerEngine(t.reviewer);
      return {index: 0, mark: lane ? "look" : "you", result: lane ? "Reading" : t.reviewQueued ? "Queued" : "Waits for you",
        why: lane ? "" : t.reviewQueued ? "Waits for a free reviewer." : t.reviewWait?.description,
        provider, model: lane?.model, level: lane?.effort, who: provider ? words(engineName(provider), modelName(lane?.model), levelName(lane?.effort)) : ""};
    }
    if (e && (e.verdict || e.reasons?.length || e.earlier?.length)) {
      const old = e.earlier?.[0], verdict = e.verdict || "", provider = reviewerEngine(e.reviewer || old?.reviewer);
      return {index: 1, mark: verdictMarks[verdict] || "wait", result: verdicts.get(verdict) || verdict || "Earlier review",
        why: findings(e.reasons)[0] || old?.reasons?.[0] || "", provider,
        model: verdict ? e.reviewerModel : old?.reviewerModel,
        who: words(engineName(provider), modelName(verdict ? e.reviewerModel : old?.reviewerModel), !verdict && old && "attempt " + old.attempt, e.earlier?.length && verdict && plural(e.earlier.length, "earlier review"))};
    }
    const built = t && (["merged", "review", "accepted"].includes(t.state) || ["built", "accepted"].includes(t.note));
    if (!read || !built) return null;
    return {index: 2, mark: "none", result: "Not reviewed", provider: "", who: "",
      why: t.state === "merged" ? "It was merged, and nobody else has read it." : "It is built, and nobody else has read it yet."};
  }

  function taskRow(frame, t, e, tasks) {
    const index = groupOf(frame, t), lanes = lanesOf(frame, t.id), lane = lanes[0]?.lane;
    const provider = lane?.provider || t.writer;
    return {index, mark: taskMark(index, t), provider, model: lane?.model || t.model, level: lane?.effort || t.effort, lanes, why: whyLine(t, tasks),
      working: lanes.length > 0,
      who: words(lane?.reviewing ? engineName(provider) + " reviews" : engineName(provider), modelName(lane?.model || t.model), levelName(lane?.effort || t.effort),
        t.returns && "sent back " + t.returns + "×"),
      result: t.state !== "building" && e && hooks.figures?.(e) || ""};
  }

  function headline(frame, shown) {
    const count = i => shown.filter(s => s.index === i).length;
    if (reviews) {
      const running = shown.filter(s => s.mark === "look").length, waits = count(0) - running;
      return [running && running + " under way", waits && plural(waits, "waits", "wait") + " for a reviewer", count(1) && count(1) + " reviewed", count(2) && count(2) + " not reviewed"]
        .filter(Boolean).join(", ") + (shown.length ? "." : "");
    }
    const done = shown.filter(s => s.t.state === "merged").length;
    const parts = [count(0) && plural(count(0), "waits", "wait") + " for you", count(1) && count(1) + " being built", count(2) && count(2) + " in review"].filter(Boolean);
    return !shown.length ? "" : `${done} of ${shown.length} done` + (parts.length ? ". " + sentence(parts.join(", ")) : "") + ".";
  }

  function showGroups() {
    const total = columns.reduce((n, c) => n + c.size, 0);
    if (only >= 0 && !columns[only].size) only = -1;
    columns.forEach((c, i) => {
      c.section.hidden = !c.size || only >= 0 && only !== i;
      c.chip.b.hidden = !c.size;
      c.chip.b.setAttribute("aria-pressed", String(only === i));
      setText(c.chip.count, String(c.size));
    });
    all.b.setAttribute("aria-pressed", String(only < 0));
    setText(all.count, String(total));
    filters.hidden = columns.filter(c => c.size).length < 2;
  }

  function paint(frame, runId, reply, message, unread) {
    const active = doc.activeElement;
    const focused = [...rows.values()].find(r => r.item.contains(active));
    const tasks = new Map((frame.tasks || []).map(t => [t.id, t]));
    const details = new Map((reply?.tasks || []).map(e => [e.task, e]));
    const scope = [frame.settingsActions?.projectId, frame.top.project, runId || frame.top.run];
    if (held && seenScope === JSON.stringify(scope)) {
      held.later = () => paint(frame, runId, reply, message, unread);
      return;
    }
    clearTimeout(held?.timer);
    held = null; // Another run or project: nothing of the old list stays.
    const shown = [];
    for (const id of (reviews ? new Set([...tasks.keys(), ...details.keys()]) : tasks.keys())) {
      const t = tasks.get(id), e = details.get(id);
      const look = reviews ? reviewRow(frame, id, t, e, !!reply && !unread?.has(id)) : taskRow(frame, t, e, tasks);
      if (look) shown.push({key: JSON.stringify([...scope, id, reviews && [e?.base, e?.result, e?.diffId]]), id, t, e, ...look});
    }
    if (seenScope !== JSON.stringify(scope)) {
      seenScope = JSON.stringify(scope);
      seen = null;
    }
    // Reviews without their details say nothing about what is new.
    const known = seen, read = !reviews || !!reply;
    if (read) seen ||= new Map();
    const present = new Set(shown.map(s => s.key));
    const place = shown.map(s => [s.key, s.index]);
    const moved = JSON.stringify(place) !== placeKey;
    placeKey = JSON.stringify(place);
    const list = () => {
      const counts = columns.map(() => 0);
      for (const s of shown) {
        const {key, index, t, e, id} = s, ul = columns[index].list;
        const row = rows.get(key) || makeRow(ul, key);
        rows.set(key, row);
        const before = ul.children[counts[index]++];
        if (before !== row.item) ul.insertBefore(row.item, before || null);
        Object.assign(row, {id, frame, task: t, detail: e, runId, index});
        setText(row.name, (reviews ? e?.title : t.title) || t?.title || id);
        row.toggle.title = id;
        if (row.mark.className !== "ct-mark ct-" + s.mark) row.mark.className = "ct-mark ct-" + s.mark;
        if (row.item.getAttribute?.("data-state") !== s.mark) row.item.setAttribute("data-state", s.mark);
        setText(row.why, s.why || "");
        setText(row.result, s.result);
        row.result.className = "ct-result" + (s.mark === "ok" && reviews ? " ct-ok" : reviews && ["back", "you"].includes(s.mark) ? " ct-warn" : "");
        workerMeta(row, s.who, s.lanes || lanesOf(frame, id).filter(({lane}) => reviews && lane.reviewing));
        row.who.hidden = !row.meta.textContent;
        row.engine.hidden = !s.provider;
        const look = JSON.stringify([s.provider, s.model, s.level, s.working]);
        if (s.provider && look !== row.look) {
          row.look = look;
          row.engine.replaceChildren();
          engineMark(row.engine, {provider: s.provider, model: s.model, level: s.level, activity: s.working ? "working" : "idle"});
        }
        if (!reviews) liveLines(row, s.lanes);
        const state = s.mark + (reviews ? s.result : t.state);
        if (known && !known.has(key)) appear(row.item);
        else if (known && known.get(key) !== state) blink(row.toggle);
        seen?.set(key, state);
        if (row === open) fill(row);
        else act(row);
      }
      for (const [key, row] of rows) {
        if (present.has(key)) continue;
        if (open === row) expand(row, false);
        row.item.remove();
        rows.delete(key);
      }
      columns.forEach((c, i) => { c.size = counts[i]; });
      showGroups();
    };
    if (moved && known) shiftRows(list);
    else list();
    setText(says, headline(frame, shown));
    says.hidden = !says.textContent;
    const segments = shown.map(s => s.mark).sort((a, b) => lineOrder.indexOf(a) - lineOrder.indexOf(b));
    if (lineKey !== segments.join()) {
      lineKey = segments.join();
      while (line.children.length > segments.length) line.children[line.children.length - 1].remove();
      segments.forEach((s, i) => { (line.children[i] || node(line, "i", "")).className = "ct-" + s; });
    }
    line.hidden = reviews || segments.length < 2;
    body.hidden = !present.size;
    const quietly = message && present.size;
    none.hidden = !!present.size || !!message;
    if (!none.hidden) beginnings();
    setText(status, message || "");
    status.className = "ct-status" + (quietly ? " ct-quiet" : "") + (/^Loading/.test(message) ? " ct-loading" : "");
    if (focused && doc.activeElement !== active) {
      const target = !panel.contains(focused.item) ? title : focused.item.contains(active) ? active : focused.toggle;
      if (!focused.item.contains(doc.activeElement)) target.focus({preventScroll: true});
    }
    last = true;
    if (wish) openTask(wish);
  }

  // openTask shows one task by its id, as an address or another view asks.
  function openTask(id) {
    const row = [...rows.values()].find(r => r.id === id);
    wish = row ? "" : id;
    if (!row) return;
    if (only >= 0) { only = -1; showGroups(); }
    if (open !== row) row.toggle.onclick();
    row.toggle.focus();
    row.item.scrollIntoView?.({block: "nearest"});
  }

  function update(frame, runId, details) {
    if (destroyed) return;
    const ticket = ++generation;
    // A background reload of the same tasks must not collapse a review.
    // Never carry evidence across a changed run, task or action binding.
    const scope = JSON.stringify([runId, frame.top.project, frame.settingsActions?.projectId]);
    const bindings = new Map();
    for (const c of frame.settingsActions?.capabilities || []) {
      const id = c.target.kind === "task" ? c.target.id : c.taskId;
      if (!id) continue;
      if (!bindings.has(id)) bindings.set(id, []);
      bindings.get(id).push([c.runId, c.attemptId, c.revision]);
    }
    const identities = new Map((frame.tasks || []).map(t => [t.id, JSON.stringify([t, bindings.get(t.id)])]));
    if (cached?.scope !== scope) cached = null;
    const some = !!frame.tasks?.length;
    function accept(reply) {
      if (generation !== ticket) return;
      const current = runId && reply?.run === runId && reply.scope === runId;
      cached = current ? {scope, identities, tasks: reply.tasks || []} : null;
      paint(frame, runId, cached,
        !current && (reviews && some || details) ? "What was kept of the reviews is unavailable now. Marshal asks again by itself." : "");
    }
    if (!details?.then) return accept(details);
    // Until a changed task is read again, nothing is said of its review.
    let changed;
    if (cached) {
      const before = cached.identities;
      changed = new Set([...identities.keys()].filter(id => before.get(id) !== identities.get(id)));
      cached.tasks = cached.tasks.filter(e => cached.identities.get(e.task) === identities.get(e.task));
    }
    paint(frame, runId, cached, cached?.tasks.length || !reviews ? "" : "Loading the reviews…", changed);
    return details.then(accept, () => accept(null));
  }

  function destroy() {
    destroyed = true;
    clearTimeout(held?.timer);
    if (ticking) clearInterval(ticking);
    generation++;
    cached = null;
    rows.clear();
    open = undefined;
    panel.remove();
  }
  return {update, open: openTask, destroy};
}
