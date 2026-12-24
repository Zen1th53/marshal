// Mount in dedicated Console slots. The controller owns routes, the composer,
// the live review (including its private handoff), previews and receipts.
function element(tag, text, attrs = {}, svg = false) {
  const node = svg ? document.createElementNS("http://www.w3.org/2000/svg", tag) : document.createElement(tag);
  if (text != null) node.textContent = text;
  for (const [key, value] of Object.entries(attrs)) node.setAttribute(key, value);
  return node;
}
const shape = (tag, attrs, text) => element(tag, text, attrs, true);

function button(label, click, attrs) {
  const node = element("button", label, { type: "button", ...attrs });
  node.onclick = click;
  return node;
}

const views = ["Chat", "Architecture", "Logs", "Tasks", "Reviews", "Limits", "Host", "Settings"];

// Supply only supported view callbacks. Shortcut and filtered-menu callers
// use the same activate function as the visible buttons.
export function advancedNavigation(root, open) {
  const nav = element("nav", null, { class: "ca-nav", "aria-label": "Advanced" });
  root.replaceChildren(nav);
  let choices = new Map();

  function activate(id) {
    if (!choices.has(id) || typeof open[id] !== "function") return false;
    open[id]();
    return true;
  }

  function update({ advanced, current, filter = "" }) {
    const focused = [...choices].find(([, item]) => item === document.activeElement);
    choices = new Map();
    nav.replaceChildren();
    nav.hidden = !advanced;
    if (!advanced) return;
    const query = filter.trim().toLowerCase();
    for (const label of views) {
      const id = label.toLowerCase();
      if (!id.includes(query) || typeof open[id] !== "function") continue;
      const item = button(label, () => activate(id));
      item.onfocus = () => rove(item);
      if (current === id) item.setAttribute("aria-current", "page");
      item.onkeydown = event => {
        if (event.ctrlKey || event.metaKey || event.altKey || event.shiftKey) return;
        const items = [...choices.values()];
        const index = items.indexOf(item);
        const next = { Home: 0, End: items.length - 1, ArrowLeft: index - 1, ArrowRight: index + 1 }[event.key];
        if (!Number.isInteger(next) || !items[next]) return;
        event.preventDefault();
        event.stopPropagation();
        rove(items[next]);
        items[next].focus();
      };
      choices.set(id, item);
      nav.append(item);
    }
    if (!query) {
      const unavailable = element("span", "Security ", {
        class: "ca-unavailable", role: "note", "aria-disabled": "true", "aria-label": "Security, unavailable, soon"
      });
      unavailable.append(element("small", "soon"));
      nav.append(unavailable);
    }
    const stop = choices.get(focused?.[0]) || choices.get(current) || choices.values().next().value;
    rove(stop);
    if (focused) stop?.focus();
  }

  function rove(stop) {
    for (const item of choices.values()) item.tabIndex = item === stop ? 0 : -1;
  }
  return { update, activate };
}

// ---- the camera
// SVG user units are the stored layout coordinates. Fit uses the browser's
// default centered aspect ratio. A move glides when the browser can draw
// frames and the reader has not asked for calm.
const calm = () => typeof matchMedia !== "function" || typeof requestAnimationFrame !== "function" ||
  matchMedia("(prefers-reduced-motion:reduce)").matches;

function camera(canvas, layout, moved) {
  const pad = 28;
  const width = layout.width + pad, height = layout.height + pad;
  let x, y, zoom, drag, glide = 0;
  const bound = (n, extent) => Math.max(0, Math.min(extent, n));
  function paint(cx, cy, z) {
    const w = width / z, h = height / z;
    canvas.setAttribute("viewBox", [cx - w / 2, cy - h / 2, w, h].join(" "));
    moved?.({ x: cx - w / 2, y: cy - h / 2, width: w, height: h, zoom: z });
  }
  function move(cx, cy, z = zoom, soft = false) {
    const from = { x, y, zoom };
    x = bound(cx, layout.width);
    y = bound(cy, layout.height);
    zoom = z;
    const run = ++glide;
    if (!soft || from.zoom === undefined || calm()) return paint(x, y, zoom);
    const start = performance.now(), to = { x, y, zoom };
    (function step(now) {
      if (run !== glide) return;
      const t = Math.min(1, Math.max(0, now - start) / 320), e = 1 - (1 - t) ** 4;
      paint(from.x + (to.x - from.x) * e, from.y + (to.y - from.y) * e, from.zoom * (to.zoom / from.zoom) ** e);
      if (t < 1) requestAnimationFrame(step);
    })(start);
  }
  const fit = soft => move(layout.width / 2, layout.height / 2, 1, soft);
  function actual(soft = false) {
    const box = canvas.getBoundingClientRect();
    if (!box.width || !box.height) return fit(soft);
    const next = Math.max(0.5, Math.min(16, Math.max(width / box.width, height / box.height)));
    move(x, y, next, soft);
  }
  function scale(factor, dx = 0, dy = 0, soft = false) {
    const next = Math.max(0.5, Math.min(16, zoom * factor));
    move(x + dx * (1 - zoom / next), y + dy * (1 - zoom / next), next, soft);
  }
  const units = box => Math.max(width / box.width, height / box.height) / zoom;
  // The wheel scrolls the page. A pinch, or the wheel with Ctrl or Command, zooms.
  canvas.onwheel = event => {
    const box = canvas.getBoundingClientRect();
    if (!(event.ctrlKey || event.metaKey) || !box.width || !box.height || !event.deltaY) return;
    event.preventDefault();
    scale(Math.exp(-Math.max(-60, Math.min(60, event.deltaY)) / 200),
      (event.clientX - box.left - box.width / 2) * units(box),
      (event.clientY - box.top - box.height / 2) * units(box));
  };
  canvas.onpointerdown = event => {
    if (event.button || event.target !== canvas) return;
    const box = canvas.getBoundingClientRect();
    if (!box.width || !box.height) return;
    canvas.setPointerCapture(event.pointerId);
    drag = { id: event.pointerId, x, y, left: event.clientX, top: event.clientY, units: units(box) };
  };
  canvas.onpointermove = event => {
    if (!drag || event.pointerId !== drag.id) return;
    move(drag.x - (event.clientX - drag.left) * drag.units, drag.y - (event.clientY - drag.top) * drag.units);
  };
  canvas.onpointerup = canvas.onpointercancel = canvas.onlostpointercapture = event => {
    if (drag?.id === event.pointerId) drag = null;
  };
  canvas.onkeydown = event => {
    if (event.ctrlKey || event.metaKey || event.altKey) return;
    switch (event.key) {
      case "ArrowLeft": move(x - width / zoom / 8, y); break;
      case "ArrowRight": move(x + width / zoom / 8, y); break;
      case "ArrowUp": move(x, y - height / zoom / 8); break;
      case "ArrowDown": move(x, y + height / zoom / 8); break;
      case "+": case "=": scale(1.25); break;
      case "-": scale(0.8); break;
      case "Home": case "0": fit(); break;
      case "1": actual(); break;
      default: return;
    }
    event.preventDefault();
    event.stopPropagation();
  };
  fit();
  return { fit, actual, scale, layout, move, position: () => ({ x, y, zoom }),
    restore(position) { move(position.x, position.y, position.zoom); },
    // Opens a drawing no smaller than can be read: from its first part when
    // the whole of it would not fit.
    open(least) {
      const box = canvas.getBoundingClientRect(), whole = Math.min(box.width / width, box.height / height);
      if (!(whole > 0) || whole >= least || !layout.nodes.length) return;
      const z = Math.min(16, least / whole), first = layout.nodes.reduce((a, b) => b.x < a.x ? b : a);
      move(first.x - pad / 2 + box.width / least / 2, first.y + first.height / 2, z);
    },
    // side is how much of the right edge is covered, in pixels.
    reveal(node, soft, side = 0) {
      const box = canvas.getBoundingClientRect(), covered = side && box.width > 900 ? side * units(box) : 0;
      const cx = node.x + node.width / 2, cy = node.y + node.height / 2;
      const half = covered ? box.width * units(box) / 2 : width / zoom / 2;
      if (cx - node.width / 2 < x - half || cx + node.width / 2 > x + half - covered ||
          Math.abs(cy - y) + node.height / 2 > height / zoom / 2) move(cx + covered / 2, cy, zoom, soft);
    }
  };
}

// The stored corners of a connection, drawn as one soft line.
function softPath(points) {
  const r = 12, out = ["M" + points[0].join(" ")];
  for (let i = 1; i < points.length; i++) {
    const [x, y] = points[i], next = points[i + 1], last = points[i - 1];
    if (!next) { out.push("L" + x + " " + y); break; }
    const near = (to) => {
      const length = Math.hypot(to[0] - x, to[1] - y) || 1, d = Math.min(r, length / 2);
      return (x + (to[0] - x) * d / length) + " " + (y + (to[1] - y) * d / length);
    };
    out.push("L" + near(last) + "Q" + x + " " + y + " " + near(next));
  }
  return out.join("");
}

function edgeMidpoint(points) {
  if (!points || points.length < 2) return null;
  let best = null, length = -1;
  for (let i = 1; i < points.length; i++) {
    const a = points[i - 1], b = points[i], size = Math.hypot(b[0] - a[0], b[1] - a[1]);
    if (size > length) { length = size; best = [(a[0] + b[0]) / 2, (a[1] + b[1]) / 2]; }
  }
  return best;
}

const count = (n, one, many = one + "s") => n + " " + (n === 1 ? one : many);
const severities = ["error", "warning", "info"];
const statuses = ["open", "planned", "fixing", "fixed", "verified"];
const functionStatuses = ["works", "partial", "stub", "dead", "unknown"];
const accessWords = { R: "read", W: "write", X: "execute" };
const revisionName = ref => (ref.kind === "THEN" ? "Before · revision " : "Now · revision ") + ref.revision;
const isTestFile = path => /(?:^|\/)(?:tests?|__tests__|testdata)\/|[_.-](?:test|spec)\.[a-z0-9]+$/i.test(path);
const refLabel = key => {
  const [kind, rev] = String(key || "").split(":");
  return rev ? revisionName({ kind, revision: Number(rev) }) : String(key || "");
};
const accessLong = letters => String(letters || "").split("").map(x => accessWords[x] || x).join(", ");

function revisionOfferText(offer) {
  const does = [
    offer.unused ? "drops " + count(offer.unused, "dependency", "dependencies") + " no import uses any more" : "",
    offer.emptied ? "removes " + count(offer.emptied, "part") + " with no source file left" : "",
    offer.unowned ? "adds parts for " + count(offer.unowned, "source file") + " no part owns" : "",
    offer.anchors ? "marks " + count(offer.anchors, "cited place that is gone", "cited places that are gone") + " for review" : ""
  ].filter(Boolean);
  let text = offer.adoption
    ? "Marshal can write the revision that holds this architecture to exact ownership, from the code and with no model."
    : "Marshal can write the next revision from the code" + (does.length ? ": " + does.join(", ") : "") + ".";
  if (offer.new_uses) text += " " + count(offer.new_uses, "new use is", "new uses are") + " not allowed yet; allow " + (offer.new_uses === 1 ? "it" : "them") + " only if the code needs them.";
  return text + " Nothing changes until you accept it.";
}

function diffSnapshots(before, now) {
  const partChanges = {}, edgeChanges = {};
  const addedParts = [], removedParts = [], changedParts = [];
  const addedEdges = [], removedEdges = [], changedEdges = [];
  const beforeParts = before?.parts || {}, nowParts = now?.parts || {};
  for (const id of Object.keys(nowParts).sort()) {
    if (!beforeParts[id]) {
      partChanges[id] = "new";
      addedParts.push({ id, after: nowParts[id] });
    } else {
      const a = beforeParts[id], b = nowParts[id];
      const diffs = [];
      if ((a.purpose || "") !== (b.purpose || "")) diffs.push({ field: "Purpose", before: a.purpose || "—", after: b.purpose || "—" });
      if ((a.parent || "") !== (b.parent || "")) diffs.push({ field: "Area", before: a.parent || "top level", after: b.parent || "top level" });
      if ((a.kind || "") !== (b.kind || "")) diffs.push({ field: "Kind", before: a.kind || "—", after: b.kind || "—" });
      const fa = (a.files || []).join("\n"), fb = (b.files || []).join("\n");
      if (fa !== fb) diffs.push({ field: "Files", before: count((a.files || []).length, "file"), after: count((b.files || []).length, "file") });
      if (diffs.length) {
        partChanges[id] = "changed";
        changedParts.push({ id, before: a, after: b, diffs });
      }
    }
  }
  for (const id of Object.keys(beforeParts).sort()) {
    if (!nowParts[id]) {
      partChanges[id] = "removed";
      removedParts.push({ id, before: beforeParts[id] });
    }
  }
  const beforeEdges = before?.connections || {}, nowEdges = now?.connections || {};
  for (const id of Object.keys(nowEdges).sort()) {
    if (!beforeEdges[id]) {
      edgeChanges[id] = "new";
      addedEdges.push({ id, after: nowEdges[id] });
    } else {
      const a = beforeEdges[id], b = nowEdges[id];
      if ((a.from || "") !== (b.from || "") || (a.to || "") !== (b.to || "") ||
          (a.carries || "") !== (b.carries || "") || (a.protocol || "") !== (b.protocol || "") ||
          (a.access || "") !== (b.access || "") || (a.origin || "") !== (b.origin || "")) {
        edgeChanges[id] = "changed";
        changedEdges.push({ id, before: a, after: b });
      }
    }
  }
  for (const id of Object.keys(beforeEdges).sort()) {
    if (!nowEdges[id]) {
      edgeChanges[id] = "removed";
      removedEdges.push({ id, before: beforeEdges[id] });
    }
  }
  const collectFindings = snap => {
    const out = new Map();
    for (const list of [...Object.values(snap?.findings || {}), ...Object.values(snap?.areas || {})]) {
      for (const f of list) out.set(f.id || f.title, f);
    }
    return out;
  };
  const bf = collectFindings(before), nf = collectFindings(now);
  const newFindings = [...nf.entries()].filter(([k]) => !bf.has(k)).map(([, f]) => f);
  const goneFindings = [...bf.entries()].filter(([k]) => !nf.has(k)).map(([, f]) => f);
  return { partChanges, edgeChanges, addedParts, removedParts, changedParts, addedEdges, removedEdges, changedEdges, newFindings, goneFindings };
}

// The review's own proposal in the shape the map draws. Its layouts, parts
// and changes are what the review page shows.
export function proposalSnapshot(state) {
  const parts = {}, connections = {}, changes = {};
  const inside = new Set(state.architecture.components.map(c => c.parent).filter(Boolean));
  const compiled = !!state.architecture.compiled;
  for (const c of state.architecture.components) {
    parts[c.id] = {
      kind: inside.has(c.id) ? "area" : c.technology || "component",
      purpose: c.responsibility, files: c.files, parent: c.parent,
      compiled: c.compiled ?? compiled, source_files: c.source_files || 0,
      tests: c.tests
    };
    if (["new", "changed", "removed"].includes(c.change)) changes[c.id] = c.change;
  }
  for (const c of state.architecture.connections) {
    connections[c.id] = {
      from: c.source, to: c.target, carries: c.label, protocol: c.protocol,
      access: c.access, origin: c.origin, imports: c.imports, stated: c.stated
    };
    if (["new", "changed", "removed"].includes(c.change)) changes[c.id] = c.change;
  }
  for (const id of state.changes?.components || []) if (!changes[id]) changes[id] = "changed";
  for (const id of state.changes?.connections || []) if (!changes[id]) changes[id] = "changed";
  return {
    title: state.architecture.title, purpose: state.architecture.purpose, notice: "",
    layouts: state.layouts, parts, connections, changes,
    proposal: {
      revision: state.architecture.source_contract?.revision || state.revision,
      base_revision: state.base_revision ?? state.architecture.base_revision,
      since: state.changes?.since
    }
  };
}

let diagramNumber = 0;

// One instance per project. Call update(frame, snapshot, live) after each
// read; snapshot is null for a missing workspace. live is what the page knows
// beside it: {phase, review: {state, rules}, accept, refreshing, compare}. The
// page's embedded review stays mounted in reviewHost and opens on demand.
export function architecture(root, actions = {}) {
  const panel = element("section", null, { class: "ca-panel", "aria-label": "Architecture" });
  const reviewHost = element("div", null, { class: "ca-review" });
  const head = element("header", null, { class: "ca-head" });
  const title = element("h1", "Architecture", { class: "ca-title" });
  const line = element("p", null, { class: "ca-line" });
  const words = element("div", null, { class: "ca-words" });
  const verdict = element("div", null, { class: "ca-verdict" });
  words.append(title, line);
  head.append(words, verdict);
  const bands = element("div", null, { class: "ca-bands" }), chosen = element("div", null, { class: "ca-bands ca-chosen" });
  const controls = element("div", null, { class: "ca-controls" });
  const graph = element("div", null, { class: "ca-graph" });
  panel.append(controls, chosen, graph);
  root.replaceChildren(head, bands, panel, reviewHost);
  root.setAttribute("class", "ca-root");
  root.setAttribute("data-review", "none");
  const arrow = "ca-arrow-" + ++diagramNumber;
  const drafts = new Map();
  const expandedFiles = new Set();
  const showClosedFindings = new Set();
  let snapshot, caps, readOnly, view, selected, inspector, lens, canvas, lastFrame, live = {};
  let past = []; // a past revision comes without the list of the others
  let nodes = new Map(), elements = new Map(), diagrams = new Map(), lines = [];
  let focusOn = "", query = "", results, opened = "", returning = false, returnText = "", returnAbout = "", drawn, full = false, finder, slides = false;
  let picked = "", logic = "", mode = "parts"; // mode: "parts" | "logic" | "hybrid"
  let severity = "", kindFilter = "", statusFilter = "", allConnections = true;
  let sideTab = ""; // "" | "info" | "compare" | "area:<id>"
  let lastCompareRef = "", compareDiff = null;

  const layouts = () => Object.keys(snapshot?.layouts || {}).filter(id => snapshot.layouts[id].nodes?.length).sort();
  const logicViews = () => Object.keys(snapshot?.logic?.layouts || {}).filter(id => snapshot.logic.layouts[id].nodes?.length).sort();
  // A step or a connection by the name a person reads.
  const nameOf = id => logic && snapshot.logic.labels?.[id] || id;
  const ends = id => logic ? snapshot.logic.ends?.[id] && { from: snapshot.logic.ends[id][0], to: snapshot.logic.ends[id][1] } : snapshot.connections?.[id];
  const areaView = id => snapshot.layouts?.["sub:" + id]?.nodes?.length ? "sub:" + id : "";
  const cap = (op, id) => caps.find(c => c.op === op && (id === undefined || c.target.id === id));
  const logicLinksOf = id => (snapshot?.logic?.links?.[id] || []).filter(name => logicViews().includes(name));
  const reviewComments = () => Array.isArray(live.review?.state?.comments) ? live.review.state.comments : [];
  const commentsFor = id => reviewComments().filter(c => c && (c.target?.id === id || c.target?.component_ids?.includes(id) || c.target?.connection_ids?.includes(id)));

  function changeOf(id) {
    if (compareDiff) return compareDiff.partChanges[id] || compareDiff.edgeChanges[id] || "";
    // What was new in a draft is the map itself once it is accepted.
    if (live.accept?.accepted && snapshot?.proposal) return "";
    if (snapshot?.changes) return snapshot.changes[id] || "";
    const since = elements.get(id)?.changed_revision || 0;
    // The first map of a project has nothing to compare with: none of it changed.
    if (since > 1 && since === snapshot?.records?.revision) return "changed";
    return "";
  }
  const changedParts = () => [...diagrams.keys()].filter(changeOf);

  // Raw deduped findings of a part (and for an area those of everything inside it).
  function rawFindingsOf(id) {
    const seen = new Map();
    for (const f of [...(snapshot?.findings?.[id] || []), ...(areaView(id) ? snapshot?.areas?.[id] || [] : [])]) {
      seen.set(f.id || f.title, f);
    }
    return [...seen.values()];
  }
  function matchesFinding(f) {
    if (kindFilter === "functions") return false;
    if (severity && f.severity !== severity) return false;
    if (statusFilter) return statuses.includes(statusFilter) && f.status === statusFilter;
    return !["fixed", "verified"].includes(f.status);
  }
  function problemsOf(id) {
    return rawFindingsOf(id).filter(matchesFinding);
  }
  function allRawFindings() {
    const seen = new Map();
    for (const [place, list] of [...Object.entries(snapshot?.findings || {}), ...Object.entries(snapshot?.areas || {})]) {
      for (const f of list) {
        const key = f.id || f.title;
        if (!seen.has(key) || !diagrams.has(seen.get(key).place)) seen.set(key, { f, place });
      }
    }
    return [...seen.values()];
  }
  function allProblems() {
    return allRawFindings().filter(({ f }) => matchesFinding(f));
  }
  function functionsOf(id) {
    if (kindFilter === "problems" || focusOn === "problems" || severity) return [];
    return (snapshot?.functions?.[id] || []).filter(f => !statusFilter || (functionStatuses.includes(statusFilter) && f.status === statusFilter));
  }
  function allFunctions() {
    const out = [];
    for (const [place, list] of Object.entries(snapshot?.functions || {})) {
      for (const f of list) {
        if (!statusFilter || (functionStatuses.includes(statusFilter) && f.status === statusFilter)) out.push({ f, place });
      }
    }
    return out;
  }
  const hasFindings = () => allRawFindings().length > 0;
  const hasFunctions = () => Object.values(snapshot?.functions || {}).some(list => list?.length > 0);
  const hasConnections = () => Object.keys(snapshot?.connections || {}).length > 0;
  const hasAccessLetters = () => Object.values(snapshot?.connections || {}).some(c => c?.access);
  const hasFilterable = () => hasFindings() || hasFunctions() || hasConnections();
  const activeFilterCount = () => (severity ? 1 : 0) + (kindFilter ? 1 : 0) + (statusFilter ? 1 : 0) + (focusOn === "problems" ? 1 : 0) + (!allConnections ? 1 : 0);
  const hasRevisionInfo = () => !!(snapshot && (snapshot.baseline || snapshot.coverage?.length || snapshot.evidence_refs?.length ||
    snapshot.drift || Object.keys(snapshot.members || {}).length || hasFunctions() || live.review?.rules?.length || reviewComments().length || snapshot.notice));
  const worstSeverity = list => list.some(f => f.severity === "error") ? "bad" : list.some(f => f.severity === "warning") ? "warn" : "info";
  const worstFuncStatus = list => list.some(f => f.status === "dead") ? "bad" : list.some(f => f.status === "partial" || f.status === "stub") ? "warn" : list.some(f => f.status === "works") ? "ok" : "muted";
  const filtersDimming = () => !!(focusOn || severity || kindFilter || statusFilter);

  function update(frame, next, beside = live) {
    const previous = document.activeElement;
    const focusKey = (panel.contains(previous) || head.contains(previous) || bands.contains(previous)) && previous.getAttribute("aria-label");
    lastFrame = frame;
    live = beside || {};
    snapshot = next;
    if (next && !next.selected && !next.proposal) past = next.history || [];
    caps = frame.settingsActions?.capabilities || [];
    readOnly = !!(frame.review?.readOnly || snapshot?.read_only || snapshot?.selected || snapshot?.proposal);
    elements = new Map(Object.values(snapshot?.records?.elements || {}).filter(e => !e.tombstone).map(e => [e.key, e]));
    nodes = new Map();
    diagrams = new Map();
    for (const name of layouts()) for (const node of snapshot.layouts[name].nodes) diagrams.set(node.id, name);
    const cmpRef = live.compare?.ref || "";
    compareDiff = live.compare?.snapshot && snapshot ? diffSnapshots(live.compare.snapshot, snapshot) : null;
    if (cmpRef && cmpRef !== lastCompareRef) {
      sideTab = "compare";
      selected = null;
      picked = "";
      returning = false;
    } else if (!cmpRef && sideTab === "compare") {
      sideTab = "";
    }
    lastCompareRef = cmpRef;
    drawHead();
    drawBands();
    controls.replaceChildren();
    const old = graph.children[0];
    graph.replaceChildren();
    if (!layouts().length) {
      drawn = null;
      drawEmpty();
    } else {
      if (!layouts().includes(view)) view = layouts().includes("architecture") ? "architecture" : layouts()[0];
      if (!logicViews().length) { logic = ""; mode = "parts"; }
      else if (mode === "logic" && !logicViews().includes(logic)) { logic = ""; mode = "parts"; }
      drawControls();
      draw(logic ? snapshot.logic.layouts[logic] : snapshot.layouts[view], old);
    }
    showReview();
    if (focusKey) [...head.querySelectorAll("[aria-label]"), ...bands.querySelectorAll("[aria-label]"), ...panel.querySelectorAll("[aria-label]")].find(
      item => item.getAttribute("aria-label") === focusKey
    )?.focus();
  }
  const redraw = () => update(lastFrame, snapshot, live);
  // An open list closes with the next click anywhere else.
  root.onclick = event => {
    if (!opened || event.target.closest?.(".ca-menu")) return;
    opened = "";
    for (const box of root.querySelectorAll(".ca-pop")) box.remove();
    for (const item of controls.querySelectorAll('.ca-menu [aria-expanded="true"]')) item.setAttribute("aria-expanded", "false");
  };

  // ---- what stands above the map
  function sentence() {
    const parts = diagrams.size;
    if (!snapshot) return live.phase === "drawing" ? "The Marshal draws the parts of this project." : "";
    if (snapshot.selected) return revisionName(snapshot.selected) + " · you are looking back, nothing here can be changed";
    const changes = changedParts();
    const kinds = kind => changes.filter(id => changeOf(id) === kind).length;
    if (snapshot.proposal) {
      const what = [kinds("new") && count(kinds("new"), "new part"), kinds("changed") && kinds("changed") + " changed", kinds("removed") && kinds("removed") + " removed"].filter(Boolean).join(", ");
      return (live.accept?.accepted ? "Revision " + snapshot.proposal.revision + " is accepted" : "Draft of revision " + snapshot.proposal.revision + " waits for you") +
        " · " + count(parts, "part") + (what ? " · " + what : "");
    }
    const revision = lastFrame.architecture?.revision || snapshot.records?.revision;
    const baseLine = (lastFrame.architecture?.accepted === false ? "Revision " + revision : "Revision " + revision + " is accepted")
      .replace("Revision undefined is accepted", "Accepted").replace("Revision undefined", "");
    const changedText = compareDiff
      ? " · comparing with " + refLabel(live.compare.ref)
      : changes.length ? " · " + changes.length + " changed since revision " + (snapshot.records.revision - 1) : "";
    return baseLine + " · " + count(parts, "part") + changedText +
      ({ DRIFTED: " · the code has moved on", PARTIAL: " · no difference from the code found", PENDING: " · comparing it with the code" }[snapshot.drift?.state] || "");
  }

  function drawHead() {
    line.textContent = sentence();
    verdict.replaceChildren();
    const accept = live.accept, waits = snapshot?.proposal && accept && !accept.accepted;
    if (snapshot?.proposal && accept?.accepted) verdict.append(element("span", "Accepted", { class: "ca-stamp", role: "status" }));
    if (waits) {
      const back = cap("run/architecture.comment");
      if (back && actions.comment) {
        verdict.append(button("Return", () => { returning = !returning; returnAbout = ""; full = false; sideTab = ""; redraw(); (returning ? graph.querySelectorAll("textarea")[0] : null)?.focus(); },
          { "aria-label": "Return with a note", "aria-expanded": String(returning), class: "ca-quiet" }));
      }
      const yes = button(accept.pending ? "Accepting…" : "Accept", event => actions.accept?.(event), { "aria-label": "Accept revision " + accept.revision, class: "ca-accept" });
      yes.disabled = !!(accept.blocked || accept.pending);
      verdict.append(yes);
    }
  }

  const inWords = status => String(status || "").replaceAll("_", " ").toLowerCase();
  // What a press in the toolbar brings stands under it, so the toolbar stays where the pointer is.
  function band(tone, text, ...more) { bandIn(bands, tone, text, ...more); }
  function bandIn(host, tone, text, ...more) {
    const box = element("div", null, { class: "ca-band ca-" + tone, role: tone === "stop" ? "alert" : "status" });
    box.append(element("p", text), ...more);
    host.append(box);
  }
  function drawBands() {
    bands.replaceChildren();
    chosen.replaceChildren();
    if (!snapshot) return;
    const accept = live.accept;
    if (snapshot.proposal && accept && !accept.accepted && (accept.blocked || accept.reason)) {
      const fix = accept.blocked && accept.fixLabel ? [button(accept.fixLabel, event => actions.unblock?.(event), { "aria-label": accept.fixLabel })] : [];
      band("stop", (accept.blocked ? "Accept waits: " : "Not accepted: ") + accept.reason, ...fix);
    }
    if (lastFrame.architecture?.withdrawn && snapshot.proposal && !accept?.blocked) band("stop", lastFrame.architecture.withdrawn);
    if (snapshot.selected && actions.revision) bandIn(chosen, "back", "This is " + revisionName(snapshot.selected).replace("Before · ", "").replace("Now · ", "") + ".",
      button("Back to now", () => actions.revision(""), { "aria-label": "Back to now" }));
    else if (live.compare?.ref) {
      const label = refLabel(live.compare.ref);
      const stopBtn = actions.compare ? [button("Stop comparing", () => { sideTab = ""; actions.compare(""); }, { "aria-label": "Stop comparing" })] : [];
      if (live.compare.phase === "loading") bandIn(chosen, "back", "Reading " + label + " to compare…", ...stopBtn);
      else if (live.compare.phase === "failed") bandIn(chosen, "stop", "Could not read " + label + " to compare.", ...stopBtn);
      else if (compareDiff) {
        const partsSummary = [
          compareDiff.addedParts.length && count(compareDiff.addedParts.length, "added part"),
          compareDiff.changedParts.length && count(compareDiff.changedParts.length, "changed part"),
          compareDiff.removedParts.length && count(compareDiff.removedParts.length, "removed part")
        ].filter(Boolean).join(", ") || "no part differences";
        bandIn(chosen, "back", "Comparing now with " + label + " · " + partsSummary + ".", ...stopBtn);
      }
    } else if (snapshot.notice) band("note", snapshot.notice);
    if (snapshot.stale_baseline) band("drift", "The recorded baseline is older than the current working tree.");
    const offer = !readOnly && snapshot.drift?.revision, sync = cap("team/architecture.sync");
    if (snapshot.drift?.state === "DRIFTED") {
      const act = [];
      if (offer && sync && actions.sync) {
        act.push(button(offer.new_uses ? "List the new uses" : "Draw the new revision", event => actions.sync(sync, "review", event.currentTarget), { "aria-label": "Draw the new revision" }));
        if (offer.new_uses) act.push(button("Allow " + count(offer.new_uses, "new use") + " and draw it", event => actions.sync(sync, "allow", event.currentTarget), { "aria-label": "Allow the new uses" }));
      }
      band("drift", snapshot.drift.reason + (offer ? " " + revisionOfferText(offer) : ""), ...act);
    }
  }

  // ---- when there is no map to draw
  function drawEmpty() {
    const drawing = live.phase === "drawing" || live.phase === "loading";
    const scene = element("div", null, { class: "ca-empty" + (drawing ? " ca-busy" : "") });
    const ghost = shape("svg", { viewBox: "0 0 640 220", "aria-hidden": "true", class: "ca-outline" });
    const boxes = [[20, 88], [180, 28], [180, 148], [340, 88], [500, 28], [500, 148]];
    [[0, 1], [0, 2], [1, 3], [2, 3], [3, 4], [3, 5]].forEach(([a, b], i) => {
      const [x, y] = boxes[a], [u, v] = boxes[b];
      const d = "M" + (x + 120) + " " + (y + 22) + "C" + (x + 145) + " " + (y + 22) + " " + (u - 25) + " " + (v + 22) + " " + u + " " + (v + 22);
      ghost.append(shape("path", { d, style: "--at:" + (i + 2) }));
      if (drawing) stream(ghost, d, 2, 3.2 + i * 0.3);
    });
    boxes.forEach(([x, y], i) => ghost.append(shape("rect", { x, y, width: 120, height: 44, rx: 9, style: "--at:" + i })));
    scene.append(ghost);
    const say = (h, p) => scene.append(element("h2", h), element("p", p));
    const again = () => actions.reload && scene.append(button("Try again", () => actions.reload(), { "aria-label": "Try again", class: "ca-accept" }));
    const accepted = caps.find(c => c.target.kind === "team" && c.op === "team/architecture.open");
    if (live.phase === "loading") say("Reading the architecture", "One moment.");
    else if (live.phase === "drawing") {
      say(live.note || "The architecture is being drawn", "The Marshal reads the project and draws its parts. You accept the map before anything is built from it.");
      const steps = element("ol", null, { class: "ca-steps", "aria-label": "What the Marshal did last" });
      for (const step of (lastFrame.steps?.items || []).slice(0, 4)) steps.append(element("li", step.text));
      if (steps.children.length) scene.append(steps);
    } else if (live.phase === "failed") { say("The architecture could not be read", "Your project is not touched. Marshal could not open the accepted map just now."); again(); }
    else if (live.phase === "expired") say("This link has expired", "Open a new link from the terminal to see the map.");
    else if (accepted && actions.openAccepted) {
      say("An architecture is accepted", "Its map opens read only.");
      const label = "Show the accepted architecture map (read only)";
      scene.append(button("Show the map", event => actions.openAccepted(accepted, event.currentTarget), { "aria-label": label, class: "ca-accept" }));
    } else if (lastFrame.architecture?.accepted) { say("The map cannot be shown", "The accepted diagram is unavailable. The architecture itself stays accepted."); again(); }
    else {
      say("No architecture yet", "Say what you want to build. The Marshal draws the parts and how they talk to each other here, and waits for your Accept.");
      const draft = cap("manual/architecture");
      if (draft && actions.draft) scene.append(button("Draw it from the code", event => actions.draft(draft, event.currentTarget), { "aria-label": "Draw it from the code", class: "ca-accept" }));
    }
    graph.append(scene);
  }

  // ---- the one row of controls
  function drawControls() {
    // Over the full review the same row drives its drawing.
    const tell = (what, value) => actions.review?.(what, value);
    const crumbs = element("nav", null, { class: "ca-crumbs", "aria-label": "Where you are in the map" });
    const top = layouts().includes("architecture") ? "architecture" : layouts()[0];
    const chain = [];
    for (let id = view.replace(/^sub:/, ""), n = 0; view.startsWith("sub:") && id && n < 12; id = snapshot.parts?.[id]?.parent, n++) chain.unshift(id);
    if (chain.length && !full) {
      crumbs.append(button("All parts", () => go(top), { "aria-label": "All parts" }));
      for (const id of chain) {
        const here = "sub:" + id === view, item = button(id, () => go(areaView(id)), { "aria-label": "Inside " + id });
        if (here) item.setAttribute("aria-current", "page");
        crumbs.append(item);
      }
      controls.append(crumbs);
    }
    finder = element("input", null, { type: "search", class: "cv-find", "aria-label": "Find a part", placeholder: "Find a part", autocomplete: "off", spellcheck: "false" });
    finder.value = query;
    finder.oninput = () => { query = finder.value; find(); };
    finder.onkeydown = event => {
      if (event.key === "Enter") results.querySelectorAll("button")[0]?.click();
      else if (event.key === "Escape" && query) { finder.value = query = ""; find(); }
      else if (event.key === "ArrowDown") results.querySelectorAll("button")[0]?.focus();
      else return;
      event.preventDefault();
      event.stopPropagation();
    };
    results = element("div", null, { class: "ca-results", role: "group", "aria-label": "Parts found" });
    const search = element("div", null, { class: "ca-search" });
    search.append(finder, results);
    controls.append(search);

    const kinds = logicViews();
    if (kinds.length && !full) {
      const which = element("div", null, { class: "ca-filters", role: "group", "aria-label": "What is drawn" });
      which.append(
        button("Parts", () => showParts(), { "aria-label": "Parts", "aria-pressed": String(mode === "parts"), class: "ca-choice" }),
        button("Logic", () => showLogic(logic || kinds[0]), { "aria-label": "Logic", "aria-pressed": String(mode === "logic"), class: "ca-choice" }),
        button("Hybrid", () => showHybrid(), { "aria-label": "Hybrid", "aria-pressed": String(mode === "hybrid"), class: "ca-choice" })
      );
      controls.append(which);
      if (mode === "logic" && kinds.length > 1) menu(controls, "logic", logic, box => {
        for (const id of kinds) {
          const item = button(id, () => { opened = ""; showLogic(id); }, { "aria-label": id });
          if (id === logic) item.setAttribute("aria-current", "true");
          box.append(item);
        }
      }, "Which logic");
    }

    const filters = element("div", null, { class: "ca-filters" });
    const problems = allProblems(), changes = changedParts();
    const filter = (id, text, tone) => filters.append(button(text, () => { focusOn = focusOn === id ? "" : id; selected = null; returning = false; redraw(); },
      { "aria-label": text, "aria-pressed": String(focusOn === id), class: "ca-filter ca-" + tone }));
    if (focusOn === "problems" && !allRawFindings().length || focusOn === "changes" && !changes.length) focusOn = "";
    // Keep Filters first so toggling options inside it never shifts the popover under the pointer.
    if (!full && mode !== "logic" && hasFilterable()) {
      const n = activeFilterCount();
      menu(filters, "filters", n ? "Filters · " + n : "Filters", box => drawFilterMenu(box), "Filters", n > 0 ? "ca-choice ca-active" : "ca-choice");
    }
    if (problems.length) filter("problems", count(problems.length, "problem"), "bad");
    if (changes.length) filter("changes", count(changes.length, "change"), "new");
    if (filters.children.length && !full && mode !== "logic") controls.append(filters);

    const right = element("div", null, { class: "ca-right" });
    if (full) for (const [text, what, label] of [["History", "history", "History"], ["More", "more", "More about the drawing"], ["?", "help", "How to use the map"]]) {
      right.append(button(text, () => tell(what), { "aria-label": label }));
    }
    if (!full && hasRevisionInfo()) {
      const infoBtn = button("Revision", () => {
        if (sideTab === "info") { sideTab = ""; } else { sideTab = "info"; selected = null; picked = ""; returning = false; }
        redraw();
      }, { "aria-label": "Revision details", "aria-pressed": String(sideTab === "info"), class: "ca-choice" + (snapshot.drift?.state === "DRIFTED" ? " ca-has-drift" : "") });
      right.append(infoBtn);
    }
    const history = full ? [] : snapshot.history?.length ? snapshot.history : snapshot.selected ? past : [];
    if ((history.length || snapshot.selected && !full || live.compare?.ref && !full) && actions.revision) menu(right, "history", "History", box => {
      const at = snapshot.selected ? snapshot.selected.kind + ":" + snapshot.selected.revision : "";
      if (live.compare?.ref && actions.compare) {
        box.append(button("Stop comparing", () => { opened = ""; sideTab = ""; actions.compare(""); }, { "aria-label": "Stop comparing", class: "ca-cmp-stop" }));
      }
      const nowItem = button("Now", () => { opened = ""; actions.revision(""); }, { "aria-label": "Now" });
      if (!at) nowItem.setAttribute("aria-current", "true");
      box.append(nowItem);
      for (const r of history) {
        const value = r.kind + ":" + r.revision, name = revisionName(r);
        const lineRow = element("div", null, { class: "ca-hist-row" });
        const openBtn = button(name, () => { opened = ""; actions.revision(value); }, { "aria-label": name });
        if (value === at) openBtn.setAttribute("aria-current", "true");
        lineRow.append(openBtn);
        if (actions.compare && !snapshot.selected) {
          const cmpBtn = button("Compare", () => { opened = ""; actions.compare(live.compare?.ref === value ? "" : value); }, {
            "aria-label": "Compare with " + name,
            "aria-pressed": String(live.compare?.ref === value),
            class: "ca-hist-cmp"
          });
          lineRow.append(cmpBtn);
        }
        box.append(lineRow);
      }
    });
    if (!full && actions.reload) {
      const refreshBtn = button(null, () => actions.reload(), {
        "aria-label": "Refresh diagram",
        title: "Refresh diagram",
        class: "ca-icon-btn" + (live.refreshing ? " ca-spinning" : ""),
        "aria-busy": String(!!live.refreshing)
      });
      refreshBtn.append(element("span", "↻", { "aria-hidden": "true", class: "ca-refresh-icon" }));
      right.append(refreshBtn);
    }
    if (!full) menu(right, "help", "?", box => {
      for (const [a, b] of [
        ["Press a part", "what it does, files, tests, functions and problems"],
        ["Press an area", "go inside it"],
        ["Press a line", "what goes over it and its access"],
        ["Drag, or arrow keys", "move the map"],
        ["Ctrl or ⌘ with the wheel, + and −", "zoom"],
        ["Home or 0 · 1", "fit the whole map · 100% size"]
      ]) {
        const row = element("p");
        row.append(element("b", a), element("span", b));
        box.append(row);
      }
      for (const [tone, text] of [["new", "new or changed"], ["bad", "has a problem"], ["area", "has parts inside"], ["logic", "has a logic diagram"]]) {
        box.append(element("p", text, { class: "ca-key ca-key-" + tone }));
      }
      const accessHead = element("p", null, { class: "ca-help-access" });
      accessHead.append(element("b", "Access letters"), element("span", "R = read · W = write · X = execute · RX = read & execute · RWX = read, write & execute"));
      box.append(accessHead);
    }, "How to use the map");
    const zoom = element("div", null, { class: "ca-zoom", role: "group", "aria-label": "Zoom" });
    zoom.append(button("−", () => full ? tell("zoom-out") : lens.scale(0.8, 0, 0, true), { "aria-label": "Zoom out" }),
      button("Fit", () => full ? tell("fit") : lens.fit(true), { "aria-label": "Fit" }),
      button("+", () => full ? tell("zoom-in") : lens.scale(1.25, 0, 0, true), { "aria-label": "Zoom in" }));
    right.append(zoom);
    controls.append(right);
  }

  function drawFilterMenu(box) {
    box.setAttribute("class", "ca-pop ca-filter-pop");
    const section = (label, build) => {
      const grp = element("div", null, { class: "ca-fgroup", role: "group", "aria-label": label });
      grp.append(element("span", label, { class: "ca-flbl" }));
      const row = element("div", null, { class: "ca-fpills" });
      build(row);
      grp.append(row);
      box.append(grp);
    };
    const pill = (text, pressed, click, aria = text) => button(text, () => { click(); redraw(); }, { "aria-label": aria, "aria-pressed": String(pressed), class: "ca-fpill" });
    if (hasFindings() || hasFunctions()) {
      section("Kind", row => {
        for (const [val, lbl] of [["", "All"], ["problems", "Problems"], ["functions", "Functions"]]) {
          row.append(pill(lbl, kindFilter === val, () => {
            kindFilter = val;
            if (val === "functions" && statuses.includes(statusFilter)) statusFilter = "";
            if (val === "problems" && functionStatuses.includes(statusFilter)) statusFilter = "";
          }, "Kind: " + lbl));
        }
      });
    }
    if (hasFindings() && kindFilter !== "functions") {
      section("Severity", row => {
        for (const [val, lbl] of [["", "All"], ...severities.map(s => [s, cap1(s)])]) {
          row.append(pill(lbl, severity === val, () => { severity = val; }, "Severity: " + lbl));
        }
      });
    }
    const statusChoices = [
      ...(hasFindings() && kindFilter !== "functions" ? statuses : []),
      ...(hasFunctions() && kindFilter !== "problems" ? functionStatuses : [])
    ];
    if (statusChoices.length) {
      section("Status", row => {
        row.append(pill("All", statusFilter === "", () => { statusFilter = ""; }, "Status: All"));
        for (const val of statusChoices) {
          row.append(pill(cap1(val), statusFilter === val, () => { statusFilter = statusFilter === val ? "" : val; }, "Status: " + val));
        }
      });
    }
    const switches = element("div", null, { class: "ca-fswitches" });
    const makeSwitch = (text, checked, click) => {
      const sw = button(null, () => { click(); redraw(); }, { role: "switch", "aria-checked": String(checked), "aria-label": text, class: "cv-switch ca-fswitch" });
      sw.append(element("i"), element("span", text));
      switches.append(sw);
    };
    if (hasFindings()) {
      makeSwitch("Only problem places", focusOn === "problems", () => { focusOn = focusOn === "problems" ? "" : "problems"; });
    }
    if (hasConnections()) {
      makeSwitch("Show all connections", allConnections, () => { allConnections = !allConnections; });
    }
    if (switches.children.length) box.append(switches);
    if (activeFilterCount() > 0) {
      box.append(button("Reset filters", () => {
        severity = kindFilter = statusFilter = "";
        if (focusOn === "problems") focusOn = "";
        allConnections = true;
        redraw();
      }, { "aria-label": "Reset filters", class: "ca-freset" }));
    }
  }

  function menu(host, id, text, fill, label = text, btnClass = "") {
    const wrap = element("div", null, { class: "ca-menu" });
    const attrs = { "aria-label": label, "aria-expanded": String(opened === id) };
    if (btnClass) attrs.class = btnClass;
    wrap.append(button(text, () => { opened = opened === id ? "" : id; redraw(); }, attrs));
    wrap.onkeydown = event => {
      if (event.key !== "Escape" || opened !== id) return;
      event.stopPropagation();
      opened = "";
      redraw();
    };
    if (opened === id) {
      const box = element("div", null, { class: "ca-pop", role: "group", "aria-label": label + " list" });
      fill(box);
      wrap.append(box);
    }
    host.append(wrap);
  }

  // Finds in every drawing, also in closed areas, connections, findings and functions.
  function find() {
    results.replaceChildren();
    const q = query.trim().toLowerCase();
    for (const [id, { group }] of nodes) {
      const hit = !!q && (
        id.toLowerCase().includes(q) ||
        (snapshot.parts?.[id]?.purpose || "").toLowerCase().includes(q) ||
        rawFindingsOf(id).some(f => [f.title, f.evidence, f.source].join(" ").toLowerCase().includes(q)) ||
        (snapshot.functions?.[id] || []).some(f => [f.title, f.id].join(" ").toLowerCase().includes(q))
      );
      group.setAttribute("data-found", String(hit));
    }
    if (!q) return;
    const hits = [];
    const at = text => (text.toLowerCase().indexOf(q) + 1 || 90) + text.length / 100;
    for (const id of diagrams.keys()) {
      const part = snapshot.parts?.[id];
      const hay = [id, part?.purpose || "", ...(part?.files || [])].join(" ").toLowerCase();
      if (hay.includes(q)) {
        hits.push({ score: at(id), label: id, sub: part?.parent ? "in " + part.parent : part?.purpose || "", aria: "Show " + id, run: () => full ? actions.review?.("show", id) : reveal(id) });
      }
    }
    if (!full) {
      for (const [id, c] of Object.entries(snapshot.connections || {})) {
        const hay = [id, c.from, c.to, c.carries || "", c.imports || "", c.protocol || "", c.access || ""].join(" ").toLowerCase();
        if (hay.includes(q)) {
          const title = c.from + " → " + c.to;
          hits.push({ score: 120 + at(title), label: title, sub: [c.carries || c.imports, c.access].filter(Boolean).join(" · ") || "connection", aria: "Show " + title, run: () => revealLine(id) });
        }
      }
      for (const { f, place } of allRawFindings()) {
        const hay = [f.title, f.evidence || "", f.source || "", f.kind || ""].join(" ").toLowerCase();
        if (hay.includes(q)) {
          hits.push({
            score: 140 + at(f.title),
            label: f.title,
            sub: [f.severity, place || "project"].filter(Boolean).join(" · "),
            aria: "Show finding " + f.title,
            run: () => diagrams.has(place) ? reveal(place) : drawnIn(place) ? revealLine(place) : openArea(place)
          });
        }
      }
      for (const [place, list] of Object.entries(snapshot.functions || {})) {
        for (const fn of list) {
          const hay = [fn.title, fn.id, fn.status].join(" ").toLowerCase();
          if (hay.includes(q)) {
            hits.push({
              score: 160 + at(fn.title),
              label: fn.title,
              sub: [fn.status, place || "project"].join(" · "),
              aria: "Show function " + fn.title,
              run: () => diagrams.has(place) ? reveal(place) : openInfo()
            });
          }
        }
      }
    }
    hits.sort((a, b) => a.score - b.score);
    for (const h of hits.slice(0, 10)) {
      const item = button(null, () => { query = finder.value = ""; find(); h.run(); }, { "aria-label": h.aria });
      item.append(element("b", h.label), element("span", h.sub));
      results.append(item);
    }
    results.append(element("p", hits.length ? hits.length > 10 ? hits.length - 10 + " more; type more of the name" : "" : "No part has this name."));
  }

  function showParts() {
    mode = "parts";
    logic = "";
    selected = null;
    picked = "";
    returning = false;
    redraw();
  }
  function showHybrid() {
    mode = "hybrid";
    logic = "";
    selected = null;
    picked = "";
    returning = false;
    redraw();
  }
  function go(name, from) {
    if (!name) return;
    view = name;
    selected = null;
    picked = logic = "";
    if (mode === "logic") mode = "parts";
    sideTab = "";
    redraw();
    if (from) canvas.focus();
  }
  function showLogic(name) {
    mode = "logic";
    logic = name;
    focusOn = ""; // a filter speaks of parts; its button is not here to undo it
    selected = null;
    picked = "";
    returning = false;
    sideTab = "";
    redraw();
  }
  function openInfo() {
    sideTab = "info";
    selected = null;
    picked = "";
    returning = false;
    redraw();
  }
  function openArea(areaId) {
    sideTab = "area:" + (areaId || "");
    selected = null;
    picked = "";
    returning = false;
    redraw();
  }

  // ---- the map
  function stream(host, d, dots, seconds) {
    for (let i = 0; i < dots; i++) {
      const dot = shape("circle", { r: 2.6, class: "ca-spark" });
      dot.append(shape("animateMotion", { dur: seconds + "s", begin: -(seconds * i / dots) + "s", repeatCount: "indefinite", path: d }));
      host.append(dot);
    }
  }

  function draw(layout) {
    const fresh = drawn !== layout;
    drawn = layout;
    const svg = canvas = shape("svg", {
      class: "ca-canvas" + (fresh ? " ca-fresh" : ""),
      role: "group", tabindex: 0,
      "data-edges": !logic && !allConnections ? "linked" : "all",
      "aria-label": "Architecture diagram. Arrow keys pan, plus and minus zoom, Home fits."
    });
    const small = shape("svg", { class: "ca-small", "aria-hidden": "true", viewBox: "0 0 " + layout.width + " " + layout.height });
    for (const n of layout.nodes) small.append(shape("rect", { x: n.x, y: n.y, width: n.width, height: n.height, rx: 6 }));
    const seen = shape("rect", { class: "ca-window" });
    small.append(seen);
    const position = lens?.layout === layout && lens.position();
    lens = camera(svg, layout, at => {
      for (const key of ["x", "y", "width", "height"]) seen.setAttribute(key, at[key]);
      small.setAttribute("data-shown", String(at.zoom > 1.04));
    });
    small.onclick = event => {
      const box = small.getBoundingClientRect(), by = Math.max(layout.width / box.width, layout.height / box.height);
      lens.move(layout.width / 2 + (event.clientX - box.left - box.width / 2) * by, layout.height / 2 + (event.clientY - box.top - box.height / 2) * by, undefined, true);
    };
    if (position) lens.restore(position);
    const grid = element("div", null, { class: "ca-grid" });
    const field = element("div", null, { class: "ca-field" });
    const hintText = logic
      ? "Select a step to see where it leads."
      : mode === "hybrid"
        ? "Select a part for details, or press its logic tag to open how it works."
        : "Select a component to see what it does and what it talks to.";
    const hint = element("p", hintText, { class: "ca-hint" });
    if (snapshot.baseline?.commit && !logic) hint.append(element("span", " Read from the code at " + snapshot.baseline.commit.slice(0, 7) + "."));
    field.append(svg, small, hint);
    inspector = element("aside", null, { "aria-label": "Component details", "aria-live": "polite" });
    const list = element("div", null, { class: "ca-list", role: "group", "aria-label": "Components" });
    grid.append(field, inspector);
    graph.append(grid, list);
    const marker = shape("marker", { id: arrow, orient: "auto", markerWidth: 9, markerHeight: 9, refX: 8, refY: 4.5 });
    marker.append(shape("path", { d: "M1 1L8 4.5L1 8", class: "ca-tip" }));
    svg.append(marker);
    lines = [];
    const later = Math.max(1, layout.width);
    for (const edge of layout.edges || []) {
      const d = softPath(edge.points), connection = ends(edge.id);
      const wire = shape("path", { d, "marker-end": "url(#" + arrow + ")" });
      wire.append(shape("title", {}, edge.caption || (connection?.access ? edge.id + " · " + connection.access : edge.id)));
      const edgeProblems = !logic && connection ? problemsOf(edge.id) : [];
      const g = shape("g", {
        class: "ca-edge", style: "--at:" + (edge.points[0][0] / later * 8 + 2).toFixed(1),
        "data-change": connection && !logic && changeOf(edge.id) || "",
        "data-problem": edgeProblems.length ? worstSeverity(edgeProblems) : "",
        "aria-label": connection ? nameOf(connection.from) + " to " + nameOf(connection.to) : edge.caption || edge.id
      });
      // A thin line is hard to hit: a wide one, unseen, takes the press.
      const hit = shape("path", { d, class: "ca-hit" });
      g.append(wire, hit);
      // A line without a condition is named after its ends, which stand there already.
      if (logic && edge.label_at && edge.caption && !edge.caption.includes(" → ")) {
        g.append(shape("text", { class: "ca-kind ca-guard", x: edge.label_at[0], y: edge.label_at[1] - 9, "text-anchor": "middle" }, edge.caption));
      }
      if (!logic && connection?.access) {
        const mid = edge.label_at || edgeMidpoint(edge.points);
        if (mid) {
          const letters = connection.access;
          const bw = Math.max(22, letters.length * 9 + 10);
          const pill = shape("g", { class: "ca-access-pill", transform: "translate(" + (mid[0] - bw / 2) + " " + (mid[1] - 10) + ")" });
          pill.append(
            shape("rect", { width: bw, height: 20, rx: 5, class: "ca-access-bg" }),
            shape("text", { x: bw / 2, y: 14, "text-anchor": "middle", class: "ca-access-text" }, letters)
          );
          g.append(pill);
        }
      }
      svg.append(g);
      const own = g.children.length;
      lines.push({ id: edge.id, g, d, connection, own });
      if (!connection) continue;
      g.setAttribute("role", "button");
      g.onclick = () => choose(null, picked === edge.id ? "" : edge.id);
      g.onpointerenter = () => light(null, edge.id);
      g.onpointerleave = () => light(selected, picked);
      g.onkeydown = event => {
        if (event.key === "Escape" && picked) choose(null);
        else if (event.key === "Enter" || event.key === " ") g.onclick();
        else return;
        event.preventDefault();
        event.stopPropagation();
      };
    }
    if (logic) {
      // Who does a step stands above its lane.
      const lanes = new Map();
      for (const n of layout.nodes) { const who = snapshot.logic.actors?.[n.id]; if (who && !lanes.has(who)) lanes.set(who, n); }
      for (const [who, n] of lanes) svg.append(shape("text", { class: "ca-kind", x: n.x, y: n.y - 16 }, who));
    }
    for (const node of layout.nodes) {
      const { id, x, y, width, height } = node, part = logic ? null : snapshot.parts?.[id], area = logic ? "" : areaView(id), title = nameOf(id);
      const change = logic ? "" : changeOf(id);
      const foundProblems = logic ? [] : problemsOf(id), bad = foundProblems.length;
      const fns = logic ? [] : functionsOf(id);
      const partLogic = logic ? [] : logicLinksOf(id);
      const partComments = logic ? [] : commentsFor(id);
      const about = [
        change,
        area ? count(snapshot.layouts[area].nodes.length, "part") + " inside" : "",
        bad ? count(bad, "problem") : "",
        fns.length && (kindFilter === "functions" || functionStatuses.includes(statusFilter)) ? count(fns.length, "function") : "",
        mode === "hybrid" && partLogic.length ? count(partLogic.length, "logic diagram") : "",
        partComments.length ? count(partComments.length, "comment") : ""
      ].filter(Boolean).join(", ");
      const group = shape("g", { role: "button", tabindex: 0, "aria-label": title, "aria-description": about, class: "ca-node", "data-change": change, transform: "translate(" + x + " " + y + ")" });
      const body = shape("g", { class: "ca-body", style: "--at:" + (x / later * 8).toFixed(1) });
      const text = 19, limit = Math.max(3, Math.floor((width - 22) / 10.4));
      const short = (words, n) => words.length > n ? words.slice(0, n - 1) + "…" : words;
      const under = logic ? snapshot.logic.kinds?.[id] || "" : area ? count(snapshot.layouts[area].nodes.length, "part") : part?.kind && !["component", "area", "module"].includes(part.kind) ? part.kind : "";
      if (area) body.append(shape("rect", { class: "ca-under", x: 6, y: 6, width, height, rx: 12 }));
      body.append(shape("rect", { class: "ca-box", width, height, rx: 12 }), shape("title", {}, title),
        shape("text", { x: width / 2, y: height / 2 + (under ? 1 : text / 3), "text-anchor": "middle" }, short(title, limit)));
      if (under) body.append(shape("text", { class: "ca-kind", x: width / 2, y: height / 2 + 21, "text-anchor": "middle" }, short(under, Math.floor(limit * 1.4))));
      if (change) body.append(shape("text", { class: "ca-tag", x: 10, y: -7 }, change));
      if (bad) {
        const tone = worstSeverity(foundProblems);
        body.append(
          shape("circle", { class: "ca-dot ca-dot-" + tone, cx: width - 1, cy: 1, r: 12 }),
          shape("text", { class: "ca-dot-n", x: width - 1, y: 6, "text-anchor": "middle" }, String(bad))
        );
      } else if (!logic && fns.length && (kindFilter === "functions" || functionStatuses.includes(statusFilter))) {
        const tone = worstFuncStatus(fns);
        body.append(
          shape("circle", { class: "ca-dot ca-dot-fn-" + tone, cx: width - 1, cy: 1, r: 12 }),
          shape("text", { class: "ca-dot-n", x: width - 1, y: 6, "text-anchor": "middle" }, String(fns.length))
        );
      }
      if (!logic && partComments.length) {
        body.append(shape("circle", { class: "ca-comment-dot", cx: 4, cy: 4, r: 6 }));
      }
      if (mode === "hybrid" && partLogic.length) {
        const badge = shape("g", { class: "ca-logic-badge", role: "button", tabindex: 0, "aria-label": "Open logic for " + title, transform: "translate(" + (width - 52) + " " + (height - 11) + ")" });
        badge.append(
          shape("rect", { width: 48, height: 20, rx: 6, class: "ca-logic-badge-bg" }),
          shape("text", { x: 24, y: 14, "text-anchor": "middle", class: "ca-logic-badge-text" }, "logic")
        );
        badge.onclick = event => { event?.stopPropagation?.(); showLogic(partLogic[0]); };
        badge.onkeydown = event => {
          if (event.key !== "Enter" && event.key !== " ") return;
          event.preventDefault();
          event.stopPropagation();
          showLogic(partLogic[0]);
        };
        body.append(badge);
      }
      group.append(body);
      const toggle = () => {
        if (area && selected !== id) return go(area, true);
        choose(selected === id ? null : id);
        if (selected && slides) lens.reveal(node, true, 330);
      };
      group.onclick = toggle;
      group.onfocus = () => lens.reveal(node, false, slides && selected ? 330 : 0);
      group.onpointerenter = () => light(id);
      group.onpointerleave = () => light(selected, picked);
      group.onkeydown = event => {
        if (event.key === "Escape" && selected) { choose(null); event.stopPropagation(); return; }
        if (event.key !== "Enter" && event.key !== " ") return;
        event.preventDefault();
        event.stopPropagation();
        toggle();
      };
      const chip = button(null, toggle, { "aria-label": "Select " + title, "data-change": change });
      chip.append(element("b", title), element("span", under || part?.purpose || ""));
      if (bad) chip.append(element("i", String(bad)));
      nodes.set(id, { group, chip, node });
      svg.append(group);
      list.append(chip);
    }
    const chosen = nodes.has(selected) ? selected : null, line = lines.some(l => l.id === picked) ? picked : "";
    choose(null);
    if (chosen || line) choose(chosen, line);
    // No name on the map is smaller than eleven pixels when it opens.
    if (!position) lens.open?.(0.58);
    find();
  }

  // What is lit: a part with its neighbours, or everything the filter means.
  function light(id, line = "") {
    const near = new Set([id]), one = line && ends(line);
    if (one) near.add(one.from).add(one.to);
    for (const { connection: c } of lines) {
      if (!id) break;
      if (c?.from === id) near.add(c.to);
      if (c?.to === id) near.add(c.from);
    }
    const dimming = filtersDimming();
    const meant = key => {
      if (focusOn === "problems") return problemsOf(key).length > 0;
      if (focusOn === "changes") return !!changeOf(key) || holds(key);
      if (kindFilter === "problems" || severity || (statusFilter && statuses.includes(statusFilter))) return problemsOf(key).length > 0;
      if (kindFilter === "functions" || (statusFilter && functionStatuses.includes(statusFilter))) return functionsOf(key).length > 0;
      return true;
    };
    for (const [key, { group }] of nodes) group.setAttribute("class", "ca-node" + ((id || one ? near.has(key) : meant(key)) ? "" : " ca-dim"));
    for (const { id: name, g, d, connection: c, own } of lines) {
      const linked = one ? name === line : !!id && !!c && (c.from === id || c.to === id);
      const edgeMatchesFilter = !id && !one && dimming && (
        (focusOn === "changes" && !!changeOf(name)) ||
        ((focusOn === "problems" || kindFilter === "problems" || severity || (statusFilter && statuses.includes(statusFilter))) && problemsOf(name).length > 0)
      );
      // The lines of what is open can be reached with the keyboard as well.
      if (c) g.setAttribute("tabindex", linked ? "0" : "-1");
      if ((g.getAttribute("class") === "ca-edge ca-linked") !== linked) {
        // Only the moving dots go: a line taken out and put back would arrive once more.
        for (const dot of [...g.children].slice(own)) dot.remove();
        if (linked) stream(g, d, 3, 2.6);
      }
      g.setAttribute("class", "ca-edge" + (linked ? " ca-linked" : (id || one) && c || !id && dimming && !edgeMatchesFilter ? " ca-dim" : ""));
    }
  }
  const holds = area => !!areaView(area) && changedParts().some(id => {
    for (let up = snapshot.parts?.[id]?.parent, n = 0; up && n < 12; up = snapshot.parts?.[up]?.parent, n++) if (up === area) return true;
    return false;
  });

  // ---- what stands beside the map
  function choose(id, line = "") {
    selected = id;
    picked = line;
    if (id || line) sideTab = "";
    for (const [key, { group, chip }] of nodes) {
      group.setAttribute("aria-pressed", String(key === id));
      chip.setAttribute("aria-pressed", String(key === id));
    }
    light(id, line);
    inspector.replaceChildren();
    const inside = element("div", null, { class: "ca-inside" });
    inspector.append(inside);
    const hasSide = !!(id || line || returning || sideTab);
    if (hasSide) inspector.parentNode?.setAttribute("data-side", slides ? "over" : "open");
    if (returning && snapshot.proposal) drawReturn(inside);
    else if (sideTab === "info") drawRevisionInfo(inside);
    else if (sideTab === "compare") drawCompare(inside);
    else if (sideTab.startsWith("area:")) drawArea(inside, sideTab.slice(5));
    else if (line) drawLine(inside, line);
    else if (id) (logic ? drawStep : drawPart)(inside, id);
    else drawSummary(inside);
    if (hasSide) return;
    // With nothing to say beside it the map has the whole width, and a part
    // that is chosen later slides its details over it.
    slides = !inside.children.length;
    inspector.parentNode?.setAttribute("data-side", slides ? "none" : "open");
  }
  function row(host, name, about, click, tone = "") {
    const item = button(null, click, { "aria-label": name, class: "ca-row " + tone });
    item.append(element("b", name), element("span", about));
    host.append(item);
  }
  function heading(host, text) { host.append(element("h3", text)); }

  function drawSummary(host) {
    if (logic) {
      host.append(element("h2", logic), element("p", snapshot.logic.sources?.[logic] || snapshot.logic.source || ""));
      return;
    }
    const inside = view.startsWith("sub:") ? view.slice(4) : "";
    if (inside) {
      host.append(element("h2", inside));
      const purpose = snapshot.parts?.[inside]?.purpose;
      if (purpose) host.append(element("p", purpose));
      if (snapshot.members?.[inside]?.length || snapshot.areas?.[inside]?.length) {
        host.append(button("Area details", () => openArea(inside), { "aria-label": "Area details for " + inside, class: "ca-quiet" }));
      }
    } else if (snapshot.purpose) {
      host.append(element("p", snapshot.purpose));
    }
    const problems = allProblems(), changes = changedParts();
    if (problems.length && focusOn !== "changes" && kindFilter !== "functions") {
      heading(host, "Problems");
      for (const { f, place } of problems.slice(0, 6)) {
        row(host, f.title, [diagrams.has(place) ? place : "", f.evidence].filter(Boolean).join(" · "),
          () => diagrams.has(place) ? reveal(place) : drawnIn(place) ? revealLine(place) : openArea(place),
          "ca-row-" + (f.severity === "error" ? "bad" : f.severity === "warning" ? "warn" : "info"));
      }
    }
    if ((kindFilter === "functions" || functionStatuses.includes(statusFilter)) && allFunctions().length) {
      heading(host, "Functions");
      for (const { f, place } of allFunctions().slice(0, 10)) {
        row(host, f.title, [f.status, place || "project"].join(" · "), () => diagrams.has(place) ? reveal(place) : openInfo(), "ca-row-" + fnTone(f.status));
      }
    }
    if (changes.length && focusOn !== "problems") {
      heading(host, snapshot.proposal ? "What this draft changes" : "Changed since the last accepted map");
      for (const id of changes.slice(0, 8)) row(host, id, changeOf(id) + " · " + (snapshot.parts?.[id]?.purpose || ""), () => reveal(id), "ca-row-new");
    }
    const comments = snapshot.proposal ? reviewComments() : [];
    if (comments.length) {
      const openCount = comments.filter(c => !c.resolved).length;
      heading(host, "Review comments" + (openCount ? " · " + openCount + " open" : ""));
      for (const c of comments.slice(0, 6)) {
        const targetId = c.target?.id || c.target?.component_ids?.[0] || "";
        row(host, c.comment || "(comment)", [targetId, c.request_type === "change" ? "change request" : "comment", inWords(c.status)].filter(Boolean).join(" · "),
          () => targetId && diagrams.has(targetId) && reveal(targetId), c.resolved ? "" : "ca-row-warn");
      }
    }
    const rules = live.review?.rules || [];
    if (snapshot.proposal && rules.length) {
      heading(host, live.accept?.accepted ? "Rules you accepted with it" : "Rules you accept with it");
      for (const r of rules) {
        const p = element("p", r.text, { class: "ca-rule" });
        if (r.status !== "binding") p.append(element("small", r.status === "confirmed" ? "confirmed by you" : "suggested, not binding until you confirm it in Memory"));
        host.append(p);
      }
    }
    if (snapshot.proposal && live.review?.state?.accept_next && !live.accept?.accepted) {
      heading(host, "After your Accept");
      host.append(element("p", live.review.state.accept_next.replace(/^Accept lets/, "It lets")));
    }
  }

  function drawRevisionInfo(host) {
    const rev = snapshot.proposal?.revision || lastFrame.architecture?.revision || snapshot.records?.revision;
    topic(host, rev ? "Revision " + rev : "Revision details", () => controls.querySelector?.('[aria-label="Revision details"]'));
    if (snapshot.drift) {
      heading(host, "Code conformance");
      const d = snapshot.drift;
      const box = element("div", null, { class: "ca-info-card" });
      const badgeTone = d.state === "DRIFTED" ? "bad" : d.state === "PENDING" ? "warn" : "ok";
      box.append(
        element("span", { DRIFTED: "the code has moved on", PARTIAL: "no difference found", PENDING: "comparing" }[d.state] || inWords(d.state), { class: "ca-pill ca-pill-" + badgeTone }),
        element("p", d.reason || "")
      );
      if (d.commit || d.head_findings || d.manual_findings) {
        const meta = [d.commit && "commit " + d.commit.slice(0, 7), d.head_findings && count(d.head_findings, "head finding"), d.manual_findings && count(d.manual_findings, "manual finding")].filter(Boolean).join(" · ");
        if (meta) box.append(element("p", meta, { class: "ca-muted" }));
      }
      host.append(box);
      const g = d.grouping;
      if (g || d.sync) {
        heading(host, "Grouping quality");
        const facts = element("dl");
        if (g) {
          facts.append(element("dt", "Parts owning source"), element("dd", String(g.parts)));
          facts.append(element("dt", "Largest part"), element("dd", (g.largest_part ? g.largest_part + " · " : "") + g.largest_share + "% of source files" + (g.parts < 2 || g.largest_share >= 50 ? " (coarse)" : "")));
          facts.append(element("dt", "Boundary crossings"), element("dd", g.directory_uses ? g.crossing_share + "% of " + g.directory_uses + " directory uses" : "No directory uses read"));
          if (g.structure_only) facts.append(element("dt", "Descriptions"), element("dd", "Structure only: no part is described yet"));
        }
        if (d.sync) facts.append(element("dt", "Unused accepted links"), element("dd", count(d.sync, "accepted dependency", "accepted dependencies") + " no longer used by imports"));
        host.append(facts);
      }
    }
    if (snapshot.baseline) {
      heading(host, "Baseline");
      const b = snapshot.baseline;
      const facts = element("dl");
      if (b.commit) facts.append(element("dt", "Commit"), element("dd", b.commit));
      if (b.dirty_digest) facts.append(element("dt", "Working tree digest"), element("dd", b.dirty_digest));
      if (b.build_tags?.length) facts.append(element("dt", "Build tags"), element("dd", b.build_tags.join(", ")));
      if (snapshot.stale_baseline) facts.append(element("dt", "Freshness"), element("dd", "Stale baseline"));
      host.append(facts);
    }
    if (snapshot.coverage?.length) {
      heading(host, "Coverage");
      for (const c of snapshot.coverage) {
        const item = element("div", null, { class: "ca-cov-row" });
        const tone = c.status === "observed" ? "ok" : c.status === "partial" ? "warn" : "muted";
        item.append(element("b", c.scope), element("span", c.status, { class: "ca-pill ca-pill-" + tone }));
        if (c.evidence?.length) item.append(element("small", count(c.evidence.length, "evidence item")));
        host.append(item);
      }
    }
    if (snapshot.evidence_refs?.length) {
      heading(host, "Evidence");
      const facts = element("dl");
      for (const e of snapshot.evidence_refs) {
        facts.append(element("dt", e.source || e.id), element("dd", e.digest ? e.digest.slice(0, 16) : ""));
      }
      host.append(facts);
    }
    if (hasFunctions()) {
      const fns = allFunctions();
      const counts = {};
      for (const { f } of fns) counts[f.status] = (counts[f.status] || 0) + 1;
      heading(host, "Functions · " + fns.length);
      const bar = element("div", null, { class: "ca-pill-row" });
      for (const st of functionStatuses) {
        if (!counts[st]) continue;
        bar.append(button(st + " " + counts[st], () => { kindFilter = "functions"; statusFilter = statusFilter === st ? "" : st; sideTab = ""; redraw(); },
          { "aria-label": "Filter functions: " + st, "aria-pressed": String(statusFilter === st), class: "ca-pill ca-pill-" + fnTone(st) }));
      }
      host.append(bar);
      for (const fn of snapshot.functions?.[""] || []) {
        const r = element("div", null, { class: "ca-fn-row" });
        r.append(element("span", fn.title), element("span", fn.status, { class: "ca-pill ca-pill-" + fnTone(fn.status) }));
        host.append(r);
      }
    }
    const areas = Object.keys(snapshot.members || {}).sort();
    if (areas.length) {
      heading(host, "Areas");
      for (const areaId of areas) {
        const label = areaId || "Whole contract";
        const memberCount = (snapshot.members[areaId] || []).length;
        const fCount = (snapshot.areas?.[areaId] || []).filter(matchesFinding).length;
        row(host, label, [count(memberCount, "member"), fCount ? count(fCount, "problem") : ""].filter(Boolean).join(" · "),
          () => openArea(areaId), fCount ? "ca-row-warn" : "");
      }
    }
    if (snapshot.notice) {
      heading(host, "Notes");
      host.append(element("p", snapshot.notice, { class: "ca-muted" }));
    }
  }

  function drawCompare(host) {
    const label = refLabel(live.compare?.ref || "");
    topic(host, "Compare with " + label, () => controls.querySelector?.('[aria-label="History"]'));
    if (live.compare?.phase === "loading") {
      host.append(element("p", "Reading " + label + "…"));
      return;
    }
    if (live.compare?.phase === "failed" || !compareDiff) {
      host.append(element("p", "Could not load " + label + " for comparison."));
      return;
    }
    const d = compareDiff;
    const total = d.addedParts.length + d.changedParts.length + d.removedParts.length + d.addedEdges.length + d.changedEdges.length + d.removedEdges.length;
    if (!total && !d.newFindings.length && !d.goneFindings.length) {
      host.append(element("p", "No structural difference between now and " + label + "."));
      return;
    }
    if (d.addedParts.length) {
      heading(host, "Added parts · " + d.addedParts.length);
      for (const item of d.addedParts) row(host, item.id, item.after.purpose || "added", () => reveal(item.id), "ca-row-new");
    }
    if (d.changedParts.length) {
      heading(host, "Changed parts · " + d.changedParts.length);
      for (const item of d.changedParts) {
        const card = element("div", null, { class: "ca-cmp-card" });
        const headBtn = button(item.id, () => reveal(item.id), { "aria-label": "Show " + item.id, class: "ca-cmp-title" });
        card.append(headBtn);
        for (const diff of item.diffs) {
          const dl = element("dl", null, { class: "ca-cmp-dl" });
          dl.append(element("dt", diff.field + " · before"), element("dd", diff.before), element("dt", diff.field + " · now"), element("dd", diff.after));
          card.append(dl);
        }
        host.append(card);
      }
    }
    if (d.removedParts.length) {
      heading(host, "Removed parts · " + d.removedParts.length);
      for (const item of d.removedParts) {
        const card = element("div", null, { class: "ca-cmp-card ca-cmp-removed" });
        card.append(element("b", item.id), element("p", item.before.purpose || "Removed in this revision."));
        host.append(card);
      }
    }
    if (d.addedEdges.length || d.changedEdges.length || d.removedEdges.length) {
      heading(host, "Connections");
      for (const e of d.addedEdges) row(host, e.after.from + " → " + e.after.to, "added · " + [e.after.carries || e.after.imports, e.after.access].filter(Boolean).join(" · "), () => revealLine(e.id), "ca-row-new");
      for (const e of d.changedEdges) row(host, e.after.from + " → " + e.after.to, "changed · " + [e.after.carries || e.after.imports, e.after.access].filter(Boolean).join(" · "), () => revealLine(e.id), "ca-row-warn");
      for (const e of d.removedEdges) {
        const p = element("p", e.before.from + " → " + e.before.to + " · removed", { class: "ca-muted" });
        host.append(p);
      }
    }
    if (d.newFindings.length || d.goneFindings.length) {
      heading(host, "Findings delta");
      for (const f of d.newFindings) host.append(element("p", "+ " + f.title, { class: "ca-cmp-add" }));
      for (const f of d.goneFindings) host.append(element("p", "− " + f.title, { class: "ca-cmp-gone" }));
    }
  }

  function drawArea(host, areaId) {
    const label = areaId || "Whole contract";
    topic(host, label, () => controls.querySelector?.('[aria-label="Revision details"]') || canvas);
    const detail = areaId ? snapshot.parts?.[areaId] : null;
    if (detail?.purpose) host.append(element("p", detail.purpose));
    if (areaId && areaView(areaId)) {
      host.append(button("Open its " + count(snapshot.layouts[areaView(areaId)].nodes.length, "part"), () => go(areaView(areaId), true), { "aria-label": "Open " + areaId, class: "ca-accept" }));
    }
    const areaFindings = (snapshot.areas?.[areaId] || []).filter(matchesFinding);
    if (areaFindings.length) {
      heading(host, "Findings");
      for (const f of areaFindings) problem(host, f);
    }
    const members = snapshot.members?.[areaId] || [];
    if (members.length) {
      heading(host, "Members · " + members.length);
      for (const m of members) {
        const key = m.replace(/^(?:block|edge|step|area):\s*/, "");
        if (diagrams.has(key)) row(host, key, snapshot.parts?.[key]?.purpose || "", () => reveal(key));
        else if (drawnIn(key)) row(host, key, "", () => revealLine(key));
        else host.append(element("p", m, { class: "ca-member-path" }));
      }
    }
    drawNotes(host, elements.get("area:" + areaId));
  }

  function drawReturn(host) {
    host.append(element("h2", returnAbout ? "Comment on " + returnAbout : "Return the draft"),
      element("p", "Say what should be different. The Marshal reads it and draws the next revision."));
    const back = cap("run/architecture.comment");
    const text = element("textarea", null, { "aria-label": "What should be different", maxlength: 8000, rows: 5, placeholder: (returnAbout || selected) ? "About " + (returnAbout || selected) + "…" : "What should be different?" });
    const send = button("Return it", event => actions.comment(back, text.value.trim(), event.currentTarget), { "aria-label": "Return it", class: "ca-accept" });
    const ready = () => { returnText = text.value; send.disabled = !text.value.trim(); };
    text.value = returnText;
    text.oninput = ready;
    ready();
    const picks = element("div", null, { class: "ca-picks", role: "group", "aria-label": "Ready words" });
    for (const words of ["Fewer parts: join what belongs together.", "Split the largest part.", "Fewer connections between the parts.", "Keep what I accepted before and change less."]) {
      picks.append(button(words, () => { text.value = (text.value.trim() ? text.value.trim() + "\n" : "") + words; ready(); text.focus(); }, { "aria-label": words }));
    }
    host.append(picks, text, send);
  }

  function drawPart(host, id) {
    const detail = snapshot.parts?.[id], record = elements.get(id);
    topic(host, id, () => nodes.get(id)?.group);
    if (changeOf(id)) host.append(element("p", changeOf(id) === "new" ? "New in this map" : cap1(changeOf(id)) + " in this map", { class: "ca-badge" }));
    if (detail?.purpose) {
      host.append(element("p", detail.purpose));
      if (detail.compiled) host.append(element("p", "Purpose stated by a model", { class: "ca-origin-tag" }));
    }
    if (areaView(id)) {
      const areaActs = element("div", null, { class: "ca-part-acts" });
      areaActs.append(button("Open its " + count(snapshot.layouts[areaView(id)].nodes.length, "part"), () => go(areaView(id), true), { "aria-label": "Open " + id, class: "ca-accept" }));
      if (snapshot.members?.[id]?.length || snapshot.areas?.[id]?.length) {
        areaActs.append(button("Area members", () => openArea(id), { "aria-label": "Area members of " + id, class: "ca-quiet" }));
      }
      host.append(areaActs);
    }
    const steps = logicLinksOf(id);
    if (mode === "hybrid" && steps.length) {
      heading(host, "Logic diagrams");
      for (const name of steps) row(host, name, "Open logic diagram", () => showLogic(name), "ca-row-new");
    }
    const allPartFindings = rawFindingsOf(id);
    const shownFindings = showClosedFindings.has(id) ? allPartFindings : problemsOf(id);
    for (const f of shownFindings) problem(host, f);
    if (allPartFindings.length > shownFindings.length) {
      const hiddenCount = allPartFindings.length - shownFindings.length;
      host.append(button("Show " + count(hiddenCount, "more finding") + " (filtered or closed)", () => { showClosedFindings.add(id); choose(id); }, { "aria-label": "Show all findings for " + id, class: "ca-quiet ca-small-btn" }));
    } else if (showClosedFindings.has(id) && allPartFindings.length > problemsOf(id).length) {
      host.append(button("Hide closed or filtered findings", () => { showClosedFindings.delete(id); choose(id); }, { "aria-label": "Hide closed findings for " + id, class: "ca-quiet ca-small-btn" }));
    }

    const fns = functionsOf(id);
    if (fns.length) {
      heading(host, "Functions");
      for (const fn of fns) {
        const fnRow = element("div", null, { class: "ca-fn-row" });
        fnRow.append(element("span", fn.title), element("span", fn.status, { class: "ca-pill ca-pill-" + fnTone(fn.status) }));
        host.append(fnRow);
      }
    }

    const links = Object.entries(snapshot.connections || {});
    for (const [name, source, destination] of [["Receives from", "to", "from"], ["Sends to", "from", "to"]]) {
      const found = links.filter(([, c]) => c[source] === id);
      if (!found.length) continue;
      heading(host, name);
      for (const [edgeId, c] of found) {
        const other = c[destination];
        const originTag = c.origin === "planned" ? "planned" : c.origin === "stated" ? "stated" : "";
        const label = [c.carries || c.imports, c.protocol, c.access, originTag].filter(Boolean).join(" · ");
        if (diagrams.has(other)) row(host, other, label, () => reveal(other));
        else if (drawnIn(edgeId)) row(host, other, label, () => revealLine(edgeId));
        else host.append(element("p", other + (label ? " · " + label : "")));
      }
    }

    const rawFiles = detail?.files || [];
    const testFiles = rawFiles.filter(isTestFile);
    const sourceFiles = rawFiles.filter(f => !isTestFile(f));
    const facts = element("dl");
    const fact = (name, value) => { if (value) facts.append(element("dt", name), element("dd", value)); };
    if (sourceFiles.length) {
      const all = expandedFiles.has(id);
      const shownFiles = all ? sourceFiles : sourceFiles.slice(0, 12);
      const label = detail?.compiled && detail.source_files ? "Files · " + detail.source_files + " extracted" : "Files";
      fact(label, shownFiles.join("\n") + (!all && sourceFiles.length > 12 ? "\n+" + (sourceFiles.length - 12) + " more" : ""));
    }
    if (testFiles.length || detail?.tests?.length) {
      const entries = [
        ...testFiles,
        ...(detail?.tests || []).map(t => typeof t === "string" ? t : [t.name || t.path, t.status].filter(Boolean).join(" · "))
      ];
      fact("Tests", entries.join("\n"));
    }
    fact("Kind", detail?.kind === "component" ? "" : detail?.kind);
    if (detail?.parent && diagrams.has(detail.parent)) {
      facts.append(element("dt", "Area"), element("dd", detail.parent));
    }
    const builder = snapshot.proposal ? live.review?.state?.builders?.[id] : "";
    if (builder) fact("Builder", builder === "auto" ? "Auto (Marshal picks)" : builder);
    fact("Changed in revision", record?.changed_revision > 1 ? String(record.changed_revision) : "");
    const change = detail?.change;
    if (change) fact(change.revision > 1 ? "Changed by goal" : "First mapped for goal", (change.goal || "Not recorded") + " · revision " + change.revision);
    if (facts.children.length) host.append(facts);
    if (sourceFiles.length > 12) {
      const all = expandedFiles.has(id);
      host.append(button(all ? "Show fewer files" : "Show all " + sourceFiles.length + " files", () => {
        if (all) expandedFiles.delete(id); else expandedFiles.add(id);
        choose(id);
      }, { "aria-label": all ? "Show fewer files" : "Show all files", class: "ca-quiet ca-small-btn" }));
    }

    if (mode !== "hybrid" && steps.length) {
      heading(host, "How it works");
      for (const name of steps) row(host, name, "", () => showLogic(name));
    }

    if (snapshot.proposal) {
      drawReviewComments(host, id);
    }
    drawNotes(host, record);
  }

  function drawReviewComments(host, id) {
    const list = commentsFor(id);
    if (list.length) {
      heading(host, "Comments on this part");
      for (const c of list) {
        const card = element("article", null, { class: "ca-comment-card" });
        const meta = element("div", null, { class: "ca-comment-meta" });
        meta.append(
          element("span", c.request_type === "change" ? "Change request" : "Comment", { class: "ca-pill ca-pill-info" }),
          element("span", c.withdrawn ? "withdrawn" : inWords(c.status) || (c.resolved ? "resolved" : "open"), { class: "ca-pill ca-pill-" + (c.resolved ? "ok" : "warn") })
        );
        card.append(meta, element("p", c.comment || ""));
        if (c.reply) card.append(element("p", "Marshal: " + c.reply, { class: "ca-comment-reply" }));
        if (c.questions?.length) card.append(element("p", "Questions: " + c.questions.join(" · "), { class: "ca-comment-reply" }));
        host.append(card);
      }
    }
    const back = cap("run/architecture.comment");
    if (back && actions.comment && !live.accept?.accepted) {
      host.append(button("Comment on this part", () => {
        returnAbout = id;
        returning = true;
        full = false;
        sideTab = "";
        if (!returnText.trim()) returnText = id + ": ";
        redraw();
        graph.querySelectorAll("textarea")[0]?.focus();
      }, { "aria-label": "Comment on " + id, class: "ca-quiet ca-link" }));
    }
  }

  function topic(host, text, from) {
    const header = element("div", null, { class: "ca-part" });
    header.append(element("h2", text), button("×", () => {
      const back = from?.();
      sideTab = "";
      choose(null);
      back?.focus();
    }, { "aria-label": "Close details" }));
    host.append(header);
  }

  // One connection: who sends, who receives, what goes over it and how it is known.
  function drawLine(host, id) {
    const c = ends(id), other = key => nodes.has(key) ? () => choose(key) : () => reveal(key);
    topic(host, nameOf(c.from) + " → " + nameOf(c.to), () => lines.find(l => l.id === id)?.g);
    const facts = element("dl");
    const fact = (name, value) => { if (value) facts.append(element("dt", name), element("dd", value)); };
    if (logic) {
      fact("When", drawn.edges.find(e => e.id === id)?.caption);
    } else {
      const change = changeOf(id);
      if (change) host.append(element("p", change === "new" ? "New in this map" : cap1(change) + " in this map", { class: "ca-badge" }));
      for (const f of problemsOf(id)) problem(host, f);
      fact(c.stated ? "Carries · stated by a model" : "Carries", c.carries);
      fact("How", c.protocol);
      fact("Access", c.access ? c.access + " · " + accessLong(c.access) : "");
      fact("Uses", c.imports);
      fact("How it is known", { extracted: "Read from the code", planned: "Planned; the code does not have it yet", stated: "Stated, not read from the code" }[c.origin]);
      const since = elements.get(id)?.changed_revision;
      fact("Changed in revision", since > 1 ? String(since) : "");
    }
    heading(host, "Between");
    for (const key of [c.from, c.to]) row(host, nameOf(key), logic ? snapshot.logic.actors?.[key] || "" : snapshot.parts?.[key]?.purpose || "", other(key));
    if (facts.children.length) host.append(facts);
    if (!logic && snapshot.proposal) drawReviewComments(host, id);
    if (!logic) drawNotes(host, elements.get(id));
  }
  // One step of a logic drawing, and where it leads.
  function drawStep(host, id) {
    topic(host, nameOf(id), () => nodes.get(id)?.group);
    const facts = element("dl");
    for (const [name, value] of [["Kind", snapshot.logic.kinds?.[id]], ["Who", snapshot.logic.actors?.[id]]]) if (value) facts.append(element("dt", name), element("dd", value));
    host.append(facts);
    for (const [name, mine, far] of [["Comes from", "to", "from"], ["Leads to", "from", "to"]]) {
      const found = lines.filter(l => l.connection?.[mine] === id);
      if (found.length) heading(host, name);
      for (const l of found) row(host, nameOf(l.connection[far]), drawn.edges.find(e => e.id === l.id)?.caption || "", () => choose(null, l.id));
    }
  }

  function drawNotes(host, record) {
    if (!record) return;
    // The address of this part or connection; it never holds the link's secret.
    const share = button("Copy link", () => {
      const say = text => { share.textContent = text; setTimeout(() => { share.textContent = "Copy link"; }, 1600); };
      return navigator.clipboard.writeText(new URL("/#console/architecture/" + encodeURIComponent(record.id), root.baseURI).href).then(() => say("Copied"), () => say("Not copied"));
    }, { "aria-label": "Copy link", class: "ca-quiet ca-link" });
    host.append(share);
    for (const note of Object.values(snapshot.records?.notes || {})) {
      if (note.anchor === record.id) {
        const p = element("p", "Owner note: " + note.text, { class: "ca-note" });
        if (note.created) p.append(element("small", note.created.slice(0, 10)));
        host.append(p);
      }
    }
    const may = caps.find(c => c.op === "architecture/note.add" && c.target.id === record.id &&
      c.revision === snapshot.records?.revision);
    if (readOnly || !may || !actions.previewNote) return;
    const input = element("textarea", null, { "aria-label": "Owner note", maxlength: 8000, rows: 2, placeholder: "A note for the Marshal and the workers" });
    input.value = drafts.get(record.id) || "";
    const save = button("Save note", event => input.value.trim() && actions.previewNote(may, input.value, event.currentTarget), { "aria-label": "Save note" });
    save.disabled = !input.value.trim();
    input.oninput = () => { drafts.set(record.id, input.value); save.disabled = !input.value.trim(); };
    host.append(input, save);
  }
  const cap1 = text => text.charAt(0).toUpperCase() + text.slice(1);
  const fnTone = st => ({ works: "ok", partial: "warn", stub: "warn", dead: "bad", unknown: "muted" }[st] || "muted");

  function problem(host, f) {
    const sevTone = f.severity === "error" ? "bad" : f.severity === "warning" ? "warn" : "info";
    const box = element("article", null, { class: "ca-problem ca-problem-" + sevTone });
    const meta = element("div", null, { class: "ca-problem-meta" });
    meta.append(
      element("span", f.severity || "error", { class: "ca-pill ca-pill-" + sevTone }),
      element("span", f.stale ? "stale · " + f.status : f.status, { class: "ca-pill ca-pill-" + (f.stale ? "warn" : ["fixed", "verified"].includes(f.status) ? "ok" : "muted") })
    );
    if (f.kind) meta.append(element("span", f.kind, { class: "ca-pill ca-pill-muted" }));
    box.append(
      meta,
      element("b", f.title),
      element("span", [f.evidence || "No file named", f.source].filter(Boolean).join(" · ") + (f.stale ? " · may be out of date: " + f.stale_reason : ""))
    );
    if (f.provenance?.length) {
      const p = f.provenance[f.provenance.length - 1];
      const prov = [p.task && "task " + p.task, p.reviewer && "by " + p.reviewer, p.commit && p.commit.slice(0, 7), p.delivery].filter(Boolean).join(" · ");
      if (prov) box.append(element("small", prov, { class: "ca-prov" }));
    }
    const may = !readOnly && f.id && cap("architecture/finding.status", f.id);
    if (may && actions.finding) {
      const steps = element("div", null, { class: "ca-picks", role: "group", "aria-label": "Where this problem stands" });
      let pendingClose = "";
      const whyWrap = element("div", null, { class: "ca-why-wrap" });
      whyWrap.hidden = true;
      const why = element("input", null, { "aria-label": "What closes it", placeholder: "What closes it: a commit or a check" });
      const applyClose = button("Apply", event => {
        if (!why.value.trim() || !pendingClose) return;
        actions.finding(may, pendingClose, why.value.trim(), event.currentTarget);
      }, { "aria-label": "Apply closure evidence", class: "ca-accept" });
      why.onkeydown = event => {
        if (event.key === "Enter" && why.value.trim() && pendingClose) {
          event.preventDefault();
          actions.finding(may, pendingClose, why.value.trim(), applyClose);
        }
      };
      whyWrap.append(why, applyClose);
      for (const value of statuses) {
        const item = button(value, event => {
          if (value === f.status) return;
          // A closed problem needs its proof.
          if (["fixed", "verified"].includes(value) && !why.value.trim()) {
            pendingClose = value;
            whyWrap.hidden = false;
            why.focus();
            return;
          }
          actions.finding(may, value, why.value.trim(), event.currentTarget);
        }, { "aria-label": "Mark as " + value, "aria-pressed": String(value === f.status) });
        steps.append(item);
      }
      box.append(steps, whyWrap);
    }
    host.append(box);
  }

  function reveal(id) {
    if (!diagrams.has(id)) return false;
    returning = false;
    sideTab = "";
    if (logic || !nodes.has(id)) {
      logic = "";
      if (mode === "logic") mode = "parts";
      view = diagrams.get(id);
      selected = id;
      redraw();
    }
    choose(id);
    lens.reveal(nodes.get(id).node, true, slides ? 330 : 0);
    nodes.get(id).group.focus();
    return true;
  }

  const drawnIn = id => layouts().find(name => (snapshot.layouts[name].edges || []).some(e => e.id === id)) || "";
  function revealLine(id) {
    const name = drawnIn(id);
    if (!name || !ends(id)) return false;
    returning = false;
    sideTab = "";
    if (logic || view !== name) {
      logic = "";
      if (mode === "logic") mode = "parts";
      view = name;
      selected = null;
      redraw();
    }
    choose(null, id);
    lines.find(l => l.id === id)?.g.focus();
    return true;
  }

  function select(anchor) {
    const entry = [...elements].find(([, record]) => record.id === anchor);
    if (!entry) return false;
    const key = entry[0];
    if (key.startsWith("area:")) { openArea(key.slice(5)); return true; }
    return reveal(key) || revealLine(key);
  }

  // ---- the full review, on demand
  function showReview() {
    const there = !!lastFrame.review && !lastFrame.review.readOnly || !!live.reviewOpen;
    // Without the draft's own data the review page is the only map of it.
    const only = there && !snapshot?.proposal && !!live.reviewOnly;
    if (!there) full = false;
    // The review brings its own row only where this page has none for it.
    actions.review?.("bar", full && !only && !!layouts().length);
    root.setAttribute("data-review", !there ? "none" : only ? "only" : full ? "full" : "aside");
    if (full || only) reviewHost.removeAttribute?.("inert"); else reviewHost.setAttribute("inert", "");
    if (!there || only) return;
    const toggle = button(full ? "Back to the map" : "Full review", () => { full = !full; returning = false; opened = ""; sideTab = ""; redraw(); }, { "aria-label": full ? "Back to the map" : "Full review", class: "ca-quiet" });
    verdict.replaceChildren(toggle, ...verdict.children);
  }

  // clearDraft drops a saved note, not what was typed in its place since then.
  function clearDraft(anchor, saved) {
    if (drafts.get(anchor) !== saved) return;
    drafts.delete(anchor);
    if (nodes.has(selected) && elements.get(selected)?.id === anchor || picked && elements.get(picked)?.id === anchor) choose(selected, picked);
  }
  function returned() { returning = false; returnText = ""; returnAbout = ""; if (lastFrame) redraw(); }

  return { update, reviewHost, select, clearDraft, returned };
}
