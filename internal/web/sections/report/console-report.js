// This computer and reports: which Marshal this is and whether there is a newer
// one, what is missing on the computer, and a report of a problem. Nothing is
// sent before the button that says so is pressed.
import {make, press, heading} from "./console-places.js";

const issues = "https://github.com/Zen1th53/marshal/issues/new";
const web = address => /^https?:\/\//.test(address || "");

function outside(label, address, cls) {
  return make("a", cls, label, {href: address, target: "_blank", rel: "noreferrer noopener"});
}

function fields(list) {
  const box = make("dl", "rp-fields");
  for (const f of list || []) if (f.value) box.append(make("dt", "", f.name), make("dd", "", f.value));
  return box;
}

// The report as plain text, to keep or to give to somebody.
const written = report => (report.fields || []).filter(f => f.value).map(f => f.name + ": " + f.value).join("\n\n") + "\n";
function keep(report) {
  const address = URL.createObjectURL(new Blob([written(report)], {type: "text/plain"}));
  const link = make("a", "", "", {href: address, download: "marshal-report.txt"});
  document.body.append(link);
  link.click();
  link.remove();
  setTimeout(() => URL.revokeObjectURL(address), 10000);
}
// GitHub shows the filled form; it is published only by a press there.
function issue(report, words) {
  const title = words.trim().split("\n")[0].slice(0, 100) || "A problem in Marshal";
  let text = written(report), address;
  do {
    address = issues + "?" + new URLSearchParams({title, body: text});
    text = text.slice(0, Math.floor(text.length * .8));
  } while (address.length > 6000 && text);
  return address;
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
      const rows = missing(state.checks, state.can, act);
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
  const show = press("Show the report", b => act(b, "prepare", {words: words.value}).then(d => {
    if (!d?.report) return;
    ready = d.report;
    outcome = null;
    paintReport();
  }), "cv-act first");
  words.oninput = () => { if (ready) { ready = null; paintReport(); } };
  const below = make("div");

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
    const other = make("div", "ct-acts"), report = ready;
    other.append(press("Save it as a file", () => keep(report), "cv-act quiet"), outside("Open an issue with it", issue(report, words.value), "cv-act quiet"));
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
      computer.append(...(bad.length ? bad : [make("p", "cv-says", "Everything Marshal needs is there.")]));
      const b = press(s.checking ? "Looking…" : "Look again", x => act(x, "check"), "cv-act quiet");
      b.disabled = s.checking || offline;
      computer.append(b);
    }
    report.replaceChildren();
    if (can.report) {
      const acts = make("div", "ct-acts");
      acts.append(show);
      report.append(make("h2", "", "Tell what went wrong"), words, acts, below);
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
        if (web(one.page)) line.append(outside("Follow it", one.page, "cv-act quiet"));
        sent.append(line);
      }
    }
  }

  return {
    update(frame, view) { state = frame.places?.install; offline = !!view.offline; paintTop(); },
    // Another part of the page tells what went wrong. What is written stays.
    open(text) { if (text && !words.value.trim()) { words.value = text; words.oninput(); } words.focus(); },
    dispose() { root.remove(); }
  };
}
