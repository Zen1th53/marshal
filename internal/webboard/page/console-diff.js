// The switch of a diff, and the line that says what a finished task took.
// Both sheets load this module by themselves; without it a task shows its own
// diff and no figures.

// figures is "3m 10s · 4 files +80 −12 · 6.2k tokens · 33 tok/s" without the
// parts that are not known. The speed is over the model's own time only.
export function figures(e) {
  const known = (n, least) => Number.isSafeInteger(n) && n >= least;
  const out = [];
  if (known(e?.durationMs, 1)) out.push(span(Math.floor(e.durationMs / 1000)));
  if (known(e?.files, 0)) {
    out.push(e.files + (e.files === 1 ? " file" : " files") +
      (known(e.added, 0) && known(e.removed, 0) ? ` +${e.added} −${e.removed}` : ""));
  }
  if (known(e?.outputTokens, 1)) {
    out.push(count(e.outputTokens) + " tokens");
    const rate = known(e.modelMs, 1) ? e.outputTokens * 1000 / e.modelMs : NaN;
    if (rate < 1e6) out.push((rate < 1 ? "<1" : Math.round(rate)) + " tok/s");
  }
  return out.join(" · ");
}

function span(s) {
  if (s < 1) return "<1s";
  if (s < 60) return s + "s";
  return s < 3600 ? Math.floor(s / 60) + "m " + s % 60 + "s" : Math.floor(s / 3600) + "h " + Math.floor(s % 3600 / 60) + "m";
}
function count(n) {
  if (n < 1000) return String(n);
  return n < 999950 ? (n / 1000).toFixed(1).replace(".0", "") + "k" : (n / 1e6).toFixed(1).replace(".0", "") + "M";
}

// diffSwitch is a list of the diffs to look at: this task (first), the working
// tree, the branch, the last turn and recent commits. It stays hidden until the
// Board names something else than the task. pick(id) shows the chosen one.
export function diffSwitch(get, first, pick, cls = "") {
  const list = document.createElement("select");
  list.className = cls;
  list.setAttribute("aria-label", "Which diff");
  list.hidden = true;
  const add = (parent, id, label) => {
    const option = document.createElement("option");
    option.value = id;
    option.textContent = label;
    parent.append(option);
  };
  add(list, first, "This task");
  list.value = first;
  list.addEventListener("change", () => pick(list.value));
  Promise.resolve().then(() => get("/api/diff-sources")).then(reply => {
    const sources = reply?.ok && Array.isArray(reply.d?.sources) ? reply.d.sources : [];
    for (const s of sources) if (s?.id && s.label) add(list, s.id, s.label);
    list.hidden = !sources.length;
  }).catch(() => {});
  return list;
}

// splitFiles names the files of one page of a diff. A file can go on over
// several pages: carried is the name of the one this page starts in.
export function splitFiles(text, carried = "") {
  return text.split(/\n(?=diff --git )/).map((part, i) => {
    const name = /^diff --git .* b\/(.+)/.exec(part)?.[1] || !i && carried || "File " + (i + 1);
    const lines = part.split("\n");
    if (lines.at(-1) === "") lines.pop();
    let hunk = !part.startsWith("diff --git "), added = 0, removed = 0, fresh = false;
    const rows = [];
    for (const line of lines) {
      const head = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@ ?(.*)/.exec(line);
      if (head) {
        hunk = true;
        // A new file has one part, and it begins at its first line.
        if (!fresh) rows.push({kind: "meta", text: "Line " + (Number(head[2]) || Number(head[1])) + (head[3] ? " · " + head[3] : "")});
      } else if (hunk && line[0] === "+") {
        added++;
        rows.push({kind: "add", sign: "+", text: line.slice(1)});
      } else if (hunk && line[0] === "-") {
        removed++;
        rows.push({kind: "del", sign: "−", text: line.slice(1)});
      } else if (hunk) {
        rows.push({kind: line[0] === "\\" ? "meta" : "", text: line.replace(/^[ \\]/, "")});
      } else if (line.startsWith("new file mode ")) {
        fresh = true;
        rows.push({kind: "meta", text: "New file"});
      } else if (!/^(diff --git |index |--- |\+\+\+ )/.test(line)) {
        rows.push({kind: "meta", text: line}); // A rename, a mode or a binary file.
      }
    }
    return {name, rows, added, removed, counted: added + removed > 0};
  });
}

// diffView shows the diffs of sources ([{id, label}]) one at a time: which
// one, its files with what they add and remove, and the lines. Everything is
// one click. alive() is false when the owner's click no longer counts,
// onStale() hears that the saved diff was replaced, and more asks the Board
// for what else there is to compare. open(i) reads a source.
export function diffView({get, sources, note = "", more = false, doc = document, alive = () => true, onStale, onLoad}) {
  const make = (tag, cls, text) => {
    const el = doc.createElement(tag);
    el.className = cls;
    if (text) el.textContent = text;
    return el;
  };
  const press = (parent, cls, text, run) => {
    const b = make("button", cls, text);
    b.type = "button";
    b.addEventListener("click", () => { if (alive()) run(b); });
    parent.append(b);
    return b;
  };
  const group = (cls, label) => {
    const box = make("div", cls);
    box.setAttribute("role", "group");
    box.setAttribute("aria-label", label);
    return box;
  };
  const mark = (all, at) => all.forEach((b, i) => b.setAttribute("aria-pressed", String(i === at)));
  const element = make("div", "cd");
  const from = group("cd-from", "Which changes"), said = make("p", "cd-note"), files = group("cd-files", "Changed files");
  const code = make("pre", "cd-code"), rest = make("div", "cd-more"), turn = make("div", "cd-pages");
  said.setAttribute("role", "status");
  code.tabIndex = 0;
  element.append(from, said, files, code, rest, turn);
  let list = sources.slice(), at = 0, picks = [], pages = [], carried = [], asked = 0, closed = false;

  function drawSources() {
    picks = [];
    from.replaceChildren();
    if (list.length > 1) list.forEach((s, i) => {
      picks.push(press(from, "", s.label, () => open(i)));
      if (s.label.length > 28) picks[i].title = s.label;
    });
    mark(picks, at);
  }
  function open(i = 0) {
    at = i;
    mark(picks, at);
    pages = [];
    carried = [""];
    return load([list[i].id]);
  }
  // load reads the last page of way; the pages before it are the way back.
  async function load(way) {
    const ticket = ++asked;
    element.setAttribute("aria-busy", "true");
    if (!code.firstChild) said.textContent = "Loading diff…";
    let reply;
    try { reply = await get("/api/details/page?id=" + encodeURIComponent(way.at(-1))); }
    catch { /* The view says that it is not there. */ }
    if (closed || ticket !== asked) return;
    element.setAttribute("aria-busy", "false");
    for (const box of [files, code, rest, turn]) box.replaceChildren();
    if (reply?.code === 409) {
      said.textContent = "These changes were replaced by newer ones.";
      onStale?.();
      return;
    }
    if (!reply?.ok || typeof reply.d?.text !== "string") {
      said.textContent = "These changes cannot be read now.";
      press(turn, "", "Try again", () => load(way));
      onLoad?.();
      return;
    }
    pages = way;
    const page = pages.length - 1;
    const parts = reply.d.text ? splitFiles(reply.d.text, carried[page]) : [];
    carried[page + 1] = parts.at(-1)?.name || "";
    const plain = reply.d.text && !reply.d.text.startsWith("diff --git ");
    said.textContent = [note, page && "Page " + (page + 1), plain && carried[page] && carried[page] + ", continued",
      reply.d.note, !parts.length && !reply.d.note && "Nothing was changed."].filter(Boolean).join(" · ");
    const tabs = parts.map((part, i) => {
      const tab = press(files, "", part.name, () => { mark(tabs, i); draw(part); });
      if (part.counted) {
        tab.setAttribute("aria-label", part.name + ", " + part.added + " added, " + part.removed + " removed");
        if (part.added) tab.append(make("span", "cd-plus", "+" + part.added));
        if (part.removed) tab.append(make("span", "cd-minus", "−" + part.removed));
      }
      return tab;
    });
    if (parts.length) { mark(tabs, 0); draw(parts[0]); }
    if (page) press(turn, "", "Previous files", () => load(way.slice(0, -1)));
    if (reply.d.next) press(turn, "", "Next files", () => load(way.concat(reply.d.next)));
    onLoad?.();
  }
  // draw puts one file on the page, 2000 lines at a time.
  function draw(part) {
    code.replaceChildren();
    code.setAttribute("aria-label", part.name);
    let next = 0;
    (function some() {
      for (const end = Math.min(next + 2000, part.rows.length); next < end; next++) {
        const row = part.rows[next], line = make("span", row.kind ? "cd-" + row.kind : "", row.text + "\n");
        if (row.sign) line.setAttribute("data-s", row.sign);
        code.append(line);
      }
      rest.replaceChildren();
      if (next < part.rows.length) press(rest, "", "Show more lines", () => { some(); code.focus(); });
    })();
    code.scrollTop = 0;
  }

  drawSources();
  if (more) {
    Promise.resolve().then(() => get("/api/diff-sources")).then(reply => {
      const found = reply?.ok && Array.isArray(reply.d?.sources) ? reply.d.sources.filter(s => s?.id && s.label) : [];
      if (closed || !found.length) return;
      list = list.concat(found);
      drawSources();
    }).catch(() => {});
  }
  return {element, open, focus: () => (files.firstChild || code).focus(), close() { closed = true; element.remove(); }};
}
