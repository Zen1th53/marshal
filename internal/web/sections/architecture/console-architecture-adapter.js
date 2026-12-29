// Binds the map to the page: it reads the map when its version has changed,
// carries each press to Marshal, and hands on the page's keys. Every press is
// one request and one answer.
import {engineName, modelName, levelName} from "./console-engines.js";

// Which marks the map shows, kept in this browser. It is only how the page looks.
function keptLayers() {
  try { return JSON.parse(localStorage.getItem("marshal-board-architecture-layers")); } catch (_) { return null; }
}
function keepLayers(layers) {
  try { localStorage.setItem("marshal-board-architecture-layers", JSON.stringify(layers)); } catch (_) { /* It holds for this page. */ }
}

const lookups = ["find", "uses", "search", "related", "overview", "lines"];

// slot: the element reserved by the shell.
// component: the module exports {architecture}.
// controller: {get(path), press(button, action, fields), feedback(kind, text),
//   chat()}, which opens the conversation
export function mountConsoleArchitecture(slot, component, controller) {
  const page = slot.ownerDocument;
  const breaks = page.createElement("div");
  breaks.className = "tree-breaks";
  const notice = page.createElement("p");
  notice.setAttribute("role", "status");
  notice.hidden = true;

  let map, frame = null, state = {}, offline = false, visible = false, disposed = false;
  let snapshot = null, count = 0, phase = "loading", read = -1, sequence = 0, refreshing = false;
  // An earlier revision that is looked at, and one that the map is compared with.
  let past = null, compared = null;
  let project, renderKey = null, told = "", pending = null, returnFocus = null, offered = "";

  const press = (button, action, fields) => controller.press(button, action, fields).then(d => {
    // The map on screen is not the one that Marshal has: show the new one first.
    if (d?.state === "changed") {
      controller.feedback("bad", d.text || "The map has changed meanwhile. Look at it again.");
      load(true);
      return null;
    }
    return d;
  });

  function selection(place) {
    const tree = frame.places?.tree;
    const run = tree?.Stale && tree.StaleRun && frame.places.work?.runs?.find(r => r.id === tree.StaleRun);
    const work = run ? {run: run.id, decision: run.decision} : {};
    return {...place, ...work, revision: snapshot.revision, digest: snapshot.digest};
  }

  // What the map can be asked for now. A thing that is not offered has no button.
  function actions() {
    const can = state.can || {}, out = {layers: keptLayers(), keepLayers, reload: () => { press(null, "reload"); load(true); }};
    if (can.earlier) {
      out.revision = value => { past = null; if (value) fetchRevision(value, found => { past = found; }); else render(); };
      out.compare = value => { compared = null; if (value) fetchRevision(value, found => { compared = found; }); else render(); };
      if (can.restore) out.restore = (number, button) => press(button, "restore", {revision: number}).then(d => { if (d && !disposed) { past = compared = null; render(); } });
    }
    if (can.point) out.ask = (place, button, draft) => press(button, "point", selection(place)).then(d => {
      if (!d || disposed) return;
      if (d.gone?.length) controller.feedback("bad", d.gone.length === 1 ? "One file of this place is not there any more." : d.gone.length + " files of this place are not there any more.");
      map.leave?.();
      controller.chat(draft);
      return true;
    });
    const hand = action => (place, button) => press(button, action, selection({parts: [], lines: [], ...place}));
    if (can.talk) out.talk = hand("talk");
    if (can.order) out.order = hand("order");
    if (can.accept) out.accept = event => press(event.currentTarget, "accept", {revision: snapshot.revision, digest: snapshot.digest});
    if (can.create) {
      out.draft = button => press(button, "create", {words: ""});
      out.comment = (words, button) => press(button, "create", {words}).then(d => { if (d && !disposed) map.returned(); });
    }
    if (can.create || can.readpart) {
      out.stop = button => press(button, "stop");
      out.saidSeen = button => press(button, "saidseen");
      out.answer = (question, choice, button) => press(button, "answer", {question, choice});
    }
    if (can.index) out.index = button => press(button, "index");
    if (can.conform) out.conform = button => press(button, "conform");
    // What happens in a part, who builds it, and how its problems stand.
    if (can.readpart) out.readPart = (id, name, button) => press(button, "readpart", {id, name});
    if (can.files) out.files = (id, own) => controller.get("/api/places/map?" + new URLSearchParams({what: "files", text: id, own: own ? "1" : ""})).then(r => r.ok ? r.d : null, () => null);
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
    const tree = page.createElement("div");
    tree.className = "tree-slot";
    slot.replaceChildren(tree, breaks, root, notice);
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
    const accepted = past?.snapshot ? [] : (frame.places?.work?.runs || []).filter(r => r.state === "accepted" && r.breaks?.length);
    const report = accepted.map(r => "Accepted tree break in “" + r.title + "”\n" + r.breaks.join("\n")).join("\n");
    if (breaks.textContent !== report) breaks.textContent = report;
    const job = state.drawing || null, running = job?.state === "running";
    const now = !state.ready ? "missing" : running ? "drawing" : offline && !snapshot ? "offline" : phase || (state.state === "loading" ? "loading" : state.state === "failed" ? "failed" : "");
    const named = who => who?.engine ? [engineName(who.engine), modelName(who.model), levelName(who.effort)].filter(Boolean).join(" · ") : "";
    // An offer that was put off stands in no way: it waits in the menu of the map.
    const tree = frame.places?.tree, later = !past && !offline && tree?.Offer?.Study && !tree.Offer.Show && !tree.Study && !tree.Running;
    const live = {
      study: later && controller.study ? {name: tree.Offer.Study, text: tree.Offer.Text, press: controller.study} : null,
      grow: !past && !offline && frame.places?.tree?.CanGrow && !frame.places.tree.Suggestion && !frame.places.tree.Running ? controller.grow : null,
      draws: named(running ? job.who : state.draws), reads: named(state.reads),
      phase: now, job, index: state.index || null, indexed: state.indexed, busy: state.busy, trouble: state.trouble,
      looks: state.can || {}, refreshing, talks: state.talks || {}, engines: Object.keys(frame.settings?.engines || {}).map(id => ({id, name: engineName(id), models: frame.settings.engines[id]?.model?.options || [], levels: frame.settings.engines[id]?.level?.options || []})),
      canAsk: !offline && !!state.can?.point && !!snapshot, compare: compared,
      accept: snapshot ? {revision: snapshot.revision, accepted: !!snapshot.accepted, pending: state.busy === "accept"} : null
    };
    // How far a drawing or a reading is stands over the map. The map itself is
    // not drawn anew for it, so that a frame can be drawn on it meanwhile.
    const still = {...live, grow: !!live.grow, study: live.study?.name, talks: null, job: [job?.state, job?.part], index: null, compare: compared && [compared.ref, compared.phase]}, key = JSON.stringify([count, snapshot ? still : live, report, offline, past && [past.ref, past.phase]]), news = JSON.stringify([job, live.index, live.talks]);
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
    // What was accepted against the rules of the tree is a problem of the project, whose part nobody tells.
    if (snapshot && accepted.length) {
      const taken = accepted.flatMap(r => r.breaks.map(text => ({title: text, severity: "warning", status: "open", evidence: "Accepted with “" + r.title + "”"})));
      shown = {...shown, findings: {...shown.findings, "": [...shown.findings?.[""] || [], ...taken]}};
    }
    // Looking back: nothing on an earlier map can be asked about or changed.
    if (snapshot && past?.snapshot) {
      shown = {...past.snapshot, proposal: undefined, revisions: snapshot.revisions, now: snapshot.revision, selected: {kind: "THEN", revision: past.snapshot.revision}};
      live.accept = null;
      live.canAsk = false;
      live.compare = null;
    }
    // While something runs that asks for the whole place, an old map stays.
    map.update({folder: project, architecture: snapshot ? {accepted: !!snapshot.accepted, revision: snapshot.revision} : null}, shown, live);
  }

  function labelled(name) {
    return [...slot.querySelectorAll("[aria-label]")].find(n => n.getAttribute("aria-label") === name);
  }

  function update(next, view = {}) {
    if (disposed || !next) return;
    frame = next;
    state = next.places?.map || {};
    offline = !!view.offline;
    const id = next.folder || "", can = JSON.stringify(state.can || {});
    if (project !== id || can !== offered) {
      if (project !== id) { snapshot = past = compared = null; count++; read = -1; phase = "loading"; }
      project = id;
      offered = can;
      remount();
    }
    const wasVisible = visible;
    visible = view.current === "architecture";
    // Leaving with the focus inside: it goes to the view that opened, and back here later.
    const leaving = wasVisible && !visible && slot.contains(page.activeElement);
    if (leaving) returnFocus = page.activeElement.getAttribute("aria-label");
    slot.hidden = !visible;
    if (!visible) {
      if (wasVisible) map.leave?.();
      return;
    }
    if (state.ready && read !== state.version) load();
    render();
    if (returnFocus && pending === null) labelled(returnFocus)?.focus();
    returnFocus = null;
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
    slot.replaceChildren();
  }

  remount();
  return {update, deepLink, reload, dispose};
}
