// Binds the Console's Logs view to the Board frames the page already
// receives. The view exists only while Advanced shows Logs: hidden, it keeps
// no listener and does no work. What a line shows, and what is masked in it,
// is the component's; this module adds no source and no request of its own.

// slots: {logs, nav}. logs is the element reserved by the shell; nav is the
//   Advanced navigation's element (optional), which takes the focus when the
//   view closes under it.
// component: the module exports {mountConsoleLogs}.
export function mountConsoleLogsView(slots, component) {
  const host = slots.logs, doc = host.ownerDocument;
  let frame = null, run = null, leave = null, forward = null, disposed = false;

  function close() {
    leave?.();
    leave = forward = null;
  }

  function open() {
    leave = component.mountConsoleLogs(host, frame, {
      subscribe(update) {
        forward = update;
        return () => { forward = null; };
      }
    });
  }

  // Call on every frame and on every change of view.
  // view: {current, advanced}; without advanced the saved switch decides.
  function update(next, view = {}) {
    if (disposed || !next) return;
    const changed = next !== frame;
    frame = next;
    const advanced = typeof view.advanced === "boolean" ? view.advanced :
      next.settingsActions?.console?.preference?.advanced === true;
    const visible = advanced && view.current === "logs";
    const focused = host.contains(doc.activeElement);
    host.hidden = !visible;
    if (!visible) {
      close();
      if (focused) slots.nav?.querySelector('[aria-current="page"]')?.focus();
      return;
    }
    // Lines, filters and the reading position belong to one run. Two runs can
    // share a title, so their identities decide when both are known.
    const last = run;
    run = {project: next.top?.project, id: next.currentRunId || "", title: next.top?.run};
    if (leave && last.project === run.project &&
        (last.id && run.id ? last.id === run.id : last.title === run.title)) {
      run.id ||= last.id;
      if (changed) forward(next);
      return;
    }
    close();
    open();
    if (focused) host.querySelector('[role="region"]')?.focus();
  }

  function dispose() {
    if (disposed) return;
    disposed = true;
    close();
    frame = null;
  }

  return { update, dispose };
}
