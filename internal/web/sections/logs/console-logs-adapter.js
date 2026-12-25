// Binds the Console's Logs view to the Board frames the page already
// receives. The view exists only while Logs is on screen: hidden, it keeps
// no listener and does no work. What a line shows, and what is masked in it,
// is the component's; this module adds no source and no request of its own.

// host is the element reserved by the shell.
// component: the module exports {mountConsoleLogs}.
export function mountConsoleLogsView(host, component) {
  const doc = host.ownerDocument;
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
  // view: {current}
  function update(next, view = {}) {
    if (disposed || !next) return;
    const changed = next !== frame;
    frame = next;
    const visible = view.current === "logs";
    const focused = host.contains(doc.activeElement);
    host.hidden = !visible;
    if (!visible) {
      close();
      return;
    }
    // Lines, filters and the reading position belong to one project.
    const last = run;
    run = next.top?.project;
    if (leave && last === run) {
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
