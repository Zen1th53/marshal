// Binds the Console Limits and Host panes to the Board page's own frame,
// clock and actions. The shell mounts one adapter per Advanced view and feeds
// it from the calls it already makes:
//
//   const pane = mountConsoleHealth(slot, "limits" | "host", {
//     previewSetting, newWorkRequest, teamPayload, // existing team actions
//     postBoardStatus                              // existing explicit limits read
//   });
//   pane.update(frame);  // on every render: a new frame, a vitals event, the clock
//   pane.tick(now);      // from the page's clock while the Board is not answering
//   pane.dispose();      // on leaving the view
//
// The adapter adds no transport, listener or timer of its own. A provider is
// asked for its limits only when the owner presses Refresh limits: opening
// the pane, a frame, the clock and a passed reset ask for nothing. A passed
// reset waits for a new reading and never counts as room.
import { renderHealth } from "./console-health.js";

// The Board labels a second account by its folder in the home directory
// ("~/.codex-2"). The pane refuses anything that looks like a path, so it
// gets the folder name alone; every other label is left for it to judge.
function accountLabel(label) {
  const folder = /^~\/(\.?[\w…-]+)$/u.exec(label || "");
  return folder ? folder[1] : label;
}

function paneFrame(frame) {
  return {...frame, limits: (frame.limits || []).map(q => ({...q, label: accountLabel(q.label)}))};
}

export function mountConsoleHealth(slot, view, controller = {}) {
  const doc = slot.ownerDocument;
  // Leaving the view gives focus back to whatever opened it.
  const opener = doc.activeElement;
  const { previewSetting, newWorkRequest, teamPayload, postBoardStatus } = controller;
  let pane, source, system, disposed = false;

  // The page's own preview, confirmation and receipt, placed at this button.
  const previewTeam = previewSetting && newWorkRequest && teamPayload &&
    ((capability, button) => previewSetting(newWorkRequest(capability, teamPayload(capability)), button));

  const refreshLimits = postBoardStatus && (async (button, status) => {
    status.textContent = "Asking…";
    let text;
    try {
      const reply = await postBoardStatus({action: "refresh-limits"});
      const result = await reply.json();
      text = result.text || (reply.ok ? "Limits refresh requested." : "The refresh was refused.");
    } catch {
      text = "The Board is not answering.";
    }
    if (!disposed) status.textContent = text;
  });

  function update(frame, now = Date.now()) {
    if (disposed || !frame) return;
    if (!pane) {
      pane = renderHealth(slot, {view, frame: paneFrame(frame), now, previewTeam, refreshLimits});
    } else if (frame !== source) {
      pane.update(paneFrame(frame), now);
    } else if (frame.system !== system) {
      // A vitals event replaces the gauges of the frame on screen and draws
      // it at once, so now is when the reading arrived.
      pane.vitals(frame.system, now);
    } else {
      pane.tick(now);
    }
    source = frame;
    system = frame.system;
  }

  function tick(now = Date.now()) {
    if (!disposed && pane) pane.tick(now);
  }

  function dispose() {
    if (disposed) return;
    const focused = slot.contains(doc.activeElement);
    disposed = true;
    if (pane) pane.destroy();
    pane = source = system = undefined;
    if (focused && opener && opener !== doc.body && opener.isConnected !== false && typeof opener.focus === "function") {
      opener.focus({ preventScroll: true });
    }
  }

  return { update, tick, dispose };
}
