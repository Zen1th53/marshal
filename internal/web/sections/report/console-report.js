// This computer and reports: which Marshal this is and whether there is a newer
// one, what is missing on the computer, and a report of a problem. Nothing is
// sent before the button that says so is pressed.
import {make, press, heading} from "./console-places.js";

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

// Each thing that is missing, with the one press that helps.
function missing(checks, can, act) {
  return checks.filter(c => !c.ready).map(c => {
    const row = make("div", "rp-check"), words = make("div");
    words.append(make("b", "", c.name), make("p", "", c.sentence));
    row.append(words);
    const b = c.button || {};
    if (b.label && web(b.web)) row.append(outside(b.label, b.web, "cv-act first"));
    else if (b.label && b.step && can.step) row.append(press(b.label, x => act(x, "step", {id: b.step}), "cv-act first"));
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

const told = outcome => make("p", "rp-told", [outcome.sentence, !outcome.sent && outcome.file && !String(outcome.sentence).includes(outcome.file) ? "It was written to " + outcome.file + "." : ""].filter(Boolean).join(" "), {role: "status"});

// Over the conversation: only what has to be known first.
export function mountFirst(host, board) {
  const root = make("div", "cv rp-first");
  host.append(root);
  let drawn = "", hidden = "";
  return {
    update(state, offline) {
      const key = JSON.stringify([state?.checks, state?.checking, state?.question, state?.outcome, offline, hidden]);
      if (key === drawn) return;
      drawn = key;
      root.replaceChildren();
      if (!state || offline) return;
      const act = (b, action, more) => board.press(b, "install", action, more);
      // What can wait does not stand between the user and the first message.
      const rows = missing(state.checks.filter(c => !c.canWait), state.can, act);
      if (rows.length) {
        root.append(make("h2", "", "Before the first message"), ...rows);
        const again = press(state.checking ? "Looking…" : "Look again", b => act(b, "check"), "cv-act quiet");
        again.disabled = state.checking;
        root.append(again);
      }
      if (state.question) root.append(crash(state, act));
      else if (state.outcome && hidden !== state.outcome.sentence) {
        const row = make("div", "rp-check");
        row.append(told(state.outcome), press("Close", () => { hidden = state.outcome.sentence; drawn = ""; this.update(state, offline); }, "cv-act quiet"));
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
  let state = null, offline = false, drawnTop = "", ready = null, outcome = null;
  const act = (b, action, more) => board.press(b, "install", action, more);

  // What is typed stays while the rest of the page is drawn anew.
  const words = make("textarea", "rp-words", null, {rows: "5", "aria-label": "What went wrong", placeholder: "What did you do, and what happened instead?"});
  const contact = make("input", "rp-words", null, {type: "text", autocomplete: "email", "aria-label": "How to reach you", placeholder: "How to reach you, if you want an answer"});
  const show = press("Show the report", b => act(b, "prepare", {words: words.value, ...(state?.can?.contact ? {contact: contact.value} : {})}).then(d => {
    if (!d?.report) return;
    ready = d.report;
    outcome = null;
    paintReport();
  }), "cv-act first");
  words.oninput = contact.oninput = () => { if (ready) { ready = null; paintReport(); } };
  const below = make("div");
  let programs = null, opened = "", shown = null; // what is installed; the kept report that is open

  function paintReport() {
    below.replaceChildren();
    if (outcome) below.append(told(outcome));
    if (!ready) return;
    below.append(make("p", "cv-says", "This is all that is sent:"), fields(ready.fields), press(ready.button || "Send", b => act(b, "send", {id: ready.id}).then(d => {
      if (!d?.outcome) return;
      outcome = d.outcome;
      if (outcome.sent) words.value = "";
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
    if (web(report.issue)) other.append(outside("Tell it in public", report.issue, "cv-act quiet"));
    below.append(other);
  }

  function paintTop() {
    const s = state || {}, can = s.can || {};
    const key = JSON.stringify([s.version, s.update, s.looking, s.installing, s.line, s.checks, s.checking, can, offline, s.sent, s.sentTrouble]);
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
      const bad = missing(s.checks, can, act);
      if (can.inventory) computer.append(installed());
      computer.append(...(bad.length ? bad : [make("p", "cv-says", "Everything Marshal needs is there.")]));
      const b = press(s.checking ? "Looking…" : "Look again", x => act(x, "check"), "cv-act quiet");
      b.disabled = s.checking || offline;
      computer.append(b);
    }
    report.replaceChildren();
    if (can.report) {
      const acts = make("div", "ct-acts");
      acts.append(show);
      report.append(make("h2", "", "Tell what went wrong"), words, ...(can.contact ? [contact] : []), acts, below);
      head.say("You see the whole report before it goes.");
    } else {
      const none = make("div", "cv-none");
      none.append(make("b", "", "Nothing here yet."), make("p", "", "Reports cannot be sent from this page yet."));
      report.append(none);
    }
    show.disabled = offline;
    sent.replaceChildren();
    if (s.sent?.length || s.sentTrouble) {
      sent.append(make("h2", "", "What you sent"));
      if (s.sentTrouble) sent.append(make("p", "rp-bad", s.sentTrouble));
      for (const one of s.sent || []) {
        const line = make("div", "rp-check"), said = make("div");
        said.append(make("b", "", one.about || "A report"), make("p", "", [Date.parse(one.at) > 0 && new Date(one.at).toLocaleDateString(), one.state].filter(Boolean).join(" · ")));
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
    const box = make("div", "rp-installed"), list = make("div");
    const draw = () => list.replaceChildren(...programs.map(p => {
      const row = make("div", "rp-check"), said = make("div");
      said.append(make("b", "", p.name + (p.value ? " · " + p.value : "")), make("p", p.problem ? "rp-bad" : "", p.problem || p.from || ""));
      row.append(said);
      if (p.button?.label && web(p.button.web)) row.append(outside(p.button.label, p.button.web, "cv-act"));
      return row;
    }));
    box.append(press(programs ? "Look at the programs again" : "Show the programs and versions", b => {
      b.disabled = true;
      return board.get("/api/places/install?what=inventory").then(r => r.d, () => null).then(d => {
        b.disabled = false;
        if (d?.status !== "done") return board.feedback("bad", d?.text || "Marshal is not answering.");
        programs = d.lines;
        b.textContent = "Look at the programs again";
        draw();
      });
    }, "cv-act quiet"), list);
    if (programs) draw();
    return box;
  }

  return {
    update(frame, view) { state = frame.places?.install; offline = !!view.offline; paintTop(); },
    // Another part of the page tells what went wrong. What is written stays.
    open(text) { if (text && !words.value.trim()) { words.value = text; words.oninput(); } words.focus(); },
    dispose() { root.remove(); }
  };
}
