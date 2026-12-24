import { renderStatus } from "./console-status.js";

// The component owns the live preview. Every choice in it is saved at once:
// one save at a time, always the newest arrangement. board.save(capability,
// value) sends it by the page's one-press path and returns {id, done}; the
// outcome comes back through receipt(), or done ends without one.
export function mountStatus(root, trigger, board) {
  let api, editor, again, undo, message;
  let snapshot, system, place, source, project, capability, online;
  let lost = 0; // when the connection went
  let draft, sent, applied; // the arrangement on screen, the save on its way, its revision
  let before, failed, note = "", timer;

  const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);

  function controls() {
    const wait = sent || applied != null;
    message.textContent = note || (!online ? (draft ? "Not connected. This is saved when Marshal answers again." : "Not connected.") :
      !capability ? "This page only shows. A change here is not kept." : wait ? "Saving…" : "");
    undo.hidden = !before || !!sent || applied != null;
    again.hidden = !failed || !!sent || applied != null || !online;
  }

  function choose(layout) {
    // Undo leads back to what stood before this choice, or before all the
    // steps of one move.
    if (!sent && applied == null) before = (draft || source.preference.layout).map(item => ({ ...item }));
    failed = null;
    note = "";
    draft = layout;
    save();
  }

  function save() {
    if (draft && !sent && applied == null && capability && online) {
      if (same(draft, source.preference.layout)) draft = null;
      else send();
    }
    controls();
  }

  function send() {
    const mine = sent = { layout: draft };
    const value = JSON.stringify({ revision: source.revision, preference: { ...source.preference, layout: draft } });
    let request;
    try { request = board.save(capability, value); } catch { return refused(); }
    mine.id = request.id;
    request.done.then(() => {
      // Without a receipt, the page either still follows this request or
      // never sent it.
      let open;
      try { open = sessionStorage.getItem("marshal-board-setting-request-submitted"); } catch { /* It was not sent. */ }
      if (sent === mine && open !== mine.id) refused();
    });
  }

  function refused(reason) {
    failed = draft;
    draft = sent = before = null;
    note = "Not saved" + (reason ? ": " + reason : ".") + " The line is as it was.";
    if (api) paint();
  }

  function saved() {
    note = "Saved.";
    clearTimeout(timer);
    timer = setTimeout(() => {
      if (note !== "Saved.") return;
      note = "";
      before = null;
      if (api) controls();
    }, 9000);
  }

  function paint() {
    const preference = draft ? { ...source.preference, layout: draft } : source.preference;
    const presets = source.presets.map(p => ({
      ID: p.id, Name: p.name, Suggested: p.suggested, Layout: p.layout
    }));
    // Keep the measured branch and its counts together. The conversation
    // supplies a folder and, when there is no git reading, a branch name.
    const repo = snapshot.console?.status?.repository;
    const repository = {
      ...(repo || { branch: place?.branch }),
      path: repo?.path || place?.folder || snapshot.top?.project
    };
    // The suggested arrangement leaves to the message box what that shows.
    // The computer comes back while its warmth holds the work.
    const warm = snapshot.console?.status?.thermalGuard || snapshot.system?.thermalGuard;
    const quiet = ["engine", "path", "branch", "plan", "rate", ...(warm ? [] : ["host"])];
    const options = { snapshot, repository, preference, presets, quiet, lost, now: board.now || Date.now,
      callbacks: { change: next => choose(next.layout), engine: board.engine } };
    if (api) api.update(options);
    else {
      api = renderStatus(root, options);
      editor = root.querySelector("dialog");
      const actions = document.createElement("div");
      actions.className = "cs-save";
      message = document.createElement("span");
      message.setAttribute("role", "status");
      actions.append(message);
      function action(label, click) {
        const button = document.createElement("button");
        button.type = "button";
        button.textContent = label;
        button.onclick = event => { if (!(event?.detail > 1)) click(); };
        actions.append(button);
        return button;
      }
      undo = action("Undo", () => {
        const back = before;
        choose(back);
        before = null;
        paint();
        editor.querySelector(".cs-close").focus();
      });
      again = action("Try again", () => {
        choose(failed);
        paint();
        editor.querySelector(".cs-close").focus();
      });
      editor.append(actions);
      editor.onclose = event => {
        if (event.target !== editor || editor.open) return;
        if (!trigger.hidden && !trigger.closest("[hidden]")) trigger.focus();
      };
    }
    controls();
  }

  function dismiss() {
    if (editor?.open) editor.close();
  }

  function update(frame, connected, downAt, nextPlace) {
    lost = connected ? 0 : lost || downAt || (board.now || Date.now)();
    const settings = frame?.settingsActions;
    const next = settings?.console;
    const cap = settings?.capabilities?.find(c => c.op === "settings/set" &&
      c.target.kind === "setting" && c.target.id === "console-display" && c.token);
    if (project !== settings?.projectId || !next) {
      trigger.hidden = true;
      dismiss();
      if (editor) editor.onclose = null;
      api?.destroy();
      api = editor = null;
      if (settings && project !== settings.projectId) {
        draft = sent = applied = before = failed = null;
        note = "";
        project = settings.projectId;
      }
      if (!next) return;
    }
    if (snapshot === frame && system === frame.system && place === nextPlace && online === connected && api) return;
    snapshot = frame;
    system = frame.system;
    place = nextPlace;
    source = next;
    online = connected;
    capability = cap;
    if (applied != null && source.revision >= applied) {
      applied = null;
      if (draft && same(draft, source.preference.layout)) draft = null;
      if (!draft) saved();
    }
    // Without a way to keep an arrangement none is offered.
    trigger.hidden = !cap;
    if (!cap) dismiss();
    paint();
    save();
  }

  trigger.onclick = () => api.open();
  return {
    update, dismiss,
    tick(now) { api?.tick(now); },
    switchEngine(anchor) { api?.switchEngine(anchor); },
    uncertain(body) {
      if (!sent || sent.id !== body.requestId) return;
      note = "Not known yet whether this was saved. The question about it stands above the message box.";
      if (api) controls();
    },
    receipt(body, result) {
      if (!sent || sent.id !== body.requestId || result.requestId !== sent.id || body.projectId !== project) return;
      if (result.status === "queued" || result.status === "applying") return;
      if (result.status !== "applied") return refused(result.result);
      note = "";
      applied = result.revision;
      sent = null;
      // The frame that brings the new revision can be here already.
      if (source.revision >= applied) {
        applied = null;
        if (draft && same(draft, source.preference.layout)) draft = null;
        if (!draft) saved();
        save();
      }
      if (api) paint();
    }
  };
}
