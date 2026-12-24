// The review of an architecture, drawn by the map itself: what is asked about
// a part, a connection or an area and what the Marshal answers, who builds a
// part, the design behind the draft, earlier revisions, a part drawn from its
// code, and the state of the Accept.
//
// reviewDesk reads and acts through the Board's own address for the review;
// reviewPanels draws beside the map. The review keeps its rules: what it
// refuses is shown in its words, and nothing here decides for the owner.

const DOOR = "/api/architecture/review";
export const REQUEST_MAX = 5000; // characters, as the review counts them
const lengthOf = text => [...text.trim()].length;
const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);

const openRequest = c => !!c && !c.resolved;
const running = c => openRequest(c) && ["queued", "running"].includes(c.status);
const failed = c => !!c && !c.superseded_by && !c.withdrawn && ["failed", "not_answered"].includes(c.status);
const codeKey = items => (items || []).map(i => i.path + ">" + (i.to || "")).sort().join("|");

// The review says some of these in the owner's language; then its words stand.
const WORDS = {
  request_not_answered: "The Marshal did not answer.", request_failed: "The Marshal could not handle it",
  request_retried: "Sent again below.", request_clarification: "The Marshal asks for more detail.",
  request_answered: "Answered", waiting: "The Marshal reads it…", withdrawn: "Withdrawn. It stays in the history.",
  accept_wait_reply: "Wait for the Marshal, or withdraw what you asked.",
  accept_open_request: "Continue or withdraw the open request first."
};

// The address of a place: one thread of requests belongs to it.
export function placeKey(place) {
  if (place.derived) return "code:" + place.derived.part + "|" + codeKey(place.derived.items);
  const t = place.target;
  return t.kind === "area" ? "area:" + t.diagram_id + ":" + JSON.stringify(t.rect && [t.rect.x, t.rect.y, t.rect.width, t.rect.height]) : t.kind + ":" + t.id;
}
export const placeOfRequest = c => ({
  target: bound(c.target), component_ids: c.target.component_ids,
  ...(c.derived ? { derived: { part: c.derived.part, dir: c.derived.dir || "", items: c.derived.elements.map(({ path, to }) => ({ path, ...(to ? { to } : {}) })), name: c.derived.elements[0]?.name } } : {})
});
const bound = ({ kind, id, diagram_id, layout_version, rect }) => ({ kind, diagram_id, layout_version, ...(kind === "area" ? { rect } : { id }) });

// get(path) and post(path, body) resolve to {ok, code, d}. changed() runs after
// each change of what can be seen. snapshotOf(state, more) draws a state.
export function reviewDesk({ get, post, changed, snapshotOf }) {
  let key = "", readOnly = false, visible = false, disposed = false;
  let state = null, stateText = "", rules = [], bare = false, picture = null;
  // Whether the Board passes the review on: null is not known yet.
  let door = null;
  let more = {}, readAt = {}, revisions = new Map(), asked = new Map(), codes = new Map();
  let drafts = new Map(), refilled = new Set();
  let past = null, choice = 0, pending = "", acceptError = "", said = null, sending = false;
  let timer = null, busy = false, turn = 0, wanted = false;

  const word = name => state?.request_strings?.[name] || state?.ui?.strings?.[name] || WORDS[name] || name;
  const comments = () => Array.isArray(state?.comments) ? state.comments : [];
  const tell = () => {
    // A fault in the drawing is not a fault of what was read.
    if (!disposed) try { changed(); } catch (e) { console.error(e); }
  };
  const redrawn = () => { picture = null; };

  function reset() {
    clearTimeout(timer);
    state = null; stateText = ""; rules = []; bare = false; picture = null; more = {}; readAt = {}; past = null; choice++;
    revisions = new Map(); asked = new Map(); codes = new Map(); drafts = new Map(); refilled = new Set();
    pending = acceptError = ""; said = null; sending = false; turn++;
  }

  // follow is told with every frame which review is open and whether it is seen.
  // Before a review is open the same address already says whether the Board
  // passes one on: then a part can be drawn from its code with one press.
  let probed = false;
  function probe() {
    if (probed || !post || disposed) return;
    probed = true;
    get(DOOR + "/builders?key=").then(r => {
      if (key || disposed || door !== null || typeof r.d?.error !== "string") return;
      door = true;
      tell();
    }, () => {});
  }
  function follow(info, seen) {
    const next = info?.key || "";
    if (next !== key) {
      reset();
      key = next;
      wanted = !!next;
      if (door === false) door = null;
    }
    readOnly = !!info?.readOnly;
    const shown = seen && !visible;
    visible = seen;
    if (!seen) clearTimeout(timer);
    else if (!key) probe();
    else if (shown || wanted) tick();
  }

  const address = (name, args = {}) => DOOR + "/" + name + "?key=" + encodeURIComponent(key) +
    Object.entries(args).filter(([, v]) => v).map(([k, v]) => "&" + k + "=" + encodeURIComponent(v)).join("");

  function take(next, nextRules) {
    if (!next?.architecture?.components || !next.layouts) { bare = !state; return !state; }
    bare = false;
    const text = JSON.stringify([next, nextRules]);
    if (text === stateText) return false;
    const before = new Map(comments().filter(running).map(c => [c.id, c]));
    const old = state;
    state = next;
    stateText = text;
    rules = nextRules || [];
    // An equal drawing stays the same one, so that it does not arrive again.
    if (old && same(old.layouts, next.layouts)) state.layouts = old.layouts;
    if (old && old.digest !== next.digest) { readAt.workspace = readAt.design = 0; codes = new Map(); acceptError = ""; }
    const done = comments().filter(c => before.has(c.id) && !running(c) && !c.withdrawn && !c.superseded_by).at(-1);
    if (done) said = { request: done, text: outcome(done) };
    redrawn();
    return true;
  }
  function outcome(c) {
    if (c.status === "needs_clarification") return "The Marshal asks something about your request.";
    if (c.status === "proposed_change") return "The Marshal drew what you asked for. Look at it and accept.";
    if (failed(c)) return word("request_failed") + ".";
    return "The Marshal answered.";
  }

  async function extra(name, every) {
    if (Date.now() - (readAt[name] || 0) < every) return false;
    readAt[name] = Date.now();
    const mine = key, digest = state?.digest;
    const r = await get(address(name)).catch(() => null);
    if (mine !== key || disposed || !r?.ok) return false;
    // The review may have gone on while its workspace was being read.
    if (name === "workspace" && r.d.digest !== digest) { readAt.workspace = 0; return false; }
    if (same(more[name], r.d)) return false;
    more[name] = r.d;
    if (name !== "builders" && name !== "design") redrawn();
    return true;
  }

  async function tick() {
    clearTimeout(timer);
    if (disposed || !key || !visible) return;
    if (busy) { wanted = true; return; }
    busy = true;
    wanted = false;
    const mine = key, at = turn;
    let news = false;
    try {
      const r = await get(DOOR);
      if (mine !== key || disposed) return;
      // What was sent meanwhile brought a newer state than this answer.
      if (at === turn) news = take(r.ok && r.d?.key === mine ? r.d.state : null, r.d?.rules);
      if (news) tell();
      news = false;
      if (bare) return;
      if (door === null && !post) { door = false; news = true; }
      if (door === null) {
        const first = await get(address("builders"));
        if (mine !== key || disposed) return;
        door = first.ok || typeof first.d?.error === "string";
        if (door && first.ok) { more.builders = first.d; readAt.builders = Date.now(); }
        news = true;
      }
      if (door) {
        const got = await Promise.all([extra("builders", 30000), extra("design", 15000), extra("history", 15000), extra("conformance", 15000), extra("workspace", 15000)]);
        news = got.some(Boolean) || news;
      }
      if (mine === key && news) tell();
    } catch (_) {
      if (mine === key && !state && !disposed) { bare = true; tell(); }
    } finally {
      busy = false;
      if (!disposed && key && visible) {
        if (wanted) tick();
        else if (door || post && (bare || door === null)) {
          timer = setTimeout(tick, comments().some(running) ? 1500 : 3000);
          timer?.unref?.();
        }
      }
    }
  }

  async function send(fields, on = state) {
    if (sending) return false;
    sending = true;
    turn++;
    const mine = key;
    const { protocol_version, revision, digest, ui_digest, language } = { ...on, protocol_version: state.protocol_version };
    tell();
    try {
      const r = await post(address("act"), { protocol_version, revision, digest, ...(ui_digest ? { ui_digest, language } : {}), ...fields });
      if (mine !== key || disposed) return false;
      if (!r.ok) throw Error(r.d?.error || r.d?.text || "The review did not take it. Try again.");
      take(r.d, rules);
      return true;
    } finally {
      sending = false;
      turn++;
      if (mine === key) tick();
    }
  }

  // ---- requests
  const threadOf = place => {
    const at = placeKey(place);
    return comments().filter(c => c.target && placeKey(placeOfRequest(c)) === at);
  };
  const latest = place => threadOf(place).at(-1);
  const followed = c => comments().some(o => o.followup_to === c.id && !o.superseded_by);
  const answerable = c => openRequest(c) && c.status === "needs_clarification" && !followed(c);
  const retryable = c => !!c && !c.superseded_by && (openRequest(c) || !!c.withdrawn) &&
    !comments().some(o => o.id !== c.id && running(o)) && !followed(c);

  // What is typed about a place stays until it is sent or cleared. It belongs
  // to the draft that was looked at when it was begun.
  function draftOf(place) {
    const at = placeKey(place);
    if (!drafts.has(at)) drafts.set(at, { place, text: "", name: "", on: null, error: "", ask: "" });
    const d = drafts.get(at), last = latest(place);
    // A request that failed never loses its words.
    if (failed(last) && !refilled.has(last.id)) {
      refilled.add(last.id);
      if (!d.text.trim()) write(place, last.comment || "");
    }
    return d;
  }
  function write(place, text) {
    const d = draftOf(place);
    if (!d.text.trim() && text.trim()) {
      d.on = { revision: state.revision, digest: state.digest, ui_digest: state.ui_digest, language: state.language };
    }
    d.text = text;
    d.ask = "";
    return d;
  }
  // The first place with words that are nowhere else yet.
  function unsent() {
    for (const d of drafts.values()) {
      const last = latest(d.place);
      if (d.text.trim() && !(refilled.has(last?.id) && d.text.trim() === String(last.comment || "").trim())) return d;
    }
    return null;
  }
  const outdated = d => !!d.on && !!d.text.trim() && ["revision", "digest", "ui_digest", "language"].some(k => d.on[k] !== state[k]);
  const reopens = (place, type) => !!state.approved && !place.derived && type === "change";

  // type is "comment" or "change". An answer goes on with the request it answers.
  async function submit(place, type, sure = false) {
    const d = draftOf(place), last = latest(place), answering = answerable(last);
    const text = d.text.trim();
    d.error = "";
    if (readOnly || !text || lengthOf(text) > REQUEST_MAX || comments().some(running) || outdated(d)) return false;
    if (reopens(place, type) && !sure) { d.ask = type; tell(); return false; }
    const goesOn = openRequest(last) && !running(last);
    const from = goesOn ? placeOfRequest(last) : place;
    const derived = from.derived && { part: from.derived.part, ...(from.derived.dir ? { dir: from.derived.dir } : {}), items: from.derived.items,
      ...((goesOn ? from.derived.name : d.name.trim()) ? { name: goesOn ? from.derived.name : d.name.trim() } : {}) };
    try {
      const went = await send({ action: "submit", target: from.target, request_type: answering ? last.request_type : type, comment: text,
        ...(goesOn ? { followup_to: last.id } : {}), ...(derived ? { derived } : {}) }, d.on || state);
      if (went) Object.assign(d, { text: "", name: "", on: null, ask: "" });
      return went;
    } catch (e) { d.error = e.message; return false; } finally { tell(); }
  }
  async function onRequest(action, id, sure = false) {
    const c = comments().find(x => x.id === id);
    const d = c && draftOf(placeOfRequest(c));
    if (!c || readOnly) return false;
    if (action === "retry") {
      if (!retryable(c)) return false;
      // Edited words are a new request; unchanged ones are sent as they were.
      if (d.text.trim() && d.text.trim() !== String(c.comment || "").trim()) return submit(placeOfRequest(c), c.request_type, sure);
      if (reopens(placeOfRequest(c), c.request_type) && !sure) { d.ask = "retry"; tell(); return false; }
    } else if (!openRequest(c)) return false;
    d.error = "";
    try {
      const went = await send({ action, request_id: id, ...(action === "withdraw" ? { reason: "Owner withdrew the browser request" } : {}) });
      if (went && refilled.has(id) && d.text.trim() === String(c.comment || "").trim()) Object.assign(d, { text: "", on: null });
      d.ask = "";
      return went;
    } catch (e) { d.error = e.message; return false; } finally { tell(); }
  }

  // ---- the Accept, by the rules of the review
  function accept(inCode = false) {
    if (!state || !door || readOnly || state.read_only || state.withdrawn) return null;
    const contract = Number(state.architecture.source_contract?.revision) || Number(state.revision);
    const out = { revision: contract, version: Number(state.revision), digest: state.digest, accepted: !!state.approved, pending: pending === "accept", why: "", reason: "" };
    if (out.accepted) return out;
    const waits = state.manual ? null : comments().find(c => !c.derived && running(c)) || comments().find(c => !c.derived && openRequest(c));
    const text = unsent();
    if (inCode) { out.why = "code"; out.reason = "you look at a drawing made from the code."; }
    else if (waits) { out.why = "request"; out.request = waits; out.reason = word(running(waits) ? "accept_wait_reply" : "accept_open_request"); }
    else if (text) { out.why = "unsent"; out.place = text.place; out.reason = "you have words that were not sent."; }
    else if (state.accept_blocked) { out.why = "server"; out.reason = state.accept_blocked; }
    out.blocked = !!out.why;
    if (!out.blocked) out.reason = acceptError;
    return out;
  }
  // shown is what accept() told when the button was drawn.
  async function approve(shown) {
    const now = accept();
    if (!now || now.blocked || now.accepted || pending || now.version !== shown.version || now.digest !== shown.digest) { tell(); return; }
    pending = "accept";
    acceptError = "";
    try {
      await send({ action: "approve", builders_digest: state.builders_digest, design_digest: more.design?.present ? more.design.digest : "" });
    } catch (e) {
      acceptError = e.message;
      // Something the owner had not seen may be the reason: read it now.
      readAt = {};
    } finally { pending = ""; tell(); }
  }

  async function builder(part, id) {
    pending = "builder:" + part + ":" + id;
    let error = "";
    try { await send({ action: "builder", component_id: part, builder: id }); } catch (e) { error = e.message; readAt.builders = 0; }
    pending = "";
    builderError = error && { part, error };
    tell();
  }
  let builderError = null;

  // ---- earlier revisions
  async function revision(number) {
    if (!revisions.has(number)) {
      const r = await get(address("history", { revision: number })).catch(() => null);
      if (r?.ok && r.d.architecture && r.d.layouts) revisions.set(number, r.d);
      else throw Error(r?.d?.error || "This revision could not be read.");
    }
    return revisions.get(number);
  }
  async function openPast(number) {
    const mine = ++choice;
    if (!number) { past = null; tell(); return; }
    past = { ...past, asked: number, error: "" };
    tell();
    try {
      const data = await revision(number);
      if (mine === choice) past = { asked: number, number, snapshot: snapshotOf(data, { past: number }), error: "" };
    } catch (e) { if (mine === choice) past = { ...past, asked: 0, error: e.message, failed: number }; }
    if (mine === choice) tell();
  }
  // What a changed part or connection was in the revision this draft is built on.
  function before(kind, id) {
    const group = kind === "component" ? "components" : "connections";
    const item = state?.architecture?.[group]?.find(c => c.id === id);
    const base = Number(state?.base_revision ?? state?.architecture?.base_revision) || 0;
    if (!item) return null;
    if (item.before) return { was: item.before, is: item.after || item };
    if (!base || !door) return { was: null, is: item, base };
    const kept = revisions.get(base);
    if (!kept) {
      if (!asked.has(base)) {
        const done = () => { asked.set(base, false); tell(); };
        asked.set(base, true);
        revision(base).then(done, done);
      }
      return { was: null, is: item, base, loading: asked.get(base) };
    }
    return { was: kept.architecture[group].find(c => c.id === id) || null, is: item, base };
  }

  // ---- a part drawn from its code
  function code(part, dir = "") {
    const at = part + "|" + dir;
    if (!codes.has(at)) {
      const entry = { part, dir, loading: true };
      codes.set(at, entry);
      get(address("codeview", { part, dir })).then(
        r => { Object.assign(entry, r.ok ? { data: r.d } : { error: r.d?.error || "The code could not be read." }); },
        () => { entry.error = "The code could not be read."; }
      ).then(() => { entry.loading = false; if (entry.error) codes.delete(at); lastCode = entry; tell(); });
    }
    return codes.get(at);
  }
  let lastCode = null;

  const drawn = () => {
    if (!state || bare) return null;
    return picture ||= snapshotOf(state, { ...more, readOnly });
  };

  return {
    follow, tick, word, comments, threadOf, latest, draftOf, write, unsent, outdated, answerable, retryable, submit, accept, approve, builder, before, code, openPast,
    withdraw: id => onRequest("withdraw", id), retry: (id, sure) => onRequest("retry", id, sure),
    clear(place) { Object.assign(draftOf(place), { text: "", name: "", on: null, error: "", ask: "" }); tell(); },
    // The owner looked at the new draft and says that the words still hold.
    rebind(place) { const d = draftOf(place); d.on = { revision: state.revision, digest: state.digest, ui_digest: state.ui_digest, language: state.language }; tell(); },
    unask(place) { draftOf(place).ask = ""; tell(); },
    heard() { said = null; tell(); },
    get key() { return key; }, get door() { return door === true; }, get asking() { return !!post && !!key && door === null && !bare; }, get state() { return state; }, get rules() { return rules; },
    get bare() { return bare; }, get readOnly() { return readOnly; }, get snapshot() { return past?.snapshot || drawn(); }, get draft() { return drawn(); },
    get past() { return past; }, get said() { return said; }, get sending() { return sending; }, get pending() { return pending; }, get lastCode() { return lastCode; },
    get told() { return !!more.design; }, get design() { return more.design?.present ? more.design : null; }, get builders() { return more.builders?.supported ? more.builders : null; },
    get builderError() { return builderError; }, get history() { return more.history?.revisions || []; }, get progress() { return more.conformance?.present ? more.conformance : null; },
    dispose() { disposed = true; clearTimeout(timer); }
  };
}

// ---- what stands beside the map

const plainFields = ["id", "change", "before", "after", "conformance", "built"];
function lifecycles(list) {
  const out = [];
  for (const one of list) {
    out.push(one.id + (one.source ? " · " + one.source : ""));
    const steps = new Map((one.steps || []).map(s => [s.id, s]));
    for (const s of one.steps || []) out.push([s.lane, s.kind, s.label].filter(Boolean).join(" · "));
    for (const e of one.transitions || []) out.push((steps.get(e.from)?.label || e.from) + " → " + (steps.get(e.to)?.label || e.to) + (e.guard ? " · " + e.guard : ""));
  }
  return out.join("\n");
}
const valueText = (field, value) => value === undefined || value === "" || value === null ? "—" :
  Array.isArray(value) ? field === "logic" ? lifecycles(value) : value.map(v => typeof v === "object" ? JSON.stringify(v) : v).join("\n") || "—" :
    typeof value === "object" ? JSON.stringify(value) : String(value);

// kit is what the map lends: {element, button, heading, topic, row, cut, desk(),
// redraw(), refresh(), mark(id), show(place), nameOf(place), field()}.
export function reviewPanels(kit) {
  const { element, button, heading } = kit;
  const opened = new Set();
  const typeName = c => c.request_type === "change" ? "Change request" : "Comment";

  // Where a request stands, as a word and a colour.
  function standing(c) {
    if (c.withdrawn) return ["withdrawn", "muted"];
    if (c.superseded_by) return ["sent again", "muted"];
    if (running(c)) return ["the Marshal reads it", "live"];
    if (c.status === "needs_clarification") return [openRequest(c) ? "asks you" : "asked you", openRequest(c) ? "warn" : "muted"];
    if (failed(c)) return ["not answered", "bad"];
    if (c.status === "proposed_change") return ["drawn", "ok"];
    return ["answered", "ok"];
  }
  function said(desk, c) {
    if (c.withdrawn) return desk.word("withdrawn");
    if (c.status === "not_answered") return desk.word("request_not_answered");
    if (c.status === "failed") return desk.word("request_failed") + (c.error ? ": " + c.error : ".");
    if (c.superseded_by && !c.reply) return desk.word("request_retried");
    if (c.status === "needs_clarification") return c.reply || (c.questions?.length ? "" : desk.word("request_clarification"));
    return c.reply || desk.word(running(c) ? "waiting" : "request_answered");
  }
  function exchange(host, desk, c) {
    const [word, tone] = standing(c);
    const box = element("article", null, { class: "ca-talk", "data-tone": tone });
    const meta = element("div", null, { class: "ca-comment-meta" });
    meta.append(element("span", typeName(c), { class: "ca-pill ca-pill-info" }), element("span", word, { class: "ca-pill ca-pill-" + (tone === "live" ? "info ca-pill-live" : tone) }));
    box.append(meta, element("p", c.comment || "", { class: "ca-talk-mine" }));
    const answer = element("div", null, { class: "ca-talk-answer" });
    const text = said(desk, c);
    if (text) answer.append(element("p", text));
    if (c.questions?.length && !c.withdrawn) {
      const list = element("ol");
      for (const q of c.questions) list.append(element("li", q));
      answer.append(list);
    }
    if (answer.children.length) box.append(answer);
    host.append(box);
    return box;
  }

  const may = desk => !desk.readOnly && !desk.past?.number && !desk.state.read_only && !desk.state.withdrawn;
  // Everything asked about one place, and the field for the next words.
  function requests(host, place, name, onFile = false) {
    const desk = kit.desk();
    if (!desk?.door || !desk.state) return false;
    const thread = desk.threadOf(place), at = placeKey(place), can = may(desk);
    if (!can && !thread.length) return true;
    const d = can ? desk.draftOf(place) : null;
    if (!thread.length && !d.text && !d.name && !opened.has(at)) {
      host.append(button("Comment or ask for a change", () => {
        opened.add(at);
        kit.redraw();
        kit.field()?.focus();
      }, { "aria-label": "Comment on " + name, class: "ca-quiet ca-talk-open" }));
      others(host, desk, thread);
      return true;
    }
    heading(host, thread.length ? "Between you and the Marshal" : "Comment or ask for a change");
    for (const c of thread) exchange(host, desk, c);
    if (can) form(host, desk, place, name, thread.at(-1), d, onFile);
    others(host, desk, thread);
    return true;
  }

  function form(host, desk, place, name, last, d, onFile) {
    const answering = desk.answerable(last), broken = failed(last), busy = desk.comments().find(running);
    const box = element("div", null, { class: "ca-talk-form" });
    const acts = element("div", null, { class: "ca-talk-acts" });
    const act = (text, label, run, cls = "ca-quiet") => {
      const item = button(text, run, { "aria-label": label, class: cls });
      acts.append(item);
      return item;
    };
    // While the Marshal reads one request there is nothing else to send.
    if (busy) {
      if (busy === last) act("Withdraw", "Withdraw the request on " + name, () => desk.withdraw(last.id));
      else box.append(element("p", "The Marshal still reads your request about " + kit.nameOf(placeOfRequest(busy)) + ".", { class: "ca-muted" }));
    }
    const label = answering ? "Your answer about " + name : "Write to the Marshal about " + name;
    const text = element("textarea", null, { "aria-label": label, rows: 4, placeholder: answering ? "Your answer…" : "What should be different, or what do you want to know?" });
    text.value = d.text;
    const note = element("div", null, { class: "ca-talk-note" });
    const hint = element("p", "", { class: "ca-muted" });
    const clear = button("Clear", () => { d.text = ""; d.name = ""; opened.delete(placeKey(place)); desk.clear(place); }, { "aria-label": "Clear what you wrote about " + name, class: "ca-link-btn" });
    note.append(hint, clear);
    const senders = [];
    const ready = () => {
      const n = lengthOf(text.value), over = n - REQUEST_MAX;
      for (const item of senders) item.disabled = !n || over > 0 || !!busy || desk.sending || desk.outdated(d);
      const mine = desk.unsent()?.place === d.place || desk.unsent() && placeKey(desk.unsent().place) === placeKey(place);
      hint.textContent = over > 0 ? "Too long by " + over + " characters; " + REQUEST_MAX + " fit." :
        n > REQUEST_MAX * 0.8 ? n + " of " + REQUEST_MAX + " characters" : mine && !desk.state.approved ? "Accept waits until this is sent or cleared." : "";
      hint.setAttribute("data-over", String(over > 0));
      note.setAttribute("data-shown", String(!!hint.textContent || n > 0));
    };
    text.oninput = () => { desk.write(place, text.value); ready(); kit.typed(); };
    box.append(text);
    if (onFile && !last) {
      const decl = element("input", null, { type: "text", class: "cv-find", "aria-label": "Declaration, if you mean one", placeholder: "A function or type, if you mean one", maxlength: 200, autocomplete: "off", spellcheck: "false" });
      decl.value = d.name;
      decl.oninput = () => { d.name = decl.value; };
      box.append(decl);
    }
    box.append(note);
    const sender = (...args) => { const item = act(...args); senders.push(item); return item; };
    if (answering) sender("Send the answer", "Send the answer about " + name, () => desk.submit(place, last.request_type), "ca-accept");
    else if (broken) {
      const other = last.request_type === "change" ? "comment" : "change";
      if (desk.retryable(last)) sender("Send again", "Send the request on " + name + " again", () => desk.retry(last.id), "ca-accept");
      sender(other === "change" ? "As a change request" : "As a comment", "Send it as a " + (other === "change" ? "change request" : "comment"), () => desk.submit(place, other));
    } else if (!busy) {
      sender("Ask for the change", "Ask for the change on " + name, () => desk.submit(place, "change"), "ca-accept").setAttribute("title", "The Marshal draws a new revision and waits for your Accept");
      sender("Only comment", "Send as a comment on " + name, () => desk.submit(place, "comment")).setAttribute("title", "The Marshal answers; the drawing stays as it is");
      if (last?.withdrawn && desk.retryable(last)) act("Send it again", "Send the withdrawn request again", () => desk.retry(last.id));
      // The Marshal can say that a comment has to come as a change request.
      if (last && last.request_type === "comment" && !last.superseded_by && !last.withdrawn && /\b(resend|resubmit|send again)\b[^.!?]*\bchange request\b/i.test(last.reply || "")) {
        act("Send the comment as a change request", "Resend as a change request", () => { desk.write(place, last.comment); return desk.submit(place, "change"); });
      }
    }
    if (!busy && openRequest(last)) act("Withdraw", "Withdraw the request on " + name, () => desk.withdraw(last.id));
    if (desk.outdated(d)) box.append(ask("The draft changed after you began to write. Look at it again.", ["It still holds", "My words still hold", () => desk.rebind(place)]));
    if (d.ask) {
      box.append(ask("This architecture is accepted. Sending it opens the draft again, and the work waits until you accept once more.",
        ["Send and open it again", "Send and open the draft again", () => d.ask === "retry" ? desk.retry(last.id, true) : desk.submit(place, d.ask, true)],
        ["Leave it", "Leave it accepted", () => desk.unask(place)]));
    } else box.append(acts);
    if (d.error) box.append(element("p", d.error, { class: "ca-talk-error", role: "alert" }));
    ready();
    host.append(box);
  }
  function ask(text, ...answers) {
    const box = element("div", null, { class: "ca-talk-ask", role: "group", "aria-label": text });
    box.append(element("p", text));
    const acts = element("div", null, { class: "ca-talk-acts" });
    answers.forEach(([label, name, run], i) => acts.append(button(label, run, { "aria-label": name, class: i ? "ca-quiet" : "ca-accept" })));
    box.append(acts);
    return box;
  }
  function others(host, desk, thread) {
    const list = desk.comments().filter(c => openRequest(c) && !thread.includes(c) && !desk.comments().some(o => o.followup_to === c.id && !o.superseded_by));
    if (!list.length || !may(desk)) return;
    heading(host, "Open on other places");
    for (const c of list.slice(0, 6)) requestRow(host, desk, c);
  }
  function requestRow(host, desk, c) {
    const [word, tone] = standing(c), name = kit.nameOf(placeOfRequest(c));
    kit.row(host, name, word + " · " + kit.cut(c.comment, 90), () => kit.show(placeOfRequest(c)), "ca-row-" + ({ warn: "warn", bad: "bad", ok: "ok" }[tone] || "info"));
  }
  // The open ones, on the first look at a draft.
  function overview(host) {
    const desk = kit.desk(), list = desk?.door ? desk.comments().filter(c => c.target && !c.superseded_by) : [];
    if (!list.length) return !!desk?.door;
    const open = list.filter(openRequest);
    heading(host, "Your requests" + (open.length ? " · " + open.length + " open" : ""));
    for (const c of [...open, ...list.filter(c => !openRequest(c)).reverse()].slice(0, 6)) requestRow(host, desk, c);
    return true;
  }

  // ---- who builds a part
  function builder(host, id) {
    const desk = kit.desk(), offered = desk?.builders;
    if (!desk?.state || !offered || desk.past?.number || !desk.state.architecture.components.some(c => c.id === id)) return false;
    const chosen = desk.state.builders?.[id] || "auto", locked = !!desk.state.approved || !may(desk);
    heading(host, "Who builds it");
    const group = element("div", null, { class: "ca-builders", role: "radiogroup", "aria-label": "Who builds " + id });
    const items = [];
    for (const o of offered.options) {
      const on = o.id === chosen, auto = o.id === "auto";
      const waiting = desk.pending === "builder:" + id + ":" + o.id;
      const about = auto ? "the best free one for this part" : [o.limit, !o.available && (o.reason || "unavailable")].filter(Boolean).join(" · ");
      const item = button(null, () => { if (!on) desk.builder(id, o.id); }, { role: "radio", "aria-checked": String(on), "aria-label": (auto ? "The Marshal picks" : o.id) + " for " + id, tabindex: on ? 0 : -1, class: "ca-builder" + (waiting ? " ca-waiting" : "") });
      const mark = element("i", null, { "aria-hidden": "true" });
      kit.mark?.(mark, o.id, o.glyph);
      item.append(mark, element("b", auto ? "The Marshal picks" : kit.providerName(o.id)), element("span", about));
      item.disabled = locked && !on || !o.available && !on || desk.sending;
      item.onkeydown = event => {
        const step = { ArrowDown: 1, ArrowRight: 1, ArrowUp: -1, ArrowLeft: -1 }[event.key];
        if (!step) return;
        event.preventDefault();
        event.stopPropagation();
        const free = items.filter(x => !x.disabled);
        free[(free.indexOf(item) + step + free.length) % free.length]?.focus();
      };
      items.push(item);
      group.append(item);
    }
    host.append(group);
    if (locked) host.append(element("p", "The architecture is accepted; who builds what is fixed for this run.", { class: "ca-muted" }));
    if (desk.builderError?.part === id) host.append(element("p", desk.builderError.error, { class: "ca-talk-error", role: "alert" }));
    return true;
  }

  // ---- the design behind the draft
  function design(host) {
    const it = kit.desk()?.design;
    kit.topic(host, "Design", "Design");
    if (!it && !kit.desk()?.told) { host.append(element("p", "Opening the accepted architecture to read its design…", { class: "ca-muted", role: "status" })); return; }
    if (!it) { host.append(element("p", "No design was written for this goal.")); return; }
    const say = item => { host.append(element("p", item.text + (item.shortened ? " (shortened)" : ""), { class: "ca-prose" })); };
    if (it.brief) { heading(host, "Brief" + (it.brief.provider ? " · " + kit.providerName(it.brief.provider) : "")); say(it.brief); }
    for (const f of it.findings) { heading(host, "Review" + (f.provider ? " by " + kit.providerName(f.provider) : "")); say(f); }
    heading(host, "How each finding was resolved");
    if (it.resolutions.length) for (const r of it.resolutions) say(r);
    else host.append(element("p", "Nothing is recorded yet.", { class: "ca-muted" }));
    if (!kit.desk().state?.approved && !kit.desk().readOnly) host.append(element("p", "You accept the design together with the map.", { class: "ca-muted" }));
  }

  // ---- earlier revisions and everything that was asked
  function history(host) {
    const desk = kit.desk(), at = desk.past?.number || 0, state = desk.state;
    kit.topic(host, "History", "History");
    const list = element("div", null, { class: "ca-revisions", role: "group", "aria-label": "Revisions" });
    const line = (name, label, about, here, run, waiting) => {
      const item = button(null, run, { "aria-label": label, class: "ca-row ca-revision" + (waiting ? " ca-waiting" : "") });
      if (here) item.setAttribute("aria-current", "true");
      item.append(element("b", name), element("span", about));
      list.append(item);
    };
    const now = desk.readOnly ? 0 : Number(state.architecture.source_contract?.revision) || Number(state.revision);
    if (now && !desk.history.some(r => r.revision === now)) {
      line("Revision " + now, "Revision " + now + ", the draft", state.approved ? "accepted" : state.withdrawn ? "withdrawn" : "the draft that waits for your Accept", !at, () => desk.openPast(0));
    } else line("Now", "The newest revision", "what this review shows", !at, () => desk.openPast(0));
    for (const r of desk.history) {
      const day = r.date ? new Date(r.date) : null;
      line("Revision " + r.revision, "Revision " + r.revision, [day && !isNaN(day) ? day.toLocaleDateString("en-GB", { day: "numeric", month: "long", year: "numeric" }) : r.date, r.goal && "goal " + r.goal, r.run && "run " + r.run, r.accepted_by && "accepted by " + r.accepted_by].filter(Boolean).join(" · "),
        at === r.revision, () => desk.openPast(r.revision), desk.past?.asked === r.revision && at !== r.revision);
    }
    host.append(list);
    if (!desk.history.length) host.append(element("p", "No revision was accepted before this one.", { class: "ca-muted" }));
    if (desk.past?.error) host.append(element("p", "Revision " + desk.past.failed + ": " + desk.past.error, { class: "ca-talk-error", role: "alert" }));
    conversation(host, desk, at);
  }
  // The same for the accepted map, which has its own list of revisions.
  function asked(host) {
    kit.topic(host, "Requests", "Requests");
    conversation(host, kit.desk(), 0);
  }
  function conversation(host, desk, at) {
    const asked = desk.comments().filter(c => c.target);
    if (!asked.length) return;
    heading(host, "What you asked");
    for (const c of asked.slice().reverse()) {
      const box = exchange(host, desk, c), place = placeOfRequest(c), name = kit.nameOf(place);
      box.prepend?.(element("b", name));
      const acts = element("div", null, { class: "ca-talk-acts" });
      if (!at) acts.append(button(desk.answerable(c) && may(desk) ? "Answer" : "Show it", () => kit.show(place), { "aria-label": (desk.answerable(c) && may(desk) ? "Answer about " : "Show the request on ") + name, class: "ca-quiet" }));
      if (may(desk) && openRequest(c)) acts.append(button("Withdraw", () => desk.withdraw(c.id), { "aria-label": "Withdraw the request on " + name, class: "ca-quiet" }));
      // Again from here: the words of the request itself, unless reopening has to be asked first beside the place.
      if (may(desk) && desk.retryable(c)) acts.append(button("Send again", async () => { if (!await desk.retry(c.id)) kit.show(place); }, { "aria-label": "Send the request on " + name + " again", class: "ca-quiet" }));
      if (acts.children.length) box.append(acts);
    }
  }

  // ---- what exactly changed in a part or a connection
  function changes(host, kind, id) {
    const desk = kit.desk(), at = desk?.door && !desk.past?.number ? desk.before(kind, id) : null;
    if (!at) return;
    if (at.loading) { host.append(element("p", "Reading what it was…", { class: "ca-muted" })); return; }
    heading(host, "What changed" + (at.base ? " since revision " + at.base : ""));
    if (!at.was) { host.append(element("p", "What it was before is not known.", { class: "ca-muted" })); return; }
    const fields = [...new Set([...Object.keys(at.was), ...Object.keys(at.is)])].filter(k => !plainFields.includes(k) && !same(at.was[k], at.is[k]));
    if (!fields.length) { host.append(element("p", "Its own words are the same; what it is connected to changed.", { class: "ca-muted" })); return; }
    const box = element("dl", null, { class: "ca-diff" });
    for (const f of fields) {
      box.append(element("dt", f.replaceAll("_", " ")));
      const lists = Array.isArray(at.was[f]) && Array.isArray(at.is[f]) && f !== "logic";
      const was = lists ? at.was[f].filter(x => !at.is[f].some(y => same(x, y))) : at.was[f], is = lists ? at.is[f].filter(x => !at.was[f].some(y => same(x, y))) : at.is[f];
      if (!lists || was.length) box.append(element("dd", valueText(f, was), { class: "ca-diff-was", "aria-label": "Before" }));
      if (!lists || is.length) box.append(element("dd", valueText(f, is), { class: "ca-diff-is", "aria-label": "After" }));
    }
    host.append(box);
  }

  // The Marshal answered: said over the map, so that nothing on it moves.
  function news(stage) {
    const desk = kit.desk(), it = desk?.said;
    if (!it) return;
    const box = element("div", null, { class: "ca-news", role: "status" });
    const place = placeOfRequest(it.request);
    box.append(element("p", it.text), button("Show it", () => { desk.heard(); kit.show(place); }, { "aria-label": "Show the answer on " + kit.nameOf(place), class: "ca-quiet" }),
      button("×", () => desk.heard(), { "aria-label": "Close the message" }));
    stage.append(box);
  }

  return { requests, builder, design, history, asked, changes, overview, news };
}
