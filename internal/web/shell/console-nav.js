// The Console's sections: a sheet that opens from
// the M, or a rail of icons that is always in sight. On a phone it is the
// sheet. The shell owns the routes; this file only draws where the owner is
// and asks for another place:
//
//   mountConsoleNav(root, {open, sheet, tools, menu, theme}) -> {update, layout, close, focus, dispose}
//   open(id)                    asks the shell for a section
//   theme()                     switches between light and dark
//   sheet()                     the sheet, else the rail; layout() after a change
//   tools                       [{id, name, ready(), run()}], what belongs to the conversation
//   menu                        an element with the page's own switches: last in the sheet,
//                               and what the M of the rail opens, together with the tools
//   update(frame, {current, offline})
const paths = {
  chat: "M4 5.5h16v10.5H11l-4.5 4v-4H4z",
  tasks: "M4 6.5l1.5 1.5L8 5M11 6.5h9M4 12.5L5.5 14 8 11M11 12.5h9M4 18.5L5.5 20 8 17M11 18.5h9",
  runs: "M21 12a9 9 0 11-18 0 9 9 0 0118 0M10 8l6 4-6 4z",
  sun: "M16 12a4 4 0 11-8 0 4 4 0 018 0M12 2v2m0 16v2M2 12h2m16 0h2M5 5l1.5 1.5m11 11L19 19M5 19l1.5-1.5m11-11L19 5",
  theme: "M21 13a9 9 0 11-10-10 8 8 0 0010 10z",
  reviews: "M3 12s3.3-6 9-6 9 6 9 6-3.3 6-9 6-9-6-9-6zM12 9.5a2.5 2.5 0 100 5 2.5 2.5 0 000-5z",
  architecture: "M9 4h6v5H9zM3.5 15.5h6v5h-6zM14.5 15.5h6v5h-6zM12 9v3.2M6.5 15.5v-3.3h11v3.3",
  memory: "M5 6c0-1.7 3.1-3 7-3s7 1.3 7 3-3.1 3-7 3-7-1.3-7-3zM5 6v12c0 1.7 3.1 3 7 3s7-1.3 7-3V6M5 12c0 1.7 3.1 3 7 3s7-1.3 7-3",
  team: "M12 4.5a3 3 0 100 6 3 3 0 000-6zM5.5 19.5c0-3.3 2.9-5.5 6.5-5.5s6.5 2.2 6.5 5.5M5.2 8.5a2 2 0 100 .01M18.8 8.5a2 2 0 100 .01",
  limits: "M4 17a8.5 8.5 0 1116 0M12 16l4-5.5",
  activity: "M3 12.5h4l3-7.5 4 14 3-6.5h4",
  logs: "M4 5h16v14H4zM7.5 9.5l2.5 2.5-2.5 2.5M12.5 14.5h4",
  host: "M7 7h10v10H7zM10 3.5V7M14 3.5V7M10 17v3.5M14 17v3.5M3.5 10H7M3.5 14H7M17 10h3.5M17 14h3.5",
  settings: "M4 7h9M17 7h3M4 17h3M11 17h9M15 5a2 2 0 100 4 2 2 0 000-4zM9 15a2 2 0 100 4 2 2 0 000-4z",
  report: "M5.5 21V4M5.5 5h11l-2 3.8 2 3.7h-11",
  security: "M12 3.5l7 2.8v5.2c0 4.400-2.900 7.600-7 9-4.100-1.400-7-4.600-7-9V6.300z",
  guide: "M12 6.500c-2-1.500-4.700-2-8-2v13.500c3.300 0 6 .5 8 2 2-1.500 4.700-2 8-2V4.500c-3.300 0-6 .5-8 2zM12 6.500V20",
  lock: "M6.500 11h11v8.500h-11zM8.500 11V8.500a3.500 3.500 0 017 0V11",
  conversations: "M3.5 5h12v8.5H8L4.800 16.300v-2.800H3.500zM18.500 9h2v8.500h-1.300V20l-2.700-2.500H10",
  find: "M10.500 4.500a6 6 0 100 12 6 6 0 000-12zM15 15l4.500 4.500"
};

// The order on the page is the order in which a new section arrives: from
// below when it stands lower in the rail, from above when it stands higher.
export const sections = [
  {id: "chat", name: "Conversation", says: "Talk with Marshal and answer what waits."},
  {id: "tasks", name: "Tasks", group: "Work", says: "What is being built, by whom, and what is finished."},
  {id: "reviews", name: "Reviews", group: "Work", says: "What the reviewers found in finished work."},
  {id: "architecture", name: "Architecture", group: "Work", says: "The map of this project and what is about to change in it."},
  {id: "memory", name: "Memory", group: "Work", says: "What Marshal remembers about this project."},
  {id: "security", name: "Security", group: "Work", says: "Soon"},
  {id: "team", name: "Team", group: "Marshal", says: "Who works for you, and what each one is ready for."},
  {id: "limits", name: "Limits", group: "Marshal", says: "How much each provider has left, and when it starts again."},
  {id: "activity", name: "Activity", group: "Marshal", says: "Everything that happened, newest first."},
  {id: "logs", name: "Logs", group: "Marshal", says: "The lines behind it, as they come."},
  {id: "host", name: "This computer", group: "end", says: "Processor, memory, disk, temperature and the version of Marshal."},
  {id: "settings", name: "Settings", group: "end", says: "How Marshal works for you."},
  {id: "report", name: "Report a problem", group: "end", says: "Tell us what went wrong."}
];

// A page that is opened from the menu behind the M and does not stand in the rail.
const apart = [{id: "guide", name: "Documentation", says: "What each part of this window is for."}];
const sectionOf = id => sections.find(s => s.id === id) || apart.find(s => s.id === id);

function make(tag, cls, text) {
  const node = document.createElement(tag);
  if (cls) node.className = cls;
  if (text != null) node.textContent = text;
  return node;
}
export function sectionIcon(id) {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("aria-hidden", "true");
  const path = document.createElementNS("http://www.w3.org/2000/svg", "path");
  path.setAttribute("d", paths[id]);
  svg.append(path);
  return svg;
}

// What stands beside a name. Only what the frame says: a count, or a mark that
// something there waits for the owner.
export function marks(frame) {
  const out = {}, f = frame || {};
  // The question of the open conversation, and those of the others.
  const waits = f.waits || [], here = f.console?.attention ? 1 : 0, talks = here + waits.filter(w => w.place === "chat").length;
  if (talks) out.chat = {needs: true, text: talks > 1 ? String(talks) : "", words: talks > 1 ? talks + " questions wait for you" : here ? "waits for you" : "a question waits in another conversation"};
  const places = f.places || {}, work = places.work || {}, jobs = (work.jobs || []).filter(j => j.state === "running");
  const asks = jobs.filter(j => j.question).length, ready = (work.runs || []).filter(r => r.yours).length, held = (work.runs || []).filter(r => r.held && !r.accountGone).length, missing = (work.runs || []).filter(r => r.held && r.accountGone).length, cut = (work.runs || []).filter(r => r.cut).length;
  if (asks) out.tasks = {needs: true, words: asks + (asks === 1 ? " question waits for you" : " questions wait for you")};
  else if (ready + held + missing + cut) out.tasks = {needs: true, text: String(ready + held + missing + cut), words: [missing && missing + (missing === 1 ? " worker needs" : " workers need") + " another account", ready && ready + (ready === 1 ? " result waits" : " results wait") + " for your word", held && held + (held === 1 ? " worker" : " workers") + " met a limit", cut && cut + (cut === 1 ? " worker was" : " workers were") + " cut off"].filter(Boolean).join(", ")};
  else if (jobs.some(j => !j.waits)) {
    const run = jobs.filter(j => !j.waits).length; // what has not begun does not run
    out.tasks = {text: String(run), words: run + (run === 1 ? " job runs" : " jobs run")};
  }
  const reviewing = jobs.filter(j => j.kind === "review").length;
  if (reviewing) out.reviews = {text: String(reviewing), words: reviewing + (reviewing === 1 ? " review runs" : " reviews run")};
  if (places.map?.drawing?.question) out.architecture = {needs: true, words: "a question waits for you"};
  else if (places.map?.drawing?.state === "running") out.architecture = {words: places.map.drawing.part ? "a part is being read" : "is being drawn"};
  else if (waits.some(w => w.place === "architecture")) out.architecture = {needs: true, words: "a new map waits for your Accept"};
  const kept = places.memory?.waiting?.length;
  if (kept) out.memory = {needs: true, text: String(kept), words: kept + (kept === 1 ? " waits" : " wait") + " for your word"};
  for (const [id, place] of Object.entries(places)) if (place?.locked) out[id] = {locked: true, text: "Soon", words: "soon"};
  if (places.install?.update?.newer) out.report = {text: places.install.update.version, words: "a newer Marshal is available"};
  const low = (f.workers || []).filter(w => w.installed !== false && w.leftPct >= 0 && w.leftPct <= 15);
  if (low.length) out.limits = {warn: true, text: Math.min(...low.map(w => w.leftPct)) + "%", words: "one engine has little left"};
  const s = f.system || {};
  if (s.thermalGuard || s.lowMemory || s.lowDisk) out.host = {warn: true, words: s.lowDisk ? "little disk space left" : s.lowMemory ? "little memory is free" : "this computer is hot"};
  else if (s.warnings?.length) out.host = {warn: true, words: s.warnings[0].reason || "this computer is loaded"};
  return out;
}

export function mountConsoleNav(root, {open, sheet, tools = [], menu, theme}) {
  const calm = matchMedia("(prefers-reduced-motion: reduce)");
  const shell = root.parentElement;
  const items = new Map(), acts = [], all = [];
  let current = "", offline = false, shown = "";

  const opener = make("button", "cn-opener");
  opener.type = "button";
  opener.setAttribute("aria-expanded", "false");
  opener.setAttribute("aria-controls", "console-sections");
  opener.dataset.hint = "none";
  const openerIcon = make("span", "cn-icon"), openerName = make("span", "cn-name"), openerDot = make("span", "cn-dot");
  openerDot.hidden = true;
  openerIcon.append(make("i", "cn-logo"));
  opener.append(openerIcon, openerName, openerDot);

  const shade = make("div", "cn-shade");
  const body = make("div", "cn-body");
  body.id = "console-sections";
  const list = make("div", "cn-list");
  const glow = make("span", "cn-glow"), bar = make("span", "cn-bar");
  glow.setAttribute("aria-hidden", "true");
  bar.setAttribute("aria-hidden", "true");
  list.append(glow, bar);
  body.append(list);
  root.replaceChildren(opener, shade, body);

  if (menu) {
    body.append(menu);
    menu.hidden = false;
    // A dialog or a card takes over: the sheet goes first, and the focus has
    // a place to come back to. A switch leaves it open.
    menu.addEventListener("click", event => {
      const button = event.target.closest("button");
      if (button && button.getAttribute("role") !== "switch") close(true);
    }, true);
  }

  function shortcut(id, icon, title, run) {
    const button = make("button", "cn-item");
    button.type = "button";
    button.id = id;
    button.setAttribute("aria-label", title);
    const mark = make("span", "cn-icon");
    mark.append(sectionIcon(icon));
    if (icon === "theme") mark.append(sectionIcon("sun"));
    button.append(mark, make("span", "cn-name", title));
    button.onclick = () => {
      if (button.getAttribute("aria-disabled") === "true") return;
      close(true);
      run();
    };
    all.push(button);
    box.append(button);
    return button;
  }

  let group, box = list, runs;
  const count = make("span", "cn-note cn-count");
  for (const section of sections) {
    if (section.group !== group) {
      group = section.group;
      box = make("div", "cn-group" + (group === "end" ? " cn-end" : ""));
      box.setAttribute("role", "group");
      box.setAttribute("aria-label", group === "end" ? "Settings and help" : group);
      if (group !== "end") {
        const label = make("p", "cn-label", group);
        label.setAttribute("aria-hidden", "true");
        box.append(label);
      }
      list.append(box);
    }
    const item = make("button", "cn-item");
    item.type = "button";
    item.dataset.section = section.id;
    const icon = make("span", "cn-icon");
    icon.append(sectionIcon(section.id));
    const note = make("span", "cn-note");
    item.append(icon, make("span", "cn-name", section.name), note);
    item.onclick = () => {
      if (item.getAttribute("aria-disabled") === "true") return;
      // A locked one only says a word: the sheet makes way for it, and the focus goes back.
      close("locked" in item.dataset);
      open(section.id);
    };
    items.set(section.id, {item, note, section});
    all.push(item);
    box.append(item);
    if (section.id === "tasks") {
      runs = shortcut("console-open-runs", "runs", "Runs", () => open("tasks"));
      runs.append(count);
      runs.hidden = true;
    }
    if (section.id === "chat") for (const tool of tools) {
      const act = make("button", "cn-item cn-act");
      act.type = "button";
      act.dataset.tool = tool.id;
      const icon = make("span", "cn-icon");
      icon.append(sectionIcon(tool.id));
      act.append(icon, make("span", "cn-name", tool.name));
      act.onclick = () => {
        close(true);
        tool.run();
      };
      acts.push({act, tool});
      all.push(act);
      box.append(act);
    }
  }

  const look = theme && shortcut("console-look", "theme", "Theme", theme), quick = make("div", "cn-quick"), end = box;
  root.append(quick);

  // Runs and the theme stay one press away. The rail has them in sight; with the menu
  // they stand under the M, where the window has room beside the page.
  function near(mode) {
    const wide = mode === "sheet" && shell.offsetWidth >= 960;
    if (wide === (runs.parentNode === quick)) return;
    if (wide) quick.append(...[runs, look].filter(Boolean));
    else {
      items.get("tasks").item.after(runs);
      if (look) end.append(look);
    }
    for (const button of [runs, look]) if (button) button.tabIndex = wide ? 0 : -1;
  }

  function layout() {
    const mode = sheet() ? "sheet" : "rail";
    near(mode);
    if (root.dataset.mode === mode) return;
    root.dataset.mode = shell.dataset.sections = mode;
    close(false);
    // The rail holds the sections alone, so that nothing moves in it. What
    // comes and goes with the conversation stands behind its M.
    if (mode === "rail") menu?.prepend(...acts.map(x => x.act));
    else items.get("chat").item.after(...acts.map(x => x.act));
    for (const {item} of items.values()) {
      if (mode === "rail") delete item.dataset.hint; else item.dataset.hint = "none";
    }
    opener.setAttribute("aria-controls", mode === "rail" && menu ? menu.id : body.id);
    rove(items.get(current)?.item || items.get("chat").item);
    name();
    for (const light of [glow, bar]) light.getAnimations?.().forEach(a => a.cancel());
    place(true);
  }

  // The mark is one light that travels. Its edge leads and the rest follows,
  // so the eye sees where it came from.
  let at = null;
  function place(still) {
    const entry = items.get(current);
    glow.hidden = bar.hidden = !entry;
    if (!entry || !entry.item.offsetHeight) return;
    const node = entry.item, to = {x: node.offsetLeft, y: node.offsetTop, w: node.offsetWidth, h: node.offsetHeight};
    const from = at;
    at = to;
    Object.assign(glow.style, {width: to.w + "px", height: to.h + "px", transform: `translate(${to.x}px,${to.y}px)`});
    const inset = 9, tall = to.h - 2 * inset;
    Object.assign(bar.style, {height: tall + "px", transform: `translate(${to.x}px,${to.y + inset}px)`});
    if (still || !from || calm.matches || !glow.animate || (from.x === to.x && from.y === to.y)) return;
    const curve = "cubic-bezier(.16,1,.3,1)";
    glow.animate([{transform: `translate(${from.x}px,${from.y}px)`}, {transform: glow.style.transform}], {duration: 320, easing: curve});
    if (from.x !== to.x) return;
    const top = Math.min(from.y, to.y) + inset, span = Math.abs(from.y - to.y) + tall;
    bar.animate([
      {transform: `translate(${to.x}px,${from.y + inset}px) scaleY(1)`, easing: "cubic-bezier(.4,0,.7,.4)"},
      {transform: `translate(${to.x}px,${top}px) scaleY(${span / tall})`, offset: .34, easing: curve},
      {transform: `translate(${to.x}px,${to.y + inset}px) scaleY(1)`}
    ], {duration: 420});
  }

  // What belongs to the conversation, as far as it can be used now. One alone
  // takes the whole row, so that no half of it stays empty.
  function offer() {
    for (const {act, tool} of acts) act.hidden = !tool.ready();
    root.dataset.acts = String(acts.filter(({act}) => !act.hidden).length);
  }

  // ---- the sheet
  function isOpen() { return root.dataset.open === "true"; }
  function close(focus) {
    if (!isOpen()) return;
    root.dataset.open = "false";
    opener.setAttribute("aria-expanded", "false");
    if (focus) opener.focus();
  }
  opener.onclick = () => {
    if (isOpen()) { close(true); return; }
    offer();
    // An open window of the page, such as the conversations, would lie over the menu.
    for (const dialog of document.querySelectorAll("dialog")) if (dialog.open) dialog.close();
    root.dataset.open = "true";
    opener.setAttribute("aria-expanded", "true");
    if (rail()) return void [...menu.querySelectorAll("button")].find(x => x.checkVisibility?.() ?? !x.hidden)?.focus({preventScroll: true});
    place(true);
    (items.get(current) || items.get("chat")).item.focus({preventScroll: true});
  };
  shade.onclick = () => close(true);
  function outside(event) { if (isOpen() && !root.contains(event.target)) close(false); }
  document.addEventListener("pointerdown", outside);
  root.addEventListener("keydown", event => {
    if (event.isComposing || event.ctrlKey || event.metaKey || event.altKey) return;
    if (event.key === "Escape" && isOpen()) {
      event.preventDefault();
      event.stopPropagation();
      close(true);
      return;
    }
    const stops = all.filter(x => !x.hidden && x.parentNode !== quick && !(rail() && x.dataset.tool)), index = stops.indexOf(event.target);
    if (index < 0) return;
    const step = {ArrowDown: 1, ArrowUp: -1, ArrowRight: 1, ArrowLeft: -1}[event.key];
    const next = event.key === "Home" ? 0 : event.key === "End" ? stops.length - 1 : step && index + step;
    if (next === undefined || !stops[next]) return;
    event.preventDefault();
    stops[next].focus();
  });
  // Tab enters the rail once, at the place the owner is in or was last.
  root.addEventListener("focusin", event => {
    if (event.target.classList.contains("cn-item") && event.target.parentNode !== quick && !(rail() && event.target.dataset.tool)) rove(event.target);
  });
  function rove(stop) {
    for (const item of all) item.tabIndex = item === stop || item.parentNode === quick || rail() && item.dataset.tool ? 0 : -1;
  }
  const rail = () => root.dataset.mode === "rail";
  function name() {
    opener.setAttribute("aria-label", rail() ? "More of this page" :
      "Sections, now " + (sectionOf(current)?.name || "none") + (openerDot.hidden ? "" : ", something waits for you"));
  }

  function update(frame, view) {
    const work = frame?.places?.work;
    // A lost connection leaves nobody to say what still runs.
    const busy = view.offline ? 0 : (work?.jobs || []).filter(j => j.state === "running" && !j.waits).length;
    const label = busy ? "Runs · " + busy : "Runs";
    if (runs.getAttribute("aria-label") !== label) {
      runs.setAttribute("aria-label", label);
      count.textContent = busy ? String(busy) : "";
    }
    if (view.offline) runs.setAttribute("aria-disabled", "true"); else runs.removeAttribute("aria-disabled");
    const hideRuns = !work?.ready;
    if (runs.hidden !== hideRuns) {
      runs.hidden = hideRuns;
      if (runs.hidden && runs.tabIndex === 0 && runs.parentNode !== quick) rove(items.get("tasks").item);
      place(true);
    }
    const moved = view.current !== current;
    offline = !!view.offline;
    if (moved) {
      items.get(current)?.item.removeAttribute("aria-current");
      current = view.current;
      const entry = items.get(current);
      entry?.item.setAttribute("aria-current", "page");
      shell.dataset.section = current;
      const section = sectionOf(current);
      if (section) openerName.textContent = section.name;
      if (entry) {
        if (!root.contains(document.activeElement)) rove(entry.item);
      }
      place(false);
    }
    offer();
    const say = offline ? {} : marks(frame), key = JSON.stringify([say, offline, current]);
    if (key === shown) return;
    shown = key;
    for (const [id, {item, note, section}] of items) {
      const mark = say[id];
      note.textContent = mark?.text || "";
      if (mark?.locked && !("locked" in item.dataset)) {
        item.dataset.locked = "";
        const lock = make("span", "cn-lock");
        lock.append(sectionIcon("lock"));
        item.insertBefore(lock, note);
      }
      note.className = "cn-note" + (mark?.needs ? " cn-needs" : mark?.warn ? " cn-warn" : "") + (mark && !mark.text ? " cn-point" : "");
      item.setAttribute("aria-label", section.name + (mark ? ", " + mark.words : ""));
      const shut = offline && id !== "chat" && id !== current;
      if (shut) item.setAttribute("aria-disabled", "true"); else item.removeAttribute("aria-disabled");
    }
    openerDot.hidden = !Object.entries(say).some(([id, mark]) => mark.needs && id !== current);
    name();
  }

  const watch = new ResizeObserver(() => { layout(); place(true); });
  watch.observe(shell);
  watch.observe(list);
  root.hidden = false;
  layout();
  return {
    update, layout, close,
    focus() { (root.dataset.mode === "sheet" ? opener : items.get(current)?.item)?.focus(); },
    dispose() {
      watch.disconnect();
      document.removeEventListener("pointerdown", outside);
      if (menu) {
        menu.hidden = true;
        shell.append(menu);
      }
      root.replaceChildren();
      root.hidden = true;
      delete shell.dataset.sections;
      delete shell.dataset.section;
    }
  };
}

// arrive moves a section in: a short way from the side of the rail it stands on.
export function arrive(panes, from, to) {
  if (matchMedia("(prefers-reduced-motion: reduce)").matches) return;
  const place = id => sections.findIndex(s => s.id === id);
  const way = place(to) > place(from) ? 14 : -14;
  for (const pane of panes) {
    if (pane.hidden || !pane.animate) continue;
    pane.animate([{opacity: 0, transform: `translateY(${way}px)`}, {opacity: 1, transform: "none"}],
      {duration: 300, easing: "cubic-bezier(.16,1,.3,1)"});
  }
}

// A section on its way: what it will hold, and one light that passes until it
// is there. When it cannot come, the owner can ask again.
export function arriving(slot, id, again) {
  const section = sectionOf(id);
  const box = make("div", "cn-arriving");
  const mark = make("span", "cn-arriving-mark");
  mark.append(sectionIcon(id));
  const title = make("h1", "", section.name);
  title.tabIndex = -1;
  const says = make("p", "cn-arriving-says", section.says);
  const state = make("p", "cn-arriving-state");
  state.setAttribute("role", "status");
  box.append(mark, title, says, state);
  slot.replaceChildren(box);
  return {
    missing() {
      box.dataset.missing = "true";
      state.textContent = "This part is not here yet.";
      const retry = make("button", "", "Try again");
      retry.type = "button";
      retry.onclick = again;
      box.append(retry);
    }
  };
}
