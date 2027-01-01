// Tasks and Reviews: what Marshal can do with work, the plan, the workers and
// what they built. The two views read the same place of the frame ("work").
// Everything a worker wrote is untrusted: textContent only.
import "./console-ask.js";
import {sectionDraft, make, press, repairNotes, reading, heading, choices, rows, scene, waiting, drawing, plural, ago, moment, span} from "./console-places.js";
import {engineName, modelName, levelName, engineMark, installation} from "./console-engines.js";

const place = "work";
// The designs whose end was shown, and those whose line was closed.
const shownDesigns = new Set(), closedDesigns = new Set();
const words = (...parts) => parts.filter(Boolean).join(" · ");
const waited = run => {
  const seconds = (Date.parse(run?.started) - Date.parse(run?.queued)) / 1000;
  return seconds >= 1 ? "Waited " + span(seconds) : "";
};
const kinds = {plan: "Plan", build: "Build", join: "Connection", review: "Review", design: "Design", check: "Tests"};
const now = {plan: "Making the plan", build: "Building", join: "Connecting the branch", review: "Reviewing", design: "Writing the design", check: "Running the tests"};
const tests = {passed: "Tests passed", failed: "Tests failed", "not run": "Tests did not run"};
const ends = {running: ["Building", "run"], finished: ["Ready for you", "you"], accepted: ["Accepted", "ok"], declined: ["Declined", "stop"], stopped: ["Stopped", "stop"], failed: ["Not finished", "back"], left: ["Left for later", "stop"], done: ["Done", "ok"]};
const connector = unconnected => unconnected ? "The engine that was to connect it says" : "The engine that connected it says";
const linesShown = 2000, silent = 180;
const tokens = n => n >= 1e6 ? Number((n / 1e6).toFixed(1)) + "M" : n >= 1000 ? Math.round(n / 1000) + "k" : String(n);

const size = n => n >= 1e9 ? (n / 1e9).toFixed(1) + " GB" : n >= 1e6 ? Math.round(n / 1e6) + " MB" : Math.max(1, Math.round(n / 1000)) + " KB";

const art = () => drawing("0 0 460 150", ["M40 30h150v90H40z", "M58 54h90", "M58 74h70", "M58 94h50", "M200 75h50", "m242 67 9 8-9 8", "M262 30h150v90H262z", "m318 76 14 14 28-32"], "pl-art");

// The changes of a run: its files, and the lines of the one that is chosen. place keeps
// which one that is and how far it was read, for when the same changes are drawn anew.
function changes(diff, place) {
  const box = make("div", "cd"), files = make("div", "cd-files", null, {role: "group", "aria-label": "Changed files"});
  const code = make("pre", "cd-code", null, {tabindex: "0"}), rest = make("div", "cd-more");
  box.append(make("p", "cd-note", (diff.files || []).length ? words(plural(diff.files.length, "file"), "+" + diff.added + " −" + diff.removed) : "Nothing was changed."));
  if (!(diff.files || []).length) return box;
  const tabs = diff.files.map(f => {
    const tab = press(f.path, () => show(f), "", {"aria-label": f.path + ", " + f.added + " added, " + f.removed + " removed"});
    if (f.added) tab.append(make("span", "cd-plus", "+" + f.added));
    if (f.removed) tab.append(make("span", "cd-minus", "−" + f.removed));
    files.append(tab);
    return tab;
  });
  function show(f) {
    tabs.forEach((t, i) => t.setAttribute("aria-pressed", String(diff.files[i] === f)));
    code.replaceChildren();
    code.setAttribute("aria-label", f.path);
    const said = {added: "New file", deleted: "Deleted", renamed: "Was " + f.was}[f.change];
    if (said) code.append(make("span", "cd-meta", said + "\n"));
    if (f.binary) code.append(make("span", "cd-meta", "Not a text file.\n"));
    let next = 0, before = null;
    const more = () => {
      const lines = f.lines || [];
      for (const end = Math.min(next + linesShown, lines.length); next < end; next++) {
        const line = lines[next];
        // Lines were left out here: say where the next part begins.
        if (before && line.old && before.old && line.old > before.old + 1 && line.new > before.new + 1 || !before && (line.new || line.old) > 1) code.append(make("span", "cd-meta", "Line " + (line.new || line.old) + "\n"));
        const row = make("span", {added: "cd-add", removed: "cd-del"}[line.kind] || "", line.text + "\n");
        if (line.kind !== "same") row.setAttribute("data-s", line.kind === "added" ? "+" : "−");
        code.append(row);
        before = {old: line.old || before?.old || 0, new: line.new || before?.new || 0};
      }
      rest.replaceChildren();
      if (next < lines.length) rest.append(press("Show more lines", () => { more(); code.focus(); }));
    };
    more();
    const top = place.path === f.path ? place.top : 0;
    [place.path, place.top] = [f.path, top];
    code.scrollTop = top;
    if (top) requestAnimationFrame(() => { code.scrollTop = top; }); // it is not on the page yet
  }
  code.onscroll = () => { if (code.isConnected) place.top = code.scrollTop; };
  box.append(files, code, rest);
  show(diff.files.find(f => f.path === place.path) || diff.files[0]);
  return box;
}

function part(title, ...inside) {
  const box = make("div", "ct-part");
  box.append(make("h3", "", title), ...inside);
  return box;
}

// The commit that takes the work of a worker in names a branch that nobody else knows.
const takenIn = name => String(name || "").replace(/^Merge marshal\/\S+?: /, "Taken in: ");

// A branch by its name. One that an older Marshal made has a number there that says nothing.
const branchName = one => /^marshal\/RUN-/.test(one.name) ? one.title ? "" : one.name.split("/").at(-1) : one.name;

export function mountConsoleView(slot, board) {
  const reviews = board.id === "reviews";
  const root = make("section", "cv pl-root ct-panel");
  slot.append(root);
  const head = heading(root, reviews ? "Reviews" : "Tasks");
  const bands = make("div"), ask = make("div", "ct-new"), body = make("div", "ct-lanes");
  root.append(bands, ask, body);

  let state = null, engines = {}, team = [], lead = {}, offline = false, at = Date.now(), gone = false;
  let open = "", detail = null, detailOf = "", asked = 0, wish = "", told = "";
  let reached = {}, drawn = 0, looking = false, lookNext = 0; // where the open changes are read; when the user's own ones are looked for
  let mind = {engine: "", model: "", effort: "", mode: ""};
  let lists = {}, picked = new Set(), steps = {}; // what was looked up by a press: old work, branches, the steps of a run
  let only = "", note = null; // the group that is shown alone; the row whose words are being written

  const chat = {text: "Open the conversation", run: () => board.show("chat")};
  const can = name => !offline && !!state?.can?.[name];
  // What the last press did is no news after the next one.
  const send = (b, action, fields) => board.press(b, place, action, fields).then(d => { if (d) told = ""; return d; });
  const provider = () => mind.engine || lead.provider || Object.keys(engines)[0] || "";
  const chosen = () => mind.engine ? {engine: mind.engine, model: mind.model || engines[mind.engine]?.model?.options?.[0]?.id || "", effort: mind.effort, mode: mind.mode || modes(mind.engine).now || ""} : {};
  // The permission modes of an engine, and the one that its work begins in when nothing is chosen.
  const modes = engine => state?.modes?.[engine] || {}, modeName = (engine, id) => modes(engine).options?.find(o => o.id === id)?.name;
  // A retry moves from an ended or restored order to Now, where it may ask a question.
  function retryBuild(b, fields) {
    only = "";
    return send(b, "build", {...fields, ...chosen()});
  }
  const restored = task => task.id.startsWith("place:");
  const planned = () => (state?.tasks || []).filter(t => !restored(t));
  const works = id => (state?.functions || []).find(f => f.id === id)?.ready !== false;

  // ---- the box for new work. Its words stay while everything else is drawn anew.
  const field = make("textarea", "ct-field", null, {rows: "3", "aria-label": "What should be done", placeholder: "What should be done?"});
  const who = make("div"), askActs = make("div", "ct-acts");
  const plan = press("Make a plan", b => begin(b, "plan"), "cv-act first");
  const build = press("Build it now", b => begin(b, "build"), "cv-act");
  const change = press("Change the plan this way", b => begin(b, "change"), "cv-act");
  const design = press("Design it first", b => begin(b, "design"), "cv-act quiet"), add = press("Add it as one task", b => begin(b, "add"), "cv-act quiet");
  askActs.append(plan, build, change, design, add);
  ask.append(field, who, askActs);
  let folder, request;
  field.oninput = () => { request.keep(field.value || null); paintAsk(); };
  function begin(b, action) {
    const words = field.value, saved = request;
    return send(b, action, {text: words.trim(), ...chosen()}).then(d => {
      if (d && saved.read() === words) {
        saved.keep(null);
        if (request === saved) { field.value = ""; paintAsk(); }
      }
    });
  }
  function paintAsk() {
    // In Reviews only who reads is chosen here; the work itself stands below.
    ask.hidden = reviews ? !can("review") : !(can("plan") || can("build"));
    field.hidden = askActs.hidden = reviews;
    plan.hidden = !can("plan");
    build.hidden = !can("build");
    change.hidden = !can("change") || !planned().length;
    change.disabled = !field.value.trim() || !works("plan");
    design.hidden = !can("design");
    add.hidden = !can("add");
    design.disabled = add.disabled = !field.value.trim();
    build.className = "cv-act" + (can("plan") ? "" : " first");
    const empty = !field.value.trim();
    plan.disabled = empty || !works("plan");
    build.disabled = empty || !works("build");
  }
  const usually = document.createElement("p");
  usually.className = "cd-note";
  who.after(usually);
  // When nothing is chosen, each kind of work can have an engine of its own.
  function paintUsual() {
    const u = state?.usual || {}, of = [["plan", "plans"], ["build", "builds"], ["review", "reviews"], can("design") && ["design", "designs"]].filter(Boolean).filter(([k]) => u[k]?.engine);
    const different = new Set(of.map(([k]) => JSON.stringify(u[k]))).size > 1;
    usually.hidden = !!mind.engine || !different || ask.hidden;
    text(usually, usually.hidden ? "" : "While you choose nothing: " + of.map(([k, does]) => words(engineName(u[k].engine), modelName(u[k].model), modeName(u[k].engine, modes(u[k].engine).now)) + " " + does).join(", ") + ".");
  }
  // Who does a kind of work when its button is pressed now.
  function named(kind) {
    const w = mind.engine ? chosen() : state?.usual?.[kind];
    return w?.engine ? words(engineName(w.engine), modelName(w.model)).replace(" · ", ", ") : "an engine";
  }
  // Who works. Nothing chosen means the engine of the open conversation.
  function paintWho(host) {
    const ids = Object.keys(engines);
    host.hidden = !ids.length;
    if (!ids.length) return;
    choices(host, "Engine", ids.map(id => ({id, name: engineName(id), provider: id})), provider(), id => { mind = {engine: id, model: "", effort: "", mode: ""}; paint(); });
    const own = engines[provider()] || {}, models = own.model?.options || [], efforts = own.level?.options || [];
    const model = mind.engine ? mind.model || models[0]?.id : lead.model;
    // Every model has its own efforts; one that the next model does not have goes.
    const levels = id => models.find(m => m.id === id)?.efforts || (id === models[0]?.id ? efforts : []);
    const kept = (id, effort) => levels(id).some(e => e.id === effort) ? effort : "";
    choices(host, "Model", models.map(m => ({id: m.id, name: m.name || modelName(m.id)})), model, id => { mind = {engine: provider(), model: id, effort: kept(id, mind.effort || (mind.engine ? "" : lead.effort || "")), mode: mind.mode}; paint(); });
    choices(host, "Thinking", levels(model).map(e => ({id: e.id, name: e.name || e.id})), mind.engine ? mind.effort : lead.effort, id => { mind = {engine: provider(), model: model || "", effort: id, mode: mind.mode}; paint(); });
    // What the engine asks about while it works. Settings say it for every engine.
    choices(host, "Permissions", modes(provider()).options || [], mind.mode || modes(provider()).now, id => { mind = {engine: provider(), model: model || "", effort: mind.engine ? mind.effort : lead.effort || "", mode: id}; paint(); });
  }

  // The reason of a run at a limit names the moment of its end, which passes.
  const whyOf = r => Date.parse(r.limit?.until) <= at ? String(r.why || "").replace(/ It is free again at [^.]*\./, " That limit is over.") : r.why;
  // Work that went on in another run is only an earlier version of it. Work that is done
  // counts again when that run was stopped, failed or was declined. A try that did not finish is over however that one ended.
  function older(r) {
    if ((state.jobs || []).some(j => j.from === r.id && j.state === "running")) return true;
    if (!r.next || r.held || r.cut || r.state === "running") return false;
    const next = state.runs.find(x => x.id === r.next);
    return r.state !== "finished" || !!next?.yours || !["stopped", "failed", "declined"].includes(next?.state);
  }
  const pausedJob = j => j.state === "running" && !!(state.runs || []).find(r => r.id === j.run)?.paused;
  // Marshal says which results wait for the user, so that every place counts the same.
  // One that a limit stopped waits too, but it is no result yet.
  const ready = r => !!r.yours, waitsFor = r => ready(r) || !!r.held || !!r.cut;

  // ---- the lanes
  function lane(id, title, items) { return {id, title, items: items.filter(Boolean)}; }
  function lanes() {
    const jobs = state.jobs || [], runs = state.runs || [], live = jobs.filter(j => j.state === "running");
    // How a connection went stands with its work. Only the last try counts, when it failed, the branch still waits for one and its card does not say why.
    const past = j => j.kind === "join" && (j.state === "done" || jobs.find(k => k.kind === "join" && k.run === j.run) !== j || runs.some(r => r.id === j.run && (!r.joinID || j.failure && r.why?.includes(j.failure))));
    const ended = jobs.filter(j => j.state !== "running" && !past(j) && !(j.kind === "build" && runs.some(r => r.id === j.run)) && !((j.kind === "review" && !j.own || j.kind === "check" || j.kind === "design" && (state.goal?.design || !j.design)) && j.state === "done"));
    const job = j => ({kind: "job", id: j.id, job: j}), run = r => ({kind: "run", id: "run:" + r.id, run: r});
    const seen = new Set(live.map(j => j.kind === "build" && j.run));
    // A try that came to nothing stands with the one that took its place.
    const rest = runs.filter(r => !seen.has(r.id) && !r.later);
    if (reviews) {
      const mine = j => j.kind === "review" || j.kind === "check";
      return [lane("now", offline ? "Before disconnection" : "Now", live.filter(mine).map(job)), lane("ended", "Ended early", ended.filter(j => mine(j) && j.state !== "done").slice(0, 3).map(job)),
        lane("read", "Reviewed", [...ended.filter(j => mine(j) && j.state === "done").map(job), ...(state.ownReviews || []).map(r => ({kind: "kept", id: "kept:" + r.id + "/" + r.review.at, kept: r})), ...rest.filter(r => r.reviewed && !older(r)).map(run)]),
        lane("unread", "Not reviewed", rest.filter(r => !r.reviewed && ready(r)).map(run)),
        lane("runs", "Earlier versions", rest.filter(r => r.reviewed && older(r)).map(run))].filter(l => l.items.length);
    }
    const plan = planned(), task = t => ({kind: "task", id: "task:" + t.id, task: t});
    return [lane("now", offline ? "Before disconnection" : "Now", live.map(job)), lane("ended", "Ended last", ended.filter((j, i) => i < 3 || j.retry === "build" && ["left", "stopped"].includes(j.state)).map(job)),
      lane("orders", "Orders from last time", (state.tasks || []).filter(restored).map(task)),
      lane("you", "Waits for you", rest.filter(waitsFor).map(run)),
      lane("goal", "What it is for", [state.goal && {kind: "goal", id: "goal", goal: state.goal, tasks: plan.length}]),
      lane("plan", "Plan", [...plan.map(task), can("text") && {kind: "text", id: "+text"}]),
      lane("own", "Changed outside a task", can("own") ? (state.own || []).map(o => ({kind: "own", id: "own:" + o.id, own: o})) : []),
      lane("project", "The project", [can("check") && {kind: "check", id: "check", check: state.check, command: state.command, on: live.some(j => j.kind === "check" && j.task === "+branch")},
        (state.advice?.engine || state.advice?.minutes > 0) && {kind: "advice", id: "advice", advice: state.advice},
        can("bring") && {kind: "branches", id: "branches", list: lists.branches, held: lists.held}, can("leftovers") && {kind: "leftovers", id: "leftovers", list: lists.leftovers, picked: [...picked]}]),
      lane("runs", "Built before", rest.filter(r => !waitsFor(r)).map(run)),
      lane("can", "What Marshal can do here", (state.functions || []).map(f => ({kind: "function", id: "function:" + f.id, one: f})))].filter(l => l.items.length);
  }

  function row(item) {
    if (item.kind === "text") return editor();
    const node = make("li", "ct-row"), toggle = press(null, () => turn(item.id), "ct-toggle pl-plain", {"aria-expanded": "false"});
    toggle.append(make("i", "ct-mark", null, {"aria-hidden": "true"}), make("span", "ct-name"), make("span", "ct-result"), make("span", "ct-why"), make("span", "ct-live"), make("span", "ct-who"));
    node.append(toggle, make("div", "ct-actions"), make("div", "ct-note"), make("div", "ct-fold"));
    return node;
  }

  const facts = {
    task({task}) {
      if (restored(task)) return {mark: "wait", name: task.title, why: task.do, acts: [
        can("build") && {text: "Try again", first: true, off: !works("build"), run: b => retryBuild(b, {id: task.id})},
        can("remove") && {text: "Remove", quiet: true, run: b => send(b, "remove", {id: task.id})}
      ].filter(Boolean)};
      // Work that was taken in is not offered again, unless the task was changed since.
      const built = (state.runs || []).find(r => r.state === "accepted" && r.task && r.task === task.id && r.do === task.do);
      const named = ids => (ids || []).map(id => (state.tasks || []).find(t => t.id === id)).filter(Boolean).map(t => "“" + (t.title || t.do) + "”").join(", ");
      const files = task.files || [], first = named(task.after), shares = named(task.shares);
      const order = words(files.length && "Keeps to " + files.slice(0, 3).join(", ") + (files.length > 3 ? " and " + (files.length - 3) + " more" : ""), first && "Starts after " + first, shares && "Names the same files as " + shares);
      return {mark: built ? "ok" : "none", name: task.title || task.do, result: built ? "In " + (built.into || "your branch") : task.claimed ? "Marshal does it itself" : "", why: task.title ? task.do : "", order, acts: [!built && can("build") && {text: task.claimed ? "Let a worker build it" : "Build", first: !task.claimed, off: !works("build"), run: b => send(b, "build", {id: task.id, ...chosen()})}, !built && can("arrange") && {text: "Files and order", quiet: true, run: () => write({id: "task:" + task.id, task: task.id, order: true, files: [...files], after: [...(task.after || [])]})}, !built && can("words") && {text: "Change", quiet: true, run: () => write({id: "task:" + task.id, form: "words", action: "words", go: "Save", fields: {id: task.id},
          rows: [["title", "Title", task.title, 1], ["text", "What should be done", task.do, 4], ["done", "How one sees that it is done", task.done, 2]]})}, can("remove") && {text: "Remove", quiet: true, run: b => send(b, "remove", {id: task.id})}].filter(Boolean),
        more: task.done && [part("How one sees that it is done", make("p", "", task.done))]};
    },
    goal({goal, tasks}) {
      const found = goal.review?.findings || [], reviewing = (state.jobs || []).some(j => j.task === "+plan" && j.state === "running");
      const any = goal.requirements || goal.design || goal.orders?.length || goal.review;
      const design = !!goal.design && newDesign();
      return {mark: found.length ? "you" : "none", name: goal.orders?.at(-1) || (any ? "The goal" : "Nothing is written down yet"), result: goal.review ? found.length ? plural(found.length, "finding") : "Plan reviewed" : design ? "The design is written" : "",
        why: goal.requirements ? "Always holds: " + goal.requirements : any ? "" : "What always holds, and the design, are told to everybody who plans or builds.",
        acts: [can("notes") && {text: "Write it down", quiet: true, run: () => write({id: "goal", form: "notes", action: "notes", go: "Save", empty: true, rows: [["requirements", "What always holds", goal.requirements, 4], ["design", "The design", goal.design, 8]]})},
          can("reviewplan") && tasks && {text: reviewing ? "Reviewing the plan…" : "Let " + named("review") + " review the plan", quiet: true, off: reviewing, run: b => send(b, "reviewplan", chosen())},
          can("forget") && any && {text: "Forget this goal", quiet: true, run: b => send(b, "forget")}].filter(Boolean),
        more: any && [goal.orders?.length && part("What was asked for", list("ct-steps", goal.orders)), goal.requirements && part("What always holds", reading(goal.requirements)), goal.design && part(goal.designFor && goal.designFor !== goal.orders?.at(-1) ? "The design, for “" + goal.designFor + "”" : "The design", reading(goal.design)), goal.review && part(words("What a review of the plan found", engineName(goal.review.engine), moment(goal.review.at)), findings(found))].filter(Boolean)};
    },
    // What earlier workers suggest is only told; the press chooses it above.
    advice({advice: a}) {
      return {mark: "none", name: "What earlier workers suggest", result: words(a.engine && engineName(a.engine), a.minutes > 0 && plural(a.minutes, "minute") + " for a worker"), why: words(a.engine && a.engineWhy, a.minutes > 0 && a.minutesWhy),
        acts: [a.engine && engines[a.engine] && mind.engine !== a.engine && {text: "Choose " + engineName(a.engine), quiet: true, run: () => { mind = {engine: a.engine, model: "", effort: "", mode: ""}; paint(); }},
          a.minutes > 0 && {text: "Open Settings", quiet: true, run: () => board.show("settings")}].filter(Boolean)};
    },
    // The tests of the project, on the user's own branch.
    check({check, command, on}) {
      return {mark: check ? {passed: "ok", failed: "back"}[check.state] || "none" : "none", name: "The tests of your branch", result: check ? tests[check.state] || "" : "", why: words(check?.why, check && ago(check.at, at)) || (command ? "" : "The Settings say how they are run."),
        acts: [{text: on ? "Running…" : check ? "Run them again" : "Run them", off: on, run: b => send(b, "check")}],
        more: (check || command) && [(check?.command || command) && part("The command", make("p", "", check?.command || command)), check?.output && part("What they printed", make("pre", "ct-out", check.output))].filter(Boolean)};
    },
    branches({list: all, held}) {
      return {mark: "none", name: "Branches that no worker here made", result: all ? String(all.length) : "", why: held || (all && !all.length ? "There is none that can be taken in now." : "One that you take in is looked at, reviewed and accepted like the work of a worker."), acts: [{text: all ? "Look again" : "Look for them", quiet: true, run: b => lookUp(b, "branches")}],
        more: all?.length && all.map(one => {
          const row = make("div", "ct-acts");
          row.append(make("p", "", words(one.title || branchName(one), one.title && branchName(one), plural(one.ahead, "commit"), ago(one.at, at))), press("Take it in", b => send(b, "bring", {id: one.name}).then(d => { if (d) { lists.branches = all.filter(x => x !== one); paint(); } }), "cv-act", {"aria-label": "Take in " + (branchName(one) || one.title)}));
          return row;
        })};
    },
    leftovers({list: all}) {
      const acts = [{text: all ? "Look again" : "Look for it", quiet: true, run: b => lookUp(b, "leftovers")}];
      const mine = (all || []).filter(x => !x.older && picked.has(x.id)), branches = mine.filter(x => x.branch), lost = mine.filter(x => x.commits);
      const go = more => b => send(b, "leftovers", {ids: mine.map(x => x.id), ...more}).then(d => {
        if (!d) return;
        const r = d.removed;
        told = words(plural(r.folders, "folder") + " and " + plural(r.branches, "branch", "branches") + " are gone, " + size(r.freed) + " is free", ...r.kept);
        picked = new Set();
        return lookUp(null, "leftovers");
      });
      if (mine.some(x => x.folder)) acts.push({text: "Remove " + plural(mine.filter(x => x.folder).length, "folder"), run: go({})});
      if (branches.length > lost.length) acts.push({text: "Remove folders and branches", run: go({branches: true})});
      if (lost.length) acts.push({text: "Remove also work that is nowhere else", quiet: true, run: go({branches: true, lose: true})});
      return {mark: "none", name: "What old work still takes on the disk", result: all?.length ? size(all.reduce((n, x) => n + x.size, 0)) : "", why: all && !all.length ? "Nothing is left of what was built in this Marshal." : lost.length ? plural(lost.length, "chosen one has", "chosen ones have") + " work that is nowhere else. Without its branch that is lost." : "", acts,
        more: all?.length && all.map(x => x.older ? make("p", "ct-muted", words(x.title, x.size > 0 && size(x.size))) : press(words(x.title, x.folder && size(x.size), x.branch && (x.merged ? "your branch has all of it" : x.commits ? "its work is nowhere else" : x.branch), ago(x.ended, at)), () => { if (!picked.delete(x.id)) picked.add(x.id); paint(); }, "cv-act quiet", {"aria-pressed": String(picked.has(x.id))}))};
    },
    function({one}) {
      const acts = [];
      if (one.ready && one.id !== "deliver") acts.push({text: one.id === "review" ? "Choose the work" : "Open", run: () => goFunction(one.id)});
      return {mark: one.ready ? "ok" : "wait", name: one.name, result: one.ready ? "" : "Not ready", why: one.ready ? one.does : words(one.does, one.why), acts: acts.length && acts};
    },
    own({own}) {
      const id = "own:" + own.id, reviewing = (state.jobs || []).some(j => j.kind === "review" && j.task === own.id && j.state === "running");
      return {mark: "none", name: takenIn(own.name), why: own.about, run: id, acts: can("reviewown") && [{text: reviewing ? "Reviewing…" : "Review", off: reviewing, run: b => send(b, "reviewown", {id: own.id, ...chosen()})}]};
    },
    // A review of changes that no worker made, from an earlier start too.
    kept({kept}) {
      const r = kept.review, found = r.findings || [];
      return {mark: found.length ? "you" : "ok", name: takenIn(kept.name) || "Your changes", result: found.length ? plural(found.length, "finding") : "Nothing found", why: "",
        engine: r.engine, who: words(engineName(r.engine), modelName(r.model), ago(r.at, at)), more: [part("What the reviewer found", findings(found))]};
    },
    job({job}) {
      const running = job.state === "running", q = job.question, acts = [];
      if (offline && running) return {mark: "none", name: job.title || kinds[job.kind], result: "Status unknown"};
      for (const c of q?.choices || []) acts.push({text: c.label, run: b => send(b, "answer", {id: job.id, question: q.id, choice: c.id})});
      const still = running && !q && Date.parse(job.still);
      if (still && can("sendagain")) acts.push({text: "Stop and send again", first: true, run: b => send(b, "sendagain", {id: job.run})});
      if (running && job.tell && can("tell")) acts.push({text: "Tell it something", quiet: true, run: () => write({id: job.id, action: "tell", hint: "The worker reads it while it works", go: "Send"})});
      const run = (state.runs || []).find(r => r.id === job.run);
      if (running && job.kind === "build" && run && can("talk")) acts.push({text: run.talk ? "Let it end by itself" : "Let it wait for my words", quiet: true, run: b => send(b, "talk", {id: run.id, on: !run.talk})});
      if (!running && ["failed", "stopped", "left"].includes(job.state) && !offline) {
        let retry = job.retry;
        if (job.kind === "review") retry = job.task === "+plan" ? "reviewplan" : job.own ? "reviewown" : "review";
        if (job.kind === "check") retry = "check";
        const id = job.own || retry === "build" ? job.task : job.run;
        if (retry && can(retry)) acts.push({text: job.state === "left" ? "Order it again" : "Try again", quiet: job.state === "left", run: b => retry === "build"
          ? retryBuild(b, {id, previous: job.id, text: job.order})
          : send(b, retry, {id, text: job.order, ...chosen()})});
      }
      // It has not started: it is not allowed yet, or has no free place.
      const waits = running && job.waits, paused = waits && run?.paused;
      if (running && job.kind === "build" && run && can("pause")) acts.push({text: paused ? "Let it go on" : "Pause", first: paused, quiet: !paused, run: b => send(b, "pause", {id: run.id, on: !paused})});
      if (running) acts.push({text: "Stop", quiet: true, run: b => send(b, "stop", {id: job.id})});
      const web = job.button?.title && /^https?:\/\//.test(job.button.address || "") && job.button;
      // A step that is done is not what it does now.
      const steps = job.steps || [], doing = steps.filter(s => s.state === "started").at(-1), todo = job.todo || [], done = todo.filter(s => s.state === "done").length;
      const quiet = running && !q && job.heard ? (at - Math.max(Date.parse(job.started), Date.parse(job.heard))) / 1000 : 0, sign = {waits: "○ ", started: "● ", done: "✓ ", failed: "▲ ", declined: "– "};
      const activity = job.progress || words(todo.length && done + " of " + todo.length, job.thinking ? "Thinking" : todo.find(s => s.state === "started")?.title || (doing ? consoleAsk.title(doing.title) : job.writing ? "Writing" : "Working"));
      const mark = q ? "you" : waits || still ? "wait" : running ? job.kind === "review" ? "look" : "run" : ends[job.state]?.[1] || "none";
      return {mark, name: job.title || kinds[job.kind], result: paused ? "Paused" : waits ? q ? "Not started" : "Waits" : running ? now[job.kind] || "Working" : words(kinds[job.kind], ends[job.state]?.[0].toLowerCase()),
        asked: q && consoleAsk.read(q.text, q.plan), reason: q?.reason, why: words(job.fixing, q ? consoleAsk.read(q.text, q.plan).lead : waits || job.failure || job.why || (still ? "Nothing comes from the worker." + (can("sendagain") ? " “Stop and send again” ends this answer, and it goes on with what it knows." : "") : quiet > silent ? "It has given no sign for " + span(quiet) + ". You can wait, or stop it and let it go on." : "")), acts, link: web,
        live: running && q ? ["Waits for your answer", span((at - Date.parse(q.since || job.started)) / 1000)]
          : waits && !paused ? ["Waiting", span((at - Date.parse(run?.queued || job.started)) / 1000)]
          : still ? ["Stands still", span((at - still) / 1000)]
          : running && !waits && [activity, span((at - Date.parse(job.started)) / 1000)],
        engine: job.engine, who: words(engineName(job.engine), modelName(job.model), levelName(job.effort), job.mode, job.kind === "build" && !waits && waited(run)),
        more: [job.order && job.order !== job.title && part("What was asked", make("p", "", job.order)), todo.length && part("What it wants to do", list("ct-steps", todo.map(s => (sign[s.state] || "") + s.title))), job.helpers?.length && part("Its helpers", list("ct-steps", job.helpers.map(s => (sign[s.state] || "") + consoleAsk.title(s.title)))), steps.length && part("Steps", stepList(steps, sign)), job.design && part("The design", reading(job.design)), job.run && triesOf(job.run), ...wrote(job)].filter(Boolean)};
    },
    run({run}) {
      const reviewing = !offline && (run.reviewing || (state.jobs || []).some(j => j.kind === "review" && j.run === run.id && j.state === "running"));
      const past = older(run), mixed = run.state === "finished" && (state.runs || []).find(r => r.next === run.id && r.conflict?.length);
      const [result, mark] = past ? ["An earlier version", "none"] : run.held ? [run.accountGone ? "Account unavailable" : "Met a limit", "you"] : run.cut ? ["Cut off", "you"] : ends[run.state] || [run.state, "none"], acts = [], busy = run.busy;
      // The model that worked on it goes on, unless another one is chosen above. Work
      // that is built anew begins with the one that builds usually. The button says who.
      const by = w => " with " + words(engineName(w.engine), modelName(w.model)).replace(" · ", ", ");
      const differs = w => w.engine && (w.engine !== run.engine || w.model && run.model && ![w.model, modelName(w.model)].includes(run.model));
      const other = differs(chosen()) ? by(chosen()) : "", first = mind.engine ? chosen() : {engine: lead.provider, model: lead.model}, afresh = differs(first) ? by(first) : "";
      // What another run goes on from is not gone on from twice.
      const goes = can("goon") && (!run.next || run.held || run.cut) && !past, clash = run.conflict?.length && ["finished", "stopped", "failed"].includes(run.state);
      // Other changes at the same places a worker can bring together. Anything else that
      // stands in the way is the user's own, and then the work is accepted again.
      const repairs = clash || /conflict marks/.test(run.refused || "");
      const broken = run.tree?.Refused && run.yours && !past && !run.held && !run.cut && !run.joining;
      if (repairs && goes) acts.push({text: "Let a worker repair it" + other, first: true, off: busy, run: b => send(b, "goon", {id: run.id, repair: true, ...chosen()})});
      const limit = run.state === "failed" && goes && run.limit, until = Date.parse(limit?.until), holds = limit && !(until <= at);
      if (holds || (run.accountGone && goes)) acts.push(...alternatives(run, limit || {engine: run.engine, accounts: run.accounts}, until, busy));
      if (!broken && ["stopped", "failed"].includes(run.state) && goes && !(run.cut && !run.branch) && !(holds && until) && !run.accountGone) acts.push({text: "Go on" + other, first: true, off: busy, run: b => send(b, "goon", {id: run.id, ...chosen()})});
      // Accept can be offered: before that the connection may be what is missing.
      const eligible = !run.joining && (!run.tree?.Refused || broken) && (!run.join || run.canUndoJoin);
      const unbuilt = run.unbuilt && !past && eligible && "If you accept this as it is, " + (run.into || "your branch") + " does not build any more.";
      const connection = !past && ["finished", "failed"].includes(run.state) && !run.held && !run.cut;
      if (connection && run.canUndoJoin) {
        acts.push({text: "Choose again", off: busy, run: b => send(b, "undojoin", {id: run.id, decision: run.decision})});
      } else if (connection && run.join && !run.joining && !run.tree?.Refused) {
        for (const on of [true, false]) acts.push({text: on ? "Connect the branch" : "Keep separate", first: on, off: busy,
          run: b => send(b, "joinbranch", {id: run.id, decision: run.decision, question: run.joinID, on})});
      }
      // The user's own files are in the way: either press settles that and accepts.
      const settles = () => { if (eligible && run.inWay && run.myFiles?.length && can("settle")) for (const [words, aside] of [["Commit my changes, then accept", false], ["Put my changes aside, then accept", true]]) acts.push({text: words, off: busy, files: run.myFiles, run: b => deliver(b, "settle", run, {on: aside, files: run.myFiles})}); };
      if (broken || run.state === "finished" && !past) {
        if (eligible && can("accept") && !run.empty) acts.push({text: busy ? "Working…" : broken ? "Accept" : run.into ? "Accept into " + run.into : "Accept", first: !repairs && !run.inWay && !unbuilt, off: busy, run: b => deliver(b, "accept", run)});
        settles();
        if (broken && can("fixtree")) acts.push({text: "Fix again", note: true, off: busy, run: b => send(b, "fixtree", {id: run.id, decision: run.decision, text: b.parentNode.querySelector("input").value})});
        if (!broken && goes) acts.push({text: "Send it back" + other, first: !!unbuilt && !repairs, off: busy, run: () => write({id: "run:" + run.id, action: "goon", fields: () => ({...chosen(), id: run.id, findings: !!run.findings}), hint: run.findings ? "What the reviewer found goes with it. You can add words." : "What should be different?", empty: !!run.findings, go: "Send it back"})});
        if (can("decline")) acts.push({text: "Decline", off: busy, run: b => deliver(b, "decline", run)});
      } else if (["stopped", "failed"].includes(run.state) && eligible && run.branch && !run.empty && !past && can("accept")) {
        acts.push({text: "Accept what is there", quiet: true, off: busy, run: b => deliver(b, "accept", run)});
        settles();
      }
      if (!broken && ["stopped", "failed", "declined"].includes(run.state) && !past && can("build")) acts.push({text: "Build it anew" + afresh, quiet: run.state !== "declined", off: busy || !works("build"), run: b => send(b, "again", {id: run.id, ...chosen()})});
      // The worker's own session knows everything that was said and done in it.
      if (run.reopens && can("reopen") && run.state !== "running" && (!run.next || run.held || run.cut) && !past) acts.push({text: "Say something to this worker", quiet: true, off: busy, run: () => write({id: "run:" + run.id, action: "reopen", fields: () => ({id: run.id}), hint: "What should it know or do? It remembers its work if the engine still has the session.", go: "Send"})});
      if (!past && !broken && ["failed", "stopped"].includes(run.state) && can("decline")) acts.push({text: "Decline", quiet: true, off: busy, run: b => deliver(b, "decline", run)});
      if (["finished", "stopped", "failed"].includes(run.state) && !past && can("review")) acts.push({text: reviewing ? "Reviewing…" : run.reviewed ? "Review again" : "Review", quiet: run.state !== "finished", off: reviewing || !works("review"), run: b => send(b, "review", {id: run.id, ...chosen()})});
      if (["finished", "stopped", "failed"].includes(run.state) && !run.empty && !past && can("check")) {
        const on = (state.jobs || []).some(j => j.kind === "check" && j.run === run.id && j.state === "running");
        acts.push({text: on ? "Running the tests…" : "Run the tests", quiet: true, off: on, run: b => send(b, "check", {id: run.id})});
      }
      const next = run.next && (state.runs || []).find(r => r.id === run.next);
      // Said before the press on Accept, and after a start: what is there now would refuse it.
      const blocked = run.myFiles?.length > 0 && !past && can("accept") && ["finished", "stopped", "failed"].includes(run.state) && "It cannot be taken in as it is: you have changes of your own in " + run.myFiles.join(", ") + " that are in no commit. " + (can("settle") ? "Choose what becomes of them, then it is accepted." : "Commit them or put them aside, then accept this work.");
      // It stands before what the worker asks for when it says what is wrong with the work.
      const why = run.joining ? "Connecting the branch…" : run.tree?.Refused ? words(unbuilt, run.state === "accepted" && "Accepted tree break", run.breaks?.join("\n"), run.state === "finished" && whyOf(run), blocked, run.refused) : past ? words(next ? "A worker " + (next.state === "running" ? "goes" : "went") + " on with it in “" + next.title + "”." : "A worker goes on with it.", whyOf(run)) : run.refused ? words(unbuilt, blocked, "It could not be taken in: " + run.refused + (repairs || unbuilt || run.refused.includes("No worker") ? "" : " No worker can settle this. Settle it, then accept the work again.")) : words(unbuilt, blocked, clash && "It could not be taken in: there are other changes at the same places in " + run.conflict.join(", ") + ".", whyOf(run) || run.waits, mixed && "It was brought together with other changes at the same places in " + mixed.conflict.join(", ") + ". Read its changes before you accept it.", next && "A worker " + (next.state === "running" ? "goes" : "went") + " on with it in “" + next.title + "”" + ({stopped: ", but that was stopped. This one counts again.", failed: ", but that failed. This one counts again.", declined: ", but that was declined. This one counts again."}[next.state] || "."), run.follow, run.reviewWhy && "The review did not come to its end: " + run.reviewWhy);
      const web = run.button?.title && /^https?:\/\//.test(run.button.address || "") && run.button;
      const duration = (Date.parse(run.ended) - Date.parse(run.started)) / 1000;
      const wait = waited(run);
      const took = duration > 0 && Date.parse(run.started) > 0 ? wait ? words(wait, "Worked " + span(duration)) : span(duration) : "";
      return {mark: run.waits ? "wait" : mark, name: run.title || "Work", result: run.waits ? "Waits" : broken ? "Ready for you" : run.empty && run.state === "finished" && !past ? "Nothing was changed" : result, why: (run.asksFirst ? run.asksFirst + "\n" : "") + words(run.whyFirst && why, run.sentBack?.length > 500 ? run.sentBack.slice(0, 500).trimEnd() + "…" : run.sentBack, connection && run.join, run.tree?.Unclear && !run.tree.Refused && ["Not checked", run.tree.First, ...(run.tree.Findings || []).filter(f => !f.Existing && f.Text !== run.tree.First).map(f => f.Text), ...(run.tree.Limits || [])].filter(Boolean).join("\n"), !run.whyFirst && why), acts, link: web, engine: run.engine,
        who: words(run.brought ? "A branch that you took in" : engineName(run.engine), modelName(run.model), levelName(run.effort), run.mode, run.tokensIn + run.tokensOut > 0 && tokens(run.tokensIn + run.tokensOut) + " tokens", run.files && plural(run.files, "file"), run.added + run.removed > 0 && "+" + run.added + " −" + run.removed, ago(run.ended || run.started, at), took, run.reviewed ? run.findings ? plural(run.findings, "finding") : "Reviewed, nothing found" : "", tests[run.check], triesBefore(run.id).length > 0 && plural(triesBefore(run.id).length, "earlier try", "earlier tries"), run.dropped && "takes out or rewrites lines of yours in " + plural(run.dropped, "file")),
        run: run.id, said: !past && run.yours && run.connected, sayer: connector(run.unconnected)};
    }
  };

  const clock = until => new Date(until).toLocaleString([], {...(new Date(until).toDateString() === new Date(at).toDateString() ? {} : {month: "short", day: "numeric"}), hour: "2-digit", minute: "2-digit", hourCycle: "h23"});

  // Choose another account or engine, or wait for a known reset.
  function alternatives(run, limit, until, busy) {
    const out = [], go = with_ => b => send(b, "goon", {id: run.id, ...with_});
    if (until && can("goonafter")) out.push({text: "Wait until " + clock(until) + ", then go on", first: true, off: busy, run: b => send(b, "goonafter", {id: run.id})});
    for (const a of limit.accounts || []) out.push({text: "Go on now with " + engineName(run.engine) + ", " + a.name.replace(/^~\//, ""), off: busy, run: go({account: a.id})});
    const model = limit.model && (engines[limit.engine]?.model?.options || []).find(m => ![m.id, m.name, modelName(m.id)].includes(run.model));
    if (model) out.push({text: "Go on now with " + (model.name || modelName(model.id)), off: busy, run: go({engine: limit.engine, model: model.id, effort: ""})});
    for (const id of Object.keys(engines)) {
      const with_ = mind.engine === id ? chosen() : {engine: id, model: engines[id]?.model?.options?.[0]?.id || "", effort: ""};
      if (id !== limit.engine) out.push({text: "Go on now with " + words(engineName(id), modelName(with_.model)).replace(" · ", ", "), off: busy, run: go(with_)});
    }
    return out;
  }

  // What takes a while to find out is only looked up for a press.
  function lookUp(b, what) {
    if (b) b.disabled = true;
    return board.get("/api/places/work?what=" + what).then(r => r.d, () => null).then(d => {
      if (b) b.disabled = false;
      if (gone) return;
      if (d?.status !== "done") return board.feedback("bad", d?.text || "Marshal is not answering.");
      lists = {...lists, [what]: d[what], ...(what === "branches" && {held: d.held})};
      open = what;
      paint();
    });
  }
  // A reviewer writes each finding on a line with three parts. They are read as the
  // findings of a run are; a line that is not whole yet waits.
  function wrote(job) {
    if (!job.text) return job.findings ? [part("What the reviewer found", findings(job.findings))] : [];
    const found = [], rest = [];
    if (job.kind !== "review") return [part("What it wrote", reading(job.text))];
    for (const line of job.text.split("\n")) {
      const parts = /^[\s*-]*Finding: *(high|medium|low)? *\| *([^|]*?) *\| *(.+)$/i.exec(line);
      if (parts) found.push({serious: (parts[1] || "").toLowerCase(), place: parts[2], wrong: parts[3]});
      else if (job.state !== "running" || !/^[\s*-]*Finding:/i.test(line)) rest.push(line);
    }
    // What was told as findings counts more than what is read out of the words.
    const all = job.findings || found, said = without(rest, all, !!job.findings && !all.length);
    return [(job.findings || all.length > 0) && part("What the reviewer found", findings(all)), said && part("What it wrote", reading(said))].filter(Boolean);
  }
  const clean = "The reviewer found nothing wrong.";
  // What stands among the findings is not told once more as words: the line that was made
  // of one, "- place: what is wrong (high)", or an answer that is one finding as a whole.
  function without(lines, found, none) {
    const plain = text => text.replace(/^[\s*•-]+/, "").replace(/\s+/g, " ").trim();
    const told = new Set(found.map(f => plain((f.place ? f.place + ": " : "") + f.wrong + (f.serious ? " (" + f.serious + ")" : ""))));
    if (none) told.add(clean);
    const said = lines.filter(line => !told.has(plain(line))).join("\n").trim();
    return found.some(f => !f.place && plain(f.wrong) === plain(said)) ? "" : said;
  }
  function findings(found) {
    if (!found.length) return make("p", "ct-muted", clean);
    const ul = make("ul", "ct-findings");
    for (const f of found) {
      const li = make("li");
      li.append(make("b", "", words(f.serious && f.serious[0].toUpperCase() + f.serious.slice(1), f.place)), reading(f.wrong));
      ul.append(li);
    }
    return ul;
  }
  // The tries of the same task that came to nothing before this one.
  const triesBefore = id => (state?.runs || []).filter(r => r.later === id);
  function triesOf(id) {
    const all = triesBefore(id);
    return all.length > 0 && part("Tries before this one", list("ct-steps", all.map(r => words(ends[r.state]?.[0], engineName(r.engine), modelName(r.model), ago(r.ended || r.started, at), whyOf(r)))));
  }
  // The last design that was written here, until a plan was asked for after it.
  function newDesign() {
    const jobs = state?.jobs || [], last = kind => jobs.filter(j => j.kind === kind).reduce((a, b) => !a || Date.parse(b.started) > Date.parse(a.started) ? b : a, null);
    const design = last("design"), planned = last("plan");
    return design?.state === "done" && !(planned && Date.parse(planned.started) > Date.parse(design.started)) ? design : null;
  }
  // What a command wrote stands folded under its step.
  function stepList(steps, sign) {
    const ul = make("ul", "ct-steps");
    for (const s of steps) {
      const li = make("li", "", (sign[s.state] || "") + consoleAsk.title(s.title) + (s.tookMs >= 1000 ? " · " + span(s.tookMs / 1000) : ""));
      if (s.output || s.cut) {
        const more = make("details");
        more.append(make("summary", "", "What it wrote"), ...(s.cut ? [make("p", "ct-muted", s.output ? "The beginning is missing." : "It printed so much that nothing of it was kept.")] : []), ...(s.output ? [make("pre", "", s.output)] : []));
        li.append(more);
      }
      if (s.change) {
        const more = make("details");
        more.append(make("summary", "", "What it changed"), ...consoleAsk.changed(s.change));
        li.append(more);
      }
      ul.append(li);
    }
    return ul;
  }
  function list(cls, lines) {
    const ul = make("ul", cls);
    for (const line of lines) ul.append(make("li", "", line));
    return ul;
  }
  const text = (node, words) => { if (node.textContent !== (words || "")) node.textContent = words || ""; };

  function paintRow(node, item, repairNote) {
    if (item.kind === "text") return;
    const f = facts[item.kind](item), [toggle, acts, noteBox, fold] = node.children, [mark, name, result, why, live, who] = toggle.children;
    const folds = !!(f.run || f.more?.length);
    node.dataset.state = f.mark;
    mark.className = "ct-mark ct-" + f.mark;
    text(name, f.name);
    text(result, f.result);
    const install = f.link && installation(team, "", f.link.address);
    text(why, install ? words(f.why, install.line) : f.why);
    live.hidden = !f.live;
    if (f.live) {
      if (live.children.length !== 2) live.replaceChildren(make("span"), make("span", "ct-clock"));
      text(live.children[0], f.live[0]);
      text(live.children[1], f.live[1]);
    }
    who.hidden = !f.who && !f.order;
    if (f.order) text(who, f.order);
    if (f.who) {
      if (!who.children.length) who.append(make("i"), make("span", "ct-meta"));
      engineMark(who.children[0], {provider: f.engine});
      text(who.children[1], f.who);
    }
    // The buttons are only made anew when they changed: one may be pressed now.
    const all = f.acts || [];
    if (install) all.push({text: install.name, off: install.off || offline, run: b => board.press(b, "team", "install", {engine: install.engine})});
    const unfinished = item.job && item.job.state !== "done" || item.run && !older(item.run) && !["accepted", "declined"].includes(item.run.state);
    if (!offline && (unfinished || !folds || item.task) && !all.some(a => !a.off)) all.push(chat);
    const key = JSON.stringify([all.map(a => [a.text, a.off, a.first, a.quiet]), f.link, item.job?.question?.id, item.run?.myFiles, item.run?.decision, f.said, f.sayer]);
    node.acts = all;
    if (acts.dataset.key !== key) {
      acts.dataset.key = key;
      const line = make("div", "ct-acts");
      all.forEach((a, i) => {
        const b = press(a.text, x => a.files || acts.dataset.key !== key ? a.run(x) : node.acts[i]?.run(x), "cv-act" + (a.first ? " first" : a.quiet ? " quiet" : ""));
        b.disabled = !!a.off;
        if (a.note) line.append(repairNote(item.run.id));
        line.append(b);
      });
      if (f.link && !install) line.append(make("a", "cv-act", f.link.title, {href: f.link.address, target: "_blank", rel: "noreferrer noopener"}));
      acts.replaceChildren(...(f.asked ? consoleAsk.show(f.asked) : []), ...(f.reason ? [make("p", "ct-muted", "The engine says: " + f.reason)] : []), ...(f.said ? [part(f.sayer, reading(f.said))] : []), ...(line.children.length ? [line] : []));
    }
    paintNote(noteBox, item);
    const shown = folds && open === item.id;
    toggle.disabled = !folds;
    if (folds) toggle.setAttribute("aria-expanded", String(shown)); else toggle.removeAttribute("aria-expanded");
    node.className = node.className.replace(" ct-open", "") + (shown ? " ct-open" : "");
    fold.hidden = !shown;
    if (!shown) { if (fold.children.length) { fold.replaceChildren(); delete fold.dataset.key; } return; }
    if (f.run) return paintRun(fold, f.run);
    const inside = JSON.stringify(item);
    if (fold.dataset.key === inside) return;
    fold.dataset.key = inside;
    fold.replaceChildren(...f.more);
  }

  // Words for a worker, written under the row that they are for.
  function write(what) {
    const saved = sectionDraft(folder, "tasks", what.action, what.id);
    note = {text: saved.read() || "", saved, ...what};
    paint();
    body.querySelector(".ct-note :is(textarea,input)")?.focus();
  }
  function paintNote(box, item) {
    const mine = note && note.id === item.id ? note : null;
    box.hidden = !mine;
    if (!mine) { box.replaceChildren(); return; }
    if (box.firstChild) return;
    if (mine.order) return orderOf(box, mine);
    if (mine.form) return formOf(box, mine);
    const area = make("textarea", "ct-field", null, {rows: "3", "aria-label": mine.hint, placeholder: mine.hint}), acts = make("div", "ct-acts");
    const go = press(mine.go, b => send(b, mine.action, {id: mine.id, ...(mine.fields?.() || {}), text: area.value.trim()}).then(d => { if (d) { mine.saved.keep(null); note = null; paint(); } }), "cv-act first", {"aria-label": mine.go + " now"});
    area.value = mine.text;
    area.oninput = () => { mine.text = area.value; mine.saved.keep(mine.text || null); go.disabled = !mine.empty && !area.value.trim(); };
    area.oninput();
    // As in the message box: Enter sends, and with Shift it is a new line.
    area.onkeydown = e => {
      if (e.key !== "Enter" || e.shiftKey || e.isComposing || e.repeat) return;
      e.preventDefault();
      if (!go.disabled) go.click();
    };
    acts.append(go, press("Leave it", () => { mine.saved.keep(null); note = null; paint(); }, "cv-act quiet"));
    box.append(area, acts);
  }

  // Several fields that are kept together: [name, label, words, lines].
  function formOf(box, mine) {
    const acts = make("div", "ct-acts"), fields = mine.rows.map(([name, label, was, lines]) => {
      const area = make("textarea", "ct-field", null, {rows: String(lines), "aria-label": label, placeholder: label});
      area.value = was || "";
      box.append(make("h3", "", label), area);
      return [name, area];
    });
    acts.append(press(mine.go, b => send(b, mine.action, {...(mine.fields || {}), ...Object.fromEntries(fields.map(([name, area]) => [name, area.value.trim()]))}).then(d => { if (d) { note = null; paint(); } }), "cv-act first", {"aria-label": mine.go + " it"}),
      press("Leave it", () => { note = null; paint(); }, "cv-act quiet"));
    box.append(acts);
  }

  // The files that a task keeps to, and the tasks it waits for.
  function orderOf(box, mine) {
    const kept = make("div", "ct-acts", null, {role: "group", "aria-label": "Files it keeps to"}), found = make("div", "ct-acts", null, {role: "group", "aria-label": "Files of the project"});
    const search = make("input", "ct-field", null, {type: "search", "aria-label": "Find a file for this task", placeholder: "Find a file for this task"}), said = make("p", "cd-note", null, {role: "status"});
    const others = planned().filter(t => t.id !== mine.task), waits = make("div", "ct-acts", null, {role: "group", "aria-label": "Starts after"});
    let asks = 0, timer = null;
    const drop = path => { mine.files = mine.files.filter(f => f !== path); draw(); };
    function draw() {
      kept.replaceChildren(...mine.files.map(f => press(f + " ×", () => drop(f), "cv-act quiet", {"aria-label": "Do not keep to " + f})));
      if (!mine.files.length) kept.append(make("p", "cd-note", "No files are named. The worker decides."));
    }
    function look() {
      clearTimeout(timer);
      const turn = ++asks;
      timer = setTimeout(() => board.get("/api/places/work?what=files&text=" + encodeURIComponent(search.value.trim())).then(r => r.d, () => null).then(d => {
        if (gone || turn !== asks) return;
        const files = d?.status === "done" ? d.files : [];
        found.replaceChildren(...files.slice(0, 12).filter(f => !mine.files.includes(f)).map(f => press(f, b => { mine.files.push(f); b.remove(); draw(); }, "cv-act quiet", {"aria-label": "Keep to " + f})));
        text(said, d?.status !== "done" ? d?.text || "The project could not be searched." : !files.length ? "No file has this in its path." : "");
      }), 120);
    }
    for (const t of others) {
      const b = press(t.title || t.do, () => { mine.after = mine.after.includes(t.id) ? mine.after.filter(id => id !== t.id) : [...mine.after, t.id]; b.setAttribute("aria-pressed", String(mine.after.includes(t.id))); }, "cv-act quiet", {"aria-pressed": String(mine.after.includes(t.id))});
      waits.append(b);
    }
    search.oninput = look;
    const acts = make("div", "ct-acts");
    acts.append(press("Save", b => send(b, "arrange", {id: mine.task, files: mine.files, after: mine.after}).then(d => { if (d) { note = null; paint(); } }), "cv-act first", {"aria-label": "Save files and order"}), press("Leave it", () => { note = null; paint(); }, "cv-act quiet"));
    box.append(make("h3", "", "Files it keeps to"), kept);
    if (can("find")) { box.append(search, found, said); look(); }
    if (others.length) box.append(make("h3", "", "Starts after"), waits);
    box.append(acts);
    draw();
  }

  // One run: what the worker says, what a reviewer says, what was changed.
  function paintRun(fold, id) {
    const mine = detail?.id === id ? detail : null, tries = triesOf(id), key = id + ":" + (mine ? mine.key : "") + ":" + triesBefore(id).length;
    if (fold.dataset.key === key) return;
    fold.dataset.key = key;
    if (!mine) return void fold.replaceChildren(waiting("line", 3));
    if (mine.lost) return void fold.replaceChildren(make("p", "ct-muted", mine.lost), press("Try again", () => { detailOf = ""; read(); }, "cv-act"));
    if (reached.id !== id) reached = {id};
    const r = mine.run || {}, out = [];
    if (r.task?.do && r.task.do !== r.task.title) out.push(part("What was asked", make("p", "", r.task.do)));
    if (r.dropped?.length) out.push(part("Lines of yours that it takes out or rewrites", ...r.dropped.flatMap(d => [make("p", "", d.path), d.lines?.length ? make("pre", "ct-out", d.lines.join("\n")) : make("p", "ct-muted", "The whole file, or one that is not text.")])));
    if (tries) out.push(tries);
    if (r.report) out.push(part("What the worker says", reading(r.report)));
    if (r.connected) out.push(part(connector(mine.unconnected), reading(r.connected)));
    if (r.review) out.push(part(words("Review", engineName(r.review.engine), modelName(r.review.model), moment(r.review.at)), findings(r.review.findings || [])));
    if (r.check) out.push(part(words(tests[r.check.state] || "Tests", moment(r.check.at)), ...[r.check.why && make("p", "ct-muted", r.check.why), make("p", "", r.check.command), r.check.output && make("pre", "ct-out", r.check.output)].filter(Boolean)));
    if (r.id && can("steps")) out.push(part("What it did", stepsOf(r.id)));
    const drift = mine.drift;
    if (drift?.compared) {
      const ul = make("ul", "ct-findings");
      for (const d of drift.departures) {
        const li = make("li");
        li.append(make("b", "", words(d.place, d.unknown && "could not be checked")), make("p", "", d.text));
        ul.append(li);
      }
      out.push(part("Against the accepted map", drift.departures.length ? ul : make("p", "ct-muted", "It is built as the map says.")));
    } else if (drift?.lost) out.push(part("Against the accepted map", make("p", "ct-muted", drift.lost)));
    if (mine.diff) out.push(part("Changes", changes(mine.diff, reached)));
    else if (mine.trouble) out.push(part("Changes", make("p", "ct-muted", mine.trouble)));
    if (r.branch) out.push(part("Where it is", make("p", "ct-muted", "Branch " + r.branch + (r.into ? ", for " + r.into : ""))));
    fold.replaceChildren(...out);
  }
  // Every step of a worker, once somebody wants to see them.
  function stepsOf(id) {
    const box = make("div"), sign = {started: "● ", done: "✓ ", failed: "▲ "};
    const draw = () => box.replaceChildren(...(steps[id].length ? steps[id].map(s => s.text ? reading(s.text) : stepList([s], sign)) : [make("p", "ct-muted", "No steps were kept.")]));
    if (steps[id]) draw();
    else box.append(press("Show every step", b => {
      b.disabled = true;
      return board.get("/api/places/work?what=steps&run=" + encodeURIComponent(id)).then(r => r.d, () => null).then(d => {
        b.disabled = false;
        if (d?.status !== "done") return board.feedback("bad", d?.text || "Marshal is not answering.");
        steps[id] = d.steps;
        draw();
      });
    }, "cv-act quiet"));
    return box;
  }
  function read() {
    const own = open.startsWith("own:");
    if (!own && !open.startsWith("run:")) return;
    const id = own ? open : open.slice(4), want = id + ":" + state.version;
    if (detailOf === want) return;
    detailOf = want;
    const mine = ++asked;
    const done = d => {
      if (gone || mine !== asked) return;
      // The user's own files change while they stand here, also with the same count of lines.
      const same = JSON.stringify([d.run, own ? d.diff : [d.diff?.added, d.diff?.removed, d.diff?.files?.length], d.trouble, d.lost, d.drift, d.unconnected]);
      if (detail?.id === id && detail.same === same) return;
      detail = {...d, id, same, key: ++drawn};
      paint();
    };
    // The comparison with the map can take longer than the rest.
    let first, drift;
    const both = () => { if (first) done(drift ? {...first, drift} : first); };
    if (!own && can("drift")) board.get("/api/places/work?what=drift&run=" + encodeURIComponent(id)).then(r => { drift = r.ok && r.d.status === "done" ? r.d : {lost: r.d?.text || "It could not be compared."}; both(); }, () => {});
    return board.get("/api/places/work?" + (own ? "own=" + encodeURIComponent(id.slice(4)) : "run=" + encodeURIComponent(id))).then(r => { first = r.ok && r.d.status === "done" ? r.d : {lost: r.d?.text || "This could not be read."}; both(); }, () => done({lost: "Marshal is not answering."}));
  }
  // Nobody tells when the user changes a file. While Tasks is in view it asks now and then,
  // and less often where that takes long.
  function look() {
    if (reviews || looking || document.hidden || at < lookNext || !can("own")) return;
    looking = true;
    const began = board.now();
    board.get("/api/places/work?what=own").then(() => {
      if (gone || !open.startsWith("own:")) return;
      detailOf = "";
      return read();
    }).catch(() => { /* The page says itself when Marshal is not answering. */ }).finally(() => {
      looking = false;
      lookNext = board.now() + Math.max(5000, 10 * (board.now() - began));
    });
  }
  function turn(id) {
    open = open === id ? "" : id;
    if (open.startsWith("own:")) detailOf = "";
    paint();
  }
  function deliver(b, action, run, more) {
    return send(b, action, {id: run.id, decision: run.decision, ...more}).then(d => {
      if (!d) return;
      told = action !== "decline" ? "“" + run.title + "” is in " + (d.delivery?.into || run.into || "your branch") + " now." + (d.text ? " " + d.text : "") : "“" + run.title + "” was declined. " + (d.delivery?.note || "Your own files stay as they were.") + (d.delivery?.branch ? " What the worker made is kept: open it under “Built before”." : "");
      paint();
    });
  }

  // ---- the plan as one text, to be changed by hand
  function editor() {
    const li = make("li", "ct-row ct-text"), box = make("div", "ct-actions"), start = press("Edit the plan as text", b => {
      b.disabled = true;
      return board.get("/api/places/work?what=text").then(r => {
        b.disabled = false;
        if (!r.ok || r.d.status !== "done") return board.feedback("bad", r.d?.text || "The plan could not be read.");
        const area = make("textarea", "ct-field", null, {rows: "14", "aria-label": "The plan"}), acts = make("div", "ct-acts");
        const saved = sectionDraft(folder, "tasks", "plan");
        const draft = saved.read();
        const revision = draft?.revision ?? r.d.revision;
        area.value = draft?.text ?? r.d.text;
        area.oninput = () => saved.keep({text: area.value, revision});
        acts.append(press("Save", x => send(x, "text", {text: area.value, revision}).then(d => { if (d) close(); }), "cv-act first"), press("Leave it as it was", close, "cv-act"));
        box.replaceChildren(area, acts);
        area.focus();
      }, () => { b.disabled = false; board.feedback("bad", "Marshal is not answering."); });
    }, "cv-act quiet");
    function close() { sectionDraft(folder, "tasks", "plan").keep(null); box.replaceChildren(start); start.focus(); }
    box.append(start);
    li.append(box);
    return li;
  }

  const stopAll = press("Stop everything", b => send(b, "stopall"), "cv-act");
  const holdAll = press("", b => send(b, "pauseall", {on: holdAll.dataset.on === "true"}), "cv-act");

  function gitCard(band, x) {
    const name = make("input", "cv-input", null, {autocomplete: "name", placeholder: "Your name", "aria-label": "Your name"});
    const email = make("input", "cv-input", null, {type: "email", autocomplete: "email", placeholder: "Your email", "aria-label": "Your email"});
    const commit = press("Save here and make the first commit", b => send(b, "prepareAs", {
      id: x.button, text: x.does, name: name.value.trim(), email: email.value.trim()
    }), "cv-act first");
    const later = press("Not now", () => {
      name.value = email.value = "";
      band.check();
      form.hidden = false;
      for (const part of parts) part.hidden = true;
    }, "cv-act quiet");
    const parts = [name, email, commit, later];
    const form = press("Set up Git here", () => {
      form.hidden = true;
      for (const part of parts) part.hidden = false;
      name.focus();
    }, "cv-act");
    form.hidden = true;
    band.append(...parts, form);
    band.check = name.oninput = email.oninput = () => {
      commit.disabled = !can("prepareAs") || !name.value.trim() || !email.value.trim();
    };
  }

  // ---- the page
  function paint() {
    if (gone) return;
    const s = state;
    paintAsk();
    if (!ask.hidden) paintWho(who);
    paintUsual();
    if (!s?.ready) {
      if (body.dataset.state !== "none") {
        body.dataset.state = "none";
        body.replaceChildren(scene(art(), reviews ? "No reviews yet" : "No tasks yet", "Planning, building and reviewing are not connected to this window yet. You can say in the conversation what you want done.", press(chat.text, chat.run, "cv-act first")));
      }
      head.say("");
      bands.replaceChildren();
      return;
    }
    // What stops a function, with the press that helps.
    const blocked = new Map();
    for (const f of s.functions || []) if (!f.ready && f.prepare) blocked.set(f.prepare.button, f);
    // A design is what the user asked for: it opens where they are.
    const done = reviews ? null : newDesign(), written = done && (s.goal?.design || done.design) ? done : null;
    if (written && !shownDesigns.has(written.id)) { shownDesigns.add(written.id); [only, open] = ["", s.goal?.design ? "goal" : written.id]; }
    rows(bands, [written && !closedDesigns.has(written.id) && {id: "design", text: "The design is written. It stands below" + (s.goal?.design ? " under “What it is for”." : "."), plan: can("plan") && written, close: written.id}, told && {id: "told", text: told, close: true}, s.trouble && {id: "trouble", text: s.trouble, again: true}, ...[...blocked].map(([id, f]) => ({
      id: JSON.stringify([id, f.prepare]), text: [f.why, f.prepare.does, f.prepare.needsIdentity && "Which name and email should Git use for commits in this folder only?"].filter(Boolean).join(" "),
      button: id, does: f.prepare.does, identity: f.prepare.needsIdentity
    }))].filter(Boolean), x => x.id, x => {
      const band = make("div", "pl-band", null, {role: "status"});
      band.append(make("p"));
      if (x.plan) band.append(press("Make a plan from it", b => send(b, "plan", {text: x.plan.order || x.plan.title, ...chosen()}), "cv-act first"));
      if (x.close) band.append(press("Close", () => { if (x.id === "design") closedDesigns.add(x.close); else told = ""; paint(); }, "cv-act quiet"));
      if (x.again) band.append(press("Try again", b => send(b, "reload"), "cv-act"));
      if (x.identity) gitCard(band, x);
      else if (x.button) band.append(press(x.button, b => send(b, "prepare"), "cv-act first"));
      return band;
    }, (node, x) => {
      text(node.firstChild, x.text);
      if (x.identity) node.check();
      else if (x.button) node.lastChild.disabled = !can("prepare");
    });
    const all = lanes(), count = id => all.find(l => l.id === id)?.items.length || 0;
    const wait = (s.runs || []).filter(ready).length, held = (s.runs || []).filter(r => r.held && !r.accountGone).length, missing = (s.runs || []).filter(r => r.held && r.accountGone).length, cut = (s.runs || []).filter(r => r.cut).length, asks = (s.jobs || []).filter(j => j.question).length;
    // What has not begun does not run.
    const still = reviews ? 0 : (s.jobs || []).filter(j => j.state === "running" && j.waits && !j.question && !pausedJob(j)).length, rests = reviews ? 0 : (s.jobs || []).filter(pausedJob).length, runs = count("now") - (reviews ? 0 : (s.jobs || []).filter(j => j.state === "running" && j.waits).length);
    paintSide(all);
    head.say(offline ? "Showing the last known state." : !s.loaded ? "" : [runs && plural(runs, reviews ? "review runs" : "job runs", reviews ? "reviews run" : "jobs run"), still && plural(still, "job has", "jobs have") + " not begun", rests && plural(rests, "worker is", "workers are") + " paused", asks && plural(asks, "question waits", "questions wait") + " for you", !reviews && wait && plural(wait, "result waits", "results wait") + " for your word", !reviews && missing && plural(missing, "worker needs", "workers need") + " another account", !reviews && held && plural(held, "worker") + " met a limit", !reviews && cut && plural(cut, "worker was", "workers were") + " cut off"].filter(Boolean).join(" · ") ||
      (reviews ? "Another engine reads what a worker built." : "Say what should be done. You see every change before it is taken in."));
    if (!s.loaded || !all.length) {
      const key = s.loaded ? "empty" : "wait";
      if (body.dataset.state !== key) {
        body.dataset.state = key;
        body.replaceChildren(!s.loaded ? waiting("rows", 4) : reviews ? scene(art(), "No reviews yet", "When a worker has built something, another engine can read it. What it finds stands here.", press("Open the tasks", () => board.show("tasks"), "cv-act first")) :
          scene(art(), "No tasks yet", "You can ask Marshal for work in the conversation.", press(chat.text, chat.run, "cv-act")));
      }
      return;
    }
    if (body.dataset.state !== "list") { body.dataset.state = "list"; body.replaceChildren(); }
    const repairNote = repairNotes(body);
    rows(body, only ? all.filter(l => l.id === only) : all, l => l.id + l.title, l => {
      const section = make("section", "ct-lane", null, {"aria-label": l.title});
      section.append(make("h2", "", l.title), make("ul"));
      return section;
    }, (node, l) => rows(node.lastChild, l.items, i => i.id, row, (node, item) => paintRow(node, item, repairNote)));
    read();
    if (wish) goFunction(wish);
  }

  // The groups with their totals, to show one alone, and the stop for everything.
  function paintSide(all) {
    if (only && !all.some(l => l.id === only)) only = "";
    const groups = all.filter(l => l.id !== "can").map(l => ({id: l.id, name: l.title, count: l.items.filter(i => i.kind !== "text").length})).filter(g => g.count);
    head.tools.hidden = groups.length < 2;
    if (groups.length > 1) choices(head.tools, "Show", [{id: "", name: "Everything", count: groups.reduce((n, g) => n + g.count, 0)}, ...groups], only, id => { only = id; paint(); });
    const runs = (state.jobs || []).filter(j => j.state === "running").length;
    stopAll.hidden = runs < 2 || offline; // one has its own Stop
    const workers = (state.jobs || []).filter(j => j.state === "running" && j.kind === "build" && state.runs?.some(r => r.id === j.run)), hold = workers.some(j => !pausedJob(j));
    holdAll.hidden = reviews || workers.length < 2 || !can("pauseall");
    holdAll.dataset.on = String(hold);
    text(holdAll, hold ? "Pause all workers" : "Let all go on");
    if (!stopAll.isConnected) head.side.append(holdAll, stopAll);
  }

  // Where a function is started from.
  function goFunction(id) {
    wish = "";
    if (id === "branches") {
      if (!can("bring")) return;
      only = "";
      return lookUp(null, id).then(() => {
        if (!gone) [...body.querySelectorAll(".ct-row")].find(n => n.dataset.key === id)?.scrollIntoView?.({block: "center"});
      });
    }
    if (id === "plan" || id === "build") {
      only = "";
    if (ask.hidden) return;
      ask.scrollIntoView?.({block: "center"});
      return field.focus();
    }
    const target = (state?.runs || []).find(ready) || (state?.runs || []).find(r => !r.later);
    if (!target) {
      told = id === "review" ? "There is nothing to review yet. Build something first." : "There is nothing to take in yet. Build something first.";
      return paint();
    }
    if (open !== "run:" + target.id) { open = "run:" + target.id; paint(); }
    const node = [...body.querySelectorAll(".ct-row")].find(n => n.dataset.key === open);
    node?.scrollIntoView?.({block: "center"});
    node?.querySelector("button")?.focus({preventScroll: true});
  }

  return {
    update(frame, view) {
      if (!request || folder !== frame.folder) {
        folder = frame.folder;
        request = sectionDraft(folder, "tasks", "request");
        field.value = request.read() || "";
      }
      state = frame.places?.work;
      engines = frame.settings?.engines || {};
      team = frame.workers || [];
      const usual = state?.usual?.[reviews ? "review" : "build"];
      lead = usual?.engine ? {provider: usual.engine, model: usual.model, effort: usual.effort} : {provider: frame.marshal?.provider, model: frame.marshal?.model, effort: frame.marshal?.effort};
      offline = !!view.offline;
      at = view.now || Date.now();
      paint();
      look();
    },
    // "function:build", "branches", or one run by its number.
    open(id) {
      if (id === "branches") {
        wish = id;
        if (state?.loaded) goFunction(wish);
        return;
      }
      if (!id.startsWith("function:")) {
        // A try that came to nothing, and a worker at its work, stand in another row.
        const run = (state?.runs || []).find(r => r.id === id)?.later || id, job = (state?.jobs || []).find(j => j.kind === "build" && j.run === run && j.state === "running");
        open = job ? job.id : "run:" + run;
        return paint();
      }
      wish = id.slice(9);
      if (state?.loaded) goFunction(wish);
    },
    dispose() { gone = true; root.remove(); }
  };
}
