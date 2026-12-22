// Binds the Console's Advanced navigation and architecture view to the Board
// frame and to the page's existing controller. The page keeps routes, the
// live review (including its private handoff), confirmations and receipts;
// this module only reads the authenticated architecture endpoint through the
// page's own reader and calls the page's own preview flow.

// The Advanced views, in their approved order. Security is not one of them.
export const ADVANCED_VIEWS = Object.freeze(["chat", "architecture", "logs", "tasks", "reviews", "limits", "host", "settings"]);

// The disabled Security entry, for a shell that draws its own view row
// instead of mounting the navigation below (which already shows it). It has
// no identifier, address or action on purpose: nothing may turn it into a
// route, a button or a shortcut.
export const SECURITY_PLACEHOLDER = Object.freeze({
  label: "Security", badge: "soon", disabled: true, role: "note",
  ariaLabel: "Security, unavailable, soon"
});

// The saved Advanced switch from the owner's Console preference. A missing
// preference means Advanced is off.
export function advancedPreference(frame) {
  return frame?.settingsActions?.console?.preference?.advanced === true;
}

const notices = {
  loading: "Reading architecture…",
  expired: "This Board session expired. Open a new Board link.",
  failed: "Could not load the architecture.",
  none: "No project-wide architecture contract has been accepted yet.",
  unavailable: "The accepted diagram is unavailable.",
  acceptedMap: "Use Show the accepted architecture map above to view the accepted revision."
};

const capabilities = frame => frame?.settingsActions?.capabilities || [];
const acceptedCapability = frame => capabilities(frame).find(c => c.target?.kind === "team" && c.op === "team/architecture.open");

const shownRevision = snapshot => snapshot?.selected ? snapshot.selected.kind + ":" + snapshot.selected.revision : "";

// What the architecture view shows from a frame. Tokens are left out: the
// page resolves them from its live frame when it sends.
function viewDigest(frame) {
  const caps = capabilities(frame)
    .filter(c => c.op === "architecture/note.add" || c.op === "team/architecture.open")
    .map(c => [c.op, c.target?.kind, c.target?.id, c.revision, c.attemptId || ""]);
  return JSON.stringify([caps, !!frame?.review?.readOnly, !!frame?.architecture?.accepted]);
}

// slots: {nav, map} elements reserved by the shell.
// component: the module exports {advancedNavigation, architecture}.
// controller: the page's existing functions:
//   get(path)                              authenticated reader resolving to {ok, code, d}
//   open: {chat, architecture, ...}        supported view openers, zero arguments
//   newSettingRequest(capability, value)   a fresh request body for a capability
//   previewSetting(body, trigger, onApplied) the confirmation flow; onApplied runs once after the applied receipt
//   openAccepted(capability, button)       optional: the accepted read-only map flow
export function mountConsoleArchitecture(slots, component, controller) {
  const open = Object.create(null);
  for (const id of ADVANCED_VIEWS) {
    if (typeof controller.open?.[id] === "function") open[id] = () => controller.open[id]();
  }
  const nav = component.advancedNavigation(slots.nav, open);
  const reviewHost = slots.map.ownerDocument.createElement("div");
  const notice = slots.map.ownerDocument.createElement("p");
  notice.setAttribute("role", "status");
  notice.hidden = true;

  let map, frame = null, snapshot = null, snapshotVersion = 0, selected = "", pending = null;
  let sequence = 0, disposed = false, visible = false, stale = false;
  let navKey = null, renderKey = null, project, acceptedKey, acceptedSeen, noteRevision, returnFocus = null;

  // One component instance per project: drafts are keyed by durable element
  // IDs, which can repeat across projects.
  function remount() {
    const root = slots.map.ownerDocument.createElement("div");
    const instance = component.architecture(root, actions(() => map === instance));
    map = instance;
    map.reviewHost.append(reviewHost);
    slots.map.replaceChildren(root, notice);
    renderKey = null;
  }

  function actions(current) {
    const out = {
      revision(value) {
        if (!current()) return;
        selected = value || "";
        load();
      },
      previewNote(capability, text, button) {
        if (!current()) return;
        const body = controller.newSettingRequest(capability, "");
        body.payload = { text };
        controller.previewSetting(body, button, () => {
          if (!current() || disposed) return;
          // Text typed while the note was being saved is a new draft.
          if (shownDraft(capability.target.id, text) === text) map.clearDraft(capability.target.id);
          reload();
        });
      }
    };
    if (typeof controller.openAccepted === "function") {
      out.openAccepted = (capability, button) => current() && controller.openAccepted(capability, button);
    }
    return out;
  }

  function labelled(name) {
    return Array.from(slots.map.querySelectorAll("[aria-label]")).find(n => n.getAttribute("aria-label") === name);
  }

  // The note now in the open inspector for an element, or fallback when
  // another element is open.
  function shownDraft(id, fallback) {
    const key = snapshot?.records?.elements?.[id]?.key;
    const input = labelled("Owner note");
    return input && labelled("Component details")?.querySelector("h2")?.textContent === key ? input.value : fallback;
  }

  function say(text) {
    notice.textContent = text;
    notice.hidden = !text;
  }

  function render() {
    if (!visible) return;
    const key = viewDigest(frame) + "|" + snapshotVersion;
    if (key === renderKey) return;
    renderKey = key;
    map.update(frame, snapshot);
  }

  // An equal reply is not drawn again: the camera and the focus stay.
  function show(next) {
    if (JSON.stringify(next) !== JSON.stringify(snapshot)) {
      snapshot = next;
      snapshotVersion++;
    }
    selected = shownRevision(snapshot);
    render();
  }

  // Keeps what is drawn, and puts the revision choice back to it.
  function fail() {
    pending = null;
    selected = shownRevision(snapshot);
    // Also when the view is hidden now: the next opening draws it again.
    renderKey = null;
    render();
    say(notices.failed);
  }

  function load() {
    stale = false;
    const request = ++sequence;
    const [kind, revision] = selected ? selected.split(":") : [];
    const query = selected ? "?kind=" + encodeURIComponent(kind) + "&revision=" + encodeURIComponent(revision) : "";
    if (!snapshot || selected !== shownRevision(snapshot)) say(notices.loading);
    controller.get("/api/architecture" + query).then(r => {
      if (request !== sequence || disposed) return;
      if (r.code === 401) {
        pending = null;
        show(null);
        say(notices.expired);
        return;
      }
      if (r.code === 204 && !selected) {
        pending = null;
        show(null);
        const accepted = acceptedCapability(frame);
        // The component itself names an accepted revision it cannot open.
        say(accepted && controller.openAccepted ? notices.acceptedMap :
          frame.architecture?.accepted ? "" : accepted ? notices.unavailable : notices.none);
        return;
      }
      if (!r.ok || typeof r.d?.notice !== "string") {
        fail();
        return;
      }
      say("");
      show(r.d);
      if (pending !== null && visible) {
        const anchor = pending;
        pending = null;
        map.select(anchor);
      }
    }, () => {
      if (request === sequence && !disposed) fail();
    });
  }

  // Mirrors the page's own rule: a new project always reloads; a newly
  // accepted revision, a changed accepted map or a note saved elsewhere
  // reloads the current workspace, never a revision the owner picked.
  function triggers(next) {
    const first = project === undefined;
    const projectChanged = !first && next.top?.project !== project;
    project = next.top?.project ?? null;
    const accepted = acceptedCapability(next);
    const capKey = JSON.stringify(accepted ? [accepted.revision, accepted.attemptId || ""] : null);
    const capChanged = capKey !== acceptedKey;
    acceptedKey = capKey;
    let acceptedChanged = false;
    if (next.architecture?.accepted) {
      acceptedChanged = next.architecture.revision !== acceptedSeen;
      acceptedSeen = next.architecture.revision;
    }
    const note = capabilities(next).find(c => c.op === "architecture/note.add");
    const noteChanged = !!note && note.revision !== noteRevision && note.revision !== snapshot?.records?.revision;
    if (note) noteRevision = note.revision;
    if (projectChanged) {
      sequence++;
      selected = "";
      pending = null;
      returnFocus = null;
      snapshot = null;
      snapshotVersion++;
      stale = true;
      say("");
      remount();
    } else if (!first && (capChanged || acceptedChanged || noteChanged) && !selected) {
      stale = true;
    }
  }

  function update(next, view = {}) {
    if (disposed || !next) return;
    frame = next;
    triggers(next);
    const advanced = typeof view.advanced === "boolean" ? view.advanced : advancedPreference(next);
    const current = advanced ? view.current : undefined;
    const key = JSON.stringify([advanced, current || "", view.filter || ""]);
    const doc = slots.map.ownerDocument;
    const wasVisible = visible;
    visible = advanced && current === "architecture";
    // Leaving with focus inside the view: remember it for the return and
    // hand focus to the view that opened, so it is never lost on a hidden node.
    const leaving = wasVisible && !visible && slots.map.contains(doc.activeElement);
    if (leaving) returnFocus = doc.activeElement.getAttribute("aria-label");
    slots.map.hidden = !visible;
    if (key !== navKey) {
      navKey = key;
      nav.update({ advanced, current, filter: view.filter || "" });
    }
    if (!visible) {
      if (leaving) slots.nav.querySelector('[aria-current="page"]')?.focus();
      return;
    }
    // Like the page, read again each time the view opens.
    if (!wasVisible || stale) load();
    render();
    if (returnFocus && pending === null) labelled(returnFocus)?.focus();
    returnFocus = null;
  }

  // Shortcut and filtered-menu callers use the same path as the buttons.
  // Security never activates.
  function activate(id) {
    if (disposed || !ADVANCED_VIEWS.includes(id)) return false;
    return nav.activate(id);
  }

  // Handles #arch-<durable id>. The architecture review handoff and any other
  // address are left to the page. Before the view opens the element is kept
  // and selected after the next read.
  function deepLink(hash) {
    if (disposed || typeof hash !== "string" || !hash.startsWith("#arch-")) return false;
    let anchor;
    try { anchor = decodeURIComponent(hash.slice(6)); } catch (_) { return false; }
    if (!anchor) return false;
    if (snapshot && visible) return map.select(anchor);
    pending = anchor;
    return true;
  }

  function reload() {
    if (disposed) return;
    if (visible) load(); else stale = true;
  }

  function dispose() {
    if (disposed) return;
    disposed = true;
    sequence++;
    pending = null;
    returnFocus = null;
    slots.nav.replaceChildren();
    slots.map.replaceChildren();
  }

  remount();
  return { update, activate, deepLink, reload, reviewHost, dispose };
}
