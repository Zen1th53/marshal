// Memory: what the conversations with this project remember. What waits for the
// user's word stands first and is answered on its card with one press; the rest
// stands in groups by its kind. Its text is untrusted: textContent only.
import {engineName} from "./console-engines.js";
import {sectionDraft, make, press, drawing, plural, ago, moment, heading, choices, rows, scene, waiting, drawer, copyLink} from "./console-places.js";

const kinds = {decision: ["Decisions", "Decision"], preference: ["Preferences", "Preference"], fact: ["Facts", "Fact"], warning: ["Warnings", "Warning"]};
const kindOf = e => kinds[e.kind] ? e.kind : "fact";
// True of every Forget, until the answer for this one comes; and of all that was forgotten.
const inFiles = "Marshal takes this memory out of any saved copies of this project too, and tells you which it cannot clean. The files that the engines keep on this computer can still hold these words, and are not Marshal's to clean.";
const leftOfThem = "Saved copies that Marshal has not cleaned can still hold their words. So can the files that the engines keep on this computer, which are not Marshal's to clean.";

const art = () => drawing("0 0 460 190", [
  "M60 58c0-10 24-18 54-18s54 8 54 18-24 18-54 18-54-8-54-18z", "M60 58v40c0 10 24 18 54 18s54-8 54-18V58", "M60 98v40c0 10 24 18 54 18s54-8 54-18V98",
  "M190 98h36M216 90l10 8-10 8", "M250 44h150a10 10 0 0110 10v24a10 10 0 01-10 10H250a10 10 0 01-10-10V54a10 10 0 0110-10zM258 60h74M258 72h112",
  "M250 108h150a10 10 0 0110 10v24a10 10 0 01-10 10H250a10 10 0 01-10-10v-24a10 10 0 0110-10zM258 124h96M258 136h60"], "pl-art");

export function mountConsoleView(slot, board) {
  const root = make("section", "cv pl-root");
  slot.append(root);
  const head = heading(root, "Memory");
  const searchBox = make("div", "pl-search"), search = make("input", "cv-find", null, {type: "search", "aria-label": "Search the memory", placeholder: "Search", autocomplete: "off", spellcheck: "false"});
  searchBox.append(search);
  const add = press("Add a memory", () => { record = null; open = ""; mode = "new"; draft = {title: "", body: "", kind: "fact"}; side.open(add); paintRecord(); side.inside.querySelector("input")?.focus(); }, "pl-edge");
  head.side.append(add);
  const bands = make("div"), body = make("div", "me-body"), beside = make("div", "me-do me-beside");
  const notice = make("div", "", "", {role: "status"});
  root.append(notice, bands, body, beside);
  const side = drawer(root, "One memory", () => { open = ""; record = pending = null; mode = ""; paint(); });

  let state = null, offline = false, now = Date.now(), entries = [], phase = "loading", trouble = "", wanted = "", asked = 0, timer = null, gone = false;
  let folder, open = "", record = null, pending = null, mode = "", kind = "", draft = null, wish = "", drawn = "";
  let engines = [], steps = null, file = null; // the engines of the window; the history of the open memory; a file that is looked at
  // An answered card keeps its place with its answer until the next look, so
  // that the next card's button does not slide under a second click.
  const settled = new Map();
  const can = name => !offline && !!state?.can?.[name];
  const send = (b, action, fields) => board.press(b, "memory", action, fields);

  function load(force) {
    if (!state?.ready) return;
    const query = search.value.trim(), key = query + "\n" + state.version;
    if (!force && key === wanted) return;
    wanted = key;
    const mine = ++asked;
    const done = (list, why) => {
      if (gone || mine !== asked) return;
      phase = list ? "" : "failed";
      trouble = why || "";
      if (list) entries = list;
      if (mode === "answered" && list) {
        record = keptCopy(pending);
        if (record) { pending = null; mode = ""; past(record.id); }
        else if (!query && !state.waiting?.some(w => w.id === pending.e.id)) side.close(false);
      } else if (record && mode !== "edit" && mode !== "forget") {
        const still = entries.find(e => e.id === record.id) || (state.waiting || []).find(e => e.id === record.id);
        if (still) record = still;
        else if (list && !query) side.close(false);
      }
      paint();
      if (record && mode !== "edit" && mode !== "forget") paintRecord();
    };
    return board.get("/api/places/memory?find=" + encodeURIComponent(query)).then(r => r.ok && r.d.entries ? done(r.d.entries, r.d.trouble) : done(null, r.d?.text || r.d?.trouble), () => done(null, "Marshal is not answering."));
  }

  function answer(b, e, choice) {
    return send(b, "choose", {id: e.id, choice: choice.id, seen: e.changed, target: e.replaces?.id, targetSeen: e.replaces?.changed}).then(d => {
      if (!d || gone) return;
      // A replacement keeps the earlier memory's identity and history.
      const kept = choice.id === "keep" ? e.replaces?.id || e.id : "";
      settled.set(e.id, {e, kept, text: choice.label + " ✓"});
      if (open === e.id) side.close(false);
      paint();
      setTimeout(() => { settled.delete(e.id); if (!gone) paint(); }, 2600);
    });
  }

  function paint() {
    if (gone) return;
    add.hidden = !can("propose");
    paintBeside();
    const s = state, waits = s?.waiting || [], cards = [...waits, ...[...settled.values()].map(x => x.e).filter(e => !waits.some(w => w.id === e.id))];
    if (!s?.ready) return still("none", () => scene(art(), "No memory here yet", "The memory of this project is not connected to this window yet."));
    rows(bands, [s.trouble, trouble !== s.trouble && phase !== "failed" && trouble].filter(Boolean), x => x, text => { const b = make("div", "pl-band", null, {role: "status"}); b.append(make("p", "", text)); return b; });
    const query = search.value.trim();
    const bare = !phase && !entries.length && !cards.length && !query;
    head.tools.hidden = bare || !!phase;
    if (!head.tools.hidden) {
      if (!searchBox.isConnected) head.tools.append(searchBox);
      const has = Object.keys(kinds).filter(k => k === kind || entries.some(e => kindOf(e) === k));
      choices(head.tools, "Kind", [{id: "", name: "Every kind"}, ...has.map(k => ({id: k, name: kinds[k][1], count: entries.filter(e => kindOf(e) === k).length}))], kind, id => { kind = id; paint(); });
    }
    head.say(phase || bare ? "" : [query ? plural(entries.length, "memory fits", "memories fit") : plural(entries.length, "memory", "memories"), waits.length ? plural(waits.length, "waits", "wait") + " for your word" : "nothing waits for you"].join(" · "));
    if (phase === "loading" && !cards.length) return still("loading", () => waiting("card", 6));
    if (phase === "failed" && !cards.length) return still("failed", () => scene(art(), "The memory could not be read", trouble || "Nothing in it was changed.", press("Try again", () => load(true), "pl-main")));
    if (bare) return still("bare", () => scene(art(), "Nothing to remember yet", "When something is worth keeping, it is proposed here. You keep it with one press, and every new conversation knows it from then on."));
    if (body.dataset.state !== "list") { body.dataset.state = "list"; body.replaceChildren(); }
    const groups = [];
    if (cards.length) groups.push({id: "waits", name: "Waits for your word", about: "Nothing is remembered before you say so", items: cards, waits: true});
    for (const k of Object.keys(kinds)) {
      // One that was only just answered stands on its card until that goes.
      const items = entries.filter(e => !cards.some(w => w.id === e.id || settled.get(w.id)?.kept === e.id) && kindOf(e) === k && (!kind || kind === k));
      if (items.length) groups.push({id: k, name: kinds[k][0], about: "", items});
    }
    if (!groups.length) groups.push({id: "+none"});
    rows(body, groups, g => g.id, g => {
      if (g.id === "+none") {
        const box = make("div", "me-none");
        box.append(make("p", "", "Nothing here fits."), press("Show everything", () => { kind = search.value = ""; load(); paint(); }, "pl-edge"));
        return box;
      }
      const box = make("section", "me-group pl-group", null, {"aria-label": g.name}), top = make("header");
      top.append(make("h2", "", g.name), make("p"));
      box.append(top, make("div", "me-cards"));
      return box;
    }, (node, g) => {
      if (!g.items) return;
      node.querySelector("header p").textContent = g.about;
      rows(node.lastChild, g.items, e => e.id, e => card(e), (n, e) => paintCard(n, e, g.waits));
    });
    if (wish) {
      const e = [...cards, ...entries].find(x => x.id === wish);
      if (e) { wish = ""; show(e); }
    }
  }
  function still(name, draw) {
    head.tools.hidden = true;
    if (name === "none") { head.say(""); bands.replaceChildren(); }
    if (body.dataset.state !== name) { body.dataset.state = name; body.replaceChildren(draw()); }
  }

  const by = e => e.by === "user" ? "from you" : "from a conversation";
  function card(e) {
    const box = make("article", "me-card"), top = press(null, () => show(box.entry, top), "me-open");
    top.append(make("b"), make("span", "me-text"));
    const foot = make("footer");
    foot.append(make("span", "me-from"), make("span", "me-acts"));
    box.append(top, make("p", "me-withheld"), foot);
    return box;
  }
  function paintCard(node, e, waits) {
    node.entry = e;
    node.dataset.state = waits ? "waits" : "confirmed";
    node.dataset.open = String(e.id === open);
    const top = node.firstChild, set = (n, text) => { if (n.textContent !== text) n.textContent = text; };
    top.setAttribute("aria-label", "Open " + e.title);
    set(top.children[0], e.title || "A memory");
    set(top.children[1], e.body || "");
    set(node.querySelector(".me-from"), [waits && e.replaces ? "takes the place of “" + (e.replaces.title || "a memory") + "”" + (e.replaces.body ? " — " + e.replaces.body : "") : "", waits ? kinds[kindOf(e)][1] : "", by(e), ago(e.changed || e.made, now)].filter(Boolean).join(" · "));
    set(node.querySelector(".me-withheld"), !waits && e.withheld ? withheld : "");
    const acts = node.querySelector(".me-acts"), done = settled.get(e.id), key = done ? "=" + done.text : waits ? JSON.stringify([e.choices, can("choose"), e.changed, e.replaces?.id, e.replaces?.changed]) : retold(e) ? "+" + e.changed : "";
    if (acts.dataset.key === key) return;
    acts.dataset.key = key;
    acts.replaceChildren();
    if (done) acts.append(make("span", "me-said", done.text));
    else if (waits && can("choose")) acts.append(...answers(e));
    else if (!waits && retold(e)) acts.append(tellAgain(e));
  }
  // A kept memory that engines are not told, and the press that ends that.
  const withheld = "Engines are not told this, because it may repeat something you forgot.";
  const retold = e => !!e.withheld && can("tellagain");
  const tellAgain = e => press("Tell engines again", b => send(b, "tellagain", {id: e.id, seen: e.changed}).then(d => { if (d && !gone) load(true); }), "pl-edge", {"aria-label": "Tell engines again: " + e.title});
  const answers = e => (e.choices || []).map((c, i) => press(c.label, b => answer(b, e, c), i ? "pl-edge" : "pl-main", {"aria-label": c.label + ": " + e.title}));

  // ---- one memory
  // Search can still hold the old wording while the new list is on its way.
  const keptCopy = answer => entries.find(item => item.id === answer.kept && (!answer.e.replaces || item.changed !== answer.e.replaces.changed));
  function show(e, trigger) {
    const answered = settled.get(e.id);
    open = answered?.kept || e.id;
    record = answered ? keptCopy(answered) : entries.find(item => item.id === open) || e;
    pending = record ? null : answered;
    mode = pending ? "answered" : "";
    steps = null;
    side.open(trigger);
    paint();
    paintRecord();
    if (record) past(open);
  }
  // What happened to a memory, once Marshal has told it.
  function past(id) {
    if (!can("history")) return;
    return tell("history&id=" + encodeURIComponent(id)).then(d => {
      if (!d || gone || record?.id !== id) return;
      steps = {id, all: d.steps, trouble: d.trouble, version: state.version};
      if (mode !== "edit" && mode !== "forget" && mode !== "new") paintRecord();
    });
  }
  const tell = what => board.get("/api/places/memory?what=" + what).then(r => r.d?.status === "done" ? r.d : (board.feedback("bad", r.d?.text || "This could not be read."), null), () => (board.feedback("bad", "Marshal is not answering."), null));

  // ---- what is offered for the memory as a whole
  function paintBeside() {
    const offers = [can("gone") && ["What was forgotten", showGone], can("told") && ["What engines tell each other", showTold], can("write") && entries.length && ["Save the memory as a file", saveFile], can("take") && ["Take memories from a file", askFile]].filter(Boolean);
    beside.hidden = !offers.length;
    const key = offers.map(o => o[0]).join();
    if (beside.dataset.key === key) return;
    beside.dataset.key = key;
    beside.replaceChildren(...offers.map(([name, go]) => press(name, go, "pl-edge")));
  }
  function page(b, name, title, about) {
    open = "";
    record = null;
    mode = name;
    side.open(b);
    paint();
    side.inside.replaceChildren(make("h2", "", title), make("p", "me-hint", about));
    return side.inside;
  }
  function showGone(b) {
    return tell("gone").then(d => {
      if (!d || gone) return;
      const host = page(b, "gone", "What was forgotten", d.gone.length ? "Forgotten memories are listed without their names, only with their kind, the time and your reason. " + leftOfThem + " A proposal that you dropped keeps its name." : d.trouble ? "" : "Nothing was forgotten yet."), list = make("ol", "me-way");
      if (d.trouble) host.append(make("p", "me-lost", d.trouble));
      for (const g of d.gone) list.append(stepRow(g.title || "A " + (kinds[g.kind]?.[1].toLowerCase() || "memory") + " was forgotten", [g.title ? "Was only proposed, dropped" : !g.kept && "Was only proposed", moment(g.at), g.why && "“" + g.why + "”"].filter(Boolean).join(" · ")));
      host.append(list);
    });
  }
  function showTold(b) {
    return tell("told").then(d => {
      if (!d || gone) return;
      const host = page(b, "told", "What engines tell each other", "A new conversation starts with a few lines about what was done in the last ones.");
      if (d.trouble) host.append(make("p", "me-lost", d.trouble));
      const hides = (reader, author) => d.hidden.some(h => h.reader === reader && h.author === author);
      const change = (reader, author, told) => x => send(x, "tell", {reader, author, told}).then(r => { if (r) return showTold(b); });
      for (const author of engines) {
        const all = hides("", author), row = make("div", "me-do", null, {role: "group", "aria-label": "Who is told what " + engineName(author) + " did"});
        const pick = (name, on, go, off) => { const p = press(name, go, "pl-edge", {"aria-pressed": String(on)}); p.disabled = !!off; row.append(p); };
        pick("Nobody", all, change("", author, false), all);
        pick("Everybody", !all && !engines.some(r => hides(r, author)), change("", author, true));
        for (const reader of engines) pick(engineName(reader), !all && !hides(reader, author), change(reader, author, hides(reader, author)), all);
        host.append(make("h3", "", "What " + engineName(author) + " did is told to"), row);
      }
    });
  }
  function saveFile() {
    return tell("file").then(d => {
      if (!d || gone) return;
      const address = URL.createObjectURL(new Blob([d.file.content], {type: "application/json"})), link = make("a", "", "", {href: address, download: d.file.name || "marshal-memories.json"});
      document.body.append(link);
      link.click();
      link.remove();
      setTimeout(() => URL.revokeObjectURL(address), 10000);
      if (d.trouble) board.feedback("bad", d.trouble);
    });
  }
  function askFile(b) {
    const input = make("input", "", null, {type: "file", accept: ".json,application/json"});
    input.onchange = () => input.files?.[0] && look(b, input.files[0]);
    input.click();
  }
  // What is in the file is shown first; only what is chosen is taken.
  async function look(b, chosen) {
    if (chosen.size > 700000) return board.feedback("bad", "This file is too large to be read here.");
    const content = await chosen.text(), d = await send(b, "look", {content});
    if (!d || gone) return;
    file = {content, found: d.found, ids: new Set(d.found.filter(m => !m.known).map(m => m.id))};
    paintFile(b);
  }
  function paintFile(b) {
    const host = page(b, "file", "Memories in this file", file.found.length ? "What you leave chosen is kept in this project." : "There is no memory in it."), acts = make("div", "me-do");
    const take = press("", x => send(x, "take", {content: file.content, ids: [...file.ids]}).then(d => {
      if (!d || gone) return;
      file = null;
      side.close();
      board.feedback("ok", plural(d.taken, "memory is", "memories are") + " new here.");
      load(true);
    }), "pl-main");
    const count = () => { take.textContent = "Keep " + plural(file.ids.size, "memory", "memories"); take.disabled = !file.ids.size; };
    for (const m of file.found) {
      const row = make("div", "me-card"), pick = press(m.known ? "Is here already" : "Keep it", () => { if (!file.ids.delete(m.id)) file.ids.add(m.id); pick.setAttribute("aria-pressed", String(file.ids.has(m.id))); count(); }, "pl-edge", {"aria-pressed": String(file.ids.has(m.id)), "aria-label": (m.known ? "Is here already: " : "Keep it: ") + m.title});
      pick.disabled = m.known;
      row.append(make("b", "", m.title), make("p", "me-words", m.body), pick);
      host.append(row);
    }
    count();
    if (file.found.length) acts.append(take);
    acts.append(press("Close", () => { file = null; side.close(); }, "pl-edge"));
    host.append(acts);
  }
  function stepRow(text, about, ...more) {
    const li = make("li"), said = make("div");
    said.append(make("b", "", text), make("span", "", about), ...more);
    li.append(make("i"), said);
    return li;
  }
  function paintRecord() {
    const host = side.inside, e = record;
    host.replaceChildren();
    if (mode === "new" || mode === "edit") return paintForm(host);
    if (mode === "answered") return host.append(make("p", "", pending.text));
    if (!e) return;
    const waits = (state.waiting || []).some(w => w.id === e.id);
    // An answered card stays in place briefly. Only the kept copy has the
    // version needed for an edit or a deletion.
    if (!waits && settled.has(e.id) && !entries.some(item => item.id === e.id)) {
      host.append(make("p", "", settled.get(e.id).text));
      return;
    }
    host.append(make("p", "me-state me-is-" + (waits ? "waits" : "confirmed"), waits ? "Waits for your word" : kinds[kindOf(e)][1]), make("h2", "", e.title || "A memory"), make("p", "me-words", e.body || ""));
    if (waits && e.replaces) host.append(make("h3", "", "It takes the place of"), make("p", "me-words", [e.replaces.title, e.replaces.body].filter(Boolean).join("\n")));
    if (!waits && e.withheld) host.append(make("p", "me-withheld", withheld));
    const acts = make("div", "me-do");
    if (!waits && retold(e)) acts.append(tellAgain(e));
    if (waits && can("choose")) acts.append(...answers((state.waiting || []).find(w => w.id === e.id)));
    if (!waits && can("edit")) acts.append(press("Edit", () => { mode = "edit"; draft = {title: e.title || "", body: e.body || "", kind: kindOf(e), seen: e.changed}; paintRecord(); host.querySelector("textarea").focus(); }, "pl-edge"));
    if (!waits && can("delete")) acts.append(press("Forget it", () => { mode = mode === "forget" ? "" : "forget"; paintRecord(); }, "pl-edge", {"aria-expanded": String(mode === "forget")}));
    if (!waits) acts.append(copyLink("memory", e.id, e.title || "this memory"));
    host.append(acts);
    if (mode === "forget") {
      const stays = make("p", "me-stays", inFiles);
      board.get("/api/places/memory?what=stays").then(r => { const said = r.d?.stays?.trim(); if (said) stays.textContent = said; }, () => {}); // else inFiles is still true
      const box = make("div", "me-why"), why = make("input", "cv-find", null, {type: "text", "aria-label": "Why, if you want to say", placeholder: "Why, if you want to say"});
      const forget = press("Yes, forget it", async b => {
        const done = await send(b, "delete", {id: e.id, why: why.value.trim(), seen: e.changed});
        if (!done || gone) return;
        // Its name goes now, even if the list cannot be read again.
        sectionDraft(folder, "memory", "edit", e.id).keep(null);
        entries = entries.filter(x => x.id !== e.id);
        side.close(false);
        side.inside.replaceChildren();
        load(true);
        const line = make("p", "", "Forgotten. Earlier messages in this project will no longer go to engines.");
        notice.replaceChildren(line);
        setTimeout(() => line.remove(), 6000);
      }, "pl-main");
      box.append(
        make("p", "", "Marshal will not send this to any engine again, even from earlier conversations. Marshal also stops sending engines what was said in this project before now, in every conversation. Your conversations stay, and you still see everything."),
        stays,
        make("p", "", "Marshal cannot take back what it already sent to a provider. You cannot undo this."),
        why, forget, press("Keep it", () => { mode = ""; paintRecord(); }, "pl-edge"));
      host.append(box);
    }
    host.append(make("h3", "", "Where it comes from"));
    const way = make("ol", "me-way"), step = (at, text, ...more) => { if (Date.parse(at) > 0) way.append(stepRow(text, moment(at) + " · " + ago(at, now), ...more)); };
    if (steps?.id === e.id && steps.all.length) {
      for (const s of steps.all) {
        const before = make("details", "me-more-facts");
        if (s.before) {
          before.append(make("summary", "", "What it said until then"), make("p", "me-words", [s.before.title, s.before.body].filter(Boolean).join("\n")));
          if (can("bringback") && !waits) before.append(press("Bring this back", b => send(b, "bringback", {id: e.id, at: s.at}).then(d => { if (d) { load(true); past(e.id); } }), "pl-edge"));
        }
        step(s.at, happened(s), ...(s.before ? [before] : []));
      }
    } else {
      step(e.made, e.by === "user" ? "You said it" : "A conversation proposed it");
      if (e.changed && e.changed !== e.made) step(e.changed, "Changed");
    }
    if (steps?.id === e.id && steps.trouble) host.append(make("p", "me-lost", steps.trouble));
    host.append(way);
    if (e.conversation) host.append(press("Open the conversation", () => board.show("chat", e.conversation), "pl-edge"));
  }
  const happened = s => ({proposed: s.by === "user" ? "You said it" : "A conversation proposed it", kept: "You kept it", changed: "You changed it", replaced: "A new one took its place", "brought back": "You brought an earlier text back",
    "taken over": "It comes from an older Marshal", "from a file": "It comes from a file"})[s.what] || "Changed";
  function paintForm(host) {
    const fresh = mode === "new", e = record;
    const saved = sectionDraft(folder, "memory", mode, e?.id);
    draft = saved.read() || draft;
    const title = make("input", "", null, {"aria-label": "Title", placeholder: "Title"}), text = make("textarea", "", null, {"aria-label": "Text", rows: 9, placeholder: "What should be remembered?"}), what = make("div");
    title.value = draft.title;
    text.value = draft.body;
    const save = press(fresh ? "Propose it" : "Save", b => send(b, fresh ? "propose" : "edit", {id: e?.id, title: title.value.trim(), body: text.value.trim(), kind: draft.kind, seen: draft.seen}).then(d => {
      if (d) saved.keep(null);
      if (!d || gone) return;
      if (fresh) return side.close();
      mode = "";
      record = {...e, title: title.value.trim(), body: text.value.trim(), kind: draft.kind};
      paintRecord();
      load();
      past(e.id);
    }), "pl-main");
    const check = (changed = true) => {
      Object.assign(draft, {title: title.value, body: text.value});
      if (changed) saved.keep({...draft});
      save.disabled = !title.value.trim() || !text.value.trim() || !fresh && title.value.trim() === e.title && text.value.trim() === e.body && draft.kind === kindOf(e);
    };
    const pick = id => { if (id) draft.kind = id; choices(what, "What it is", Object.keys(kinds).map(k => ({id: k, name: kinds[k][1]})), draft.kind, pick); check(!!id); };
    title.oninput = text.oninput = check;
    const acts = make("div", "me-do"), form = make("div", "me-edit");
    acts.append(save, press(fresh ? "Close" : "Leave it as it was", () => { saved.keep(null); if (fresh) return side.close(); mode = ""; paintRecord(); }, "pl-edge"));
    form.append(title, text, what, acts);
    host.append(make("h2", "", fresh ? "A new memory" : "Change this memory"), form);
    pick("");
  }

  search.oninput = () => {
    clearTimeout(timer);
    timer = setTimeout(() => load(), 220);
  };
  return {
    update(frame, view) {
      folder = frame.folder;
      state = frame.places?.memory;
      engines = Object.keys(frame.settings?.engines || {});
      offline = !!view.offline;
      now = view.now || Date.now();
      load();
      const key = JSON.stringify([state, offline, Math.floor(now / 60000)]);
      if (key === drawn) return;
      drawn = key;
      paint();
      // Words that are being typed stay.
      if (record && mode !== "edit" && mode !== "forget" && mode !== "new") paintRecord();
    },
    open(id) { wish = id; paint(); },
    dispose() { gone = true; clearTimeout(timer); root.remove(); }
  };
}
