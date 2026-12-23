// The workers of a run: one lane each, and the live output of one of them.
//
// createLanes(root, {evGet}) draws a lane per worker in the conversation: its
// steps one under the other, its to-do list, how long it runs, a retry, a
// changed model. A press on its head opens the output of that worker in the
// lane itself. update(frame) follows the Board, lost() stops the clocks while
// the connection is away, destroy() ends it.
//
// open(task, worker, trigger, evGet) shows what the newest worker of the task
// prints. task is its ID as the frame gives it, worker the name to show,
// trigger the button that gets the focus back, and evGet(path) the page's own
// authenticated read. It returns close(). It is only a view: nothing here
// reaches the worker.

import {engineName, modelName} from "./console-engines.js";

// The dialog holds this many lines. The host keeps more of them.
const kept = 1000;
const pause = 150, retry = 1000;

const doc = document;
let view = null, showing = 0;

function node(tag, cls, text) {
  const el = doc.createElement(tag);
  if (cls) el.className = cls;
  if (text) el.textContent = text;
  return el;
}
function button(cls, text, click) {
  const el = node("button", cls, text);
  el.type = "button";
  el.addEventListener("click", click);
  return el;
}
function count(n, one, many) { return n + " " + (n === 1 ? one : many); }

function build() {
  const dialog = node("dialog", "cp-dialog cw-dialog");
  const title = node("h2");
  title.id = "console-worker-title";
  dialog.setAttribute("aria-labelledby", title.id);
  const shut = button("cw-close", "×", () => dialog.close());
  shut.setAttribute("aria-label", "Close worker output");
  const head = node("div", "cp-head");
  head.append(title, shut);
  const out = pane();
  dialog.append(head, ...out.parts);
  return view = Object.assign(out, {dialog, title});
}

// pane is the output itself: it follows the end until the reader scrolls up.
function pane() {
  const earlier = node("p", "cw-note");
  const lines = node("div", "cw-lines");
  lines.tabIndex = 0;
  lines.setAttribute("role", "region");
  lines.setAttribute("aria-label", "Worker output");
  const skipped = node("p", "cw-note");
  const state = node("p", "cw-state");
  state.setAttribute("role", "status");
  const latest = button("cw-latest", "Jump to latest", () => {
    lines.focus({preventScroll: true});
    toEnd();
  });
  const foot = node("div", "cw-foot");
  foot.append(state, latest);

  let following = true, top = 0;
  const atEnd = () => lines.scrollHeight - lines.clientHeight - lines.scrollTop <= 4;
  function toEnd() {
    following = true;
    lines.scrollTop = lines.scrollHeight;
    top = lines.scrollTop;
    latest.hidden = true;
  }
  // A scroll can move the lines before its event arrives, so the place itself
  // says what the reader wants.
  function track() {
    if (atEnd()) following = true;
    else if (lines.scrollTop < top) following = false;
    top = lines.scrollTop;
    latest.hidden = following;
  }
  lines.addEventListener("scroll", track);

  return {parts: [earlier, lines, skipped, foot], earlier, lines, skipped, state, track,
    settle() {
      if (following) toEnd();
      else top = lines.scrollTop;
    },
    // trim drops the oldest lines and keeps what is read where it is.
    trim() {
      const extra = lines.childElementCount - kept;
      if (extra <= 0) return 0;
      const height = lines.scrollHeight, at = lines.scrollTop;
      for (let i = 0; i < extra; i++) lines.firstChild.remove();
      if (!following) lines.scrollTop = Math.max(0, at - (height - lines.scrollHeight));
      return extra;
    },
    reset() {
      lines.replaceChildren();
      earlier.textContent = skipped.textContent = "";
      toEnd();
    }};
}

function hint(el, text) {
  if (el.textContent !== text) el.textContent = text;
}

// follow reads the output of the newest worker of task into v until it ends or
// current() says that nobody looks any more.
async function follow(v, task, evGet, current) {
  let left = 0, lost = 0, next = "";
  function add(entry) {
    // A provider that streams says its answer once more in the result.
    if (entry.result) {
      const last = [...v.lines.children].slice(-entry.lines.length);
      if (last.length === entry.lines.length && last.every((el, i) => el.textContent === entry.lines[i])) return;
    }
    v.lines.append(...entry.lines.map(line => node("div", line.startsWith("> ") ? "cw-step" : "", line)));
  }

  while (current()) {
    const path = "/api/worker-output?" + (next ? "id=" + encodeURIComponent(next) : "task=" + encodeURIComponent(task));
    const reply = await evGet(path).catch(() => null);
    if (!current()) return;
    const page = reply?.d;
    let wait = pause;
    if (reply?.ok && Array.isArray(page?.entries)) {
      v.track();
      if (page.restarted) {
        v.lines.replaceChildren(node("div", "cw-note", "(shown again from the start of what is kept)"));
        left = lost = 0;
      }
      page.entries.forEach(add);
      left += v.trim();
      lost += page.skipped || 0;
      hint(v.earlier, left ? "(" + count(left, "earlier line is", "earlier lines are") + " not shown here)" : "");
      hint(v.skipped, lost ? "(" + count(lost, "line", "lines") + " skipped)" : "");
      hint(v.state, !page.ended ? "The worker is running." :
        "The worker has ended" + (Number.isInteger(page.exitCode) ? " (exit code " + page.exitCode + ")" : "") + ".");
      v.settle();
      if (page.ended) return;
      next = page.next;
    } else if (reply && [400, 401, 404].includes(reply.code)) {
      // Nothing was kept, or the page was signed out: asking again cannot help.
      hint(v.state, page?.text || "The output cannot be read here.");
      return;
    } else {
      hint(v.state, "The output cannot be read now. Trying again.");
      wait = retry;
    }
    await new Promise(done => setTimeout(done, wait));
  }
}

export function open(task, worker, trigger, evGet) {
  const v = view || build();
  const host = trigger?.closest?.("#console-shell") || doc.getElementById("console-shell") || doc.body;
  if (v.dialog.open) v.dialog.close();
  if (v.dialog.parentNode !== host) host.append(v.dialog);
  const mine = ++showing;
  const current = () => mine === showing;

  v.title.textContent = "Worker output: " + [worker, task].filter(Boolean).join(" · ");
  v.reset();
  hint(v.state, "Reading its output …");

  function closed() {
    // The event comes later than the closing: this one is of the worker before.
    if (current() && v.dialog.open) return;
    v.dialog.removeEventListener("close", closed);
    if (!current()) return;
    showing++;
    // The sheet with the trigger can have closed meanwhile.
    for (const el of [trigger, doc.getElementById("console-open-runs"), doc.getElementById("console-more")]) {
      el?.focus();
      if (el && doc.activeElement === el) return;
    }
  }
  v.dialog.addEventListener("close", closed);
  v.dialog.showModal();
  v.lines.focus({preventScroll: true});

  follow(v, task, evGet, current);
  return () => { if (current()) v.dialog.close(); };
}

// subject splits what a lane works on: "T03 link to a list" or "review T02 (by agy-1)".
export function subject(lane, tasks = []) {
  const [, id = "", rest = ""] = /^(?:review\s+)?(\S+)\s*([^]*)$/.exec(lane.task || "") || [];
  const task = tasks.find(t => t.id === id);
  return {id, task, title: task?.title || (lane.reviewing ? "" : rest)};
}

// ---- lanes

const ago = seconds => {
  const s = Math.max(0, Math.floor(seconds));
  return s >= 3600 ? Math.floor(s / 3600) + "h " + Math.floor(s % 3600 / 60) + "m" : (s >= 60 ? Math.floor(s / 60) + "m " : "") + s % 60 + "s";
};
const gone = 5200; // how long a lane that ended says how it ended
const past = 2;    // the steps before the one at work that stay in sight

function laneState(l) {
  if (l.signal?.state === "exited" || l.process === "exited") return "ended";
  if (l.stale || l.signal?.state === "stale") return "stale";
  if (l.signal?.state === "unverifiable") return "unseen";
  if (l.mayWaitForInput) return "asks";
  if (l.retryAt) return "retry";
  if (l.signal?.state === "quiet") return "quiet";
  return l.reviewing ? "review" : "live";
}

// How the work of a lane that is gone ended, by its task. Nothing is said when
// the Board does not say it.
export function outcome(task, reviewing) {
  if (!task) return null;
  const note = task.waiting?.label?.replace(/^waits for you: /, "") || task.note || "";
  const last = task.manualAttempts?.[0]?.outcome;
  if (task.state === "merged") return ["done", "Merged"];
  if (task.state === "review") return reviewing ? null : ["done", "Built"];
  if (task.state === "cancelled" || task.state === "dropped") return ["stopped", "Dropped"];
  if (task.state === "building") return reviewing ? ["back", "Sent back" + (note ? " · " + note : "")] : null;
  if (reviewing) return ["done", "Reviewed" + (note ? " · " + note : "")];
  if (last === "interrupted" || /interrupted/.test(task.note)) return ["stopped", "Interrupted" + (note && note !== "interrupted" ? " · " + note : "")];
  if (/^stopped/.test(last) || /^stopped/.test(task.note)) return ["stopped", "Stopped"];
  if (last === "timed out") return ["failed", note || "Out of time"];
  if (last === "failed" || /fail|does not compile/.test(task.note)) return ["failed", note || "Failed"];
  return task.state === "failed" ? ["failed", note || "Failed"] : ["back", note || "Waits again"];
}

export function createLanes(root, {evGet} = {}) {
  const list = node("ul", "cw-lanes");
  list.setAttribute("aria-label", "Workers");
  root.append(list);
  const lanes = new Map();
  let ticker, connected = true, opened = "";
  const still = () => document.hidden || globalThis.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
  const move = (el, frames, duration, easing = "cubic-bezier(.16,1,.3,1)") => still() ? null : el.animate?.(frames, {duration, easing});

  function make(key) {
    const item = node("li", "cw-lane");
    const head = button("cw-head", "", () => toggle(key));
    head.setAttribute("aria-expanded", "false");
    head.setAttribute("data-hint", "Show what it prints");
    const title = node("span", "cw-title"), small = node("small", "cw-facts");
    head.append(title, small);
    const rail = node("i", "cw-rail"), living = node("i", "cw-living"), steps = node("ol", "cw-steps");
    living.setAttribute("aria-hidden", "true");
    const word = node("p", "cw-word"), todo = node("p", "cw-todo"), bar = node("span", "cw-bar"), now = node("span", "");
    word.setAttribute("role", "status");
    bar.setAttribute("aria-hidden", "true");
    todo.append(bar, now);
    item.append(rail, head, living, steps, word, todo);
    const lane = {key, item, head, title, small, living, steps, word, todo, bar, now, rows: []};
    lanes.set(key, lane);
    return lane;
  }

  // The output opens in the lane, so that nothing covers the work around it.
  function toggle(key) {
    const was = opened && lanes.get(opened);
    if (was) {
      was.stop?.();
      was.out?.remove();
      was.stop = was.out = null;
      was.head.setAttribute("aria-expanded", "false");
      was.item.removeAttribute("data-open");
    }
    const lane = opened === key ? null : lanes.get(key);
    opened = lane ? key : "";
    if (!lane || !evGet) return;
    const out = pane();
    let looking = true;
    lane.stop = () => { looking = false; };
    lane.out = node("div", "cw-out");
    lane.out.append(...out.parts);
    lane.item.append(lane.out);
    lane.item.setAttribute("data-open", "");
    lane.head.setAttribute("aria-expanded", "true");
    hint(out.state, "Reading its output …");
    move(lane.out, {opacity: [0, 1], transform: ["translateY(-6px)", "none"]}, 260);
    follow(out, lane.task, evGet, () => looking && lane.out?.isConnected);
  }

  // A step is what the worker says it does. When it says another one, the one
  // before is over: how long it took is known, how it ended is not.
  function step(lane, words, since) {
    const last = lane.rows.at(-1);
    if (last?.words === words && last.since === since) return;
    if (last) {
      last.item.setAttribute("data-past", "");
      const took = (Date.parse(since) - Date.parse(last.since)) / 1000;
      hint(last.time, took >= 1 ? ago(took) : "");
    }
    const item = node("li", "cw-step-row"), mark = node("i", "cw-mark"), what = node("span", "cw-what"), time = node("span", "cw-time");
    mark.setAttribute("aria-hidden", "true");
    const [, verb, rest] = /^(\S+)\s*([^]*)$/.exec(words) || [null, words, ""];
    what.append(node("b", "", verb), rest ? " " + rest : "");
    item.append(mark, what, time);
    lane.steps.append(item);
    lane.rows.push({item, time, words, since});
    while (lane.rows.length > past + 1) lane.rows.shift().item.remove();
    if (last) move(item, {opacity: [0, 1], transform: ["translateY(6px)", "none"]}, 220);
  }

  function draw(lane, l, tasks) {
    const {id, task, title} = subject(l, tasks), state = laneState(l);
    lane.data = l;
    lane.task = id;
    lane.base = l.elapsedSec || 0;
    lane.seen = performance.now();
    lane.provider = l.provider || l.name?.replace(/-\d+$/, "") || "";
    const model = l.model || (l.reviewing ? "" : task?.model) || "";
    // A lane goes on with another model when its provider or Marshal changes it.
    if (lane.model && model && lane.model !== model) lane.before = lane.model;
    lane.model = model || lane.model || "";
    lane.item.setAttribute("data-state", state);
    hint(lane.title, (l.reviewing ? "Review · " : "") + (title || l.task || id));
    lane.who = [id, [modelName(lane.model) || engineName(lane.provider), l.effort].filter(Boolean).join(" ") +
      (lane.before ? ", was " + modelName(lane.before) : ""), l.helpers ? count(l.helpers, "helper", "helpers") : ""].filter(Boolean).join(" · ");
    globalThis.consoleLiving?.worker(lane.living, {provider: lane.provider, model: lane.model, level: l.effort || "",
      activity: state === "live" || state === "review" ? "working" : "waiting"});
    step(lane, l.doing || l.step || (l.reviewing ? "reviewing" : "working"), l.doingSince || "");
    lane.todo.hidden = !l.todoTotal;
    if (l.todoTotal) {
      const done = Math.min(l.todoDone || 0, l.todoTotal), many = l.todoTotal > 12;
      while (lane.bar.children.length !== (many ? 1 : l.todoTotal)) {
        if (lane.bar.children.length > (many ? 1 : l.todoTotal)) lane.bar.lastChild.remove();
        else lane.bar.append(node("i", ""));
      }
      [...lane.bar.children].forEach((el, i) => el.toggleAttribute("data-done", !many && i < done));
      hint(lane.now, done + " of " + l.todoTotal + (l.todoNow ? " · " + l.todoNow : " done"));
    }
    tell(lane);
  }

  // The words with a clock in them.
  function tell(lane) {
    if (lane.ending) return;
    const l = lane.data, state = lane.item.getAttribute("data-state"), now = Date.now();
    const age = Math.floor((now - Date.parse(l.signal?.at || "")) / 1000), row = lane.rows.at(-1);
    let words = "";
    if (state === "ended") words = "The worker has ended";
    else if (state === "stale") words = "No sign of life" + (age > 0 ? " for " + ago(age) : "");
    else if (state === "unseen") words = l.note || l.signal.label || "Marshal cannot see this worker now";
    else if (state === "quiet") words = "Quiet" + (age > 0 ? " for " + ago(age) : "");
    else if (state === "asks") words = "No output for over 2 min. It may be waiting for input";
    else if (state === "retry") {
      const left = Math.ceil((Date.parse(l.retryAt) - now) / 1000);
      words = left > 0 ? "Trying again in " + ago(left) : "Trying again now";
    }
    if (l.notice && state !== "unseen") words = [words, l.notice].filter(Boolean).join(" · ");
    hint(lane.word, words);
    const since = Math.floor((now - Date.parse(row.since)) / 1000);
    hint(row.time, since >= 1 && !["ended", "stale", "unseen"].includes(state) ? ago(since) : "");
    const elapsed = lane.base ? ago(lane.base + (connected ? (performance.now() - lane.seen) / 1000 : 0)) : "";
    hint(lane.small, [lane.who, elapsed].filter(Boolean).join(" · "));
  }
  function tick() {
    if (!document.hidden && connected) for (const lane of lanes.values()) tell(lane);
  }

  function leave(lane) {
    if (opened === lane.key) toggle(lane.key);
    clearTimeout(lane.timer);
    lanes.delete(lane.key);
    const last = move(lane.item, {opacity: [1, 0]}, 180, "ease-out");
    const end = () => shift(() => { lane.item.remove(); root.hidden = !lanes.size; });
    if (last) last.onfinish = end;
    else end();
  }
  // shift lets the lanes glide to where a change of the list puts them.
  function shift(change) {
    const was = [...lanes.values()].map(l => [l.item, l.item.getBoundingClientRect().top]);
    change();
    for (const [item, from] of was) {
      const y = from - item.getBoundingClientRect().top;
      if (y) move(item, {transform: [`translateY(${y}px)`, "none"]}, 260);
    }
  }

  function update(frame) {
    connected = true;
    const tasks = frame?.tasks || [], live = new Set();
    for (const l of frame?.lanes?.items || []) {
      const {id} = subject(l, tasks);
      if (!id) continue;
      let key = (l.reviewing ? "review " : "") + id;
      if (live.has(key)) key += " " + l.name;
      live.add(key);
      let lane = lanes.get(key);
      const fresh = !lane;
      if (fresh) lane = make(key);
      if (lane.ending) {
        clearTimeout(lane.timer);
        lane.ending = false;
      }
      draw(lane, l, tasks);
      if (!fresh) continue;
      list.append(lane.item);
      move(lane.item, {opacity: [0, 1], transform: ["translateY(10px)", "none"]}, 300);
      move(lane.item.firstChild, {transform: ["scaleY(0)", "none"]}, 300);
    }
    for (const lane of [...lanes.values()]) {
      if (live.has(lane.key) || lane.ending) continue;
      const end = outcome(tasks.find(t => t.id === lane.task), lane.data.reviewing);
      if (!end) { leave(lane); continue; }
      lane.ending = true;
      lane.item.setAttribute("data-state", end[0]);
      hint(lane.word, end[1]);
      lane.timer = setTimeout(() => leave(lane), gone);
    }
    if (lanes.size) root.hidden = false;
    if (lanes.size && !ticker) ticker = setInterval(tick, 1000);
    else if (!lanes.size && ticker) { clearInterval(ticker); ticker = 0; }
    return lanes.size;
  }

  return {update, lost() { connected = false; }, destroy() {
    clearInterval(ticker);
    for (const lane of lanes.values()) { lane.stop?.(); clearTimeout(lane.timer); }
    lanes.clear();
    list.remove();
  }};
}
