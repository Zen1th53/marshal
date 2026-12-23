// Mount once per visible run. subscribe(update) connects the existing frame
// controller and returns its detach function. Without it the view is static.
// project may supply additional structured, redacted facts for each snapshot.
import "./console-marks.js";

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

// Activity and steps arrive newest first. A folded event's last occurrence
// determines its position, while the first occurrence identifies the row.
export function logRows(frame) {
  const rows = [];
  for (const e of (frame.activity || []).slice(0, limit).reverse()) {
    const level = e.tone === "bad" ? "error" : e.tone === "warn" ? "warn" : "info";
    rows.push({ source: "event", id: e.id, task: e.task, branch: e.branch, at: e.last || e.at, first: e.at, kind: e.kind,
      text: e.text, detail: e.detail, count: e.count, level });
  }
  for (const step of (frame.steps?.items || []).slice(0, limit).reverse()) {
    rows.push({ source: "tool", at: step.at, kind: step.kind, text: step.text, level: "info" });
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

// The controller must supply public display values. Omit a whole field if
// it still contains a link (even a keyless one) or private material. Apply
// this before indexing, truncation, identity, or any DOM operation.
function display(value) {
  if (typeof value !== "string") return "";
  const compact = value.replace(/[\s│║|]/gu, "");
  const link = /https?:|localhost:|127\.0\.0\.1|\[::1\]|[?&](?:token|t)=/i;
  const personal = /@|[\\/](?:users|home|private|tmp|root)[\\/]|~[\\/]/i;
  const sensitive = /(?:token|secret|passw(?:or)?d|api[-_]?key|authorization|cookie)["']?[:=]|bearer|-----BEGIN.*PRIVATEKEY/i;
  const credential = /--(?:[\w-]+[-_])?(?:token|password|secret|api[-_]?key)\b|\b(?:sk-|gh[pousr]_|github_pat_|xox[baprs]-)\S+/i;
  if (link.test(compact) || personal.test(compact) || sensitive.test(compact) || credential.test(value)) {
    return "[redacted]";
  }
  return value.length > 4000 ? value.slice(0, 4000) + "…" : value;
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
    const group = JSON.stringify([source, task, branch, shown.slice(0, 10)]);
    const base = JSON.stringify(item.id ? [source, item.id] : [source, task, branch, first || at, kind, text, detail]);
    const nth = occurrences.get(base) || 0;
    occurrences.set(base, nth + 1);
    const fields = { source, task, branch, level, kind, first: began !== shown ? began : "", at: shown, count, detail };
    const info = Object.entries(fields).filter(([, v]) => v)
      .map(([name, v]) => name.padEnd(9) + v).join("\n");
    const mark = item.mark ? item.mark.glyph + " " + item.mark.word + " · " : "";
    const message = mark + (text || kind) + (count ? " ×" + count : "");
    rows.push({ key: base + nth, group, source, task, branch, level, message, info,
      clock: shown.match(/ (\d\d:\d\d:\d\d)$/)?.[1] || shown,
      time: Date.parse(at) || 0, search: (message + "\n" + info).toLowerCase() });
  }
  return rows.sort((a, b) => a.time - b.time).slice(-limit);
}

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
  const root = add(host, "section", "console-logs");
  const head = add(root, "div", "cl-head");
  add(head, "h1", "", "Logs");
  const count = add(head, "span", "cl-count");
  // The terminal can run in another zone than this browser.
  const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  if (zone) add(head, "span", "cl-count", "Times in " + zone);
  const bar = add(root, "div", "cl-bar");
  const chips = add(bar, "div", "cl-sources");
  chips.setAttribute("role", "group");
  chips.setAttribute("aria-label", "Source");
  const feeds = {run: "tasks", worker: "lanes", tool: "steps", event: "activity"};
  const excluded = new Set();
  const filters = sources.map(source => button(chips, "cl-source", source, () => {
    if (!excluded.delete(source)) excluded.add(source);
    render();
  }));
  const label = add(bar, "label", "cl-level");
  add(label, "span", "", "Level");
  const select = add(label, "select");
  select.setAttribute("aria-label", "Minimum level");
  ["All levels", "Info and above", "Warnings and above", "Errors only"].forEach((name, i) => {
    add(select, "option", "", name).value = levels[i];
  });
  select.value = levels[0];
  select.addEventListener("change", render);
  const query = add(bar, "input");
  query.type = "search";
  query.placeholder = "Search";
  query.autocomplete = "off";
  query.setAttribute("aria-label", "Search the logs");
  query.addEventListener("input", render);
  const tail = button(bar, "cl-tail", "Live tail", () => {
    if (following) {
      paused = true;
      following = false;
      status();
    } else resume();
  });
  tail.hidden = !subscribe;
  const scroll = add(root, "div", "cl-scroll");
  scroll.tabIndex = 0;
  scroll.setAttribute("role", "region");
  scroll.setAttribute("aria-label", "Log lines");

  let rows = snapshot(project(frame)), latest = rows;
  let following = Boolean(subscribe), paused = false, closed = false;
  let opened = "", top = 0;
  const buttons = new Map(), unseen = new Set();

  function matches(row) {
    const min = levels.indexOf(select.value);
    return !excluded.has(row.source) && (!min || levels.indexOf(row.level) >= min)
      && row.search.includes(query.value.trim().toLowerCase());
  }

  function status() {
    tail.setAttribute("aria-pressed", String(following));
    const n = unseen.size ? latest.filter(row => unseen.has(row.key) && matches(row)).length : 0;
    tail.textContent = n ? "↓ " + n + " new" : "Live tail";
    tail.setAttribute("aria-label", following ? "Live tail" : "Resume live tail" + (n ? ", " + n + " new" : ""));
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
    count.textContent = shown.length + " of " + rows.length + " lines";
    filters.forEach((node, i) => {
      // In a live view any source may arrive next. Allow filtering it
      // before the first line without shifting controls under the pointer.
      const live = subscribe && project === logRows && Object.hasOwn(frame, feeds[sources[i]]);
      node.hidden = !live && !excluded.has(sources[i]) && !rows.some(row => row.source === sources[i]);
      node.setAttribute("aria-pressed", String(!excluded.has(sources[i])));
    });
    label.hidden = !rows.some(row => row.level) && select.value === "debug";
    if (!rows.some(row => row.key === opened)) opened = "";
    buttons.clear();
    const list = doc.createElement("ol");
    let previous, lines;
    for (const row of shown) {
      if (previous !== row.group) {
        previous = row.group;
        const block = add(list, "li", "cl-block");
        const header = add(block, "div", "cl-header");
        add(header, "span", "cl-chip cl-origin", row.source);
        if (row.task) add(header, "span", "cl-chip", row.task);
        if (row.branch) add(header, "span", "cl-chip cl-branch", "⑂ " + row.branch);
        add(header, "i", "cl-rule");
        if (row.clock) add(header, "time", "", row.clock);
        lines = add(block, "ol");
      }
      const line = add(lines, "li", "cl-line");
      const toggle = button(line, "cl-toggle", "", () => {
        opened = opened === row.key ? "" : row.key;
        if (opened) following = false;
        render();
      });
      buttons.set(row.key, toggle);
      toggle.setAttribute("aria-expanded", String(opened === row.key));
      if (row.level) add(toggle, "span", "cl-" + row.level, row.level);
      add(toggle, "span", "cl-message", row.message);
      if (opened === row.key) add(line, "pre", "", row.info);
    }
    if (!shown.length) add(list, "li", "cl-empty", rows.length ? "No lines match." : "No log lines.");
    scroll.replaceChildren(list);
    if (focus) (buttons.get(focus) || scroll).focus({ preventScroll: true });
    status();
    if (following) scroll.scrollTop = scroll.scrollHeight;
    else if (anchor) scroll.scrollTop += buttons.get(anchor).parentNode.getBoundingClientRect().top - edge - offset;
    else scroll.scrollTop = 0;
    top = scroll.scrollTop;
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
