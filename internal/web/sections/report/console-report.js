// This computer and reports: which Marshal this is and whether there is a newer
// one, what is missing on the computer, and a report of a problem. Nothing is
// sent before the button that says so is pressed.
import {sectionDraft, make, press, heading, moment} from "./console-places.js";
import {installation} from "./console-engines.js";

const web = address => /^https?:\/\//.test(address || "");

function outside(label, address, cls) {
  return make("a", cls, label, {href: address, target: "_blank", rel: "noreferrer noopener"});
}

function fields(list) {
  const box = make("dl", "rp-fields");
  for (const f of list || []) if (f.value) box.append(make("dt", "", f.name), make("dd", "", f.value));
  return box;
}

// The report as plain text, when Marshal gives no file of it.
const written = report => (report.fields || []).filter(f => f.value).map(f => f.name + ": " + f.value).join("\n\n") + "\n";
function save(name, text) {
  const address = URL.createObjectURL(new Blob([text], {type: "text/plain"}));
  const link = make("a", "", "", {href: address, download: name});
  document.body.append(link);
  link.click();
  link.remove();
  setTimeout(() => URL.revokeObjectURL(address), 10000);
}

// Another folder to work in: those that were opened before, and a way through the
// folders of this computer. Nothing has to be typed.
function chooser(board, act) {
  const box = make("div", "rp-folders"), said = make("p", "rp-told", "", {role: "status"}), list = make("div");
  let can = {};
  box.hidden = true;
  box.append(said, list);
  const tell = text => { said.textContent = text; said.hidden = !text; };
  tell("");
  const read = (b, query) => {
    if (b) b.disabled = true;
    return board.get("/api/places/install?" + new URLSearchParams(query)).then(r => r.d, () => null).then(d => {
      if (b) b.disabled = false;
      if (d?.status === "done") return d;
      board.feedback("bad", d?.text || "Marshal is not answering.");
      return null;
    });
  };
  function line(folder, name, ...acts) {
    const row = make("div", "rp-check"), words = make("div");
    words.append(make("b", "", name), make("p", "", folder.path));
    row.append(words, ...acts);
    return row;
  }
  const open = folder => press("Work here", b => act(b, "folder", {id: folder.path}).then(d => {
    if (!d) return;
    list.replaceChildren();
    tell(d.then ? "" : "Marshal works in " + folder.name + " now.");
  }), "cv-act first", {"aria-label": "Work in " + folder.name});
  const browse = () => can.browse ? [press("Look through the folders of this computer", b => inside(b, ""), "cv-act quiet")] : [];
  function before(b) {
    return read(b, {what: "folders"}).then(d => {
      if (!d) return;
      tell(d.folders.length ? "" : "No other folder was opened before.");
      list.replaceChildren(...d.folders.map(f => line(f, f.name, open(f))), ...browse());
    });
  }
  function inside(b, folder) {
    return read(b, {what: "inside", folder}).then(d => {
      if (!d) return;
      const {folder: here, up, folders} = d.inside, acts = make("div", "ct-acts", null, {role: "group", "aria-label": "Folders in " + here.name});
      tell(folders.length ? "" : "There are no folders in it.");
      acts.append(...folders.map(f => press(f.name, x => inside(x, f.path), "cv-act quiet", {"aria-label": "Look into " + f.name})));
      list.replaceChildren(line(here, here.name, open(here)), acts,
        ...(up ? [press("One folder up", x => inside(x, up), "cv-act quiet")] : []), press("Back to the earlier folders", before, "cv-act quiet"));
    });
  }
  return {
    // The button, with what it opens under it.
    parts(label, now, cls) {
      can = now;
      const toggle = press(label, b => {
        box.hidden = !box.hidden;
        b.setAttribute("aria-expanded", String(!box.hidden));
        if (!box.hidden) return before(null);
      }, cls, {"aria-expanded": String(!box.hidden)});
      return [toggle, box];
    }
  };
}

// The name and the email that Git writes on the user's commits.
function identity(act) {
  const box = make("div", "rp-folders"), name = make("input", "rp-words", null, {type: "text", autocomplete: "name", "aria-label": "Your name", placeholder: "Your name"});
  const email = make("input", "rp-words", null, {type: "text", autocomplete: "email", "aria-label": "Your email", placeholder: "Your email"});
  const save = press("Save", b => act(b, "identity", {name: name.value.trim(), email: email.value.trim()}).then(d => { if (d) box.hidden = true; }), "cv-act first", {"aria-label": "Save name and email"});
  const look = () => { save.disabled = !name.value.trim() || !email.value.trim(); };
  name.oninput = email.oninput = look;
  look();
  box.hidden = true;
  box.append(name, email, save);
  return {parts(label) {
    return [press(label, b => { box.hidden = !box.hidden; b.setAttribute("aria-expanded", String(!box.hidden)); if (!box.hidden) name.focus(); }, "cv-act first", {"aria-expanded": String(!box.hidden)}), box];
  }};
}

// Each thing that is missing, with the one press that helps.
function missing(checks, can, board, folder, who, workers) {
  return checks.filter(c => !c.ready).map(c => {
    const row = make("div", "rp-check"), words = make("div");
    const install = installation(workers, c.name);
    const line = install && !c.sentence.startsWith(install.line) ? install.line : c.sentence;
    words.append(make("b", "", c.name), make("p", "", line, {role: "status"}));
    row.append(words);
    const b = c.button || {};
    if (install) {
      const button = press(install.name, x => board.press(x, "team", "install", {engine: install.engine}), "cv-act first");
      button.disabled = install.off;
      row.append(button);
    } else if (b.label && web(b.web)) row.append(outside(b.label, b.web, "cv-act first"));
    else if (b.label && b.step === "choose-folder" && can.folder) row.append(...folder.parts(b.label, can, "cv-act first"));
    else if (b.label && b.step === "git-identity" && can.identity) row.append(...who.parts(b.label));
    return row;
  });
}

function crash(state, act) {
  const q = state.question, box = make("div", "rp-card"), row = make("div", "ct-acts");
  const more = make("details", "rp-more");
  more.append(make("summary", "", "What would be sent"), fields(q.fields));
  for (const c of q.choices || []) row.append(press(c.label, b => act(b, "crash", {id: q.id, choice: c.id}), "cv-act"));
  box.append(make("p", "", q.sentence), more, row);
  return box;
}

// Whether this is a project that was in a folder that is gone.
function moved(from, act) {
  const box = make("div", "rp-card rp-moved"), row = make("div", "ct-acts");
  const answer = (label, choice, cls) => press(label, b => act(b, "moved", {id: from.folder, choice}), cls);
  row.append(answer("Yes, it is this project", "yes", "cv-act first"), answer("No, it is another project", "no", "cv-act"));
  box.append(make("p", "", "Is this the project that was at " + from.folder + "?"),
    make("p", "rp-hint", "With Yes, its conversations and memories come here and Marshal starts anew. What was kept here until now is saved as a copy first. With No, everything stays as it is."), row);
  return box;
}

const told = outcome => make("p", "rp-told", [outcome.sentence, !outcome.sent && outcome.file && !String(outcome.sentence).includes(outcome.file) ? "It was written to " + outcome.file + "." : ""].filter(Boolean).join(" "), {role: "status"});

// Over the conversation: only what has to be known first.
export function mountFirst(host, board) {
  const root = make("div", "cv rp-first");
  host.append(root);
  let drawn = "", hidden = "";
  const act = (b, action, more) => board.press(b, "install", action, more), folder = chooser(board, act), who = identity(act);
  return {
    update(state, offline, workers = []) {
      const key = JSON.stringify([state?.checks, state?.checking, state?.question, state?.outcome, state?.then, state?.moved, offline, hidden, workers]);
      if (key === drawn) return;
      drawn = key;
      root.replaceChildren();
      if (!state || offline) return;
      if (state.moved) root.append(moved(state.moved, act));
      // What can wait does not stand between the user and the first message.
      const rows = missing(state.checks.filter(c => !c.canWait), state.can, board, folder, who, workers);
      if (rows.length) {
        root.append(make("h2", "", "Before the first message"), ...rows);
        const again = press(state.checking ? "Looking…" : "Look again", b => act(b, "check"), "cv-act quiet");
        again.disabled = state.checking;
        root.append(again);
      }
      if (state.then) root.append(make("p", "rp-told", state.then, {role: "status"}));
      if (state.question) root.append(crash(state, act));
      else if (state.outcome && hidden !== state.outcome.sentence) {
        const row = make("div", "rp-check");
        row.append(told(state.outcome), press("Close", () => { hidden = state.outcome.sentence; drawn = ""; this.update(state, offline, workers); }, "cv-act quiet"));
        root.append(row);
      }
    }
  };
}

export function mountConsoleView(slot, board) {
  const root = make("div", "cv pl-root");
  slot.append(root);
  const head = heading(root, "Report a problem");
  const version = make("section", "rp-part"), computer = make("section", "rp-part"), report = make("section", "rp-part"), sent = make("section", "rp-part");
  root.append(version, computer, report, sent);
  let workers = [], state = null, offline = false, drawnTop = "", ready = null, outcome = null, project = "";
  const act = (b, action, more) => board.press(b, "install", action, more), folder = chooser(board, act), who = identity(act);

  // What is typed stays while the rest of the page is drawn anew.
  const words = make("textarea", "rp-words", null, {rows: "5", "aria-label": "What went wrong", placeholder: "What did you do, and what happened instead?"});
  const contact = make("input", "rp-words", null, {type: "text", autocomplete: "email", "aria-label": "How to reach you", placeholder: "How to reach you, if you want an answer"});
  const show = press("Show the report", b => act(b, "prepare", {words: words.value, ...(state?.can?.contact ? {contact: contact.value} : {})}).then(d => {
    if (!d?.report) return;
    ready = d.report;
    outcome = null;
    paintReport();
  }), "cv-act first");
  // It is about Marshal, so it is the same one in every project.
  const unsent = sectionDraft("", "report");
  [words.value, contact.value] = unsent.read() || ["", ""];
  const keep = () => unsent.keep(words.value || contact.value ? [words.value, contact.value] : null);
  words.oninput = contact.oninput = () => { keep(); if (ready) { ready = null; paintReport(); } };
  const below = make("div");
  let programs = null, opened = "", shown = null; // what is installed; the kept report that is open

  function paintReport() {
    below.replaceChildren();
    // The report is long: what came of a press is told where it was pressed.
    if (!ready) return outcome && below.append(told(outcome));
    below.append(make("p", "cv-says", "This is all that is sent:"), fields(ready.fields), press(ready.button || "Send", b => act(b, "send", {id: ready.id}).then(d => {
      if (!d?.outcome) return;
      outcome = d.outcome;
      if (outcome.sent) { words.value = ""; keep(); }
      ready = null;
      paintReport();
    }), "cv-act first"));
    const other = make("div", "ct-acts"), report = ready, can = state?.can || {};
    if (can.keep) other.append(press("Keep it on this computer", b => act(b, "keep", {id: report.id}).then(d => {
      if (!d?.outcome) return;
      outcome = d.outcome;
      paintReport();
    }), "cv-act quiet"));
    other.append(press("Save it as a file", b => can.file ? act(b, "file", {id: report.id}).then(d => { if (d?.content) save(d.name || "marshal-report.txt", d.content); }) : save("marshal-report.txt", written(report)), "cv-act quiet"));
    // What stands on a public page is only what the user writes there.
    if (web(report.issue)) other.append(!words.value.trim() ? press("Tell it in public", () => words.focus(), "cv-act quiet") : outside("Tell it in public", report.issue, "cv-act quiet"));
    below.append(other);
    if (words.value.trim()) return outcome && below.append(told(outcome));
    const first = make("div", "ct-acts");
    first.append(make("p", "rp-told", "Your own words are missing. It can be sent, kept, saved or told in public when you have written what went wrong.", {role: "status"}),
      press("Write it", () => words.focus(), "cv-act"));
    below.append(first);
  }

  function paintTop() {
    const s = state || {}, can = s.can || {};
    const key = JSON.stringify([s.version, s.update, s.looking, s.installing, s.line, s.checks, s.checking, can, offline, s.sent, s.sentTrouble, s.then, project, workers]);
    if (key === drawnTop) return;
    drawnTop = key;
    version.replaceChildren();
    computer.replaceChildren();
    if (s.version || can.look) {
      version.append(make("h2", "", "Version"));
      const line = make("div", "rp-check"), said = make("div"), update = s.update;
      said.append(make("b", "", s.version ? "Marshal " + s.version : "Marshal"));
      if (s.line) said.append(make("p", s.line.failed ? "rp-bad" : "", s.line.line, {role: "status"}));
      else if (update) said.append(make("p", update.failed ? "rp-bad" : "", update.sentence || (update.newer ? "Version " + update.version + " is there." : "This is the newest version.")));
      line.append(said);
      if (update?.newer && can.install && !s.line?.done) {
        const b = press(s.installing ? "Updating…" : "Update to " + update.version, x => act(x, "install"), "cv-act first");
        b.disabled = s.installing || offline;
        line.append(b);
        if (web(update.page)) line.append(outside("What is new", update.page, "cv-act quiet"));
      } else if (can.look && !s.installing) {
        const b = press(s.looking ? "Looking…" : "Look for a newer version", x => act(x, "look"), "cv-act");
        b.disabled = s.looking || offline;
        line.append(b);
      }
      version.append(line);
    }
    if (s.checked) {
      computer.append(make("h2", "", "This computer"));
      const bad = missing(s.checks, can, board, folder, who, workers);
      const b = press(s.checking ? "Looking…" : "Look again", x => act(x, "check"), "cv-act quiet");
      b.disabled = s.checking || offline;
      const line = make("div", "rp-check");
      line.append(make("p", "", bad.length ? "Is it there now?" : "Everything Marshal needs is there."), b);
      computer.append(...bad, line);
      if (can.inventory) computer.append(installed());
    }
    // Another project can be chosen at any time.
    if (can.folder && !(s.checked && s.checks.some(c => !c.ready && c.button?.step === "choose-folder"))) {
      const row = make("div", "rp-check"), words = make("div");
      words.append(make("b", "", "The folder Marshal works in"), make("p", "", project));
      row.append(words, ...folder.parts("Choose another folder", can, "cv-act"));
      if (!computer.firstChild) computer.append(make("h2", "", "This computer"));
      computer.append(row);
    }
    if (s.then) computer.append(make("p", "rp-told", s.then, {role: "status"}));
    report.replaceChildren();
    if (can.report) {
      const acts = make("div", "ct-acts");
      acts.append(show);
      report.append(make("h2", "", "Tell what went wrong"), words, contact, acts, below);
      head.say("You see the whole report before it goes.");
    } else {
      const none = make("div", "cv-none");
      none.append(make("b", "", "Nothing here yet."), make("p", "", "Reports cannot be sent from this page yet."));
      report.append(none);
    }
    show.disabled = offline;
    sent.replaceChildren();
    if (s.sent?.length || s.sentTrouble) {
      sent.append(make("h2", "", !s.sent?.length || s.sent.every(one => one.sent) ? "What you sent" : s.sent.every(one => !one.sent) ? "Reports kept on this computer" : "Your reports"));
      if (s.sentTrouble) sent.append(make("p", "rp-bad", s.sentTrouble));
      for (const one of s.sent || []) {
        const line = make("div", "rp-check"), said = make("div");
        said.append(make("b", "", one.about || "A report"), make("p", "", [moment(one.at), one.state].filter(Boolean).join(" · ")));
        line.append(said);
        if (one.file) line.append(press(opened === one.at ? "Close it" : "Open it", b => look(b, one), "cv-act quiet", {"aria-expanded": String(opened === one.at)}));
        if (opened === one.at && shown) line.append(fields(shown.fields), make("p", "rp-told", "It is in " + shown.file + "."));
        if (web(one.page)) line.append(outside("Follow it", one.page, "cv-act quiet"));
        sent.append(line);
      }
    }
  }

  // One report that was written on this computer, in words.
  function look(b, one) {
    if (opened === one.at) { opened = ""; shown = null; drawnTop = ""; return paintTop(); }
    b.disabled = true;
    return board.get("/api/places/install?what=kept&at=" + encodeURIComponent(one.at)).then(r => r.d, () => null).then(d => {
      b.disabled = false;
      if (d?.status !== "done") return board.feedback("bad", d?.text || "Marshal is not answering.");
      [opened, shown, drawnTop] = [one.at, d, ""];
      paintTop();
    });
  }
  // The system and the programs that Marshal uses, with their versions.
  function installed() {
    const box = make("div"), line = make("div", "rp-check"), list = make("div");
    const draw = () => list.replaceChildren(...programs.map(p => {
      const row = make("div", "rp-check"), said = make("div");
      said.append(make("b", "", p.name + (p.value ? " · " + p.value : "")), make("p", p.problem ? "rp-bad" : "", p.problem || p.from || ""));
      row.append(said);
      if (p.button?.label && web(p.button.web)) row.append(outside(p.button.label, p.button.web, "cv-act"));
      return row;
    }));
    line.append(make("p", "", "The programs that Marshal uses, with their versions."), press(programs ? "Look at the programs again" : "Show the programs and versions", b => {
      b.disabled = true;
      return board.get("/api/places/install?what=inventory").then(r => r.d, () => null).then(d => {
        b.disabled = false;
        if (d?.status !== "done") return board.feedback("bad", d?.text || "Marshal is not answering.");
        programs = d.lines;
        b.textContent = "Look at the programs again";
        draw();
      });
    }, "cv-act quiet"));
    box.append(line, list);
    if (programs) draw();
    return box;
  }

  // Git settings can change outside Marshal while this page is open.
  function refresh() {
    if (!offline && state?.checked && !state.checking) act(null, "check");
  }
  window.addEventListener("focus", refresh);
  return {
    update(frame, view) {
      const opening = !state || offline;
      state = frame.places?.install;
      workers = frame.workers || [];
      project = frame.folder || "";
      offline = !!view.offline;
      if (opening) refresh();
      paintTop();
    },
    // Another part of the page tells what went wrong. What is written stays.
    open(text) { if (text && !words.value.trim()) { words.value = text; words.oninput(); } words.focus(); },
    dispose() { window.removeEventListener("focus", refresh); root.remove(); }
  };
}
