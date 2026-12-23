// The Auto goal view of the Console, bound to the Board page's own
// controller. The page shell mounts it once in an empty host that has a
// stable id (a confirmation preview anchors there when its button is
// redrawn), calls update with every accepted frame and every connectivity
// or pending change, and dispose when the Console closes.
//
// Every action goes through the page's existing paths: run and task
// controls and the mode choice open the same confirmation preview and
// receipt as the rest of the Board; card choices and notes use the card's
// one-use tokens. Nothing here decides what is allowed: the component shows
// only what the frame offers and the server checks every request.
import {mountConsoleAuto} from "./console-auto.js";

// The same typed-command rule as the page composer: these go to the
// Marshal as a message even when a chat command is offered.
const typedCommand = /^\/(goal|msg|say|handoff|marshal\s+(retry|build|stop\s+#?\d+))(\s|$)/i;

// autoNoteRoute says how a note is sent for frame: as a confirmed chat
// command when the Board offers one, otherwise as a message on the card.
export function autoNoteRoute(text, frame) {
  const words = String(text || "").trim();
  if (!words) return {kind: "empty"};
  const max = frame && frame.act ? frame.act.sayMax : 2000;
  if (words.length > max) return {kind: "too-long", max};
  const cap = ((frame && frame.settingsActions || {}).capabilities || [])
    .find(c => c.target && c.target.kind === "run" && c.op === "run/chat.send" && c.token);
  if (cap && !typedCommand.test(words)) return {kind: "command", cap, text: words};
  return {kind: "say", text: words};
}

// board holds the page controller's functions, unchanged:
//   previewSetting(body, trigger, clearDraft), newWorkRequest(cap, payload),
//   newSettingRequest(cap, value), decide(choice, extra, label, shown),
//   runPausedCard(frame, label), act(body, label), feedback(kind, text),
//   navigate(hash), draft(key, text), and optionally reviewHanded() (an architecture review
//   handed to this page by a link).
export function mountConsoleAutoAdapter(host, board) {
  let live = true, latest = null;
  const bound = run => (...args) => live ? run(...args) : undefined;
  const doc = host.ownerDocument;
  const dock = host === doc.getElementById("console-auto") ? doc.getElementById("console-auto-dock") : null;
  const view = mountConsoleAuto(host, {
    dock,
    work: bound((cap, payload, button) => board.previewSetting(board.newWorkRequest(cap, payload), button)),
    draft: bound((key, text) => board.draft?.(key, text)),
    mode: bound((cap, value, button) => board.previewSetting(board.newSettingRequest(cap, value), button)),
    decide: bound((choice, extra, label, shown) => {
      // An architecture review this page already holds opens in place,
      // as the Home card does; otherwise the Board hands it over. The view
      // is not redrawn when only the review changes, so ask the last frame.
      const review = latest && latest.review;
      if (choice.id === "architecture.open" &&
          ((review && !review.readOnly) || (board.reviewHanded && board.reviewHanded()))) {
        board.navigate("#console/architecture");
        return undefined;
      }
      const sent = board.decide(choice, extra, label, shown);
      if (choice.id !== "inbox.return") return sent;
      // The Board answers a return by asking for its reason. Home's card
      // holds that question, so the owner goes there to finish it; nothing
      // is reported as accepted here.
      return Promise.resolve(sent).then(ok => {
        if (ok !== true) return ok;
        if (live) board.navigate("#console/chat");
        return undefined;
      });
    }),
    runPausedCard: bound((shown, label) => board.runPausedCard(shown, label)),
    send: bound((text, button, shown) => {
      const route = autoNoteRoute(text, shown);
      if (route.kind === "empty") return undefined;
      if (route.kind === "too-long") {
        board.feedback("bad", "Too long: at most " + route.max + " characters.");
        return false;
      }
      if (route.kind === "command") {
        // The button is redrawn while the confirmation is open; the editor
        // stays, so take it now.
        const box = (dock || host).querySelector("textarea");
        const clearDraft = () => {
          if (live && box && box.value === text) {
            box.value = "";
            box.oninput?.();
          }
        };
        return board.previewSetting(board.newWorkRequest(route.cap, {text: route.text}), button, clearDraft);
      }
      return board.act({action: "say", text: route.text}, "Send");
    })
  });

  return {
    // update shows frame; downAt is when the stream was lost (0 while
    // connected) and pending is true while the page sends an action.
    update(frame, {downAt = 0, pending = false} = {}) {
      if (!live) return;
      latest = frame || null;
      view.update(latest, {stale: !!downAt, pending: !!pending});
    },
    // dispose removes the view and drops every later callback. It returns
    // true when focus was inside, so the shell can move focus back.
    dispose() {
      if (!live) return false;
      const focused = !!doc.activeElement && (host.contains(doc.activeElement) || !!dock?.contains(doc.activeElement));
      live = false;
      view.destroy();
      return focused;
    }
  };
}
