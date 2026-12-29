import "./console-ask.js";
import {sectionDraft} from "./console-places.js";
import "./console-reading.js"; // for the plan in a question, which console-ask.js shows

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
  const fingers = new Map();
  const bound = (n, extent) => Math.max(0, Math.min(extent, n));
  const clamp = z => Math.max(0.5, Math.min(16, z));
  function paint(cx, cy, z) {
    const w = width / z, h = height / z, box = canvas.getBoundingClientRect();
    canvas.setAttribute("viewBox", [cx - w / 2, cy - h / 2, w, h].join(" "));
    moved?.({ x: cx - w / 2, y: cy - h / 2, width: w, height: h, zoom: z, scale: Math.min(box.width / w, box.height / h) });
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
  function fit(soft) {
    move(layout.width / 2, layout.height / 2, 1, soft);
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
  fit();
  return { fit, actual, scale, layout, move, position: () => ({ x, y, zoom }),
    restore(position) { move(position.x, position.y, position.zoom); },
    resized() { paint(x, y, zoom); },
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

// ---- a first level that is too large for the screen
// Its names could not be read where the layout of the level is shown whole. So its areas are
// put into rows that fill the room there is, and a line is one curve that goes around the parts
// between its ends.
const bigLetter = 9.4; // about how wide a letter in the name of an area is there
const readable = 12; // the height in pixels below which a name on the map is not shown at first

// The narrowest box in which each of these names stands on two lines, whole.
function boxFor(names) {
  for (let width = 170; width < 260; width += 10) {
    const limit = Math.floor((width - 22) / 10.4);
    if (names.every(name => twoLines(name, limit).every(line => line.length <= limit))) return width;
  }
  return 260;
}

// Room on a narrow screen has no end downwards: the page scrolls there.
function arrange(layout, areas, room, nameOf, endsOf) {
  const all = layout.nodes.map(n => n.id), free = new Set(all), width = boxFor(all.map(nameOf)), height = 78, endless = room.height === Infinity;
  const wires = (layout.edges || []).map(edge => ({ edge, ends: endsOf(edge.id) })).filter(w => w.ends && w.ends.from !== w.ends.to);
  // Who uses the others stands before those that are used.
  const flow = new Map(all.map(id => [id, 0]));
  for (const { edge, ends } of wires) { const n = edge.both ? 0 : edge.holds?.length || 1; flow.set(ends.from, flow.get(ends.from) + n); flow.set(ends.to, flow.get(ends.to) - n); }
  const first = (a, b) => flow.get(b) - flow.get(a) || all.indexOf(a) - all.indexOf(b);
  const groups = areas.map(area => ({ area, parts: area.parts.filter(id => free.delete(id)).sort(first) })).filter(g => g.parts.length);
  const mean = g => g.parts.reduce((sum, id) => sum + flow.get(id), 0) / g.parts.length;
  groups.sort((a, b) => mean(b) - mean(a));
  for (const id of [...free].sort(first)) groups.push({ area: null, parts: [id] });
  const most = Math.max(...groups.map(g => g.parts.length)), side = 18, head = 40, foot = 18, edge = 18;
  // The widest gaps that leave the names readable: a line is easier to follow in them.
  let best = null;
  for (const [gapX, gapY, between] of endless ? [[36, 30, 34]] : [[90, 70, 84], [64, 54, 66], [40, 36, 46], [28, 26, 30]]) {
    // An area is as wide as its parts, and at least as its name.
    const wideOf = (columns, i) => Math.max(columns * width + (columns - 1) * gapX + 2 * side, groups[i].area ? Math.min(groups[i].area.name.length * bigLetter + 28, 330) : 0), highOf = rows => rows * height + (rows - 1) * gapY + head + foot;
    for (let rows = 1; rows <= most; rows++) {
      const columns = groups.map(g => Math.ceil(g.parts.length / rows)), widths = new Set();
      for (let i = 0; i < groups.length; i++) for (let j = i, sum = -between; j < groups.length; j++) widths.add(sum += wideOf(columns[j], j) + between);
      for (const limit of widths) {
        if (columns.some((n, i) => wideOf(n, i) > limit)) continue;
        const shelves = [];
        let used = Infinity;
        columns.forEach((n, i) => {
          if (used + between + wideOf(n, i) > limit) { shelves.push([]); used = -between; }
          shelves.at(-1).push(i);
          used += between + wideOf(n, i);
        });
        const high = shelves.map(shelf => highOf(Math.max(...shelf.map(i => Math.ceil(groups[i].parts.length / columns[i])))));
        const total = { width: limit + 2 * edge, height: high.reduce((a, b) => a + b + between, -between) + 2 * edge };
        const scale = Math.min(room.width / (total.width + 28), room.height / (total.height + 28), endless ? 0.66 : Infinity);
        if (!best || scale > best.scale + 0.001 || scale > best.scale - 0.001 && total.height < best.total.height) best = { scale, shelves, columns, high, limit, total, wideOf, highOf, gapX, gapY, between };
      }
    }
    if (best.scale * 19 >= readable * 1.2) break;
  }
  const { shelves, columns, high, limit, wideOf, highOf, gapX, gapY, between } = best;
  // Where everything stands when the areas and their parts come in this order.
  function put(order, inner) {
    const nodes = new Map(), frames = [];
    let y = edge, next = 0, fits = true;
    shelves.forEach((shelf, row) => {
      const here = shelf.map(() => order[next++]);
      // The row is filled: what is left is given to its areas.
      const left = limit - here.reduce((sum, i) => sum + wideOf(columns[i], i) + between, -between), more = Math.min(Math.max(left, 0) / here.reduce((n, i) => n + columns[i], 0), 70);
      if (left < -0.5) fits = false;
      let x = edge + (left - more * here.reduce((n, i) => n + columns[i], 0)) / 2;
      for (const i of here) {
        const parts = inner[i], wide = columns[i], w = wideOf(wide, i) + more * wide, step = width + gapX + more, inset = (w - (wide - 1) * step - width) / 2, rows = Math.ceil(parts.length / wide), spare = high[row] - highOf(rows);
        if (groups[i].area) frames.push({ area: groups[i].area, at: { x, y, width: w, height: high[row], name: 27 } });
        parts.forEach((id, k) => {
          const line = Math.floor(k / wide), mine = Math.min(wide, parts.length - line * wide);
          nodes.set(id, { id, x: x + inset + (k % wide) * step + (wide - mine) * step / 2, y: y + head + line * (height + gapY) + spare * (line + 1) / (rows + 1), width, height });
        });
        x += w + between;
      }
      y += high[row] + between;
    });
    return { nodes, frames, fits };
  }
  // How hard its lines are to follow: they are long, or they go under a box that is not theirs.
  function trouble(nodes) {
    let sum = 0;
    for (const { ends } of wires) {
      const a = nodes.get(ends.from), b = nodes.get(ends.to), dx = b.x - a.x, dy = b.y - a.y;
      sum += Math.hypot(dx, dy);
      for (const n of nodes.values()) {
        if (n === a || n === b) continue;
        const t = Math.max(0, Math.min(1, ((n.x - a.x) * dx + (n.y - a.y) * dy) / (dx * dx + dy * dy || 1)));
        if (Math.abs(a.x + t * dx - n.x) < width / 2 && Math.abs(a.y + t * dy - n.y) < height / 2) sum += 260;
      }
    }
    return sum;
  }
  let order = groups.map((_, i) => i), inner = groups.map(g => g.parts), now = put(order, inner), least = trouble(now.nodes);
  const swapped = (list, i, j) => list.map((x, k) => k === i ? list[j] : k === j ? list[i] : x);
  const same = (i, j) => columns[i] === columns[j] && Math.ceil(groups[i].parts.length / columns[i]) === Math.ceil(groups[j].parts.length / columns[j]) || shelves.some(s => s.includes(order.indexOf(i)) && s.includes(order.indexOf(j)));
  for (let round = 0, better = wires.length <= 400; better && round < 8; round++) {
    better = false;
    const attempt = (o, n) => { const then = put(o, n), sum = trouble(then.nodes); if (then.fits && sum < least - 1) { [order, inner, now, least, better] = [o, n, then, sum, true]; } };
    for (let i = 0; i < order.length; i++) for (let j = i + 1; j < order.length; j++) if (same(order[i], order[j])) attempt(swapped(order, i, j), inner);
    for (let g = 0; g < groups.length; g++) for (let i = 0; i < inner[g].length; i++) for (let j = i + 1; j < inner[g].length; j++) attempt(order, inner.map((list, k) => k === g ? swapped(list, i, j) : list));
  }
  const nodes = layout.nodes.map(n => now.nodes.get(n.id));
  const edges = wires.map(({ edge, ends }) => ({ ...edge, ...curve(now.nodes.get(ends.from), now.nodes.get(ends.to), nodes, best.total.width) }));
  return { nodes, edges, frames: now.frames, width: best.total.width, height: best.total.height, scale: best.scale, arranged: [gapX, ...shelves.map(shelf => shelf.map(i => columns[i]).join("+"))].join(" ") };
}

// One curve from box to box. It bends as little as it can without going under another box.
function curve(from, to, nodes, width) {
  const mid = n => [n.x + n.width / 2, n.y + n.height / 2], a = mid(from), b = mid(to), far = Math.hypot(b[0] - a[0], b[1] - a[1]) || 1;
  const others = nodes.filter(n => n !== from && n !== to), within = (n, [x, y], room) => x > n.x - room && x < n.x + n.width + room && y > n.y - room && y < n.y + n.height + room;
  let best = null;
  for (const bend of [0, 0.08, -0.08, 0.16, -0.16, 0.26, -0.26, 0.38, -0.38, 0.52, -0.52, 0.7, -0.7]) {
    const c = [(a[0] + b[0]) / 2 - (b[1] - a[1]) * bend, (a[1] + b[1]) / 2 + (b[0] - a[0]) * bend];
    const on = t => [0, 1].map(i => (1 - t) ** 2 * a[i] + 2 * t * (1 - t) * c[i] + t * t * b[i]);
    let start = 0, end = 1, cost = Math.abs(bend) * far;
    while (start < 0.5 && within(from, on(start), 5)) start += 0.004;
    while (end > 0.5 && within(to, on(end), 5)) end -= 0.004;
    for (let t = start; t <= end; t += 0.025) { const p = on(t); if (p[0] < 0 || p[0] > width) cost += 40; for (const n of others) if (within(n, p, 6)) cost += 60; }
    if (!best || cost < best.cost) best = { cost, on, start, end };
  }
  // The piece between the boxes is again a curve of this kind.
  const { on, start, end } = best, p = on(start), q = on(end), m = on((start + end) / 2), c = [0, 1].map(i => 2 * m[i] - (p[i] + q[i]) / 2), short = n => n.toFixed(1);
  return { points: [p, m, q], label_at: m, d: "M" + p.map(short).join(" ") + "Q" + c.map(short).join(" ") + " " + q.map(short).join(" ") };
}

const count = (n, one, many = one + "s") => n + " " + (n === 1 ? one : many);
const severities = ["error", "warning", "info"];
const statuses = ["open", "planned", "fixing", "fixed", "verified"];
const functionStatuses = ["works", "partial", "stub", "dead", "unknown"];
const revisionName = ref => (ref.kind === "THEN" ? "Before · revision " : "Now · revision ") + ref.revision;
const refLabel = key => {
  const [kind, rev] = String(key || "").split(":");
  return rev ? revisionName({ kind, revision: Number(rev) }) : String(key || "");
};
// A name that is longer than its box is wide stands on two lines, parted
// between two words where that leaves both short enough.
function twoLines(name, limit) {
  if (name.length <= limit) return [name];
  const space = name.lastIndexOf(" ", limit);
  return space > 0 ? [name.slice(0, space), name.slice(space + 1)] : [name.slice(0, limit), name.slice(limit)];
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
          (a.carries || "") !== (b.carries || "") || a.origin !== b.origin) {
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
    for (const list of Object.values(snap?.findings || {})) {
      for (const f of list) out.set(f.id, f);
    }
    return out;
  };
  const bf = collectFindings(before), nf = collectFindings(now);
  const newFindings = [...nf.entries()].filter(([k]) => !bf.has(k)).map(([, f]) => f);
  const goneFindings = [...bf.entries()].filter(([k]) => !nf.has(k)).map(([, f]) => f);
  return { partChanges, edgeChanges, addedParts, removedParts, changedParts, addedEdges, removedEdges, changedEdges, newFindings, goneFindings };
}

let diagramNumber = 0;

// The marks a map can carry. A mark that is switched off is still seen on what
// the pointer is on and on what is chosen.
const layerNames = { // the word on the button, its full name, what it marks
  edges: ["Connections", "Show all connections", "every line; off, only the lines of a part"],
  logic: ["Logic tags", "Show logic tags", "the parts whose steps are drawn"],
  problems: ["Problems", "Show problems", "where something is wrong"],
  changes: ["Changes", "Show changes", "what is new or changed"],
  functions: ["Functions", "Show functions", "how far the functions of a part are"],
  areas: ["Areas", "Show areas", "which parts belong together"]
};
const layerDefaults = { edges: true, logic: false, problems: true, changes: true, functions: false, areas: true };
// kept is what the page remembers of an earlier choice, if anything.
const layersFrom = kept => Object.fromEntries(Object.entries(layerDefaults).map(([id, on]) => [id, typeof kept?.[id] === "boolean" ? kept[id] : on]));

// Where the reader stood in a project's map when the view closed.
const stood = new Map();

// One instance per project. Call update(frame, snapshot, live) after each read; snapshot
// is null for a missing map. live is what the page knows beside it: how far a drawing is,
// the accept, the comparison. tell(live) brings only news of what runs beside the map.
// Call leave() when the view closes and dispose() when the instance goes. The owner of the
// instance hands on the page's keys, with keys(event), and the change of the browser's full
// screen. actions.layers is what was kept of the marks, actions.keepLayers(layers) keeps them.
export function architecture(root, actions = {}) {
  const panel = element("section", null, { class: "ca-panel", "aria-label": "Architecture" });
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
  root.replaceChildren(head, bands, panel);
  root.setAttribute("class", "ca-root");
  root.setAttribute("data-review", "none");
  const arrow = "ca-arrow-" + ++diagramNumber;
  const showClosedFindings = new Set();
  let regionArea = null;   // the named area that is chosen
  let snapshot, view, selected, inspector, lens, canvas, lastFrame, live = {};
  let nodes = new Map(), diagrams = new Map(), lines = [];
  let focusOn = "", query = "", results, opened = "", returning = false, returnText = "", drawn, drawnAs = "", finder, slides = false;
  let talkBox = null, besideEngine = ""; // the open talk beside a part, and who builds
  let changes;
  const besideWords = id => sectionDraft(projectOf(lastFrame), "map", "part", id);
  let picked = "", logic = "", mode = "parts"; // mode: "parts" | "logic"
  let severity = "", kindFilter = "", statusFilter = "";
  let sideTab = ""; // "" | "info" | "compare" | "region" | "revisions" | "look" | "area:<id>"
  const layers = layersFrom(actions.layers);
  let showsChanges = true; // what a comparison found is shown each time anew
  let pointed = "";        // the layer whose button is under the pointer
  let region = new Set(), framing = false; // parts chosen together, by a frame or with Shift
  let stage, peek, peekTimer, foot, level, watcher;
  let wide = "", wideBefore = ""; // "" | "window" | "screen"
  const places = new Map();       // by drawing, where the reader left it
  const arrangements = new Map(); // and how it was arranged then
  let arranged = "";              // how a large first level was put into the room, or ""
  let bundles = new Map();        // the lines that hold several connections, by their id
  let lastCompareRef = "", compareDiff = null;

  // The areas of the drawing that is on screen, with the parts of them that are on it.
  const areasHere = () => logic || !snapshot ? [] : (snapshot.groups?.[view] || []).map(a => ({ ...a, parts: (a.parts || []).filter(id => nodes.has(id) || snapshot.layouts[view]?.nodes.some(n => n.id === id)) })).filter(a => a.parts.length);
  const layerOn = id => id === "changes" ? showsChanges : layers[id];
  const drawing = () => logic ? "logic:" + logic : "map:" + view + arranged;
  const layouts = () => Object.keys(snapshot?.layouts || {}).filter(id => snapshot.layouts[id].nodes?.length).sort();
  const logicViews = () => Object.keys(snapshot?.logic?.layouts || {}).filter(id => snapshot.logic.layouts[id].nodes?.length).sort();
  // A step or a connection by the name a person reads.
  const nameOf = id => logic ? snapshot.logic.labels?.[id] || id : snapshot?.parts?.[id]?.name || id;
  const ends = id => logic ? snapshot.logic.ends?.[id] && { from: snapshot.logic.ends[id][0], to: snapshot.logic.ends[id][1] } : snapshot.connections?.[id] || bundles.get(id);
  // The connections of the map that a line on the screen stands for.
  const held = id => bundles.get(id)?.holds || [id];
  const between = c => c.both ? " ↔ " : " → ";
  // Inside a part, a box with its ID stands for the files that belong to no part in it. It
  // has a name of its own there, and nothing to open.
  const ownFiles = id => !logic && view === "sub:" + id && snapshot?.own?.[id] || null;
  const titleOf = id => ownFiles(id)?.name || nameOf(id);
  const opens = id => ownFiles(id) ? "" : areaView(id);
  const innerParts = id => (snapshot.layouts?.["sub:" + id]?.nodes || []).filter(n => n.id !== id).length;
  // The lines between its own files and the parts in it are told inside it only.
  const linksOf = id => {
    const within = new Set((snapshot.layouts?.["sub:" + id]?.edges || []).map(e => e.id)), own = !!ownFiles(id);
    return Object.entries(snapshot.connections || {}).filter(([edge, c]) => (c.from === id || c.to === id) && within.has(edge) === own);
  };
  const areaView = id => snapshot.layouts?.["sub:" + id]?.nodes?.length ? "sub:" + id : "";
  const logicLinksOf = id => (snapshot?.logic?.links?.[id] || []).filter(name => logicViews().includes(name));

  const changeOf = id => compareDiff?.partChanges[id] || compareDiff?.edgeChanges[id] || "";
  // One change for all that a line holds.
  const lineChange = id => { const all = [...new Set(held(id).map(changeOf))]; return all.length === 1 ? all[0] : "changed"; };
  const changedParts = () => [...diagrams.keys()].filter(changeOf);

  const findingsOf = id => snapshot?.findings?.[id] || [];
  function matchesFinding(f) {
    if (kindFilter === "functions") return false;
    if (severity && f.severity !== severity) return false;
    if (statusFilter) return statuses.includes(statusFilter) && f.status === statusFilter;
    return !["fixed", "verified"].includes(f.status);
  }
  const problemsOf = id => findingsOf(id).filter(matchesFinding);
  const allFindings = () => Object.entries(snapshot?.findings || {}).flatMap(([place, list]) => list.map(f => ({ f, place })));
  const allProblems = () => allFindings().filter(({ f }) => matchesFinding(f));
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
  const hasFunctions = () => Object.values(snapshot?.functions || {}).some(list => list?.length > 0);
  const isInside = (id, area) => {
    for (let up = id, n = 0; up && n < 12; up = snapshot.parts?.[up]?.parent, n++) if (up === area) return true;
    return false;
  };
  const hasFilterable = () => allFindings().length > 0 || hasFunctions() || changedParts().length > 0;
  const activeFilterCount = () => (severity ? 1 : 0) + (kindFilter ? 1 : 0) + (statusFilter ? 1 : 0) + (focusOn ? 1 : 0);
  const hasRevisionInfo = () => !!(snapshot && (hasFunctions() || snapshot.notice));
  const worstSeverity = list => list.some(f => f.severity === "error") ? "bad" : list.some(f => f.severity === "warning") ? "warn" : "info";
  const worstFuncStatus = list => list.some(f => f.status === "dead") ? "bad" : list.some(f => f.status === "partial" || f.status === "stub") ? "warn" : list.some(f => f.status === "works") ? "ok" : "muted";
  const filtersDimming = () => !!(focusOn || severity || kindFilter || statusFilter);

  function update(frame, next, beside = live) {
    const previous = document.activeElement;
    const focusKey = (panel.contains(previous) || head.contains(previous) || bands.contains(previous)) && previous.getAttribute("aria-label");
    if (!changes) {
      changes = sectionDraft(projectOf(frame), "map", "changes");
      returnText = changes.read() || "";
    }
    lastFrame = frame;
    live = beside || {};
    if (returning && !next) returning = false;
    const kept = whereNow(), caret = previous && panel.contains(previous) && typeof previous.selectionStart === "number" ? [previous.selectionStart, previous.selectionEnd] : null;
    const scrolled = inspector?.scrollTop || 0;
    snapshot = next;
    nodes = new Map();
    diagrams = new Map();
    for (const name of layouts()) for (const node of snapshot.layouts[name].nodes) if (name !== "sub:" + node.id) diagrams.set(node.id, name);
    bundles = new Map(layouts().flatMap(name => (snapshot.layouts[name].edges || []).filter(e => e.holds)).map(e => {
      const own = e.holds.map(id => snapshot.connections[id]);
      return [e.id, { from: e.ends[0], to: e.ends[1], both: !!e.both, holds: e.holds, stated: own.every(c => c?.stated) }];
    }));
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
    if (scrolled && inspector && whereNow() === kept) inspector.scrollTop = scrolled;
    if (focusKey) [...head.querySelectorAll("[aria-label]"), ...bands.querySelectorAll("[aria-label]"), ...panel.querySelectorAll("[aria-label]")].find(
      item => item.getAttribute("aria-label") === focusKey
    )?.focus();
    if (caret && document.activeElement?.getAttribute?.("aria-label") === focusKey) document.activeElement.setSelectionRange?.(...caret);
  }
  const redraw = () => update(lastFrame, snapshot, live);
  const whereNow = () => [view, logic, selected || "", picked, sideTab, [...region].join()].join(" ");

  const projectOf = frame => frame?.folder || "";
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
      return "Draft of revision " + snapshot.proposal.revision + " waits for you" +
        " · " + count(parts, "part") + (what ? " · " + what : "");
    }
    const revision = snapshot.revision;
    return "Revision " + revision + " is accepted · " + count(parts, "part") + (compareDiff ? " · comparing with " + refLabel(live.compare.ref) : "");
  }

  function drawHead() {
    line.textContent = sentence();
    verdict.replaceChildren();
    const accept = live.accept;
    if (snapshot?.proposal && accept) {
      if (actions.comment) {
        verdict.append(button("Change it", () => { returning = !returning; sideTab = ""; redraw(); (returning ? graph.querySelectorAll("textarea")[0] : null)?.focus(); },
          { "aria-label": "Say what should be different", "aria-expanded": String(returning), class: "ca-quiet" }));
      }
      const yes = button(accept.pending ? "Accepting…" : "Accept", event => actions.accept(event),
        { "aria-label": "Accept revision " + accept.revision, class: "ca-accept" });
      yes.disabled = accept.pending;
      if (actions.accept) verdict.append(yes);
    } else if (snapshot && !snapshot.selected && actions.comment) {
      verdict.append(button("Change the map", () => { returning = !returning; sideTab = ""; redraw(); (returning ? graph.querySelectorAll("textarea")[0] : null)?.focus(); },
        { "aria-label": "Change the map", "aria-expanded": String(returning), class: "ca-quiet" }));
    }
  }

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
    if (snapshot.selected && actions.revision) bandIn(chosen, "back", "This is " + revisionName(snapshot.selected).replace("Before · ", "").replace("Now · ", "") + ".",
      button("Back to now", () => actions.revision(""), { "aria-label": "Back to now" }),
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
  }

  // A map that is being drawn, reading of the code, and what either asks for.
  function drawJob(host, small) {
    const job = live.job, index = live.index;
    if (index && !index.finished && !index.failed) bandIn(host, "note", [index.text || "Reading the code", index.total ? index.done + " of " + index.total : ""].filter(Boolean).join(" · "));
    if (index?.failed) bandIn(host, "stop", index.text || "The code could not be read.", ...(actions.index ? [button("Read the code again", event => actions.index(event.currentTarget), { "aria-label": "Read the code again" })] : []));
    if (!job) return;
    const seen = actions.saidSeen ? [button("Close", event => actions.saidSeen(event.currentTarget), { "aria-label": "Close this line" })] : [];
    if (job.state === "running") {
      const last = consoleAsk.title((job.steps || []).at(-1)?.title);
      if (small) bandIn(host, "note", [job.part ? "Reading what happens in " + job.part : "The next revision is being drawn", live.draws, job.progress || (job.thinking ? "Thinking" : last)].filter(Boolean).join(" · "), button("Stop", event => actions.stop(event.currentTarget), { "aria-label": job.part ? "Stop reading" : "Stop drawing" }));
      const q = job.question;
      const ask = q && consoleAsk.read(q.text, q.plan);
      if (q) bandIn(host, "stop", ask.lead, ...consoleAsk.show(ask), ...(q.reason ? [element("p", "The engine says: " + q.reason, { class: "ca-muted" })] : []), ...(q.choices || []).map(c => button(c.label, event => actions.answer(q.id, c.id, event.currentTarget), { "aria-label": c.label })));
    } else if (job.state === "same") {
      bandIn(host, "note", [job.said || "The engine read the project again and drew the same map, so there is no new revision." + (snapshot?.revision ? " Revision " + snapshot.revision + " stays." : ""), job.last].filter(Boolean).join(" "), ...seen);
    } else if (job.state === "finished") {
      bandIn(host, "note", [job.said, job.last].filter(Boolean).join(" "), ...seen);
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
    const crumbs = element("nav", null, { class: "ca-crumbs", "aria-label": "Where you are in the map" });
    const tops = layouts().filter(id => !id.startsWith("sub:")), top = tops.includes(view) ? view : tops.includes("architecture") ? "architecture" : layouts()[0];
    const chain = [];
    for (let id = view.replace(/^sub:/, ""), n = 0; view.startsWith("sub:") && id && n < 12; id = snapshot.parts?.[id]?.parent, n++) chain.unshift(id);
    if (chain.length) {
      crumbs.append(button("All parts", () => go(top), { "aria-label": "All parts" }));
      for (const id of chain) {
        const here = "sub:" + id === view, item = button(nameOf(id), () => go(areaView(id)), { "aria-label": "Inside " + nameOf(id) });
        if (here) item.setAttribute("aria-current", "page");
        crumbs.append(item);
      }
      controls.append(crumbs);
    }
    // A project can be drawn from more than one side.
    if (tops.length > 1 && mode !== "logic") {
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
    if (kinds.length) {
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
    if (focusOn === "problems" && !allFindings().length || focusOn === "changes" && !changedParts().length) focusOn = "";
    if (mode !== "logic" && hasFilterable()) {
      const n = activeFilterCount();
      menu(filters, "filters", n ? "Filters · " + n : "Filters", box => drawFilterMenu(box), "Filters", n > 0 ? "ca-choice ca-active" : "ca-choice");
      controls.append(filters);
    }

    const right = element("div", null, { class: "ca-right" });
    if (hasRevisionInfo()) {
      const infoBtn = button("Revision", () => {
        if (sideTab === "info") { sideTab = ""; } else { sideTab = "info"; selected = null; picked = ""; returning = false; }
        redraw();
      }, { "aria-label": "Revision details", "aria-pressed": String(sideTab === "info"), class: "ca-choice" });
      right.append(infoBtn);
    }
    const side = (text, name, what) => right.append(button(text, () => {
      sideTab = sideTab === what ? "" : what;
      selected = null;
      picked = "";
      returning = false;
      drop();
      redraw();
    }, { "aria-label": name, "aria-pressed": String(sideTab === what), class: "ca-choice" }));
    if ((snapshot.selected || live.compare?.ref) && actions.revision) menu(right, "history", "History", box => {
      if (live.compare?.ref) box.append(button("Stop comparing", () => { opened = ""; sideTab = ""; actions.compare(""); }, { "aria-label": "Stop comparing", class: "ca-cmp-stop" }));
      const nowItem = button("Now", () => { opened = ""; actions.revision(""); }, { "aria-label": "Now" });
      if (!snapshot.selected) nowItem.setAttribute("aria-current", "true");
      box.append(nowItem);
    });
    const revisions = snapshot.revisions || [];
    if (actions.look) side("Code", "Look in the code", "look");
    // A draft is no accepted map yet: there is nothing to compare the code with.
    if (!snapshot.selected && !snapshot.proposal && actions.conform) {
      const check = button(live.busy === "conform" ? "Comparing…" : "Compare with the code", event => actions.conform(event.currentTarget), { "aria-label": "Compare with the code", class: "ca-choice" });
      check.disabled = !!live.busy;
      right.append(check);
    }
    if (revisions.length) side("History", "Earlier revisions", "revisions");
    if (actions.reload) {
      const refreshBtn = button(null, () => actions.reload(), {
        "aria-label": "Refresh diagram",
        title: "Refresh diagram",
        class: "ca-icon-btn" + (live.refreshing ? " ca-spinning" : ""),
        "aria-busy": String(!!live.refreshing)
      });
      refreshBtn.append(element("span", "↻", { "aria-hidden": "true", class: "ca-refresh-icon" }));
      right.append(refreshBtn);
    }
    menu(right, "help", "?", box => {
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
      if (live.study) {
        const study = element("p");
        study.append(element("span", live.study.text), button(live.study.name, event => live.study.press(event.currentTarget)));
        box.append(study);
      }
    }, "How to use the map");
    const zoom = element("div", null, { class: "ca-zoom", role: "group", "aria-label": "Zoom" });
    level = button("100%", () => lens.actual(true), { "aria-label": "Actual size", title: "Actual size (1)", class: "ca-level" });
    zoom.append(button("−", () => lens.scale(0.8, 0, 0, true), { "aria-label": "Zoom out" }),
      level,
      button("Fit", () => lens.fit(true), { "aria-label": "Fit" }),
      button("+", () => lens.scale(1.25, 0, 0, true), { "aria-label": "Zoom in" }));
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
    if (allFindings().length || hasFunctions()) {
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
    if (allFindings().length && kindFilter !== "functions") {
      section("Severity", row => {
        for (const [val, lbl] of [["", "All"], ...severities.map(s => [s, cap1(s)])]) {
          row.append(pill(lbl, severity === val, () => { severity = val; }, "Severity: " + lbl));
        }
      });
    }
    const statusChoices = [
      ...(allFindings().length && kindFilter !== "functions" ? statuses : []),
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
    if (allFindings().length) {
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
        findingsOf(id).some(f => [f.title, f.evidence].join(" ").toLowerCase().includes(q)) ||
        (snapshot.functions?.[id] || []).some(f => [f.title, f.id].join(" ").toLowerCase().includes(q))
      );
      group.setAttribute("data-found", String(hit));
    }
    if (!q) return;
    const hits = [];
    const at = text => (text.toLowerCase().indexOf(q) + 1 || 90) + text.length / 100;
    for (const id of diagrams.keys()) {
      const part = snapshot.parts?.[id];
      const hay = [part?.name || id, part?.purpose || ""].join(" ").toLowerCase();
      if (hay.includes(q)) {
        hits.push({ score: at(nameOf(id)), label: nameOf(id), sub: part?.parent ? "in " + nameOf(part.parent) : part?.purpose || "", aria: "Show " + nameOf(id), run: () => reveal(id) });
      }
    }
    for (const [id, c] of Object.entries(snapshot.connections || {})) {
      const hay = [nameOf(c.from), nameOf(c.to), c.carries || ""].join(" ").toLowerCase();
      if (hay.includes(q)) {
        const title = nameOf(c.from) + " → " + nameOf(c.to);
        hits.push({ score: 120 + at(title), label: title, sub: c.carries || "connection", aria: "Show " + title, run: () => revealLine(id) });
      }
    }
    for (const { f, place } of allFindings()) {
      const hay = [f.title, f.evidence || ""].join(" ").toLowerCase();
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

  // The room in which a drawing is shown whole, in pixels.
  const roomFor = at => { const box = at.getBoundingClientRect(); return { width: box.width, height: box.height }; };
  // A large first level is arranged for the room; one that can be read as it is stays.
  let kept = null, refitted = "";
  const narrow = room => room.width < 700 && !wide;
  function fitting(layout, room) {
    if (logic || view.startsWith("sub:") || !layout.nodes.length || !room.width || !room.height) return layout;
    if (Math.min(room.width / (layout.width + 28), room.height / (layout.height + 28)) * 19 >= readable) return layout;
    const long = room.width < 700, was = kept?.from === layout && kept.long === long ? kept.to : null;
    const next = arrange(layout, areasHere(), long ? { width: room.width, height: Infinity } : room, titleOf, ends);
    // What the reader has seen stays where it is, until something else is clearly larger.
    const still = was && Math.min(room.width / (was.width + 28), long ? 0.66 : room.height / (was.height + 28));
    if (still && next.scale < still * 1.08) was.scale = still;
    else kept = { from: layout, to: next, long };
    return kept.to;
  }

  function draw(stored) {
    const grid = element("div", null, { class: "ca-grid" });
    const field = element("div", null, { class: "ca-field" });
    stage = element("div", null, { class: "ca-stage" });
    peek = element("div", null, { class: "ca-peek", role: "tooltip", "data-shown": "false" });
    foot = element("div", null, { class: "ca-foot" });
    inspector = element("aside", null, { "aria-label": "Component details", "aria-live": "polite" });
    field.append(stage, foot);
    grid.append(field, inspector);
    graph.append(grid);
    // The room is measured with all that stands around it.
    grid.setAttribute("data-side", slides ? "none" : "open");
    canvas = shape("svg");
    stage.append(canvas);
    drawFoot(stored);
    const room = roomFor(stage), layout = fitting(stored, room);
    stage.replaceChildren();
    arranged = layout.arranged ? " " + layout.arranged : "";
    // A place on one arrangement says nothing on another.
    const as = arranged + (arranged && room.width < 700 && wide ? " wide" : ""), had = arrangements.get(drawing());
    const fresh = drawn !== layout, position = had === undefined || had === as ? places.get(drawing()) : undefined;
    arrangements.set(drawing(), as);
    drawn = layout;
    drawnAs = drawing();
    const svg = canvas = shape("svg", {
      class: "ca-canvas" + (fresh ? " ca-fresh" : "") + (arranged ? " ca-arranged" : ""),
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
    stage.append(svg, small, peek);
    paintLayers();
    if (arranged && narrow(room) && field.style) {
      field.style.height = "auto";
      stage.style.flex = "none";
      stage.style.height = Math.ceil((layout.height + 28) * layout.scale) + "px";
    } else if (arranged && !position) {
      // Where the whole of it could not be read, its beginning is seen first.
      const whole = Math.min(room.width / (layout.width + 28), room.height / (layout.height + 28)), good = Math.max(readable / 19, Math.min(layout.scale, 0.66));
      const start = (all, size) => Math.min(all / 2, size / good / 2 - 14);
      if (whole < good - 0.01) lens.move(start(layout.width, room.width), start(layout.height, room.height), good / whole);
    }
    if (typeof ResizeObserver === "function") {
      let size = "";
      watcher = new ResizeObserver(() => {
        const box = svg.getBoundingClientRect(), now = Math.round(box.width) + "x" + Math.round(box.height);
        if (!svg.isConnected || svg !== canvas || now === size) return;
        size = now;
        hidePeek();
        // Another room can want another arrangement; the same one is not tried twice.
        if (now !== refitted && fitting(stored, box) !== layout) { refitted = now; return redraw(); }
        lens.resized();
      });
      watcher.observe(svg);
    }
    const list = element("div", null, { class: "ca-list", role: "group", "aria-label": "Components" });
    graph.append(list);
    const marker = shape("marker", { id: arrow, orient: "auto-start-reverse", markerWidth: arranged ? 14 : 9, markerHeight: arranged ? 14 : 9, viewBox: "0 0 9 9", refX: 8, refY: 4.5, ...(arranged && { markerUnits: "userSpaceOnUse" }) });
    marker.append(shape("path", { d: "M1 1L8 4.5L1 8", class: "ca-tip" }));
    svg.append(marker);
    const tops = drawAreas(svg, layout);
    lines = [];
    const later = Math.max(1, layout.width);
    for (const edge of layout.edges || []) {
      const d = edge.d || softPath(edge.points), connection = ends(edge.id), n = held(edge.id).length;
      const wire = shape("path", { d, "marker-end": "url(#" + arrow + ")", ...(connection?.both && { "marker-start": "url(#" + arrow + ")" }), ...(n > 1 && { style: "stroke-width:" + Math.min(4, 1.2 + n * 0.16).toFixed(1) }) });
      if (connection?.stated) wire.setAttribute("stroke-dasharray", "2 4");
      if (!connection) wire.append(shape("title", {}, edge.caption || edge.id));
      const edgeProblems = !logic && connection ? held(edge.id).flatMap(problemsOf) : [];
      const g = shape("g", {
        class: "ca-edge", style: "--at:" + (edge.points[0][0] / later * 8 + 2).toFixed(1),
        "data-change": connection && !logic && lineChange(edge.id) || "",
        "data-problem": edgeProblems.length ? worstSeverity(edgeProblems) : "",
        "aria-label": connection ? titleOf(connection.from) + (connection.both ? " and " : " to ") + titleOf(connection.to) + (n > 1 ? ", " + n + " connections" : "") + (connection.stated ? ", added by the engine" : "") : edge.caption || edge.id
      });
      // A thin line is hard to hit: a wide one, unseen, takes the press.
      const hit = shape("path", { d, class: "ca-hit" });
      g.append(wire, hit);
      if (n > 1) g.append(shape("text", { class: "ca-kind ca-count", x: (edge.label_at || edge.points[0])[0], y: (edge.label_at || edge.points[0])[1] + (edge.d ? 6 : 0), "text-anchor": "middle" }, String(n)));
      // A line without a condition is named after its ends, which stand there already.
      if (logic && edge.label_at && edge.caption && !edge.caption.includes(" → ")) {
        g.append(shape("text", { class: "ca-kind ca-guard", x: edge.label_at[0], y: edge.label_at[1] - 9, "text-anchor": "middle" }, edge.caption));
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
    svg.append(...tops);
    if (logic) {
      // Who does a step stands above its lane.
      const lanes = new Map();
      for (const n of layout.nodes) { const who = snapshot.logic.actors?.[n.id]; if (who && !lanes.has(who)) lanes.set(who, n); }
      for (const [who, n] of lanes) svg.append(shape("text", { class: "ca-kind", x: n.x, y: n.y - 16 }, who));
    }
    for (const node of layout.nodes) {
      const { id, x, y, width, height } = node, part = logic ? null : snapshot.parts?.[id], area = logic ? "" : opens(id), title = titleOf(id);
      const change = logic ? "" : changeOf(id);
      const foundProblems = logic ? [] : problemsOf(id), bad = foundProblems.length;
      const fns = logic ? [] : functionsOf(id);
      const partLogic = logic ? [] : logicLinksOf(id);
      const about = [
        change,
        area ? count(innerParts(id), "part") + " inside" : "",
        bad ? count(bad, "problem") : "",
        fns.length ? count(fns.length, "function") : "",
        partLogic.length ? count(partLogic.length, "logic diagram") : ""
      ].filter(Boolean).join(", ");
      const group = shape("g", { role: "button", tabindex: 0, "aria-label": title, "aria-description": about, class: "ca-node", "data-change": change, transform: "translate(" + x + " " + y + ")" });
      const body = shape("g", { class: "ca-body", style: "--at:" + (x / later * 8).toFixed(1) });
      const text = 19, limit = Math.max(3, Math.floor((width - 22) / 10.4));
      const short = (words, n) => words.length > n ? words.slice(0, n - 1) + "…" : words;
      const under = logic ? snapshot.logic.kinds?.[id] || "" : area ? count(innerParts(id), "part") : "";
      if (area) body.append(shape("rect", { class: "ca-under", x: 6, y: 6, width, height, rx: 12 }));
      body.append(shape("rect", { class: "ca-box", width, height, rx: 12 }),
        ...twoLines(title, limit).map((words, i, all) => shape("text", { x: width / 2, y: height / 2 + (under ? 1 : text / 3) + (all.length > 1 ? i * 22 - 11 : 0), "text-anchor": "middle" }, short(words, limit))));
      if (under) body.append(shape("text", { class: "ca-kind", x: width / 2, y: height / 2 + (title.length > limit ? 30 : 21), "text-anchor": "middle" }, short(under, Math.floor(limit * 1.4))));
      if (change) body.append(shape("text", { class: "ca-tag", x: 10, y: -7 }, change));
      // Every mark is drawn; which ones are seen is the matter of the layers.
      const mark = (name, cls, x, y, n) => {
        const g = shape("g", { class: name });
        g.append(shape("circle", { class: "ca-dot " + cls, cx: x, cy: y, r: 12 }), shape("text", { class: "ca-dot-n", x, y: y + 5, "text-anchor": "middle" }, String(n)));
        body.append(g);
      };
      if (bad) mark("ca-problem-mark", "ca-dot-" + worstSeverity(foundProblems), width - 1, 1, bad);
      if (fns.length) mark("ca-fn-mark", "ca-dot-fn-" + worstFuncStatus(fns), 1, height - 1, fns.length);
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
    const chosen = nodes.has(selected) ? selected : null, line = lines.some(l => l.id === picked || held(l.id).includes(picked)) ? picked : "";
    region = new Set([...region].filter(id => nodes.has(id)));
    if (!region.size && sideTab === "region") sideTab = "";
    choose(null, "", true);
    if (chosen || line) choose(chosen, line);
    frameMode();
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
      const linked = one ? name === line || held(name).includes(line) : together ? !!c && region.has(c.from) && region.has(c.to) : !!id && !!c && (c.from === id || c.to === id);
      const edgeMatchesFilter = dimming && (
        ((pointed === "changes" || !pointed && focusOn === "changes") && !!lineChange(name)) ||
        ((pointed === "problems" || !pointed && (focusOn === "problems" || kindFilter === "problems" || severity || (statusFilter && statuses.includes(statusFilter)))) && held(name).some(id => problemsOf(id).length))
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
  function drawFoot(layout) {
    paintLayers();
    const row = element("div", null, { class: "ca-layers", role: "group", "aria-label": "Shown on the map" });
    const there = { logic: [...diagrams.keys()].some(id => logicLinksOf(id).length), functions: hasFunctions(), problems: allProblems().length, changes: changedParts().length };
    // These three the map always has; the others only with something to show.
    const offered = logic ? [] : Object.keys(layerNames).filter(id => there[id] || ["edges", "areas", "problems"].includes(id));
    if (offered.length) row.append(element("span", "Show", { class: "ca-layers-name", "aria-hidden": "true" }));
    for (const id of offered) {
      const [text, name, about] = layerNames[id], n = there[id];
      const item = button(null, () => {
        if (id === "changes") showsChanges = !showsChanges;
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
    if (!logic && layout.edges?.some(edge => held(edge.id).some(id => ends(id)?.stated))) row.append(element("small", "The engine added the dotted lines."));
    const area = button("Pick an area", () => { framing = !framing; frameMode(); }, { "aria-label": "Pick an area", title: "Draw a frame around the parts you mean", "aria-pressed": String(framing), class: "ca-layer ca-area" });
    const hint = element("p", null, { class: "ca-hint" });
    foot.append(row, hint, area);
  }
  function frameMode() {
    canvas.setAttribute("data-framing", String(framing));
    for (const item of foot.querySelectorAll("button")) if (item.getAttribute("aria-label") === "Pick an area") item.setAttribute("aria-pressed", String(framing));
    const hint = foot.querySelectorAll("p")[0];
    hint.textContent = framing ? "Drag over the parts."
      : logic ? "Select a step to see where it leads."
        : "Point at a part to see what it does. Press it for more.";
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
    if (touched.length) gather(touched); else { choose(selected, picked, true); frameMode(); }
  }
  // An area is a frame around its parts, under everything else. No frame lies over another
  // one or over a part that is not in it. So every part begins with a narrow frame of its own,
  // for which the layout leaves room, and those of one area are joined where nothing else
  // stands between them: an area has as few frames with its name as that allows.
  function framesOf(areas, all) {
    const over = (a, b) => a.x < b.x + b.width && b.x < a.x + a.width && a.y < b.y + b.height && b.y < a.y + a.height;
    const around = (parts, top, bottom) => {
      const x = Math.min(...parts.map(n => n.x)) - 16, y = Math.min(...parts.map(n => n.y)) - top;
      return { x, y, width: Math.max(...parts.map(n => n.x + n.width)) + 16 - x, height: Math.max(...parts.map(n => n.y + n.height)) + bottom - y, name: top === 34 ? 20 : 17 };
    };
    const narrow = parts => around(parts, 24, 6);
    // A part named in two areas stands in the first.
    const free = new Set(all);
    let frames = areas.flatMap(area => all.filter(n => area.parts.includes(n.id) && free.delete(n)).map(n => ({ area, parts: [n], at: narrow([n]) })));
    // What of the same area comes to stand in the joined frame belongs in it.
    const joined = some => {
      for (;;) {
        const at = narrow(some.flatMap(f => f.parts)), met = frames.filter(f => !some.includes(f) && over(f.at, at));
        if (met.some(f => f.area !== some[0].area) || [...free].some(n => over(n, at))) return false;
        if (!met.length) { frames = frames.map(f => f === some[0] ? { area: f.area, parts: some.flatMap(f => f.parts), at } : f).filter(f => !some.includes(f)); return true; }
        some = [...some, ...met];
      }
    };
    for (const area of areas) {
      const mine = () => frames.filter(f => f.area === area);
      if (mine().length < 2 || joined(mine())) continue;
      for (let again = true; again;) {
        const now = mine();
        again = now.some((f, i) => now.slice(i + 1).some(g => joined([f, g])));
      }
    }
    for (const f of frames) {
      const wide = around(f.parts, 34, 16);
      if (!frames.some(g => g !== f && over(g.at, wide)) && ![...free].some(n => over(n, wide))) f.at = wide;
    }
    return frames;
  }
  function drawAreas(svg, layout) {
    // The ground of an area lies under the lines. Its frame and its name lie over them, and the
    // name takes the press that is meant for it.
    const areas = areasHere(), all = layout.frames || framesOf(areas, layout.nodes), letter = arranged ? bigLetter : 7.2, tops = [];
    for (const area of areas) {
      const pick = () => gather(area.parts, area);
      const frames = all.filter(f => f.area.id === area.id);
      for (const [i, { at: { x, y, width, height, name: line } }] of frames.entries()) {
        const g = shape("g", { class: "ca-group", role: "button", tabindex: i ? -1 : 0, "aria-label": "Area " + area.name });
        // The name ends with its frame: the next one begins there. A letter takes 7 pixels or so.
        const place = frames.length > 1 ? " " + (i + 1) + "/" + frames.length : "", name = cutTo(area.name, Math.floor((width - 24) / letter) - place.length);
        const ground = shape("rect", { class: "ca-ground", x, y, width, height, rx: 16 }), high = arranged ? 26 : 20;
        g.append(shape("rect", { x, y, width, height, rx: 16 }), shape("rect", { class: "ca-plate", x: x + 6, y: y + line - high + 6, width: Math.min(width - 12, (name + place).length * letter + 14), height: high, rx: 6 }), shape("text", { x: x + 12, y: y + line }, name + place));
        ground.onclick = pick;
        if (frames.length > 1) g.append(shape("title", {}, area.name + " is one area. It is drawn in " + frames.length + " places, because other parts stand between its own."));
        else if (name !== area.name) g.append(shape("title", {}, area.name));
        g.onclick = pick;
        g.onkeydown = event => { if (event.key !== "Enter" && event.key !== " ") return; event.preventDefault(); event.stopPropagation(); pick(); };
        svg.append(ground);
        tops.push(g);
      }
    }
    return tops;
  }
  // area is the named one that was chosen, if it was one.
  function gather(ids, area = null) {
    region = new Set(ids);
    regionArea = area;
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
    regionArea = null;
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
    card.append(element("b", titleOf(id)));
    if (logic) {
      const says = [snapshot.logic.actors?.[id], snapshot.logic.kinds?.[id]].filter(Boolean).join(" · ");
      if (says) card.append(element("p", says));
      const out = lines.filter(l => l.connection?.from === id).map(l => nameOf(l.connection.to));
      if (out.length) card.append(element("small", "leads to " + out.join(", ")));
      return;
    }
    const purpose = snapshot.parts?.[id]?.purpose, all = linksOf(id).map(([, c]) => c);
    if (purpose) card.append(element("p", cutTo(purpose, 170)));
    const bad = problemsOf(id).length, fns = functionsOf(id).length, steps = logicLinksOf(id).length;
    card.append(element("small", [
      opens(id) && count(innerParts(id), "part") + " inside",
      all.filter(c => c.to === id).length + " in, " + all.filter(c => c.from === id).length + " out",
      changeOf(id), bad && count(bad, "problem"), fns && count(fns, "function"), steps && "logic drawn"
    ].filter(Boolean).join(" · ")));
  }
  function peekLine(card, id) {
    const c = ends(id);
    card.append(element("b", nameOf(c.from) + between(c) + nameOf(c.to)));
    if (logic) {
      const when = drawn.edges.find(e => e.id === id)?.caption;
      if (when && !when.includes(" → ")) card.append(element("p", when));
      return;
    }
    const bad = held(id).flatMap(problemsOf).length;
    if (c.holds) card.append(element("p", count(c.holds.length, "connection")));
    if (c.carries) card.append(element("p", cutTo(c.carries, 170)));
    const more = [lineChange(id), bad && count(bad, "problem")].filter(Boolean).join(" · ");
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
    // On a narrow screen the map has the height it needs in the page, and that of the window here.
    if (arranged && !!had !== !!next && roomFor(stage).width < 700) redraw();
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
    if (event.key === "Escape") { if (!back()) return; }
    else if (typing) return;
    else if (event.key === "/") finder?.focus();
    else if (event.key === "f" || event.key === "F") widen(wide ? "" : "window");
    else if (event.key === "?") { opened = opened === "help" ? "" : "help"; redraw(); }
    else return;
    event.preventDefault();
    event.stopPropagation();
  }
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
    inspector.setAttribute("data-idle", String(!hasSide));
    if (hasSide) inspector.parentNode?.setAttribute("data-side", slides ? "over" : "open");
    if (returning) drawReturn(inside);
    else if (sideTab === "info") drawRevisionInfo(inside);
    else if (sideTab === "revisions") drawRevisions(inside);
    else if (sideTab === "look") drawLook(inside);
    else if (sideTab === "compare") drawCompare(inside);
    else if (sideTab === "region") drawRegion(inside);
    else if (sideTab.startsWith("area:")) drawArea(inside, sideTab.slice(5));
    else if (line) drawLine(inside, line);
    else if (id) (logic ? drawStep : drawPart)(inside, id);
    else drawSummary(inside);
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
    const item = button(null, async event => {
      const saved = place.kind === "part" && !words ? besideWords(place.id) : null;
      const draft = saved?.read() || "";
      const moved = await actions.ask({ parts: [], lines: [], ...place, name: label, words }, event.currentTarget, draft);
      if (moved && draft && saved.read() === draft) saved.keep(null);
    }, { "aria-label": text + ": " + label, title: "It goes with your next message", class: cls });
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
      !logic && { kind: "area", id: regionArea?.id || "", parts: ids, lines: inner.flatMap(l => held(l.id)) });
    if (!logic && !snapshot.selected && actions.comment) host.append(button("Ask for a change of these", () => {
      returnText = ids.map(nameOf).join(", ") + ": " + returnText;
      returning = true;
      sideTab = "";
      redraw();
      graph.querySelectorAll("textarea")[0]?.focus();
    }, { "aria-label": "Ask for a change of these parts", class: "ca-quiet ca-link" }));
    host.append(element("p", "Shift and a press on the map takes a " + what + " in or out.", { class: "ca-muted" }));
    heading(host, logic ? "Steps" : "Parts");
    for (const id of ids) row(host, nameOf(id), logic ? snapshot.logic.actors?.[id] || "" : cutTo(snapshot.parts?.[id]?.purpose, 90), () => nodes.has(id) ? choose(id) : reveal(id));
    if (inner.length) {
      heading(host, "Connections between them");
      for (const l of inner) row(host, nameOf(l.connection.from) + between(l.connection) + nameOf(l.connection.to), logic ? "" : l.connection.carries || (l.connection.holds ? count(l.connection.holds.length, "connection") : ""), () => choose(null, l.id));
    }
  }
  function heading(host, text) { host.append(element("h3", text)); }

  function drawSummary(host) {
    if (logic) {
      host.append(element("h2", logic));
      return;
    }
    const inside = view.startsWith("sub:") ? view.slice(4) : "";
    if (inside) {
      host.append(element("h2", nameOf(inside)));
      const purpose = snapshot.parts?.[inside]?.purpose;
      if (purpose) host.append(element("p", purpose));
      askButton(host, nameOf(inside), { kind: "part", id: inside });
      const crossing = Object.entries(snapshot.connections || {}).filter(([id, c]) => !drawnHere(id) && isInside(c.from, inside) !== isInside(c.to, inside));
      if (crossing.length) {
        heading(host, "Outside this area");
        for (const [id, c] of crossing.slice(0, 12)) {
          const far = isInside(c.from, inside) ? c.to : c.from;
          row(host, nameOf(c.from) + " → " + nameOf(c.to), c.carries || "", () => diagrams.has(far) ? reveal(far) : revealLine(id));
        }
        if (crossing.length > 12) host.append(element("p", crossing.length - 12 + " more in the parts themselves", { class: "ca-muted" }));
      }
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
  }

  function drawRevisionInfo(host) {
    topic(host, "Revision " + snapshot.revision, () => controls.querySelector?.('[aria-label="Revision details"]'));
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
      for (const e of d.addedEdges) row(host, e.after.from + " → " + e.after.to, "added · " + (e.after.carries || ""), () => revealLine(e.id), "ca-row-new");
      for (const e of d.changedEdges) row(host, e.after.from + " → " + e.after.to, "changed · " + (e.after.carries || ""), () => revealLine(e.id), "ca-row-warn");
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

  // A problem whose place is not on the map.
  function drawArea(host, areaId) {
    topic(host, areaId || "The whole project", () => controls.querySelector?.('[aria-label="Revision details"]') || canvas);
    if (areaId) askButton(host, areaId, { kind: "part", id: areaId });
    if (areaId) copyLink(host, areaId);
    for (const f of problemsOf(areaId)) problem(host, f, areaId);
  }

  function drawReturn(host) {
    host.append(element("h2", "What should be different"), element("p", (live.draws ? live.draws + ", as in the open conversation," : "The Marshal") + " reads it and draws the next revision. You accept it before it counts."));
    const text = element("textarea", null, { "aria-label": "What should be different", maxlength: 8000, rows: 5, placeholder: "What should be different?" });
    const send = button("Draw it anew", event => actions.comment(text.value.trim(), event.currentTarget), { "aria-label": "Draw it anew", class: "ca-accept" });
    const ready = () => { returnText = text.value; changes.keep(returnText || null); send.disabled = !text.value.trim(); };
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
    const detail = snapshot.parts?.[id], own = ownFiles(id);
    topic(host, titleOf(id), () => nodes.get(id)?.group);
    askButton(host, nameOf(id), { kind: "part", id });
    if (live.grow) host.append(button("Grow a branch", () => {
      if (slides) clear();
      live.grow(id, nameOf(id), snapshot.revision);
    }, {class: "ca-quiet ca-small-btn"}));
    drawTalk(host, id);
    if (changeOf(id)) host.append(element("p", changeOf(id) === "new" ? "New in this map" : cap1(changeOf(id)) + " in this map", { class: "ca-badge" }));
    if (detail?.purpose) host.append(element("p", detail.purpose));
    if (own) host.append(element("p", "The files of " + nameOf(id) + " that belong to no part in it.", { class: "ca-muted" }));
    if (opens(id)) {
      const areaActs = element("div", null, { class: "ca-part-acts" });
      areaActs.append(button("Open its " + count(innerParts(id), "part"), () => go(areaView(id), true), { "aria-label": "Open " + nameOf(id), class: "ca-accept" }));
      host.append(areaActs);
    }
    const steps = logicLinksOf(id);
    if (layerOn("logic") && steps.length) {
      heading(host, "How it works");
      for (const name of steps) row(host, name, "", () => showLogic(name), "ca-row-new");
    } else if (layerOn("logic") && logicViews().length) host.append(element("p", "No logic drawing covers this part.", { class: "ca-muted" }));
    const allPartFindings = findingsOf(id);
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

    const links = linksOf(id);
    for (const [name, source, destination] of [["Receives from", "to", "from"], ["Sends to", "from", "to"]]) {
      const found = links.filter(([, c]) => c[source] === id);
      if (!found.length) continue;
      heading(host, name);
      for (const [edgeId, c] of found) {
        const other = c[destination];
        const label = [c.carries, c.origin === "stated" && "stated"].filter(Boolean).join(" · ");
        if (diagrams.has(other)) row(host, nameOf(other), label, () => reveal(other));
        else if (drawnIn(edgeId)) row(host, nameOf(other), label, () => revealLine(edgeId));
        else host.append(element("p", nameOf(other) + (label ? " · " + label : "")));
      }
    }

    const facts = element("dl");
    if (own) facts.append(element("dt", "Inside"), element("dd", nameOf(id)));
    else if (detail?.parent && diagrams.has(detail.parent)) facts.append(element("dt", "Inside"), element("dd", nameOf(detail.parent)));
    const files = own ? own.file_count : detail?.file_count;
    if (files) facts.append(element("dt", "Files"), element("dd", String(files)));
    if (facts.children.length) host.append(facts);
    if (files && actions.files && !snapshot.selected) drawFiles(host, id, !!own);
    if (!layerOn("logic") && steps.length) {
      heading(host, "How it works");
      for (const name of steps) row(host, name, "", () => showLogic(name));
    }
    if (snapshot.proposal) changeButton(host, id);
    drawBuilder(host, id);
    copyLink(host, id);
  }

  // The names of its files. Many of them stand behind one press.
  function drawFiles(host, id, own) {
    const box = element("ul", null, { class: "ca-files", "aria-label": "Files of " + titleOf(id) });
    host.append(box);
    actions.files(id, own).then(d => {
      if (d?.status !== "done") return;
      const names = d.files || [], few = names.length > 10 ? names.slice(0, 8) : names, add = list => box.append(...list.map(name => element("li", name)));
      add(few);
      if (few === names) return;
      const all = button("Show all " + d.total, () => {
        all.remove();
        add(names.slice(few.length));
        if (d.total > names.length) box.append(element("li", "and " + (d.total - names.length) + " more"));
      }, { "aria-label": "Show all files of " + titleOf(id), class: "ca-quiet ca-small-btn" });
      box.after(all);
    });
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
    const sent = d => { if (d) { words.value = ""; ready(); } };
    const ask = actions.talk && button("Ask here", event => actions.talk(place(), event.currentTarget).then(sent), { "aria-label": "Ask here about " + nameOf(id) });
    const give = actions.order && button("Give it to a worker", event => actions.order({ ...place(), engine: besideEngine }, event.currentTarget).then(d => {
      sent(d);
      if (d) told.textContent = "A worker has it. It stands in Tasks.";
    }), { "aria-label": "Give this work on " + nameOf(id) + " to a worker" });
    const told = element("p", "", { class: "ca-muted", role: "status" });
    function ready() {
      besideWords(id).keep(words.value || null);
      for (const b of [ask, give]) if (b) b.disabled = !words.value.trim();
    }
    words.value = besideWords(id).read() || "";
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

  function changeButton(host, id) {
    if (!actions.comment || snapshot.selected) return;
    const what = snapshot.parts?.[id] ? nameOf(id) : "";
    host.append(button("Ask for a change of this", () => {
      returning = true;
      sideTab = "";
      if (!returnText.trim()) returnText = (what || nameOf(ends(id).from) + " → " + nameOf(ends(id).to)) + ": ";
      redraw();
      graph.querySelectorAll("textarea")[0]?.focus();
    }, { "aria-label": "Ask for a change of " + (what || "this connection"), class: "ca-quiet ca-link" }));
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
    const c = ends(id), title = titleOf(c.from) + between(c) + titleOf(c.to), change = changeOf(id);
    topic(host, title, () => lines.find(l => l.id === id || held(l.id).includes(id))?.g);
    if (c.holds) return drawHeld(host, c, title);
    const facts = element("dl");
    const fact = (name, value) => { if (value) facts.append(element("dt", name), element("dd", value)); };
    if (logic) fact("When", drawn.edges.find(e => e.id === id)?.caption);
    else {
      askButton(host, title, { kind: "line", id });
      if (change) host.append(element("p", change === "new" ? "New in this map" : cap1(change) + " in this map", { class: "ca-badge" }));
      for (const f of problemsOf(id)) problem(host, f, id);
      fact(c.stated ? "Carries · stated by a model" : "Carries", c.carries);
      fact("How it is known", c.stated ? "Stated, not proved by the code" : "Read from the code");
    }
    heading(host, "Between");
    for (const key of [c.from, c.to]) row(host, titleOf(key), logic ? snapshot.logic.actors?.[key] || "" : snapshot.parts?.[key]?.purpose || "", () => nodes.has(key) ? choose(key) : reveal(key));
    if (facts.children.length) host.append(facts);
    if (logic) return;
    if (snapshot.proposal) changeButton(host, id);
    copyLink(host, id);
  }
  // A line that holds several connections: each of them, one press away.
  function drawHeld(host, c, title) {
    askButton(host, title, { kind: "area", parts: [c.from, c.to], lines: c.holds });
    host.append(element("p", count(c.holds.length, "connection") + " between the two.", { class: "ca-muted" }));
    for (const id of c.holds) for (const f of problemsOf(id)) problem(host, f, id);
    for (const [from, to] of [[c.from, c.to], [c.to, c.from]]) {
      const some = c.holds.filter(id => snapshot.connections[id].from === from);
      if (some.length) heading(host, titleOf(from) + " → " + titleOf(to));
      for (const id of some) row(host, snapshot.connections[id].carries || "One connection", [changeOf(id), snapshot.connections[id].stated && "stated"].filter(Boolean).join(" · "), () => choose(null, id));
    }
    heading(host, "Between");
    for (const key of [c.from, c.to]) row(host, titleOf(key), snapshot.parts?.[key]?.purpose || "", () => nodes.has(key) ? choose(key) : reveal(key));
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

  // The address of this part or connection; it never holds the link's secret.
  function copyLink(host, id) {
    const share = button("Copy link", () => {
      const say = text => { share.textContent = text; setTimeout(() => { share.textContent = "Copy link"; }, 1600); };
      return navigator.clipboard.writeText(new URL("/#console/architecture/" + encodeURIComponent(id), root.baseURI).href).then(() => say("Copied"), () => say("Not copied"));
    }, { "aria-label": "Copy link", class: "ca-quiet ca-link" });
    host.append(share);
  }
  const cap1 = text => text.charAt(0).toUpperCase() + text.slice(1);
  const fnTone = st => ({ works: "ok", partial: "warn", stub: "warn", dead: "bad", unknown: "muted" }[st] || "muted");

  function problem(host, f, place) {
    const sevTone = f.severity === "error" ? "bad" : f.severity === "warning" ? "warn" : "info";
    const box = element("article", null, { class: "ca-problem ca-problem-" + sevTone });
    const meta = element("div", null, { class: "ca-problem-meta" });
    meta.append(
      element("span", f.severity, { class: "ca-pill ca-pill-" + sevTone }),
      element("span", f.status, { class: "ca-pill ca-pill-" + (["fixed", "verified"].includes(f.status) ? "ok" : "muted") })
    );
    box.append(
      meta,
      element("b", f.title),
      element("span", f.evidence || "No file named")
    );
    if (f.since) box.append(element("small", "Since " + new Date(f.since).toLocaleDateString(undefined, { month: "short", day: "numeric" }), { class: "ca-prov" }));
    if (actions.plan && f.followed && !snapshot.selected && ["open", "planned"].includes(f.status)) {
      const planned = f.status === "planned";
      box.append(button(planned ? "Not planned any more" : "It will be mended", event => actions.plan(f.id, !planned, event.currentTarget), { "aria-label": (planned ? "Not planned any more: " : "It will be mended: ") + cutTo(f.title, 60), class: "ca-quiet ca-small-btn" }));
    }
    askButton(box, cutTo(f.title, 60), snapshot.parts?.[place] ? { kind: "part", id: place } : snapshot.connections?.[place] ? { kind: "line", id: place } : null, "Ask about this problem", "ca-ask ca-ask-small", f.title);
    host.append(box);
  }

  function reveal(id) {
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

  const drawnHere = id => lines.some(l => l.id === id || held(l.id).includes(id));
  const drawnIn = id => layouts().find(name => (snapshot.layouts[name].edges || []).some(e => e.id === id || e.holds?.includes(id))) || "";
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
    lines.find(l => l.id === id || held(l.id).includes(id))?.g.focus();
    return true;
  }

  function select(anchor) {
    return reveal(anchor) || revealLine(anchor) || revealStep(anchor);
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

  function returned() { returning = false; returnText = ""; changes.keep(null); if (lastFrame) redraw(); }

  // The view closes: the map gives the window back and remembers its place.
  function leave() {
    widen("");
    hidePeek();
    const project = projectOf(lastFrame);
    if (!project || !drawnAs || !lens) return;
    places.set(drawnAs, lens.position());
    stood.set(project, { view, mode, logic, selected, picked, region, places });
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

  return { update, tell, select, returned, leave, dispose, keys, screenChanged };
}
