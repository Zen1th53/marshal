import { renderStatus } from "./console-status.js";

// The component owns the live preview. Only the Board owns command identity,
// confirmation and recovery. Keep the draft separate from both revisions.
export function mountStatus(root, trigger, board) {
  let api, editor, save, reload, keep, message;
  let snapshot, system, place, source, project, capability, online;
  let lost = 0; // when the connection went
  let base, draft, pending, applied, previewing = false;
  let note = "";

  function conflict() {
    return draft && base !== source.revision;
  }

  function controls() {
    const busy = pending || applied != null;
    save.hidden = !capability;
    save.disabled = !online || !draft || !!busy || previewing || !!conflict();
    reload.hidden = !draft || !!busy;
    keep.hidden = !conflict() || !!busy || !capability;
    message.textContent = !online ? "Disconnected. Changes stay on this page." :
      busy ? note :
      !capability ? "Read only. Changes stay on this page." :
      conflict() ? "Settings changed elsewhere. Keep your layout to review it with the latest settings, or reload the saved layout." :
      note || (draft ? "Unsaved layout." : "");
  }

  function change(next) {
    board.cancel();
    if (!draft) base = source.revision;
    draft = next.layout;
    if (!pending && applied == null) note = "";
    controls();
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
    const stock = source.presets.find(p => p.suggested)?.layout || source.presets[0]?.layout;
    const on = layout => layout.filter(item => item.enabled).map(item => item.id).join();
    const quiet = stock && on(stock) === on(preference.layout) ? ["engine", "path", "branch", "plan", "rate", ...(warm ? [] : ["host"])] : [];
    const options = { snapshot, repository, preference, presets, quiet, lost, now: board.now || Date.now, callbacks: { change, engine: board.engine, mode: board.mode } };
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
        button.onclick = click;
        actions.append(button);
        return button;
      }
      save = action("Save layout", submit);
      reload = action("Reload saved layout", () => {
        board.cancel();
        draft = null;
        note = "";
        paint();
        editor.querySelector(".cs-close").focus();
      });
      keep = action("Keep my layout", () => {
        base = source.revision;
        note = "Review your layout before saving.";
        controls();
        save.focus();
      });
      editor.append(actions);
      editor.onclose = event => {
        if (event.target !== editor || editor.open) return;
        board.cancel();
        if (!trigger.hidden && !trigger.closest("[hidden]")) trigger.focus();
      };
    }
    controls();
  }

  function submit() {
    if (save.disabled || !capability) return;
    previewing = true;
    note = "Preparing confirmation…";
    controls();
    const value = JSON.stringify({ revision: base, preference: { ...source.preference, layout: draft } });
    try {
      return board.preview(capability, value, save, (state, id) => {
        if (state === "submitted") pending = { id, layout: draft };
        previewing = state === "confirm" || state === "storage";
        if (state === "closed" && !pending) note = "";
        if (state === "confirm") note = "";
        if (state === "submitted") note = "Saving layout…";
        if (state === "refused") note = "Could not preview this layout. Check the latest settings and try again.";
        if (state === "storage") note = "Enable browser storage before confirming.";
        if (state === "unresolved") note = "Check the previous action on the Board before saving.";
        controls();
      });
    } catch {
      previewing = false;
      note = "Browser storage is unavailable. Your draft is still here.";
      controls();
    }
  }

  function dismiss() {
    board.cancel();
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
        draft = pending = applied = null;
        note = "";
        project = settings.projectId;
      }
      if (!next) return;
    }
    if (snapshot === frame && system === frame.system && place === nextPlace && online === connected && api) return;
    if (!draft && !pending && applied == null && source?.revision !== next.revision) note = "";
    if (!connected || !cap || cap.revision !== capability?.revision || next.revision !== source?.revision) {
      board.cancel();
    }
    snapshot = frame;
    system = frame.system;
    place = nextPlace;
    source = next;
    online = connected;
    capability = cap;
    if (applied != null && source.revision >= applied) {
      base = applied;
      applied = null;
      note = draft ? "" : "Layout saved.";
    }
    trigger.hidden = false;
    paint();
  }

  trigger.onclick = () => api.open();
  return {
    update, dismiss,
    tick(now) { api?.tick(now); },
    switchEngine(anchor) { api?.switchEngine(anchor); },
    uncertain(body) {
      if (!pending || pending.id !== body.requestId) return;
      note = "Outcome unknown. Check the previous action on the Board.";
      if (api) controls();
    },
    receipt(body, result) {
      if (!pending || pending.id !== body.requestId || result.requestId !== pending.id ||
          body.projectId !== project) return;
      if (result.status === "queued" || result.status === "applying") return;
      if (result.status === "applied") {
        if (draft === pending.layout) draft = null;
        applied = result.revision;
        note = "Saved. Refreshing settings…";
      } else {
        note = result.status === "interrupted" ? "Save interrupted. Check the saved layout before retrying." :
          "Layout could not be saved. Your draft is still here.";
      }
      pending = null;
      if (api) controls();
    }
  };
}
