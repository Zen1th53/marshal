// First-use card adapter. It decides from the Board's own frame when the card
// about this machine's engines is on screen, and hands the server's readiness
// rows to the card unchanged. It never probes, installs or polls: each frame
// is the only source.
//
//   const first = mountConsoleFirstAdapter(slot, host);
//   const shown = first.update(frame, {active, downAt});   on every frame,
//       route change and connection change; shown is true while the card is
//       on screen, so the shell can hide its own lead line and backdrop
//   first.dispose();                                       on teardown
//
// host.leaveFocus()   optional: called when the card goes away while it held
//                     the keyboard focus, so the shell can move the focus on
// host.recheck()      optional: asks the host to look for the programs again
//                     and resolves once it has. Without it there is no
//                     "Check again" button; reading a frame is not a check.
// host.signIn()       optional: opens the place where an engine is signed in
import "./console-first.js";

// The same empty screen the Console shows its backdrop on: the project has no
// run, result, question or chat yet. The notice that a program is missing says
// what the card says, so on its own it does not hide the card.
function firstScreen(f) {
  const now = f.nowLine || {}, top = f.top || {};
  const attention = f.console?.attention;
  if (attention && !(attention.kind === "inbox" && f.inbox?.setup && top.inbox === 1)) return false;
  return f.screen === "ready" && !top.run && (!top.inbox || (top.inbox === 1 && f.inbox?.setup)) && !f.decision && !f.paused &&
    !f.lastRun && !now.chatPrompt && !now.chatStartup && !now.chatQueued && !f.marshalSays?.text;
}

// A program is missing, or no engine can work because each one is signed out.
// An engine in an unknown state may still work.
function asks(rows) {
  if (rows.some(e => e?.state === "missing")) return true;
  const engines = rows.filter(e => e && !e.required);
  return engines.length > 0 && engines.every(e => e.state === "not signed in");
}

// Remember only this page's choice for the same project and readiness.
// A setup inbox entry means no installed engine can run Marshal.
let dismissed;
function optionalSetup(frame, engines) {
  if (frame.top?.inbox || frame.inbox?.setup || frame.console?.attention || frame.approvals?.length ||
      engines.some(e => !e?.label || (e.required && e.state !== "ready")) ||
      !engines.some(e => ["ready", "unknown"].includes(e.state) && !e.required && ["Claude", "Codex", "Antigravity"].includes(e.label))) return "";
  return JSON.stringify([frame.settingsActions?.projectId, frame.top?.project,
    engines.map(e => [e.label, e.state, !!e.required])]);
}

export function mountConsoleFirstAdapter(slot, host = {}) {
  const render = window.MarshalConsoleFirst(slot, host.recheck, host.signIn);
  let project, engine, disposed = false;

  function show(data, skip) {
    const focused = slot.contains(slot.ownerDocument.activeElement);
    render(data, skip);
    if (focused && slot.hidden) host.leaveFocus?.();
    return !slot.hidden;
  }

  show(null);
  return {
    update(frame, {active = true, downAt = 0} = {}) {
      if (disposed) return false;
      // Another project starts with a new card, without the old one's
      // copy feedback.
      const identity = frame && JSON.stringify([frame.settingsActions?.projectId, frame.top?.project]);
      if (frame && identity !== project) {
        project = identity;
        engine = frame.marshal?.provider || "";
        show(null);
      }
      // While the Board does not answer, its last rows may be out of date.
      const current = frame && active && !downAt && firstScreen(frame);
      const engines = frame?.firstUse?.engines;
      if (!current || !Array.isArray(engines) || !asks(engines)) return show(null);
      const key = optionalSetup(frame, engines);
      // Choosing an engine answers the card, when the others are optional.
      const chosen = frame.marshal?.provider || "";
      if (key && chosen && chosen !== engine) dismissed = key;
      engine = chosen || engine;
      if (key && dismissed === key) return show(null);
      return show(frame.firstUse, key ? () => {
        dismissed = key;
        show(null);
        host.refresh?.();
      } : null);
    },
    dispose() {
      if (disposed) return;
      disposed = true;
      show(null);
    }
  };
}
