// The Runs (Manual) or Tasks (Auto) sheet of the Console, bound to the Board
// page's own frame and details reader. The page shell mounts it once in the
// positioned Console shell, calls update with every accepted frame and every
// connectivity change, and dispose when the Console closes.
//
// Everything here is a read: task work controls stay where they are. The
// sheet reads details with the page's own bearer request, and only while it
// is open.

// These name the Board's own session in runId, not a goal run.
const sessionOps = new Set(["run/stop", "run/resume"]);

// runFromFrame is the full ID of the current run, or "" when no control the
// Board offers names it. top.run is a label and never used as an ID.
export function runFromFrame(frame) {
  const caps = (frame && frame.settingsActions || {}).capabilities || [];
  const cap = caps.find(c => c.runId && c.target && ["run", "task", "lane"].includes(c.target.kind) &&
    !sessionOps.has(c.op));
  return cap ? cap.runId : "";
}

// hashForTask and taskFromHash are the #work/<task> address. An earlier run's
// task is "<run>/<task>", so the whole rest is one encoded part. A hash that
// is not a Work address, or cannot be decoded, is null; "#work" is "".
export function hashForTask(id) {
  return id ? "#work/" + encodeURIComponent(id) : "#work";
}
export function taskFromHash(hash) {
  const m = /^#work(?:\/(.*))?$/.exec(hash || "");
  if (!m) return null;
  try { return decodeURIComponent(m[1] || ""); } catch { return null; }
}

// board holds the page's parts:
//   createConsoleRuns  the sheet component (a classic script's function)
//   evGet(path)        the page's authenticated read
//   showTask(hash, id) optional: the owner opened a task or went back ("")
//   closed()           optional: the sheet closed
//   setAdvanced(on)    optional: the page's saved Advanced switch
export function mountConsoleRunsAdapter(host, board) {
  let live = true, frame = null, project, run = "", opening = 0, waiting = null, moving = false;
  const sheet = board.createConsoleRuns({
    evGet: path => board.evGet(path),
    onTask: id => { if (live && board.showTask) board.showTask(hashForTask(id), id); },
    onClose: () => { if (live && !moving && board.closed) board.closed(); },
    setAdvanced: board.setAdvanced && (on => { if (live) board.setAdvanced(on); })
  });
  host.append(sheet.element);

  // In Manual the workers stand in the conversation too, above the card that
  // may wait there.
  const lanes = {view: null, place: null, asked: false};
  function drawLanes() {
    const shown = live && frame?.top?.workMode?.toLowerCase() === "manual";
    if (!shown || !frame.lanes?.items?.length) return lanes.view?.update(shown ? frame : {});
    if (lanes.view) return lanes.view.update(frame);
    const card = !lanes.asked && host.ownerDocument?.getElementById?.("console-attention");
    if (!card) return;
    lanes.asked = true;
    import("/console-worker.js").then(module => {
      if (!live) return;
      lanes.place = host.ownerDocument.createElement("section");
      lanes.place.id = "console-lanes";
      lanes.place.setAttribute("aria-label", "Workers");
      card.before(lanes.place);
      lanes.view = module.createLanes(lanes.place, {evGet: path => board.evGet(path)});
      drawLanes();
    }).catch(() => { lanes.asked = false; });
  }

  // cancel drops an open that still waits for the run's ID.
  function cancel() { opening++; waiting = null; }

  function draw() {
    const settings = frame.settingsActions;
    // The component falls back to the first run control it finds. Leave out
    // the session's own, so an unknown run reads nothing.
    const shown = !settings ? frame : {...frame, settingsActions: {...settings,
      capabilities: (settings.capabilities || []).filter(c => !sessionOps.has(c.op))}};
    const preference = ((settings || {}).console || {}).preference || {};
    sheet.update(shown, {runId: run || undefined, advanced: preference.advanced});
  }

  return {
    // update shows frame. While the stream is lost (downAt) the sheet keeps
    // what it last showed; a missing frame closes it.
    update(next, {downAt = 0} = {}) {
      if (!live) return;
      if (downAt) {
        lanes.view?.lost();
        return sheet.lost?.();
      }
      if (!next) {
        cancel();
        sheet.sent();
        frame = null;
        drawLanes();
        return;
      }
      const owner = JSON.stringify([(next.settingsActions || {}).projectId, next.top.project]);
      if (frame && owner !== project) {
        cancel();
        sheet.sent();
        run = "";
      }
      project = owner;
      frame = next;
      // A finished run keeps its ID after its controls are gone.
      run = runFromFrame(next) || run;
      draw();
      drawLanes();
    },
    // open shows the sheet under trigger. task undefined opens the first row,
    // "" the folded list, an ID that task. keyboard false is a pointer press.
    // It resolves to whether the sheet opened.
    async open(trigger, {task, keyboard = true} = {}) {
      if (!live || !frame) return false;
      cancel();
      const ticket = opening;
      if (!runFromFrame(frame)) {
        // No control names the run (it ended, or the Board is read only):
        // the details say which run they are about.
        let reply;
        waiting = trigger;
        try { reply = await board.evGet("/api/details"); } catch { /* the sheet opens without details */ }
        if (!live || !frame || ticket !== opening) return false;
        waiting = null;
        run = runFromFrame(frame) || (reply && reply.ok && reply.d ? reply.d.scope : run);
        // Another run closes a sheet that is open; it opens again just below.
        moving = true;
        try { draw(); } finally { moving = false; }
      }
      sheet.open(trigger, task, keyboard);
      return true;
    },
    // The shell forwards an outside press, an accepted send and an Escape
    // nobody else used; escape says whether the sheet took it.
    outside(target) {
      if (!live) return;
      if (!(waiting && waiting.contains(target))) cancel();
      sheet.outside(target);
    },
    sent() { if (live) { cancel(); sheet.sent(); } },
    escape() { if (!live) return false; cancel(); return sheet.escape(); },
    close() { if (live) { cancel(); sheet.close(); } },
    // dispose removes the sheet, its timer and every later callback. It
    // returns true when focus was inside, so the shell can move focus back.
    dispose() {
      if (!live) return false;
      live = false;
      cancel();
      const focused = sheet.element.contains(sheet.element.ownerDocument.activeElement);
      sheet.dispose();
      lanes.view?.destroy();
      lanes.place?.remove();
      return focused;
    }
  };
}
