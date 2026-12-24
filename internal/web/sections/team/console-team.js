// Team: the Marshal, the engines that work for it, what each does now, the
// rules it works by and whether everything is ready. Limits have their own view.
//
//   team/provider.signin.start  .verify  .route-around   on an engine
//   team/session.import.request                          an earlier session
import {make, press, drawing, plural, capital, span, ago, moment, mark, heading, rows, scene, waiting} from "./console-places.js";
import {engineName, modelName, levelName} from "./console-engines.js";
import {plain} from "./console-activity.js";

const deeds = [["team/provider.signin.start", "Show how to sign in", "pl-main"], ["team/provider.verify", "Check it again", ""], ["team/provider.route-around", "Give its tasks to others", "pl-edge"]];
const known = n => Number.isFinite(n) && n >= 0;
const art = () => drawing("0 0 420 130", ["M186 30h48v48h-48z", "M36 82h38v38H36z", "M136 82h38v38h-38z", "M246 82h38v38h-38z", "M346 82h38v38h-38z", "M210 78v-0M186 54H55v28M155 82V66h31M234 66h31v16M234 54h131v28"], "pl-art");

// How an engine stands, in the words a person would use. An old reading is
// never called room.
export function standing(frame, provider, now) {
  const w = (frame.workers || []).find(x => x.provider === provider) || {}, mine = (frame.limits || []).filter(q => q.provider === provider);
  const q = mine.find(x => x.dispatch) || mine[0], tag = w.tag || "";
  if (w.installed === false && !w.signedIn && !/not signed in/.test(tag) || /not installed/.test(tag)) return {id: "absent", text: "Not installed"};
  // Nobody has looked yet: that is no missing sign-in.
  const unseen = /^unknown$/i.test(w.facts?.signIn || "") && !/not signed in/.test(tag) && q?.state !== "not signed in";
  if (unseen && w.installed && w.signedIn === false) return {id: "ready", text: "Not checked yet"};
  if (/not signed in/.test(tag) || w.installed && w.signedIn === false || q?.state === "not signed in") return {id: "signin", text: "Needs you to sign in"};
  if (!q) return {id: "ready", text: "Ready"};
  const row = (q.rows || []).filter(r => !r.otherModel && known(r.percentLeft)).sort((a, b) => Number(!!b.drives) - Number(!!a.drives) || a.percentLeft - b.percentLeft)[0];
  const left = row && !(Date.parse(row.resetsAt) <= now) && !q.stale && !q.err ? Math.round(row.percentLeft) : null;
  const back = Date.parse(q.room?.returnsAt || row?.resetsAt);
  if (q.room?.state === "limited" || q.state === "out" || left === 0) return {id: "out", text: "At its limit" + (back > now ? ", back in " + span((back - now) / 1000) : ""), left: 0};
  if (/checked on first use/.test(tag)) return {id: "ready", text: "Checked when it gets its first task", left};
  return {id: left !== null && left < 20 ? "low" : "ready", text: left !== null && left < 20 ? "Runs low" : "Ready", left};
}

export function mountConsoleView(slot, board) {
  const root = make("div", "cv pl-root tv-root");
  slot.append(root);
  const head = heading(root, "Team"), bands = make("div"), body = make("div", "tv-body");
  root.append(bands, body);
  const open = new Set(), answers = new Map();
  let frame, now = board.now();

  const caps = () => board.capabilities().filter(c => c.target.kind === "team");
  const send = (cap, button) => {
    button.disabled = true;
    return Promise.resolve(board.act(board.workRequest(cap, board.teamPayload(cap)), button)).finally(() => { button.disabled = false; });
  };
  // How to sign in is answered in the engine's own row and stays there until
  // it is signed in. The words are the server's; only a command is copied.
  function signIn(provider, button) {
    if (answers.has(provider)) { answers.delete(provider); paint(); return; }
    const cap = caps().find(c => c.op === "team/provider.signin.start" && c.target.id === provider);
    if (!cap) return;
    button.disabled = true;
    const request = board.workRequest(cap, board.teamPayload(cap));
    return Promise.resolve(board.act(request, button)).then(() => board.get("/api/act/receipts/" + request.requestId)).then(r => {
      if (!r.ok || r.d.status !== "applied" || !r.d.result) return;
      answers.set(provider, r.d.result);
      board.feedback("", "");
      paint();
    }).catch(() => { /* the line under the page says what went wrong */ }).finally(() => { button.disabled = false; });
  }
  function paintAnswer(box, provider) {
    const text = answers.get(provider) || "";
    let how = box.querySelector(".tv-how");
    if (!text) return how?.remove();
    if (how?.dataset.key === text) return;
    how?.remove();
    how = make("div", "tv-how pl-new", null, {role: "status"});
    how.dataset.key = text;
    const command = (/\btype {2}(\S.*?) {2}in a terminal/.exec(text) || [])[1];
    if (command) {
      const line = make("div", "tv-command"), code = make("code", "", command);
      line.append(code, press("Copy", b => navigator.clipboard.writeText(command).then(() => { b.textContent = "Copied"; }, () => {
        getSelection()?.selectAllChildren(code);
        b.textContent = "Selected";
      }), "", {"aria-label": "Copy the command for " + engineName(provider)}));
      how.append(make("p", "", "Sign in once, in a terminal in this project's folder:"), line, make("p", "", "Marshal looks again by itself when it ends."));
    } else how.append(make("p", "", plain(text)));
    // Under the buttons: the one that was pressed must not move.
    box.querySelector(".tv-acts").after(how);
  }
  const group = (id, name, about) => {
    const box = make("section", "pl-group", null, {"aria-label": name}), top = make("header");
    top.append(make("h2", "", name), make("p", "", about || ""));
    box.append(top, make("div", "tv-" + id));
    return box;
  };
  const say = (node, text) => { if (node.textContent !== text) node.textContent = text; };

  // ---- the Marshal and the engines
  function person() {
    const box = make("article", "tv-one"), top = make("div", "tv-top"), sign = make("span", "tv-mark"), words = make("div", "tv-words"), state = make("p", "tv-state");
    words.append(make("h3"), make("p", "tv-model"));
    top.append(sign, words, state);
    box.append(top, make("div", "tv-meter"), make("ul", "tv-seats"), make("p", "tv-note"), make("div", "tv-acts"));
    box.children[1].append(make("i"), make("span"));
    return box;
  }
  function look(box, provider, model, level, activity) {
    const sign = box.querySelector(".tv-mark"), key = [provider, model, level, activity].join();
    if (sign.dataset.key === key) return;
    sign.dataset.key = key;
    sign.replaceChildren(mark({provider, model, level, activity}));
  }
  function meter(box, share, text, tone) {
    const m = box.querySelector(".tv-meter");
    m.hidden = share === null;
    if (m.hidden) return;
    m.dataset.tone = tone || "";
    m.style.setProperty("--full", share / 100);
    say(m.lastChild, text);
  }
  function seats(box, lanes) {
    rows(box.querySelector(".tv-seats"), lanes, l => l.name, () => {
      const li = make("li"), text = make("span", "tv-what");
      li.append(make("i"), text, make("span", "tv-time"));
      return li;
    }, (li, l) => {
      const id = (/\bT\d+\b/.exec(l.task) || [])[0], task = (frame.tasks || []).find(t => t.id === id), what = li.children[1];
      li.dataset.state = l.stale ? "quiet" : l.reviewing ? "review" : "build";
      const name = task?.title || plain(l.task || "").replace(/^(?:review )?T\d+ /, ""), key = l.reviewing + name;
      if (what.dataset.key !== key) {
        what.dataset.key = key;
        what.replaceChildren(document.createTextNode(l.reviewing ? "Reviews " : "Builds "),
          task ? press(name, () => board.show("tasks", id), "pl-word", {"aria-label": "Open the task " + name}) : make("b", "", name));
      }
      say(li.lastChild, [modelName(l.model), levelName(l.effort), span(l.elapsedSec), l.stale ? "no sign for " + span(l.lastSignalSec) : ""].filter(Boolean).join(" · "));
    });
  }

  function paintMarshal(box, m) {
    const c = frame.chat || {}, bound = m.chatBound || c.bound;
    look(box, m.provider, m.model, m.effort, m.inUse ? "working" : "idle");
    say(box.querySelector("h3"), engineName(m.provider));
    say(box.querySelector(".tv-model"), [modelName(m.model) || "its own default model", m.modelDefault && m.model ? "its default" : "", levelName(m.effort)].filter(Boolean).join(" · "));
    box.dataset.state = bound ? "ready" : "low";
    say(box.querySelector(".tv-state"), bound ? "Connected" : "Not connected");
    meter(box, known(m.contextPct) ? m.contextPct : null, m.contextPct + "% of its memory for this talk is used", m.contextPct >= 85 ? "bad" : m.contextPct >= 65 ? "warn" : "");
    say(box.querySelector(".tv-note"), [m.doing && capital(plain(m.doing)) + ".", m.inputKnown && !m.inputClear ? "Its box in the terminal holds words you have not sent; what you send here waits for them." : "", bound ? "" : "It connects with your next message."].filter(Boolean).join(" "));
    const acts = box.querySelector(".tv-acts");
    if (!acts.firstChild) acts.append(press("Change its model", () => board.show("settings"), "pl-edge"), press("Talk to it", () => board.show("chat")));
  }

  function facts(w, q) {
    const f = w.facts || {}, till = Date.parse(f.verifiedTill);
    return [
      ["Program", [f.installation || (w.installed ? "installed" : "not known"), f.version].filter(Boolean).join(" · ")],
      ["Sign-in", [/^unknown$/i.test(f.signIn || "") ? "not checked yet" : f.signIn || (w.signedIn ? "signed in" : "not signed in"), f.authSource].filter(Boolean).join(" · ")],
      ["Limits", q?.err ? "the last reading failed" : q?.stale ? "the reading is old" : q?.rows?.some(r => known(r.percentLeft)) ? "can be read" : w.provider === "opencode" ? "it does not say" : "not read yet"],
      ["Checked by Marshal", till ? (till > now ? "yes, holds until " : "too long ago, it held until ") + moment(f.verifiedTill) : "not yet"]
    ];
  }
  function paintEngine(box, w) {
    const st = standing(frame, w.provider, now), lanes = (frame.lanes?.items || []).filter(l => l.provider === w.provider), mine = (frame.limits || []).filter(q => q.provider === w.provider);
    const q = mine.find(x => x.dispatch) || mine[0], model = q?.model || lanes[0]?.model || "";
    look(box, w.provider, model, "", lanes.length ? "working" : "idle");
    say(box.querySelector("h3"), engineName(w.provider));
    say(box.querySelector(".tv-model"), modelName(model) || "");
    box.dataset.state = st.id;
    say(box.querySelector(".tv-state"), st.text);
    meter(box, known(st.left) ? st.left : null, st.left + "% of its limit left", st.id === "out" ? "bad" : st.id === "low" ? "warn" : "");
    seats(box, lanes);
    const why = q?.reason && q.reason.startsWith(w.reason || "\0") ? q.reason : w.reason || (q?.state === "usable" ? q.reason : "");
    say(box.querySelector(".tv-note"), why && st.id !== "signin" ? capital(plain(why)) + (/[.!?]$/.test(why) ? "" : ".") : st.id === "signin" ? "It gets no task until you sign in to it once." : lanes.length || st.id === "out" ? "" : "Free for a task.");
    const acts = box.querySelector(".tv-acts"), offered = caps().filter(c => c.target.id === w.provider);
    const list = [...deeds.filter(([op]) => offered.some(c => c.op === op)).map(([op, name, cls]) => ({op, name, cls})), {op: "facts", name: "Details", cls: ""}];
    rows(acts, list, d => d.op, d => d.op === "facts" ? press(d.name, b => {
      open[open.has(w.provider) ? "delete" : "add"](w.provider);
      paint();
    }, d.cls) : press(d.name, b => { if (d.op === "team/provider.signin.start") return signIn(w.provider, b); const cap = caps().find(c => c.op === d.op && c.target.id === w.provider); if (cap) send(cap, b); }, d.cls, {"aria-label": d.name + ": " + engineName(w.provider)}),
    (b, d) => {
      if (d.op === "facts") b.setAttribute("aria-expanded", String(open.has(w.provider)));
      if (d.op === "team/provider.signin.start") b.setAttribute("aria-expanded", String(answers.has(w.provider)));
    });
    if (st.id !== "signin") answers.delete(w.provider);
    paintAnswer(box, w.provider);
    let more = box.querySelector(".tv-facts");
    if (!open.has(w.provider)) return more?.remove();
    if (!more) box.append(more = make("dl", "tv-facts pl-new"));
    const list2 = facts(w, q), key = JSON.stringify(list2);
    if (more.dataset.key !== key) { more.dataset.key = key; more.replaceChildren(...list2.flatMap(([a, b]) => [make("dt", "", a), make("dd", "", b)])); }
  }

  // ---- rules, checks, earlier sessions
  const words = {workers: "Of each engine", fallback: "Steps in when the others are out", review: "Who reviews", approval: "Who accepts"};
  const names = text => String(text).replace(/\b(claude|codex|agy|opencode)\b/g, engineName).replace(/^other provider$/, "another engine than the one that built it");
  function paintPairs(host, pairs) {
    rows(host, pairs, p => p[0], () => { const li = make("div", "tv-pair"); li.append(make("span"), make("b")); return li; }, (li, [a, b]) => { say(li.firstChild, a); say(li.lastChild, b); });
  }
  function paintChecks(host, list) {
    rows(host, list, (c, i) => c.label + c.text, () => { const li = make("div", "tv-check"); li.append(make("i"), make("b"), make("span")); li.firstChild.setAttribute("role", "img"); return li; }, (li, c) => {
      li.dataset.mark = c.mark;
      li.firstChild.setAttribute("aria-label", {ok: "In order", warn: "Look at this", bad: "Does not work"}[c.mark] || c.mark);
      say(li.children[1], c.label === "Repo" ? "Project folder" : c.label);
      say(li.children[2], [names(plain(c.text)), names(plain(c.hint || ""))].filter(Boolean).join(". "));
    });
  }

  function paint() {
    if (!frame) { body.replaceChildren(waiting("line", 4)); return; }
    const m = frame.marshal || {}, workers = frame.workers || [], ready = frame.ready || {}, lanes = frame.lanes?.items || [];
    if (body.firstElementChild?.classList.contains("pl-waiting")) body.replaceChildren();
    if (!m.provider && !workers.length) {
      head.say("");
      rows(bands, [], x => x, () => null);
      if (!body.querySelector(".pl-scene")) body.replaceChildren(scene(art(), "No engine found yet", "Marshal works with Claude, Codex, Antigravity and OpenCode. As soon as it finds one of them on this computer, it stands here with what it can do."));
      return;
    }
    body.querySelector(".pl-scene")?.remove();
    const building = lanes.filter(l => !l.reviewing).length, reviewing = lanes.length - building;
    const here = workers.filter(w => standing(frame, w.provider, now).id !== "absent"), absent = workers.filter(w => !here.includes(w));
    const signin = here.filter(w => standing(frame, w.provider, now).id === "signin").map(w => engineName(w.provider));
    head.say([lanes.length ? [building && building + (building === 1 ? " builds" : " build"), reviewing && reviewing + (reviewing === 1 ? " reviews" : " review")].filter(Boolean).join(", ") + "." : "Nobody works right now.",
      signin.length ? signin.join(" and ") + (signin.length > 1 ? " need" : " needs") + " you to sign in." : ""].filter(Boolean).join(" "));

    const imports = caps().filter(c => c.op === "team/session.import.request");
    const pairs = [...(frame.lanes?.max ? [["Most workers at once", String(frame.lanes.max)]] : []), ...(ready.defaults || []).map(d => [words[d.name] || capital(d.name), capital(names(d.value))])];
    const list = [m.provider && {id: "marshal", name: "The Marshal", about: "It plans, gives the tasks away and answers you"},
      here.length && {id: "engines", name: "Its workers", about: "They build the tasks and review each other"},
      pairs.length && {id: "rules", name: "Who does what", about: ""},
      ready.checks?.length && {id: "checks", name: "Ready to work", about: ready.total ? ready.ready + " of " + ready.total + " in order" + (ready.checked ? ", looked at " + ago(ready.checked, now) : "") : ""},
      imports.length && {id: "earlier", name: "Earlier sessions", about: "Work you did with an engine before Marshal. It is read only after you allow it"}].filter(Boolean);
    rows(body, list, g => g.id, g => group(g.id, g.name, g.about), (box, g) => {
      say(box.querySelector("header p"), g.about);
      const host = box.lastChild;
      if (g.id === "marshal") rows(host, [m], () => "m", person, paintMarshal);
      if (g.id === "engines") {
        rows(host, [...here, ...(absent.length ? [{provider: "+absent"}] : [])], w => w.provider, w => w.provider === "+absent" ? make("p", "tv-absent") : person(), (one, w) => {
          if (w.provider === "+absent") say(one, "Not on this computer: " + absent.map(x => engineName(x.provider)).join(", ") + ".");
          else paintEngine(one, w);
        });
      }
      if (g.id === "rules") {
        paintPairs(host, pairs);
        if (!box.querySelector("header button")) box.firstChild.append(press("Change in Settings", () => board.show("settings"), "pl-word"));
      }
      if (g.id === "checks") paintChecks(host, ready.checks);
      if (g.id === "earlier") rows(host, imports, c => c.target.id, c => {
        const li = make("div", "tv-earlier"), text = make("div");
        text.append(make("b"), make("span"));
        li.append(make("i"), text, press("Read it", b => { const cap = caps().find(x => x.op === c.op && x.target.id === c.target.id); if (cap) send(cap, b); }, "pl-edge"));
        return li;
      }, (li, c) => {
        // The server does not say yet whose session it is; see "about".
        const a = c.about || {}, n = imports.indexOf(c) + 1, name = a.provider ? engineName(a.provider) + (a.sessions ? ": " + plural(a.sessions, "session") : "") : "Earlier session " + n;
        if (a.provider && !li.firstChild.className) li.firstChild.replaceWith(mark({provider: a.provider}));
        say(li.querySelector("b"), name);
        say(li.querySelector("span"), a.last ? "last used " + ago(a.last, now) : "found on this computer");
        li.lastChild.setAttribute("aria-label", "Read " + name);
      });
    });
  }
  paint();
  return {
    update(next, view) { frame = next; now = view?.now || board.now(); paint(); },
    open(provider) {
      if (!(frame?.workers || []).some(w => w.provider === provider)) return;
      open.add(provider);
      paint();
      body.querySelector('[data-key="' + provider + '"]')?.scrollIntoView({block: "center"});
    },
    dispose() { root.remove(); }
  };
}
