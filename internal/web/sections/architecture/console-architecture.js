// Mount in dedicated Console slots. The controller owns routes, the composer,
// the live review (including its private handoff), previews and receipts.
import "./console-ask.js";
import { reviewDesk, reviewPanels, placeKey, placeOfRequest } from "./console-architecture-review.js";
// The adapter opens the review with the same drawing of a state as the map.
export const openReviewDesk = tools => reviewDesk({ ...tools, snapshotOf: proposalSnapshot });

function element(tag, text, attrs = {}, svg = false) {
  const node = svg ? document.createElementNS("http://www.w3.org/2000/svg", tag) : document.createElement(tag);
  if (text != null) node.textContent = text;
  for (const [key, value] of Object.entries(attrs)) {
    // The page's policy refuses a style attribute; the style object it allows.
    if (key === "style" && node.style) node.style.cssText = value;
    else node.setAttribute(key, value);
  }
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

function camera(canvas, layout, moved, how = {}) {
  const pad = 28;
  const width = layout.width + pad, height = layout.height + pad;
  let x, y, zoom, drag, pinch, frame, swallow = false, glide = 0;
  // How the drawing came to stand as it does: "open", "fit" or, once the
  // reader moved it, "".
  let settled = "";
  const fingers = new Map();
  const bound = (n, extent) => Math.max(0, Math.min(extent, n));
  const clamp = z => Math.max(0.5, Math.min(16, z));
  function paint(cx, cy, z) {
    const w = width / z, h = height / z, box = canvas.getBoundingClientRect();
    canvas.setAttribute("viewBox", [cx - w / 2, cy - h / 2, w, h].join(" "));
    moved?.({ x: cx - w / 2, y: cy - h / 2, width: w, height: h, zoom: z, scale: Math.min(box.width / w, box.height / h) });
  }
  function move(cx, cy, z = zoom, soft = false) {
    settled = "";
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
  function fit(soft) {
    move(layout.width / 2, layout.height / 2, 1, soft);
    settled = "fit";
  }
  function actual(soft = false) {
    const box = canvas.getBoundingClientRect();
    if (!box.width || !box.height) return fit(soft);
    move(x, y, clamp(Math.max(width / box.width, height / box.height)), soft);
  }
  function scale(factor, dx = 0, dy = 0, soft = false) {
    const next = clamp(zoom * factor);
    move(x + dx * (1 - zoom / next), y + dy * (1 - zoom / next), next, soft);
  }
  const whole = box => Math.max(width / box.width, height / box.height);
  const units = box => whole(box) / zoom;
  // Where the pointer stands in the drawing, and how far from its middle.
  const off = (at, box) => [at.clientX - box.left - box.width / 2, at.clientY - box.top - box.height / 2];
  const point = (at, box) => { const [dx, dy] = off(at, box); return [x + dx * units(box), y + dy * units(box)]; };
  // The wheel scrolls the page, sideways it moves the map. A pinch, or the
  // wheel with Ctrl or Command, zooms. Where the page itself cannot scroll,
  // the wheel moves the map.
  canvas.onwheel = event => {
    const box = canvas.getBoundingClientRect();
    if (!box.width || !box.height) return;
    if (event.ctrlKey || event.metaKey) {
      if (!event.deltaY) return;
      event.preventDefault();
      const [dx, dy] = off(event, box);
      scale(Math.exp(-Math.max(-60, Math.min(60, event.deltaY)) / 200), dx * units(box), dy * units(box));
      return;
    }
    const unit = (event.deltaMode === 1 ? 16 : event.deltaMode === 2 ? 400 : 1) * units(box);
    const turned = event.shiftKey && !event.deltaX;
    const across = turned ? event.deltaY || 0 : event.deltaX || 0, down = turned ? 0 : event.deltaY || 0;
    if (!how.wide?.() && Math.abs(across) <= Math.abs(down) || !across && !down) return;
    event.preventDefault();
    move(x + across * unit, y + (how.wide?.() ? down * unit : 0));
  };
  canvas.onpointerdown = event => {
    if (event.button) return;
    const box = canvas.getBoundingClientRect();
    if (!box.width || !box.height) return;
    fingers.set(event.pointerId, event);
    if (fingers.size === 1) swallow = false;
    if (fingers.size === 2) {
      const [a, b] = [...fingers.values()], middle = { clientX: (a.clientX + b.clientX) / 2, clientY: (a.clientY + b.clientY) / 2 };
      pinch = { far: Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY) || 1, zoom, at: point(middle, box) };
      drag = null;
      if (frame) { frame = null; how.frame?.(null); }
      swallow = true;
      for (const id of fingers.keys()) canvas.setPointerCapture(id);
    } else if (fingers.size > 2) return;
    else if (how.framing?.()) {
      canvas.setPointerCapture(event.pointerId);
      frame = { id: event.pointerId, from: point(event, box) };
    } else {
      // On a part the press may still become a click; it is taken once it moves.
      const free = event.target === canvas;
      if (free) canvas.setPointerCapture(event.pointerId);
      drag = { id: event.pointerId, x, y, left: event.clientX, top: event.clientY, units: units(box), free, moved: false };
    }
  };
  const rect = ([ax, ay], [bx, by]) => ({ x: Math.min(ax, bx), y: Math.min(ay, by), width: Math.abs(ax - bx), height: Math.abs(ay - by) });
  canvas.onpointermove = event => {
    if (!fingers.has(event.pointerId)) return;
    fingers.set(event.pointerId, event);
    const box = canvas.getBoundingClientRect();
    if (pinch && fingers.size === 2) {
      const [a, b] = [...fingers.values()], next = clamp(pinch.zoom * Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY) / pinch.far);
      const [dx, dy] = off({ clientX: (a.clientX + b.clientX) / 2, clientY: (a.clientY + b.clientY) / 2 }, box), u = whole(box) / next;
      move(pinch.at[0] - dx * u, pinch.at[1] - dy * u, next);
      return;
    }
    if (frame?.id === event.pointerId) {
      frame.rect = rect(frame.from, point(event, box));
      how.frame?.(frame.rect);
      return;
    }
    if (!drag || event.pointerId !== drag.id) return;
    if (!drag.moved) {
      if (Math.hypot(event.clientX - drag.left, event.clientY - drag.top) < 4) return;
      drag.moved = swallow = true;
      canvas.setAttribute("data-moving", "true");
      if (!drag.free) canvas.setPointerCapture(event.pointerId);
      how.moving?.();
    }
    move(drag.x - (event.clientX - drag.left) * drag.units, drag.y - (event.clientY - drag.top) * drag.units);
  };
  canvas.onpointerup = canvas.onpointercancel = canvas.onlostpointercapture = event => {
    fingers.delete(event.pointerId);
    if (fingers.size < 2) pinch = null;
    if (frame?.id === event.pointerId) {
      const done = event.type !== "pointercancel" && frame.rect;
      frame = null;
      swallow = true;
      how.frame?.(null, done || undefined);
    }
    if (drag?.id !== event.pointerId) return;
    drag = null;
    canvas.setAttribute("data-moving", "false");
  };
  // The click that ends a drag selects nothing and clears nothing.
  canvas.addEventListener?.("click", event => {
    if (!swallow) return;
    swallow = false;
    event.stopImmediatePropagation();
    event.preventDefault();
  }, true);
  canvas.onclick = event => { if (event.target === canvas) how.empty?.(); };
  canvas.onkeydown = event => {
    if (event.ctrlKey || event.metaKey || event.altKey) return;
    switch (event.key) {
      case "ArrowLeft": move(x - width / zoom / 8, y); break;
      case "ArrowRight": move(x + width / zoom / 8, y); break;
      case "ArrowUp": move(x, y - height / zoom / 8); break;
      case "ArrowDown": move(x, y + height / zoom / 8); break;
      case "+": case "=": scale(1.25); break;
      case "-": case "_": scale(0.8); break;
      case "Home": case "0": fit(); break;
      case "1": actual(); break;
      default: return;
    }
    event.preventDefault();
    event.stopPropagation();
  };
  // Opens a drawing no smaller than can be read: from its first part when
  // the whole of it would not fit.
  function open(least) {
    const box = canvas.getBoundingClientRect(), all = Math.min(box.width / width, box.height / height);
    if (all > 0 && all < least && layout.nodes.length) {
      const z = Math.min(16, least / all), first = layout.nodes.reduce((a, b) => b.x < a.x ? b : a);
      move(first.x - pad / 2 + box.width / least / 2, first.y + first.height / 2, z);
    }
    settled = "open";
  }
  fit();
  return { fit, actual, scale, layout, move, open, position: () => ({ x, y, zoom, settled }),
    restore(position) { move(position.x, position.y, position.zoom); settled = position.settled || ""; },
    // The room changed. What nobody moved is laid out anew, the rest keeps its place.
    resized(least) {
      if (settled === "open") { fit(); open(least); } else paint(x, y, zoom);
    },
    // Where a box of the drawing stands, in pixels from the canvas' corner.
    place(at) {
      const box = canvas.getBoundingClientRect(), k = 1 / units(box);
      return { left: box.width / 2 + (at.x - x) * k, top: box.height / 2 + (at.y - y) * k, width: (at.width || 0) * k, height: (at.height || 0) * k };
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

// A name that is longer than its box is wide stands on two lines, parted
// between two words where that leaves both short enough.
function twoLines(name, limit) {
  if (name.length <= limit) return [name];
  const space = name.lastIndexOf(" ", limit);
  return space > 0 ? [name.slice(0, space), name.slice(space + 1)] : [name.slice(0, limit), name.slice(limit)];
}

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
      if ((a.name || "") !== (b.name || "")) diffs.push({ field: "Name", before: a.name || "—", after: b.name || "—" });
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
// more is what the review tells beside its state: {workspace, conformance,
// past: the number of an earlier revision, readOnly}.
export function proposalSnapshot(state, more = {}) {
  const parts = {}, connections = {}, changes = {};
  const words = state.ui || {}, beside = more.workspace || {};
  const built = new Map(more.conformance?.present && (!more.past || more.past === Number(more.conformance.revision)) ?
    (more.conformance.components || []).map(c => [c.id, c.status === "built" ? "built" : c.status === "differs from the architecture" ? "differs" : ""]) : []);
  // What this draft changes was not built yet: the code was compared with an
  // earlier revision.
  const compared = Number(more.conformance?.revision) === (more.past || Number(state.architecture.source_contract?.revision || state.revision));
  const inside = new Set(state.architecture.components.map(c => c.parent).filter(Boolean));
  const compiled = !!state.architecture.compiled;
  for (const c of state.architecture.components) {
    const told = words.components?.[c.id] || {};
    parts[c.id] = {
      kind: inside.has(c.id) ? "area" : c.technology || "component",
      name: told.name || c.name, covers: c.covers, built: compared || !["new", "changed", "removed"].includes(c.change) ? built.get(c.id) || "" : "",
      purpose: told.responsibility || c.responsibility, files: c.files, parent: c.parent,
      compiled: c.compiled ?? compiled, source_files: c.source_files || 0,
      tests: c.tests
    };
    if (["new", "changed", "removed"].includes(c.change)) changes[c.id] = c.change;
  }
  for (const c of state.architecture.connections) {
    const told = words.connections?.[c.id] || {};
    connections[c.id] = {
      from: c.source, to: c.target, carries: told.label || told.caption || c.label, protocol: c.protocol,
      access: c.access, origin: c.origin, imports: c.imports, stated: c.stated
    };
    if (["new", "changed", "removed"].includes(c.change)) changes[c.id] = c.change;
  }
  for (const id of state.changes?.components || []) if (!changes[id]) changes[id] = "changed";
  for (const id of state.changes?.connections || []) if (!changes[id]) changes[id] = "changed";
  return {
    title: state.architecture.title, purpose: state.architecture.purpose,
    notice: [state.translation_notice, beside.notice].filter(Boolean).join(" "),
    layouts: state.layouts, parts, connections, changes, ofReview: true,
    ...(beside.logic ? { logic: beside.logic } : {}), ...(beside.findings ? { findings: beside.findings } : {}),
    ...(beside.areas ? { areas: beside.areas } : {}), ...(beside.functions ? { functions: beside.functions } : {}),
    ...(more.past ? { selected: { kind: "THEN", revision: more.past }, read_only: true } : more.readOnly ? { read_only: true, records: { revision: Number(state.architecture.source_contract?.revision || state.revision) } } : { proposal: {
      revision: state.architecture.source_contract?.revision || state.revision,
      base_revision: state.base_revision ?? state.architecture.base_revision,
      since: state.changes?.since
    } })
  };
}

// A drawing of one or two files gets air around it instead of being blown up.
// It is made once for each answer, so that an equal one does not arrive again.
const aired = new WeakMap();
function roomFor(data) {
  if (data.layout && !aired.has(data)) {
    const { layout } = data, width = Math.max(720, layout.width), height = Math.max(440, layout.height);
    const dx = (width - layout.width) / 2, dy = (height - layout.height) / 2;
    aired.set(data, { ...layout, width, height, nodes: layout.nodes.map(n => ({ ...n, x: n.x + dx, y: n.y + dy })),
      edges: (layout.edges || []).map(e => ({ ...e, points: (e.points || []).map(([x, y]) => [x + dx, y + dy]), ...(e.label_at ? { label_at: [e.label_at[0] + dx, e.label_at[1] + dy] } : {}) })) });
  }
  return aired.get(data);
}

// A part drawn from its code: its packages or files, and who uses whom. It is
// read from the code each time and belongs to no revision.
function codeSnapshot(entry) {
  const { data, part, dir } = entry, parts = {}, connections = {};
  for (const c of data.architecture.components) parts[c.id] = { kind: "", name: c.name, purpose: c.responsibility, files: c.files };
  for (const c of data.architecture.connections) connections[c.id] = { from: c.source, to: c.target, carries: c.label };
  return {
    title: part, purpose: "", notice: "", read_only: true, parts, connections, layouts: { ["code:" + part + "|" + dir]: roomFor(data) },
    code: { part, dir, kind: data.kind, folder: data.dir || dir, truncated: !!data.truncated, drill: data.drill || {} }
  };
}

let diagramNumber = 0;

// The marks a map can carry. A mark that is switched off is still seen on what
// the pointer is on and on what is chosen.
const layerNames = { // the word on the button, its full name, what it marks
  edges: ["Connections", "Show all connections", "every line; off, only the lines of a part"],
  access: ["Access", "Show access letters", "who reads, writes or runs what"],
  logic: ["Logic tags", "Show logic tags", "the parts whose steps are drawn"],
  problems: ["Problems", "Show problems", "where something is wrong"],
  changes: ["Changes", "Show changes", "what is new or changed"],
  functions: ["Functions", "Show functions", "how far the functions of a part are"],
  areas: ["Areas", "Show areas", "which parts belong together"]
};
const layerDefaults = { edges: true, access: false, logic: false, problems: true, changes: true, functions: false, areas: true };
// kept is what the page remembers of an earlier choice, if anything.
const layersFrom = kept => Object.fromEntries(Object.entries(layerDefaults).map(([id, on]) => [id, typeof kept?.[id] === "boolean" ? kept[id] : on]));

// Where the reader stood in a project's map when the view closed.
const stood = new Map();

// One instance per project. Call update(frame, snapshot, live) after each
// read; snapshot is null for a missing workspace. live is what the page knows
// beside it: {phase, review: {state, rules}, accept, refreshing, compare, canAsk}.
// The page's embedded review stays mounted in reviewHost and opens on demand.
// Call leave() when the view closes and dispose() when the instance goes. The
// owner of the instance hands on the page's keys, with keys(event), and the
// change of the browser's full screen. actions.layers is what was kept of the
// marks, actions.keepLayers(layers) keeps them.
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
  let whole; // the map itself, also while a part of it is drawn from its code
  let code = null, codeAsked = null, codeSaid = null, comeFrom = "", awaited = null;
  let regionArea = null;   // the named area that is chosen
  let regionRect = null; // the frame as it was drawn, in the drawing's own measure
  let newsBox = null;
  let snapshot, caps, readOnly, view, selected, inspector, lens, canvas, lastFrame, live = {};
  let past = []; // a past revision comes without the list of the others
  let nodes = new Map(), elements = new Map(), diagrams = new Map(), lines = [];
  let focusOn = "", query = "", results, opened = "", returning = false, returnText = "", returnAbout = "", drawn, drawnAs = "", full = false, finder, slides = false;
  let talkBox = null, besideEngine = ""; // the open talk beside a part, and who builds
  const besideWords = new Map(); // by part, what is being written
  let picked = "", logic = "", mode = "parts"; // mode: "parts" | "logic"
  let severity = "", kindFilter = "", statusFilter = "";
  let sideTab = ""; // "" | "info" | "compare" | "region" | "area:<id>"
  const layers = layersFrom(actions.layers);
  let draftChanges = true; // what a draft changes is shown each time anew
  let pointed = "";        // the layer whose button is under the pointer
  let region = new Set(), framing = false; // parts chosen together, by a frame or with Shift
  let stage, peek, peekTimer, foot, level, watcher;
  let wide = "", wideBefore = ""; // "" | "window" | "screen"
  const places = new Map();       // by drawing, where the reader left it
  let lastCompareRef = "", compareDiff = null;

  // The areas of the drawing that is on screen, with the parts of them that are on it.
  const areasHere = () => logic || !snapshot ? [] : (snapshot.groups?.[view] || []).map(a => ({ ...a, parts: (a.parts || []).filter(id => nodes.has(id) || snapshot.layouts[view]?.nodes.some(n => n.id === id)) })).filter(a => a.parts.length);
  const comparing = () => !!(compareDiff || snapshot?.proposal);
  const layerOn = id => id === "changes" && comparing() ? draftChanges : layers[id];
  const drawing = () => logic ? "logic:" + logic : "map:" + view;
  const layoutsOf = of => Object.keys(of?.layouts || {}).filter(id => of.layouts[id].nodes?.length).sort();
  const layouts = () => layoutsOf(snapshot);
  const logicViews = () => Object.keys(snapshot?.logic?.layouts || {}).filter(id => snapshot.logic.layouts[id].nodes?.length).sort();
  // A step or a connection by the name a person reads.
  const nameOf = id => logic ? snapshot.logic.labels?.[id] || id : snapshot?.parts?.[id]?.name || id;
  const ends = id => logic ? snapshot.logic.ends?.[id] && { from: snapshot.logic.ends[id][0], to: snapshot.logic.ends[id][1] } : snapshot.connections?.[id];
  const areaView = id => snapshot.layouts?.["sub:" + id]?.nodes?.length ? "sub:" + id : "";
  const cap = (op, id) => caps.find(c => c.op === op && (id === undefined || c.target.id === id));
  const logicLinksOf = id => (snapshot?.logic?.links?.[id] || []).filter(name => logicViews().includes(name));
  const reviewComments = () => Array.isArray(live.review?.state?.comments) ? live.review.state.comments : [];
  const pathOf = id => snapshot.parts?.[id]?.files?.[0] || "";
  const commentsFor = id => snapshot?.code ? reviewComments().filter(c => c?.derived?.part === snapshot.code.part && c.derived.elements?.some(e => e.path === pathOf(id) || e.to && e.to === pathOf(id))) :
    reviewComments().filter(c => c && (c.target?.id === id || c.target?.component_ids?.includes(id) || c.target?.connection_ids?.includes(id)));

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
  const isInside = (id, area) => {
    for (let up = id, n = 0; up && n < 12; up = snapshot.parts?.[up]?.parent, n++) if (up === area) return true;
    return false;
  };
  const hasFilterable = () => hasFindings() || hasFunctions() || changedParts().length > 0;
  const activeFilterCount = () => (severity ? 1 : 0) + (kindFilter ? 1 : 0) + (statusFilter ? 1 : 0) + (focusOn ? 1 : 0);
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
    if (returning && !next) returning = false;
    const kept = whereNow(), caret = previous && panel.contains(previous) && typeof previous.selectionStart === "number" ? [previous.selectionStart, previous.selectionEnd] : null;
    const scrolled = inspector?.scrollTop || 0;
    whole = next;
    followCode();
    snapshot = code ? codeSnapshot(code) : next;
    // With its own address the review tells the state of the Accept itself.
    if (live.desk?.door && !live.desk.readOnly) live = { ...live, accept: live.desk.accept(!!code) };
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
    if (lens && drawnAs) places.set(drawnAs, lens.position());
    hidePeek();
    watcher?.disconnect();
    pointed = "";
    graph.replaceChildren();
    if (!layouts().length) {
      drawn = null;
      widen("");
      drawEmpty();
    } else {
      const last = !drawn && stood.get(projectOf(frame));
      if (last) {
        stood.delete(projectOf(frame));
        if (layouts().includes(last.view)) {
          ({ view, mode, logic, selected, picked, region } = last);
          for (const [name, at] of last.places) places.set(name, at);
        }
      }
      if (!layouts().includes(view)) view = layouts().includes("architecture") ? "architecture" : layouts()[0];
      if (!logicViews().length) { logic = ""; mode = "parts"; }
      else if (mode === "logic" && !logicViews().includes(logic)) { logic = ""; mode = "parts"; }
      drawControls();
      draw(logic ? snapshot.logic.layouts[logic] : snapshot.layouts[view]);
    }
    if (awaited && !codeAsked) { const place = awaited; awaited = null; if (code) showCodePlace(place); }
    showReview();
    if (scrolled && inspector && whereNow() === kept) inspector.scrollTop = scrolled;
    if (focusKey) [...head.querySelectorAll("[aria-label]"), ...bands.querySelectorAll("[aria-label]"), ...panel.querySelectorAll("[aria-label]")].find(
      item => item.getAttribute("aria-label") === focusKey
    )?.focus();
    if (caret && document.activeElement?.getAttribute?.("aria-label") === focusKey) document.activeElement.setSelectionRange?.(...caret);
  }
  const redraw = () => update(lastFrame, whole, live);
  const whereNow = () => [code ? code.part + "|" + code.dir : "", view, logic, selected || "", picked, sideTab, [...region].join()].join(" ");

  // ---- the review: its places, and the panels that speak of them
  const desk = () => live.desk?.door && live.desk.state ? live.desk : null;
  // Only the draft itself, or its code, can be asked about.
  const reviewed = () => !!desk() && !!whole?.ofReview && !!whole.proposal;
  function placeOf(kind, id) {
    if (snapshot.code) return codePlace(kind === "connection" ? [] : [id], kind === "connection" ? [id] : []);
    const name = kind === "component" ? diagrams.get(id) : drawnIn(id), layout = snapshot.layouts?.[name];
    return layout ? { target: { kind, id, diagram_id: name, layout_version: layout.version } } : null;
  }
  // Something in the code is asked about under the part it belongs to.
  function codePlace(ids, edges) {
    const { part, dir } = snapshot.code, name = layoutsOf(whole).filter(n => whole.layouts[n].nodes.some(x => x.id === part)).at(-1);
    const items = [...ids.map(id => ({ path: pathOf(id) })), ...edges.map(id => ({ path: pathOf(ends(id).from), to: pathOf(ends(id).to) }))].filter(i => i.path).slice(0, 50);
    if (!name || !items.length) return null;
    return { target: { kind: "component", id: part, diagram_id: name, layout_version: whole.layouts[name].version }, derived: { part, dir, items } };
  }
  function areaPlace() {
    if (snapshot.code) return codePlace([...region], lines.filter(l => l.connection && region.has(l.connection.from) && region.has(l.connection.to)).map(l => l.id));
    if (!regionRect || logic || regionRect.view !== view) return null;
    const layout = snapshot.layouts[view], x = Math.max(0, regionRect.x), y = Math.max(0, regionRect.y);
    const rect = { x, y, width: Math.min(layout.width, regionRect.x + regionRect.width) - x, height: Math.min(layout.height, regionRect.y + regionRect.height) - y };
    return rect.width < 5 || rect.height < 5 ? null : { target: { kind: "area", diagram_id: view, layout_version: layout.version, rect } };
  }
  const placeHere = () => !snapshot || logic ? null : region.size ? areaPlace() : picked ? placeOf("connection", picked) : selected ? placeOf("component", selected) :
    !sideTab && view?.startsWith?.("sub:") ? placeOf("component", view.slice(4)) : null;
  function sayPlace(place) {
    if (place.derived) {
      const [first, ...rest] = place.derived.items, short = path => path.split("/").at(-1);
      return short(first.path) + (first.to ? " → " + short(first.to) : "") + (rest.length ? " and " + rest.length + " more" : "") + " in " + place.derived.part;
    }
    const t = place.target, c = whole?.connections?.[t.id], name = id => whole?.parts?.[id]?.name || id;
    if (t.kind === "area") return "a framed area" + (place.component_ids?.length ? ": " + place.component_ids.slice(0, 3).map(name).join(", ") + (place.component_ids.length > 3 ? " …" : "") : "");
    return t.kind === "connection" ? c ? name(c.from) + " → " + name(c.to) : t.id : name(t.id);
  }
  function showPlace(place) {
    const t = place.target;
    returning = false;
    if (live.desk?.past?.number) live.desk.openPast(0);
    if (place.derived) {
      awaited = place;
      if (code && code.part === place.derived.part && code.dir === place.derived.dir) { redraw(); return; }
      openCode(place.derived.part, place.derived.dir);
      return;
    }
    if (code) leaveCode(false);
    if (t.kind === "component") reveal(t.id);
    else if (t.kind === "connection") revealLine(t.id);
    else if (snapshot.layouts[t.diagram_id]) {
      logic = ""; mode = "parts"; selected = null; picked = ""; sideTab = "";
      view = t.diagram_id;
      redraw();
      const r = t.rect;
      gather([...nodes].filter(([, { node: n }]) => n.x <= r.x + r.width && n.x + n.width >= r.x && n.y <= r.y + r.height && n.y + n.height >= r.y).map(([id]) => id), r);
    }
  }
  function showCodePlace(place) {
    const at = path => [...nodes.keys()].find(id => pathOf(id) === path), items = place.derived.items;
    const line = items.length === 1 && items[0].to && lines.find(l => l.connection && pathOf(l.connection.from) === items[0].path && pathOf(l.connection.to) === items[0].to);
    if (line) choose(null, line.id);
    else if (items.length === 1) choose(at(items[0].path) || null);
    else gather(items.filter(i => !i.to).map(i => at(i.path)).filter(Boolean));
  }
  const panels = reviewPanels({
    element, button, heading, row, desk: () => live.desk, redraw,
    topic: (host, text, name) => topic(host, text, () => controls.querySelector?.('[aria-label="' + name + '"]')),
    cut: (text, most) => cutTo(text, most), nameOf: sayPlace, show: showPlace,
    field: () => inspector?.querySelector?.(".ca-talk-form textarea"),
    mark: (host, id, glyph) => { host.textContent = glyph || "✦"; },
    providerName: id => ({ claude: "Claude", codex: "Codex", agy: "Antigravity", antigravity: "Antigravity", opencode: "OpenCode" }[id] || id),
    // Words typed about a place hold the Accept back; the map stays as it is.
    typed() {
      const was = live.accept;
      live = { ...live, accept: live.desk.accept(!!code) };
      if (was?.blocked !== live.accept?.blocked || was?.why !== live.accept?.why) drawHead();
    }
  });

  // ---- a part drawn from its code
  function openCode(part, dir = "") {
    codeSaid = null;
    codeAsked = { part, dir };
    redraw();
  }
  // Reads what was asked for; the drawing on screen stays until it is there.
  function followCode() {
    const it = desk();
    if (code && (!it || !whole || !Object.hasOwn(whole.parts || {}, code.part))) { code = null; view = comeFrom; }
    if (!codeAsked || !it) return;
    const entry = it.code(codeAsked.part, codeAsked.dir);
    if (entry.loading) return;
    codeAsked = null;
    if (!entry.data?.layout?.nodes?.length) {
      codeSaid = { part: entry.part, text: entry.error || "There are no code files to draw for this part yet." };
      awaited = null;
      return;
    }
    if (!code) comeFrom = view;
    code = entry;
    codeSaid = null;
    selected = null;
    picked = logic = sideTab = "";
    mode = "parts";
    returning = false;
    drop();
  }
  function leaveCode(show = true) {
    const part = code.part;
    code = null;
    view = comeFrom;
    selected = null;
    picked = sideTab = "";
    drop();
    redraw();
    if (show) reveal(part);
  }
  function codeButton(host, id) {
    const it = desk(), part = whole?.parts?.[id];
    if (snapshot.code || snapshot.selected || areaView(id) || changeOf(id) === "removed" || !part) return;
    const wait = codeAsked?.part === id;
    const accepted = !it && live.desk?.door && !live.desk.key && cap("team/architecture.open");
    if (!(it ? it.state.architecture.components.some(c => c.id === id) : accepted && actions.openAccepted)) return;
    host.append(button(wait ? "Reading the code…" : "Draw it from its code", () => {
      if (wait) return;
      openCode(id);
      // The accepted architecture opens its own read-only review first.
      if (accepted) actions.openAccepted(accepted, panel);
    }, { "aria-label": "Draw " + id + " from its code", "aria-busy": String(wait), class: "ca-quiet ca-code-open" + (wait ? " ca-waiting" : "") }));
    if (codeSaid?.part === id) host.append(element("p", codeSaid.text, { class: "ca-muted", role: "status" }));
  }
  const projectOf = frame => frame?.settingsActions?.projectId || "";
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
    if (snapshot.code) return "Drawn from the code of " + (whole.parts[code.part]?.name || code.part) + (code.dir ? " · " + code.dir : "") + " · " + count(parts, snapshot.code.kind === "packages" ? "package" : "file");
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
      : changes.length ? " · " + changes.length + " changed since revision " + (revision - 1) : "";
    return baseLine + " · " + count(parts, "part") + changedText +
      ({ DRIFTED: " · the code has moved on", PARTIAL: " · no difference from the code found", PENDING: " · comparing it with the code" }[snapshot.drift?.state] || "");
  }

  function drawHead() {
    line.textContent = sentence();
    verdict.replaceChildren();
    const accept = live.accept, draft = whole?.proposal, waits = draft && accept && !accept.accepted;
    if (draft && accept?.accepted) verdict.append(element("span", "Accepted", { class: "ca-stamp", role: "status" }));
    if (waits) {
      if (actions.comment) {
        verdict.append(button("Change it", () => { returning = !returning; returnAbout = ""; full = false; sideTab = ""; redraw(); (returning ? graph.querySelectorAll("textarea")[0] : null)?.focus(); },
          { "aria-label": "Say what should be different", "aria-expanded": String(returning), class: "ca-quiet" }));
      }
      const yes = button(accept.pending ? "Accepting…" : "Accept", event => desk() ? event?.isTrusted && desk().approve(accept) : actions.accept?.(event),
        { "aria-label": "Accept revision " + accept.revision, class: "ca-accept", ...(desk() ? { title: accept.blocked ? "Accept waits: " + accept.reason : acceptSummary() } : {}) });
      yes.disabled = !!(accept.blocked || accept.pending);
      if (actions.accept) verdict.append(yes);
    } else if (snapshot && !snapshot.selected && !code && actions.comment) {
      verdict.append(button("Change the map", () => { returning = !returning; returnAbout = ""; sideTab = ""; redraw(); (returning ? graph.querySelectorAll("textarea")[0] : null)?.focus(); },
        { "aria-label": "Change the map", "aria-expanded": String(returning), class: "ca-quiet" }));
    }
  }

  // What an Accept takes in, as the review counts it.
  function acceptSummary() {
    const it = desk(), n = it.state.architecture.components.length, open = it.comments().filter(c => !c.resolved).length, chosen = Object.keys(it.state.builders || {}).length;
    return [count(n, "part"), it.builders && count(chosen, "builder") + " chosen by you", open && count(open, "open request"), it.design && "the design"].filter(Boolean).join(" · ");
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
    if (live.trouble) band("stop", live.trouble, ...(actions.reload ? [button("Try again", () => actions.reload(), { "aria-label": "Try again" })] : []));
    if (!snapshot) return;
    drawJob(bands, true);
    const accept = live.accept;
    if (snapshot.code) {
      bandIn(chosen, "back", "This is read from the code. Nobody reviewed it" + (whole.proposal && !live.accept?.accepted ? ", and it is no part of what you accept." : ".") + (snapshot.code.truncated ? " Only a part of the code is shown." : ""),
        button("Back to the map", () => leaveCode(), { "aria-label": "Back to the map" }));
      return;
    }
    const held = live.desk?.state?.withdrawn;
    if (desk() && held && snapshot.proposal) band("stop", held);
    // What the owner can settle himself is said over the map, where it moves nothing.
    if (snapshot.proposal && accept && !accept.accepted && (accept.blocked || accept.reason) && !["unsent", "request"].includes(accept.why)) {
      const fix = accept.blocked && accept.fixLabel ? [button(accept.fixLabel, event => actions.unblock?.(event), { "aria-label": accept.fixLabel })] : [];
      band("stop", (accept.blocked ? "Accept waits: " : "Not accepted: ") + accept.reason, ...fix);
    }
    if (!(desk() && held) && lastFrame.architecture?.withdrawn && snapshot.proposal && !accept?.blocked) band("stop", lastFrame.architecture.withdrawn);
    if (snapshot.selected && actions.revision) bandIn(chosen, "back", "This is " + revisionName(snapshot.selected).replace("Before · ", "").replace("Now · ", "") + ".",
      button("Back to now", () => live.desk?.past?.number ? live.desk.openPast(0) : actions.revision(""), { "aria-label": "Back to now" }),
      ...(actions.restore ? [button("Return to this map", event => actions.restore(snapshot.selected.revision, event.currentTarget), { "aria-label": "Return to this map", title: "It becomes a new revision, and you accept it before it counts" })] : []));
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

  // A map that is being drawn, reading of the code, and what either asks for.
  function drawJob(host, small) {
    const job = live.job, index = live.index;
    if (index && !index.finished && !index.failed) bandIn(host, "note", [index.text || "Reading the code", index.total ? index.done + " of " + index.total : ""].filter(Boolean).join(" · "));
    if (index?.failed) bandIn(host, "stop", index.text || "The code could not be read.", ...(actions.index ? [button("Read the code again", event => actions.index(event.currentTarget), { "aria-label": "Read the code again" })] : []));
    if (!job) return;
    if (job.state === "running") {
      const last = consoleAsk.title((job.steps || []).at(-1)?.title);
      if (small) bandIn(host, "note", [job.part ? "Reading what happens in " + job.part : "The next revision is being drawn", live.draws, job.progress || (job.thinking ? "Thinking" : last)].filter(Boolean).join(" · "), button("Stop", event => actions.stop(event.currentTarget), { "aria-label": job.part ? "Stop reading" : "Stop drawing" }));
      const q = job.question;
      const ask = q && consoleAsk.read(q.text, q.plan);
      if (q) bandIn(host, "stop", ask.lead, ...consoleAsk.show(ask), ...(q.reason ? [element("p", "The engine says: " + q.reason, { class: "ca-muted" })] : []), ...(q.choices || []).map(c => button(c.label, event => actions.answer(q.id, c.id, event.currentTarget), { "aria-label": c.label })));
    } else if (job.state === "same") {
      bandIn(host, "note", job.said || "The engine read the project again and drew the same map, so there is no new revision." + (snapshot?.revision ? " Revision " + snapshot.revision + " stays." : ""));
    } else if (job.state === "failed") {
      const more = [];
      if (job.button?.title && /^https?:\/\//.test(job.button.address || "")) more.push(element("a", job.button.title, { href: job.button.address, target: "_blank", rel: "noreferrer noopener" }));
      bandIn(host, "stop", job.failure || "The map was not finished.", ...more);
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
    if (live.phase === "loading") say("Reading the architecture", "One moment.");
    else if (live.phase === "drawing") {
      const job = live.job || {};
      say(job.progress || (job.thinking ? "Thinking" : "The architecture is being drawn"), (live.draws || "The Marshal") + " reads the project and draws its parts. You accept the map before it counts.");
      const steps = element("ol", null, { class: "ca-steps", "aria-label": "What the Marshal did last" });
      for (const step of (job.steps || []).slice(-4).reverse()) steps.append(element("li", consoleAsk.title(step.title)));
      if (steps.children.length) scene.append(steps);
      if (actions.stop) scene.append(button("Stop", event => actions.stop(event.currentTarget), { "aria-label": "Stop drawing", class: "ca-quiet" }));
      drawJob(scene, false);
    } else if (live.phase === "offline") say("Marshal is not answering", "The map is here again as soon as Marshal is.");
    else if (live.phase === "expired") say("This page is signed out", "The map is here again as soon as the page is.");
    else if (live.phase === "failed") { say("The architecture could not be read", "Your project is not touched."); again(); }
    else if (live.phase === "missing") say("No architecture here yet", "The map of this project is not connected to this window yet.");
    else {
      say("No architecture yet", live.indexed === false ? "First the code is read, on this computer. Then the Marshal draws the parts and how they talk to each other." : "The Marshal draws the parts and how they talk to each other here, and waits for your Accept.");
      if (live.indexed === false && actions.index) scene.append(button("Read the code", event => actions.index(event.currentTarget), { "aria-label": "Read the code", class: "ca-accept" }));
      else if (actions.draft) scene.append(button("Draw it from the code", event => actions.draft(event.currentTarget), { "aria-label": "Draw it from the code", class: "ca-accept" }));
      if (actions.draft && live.draws && live.indexed !== false) scene.append(element("p", live.draws + " draws it, as in the open conversation.", { class: "ca-muted" }));
      drawJob(scene, false);
    }
    graph.append(scene);
  }

  // ---- the one row of controls
  function drawControls() {
    // Over the full review the same row drives its drawing.
    const tell = (what, value) => actions.review?.(what, value);
    const crumbs = element("nav", null, { class: "ca-crumbs", "aria-label": "Where you are in the map" });
    const tops = layouts().filter(id => !id.startsWith("sub:")), top = tops.includes(view) ? view : tops.includes("architecture") ? "architecture" : layouts()[0];
    const chain = [];
    for (let id = view.replace(/^sub:/, ""), n = 0; view.startsWith("sub:") && id && n < 12; id = snapshot.parts?.[id]?.parent, n++) chain.unshift(id);
    if (code) {
      const above = [];
      for (let up = whole.parts[code.part]?.parent, n = 0; up && n < 12; up = whole.parts[up]?.parent, n++) above.unshift(up);
      crumbs.append(button("All parts", () => { leaveCode(false); go(layouts().includes("architecture") ? "architecture" : layouts()[0]); }, { "aria-label": "All parts" }));
      for (const id of above) if (whole.layouts["sub:" + id]) crumbs.append(button(whole.parts[id]?.name || id, () => { leaveCode(false); go("sub:" + id); }, { "aria-label": "Inside " + id }));
      const steps = [[whole.parts[code.part]?.name || code.part, ""], ...(code.dir ? [[code.dir.split("/").at(-1), code.dir]] : [])];
      steps.forEach(([text, dir], i) => {
        const item = button(text, () => { if (dir !== code.dir) openCode(code.part, dir); }, { "aria-label": "Code of " + text });
        if (i === steps.length - 1) item.setAttribute("aria-current", "page");
        crumbs.append(item);
      });
      controls.append(crumbs);
    } else if (chain.length && !full) {
      crumbs.append(button("All parts", () => go(top), { "aria-label": "All parts" }));
      for (const id of chain) {
        const here = "sub:" + id === view, item = button(nameOf(id), () => go(areaView(id)), { "aria-label": "Inside " + nameOf(id) });
        if (here) item.setAttribute("aria-current", "page");
        crumbs.append(item);
      }
      controls.append(crumbs);
    }
    // A project can be drawn from more than one side.
    if (tops.length > 1 && !full && !code && mode !== "logic") {
      const which = element("div", null, { class: "ca-filters", role: "group", "aria-label": "Which drawing" });
      for (const id of tops) which.append(button(cap1(id), () => go(id), { "aria-label": "Drawing " + id, "aria-pressed": String(view === id), class: "ca-choice" }));
      controls.append(which);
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
        button("Logic", () => showLogic(logic || kinds[0]), { "aria-label": "Logic", "aria-pressed": String(mode === "logic"), class: "ca-choice" })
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
    if (focusOn === "problems" && !allRawFindings().length || focusOn === "changes" && !changedParts().length) focusOn = "";
    if (!full && mode !== "logic" && hasFilterable()) {
      const n = activeFilterCount();
      menu(filters, "filters", n ? "Filters · " + n : "Filters", box => drawFilterMenu(box), "Filters", n > 0 ? "ca-choice ca-active" : "ca-choice");
      controls.append(filters);
    }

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
    const side = (text, name, what, then) => right.append(button(text, () => {
      sideTab = sideTab === what ? "" : what;
      selected = null;
      picked = "";
      returning = false;
      drop();
      redraw();
      then?.();
    }, { "aria-label": name, "aria-pressed": String(sideTab === what), class: "ca-choice" }));
    const ofReview = !full && !code && !!whole.ofReview && !!desk();
    // The accepted map reads the same from its own review, which one press opens.
    const accepted = !full && !code && !ofReview && live.desk?.door && !live.desk.key && !snapshot.selected && actions.openAccepted && cap("team/architecture.open");
    if (!full && !code && desk()?.design || accepted && !snapshot.proposal) {
      side("Design", "Design", "design", accepted ? () => { if (sideTab === "design") actions.openAccepted(accepted, panel); } : null);
    }
    if (!full && !code && !ofReview && desk()?.comments().length) side("Requests", "Requests", "asked");
    if (ofReview && (live.desk.history.length || live.desk.comments().length)) side("History", "History", "past");
    const history = full || ofReview ? [] : snapshot.history?.length ? snapshot.history : snapshot.selected ? past : [];
    if (!ofReview && (history.length || snapshot.selected && !full || live.compare?.ref && !full) && actions.revision) menu(right, "history", "History", box => {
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
    const revisions = snapshot.revisions || [];
    if (!full && !code && actions.look) side("Code", "Look in the code", "look");
    if (!full && !code && !snapshot.selected && actions.conform) {
      const check = button(live.busy === "conform" ? "Comparing…" : "Compare with the code", event => actions.conform(event.currentTarget), { "aria-label": "Compare with the code", class: "ca-choice" });
      check.disabled = !!live.busy;
      right.append(check);
    }
    if (!full && !code && revisions.length) side("History", "Earlier revisions", "revisions");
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
        ["Point at a part or a line", "what it does, and its connections light up"],
        ["Press a part", "what it is and what it is connected with; one with parts inside opens"],
        ["Press a line", "what goes over it and how it is known"],
        ["Shift and a press, or Pick an area", "choose several parts together"],
        ...(live.canAsk && actions.ask ? [["Ask the Marshal about this", "what you chose goes with your next message"]] : []),
        ["Show, under the map", "switch a mark on everywhere; off, you see it where you point"],
        ["Drag, or arrow keys", "move the map; sideways also with the wheel"],
        ["Ctrl or ⌘ with the wheel, a pinch, + and −", "zoom"],
        ["Home or 0 · 1", "fit the whole map · 100% size"],
        ...(reviewed() ? [["Comment or ask for a change", "beside a part, a line or a framed area; the Marshal answers there"]] : []),
        ...(live.desk?.door ? [["Backspace", "one level up"]] : []),
        ["/ · F · Esc", "find a part · full window · one step back"]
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
    level = full ? null : button("100%", () => lens.actual(true), { "aria-label": "Actual size", title: "Actual size (1)", class: "ca-level" });
    zoom.append(button("−", () => full ? tell("zoom-out") : lens.scale(0.8, 0, 0, true), { "aria-label": "Zoom out" }),
      ...(level ? [level] : []),
      button("Fit", () => full ? tell("fit") : lens.fit(true), { "aria-label": "Fit" }),
      button("+", () => full ? tell("zoom-in") : lens.scale(1.25, 0, 0, true), { "aria-label": "Zoom in" }));
    right.append(zoom);
    const room = element("div", null, { class: "ca-zoom", role: "group", "aria-label": "Room for the map" });
    const roomButton = (what, name, hint, d) => {
      const item = button(null, () => widen(wide === what ? "" : what), { "aria-label": name, title: hint, "aria-pressed": String(wide === what), "data-wide-to": what, class: "ca-icon-btn" });
      const icon = shape("svg", { viewBox: "0 0 16 16", "aria-hidden": "true", class: "ca-icon" });
      icon.append(shape("path", { d }));
      item.append(icon);
      room.append(item);
    };
    roomButton("window", "Full window", "Full window (F)", "M2.500 3.500h11v9h-11zM2.500 6h11");
    if (document.fullscreenEnabled) roomButton("screen", "Full screen", "Full screen", "M2.500 6V2.500H6M10 2.500h3.500V6M13.500 10v3.500H10M6 13.500H2.500V10");
    right.append(room);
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
    // What is chosen would hide what the filter lights.
    const only = id => { focusOn = focusOn === id ? "" : id; selected = null; picked = ""; returning = false; drop(); };
    const switches = element("div", null, { class: "ca-fswitches" });
    const makeSwitch = (text, checked, click) => {
      const sw = button(null, () => { click(); redraw(); }, { role: "switch", "aria-checked": String(checked), "aria-label": text, class: "cv-switch ca-fswitch" });
      sw.append(element("i"), element("span", text));
      switches.append(sw);
    };
    if (hasFindings()) {
      makeSwitch("Only problem places", focusOn === "problems", () => only("problems"));
    }
    if (changedParts().length) {
      makeSwitch("Only changed places", focusOn === "changes", () => only("changes"));
    }
    if (switches.children.length) box.append(switches);
    if (activeFilterCount() > 0) {
      box.append(button("Reset filters", () => {
        severity = kindFilter = statusFilter = "";
        focusOn = "";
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
        nameOf(id).toLowerCase().includes(q) ||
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
      const hay = [part?.name || id, part?.purpose || "", ...(part?.files || [])].join(" ").toLowerCase();
      if (hay.includes(q)) {
        hits.push({ score: at(nameOf(id)), label: nameOf(id), sub: part?.parent ? "in " + nameOf(part.parent) : part?.purpose || "", aria: "Show " + nameOf(id), run: () => full ? actions.review?.("show", id) : reveal(id) });
      }
    }
    if (!full) {
      for (const [id, c] of Object.entries(snapshot.connections || {})) {
        const hay = [nameOf(c.from), nameOf(c.to), c.carries || "", c.imports || "", c.protocol || "", c.access || ""].join(" ").toLowerCase();
        if (hay.includes(q)) {
          const title = nameOf(c.from) + " → " + nameOf(c.to);
          hits.push({ score: 120 + at(title), label: title, sub: [c.carries || c.imports, c.access].filter(Boolean).join(" · ") || "connection", aria: "Show " + title, run: () => revealLine(id) });
        }
      }
      for (const { f, place } of allRawFindings()) {
        const hay = [f.title, f.evidence || "", f.source || "", f.kind || ""].join(" ").toLowerCase();
        if (hay.includes(q)) {
          hits.push({
            score: 140 + at(f.title),
            label: f.title,
            sub: [f.severity, place ? nameOf(place) : "project"].filter(Boolean).join(" · "),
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
    drop();
    redraw();
  }
  function go(name, from) {
    if (!name) return;
    view = name;
    selected = null;
    picked = logic = "";
    if (mode === "logic") mode = "parts";
    sideTab = "";
    drop();
    redraw();
    if (from) canvas.focus();
  }
  function showLogic(name) {
    mode = "logic";
    logic = name;
    focusOn = ""; // a filter speaks of parts; its button is not here to undo it
    drop();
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
    const fresh = drawn !== layout, position = places.get(drawing());
    drawn = layout;
    drawnAs = drawing();
    const svg = canvas = shape("svg", {
      class: "ca-canvas" + (fresh ? " ca-fresh" : ""),
      role: "group", tabindex: 0,
      "aria-label": "Architecture diagram. Arrow keys pan, plus and minus zoom, Home fits."
    });
    const small = shape("svg", { class: "ca-small", "aria-hidden": "true", viewBox: "0 0 " + layout.width + " " + layout.height });
    for (const n of layout.nodes) small.append(shape("rect", { x: n.x, y: n.y, width: n.width, height: n.height, rx: 6 }));
    const seen = shape("rect", { class: "ca-window" });
    small.append(seen);
    lens = camera(svg, layout, at => {
      for (const key of ["x", "y", "width", "height"]) seen.setAttribute(key, at[key]);
      small.setAttribute("data-shown", String(at.zoom > 1.04));
      if (level && at.scale > 0) level.textContent = Math.round(at.scale * 100) + "%";
    }, {
      wide: () => !!wide,
      framing: () => framing,
      frame: drawFrame,
      moving: hidePeek,
      empty: () => { if (selected || picked || region.size || sideTab) clear(); }
    });
    const toSmall = soft => event => {
      const box = small.getBoundingClientRect(), by = Math.max(layout.width / box.width, layout.height / box.height);
      lens.move(layout.width / 2 + (event.clientX - box.left - box.width / 2) * by, layout.height / 2 + (event.clientY - box.top - box.height / 2) * by, undefined, soft);
    };
    small.onclick = toSmall(true);
    small.onpointermove = event => { if (event.buttons & 1) toSmall(false)(event); };
    if (position) lens.restore(position);
    const grid = element("div", null, { class: "ca-grid" });
    const field = element("div", null, { class: "ca-field" });
    stage = element("div", null, { class: "ca-stage" });
    peek = element("div", null, { class: "ca-peek", role: "tooltip", "data-shown": "false" });
    foot = element("div", null, { class: "ca-foot" });
    stage.append(svg, small, peek);
    field.append(stage, foot);
    drawFoot();
    inspector = element("aside", null, { "aria-label": "Component details", "aria-live": "polite" });
    if (typeof ResizeObserver === "function") {
      let size = "";
      watcher = new ResizeObserver(() => {
        const box = svg.getBoundingClientRect(), now = Math.round(box.width) + "x" + Math.round(box.height);
        if (!svg.isConnected || svg !== canvas || now === size) return;
        size = now;
        hidePeek();
        lens.resized(0.58);
      });
      watcher.observe(svg);
    }
    const list = element("div", null, { class: "ca-list", role: "group", "aria-label": "Components" });
    grid.append(field, inspector);
    graph.append(grid, list);
    const marker = shape("marker", { id: arrow, orient: "auto", markerWidth: 9, markerHeight: 9, refX: 8, refY: 4.5 });
    marker.append(shape("path", { d: "M1 1L8 4.5L1 8", class: "ca-tip" }));
    svg.append(marker);
    drawAreas(svg, layout);
    lines = [];
    const later = Math.max(1, layout.width);
    for (const edge of layout.edges || []) {
      const d = softPath(edge.points), connection = ends(edge.id);
      const wire = shape("path", { d, "marker-end": "url(#" + arrow + ")" });
      if (!connection) wire.append(shape("title", {}, edge.caption || edge.id));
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
      const middle = edge.label_at || edgeMidpoint(edge.points) || edge.points[0];
      const at = { x: middle[0], y: middle[1] - 10, width: 0, height: 20 };
      g.onpointerenter = event => { if (!region.size) light(null, edge.id); if (event?.pointerType !== "touch") showPeek(edge.id, at, peekLine); };
      g.onpointerleave = () => { light(selected, picked); hidePeek(); };
      g.onfocus = () => { if (picked !== edge.id) showPeek(edge.id, at, peekLine); };
      g.onblur = hidePeek;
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
        fns.length ? count(fns.length, "function") : "",
        partLogic.length ? count(partLogic.length, "logic diagram") : "",
        partComments.length ? count(partComments.length, "comment") : "",
        part?.built ? part.built === "built" ? "built" : "differs from the architecture" : "",
        snapshot.code?.drill[id] ? "its files open" : ""
      ].filter(Boolean).join(", ");
      const group = shape("g", { role: "button", tabindex: 0, "aria-label": title, "aria-description": about, class: "ca-node", "data-change": change, transform: "translate(" + x + " " + y + ")" });
      const body = shape("g", { class: "ca-body", style: "--at:" + (x / later * 8).toFixed(1) });
      const text = 19, limit = Math.max(3, Math.floor((width - 22) / 10.4));
      const short = (words, n) => words.length > n ? words.slice(0, n - 1) + "…" : words;
      const under = logic ? snapshot.logic.kinds?.[id] || "" : area ? count(snapshot.layouts[area].nodes.length, "part") : part?.kind && !["component", "area", "module"].includes(part.kind) ? part.kind : "";
      if (area) body.append(shape("rect", { class: "ca-under", x: 6, y: 6, width, height, rx: 12 }));
      body.append(shape("rect", { class: "ca-box", width, height, rx: 12 }),
        ...twoLines(title, limit).map((words, i, all) => shape("text", { x: width / 2, y: height / 2 + (under ? 1 : text / 3) + (all.length > 1 ? i * 22 - 11 : 0), "text-anchor": "middle" }, short(words, limit))));
      if (under) body.append(shape("text", { class: "ca-kind", x: width / 2, y: height / 2 + (title.length > limit ? 30 : 21), "text-anchor": "middle" }, short(under, Math.floor(limit * 1.4))));
      if (change) body.append(shape("text", { class: "ca-tag", x: 10, y: -7 }, change));
      if (part?.built) body.append(shape("text", { class: "ca-tag ca-tag-" + part.built, x: width - 18, y: -7, "text-anchor": "end" }, part.built));
      // Every mark is drawn; which ones are seen is the matter of the layers.
      const mark = (name, cls, x, y, n) => {
        const g = shape("g", { class: name });
        g.append(shape("circle", { class: "ca-dot " + cls, cx: x, cy: y, r: 12 }), shape("text", { class: "ca-dot-n", x, y: y + 5, "text-anchor": "middle" }, String(n)));
        body.append(g);
      };
      if (bad) mark("ca-problem-mark", "ca-dot-" + worstSeverity(foundProblems), width - 1, 1, bad);
      if (fns.length) mark("ca-fn-mark", "ca-dot-fn-" + worstFuncStatus(fns), 1, height - 1, fns.length);
      if (!logic && partComments.length) {
        const waits = partComments.filter(c => !c.resolved);
        body.append(shape("circle", { class: "ca-comment-dot", cx: 4, cy: 4, r: 6, "data-state": waits.some(c => ["queued", "running"].includes(c.status)) ? "reading" : waits.length ? "open" : "closed" }));
      }
      if (partLogic.length) {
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
      const toggle = event => {
        hidePeek();
        if (event?.shiftKey) return together(id);
        if (area && selected !== id) return go(area, true);
        choose(selected === id ? null : id);
        if (selected && slides) lens.reveal(node, true, 330);
      };
      group.onclick = toggle;
      group.onfocus = () => {
        // A press finds its part where it is; the keyboard may come from afar.
        lens.reveal(node, false, slides && selected ? 330 : 0);
        if (selected !== id) showPeek(id, node, peekPart);
      };
      group.onblur = hidePeek;
      // A finger has no pointer to rest: its tap opens the details at once.
      group.onpointerenter = event => { if (!region.size) light(id); if (event?.pointerType !== "touch") showPeek(id, node, peekPart); };
      group.onpointerleave = () => { light(selected, picked); hidePeek(); };
      group.onkeydown = event => {
        if (event.key === "Escape" && selected) { choose(null); event.stopPropagation(); return; }
        if (event.key !== "Enter" && event.key !== " ") return;
        event.preventDefault();
        event.stopPropagation();
        toggle(event);
      };
      const chip = button(null, toggle, { "aria-label": "Select " + title, "data-change": change });
      chip.append(element("b", title), element("span", under || part?.purpose || ""));
      if (bad) chip.append(element("i", String(bad)));
      nodes.set(id, { group, chip, node });
      svg.append(group);
      list.append(chip);
    }
    const chosen = nodes.has(selected) ? selected : null, line = lines.some(l => l.id === picked) ? picked : "";
    region = new Set([...region].filter(id => nodes.has(id)));
    if (!region.size && sideTab === "region") sideTab = "";
    choose(null, "", true);
    if (chosen || line) choose(chosen, line);
    frameMode();
    // No name on the map is smaller than eleven pixels when it opens.
    if (!position) lens.open?.(0.58);
    find();
  }

  // What is lit: a part with its neighbours, or everything the filter means.
  function light(id, line = "") {
    const together = !id && !line && region.size > 0;
    const near = new Set(together ? region : [id]), one = line && ends(line);
    if (one) near.add(one.from).add(one.to);
    for (const { connection: c } of lines) {
      if (!id) break;
      if (c?.from === id) near.add(c.to);
      if (c?.to === id) near.add(c.from);
    }
    const close = !!(id || one || together);
    const dimming = !close && (filtersDimming() || ["problems", "changes", "logic", "functions"].includes(pointed));
    const meant = key => {
      // The button of a layer under the pointer shows where its marks are.
      if (pointed === "problems" || !pointed && focusOn === "problems") return problemsOf(key).length > 0;
      if (pointed === "changes" || !pointed && focusOn === "changes") return !!changeOf(key) || holds(key);
      if (pointed === "logic") return logicLinksOf(key).length > 0;
      if (pointed === "functions") return functionsOf(key).length > 0;
      if (kindFilter === "problems" || severity || (statusFilter && statuses.includes(statusFilter))) return problemsOf(key).length > 0;
      if (kindFilter === "functions" || (statusFilter && functionStatuses.includes(statusFilter))) return functionsOf(key).length > 0;
      return true;
    };
    for (const [key, { group }] of nodes) {
      group.setAttribute("class", "ca-node" + ((close ? near.has(key) : meant(key)) ? "" : " ca-dim"));
      group.setAttribute("data-lit", String(close && near.has(key)));
      group.setAttribute("data-chosen", String(region.has(key)));
    }
    for (const { id: name, g, d, connection: c, own } of lines) {
      const linked = one ? name === line : together ? !!c && region.has(c.from) && region.has(c.to) : !!id && !!c && (c.from === id || c.to === id);
      const edgeMatchesFilter = dimming && (
        ((pointed === "changes" || !pointed && focusOn === "changes") && !!changeOf(name)) ||
        ((pointed === "problems" || !pointed && (focusOn === "problems" || kindFilter === "problems" || severity || (statusFilter && statuses.includes(statusFilter)))) && problemsOf(name).length > 0)
      );
      // The lines of what is open can be reached with the keyboard as well.
      if (c) g.setAttribute("tabindex", linked ? "0" : "-1");
      if ((g.getAttribute("class") === "ca-edge ca-linked") !== linked) {
        // Only the moving dots go: a line taken out and put back would arrive once more.
        for (const dot of [...g.children].slice(own)) dot.remove();
        if (linked) stream(g, d, 3, 2.6);
      }
      g.setAttribute("class", "ca-edge" + (linked ? " ca-linked" : close && c || dimming && !edgeMatchesFilter ? " ca-dim" : ""));
    }
  }

  // ---- the row under the map: which marks are shown, and choosing an area
  function paintLayers() {
    const on = Object.keys(layerNames).filter(id => layerOn(id) || pointed === id || id === "functions" && (kindFilter === "functions" || functionStatuses.includes(statusFilter)));
    canvas.setAttribute("data-layers", logic ? "edges" : on.join(" "));
    canvas.setAttribute("data-edges", logic || on.includes("edges") ? "all" : "linked");
  }
  function drawFoot() {
    paintLayers();
    const row = element("div", null, { class: "ca-layers", role: "group", "aria-label": "Shown on the map" });
    const there = {
      edges: hasConnections(), access: hasAccessLetters(), logic: logicViews().length > 0 && [...diagrams.keys()].some(id => logicLinksOf(id).length),
      problems: allProblems().length, changes: changedParts().length, functions: hasFunctions(), areas: areasHere().length > 0
    };
    // These three the map always has; the others only with something to show.
    const offered = logic ? [] : Object.keys(layerNames).filter(id => there[id] || ["edges", "areas", "problems"].includes(id));
    if (offered.length) row.append(element("span", "Show", { class: "ca-layers-name", "aria-hidden": "true" }));
    for (const id of offered) {
      const [text, name, about] = layerNames[id], n = there[id];
      const item = button(null, () => {
        if (id === "changes" && comparing()) draftChanges = !draftChanges;
        else { layers[id] = !layers[id]; actions.keepLayers?.({ ...layers }); }
        // What was pressed shows its result at once, not the look ahead.
        pointed = "";
        item.setAttribute("aria-pressed", String(layerOn(id)));
        paintLayers();
        light(selected, picked);
      }, { "aria-label": name, title: name + ": " + about, "aria-pressed": String(layerOn(id)), class: "ca-layer ca-layer-" + id });
      item.append(element("i"), element("span", text));
      if (typeof n === "number") item.append(element("b", String(n)));
      const look = on => { pointed = on; paintLayers(); light(selected, picked); };
      item.onpointerenter = event => { if (event?.pointerType !== "touch" && !selected && !picked && !region.size) look(id); };
      item.onpointerleave = () => { if (pointed) look(""); };
      row.append(item);
    }
    const area = button("Pick an area", () => { framing = !framing; frameMode(); }, { "aria-label": "Pick an area", title: "Draw a frame around the parts you mean", "aria-pressed": String(framing), class: "ca-layer ca-area" });
    const hint = element("p", null, { class: "ca-hint" });
    foot.append(row, hint, area);
  }
  function frameMode() {
    canvas.setAttribute("data-framing", String(framing));
    for (const item of foot.querySelectorAll("button")) if (item.getAttribute("aria-label") === "Pick an area") item.setAttribute("aria-pressed", String(framing));
    const hint = foot.querySelectorAll("p")[0], read = snapshot.baseline?.commit;
    hint.textContent = framing ? "Drag over the parts."
      : logic ? "Select a step to see where it leads."
        : "Point at a part to see what it does. Press it for more." + (read ? " Read from the code at " + read.slice(0, 7) + "." : "");
    hint.setAttribute("data-shown", String(framing || !selected && !picked && !region.size));
  }
  let frameBox = null;
  function drawFrame(rect, done) {
    frameBox?.remove();
    frameBox = null;
    if (rect) {
      frameBox = shape("rect", { ...rect, class: "ca-frame", rx: 6 });
      canvas.append(frameBox);
    }
    const area = rect || done;
    if (!area) return;
    const touched = [...nodes].filter(([, { node: n }]) => n.x <= area.x + area.width && n.x + n.width >= area.x && n.y <= area.y + area.height && n.y + n.height >= area.y).map(([id]) => id);
    if (rect) { for (const [id, { group }] of nodes) group.setAttribute("data-chosen", String(touched.includes(id))); return; }
    framing = false;
    if (touched.length) gather(touched, area); else { choose(selected, picked, true); frameMode(); }
  }
  // An area is a frame around its parts, under everything else. Where a part of
  // something else would stand inside it, that frame would lie: then the area has
  // several frames with its name, as few as hold its own parts alone.
  function framesOf(mine, nodes) {
    const around = some => {
      const x = Math.min(...some.map(n => n.x)) - 16, y = Math.min(...some.map(n => n.y)) - 34;
      return { x, y, width: Math.max(...some.map(n => n.x + n.width)) + 16 - x, height: Math.max(...some.map(n => n.y + n.height)) + 16 - y };
    };
    const alone = some => {
      const { x, y, width, height } = around(some);
      return !nodes.some(n => !mine.includes(n) && n.x < x + width && n.x + n.width > x && n.y < y + height && n.y + n.height > y);
    };
    if (alone(mine)) return [around(mine)];
    const groups = [];
    for (const n of mine) {
      const near = groups.find(g => alone([...g, n]));
      if (near) near.push(n);
      else groups.push([n]);
    }
    return groups.filter(alone).map(around);
  }
  function drawAreas(svg, layout) {
    for (const area of areasHere()) {
      const mine = layout.nodes.filter(n => area.parts.includes(n.id));
      const pick = () => gather(area.parts, null, area);
      const frames = framesOf(mine, layout.nodes);
      for (const [i, { x, y, width, height }] of frames.entries()) {
        const g = shape("g", { class: "ca-group", role: "button", tabindex: i ? -1 : 0, "aria-label": "Area " + area.name });
        g.append(shape("rect", { x, y, width, height, rx: 16 }), shape("text", { x: x + 12, y: y + 20 }, area.name + (frames.length > 1 ? " " + (i + 1) + "/" + frames.length : "")));
        if (frames.length > 1) g.append(shape("title", {}, area.name + " is one area. It is drawn in " + frames.length + " places, because other parts stand between its own."));
        g.onclick = pick;
        g.onkeydown = event => { if (event.key !== "Enter" && event.key !== " ") return; event.preventDefault(); event.stopPropagation(); pick(); };
        svg.append(g);
      }
    }
  }
  // rect is the frame that chose them, when it was one; area is a named one.
  function gather(ids, rect = null, area = null) {
    region = new Set(ids);
    regionArea = area;
    regionRect = rect && region.size ? { x: rect.x, y: rect.y, width: rect.width, height: rect.height, view } : null;
    returning = false;
    sideTab = region.size ? "region" : "";
    choose(null, "", true);
  }
  // Shift and a press takes one part in or out.
  function together(id) {
    const next = new Set(region.size ? region : selected ? [selected] : []);
    if (!next.delete(id)) next.add(id);
    gather(next);
  }
  function drop() {
    region = new Set();
    regionRect = regionArea = null;
    framing = false;
    if (sideTab === "region") sideTab = "";
  }
  function clear() {
    drop();
    sideTab = "";
    returning = false;
    choose(null);
  }

  // ---- what the pointer is on, told beside it. Nothing on the map moves.
  function hidePeek() {
    clearTimeout(peekTimer);
    peek?.setAttribute("data-shown", "false");
  }
  function showPeek(id, at, fill) {
    hidePeek();
    if (framing || id === selected || id === picked) return;
    const card = peek, eye = lens;
    peekTimer = setTimeout(() => {
      if (card !== peek || eye !== lens) return;
      card.replaceChildren();
      fill(card, id);
      placePeek(card, eye.place(at), id);
      card.setAttribute("data-shown", "true");
    }, 130);
  }
  // Beside the part, where it covers least of the others.
  function placePeek(card, at, id) {
    const box = canvas.getBoundingClientRect(), covered = slides && inspector.parentNode?.getAttribute("data-side") === "over" ? 320 : 0;
    const room = box.width - covered, w = card.offsetWidth || 270, h = card.offsetHeight || 90, gap = 12;
    const inX = x => Math.max(8, Math.min(room - w - 8, x)), inY = y => Math.max(8, Math.min(box.height - h - 8, y));
    const mid = at.left + at.width / 2 - w / 2, level = at.top + at.height / 2 - h / 2;
    const spots = [[inX(mid), at.top + at.height + gap], [inX(mid), at.top - h - gap], [at.left + at.width + gap, inY(level)], [at.left - w - gap, inY(level)]];
    const others = nodes.size > 120 ? [] : [...nodes].filter(([key]) => key !== id).map(([key, { node, group }]) => [lens.place(node), group.getAttribute("data-lit") === "true" ? 3 : 1]);
    const over = (x, y, o) => Math.max(0, Math.min(x + w, o.left + o.width) - Math.max(x, o.left)) * Math.max(0, Math.min(y + h, o.top + o.height) - Math.max(y, o.top));
    let best = null, least = Infinity;
    for (const [x, y] of spots) {
      const out = Math.max(0, 8 - x) + Math.max(0, x + w + 8 - room) + Math.max(0, 8 - y) + Math.max(0, y + h + 8 - box.height);
      const cost = out * 1e4 + over(x, y, at) * 20 + others.reduce((sum, [o, weight]) => sum + over(x, y, o) * weight, 0);
      if (cost < least) { least = cost; best = [inX(x), inY(y)]; }
    }
    if (card.style) { card.style.left = best[0] + "px"; card.style.top = best[1] + "px"; }
  }
  const cutTo = (text, most) => { const one = String(text || "").replace(/\s+/g, " ").trim(); return one.length > most ? one.slice(0, most - 1).trimEnd() + "…" : one; };
  function peekPart(card, id) {
    card.append(element("b", nameOf(id)));
    if (logic) {
      const says = [snapshot.logic.actors?.[id], snapshot.logic.kinds?.[id]].filter(Boolean).join(" · ");
      if (says) card.append(element("p", says));
      const out = lines.filter(l => l.connection?.from === id).map(l => nameOf(l.connection.to));
      if (out.length) card.append(element("small", "leads to " + out.join(", ")));
      return;
    }
    const purpose = snapshot.parts?.[id]?.purpose, all = Object.values(snapshot.connections || {});
    if (purpose) card.append(element("p", cutTo(purpose, 170)));
    const bad = problemsOf(id).length, fns = functionsOf(id).length, steps = logicLinksOf(id).length, change = changeOf(id);
    card.append(element("small", [
      areaView(id) && count(snapshot.layouts[areaView(id)].nodes.length, "part") + " inside",
      all.filter(c => c.to === id).length + " in, " + all.filter(c => c.from === id).length + " out",
      change && (change === "new" ? "new" : change), bad && count(bad, "problem"), fns && count(fns, "function"), steps && "logic drawn"
    ].filter(Boolean).join(" · ")));
  }
  function peekLine(card, id) {
    const c = ends(id);
    card.append(element("b", nameOf(c.from) + " → " + nameOf(c.to)));
    if (logic) {
      const when = drawn.edges.find(e => e.id === id)?.caption;
      if (when && !when.includes(" → ")) card.append(element("p", when));
      return;
    }
    const over = [c.carries || c.imports, c.protocol].filter(Boolean).join(" · "), bad = problemsOf(id).length;
    if (over) card.append(element("p", cutTo(over, 170)));
    const more = [c.access && c.access + ": " + accessLong(c.access), c.origin === "planned" && "planned, not in the code yet", changeOf(id), bad && count(bad, "problem")].filter(Boolean).join(" · ");
    if (more) card.append(element("small", more));
  }

  // ---- room for the map: the whole window, or the whole screen
  function widen(next) {
    if (next === wide) return;
    const had = wide;
    if (next === "screen") wideBefore = had;
    wide = next;
    if (next) root.setAttribute("data-wide", next); else root.removeAttribute?.("data-wide");
    for (const item of controls.querySelectorAll("button")) {
      const what = item.getAttribute("data-wide-to");
      if (what) item.setAttribute("aria-pressed", String(what === next));
    }
    hidePeek();
    if (next === "screen") {
      // The whole page goes along, so that answers and questions stay on the screen.
      document.documentElement?.requestFullscreen?.().catch(() => { if (wide === "screen") widen("window"); });
    } else if (had === "screen" && document.fullscreenElement) document.exitFullscreen?.().catch(() => {});
  }
  // The browser itself ends the full screen, with Escape too.
  const screenChanged = () => { if (wide === "screen" && !document.fullscreenElement) widen(wideBefore); };
  // One Escape is one step back: an open list, what was typed to find, the
  // frame, what is chosen, then the room.
  function back() {
    if (opened) { opened = ""; redraw(); return true; }
    if (query) { query = finder.value = ""; find(); return true; }
    if (framing) { framing = false; drawFrame(null); frameMode(); return true; }
    if (returning || selected || picked || region.size || sideTab) {
      const from = selected ? nodes.get(selected)?.group : null;
      clear();
      from?.focus();
      return true;
    }
    if (wide) { widen(""); return true; }
    return false;
  }
  function keys(event) {
    if (event.defaultPrevented || event.isComposing || event.ctrlKey || event.metaKey || event.altKey || !lastFrame || !layouts().length) return;
    const inside = root.contains(event.target), typing = /^(?:input|textarea|select)$/i.test(event.target?.tagName || "");
    // Outside the view these keys belong to the page, unless the map fills it all.
    if (!inside && !(wide && (!event.target || event.target === document.body))) return;
    if (event.key === "Escape") { if (!full && !back() || full && !wideOff()) return; }
    else if (typing || full) return;
    else if (event.key === "/") finder?.focus();
    else if (event.key === "f" || event.key === "F") widen(wide ? "" : "window");
    else if (event.key === "Backspace" && live.desk?.door && (code || view?.startsWith("sub:")) && !logic) {
      if (code?.dir) openCode(code.part);
      else if (code) leaveCode();
      else {
        const from = view.slice(4), up = snapshot.parts?.[from]?.parent;
        go(up && areaView(up) || layouts().find(n => !n.startsWith("sub:") && snapshot.layouts[n].nodes.some(x => x.id === from)) || layouts()[0], true);
      }
    }
    else if (event.key === "?") { opened = opened === "help" ? "" : "help"; redraw(); }
    else return;
    event.preventDefault();
    event.stopPropagation();
  }
  const wideOff = () => { if (!wide) return false; widen(""); return true; };
  const holds = area => !!areaView(area) && changedParts().some(id => {
    for (let up = snapshot.parts?.[id]?.parent, n = 0; up && n < 12; up = snapshot.parts?.[up]?.parent, n++) if (up === area) return true;
    return false;
  });

  // ---- what stands beside the map
  function choose(id, line = "", keep = false) {
    if (!keep) drop();
    hidePeek();
    selected = id;
    picked = line;
    if (id || line) sideTab = "";
    for (const [key, { group, chip }] of nodes) {
      group.setAttribute("aria-pressed", String(key === id));
      chip.setAttribute("aria-pressed", String(key === id));
    }
    light(id, line);
    frameMode();
    inspector.replaceChildren();
    const inside = element("div", null, { class: "ca-inside" });
    inspector.append(inside);
    const hasSide = !!(id || line || returning || sideTab);
    if (hasSide) inspector.parentNode?.setAttribute("data-side", slides ? "over" : "open");
    if (returning) drawReturn(inside);
    else if (sideTab === "info") drawRevisionInfo(inside);
    else if (sideTab === "design" && live.desk) panels.design(inside);
    else if (sideTab === "past" && desk()) panels.history(inside);
    else if (sideTab === "asked" && desk()) panels.asked(inside);
    else if (sideTab === "revisions") drawRevisions(inside);
    else if (sideTab === "look") drawLook(inside);
    else if (sideTab === "compare") drawCompare(inside);
    else if (sideTab === "region") drawRegion(inside);
    else if (sideTab.startsWith("area:")) drawArea(inside, sideTab.slice(5));
    else if (line) drawLine(inside, line);
    else if (id) (logic ? drawStep : snapshot.code ? drawCodePart : drawPart)(inside, id);
    else drawSummary(inside);
    drawNews();
    bring(hasSide);
    if (hasSide) return;
    // With nothing to say beside it the map has the whole width, and a part
    // that is chosen later slides its details over it.
    slides = !inside.children.length;
    inspector.parentNode?.setAttribute("data-side", slides ? "none" : "open");
  }
  // On a narrow screen the details stand under the map. What was just opened is
  // brought into sight, with the lower part of the map still above it.
  let brought = null;
  function bring(open) {
    const now = open ? whereNow() + returning : "", before = brought;
    brought = now;
    if (!open || before === null || before === now) return;
    const top = inspector.getBoundingClientRect?.().top;
    if (!(top > globalThis.innerHeight * 0.62)) return;
    const still = matchMedia("(prefers-reduced-motion:reduce)").matches;
    inspector.scrollIntoView?.({ block: "start", behavior: still ? "auto" : "smooth" });
  }
  // Over the lower edge of the map: an answer that came, or what holds the
  // Accept back, when the place it is about is not open beside the map.
  function drawNews() {
    newsBox?.remove?.();
    newsBox = null;
    if (!desk() || !stage) return;
    const here = placeHere(), at = here && placeKey(here), open = place => !!at && placeKey(place) === at;
    const box = element("div");
    if (live.desk.said) {
      if (open(placeOfRequest(live.desk.said.request))) live.desk.said.seen = true;
      if (!live.desk.said.seen) panels.news(box);
    }
    const accept = live.accept;
    if (!box.children.length && whole.proposal && accept?.blocked && sideTab !== "past") {
      const place = accept.why === "unsent" ? accept.place : accept.why === "request" ? placeOfRequest(accept.request) : null;
      if (place && !open(place)) {
        const note = element("div", null, { class: "ca-news", role: "status" });
        note.append(element("p", "Accept waits: " + accept.reason), button("Show it", () => showPlace(place), { "aria-label": "Show " + sayPlace(place), class: "ca-quiet" }),
          accept.why === "unsent" ? button("Clear it", () => live.desk.clear(place), { "aria-label": "Clear the words that were not sent", class: "ca-quiet" })
            : button("Withdraw", () => live.desk.withdraw(accept.request.id), { "aria-label": "Withdraw the open request", class: "ca-quiet" }));
        box.append(note);
      }
    }
    if (!box.children.length) return;
    newsBox = [...box.children][0];
    stage.append(newsBox);
  }
  function row(host, name, about, click, tone = "") {
    const item = button(null, click, { "aria-label": name, class: "ca-row " + tone });
    item.append(element("b", name), element("span", about));
    host.append(item);
  }

  const list = (items, most, sep = ", ") => items.slice(0, most).join(sep) + (items.length > most ? " and " + (items.length - most) + " more" : "");
  // label names the place in few words; place is {kind, id, parts, lines} and
  // goes with the revision of the map that is on screen.
  function askButton(host, label, place, text = "Ask the Marshal about this", cls = "ca-ask", words = "") {
    if (!live.canAsk || !actions.ask || !place) return;
    const item = button(null, event => actions.ask({ parts: [], lines: [], ...place, name: label, words }, event.currentTarget),
      { "aria-label": text + ": " + label, title: "It goes with your next message", class: cls });
    const icon = shape("svg", { viewBox: "0 0 16 16", "aria-hidden": "true", class: "ca-icon" });
    icon.append(shape("path", { d: "M2.500 3.500h11v7.500H7L4 13.500V11H2.500z" }));
    item.append(icon, element("span", text));
    host.append(item);
  }
  function drawRegion(host) {
    const ids = [...region], inner = lines.filter(l => l.connection && region.has(l.connection.from) && region.has(l.connection.to));
    const what = logic ? "step" : "part", title = regionArea?.name || count(ids.length, what) + " chosen";
    topic(host, title, () => canvas);
    askButton(host, regionArea?.name || (ids.length === 1 ? nameOf(ids[0]) : count(ids.length, what) + ": " + list(ids.map(nameOf), 3)),
      !logic && { kind: "area", id: regionArea?.id || "", parts: ids, lines: inner.map(l => l.id) });
    if (!logic && !snapshot.selected && actions.comment) host.append(button("Ask for a change of these", () => {
      returnText = ids.map(nameOf).join(", ") + ": " + returnText;
      returning = true;
      full = false;
      sideTab = "";
      redraw();
      graph.querySelectorAll("textarea")[0]?.focus();
    }, { "aria-label": "Ask for a change of these parts", class: "ca-quiet ca-link" }));
    host.append(element("p", "Shift and a press on the map takes a " + what + " in or out.", { class: "ca-muted" }));
    const place = reviewed() && areaPlace();
    if (place) panels.requests(host, place, title);
    else if (reviewed() && !logic) host.append(element("p", "To ask for a change of several parts at once, draw a frame around them with Pick an area.", { class: "ca-muted" }));
    heading(host, logic ? "Steps" : "Parts");
    for (const id of ids) row(host, nameOf(id), logic ? snapshot.logic.actors?.[id] || "" : cutTo(snapshot.parts?.[id]?.purpose, 90), () => nodes.has(id) ? choose(id) : reveal(id));
    if (inner.length) {
      heading(host, "Connections between them");
      for (const l of inner) row(host, nameOf(l.connection.from) + " → " + nameOf(l.connection.to), logic ? "" : [l.connection.carries || l.connection.imports, l.connection.access].filter(Boolean).join(" · "), () => choose(null, l.id));
    }
  }
  function heading(host, text) { host.append(element("h3", text)); }

  function drawSummary(host) {
    if (logic) {
      host.append(element("h2", logic), element("p", snapshot.logic.sources?.[logic] || snapshot.logic.source || ""));
      return;
    }
    if (snapshot.code) {
      const { part, folder, kind } = snapshot.code;
      host.append(element("h2", whole.parts[part]?.name || part), element("p", (kind === "packages" ? "Its Go packages and who imports whom." : "Its files and who uses whom.") + (folder ? "\n" + folder : "")));
      if (reviewed()) host.append(element("p", "Press a " + (kind === "packages" ? "package" : "file") + " to see what it uses, or to ask for a change of it.", { class: "ca-muted" }));
      return;
    }
    const inside = view.startsWith("sub:") ? view.slice(4) : "";
    if (inside) {
      host.append(element("h2", nameOf(inside)));
      const purpose = snapshot.parts?.[inside]?.purpose;
      if (purpose) host.append(element("p", purpose));
      if (snapshot.members?.[inside]?.length || snapshot.areas?.[inside]?.length) {
        host.append(button("Area details", () => openArea(inside), { "aria-label": "Area details for " + nameOf(inside), class: "ca-quiet" }));
      }
      askButton(host, nameOf(inside), { kind: "part", id: inside });
      if (reviewed()) {
        const place = placeOf("component", inside);
        if (place) panels.requests(host, place, nameOf(inside));
        if (["changed"].includes(changeOf(inside))) panels.changes(host, "component", inside);
      }
      if (snapshot.ofReview) panels.builder(host, inside);
      const crossing = Object.entries(snapshot.connections || {}).filter(([id, c]) => !drawnHere(id) && isInside(c.from, inside) !== isInside(c.to, inside));
      if (crossing.length) {
        heading(host, "Outside this area");
        for (const [id, c] of crossing.slice(0, 12)) {
          const far = isInside(c.from, inside) ? c.to : c.from;
          row(host, nameOf(c.from) + " → " + nameOf(c.to), [c.carries || c.imports, c.access].filter(Boolean).join(" · "), () => diagrams.has(far) ? reveal(far) : revealLine(id));
        }
        if (crossing.length > 12) host.append(element("p", crossing.length - 12 + " more in the parts themselves", { class: "ca-muted" }));
      }
    } else if (snapshot.purpose) {
      host.append(element("p", snapshot.purpose));
    }
    const areas = areasHere();
    if (areas.length) {
      heading(host, "Areas");
      for (const a of areas) row(host, a.name, count(a.parts.length, "part"), () => gather(a.parts, null, a));
    }
    const problems = allProblems(), changes = changedParts();
    if (problems.length && focusOn !== "changes" && kindFilter !== "functions") {
      heading(host, "Problems");
      for (const { f, place } of problems.slice(0, 6)) {
        row(host, f.title, [diagrams.has(place) ? nameOf(place) : drawnIn(place) && ends(place) ? nameOf(ends(place).from) + " → " + nameOf(ends(place).to) : "", f.evidence].filter(Boolean).join(" · "),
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
      for (const id of changes.slice(0, 8)) row(host, nameOf(id), changeOf(id) + " · " + (snapshot.parts?.[id]?.purpose || ""), () => reveal(id), "ca-row-new");
    }
    const comments = snapshot.proposal && !(reviewed() && panels.overview(host)) ? reviewComments() : [];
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
    topic(host, "Compare with " + label, () => controls.querySelector?.('[aria-label="Earlier revisions"]'));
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
      for (const item of d.addedParts) row(host, item.after.name || item.id, item.after.purpose || "added", () => reveal(item.id), "ca-row-new");
    }
    if (d.changedParts.length) {
      heading(host, "Changed parts · " + d.changedParts.length);
      for (const item of d.changedParts) {
        const card = element("div", null, { class: "ca-cmp-card" });
        const headBtn = button(item.after.name || item.id, () => reveal(item.id), { "aria-label": "Show " + (item.after.name || item.id), class: "ca-cmp-title" });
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
        card.append(element("b", item.before.name || item.id), element("p", item.before.purpose || "Removed in this revision."));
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

  // Every revision there was, the newest first. Each can be opened, and compared
  // with the newest.
  function drawRevisions(host) {
    topic(host, "History", () => controls.querySelector?.('[aria-label="Earlier revisions"]'));
    for (const r of snapshot.revisions || []) {
      const box = element("div", null, { class: "ca-info-card" }), at = Date.parse(r.made);
      box.append(element("b", "Revision " + r.number + (r.number === snapshot.revision ? " · on the map" : "")), element("span", r.accepted ? "accepted" : "not accepted", { class: "ca-pill ca-pill-" + (r.accepted ? "ok" : "muted") }));
      if (r.why) box.append(element("p", r.why));
      if (r.engine || r.model) box.append(element("p", "Drawn by " + [r.engine, r.model].filter(Boolean).join(" · "), { class: "ca-muted" }));
      box.append(element("p", [at > 0 && new Date(at).toLocaleString([], { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit", hourCycle: "h23" }), count(r.parts, "part"), count(r.lines, "connection")].filter(Boolean).join(" · "), { class: "ca-muted" }));
      const newest = r.number === (snapshot.now || snapshot.revision), ref = "THEN:" + r.number, acts = element("div", null, { class: "ca-part-acts" });
      if (actions.revision && r.number !== snapshot.revision) acts.append(button(newest ? "Back to now" : "Open it", () => actions.revision(newest ? "" : ref), { "aria-label": newest ? "Open the newest revision" : "Open revision " + r.number, class: "ca-quiet ca-small-btn" }));
      if (actions.compare && !newest && !snapshot.selected) acts.append(button("Compare", () => actions.compare(live.compare?.ref === ref ? "" : ref), { "aria-label": "Compare with revision " + r.number, "aria-pressed": String(live.compare?.ref === ref), class: "ca-quiet ca-small-btn" }));
      if (acts.children.length) box.append(acts);
      host.append(box);
    }
  }

  // ---- looking something up in the code
  const looks = { find: ["Name", "Where something is defined"], uses: ["Uses", "Where a name is used"], search: ["Words", "Lines with these words"], related: ["Together", "Files that belong with a file"], overview: ["Overview", "The largest pieces of the code"] };
  let look = { what: "", text: "", offset: 0, before: [], answer: null, place: null, note: "", busy: false }, looked = 0;
  function lookUp(what = look.what, text = look.text, offset = 0, before = []) {
    look = { ...look, what, text, offset, before, place: null, note: "" };
    if (what !== "overview" && !text.trim()) { look.answer = null; looked++; look.busy = false; return redraw(); }
    look.busy = true;
    const mine = ++looked;
    const done = d => {
      if (mine !== looked) return;
      look = { ...look, busy: false, answer: d?.answer || null, note: d?.answer ? "" : d?.text || "This could not be read." };
      if (sideTab === "look") redraw();
    };
    actions.look({ what, text: text.trim(), offset }).then(done, () => done(null));
    redraw();
  }
  function openLines(at) {
    const mine = ++looked;
    const done = d => {
      if (mine !== looked) return;
      look = { ...look, busy: false, place: d?.place || null, note: d?.place ? "" : d?.text || "This could not be read." };
      if (sideTab === "look") redraw();
    };
    look.busy = true;
    actions.look({ what: "lines", text: at.file, from: at.from, to: Math.max(at.to || 0, at.from + 24) }).then(done, () => done(null));
    redraw();
  }
  function drawLook(host) {
    const offered = Object.keys(looks).filter(id => live.looks?.[id]);
    if (!offered.includes(look.what)) look.what = offered[0] || "";
    topic(host, "In the code", () => controls.querySelector?.('[aria-label="Look in the code"]'));
    const ways = element("div", null, { class: "ca-picks", role: "group", "aria-label": "How to look" });
    for (const id of offered) ways.append(button(looks[id][0], () => lookUp(id), { "aria-label": looks[id][1], "aria-pressed": String(look.what === id) }));
    const field = element("input", null, { type: "search", class: "cv-find", "aria-label": "What to look for", placeholder: looks[look.what]?.[1] || "", autocomplete: "off", spellcheck: "false" });
    field.value = look.text;
    field.oninput = () => { look.text = field.value; };
    field.onkeydown = event => { if (event.key !== "Enter") return; event.preventDefault(); event.stopPropagation(); lookUp(); };
    host.append(ways);
    if (look.what !== "overview") host.append(field, button("Look", () => lookUp(), { "aria-label": "Look", class: "ca-accept" }));
    else if (!look.answer && !look.busy) host.append(button("Show it", () => lookUp(), { "aria-label": "Show the overview", class: "ca-accept" }));
    if (look.busy) host.append(element("p", "Reading…", { class: "ca-muted", role: "status" }));
    if (look.note) host.append(element("p", look.note, { class: "ca-muted", role: "status" }));
    if (look.place) {
      const p = look.place;
      host.append(button("Back to what was found", () => { look.place = null; redraw(); }, { "aria-label": "Back to what was found", class: "ca-quiet" }), element("h3", p.file + ":" + p.from), element("pre", p.text, { class: "ca-code-lines", tabindex: 0 }));
      if (p.cut) host.append(element("p", "Only a part of it is shown.", { class: "ca-muted" }));
      return;
    }
    const answer = look.answer;
    if (!answer || look.busy) return;
    if (answer.note) host.append(element("p", answer.note, { class: "ca-muted" }));
    if (!answer.places?.length) host.append(element("p", "Nothing was found.", { class: "ca-muted" }));
    for (const at of answer.places || []) {
      row(host, at.name || at.file, [at.kind, at.file + (at.from ? ":" + at.from : ""), at.name ? cutTo(at.text, 90) : cutTo(at.text, 160)].filter(Boolean).join(" · "), () => live.looks?.lines && openLines(at));
      const acts = element("div", null, { class: "ca-part-acts" });
      for (const id of ["uses", "related"]) if ((id === "related" ? at.file : at.name) && live.looks?.[id] && look.what !== id) acts.append(button(id === "uses" ? "Where it is used" : "What belongs with its file", () => lookUp(id, id === "uses" ? at.name : at.file), { "aria-label": id === "uses" ? "Where is it used: " + at.name : "What belongs with " + at.file, class: "ca-quiet ca-small-btn" }));
      if (acts.children.length) host.append(acts);
    }
    const turn = element("div", null, { class: "ca-part-acts" });
    if (look.before.length) turn.append(button("Earlier ones", () => lookUp(look.what, look.text, look.before.at(-1), look.before.slice(0, -1)), { "aria-label": "Earlier ones", class: "ca-quiet" }));
    if (answer.next) turn.append(button("More", () => lookUp(look.what, look.text, answer.next, [...look.before, look.offset]), { "aria-label": "More", class: "ca-quiet" }));
    if (turn.children.length) host.append(turn);
    if (actions.index) host.append(button("Read the code again", event => actions.index(event.currentTarget), { "aria-label": "Read the code again", class: "ca-quiet ca-link" }));
  }

  function drawArea(host, areaId) {
    const label = areaId || "Whole contract";
    topic(host, label, () => controls.querySelector?.('[aria-label="Revision details"]') || canvas);
    if (areaId) askButton(host, nameOf(areaId), { kind: "part", id: areaId });
    const detail = areaId ? snapshot.parts?.[areaId] : null;
    if (detail?.purpose) host.append(element("p", detail.purpose));
    if (areaId && areaView(areaId)) {
      host.append(button("Open its " + count(snapshot.layouts[areaView(areaId)].nodes.length, "part"), () => go(areaView(areaId), true), { "aria-label": "Open " + areaId, class: "ca-accept" }));
    }
    const areaFindings = (snapshot.areas?.[areaId] || []).filter(matchesFinding);
    if (areaFindings.length) {
      heading(host, "Findings");
      for (const f of areaFindings) problem(host, f, areaId);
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
    host.append(element("h2", "What should be different"), element("p", (live.draws ? live.draws + ", as in the open conversation," : "The Marshal") + " reads it and draws the next revision. You accept it before it counts."));
    const text = element("textarea", null, { "aria-label": "What should be different", maxlength: 8000, rows: 5, placeholder: "What should be different?" });
    const send = button("Draw it anew", event => actions.comment(text.value.trim(), event.currentTarget), { "aria-label": "Draw it anew", class: "ca-accept" });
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
    topic(host, nameOf(id), () => nodes.get(id)?.group);
    askButton(host, nameOf(id), { kind: "part", id });
    drawTalk(host, id);
    if (changeOf(id)) host.append(element("p", changeOf(id) === "new" ? "New in this map" : cap1(changeOf(id)) + " in this map", { class: "ca-badge" }));
    if (detail?.purpose) {
      host.append(element("p", detail.purpose));
      if (detail.compiled) host.append(element("p", "Purpose stated by a model", { class: "ca-origin-tag" }));
    }
    if (snapshot.ofReview && detail?.name && detail.name !== id) host.append(element("p", id, { class: "ca-path" }));
    if (detail?.built) host.append(element("p", detail.built === "built" ? "Built as drawn" : "The code differs from the architecture", { class: "ca-origin-tag ca-built-" + detail.built }));
    if (areaView(id)) {
      const areaActs = element("div", null, { class: "ca-part-acts" });
      areaActs.append(button("Open its " + count(snapshot.layouts[areaView(id)].nodes.length, "part"), () => go(areaView(id), true), { "aria-label": "Open " + nameOf(id), class: "ca-accept" }));
      if (snapshot.members?.[id]?.length || snapshot.areas?.[id]?.length) {
        areaActs.append(button("Area members", () => openArea(id), { "aria-label": "Area members of " + id, class: "ca-quiet" }));
      }
      host.append(areaActs);
    }
    codeButton(host, id);
    if (snapshot.proposal && changeOf(id) === "changed") panels.changes(host, "component", id);
    const talk = reviewed() && placeOf("component", id), talked = talk && panels.requests(host, talk, nameOf(id));
    const chose = snapshot.ofReview && panels.builder(host, id);
    const steps = logicLinksOf(id);
    if (layerOn("logic") && steps.length) {
      heading(host, "How it works");
      for (const name of steps) row(host, name, "", () => showLogic(name), "ca-row-new");
    } else if (layerOn("logic") && logicViews().length) host.append(element("p", "No logic drawing covers this part.", { class: "ca-muted" }));
    const allPartFindings = rawFindingsOf(id);
    const shownFindings = showClosedFindings.has(id) ? allPartFindings : problemsOf(id);
    for (const f of shownFindings) problem(host, f, id);
    if (allPartFindings.length > shownFindings.length) {
      const hiddenCount = allPartFindings.length - shownFindings.length;
      host.append(button("Show " + count(hiddenCount, "more finding") + " (filtered or closed)", () => { showClosedFindings.add(id); choose(id); }, { "aria-label": "Show all findings for " + id, class: "ca-quiet ca-small-btn" }));
    } else if (showClosedFindings.has(id) && allPartFindings.length > problemsOf(id).length) {
      host.append(button("Hide closed or filtered findings", () => { showClosedFindings.delete(id); choose(id); }, { "aria-label": "Hide closed findings for " + id, class: "ca-quiet ca-small-btn" }));
    }

    drawRead(host, id);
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
        if (diagrams.has(other)) row(host, nameOf(other), label, () => reveal(other));
        else if (drawnIn(edgeId)) row(host, nameOf(other), label, () => revealLine(edgeId));
        else host.append(element("p", nameOf(other) + (label ? " · " + label : "")));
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
      facts.append(element("dt", "Inside"), element("dd", nameOf(detail.parent)));
    }
    if (detail?.file_count) fact("Files", String(detail.file_count));
    if (detail?.covers?.length) fact("Covers", detail.covers.slice(0, 40).join("\n"));
    const builder = snapshot.proposal && !chose ? live.review?.state?.builders?.[id] : "";
    if (builder) fact("Builder", builder === "auto" ? "The Marshal picks" : builder);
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

    if (!layerOn("logic") && steps.length) {
      heading(host, "How it works");
      for (const name of steps) row(host, name, "", () => showLogic(name));
    }

    if (snapshot.proposal && !talked && !live.desk?.asking) {
      drawReviewComments(host, id);
    }
    drawBuilder(host, id);
    drawNotes(host, record || { id });
  }

  // Who builds the part. Every press is kept at once.
  function drawBuilder(host, id) {
    if (!actions.builder || snapshot.selected || !live.engines?.length) return;
    const now = snapshot.builders?.[id] || { engine: "", model: "", effort: "" }, engine = live.engines.find(e => e.id === now.engine);
    const model = engine?.models.find(m => m.id === now.model), levels = model?.efforts || engine?.levels || [];
    heading(host, "Who builds this part");
    const picks = (name, usual, list, chosen, who) => {
      const box = element("div", null, { class: "ca-picks", role: "group", "aria-label": name });
      for (const o of [{ id: "", name: usual }, ...list]) box.append(button(o.name, event => o.id !== chosen && actions.builder(id, who(o.id), event.currentTarget), { "aria-label": name + ": " + o.name, "aria-pressed": String(o.id === chosen) }));
      host.append(box);
    };
    picks("Engine for this part", "The Marshal picks", live.engines, now.engine, engine => ({ engine, model: "", effort: "" }));
    if (engine?.models.length) picks("Model for this part", "Usual model", engine.models, now.model, model => ({ engine: engine.id, model, effort: "" }));
    if (engine && levels.length) picks("Thinking for this part", "Usual thinking", levels, now.effort, effort => ({ engine: engine.id, model: now.model, effort }));
  }

  // When an engine read what happens in the part, and a press to do it now.
  function drawRead(host, id) {
    if (snapshot.selected || !(actions.readPart || actions.inside)) return;
    const said = element("p", "", { class: "ca-muted", role: "status" }), again = actions.readPart && button("Read what happens in it", event => actions.readPart(id, nameOf(id), event.currentTarget), { "aria-label": "Read what happens in " + nameOf(id), class: "ca-quiet ca-small-btn" });
    if (again) again.disabled = live.job?.state === "running";
    host.append(said, ...(again ? [again] : []), ...(again && live.reads ? [element("p", live.reads + " reads it, as in the open conversation.", { class: "ca-muted" })] : []));
    actions.inside?.(id).then(d => {
      if (d?.status !== "done") return;
      said.textContent = !d.read ? "No engine has read yet what happens in it." :
        "An engine read what happens in it" + (d.made ? " on " + new Date(d.made).toLocaleString(undefined, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hourCycle: "h23" }) : "") + "." + (d.old ? " Its files have changed since." : "");
    });
  }

  // A talk with the Marshal that stays beside the part, and work on it for a
  // worker. The same talk stands in the conversation.
  function drawTalk(host, id) {
    talkBox = null;
    if (!live.canAsk || !(actions.talk || actions.order)) return;
    const box = element("div", null, { class: "ca-beside" }), said = element("div", null, { role: "log", "aria-label": "Talk about " + nameOf(id) }), key = "part:" + id;
    const words = element("textarea", null, { "aria-label": "Words about " + nameOf(id), rows: 2, maxlength: 8000, placeholder: "Ask about it, or say what a worker should do" });
    const place = () => ({ kind: "part", id, name: nameOf(id), words: words.value.trim() }), acts = element("div", null, { class: "ca-picks" });
    const sent = d => { if (d) { besideWords.delete(id); words.value = ""; ready(); } };
    const ask = actions.talk && button("Ask here", event => actions.talk(place(), event.currentTarget).then(sent), { "aria-label": "Ask here about " + nameOf(id) });
    const give = actions.order && button("Give it to a worker", event => actions.order({ ...place(), engine: besideEngine }, event.currentTarget).then(d => {
      sent(d);
      if (d) told.textContent = "A worker has it. It stands in Tasks.";
    }), { "aria-label": "Give this work on " + nameOf(id) + " to a worker" });
    const told = element("p", "", { class: "ca-muted", role: "status" });
    function ready() {
      if (words.value) besideWords.set(id, words.value); else besideWords.delete(id);
      for (const b of [ask, give]) if (b) b.disabled = !words.value.trim();
    }
    words.value = besideWords.get(id) || "";
    words.oninput = ready;
    acts.append(...[ask, give].filter(Boolean));
    box.append(said, words, acts);
    if (give && live.engines?.length > 1) {
      const who = element("div", null, { class: "ca-picks", role: "group", "aria-label": "Who builds it" });
      for (const e of [{ id: "", name: snapshot.builders?.[id]?.engine ? "As chosen for this part" : "Usual engine" }, ...live.engines]) {
        const pick = button(e.name, () => { besideEngine = e.id; for (const b of who.children) b.setAttribute("aria-pressed", String(b === pick)); }, { "aria-label": "Built by: " + e.name, "aria-pressed": String(besideEngine === e.id) });
        who.append(pick);
      }
      box.append(who);
    }
    box.append(told);
    ready();
    talkBox = { said, key };
    drawSaid();
    host.append(box);
  }
  function drawSaid() {
    if (!talkBox) return;
    const all = live.talks?.[talkBox.key] || [], state = { waits: "It waits for its turn in the conversation.", runs: "The Marshal is answering…", failed: "The answer did not come to its end." };
    talkBox.said.replaceChildren(...all.flatMap(m => [element("p", "You: " + m.you, { class: "ca-muted" }), m.text && element("p", m.text, { class: "ca-said" }), state[m.state] && element("p", state[m.state], { class: "ca-muted" })].filter(Boolean)));
  }

  // One package or file of a part, as the code has it.
  function drawCodePart(host, id) {
    const dir = snapshot.code.drill[id], file = snapshot.code.kind === "files";
    topic(host, nameOf(id), () => nodes.get(id)?.group);
    host.append(element("p", pathOf(id), { class: "ca-path" }));
    const purpose = snapshot.parts[id]?.purpose;
    if (purpose && !file) host.append(element("p", purpose));
    if (dir) {
      const wait = codeAsked?.dir === dir;
      host.append(button(wait ? "Reading the code…" : "Open its files", () => openCode(code.part, dir), { "aria-label": "Open the files of " + nameOf(id), "aria-busy": String(wait), class: "ca-accept" + (wait ? " ca-waiting" : "") }));
      if (codeSaid?.part === code.part) host.append(element("p", codeSaid.text, { class: "ca-muted", role: "status" }));
    }
    const place = reviewed() && placeOf("component", id);
    if (place) panels.requests(host, place, nameOf(id), file);
    for (const [name, mine, far] of [["Used by", "to", "from"], ["Uses", "from", "to"]]) {
      const found = Object.entries(snapshot.connections).filter(([, c]) => c[mine] === id);
      if (found.length) heading(host, name);
      for (const [, c] of found) row(host, nameOf(c[far]), c.carries || "", () => reveal(c[far]));
    }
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
    if (actions.comment && !snapshot.selected) {
      host.append(button("Ask for a change of this", () => {
        returnAbout = id;
        returning = true;
        full = false;
        sideTab = "";
        if (!returnText.trim()) returnText = (snapshot.parts?.[id] ? nameOf(id) : nameOf(ends(id).from) + " → " + nameOf(ends(id).to)) + ": ";
        redraw();
        graph.querySelectorAll("textarea")[0]?.focus();
      }, { "aria-label": "Ask for a change of " + (snapshot.parts?.[id] ? nameOf(id) : "this connection"), class: "ca-quiet ca-link" }));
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
    if (!logic) askButton(host, nameOf(c.from) + " → " + nameOf(c.to), { kind: "line", id });
    const talk = !logic && reviewed() && placeOf("connection", id), talked = talk && panels.requests(host, talk, nameOf(c.from) + " → " + nameOf(c.to));
    const facts = element("dl");
    const fact = (name, value) => { if (value) facts.append(element("dt", name), element("dd", value)); };
    if (logic) {
      fact("When", drawn.edges.find(e => e.id === id)?.caption);
    } else {
      const change = changeOf(id);
      if (change) host.append(element("p", change === "new" ? "New in this map" : cap1(change) + " in this map", { class: "ca-badge" }));
      if (change === "changed" && snapshot.proposal) panels.changes(host, "connection", id);
      for (const f of problemsOf(id)) problem(host, f, id);
      fact(c.stated ? "Carries · stated by a model" : "Carries", c.carries);
      fact("How", c.protocol);
      fact("Access", c.access ? c.access + " · " + accessLong(c.access) : "");
      fact("Uses", c.imports);
      fact("How it is known", { extracted: "Read from the code", planned: "Planned; the code does not have it yet", stated: "Stated, not proved by the code" }[c.origin]);
      const since = elements.get(id)?.changed_revision;
      fact("Changed in revision", since > 1 ? String(since) : "");
    }
    heading(host, "Between");
    for (const key of [c.from, c.to]) row(host, nameOf(key), logic ? snapshot.logic.actors?.[key] || "" : snapshot.parts?.[key]?.purpose || "", other(key));
    if (facts.children.length) host.append(facts);
    if (!logic && snapshot.proposal && !talked && !live.desk?.asking) drawReviewComments(host, id);
    if (!logic) drawNotes(host, elements.get(id) || { id });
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
    drawNotes(host, elements.get(id));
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

  function problem(host, f, place) {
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
    if (f.since) box.append(element("small", "Since " + new Date(f.since).toLocaleDateString(undefined, { month: "short", day: "numeric" }), { class: "ca-prov" }));
    if (actions.plan && f.followed && !snapshot.selected && ["open", "planned"].includes(f.status)) {
      const planned = f.status === "planned";
      box.append(button(planned ? "Not planned any more" : "It will be mended", event => actions.plan(f.id, !planned, event.currentTarget), { "aria-label": (planned ? "Not planned any more: " : "It will be mended: ") + cutTo(f.title, 60), class: "ca-quiet ca-small-btn" }));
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
    askButton(box, cutTo(f.title, 60), snapshot.parts?.[place] ? { kind: "part", id: place } : snapshot.connections?.[place] ? { kind: "line", id: place } : null, "Ask about this problem", "ca-ask ca-ask-small", f.title);
    host.append(box);
  }

  function reveal(id) {
    if (code && !diagrams.has(id) && whole.parts?.[id]) leaveCode(false);
    if (!diagrams.has(id)) return false;
    returning = false;
    sideTab = "";
    if (logic || !nodes.has(id)) {
      logic = "";
      if (mode === "logic") mode = "parts";
      drop();
      view = diagrams.get(id);
      selected = id;
      redraw();
    }
    choose(id);
    lens.reveal(nodes.get(id).node, true, slides ? 330 : 0);
    nodes.get(id).group.focus();
    return true;
  }

  const drawnHere = id => lines.some(l => l.id === id);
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
    const key = entry ? entry[0] : anchor;
    if (entry && key.startsWith("area:")) { openArea(key.slice(5)); return true; }
    // A step or a transition of a logic drawing has no record of its own.
    if (!entry && !snapshot?.ofReview && !snapshot?.logic?.kinds?.[key] && !snapshot?.logic?.ends?.[key] && !snapshot?.parts?.[key] && !snapshot?.connections?.[key]) return false;
    return reveal(key) || revealLine(key) || revealStep(key);
  }
  function revealStep(key) {
    const has = (name, what) => (snapshot.logic.layouts[name][what] || []).some(x => x.id === key);
    const name = logicViews().find(name => has(name, "nodes") || has(name, "edges"));
    if (!name) return false;
    if (logic !== name) showLogic(name);
    if (nodes.has(key)) choose(key); else choose(null, key);
    (nodes.get(key)?.group || lines.find(l => l.id === key)?.g)?.focus();
    return true;
  }

  // ---- the full review, on demand
  function showReview() {
    // With the review's own address on the Board its page is not needed.
    const there = !live.desk?.door && !live.desk?.asking && (!!lastFrame.review && !lastFrame.review.readOnly || !!live.reviewOpen);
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

  // The view closes: the map gives the window back and remembers its place.
  function leave() {
    widen("");
    hidePeek();
    const project = projectOf(lastFrame);
    if (!project || !drawnAs || !lens) return;
    places.set(drawnAs, lens.position());
    stood.set(project, { view: code ? comeFrom : view, mode, logic, selected: code ? null : selected, picked: code ? "" : picked, region: code ? new Set() : region, places });
  }
  // Something runs beside the map: only the lines above it are drawn anew.
  function tell(beside) {
    live = { ...live, job: beside.job, index: beside.index, talks: beside.talks };
    drawSaid();
    const at = bands.contains(document.activeElement) && document.activeElement.getAttribute("aria-label");
    drawBands();
    if (at) [...bands.querySelectorAll("button")].find(b => b.getAttribute("aria-label") === at)?.focus();
  }
  function dispose() {
    leave();
    watcher?.disconnect();
  }

  return { update, tell, reviewHost, select, clearDraft, returned, leave, dispose, keys, screenChanged };
}
