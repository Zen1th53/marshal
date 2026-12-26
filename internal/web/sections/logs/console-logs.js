// Mount once per visible run. subscribe(update) connects the existing frame
// controller and returns its detach function. Without it the view is static.
// project may supply additional structured, redacted facts for each snapshot.
import "./console-ask.js";

const sources = ["run", "worker", "tool", "event"];
const limit = 240;

// What the journal says about a worker when it begins, ends or hands in.
const ofWorker = /^\S+ (?:started on|handed in for review)\b|\b(?:worker for task|worker exited)\b|^Task \S+ (?:attempt \d+ |was )handed in\b/;
// The whole of a build, from its order to its end.
const ofBuild = e => e.kind === "build" || /^Build (?:started|finished|failed|stopped)\b/.test(e.text || "");

// Activity and steps arrive newest first.
function logRows(frame) {
  const rows = [];
  for (const e of (frame.activity || []).slice(0, limit).reverse()) {
    rows.push({ source: ofBuild(e) ? "run" : ofWorker.test(e.text || "") ? "worker" : "event", id: e.id, at: e.at, kind: e.kind,
      text: e.text, level: e.tone === "bad" ? "error" : e.tone === "warn" ? "warn" : "info" });
  }
  for (const step of (frame.steps?.items || []).slice(0, limit).reverse()) {
    const came = step.state === "declined" ? ", refused" : step.state === "failed" ? ", failed" : "";
    rows.push({ source: "tool", id: step.at + step.text + (step.second ? " second" : ""), at: step.at, text: consoleAsk.title(step.text) + came, level: "info" });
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

// The server tells every time in UTC. Show it on the page's clock, "2026-01-02 15:04:05", as the other pages do.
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
    const { source, level } = item, [kind, text, at] = [item.kind, item.text, item.at].map(display);
    if (!text && !kind) continue;
    const shown = local(at), base = JSON.stringify(item.id ? [source, item.id] : [source, at, kind, text]);
    const nth = occurrences.get(base) || 0;
    occurrences.set(base, nth + 1);
    const info = Object.entries({ source, level, kind, at: shown }).filter(([, v]) => v)
      .map(([name, v]) => name.padEnd(9) + v).join("\n");
    const message = text || kind;
    rows.push({ key: base + nth, source, level, message, info, day: shown.slice(0, 10), at: shown,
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
      if (["warn", "error"].includes(row.level)) toggle.setAttribute("aria-label", (row.level === "warn" ? "Warning. " : "Error. ") + row.clock + " " + row.message);
      if (opened === row.key) {
        const more = add(line, "div", "cl-more");
        add(more, "p", "", [sourceNames[row.source], "at " + row.clock, row.day !== today && row.day].filter(Boolean).join(" · "));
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
