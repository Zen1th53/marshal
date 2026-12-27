// What the views Memory, Activity, Team and Report share: the words above a
// view, a list that keeps its rows between two frames, the states without
// content, and the mark of a model.
import {engineMark} from "./console-engines.js";
import "./console-reading.js";

export function make(tag, cls, text, attrs) {
  const node = document.createElement(tag);
  if (cls) node.className = cls;
  if (text != null) node.textContent = text;
  for (const [name, value] of Object.entries(attrs || {})) node.setAttribute(name, value);
  return node;
}

export function press(text, onpress, cls = "", attrs) {
  const node = make("button", cls, text, attrs);
  node.type = "button";
  node.onclick = event => onpress(node, event);
  return node;
}

// The words of an engine, read as the conversation reads them. A Web address
// opens in a new tab; a press on a place on the computer copies its path.
export function reading(text) {
  const box = make("div", "pl-read");
  const put = (host, tree) => {
    for (const piece of tree) {
      if (!piece.tag) { host.append(piece.text); continue; }
      const node = make(piece.tag, piece.cls.replace(/\bct-/g, "rd-"), piece.text);
      if (piece.to) Object.assign(node, {target: "_blank", rel: "noopener noreferrer"}).setAttribute("href", piece.to);
      if (piece.copy) {
        node.type = "button";
        node.title = piece.copy;
        node.onclick = () => {
          const say = said => { node.setAttribute("data-said", said); setTimeout(() => node.removeAttribute("data-said"), 1600); };
          return navigator.clipboard.writeText(piece.copy).then(() => say("Path copied"), () => say("Not copied"));
        };
      }
      if (piece.children) put(node, piece.children);
      host.append(node);
    }
  };
  put(box, globalThis.consoleReading(String(text || "")));
  return box;
}

export function drawing(viewBox, paths, cls) {
  const ns = "http://www.w3.org/2000/svg", svg = document.createElementNS(ns, "svg");
  svg.setAttribute("viewBox", viewBox);
  svg.setAttribute("aria-hidden", "true");
  svg.setAttribute("class", cls);
  paths.forEach((d, i) => {
    const path = document.createElementNS(ns, "path");
    path.setAttribute("d", d);
    path.style.setProperty("--at", i);
    svg.append(path);
  });
  return svg;
}

// The address of one thing, to keep or to send: never the secret of a link.
export function copyLink(section, id, name) {
  return press("Copy link", b => {
    const say = text => { b.textContent = text; setTimeout(() => { b.textContent = "Copy link"; }, 1600); };
    return navigator.clipboard.writeText(location.origin + "/#console/" + section + "/" + encodeURIComponent(id)).then(() => say("Copied"), () => say("Not copied"));
  }, "pl-link", {"aria-label": "Copy link to " + name});
}

export const plural = (n, one, many = one + "s") => n + " " + (n === 1 ? one : many);
export const capital = text => text ? text[0].toUpperCase() + text.slice(1) : "";

export function span(seconds) {
  const s = Math.max(0, Math.round(seconds));
  if (s < 60) return s + "s";
  if (s < 3600) return Math.floor(s / 60) + " min";
  if (s < 86400) return Math.floor(s / 3600) + " h" + (s < 36000 && s % 3600 >= 60 ? " " + Math.floor(s % 3600 / 60) + " min" : "");
  return plural(Math.floor(s / 86400), "day");
}
export function ago(iso, now) {
  const at = Date.parse(iso);
  if (!(at > 0)) return "";
  const s = (now - at) / 1000;
  return s < 45 ? "just now" : span(s) + " ago";
}
export const clock = iso => new Date(iso).toLocaleTimeString([], {hour: "2-digit", minute: "2-digit", hourCycle: "h23"});
export function moment(iso) {
  const at = Date.parse(iso);
  return at > 0 ? new Date(at).toLocaleString([], {day: "numeric", month: "short", hour: "2-digit", minute: "2-digit", hourCycle: "h23"}) : "";
}

// Which model or engine somebody is, drawn as every working view draws it.
export function mark(look, cls = "") {
  const el = make("i");
  engineMark(el, look);
  if (cls) el.classList.add(cls);
  return el;
}

// The words above a view. tools holds its search and choices, side its button.
export function heading(root, title) {
  const head = make("header", "pl-head"), words = make("div", "pl-words"), line = make("p", "pl-line"), side = make("div", "pl-side"), tools = make("div", "pl-tools");
  const h1 = make("h1", "", title, {tabindex: "-1"});
  words.append(h1, line);
  head.append(words, side);
  root.append(head, tools);
  // The second click of a double-click is never an answer of its own.
  root.addEventListener("click", event => {
    if (event.detail < 2 || !event.target.closest("button")) return;
    event.preventDefault();
    event.stopPropagation();
  }, true);
  return {h1, line, side, tools, say(text) { if (line.textContent !== text) line.textContent = text; }};
}

// One of several: the chosen one is pressed, a count stands beside its name.
// A button that stays is never replaced: a frame may come while it is pressed.
const picks = new WeakMap();
export function choices(host, label, items, chosen, pick) {
  let box = [...host.children].find(n => n.getAttribute("aria-label") === label);
  if (!box) {
    box = make("div", "pl-choices", null, {role: "group", "aria-label": label});
    host.append(box);
  }
  picks.set(box, pick);
  const old = new Map([...box.children].map(n => [n.dataset.id, n]));
  const wanted = items.map(({id, name, count, tone, provider}) => {
    let item = old.get(id);
    if (!item) {
      item = press(null, () => picks.get(box)(id), "cv-filter", {"data-id": id});
      if (provider) item.append(mark({provider}));
      item.append(make("span"), make("small"));
    }
    item.setAttribute("aria-pressed", String(id === chosen));
    item.dataset.tone = tone || "";
    const [word, number] = [...item.children].slice(-2);
    if (word.textContent !== name) word.textContent = name;
    const figure = count ? String(count) : "";
    if (number.textContent !== figure) number.textContent = figure;
    return item;
  });
  if (wanted.length !== box.children.length || wanted.some((n, i) => n !== box.children[i])) {
    const focused = box.contains(document.activeElement) && document.activeElement;
    box.replaceChildren(...wanted);
    if (focused && focused.isConnected) focused.focus({preventScroll: true});
  }
  return box;
}

// Rows by their key: a row that stays is only painted again, a new one
// arrives, and one that is gone leaves softly.
export function rows(host, items, key, create, paint) {
  const old = new Map([...host.children].filter(n => !n.dataset.leaving).map(n => [n.dataset.key, n]));
  let before = host.firstElementChild;
  const next = () => { while (before?.dataset.leaving) before = before.nextElementSibling; return before; };
  items.forEach((item, i) => {
    const id = String(key(item));
    let node = old.get(id);
    if (node) old.delete(id);
    else {
      node = create(item);
      node.dataset.key = id;
      node.style.setProperty("--at", Math.min(i, 14));
      node.classList.add("pl-new");
    }
    paint?.(node, item);
    if (node === next()) before = node.nextElementSibling;
    else host.insertBefore(node, next());
  });
  for (const node of old.values()) leave(node);
}
export function leave(node) {
  if (!node.isConnected || matchMedia("(prefers-reduced-motion:reduce)").matches) return node.remove();
  node.dataset.leaving = "true";
  node.inert = true;
  setTimeout(() => node.remove(), 200);
}

// A view without its content: a drawing, what is so, and the way out of it.
export function scene(art, title, text, ...more) {
  const box = make("div", "pl-scene");
  if (art) box.append(art);
  box.append(make("h2", "", title), make("p", "", text), ...more);
  return box;
}
export function waiting(kind, n) {
  const box = make("div", "pl-waiting pl-waiting-" + kind, null, {"aria-hidden": "true"});
  for (let i = 0; i < n; i++) {
    const card = make("i");
    card.style.setProperty("--at", i);
    box.append(card);
  }
  return box;
}

// The drawer at the right: one thing of the view, over it, so that nothing
// under it moves. Escape and the cross close it, and the focus goes back.
export function drawer(root, label, closed) {
  const node = make("aside", "pl-drawer", null, {"aria-label": label});
  const inside = make("div", "pl-inside");
  node.append(press("×", () => close(), "pl-close", {"aria-label": "Close"}), inside);
  node.hidden = true;
  root.append(node);
  let from = null;
  function open(trigger) {
    if (trigger) from = trigger;
    node.hidden = false;
  }
  function close(focus = true) {
    if (node.hidden) return;
    node.hidden = true;
    closed?.();
    if (focus && from?.isConnected) from.focus({preventScroll: true});
  }
  root.addEventListener("keydown", event => {
    if (event.key !== "Escape" || node.hidden || event.defaultPrevented) return;
    event.preventDefault();
    event.stopPropagation();
    close();
  });
  return {node, inside, open, close, get shown() { return !node.hidden; }};
}

// Each editor keeps its unsent words in this tab, even without browser storage.
const unsent = new Map();
export function sectionDraft(folder, section, ...fields) {
  const key = "marshal-section-draft-" + JSON.stringify([folder, section, ...fields]);
  return {
    read() {
      if (unsent.has(key)) return unsent.get(key);
      try { return JSON.parse(sessionStorage.getItem(key)); } catch { return null; }
    },
    keep(value) {
      if (value == null) unsent.delete(key); else unsent.set(key, value);
      try {
        if (value == null) sessionStorage.removeItem(key);
        else sessionStorage.setItem(key, JSON.stringify(value));
      } catch { /* The page still has the words. */ }
    }
  };
}

// Keep the words for each run when a review or a changed decision replaces its row.
export function repairNotes(host) {
  const notes = new Map();
  for (const input of host.querySelectorAll(".tree-note-input")) {
    if (!input.closest("[data-leaving]")) notes.set(input.dataset.run, input.value);
  }
  return id => {
    const label = "Optional note for the worker";
    const input = make("input", "tree-note-input", null, {placeholder: label, "aria-label": label});
    input.dataset.run = id;
    input.value = notes.get(id) || "";
    return input;
  };
}
