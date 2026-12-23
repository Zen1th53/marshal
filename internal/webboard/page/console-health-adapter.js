// Binds the Console Limits and Host panes to the Board page's own frame,
// clock and actions. The shell mounts one adapter per Advanced view and feeds
// it from the calls it already makes:
//
//   const pane = mountConsoleHealth(slot, "limits" | "host", {
//     act(capability, button),  // carries an action out with this one press
//     answered(),               // the view shows the last answer itself
//     postBoardStatus           // the page's explicit limits read
//   });
//   pane.update(frame);  // on every render: a new frame, a vitals event, the clock
//   pane.tick(now);      // from the page's clock while the Board is not answering
//   pane.dispose();      // on leaving the view
//
// The adapter adds no transport or listener. Its one timer moves the countdowns
// on the screen, second by second, on the page's own clock. A provider is asked
// for its limits only when the owner presses Refresh limits: opening the pane, a
// frame, the clock and a passed reset ask for nothing.
import { renderHealth } from "./console-health.js";

export function mountConsoleHealth(slot, view, controller = {}) {
  const doc = slot.ownerDocument;
  // Leaving the view gives focus back to whatever opened it.
  const opener = doc.activeElement;
  const { act, answered, postBoardStatus } = controller;
  let pane, source, system, disposed = false, ahead = 0;

  const refreshLimits = postBoardStatus && (async (button, status) => {
    status.textContent = "Asking…";
    let text;
    try {
      const reply = await postBoardStatus({action: "refresh-limits"});
      const result = await reply.json();
      text = result.text || (reply.ok ? "Limits refresh requested." : "The refresh was refused.");
    } catch {
      text = "Marshal is not answering. Try again in a moment.";
    }
    if (!disposed) status.textContent = text;
  });

  const seconds = setInterval(() => {
    if (pane && !doc.hidden) pane.tick(Date.now() + ahead);
  }, 1000);
  seconds?.unref?.();

  function update(frame, now = Date.now()) {
    if (disposed || !frame) return;
    ahead = now - Date.now();
    if (!pane) {
      pane = renderHealth(slot, {view, frame, now, act, answered, refreshLimits});
    } else if (frame !== source) {
      pane.update(frame, now);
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
    clearInterval(seconds);
    if (pane) pane.destroy();
    pane = source = system = undefined;
    if (focused && opener && opener !== doc.body && opener.isConnected !== false && typeof opener.focus === "function") {
      opener.focus({ preventScroll: true });
    }
  }

  return { update, tick, dispose };
}
