// Mount element in the positioned Console shell above the status line.
// createConsoleRuns({evGet, onTask, onClose}).update(frame,
//   {runId, revision}) takes Board display data. Supply the full
// current run ID when no run capability carries it, never top.run (a label).
// Call open(trigger, decodedTaskID, keyboard) from the status line or router.
// onTask(id) reports user navigation ("" for Back). The controller owns hash
// encoding, history, filters and existing work controls. Forward outside(target),
// sent() and escape() from the shell. Dispose on project/session change.
function createConsoleRuns(dependencies) {
  "use strict";
  const {evGet, onTask, onClose, load = path => import(path)} = dependencies === undefined ? {} : dependencies;

  function node(tag, cls, text) {
    const el = document.createElement(tag);
    el.className = cls;
    if (text) el.textContent = text;
    return el;
  }
  function button(cls, text, action) {
    const el = node("button", cls, text);
    el.type = "button";
    // The second press of a double-click would undo the first.
    el.addEventListener("click", event => { if (!(event?.detail > 1)) action(event); });
    return el;
  }
  function join(...parts) { return parts.filter(Boolean).join(" · "); }
  function fact(box, label, value) {
    if (!value) return;
    const line = node("div", "cr-fact"), said = node("span", "", value);
    line.append(node("span", "cr-label", label), said);
    box.append(line);
    return said;
  }
  function group(box, label, entries) {
    if (!entries?.length) return;
    const list = node("ul", "cr-lines");
    for (const text of entries) list.append(node("li", "", text));
    box.append(node("h4", "", label), list);
  }
  function instant(value) {
    return value && !value.startsWith("0001-") ? Date.parse(value) : NaN;
  }
  function time(value) {
    const at = instant(value);
    if (!Number.isFinite(at)) return "";
    const date = new Date(at);
    const day = date.toDateString() === new Date().toDateString() ? "" : date.toLocaleDateString() + " ";
    return day + date.toTimeString().slice(0, 5);
  }
  const {activity, ago, clock} = createConsoleRuns.live;
  function lasted(a) {
    const ms = instant(a.finished) - instant(a.started);
    if (!(ms >= 0)) return "";
    return ms < 100 ? "<0.1 s" : ms < 60000 ? (ms / 1000).toFixed(1) + " s" : ago(Math.floor(ms / 1000));
  }
  function attemptTime(a) {
    const took = lasted(a);
    return took ? time(a.started) + ", took " + took : join(time(a.started), time(a.finished) && "Finished " + time(a.finished));
  }

  const element = node("aside", "console-runs");
  element.hidden = true;
  const header = node("div", "cr-head");
  const heading = node("h2", "");
  const dismiss = button("cr-dismiss", "×", () => close(true));
  header.append(heading, dismiss);
  const status = node("div", "cr-status");
  status.setAttribute("role", "status");
  const list = node("ul", "cr-list");
  const again = button("cr-again", "Read it again", () => { signature = undefined; refresh(); });
  // What Marshal keeps of the talk in this project, under the runs.
  const footer = node("div", "cr-foot");
  footer.hidden = true;
  const said = button("cr-said", "Kept conversation", () => {
    talk.open = !talk.open;
    drawTalk();
    if (talk.open) { appear(pages); said.scrollIntoView({block: "nearest"}); }
  });
  const pages = node("div", "cr-talk");
  footer.append(said, pages);
  // The rows stay readable while the connection is lost, but they are old.
  const old = node("div", "cr-status cr-old");
  old.setAttribute("role", "status");
  element.append(header, old, list, status, again, footer);

  let frame, options, manual, run, trigger, selected = "";
  let generation = 0, signature, evidence = [], about = new Map(), message = "";
  let talk = {open: false}, broken = false;
  let timer, keyboardFocus, disposed = false;
  const rows = new Map();
  // What the open sheet has shown: each task's state, and the order of the
  // rows. The first list of an open sheet is where motion starts from.
  let seen = null, order = [], ghost = null;

  // Motion follows a row that is new or changed, never a repaint. The system's
  // Reduce motion setting keeps a short fade and drops every movement.
  function calm() {
    return typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
  }
  function moves(el) { return !document.hidden && typeof el.animate === "function"; }
  function appear(el) {
    if (moves(el)) el.animate({opacity: [0, 1]}, {duration: calm() ? 150 : 180, easing: "ease-out"});
  }
  function blink(el) {
    if (moves(el)) el.animate({opacity: [1, 0]}, {duration: calm() ? 150 : 300, easing: "ease-out", pseudoElement: "::after"});
  }

  // places notes where the rows stand if the next list puts them in another
  // order. A long list jumps, and so does everything under Reduce motion.
  function places(next) {
    const kept = order.filter(id => next.includes(id)), after = next.filter(id => kept.includes(id));
    order = next;
    if (next.length > 20 || kept.every((id, i) => id === after[i]) || calm()) return [];
    return kept.map(id => rows.get(id)).filter(row => row && moves(row.item))
      .map(row => ({row, was: row.item.getBoundingClientRect()}));
  }
  function slide(from) {
    for (const {row} of from) row.slide?.cancel();
    const now = from.map(({row}) => row.item.getBoundingClientRect());
    from.forEach(({row, was}, i) => {
      const y = was.top - now[i].top;
      if (y) row.slide = row.item.animate({transform: [`translateY(${y}px)`, "none"]}, {duration: 180, easing: "ease-out"});
    });
  }

  // The sheet itself closes at once. A picture of it, which nobody can reach,
  // sinks away in its place.
  function sink() {
    if (!moves(element) || calm()) return;
    ghost?.remove();
    const picture = ghost = element.cloneNode(true);
    picture.classList.add("cr-ghost");
    picture.inert = true;
    picture.setAttribute("aria-hidden", "true");
    element.after(picture);
    picture.scrollTop = element.scrollTop;
    // Beside the conversation it goes out at the side it came from.
    const aside = globalThis.innerWidth >= 1160;
    const leave = picture.animate({opacity: [1, aside ? 1 : 0], transform: ["none", aside ? "translateX(calc(100% + 12px))" : "translateY(100%)"]},
      {duration: aside ? 300 : 180, easing: "cubic-bezier(.25,1,.5,1)", fill: "forwards"});
    leave.onfinish = () => picture.remove();
  }

  function update(next, config = {}) {
    if (disposed) return;
    const caps = next.settingsActions?.capabilities || [];
    const current = config.runId || caps.find(c => c.target.kind === "run" && c.runId)?.runId;
    const mode = next.top.workMode?.toLowerCase() === "manual";
    if (frame && (run !== current || manual !== mode || next.top.project !== frame.top.project)) {
      close(false, true);
    }
    frame = next;
    options = config;
    old.textContent = "";
    run = current;
    manual = mode;
    heading.textContent = manual ? "Runs" : "Tasks";
    element.setAttribute("aria-label", heading.textContent);
    dismiss.setAttribute("aria-label", manual ? "Close runs" : "Close tasks");
    if (!element.hidden) refresh();
  }

  // lost says that the rows are those of an earlier time.
  function lost() {
    if (!disposed) old.textContent = "Not up to date: the connection is lost.";
  }

  function laneRate(l) {
    if (frame.lastRun || l.step !== "idle" || l.reviewing || l.stale || l.waiting || l.modelWaitSec ||
        (l.process && l.process !== "exited") || (l.signal?.state && l.signal.state !== "none")) return "";
    // RateFigure can round a speed just below one million up to it.
    if (!Number.isInteger(l.rate) || l.rate < 0 || l.rate > 1e6) return "";
    return "last task " + (l.rate === 0 ? "<1" : l.rate) + " t/s";
  }

  // The shared mark and word of a state. States of a task that the table does
  // not have, such as review, keep their own word. So does waiting: a built task
  // that waits for its merge is not queued.
  function marked(state) {
    if (state === "waiting") return state;
    if (state === "handed_in") return "built";
    const mark = globalThis.consoleMarks?.of(state);
    return mark && (mark.word !== "unknown" || state === "unknown") ? mark.glyph + " " + mark.word : state;
  }

  function lanesOf(id) {
    return (frame.lanes?.items || []).filter(l => {
      const subject = l.reviewing ? (l.task || "").replace(/^review /, "") : l.task || "";
      return id && (subject === id || subject.startsWith(id + " "));
    });
  }
  // Under the task's title, so that a folded row says it too.
  function liveLines(row, lanes, took) {
    const lines = lanes.flatMap(activity);
    if (took) lines.push([took, "", ""]);
    const key = JSON.stringify(lines);
    if (row.liveKey === key) return;
    row.liveKey = key;
    row.live.replaceChildren(...lines.map(([before, at, after]) => {
      const line = node("span", "cr-live-line", before === "retry" ? "" : before);
      if (at) {
        const span = node("span", "", clock(before, at));
        Object.assign(span.dataset, {before, at});
        line.append(span, after);
      }
      return line;
    }));
    row.live.hidden = !lines.length;
  }
  let ticking;
  function tick() {
    if (document.hidden) return;
    for (const span of list.querySelectorAll(".cr-live [data-at]")) {
      span.textContent = clock(span.dataset.before, span.dataset.at);
    }
  }

  // The live output, the diff and the names of the models are modules of their
  // own, read with the first open sheet. Without them there is no button, and a
  // model keeps the name the Board gives it.
  let output = null, looks = null, engines = null, asked = false;
  function findModules() {
    if (asked) return;
    asked = true;
    const use = (path, take) => load(path).then(module => {
      take(module);
      if (frame && !element.hidden) render();
    }).catch(() => { asked = false; });
    use("/console-diff.js", module => { looks = module; });
    use("/console-worker.js", module => { output = module; });
    use("/console-engines.js", module => { engines = module; });
  }
  function modelOf(name) { return name && engines?.modelName(name) || name; }
  function engineOf(name) { return name && engines?.engineName(name) || name; }
  function levelOf(name) { return name && engines?.levelName(name) || name; }
  function reviewer(name) { return engineOf((name || "").replace(/^marshal:/, "").replace(/-\d+$/, "").split(" ")[0]); }
  // The output of the task's worker opens in the row. It stays after the worker
  // has ended, until it is closed.
  function outputButton(row, id, lanes) {
    if (!output || !row.out && !lanes.length) {
      row.output.replaceChildren();
      row.tail = null;
      return;
    }
    if (row.tail) return;
    row.tail = button("", "Live output", () => {
      if (row.out) return hush(row);
      row.out = output.watch(id, evGet);
      row.printed.append(row.out.element);
      row.tail.textContent = "Close output";
      row.tail.setAttribute("aria-expanded", "true");
      appear(row.out.element);
    });
    row.tail.setAttribute("aria-expanded", "false");
    row.output.append(row.tail);
  }
  function hush(row) {
    if (!row.out) return;
    row.out.close();
    row.out = null;
    row.tail.textContent = "Live output";
    row.tail.setAttribute("aria-expanded", "false");
    if (!element.hidden) render();
  }

  function attemptsFor(task, historical) {
    const split = task.id.indexOf("/");
    const owner = historical ? task.id.slice(0, split) : run;
    const id = historical ? task.id.slice(split + 1) : task.id;
    return (task.manualAttempts || []).filter(a => a.taskId === id && (!owner || a.runId === owner));
  }

  // A stage of the run in words. "current" alone reads like the task's own state.
  function stageWords(state) {
    return {current: "under way", todo: "not started"}[state] || state;
  }

  function progress(task, historical) {
    const steps = node("ol", "cr-steps");
    function step(name, state, took) {
      if (!name) return;
      const line = node("li", "", join(name, stageWords(state)));
      if (took) line.append(node("span", "cr-took", took));
      line.setAttribute("data-state", state || "");
      steps.append(line);
    }
    if (manual) {
      // Attempts arrive newest first. Keep retries distinct in the full record.
      const stages = new Map();
      for (const a of attemptsFor(task, historical)) {
        if (!stages.has(a.stage)) stages.set(a.stage, a);
      }
      for (const a of [...stages.values()].reverse()) step(a.stage, a.outcome || a.phase, lasted(a));
    } else {
      for (const s of frame.plan?.stages || []) step(s.name, s.state);
    }
    steps.setAttribute("aria-label", manual ? "Latest attempts" : "Run stages");
    return steps;
  }

  // Keep run-wide facts out of earlier runs. Events have no task identity.
  function describe(task, historical) {
    const lanes = historical ? [] : (frame.lanes?.items || []).filter(l =>
      l.task === task.id || l.task.startsWith(task.id + " "));
    const lane = lanes.find(l => !l.reviewing);
    const worker = join(engineOf(task.writer || lane?.provider), modelOf(task.model || lane?.model), levelOf(task.effort || lane?.effort));
    const box = node("div", "cr-body");
    fact(box, "Worker", worker);
    fact(box, "Reviewer", reviewer(task.reviewer));
    for (const l of lanes) {
      const said = fact(box, l.reviewing ? "Reviewer now" : "Worker now", join(l.name, l.step, l.process, l.note, laneRate(l)));
      // The page counts on in this node by the lane's place in the frame.
      if (said && l.signal?.at && ["live", "quiet"].includes(l.signal.state) && l.lastSignalSec >= 0) {
        const beat = node("span", "sig", seconds(l.lastSignalSec) + " ago");
        beat.setAttribute("data-lane", String(frame.lanes.items.indexOf(l)));
        said.append(node("span", "", " · last sign of life "), beat);
      }
    }
    fact(box, "Files", task.files);
    fact(box, "Note", task.note);
    fact(box, "Waiting", join(task.wait, task.waiting?.label, task.waiting?.source));
    fact(box, "Review request", task.reviewWait?.description);
    if (task.returns) fact(box, "Sent back", task.returns === 1 ? "once" : task.returns + " times");
    if (manual) {
      const attempts = attemptsFor(task, historical);
      group(box, "Attempts", attempts.map(a => join(a.stage, a.phase, a.outcome,
        attemptTime(a),
        time(a.deadline) && "had time until " + time(a.deadline))));
    }
    if (!historical) {
      const plan = frame.plan;
      fact(box, "Plan", join(plan?.title, plan?.accepted));
      group(box, "Steps of the run", plan?.stages?.filter(s => !manual || s.state !== "skipped" || s.note).map(s => join(s.name, stageWords(s.state), s.note)));
      group(box, "What happened", frame.activity?.map(a => join(time(a.at), a.text, a.detail)));
    }
    return box;
  }

  const verdicts = {accept: "Accepted", return: "Sent back", reassign: "Reassigned", escalate: "Needs your attention"};
  // A review names its findings once more in one long line. That line says
  // nothing new when each of its parts already stands by itself.
  function findings(reasons = []) {
    return reasons.filter(r => {
      const all = /^Independent review \(\w+\): (.*)$/s.exec(r);
      return !all || !all[1].split("; ").every(p => reasons.includes(p));
    });
  }
  // The same facts in the same words as in Tasks.
  function showEvidence(box, e) {
    fact(box, "Review", join(verdicts[e.verdict] || e.verdict, reviewer(e.reviewer)));
    group(box, "What the review found", findings(e.reasons));
    group(box, "Why it was sent back", e.returned && [e.returned]);
    for (const old of e.earlier || []) {
      group(box, join("Earlier review", "attempt " + old.attempt, verdicts[old.verdict] || old.verdict, reviewer(old.reviewer)), findings(old.reasons));
    }
    // Includes commands without outcomes and explicit skipped/not-run lines.
    group(box, "Checks", e.checks);
    group(box, "Changed files", e.changed);
    group(box, "What the hand-in claimed", e.claimsRefusal && [e.claimsRefusal]);
    group(box, "Files it may change", e.scope);
    group(box, "Limits", e.limits);
    // This number belongs only to the kept hand-in, never a manual row or action.
    const attempt = Number.isSafeInteger(e.handInAttempt) && e.handInAttempt > 0 ? "Handed in by attempt " + e.handInAttempt : "";
    const commits = [e.base && "from " + e.base.slice(0, 10), e.result && "to " + e.result.slice(0, 10)].filter(Boolean).join(" ");
    group(box, "Kept for you", [commits && "Commits " + commits, e.startEffort && "Started with thinking " + levelOf(e.startEffort), attempt].filter(Boolean));
  }

  // The talk is read a page at a time: the newest one comes with the details,
  // and one page takes the place of the other.
  function drawTalk() {
    const page = talk.page;
    footer.hidden = !page;
    said.setAttribute("aria-expanded", String(talk.open));
    pages.hidden = !talk.open;
    if (!page || !talk.open || pages.shown === page && pages.news === talk.news) return;
    pages.shown = page;
    pages.news = talk.news;
    const focused = pages.contains(document.activeElement);
    pages.replaceChildren();
    if (page.unavailable) pages.append(node("p", "cr-label", page.unavailable));
    if (page.older) pages.append(button("cr-turn", "Earlier messages", () => turn(page.older)));
    for (const m of page.messages || []) {
      const row = node("div", "cr-msg");
      row.append(node("b", "", join(/^(owner|operator|you)$/i.test(m.role) ? "You" : engineOf(m.role), time(m.at))), node("p", "", m.text));
      pages.append(row);
    }
    if (page.newer) pages.append(button("cr-turn", "Later messages", () => turn(page.newer)));
    if (talk.news) {
      const line = node("p", "cr-label", talk.news);
      line.setAttribute("role", "status");
      pages.append(line, button("cr-turn", "Show the newest messages", () => { talk.kept = false; talk.news = ""; signature = undefined; refresh(); }));
    }
    if (focused) said.focus();
  }
  async function turn(id) {
    const asked = talk.asked = {}, here = talk;
    let reply;
    try { reply = await evGet("/api/details/page?id=" + encodeURIComponent(id)); }
    catch (_) { /* The line below says so. */ }
    if (talk !== here || talk.asked !== asked) return;
    if (reply?.ok && Array.isArray(reply.d?.messages)) Object.assign(talk, {page: reply.d, kept: true, news: ""});
    else talk.news = reply?.code === 409 ? "The conversation went on since this page was read." : "This page cannot be read now.";
    drawTalk();
  }

  // The diff opens under the buttons of its row. Newer changes take the place
  // of an open one, and other news of the run leaves it alone.
  function changes(row, id, diffId) {
    if (row.diffId === diffId && (row.look || !diffId || !looks)) return;
    const again = !!row.view && !!diffId;
    fold(row);
    row.diffId = diffId;
    row.look?.remove();
    row.look = null;
    if (!diffId || !looks) return;
    row.look = button("cr-look", "Open diff", () => { if (row.view) fold(row); else show(row, id); });
    row.look.setAttribute("aria-expanded", "false");
    row.acts.append(row.look);
    if (again) show(row, id, "Newer changes took the place of the ones you had open.");
  }
  function show(row, id, note = "") {
    const view = row.view = looks.diffView({get: evGet, sources: [{id: row.diffId, label: "This task"}], more: true, note,
      alive: () => row.view === view && !element.hidden,
      onStale: () => { signature = undefined; refresh(); }});
    row.changes.append(view.element);
    row.look.textContent = "Close diff";
    row.look.setAttribute("aria-expanded", "true");
    appear(view.element);
    view.open(0);
  }
  function fold(row) {
    if (!row.view) return;
    const focused = row.changes.contains(document.activeElement);
    row.view.close();
    row.view = null;
    if (!row.look) return;
    row.look.textContent = "Open diff";
    row.look.setAttribute("aria-expanded", "false");
    if (focused) row.look.focus();
  }

  function makeRow(id) {
    const item = node("li", "");
    const toggle = button("cr-row", "", () => {
      select(selected === id ? "" : id, true);
      onTask?.(selected);
    });
    const title = node("span", "cr-title");
    const state = node("span", "cr-state");
    const meta = node("span", "cr-meta");
    const live = node("span", "cr-live");
    live.hidden = true;
    toggle.append(title, state, meta, live);
    const detail = node("div", "cr-detail");
    const body = node("div", "");
    const result = node("div", "cr-result");
    const acts = node("div", "cr-acts"), output = node("span", "cr-output");
    acts.append(output);
    const brief = node("div", "cr-brief");
    const changes = node("div", "cr-changes"), printed = node("div", "");
    const more = node("details", "cr-more");
    more.append(node("summary", "", "Details and evidence"), body, result);
    detail.append(brief, acts, printed, changes, more);
    item.append(toggle, detail);
    return {item, toggle, title, acts, state, meta, live, output, printed, detail, body, result, brief, changes, more};
  }

  function seconds(n) { return (n >= 60 ? Math.floor(n / 60) + "m " : "") + n % 60 + "s"; }

  // tickLanes updates el in place by frame index. Keep that node across idle
  // redraws so it never jumps back to the snapshot.
  function workerMeta(row, text, items, id) {
    const parts = [];
    for (const [index, lane] of (items || []).entries()) {
      if (!lane.task) continue;
      const subject = lane.reviewing ? lane.task.replace(/^review /, "") : lane.task;
      if (!id || (subject !== id && !subject.startsWith(id + " "))) continue;
      if (!(lane.elapsedSec > 0) || lane.signal?.state === "exited") continue;
      parts.push([(text || parts.length ? " · " : "") + (lane.reviewing ? "review " : ""), index, lane.elapsedSec]);
    }
    const key = JSON.stringify([text, parts]);
    if (row.metaKey === key) return;
    row.metaKey = key;
    row.meta.textContent = text;
    for (const [prefix, index, elapsed] of parts) {
      if (prefix) row.meta.append(node("span", "", prefix));
      const span = node("span", "el", seconds(elapsed));
      row.meta.append(span);
      span.setAttribute("data-lane", String(index));
    }
  }

  const tones = ["failed", "blocked", "building", "working", "paused", "returned",
    "waiting", "running", "merged", "done", "completed", "reviewing"];

  function earlierRuns() { return frame.nowLine?.earlierRuns || "Earlier runs"; }

  function render() {
    const tasks = new Map((frame.tasks || []).map(t => [t.id, t]));
    for (const p of frame.paused?.tasks || []) {
      const id = p.title.split(" ")[0];
      if (id && !tasks.has(id)) tasks.set(id, {id, title: p.title, state: "paused", note: join(p.progress, p.kept)});
    }
    const current = new Set(tasks.keys());
    const byID = new Map();
    for (const e of evidence) {
      byID.set(e.task, e);
      if (manual && !tasks.has(e.task)) {
        tasks.set(e.task, {id: e.task, title: e.title, state: e.state});
      }
    }
    const active = document.activeElement;
    const inside = element.contains(active);
    const from = places([...tasks.keys()]);
    const known = seen;
    seen ||= new Map();
    for (const [id, row] of rows) {
      if (!tasks.has(id)) {
        row.view?.close();
        row.out?.close();
        row.item.remove();
        rows.delete(id);
      }
    }
    let previous = null, group = "";
    for (const [id, task] of tasks) {
      const row = rows.get(id) || makeRow(id);
      rows.set(id, row);
      const before = previous ? previous.nextSibling : list.firstChild;
      if (before !== row.item) list.insertBefore(row.item, before);
      previous = row.item;
      const historical = manual && id.includes("/");
      const expanded = selected === id;
      const e = byID.get(id);
      const state = task.state || "unknown";
      row.title.textContent = task.title || id;
      const name = !manual ? "" : historical ? earlierRuns() : frame.top.run || "This run";
      row.item.setAttribute("data-group", name === group ? "" : name);
      group = name;
      row.state.textContent = marked(state);
      row.state.className = "cr-state " + (tones.includes(state) ? "cr-" + state : "");
      // Earlier runs come and go with the details read. They are never news.
      if (known && !known.has(id)) {
        if (current.has(id)) appear(row.item);
      } else if (known && known.get(id) !== state) {
        blink(row.toggle);
      }
      seen.set(id, state);
      row.toggle.setAttribute("aria-expanded", String(expanded));
      row.detail.hidden = !expanded;
      if (!expanded) {
        row.more.open = false;
        row.out?.close();
        row.out = null;
        if (row.tail) { row.output.replaceChildren(); row.tail = null; }
      }
      if (expanded) {
        const key = JSON.stringify([!!engines, task, historical ? null : [frame.plan, frame.activity,
          frame.lanes?.items?.map(l => [l.task, l.name, l.reviewing, l.provider, l.model, l.effort,
            l.step, l.process, l.note, laneRate(l), l.signal?.state])]]);
        if (key !== row.key) {
          row.key = key;
          const note = join(task.wait || task.note, task.waiting?.label, task.reviewWait?.description);
          row.brief.replaceChildren(node("div", "cr-last", note), progress(task, historical));
          row.body.replaceChildren(describe(task, historical));
        }
      }
      // A folded task must drop even a pending page, including when
      // reopened before the old request resolves.
      const result = expanded ? e : undefined, evident = result && JSON.stringify([!!engines, result]);
      if (row.evident !== evident) {
        row.evident = evident;
        row.result.replaceChildren();
        if (result) showEvidence(row.result, result);
      }
      changes(row, id, result?.diffId || "");
      // The model at work now can be another one than the task was given.
      const lane = !historical && lanesOf(id).find(l => !l.reviewing), model = lane?.model || task.model;
      workerMeta(row, join(historical ? id.replace("/", " · ") : id, [modelOf(model) || task.writer, lane?.effort || task.effort].filter(Boolean).join(" ")), historical ? null : frame.lanes?.items, id);
      const lanes = historical ? [] : lanesOf(id);
      liveLines(row, lanes, state !== "building" && e && looks?.figures(e));
      outputButton(row, id, lanes);
    }
    slide(from);
    status.textContent = message || (selected && !tasks.has(selected) ? "This task is not in this run any more. Press another one." :
      !tasks.size ? (manual ? "Nothing was built here yet. Say in the conversation what you want." : "No tasks.") : "");
    again.hidden = !broken;
    drawTalk();
    if (inside && !element.contains(document.activeElement)) {
      (element.contains(active) ? active : rows.get(selected)?.toggle || dismiss).focus();
    }
  }

  function refresh() {
    // Ignore clock ticks. A changed attempt, task or supplied revision
    // invalidates both the details read and any outstanding diff page.
    const key = JSON.stringify([run, options.revision, frame.tasks, frame.paused?.tasks]);
    if (key === signature) return render();
    signature = key;
    const ticket = ++generation;
    // What is known of a task holds until the task itself changes.
    const now = new Map([...frame.tasks || [], ...frame.paused?.tasks || []].map(t => [t.id, JSON.stringify(t)]));
    evidence = evidence.filter(e => about.get(e.task) === now.get(e.task));
    about = now;
    message = "";
    broken = false;
    if (!evGet || !run) { evidence = []; return render(); }
    message = "Loading details…";
    render();
    read(ticket);
  }

  async function read(ticket) {
    let reply;
    try { reply = await evGet("/api/details?run=" + encodeURIComponent(run)); }
    catch (_) { /* Display only local feedback. */ }
    if (ticket !== generation) return;
    if (reply?.ok && reply.d?.scope === run) {
      evidence = reply.d.tasks || [];
      message = "";
      const page = reply.d.transcript;
      if (!talk.kept) talk.page = page?.messages?.length ? page : null;
    } else {
      evidence = [];
      broken = true;
      message = reply?.code === 409 || reply?.ok ? "The run changed while its details were read." : "The details of these tasks could not be read.";
    }
    render();
    if (selected && document.activeElement === dismiss && keyboardFocus) {
      rows.get(selected)?.toggle.scrollIntoView({block: "nearest"});
    }
  }

  function select(id, focus) {
    const previous = selected;
    // The rows below glide to where the opened one leaves them.
    const from = focus && rows.size <= 20 && !calm() ? [...rows.values()].filter(row => moves(row.item))
      .map(row => ({row, was: row.item.getBoundingClientRect()})) : [];
    selected = id;
    render();
    slide(from);
    if (id && focus && rows.has(id)) appear(rows.get(id).detail);
    const target = rows.get(id || previous)?.toggle;
    if (focus) (target || dismiss).focus();
    if (id) target?.scrollIntoView({block: "nearest"});
  }
  function open(from, id, keyboard = true) {
    if (disposed || !frame) return;
    cancel();
    if (element.hidden) element.scrollTop = 0;
    if (trigger !== from) trigger?.setAttribute("aria-expanded", "false");
    trigger = from;
    trigger?.setAttribute("aria-expanded", "true");
    ghost?.remove();
    keyboardFocus = keyboard;
    element.hidden = false;
    clearInterval(ticking);
    ticking = setInterval(tick, 1000);
    findModules();
    refresh();
    if (id === undefined) {
      select(manual ? "" : frame.tasks?.[0]?.id || "", false);
      if (keyboard) dismiss.focus();
    } else {
      select(id, keyboard);
    }
  }
  function close(restore, now) {
    if (element.hidden) return;
    cancel();
    clearInterval(ticking);
    if (!now) sink();
    generation++;
    signature = undefined;
    selected = "";
    evidence = [];
    talk = {open: false};
    for (const row of rows.values()) { row.view?.close(); row.out?.close(); }
    seen = null;
    order = [];
    rows.clear();
    list.replaceChildren();
    element.hidden = true;
    trigger?.setAttribute("aria-expanded", "false");
    if (restore && trigger?.isConnected) trigger.focus();
    onClose?.();
  }
  function escape() {
    if (element.hidden) return false;
    close(true);
    return true;
  }
  function outside(target) {
    if (!element.contains(target) && !trigger?.contains(target)) close(false);
  }
  function cancel() { clearTimeout(timer); }
  element.addEventListener("keydown", event => {
    keyboardFocus = true;
    if (event.key === "Escape" && !event.isComposing && !event.defaultPrevented && escape()) {
      event.preventDefault();
      event.stopPropagation();
    }
  });
  element.addEventListener("pointerdown", () => { keyboardFocus = false; cancel(); });
  element.addEventListener("pointerenter", cancel);
  element.addEventListener("pointerleave", event => {
    cancel();
    if (event.pointerType !== "mouse" || event.buttons) return;
    timer = setTimeout(() => {
      const focus = document.activeElement;
      if (element.contains(focus) && (keyboardFocus || focus.matches(":focus-visible"))) return;
      const selection = document.getSelection();
      if (selection && !selection.isCollapsed && element.contains(selection.anchorNode)) return;
      close(element.contains(focus));
    }, 1400);
  });
  return {element, update, lost, open, outside, escape, sent: () => close(false),
    close: () => close(true), dispose() {
      disposed = true;
      close(false, true);
      ghost?.remove();
      element.remove();
    }};
}

// The live line of a worker, which the Tasks view shows as well.
createConsoleRuns.live = (() => {
  "use strict";
  function ago(seconds) {
    const s = Math.max(0, Math.floor(seconds));
    return (s >= 60 ? Math.floor(s / 60) + "m " : "") + s % 60 + "s";
  }

  // What a lane's worker does now, one entry per line. A line with a clock is
  // [text before, moment, text after]; what is not reported is not said.
  function activity(l) {
    const out = [];
    if (l.doing) out.push([l.doing, l.doingSince || "", ""]);
    if (l.mayWaitForInput) out.push(["No output for over 2 min; the command may be waiting for input", "", ""]);
    if (l.retryAt) out.push(["retry", l.retryAt, l.notice ? " · " + l.notice : ""]);
    else if (l.notice) out.push([l.notice, "", ""]);
    if (l.todoTotal) out.push([`${l.todoDone || 0} of ${l.todoTotal}` + (l.todoNow ? " · " + l.todoNow : " to-dos done"), "", ""]);
    if (l.helpers) out.push([l.helpers + (l.helpers === 1 ? " sub-agent" : " sub-agents"), "", ""]);
    return out;
  }
  function clock(before, at) {
    const now = Date.now(), then = Date.parse(at);
    if (before === "retry") return then > now ? "retrying in " + ago(Math.ceil((then - now) / 1000)) : "retrying now";
    return now - then >= 1000 ? " · " + ago((now - then) / 1000) : "";
  }
  return {activity, ago, clock};
})();
