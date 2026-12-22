// Console functions adapter: binds createConsoleFunctions to the Board's
// existing work and setting flow. One instance per composer (thread/project).
//
//   const adapter = createConsoleFunctionsAdapter(board);
//   adapter.mount(slot, composer);            // once, after the composer exists
//   adapter.update(frame, composerState);     // every snapshot, in place of composer.update
//   adapter.dispose();                        // before the thread or composer goes away
//
// board carries the page's own controller functions, unchanged:
//   newWorkRequest(cap, payload), newSettingRequest(cap, value),
//   previewSetting(body, trigger, clearDraft) and, optionally,
//   message() returning the Board's current progress line ("#feedback"),
//   failure() returning its current failure line ("#command-failure"),
//   recovery() returning the text of the Board's question about an earlier
//   action that has no receipt ("#command-recovery p"), or "".
// Call update after the page's own checkCommandPreview for the same frame.
// The existing preview shows its Confirm/Cancel panel next to this adapter's
// anchor, so the confirmation, authority and receipt rules stay the
// controller's. A typed or picked command is acknowledged as staged, never
// as done: the draft is cleared only by the controller's clearDraft, which it
// calls after an applied receipt, and only if the draft is unchanged.
function createConsoleFunctionsAdapter(board) {
  "use strict";
  var host = null, anchor = null, status = null, functions = null, input = null;
  var composer = null, project = null, pending = null, disposed = false;
  var staged = "Confirm or cancel below.", check = null, asked = "";

  function say(text) { if (status && status.textContent !== (text || "")) status.textContent = text || ""; }
  function read(name) {
    return typeof board[name] === "function" ? String(board[name]() || "") : "";
  }
  // The controller empties its progress line when it reports a failure, so a
  // progress line is always the newer of the two.
  function latest(fallback) { return read("message") || read("failure") || fallback; }
  // The controller marks a confirmed request as unresolved in this tab's
  // storage until its receipt is final (app.js settingSubmitted).
  function unresolved() {
    try { return sessionStorage.getItem("marshal-board-setting-request-submitted"); } catch (e) { return null; }
  }
  function panelAfter(el) {
    var next = el && el.nextSibling;
    return next && /(^|\s)command-confirm(\s|$)/.test(next.className || "") ? next : null;
  }
  // Confirmed and not yet settled. Until then the controller refuses other
  // actions, and this one still owns its draft and its outcome.
  function inFlight(p) { return !!p && p.sent && !p.applied && unresolved() === p.id; }
  // The component shows the staged line in its own status; take it back once
  // there is nothing left to confirm. Any other text there is not ours.
  function unstage() {
    var lines = [composer.element.querySelector(".cc-feedback")].concat(Array.from(functions.element.children));
    lines.forEach(function (el) { if (el && el.textContent === staged) el.textContent = ""; });
  }
  function settle(text) {
    pending = null;
    unstage();
    say(text);
  }
  // Cancel through the controller's own button, so it forgets the preview too.
  function cancelPanel(panel) {
    var cancel = panel && Array.from(panel.querySelectorAll("button")).find(function (b) { return b.textContent === "Cancel"; });
    if (!cancel) return;
    var active = document.activeElement;
    cancel.click();
    // That moves focus to its trigger. Leave the owner's place elsewhere alone.
    if (active && active.isConnected && !panel.contains(active)) active.focus();
  }

  // stage runs the controller's preview and reports what happened to it:
  // a panel to confirm, or the controller's own refusal. It never retries.
  function stage(body, line) {
    if (disposed || !anchor || !anchor.isConnected) return {message: "This view is closed. Open the Console again."};
    if (inFlight(pending)) {
      // The controller checks the earlier action instead of starting this one.
      return Promise.resolve(board.previewSetting(body, anchor)).then(function () {
        return {message: latest("Wait for the previous action to finish.")};
      });
    }
    var p = {id: body.requestId, line: line, panel: null, sent: false, applied: false, refocus: false};
    var region = anchor.parentElement.closest("[id]");
    pending = p;
    say("");
    // The controller calls this only after an applied receipt.
    var clearDraft = function () {
      if (disposed || pending !== p) return;
      p.applied = true;
      if (line !== undefined && input.value === line) {
        input.value = "";
        input.dispatchEvent(new Event("input", {bubbles: true}));
      }
    };
    return Promise.resolve(board.previewSetting(body, anchor, clearDraft)).then(function () {
      if (disposed) {
        // Closed while preparing. The controller falls back to the region.
        cancelPanel(panelAfter(region));
        return {message: "This view is closed. Open the Console again."};
      }
      if (pending !== p) return {message: "Replaced by a newer action."};
      p.panel = panelAfter(anchor);
      if (p.panel) return {message: staged};
      pending = null;
      return {message: latest("Not sent. Check the result before trying again.")};
    }, function () {
      if (pending === p) pending = null;
      return {message: "Could not prepare this action. Check the result before trying again."};
    });
  }

  // reconcile follows a staged preview after its panel leaves, using only
  // what the controller did: its clearDraft call, its stored request and the
  // owner's click.
  function reconcile() {
    var p = pending;
    if (p && p.panel && panelAfter(anchor) !== p.panel) {
      if (p.refocus) {
        p.refocus = false;
        var active = document.activeElement;
        if (!active || active === document.body) composer.focus();
      }
      if (inFlight(p)) {
        unstage();
        if (!check || check.parentNode !== status) say("Waiting for the outcome…");
      }
      else if (p.applied) settle(read("message") || "Done.");
      else if (p.sent) settle(latest("Check the result before trying again."));
      else settle(latest("This action changed. Look it over and try again."));
    }
    showRecovery();
  }
  // The controller's recovery choice is on the classic Board pages. This also
  // covers a request left over from before a reload.
  function showRecovery() {
    var shown = check && check.parentNode === status;
    var question = unresolved() ? read("recovery") : "";
    if (!question) {
      if (shown) say("");
      return;
    }
    if (shown && asked === question) return;
    asked = question;
    // It can also be the server's reason for a definite refusal.
    say(question + " ");
    check = document.createElement("a");
    check.setAttribute("href", "#home");
    check.textContent = "Check it on the Board";
    status.append(check);
  }

  function actions(frame) {
    var settings = frame && frame.settingsActions;
    if (!settings || !Array.isArray(settings.capabilities)) return {};
    var out = {};
    if (typeof board.previewSetting !== "function") return out;
    if (typeof board.newWorkRequest === "function") {
      out.work = function (cap, payload, line) { return stage(board.newWorkRequest(cap, payload), line); };
    }
    if (typeof board.newSettingRequest === "function") {
      out.setting = function (cap, value) { return stage(board.newSettingRequest(cap, value)); };
      // The paired model and effort editor is the Settings section's own.
      out.editChoice = function () {
        location.hash = "#settings";
        return {message: "Change the Marshal's model and effort together in Settings."};
      };
    }
    return out;
  }

  function onClick(e) {
    var p = pending, t = e && e.target;
    if (!p || !p.panel || !t || !p.panel.contains(t) || String(t.tagName).toUpperCase() !== "BUTTON") return;
    if (t.textContent === "Cancel") { settle(""); return; }
    p.sent = true;
    p.refocus = true; // The panel, and the focus in it, leaves on admission.
  }

  function mount(slot, nextComposer) {
    if (host) dispose();
    disposed = false;
    composer = nextComposer;
    input = composer.element.querySelector(".cc-input");
    functions = createConsoleFunctions(composer);
    host = document.createElement("div");
    host.className = "console-functions-host";
    anchor = document.createElement("span");
    anchor.className = "cf-anchor";
    anchor.setAttribute("tabindex", "-1");
    // Cancel returns focus to the preview's trigger; send it to the composer.
    anchor.addEventListener("focus", function () { if (!disposed) composer.focus(); });
    status = document.createElement("p");
    status.className = "cf-status";
    status.setAttribute("role", "status");
    host.addEventListener("click", onClick, true);
    host.append(functions.element, anchor, status);
    slot.append(host);
    return functions;
  }

  function update(frame, state) {
    if (!functions || disposed || !frame) return;
    var id = frame.settingsActions && frame.settingsActions.projectId;
    if (id && project && id !== project) {
      // A different project: a late outcome of the old one is not this one's.
      functions.dismiss();
      settle("");
    }
    // A frame without settings says nothing about the project.
    if (id) project = id;
    reconcile();
    functions.update(frame, state || {}, actions(frame));
  }

  function dispose() {
    if (disposed) return;
    var panel = pending && pending.panel && panelAfter(anchor);
    disposed = true;
    pending = null;
    cancelPanel(panel);
    if (functions) functions.dismiss();
    if (host) {
      host.removeEventListener("click", onClick, true);
      host.remove();
    }
    host = anchor = status = functions = input = composer = null;
    project = check = null;
  }

  return {
    mount: mount,
    update: update,
    dispose: dispose,
    get functions() { return functions; }
  };
}
