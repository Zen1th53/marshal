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

// SVG user units are the stored layout coordinates. Fit uses the browser's
// default centered aspect ratio, including any letterboxing on phones.
function camera(canvas, layout) {
  const width = layout.width + 32, height = layout.height + 32;
  let x, y, zoom, drag;
  const bound = (n, extent) => Math.max(0, Math.min(extent, n));
  function move(cx, cy) {
    x = bound(cx, layout.width);
    y = bound(cy, layout.height);
    const w = width / zoom, h = height / zoom;
    canvas.setAttribute("viewBox", [x - w / 2, y - h / 2, w, h].join(" "));
  }
  function fit() {
    zoom = 1;
    move(layout.width / 2, layout.height / 2);
  }
  function scale(factor, dx = 0, dy = 0) {
    const before = zoom;
    zoom = Math.max(0.5, Math.min(16, zoom * factor));
    move(x + dx * (1 - before / zoom), y + dy * (1 - before / zoom));
  }
  function units(box) {
    return Math.max(width / box.width, height / box.height) / zoom;
  }
  canvas.onwheel = event => {
    const box = canvas.getBoundingClientRect();
    if (!box.width || !box.height || !event.deltaY || event.ctrlKey || event.metaKey) return;
    event.preventDefault();
    scale(event.deltaY < 0 ? 1.2 : 1 / 1.2,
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
      case "Home": fit(); break;
      default: return;
    }
    event.preventDefault();
    event.stopPropagation();
  };
  fit();
  return { fit, scale, layout, position: () => ({ x, y, zoom }),
    restore(position) {
      zoom = position.zoom;
      move(position.x, position.y);
    },
    reveal(node) {
      const cx = node.x + node.width / 2, cy = node.y + node.height / 2;
      if (Math.abs(cx - x) + node.width / 2 > width / zoom / 2 ||
          Math.abs(cy - y) + node.height / 2 > height / zoom / 2) move(cx, cy);
    }
  };
}

function picker(label, entries, current, change) {
  const select = element("select", null, { "aria-label": label });
  for (const [value, name] of entries) select.append(element("option", name, { value }));
  select.value = current;
  select.onchange = () => change(select.value);
  return select;
}

let diagramNumber = 0;

// One instance per project. Call update(frame, snapshot) after awLoad (null
// for a missing workspace). Keep the controller's embedded review mounted
// in reviewHost across graph updates. Pass a durable ID to select for #arch-.
export function architecture(root, actions = {}) {
  const panel = element("section", null, { class: "ca-panel", "aria-label": "Architecture" });
  const reviewHost = element("div", null, { class: "ca-review" });
  const controls = element("div", null, { class: "ca-controls" });
  const graph = element("div");
  panel.append(controls, graph);
  root.replaceChildren(element("h1", "Architecture", { class: "ca-title" }), reviewHost, panel);
  const arrow = "ca-arrow-" + ++diagramNumber;
  const drafts = new Map();
  let snapshot, caps, readOnly, view, selected, inspector, lens, lastFrame;
  let nodes = new Map(), elements = new Map(), diagrams = new Map();

  function update(frame, next) {
    const previous = document.activeElement;
    const focusKey = panel.contains(previous) && previous.getAttribute("aria-label");
    lastFrame = frame;
    snapshot = next;
    caps = frame.settingsActions?.capabilities || [];
    readOnly = !!(frame.review?.readOnly || snapshot?.read_only || snapshot?.selected);
    elements = new Map(Object.values(snapshot?.records?.elements || {}).filter(e => !e.tombstone).map(e => [e.key, e]));
    controls.replaceChildren();
    graph.replaceChildren();
    nodes = new Map();
    diagrams = new Map();
    const accepted = caps.find(c => c.target.kind === "team" && c.op === "team/architecture.open");
    if (accepted && actions.openAccepted) {
      const label = "Show the accepted architecture map (read only)";
      controls.append(button(label, event => actions.openAccepted(accepted, event.currentTarget), { "aria-label": label }));
    }
    if (readOnly) controls.append(element("span", "Read only"));
    if (!snapshot) {
      if (frame.architecture?.accepted && !(accepted && actions.openAccepted)) graph.append(element("p", "The accepted diagram is unavailable."));
      return;
    }
    const ref = snapshot.selected;
    const key = r => r.kind + ":" + r.revision;
    const history = new Map([["", "Current workspace"]]);
    for (const r of snapshot.history || []) history.set(key(r), r.kind + ", rev " + r.revision);
    if (ref) history.set(key(ref), ref.kind + ", rev " + ref.revision);
    if (history.size > 1 && actions.revision) {
      controls.append(picker("Revision", history, ref ? key(ref) : "", actions.revision));
    } else if (ref) controls.append(element("span", history.get(key(ref))));
    if (snapshot.notice) graph.append(element("p", snapshot.notice));
    const layouts = Object.keys(snapshot.layouts || {}).filter(id => snapshot.layouts[id].nodes?.length).sort();
    for (const name of layouts) {
      for (const node of snapshot.layouts[name].nodes) diagrams.set(node.id, name);
    }
    if (!layouts.length) return;
    if (!layouts.includes(view)) view = layouts[0];
    if (layouts.length > 1) controls.append(picker("Diagram", layouts.map(id => [id, id]), view, id => {
      view = id;
      update(frame, next);
    }));
    draw(snapshot.layouts[view]);
    if (focusKey) Array.from(panel.querySelectorAll("[aria-label]")).find(
      item => item.getAttribute("aria-label") === focusKey
    )?.focus();
  }

  function draw(layout) {
    const zoom = element("div", null, { class: "ca-zoom", role: "group", "aria-label": "Zoom" });
    const canvas = shape("svg", { class: "ca-canvas", role: "group", tabindex: 0,
      "aria-label": "Architecture diagram. Arrow keys pan, plus and minus zoom, Home fits." });
    const position = lens?.layout === layout && lens.position();
    lens = camera(canvas, layout);
    if (position) lens.restore(position);
    zoom.append(button("−", () => lens.scale(0.8), { "aria-label": "Zoom out" }),
      button("Fit", () => lens.fit(), { "aria-label": "Fit" }),
      button("+", () => lens.scale(1.25), { "aria-label": "Zoom in" }));
    controls.append(zoom);
    const grid = element("div", null, { class: "ca-grid" });
    inspector = element("aside", null, { "aria-label": "Component details", "aria-live": "polite" });
    const list = element("div", null, { class: "ca-list", role: "group", "aria-label": "Components" });
    grid.append(canvas, inspector);
    graph.append(grid, list);
    const marker = shape("marker", { id: arrow, orient: "auto", markerWidth: 8, markerHeight: 8, refX: 8, refY: 4 });
    marker.append(shape("path", { d: "M0 0L8 4L0 8", fill: "currentColor" }));
    canvas.append(marker);
    for (const edge of layout.edges || []) {
      const line = shape("polyline", { points: edge.points.join(" "), "marker-end": "url(#" + arrow + ")" });
      line.append(shape("title", {}, edge.caption || edge.id));
      canvas.append(line);
      line.connection = snapshot.connections?.[edge.id];
    }
    for (const node of layout.nodes) {
      const { id, x, y, width, height } = node;
      const part = snapshot.parts?.[id];
      const changed = elements.get(id)?.changed_revision;
      const group = shape("g", { role: "button", tabindex: 0, "aria-label": id, transform: "translate(" + x + " " + y + ")" });
      const rect = shape("rect", { width, height, rx: 4 });
      // The first map of a project has nothing to compare with: none of it changed.
      if ((part?.change?.revision || changed) > 1 && changed === snapshot.records.revision) rect.setAttribute("class", "ca-changed");
      const limit = Math.max(2, Math.floor((width - 20) / 9));
      const short = text => text.length > limit ? text.slice(0, limit - 1) + "…" : text;
      const kind = height >= 44 && part?.kind;
      group.append(rect, shape("title", {}, id), shape("text", { x: 10, y: height / 2 + (kind ? -2 : 5) }, short(id)));
      if (kind) group.append(shape("text", { class: "ca-kind", x: 10, y: height / 2 + 15 }, short(kind)));
      const toggle = () => inspect(selected === id ? null : id);
      group.onclick = toggle;
      group.onfocus = () => lens.reveal(node);
      group.onkeydown = event => {
        if (event.key !== "Enter" && event.key !== " ") return;
        event.preventDefault();
        event.stopPropagation();
        toggle();
      };
      const chip = button(id, toggle, { "aria-label": "Select " + id });
      nodes.set(id, { group, chip });
      canvas.append(group);
      list.append(chip);
    }
    inspect(nodes.has(selected) ? selected : null);
  }

  function inspect(id) {
    selected = id;
    inspector.replaceChildren();
    const links = Object.values(snapshot.connections || {});
    const adjacent = new Set([id]);
    for (const c of links) {
      if (c.from === id) adjacent.add(c.to);
      if (c.to === id) adjacent.add(c.from);
    }
    for (const [key, { group, chip }] of nodes) {
      group.setAttribute("aria-pressed", key === id);
      chip.setAttribute("aria-pressed", key === id);
      group.setAttribute("class", id && !adjacent.has(key) ? "ca-dim" : "");
    }
    for (const line of graph.querySelectorAll("polyline")) {
      const c = line.connection;
      line.setAttribute("class", !id || !c ? "" : c.from === id || c.to === id ? "ca-linked" : "ca-dim");
    }
    if (!id) {
      inspector.append(element("p", "Select a component to see what it does and what it talks to."));
      return;
    }
    const detail = snapshot.parts?.[id];
    const record = elements.get(id);
    const header = element("div", null, { class: "ca-controls" });
    header.append(element("h2", id), button("×", () => {
      inspect(null);
      nodes.get(id).group.focus();
    }, { "aria-label": "Close details" }));
    inspector.append(header);
    for (const file of detail?.files || []) inspector.append(element("code", file));
    if (detail?.purpose) inspector.append(element("p", detail.purpose));
    const facts = element("dl");
    function fact(name, value) {
      if (value) facts.append(element("dt", name), element("dd", value));
    }
    fact("Kind", detail?.kind);
    fact("Changed in revision", record?.changed_revision);
    const change = detail?.change;
    if (change) {
      fact(change.revision > 1 ? "Changed by goal" : "First mapped for goal",
        (change.goal || "Not recorded") + " · architecture revision " + change.revision);
    }
    for (const [name, source, destination] of [["Receives from", "to", "from"], ["Sends to", "from", "to"]]) {
      for (const c of links.filter(c => c[source] === id)) {
        const other = c[destination];
        const row = element("dd");
        if (diagrams.has(other)) row.append(button(other, () => reveal(other)));
        else row.textContent = other;
        const label = [c.carries, c.protocol].filter(Boolean).join(" · ");
        if (label) row.append(element("span", " " + label));
        facts.append(element("dt", name), row);
      }
    }
    inspector.append(facts);
    if (!record) return;
    for (const note of Object.values(snapshot.records.notes || {})) {
      if (note.anchor === record.id) inspector.append(element("p", "Owner note: " + note.text));
    }
    const cap = caps.find(c => c.op === "architecture/note.add" && c.target.id === record.id &&
      c.revision === snapshot.records.revision);
    if (readOnly || !cap || !actions.previewNote) return;
    const input = element("textarea", null, { "aria-label": "Owner note", maxlength: 8000 });
    input.value = drafts.get(record.id) || "";
    input.oninput = () => drafts.set(record.id, input.value);
    inspector.append(input, button("Preview owner note", event => actions.previewNote(cap, input.value, event.currentTarget),
      { "aria-label": "Preview owner note" }));
  }

  function reveal(id) {
    if (!diagrams.has(id)) return false;
    if (!nodes.has(id)) {
      view = diagrams.get(id);
      update(lastFrame, snapshot);
    }
    inspect(id);
    nodes.get(id).group.focus();
    return true;
  }

  function select(anchor) {
    const entry = [...elements].find(([, record]) => record.id === anchor);
    return !!entry && reveal(entry[0]);
  }

  // clearDraft drops a saved note, not what was typed in its place since then.
  function clearDraft(anchor, saved) {
    if (drafts.get(anchor) !== saved) return;
    drafts.delete(anchor);
    if (nodes.has(selected) && elements.get(selected)?.id === anchor) inspect(selected);
  }

  return { update, reviewHost, select, clearDraft };
}
