// Console functions adapter: binds createConsoleFunctions to the Board's
// existing work and setting flow. One instance per composer (thread/project).
//
//   const adapter = createConsoleFunctionsAdapter(board);
//   adapter.mount(slot, composer);            // once, after the composer exists
//   adapter.update(frame, composerState);     // every snapshot, in place of composer.update
//   adapter.dispose();                        // before the thread or composer goes away
//
// board carries the page's own controller functions, unchanged:
//   newWorkRequest(cap, payload) and sendNow(body, button), which carries out
//   one press without a second question.
function createConsoleFunctionsAdapter(board) {
  "use strict";
  var host = null, functions = null, project = null;

  function actions(frame) {
    var settings = frame.settingsActions;
    if (!settings || !Array.isArray(settings.capabilities)) return {};
    return {press: function (cap, payload, button) { return board.sendNow(board.newWorkRequest(cap, payload), button); }};
  }

  function mount(slot, composer) {
    dispose();
    functions = createConsoleFunctions(composer);
    host = document.createElement("div");
    host.className = "console-functions-host";
    host.append(functions.element);
    slot.append(host);
    return functions;
  }

  function update(frame, state) {
    if (!functions || !frame) return;
    var id = frame.settingsActions && frame.settingsActions.projectId;
    if (id && project && id !== project) functions.dismiss();
    // A frame without settings says nothing about the project.
    if (id) project = id;
    functions.update(frame, state || {}, actions(frame));
  }

  function dispose() {
    if (functions) functions.dismiss();
    if (host) host.remove();
    host = functions = project = null;
  }

  return {mount: mount, update: update, dispose: dispose};
}
