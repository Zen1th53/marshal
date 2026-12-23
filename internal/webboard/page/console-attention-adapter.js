// Binds the Console attention card to the Board page's own frame and
// controller. The shell mounts one per thread in a slot that is inside an
// element with a stable id:
//
//   const attention = mountConsoleAttention(slot, {
//     send,            // postBoardStatus: one authenticated POST /api/act, resolves the Response
//     refresh,         // refresh: reads the next frame; the shell passes it to update
//     evGet,           // the authenticated GET (resolves {ok, code, d})
//     cardButtons,     // the paused card's buttons
//     compose,         // optional: puts the owner in the message box, true when it is there
//     newWorkRequest, previewSetting, settingReceipt,  // the command flow
//     message, failure,  // optional: the Board's current progress and failure lines
//     recovery         // optional: the text of the Board's question about an
//                      // action without a receipt ("#command-recovery p"), or ""
//   });
//   attention.update(frame);  // every accepted frame, after checkCommandPreview
//   attention.update(null);   // disconnected
//   attention.dispose();
//
// Card choices spend the shown card's one-use token. Task and plan commands
// keep the controller's preview, confirmation and receipt. Nothing is sent
// twice, and only the next frame replaces the card.
import {createAttention, mountNotify} from "./console-attention.js";

// Keep the shell, Auto and the card on the same projection. Never change
// the Board frame or promote another row to an actionable decision.
export function attentionFrame(f) {
  const c = f?.console, a = c?.attention;
  if (!a || f.inbox?.inspecting) return f;
  if (a.kind === "decision" && c.mode === "auto") {
    const kind = f.decision?.kind;
    const stage = kind === "requirements" ? "reqs" : kind === "architecture" ? "arch" : "";
    const done = name => f.plan?.stages?.some(s => s.name === name && s.state === "done");
    // An outstanding review can still be live while building.
    const advanced = done("build") || done("merge") ||
      (stage === "reqs" && f.plan?.stages?.some(s => s.name === "arch" && (s.state === "current" || s.state === "done")));
    const reviewing = f.nowLine?.architecturePending || f.review && !f.review.readOnly;
    // A card that a paused run waits on is live, whatever stage the run was in.
    if (stage && !f.decision.resume && done(stage) && advanced && !(kind === "architecture" && reviewing)) {
      // A requirements row has its own Open id even when it repeats the
      // selected decision. Keep other rows paired with their original ids.
      const lines = f.inbox?.lines || [];
      const keep = lines.map((_, i) => i).filter(i => stage === "reqs"
        ? lines[i] !== "check the requirements" : !/^Accept the architecture( \(rev \d+\))?$/.test(lines[i]));
      if (keep.length) {
        const inbox = {...f.inbox, lines: keep.map(i => lines[i]), open: keep.map(i => f.inbox.open?.[i])};
        const attention = {kind: "inbox", remaining: inbox.lines.length - 1};
        return {...f, inbox, console: {...c, attention}};
      }
      if (!a.remaining) {
        const building = c.run === "needs-you" && f.tasks?.some(t => t.state === "building");
        return {...f, decision: undefined, console: {...c, run: building ? "working" : c.run, attention: undefined}};
      }
    }
  }
  // A standalone hand-in offers an optional review. Keep the bound
  // evidence and merge action inline without announcing a new question.
  if (c.mode !== "manual" || !["owner", "inbox"].includes(a.kind) ||
      !a.taskId || !a.resultId || a.remaining || f.inbox?.lines?.length > 1 ||
      f.inbox?.open?.some(Boolean) || f.nowLine?.chatPrompt) return f;
  const words = a.kind === "inbox" ? f.inbox?.lines?.[0] : f.nowLine?.fromYou;
  if (!words?.startsWith(a.taskId + " is built") || !words.includes("(a review first is optional)")) return f;
  return {...f, console: {...c, quietResult: true}};
}

export function attentionLead(f) {
  const c = f?.console;
  if (c?.quietResult) return c.attention.taskId + " is built.";
  if (c?.attention?.kind === "decision") {
    if (f.decision?.kind === "limit-low") return "A limit is running low.";
    if (f.decision?.kind === "finished") return "The run is finished.";
  }
  if (c?.attention) return "";
  if (c?.run === "done-checked") return "The run is finished and checked.";
  if (c?.run === "done-unchecked") return "The run is finished.";
  return "";
}

export function mountConsoleAttention(slot, board) {
  const doc = slot.ownerDocument;
  let frame = null, disposed = false;
  let pending = null; // the task or plan command being previewed or run
  let asking = null;  // the confirmation of a pause action
  let sending = false; // a card choice whose reply is open
  let origin = null;  // the button a confirmation returns focus to
  let review = null, selection = null;

  function element(tag, cls, text) {
    const node = doc.createElement(tag);
    node.className = cls;
    if (text) node.textContent = text;
    return node;
  }
  const host = element("div", "console-attention-host");
  const root = element("div", "ca-root");
  // Confirmation panels sit here, outside the card and its keys.
  const anchor = element("span", "ca-anchor");
  anchor.tabIndex = -1;
  // The controller returns focus to the anchor on Cancel.
  anchor.addEventListener("focus", () => returnFocus());
  const status = element("p", "ca-outcome");
  status.setAttribute("role", "status");
  host.append(root, anchor, status);
  host.addEventListener("click", onClick, true);
  slot.append(host);

  mountNotify(doc.getElementById("console-menu"));

  const controller = {
    evGet: board.evGet,
    reveal,
    refresh: board.refresh,
    cardButtons: board.cardButtons,
    decide, pause,
    dismiss: shown => request(shown, "card/dismiss", ""),
    openInbox: (id, shown) => request(shown, "card/open", id),
    openFirst: shown => request(shown, "card/primary", "")
  };
  if (board.newWorkRequest && board.previewSetting && board.settingReceipt) controller.work = work;
  // The card's button names these answers in full, and the hand-in stays on
  // its branch. So the press itself is the confirmation. The controller still
  // previews the action, and withdraws one that has changed. The other
  // commands ask first.
  const oneClick = controller.oneClick = new Set(["manual/merge", "task/return"]);
  const view = createAttention(root, controller);

  // Another Advanced view can cover the conversation and its card.
  function reveal() {
    if (!host.closest("[hidden]")) return;
    const views = doc.getElementById("console-views")?.querySelectorAll("button") || [];
    Array.from(views).find(b => b.textContent === "Chat")?.click();
  }

  function returnFocus() {
    if (origin && root.contains(origin)) origin.focus();
    else root.querySelector(".ca-card")?.focus();
  }
  function say(text) { if (status.textContent !== text) status.textContent = text; }
  // The controller empties its progress line when it reports a failure.
  function latest(fallback) { return board.message?.() || board.failure?.() || fallback; }

  // ---- card choices: one token, one request, the server's own answer.

  function binding(f) {
    return {card: f.act?.card, cardRevision: f.decision?.revision || "", planDigest: f.decision?.plan?.digest || ""};
  }
  function sameCard(a, b) {
    const x = binding(a), y = binding(b);
    return x.card === y.card && x.cardRevision === y.cardRevision && x.planDigest === y.planDigest;
  }
  const changed = {status: "stale", text: "The card changed. Look it over and choose the action again."};

  async function request(shown, choice, value, extra) {
    if (disposed || !frame?.act) return {status: "refused", text: "Not connected to the Board yet."};
    if (!sameCard(shown, frame)) return changed;
    const token = frame.act.tokens["choice:" + choice + "/" + value];
    if (!token) return {status: "refused", text: "That button is not on the Board now."};
    // A reconnect can redraw the card while an earlier reply is open.
    if (sending) return {status: "refused", text: "Wait for the previous action to finish."};
    sending = true;
    say("");
    let response, result;
    try {
      response = await board.send({action: "decide", choice, value, ...binding(shown), ...extra, token});
      result = await response.json().catch(() => null);
      // The token is spent. Read the next one before the card is used again.
      await board.refresh();
    } finally {
      sending = false;
    }
    if (response.status === 409 || result?.status === "stale") {
      // The same card with a newer token can be tried again.
      const same = frame && sameCard(shown, frame);
      return {status: same ? "refused" : "stale", text: result?.text || changed.text};
    }
    if (!response.ok) return {status: "refused", text: result?.text || "The Board answered " + response.status + "."};
    if (!result) throw new Error("unreadable reply");
    // A reply can carry a private link. Pass on only what the card shows.
    return {status: result.status, text: result.text, confirm: result.confirm};
  }

  async function decide(choice, extra, label, shown) {
    // These open an existing page and decide nothing.
    if (shown.decision?.kind === "imported-memories" && choice.value === "allow") {
      const list = doc.getElementById("mem-view");
      if (list) {
        list.value = "candidate";
        list.onchange?.();
      }
      location.hash = "#memory";
      return null;
    }
    if (choice.id === "architecture.open" && shown.review && !shown.review.readOnly) {
      location.hash = "#console/architecture";
      return null;
    }
    if (choice.id === "next.details") {
      location.hash = "#console/tasks";
      return null;
    }
    const result = await request(shown, choice.id, choice.value || "", extra);
    if (choice.id === "architecture.open" && ["done", "started"].includes(result.status)) location.hash = "#console/architecture";
    return result;
  }

  // The paused card's buttons, bound as on the Home page.
  async function pause(button, shown) {
    const stop = shown.paused?.kind === "safety" && button.key === "x";
    const op = stop ? "pause/stop" : {y: "pause/continue", "⏎": "pause/continue", w: "pause/wait",
      d: "pause/details", n: "pause/accept-na", k: "pause/drop-task"}[button.key];
    if (!shown.paused || !op) return {status: "refused", text: "Choose this action on the Home page."};
    const extra = {cardRevision: shown.act.card};
    if (op === "pause/continue" && shown.paused.kind === "final_check") extra.cardRevision = shown.paused.binding;
    if (stop || op === "pause/drop-task") {
      if (!await ask(stop ? "Stop at the safety limit?" : button.label + "?")) return null;
      extra.confirmed = true;
    }
    const result = await request(shown, op, "", extra);
    // These pauses go on with the owner's words, so the message box is next.
    const {kind, amendedPlanReady} = shown.paused;
    if (op !== "pause/continue" || !["done", "started"].includes(result.status) || amendedPlanReady ||
        (kind !== "new_plan" && kind !== "plan_check_fix") || !board.compose?.()) return result;
    return {...result, text: kind === "plan_check_fix" ? "Describe the check correction in the message box and send it." :
      "Write what to change in the message box and send it."};
  }
  function ask(question) {
    origin = doc.activeElement; // Not every browser focuses a clicked button.
    return new Promise(resolve => {
      const panel = element("div", "command-confirm");
      const confirm = element("button", "primary", "Confirm"), cancel = element("button", "", "Cancel");
      confirm.type = cancel.type = "button";
      const done = answer => {
        if (asking !== done) return;
        asking = null;
        const inside = panel.contains(doc.activeElement);
        panel.remove();
        if (inside) returnFocus();
        resolve(answer);
      };
      done.shown = frame;
      confirm.onclick = () => done(true);
      cancel.onclick = () => done(false);
      panel.append(element("p", "", question), confirm, cancel);
      asking = done;
      status.after(panel);
      confirm.focus();
    });
  }

  // ---- task and plan commands: the promise stays open until the receipt.

  function panelAfter(el) {
    const next = el?.nextSibling;
    return next && /(^|\s)command-confirm(\s|$)/.test(next.className || "") ? next : null;
  }
  // Cancel through the controller's own button, so it forgets the preview too.
  function cancelPanel(panel) {
    const cancel = panel && Array.from(panel.querySelectorAll("button")).find(b => b.textContent === "Cancel");
    if (!cancel) return;
    const active = doc.activeElement;
    cancel.click();
    // That moves focus to its trigger. Leave the owner's place elsewhere alone.
    if (active?.isConnected && !panel.contains(active)) active.focus();
  }
  // The controller marks a confirmed request in this tab's storage until its
  // receipt is final (app.js settingSubmitted).
  function unresolved() {
    try { return sessionStorage.getItem("marshal-board-setting-request-submitted"); } catch { return null; }
  }
  function finish(p, result) {
    if (pending !== p) return;
    pending = null;
    // The card shows the outcome, unless another card took its place.
    say(!p.trigger.isConnected && (result?.result || result?.text) || "");
    p.resolve(result);
  }
  function work(cap, payload, trigger) {
    if (pending) return {status: "refused", text: "Wait for the previous action to finish."};
    const region = anchor.parentElement.closest("[id]");
    return new Promise(resolve => {
      const p = pending = {id: "", trigger, resolve, panel: null, sent: false, refocus: false, reading: false};
      const body = board.newWorkRequest(cap, payload);
      p.id = body.requestId;
      origin = trigger;
      say("");
      board.previewSetting(body, anchor).then(() => {
        if (disposed) {
          // Closed while preparing. The controller falls back to the region.
          cancelPanel(panelAfter(region));
          return;
        }
        if (pending !== p) return;
        p.panel = panelAfter(anchor);
        if (!p.panel) finish(p, {status: "refused", text: latest("Not sent. Check the result before trying again.")});
        else if (oneClick.has(cap.op)) Array.from(p.panel.querySelectorAll("button")).find(b => b.textContent === "Confirm")?.click();
        if (pending === p && p.panel) follow();
      }).catch(() => finish(p, {status: "refused", text: "Could not prepare this action."}));
    });
  }
  function onClick(e) {
    const p = pending;
    if (!p?.panel || !p.panel.contains(e.target) || e.target.tagName !== "BUTTON") return;
    if (e.target.textContent === "Cancel") {
      finish(p, null); // The controller then closes its panel.
      return;
    }
    p.sent = p.refocus = true;
    view.sent();
  }
  // follow reads what the controller did with the previewed command.
  function follow() {
    const p = pending;
    if (!p?.panel) return;
    if (panelAfter(anchor) === p.panel) {
      // Its card was replaced before the owner confirmed.
      if (!p.sent && !p.trigger.isConnected) {
        cancelPanel(p.panel);
        finish(p, null);
      }
      return;
    }
    if (p.refocus) {
      p.refocus = false;
      if (!doc.activeElement || doc.activeElement === doc.body) returnFocus();
    }
    if (p.sent && unresolved() === p.id) return;
    if (!p.sent) {
      finish(p, {status: "refused", text: latest("This action changed. Look it over and try again.")});
      return;
    }
    if (p.reading) return;
    p.reading = true;
    board.settingReceipt({requestId: p.id}).then(r => {
      // Without a receipt the controller withdrew it before sending.
      finish(p, r ? {status: r.status, result: r.result} :
        {status: "refused", text: latest("This action changed. Look it over and try again.")});
    }, () => { p.reading = false; }); // The next frame tries again.
  }
  // The controller's recovery choice is on the classic Board pages.
  let check = null, asked = "";
  function showRecovery() {
    const shown = check?.parentNode === status;
    const question = pending?.sent && unresolved() === pending.id && board.recovery?.() || "";
    if (!question) {
      if (shown) say("");
      return;
    }
    if (shown && asked === question) return;
    asked = question;
    // It can also be the server's reason for a definite refusal.
    say(question + " ");
    check = element("a", "", "Check it on the Board");
    check.setAttribute("href", "#home");
    status.append(check);
  }

  // ---- review evidence. Only the frame can link a card to a task.

  function subject(f) {
    const link = f.console?.attention;
    if (!link || !f.act?.card || !board.evGet) return null;
    // Before and after delivery, only the current run's merged tasks belong here.
    const d = link.kind === "decision" && f.decision;
    if (d && ["delivery", "finished"].includes(d.kind) && !d.answerPending) {
      return f.currentRunId ? {kind: d.kind, delivery: true, card: f.act.card, revision: d.revision, run: f.currentRunId} : null;
    }
    if (link.kind !== "approval") {
      const {kind, runId: run, taskId: task, attemptId, resultId: result} = link;
      if (!["decision", "owner", "inbox"].includes(kind) || !run || !task || !attemptId || !result) return null;
      return {kind, card: f.act.card, revision: f.decision?.revision, run, task, attemptId, result};
    }
    // The component's own selection.
    const a = (f.approvals || []).find(a => a.awaiting === "owner" && a.status === "requested" &&
      (!a.expiresAt || Date.parse(a.expiresAt) > Date.parse(f.now)));
    const cap = a && (f.settingsActions?.capabilities || []).find(c => c.op === "task/approve-task" &&
      c.approvalId === a.id && c.target.id === a.taskId);
    return cap && cap.runId && cap.attemptId ? {card: f.act.card, task: a.taskId, attemptId: cap.attemptId, run: cap.runId, id: a.id} : null;
  }
  // The most urgent warning of the host guard, which comes first of its own.
  // Notes of other kinds have no rule of the guard.
  const guardRules = ["thermal_package_temp", "memory_available_low", "cpu_busy"];
  function hostWarning(f) {
    return (f?.conversation?.facts?.signals?.warnings || []).find(w =>
      guardRules.includes(w.rule) && w.reason && w.reading && w.suggestion);
  }
  function selectReview(f) {
    const s = subject(f);
    const key = s ? JSON.stringify([s, (f.tasks || []).find(t => t.id === s.task)?.state]) : "";
    if (key === selection?.key) return;
    // Compare by request as well as identity. A withdrawn item can reappear
    // with the same key while its first details request is still pending.
    const request = selection = {key};
    review = null;
    if (!s) return;
    board.evGet("/api/details?run=" + encodeURIComponent(s.run)).then(x => {
      if (disposed || selection !== request || !frame || !x.ok || x.d?.run !== s.run) return;
      if (s.result) {
        const matches = x.d.tasks?.filter(t => t.task === s.task);
        if (matches?.length !== 1 || matches[0].result !== s.result) return;
      }
      review = {card: s.card, task: s.task, attemptId: s.attemptId, delivery: s.delivery, details: x.d};
      view.update(frame, {review, warning: hostWarning(frame)});
    }, () => { if (selection === request) selection = null; }); // Retry on the next frame.
  }

  function update(next) {
    if (disposed) return;
    frame = attentionFrame(next) || null;
    if (asking && (!frame || !sameCard(asking.shown, frame))) asking(false);
    if (!frame) {
      selection = null;
      review = null;
      view.update(null);
      return;
    }
    selectReview(frame);
    view.update(frame, {review, warning: hostWarning(frame)});
    follow();
    showRecovery();
  }

  function dispose() {
    if (disposed) return;
    asking?.(false);
    if (pending) {
      const p = pending;
      if (!p.sent) cancelPanel(p.panel);
      finish(p, null);
    }
    disposed = true;
    frame = review = null;
    view.destroy();
    host.removeEventListener("click", onClick, true);
    host.remove();
  }

  return {update, dispose};
}
