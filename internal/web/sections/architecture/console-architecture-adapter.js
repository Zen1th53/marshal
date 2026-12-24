// Binds the map to the page: it reads the map when its version has changed,
// carries each press to Marshal, and hands on the page's keys. Every press is
// one request and one answer.
import {engineName, modelName, levelName} from "./console-engines.js";

export const ADVANCED_VIEWS = Object.freeze(["chat", "architecture", "logs", "tasks", "reviews", "limits", "host", "settings"]);

// Which marks the map shows, kept in this browser. It is only how the page looks.
function keptLayers() {
  try { return JSON.parse(localStorage.getItem("marshal-board-architecture-layers")); } catch (_) { return null; }
}
function keepLayers(layers) {
  try { localStorage.setItem("marshal-board-architecture-layers", JSON.stringify(layers)); } catch (_) { /* It holds for this page. */ }
}

const lookups = ["find", "uses", "search", "related", "overview", "lines"];

// slots: {nav, map} elements reserved by the shell.
// component: the module exports {advancedNavigation, architecture}.
// controller: {get(path), press(button, action, fields), feedback(kind, text),
//   open: {chat, architecture, ...}}
export function mountConsoleArchitecture(slots, component, controller) {
  const open = Object.create(null);
  for (const id of ADVANCED_VIEWS) if (typeof controller.open?.[id] === "function") open[id] = () => controller.open[id]();
  const page = slots.map.ownerDocument, nav = component.advancedNavigation(slots.nav, open), reviewHost = page.createElement("div");
  const notice = page.createElement("p");
  notice.setAttribute("role", "status");
  notice.hidden = true;

  let map, frame = null, state = {}, offline = false, visible = false, disposed = false;
  let snapshot = null, count = 0, phase = "loading", read = -1, sequence = 0, refreshing = false;
  // An earlier revision that is looked at, and one that the map is compared with.
  let past = null, compared = null;
  let project, navKey = null, renderKey = null, told = "", pending = null, returnFocus = null, offered = "";

  const press = (button, action, fields) => controller.press(button, action, fields).then(d => {
    // The map on screen is not the one that Marshal has: show the new one first.
    if (d?.state === "changed") {
      controller.feedback("bad", d.text || "The map has changed meanwhile. Look at it again.");
      load(true);
      return null;
    }
    return d;
  });

  // What the map can be asked for now. A thing that is not offered has no button.
  function actions() {
    const can = state.can || {}, out = {layers: keptLayers(), keepLayers, reload: () => { press(null, "reload"); load(true); }};
    if (can.earlier) {
      out.revision = value => { past = null; if (value) fetchRevision(value, found => { past = found; }); else render(); };
      out.compare = value => { compared = null; if (value) fetchRevision(value, found => { compared = found; }); else render(); };
      if (can.restore) out.restore = (number, button) => press(button, "restore", {revision: number}).then(d => { if (d && !disposed) { past = compared = null; render(); } });
    }
    if (can.point) out.ask = (place, button) => press(button, "point", {...place, revision: snapshot.revision, digest: snapshot.digest}).then(d => {
      if (!d || disposed) return;
      if (d.gone?.length) controller.feedback("bad", d.gone.length === 1 ? "One file of this place is not there any more." : d.gone.length + " files of this place are not there any more.");
      map.leave?.();
      open.chat?.();
    });
    const hand = action => (place, button) => press(button, action, {parts: [], lines: [], ...place, revision: snapshot.revision, digest: snapshot.digest});
    if (can.talk) out.talk = hand("talk");
    if (can.order) out.order = hand("order");
    if (can.accept) out.accept = event => press(event.currentTarget, "accept", {revision: snapshot.revision, digest: snapshot.digest});
    if (can.create) {
      out.draft = button => press(button, "create", {words: ""});
      out.comment = (words, button) => press(button, "create", {words}).then(d => { if (d && !disposed) map.returned(); });
    }
    if (can.create || can.readpart) {
      out.stop = button => press(button, "stop");
      out.answer = (question, choice, button) => press(button, "answer", {question, choice});
    }
    if (can.index) out.index = button => press(button, "index");
    if (can.conform) out.conform = button => press(button, "conform");
    // What happens in a part, who builds it, and how its problems stand.
    if (can.readpart) out.readPart = (id, name, button) => press(button, "readpart", {id, name});
    if (can.inside) out.inside = id => controller.get("/api/places/map?" + new URLSearchParams({what: "inside", text: id})).then(r => r.ok ? r.d : null, () => null);
    if (can.builder) out.builder = (id, who, button) => press(button, "builder", {id, ...who});
    if (can.plan) out.plan = (id, on, button) => press(button, "plan", {id, on});
    if (lookups.some(id => id !== "lines" && can[id])) out.look = fields => controller.get("/api/places/map?" + new URLSearchParams(fields)).then(r => r.ok ? r.d : {text: r.d?.text});
    return out;
  }
  // The phase is "loading" until it is there; a later wish makes it go nowhere.
  function fetchRevision(value, keep) {
    const mine = {ref: value, phase: "loading"};
    keep(mine);
    render();
    controller.get("/api/places/map?what=revision&number=" + value.split(":")[1]).then(r => r.ok && r.d?.map, () => null).then(d => {
      if (disposed) return;
      mine.phase = d ? "" : "failed";
      mine.snapshot = d;
      if (mine === past && !d) {
        past = null;
        controller.feedback("bad", "This revision could not be read.");
      }
      if (mine === past || mine === compared || !d) render();
    });
  }
  function remount() {
    if (map) map.dispose();
    const root = page.createElement("div");
    map = component.architecture(root, actions());
    slots.map.replaceChildren(root, notice);
    renderKey = null;
  }

  function say(text) {
    notice.textContent = text;
    notice.hidden = !text;
  }
  function choose(anchor) {
    if (past) { past = null; render(); }
    const found = map.select(anchor);
    say(found ? "" : "This place is not on the map any more.");
    return found;
  }

  function load(explicit = false) {
    const request = ++sequence;
    read = state.version ?? 0;
    if (explicit && snapshot) { refreshing = true; render(); }
    controller.get("/api/architecture").then(r => {
      if (request !== sequence || disposed) return;
      refreshing = false;
      if (r.code === 401) return fail("expired");
      if (r.code === 204) show(null);
      else if (r.ok && r.d?.layouts) show(r.d);
      else fail("failed");
    }, () => { if (request === sequence && !disposed) { refreshing = false; fail("failed"); } });
  }
  function fail(why) {
    phase = why;
    // It is asked for again when the map changes, or with Try again.
    if (snapshot) say(why === "expired" ? "This page is signed out." : "The map could not be read again. This is the last one that was.");
    render();
  }
  // An equal reply is not drawn again: the camera and the focus stay.
  function show(next) {
    say("");
    phase = "";
    if (JSON.stringify(next) !== JSON.stringify(snapshot)) { snapshot = next; count++; }
    render();
    if (pending !== null && snapshot && visible) {
      const anchor = pending;
      pending = null;
      choose(anchor);
    }
  }

  function render() {
    if (!visible || !frame) return;
    const job = state.drawing || null, running = job?.state === "running";
    const now = !state.ready ? "missing" : running ? "drawing" : offline && !snapshot ? "offline" : phase || (state.state === "loading" ? "loading" : state.state === "failed" ? "failed" : "");
    const named = who => who?.engine ? [engineName(who.engine), modelName(who.model), levelName(who.effort)].filter(Boolean).join(" · ") : "";
    const live = {
      draws: named(running ? job.who : state.draws), reads: named(state.reads),
      phase: now, job, index: state.index || null, indexed: state.indexed, busy: state.busy, trouble: state.trouble,
      looks: state.can || {}, refreshing, talks: state.talks || {}, engines: Object.keys(frame.settings?.engines || {}).map(id => ({id, name: engineName(id), models: frame.settings.engines[id]?.model?.options || [], levels: frame.settings.engines[id]?.level?.options || []})),
      canAsk: !offline && !!state.can?.point && !!snapshot, compare: compared, review: null, desk: null,
      accept: snapshot ? {revision: snapshot.revision, accepted: !!snapshot.accepted, pending: state.busy === "accept", blocked: false, reason: ""} : null
    };
    // How far a drawing or a reading is stands over the map. The map itself is
    // not drawn anew for it, so that a frame can be drawn on it meanwhile.
    const still = {...live, talks: null, job: [job?.state, job?.part], index: null, compare: compared && [compared.ref, compared.phase]}, key = JSON.stringify([count, snapshot ? still : live, offline, past && [past.ref, past.phase]]), news = JSON.stringify([job, live.index, live.talks]);
    if (key === renderKey) {
      if (news !== told) { told = news; map.tell(live); }
      return;
    }
    renderKey = key;
    told = news;
    let shown = snapshot;
    if (snapshot?.conform) {
      const c = snapshot.conform, some = (n, one, many) => n + " " + (n === 1 ? one : many);
      shown = {...snapshot, notice: "Compared with the code" + (c.made ? " on " + new Date(c.made).toLocaleString(undefined, {month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hourCycle: "h23"}) : "") + ": " + [c.differences ? some(c.differences, "difference", "differences") : c.matches ? "it is as drawn" : "no difference was found", c.unknown && some(c.unknown, "place", "places") + " could not be checked"].filter(Boolean).join(", ") + "." + (c.old ? " The code or the map has changed since then." : "")};
    }
    // Looking back: nothing on an earlier map can be asked about or changed.
    if (snapshot && past?.snapshot) {
      shown = {...past.snapshot, proposal: undefined, revisions: snapshot.revisions, now: snapshot.revision, selected: {kind: "THEN", revision: past.snapshot.revision}};
      live.accept = null;
      live.canAsk = false;
      live.compare = null;
    }
    // While something runs that asks for the whole place, an old map stays.
    map.update({settingsActions: {projectId: project, capabilities: []}, architecture: snapshot ? {accepted: !!snapshot.accepted, revision: snapshot.revision} : null}, shown, live);
  }

  function labelled(name) {
    return [...slots.map.querySelectorAll("[aria-label]")].find(n => n.getAttribute("aria-label") === name);
  }

  function update(next, view = {}) {
    if (disposed || !next) return;
    frame = next;
    state = next.places?.map || {};
    offline = !!view.offline;
    const id = next.settingsActions?.projectId || "", can = JSON.stringify(state.can || {});
    if (project !== id || can !== offered) {
      if (project !== id) { snapshot = past = compared = null; count++; read = -1; phase = "loading"; }
      project = id;
      offered = can;
      remount();
    }
    const advanced = view.advanced ?? next.settingsActions?.console?.preference?.advanced === true, current = view.current, wasVisible = visible;
    visible = current === "architecture";
    // Leaving with the focus inside: it goes to the view that opened, and back here later.
    const leaving = wasVisible && !visible && slots.map.contains(page.activeElement);
    if (leaving) returnFocus = page.activeElement.getAttribute("aria-label");
    slots.map.hidden = !visible;
    const key = JSON.stringify([advanced, current || "", view.filter || ""]);
    if (key !== navKey) {
      navKey = key;
      nav.update({advanced, current, filter: view.filter || ""});
    }
    if (!visible) {
      if (wasVisible) map.leave?.();
      if (leaving) slots.nav.querySelector('[aria-current="page"]')?.focus();
      return;
    }
    if (state.ready && read !== state.version) load();
    render();
    if (returnFocus && pending === null) labelled(returnFocus)?.focus();
    returnFocus = null;
  }

  function activate(id) {
    return !disposed && ADVANCED_VIEWS.includes(id) && nav.activate(id);
  }

  // #arch-<id> opens one place. Before the map is there the place is kept.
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
    read = -1;
    if (visible && state.ready) load();
  }

  // Escape and the few keys of the map also work while nothing has the focus.
  const onKey = event => { if (visible) map.keys?.(event); };
  const onScreen = () => map.screenChanged?.();
  page.addEventListener("keydown", onKey);
  page.addEventListener("fullscreenchange", onScreen);

  function dispose() {
    if (disposed) return;
    disposed = true;
    sequence++;
    map.dispose();
    page.removeEventListener("keydown", onKey);
    page.removeEventListener("fullscreenchange", onScreen);
    slots.nav.replaceChildren();
    slots.map.replaceChildren();
  }

  remount();
  return {update, activate, deepLink, reload, reviewHost, dispose};
}
