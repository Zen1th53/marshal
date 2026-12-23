// Report a problem: write it, see exactly what would leave this computer, send
// it once. Or build Marshal's own report and share it by hand.
//
//   POST /api/report/preview   the text that Submit would send, and its token
//   POST /api/report/send      the token, once
//   GET  /api/report/results   what became of earlier reports
//   GET  /api/report           Marshal's report, made in memory
import {make, press, plural, ago, heading, rows} from "./console-places.js";

const failure = /^MR-[A-Z2-7]{8}$/, reference = /^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$/;
const fresh = () => ({summary: "", details: "", contact: "", attach: true, security: false, failureId: "", about: ""});
// What was typed stays while the person looks at another section.
let draft = fresh();

export function removedLine(r = {}) {
  const parts = [["secrets", "secret"], ["paths", "path"], ["names", "name"]].filter(([k]) => r[k] > 0).map(([k, one]) => plural(r[k], one));
  return parts.length ? "Taken out: " + parts.join(", ") + "." : "There was nothing private to take out.";
}

export function mountConsoleView(slot, board) {
  const root = make("div", "cv pl-root rp-root");
  slot.append(root);
  const head = heading(root, "Report a problem"), main = make("div", "rp-main"), own = make("section", "pl-group", null, {"aria-label": "Share it yourself"});
  const privacy = make("section", "pl-group", null, {"aria-label": "What Marshal may send by itself"}), past = make("section", "pl-group", null, {"aria-label": "Earlier reports"});
  root.append(main, own, past, privacy);
  head.say("Say what went wrong. You see every word before it leaves this computer.");
  let step = "write", shown = null, outcome = null, note = "", busy = false, asked = 0, gone = false, offered = "", report = null, reportNote = "", reading = false;

  const problem = (r, otherwise) => r.code === 401 ? "This link has expired. Open a new one from the terminal." : r.d?.text || otherwise;
  const top = (box, name, about) => { const h = make("header"); h.append(make("h2", "", name), make("p", "", about)); box.append(h); };
  const focus = node => node?.focus({preventScroll: true});

  // ---- 1. the form
  function field(name, node, hint) {
    const box = make("label", "rp-field");
    box.append(make("span", "", name), node);
    if (hint) box.append(make("small", "", hint));
    return box;
  }
  function tick(key, name, hint) {
    const button = press(null, () => { draft[key] = !draft[key]; button.setAttribute("aria-checked", String(draft[key])); }, "pl-plain cv-switch", {role: "switch", "aria-checked": String(draft[key])});
    const words = make("span");
    words.append(make("b", "", name), make("small", "", hint));
    button.append(make("i"), words);
    return button;
  }
  function paintWrite() {
    const form = make("form", "rp-form pl-new");
    form.noValidate = true;
    const summary = make("input", "", null, {maxlength: 200, autocomplete: "off", placeholder: "The map stayed empty after I accepted it"});
    const details = make("textarea", "", null, {rows: 7, placeholder: "What you did, what you expected, what came instead. You can paste a log."});
    const contact = make("input", "", null, {maxlength: 200, autocomplete: "off", placeholder: "Only if you want an answer"});
    for (const [node, key] of [[summary, "summary"], [details, "details"], [contact, "contact"]]) {
      node.value = draft[key];
      node.oninput = () => { draft[key] = node.value; next.disabled = busy || !draft.summary.trim(); };
    }
    const say = make("p", "rp-note", note, {role: "status"}), acts = make("div", "rp-acts");
    const next = press(busy ? "Taking private things out…" : "Show what will be sent", () => form.requestSubmit(), "pl-main");
    next.disabled = busy || !draft.summary.trim();
    form.onsubmit = event => { event.preventDefault(); if (!busy && draft.summary.trim()) preview(); };
    if (draft.about) {
      const about = make("p", "rp-about");
      about.append(make("span", "", "About " + draft.about + (draft.failureId ? ". Marshal's report describes this failure." : ".")), press("Not about this", () => {
        draft.details = draft.details.replace("About: " + draft.about + "\n", "");
        draft.about = draft.failureId = "";
        paintMain();
      }, "pl-word"));
      form.append(about);
    }
    acts.append(next, say);
    form.append(field("What went wrong", summary), field("Details", details), field("How to reach you", contact),
      tick("attach", "Add Marshal's own report", "Versions, settings and the last errors, with private things taken out"),
      tick("security", "This is a security problem", "No public page is offered for it"), acts);
    main.replaceChildren(form);
    return summary;
  }
  function preview() {
    const mine = ++asked;
    busy = true;
    note = "";
    paintWrite();
    const failed = text => { if (mine !== asked || gone) return; busy = false; note = text; focus(paintWrite()); };
    board.post("/api/report/preview", {summary: draft.summary, details: draft.details, contact: draft.contact, attach: draft.attach, security: draft.security, failureId: draft.failureId}).then(r => {
      if (mine !== asked || gone) return;
      if (!r.ok || !r.d.token) return failed(problem(r, "The report could not be prepared. Try it again in a moment."));
      busy = false;
      shown = r.d;
      step = "look";
      paintMain();
      focus(main.querySelector("h2"));
    }, () => failed("Marshal does not answer. Your words are kept here."));
  }

  // ---- 2. exactly what would be sent
  function paintLook() {
    const box = make("div", "rp-look pl-new"), acts = make("div", "rp-acts"), raw = make("details"), say = make("p", "rp-note", note, {role: "status"});
    const send = press(busy ? "Sending…" : shown.public ? "Send it" : "Keep it for your administrator", () => submit(), "pl-main");
    const change = press("Change it", () => { asked++; shown = null; busy = false; note = ""; step = "write"; paintMain(); focus(main.querySelector("input")); }, "pl-edge");
    send.disabled = change.disabled = busy;
    acts.append(send, change);
    if (shown.issue) acts.append(link(shown.issue, "Open it on GitHub instead"));
    acts.append(say);
    raw.append(make("summary", "", "The same as raw data"), make("pre", "", shown.body));
    box.append(make("h2", "", "This and nothing else is sent", {tabindex: "-1"}), make("p", "rp-removed", [removedLine(shown.removed), ...(shown.notes || [])].join(" ")), make("pre", "rp-letter", shown.text, {tabindex: "0", "aria-label": "The report"}), raw, acts);
    main.replaceChildren(box);
  }
  function link(href, text) {
    const a = make("a", "pl-button", text, {target: "_blank", rel: "noopener noreferrer"});
    if (/^https:\/\/github\.com\//.test(href)) a.href = href;
    return a;
  }
  function submit() {
    if (busy || !shown?.token) return;
    const mine = ++asked, token = shown.token;
    busy = true;
    paintLook();
    // A token is good for one press. Whatever comes back, it is spent.
    const failed = text => { if (mine !== asked || gone) return; busy = false; shown = null; step = "write"; note = text; paintMain(); };
    board.post("/api/report/send", {token}).then(r => {
      if (mine !== asked || gone) return;
      if (!r.ok || !r.d.line) return failed(problem(r, "Nothing was sent. Look at it once more and send it again."));
      busy = false;
      outcome = r.d;
      step = "done";
      if (outcome.state !== "refused") draft = fresh();
      paintMain();
      focus(main.querySelector("h2"));
      results();
    }, () => failed("Marshal does not answer, so it is not known whether the report was sent. Look under Earlier reports before you send it again."));
  }

  // ---- 3. what became of it
  const became = {sent: ["ok", "Sent. Thank you."], saved: ["warn", "Kept on this computer, not sent yet"], refused: ["bad", "It was not accepted"]};
  function paintDone() {
    const [tone, title] = became[outcome.state] || ["", "Done"], box = make("div", "rp-done pl-new");
    box.dataset.tone = tone;
    box.append(make("h2", "", title, {tabindex: "-1"}), make("p", "", outcome.line));
    if (outcome.state === "saved" && outcome.queued) box.append(make("p", "", "Marshal offers to send it again at its next start."));
    box.append(press(outcome.state === "refused" ? "Change it" : "Report another problem", () => { step = "write"; outcome = shown = null; note = ""; paintMain(); focus(main.querySelector("input")); }, "pl-edge"));
    main.replaceChildren(box);
  }
  function paintMain() {
    if (step === "look" && shown) paintLook();
    else if (step === "done" && outcome) paintDone();
    else paintWrite();
  }

  // ---- by hand
  function paintOwn() {
    if (!own.firstChild) { top(own, "Share it yourself", "Marshal's own report as a file. Making it sends nothing"); own.append(make("div", "rp-own")); }
    const host = own.lastChild, acts = make("div", "rp-acts");
    const build = press(reading ? "Making it…" : report ? "Make it again" : "Make the report", () => {
      const mine = ++reads;
      reading = true;
      reportNote = "";
      paintOwn();
      board.get("/api/report").then(r => {
        if (mine !== reads || gone) return;
        reading = false;
        report = r.ok && r.d.text ? r.d : null;
        reportNote = report ? "" : problem(r, "The report could not be made. Try it again in a moment.");
        paintOwn();
      }, () => { if (mine !== reads || gone) return; reading = false; reportNote = "Marshal does not answer."; paintOwn(); });
    }, "pl-edge");
    build.disabled = reading;
    host.replaceChildren();
    if (report) {
      const list = make("dl", "rp-facts pl-new");
      for (const f of report.summary || []) list.append(make("dt", "", f.name), make("dd", "", f.value));
      host.append(list);
      if (report.check?.length) {
        const look = make("div", "rp-check");
        look.append(make("p", "", "Look at these yourself before you share it:"), make("ul"));
        for (const c of report.check) look.lastChild.append(make("li", "", c));
        host.append(look);
      }
      const all = make("details");
      all.append(make("summary", "", "Read the whole report"));
      all.ontoggle = () => { if (all.open && all.children.length < 2) all.append(make("pre", "rp-letter", report.text, {tabindex: "0", "aria-label": "Marshal's report"})); };
      host.append(all);
      acts.append(press("Download it", save, "pl-main"));
      if (report.issue) acts.append(link(report.issue, "Open it on GitHub"));
    }
    acts.append(build, make("p", "rp-note", reportNote || (report && !report.public ? "Give the file to your administrator." : ""), {role: "status"}));
    host.append(acts);
  }
  let reads = 0;
  function save() {
    const url = URL.createObjectURL(new Blob([report.text], {type: "text/markdown;charset=utf-8"})), a = make("a", "", null, {download: report.fileName});
    a.href = url;
    a.hidden = true;
    root.append(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
    reportNote = "Saved as " + report.fileName + ". Nothing was sent.";
    paintOwn();
  }

  // ---- earlier reports
  function results() {
    past.hidden = !past.lastChild;
    return board.get("/api/report/results").then(r => {
      if (gone) return;
      const list = (r.ok && r.d.results || []).slice(0, 10);
      past.hidden = r.ok && !list.length;
      if (!past.firstChild) { top(past, "Earlier reports", ""); past.append(make("div")); }
      if (!r.ok) return past.lastChild.replaceChildren(make("p", "rp-note", "They could not be read just now."));
      rows(past.lastChild, list, x => x.id + x.at, () => { const li = make("div", "rp-past"); li.append(make("i"), make("span"), make("time")); return li; }, (li, x) => {
        li.dataset.tone = (became[x.state] || [""])[0];
        li.children[1].textContent = x.line;
        li.children[2].textContent = ago(x.at, board.now());
      });
    }, () => { /* the list comes with the next look */ });
  }

  // ---- what Marshal may send without a press
  const asks = {
    "team/crash-reports.choose": {name: "When Marshal crashes", hint: "A crash report holds Marshal's own error, nothing of your project", say: {always: "Always send it", never: "Never", ask: "Ask me"}},
    "team/telemetry.choose": {name: "Counts of what is used", hint: "How often a function is used, never what is in your project", say: {keep: "Send counts", off: "Send nothing"}}
  };
  // What is chosen now, or "" while nobody has answered.
  function chosen(op) {
    const f = board.frame() || {}, ready = f.ready || {};
    if (op === "team/crash-reports.choose") return (f.settings?.rows || []).find(r => r.key === "crash-reports")?.value || "";
    return ready.telemetryAsk || !ready.checks?.length && !ready.defaults?.length ? "" : ready.telemetryOn ? "keep" : "off";
  }
  // Crash reports that did not arrive. Marshal names them until they were seen
  // here; they stay readable as long as this view is open.
  const lost = new Set(), missed = make("p", "rp-missed", null, {role: "status"});
  let watch = null;
  function paintLost() {
    const ids = ((board.frame()?.settings?.rows || []).find(r => r.key === "crash-reports")?.notDelivered || "").split(" ").filter(id => id && !lost.has(id));
    if (!ids.length) return;
    for (const id of ids) lost.add(id);
    missed.textContent = plural(lost.size, "crash report") + " did not reach us: " + [...lost].join(", ") + ". Nothing is needed from you; to tell us more, name it in a report above.";
    past.before(missed);
    watch?.disconnect();
    watch = new IntersectionObserver(seen => {
      if (!seen.some(x => x.isIntersecting)) return;
      watch.disconnect();
      board.post("/api/act", {action: "ack-crash-drops", value: [...lost].join(" ")}).catch(() => { /* named again next time */ });
    });
    watch.observe(missed);
  }
  function paintPrivacy() {
    drawPrivacy();
    for (const b of privacy.querySelectorAll("button")) b.setAttribute("aria-pressed", String(chosen(b.dataset.op) === b.dataset.value));
  }
  function drawPrivacy() {
    const caps = board.capabilities().filter(c => asks[c.op]), key = caps.map(c => c.op + c.attemptId).join();
    privacy.hidden = !caps.length;
    if (key === offered || !caps.length) { offered = key; return; }
    offered = key;
    privacy.replaceChildren();
    top(privacy, "What Marshal may send by itself", "");
    for (const cap of caps) {
      const {name, hint, say} = asks[cap.op], li = make("div", "rp-ask"), words = make("div"), acts = make("div", "rp-acts");
      words.append(make("b", "", name), make("small", "", hint));
      for (const value of cap.values || []) if (say[value]) acts.append(press(say[value], b => {
        if (chosen(cap.op) === value) return;
        const now = board.capabilities().find(c => c.op === cap.op);
        if (now) board.act(board.workRequest(now, board.teamPayload(now, value)), b);
      }, "", {"aria-label": name + ": " + say[value], "data-op": cap.op, "data-value": value}));
      li.append(words, acts);
      privacy.append(li);
    }
  }

  function about(ref) {
    if (!reference.test(ref)) return;
    if (draft.about && draft.about !== ref) draft.details = draft.details.replace("About: " + draft.about + "\n", "");
    draft.about = ref;
    draft.failureId = failure.test(ref) ? ref : "";
    if (!draft.failureId && !draft.details.includes("About: " + ref)) draft.details = "About: " + ref + "\n" + draft.details;
    asked++;
    step = "write";
    shown = outcome = null;
    busy = false;
    note = "";
    paintMain();
    focus(main.querySelector("input"));
  }

  paintMain();
  paintOwn();
  past.hidden = privacy.hidden = true;
  results();
  return {
    update() { paintPrivacy(); paintLost(); },
    open: about,
    dispose() { gone = true; asked++; watch?.disconnect(); root.remove(); }
  };
}
