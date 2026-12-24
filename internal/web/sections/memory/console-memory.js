// Memory: what Marshal remembers about this project. What waits for the
// owner's word stands first and is answered on its card; the rest stands in
// groups that say who gets it. Record text is untrusted: textContent only.
//
//   GET /api/memory?view=&category=&q=&after=&limit=   GET /api/memory/record?id=
//   memory/confirm, memory/edit, memory/reject, memory/tombstone
import {make, press, drawing, plural, capital, ago, moment, mark, heading, choices, rows, scene, waiting, drawer, copyLink} from "./console-places.js";
import {engineName} from "./console-engines.js";

const bodyMax = 16384, titleMax = 256, reasonMax = 2000;
const kinds = {
  decision: ["Decisions", "Decision"], requirement: ["Requirements", "Requirement"], preference: ["Preferences", "Preference"],
  architecture: ["About the architecture", "Architecture"], done: ["What is done", "Done"], note: ["Notes", "Note"]
};
const told = ["decision", "requirement", "preference"];
const bytes = text => new TextEncoder().encode(text).length;

export function memoryState(e) {
  if (e.lifecycle === "candidate") return {id: "proposed", text: "Proposed"};
  if (e.lifecycle === "durable" || e.lifecycle === "verified") {
    if (e.authority === "operator" || e.authority === "policy") return {id: "confirmed", text: "Confirmed by you"};
    // What is left of an earlier session is the Marshal's own; there is nothing to confirm in it.
    return (e.actions || []).includes("confirm") ? {id: "waits", text: "Waits for your word"} : {id: "own", text: "Kept by the Marshal"};
  }
  return {id: "past", text: {tombstoned: "Forgotten", rejected: "You said no", superseded: "Replaced"}[e.lifecycle] || capital(e.lifecycle || "unknown")};
}

const art = () => drawing("0 0 460 190", [
  "M60 58c0-10 24-18 54-18s54 8 54 18-24 18-54 18-54-8-54-18z", "M60 58v40c0 10 24 18 54 18s54-8 54-18V58", "M60 98v40c0 10 24 18 54 18s54-8 54-18V98",
  "M190 98h36M216 90l10 8-10 8", "M250 44h150a10 10 0 0110 10v24a10 10 0 01-10 10H250a10 10 0 01-10-10V54a10 10 0 0110-10zM258 60h74M258 72h112",
  "M250 108h150a10 10 0 0110 10v24a10 10 0 01-10 10H250a10 10 0 01-10-10v-24a10 10 0 0110-10zM258 124h96M258 136h60"], "pl-art");

export function mountConsoleView(slot, board) {
  const root = make("div", "cv pl-root me-root");
  slot.append(root);
  const head = heading(root, "Memory");
  const search = make("input", "cv-find", null, {type: "search", "aria-label": "Search memory", placeholder: "Search memory", autocomplete: "off", spellcheck: "false"});
  const searchBox = make("div", "pl-search");
  searchBox.append(search);
  const bands = make("div"), body = make("div", "me-body");
  root.append(bands, body);
  const side = drawer(root, "One memory", () => { open = ""; record = null; mode = ""; paintCards(); });

  let view = "active", category = "", query = "", entries = [], next = "", counts = null, phase = "loading";
  let asked = 0, recordAsked = 0, timer = null, gone = false;
  let open = "", record = null, recordFailed = "", mode = "", kind = "", settled = new Map(), order = [], said = {title: "", body: "", reason: ""}, offers = "";

  const cap = op => board.capabilities().find(c => c.op === "memory/" + op && c.target.kind === "memory" && c.target.id === "project");
  const may = (e, op) => (e.actions || []).includes(op) && cap(op);
  const provider = e => e.provider || (/^(claude|codex|agy|opencode)\b/.exec(e.sourceReference || e.sourceKind || "") || [])[1] || "";

  function address(after) {
    const p = new URLSearchParams({view, limit: "50"});
    if (category) p.set("category", category);
    if (query) p.set("q", query);
    if (after) p.set("after", after);
    return "/api/memory?" + p;
  }
  function load(more) {
    const mine = ++asked;
    if (!more && !counts) { phase = "loading"; paint(); }
    return board.get(address(more ? next : "")).then(r => {
      if (mine !== asked || gone) return;
      if (!r.ok) {
        phase = r.code === 401 ? "expired" : r.code === 503 && !counts ? "unavailable" : "failed";
        paint();
        return;
      }
      phase = "";
      entries = more ? entries.concat(r.d.entries || []) : r.d.entries || [];
      next = r.d.next || "";
      counts = r.d.counts || {};
      paint();
    }, () => {
      if (mine !== asked || gone) return;
      phase = "failed";
      paint();
    });
  }

  // ---- what an answer sends. The record's revision and digest bind it.
  function send(op, e, extra, button) {
    const c = cap(op);
    if (!c) return;
    const request = board.settingRequest(c, "");
    request.payload = {key: e.id, memoryRevision: e.revision, memoryDigest: e.contentDigest};
    for (const [name, value] of Object.entries(extra || {})) if (value) request.payload[name] = value;
    root.dataset.busy = "true";
    return Promise.resolve(board.act(request, button)).then(() => load()).then(() => {
      delete root.dataset.busy;
      if (gone || !open) return;
      const still = entries.find(x => x.id === open);
      if (still && still.revision === record?.revision && still.contentDigest === record?.contentDigest) return;
      mode = "";
      if (still) show(open);
      else side.close(false);
    });
  }

  // An answered card keeps its place, with its answer, until the pointer has
  // left: the next card's button must not slide under a second click. It says
  // what was done only when the memory itself says so.
  function answer(op, e, extra, button, text) {
    const sent = send(op, e, extra, button);
    if (!sent) return;
    settled.set(e.id, {e, text: "…"});
    paintCards();
    sent.then(() => {
      if (gone) return;
      const now = entries.find(x => x.id === e.id);
      if (phase || now && ["waits", "proposed"].includes(memoryState(now).id)) settled.delete(e.id);
      else settled.set(e.id, {e, text});
      paintCards();
      setTimeout(() => { if (!body.querySelector('[data-key="waits"]:hover')) release(); }, 2600);
    });
  }
  function release() {
    if (gone || !settled.size || root.dataset.busy) return;
    settled.clear();
    paintCards();
  }

  // ---- the list
  const recheck = () => counts?.confirmed ? "After a change here the Marshal shows you the architecture once more, because the workers' brief is part of what you accepted." : "";
  function paint() {
    if (gone) return;
    const c = counts;
    const waits = c?.awaiting_confirmation || 0, proposed = c?.candidates || 0;
    const open = [waits && waits + (waits === 1 ? " waits" : " wait") + " for your word", proposed && proposed + " proposed"].filter(Boolean);
    head.say(!c ? "" : c.total === 0 ? "" : [plural(c.confirmed || 0, "thing") + " you confirmed", open.length ? open.join(", ") : "nothing waits for you"].join(" · "));
    const bare = c && c.healthy !== false && c.total === 0 && !entries.length;
    head.tools.hidden = !c || bare || !!phase;
    if (!head.tools.hidden) {
      if (!searchBox.isConnected) head.tools.append(searchBox);
      choices(head.tools, "Which memory", [
        {id: "active", name: "In use"}, {id: "awaiting", name: "Waits for you", count: c.awaiting_confirmation, tone: "warn"},
        {id: "candidate", name: "Proposed", count: c.candidates}, {id: "confirmed", name: "Confirmed", count: c.confirmed}, {id: "all", name: "With the forgotten"}
      ], view, id => { view = id; settled.clear(); load(); paint(); });
      choices(head.tools, "Kind", [{id: "", name: "Every kind"}, ...Object.keys(kinds).filter(k => c.by_category?.[k] || k === category).map(k => ({id: k, name: kinds[k][1], count: c.by_category?.[k]}))],
        category, id => { category = id; load(); paint(); });
    }
    const gauge = c?.mandatory;
    if (gauge && !bare && !phase) {
      let room = head.side.firstElementChild;
      if (!room) {
        room = make("div", "me-room");
        room.append(make("span"), make("i"));
        head.side.append(room);
      }
      room.title = gauge.records + " of " + gauge.recordCap + " records go into every worker's brief";
      room.firstChild.textContent = "Workers' brief " + gauge.percent + "% full";
      room.lastChild.style.setProperty("--full", Math.min(100, gauge.percent) / 100);
      room.dataset.tone = gauge.percent >= 90 ? "bad" : gauge.percent >= 75 ? "warn" : "";
    } else head.side.replaceChildren();
    const troubles = [...(c?.warnings || []), ...(c?.problems || [])];
    rows(bands, phase ? [] : troubles, x => x, text => { const b = make("div", "pl-band", null, {role: "status"}); b.append(make("p", "", text)); return b; });

    const again = () => press("Try again", () => load(), "pl-main");
    const say = {
      loading: () => waiting("card", 6),
      unavailable: () => scene(art(), "Memory is not open", "This page was opened without the project's memory. Nothing is lost: it is there again when Marshal runs in this project.", again()),
      failed: () => scene(art(), "Memory could not be read", "Nothing in it was changed. Try it again in a moment.", again()),
      expired: () => scene(art(), "This link has expired", "Open the Web window from Marshal again to see the memory.")
    }[phase] || (bare && (() => scene(art(), "Nothing to remember yet",
      "While you work, the Marshal and its workers propose what is worth keeping: a decision, a requirement, how you like things. You confirm it here with one click, and every worker knows it from then on.")));
    if (say) {
      const key = phase || "bare";
      if (body.dataset.state !== key) { body.dataset.state = key; body.replaceChildren(say()); }
      return;
    }
    if (body.dataset.state !== "list") { body.dataset.state = "list"; body.replaceChildren(); }
    paintCards();
  }

  function groups() {
    const waits = entries.filter(e => ["waits", "proposed"].includes(memoryState(e).id) && !settled.has(e.id)).concat([...settled.values()].map(x => x.e));
    const place = id => { const at = order.indexOf(id); return at < 0 ? 1e6 : at; };
    waits.sort((a, b) => place(a.id) - place(b.id));
    order = waits.map(e => e.id);
    const out = [];
    if (waits.length) out.push({id: "waits", name: "Waits for your word", about: recheck(), items: waits});
    for (const k of Object.keys(kinds)) {
      const items = entries.filter(e => (kinds[e.category] ? e.category : "note") === k && memoryState(e).id === "confirmed" && !settled.has(e.id));
      if (items.length) out.push({id: k, name: kinds[k][0], about: told.includes(k) ? "In every worker's brief" : "Kept for the Marshal; workers are not told", items});
    }
    const own = entries.filter(e => memoryState(e).id === "own");
    if (own.length) out.push({id: "own", name: "The Marshal's own notes", about: "From earlier work; workers are not told", items: own});
    const past = entries.filter(e => memoryState(e).id === "past" && !settled.has(e.id));
    if (past.length) out.push({id: "past", name: "Forgotten, refused or replaced", about: "Nobody uses these any more", items: past});
    return out;
  }
  function paintCards() {
    if (body.dataset.state !== "list") return;
    const all = groups();
    rows(body, [...all, ...(all.length ? next ? [{id: "+more"}] : [] : [{id: "+none"}])], g => g.id, g => {
      if (g.id === "+more") return press("Show more", b => { b.disabled = true; load(true).then(() => { b.disabled = false; }); }, "pl-edge me-more");
      if (g.id === "+none") {
        const box = make("div", "me-none");
        box.append(make("p", "", "Nothing here fits."), press("Show everything in use", () => { view = "active"; category = query = search.value = ""; load(); }, "pl-edge"));
        return box;
      }
      const box = make("section", "me-group pl-group", null, {"aria-label": g.name}), top = make("header");
      top.append(make("h2", "", g.name), make("p"));
      box.append(top, make("div", "me-cards"));
      if (g.id === "waits") box.onpointerleave = release;
      return box;
    }, (node, g) => {
      if (!g.items) return;
      node.querySelector("header p").textContent = g.about;
      rows(node.lastChild, g.items, e => e.id, card, paintCard);
    });
  }
  function card(e) {
    const box = make("article", "me-card"), top = press(null, () => show(box.dataset.key, top), "me-open");
    top.append(make("b"), make("span", "me-text"));
    const foot = make("footer"), who = provider(e);
    if (who) foot.append(mark({provider: who}));
    foot.append(make("span", "me-from"), make("span", "me-acts"));
    box.append(top, foot);
    return box;
  }
  function paintCard(node, e) {
    const state = memoryState(e), waits = state.id === "waits" || state.id === "proposed";
    node.dataset.state = state.id;
    node.dataset.open = String(e.id === open);
    const top = node.firstChild;
    top.setAttribute("aria-label", "Open " + e.title);
    top.children[0].textContent = e.title || e.id;
    top.children[1].textContent = e.snippet || "";
    const who = provider(e);
    node.querySelector(".me-from").textContent = [waits ? kinds[e.category]?.[1] || "Note" : state.id === "past" ? state.text : engineName(who), e.corrects ? "corrects an earlier rule" : "", ago(e.updatedAt, board.now())].filter(Boolean).join(" · ");
    const acts = node.querySelector(".me-acts"), done = settled.get(e.id), key = done ? "=" + done.text : waits ? [e.revision, !!may(e, "confirm"), !!may(e, "reject"), !!may(e, "tombstone")].join() : "";
    if (acts.dataset.key === key) return;
    acts.dataset.key = key;
    acts.replaceChildren();
    if (done) { acts.append(make("span", "me-said", done.text)); return; }
    if (!waits) return;
    if (may(e, "reject")) acts.append(press("No", b => answer("reject", e, {}, b, "Not kept"), "pl-edge", {"aria-label": "Do not keep " + e.title}));
    else if (may(e, "tombstone")) acts.append(press("No", b => answer("tombstone", e, {reason: "The owner does not want this kept."}, b, "Not kept"), "pl-edge", {"aria-label": "Do not keep " + e.title}));
    if (may(e, "confirm")) acts.append(press("Keep it", b => answer("confirm", e, {}, b, "Kept ✓"), "pl-main", {"aria-label": "Keep " + e.title}));
  }

  // ---- one memory
  function show(id, trigger) {
    const mine = ++recordAsked;
    if (open !== id) { record = null; mode = ""; }
    open = id;
    recordFailed = "";
    side.open(trigger);
    paintCards();
    paintRecord();
    return board.get("/api/memory/record?id=" + encodeURIComponent(id)).then(r => {
      if (mine !== recordAsked || gone) return;
      record = r.ok ? r.d : null;
      kind = record?.category || "";
      recordFailed = r.ok ? "" : r.code === 404 ? "This memory is gone, or you may not see it." : "This memory could not be read.";
      paintRecord();
    }, () => {
      if (mine !== recordAsked || gone) return;
      recordFailed = "This memory could not be read.";
      paintRecord();
    });
  }
  function paintRecord() {
    const host = side.inside, rec = record, known = entries.find(e => e.id === open);
    host.replaceChildren();
    if (!rec) {
      if (known) host.append(make("h2", "", known.title));
      if (recordFailed) host.append(make("p", "me-lost", recordFailed), press("Try again", () => show(open), "pl-edge"));
      else host.append(waiting("line", 3));
      return;
    }
    const state = memoryState(rec);
    host.append(make("p", "me-state me-is-" + state.id, state.text));
    if (mode === "edit") return paintEdit(host, rec);
    host.append(make("h2", "", rec.title || rec.id), make("p", "me-words", rec.body || ""));
    if (rec.corrects) host.append(make("p", "me-hint", "Confirming it replaces an earlier rule: " + rec.corrects + "."));

    const confirm = may(rec, "confirm"), edit = may(rec, "edit"), forget = may(rec, "tombstone"), refuse = may(rec, "reject");
    if (confirm || edit) {
      host.append(make("h3", "", "What it is"));
      const box = make("div");
      choices(box, "What it is", Object.keys(kinds).map(k => ({id: k, name: kinds[k][1]})), kind, id => {
        if (id === kind) return;
        kind = id;
        // On a proposal the choice goes with Keep it; a kept one changes at once.
        if (confirm) paintRecord();
        else send("edit", rec, {title: rec.title, body: rec.body, category: id}, side.inside.querySelector('[data-id="' + id + '"]'));
      });
      host.append(box, make("p", "me-hint", told.includes(kind) ? "Every worker gets it in the brief." : "Kept for the Marshal. Workers are told only decisions, requirements and preferences."));
    }
    const acts = make("div", "me-do");
    if (confirm) acts.append(press(kind === rec.category ? "Keep it" : "Keep it as " + kinds[kind][1].toLowerCase(), b => send("confirm", rec, {category: kind === rec.category ? "" : kind}, b), "pl-main"));
    if (edit) acts.append(press("Edit", () => { mode = "edit"; said = {title: rec.title || "", body: rec.body || "", reason: ""}; paintRecord(); host.querySelector("textarea").focus(); }, "pl-edge"));
    if (forget || refuse) acts.append(press(refuse ? "Do not keep it" : "Forget it", () => { mode = mode === "forget" ? "" : "forget"; paintRecord(); }, "pl-edge", {"aria-expanded": String(mode === "forget")}));
    const offered = acts.children.length > 0;
    acts.append(copyLink("memory", rec.id, rec.title || rec.id));
    host.append(acts);
    if (!offered && (rec.actions || []).length) host.append(make("p", "me-hint", "This page may only read. Open Marshal's own link to change the memory."));
    if (mode === "forget") {
      const box = make("div", "me-why");
      box.append(make("p", "", "Why? One press does it."));
      const go = (why, b) => send(refuse ? "reject" : "tombstone", rec, {reason: why}, b);
      for (const why of ["It is no longer true", "It was never right", "It is kept twice", "Too small to keep"]) box.append(press(why, b => go(why, b), "pl-edge"));
      const own = make("input", "", null, {"aria-label": "Another reason", placeholder: "Another reason, then Enter", maxlength: reasonMax});
      own.onkeydown = event => { if (event.key === "Enter" && own.value.trim()) { event.preventDefault(); go(own.value.trim(), own); } };
      box.append(own);
      host.append(box);
    }
    if (offered && recheck()) host.append(make("p", "me-hint", recheck()));

    host.append(make("h3", "", "Where it comes from"));
    const way = make("ol", "me-way");
    const steps = [], step = (at, text, who) => { if (at) steps.push({at, text, who}); };
    const line = ({at, text, who}) => { const li = make("li"); if (who) li.append(mark({provider: who})); else li.append(make("i")); const words = make("div"); words.append(make("b", "", text), make("span", "", moment(at) + " · " + ago(at, board.now()))); li.append(words); way.append(li); };
    const who = provider(rec);
    step(rec.observedAt || rec.createdAt, (who ? engineName(who) + " noticed it" : rec.sourceKind === "owner" ? "You said it" : "Marshal noticed it") + (rec.sourceReference ? ": " + rec.sourceReference : ""), who);
    step(rec.lastVerifiedAt, "Checked against the project");
    if (rec.confirmedBy) step(rec.updatedAt, rec.confirmedBy === "owner" ? "You confirmed it" : "Confirmed by " + rec.confirmedBy);
    if (rec.tombstoneReason) step(rec.updatedAt, "Forgotten: " + rec.tombstoneReason);
    steps.sort((a, b) => Date.parse(a.at) - Date.parse(b.at)).forEach(line);
    host.append(way);
    const facts = make("dl", "me-facts");
    const fact = (name, value) => { if (value) facts.append(make("dt", "", name), make("dd", "", value)); };
    fact("Record", rec.id + " · revision " + rec.revision);
    fact("Run", rec.runId);
    fact("Session", rec.sessionId);
    fact("Commit", [rec.headCommit, rec.branchName].filter(Boolean).join(" · "));
    fact("Evidence", rec.evidenceCount ? plural(rec.evidenceCount, "reference") : "");
    fact("Replaces", (rec.supersedes || []).join(", "));
    fact("Replaced by", (rec.supersededBy || []).join(", "));
    const more = make("details", "me-more-facts");
    more.append(make("summary", "", "Exact origin"), facts);
    host.append(more);
  }
  function paintEdit(host, rec) {
    const title = make("input", "", null, {"aria-label": "Title", maxlength: titleMax}), text = make("textarea", "", null, {"aria-label": "Text", rows: 9, maxlength: bodyMax});
    const why = make("input", "", null, {"aria-label": "Why you change it", placeholder: "Why (you may leave it empty)", maxlength: reasonMax}), left = make("p", "me-hint");
    title.value = said.title; text.value = said.body; why.value = said.reason;
    const save = press("Save", b => send("edit", rec, {title: title.value.trim(), body: text.value.trim(), reason: why.value.trim()}, b), "pl-main");
    const check = () => {
      said = {title: title.value, body: text.value, reason: why.value};
      const over = bytes(text.value) > bodyMax || bytes(title.value) > titleMax;
      left.textContent = over ? "This is too long to keep." : bytes(text.value) > bodyMax * .8 ? bodyMax - bytes(text.value) + " bytes left" : "";
      save.disabled = over || !title.value.trim() || !text.value.trim() || title.value.trim() === rec.title && text.value.trim() === rec.body;
    };
    title.oninput = text.oninput = why.oninput = check;
    const acts = make("div", "me-do");
    acts.append(save, press("Leave it as it was", () => { mode = ""; paintRecord(); }, "pl-edge"));
    const form = make("div", "me-edit");
    form.append(title, text, left, why, acts, make("p", "me-hint", "Your words become the memory; the earlier ones stay readable under With the forgotten." + (recheck() ? " " + recheck() : "")));
    host.append(form);
    check();
  }

  search.oninput = () => {
    clearTimeout(timer);
    timer = setTimeout(() => { query = search.value.trim(); load(); }, 220);
  };
  paint();
  load();
  return {
    update() {
      // The buttons follow what the frame offers; the text a person types stays.
      const now = JSON.stringify(["confirm", "edit", "reject", "tombstone"].map(op => !!cap(op)));
      if (now === offers) return;
      offers = now;
      paint();
      if (record && mode !== "edit") paintRecord();
    },
    // One memory by its number, or the ones that a card speaks of.
    open(id) {
      if (/^MEM-[A-Za-z0-9-]+$/.test(id)) return void show(id);
      const which = {proposed: "candidate", waits: "awaiting"}[id];
      if (!which) return;
      view = which;
      category = query = search.value = "";
      settled.clear();
      load();
      paint();
    },
    dispose() { gone = true; clearTimeout(timer); root.remove(); }
  };
}
