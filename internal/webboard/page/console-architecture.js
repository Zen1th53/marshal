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
      case "Home": fit(); break;
      default: return;
    }
    event.preventDefault();
    event.stopPropagation();
  };
  fit();
  return { fit, scale, layout, move, position: () => ({ x, y, zoom }),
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

const count = (n, one, many = one + "s") => n + " " + (n === 1 ? one : many);
const statuses = ["open", "planned", "fixing", "fixed", "verified"];
const revisionName = ref => (ref.kind === "THEN" ? "Before · revision " : "Now · revision ") + ref.revision;

// The review's own proposal in the shape the map draws. Its layouts, parts
// and changes are what the review page shows.
export function proposalSnapshot(state) {
  const parts = {}, connections = {}, changes = {};
  const inside = new Set(state.architecture.components.map(c => c.parent).filter(Boolean));
  for (const c of state.architecture.components) {
    parts[c.id] = { kind: inside.has(c.id) ? "area" : c.technology || "component", purpose: c.responsibility, files: c.files, parent: c.parent };
    if (["new", "changed", "removed"].includes(c.change)) changes[c.id] = c.change;
  }
  for (const c of state.architecture.connections) {
    connections[c.id] = { from: c.source, to: c.target, carries: c.label, protocol: c.protocol };
    if (["new", "changed", "removed"].includes(c.change)) changes[c.id] = c.change;
  }
  return { title: state.architecture.title, purpose: state.architecture.purpose, notice: "", layouts: state.layouts, parts, connections, changes,
    proposal: { revision: state.architecture.source_contract?.revision || state.revision } };
}

let diagramNumber = 0;

// One instance per project. Call update(frame, snapshot, live) after each
// read; snapshot is null for a missing workspace. live is what the page knows
// beside it: {phase, review: {state, rules}, accept}. The page's embedded
// review stays mounted in reviewHost and opens on demand.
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
  const bands = element("div", null, { class: "ca-bands" });
  const controls = element("div", null, { class: "ca-controls" });
  const graph = element("div", null, { class: "ca-graph" });
  panel.append(controls, graph);
  root.replaceChildren(head, bands, panel, reviewHost);
  root.setAttribute("class", "ca-root");
  root.setAttribute("data-review", "none");
  const arrow = "ca-arrow-" + ++diagramNumber;
  const drafts = new Map();
  let snapshot, caps, readOnly, view, selected, inspector, lens, canvas, lastFrame, live = {};
  let past = []; // a past revision comes without the list of the others
  let nodes = new Map(), elements = new Map(), diagrams = new Map(), lines = [];
  let focusOn = "", query = "", results, opened = "", returning = false, returnText = "", drawn, full = false, finder, slides = false;
  let picked = "", logic = ""; // the connection that is open, and the logic drawing that stands for the map

  const layouts = () => Object.keys(snapshot?.layouts || {}).filter(id => snapshot.layouts[id].nodes?.length).sort();
  const logicViews = () => Object.keys(snapshot?.logic?.layouts || {}).filter(id => snapshot.logic.layouts[id].nodes?.length).sort();
  // A step or a connection by the name a person reads.
  const nameOf = id => logic && snapshot.logic.labels?.[id] || id;
  const ends = id => logic ? snapshot.logic.ends?.[id] && { from: snapshot.logic.ends[id][0], to: snapshot.logic.ends[id][1] } : snapshot.connections?.[id];
  const areaView = id => snapshot.layouts?.["sub:" + id]?.nodes?.length ? "sub:" + id : "";
  const changedParts = () => [...diagrams.keys()].filter(changeOf);
  const cap = (op, id) => caps.find(c => c.op === op && (id === undefined || c.target.id === id));

  function changeOf(id) {
    if (snapshot.changes) return snapshot.changes[id] || "";
    const since = elements.get(id)?.changed_revision || 0;
    // The first map of a project has nothing to compare with: none of it changed.
    if (since > 1 && since === snapshot.records?.revision) return "changed";
    return "";
  }
  // Problems of a part, and for an area those of everything inside it.
  function problemsOf(id) {
    const seen = new Map();
    for (const f of [...(snapshot.findings?.[id] || []), ...(areaView(id) ? snapshot.areas?.[id] || [] : [])]) seen.set(f.id || f.title, f);
    return [...seen.values()].filter(f => !["fixed", "verified"].includes(f.status));
  }
  function allProblems() {
    const seen = new Map();
    for (const [place, list] of [...Object.entries(snapshot.findings || {}), ...Object.entries(snapshot.areas || {})]) {
      for (const f of list) {
        if (["fixed", "verified"].includes(f.status)) continue;
        const key = f.id || f.title;
        if (!seen.has(key) || !diagrams.has(seen.get(key).place)) seen.set(key, { f, place });
      }
    }
    return [...seen.values()];
  }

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
      if (!logicViews().includes(logic)) logic = "";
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
    return (lastFrame.architecture?.accepted === false ? "Revision " + revision : "Revision " + revision + " is accepted").replace("Revision undefined is accepted", "Accepted").replace("Revision undefined", "") +
      " · " + count(parts, "part") + (changes.length ? " · " + changes.length + " changed since revision " + (snapshot.records.revision - 1) : "") +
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
        verdict.append(button("Return", () => { returning = !returning; full = false; redraw(); (returning ? graph.querySelectorAll("textarea")[0] : null)?.focus(); },
          { "aria-label": "Return with a note", "aria-expanded": String(returning), class: "ca-quiet" }));
      }
      const yes = button(accept.pending ? "Accepting…" : "Accept", event => actions.accept?.(event), { "aria-label": "Accept revision " + accept.revision, class: "ca-accept" });
      yes.disabled = !!(accept.blocked || accept.pending);
      verdict.append(yes);
    }
  }

  function band(tone, text, ...more) {
    const box = element("div", null, { class: "ca-band ca-" + tone, role: tone === "stop" ? "alert" : "status" });
    box.append(element("p", text), ...more);
    bands.append(box);
  }
  function drawBands() {
    bands.replaceChildren();
    if (!snapshot) return;
    const accept = live.accept;
    if (snapshot.proposal && accept && !accept.accepted && (accept.blocked || accept.reason)) {
      const fix = accept.blocked && accept.fixLabel ? [button(accept.fixLabel, event => actions.unblock?.(event), { "aria-label": accept.fixLabel })] : [];
      band("stop", (accept.blocked ? "Accept waits: " : "Not accepted: ") + accept.reason, ...fix);
    }
    if (lastFrame.architecture?.withdrawn && snapshot.proposal && !accept?.blocked) band("stop", lastFrame.architecture.withdrawn);
    if (snapshot.selected && actions.revision) band("back", "This is " + revisionName(snapshot.selected).replace("Before · ", "").replace("Now · ", "") + ".",
      button("Back to now", () => actions.revision(""), { "aria-label": "Back to now" }));
    else if (snapshot.notice) band("note", snapshot.notice);
    const offer = !readOnly && snapshot.drift?.revision, sync = cap("team/architecture.sync");
    if (snapshot.drift?.state === "DRIFTED") {
      const act = [];
      if (offer && sync && actions.sync) {
        act.push(button(offer.new_uses ? "List the new uses" : "Draw the new revision", event => actions.sync(sync, "review", event.currentTarget), { "aria-label": "Draw the new revision" }));
        if (offer.new_uses) act.push(button("Allow " + count(offer.new_uses, "new use") + " and draw it", event => actions.sync(sync, "allow", event.currentTarget), { "aria-label": "Allow the new uses" }));
      }
      band("drift", snapshot.drift.reason + (offer ? " Marshal can write the next revision from the code; nothing changes until you accept it." : ""), ...act);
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
      which.append(button("Parts", () => go(view), { "aria-label": "Parts", "aria-pressed": String(!logic), class: "ca-choice" }),
        button("Logic", () => showLogic(logic || kinds[0]), { "aria-label": "Logic", "aria-pressed": String(!!logic), class: "ca-choice" }));
      controls.append(which);
      if (logic && kinds.length > 1) menu(controls, "logic", logic, box => {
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
    if (focusOn === "problems" && !problems.length || focusOn === "changes" && !changes.length) focusOn = "";
    if (problems.length) filter("problems", count(problems.length, "problem"), "bad");
    if (changes.length) filter("changes", count(changes.length, "change"), "new");
    if (filters.children.length && !full && !logic) controls.append(filters);

    const right = element("div", null, { class: "ca-right" });
    if (full) for (const [text, what, label] of [["History", "history", "History"], ["More", "more", "More about the drawing"], ["?", "help", "How to use the map"]]) {
      right.append(button(text, () => tell(what), { "aria-label": label }));
    }
    const history = full ? [] : snapshot.history?.length ? snapshot.history : snapshot.selected ? past : [];
    if ((history.length || snapshot.selected && !full) && actions.revision) menu(right, "history", "History", box => {
      const at = snapshot.selected ? snapshot.selected.kind + ":" + snapshot.selected.revision : "";
      for (const [value, name] of [["", "Now"], ...history.map(r => [r.kind + ":" + r.revision, revisionName(r)])]) {
        const item = button(name, () => { opened = ""; actions.revision(value); }, { "aria-label": name });
        if (value === at) item.setAttribute("aria-current", "true");
        box.append(item);
      }
    });
    if (!full) menu(right, "help", "?", box => {
      for (const [a, b] of [["Press a part", "what it does and who it talks to"], ["Press an area", "go inside it"], ["Press a line", "what goes over it"], ["Drag, or arrow keys", "move the map"], ["Ctrl or ⌘ with the wheel, + and −", "zoom"], ["Home", "the whole map"]]) {
        const row = element("p");
        row.append(element("b", a), element("span", b));
        box.append(row);
      }
      for (const [tone, text] of [["new", "new or changed"], ["bad", "has a problem"], ["area", "has parts inside"]]) box.append(element("p", text, { class: "ca-key ca-key-" + tone }));
    }, "How to use the map");
    const zoom = element("div", null, { class: "ca-zoom", role: "group", "aria-label": "Zoom" });
    zoom.append(button("−", () => full ? tell("zoom-out") : lens.scale(0.8, 0, 0, true), { "aria-label": "Zoom out" }),
      button("Fit", () => full ? tell("fit") : lens.fit(true), { "aria-label": "Fit" }),
      button("+", () => full ? tell("zoom-in") : lens.scale(1.25, 0, 0, true), { "aria-label": "Zoom in" }));
    right.append(zoom);
    controls.append(right);
  }
  function menu(host, id, text, fill, label = text) {
    const wrap = element("div", null, { class: "ca-menu" });
    wrap.append(button(text, () => { opened = opened === id ? "" : id; redraw(); }, { "aria-label": label, "aria-expanded": String(opened === id) }));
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

  // Finds in every drawing, also in the areas that are closed.
  function find() {
    results.replaceChildren();
    const q = query.trim().toLowerCase();
    for (const [id, { group }] of nodes) group.setAttribute("data-found", String(!!q && id.toLowerCase().includes(q)));
    if (!q) return;
    const at = id => (id.toLowerCase().indexOf(q) + 1 || 90) + id.length / 100;
    const hits = [...diagrams.keys()].filter(id => (id + " " + (snapshot.parts?.[id]?.purpose || "")).toLowerCase().includes(q)).sort((a, b) => at(a) - at(b));
    for (const id of hits.slice(0, 8)) {
      const item = button(null, () => { query = finder.value = ""; find(); if (full) actions.review?.("show", id); else reveal(id); }, { "aria-label": "Show " + id });
      item.append(element("b", id), element("span", snapshot.parts?.[id]?.parent ? "in " + snapshot.parts[id].parent : snapshot.parts?.[id]?.purpose || ""));
      results.append(item);
    }
    results.append(element("p", hits.length ? hits.length > 8 ? hits.length - 8 + " more; type more of the name" : "" : "No part has this name."));
  }

  function go(name, from) {
    if (!name) return;
    view = name;
    selected = null;
    picked = logic = "";
    redraw();
    if (from) canvas.focus();
  }
  function showLogic(name) {
    logic = name;
    focusOn = ""; // a filter speaks of parts; its button is not here to undo it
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
    const svg = canvas = shape("svg", { class: "ca-canvas" + (fresh ? " ca-fresh" : ""), role: "group", tabindex: 0,
      "aria-label": "Architecture diagram. Arrow keys pan, plus and minus zoom, Home fits." });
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
    const hint = element("p", logic ? "Select a step to see where it leads." : "Select a component to see what it does and what it talks to.", { class: "ca-hint" });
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
      const wire = shape("path", { d, "marker-end": "url(#" + arrow + ")", style: "--at:" + (edge.points[0][0] / later * 8 + 2).toFixed(1) });
      wire.append(shape("title", {}, edge.caption || edge.id));
      const g = shape("g", { class: "ca-edge", "data-change": connection && !logic && changeOf(edge.id) || "", "aria-label": connection ? nameOf(connection.from) + " to " + nameOf(connection.to) : edge.caption || edge.id });
      // A thin line is hard to hit: a wide one, unseen, takes the press.
      const hit = shape("path", { d, class: "ca-hit" });
      g.append(wire, hit);
      // A line without a condition is named after its ends, which stand there already.
      if (logic && edge.label_at && edge.caption && !edge.caption.includes(" → ")) g.append(shape("text", { class: "ca-kind ca-guard", x: edge.label_at[0], y: edge.label_at[1] - 9, "text-anchor": "middle" }, edge.caption));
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
      const change = logic ? "" : changeOf(id), bad = logic ? 0 : problemsOf(id).length;
      const about = [change, area ? count(snapshot.layouts[area].nodes.length, "part") + " inside" : "", bad ? count(bad, "problem") : ""].filter(Boolean).join(", ");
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
      if (bad) body.append(shape("circle", { class: "ca-dot", cx: width - 1, cy: 1, r: 12 }), shape("text", { class: "ca-dot-n", x: width - 1, y: 6, "text-anchor": "middle" }, String(bad)));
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
    const meant = key => focusOn === "problems" ? problemsOf(key).length > 0 : focusOn === "changes" ? !!changeOf(key) || holds(key) : true;
    for (const [key, { group }] of nodes) group.setAttribute("class", "ca-node" + ((id || one ? near.has(key) : meant(key)) ? "" : " ca-dim"));
    for (const { id: name, g, d, connection: c, own } of lines) {
      const linked = one ? name === line : !!id && !!c && (c.from === id || c.to === id);
      // The lines of what is open can be reached with the keyboard as well.
      if (c) g.setAttribute("tabindex", linked ? "0" : "-1");
      if ((g.getAttribute("class") === "ca-edge ca-linked") !== linked) {
        g.replaceChildren(...[...g.children].slice(0, own));
        if (linked) stream(g, d, 3, 2.6);
      }
      g.setAttribute("class", "ca-edge" + (linked ? " ca-linked" : (id || one) && c || !id && focusOn ? " ca-dim" : ""));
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
    for (const [key, { group, chip }] of nodes) {
      group.setAttribute("aria-pressed", String(key === id));
      chip.setAttribute("aria-pressed", String(key === id));
    }
    light(id, line);
    inspector.replaceChildren();
    const inside = element("div", null, { class: "ca-inside" });
    inspector.append(inside);
    if (id || line || returning) inspector.parentNode?.setAttribute("data-side", slides ? "over" : "open");
    if (returning && snapshot.proposal) drawReturn(inside);
    else if (line) drawLine(inside, line);
    else if (id) (logic ? drawStep : drawPart)(inside, id);
    else drawSummary(inside);
    if (id || line || returning) return;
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
    if (inside) host.append(element("h2", inside));
    const purpose = inside ? snapshot.parts?.[inside]?.purpose : snapshot.purpose;
    if (purpose) host.append(element("p", purpose));
    const problems = allProblems(), changes = changedParts();
    if (problems.length && focusOn !== "changes") {
      heading(host, "Problems");
      for (const { f, place } of problems.slice(0, 6)) row(host, f.title, [diagrams.has(place) ? place : "", f.evidence].filter(Boolean).join(" · "), () => diagrams.has(place) && reveal(place), "ca-row-" + (f.severity === "error" ? "bad" : "warn"));
    }
    if (changes.length && focusOn !== "problems") {
      heading(host, snapshot.proposal ? "What this draft changes" : "Changed since the last accepted map");
      for (const id of changes.slice(0, 8)) row(host, id, changeOf(id) + " · " + (snapshot.parts?.[id]?.purpose || ""), () => reveal(id), "ca-row-new");
    }
    const rules = live.review?.rules || [];
    if (snapshot.proposal && rules.length) {
      heading(host, "Rules you accept with it");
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

  function drawReturn(host) {
    host.append(element("h2", "Return the draft"), element("p", "Say what should be different. The Marshal reads it and draws the next revision."));
    const back = cap("run/architecture.comment");
    const text = element("textarea", null, { "aria-label": "What should be different", maxlength: 8000, rows: 5, placeholder: selected ? "About " + selected + "…" : "What should be different?" });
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
    topic(host, id, () => nodes.get(id).group);
    if (changeOf(id)) host.append(element("p", changeOf(id) === "new" ? "New in this map" : cap1(changeOf(id)) + " in this map", { class: "ca-badge" }));
    if (detail?.purpose) host.append(element("p", detail.purpose));
    if (areaView(id)) host.append(button("Open its " + count(snapshot.layouts[areaView(id)].nodes.length, "part"), () => go(areaView(id), true), { "aria-label": "Open " + id, class: "ca-accept" }));
    for (const f of snapshot.findings?.[id] || []) problem(host, f);
    const links = Object.values(snapshot.connections || {});
    for (const [name, source, destination] of [["Receives from", "to", "from"], ["Sends to", "from", "to"]]) {
      const found = links.filter(c => c[source] === id);
      if (!found.length) continue;
      heading(host, name);
      for (const c of found) {
        const other = c[destination], label = [c.carries || c.imports, c.protocol || (c.origin === "planned" ? "planned" : ""), c.access].filter(Boolean).join(" · ");
        if (diagrams.has(other)) row(host, other, label, () => reveal(other));
        else host.append(element("p", other + (label ? " · " + label : "")));
      }
    }
    const facts = element("dl");
    const fact = (name, value) => { if (value) facts.append(element("dt", name), element("dd", value)); };
    if (detail?.files?.length) fact("Files", detail.files.slice(0, 12).join("\n") + (detail.files.length > 12 ? "\n+" + (detail.files.length - 12) + " more" : ""));
    fact("Kind", detail?.kind === "component" ? "" : detail?.kind);
    fact("Functions", (snapshot.functions?.[id] || []).map(f => f.title + " · " + f.status).join("\n"));
    fact("Changed in revision", record?.changed_revision > 1 ? record.changed_revision : "");
    const change = detail?.change;
    if (change) fact(change.revision > 1 ? "Changed by goal" : "First mapped for goal", (change.goal || "Not recorded") + " · revision " + change.revision);
    if (facts.children.length) host.append(facts);
    const steps = (snapshot.logic?.links?.[id] || []).filter(name => logicViews().includes(name));
    if (steps.length) heading(host, "How it works");
    for (const name of steps) row(host, name, "", () => showLogic(name));
    drawNotes(host, record);
  }
  function topic(host, text, from) {
    const header = element("div", null, { class: "ca-part" });
    header.append(element("h2", text), button("×", () => {
      const back = from();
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
      for (const f of snapshot.findings?.[id] || []) problem(host, f);
      fact("Carries", c.carries);
      fact("How", c.protocol);
      fact("May", c.access && c.access.split("").map(x => ({ R: "read", W: "write", X: "run" }[x] || x)).join(", "));
      fact("Uses", c.imports);
      fact("How it is known", { extracted: "Read from the code", planned: "Planned; the code does not have it yet", stated: "Stated, not read from the code" }[c.origin]);
      const since = elements.get(id)?.changed_revision;
      fact("Changed in revision", since > 1 ? since : "");
    }
    heading(host, "Between");
    for (const key of [c.from, c.to]) row(host, nameOf(key), logic ? snapshot.logic.actors?.[key] || "" : snapshot.parts?.[key]?.purpose || "", other(key));
    if (facts.children.length) host.append(facts);
    if (!logic) drawNotes(host, elements.get(id));
  }
  // One step of a logic drawing, and where it leads.
  function drawStep(host, id) {
    topic(host, nameOf(id), () => nodes.get(id).group);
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
    for (const note of Object.values(snapshot.records.notes || {})) {
      if (note.anchor === record.id) host.append(element("p", "Owner note: " + note.text, { class: "ca-note" }));
    }
    const may = caps.find(c => c.op === "architecture/note.add" && c.target.id === record.id &&
      c.revision === snapshot.records.revision);
    if (readOnly || !may || !actions.previewNote) return;
    const input = element("textarea", null, { "aria-label": "Owner note", maxlength: 8000, rows: 2, placeholder: "A note for the Marshal and the workers" });
    input.value = drafts.get(record.id) || "";
    const save = button("Save note", event => input.value.trim() && actions.previewNote(may, input.value, event.currentTarget), { "aria-label": "Save note" });
    save.disabled = !input.value.trim();
    input.oninput = () => { drafts.set(record.id, input.value); save.disabled = !input.value.trim(); };
    host.append(input, save);
  }
  const cap1 = text => text.charAt(0).toUpperCase() + text.slice(1);

  function problem(host, f) {
    const box = element("article", null, { class: "ca-problem ca-problem-" + (f.severity === "error" ? "bad" : "warn") });
    box.append(element("b", f.title), element("span", [f.evidence || "No file named", f.source].filter(Boolean).join(" · ") + (f.stale ? " · may be out of date: " + f.stale_reason : "")));
    const may = !readOnly && f.id && cap("architecture/finding.status", f.id);
    if (may && actions.finding) {
      const steps = element("div", null, { class: "ca-picks", role: "group", "aria-label": "Where this problem stands" });
      const why = element("input", null, { "aria-label": "What closes it", placeholder: "What closes it: a commit or a check" });
      for (const value of statuses) {
        const item = button(value, event => {
          if (value === f.status) return;
          // A closed problem needs its proof.
          if (["fixed", "verified"].includes(value) && !why.value.trim()) { why.hidden = false; why.focus(); return; }
          actions.finding(may, value, why.value.trim(), event.currentTarget);
        }, { "aria-label": "Mark as " + value, "aria-pressed": String(value === f.status) });
        steps.append(item);
      }
      why.hidden = true;
      box.append(steps, why);
    } else box.append(element("span", f.status));
    host.append(box);
  }

  function reveal(id) {
    if (!diagrams.has(id)) return false;
    returning = false;
    if (logic || !nodes.has(id)) {
      logic = "";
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
    if (logic || view !== name) {
      logic = "";
      view = name;
      selected = null;
      redraw();
    }
    choose(null, id);
    lines.find(l => l.id === id).g.focus();
    return true;
  }

  function select(anchor) {
    const entry = [...elements].find(([, record]) => record.id === anchor);
    return !!entry && (reveal(entry[0]) || revealLine(entry[0]));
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
    const toggle = button(full ? "Back to the map" : "Full review", () => { full = !full; returning = false; opened = ""; redraw(); }, { "aria-label": full ? "Back to the map" : "Full review", class: "ca-quiet" });
    verdict.replaceChildren(toggle, ...verdict.children);
  }

  // clearDraft drops a saved note, not what was typed in its place since then.
  function clearDraft(anchor, saved) {
    if (drafts.get(anchor) !== saved) return;
    drafts.delete(anchor);
    if (nodes.has(selected) && elements.get(selected)?.id === anchor || picked && elements.get(picked)?.id === anchor) choose(selected, picked);
  }
  function returned() { returning = false; returnText = ""; if (lastFrame) redraw(); }

  return { update, reviewHost, select, clearDraft, returned };
}
