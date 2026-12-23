// Binds the Console Tasks and Reviews pane to the Board page's own frame,
// details read and action renderers. The shell mounts one adapter per
// Advanced view and feeds it every frame it already receives:
//
//   const pane = mountConsoleTasks(slot, "tasks" | "reviews", {
//     evGet,                    // the page's authenticated GET (resolves {ok, code, d})
//     renderWorkControls,       // existing task and lane actions with previews and receipts
//     renderReviewWaitActions,  // existing review-provider switch and own-checks merge
//     renderDiff,               // optional: (diffId, box) retained diff pager
//     renderManualTask          // optional: (scopedFrame, task, box)
//   });
//   pane.update(frame);         // on every frame, including after a reconnect
//   pane.dispose();             // on leaving the view
//
// The adapter adds no transport, listener, timer or rule of its own. The run
// whose evidence is shown comes from the displayed run or action bindings. The
// server confirms it: GET /api/details?run= refuses a run that is no longer
// the Board's run. Details are read again only when the run, the project or
// a task's state or binding changes, or with a later frame after a failure.
import { createConsoleTasks } from "./console-tasks.js";

// The composer ops are bound to the current run (see app.js composerOps).
// Stop and Continue are bound to the terminal session, not to a run.
const composerOps = new Set(["run/chat.send", "run/plan.comment", "run/architecture.comment", "run/goal.intake", "run/goal.amend.propose"]);

function capabilities(frame) {
  return (frame && frame.settingsActions && frame.settingsActions.capabilities) || [];
}

// Historical Manual tasks are qualified "run/task". Never infer a run
// from them, a session control or a display label.
function runBinding(c) {
  if (!c?.target || !c.runId || !c.op) return false;
  if (c.target.kind === "task") return c.target.id && !c.target.id.includes("/");
  if (c.target.kind === "lane") return c.taskId && !c.taskId.includes("/");
  return c.target.kind === "run" && c.target.id === c.runId &&
    (c.op.startsWith("manual/") || composerOps.has(c.op));
}

// All available sources must agree, including across action families.
// currentRunId can identify evidence even on a closed or read-only Board.
export function trustedRunId(frame) {
  const ids = new Set(capabilities(frame).filter(runBinding).map(c => c.runId));
  if (frame?.currentRunId) ids.add(frame.currentRunId);
  const [id] = ids;
  return ids.size === 1 && typeof id === "string" && id.trim() === id ? id : "";
}

// detailsKey changes whenever the retained evidence may have changed: a new
// run, project, task state, return count, review wait or action binding
// (attempt and record revision).
function detailsKey(frame, runId) {
  const tasks = (frame.tasks || []).map(t => [t.id, t.title, t.state, t.returns, t.note, t.reviewer, t.reviewQueued,
    t.reviewWait && [t.reviewWait.runId, t.reviewWait.description, t.reviewWait.historical],
    (t.manualAttempts || []).map(a => [a.runId, a.taskId, a.stage, a.phase, a.outcome])]);
  const bindings = capabilities(frame).filter(c => c && c.runId)
    .map(c => [c.op, c.target && c.target.kind, c.target && c.target.id, c.taskId, c.runId, c.attemptId, c.revision]);
  return JSON.stringify([runId, frame.top && frame.top.project, frame.settingsActions && frame.settingsActions.projectId, tasks, bindings]);
}

// The server renews an action's one-use token as soon as a confirmation opens.
// The page looks the token up when it sends, so the pane does without it: a
// renewed token alone must not redraw the actions under an open confirmation.
function withoutTokens(frame) {
  if (!frame.settingsActions) return frame;
  // Evidence identity alone never enables controls, even a project-wide
  // provider switch. Require a live run binding and the page's own tokens.
  const offered = capabilities(frame).filter(c => c?.token);
  const bare = frame.act && offered.some(runBinding) ? offered
    .filter(c => runBinding(c) || c.target?.id === "review-provider")
    .map(({ token, ...c }) => c) : [];
  return {...frame, settingsActions: {...frame.settingsActions, capabilities: bare}};
}

// A new run revision redraws the same actions. While they still address the
// same attempt, keepDrafts carries typed text into the redrawn fields; a new
// attempt starts empty.
function keepDrafts(render) {
  const drawn = new Map();
  const draw = (frame, id, box) => {
    const binding = JSON.stringify(capabilities(frame).map(c => [c.op, c.target.id, c.runId, c.attemptId]));
    const before = drawn.get(id);
    render(frame, id, box);
    const fields = fieldsIn(box);
    if (before && before.binding === binding) {
      fields.forEach((field, i) => { if (before.fields[i]) field.value = before.fields[i].value; });
    }
    drawn.set(id, {binding, fields, kept: before && before.binding === binding ? before.fields : []});
  };
  // successor is the field that took over from a redrawn one.
  draw.successor = field => {
    for (const {fields, kept} of drawn.values()) {
      const i = kept.indexOf(field);
      if (i >= 0) return fields[i];
    }
  };
  draw.clear = () => drawn.clear();
  return draw;
}

function fieldsIn(box) {
  return [...box.children].flatMap(c => /^input$/i.test(c.tagName) ? [c] : fieldsIn(c));
}

export function mountConsoleTasks(root, view, controller = {}) {
  const doc = root.ownerDocument;
  // Leaving the view gives focus back to whatever opened it.
  const opener = doc.activeElement;
  let disposed = false;
  const live = fn => typeof fn === "function" ? (...args) => disposed ? undefined : fn(...args) : undefined;
  const work = typeof controller.renderWorkControls === "function" ? keepDrafts(controller.renderWorkControls) : undefined;
  // The figures of a task and the switch of its diff are a module of their own.
  // Without it a task has neither.
  let looks = null, last = null;
  import("/console-diff.js").then(module => {
    looks = module;
    if (last) update(last);
  }).catch(() => {});
  function renderDiff(id, box) {
    if (!looks || typeof controller.evGet !== "function") return controller.renderDiff(id, box);
    const shown = doc.createElement("div");
    box.appendChild(looks.diffSwitch(controller.evGet, id, chosen => {
      shown.replaceChildren();
      controller.renderDiff(chosen, shown);
      shown.querySelector("button")?.click();
    }));
    box.appendChild(shown);
    return controller.renderDiff(id, shown);
  }
  const pane = createConsoleTasks(root, view, {
    figures: e => looks?.figures(e),
    renderWorkControls: live(work),
    renderReviewWaitActions: live(controller.renderReviewWaitActions),
    renderManualTask: live(controller.renderManualTask),
    renderDiff: typeof controller.renderDiff === "function" ? live(renderDiff) : undefined
  });
  // key: what the last read was for; reply: its answer once settled;
  // pending: the read in flight; failures and failedAt: how often in a row a
  // read for this key failed, and when it last did.
  let key = null, reply, pending = null, failures = 0, failedAt = 0;

  function read(runId, tasks) {
    const get = controller.evGet;
    const request = Promise.resolve()
      .then(() => disposed || pending !== request ? null : get("/api/details?run=" + encodeURIComponent(runId)))
      .then(x => {
        const d = x?.ok && x.d;
        if (d?.run !== runId || d.scope !== runId || !Array.isArray(d.tasks)) return null;
        // A details snapshot may include history or be ahead of the frame.
        // Only pair unique task IDs still present in this projection.
        const shown = new Set(tasks.map(t => t.id));
        const rows = d.tasks.filter(e => e?.task && shown.has(e.task));
        if (shown.size !== tasks.length || new Set(rows.map(e => e.task)).size !== rows.length) return null;
        return {run: d.run, scope: d.scope, tasks: rows};
      }, () => null)
      .then(d => {
        if (pending === request) {
          pending = null;
          reply = d;
          if (!d) {
            failures++;
            failedAt = Date.now();
          }
        }
        return d;
      });
    pending = request;
    return request;
  }

  function update(frame) {
    if (disposed || !frame || !frame.top) return;
    last = frame;
    const runId = typeof controller.evGet === "function" ? trustedRunId(frame) : "";
    frame = withoutTokens(frame);
    if (!runId) {
      key = null;
      reply = undefined;
      pending = null;
      pane.update(frame, "", undefined);
      return;
    }
    const next = detailsKey(frame, runId);
    if (next !== key) {
      key = next;
      failures = 0;
      reply = undefined;
      read(runId, frame.tasks || []);
    } else if (!pending && reply === null &&
        Date.now() - failedAt >= (failures < 2 ? 0 : Math.min(60000, 5000 * 2 ** (failures - 2)))) {
      // One fresh read with the next frame, for instance after a reconnect.
      // Later ones wait: 5 seconds, then twice as long up to a minute.
      read(runId, frame.tasks || []);
    }
    const active = doc.activeElement;
    const { selectionStart, selectionEnd } = active || {};
    const done = pane.update(frame, runId, pending || reply);
    // The owner keeps typing where they were when their field was redrawn.
    const field = active !== doc.activeElement && work && work.successor(active);
    if (field) {
      field.focus({ preventScroll: true });
      if (typeof selectionStart === "number") field.setSelectionRange(selectionStart, selectionEnd);
    }
    return done;
  }

  function dispose() {
    if (disposed) return;
    const focused = root.contains(doc.activeElement);
    disposed = true;
    key = null;
    reply = undefined;
    pending = null;
    if (work) work.clear();
    pane.destroy();
    if (focused && opener && opener !== doc.body && opener.isConnected !== false && typeof opener.focus === "function") {
      opener.focus({ preventScroll: true });
    }
  }

  return { update, dispose };
}
