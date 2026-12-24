// Mount once per visible run. subscribe(update) connects the existing frame
// controller and returns its detach function. Without it the view is static.
// project may supply additional structured, redacted facts for each snapshot.
import "./console-marks.js";
import "./console-ask.js";

const sources = ["run", "worker", "tool", "event"];
const levels = ["debug", "info", "warn", "error"];
const limit = 240;

// What became of one attempt, from the outcomes Marshal records. A review that
// ended is done whatever it advises, unless it left the decision to the owner.
function attemptMark(a, finished) {
  if (!finished) return consoleMarks[/^queued\b/.test(a.phase || "") ? "queued" : "running"];
  const outcome = a.outcome || "";
  if (outcome === "review needs your decision") return consoleMarks.needsYou;
  if (/^(review waits|waiting) /.test(outcome)) return consoleMarks.queued;
  if (/^review stopped\b/.test(outcome)) return consoleMarks.interrupted;
  // A refused merge begins with the name of its task.
  if (/^(\S+ )?not merged\b|^not delivered: |^did not accept the result$/.test(outcome)) return consoleMarks.failed;
  if (/^(review|already) |^plan check fix /.test(outcome)) return consoleMarks.done;
  return consoleMarks.of(outcome);
}

// A failed attempt is an error; one that was returned, stopped or waits for the
// owner is a warning.
function attemptLevel(a, mark) {
  if (mark === consoleMarks.failed) return "error";
  return mark === consoleMarks.needsYou || mark === consoleMarks.interrupted || mark === consoleMarks.stopped ||
    /\breturned\b/.test(a.outcome || "") ? "warn" : "info";
}

// A heartbeat that stopped is an error. A quiet worker, or one Marshal cannot
// see, is a warning.
const signalLevels = {stale: "error", quiet: "warn", unverifiable: "warn"};

// What the Board says about a worker when it begins, ends or hands in.
const ofWorker = /^\S+ (?:started on|handed in for review)\b|\b(?:worker for task|worker exited)\b|^Task \S+ (?:attempt \d+ |was )handed in\b/;
// The whole of a build, from its order to its end.
const ofBuild = e => e.kind === "build" || /^Build (?:started|finished|failed|stopped)\b/.test(e.text || "");

// Activity and steps arrive newest first. A folded event's last occurrence
// determines its position, while the first occurrence identifies the row.
export function logRows(frame) {
  const rows = [];
  for (const e of (frame.activity || []).slice(0, limit).reverse()) {
    const level = e.tone === "bad" ? "error" : e.tone === "warn" ? "warn" : "info";
    rows.push({ source: ofBuild(e) ? "run" : ofWorker.test(e.text || "") || e.task && e.kind === "signal" ? "worker" : "event", id: e.id, task: e.task, branch: e.branch, at: e.last || e.at, first: e.at, kind: e.kind,
      text: e.text, detail: e.detail, count: e.count, level });
  }
  for (const step of (frame.steps?.items || []).slice(0, limit).reverse()) {
    rows.push({ source: "tool", at: step.at, kind: step.kind, text: consoleAsk.title(step.text), level: "info" });
  }
  for (const lane of frame.lanes?.items || []) {
    const signal = lane.signal;
    if (!signal?.at || !signal.state || signal.state === "none") continue;
    rows.push({ source: "worker", task: lane.task, at: signal.at, kind: signal.state,
      level: signalLevels[signal.state] || "info",
      text: [lane.name, signal.label || signal.state].filter(Boolean).join(" · ") });
  }
  for (const task of frame.tasks || []) {
    for (const a of task.manualAttempts || []) {
      const started = a.started?.startsWith("0001-") ? "" : a.started;
      const finished = a.finished?.startsWith("0001-") ? "" : a.finished;
      const mark = attemptMark(a, finished);
      rows.push({ source: "run", task: a.taskId || task.id, first: started,
        at: finished || started, kind: a.stage, text: [a.stage, a.phase].filter(Boolean).join(" · "),
        mark, level: attemptLevel(a, mark), detail: a.outcome });
    }
  }
  return rows;
}

// A line says what happened in words that can be shown to anybody: a link, a
// folder, an account or a secret in it is left out, the sentence around it stays.
// Only a line in which something of that kind is still found, as when it runs
// over a line break, is left out whole. Apply this before indexing, truncation,
// identity, or any DOM operation.
const hidden = "[hidden]";
function place(path) {
  const parts = path.split(/[\\/]+/).filter(Boolean);
  const at = parts.findIndex(p => /^(?:users|home|private|tmp|root|~)$/i.test(p));
  // The folder right under "home" is the name of an account.
  const named = /^(?:users|home)$/i.test(parts[at]) ? at + 2 : at + 1;
  return parts.length > named ? "…/" + parts.at(-1) : "a folder" + (/[.:]+$/.exec(path)?.[0] || "");
}
function display(value) {
  if (typeof value !== "string") return "";
  const text = value
    .replace(/-----BEGIN[^]*?PRIVATE KEY-----[^]*?(?:-----END[^]*?-----|$)/g, hidden)
    .replace(/\bhttps?:\/\/[^\s"'<>`)\]]+/gi, "[a link]")
    .replace(/(?:localhost|127\.0\.0\.1|\[::1\]):\d+[^\s"'<>`)\]]*/gi, "[a link]")
    .replace(/(--(?:[\w-]+[-_])?(?:token|password|secret|api[-_]?key))(?:=|\s+)(?:"[^"]*"|'[^']*'|\S+)/gi, "$1 " + hidden)
    // Nobody can tell where such a value ends, so the rest of its line goes too.
    .replace(/["']?[\w-]*(?:token|secret|passw(?:or)?d|api[-_]?key|authorization|cookie)[\w-]*["']?\s*[:=][^\n]*/gi, hidden)
    .replace(/\bbearer\s[^\n]*/gi, hidden)
    .replace(/\b(?:sk-|gh[pousr]_|github_pat_|xox[baprs]-)\S+/gi, hidden)
    .replace(/[\w.+-]+@[\w-]+(?:\.[\w-]+)+/g, "[an account]")
    .replace(/(?:file:\/\/)?(?:\b[a-z]:)?[\\/](?:users|home|private|tmp|root)[\\/][^\s"'<>`)\],;]*|~[\\/][^\s"'<>`)\],;]*/gi, place);
  const compact = text.replace(/[\s│║|]/gu, "");
  const link = /https?:|localhost:|127\.0\.0\.1|\[::1\]|[?&](?:token|t)=/i;
  const personal = /[\w.+-]@[\w-]+\.[a-z]{2,}|[\\/](?:users|home|private|tmp|root)[\\/]|~[\\/]/i;
  const sensitive = /(?:token|secret|passw(?:or)?d|api[-_]?key|authorization|cookie)["']?[:=]|bearer|-----BEGIN.*PRIVATEKEY/i;
  const credential = /--(?:[\w-]+[-_])?(?:token|password|secret|api[-_]?key)\b(?! \[hidden\])|\b(?:sk-|gh[pousr]_|github_pat_|xox[baprs]-)\S+/i;
  if (link.test(compact) || personal.test(compact) || sensitive.test(compact) || credential.test(text)) {
    return "Not shown here: it names a link, a folder or a sign-in.";
  }
  return text.length > 4000 ? text.slice(0, 4000) + "…" : text;
}

// The Board stamps some lines in UTC and some in its own zone. Show every
// time on the page's clock, "2026-01-02 15:04:05", as the other pages do.
function local(value) {
  const date = new Date(value);
  if (isNaN(date)) return value;
  const two = n => String(n).padStart(2, "0");
  return [date.getFullYear(), two(date.getMonth() + 1), two(date.getDate())].join("-") + " " +
    [date.getHours(), date.getMinutes(), date.getSeconds()].map(two).join(":");
}

function snapshot(input) {
  const occurrences = new Map();
  const rows = [];
  for (const item of input) {
    if (!sources.includes(item.source)) continue;
    const source = item.source;
    const level = levels.includes(item.level) ? item.level : "";
    const [task, branch, kind, text, detail, at, first] =
      [item.task, item.branch, item.kind, item.text, item.detail, item.at, item.first].map(display);
    if (!text && !kind) continue;
    const count = Number.isSafeInteger(item.count) && item.count > 1 ? item.count : "";
    const shown = local(at), began = local(first);
    const base = JSON.stringify(item.id ? [source, item.id] : [source, task, branch, first || at, kind, text, detail]);
    const nth = occurrences.get(base) || 0;
    occurrences.set(base, nth + 1);
    const fields = { source, task, branch, level, kind, first: began !== shown ? began : "", at: shown, count, detail };
    const info = Object.entries(fields).filter(([, v]) => v)
      .map(([name, v]) => name.padEnd(9) + v).join("\n");
    const mark = item.mark ? item.mark.glyph + " " + item.mark.word + " · " : "";
    const message = mark + (text || kind) + (count ? " ×" + count : "");
    rows.push({ key: base + nth, source, task, branch, level, message, info, detail, mark: !!item.mark,
      day: shown.slice(0, 10), began: fields.first, at: shown,
      clock: shown.match(/ (\d\d:\d\d:\d\d)$/)?.[1] || shown,
      time: Date.parse(at) || 0, search: (message + "\n" + info).toLowerCase() });
  }
  return rows.sort((a, b) => a.time - b.time).slice(-limit);
}

const sourceNames = {run: "Builds", worker: "Workers", tool: "Marshal", event: "Events"};
// A line counts once: what went wrong is an error and no warning as well.
const thresholds = [["Every line", ""], ["Warnings", "warn"], ["Errors", "error"]];
const plural = (n, one) => n + " " + one + (n === 1 ? "" : "s");

export function mountConsoleLogs(host, frame, { subscribe, project = logRows } = {}) {
  const doc = host.ownerDocument;
  function add(parent, tag, cls, text) {
    const node = doc.createElement(tag);
    if (cls) node.className = cls;
    if (text) node.textContent = text;
    parent.append(node);
    return node;
  }
  function button(parent, cls, text, click) {
    const node = add(parent, "button", cls, text);
    node.type = "button";
    node.addEventListener("click", click);
    return node;
  }
  function setText(node, text) {
    if (node.textContent !== text) node.textContent = text;
  }
  const root = add(host, "section", "cv console-logs");
  add(root, "h1", "", "Logs");
  const says = add(root, "p", "cv-says");
  const bar = add(root, "div", "cl-bar");
  // Each choice is one press and keeps its place: a count may change, a button
  // never comes or goes.
  function choices(label, names, choose) {
    const group = add(bar, "div", "cv-filters");
    group.setAttribute("role", "group");
    group.setAttribute("aria-label", label);
    return names.map(([name, value]) => {
      const b = button(group, "cv-filter", "", () => { choose(value); render(); });
      add(b, "span", "", name);
      return {b, value, count: add(b, "small")};
    });
  }
  let source = "", level = "";
  const bySource = choices("Source", [["All", ""], ...sources.map(name => [sourceNames[name], name])], value => { source = value; });
  const byLevel = choices("Level", thresholds, value => { level = value; });
  const find = add(bar, "div", "cl-find");
  const query = add(find, "input", "cv-find");
  query.type = "search";
  query.placeholder = "Search the lines";
  query.autocomplete = "off";
  query.setAttribute("aria-label", "Search the lines");
  query.addEventListener("input", render);
  const tail = button(find, "cv-act cl-tail", "", () => {
    if (following) {
      paused = true;
      following = false;
      status();
    } else resume();
  });
  const tailDot = add(tail, "i"), tailText = add(tail, "span");
  tailDot.setAttribute("aria-hidden", "true");
  tail.hidden = !subscribe;
  const scroll = add(root, "div", "cl-scroll");
  scroll.tabIndex = 0;
  scroll.setAttribute("role", "region");
  scroll.setAttribute("aria-label", "Log lines");

  let rows = snapshot(project(frame)), latest = rows;
  let following = Boolean(subscribe), paused = false, closed = false;
  let opened = "", top = 0, drawn = null;
  const buttons = new Map(), unseen = new Set();
  const calm = () => typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;

  const fits = (row, from, only) => (!from || row.source === from) && (!only || row.level === only) &&
    row.search.includes(query.value.trim().toLowerCase());
  const matches = row => fits(row, source, level);

  function status() {
    tail.setAttribute("aria-pressed", String(following));
    const n = unseen.size ? latest.filter(row => unseen.has(row.key) && matches(row)).length : 0;
    setText(tailText, following ? "Follows new lines" : n ? plural(n, "new line") : "Stands still");
    tail.setAttribute("aria-label", following ? "Follows new lines. Stop here" : "Follow new lines" + (n ? ", " + n + " new" : ""));
  }

  function resume() {
    paused = false;
    following = true;
    unseen.clear();
    rows = latest;
    render();
  }

  scroll.addEventListener("scroll", () => {
    const y = scroll.scrollTop;
    if (subscribe && !paused && y !== top) {
      const wasFollowing = following, previousCount = unseen.size;
      if (y + scroll.clientHeight >= scroll.scrollHeight - 4) {
        following = true;
        unseen.clear();
      } else if (y < top) following = false;
      if (!following && y > top && unseen.size) {
        const edge = scroll.getBoundingClientRect().top + scroll.clientHeight;
        for (const key of unseen) {
          if (buttons.get(key)?.getBoundingClientRect().top < edge) unseen.delete(key);
        }
      }
      if (following !== wasFollowing || unseen.size !== previousCount) status();
    }
    top = y;
  });

  function headline() {
    if (!rows.length) return "";
    const bad = rows.filter(r => r.level === "error").length, warn = rows.filter(r => r.level === "warn").length;
    const found = [bad && plural(bad, "error"), warn && plural(warn, "warning")].filter(Boolean).join(" and ");
    const today = local(new Date().toISOString()).slice(0, 10), first = rows[0], since = first.day === today ? first.clock.slice(0, 5) : first.at.slice(0, 16);
    return (found ? found + " in " : "No warning in ") + plural(rows.length, "line") + (first.clock ? " since " + since : "") + ".";
  }

  function render() {
    const shown = rows.filter(matches);
    const remaining = new Set(shown.map(row => row.key));
    const edge = scroll.getBoundingClientRect().top;
    let anchor, offset, focus;
    for (const [key, node] of buttons) {
      if (doc.activeElement === node) focus = key;
      if (!following && !anchor && remaining.has(key)) {
        const rect = node.parentNode.getBoundingClientRect();
        if (rect.bottom > edge && rect.top < edge + scroll.clientHeight) {
          anchor = key;
          offset = rect.top - edge;
        }
      }
    }
    setText(says, headline());
    for (const {b, value, count} of bySource) {
      b.setAttribute("aria-pressed", String(source === value));
      setText(count, String(rows.filter(row => fits(row, value, level)).length));
    }
    for (const {b, value, count} of byLevel) {
      b.setAttribute("aria-pressed", String(level === value));
      setText(count, value ? String(rows.filter(row => fits(row, source, value)).length) : "");
    }
    bar.hidden = !rows.length;
    if (!rows.some(row => row.key === opened)) opened = "";
    buttons.clear();
    const list = doc.createElement("ol"), fresh = [];
    const today = local(new Date().toISOString()).slice(0, 10);
    let day = today;
    for (const row of shown) {
      if (row.day && row.day !== day && row.clock) {
        day = row.day;
        add(list, "li", "cl-day", new Date(row.time).toLocaleDateString("en-US", {weekday: "long", month: "long", day: "numeric"}));
      }
      const line = add(list, "li", "cl-line");
      if (row.level) line.setAttribute("data-level", row.level);
      const toggle = button(line, "cl-toggle", "", () => {
        opened = opened === row.key ? "" : row.key;
        if (opened) following = false;
        render();
      });
      buttons.set(row.key, toggle);
      toggle.setAttribute("aria-expanded", String(opened === row.key));
      add(toggle, "time", "", row.clock);
      add(toggle, "span", "cl-message", row.message);
      add(toggle, "span", "cl-task", row.task.replace(/^review /, "").split(" ")[0]);
      if (["warn", "error"].includes(row.level)) toggle.setAttribute("aria-label", (row.level === "warn" ? "Warning. " : "Error. ") + row.clock + " " + row.message);
      if (opened === row.key) {
        const more = add(line, "div", "cl-more");
        if (row.detail) add(more, "p", "cl-detail", row.detail);
        add(more, "p", "", [sourceNames[row.source], row.task, row.branch, (row.began ? "from " + row.began.replace(row.day + " ", "") + " to " : "at ") + row.clock, row.day !== today && row.day].filter(Boolean).join(" · "));
      }
      if (drawn && !drawn.has(row.key)) fresh.push(line);
    }
    if (!shown.length) {
      const none = add(list, "li", "cv-none");
      add(none, "b", "", rows.length ? "No line fits." : "Nothing happened yet.");
      add(none, "p", "", rows.length ? "Choose All and Every line, or empty the search." :
        "Every step of the Marshal and its workers is written here, as soon as there is one.");
    }
    scroll.replaceChildren(list);
    if (focus) (buttons.get(focus) || scroll).focus({ preventScroll: true });
    status();
    if (following) scroll.scrollTop = scroll.scrollHeight;
    else if (anchor) scroll.scrollTop += buttons.get(anchor).parentNode.getBoundingClientRect().top - edge - offset;
    else scroll.scrollTop = 0;
    top = scroll.scrollTop;
    // Only a line that has just been written comes in softly.
    drawn = new Set(rows.map(row => row.key));
    if (doc.hidden || fresh.length > 20) return;
    for (const line of fresh) {
      line.animate?.(calm() ? {opacity: [0, 1]} : {opacity: [0, 1], transform: ["translateY(6px)", "none"]}, {duration: calm() ? 150 : 240, easing: "ease-out"});
    }
  }

  function update(next) {
    if (closed) return;
    const incoming = snapshot(project(next));
    if (incoming.length === latest.length && incoming.every((row, i) =>
      row.key === latest[i].key && row.message === latest[i].message && row.info === latest[i].info)) return;
    const old = new Set(latest.map(row => row.key));
    latest = incoming;
    if (!following) {
      const retained = new Set(incoming.map(row => row.key));
      for (const key of unseen) if (!retained.has(key)) unseen.delete(key);
      for (const row of incoming) if (!old.has(row.key)) unseen.add(row.key);
    }
    if (paused) return status();
    rows = incoming;
    render();
  }

  render();
  const detach = subscribe?.(update);
  return function destroy() {
    if (closed) return;
    closed = true;
    detach?.();
    root.remove();
  };
}
