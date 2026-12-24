// Binds the Limits page and the page of this computer to the frame, the clock
// and the presses of the page:
//
//   const pane = mountConsoleHealth(slot, "limits" | "host", {
//     press(button, place, action, fields),  // one press, as in every section
//     get(path),                             // reads a place on its own
//     show(section, detail)                  // opens another section
//   });
//   pane.update(frame);  // on every render: a new frame, or the clock
//   pane.tick(now);      // from the page's clock while Marshal is not answering
//   pane.dispose();      // on leaving the view
//
// One timer moves the countdowns, second by second, on the page's own clock. The
// engines are asked for their limits by a press here, when the page is opened with
// a reading that is over a minute old, and while it stays open when the reading is
// over five minutes old or a limit has been reset since. This computer is
// measured every five seconds while its page is open.
import { renderHealth } from "./console-health.js";

const often = 5;

export function mountConsoleHealth(slot, view, controller = {}) {
  const doc = slot.ownerDocument;
  // Leaving the view gives focus back to whatever opened it.
  const opener = doc.activeElement;
  let pane, source, disposed = false, ahead = 0, lookedAt = 0, asking = false, ticks = 0;

  function measure() {
    if (asking || !controller.get || !source?.places?.computer?.ready) return;
    asking = true;
    controller.get("/api/places/computer").then(r => {
      if (!disposed && r.ok && r.d?.at) pane.vitals(r.d, Date.now() + ahead);
    }).catch(() => { /* The page says itself when Marshal is not answering. */ }).finally(() => { asking = false; });
  }

  const seconds = setInterval(() => {
    if (!pane || doc.hidden) return;
    pane.tick(Date.now() + ahead);
    if (view === "host" && ++ticks % often === 0) measure();
  }, 1000);
  seconds?.unref?.();

  // fresh asks anew for an old reading: at once on opening, then at most every three minutes, for a reading may fail.
  function fresh(now, opened) {
    const place = source.places?.limits, all = source.limits || [];
    if (!place?.ready || place.reading || !opened && now - lookedAt < 180000) return;
    const newest = Math.max(0, ...all.map(q => Date.parse(q.readAt) || 0));
    const reset = all.some(q => (q.rows || []).some(r => { const at = Date.parse(r.resetsAt); return at <= now && at > Date.parse(q.readAt); }));
    if (now - newest <= (opened ? 60000 : 300000) && !reset) return;
    lookedAt = now;
    controller.press?.(null, "limits", "refresh");
  }

  function update(frame, now = Date.now()) {
    if (disposed || !frame) return;
    ahead = now - Date.now();
    if (!pane) {
      pane = renderHealth(slot, {view, frame, now, press: controller.press, show: controller.show});
    } else if (frame !== source) {
      pane.update(frame, now);
    } else {
      pane.tick(now);
    }
    const first = !source;
    source = frame;
    if (first && view === "host") measure();
    if (view === "limits") fresh(now, first);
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
    pane = source = undefined;
    if (focused && opener && opener !== doc.body && opener.isConnected !== false && typeof opener.focus === "function") {
      opener.focus({ preventScroll: true });
    }
  }

  return { update, tick, dispose };
}
