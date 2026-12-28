// What waits for the user in other places stands here together, first what holds
// an engine up. Work and memory decisions can be made on their cards.
import "./console-ask.js";
import {make, press, reading, repairNotes, rows, plural, ago, choices} from "./console-places.js";
import {engineName, modelName, levelName} from "./console-engines.js";

const buttons = {chat: "Open the conversation", tasks: "Open in Tasks", architecture: "Open Architecture", memory: "Open Memory"};
const few = 3;

// shortened(words, kind, text, lines) puts a text there, a long one with its first lines until
// it is opened. The styles of its kind cut it at as many lines. all is the text drawn already.
function shortened(words, kind, text, lines = 3, all = make("span", kind, text)) {
  words.append(all);
  if (text.length <= 44 * lines && text.split("\n").length <= lines) return;
  all.classList.add("cw-long");
  words.append(press("Show all", b => {
    const expanded = b.getAttribute("aria-expanded") !== "true";
    b.setAttribute("aria-expanded", String(expanded));
    b.textContent = expanded ? "Show less" : "Show all";
    all.classList.toggle("cw-long", !expanded);
  }, "cv-act quiet", {"aria-expanded": "false"}));
}

// The proposed worker stays unchanged until an option is pressed. The selection
// belongs to this question alone, even when two orders have the same words.
function worker(words, w) {
  const at = w.text.lastIndexOf("Who does it: ");
  const order = at < 0 ? w.text : w.text.slice(0, at).trimEnd();
  const who = at < 0 ? "" : w.text.slice(at + "Who does it: ".length);
  const [proposed, note] = who.split(/\s+(?=It works on a branch of its own)/, 2);
  shortened(words, "", order);
  const summary = make("span", w.change ? "cw-who" : ""), options = make("div", "cv cw-options");
  words.append(summary, options);
  if (w.reason) words.append(make("span", "", w.reason));
  if (note) words.append(make("span", "", note));
  const {proposed: job, modes, engines} = w;
  let engine = job?.engine || Object.keys(engines)[0], model = job?.model, effort = job?.effort, mode = job?.modeID, changed = false;
  function draw() {
    const own = engines[engine], models = own?.model?.options || [], permissions = modes[engine] || {};
    model ||= models[0]?.id;
    mode ||= permissions.now;
    const current = models.find(m => m.id === model);
    const levels = current?.efforts || (model === models[0]?.id ? own?.level?.options : null) || [];
    const title = [engineName(engine), current?.name || modelName(model) || "Default model",
      effort ? levelName(effort) + " effort" : "Default effort", permissions.options?.find(o => o.id === mode)?.name || (!changed && job?.mode) || "Default"].filter(Boolean);
    summary.textContent = "Who does it: " + (!changed && proposed || title.join(" · "));
    if (!w.change) return;
    const pick = (label, items, value, set) => choices(options, label, items, value, id => { changed = true; set(id); draw(); });
    pick("Engine", Object.keys(engines).map(id => ({id, name: engineName(id)})), engine, id => {
      if (engine !== id) { engine = id; model = effort = mode = ""; }
    });
    pick("Model", models.map(m => ({id: m.id, name: m.name || modelName(m.id)})), model, id => {
      if (model !== id) { model = id; effort = ""; }
    });
    pick("Effort", levels.map(e => ({id: e.id, name: e.name || levelName(e.id)})), effort, id => { effort = id; });
    pick("Permissions", permissions.options || [], mode, id => { mode = id; });
  }
  draw();
  return () => changed ? {engine, model, effort, mode} : {};
}

// The actions use the same run and fields as Tasks, including the review and
// the reason an earlier Accept could not finish.
function result(words, w, repairNote) {
  const {run, can} = w, actions = [];
  if (!run) return actions;
  if (run.dropped) words.append(make("span", "", "Rewrites or removes your lines in " + plural(run.dropped, "file") + "."));
  if (run.asksFirst) {
    const [says, ...found] = run.asksFirst.split("\n");
    words.append(make("b", "cw-body", says), ...found.map(line => make("p", "cw-body", line)));
  }
  const unbuilt = run.unbuilt && !run.joining && (!run.join || run.canUndoJoin); // else the connection may be what is missing
  if (unbuilt) words.append(make("b", "cw-body", "If you accept this as it is, " + (run.into || "your branch") + " does not build any more."));
  const why = run.state === "finished" && run.why;
  if (why && run.whyFirst) shortened(words, "cw-body cw-back", why, 10);
  const add = (label, action, fields) => actions.push({label, action, fields});
  const goes = can.goon && (!run.next || run.cut || run.held);
  const tree = run.tree;
  if (tree) {
    const first = tree.First;
    if (tree.Unclear && !tree.Refused) words.append(make("b", "", "Not checked"));
    if (first) words.append(make("span", "cw-body", first));
    const more = make("div");
    for (const line of run.breaks || []) if (line !== first) words.append(make("p", "cw-body", line));
    const rest = (tree.Findings || []).filter(f => f.Existing || f.Text !== first && (!tree.Refused || f.Unknown));
    for (const [title, findings] of [
      ["", rest.filter(f => !f.Existing && !f.Unknown)],
      [tree.Unclear && !tree.Refused ? "" : "Not checked", rest.filter(f => !f.Existing && f.Unknown)],
      ["They were there before", rest.filter(f => f.Existing)]
    ]) {
      if (title && findings.length) more.append(make("b", "", title));
      for (const f of findings) more.append(make("p", "cw-body", f.Text));
    }
    if (more.children.length) words.append(press("Show all", b => {
      if (more.isConnected) more.remove();
      else b.after(more);
      b.textContent = more.isConnected ? "Show less" : "Show all";
      b.setAttribute("aria-expanded", String(more.isConnected));
    }, "cv-act quiet", {"aria-expanded": "false"}));
    for (const limit of tree.Limits || []) words.append(make("small", "tree-note", limit));
  }
  // What is not in the work, or what it still needs, has to be known before it is accepted.
  const told = [!run.whyFirst && why, run.sentBack].filter(Boolean).join("\n");
  if (told) shortened(words, "cw-body cw-back", told, 10);
  if (run.connected) {
    words.append(make("b", "", run.unconnected ? "The engine that was to connect it says" : "The engine that connected it says"));
    const said = reading(run.connected);
    said.classList.add("cw-body", "cw-back");
    shortened(words, "", run.connected, 10, said);
  }
  if (run.joining) words.append(make("span", "cw-body", "Connecting the branch…"));
  if (run.join) words.append(make("span", "cw-body", run.join));
  if (w.failure) words.append(make("span", "cw-body", w.failure));
  if (run.canUndoJoin) add("Choose again", "undojoin");
  else if (run.join && !run.joining && !tree?.Refused) {
    add("Connect the branch", "joinbranch", {question: run.joinID, on: true});
    add("Keep separate", "joinbranch", {question: run.joinID, on: false});
  }
  if (run.refused && run.refused !== tree?.First) words.append(make("span", "", run.refused));
  if (run.conflict?.length) words.append(make("span", "", "Conflicts in " + run.conflict.join(", ")));
  const broken = tree?.Refused && run.yours && !run.joining && !run.cut && !run.held;
  if (broken && can.fixtree) {
    const note = repairNote(run.id);
    words.append(note);
    add("Fix again", "fixtree", {get text() { return note.value; }});
  }
  // Whoever misses something that they ordered says so here.
  if (goes && run.repaired && !broken) {
    const note = repairNote(run.id);
    words.append(note);
    add("Send it back, I ordered it", "goon", {get text() { return ("I ordered what was taken out when this work was sent back. Put it back and leave it in. " + note.value).trim(); }});
  }
  if (goes && (run.conflict?.length || /conflict marks/.test(run.refused))) add("Let a worker repair it", "goon", {repair: true});
  if (run.reviewWhy) words.append(make("span", "", "Review incomplete. " + run.reviewWhy));
  if (run.reviewed) {
    words.append(make("span", "", run.findings ? plural(run.findings, "finding") : "Reviewed, nothing found"));
    for (const f of run.issues || []) words.append(make("p", "cw-body", [f.serious, f.place, f.wrong].filter(Boolean).join(" · ")));
    if (goes && run.findings) add("Send back with findings", "goon", {findings: true});
  }
  const finished = run.state === "finished";
  if (!broken && !run.cut && !run.held && run.state === "failed") {
    if (goes) add("Go on", "goon");
    if (can.build) add("Build it anew", "again");
  }
  if (run.cut || run.held) {
    if (w.waiting && can.goonafter) add("Go on after the limit resets", "goonafter");
    if (goes && !w.waiting && !(run.cut && !run.branch)) add("Go on", "goon");
    if (goes && run.held) {
      for (const engine of w.alternatives) add("Go on with " + engineName(engine), "goon", {engine});
      for (const a of run.limit?.accounts || []) add("Go on with " + a.name, "goon", {account: a.id});
    }
    if (can.build) add("Build it anew", "again");
  }
  if (can.accept && !run.joining && (!tree?.Refused || broken) && (!run.join || run.canUndoJoin) && !run.empty && (broken || finished || run.branch)) {
    if (run.myFiles?.length) words.append(make("span", "", "Your uncommitted changes are in " + run.myFiles.join(", ")));
    if (run.inWay && run.myFiles?.length && can.settle) {
      add("Commit my changes, then accept", "settle", {on: false, files: run.myFiles});
      add("Put my changes aside, then accept", "settle", {on: true, files: run.myFiles});
    }
    add(broken ? "Accept" : !finished ? "Accept what is there" : run.into ? "Accept into " + run.into : "Accept", "accept");
  }
  if (can.decline) add("Decline", "decline");
  if (can.review && !run.reviewing) add(run.reviewed ? "Review again" : "Review", "review");
  // What can be accepted as it stands is offered first, as in Tasks. Work that would leave the
  // branch not building is not.
  if (unbuilt) for (const a of actions) a.plain = ["accept", "settle", "decline", "review"].includes(a.action);
  const accept = (broken || finished) && !unbuilt && !run.conflict?.length && !run.inWay ? actions.findIndex(a => a.action === "accept") : -1;
  if (accept > 0) actions.unshift(...actions.splice(accept, 1));
  return actions;
}

// open(wait, button) opens the place of one of them; choose(button, wait, choice)
// answers one that has its choices with it.
export function mountWaits(slot, open, choose) {
  const box = make("section", "cw-box", null, {"aria-label": "Waits for you"});
  const title = make("h2"), list = make("ul"), more = press("", () => { all = !all; paint(); }, "cv-act quiet");
  // A conversation needs its room: beside it the list scrolls inside itself (see the
  // styles). Over the card of a question, or beside one about the tree, which are answered
  // first, it is one line until it is opened. Otherwise tree findings and connection choices
  // stand open.
  const fold = press("", () => { shown = !shown; paint(); }, "cv-act quiet cw-fold"), phone = matchMedia("(max-width:719px)");
  box.append(title, fold, list, more);
  let waits = [], all = false, shown = false, lead = "", talking = false, card = false, tree = false, folded = false, now = 0;
  phone.addEventListener?.("change", paint);
  function paint() {
    if (!waits.length) return box.remove();
    if (!box.isConnected) slot.append(box);
    // One that is answered right here does not wait in another place.
    const asks = waits.filter(w => w.blocks).length, rest = waits.length - asks, away = !waits.some(w => w.blocks && (w.place === "tasks" || w.choices?.length));
    title.textContent = [asks && plural(asks, "question waits", "questions wait") + (away ? " in another place" : " for your answer"), rest && (asks ? rest + " more" : plural(rest, "thing", "things")) + (rest === 1 ? " waits" : " wait") + " for your word"].filter(Boolean).join(", ");
    // The heading of the page says the same already.
    title.hidden = !(asks && rest) && /(in another place|in other places|for your answer|for your word)\.$/.test(lead);
    const decision = waits.some(w => w.run?.tree || w.run?.join || w.run?.sentBack || w.run?.connected || w.run?.unbuilt || w.run?.state === "finished" && w.run.why);
    const first = card || tree;
    const compact = !decision && phone.matches && talking && !first && asks > 0 && waits.length > 1;
    const folds = talking && (first || !decision && phone.matches && !asks);
    const what = (waits.length === 1 ? "what waits" : "the " + waits.length + " things that wait") + (!asks ? " for your word" : away ? " in another place" : " for you");
    if (folds !== folded) [folded, shown] = [folds, list.contains(document.activeElement)]; // what is being written stays
    if (folds) title.hidden = true; // the button says it
    fold.hidden = !folds;
    fold.textContent = (shown ? "Hide " : "Show ") + what;
    fold.setAttribute("aria-expanded", String(shown));
    list.hidden = folds && !shown;
    const limit = compact ? 1 : talking ? waits.length : Math.max(few, asks);
    // Folding a worker must preserve the choices made on its start card.
    const repairNote = repairNotes(list);
    rows(list, all || talking ? waits : waits.slice(0, limit), w => JSON.stringify(w), w => {
      const li = make("li"), words = make("div"), name = make("b", "", w.name || "Without a title");
      words.append(name);
      const asked = !w.start && make("span", "", consoleAsk.brief(w.text));
      const selected = w.start && worker(words, w);
      if (!w.start && !w.run?.tree?.Refused && !w.run?.join) words.append(asked);
      const answers = w.choices || result(words, w, repairNote);
      const called = ": " + (w.name || "Without a title"), here = choose && answers.length;
      if (w.choices?.length && !w.start) {
        if (w.replaces) asked.textContent += " It takes the place of “" + w.replaces + "”.";
        if (w.body && w.body !== w.name) words.append(make("p", "cw-body", w.body));
        if (w.previous) words.append(make("p", "cw-body", "Previously — " + w.previous));
        // Whoever says Yes here has to see what it is said to.
        const shown = w.question ? consoleAsk.show(consoleAsk.read(w.text, w.plan)) : [];
        if (shown.length) words.append(make("div", "cw-asked"));
        words.lastChild.append(...shown);
        if (w.reason) words.append(make("span", "", "The engine says: " + w.reason));
      }
      // After an answer the next one moves up under the pointer: the second click of a
      // double-click is no answer to it.
      const acts = here ? answers.map((c, i) => {
        const no = w.start && c.id === w.no;
        const label = !w.start ? c.label : no ? "Not now" : "Start";
        const button = press(label, (b, event) => {
          if (event?.detail > 1) return;
          const result = choose(b, w, selected && !no ? {...c, fields: selected()} : c);
          if (c.action === "joinbranch" || c.action === "undojoin") result?.then(answer => {
            if (answer?.status !== "done") {
              const issue = words.querySelector(".tree-error") || make("p", "tree-error", "", {role: "alert"});
              issue.textContent = answer?.text || "Marshal is not answering.";
              words.append(issue);
              issue.scrollIntoView?.({block: "nearest"});
            }
          });
        }, i || c.plain ? "cv-act" : "cv-act first", {"aria-label": label + called});
        button.disabled = !!w.run?.busy;
        return button;
      }) : [];
      acts.push(press(buttons[w.place] || "Open", b => open(w, b), here ? "cv-act quiet" : w.blocks ? "cv-act first" : "cv-act", {"aria-label": (buttons[w.place] || "Open") + called}));
      // What is asked is read first. It scrolls inside itself when it is long, so the answers
      // below it are always in sight.
      if (here) {
        const answers = make("div", "cw-acts");
        answers.append(...acts);
        li.className = "cw-here";
        if (w.run || w.start) li.classList.add("cw-work");
        if (w.start) li.classList.add("cw-start");
        words.className = "cw-words";
        words.tabIndex = 0;
        words.setAttribute("role", "group");
        words.setAttribute("aria-label", "What is asked" + called);
        li.append(words, answers);
      } else li.append(words, ...acts);
      li.dataset.blocks = String(!!w.blocks);
      if (w.since) words.append(make("small", "cw-since"));
      return li;
    }, (li, w) => {
      const since = li.querySelector(".cw-since"), when = since && ago(w.since, now);
      if (since && since.textContent !== when) since.textContent = when && "Asked " + when;
    });
    let index = 0;
    for (const item of list.children) {
      if (!item.dataset.leaving) item.hidden = !all && index++ >= limit;
    }
    more.hidden = list.hidden || waits.length <= limit;
    more.textContent = all ? "Show fewer" : "Show all " + waits.length;
  }
  // page tells what its heading says, whether a conversation stands over the box,
  // whether the card of a question does or the tree asks one, and what time it is.
  return {update(next, page) {
    const work = page?.work;
    const repairs = (work?.jobs || []).filter(j => j.fixing);
    let lines = slot.querySelector(".tree-repairs");
    if (!repairs.length) lines?.remove();
    else {
      if (!lines) {
        lines = make("div", "tree-repairs");
        slot.append(lines);
      }
      rows(lines, repairs, j => JSON.stringify([j.id, j.fixing]), j => {
        const line = make("div", "tree-actions tree-note");
        line.append(make("span", "", j.fixing), press("Stop", b => choose(b, {place: "tasks", id: j.id}, {action: "stop"}), "cv-act quiet"));
        return line;
      });
    }
    if (!next?.length) all = shown = false;
    waits = (next || []).map(w => {
      if (w.place !== "tasks") return w;
      if (w.start) {
        const j = work?.jobs?.find(j => j.id === w.job);
        return {...w, proposed: j && {engine: j.engine, model: j.model, effort: j.effort, modeID: j.modeID, mode: j.mode},
          engines: page?.engines || {}, modes: work?.modes || {}};
      }
      if (w.blocks) return w;
      const run = work?.runs?.find(r => r.id === w.id);
      const waiting = run?.held && Date.parse(run.limit?.until) > (page?.now || Date.now());
      const alternatives = run?.held ? Object.keys(page?.engines || {}).filter(id => id !== (run.limit?.engine || run.engine)) : [];
      // The last try to connect the branch did not succeed, and it waits for another one.
      const tried = run?.joinID && !run.joining && (work?.jobs || []).find(j => j.kind === "join" && j.run === w.id);
      return {...w, run, waiting, alternatives, failure: tried?.state === "failed" && !run.why?.includes(tried.failure) && tried.failure, can: work?.can || {}};
    });
    lead = page?.lead || "";
    [talking, card, tree, now] = [!!page?.talking, !!page?.card, !!page?.tree, page?.now || Date.now()];
    paint();
  }};
}
