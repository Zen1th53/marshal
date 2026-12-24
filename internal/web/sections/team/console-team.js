// Team: the Marshal, the engines that work for it, how each stands and what it
// does now. An engine is looked at again, or signed in to, with one press.
// Limits have their own view.
import {make, press, drawing, capital, span, moment, mark, heading, rows, scene, waiting} from "./console-places.js";
import {engineName, modelName, levelName} from "./console-engines.js";
import {plain} from "./console-activity.js";

const known = n => Number.isFinite(n) && n >= 0;
const art = () => drawing("0 0 420 130", ["M186 30h48v48h-48z", "M36 82h38v38H36z", "M136 82h38v38h-38z", "M246 82h38v38h-38z", "M346 82h38v38h-38z", "M210 78v-0M186 54H55v28M155 82V66h31M234 66h31v16M234 54h131v28"], "pl-art");

// How an engine stands, in the words a person would use. An old reading is
// never called room.
export function standing(frame, provider, now) {
  const w = (frame.workers || []).find(x => x.provider === provider) || {}, mine = (frame.limits || []).filter(q => q.provider === provider);
  const q = mine.find(x => x.dispatch) || mine[0], sign = w.facts?.signIn;
  if (w.installed === false) return {id: "absent", text: "Not installed"};
  // An engine whose sign-in nobody could find out is not called signed out.
  if (sign === "not signed in" && !(q?.rows || []).length) return {id: "signin", text: "Needs you to sign in"};
  if (w.reason) return {id: "low", text: "Cannot be used now"};
  if (!q) return {id: "ready", text: sign === "unknown" ? "Not checked yet" : "Ready"};
  const row = (q.rows || []).filter(r => !r.otherModel && known(r.percentLeft)).sort((a, b) => Number(!!b.drives) - Number(!!a.drives) || a.percentLeft - b.percentLeft)[0];
  const left = row && !(Date.parse(row.resetsAt) <= now) && !q.stale && !q.err ? Math.round(row.percentLeft) : null;
  const back = Date.parse(q.room?.returnsAt || row?.resetsAt);
  if (q.room?.state === "limited" || q.state === "out" || left === 0) return {id: "out", text: "At its limit" + (back > now ? ", back in " + span((back - now) / 1000) : ""), left: 0};
  return {id: left !== null && left < 20 ? "low" : "ready", text: left !== null && left < 20 ? "Runs low" : "Ready", left};
}

export function mountConsoleView(slot, board) {
  const root = make("div", "cv pl-root tv-root");
  slot.append(root);
  const head = heading(root, "Team"), bands = make("div"), body = make("div", "tv-body"), extra = make("section", "tv-more");
  root.append(bands, body, extra);
  const open = new Set();
  let frame, now = board.now();

  const team = () => frame?.places?.team || {};
  const does = (action, w, more) => button => board.press(button, "team", action, {engine: w.provider, ...more});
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
      const what = li.children[1];
      li.dataset.state = l.stale ? "quiet" : l.reviewing ? "review" : "build";
      const name = plain(l.task || ""), key = l.reviewing + name;
      if (what.dataset.key !== key) {
        what.dataset.key = key;
        what.replaceChildren(document.createTextNode(l.reviewing ? "Reviews " : "Builds "),
          press(name, () => board.show("tasks", l.run || ""), "pl-word", {"aria-label": "Open the task " + name}));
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
    say(box.querySelector(".tv-note"), [m.doing && capital(plain(m.doing)) + ".", m.inputKnown && !m.inputClear ? "Its own message box holds words you have not sent; what you send here waits for them." : "", bound ? "" : "It connects with your next message."].filter(Boolean).join(" "));
    const acts = box.querySelector(".tv-acts");
    if (!acts.firstChild) acts.append(press("Talk to it", () => board.show("chat")));
  }

  function facts(w, q) {
    const f = w.facts || {};
    return [
      ["Program", [f.installation || "not known", f.version].filter(Boolean).join(" · ")],
      ...(f.adapter ? [["Connection to Marshal", f.adapter]] : []),
      ["Sign-in", [!f.signIn || f.signIn === "unknown" ? "not known" : f.signIn, f.account].filter(Boolean).join(" · ")],
      ["Limits", q?.err ? "the last reading failed" : q?.stale ? "the reading is old" : q?.rows?.some(r => known(r.percentLeft)) ? "can be read" : "not read yet"],
      ["Checked by Marshal", moment(f.verifiedAt) || "not yet"]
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
    const why = w.reason;
    say(box.querySelector(".tv-note"), w.signing ? "Finish the sign-in in the browser page that has opened." : why ? capital(plain(why)) + (/[.!?]$/.test(why) ? "" : ".") :
      st.id === "signin" ? "It gets no task until you sign in to it once." : lanes.length || st.id === "out" ? "" : "Free for a task.");
    // Every way to sign in is a button of its own, in the words of the engine.
    const can = team().can || {}, ways = st.id === "signin" && can.signin && w.ways || [], web = /^https?:\/\//.test(w.button?.address || "") && w.button.title && !ways.length && w.button;
    const list = [...(w.signing ? [{id: "stop", name: "Stop the sign-in"}] : ways.map((way, i) => ({id: "way " + way.id, way, name: way.name, cls: i ? "pl-edge" : "pl-main"}))),
      web && {id: "web " + web.address, web}, can.check && !w.signing && {id: "check", name: "Check it again"}, {id: "facts", name: "Details"}].filter(Boolean);
    rows(box.querySelector(".tv-acts"), list, d => d.id, d => d.web ? make("a", "pl-edge", d.web.title, {href: d.web.address, target: "_blank", rel: "noreferrer noopener"}) :
      d.id === "facts" ? press(d.name, () => {
        open[open.has(w.provider) ? "delete" : "add"](w.provider);
        paint();
      }) : press(d.name, d.way ? does("signin", w, {way: d.way.id}) : does(d.id, w), d.cls, {"aria-label": d.name + ": " + engineName(w.provider), ...(d.way?.about ? {title: d.way.about} : {})}),
    (b, d) => {
      if (d.id === "facts") b.setAttribute("aria-expanded", String(open.has(w.provider)));
      if (d.id === "check") {
        b.disabled = !!w.checking;
        say(b, w.checking ? "Looking…" : d.name);
      }
    });
    let more = box.querySelector(".tv-facts");
    if (!open.has(w.provider)) return more?.remove();
    if (!more) box.append(more = make("dl", "tv-facts pl-new"));
    const list2 = facts(w, q), key = JSON.stringify(list2);
    if (more.dataset.key !== key) { more.dataset.key = key; more.replaceChildren(...list2.flatMap(([a, b]) => [make("dt", "", a), make("dd", "", b)])); }
  }

  // The skills are read from the disk, so only a press asks for them.
  let skills = null;
  const whose = s => s.whose === "plug-in" ? "from the plug-in " + (s.plugin || "") : s.whose === "project" ? "of this project" : "yours";
  function paintSkills() {
    extra.hidden = !team().can?.skills;
    const key = JSON.stringify(skills);
    if (extra.dataset.key === key) return;
    extra.dataset.key = key;
    if (!skills) return extra.replaceChildren(press("Show the skills of the engines", () => board.get("/api/places/team?what=skills").then(r => {
      if (r.d?.status !== "done") return board.feedback("bad", r.d?.text || "This could not be read.");
      skills = r.d.skills;
      paintSkills();
    }, () => board.feedback("bad", "Marshal is not answering."))));
    const list = make("ul", "tv-skills");
    for (const s of skills) {
      const row = make("li");
      row.append(make("b", "", s.name), make("span", "", [engineName(s.engine), whose(s)].join(" · ")), make("p", "", s.about));
      list.append(row);
    }
    extra.replaceChildren(make("h2", "", "Skills"), make("p", "tv-absent", skills.length ? "Each engine loads its own by itself when a task needs it." : "The engines have no skills here."), list,
      press("Hide", () => { skills = null; paintSkills(); }));
  }

  function paint() {
    if (!frame) { body.replaceChildren(waiting("line", 4)); return; }
    const m = frame.marshal || {}, workers = frame.workers || [], lanes = frame.lanes?.items || [];
    if (body.firstElementChild?.classList.contains("pl-waiting")) body.replaceChildren();
    if (!m.provider && !workers.length) {
      head.say("");
      rows(bands, [], x => x, () => null);
      if (!body.querySelector(".pl-scene")) body.replaceChildren(scene(art(), "No engine found yet", "Marshal works with Claude, Codex and Antigravity. As soon as it finds one of them on this computer, it stands here with what it can do."));
      return;
    }
    body.querySelector(".pl-scene")?.remove();
    const building = lanes.filter(l => !l.reviewing).length, reviewing = lanes.length - building;
    const here = workers.filter(w => standing(frame, w.provider, now).id !== "absent"), absent = workers.filter(w => !here.includes(w));
    const signin = here.filter(w => standing(frame, w.provider, now).id === "signin").map(w => engineName(w.provider));
    head.say([lanes.length ? [building && building + (building === 1 ? " builds" : " build"), reviewing && reviewing + (reviewing === 1 ? " reviews" : " review")].filter(Boolean).join(", ") + "." : "Nobody works right now.",
      signin.length ? signin.join(" and ") + (signin.length > 1 ? " need" : " needs") + " you to sign in." : ""].filter(Boolean).join(" "));

    paintSkills();
    const list = [m.provider && {id: "marshal", name: "The Marshal", about: "It plans, gives the tasks away and answers you"},
      here.length && {id: "engines", name: "Its workers", about: "They build the tasks and review each other"}
    ].filter(Boolean);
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
