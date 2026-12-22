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
