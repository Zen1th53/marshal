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
// whose evidence is shown comes from the frame's own action bindings, and the
// server confirms it: GET /api/details?run= refuses a run that is no longer
// the Board's run. Details are read again only when the run, the project or
// a task's state or binding changes, never on a schedule.
import { createConsoleTasks } from "./console-tasks.js";

// The composer ops are bound to the current run (see app.js composerOps).
// Stop and Continue are bound to the terminal session, not to a run.
const composerOps = new Set(["run/chat.send", "run/plan.comment", "run/architecture.comment", "run/goal.intake", "run/goal.amend.propose"]);

function capabilities(frame) {
  return (frame && frame.settingsActions && frame.settingsActions.capabilities) || [];
}

// trustedRunId names the run the frame's actions are bound to, or "" when the
// frame does not say. Task and lane actions name it first; Manual steps and
// the composer when no task action is offered. A historical Manual task is
// qualified "run/task" and never names the current run. A title is never used.
export function trustedRunId(frame) {
  const caps = capabilities(frame).filter(c => c && c.target && c.runId);
  const tiers = [
    c => c.target.kind === "task" && !String(c.target.id).includes("/") ||
      c.target.kind === "lane" && c.taskId && !String(c.taskId).includes("/"),
    c => c.target.kind === "run" && String(c.op).startsWith("manual/") && c.target.id === c.runId,
    c => c.target.kind === "run" && composerOps.has(c.op) && c.target.id === c.runId
  ];
  for (const fits of tiers) {
    const ids = new Set(caps.filter(fits).map(c => c.runId));
    if (ids.size === 1) return [...ids][0];
  }
  return "";
}

// detailsKey changes whenever the retained evidence may have changed: a new
// run, project, task state, return count, review wait or action binding
// (attempt and record revision).
function detailsKey(frame, runId) {
  const tasks = (frame.tasks || []).map(t => [t.id, t.state, t.returns, t.note, t.reviewer, t.reviewQueued,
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
  const bare = capabilities(frame).map(({ token, ...c }) => c);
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
  const pane = createConsoleTasks(root, view, {
    renderWorkControls: live(work),
    renderReviewWaitActions: live(controller.renderReviewWaitActions),
    renderManualTask: live(controller.renderManualTask),
    renderDiff: live(controller.renderDiff)
  });
  // key: what the last read was for; reply: its answer once settled;
  // pending: the read in flight; retried: a failed read was retried once.
  let key = null, reply, pending = null, retried = false;

  function read(runId) {
    const get = controller.evGet;
    const request = Promise.resolve()
      .then(() => disposed ? null : get("/api/details?run=" + encodeURIComponent(runId)))
      .then(x => x && x.ok ? x.d : null, () => null)
      .then(d => {
        if (pending === request) {
          pending = null;
          reply = d;
        }
        return d;
      });
    pending = request;
    return request;
  }

  function update(frame) {
    if (disposed || !frame || !frame.top) return;
    frame = withoutTokens(frame);
    const runId = typeof controller.evGet === "function" ? trustedRunId(frame) : "";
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
      retried = false;
      reply = undefined;
      read(runId);
    } else if (!pending && reply === null && !retried) {
      // One fresh read after a failure, for instance after a reconnect.
      retried = true;
      read(runId);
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
