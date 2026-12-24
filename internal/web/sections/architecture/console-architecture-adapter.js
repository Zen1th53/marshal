// Binds the Console's Advanced navigation and architecture view to the Board
// frame and to the page's existing controller. The page keeps routes, the
// live review (including its private handoff), confirmations and receipts;
// this module only reads the authenticated architecture endpoint through the
// page's own reader and calls the page's own preview flow. Beside that it does
// three things: it puts a chosen place into the message box, passes the page's
// keys to the map, and keeps which marks are shown.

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
  expired: "This session has expired. Open the page from a new link.",
  failed: "Could not load the architecture.",
  none: "No project-wide architecture contract has been accepted yet.",
  unavailable: "The accepted diagram is unavailable.",
  missing: "This component is not in the diagram shown here.",
  acceptedMap: "Use Show the accepted architecture map above to view the accepted revision."
};

const shownOps = ["architecture/note.add", "architecture/finding.status", "team/architecture.open", "team/architecture.sync", "run/architecture.comment", "manual/architecture"];
const capabilities = frame => frame?.settingsActions?.capabilities || [];
const acceptedCapability = frame => capabilities(frame).find(c => c.target?.kind === "team" && c.op === "team/architecture.open");

// Which marks the map shows, kept in this browser. It is only how the page looks.
function keptLayers() {
  try { return JSON.parse(localStorage.getItem("marshal-board-architecture-layers")); } catch (_) { return null; }
}
function keepLayers(layers) {
  try { localStorage.setItem("marshal-board-architecture-layers", JSON.stringify(layers)); } catch (_) { /* It holds for this page. */ }
}

const shownRevision = snapshot => snapshot?.selected ? snapshot.selected.kind + ":" + snapshot.selected.revision : "";

// What the architecture view shows from a frame. Tokens are left out: the
// page resolves them from its live frame when it sends.
function viewDigest(frame) {
  const caps = capabilities(frame)
    .filter(c => shownOps.includes(c.op))
    .map(c => [c.op, c.target?.kind, c.target?.id, c.revision, c.attemptId || ""]);
  return JSON.stringify([caps, !!frame?.review, !!frame?.review?.readOnly, frame?.architecture || null, draftingNote(frame),
    draftingNote(frame) && (frame.steps?.items || []).slice(0, 4).map(s => s.text)]);
}

// What the Marshal says while it draws a revision, or "".
function draftingNote(frame) {
  const stage = (frame?.plan?.stages || []).find(s => s.name === "arch");
  return stage?.state === "current" && !frame.decision && !frame.review && /^(Drafting|Applying the Accept for) revision \d+/.test(stage.note || "") ? stage.note : "";
}

// slots: {nav, map} elements reserved by the shell.
// component: the module exports {advancedNavigation, architecture}.
// controller: the page's existing functions:
//   get(path)                              authenticated reader resolving to {ok, code, d}
//   open: {chat, architecture, ...}        supported view openers, zero arguments
//   newSettingRequest(capability, value)   a fresh request body for a capability
//   previewSetting(body, trigger, onApplied) the confirmation flow; onApplied runs once after the applied receipt
//   openAccepted(capability, button)       optional: the accepted read-only map flow
//   newWorkRequest(capability, payload)    optional: a fresh request bound to a run
//   sendNow(body, button, onApplied)       optional: one press, previewed and sent at once
//   reviewAct(path, body)                  optional: one operation on the open review, resolving like get
//   review: {accept(event), unblock(event)} optional: the open review's Accept and its way out
export function mountConsoleArchitecture(slots, component, controller) {
  const open = Object.create(null);
  for (const id of ADVANCED_VIEWS) {
    if (typeof controller.open?.[id] === "function") open[id] = () => controller.open[id]();
  }
  const takeWords = open.chat;
  const dock = () => slots.map.ownerDocument.getElementById?.("console-composer");
  const nav = component.advancedNavigation(slots.nav, open);
  const reviewHost = slots.map.ownerDocument.createElement("div");
  const notice = slots.map.ownerDocument.createElement("p");
  notice.setAttribute("role", "status");
  notice.hidden = true;

  // The open review, and what its page says of its Accept where the Board
  // does not pass the review on.
  let desk = null, deskVersion = 0, draftDigest = "", accept = null, phase = "loading";
  let map, frame = null, snapshot = null, snapshotVersion = 0, selected = "", pending = null;
  let compareRef = "", compareSnapshot = null, compareVersion = 0, comparePhase = "", compareSequence = 0;
  let sequence = 0, disposed = false, visible = false, stale = false, refreshing = false;
  // Whether the page's own row of controls stands over the open review.
  let bar = false;
  let navKey = null, renderKey = null, project, acceptedKey, acceptedSeen, noteRevision, returnFocus = null;

  // One component instance per project: drafts are keyed by durable element
  // IDs, which can repeat across projects.
  function remount() {
    map?.dispose?.();
    desk?.dispose();
    draftDigest = "";
    desk = component.openReviewDesk?.({ get: controller.get, post: controller.reviewAct, changed: reviewChanged }) || null;
    const root = slots.map.ownerDocument.createElement("div");
    const instance = component.architecture(root, actions(() => map === instance));
    map = instance;
    map.reviewHost.append(reviewHost);
    slots.map.replaceChildren(root, notice);
    renderKey = null;
  }

  function actions(current) {
    const out = {
      layers: keptLayers(),
      keepLayers,
      revision(value) {
        if (!current()) return;
        selected = value || "";
        compareSequence++;
        compareRef = "";
        compareSnapshot = null;
        comparePhase = "";
        load();
      },
      compare(value) {
        if (!current()) return;
        const next = value || "";
        const request = ++compareSequence;
        if (!next) {
          compareRef = "";
          compareSnapshot = null;
          comparePhase = "";
          renderKey = null;
          render();
          return;
        }
        compareRef = next;
        compareSnapshot = null;
        comparePhase = "loading";
        renderKey = null;
        render();
        const [kind, rev] = next.split(":");
        const query = "?kind=" + encodeURIComponent(kind || "") + "&revision=" + encodeURIComponent(rev || "");
        controller.get("/api/architecture" + query).then(r => {
          if (request !== compareSequence || disposed) return;
          if (!r.ok || typeof r.d?.notice !== "string") {
            compareSnapshot = null;
            comparePhase = "failed";
          } else {
            compareSnapshot = r.d;
            comparePhase = "";
            compareVersion++;
          }
          renderKey = null;
          render();
        }, () => {
          if (request !== compareSequence || disposed) return;
          compareSnapshot = null;
          comparePhase = "failed";
          renderKey = null;
          render();
        });
      },
      previewNote(capability, text, button) {
        if (!current()) return;
        const body = controller.newSettingRequest(capability, "");
        body.payload = { text };
        controller.previewSetting(body, button, () => {
          if (!current() || disposed) return;
          // Text typed while the note was being saved is a new draft.
          map.clearDraft(capability.target.id, text);
          reload();
        });
      }
    };
    out.reload = () => current() && load(true);
    if (takeWords) out.ask = place => current() && ask(place);
    const now = (body, button, applied) => controller.sendNow(body, button, () => { if (current() && !disposed) applied?.(); });
    if (controller.sendNow && controller.newWorkRequest) {
      out.comment = (capability, text, button) => current() && now(controller.newWorkRequest(capability, { text }), button, () => map.returned());
      out.sync = (capability, value, button) => current() && now(controller.newWorkRequest(capability, { value }), button, reload);
      out.draft = (capability, button) => current() && now(controller.newWorkRequest(capability, {}), button, reload);
      out.finding = (capability, value, text, button) => {
        if (!current()) return;
        const body = controller.newSettingRequest(capability, "");
        body.payload = { value, text };
        now(body, button, reload);
      };
    }
    if (controller.review) {
      out.accept = event => current() && controller.review.accept(event);
      out.unblock = event => current() && controller.review.unblock(event);
    }
    out.review = (what, value) => {
      if (!current()) return;
      if (what === "bar") bar = value;
      tellReview(what, value);
    };
    if (typeof controller.openAccepted === "function") {
      out.openAccepted = (capability, button) => current() && controller.openAccepted(capability, button);
    }
    return out;
  }

  // Whether the page can take words for the Marshal now: the message box says it.
  function takesWords() {
    return !!takeWords && !!frame?.act && dock()?.getAttribute("data-takes-draft") === "true";
  }
  // Puts a place of the map into the message box and goes there. The owner adds
  // the words and sends it. text is the whole of it, label its short name.
  function ask({label, text}) {
    const doc = slots.map.ownerDocument, box = dock();
    if (!takesWords()) return;
    map.leave?.();
    // The box is hidden under this view. Opening the conversation can end this
    // instance, so nothing of it is used from here on.
    takeWords();
    if (box.hidden) return;
    const seen = field => !!field && !field.disabled && (typeof field.getClientRects !== "function" || field.getClientRects().length > 0);
    const note = doc.getElementById("console-auto-dock")?.querySelector("textarea");
    if (!seen(box.querySelector("textarea")) && seen(note)) {
      // During a goal in Auto this field stands in for the message box.
      note.value = note.value.trim() ? note.value.trimEnd() + "\n\n" + text : text;
      note.dispatchEvent(new Event("input", {bubbles: true}));
      note.focus();
      return;
    }
    box.dispatchEvent(new CustomEvent("marshal-draft", {detail: {text, label: "Architecture: " + label}}));
  }

  // The review's drawing listens to the page that shows it, never to Accept.
  function tellReview(what, value) {
    const view = reviewHost.querySelector?.("iframe");
    if (view?.reviewOrigin) view.contentWindow?.postMessage({ type: "marshal-board-review-do", do: what, value }, view.reviewOrigin);
  }

  function labelled(name) {
    return Array.from(slots.map.querySelectorAll("[aria-label]")).find(n => n.getAttribute("aria-label") === name);
  }

  function say(text) {
    notice.textContent = text;
    notice.hidden = !text;
  }

  // A link can name a component of another revision or one that was removed.
  function choose(anchor) {
    const found = map.select(anchor);
    say(found ? "" : notices.missing);
    return found;
  }

  // The review told something new: an answer, a builder, another draft.
  function reviewChanged() {
    deskVersion++;
    const digest = desk.state ? desk.state.revision + ":" + desk.state.digest : "";
    if (digest) draftDigest = digest;
    if (desk.draft && !snapshot || desk.draft && !desk.readOnly) say("");
    render();
  }

  function render() {
    if (!visible) return;
    const key = [viewDigest(frame), snapshotVersion, deskVersion, desk?.key, phase, refreshing, compareRef, comparePhase, compareVersion, JSON.stringify(accept), takesWords()].join("|");
    if (key === renderKey) return;
    renderKey = key;
    // A draft that waits is what the owner came for. A revision picked in the
    // history is shown instead of it.
    const drawing = draftingNote(frame);
    const draft = desk && !desk.readOnly ? desk.snapshot : null;
    // The accepted map of a review stands in where there is no other.
    const shown = draft && !snapshot?.selected ? draft : drawing && !snapshot?.selected ? null : snapshot || desk?.snapshot || null;
    const compare = compareRef ? { ref: compareRef, phase: comparePhase, snapshot: compareSnapshot } : null;
    map.update(frame, shown, { phase: drawing ? "drawing" : phase, note: drawing, accept, reviewOnly: !!desk?.bare && !desk.readOnly,
      refreshing, compare, canAsk: takesWords(), review: draft && { state: desk.state, rules: desk.rules }, desk });
  }

  // Follows the review that is open. Where only its page speaks of its Accept,
  // it is read again when that Accept is of another draft.
  function readDraft() {
    if (!desk) return;
    const digest = desk.key && accept ? accept.version + ":" + accept.digest : "";
    desk.follow(frame.review || null, visible);
    if (digest && draftDigest && digest !== draftDigest && !desk.door && frame.review?.key === desk.key) {
      draftDigest = digest;
      desk.tick();
    }
  }

  // An equal reply is not drawn again: the camera and the focus stay.
  function show(next) {
    refreshing = false;
    phase = next ? "" : phase === "loading" ? "none" : phase;
    if (JSON.stringify(next) !== JSON.stringify(snapshot)) {
      snapshot = next;
      snapshotVersion++;
    }
    selected = shownRevision(snapshot);
    render();
  }

  // Keeps what is drawn, and puts the revision choice back to it.
  function fail() {
    refreshing = false;
    pending = null;
    phase = "failed";
    selected = shownRevision(snapshot);
    // Also when the view is hidden now: the next opening draws it again.
    renderKey = null;
    render();
    say(notices.failed);
  }

  function load(explicit = false) {
    stale = false;
    const request = ++sequence;
    const [kind, revision] = selected ? selected.split(":") : [];
    const query = selected ? "?kind=" + encodeURIComponent(kind) + "&revision=" + encodeURIComponent(revision) : "";
    if (!snapshot || selected !== shownRevision(snapshot)) say(notices.loading);
    if (!snapshot) { phase = "loading"; render(); }
    else if (explicit) { refreshing = true; render(); }
    controller.get("/api/architecture" + query).then(r => {
      if (request !== sequence || disposed) return;
      if (r.code === 401) {
        pending = null;
        phase = "expired";
        show(null);
        say(notices.expired);
        return;
      }
      if (r.code === 204 && !selected) {
        pending = null;
        phase = "none";
        show(null);
        const accepted = acceptedCapability(frame);
        // The component itself names an accepted revision it cannot open.
        say(accepted && controller.openAccepted ? notices.acceptedMap :
          frame.architecture?.accepted ? "" : accepted ? notices.unavailable :
            // The review on this page says already what waits.
            frame.review && !frame.review.readOnly ? "" : notices.none);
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
        choose(anchor);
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
      compareSequence++;
      selected = "";
      compareRef = "";
      compareSnapshot = null;
      comparePhase = "";
      refreshing = false;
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
    if (view.accept !== undefined) accept = view.accept;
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
      if (wasVisible) map.leave?.();
      readDraft();
      if (leaving) slots.nav.querySelector('[aria-current="page"]')?.focus();
      return;
    }
    // Like the page, read again each time the view opens.
    if (!wasVisible || stale) load();
    readDraft();
    render();
    // A review that has just loaded says so with a new state of its Accept.
    if (bar) tellReview("bar", true);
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
    if (snapshot && visible) return choose(anchor);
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
    map.dispose?.();
    desk?.dispose();
    page.removeEventListener?.("keydown", onKey);
    page.removeEventListener?.("fullscreenchange", onScreen);
    sequence++;
    compareSequence++;
    compareRef = "";
    compareSnapshot = null;
    comparePhase = "";
    refreshing = false;
    pending = null;
    returnFocus = null;
    slots.nav.replaceChildren();
    slots.map.replaceChildren();
  }

  // Escape and the few keys of the map also work while nothing has the focus.
  const page = slots.map.ownerDocument;
  const onKey = event => { if (visible) map.keys?.(event); };
  const onScreen = () => map.screenChanged?.();
  page.addEventListener?.("keydown", onKey);
  page.addEventListener?.("fullscreenchange", onScreen);

  remount();
  return { update, activate, deepLink, reload, reviewHost, dispose };
}
