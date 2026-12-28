// The Settings view. It draws the groups it is given, whatever they are: a
// choice is a row of options, or a list when there are many; an on-off is a
// switch; items are switches that can be moved. Every press works at once.
import {make, press, scene, waiting} from "./console-places.js";
import {engineName, lacking} from "./console-engines.js";
import {createConsoleCopies} from "./console-copies.js";

const many = 4; // more options than this stand in a list, and so do those with a line of their own
const from = {user: "Set by you", project: "Only in this project"};

export function mountConsoleView(slot, board) {
  const root = make("div", "cv console-settings");
  const head = make("header"), says = make("p", "cv-says", "Every choice works at once.");
  head.append(make("h1", "", "Settings", {tabindex: "-1"}), says);
  const find = make("input", "cv-find cs-find", null, {type: "search", "aria-label": "Search settings", placeholder: "Search settings", autocomplete: "off", spellcheck: "false"});
  const body = make("div"), foot = make("div", "cs-foot");
  const copies = createConsoleCopies(board);
  const removal = make("section", "cs-section", null, {"aria-label": "Remove Marshal"});
  root.append(head, find, body, foot, copies.element, removal);
  let available = false, confirming = false, removing = false, removed = false;
  const removeLabel = "Remove Marshal from this computer";
  function showRemoval() {
    removal.replaceChildren();
    removal.hidden = !removed && !removing && (!available || !removeLabel.toLowerCase().includes(find.value.trim().toLowerCase()));
    if (removal.hidden) { confirming = false; return; }
    if (removed || removing) {
      removal.append(make("p", "cs-note", removed ? "Marshal was removed." : "Removing Marshal…", {role: "status"}));
    } else if (confirming) {
      const actions = make("div", "cs-acts");
      const keep = press("Keep Marshal", () => { confirming = false; showRemoval(); }, "cv-act");
      actions.append(keep, press("Yes, remove Marshal", async (button, event) => {
        if (event?.detail > 1 || removing) return;
        const result = board.press(button, "install", "uninstall", {confirmed: true});
        confirming = false;
        removing = true;
        showRemoval();
        removed = (await result)?.status === "done" || removed;
        removing = false;
        showRemoval();
      }, "cv-act"));
      removal.append(make("h2", "", removeLabel + "?"), make("p", "cs-note", "This removes the program and deletes its local reports. Your project and conversations stay on this computer."), actions);
      keep.focus();
    } else {
      removal.append(press(removeLabel, () => { confirming = true; showRemoval(); }, "cs-quiet"));
    }
  }
  slot.append(root);
  let workers = [], team = {}, state = null, offline = false, drawn = "", open = "", opened = "", sure = false, past = null, own = "";

  const can = name => !offline && !!state?.can?.[name];
  // The chosen option is drawn at once; what Marshal says afterwards counts.
  function send(button, action, fields) {
    const row = button.closest(".cs-cell");
    if (row) row.dataset.busy = "true";
    past = null; // it would lack this change
    return board.press(button, "settings", action, fields).then(d => {
      if (row) delete row.dataset.busy;
      drawn = "";
      draw();
      return d;
    });
  }

  function options(one, part, index) {
    const group = make("div", "cs-group" + (part.about ? " cs-told" : "")), key = one.id + "/" + index;
    if (part.title) group.append(make("span", "cs-glabel", part.title));
    const chosen = part.options.find(o => o.chosen), long = part.options.length > many || !!part.about;
    const box = make("div", "cs-options" + (long ? " cs-list" : ""), null, {role: "radiogroup", "aria-label": part.title || one.title});
    for (const option of part.options) {
      const item = press(option.name, b => {
        if (option.chosen) { if (long) { open = ""; drawn = ""; draw(); } return; }
        open = "";
        return send(b, "set", {id: one.id, option: option.id});
      }, "", {role: "radio", "aria-checked": String(option.chosen), "data-focus": key + "/" + option.name});
      if (part.about?.[option.id]) item.append(make("small", "cs-about", part.about[option.id]));
      if (!long && option.chosen) item.prepend(make("i", "cs-thumb", null, {"aria-hidden": "true"}));
      item.disabled = !can("set");
      box.append(item);
    }
    if (!long) { group.append(box); return group; }
    const toggle = press(chosen?.name || "Choose", () => { open = open === key ? "" : key; drawn = ""; draw(); }, "cs-list-toggle",
      {"aria-expanded": String(open === key), "aria-label": (part.title || one.title) + ": " + (chosen?.name || "nothing chosen"), "data-focus": key});
    group.append(toggle);
    if (open === key) group.append(box);
    return group;
  }

  function turn(label, on, focus, click, allowed) {
    const item = press(null, b => click(b), "cv-switch", {role: "switch", "aria-checked": String(on), "aria-label": label, "data-focus": focus});
    item.append(make("i"), make("span", "", on ? "On" : "Off"));
    item.disabled = !allowed;
    return item;
  }

  function control(one) {
    const box = make("div", "cs-control");
    if (one.kind === "items") {
      const list = make("ul", "cs-past");
      for (const item of one.items || []) {
        const row = make("li"), move = (earlier, sign) => {
          const b = press(sign, x => send(x, "move", {id: item.id, on: earlier}), "cs-quiet",
            {"aria-label": "Move " + item.name + (earlier ? " earlier" : " later"), "data-focus": one.id + "/" + item.name + sign});
          b.disabled = !can("move") || !(earlier ? item.earlier : item.later);
          return b;
        };
        row.append(turn(item.name, item.on, one.id + "/" + item.name, b => send(b, "item", {id: item.id, on: !item.on}), can("items")),
          make("span", "", item.name), move(true, "↑"), move(false, "↓"));
        list.append(row);
      }
      box.append(list);
    } else if (one.kind === "on-off") {
      const all = one.parts?.[0]?.options || [], on = all.find(o => o.id === "on"), now = !!on?.chosen;
      box.append(turn(one.title, now, one.id, b => send(b, "set", {id: one.id, option: now ? "off" : "on"}), can("set")));
    } else (one.parts || []).forEach((part, i) => box.append(options(one, part, i)));
    return box;
  }

  // A value that the user writes. What is written stays while the page is drawn anew.
  function written(one) {
    const box = make("div", "cs-own"), field = make("input", "cv-find", null, {type: "text", "aria-label": "Your own command", placeholder: "Your own command", autocomplete: "off", spellcheck: "false", "data-focus": one.id + "/own"});
    field.value = own;
    const use = press("Use this command", b => send(b, "command", {text: own}).then(d => { if (d) { own = ""; drawn = ""; draw(); } }), "cs-quiet", {"data-focus": one.id + "/use"});
    const ready = () => { use.disabled = !own.trim(); };
    field.oninput = () => { own = field.value; ready(); };
    ready();
    box.append(field, use);
    return box;
  }

  // The last changes, read for a press.
  function changes() {
    const box = make("section", "cs-section"), list = make("ul", "cs-changes");
    for (const p of past) {
      const row = make("li");
      row.append(make("b", "", p.title), make("span", "", (p.was || "nothing") + " → " + (p.is || "default")),
        make("small", "", [new Date(p.at).toLocaleString(undefined, {month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hourCycle: "h23"}), p.by, p.onlyHere && "only in this project"].filter(Boolean).join(" · ")));
      list.append(row);
    }
    box.append(make("h2", "", "Last changes"), past.length ? list : make("p", "cs-none", "Nothing was changed yet."));
    return box;
  }

  function cell(one) {
    const row = make("div", "cs-cell", null, {"data-setting": one.id}), name = make("div", "cs-head");
    name.append(make("span", "cs-name", one.title));
    if (one.kind === "items" || /^status line\b/i.test(one.title)) name.append(make("small", "cs-tail", "Terminal only"));
    if (from[one.from]) name.append(make("small", "cs-tail", from[one.from]));
    row.append(name, control(one));
    if (one.ownText && can("command")) row.append(written(one));
    if (one.why) row.append(make("p", "cs-lead", one.why));
    if (one.note) row.append(make("p", "cs-note cs-warn", one.note));
    const acts = make("div", "cs-note cs-acts");
    if (one.perProject && can("here")) {
      const own = one.from === "project";
      acts.append(press(own ? "Use my setting for every project" : "Only in this project", b => send(b, "here", {id: one.id, on: !own}), "cs-quiet", {"data-focus": one.id + "/here"}));
    }
    if (!one.default && can("reset")) acts.append(press("Back to default", b => send(b, "reset", {id: one.id}), "cs-quiet", {"data-focus": one.id + "/reset", "aria-label": "Back to default: " + one.title}));
    if (acts.children.length) row.append(acts);
    return row;
  }

  // The setting that chooses an engine; the others stand under it.
  const ofEngines = one => (one.parts || []).some(p => p.title === "Engine");
  // The engines that no choice offers: they cannot be used yet, or nobody knows.
  function missing() {
    const options = (state?.groups || []).flatMap(g => g.settings || []).filter(ofEngines).flatMap(one => one.parts).flatMap(p => p.options.map(o => o.name));
    // The choice can name it longer, such as "Claude Code".
    const named = name => options.some(o => o === name || o.startsWith(name + " "));
    const unknown = w => ({name: engineName(w.provider), line: w.installed ? "Installed. Its first use shows whether it is signed in." : "Nobody knows yet whether it can be used here.", act: team.check ? {name: w.checking ? "Looking…" : "Check it again", action: "check", off: !!w.checking} : null});
    const all = offline ? [] : workers.map(w => [w.provider, lacking(w, team) || (named(engineName(w.provider)) ? null : unknown(w))]).filter(([, lack]) => lack);
    if (!all.length) return null;
    const list = make("ul", "cs-missing", null, {"aria-label": "Engines that cannot be used yet"});
    for (const [engine, {name, line, act}] of all) {
      const row = make("li"), words = make("p");
      words.append(make("b", "", name), make("span", "", line));
      row.append(words);
      if (act?.address) row.append(make("a", "cs-help", act.name, {href: act.address, target: "_blank", rel: "noreferrer noopener"}));
      else if (act) {
        const help = press(act.name, b => board.press(b, "team", act.action, {engine, ...act.fields}), "cs-help", {"aria-label": act.name + ": " + name, "data-focus": "engine/" + engine});
        help.disabled = !!act.off;
        row.append(help);
      }
      list.append(row);
    }
    return list;
  }
  function draw() {
    const words = find.value.trim().toLowerCase();
    const key = JSON.stringify([state, offline, available, removed, words, open, sure, workers, team, past]);
    if (key === drawn) return;
    drawn = key;
    showRemoval();
    const focus = root.contains(document.activeElement) ? document.activeElement.getAttribute("data-focus") : null;
    body.replaceChildren();
    foot.replaceChildren();
    const groups = state?.groups || [];
    find.hidden = !groups.length;
    if (!state?.ready) return void body.append(scene(null, "No settings here yet", "Marshal keeps no settings that this page can change."));
    if (state.trouble) body.append(make("p", "cs-note cs-bad", state.trouble, {role: "status"}));
    if (!groups.length) {
      if (state.loading) body.append(waiting("rows", 5));
      else body.append(scene(null, "The settings could not be read", "Nothing was changed.", press("Try again", b => send(b, "reload"), "cv-act first")));
      return;
    }
    let shown = 0;
    const others = missing(), names = others?.textContent.toLowerCase();
    if (others && !groups.some(g => (g.settings || []).some(ofEngines)) && (!words || names.includes(words))) {
      const section = make("section", "cs-section");
      section.append(make("h2", "", "Engines"), others);
      body.append(section);
      shown++;
    }
    for (const group of groups) {
      const fits = (group.settings || []).filter(one => !words || [group.heading, one.title, one.why, one.words, ofEngines(one) && names].join(" ").toLowerCase().includes(words));
      if (!fits.length) continue;
      shown += fits.length;
      const section = make("section", "cs-section"), cells = make("div", "cs-cells");
      if (group.heading) section.append(make("h2", "", group.heading));
      cells.append(...fits.map(cell));
      const at = fits.findIndex(ofEngines);
      if (others && at >= 0) cells.children[at].append(others);
      section.append(cells);
      body.append(section);
    }
    if (!shown && removal.hidden) body.append(make("p", "cs-none", "No setting has these words."));
    // All of them at once cannot be taken back, so the button asks in its place.
    if (can("reset") && groups.some(g => (g.settings || []).some(one => !one.default))) {
      foot.append(sure ? press("Yes, bring all back", b => { sure = false; return send(b, "reset", {id: ""}); }, "cs-quiet", {"data-focus": "all"}) :
        press("Bring everything back to default", () => { sure = true; draw(); }, "cs-quiet", {"data-focus": "all"}));
      if (sure) foot.append(press("Keep mine", () => { sure = false; draw(); }, "cs-quiet"));
    }
    if (past) body.append(changes());
    if (can("history")) foot.append(press(past ? "Hide the last changes" : "Last changes", b => {
      if (past) { past = null; return draw(); }
      return board.get("/api/places/settings?what=history").then(r => {
        if (r.d?.status !== "done") return board.feedback("bad", r.d?.text || "This could not be read.");
        past = r.d.past;
        draw();
      }, () => board.feedback("bad", "Marshal is not answering."));
    }, "cs-quiet", {"data-focus": "past"}));
    if (focus) [...root.querySelectorAll("[data-focus]")].find(n => n.getAttribute("data-focus") === focus)?.focus({preventScroll: true});
    if (opened) reveal();
  }

  function reveal() {
    const row = [...body.querySelectorAll("[data-setting]")].find(n => n.getAttribute("data-setting") === opened);
    if (!row) return;
    opened = "";
    row.scrollIntoView({block: "center"});
    row.querySelector("button")?.focus({preventScroll: true});
  }

  find.oninput = draw;
  root.addEventListener("keydown", event => {
    if (event.key !== "Escape" || !open) return;
    event.preventDefault();
    event.stopPropagation();
    open = "";
    draw();
  });
  // Another window can have changed something since this one read them.
  board.press(null, "settings", "reload");
  return {
    update(frame, view) {
      state = frame.places?.settings;
      // One that a choice offers has its place there.
      workers = (frame.workers || []).filter(w => !frame.settings?.engines?.[w.provider]?.model?.options?.length);
      team = frame.places?.team?.can || {};
      offline = !!view.offline;
      available = !offline && !!frame.places?.install?.can?.uninstall;
      removed ||= !!frame.places?.install?.removed;
      copies.update(frame, view);
      draw();
    },
    open(id) { opened = id; reveal(); },
    dispose() { root.remove(); }
  };
}
