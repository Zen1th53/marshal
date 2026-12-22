// Mount once per Advanced view. The controller supplies immutable Frame and
// DetailsReply snapshots from the same refresh. top.run is a display label.
// const tasks = createConsoleTasks(root, "tasks", {
//   renderWorkControls, renderReviewWaitActions, renderManualTask, renderDiff
// });
// tasks.update(frame, runId, details);  // or a Promise for that reply
// tasks.destroy();                     // on unmount
// Render hooks own their controls, previews and local feedback. No transport here.
const lanes = ["Waiting", "Building", "Review", "Done"];
const verdicts = new Map([
  ["accept", "Accepted"], ["return", "Sent back"],
  ["reassign", "Reassigned"], ["escalate", "Needs your attention"]
]);

function laneIndex(state) {
  switch (state) {
    case "building": return 1;
    case "review": return 2;
    case "merged": case "cancelled": case "dropped": return 3;
    default: return 0;
  }
}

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

function group(box, label, lines, cls = "") {
  if (!lines?.length) return;
  node(box, "h3", "", label);
  const list = node(box, "ul", cls);
  for (const line of lines) node(list, "li", "", line);
}

// Checks are already formatted by the details source. Keep each complete
// line, including commands without results and the worker's failure text.
function evidence(box, e, hooks) {
  if (!e) return;
  if (e.verdict || e.reasons?.length) {
    node(box, "h3", "ct-verdict", words("Review", verdicts.get(e.verdict) || e.verdict, e.reviewer));
    if (e.reasons?.length) group(box, "Findings", e.reasons, "ct-findings");
    else node(box, "p", "ct-muted", "No findings recorded.");
  }
  group(box, "Checks", e.checks, "ct-checks");
  if (e.claimsRefusal) group(box, "Hand-in claims", [e.claimsRefusal]);
  if (e.startEffort) group(box, "Worker start effort", [e.startEffort]);
  group(box, "Task scope", e.scope);
  group(box, "Changed paths", e.changed);
  group(box, "Limits", e.limits);
  if (e.base || e.result) node(box, "p", "ct-muted", words(e.base && "Base " + e.base, e.result && "Result " + e.result));
  if (e.retainedPath) group(box, "Retained worker evidence", [e.retainedPath]);
  if (e.diffId && hooks.renderDiff) hooks.renderDiff(e.diffId, node(box, "div", "ct-diff"));
}

function taskFacts(box, t, steps) {
  if (!t) return;
  if (t.note) node(box, "p", "ct-last", t.note);
  if (t.wait) node(box, "p", "", t.wait);
  if (t.waiting?.label && t.waiting.label !== t.note) node(box, "p", "", t.waiting.label);
  if (t.reviewWait && t.reviewWait.description !== t.waiting?.label) {
    node(box, "p", "", words(t.reviewWait.historical && "Earlier request", t.reviewWait.description));
  }
  if (t.reviewQueued) node(box, "p", "", "Review queued");
  if (t.reviewer) node(box, "p", "ct-muted", "Reviewer · " + t.reviewer);
  if (t.files) node(box, "p", "ct-muted", t.files);
  group(box, "Steps", steps, "ct-steps");
}

// Pass the existing renderers only the capabilities for this exact row.
// A historical manual task carries its run prefix in the frame and details.
function controls(row, frame, t, runId, hooks) {
  const settings = frame.settingsActions;
  const wait = t?.reviewWait;
  const caps = (settings?.capabilities || []).filter(c => {
    if (!t || !runId) return false;
    if (c.runId && c.runId !== runId) return false;
    if (c.target.kind === "task") return c.target.id === t.id;
    if (c.target.kind === "lane" || c.op.startsWith("manual/")) return c.taskId === t.id;
    return wait && !wait.historical && c.target.id === "review-provider";
  });
  const key = JSON.stringify([settings?.projectId, caps, wait, frame.manualMergeAction]);
  if (key === row.controlsKey) return;
  row.controlsKey = key;
  row.actions.replaceChildren();
  if (!caps.length) return;
  const scoped = {...frame, settingsActions: {...settings, capabilities: caps}};
  hooks.renderWorkControls?.(scoped, t.id, row.actions);
  if (wait && !wait.historical && (!wait.runId || wait.runId === runId)) {
    const merge = wait.merge && caps.some(c => c.op === "manual/merge" && c.runId === wait.runId);
    hooks.renderReviewWaitActions?.(scoped, {...t, reviewWait: {...wait, merge}}, row.actions);
  }
  hooks.renderManualTask?.(scoped, t, row.actions);
}

export function createConsoleTasks(root, view, hooks = {}) {
  const reviews = view === "reviews";
  const panel = node(root, "section", "ct-panel");
  const title = node(panel, "h1", "", reviews ? "Reviews" : "Tasks");
  title.tabIndex = -1;
  const status = node(panel, "p", "ct-status");
  status.setAttribute("role", "status");
  const body = node(panel, reviews ? "ul" : "div", reviews ? "ct-reviews" : "ct-lanes");
  const columns = reviews ? [{list: body}] : lanes.map(label => {
    const section = node(body, "section", "ct-lane");
    section.setAttribute("aria-label", label);
    const count = node(node(section, "h2", "", label), "span", "");
    const list = node(section, "ul", "");
    const empty = node(section, "p", "ct-muted", "Nothing here.");
    return {list, count, empty};
  });
  const rows = new Map();
  let cached;
  let open, generation = 0, destroyed = false;

  function expand(row, on) {
    row.toggle.setAttribute("aria-expanded", String(on));
    row.fold.hidden = !on;
    row.item.className = on ? "ct-row ct-open" : "ct-row";
    if (on) {
      open = row;
      fill(row);
    } else {
      open = undefined;
      row.actions.replaceChildren();
      row.facts.replaceChildren();
      row.record.replaceChildren();
      row.factsKey = row.detailKey = row.controlsKey = null;
    }
  }

  function makeRow(list, key) {
    const item = node(list, "li", "ct-row");
    const toggle = node(item, "button", "ct-toggle");
    toggle.type = "button";
    const name = node(toggle, "span", "ct-name");
    const result = node(toggle, "span", "ct-result");
    const meta = node(toggle, "span", "ct-meta");
    const fold = node(item, "div", "ct-fold");
    const content = node(fold, "div", "ct-content");
    const facts = node(content, "div", "ct-facts");
    const record = node(content, "div", "ct-record");
    const actions = node(fold, "div", "ct-actions");
    const row = {item, toggle, name, result, meta, fold, facts, record, actions};
    toggle.setAttribute("aria-expanded", "false");
    fold.hidden = true;
    toggle.onclick = () => {
      if (rows.get(key) !== row) return;
      const previous = open;
      if (previous) expand(previous, false);
      if (previous !== row) expand(row, true);
    };
    toggle.onkeydown = event => {
      if (event.key === "Escape" && open === row) {
        event.stopPropagation();
        expand(row, false);
      }
    };
    return row;
  }

  // tickLanes updates el and sig in place by frame index. Keep those
  // nodes across idle redraws so they never jump back to the snapshot.
  function workerMeta(row, text, items, id) {
    const parts = [];
    for (const [index, lane] of (items || []).entries()) {
      if (!lane.task) continue;
      const subject = lane.reviewing ? lane.task.replace(/^review /, "") : lane.task;
      if (!id || (subject !== id && !subject.startsWith(id + " "))) continue;
      const signal = lane.signal;
      const elapsed = lane.elapsedSec > 0 && signal?.state !== "exited";
      const beat = signal?.at && ["live", "quiet"].includes(signal.state) && lane.lastSignalSec >= 0;
      if (!elapsed && !beat) continue;
      const sep = () => (text || parts.length) ? " · " : "";
      if (lane.name) parts.push([sep() + lane.name]);
      if (elapsed) parts.push([sep(), "el", index, lane.elapsedSec]);
      if (beat) parts.push([sep() + "last signal ", "sig", index, lane.lastSignalSec]);
    }
    const key = JSON.stringify([text, parts]);
    if (row.metaKey === key) return;
    row.metaKey = key;
    row.meta.textContent = text;
    for (const [prefix, cls, index, seconds] of parts) {
      if (prefix) node(row.meta, "span", "", prefix);
      if (!cls) continue;
      const value = (seconds >= 60 ? Math.floor(seconds / 60) + "m " : "") + seconds % 60 + "s";
      const span = node(row.meta, "span", cls, value + (cls === "sig" ? " ago" : ""));
      span.setAttribute("data-lane", String(index));
    }
  }

  function fill(row) {
    const {frame, task, detail, runId} = row;
    const steps = [];
    if (task && !reviews) {
      for (const lane of frame.lanes?.items || []) {
        const subject = lane.reviewing ? lane.task.replace(/^review /, "") : lane.task;
        if (subject !== task.id && !subject.startsWith(task.id + " ")) continue;
        const step = words(lane.name, lane.step, lane.note);
        if (step) steps.push(step);
      }
      for (const a of task.manualAttempts || []) {
        if (a.runId !== runId || a.taskId !== task.id) continue;
        steps.push(words(a.stage, a.phase, a.outcome));
      }
      const key = JSON.stringify([task, steps]);
      if (key !== row.factsKey) {
        row.factsKey = key;
        row.facts.replaceChildren();
        taskFacts(row.facts, task, steps);
      }
    }
    const detailKey = JSON.stringify(detail);
    if (detailKey !== row.detailKey) {
      row.detailKey = detailKey;
      row.record.replaceChildren();
      evidence(row.record, detail, hooks);
    }
    controls(row, frame, task, runId, hooks);
  }

  function paint(frame, runId, reply, message) {
    const active = root.ownerDocument.activeElement;
    const focused = [...rows.values()].find(r => r.item.contains(active));
    const tasks = new Map((frame.tasks || []).map(t => [t.id, t]));
    const details = new Map((reply?.tasks || []).map(e => [e.task, e]));
    const seen = new Set();
    const counts = columns.map(() => 0);
    for (const id of (reviews ? details : tasks).keys()) {
      const t = tasks.get(id), e = details.get(id);
      if (reviews && !e.verdict && !e.reasons?.length) continue;
      const key = JSON.stringify([frame.settingsActions?.projectId, frame.top.project, runId || frame.top.run, id,
        reviews && [e.base, e.result, e.diffId]]);
      seen.add(key);
      const index = reviews ? 0 : laneIndex(t.state);
      const list = columns[index].list;
      const row = rows.get(key) || makeRow(list, key);
      rows.set(key, row);
      const before = list.children[counts[index]++];
      if (before !== row.item) list.insertBefore(row.item, before || null);
      Object.assign(row, {frame, task: t, detail: e, runId});
      setText(row.name, [id, reviews ? e.title : t.title].filter(Boolean).join(" "));
      workerMeta(row, reviews ? e.reviewer || "" : words(t.writer, t.model, t.effort,
        t.returns && "Sent back " + t.returns + "×", !["building", "review", "waiting"].includes(t.state) && t.state),
        reviews ? null : frame.lanes?.items, id);
      setText(row.result, reviews ? verdicts.get(e.verdict) || e.verdict || "" : "");
      row.result.className = "ct-result" + (reviews && e.verdict === "accept" ? " ct-ok" :
        reviews && ["return", "reassign", "escalate"].includes(e.verdict) ? " ct-warn" : "");
      if (row === open) fill(row);
    }
    for (const [key, row] of rows) {
      if (seen.has(key)) continue;
      if (open === row) expand(row, false);
      row.item.remove();
      rows.delete(key);
    }
    if (!reviews) columns.forEach(({count, empty}, i) => {
      setText(count, String(counts[i]));
      empty.hidden = counts[i] !== 0;
    });
    body.hidden = reviews && !seen.size;
    setText(status, message || (body.hidden ? "No reviews recorded." : ""));
    if (focused && root.ownerDocument.activeElement !== active) {
      const target = !panel.contains(focused.item) ? title : focused.item.contains(active) ? active : focused.toggle;
      target.focus({preventScroll: true});
    }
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
    function accept(reply) {
      if (generation !== ticket) return;
      const current = runId && reply?.run === runId && reply.scope === runId;
      cached = current ? {scope, identities, tasks: reply.tasks || []} : null;
      paint(frame, runId, cached,
        !current && (reviews || details) ? "Review details are unavailable." : "");
    }
    if (!details?.then) return accept(details);
    if (cached) {
      cached.tasks = cached.tasks.filter(e => cached.identities.get(e.task) === identities.get(e.task));
    }
    paint(frame, runId, cached, cached?.tasks.length ? "" : "Loading review details…");
    return details.then(accept, () => accept(null));
  }

  function destroy() {
    destroyed = true;
    generation++;
    cached = null;
    rows.clear();
    open = undefined;
    panel.remove();
  }
  return {update, destroy};
}
