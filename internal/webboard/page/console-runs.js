// Mount element in the positioned Console shell above the status line.
// createConsoleRuns({evGet, onTask, onClose, setAdvanced}).update(frame,
//   {runId, revision, advanced}) takes Board display data. Supply the full
// current run ID when no run capability carries it, never top.run (a label).
// Call open(trigger, decodedTaskID, keyboard) from the status line or router.
// onTask(id) reports user navigation ("" for Back). The controller owns hash
// encoding, history, filters and existing work controls. Forward outside(target),
// sent() and escape() from the shell. Dispose on project/session change.
function createConsoleRuns(dependencies) {
  "use strict";
  const {evGet, onTask, onClose, setAdvanced} = dependencies === undefined ? {} : dependencies;

  function node(tag, cls, text) {
    const el = document.createElement(tag);
    el.className = cls;
    if (text) el.textContent = text;
    return el;
  }
  function button(cls, text, action) {
    const el = node("button", cls, text);
    el.type = "button";
    el.addEventListener("click", action);
    return el;
  }
  function join(...parts) { return parts.filter(Boolean).join(" · "); }
  function fact(box, label, value) {
    if (!value) return;
    const line = node("div", "cr-fact");
    line.append(node("span", "cr-label", label), node("span", "", value));
    box.append(line);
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
  function attemptTime(a) {
    const ms = instant(a.finished) - instant(a.started);
    if (!(ms >= 0)) return join(time(a.started), time(a.finished) && "Finished " + time(a.finished));
    const elapsed = ms < 100 ? "<0.1 s" : ms < 60000 ? (ms / 1000).toFixed(1) + " s" : ago(Math.floor(ms / 1000));
    return time(a.started) + ", took " + elapsed;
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
  const footer = node("div", "cr-foot");
  const advanced = button("cr-advanced", "Advanced", () => setAdvanced(!options.advanced));
  advanced.setAttribute("role", "switch");
  footer.append(advanced);
  // The rows stay readable while the connection is lost, but they are old.
  const old = node("div", "cr-status cr-old");
  old.setAttribute("role", "status");
  element.append(header, old, list, status, footer);

  let frame, options, manual, run, trigger, selected = "";
  let generation = 0, signature, evidence = [], message = "";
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
    footer.hidden = !setAdvanced || typeof config.advanced !== "boolean";
    advanced.setAttribute("aria-checked", String(!!config.advanced));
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

  // The live output and the switch of a diff are modules of their own, read
  // with the first open sheet. Without them there is no button and no switch.
  let output = null, looks = null, asked = false;
  function findOutput() {
    if (asked) return;
    asked = true;
    import("/console-diff.js").then(module => {
      looks = module;
      for (const row of rows.values()) row.evidence = undefined; // drawn again, with the switch
      if (frame && !element.hidden) render();
    }).catch(() => {});
    import("/console-worker.js").then(module => {
      output = module;
      if (frame && !element.hidden) render();
    }).catch(() => {});
  }
  function outputButtons(row, id, lanes) {
    const names = output ? lanes.map(l => l.name).filter(Boolean) : [];
    const key = JSON.stringify(names);
    if (row.outputKey === key) return;
    row.outputKey = key;
    row.output.replaceChildren(...names.map(name => {
      const open = button("", names.length > 1 ? "Live output · " + name : "Live output",
        () => output.open(id, name, open, evGet));
      return open;
    }));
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
    function step(name, state) {
      if (!name) return;
      const line = node("li", "", join(name, stageWords(state)));
      line.setAttribute("data-state", state || "");
      steps.append(line);
    }
    if (manual) {
      // Attempts arrive newest first. Keep retries distinct in the full record.
      const stages = new Map();
      for (const a of attemptsFor(task, historical)) {
        if (!stages.has(a.stage)) stages.set(a.stage, a);
      }
      for (const a of [...stages.values()].reverse()) step(a.stage, a.outcome || a.phase);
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
    const worker = join(task.writer || lane?.provider, task.model || lane?.model, task.effort || lane?.effort);
    const box = node("div", "cr-body");
    fact(box, "Worker", worker);
    fact(box, "Reviewer", task.reviewer);
    for (const l of lanes) {
      fact(box, l.reviewing ? "Review" : "Lane", join(l.name, l.step, l.process, l.note, laneRate(l)));
    }
    fact(box, "Files", task.files);
    fact(box, "Note", task.note);
    fact(box, "Waiting", join(task.wait, task.waiting?.label, task.waiting?.source));
    fact(box, "Review request", task.reviewWait?.description);
    if (task.returns) fact(box, "Returns", String(task.returns));
    if (manual) {
      const attempts = attemptsFor(task, historical);
      group(box, "Attempts", attempts.map(a => join(a.stage, a.phase, a.outcome,
        attemptTime(a),
        time(a.deadline) && "Deadline " + time(a.deadline))));
    }
    if (!historical) {
      const plan = frame.plan;
      fact(box, "Run plan", join(plan?.title, plan?.accepted));
      group(box, "Stages", plan?.stages?.filter(s => !manual || s.state !== "skipped" || s.note).map(s => join(s.name, stageWords(s.state), s.note)));
      group(box, "Board activity", frame.activity?.map(a => join(time(a.at), a.text, a.detail)));
    }
    return box;
  }

  function showEvidence(box, e) {
    // This number belongs only to the retained evidence, never a manual row or action.
    const attempt = Number.isSafeInteger(e.handInAttempt) && e.handInAttempt > 0 ? "attempt " + e.handInAttempt : "";
    if (attempt || e.base || e.result || e.changed?.length || e.diffId || e.claimsRefusal || e.startEffort || e.limits?.length) {
      box.append(node("h4", "", join("Latest retained hand-in", attempt)));
      fact(box, "Start effort", e.startEffort);
      fact(box, "Base", e.base);
      fact(box, "Result", e.result);
      fact(box, "Claims", e.claimsRefusal);
      group(box, "Changed files", e.changed);
      group(box, "Limits", e.limits);
    }
    group(box, "Scope", e.scope);
    fact(box, "Review", join(e.verdict, e.reviewer));
    group(box, "Reasons", e.reasons);
    fact(box, "Sent back", e.returned);
    for (const old of e.earlier || []) {
      fact(box, "Earlier review", join("attempt " + old.attempt, old.verdict, old.reviewer));
      group(box, "Its reasons", old.reasons);
    }
    // Includes commands without outcomes and explicit skipped/not-run lines.
    group(box, "Checks", e.checks);
  }

  function diff(first) {
    const panel = node("div", "cr-diff");
    const note = node("div", "cr-status");
    note.setAttribute("role", "status");
    const pre = node("pre", "");
    pre.tabIndex = 0;
    pre.setAttribute("aria-label", "Reviewed diff");
    pre.hidden = true;
    const pages = [first];
    let index = -1, next, busy = false, turn = 0;
    const back = button("", "Previous page", () => load(index - 1));
    const forward = button("", "Open diff", () => load(index + 1));
    back.hidden = true;
    const pick = node("select", "cr-files");
    pick.setAttribute("aria-label", "Changed file");
    pick.hidden = true;
    // A file can go on over several pages: carried[n] is the name of the file
    // that page n starts in.
    let files = [], names = [], carried = [];
    const rest = node("div", "");
    pick.addEventListener("change", () => show(Number(pick.value)));
    if (looks) {
      panel.append(looks.diffSwitch(evGet, first, id => {
        turn++;
        busy = false;
        pages.length = 0;
        pages.push(id);
        carried = [];
        next = undefined;
        index = -1;
        load(0);
      }, "cr-files"));
    }
    panel.append(note, pick, pre, rest, back, forward);

    // show draws one file of the page, 2000 lines at a time.
    function show(at) {
      pre.textContent = "";
      const lines = files[at].split("\n");
      let hunk = !at && !!carried[index], drawn = 0;
      (function more() {
        for (const end = Math.min(drawn + 2000, lines.length); drawn < end; drawn++) {
          const line = lines[drawn], head = line.startsWith("@@");
          if (head) hunk = true;
          const cls = head || !hunk ? "cr-meta-line" : line.startsWith("+") ? "cr-add" : line.startsWith("-") ? "cr-del" : "";
          pre.append(node("span", cls, line + (drawn + 1 < lines.length ? "\n" : "")));
        }
        rest.textContent = "";
        if (drawn < lines.length) rest.append(button("", "Show more lines", () => { more(); pre.focus(); }));
      })();
      pre.scrollTop = 0;
    }

    async function load(to) {
      if (busy || !element.contains(panel)) return;
      const id = pages[to] || next;
      if (!id) return;
      busy = true;
      panel.setAttribute("aria-busy", "true");
      note.textContent = "Loading diff…";
      const ticket = generation, mine = turn;
      let reply;
      try { reply = await evGet("/api/details/page?id=" + encodeURIComponent(id)); }
      catch (_) { /* Keep transport errors out of the view. */ }
      if (ticket !== generation || mine !== turn || !element.contains(panel)) return;
      busy = false;
      panel.setAttribute("aria-busy", "false");
      if (!reply?.ok || typeof reply.d?.text !== "string") {
        if (reply?.code === 409) {
          note.textContent = "Diff changed. Reopen the sheet.";
          pre.textContent = "";
          files = [];
          pick.textContent = rest.textContent = "";
          pick.hidden = pre.hidden = back.hidden = forward.hidden = true;
          if (panel.contains(document.activeElement)) rows.get(selected)?.toggle.focus();
        } else {
          note.textContent = "Diff page unavailable.";
        }
        return;
      }
      const focused = panel.contains(document.activeElement);
      index = to;
      pages[index] = id;
      pages.length = index + 1;
      next = reply.d.next;
      files = reply.d.text.split(/(?<=\n)(?=diff --git )/);
      if (files[0].startsWith("diff --git ")) carried[index] = "";
      names = files.map((file, i) => /^diff --git .* b\/(.+)/.exec(file)?.[1] || (!i && carried[index]) || "File " + (i + 1));
      carried[index + 1] = names[names.length - 1];
      note.textContent = join("Page " + (index + 1), carried[index] && carried[index] + ", continued", reply.d.note);
      pick.textContent = "";
      files.forEach((file, i) => {
        const option = node("option", "", names[i]);
        option.value = String(i);
        pick.append(option);
      });
      pick.value = "0";
      pick.hidden = files.length < 2;
      show(0);
      pre.hidden = false;
      back.hidden = !index;
      forward.textContent = "Next page";
      forward.hidden = !next;
      if (focused) pre.focus();
    }
    return panel;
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
    const mark = node("i", "cr-mark");
    mark.setAttribute("aria-hidden", "true");
    toggle.append(title, state, meta, live, mark);
    const detail = node("div", "cr-detail");
    const body = node("div", "");
    const result = node("div", "cr-result");
    const output = node("div", "cr-output");
    const brief = node("div", "cr-brief");
    const changes = node("div", "cr-changes");
    const more = node("details", "cr-more");
    more.append(node("summary", "", "Details and evidence"), body, result);
    detail.append(brief, output, changes, more, button("cr-back", "Back", () => toggle.click()));
    item.append(toggle, detail);
    return {item, toggle, mark, title, state, meta, live, output, detail, body, result, brief, changes, more};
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
      if (prefix) row.meta.append(node("span", "", prefix));
      if (!cls) continue;
      const value = (seconds >= 60 ? Math.floor(seconds / 60) + "m " : "") + seconds % 60 + "s";
      const span = node("span", cls, value + (cls === "sig" ? " ago" : ""));
      row.meta.append(span);
      span.setAttribute("data-lane", String(index));
    }
  }

  const tones = ["failed", "blocked", "building", "working", "paused", "returned",
    "waiting", "running", "merged", "done", "completed", "reviewing"];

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
        row.item.remove();
        rows.delete(id);
      }
    }
    let previous = null;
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
      if (!expanded) row.more.open = false;
      if (expanded) {
        const key = JSON.stringify([task, historical ? null : [frame.plan, frame.activity,
          frame.lanes?.items?.map(l => [l.task, l.name, l.reviewing, l.provider, l.model, l.effort,
            l.step, l.process, l.note, laneRate(l)])]]);
        if (key !== row.key) {
          row.key = key;
          const note = join(task.wait || task.note, task.waiting?.label, task.reviewWait?.description);
          row.brief.replaceChildren(node("div", "cr-last", note), progress(task, historical));
          row.body.replaceChildren(describe(task, historical));
        }
      }
      // A folded task must drop even a pending page, including when
      // reopened before the old request resolves.
      const result = expanded ? e : undefined;
      if (row.evidence !== result) {
        row.evidence = result;
        row.changes.replaceChildren();
        if (result?.diffId) row.changes.append(diff(result.diffId));
        row.result.replaceChildren();
        if (result) showEvidence(row.result, result);
      }
      workerMeta(row, join(id, task.writer, task.model, task.effort), historical ? null : frame.lanes?.items, id);
      const lanes = historical ? [] : lanesOf(id);
      const lane = lanes.find(l => !l.reviewing) || lanes[0];
      if (lane?.model) {
        const step = lane.process === "exited" ? "idle" : lane.waiting || lane.stale ? "waiting" : "working";
        globalThis.consoleLiving?.worker(row.mark, {provider: lane.provider, model: lane.model, level: lane.effort, activity: step});
      }
      row.mark.hidden = !lane?.model;
      liveLines(row, lanes, state !== "building" && e && looks?.figures(e));
      outputButtons(row, id, lanes);
    }
    slide(from);
    status.textContent = message || (selected && !tasks.has(selected) ? "This task is unavailable." :
      !tasks.size ? (manual ? "No runs." : "No tasks.") : "");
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
    evidence = [];
    message = "";
    if (!evGet || !run) return render();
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
    } else {
      message = reply?.code === 409 || reply?.ok ? "Run changed. Reopen the sheet." : "Details unavailable.";
    }
    render();
    if (selected && document.activeElement === dismiss && keyboardFocus) {
      rows.get(selected)?.toggle.scrollIntoView({block: "nearest"});
    }
  }

  function select(id, focus) {
    const previous = selected;
    selected = id;
    render();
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
    findOutput();
    refresh();
    if (id === undefined) {
      select(frame.tasks?.[0]?.id || "", false);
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
