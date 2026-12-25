// Activity: what happened here, who did it and with which model. The Board's
// events, the Marshal's own steps and its questions stand in one stream. Every
// text comes from outside: textContent only.
import "./console-ask.js";
import {make, press, drawing, plural, capital, clock, span, ago, mark, heading, choices, rows, scene, waiting} from "./console-places.js";
import {engineName, modelName} from "./console-engines.js";

const hex = /\b(?:decision-)?[0-9a-f]{12,}\b/gi;
const kinds = {
  work: {name: "Work", of: ["signal", "lane_admission", "build"]}, review: {name: "Reviews", of: ["review", "review_returned", "review_note"]},
  merge: {name: "Finished", of: ["merge", "decline"]}, plan: {name: "Plan and architecture", of: ["plan", "arch", "map"]}, memory: {name: "Memory", of: ["memory"]}, marshal: {name: "The Marshal's steps", of: []}, request: {name: "Its questions", of: []}
};
const answers = {allow: "You allowed it", decline: "It was refused", expired: "It expired before it was answered", pending: "Waits for an answer"};
const steps = {read: "Read", check: "Checked", draft: "Wrote", assign: "Gave", start: "Began"};

// Work that really went into the project. The other lines of this kind tell that a merge
// began or failed, or that a result was declined. A title is the user's own text, so the
// end of the line decides.
const came = e => e.kind === "merge" && /^(?:The work(?: of “.*”)? was merged(?: into [^“”]+)?|Merge(?: of “.*”)? finished)\.$/s.test(e.text || "");

// Ids say nothing to a reader.
export function plain(text) {
  text = String(text || "");
  const asked = /^Marshal decision requested:\s*decision-[0-9a-z]+\s*(\S*)\s*(.*)$/i.exec(text.split("\n")[0]);
  if (asked) {
    const about = asked[2].replace(/\b[A-Z]+(?:-[A-Z]+)*-[0-9a-f]{8,}\b/g, "").replace(hex, "").trim();
    return "The Marshal asked about " + (asked[1] || "a decision").replace(/[-_]/g, " ") + (about ? ": " + about : "");
  }
  return text.replace(/\bdecision-[0-9a-f]{6,}\b/gi, "a decision").replace(hex, "…")
    .replace(/\b(claude|codex|agy|antigravity|opencode)-(\d+)\b/g, (_, engine, n) => engineName(engine) + " " + n)
    .replace(/\b(turn with) (claude|codex|agy|antigravity|opencode)\b/g, (_, said, engine) => said + " " + engineName(engine));
}

// Who did it, as far as the Board says so; nothing is guessed.
export function whoOf(event, frame) {
  const text = String(event.text || ""), id = event.task || (/\bT\d{2,}\b/.exec(text) || [])[0] || "";
  const task = (frame.tasks || []).find(t => t.id === id);
  if (/^You\b/.test(text) || event.kind === "arch" && /in browser$/.test(text)) return {you: true, name: "You", task};
  const lane = /\b(claude|codex|agy|antigravity|opencode)-\d+\b/.exec(text), named = /^(Claude|Codex|Antigravity|OpenCode)\b/.exec(text);
  let provider = lane?.[1] || (named && {Claude: "claude", Codex: "codex", Antigravity: "agy", OpenCode: "opencode"}[named[1]]) || "";
  if (!provider && ["merge", "decline"].includes(event.kind) && task) provider = task.writer;
  if (!provider && event.kind === "signal" && task) provider = task.writer;
  if (!provider) return {marshal: true, name: "Marshal", task};
  const at = lane && frame.lanes?.items?.find(l => l.name === lane[0]);
  const model = at?.model || (task?.writer === provider && !event.kind.startsWith("review") ? task.model : "");
  return {provider, model: model || "", name: engineName(provider), task};
}

export function stream(frame) {
  const out = [], titles = new Map((frame.tasks || []).map(t => [t.id, t.title]));
  const named = text => plain(text).replace(/\bT\d{2,}\b/g, id => titles.has(id) ? "“" + titles.get(id) + "”" : id);
  (frame.activity || []).forEach((e, i) => {
    const group = Object.keys(kinds).find(k => kinds[k].of.includes(e.kind)) || "other";
    const exact = ["refused", "review_returned", "review_note", "chat-order"].includes(e.kind);
    out.push({key: e.id || "a" + e.at + e.kind + e.text.slice(0, 40), at: Date.parse(e.last || e.at), first: Date.parse(e.at), group, tone: e.tone, merged: came(e), count: e.count > 1 ? e.count : 0,
      text: exact ? e.text : named(e.text), detail: e.detail || "", who: whoOf(e, frame), i});
  });
  for (const s of frame.steps?.items || []) out.push({key: "s" + s.at + s.text, at: Date.parse(s.at), group: "marshal", tone: s.state === "failed" ? "warn" : "", count: 0,
    text: !s.kind ? named(consoleAsk.title(s.text)) : s.kind === "assign" ? "Gave " + named(s.text).replace(/^gave /i, "") : (steps[s.kind] || capital(s.kind)) + " " + named(s.text).replace(/^(read|checked|wrote) /i, "").trim(), detail: "", who: {marshal: true, name: "Marshal", model: s.model || frame.steps.model || ""}});
  for (const r of frame.requests || []) out.push({key: "r" + r.sent + r.what, at: Date.parse(r.sent), group: "request", count: 0, open: r.answer === "pending",
    tone: r.answer === "allow" ? "ok" : r.answer === "decline" || r.answer === "expired" || r.answer === "pending" ? "warn" : "",
    text: "Asked: " + named(consoleAsk.brief(r.what)), detail: "", said: (answers[r.answer] || capital(r.answer)) + (r.latencySec ? " after " + span(r.latencySec) : ""), who: {marshal: true, name: "Marshal"}});
  return out.filter(e => e.at > 0).sort((a, b) => b.at - a.at);
}

const art = () => drawing("0 0 420 130", ["M10 90h70l14-34 20 58 18-80 16 56h40", "M188 90h34l10-18 12 30 10-12h44", "M298 90h112", "M10 118h400"], "pl-art");
const loud = e => e.tone === "warn" || e.tone === "bad";

function dayName(at, now) {
  const day = x => { const d = new Date(x); return new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime(); };
  const back = Math.round((day(now) - day(at)) / 86400000);
  return back === 0 ? "Today" : back === 1 ? "Yesterday" : new Date(at).toLocaleDateString([], {weekday: "long", day: "numeric", month: "long"});
}

export function mountConsoleView(slot, board) {
  const root = make("div", "cv pl-root av-root");
  slot.append(root);
  const head = heading(root, "Activity");
  const pulse = make("div", "av-pulse", null, {"aria-hidden": "true"}), ends = make("div", "av-ends", null, {"aria-hidden": "true"});
  const body = make("div"), chat = make("section", "pl-group av-chat", null, {"aria-label": "The Marshal's chat"});
  const merges = make("div", "av-merges"), merged = make("p"), dozen = make("div", "", null, {"aria-hidden": "true"});
  for (let i = 0; i < 12; i++) dozen.append(make("i"));
  merges.append(merged, dozen);
  merges.hidden = true;
  head.tools.before(pulse, ends, merges);
  for (let i = 0; i < 48; i++) pulse.append(make("i"));
  ends.append(make("span"), make("span", "", "now"));
  root.append(body, chat);
  let kind = "", who = "", frame, now = board.now(), much = 60;

  function paintPulse(all) {
    pulse.hidden = ends.hidden = all.length < 2;
    if (pulse.hidden) return;
    // The last hours that hold what is known, in 48 equal parts.
    const reach = Math.max(30 * 60000, now - (all.findLast(e => now - e.at < 4 * 3600000) || all[0]).at), part = reach / 48;
    const bars = Array.from({length: 48}, () => ({n: 0, tone: ""}));
    for (const e of all) {
      const i = 47 - Math.floor((now - e.at) / part);
      if (i < 0 || i > 47) continue;
      bars[i].n += e.count || 1;
      if (loud(e) || !bars[i].tone) bars[i].tone = e.tone;
    }
    const most = Math.max(1, ...bars.map(b => b.n));
    bars.forEach((b, i) => {
      const bar = pulse.children[i];
      bar.style.setProperty("--high", b.n ? .25 + .75 * b.n / most : 0);
      if (bar.dataset.tone !== b.tone) bar.dataset.tone = b.tone;
    });
    ends.firstChild.textContent = ago(new Date(now - reach).toISOString(), now);
  }

  // What was merged in the last hour, in twelve parts of five minutes.
  function paintMerges(all) {
    const bars = Array(12).fill(0);
    for (const e of all) if (e.merged && now - e.at < 3600000) bars[11 - Math.max(0, Math.floor((now - e.at) / 300000))] += e.count || 1;
    const sum = bars.reduce((a, b) => a + b, 0), most = Math.max(1, ...bars);
    merges.hidden = !sum;
    merged.textContent = plural(sum, "merge") + " in the last hour";
    bars.forEach((n, i) => dozen.children[i].style.setProperty("--high", n ? .25 + .75 * n / most : 0));
  }

  function row(e) {
    const li = make("li", "av-row"), time = make("time"), text = make("div", "av-text"), says = make("p"), by = make("p", "av-by");
    const sign = e.who.provider ? mark({provider: e.who.provider, model: e.who.model}) : make("i", "av-sign", e.who.you ? "you" : "M");
    if (!e.who.provider) sign.setAttribute("aria-hidden", "true");
    text.append(says, by);
    if (e.detail) {
      const more = make("details");
      more.append(make("summary", "", "What it said"), make("pre"));
      text.append(more);
    }
    li.append(time, sign, text);
    return li;
  }
  function paintRow(li, e) {
    const [time, , text] = li.children, [says, by] = text.children;
    li.dataset.tone = e.tone || "";
    time.dateTime = new Date(e.at).toISOString();
    time.textContent = clock(e.at);
    says.textContent = e.text;
    const key = JSON.stringify([e.who.name, e.who.model, e.who.task?.title, e.count, e.said, e.count && e.first]);
    if (by.dataset.key !== key) {
      by.dataset.key = key;
      by.replaceChildren(make("span", "", [e.who.name, modelName(e.who.model), e.said, e.count ? e.count + " times since " + clock(e.first) : ""].filter(Boolean).join(" · ")));
      const task = e.who.task;
      if (task) by.append(press(e.text.includes(task.title) ? "Open the task" : task.title, () => board.show("tasks", task.id), "pl-word", {"aria-label": "Open the task " + task.title}));
    }
    const pre = text.querySelector("pre");
    if (pre && pre.textContent !== e.detail) pre.textContent = e.detail;
  }

  function paintChat() {
    const c = frame.chat || {}, m = frame.marshal || {}, known = !!m.provider;
    chat.hidden = !known;
    if (!known) return;
    const quiet = frame.steps?.quietSec, lines = [
      c.stage === "failed" ? ["bad", "The chat stopped" + (c.error ? ": " + plain(c.error) : "") + ". Send the Marshal a message and it starts again."] :
        c.bound || m.chatBound ? ["ok", "Connected to " + engineName(m.provider) + (m.model ? " " + modelName(m.model) : "") + "."] : ["warn", "Not connected. It connects with your next message."],
      quiet ? ["", "It last used a tool " + span(quiet) + " ago."] : null,
      c.answered ? ["", plural(c.answered, "question") + " answered."] : null,
      c.resent ? ["", plural(c.resent, "message") + " had to be sent again."] : null,
      c.restarts ? ["", "It was restarted " + plural(c.restarts, "time") + (c.reboundAt ? ", and was back at " + clock(c.reboundAt) : "") + "."] : null
    ].filter(Boolean);
    if (!chat.firstChild) {
      const top = make("header");
      top.append(make("h2", "", "The Marshal's chat"));
      chat.append(top, make("ul"));
    }
    rows(chat.lastChild, lines, (l) => l[1].replace(/\d+/g, ""), () => make("li"), (li, [tone, text]) => { li.dataset.tone = tone; if (li.textContent !== text) li.textContent = text; });
  }

  function paint() {
    if (!frame) { body.replaceChildren(waiting("line", 5)); chat.hidden = pulse.hidden = ends.hidden = merges.hidden = true; return; }
    const all = stream(frame), hour = all.filter(e => now - e.at < 3600000), need = all.filter(loud);
    paintPulse(all);
    paintMerges(all);
    paintChat();
    if (!all.length) {
      head.say("");
      head.tools.hidden = true;
      if (body.dataset.state !== "none") {
        body.dataset.state = "none";
        body.replaceChildren(scene(art(), "Nothing has happened yet", "As soon as the Marshal reads, plans or gives a task away, each step stands here with its time and with who did it.",
          press("Say what to build", () => board.show("chat"), "pl-main")));
      }
      return;
    }
    head.tools.hidden = false;
    head.say((hour.length ? plural(hour.length, "thing") + " in the last hour" : "Quiet for " + span((now - all[0].at) / 1000)) + (need.length ? ". " + (need.length === 1 ? "One needs" : need.length + " need") + " a look." : "."));
    const count = id => all.filter(e => e.group === id).length;
    if (kind && kind !== "loud" && !count(kind) || kind === "loud" && !need.length) kind = "";
    choices(head.tools, "What", [{id: "", name: "Everything"}, ...(need.length ? [{id: "loud", name: "Needs a look", count: need.length, tone: "warn"}] : []),
      ...Object.keys(kinds).filter(count).map(id => ({id, name: kinds[id].name, count: count(id)}))], kind, id => { kind = id; much = 60; paint(); });
    const people = new Map();
    for (const e of all) people.set(e.who.provider || (e.who.you ? "you" : "marshal"), e.who);
    if (who && !people.has(who)) who = "";
    const order = ["marshal", "you", "claude", "codex", "agy", "antigravity", "opencode"];
    if (people.size > 1) choices(head.tools, "Who", [{id: "", name: "Everybody"}, ...order.filter(id => people.has(id)).map(id => ({id, name: people.get(id).name, provider: people.get(id).provider}))],
      who, id => { who = id; much = 60; paint(); });
    if (body.dataset.state !== "list") { body.dataset.state = "list"; body.replaceChildren(); }
    const fits = all.filter(e => (!kind || (kind === "loud" ? loud(e) : e.group === kind)) && (!who || (e.who.provider || (e.who.you ? "you" : "marshal")) === who));
    const days = [];
    for (const e of fits.slice(0, much)) {
      const name = dayName(e.at, now);
      if (days.at(-1)?.name !== name) days.push({name, items: []});
      days.at(-1).items.push(e);
    }
    if (!days.length) days.push({none: true, name: "none"});
    if (fits.length > much) days.push({more: true, name: "more"});
    rows(body, days, d => d.name, d => {
      if (d.more) return press("Show earlier", () => { much += 60; paint(); }, "pl-edge av-more");
      if (d.none) {
        const box = make("div", "av-none");
        box.append(make("p", "", "Nobody did anything of this kind."), press("Show everything", () => { kind = who = ""; paint(); }, "pl-edge"));
        return box;
      }
      const box = make("section", "pl-group", null, {"aria-label": d.name}), top = make("header");
      top.append(make("h2", "", d.name));
      box.append(top, make("ol"));
      return box;
    }, (box, d) => { if (d.items) rows(box.lastChild, d.items, e => e.key, row, paintRow); });
  }

  paint();
  return {
    update(next, view) { frame = next; now = view?.now || board.now(); paint(); },
    open(id) { if (kinds[id]) { kind = id; paint(); } },
    dispose() { root.remove(); }
  };
}
