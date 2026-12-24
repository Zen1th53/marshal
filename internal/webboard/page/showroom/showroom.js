// The showroom: the Board's real page without Marshal. This file stands in for
// the Board's server and plays recorded frames. Only the folder written by
// tools/showroom-export.sh loads it, before app.js. The product never does.
// README.md beside it says how to add a state.
(function () {
  "use strict";
  const scenes = new Map(globalThis.showroomScenes.map(scene => [scene.id, scene]));

  // What follows an answer. The first line that fits counts: the scene on
  // screen ("" is any), what was done, and the scene that then plays.
  const follows = [
    // The cards. "card-*" is any of them.
    ["card-delivery", "decide:from-you.decide/defer", "card-delivery-aside"],
    ["card-delivery-aside", "decide:delivery.show", "card-delivery"],
    ["card-old-workers", "decide:old-workers.list", "card-old-workers-list"],
    ["card-old-workers-list", "decide:old-workers.list", "card-old-workers"],
    ["card-guard", "decide:card.choose/guard:u", "card-guard-undo"],
    ["card-guard-undo", "decide:card.choose/guard:n", "card-guard"],
    ["card-many", "decide:card/open", "card-network"],
    ["card-final", "work:run/chat.send", "card-done"],
    ["card-architecture", "decide:architecture.open", ""],
    ["card-*", "decide:requirements.edit", ""], ["card-*", "decide:inbox.inspect", ""], ["card-*", "decide:pause/details", ""],
    ["card-*", "decide:card/dismiss", ""], ["card-*", "work:run/plan.comment", ""], ["card-*", "work:run/chat.send", ""],
    ["card-*", "decide:", "card-done"], ["card-*", "work:", "card-done"],
    ["answer", "say", "permission"],
    ["", "say", "answer"],
    ["", "decide:from-you.decide/allow", "allowed"],
    ["", "decide:from-you.decide/deny", "denied"],
    ["", "decide:card.choose/", "worker"],
    ["", "work:manual/merge", "merged"],
    ["", "work:manual/architecture", "arch-drawing"],
    ["", "work:manual/goal", "plan-steps"],
    ["plan-steps", "work:manual/plan", "answer"], ["", "work:manual/tasks", "plan-ready"], ["", "work:manual/use-plan", "work-two"],
    ["", "work:task/return", "worker"],
    ["", "set:work-mode/manual", "open"]
  ];

  // The models of every engine, shaped as settings.engines of the frame.
  const list = (...rows) => ({options: rows.map(([id, name, meaning]) => ({id, name, meaning: meaning || ""}))});
  const engines = {
    claude: {model: list(["opus", "Opus 5.6", "Deepest, for hard work"], ["fable", "Fable 5.2", "Finds bold ideas"], ["sonnet", "Sonnet 5.6", "Fast and balanced"], ["haiku", "Haiku 5.5", "Quick small jobs"]),
      level: list(["low", "low"], ["medium", "medium"], ["high", "high"], ["max", "max"])},
    codex: {model: list(["gpt-6.3-astra", "GPT-6.3 Astra", "Builds large changes"], ["gpt-6-sol", "GPT-6 Sol", "Everyday building"]),
      level: list(["low", "low"], ["medium", "medium"], ["high", "high"], ["xhigh", "xhigh"])},
    agy: {model: list(["gemini-4-neon", "Gemini 4 Neon", "Reads very long files"], ["gemini-3.8-pro", "Gemini 3.8 Pro", "Broad knowledge"]),
      level: list(["low", "low"], ["medium", "medium"], ["high", "high"])},
    opencode: {model: list(["glm-5.2", "GLM 5.2", "Open model, steady"], ["kimi-k3", "Kimi K3", "Open model, long tasks"]), level: list()}
  };

  // ---- the frame on screen
  let scene, frame, step = 0, timers = [], speed = 1, ended = true, down = false;
  let jump = 0;                 // a new conversation for the page at every jump
  const picked = {};            // model, level and mode, as chosen here
  let display = null;           // the Console's own preference, as saved here
  const prompts = new Map();    // the recorded words of a message: the typed ones
  const gone = new Set();       // waiting messages that were removed
  let stopped = "";             // the turn that was stopped here
  let began = {};               // the turn that runs, and the start its clock shows
  const receipts = new Map();
  const streams = new Set();
  const moment = /"(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?Z)"/g;

  function shown() {
    const f = JSON.parse(JSON.stringify(frame));
    const talk = f.conversation, turns = f.thread?.turns || [];
    if (f.settings) f.settings.engines ||= engines;
    if (talk) {
      talk.id += "-" + jump;
      if (talk.queue) talk.queue = talk.queue.filter(m => !gone.has(m.id));
      if (picked.provider && talk.facts) {
        const theirs = engines[picked.provider];
        f.marshal.provider = talk.facts.provider = picked.provider;
        for (const kind of ["model", "level"]) talk.facts[kind] = {...talk.facts[kind], options: theirs[kind].options};
      }
      for (const kind of ["model", "level", "mode"]) {
        if (picked[kind] && talk.facts?.[kind]) Object.assign(talk.facts[kind], {current: picked[kind], chosenBy: "owner"});
      }
      if (picked.model) f.marshal.model = talk.facts.model.options.find(o => o.id === picked.model).name.toLowerCase().replace(" ", "-");
      if (picked.level) f.marshal.effort = picked.level;
    }
    for (const turn of turns) if (prompts.has(turn.prompt)) turn.prompt = prompts.get(turn.prompt);
    const last = turns.at(-1);
    if (stopped && last?.id === stopped) {
      Object.assign(last, {state: "interrupted", cut: "Stopped by you"});
      for (const b of last.blocks) if (["running", "streaming"].includes(b.state)) b.state = "interrupted";
      if (talk?.facts) talk.facts.turn = null;
    }
    if (display && f.settingsActions?.console) Object.assign(f.settingsActions.console, display);
    // The recorded clock is moved to this device's.
    const off = Date.now() - Date.parse(scene.base) - scene.steps[step].at;
    const here = at => new Date(Date.parse(at) + off).toISOString();
    // One turn goes through several scenes: its clock keeps the start it had.
    const start = last?.state === "running" && last.startedAt;
    if (start && began.turn !== last.id) began = {turn: last.id, at: here(start)};
    return JSON.stringify(f).replace(moment, (_, at) => '"' + (at === start ? began.at : here(at)) + '"');
  }
  function send() {
    const event = new TextEncoder().encode("event: board\ndata: " + shown() + "\n\n");
    for (const stream of streams) stream.enqueue(event);
    paint();
  }
  function advance(to) {
    for (; step < to; step++) Object.assign(frame, scene.steps[step + 1].frame);
  }

  function clear() { timers.forEach(clearTimeout); timers = []; ended = true; }
  function start(id) {
    clear();
    scene = scenes.get(id);
    step = 0;
    frame = {...scene.steps[0].frame};
    stopped = "";
    // Which step begins the talk again from an empty conversation.
    if (!(frame.thread?.turns || []).length) prompts.clear();
    openView();
  }
  // A scene that names a view opens the page on it.
  let viewOpen = false;
  function openView() {
    if (viewOpen === null) { viewOpen = true; return; } // The page is there already.
    if (!scene.view && !viewOpen) return;
    viewOpen = !!scene.view;
    location.hash = "#console/" + (scene.view || "chat");
  }
  // The scenes stand apart, but the page is one: a section opened from the M
  // shows its own recorded work, and the conversation comes back as it was left.
  const homes = {tasks: "tasks", reviews: "reviews", architecture: "arch-accepted", limits: "limits", logs: "logs", host: "host", settings: "settings",
    memory: "memory", team: "team", activity: "activity", report: "report"};
  const theirs = {"first-signed-out": {limits: "limits-signed-out"}, "card-architecture": {architecture: "arch-waits"}};
  let talk = null;
  function visit(view) {
    const home = theirs[scene.id]?.[view] || homes[view];
    if (!view || view === (scene.view || "chat")) return;
    if (view === "chat") {
      clear();
      viewOpen = false;
      ({scene, step, frame, stopped, began} = talk || {scene: scenes.get("open"), step: 0, frame: {...scenes.get("open").steps[0].frame}, stopped: "", began: {}});
      talk = null;
      advance(scene.steps.length - 1);
      send();
    } else if (scenes.has(home)) {
      if (!scene.view) talk = {scene, step, frame, stopped, began};
      viewOpen = null;
      play(home);
      send();
    }
  }
  // The page keeps the section in the browser's history, not in its address.
  const push = history.pushState;
  history.pushState = function (state, ...rest) { push.call(this, state, ...rest); visit(state?.consoleView); };
  // The entry the page began with names no view: it is the conversation.
  window.addEventListener("popstate", event => visit(event.state?.consoleView || (!/#console\/./.test(location.hash) && "chat")));
  // A card's link opens a section by its address.
  window.addEventListener("hashchange", event => visit(/#console\/([a-z]+)$/.exec(event.newURL)?.[1]));
  // show puts the last step of a scene on the screen, at once.
  function show(id, at = Infinity) {
    jump++;
    began = {};
    gone.clear();
    start(id);
    advance(Math.min(at, scene.steps.length - 1));
    connect(true);
    send();
  }
  function play(id, fresh) {
    if (fresh) { jump++; gone.clear(); }
    start(id);
    connect(true);
    if (fresh || scene.steps.length === 1) send();
    ended = scene.steps.length === 1;
    // What the scene before left on the screen stays until the first change.
    scene.steps.slice(1).forEach((s, i, all) => timers.push(setTimeout(() => {
      advance(i + 1);
      ended = i === all.length - 1;
      send();
    }, (s.at + (fresh ? 500 : 0)) / speed)));
    paint();
  }
  function follow(what) {
    const next = follows.find(([from, did]) => (!from || from === scene.id || from === "card-*" && scene.id.startsWith("card-")) && what.startsWith(did));
    if (next?.[2]) play(next[2]);
    return !!next;
  }
  function said(text) {
    const next = follows.find(([from, did]) => (!from || from === scene.id) && did === "say")[2];
    const first = scenes.get(next).steps.find(s => s.frame.thread)?.frame.thread;
    const recorded = scenes.get(next).steps.flatMap(s => s.frame.thread?.turns || []).at(-1)?.prompt || first?.turns.at(-1)?.prompt;
    const fresh = !(scenes.get(next).steps[0].frame.thread?.turns || []).length && (frame.thread?.turns || []).length > 0;
    play(next, fresh);
    if (recorded) prompts.set(recorded, text);
  }

  // ---- What a view reads, and its review
  let review = null;            // the review page's own state, after an answer
  function read(at) {
    if (at.pathname.startsWith("/api/memory")) return memory(at);
    const kept = scene.reads?.[at.pathname + at.search] || scene.reads?.[at.pathname];
    if (!kept) return null;
    let body = kept.body;
    if (at.pathname === "/api/architecture/review") body = {...body, url: reviewURL(body.url), state: reviewState()};
    return new Promise(done => setTimeout(() => done(json(body, kept.code)), 90));
  }
  // The memory of a scene: what is answered in it changes it. A code of 0
  // is an answer that never comes.
  let kept = null;
  const memoryPath = "/api/memory?view=all&limit=50";
  function memory(at) {
    const all = scene.reads?.[memoryPath];
    if (!all) return null;
    if (!all.code) return new Promise(() => {});
    if (all.code !== 200) return soon(all.body, all.code, 200);
    if (kept?.scene !== scene.id) kept = {scene: scene.id, counts: all.body.counts, records: JSON.parse(JSON.stringify((all.body.entries || []).map(e => scene.reads["/api/memory/record?id=" + e.id].body)))};
    if (at.pathname.endsWith("/record")) {
      const one = kept.records.find(r => r.id === at.searchParams.get("id"));
      return one ? soon(one, 200, 110) : soon({}, 404);
    }
    const q = name => at.searchParams.get(name) || "", used = r => ["candidate", "durable", "verified"].includes(r.lifecycle), mine = r => r.authority === "operator";
    const inView = {active: used, candidate: r => r.lifecycle === "candidate", awaiting: r => used(r) && r.lifecycle !== "candidate" && !mine(r), confirmed: r => used(r) && r.lifecycle !== "candidate" && mine(r), all: () => true};
    const live = kept.records.filter(used), by = {};
    for (const r of live) by[r.category] = (by[r.category] || 0) + 1;
    const entries = kept.records.filter(r => inView[q("view")](r) && (!q("category") || r.category === q("category")) && (r.title + " " + r.body).toLowerCase().includes(q("q").toLowerCase()));
    const mandatory = live.filter(r => r.mandatory).length, cap = kept.counts.mandatory.recordCap;
    return soon({entries, counts: {...kept.counts, total: kept.records.length, by_category: by, candidates: live.filter(inView.candidate).length, awaiting_confirmation: live.filter(inView.awaiting).length,
      confirmed: live.filter(inView.confirmed).length, mandatory: {...kept.counts.mandatory, records: mandatory, percent: Math.round(mandatory * 100 / cap)}}}, 200, 130);
  }
  function memoryDid(op, p) {
    const r = kept?.records.find(x => x.id === p.key);
    if (!r) return "Done.";
    const now = new Date().toISOString();
    const own = x => Object.assign(x, {lifecycle: "durable", authority: "operator", confirmedBy: "owner", updatedAt: now, actions: ["edit", "tombstone"], mandatory: ["decision", "requirement", "preference"].includes(x.category), revision: x.revision + 1});
    if (op === "memory/confirm") { if (p.category) r.category = p.category; own(r); return "Kept. Every worker knows it from now on."; }
    if (op === "memory/edit") {
      const next = JSON.parse(JSON.stringify(r));
      const id = "MEM-TASKLIST-" + (Math.max(...kept.records.map(x => +x.id.split("-").at(-1))) + 1);
      Object.assign(next, {id, title: p.title, body: p.body, snippet: p.body, category: p.category || r.category, supersedes: [r.id], observedAt: now, createdAt: now, sourceKind: "owner", provider: "", sourceReference: ""});
      kept.records.splice(kept.records.indexOf(r), 0, own(next));
      Object.assign(r, {lifecycle: "superseded", supersededBy: [id], actions: [], mandatory: false, updatedAt: now});
      return "Saved in your words.";
    }
    Object.assign(r, {lifecycle: op === "memory/reject" ? "rejected" : "tombstoned", tombstoneReason: p.reason || "", actions: [], mandatory: false, updatedAt: now});
    return op === "memory/reject" ? "Not kept." : "Forgotten.";
  }
  const reviewURL = url => url.replace(/:\d+\//, ":" + (20000 + [...scenes.keys()].indexOf(scene.id)) + "/");
  function reviewState() {
    if (review?.scene !== scene.id) review = {scene: scene.id, state: JSON.parse(JSON.stringify(scene.review["/api/review"]))};
    return review.state;
  }
  // One request on the review, as the review keeps it. The answer is of the
  // showroom and says so. TEMP WEBARCH3
  let requests = 0;
  function reviewAsked(state, asked) {
    const find = id => state.comments.find(c => c.id === id);
    if (asked.action === "builder") {
      state.builders = {...state.builders};
      if (asked.builder === "auto") delete state.builders[asked.component_id];
      else state.builders[asked.component_id] = asked.builder;
      return json(state);
    }
    if (asked.action === "withdraw") {
      for (let c = find(asked.request_id); c && !c.resolved; c = find(c.followup_to)) Object.assign(c, {resolved: true, withdrawn: true});
      return json(state);
    }
    const again = asked.action === "retry" && find(asked.request_id);
    const next = again ? {...again} : {target: asked.target, request_type: asked.request_type, comment: asked.comment, ...(asked.followup_to ? {followup_to: asked.followup_to} : {}),
      ...(asked.derived ? {derived: {part: asked.derived.part, dir: asked.derived.dir, elements: asked.derived.items.map(i => ({...i, name: asked.derived.name || i.path.split("/").at(-1)}))}} : {})};
    for (const key of ["withdrawn", "superseded_by", "error", "reply", "questions"]) delete next[key];
    Object.assign(next, {id: "synthetic-request-" + ++requests, status: "running", resolved: false, revision: state.revision, digest: state.digest});
    if (again) Object.assign(again, {resolved: true, superseded_by: next.id});
    if (next.request_type === "change" && !next.derived) state.approved = false;
    state.comments = [...state.comments, next];
    setTimeout(() => {
      if (next.withdrawn) return;
      Object.assign(next, {status: "answered", resolved: true, reply: "This is the showroom: no Marshal reads here. In Marshal its answer comes in this place" + (next.request_type === "change" ? ", with a new drawing." : ".")});
      for (let c = find(next.followup_to); c; c = find(c.followup_to)) c.resolved = true;
    }, 2600);
    return json(state);
  }
  // The Board's own address of the review. TEMP WEBARCH3
  const doorPath = "/api/architecture/review/";
  function reviewDoor(at, options) {
    if (!frame.review?.key || !scene.review) return soon({error: "No architecture review is open."}, 404);
    const name = at.pathname.slice(doorPath.length);
    if (name === "act") return new Promise(done => setTimeout(() => done(showroomReview.read("/api/review", options)), 240));
    at.searchParams.delete("key");
    const kept = scene.review["/api/" + name + at.search];
    return soon(kept || {error: name === "codeview" ? "This part has no code yet." : "Not recorded."}, kept ? 200 : 404, name === "codeview" ? 420 : 60);
  }
  // The review page is Marshal's own, running in a frame without its server.
  globalThis.showroomReview = {
    read(path, options) {
      if (path === "/api/review") {
        const state = reviewState();
        if (options?.body) {
          const asked = JSON.parse(options.body);
          if (asked.action !== "approve") return reviewAsked(state, asked);
          state.approved = true;
          setTimeout(() => {
            frame.decision = null;
            frame.architecture = {...frame.architecture, accepted: true};
            Object.assign(frame.nowLine, {fromYou: "nothing", fromYouOk: true});
            send();
          }, 500);
        }
        return json(state);
      }
      const kept = scene.review?.[path];
      return kept ? json(kept) : json({error: "Not recorded."}, 404);
    },
    said(frameWindow, origin, data) {
      window.dispatchEvent(Object.assign(new Event("message"), {data, source: frameWindow, origin}));
    }
  };
  const setAttribute = Element.prototype.setAttribute;
  Element.prototype.setAttribute = function (name, value) {
    if (this.tagName !== "IFRAME" || name !== "src" || !/^http:\/\/127\.0\.0\.1:/.test(value)) return setAttribute.call(this, name, value);
    const at = new URL(value), origin = JSON.stringify(at.origin), board = JSON.stringify("http://127.0.0.1:8765");
    const search = "?layout=classic&boardOrigin=" + encodeURIComponent("http://127.0.0.1:8765");
    const start = `<script>
      const showParent = {postMessage(data) { parent.showroomReview.said(window, ${origin}, data); }};
      const showLocation = {search: ${JSON.stringify(search)}, hash: ""};
      window.fetch = (path, options) => Promise.resolve(parent.showroomReview.read(path, options));
      window.postMessage = data => setTimeout(() => window.dispatchEvent(Object.assign(new Event("message"), {data, source: showParent, origin: ${board}})), 0);
    <\/script>`;
    this.srcdoc = globalThis.showroomReviewPage.replace("__REVIEW_TOKEN__", '"showroom"')
      .replace(/history\.replaceState\(null,'','\/'\+\(globalThis\.location\?\.hash\|\|''\)\);/, "")
      .replaceAll("globalThis.location", "showLocation")
      .replaceAll("globalThis.parent.postMessage", "showParent.postMessage")
      .replaceAll("event.source!==globalThis.parent", "event.source!==showParent")
      .replace("<script>", () => start + "<script>");
  };

  // the report form. What looks private is taken out, as the server
  // does it, and a token is good for one press.
  let letter = null;
  function reportPreview(body) {
    if (scene.id === "report-failed") return soon({text: "The report could not be prepared. Try it again in a moment."}, 503, 700);
    const removed = {secrets: 0, paths: 0, names: 0};
    const clean = text => text.replace(/\b(?:sk|ghp|xox\w)[-_][\w-]{8,}/g, () => { removed.secrets++; return "<secret>"; })
      .replace(/(?:\/Users|\/home)\/[^\s"':]+/g, () => { removed.paths++; return "<path>"; }).replace(/[\w.]+@[\w.]+\w/g, () => { removed.names++; return "<name>"; });
    const id = "MR-" + Array.from({length: 8}, () => "ABCDEFGHJKLMNPQRSTUVWXYZ"[Math.floor(Math.random() * 24)]).join("");
    const words = {id, summary: clean(body.summary), details: clean(body.details), contact: body.contact, security: body.security, version: "1.1.0"};
    const report = body.attach ? scene.reads["/api/report"].body.text : "";
    letter = {token: "synthetic-token-" + Math.random(), id};
    return soon({token: letter.token, id, removed, notes: [], line: "", public: true, issue: body.security ? "" : "https://github.com/Zen1th53/marshal/issues/new?title=Problem",
      body: JSON.stringify({...words, report}),
      text: "Report id: " + id + "\nKind: manual · Marshal 1.1.0 (default) · darwin/arm64\nSecurity problem: " + (body.security ? "yes" : "no") + "\nSummary: " + words.summary + "\nContact: " + (words.contact || "(none)") +
        "\n\n----- details -----\n" + (words.details || "(none)") + "\n----- end of details -----\n\n" + (report ? "----- attached report -----\n" + report + "----- end of attached report -----\n" : "No generated report attached.\n")}, 200, 700);
  }
  function reportSend(body) {
    if (!letter || body.token !== letter.token) return soon({text: "Preview the report again, then press Submit."}, 409);
    const off = scene.id === "report-kept", id = letter.id;
    letter = null;
    const out = {id, state: off ? "saved" : "sent", queued: off, line: off ? "Saved on this computer, not sent (offline) — " + id : "Sent — " + id, at: new Date().toISOString()};
    scene.reads["/api/report/results"].body.results.unshift(out);
    return soon(out, 200, 800);
  }
  // What an action on an engine or an earlier session answers.
  function teamDid(op, id, value) {
    if (op.endsWith(".choose")) {
      if (op === "team/telemetry.choose") frame.ready.telemetryOn = value === "keep";
      else frame.settings.rows.find(r => r.key === "crash-reports").value = value;
      setTimeout(send, 90);
      return "Your choice is saved.";
    }
    const c = frame.settingsActions.capabilities.findIndex(x => x.op === op && x.target.id === id), name = {claude: "Claude", codex: "Codex", agy: "Antigravity"}[id] || id;
    if (op === "team/session.import.request" || op === "team/provider.route-around") { frame.settingsActions.capabilities.splice(c, 1); setTimeout(send, 90); }
    if (op === "team/tools.reconnect") {
      frame.settingsActions.capabilities.splice(c, 1);
      frame.system.mcpFailed = false;
      delete frame.system.mcpFailure;
      setTimeout(send, 90);
      return "Marshal's own tools are connected again.";
    }
    return {"team/provider.verify": name + " answered: it is signed in and ready.", "team/provider.route-around": "Its waiting tasks went to Claude.",
      "team/provider.signin.start": "To sign in to " + id + ", type  marshal " + id + " login  in a terminal in this project's folder. Marshal checks " + id + " again when it ends.",
      "team/session.import.request": "Asked for your permission to read it. Nothing was read yet."}[op] || "Done.";
  }

  // ---- the server's answers
  const json = (body, status = 200) => new Response(status === 204 ? null : JSON.stringify(body), {status, headers: {"Content-Type": "application/json"}});
  const soon = (body, status, ms = 60) => new Promise(done => setTimeout(() => done(json(body, status)), ms));
  const refused = text => soon({status: "refused", text}, 404);

  function events(signal) {
    if (down === "expired") return json({text: "The link has expired."}, 401);
    if (down) return Promise.reject(new TypeError("offline"));
    let stream;
    return new Response(new ReadableStream({
      start(c) {
        stream = c;
        streams.add(c);
        signal?.addEventListener("abort", () => { if (streams.delete(c)) c.error(new DOMException("closed", "AbortError")); });
        c.enqueue(new TextEncoder().encode("event: board\ndata: " + shown() + "\n\n"));
      },
      cancel() { streams.delete(stream); }
    }), {headers: {"Content-Type": "text/event-stream"}});
  }
  setInterval(() => { for (const s of streams) s.enqueue(new TextEncoder().encode(":\n\n")); }, 15000);
  // On This computer the gauges move, as the host's own events do.
  setInterval(() => {
    const v = scene.view === "host" && !down && frame.system;
    if (!v) return;
    const near = (key, by) => { if (v[key] >= 0) v[key] = Math.max(1, Math.min(99, v[key] + Math.round((Math.random() - .5) * by))); };
    near("cpuPct", 14); near("memPct", 3); near("tempC", 3);
    const {cpuPct, memPct, diskPct, tempC, memory, disk} = v;
    if (memory) memory.used = Math.round(memory.total * memPct / 100);
    const event = new TextEncoder().encode("event: vitals\ndata: " + JSON.stringify({cpuPct, memPct, diskPct, tempC, memory, disk}) + "\n\n");
    for (const s of streams) s.enqueue(event);
  }, 1500);
  function connect(on) {
    if (!!down === !on) return;
    down = !on;
    if (down) {
      for (const s of streams) s.close();
      streams.clear();
    } else document.getElementById("console-retry-now")?.click();
  }

  // The page loses Marshal, or its link is not taken any more.
  function lose(how) {
    clear();
    connect(false);
    if (how === "expired") down = how; // told by the page's next try, a second later
    paint();
  }

  // A scene of the Settings view keeps what is chosen in it.
  // A model and its effort are one choice there and two rows of the frame.
  function settingSet(key, value) {
    if (scene.view !== "settings") return false;
    const rows = frame.settings.rows, pair = /^(.*)-choice$/.exec(key);
    const put = (name, v) => {
      const row = rows.find(r => r.key === name);
      if (row) Object.assign(row, {value: v, effective: v || row.effective, next: v || row.next, source: "project"});
    };
    if (key === "setting-pin") {
      const row = rows.find(r => r.key === value.replace(/-choice$/, "-model"));
      if (row) row.source += value.endsWith("-choice") ? " · model: pinned: you set this value · effort: pinned: you set this value" : " · pinned: you set this value";
    } else if (key.endsWith("-adapter-version")) {
      const gone = value === "Remove";
      put(key, gone ? "not installed" : "0.119.2 on Node.js 24");
      frame.settingsActions.capabilities.find(c => c.op === "settings/set" && c.target.id === key).values = gone ? ["Download"] : ["Update now", "Remove"];
    } else if (pair) value.split(" ").forEach((v, i) => put(pair[1] + (i ? "-effort" : "-model"), v));
    else put(key, value);
    if (key === "marshal-engine") { put("marshal-model", ""); put("marshal-effort", ""); }
    frame.settings.revision++;
    for (const c of frame.settingsActions.capabilities) if (c.op === "settings/set") c.revision = frame.settings.revision;
    setTimeout(send, 90);
    return true;
  }

  // What the next answer of the server is, chosen in this panel. It holds for
  // one press.
  let answers = "";
  function other() {
    const how = answers;
    answers = "";
    if (answering) answering.value = "";
    if (how === "expired") { lose("expired"); return soon({status: "refused", text: ""}, 401, 200); }
    if (how === "changed") return soon({status: "stale", text: "This changed a moment ago. Look at it again."}, 409, 200);
    return soon({status: "refused", text: "Refused: the branch due-dates moved while you were reading. Nothing was changed."}, 200, 200);
  }
  function act(body) {
    if (answers && !body.preview && body.payload?.key !== "console-display") return other();
    if (body.preview) return soon({status: "preview", confirmation: "synthetic-confirmation"}, 200, 20);
    if (body.action === "say") { said(body.text); return soon({status: "sent", text: "Sent to the Marshal."}); }
    // A card's answer takes the time it takes, and some open a step of their own.
    if (body.action === "decide" && scene.id.startsWith("card-")) {
      if (body.choice === "inbox.return" && !body.confirmed) return soon({status: "done", confirm: {label: "Return", prompt: "Reason", text: true}}, 200, 200);
      const words = {"requirements.edit": "Sent to the Marshal. The line changes when it answers.",
        "inbox.inspect": "Asked by the worker of T01: tasks/v1 gets the field “due”, a date or nothing.",
        "pause/details": "429 rate_limit_error: This request would exceed the limit of your account.", "from-you.decide": "Done."}[body.choice] || "Done.";
      return new Promise(done => setTimeout(() => { follow("decide:" + body.choice + "/" + body.value); done(json({status: "done", text: words})); }, 320));
    }
    if (body.action === "decide") {
      follow("decide:" + body.choice + "/" + body.value);
      return soon({status: "done", text: "Done."});
    }
    if (body.action !== "cmd") return soon({status: "done", text: "Done."});
    if (body.op === "team/architecture.open" && scene.review) { // TEMP WEBARCH3
      frame.review = {key: scene.reads["/api/architecture/review"].body.key, readOnly: true};
      setTimeout(send, 120);
      return soon({requestId: body.requestId, status: "applied", text: "Opened."});
    }
    const key = body.payload?.key || body.target.id, value = body.payload?.value;
    if (key === "console-display") {
      display = {preference: JSON.parse(value).preference, revision: (frame.settingsActions.console?.revision || 0) + 1};
      send();
      // As the real server: the receipt names the revision it has written.
      const receipt = {requestId: body.requestId, status: "applied", result: "Saved.", revision: display.revision, effects: []};
      receipts.set(body.requestId, receipt);
      return soon(receipt, 200, 200);
    } else if (body.op.startsWith("team/") && !body.op.includes("architecture")) {
      const receipt = {requestId: body.requestId, status: "applied", result: teamDid(body.op, body.target.id, body.payload?.value), effects: []};
      receipts.set(body.requestId, receipt);
      return soon(receipt, 200, 260);
    } else if (body.op.startsWith("memory/")) {
      const receipt = {requestId: body.requestId, status: "applied", result: memoryDid(body.op, body.payload), effects: []};
      receipts.set(body.requestId, receipt);
      return soon(receipt, 200, 160);
    } else if (body.op === "settings/set" && settingSet(key, value)) {
      const receipt = {requestId: body.requestId, status: "applied", result: key === "setting-pin" ? "Pinned. Marshal will not change this setting." : "Saved.", revision: frame.settings.revision, effects: [key]};
      receipts.set(body.requestId, receipt);
      return soon(receipt, 200, 320);
    } else follow(body.op === "settings/set" ? "set:" + key + "/" + value : "work:" + body.op);
    const receipt = {requestId: body.requestId, status: "applied", result: "Done.", effects: []};
    receipts.set(body.requestId, receipt);
    return soon(receipt);
  }

  // What else a diff can be switched to, shaped as the Board answers a page.
  const patch = (file, line, rows) => "diff --git a/" + file + " b/" + file + "\nindex 1c40a9e..77be310 100644\n--- a/" + file + "\n+++ b/" + file + "\n@@ -" + line + ",3 +" + line + ",3 @@\n" + rows.join("\n") + "\n";
  const lines = Array.from({length: 2600}, (_, i) => (i % 9 ? " " : "+") + "  {\"id\": " + (i + 1) + ", \"title\": \"Task " + (i + 1) + "\"},");
  const changes = {
    tree: {text: "", note: "No changes."},
    branch: {text: patch("tasks/due.go", 12, [" \tif t.Done {", "-\t\treturn true", "+\t\treturn false", " \t}"]) + patch("web/index.html", 40, [" <li>", "+  <time></time>", " </li>"]), next: "synthetic-source-second"},
    second: {text: patch("testdata/tasks.json", 1, lines)},
    turn: {text: patch("web/tasks.css", 8, [" .late {", "-  color: red;", "+  color: var(--warn);", " }"]), note: "The diff is long; only its beginning is shown."},
    commit: {text: patch("cmd/add.go", 21, [" \tflags.Parse(args)", "+\tdue, err := parseDate(*date)", " \treturn add(title)"])}
  };

  const files = ["tasks/task.go", "tasks/task_test.go", "tasks/store.go", "tasks/due.go", "web/index.html", "web/tasks.css", "docs/testing.md", "go.mod"];
  function provider(body) {
    if (body.action === "here") return soon({status: "done", text: "", place: {folder: "tasklist", branch: "due-dates",
      names: ["goal", "marshal", "status", "board", "help"], commands: [
        {line: "/goal", hint: "<sentence>", meaning: "Say what this project should reach"},
        {line: "/marshal build", hint: "<task>", meaning: "Build a task", manual: true},
        {line: "/marshal status", hint: "", meaning: "Say where the work stands"}]}});
    if (body.action === "files") return soon({status: "done", text: "", files: files.filter(f => f.includes(body.text))});
    if (["model", "level", "mode"].includes(body.action)) {
      // The answer first, then the frame that shows it, as the Board does.
      setTimeout(() => {
        if (body.action === "model") {
          picked.provider = body.provider || picked.provider;
          const levels = picked.provider && engines[picked.provider].level.options;
          if (levels && !levels.some(o => o.id === picked.level)) picked.level = levels[Math.floor(levels.length / 2)]?.id;
        }
        picked[body.action] = body.value;
        send();
      }, 220);
      return soon({status: "done", text: "Done.", current: body.value}, 200, 200);
    }
    if (body.action === "stop") {
      setTimeout(() => {
        clear();
        stopped = frame.thread.turns.at(-1).id;
        send();
      }, 90);
      return soon({status: "done", text: "Stopped."}, 200, 80);
    }
    if (body.action === "send" || body.action === "command") said(body.text || "/" + body.value);
    return soon({status: "done", text: "Sent."});
  }
  // The conversations of the list. A name or a pin given here stays.
  const others = [
    {id: "synthetic-import", title: "Import tasks from a file", provider: "claude", ago: 26},
    {id: "synthetic-sharing", title: "Who may see a shared list?", provider: "codex", ago: 51},
    {id: "synthetic-first", title: "Read this project and explain it", provider: "claude", ago: 74},
    {id: "synthetic-own", title: "Plan the due dates", provider: "claude", own: true, ago: 80}
  ], own = {title: "Due dates for tasks"};
  const talks = () => [{...own, id: frame.conversation?.id + "-" + jump, provider: "claude", ago: 0, back: false}, ...others]
    .map(({ago, ...entry}) => ({...entry, updatedAt: new Date(Date.now() - ago * 3600e3).toISOString()}))
    .sort((a, b) => !!b.pinned - !!a.pinned);
  function conversation(body) {
    if (answers && !["sessions", "text", "earlier", "messages"].includes(body.action)) return other();
    const entry = others.find(o => o.id === body.target) || own;
    if (body.action === "rename") { entry.title = body.text; return soon({status: "done", text: "Renamed."}); }
    if (body.action === "pin" || body.action === "unpin") { entry.pinned = body.action === "pin"; return soon({status: "done", text: "Done."}); }
    if (body.action === "resume") { setTimeout(() => show("answer"), 120); return soon({status: "done", text: "Opened."}); }
    const waiting = (frame.conversation?.queue || []).find(m => m.id === body.message);
    if (body.action === "text") return soon({status: "done", text: "", message: waiting?.text, revision: waiting?.revision});
    if (body.action === "remove") { gone.add(body.message); send(); }
    if (body.action === "edit" && waiting) { waiting.text = body.text; send(); }
    if (body.action === "sessions") return soon({status: "done", text: "", sessions: talks()});
    if (body.action === "messages") return soon({status: "done", text: "", past: []});
    if (body.action === "earlier") return soon({status: "done", text: "", turns: scene.earlier || [], more: false}, 200, 400);
    return soon({status: "done", text: "Done."});
  }
  function workerOutput(q) {
    const [task, at] = (q.get("id") || q.get("task") + ":0").split(":");
    const lines = (scene.workers?.[task] || "").split("\n").filter(Boolean), n = +at;
    if (!lines.length) return refused("Nothing was kept of this worker.");
    // a worker whose lane is still there has not ended.
    const lives = (frame.lanes?.items || []).some(l => l.task.replace(/^review /, "").split(" ")[0] === task);
    return soon({entries: lines[n] ? [{lines: [lines[n]]}] : [], next: task + ":" + Math.min(n + 1, lines.length),
      ...(ended && !lives && n >= lines.length ? {ended: true, exitCode: 0} : {})});
  }

  const network = globalThis.fetch;
  globalThis.fetch = (path, options = {}) => {
    const at = new URL(path, "http://showroom");
    if (!at.pathname.startsWith("/api/")) return network(path, options);
    if (at.pathname === "/api/events") return Promise.resolve().then(() => events(options.signal));
    if (down) return Promise.reject(new TypeError("offline"));
    if (at.pathname.startsWith(doorPath)) return reviewDoor(at, options); // TEMP WEBARCH3
    const body = typeof options.body === "string" ? JSON.parse(options.body) : null;
    const kept = !body && read(at); 
    if (kept) return kept;
    switch (at.pathname) {
    case "/api/session": return soon({session: "synthetic-session"});
    case "/api/board": return soon(JSON.parse(shown()), 200, 10);
    case "/api/act": return act(body);
    case "/api/conversation": return conversation(body);
    case "/api/conversation/provider": return provider(body);
    case "/api/conversation/picture": return soon({status: "done", text: "", picture: "synthetic-picture"});
    case "/api/conversation/output": {
      const text = scene.outputs?.[at.searchParams.get("block")];
      return text === undefined ? refused("Nothing was kept.") : soon({text, cut: false}, 200, 120);
    }
    case "/api/details": return scene.details ? soon({...scene.details, scope: at.searchParams.get("run") || scene.details.scope}) : refused("No run is open.");
    case "/api/details/page": {
      // The switch in this panel also holds for a diff that is opened.
      if (answers) {
        const how = answers;
        answers = answering.value = "";
        return how === "changed" ? soon({status: "stale", text: ""}, 409, 200) : how === "expired" ? (lose("expired"), soon({}, 401, 200)) : refused("Nothing was kept.");
      }
      const page = at.searchParams.get("id") || "", other = page.startsWith("synthetic-source-") && changes[page.slice(17)];
      if (other) return soon(other, 200, 120);
      const kept = scene.diffs || [...scenes.values()].find(s => s.diffs)?.diffs || {}, text = Object.values(kept)[0];
      return text ? soon({text}) : refused("Nothing was kept.");
    }
    case "/api/report/preview": return reportPreview(body);
    case "/api/report/send": return reportSend(body);
    case "/api/worker-output": return workerOutput(at.searchParams);
    case "/api/diff-sources": return soon({sources: [["tree", "Working tree"], ["branch", "Branch due-dates against main"], ["turn", "Last turn"], ["commit", "4be1f0c27 Read a date from the command line"],
      ...["9d05a7f13 Sort the list by date", "2c77e01ab Keep old files readable", "b1f3390cd Test the last minute of a day", "77be3101f Start the task list"].map(label => ["commit", label])]
      .map(([id, label]) => ({id: "synthetic-source-" + id, label}))});
    }
    if (at.pathname.startsWith("/api/act/receipts/")) {
      const receipt = receipts.get(at.pathname.split("/").at(-1));
      return receipt ? soon(receipt) : Promise.resolve(json(null, 204));
    }
    return refused("The showroom has no answer for this.");
  };
  try { sessionStorage.setItem("marshal-board-session", "synthetic-session"); } catch { /* in memory only */ }

  // ---- the page's modules. A page opened as a file cannot import any, so the
  // export wraps each one in a function.
  const loaded = new Map();
  globalThis.showroomModule = name => {
    name = name.replace(/^.*\/|\?.*$/g, "");
    if (!loaded.has(name)) {
      const out = {};
      loaded.set(name, out);
      globalThis.showroomModules[name](out);
    }
    return loaded.get(name);
  };
  globalThis.showroomImport = async name => globalThis.showroomModule(name);

  // ---- the switcher in the corner, apart from the page's own styles
  let label, picker, replay, tempo, box, answering;
  function paint() {
    if (!label) return;
    label.textContent = scene.title + (ended ? "" : " …");
    picker.value = down === "expired" ? "expired" : down ? "offline" : "";
  }
  function build() {
    const host = document.createElement("div");
    const root = host.attachShadow({mode: "open"});
    root.innerHTML = `<style>
      :host { position:fixed; top:8px; left:8px; z-index:2147483647; font:12px/1.4 -apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif; }
      details { color:#dfe5ec; background:#24272e; border:1px solid #646973; border-radius:8px; box-shadow:0 8px 24px rgb(0 0 0 / .35); }
      summary { padding:6px 10px; cursor:pointer; list-style:none; max-width:min(260px,60vw); white-space:nowrap; overflow:hidden; text-overflow:ellipsis; }
      summary::before { content:"Showroom · "; color:#9ba0aa; }
      summary::-webkit-details-marker { display:none; }
      .in { display:grid; gap:6px; padding:0 10px 10px; width:230px; }
      select, button { font:inherit; color:inherit; background:#111318; border:1px solid #646973; border-radius:6px; padding:6px; min-height:30px; }
      button { cursor:pointer; } .row { display:flex; gap:6px; } .row > * { flex:1; }
      :focus-visible { outline:2px solid #41b8ee; outline-offset:1px; }
      p { margin:0; color:#9ba0aa; }
      /* On a phone it waits as a tab at the edge, clear of the page's words. */
      @media (max-width:719px) {
        :host { top:38%; left:0; }
        details { border-left:0; border-radius:0 8px 8px 0; }
        details:not([open]) summary { width:13px; height:44px; padding:0; font-size:0; line-height:44px; text-align:center; opacity:.8; }
        details:not([open]) summary::before { content:"›"; font-size:18px; }
        summary { padding-block:12px; } select, button { min-height:44px; font-size:16px; }
        .in { width:min(270px,78vw); }
      }
    </style><details><summary></summary><div class="in">
      <select id="show" aria-label="Show a state"></select>
      <select id="play" aria-label="Play a sequence"></select>
      <div class="row"><button type="button" id="again">Play again</button><select id="tempo" aria-label="Speed">
        <option value="1">1×</option><option value="0.5">½×</option><option value="0.25">¼×</option></select></div>
      <select id="answers" aria-label="The next answer is">
        <option value="">The next answer: taken</option><option value="refused">The next answer: refused</option>
        <option value="changed">The next answer: it changed meanwhile</option><option value="expired">The next answer: the link expired</option></select>
      <button type="button" id="living"></button>
      <p>Or use the page: send a message, answer the card, change the model.</p></div></details>`;
    box = root.querySelector("details");
    label = root.querySelector("summary");
    picker = root.getElementById("show");
    replay = root.getElementById("play");
    tempo = root.getElementById("tempo");
    answering = root.getElementById("answers");
    answering.onchange = () => { answers = answering.value; };
    const option = (into, value, text) => { const o = document.createElement("option"); o.value = value; o.textContent = text; into.append(o); };
    option(picker, "", "Show a state…");
    option(replay, "", "Play a sequence…");
    const groups = new Map();
    const group = name => {
      if (!groups.has(name)) {
        const g = document.createElement("optgroup");
        g.label = name;
        picker.append(g);
        groups.set(name, g);
      }
      return groups.get(name);
    };
    for (const s of scenes.values()) {
      option(group(s.group), s.id, s.title);
      if (s.steps.length > 1) option(replay, s.id, s.title);
    }
    option(group("States"), "offline", "The connection is lost");
    option(group("States"), "expired", "The link has expired");
    option(group("States"), "away", "You come back to the page");
    picker.onchange = () => { if (["offline", "expired"].includes(picker.value)) lose(picker.value); else if (picker.value === "away") away(); else if (picker.value) show(picker.value); };
    replay.onchange = () => { if (replay.value) play(replay.value, true); replay.value = ""; };
    // A choice for the owner to compare, kept in the address.
    const variant = (id, key, value, on, off) => {
      const button = root.getElementById(id), now = wish.get(key) === value;
      button.textContent = now ? off : on;
      button.onclick = () => {
        const to = new URLSearchParams(location.search);
        if (now) to.delete(key); else to.set(key, value);
        location.search = to;
      };
    };
    variant("living", "living", "everywhere", "Particles: also while working", "Particles: only in the thinking bar");
    root.getElementById("again").onclick = () => play(scene.id, true);
    tempo.onchange = () => { speed = +tempo.value; if (speed !== 1) slow(); };
    // The page closes its panels on a press outside them. This is no part of it.
    for (const type of ["pointerdown", "keydown", "click"]) host.addEventListener(type, e => e.stopPropagation());
    document.body.append(host);
    // The rail's own M stays free.
    const shell = document.getElementById("console-shell");
    const aside = () => { host.style.left = shell.dataset.sections === "rail" ? "68px" : ""; };
    new MutationObserver(aside).observe(shell, {attributes: true, attributeFilter: ["data-sections"]});
    aside();
    paint();
  }
  // The page's own movements at the chosen speed.
  function slow() {
    for (const a of document.getAnimations()) if (a.playbackRate !== speed) a.playbackRate = speed;
    if (speed !== 1) requestAnimationFrame(slow);
  }

  // index.html?state=permission opens a state, ?play=answer a sequence.
  const wish = new URLSearchParams(location.search);
  // Another scene is no other visit: nobody was away.
  const keep = Storage.prototype.setItem;
  Storage.prototype.setItem = function (key, value) { if (!String(key).startsWith("marshal-visit-")) keep.call(this, key, value); };
  try { for (const key of Object.keys(localStorage)) if (key.startsWith("marshal-visit-")) localStorage.removeItem(key); } catch { /* nothing was kept */ }
  if (wish.has("theme")) try { localStorage.setItem("marshal-board-theme", wish.get("theme")); } catch { /* follows the system */ }
  if (wish.has("living")) document.documentElement.dataset.living = wish.get("living");
  const first = [wish.get("state"), wish.get("play"), "open"].find(id => scenes.has(id));
  start(first);
  if (first === wish.get("state")) advance(Math.min(wish.get("step") ?? Infinity, scene.steps.length - 1));
  // The owner looks at another page and comes back: in between a card came.
  function away() {
    const look = hidden => {
      Object.defineProperty(document, "hidden", {configurable: true, get: () => hidden});
      document.dispatchEvent(new Event("visibilitychange"));
    };
    look(true);
    show("card-many");
    setTimeout(() => { look(false); delete document.hidden; }, 600);
  }
  // Pictures of what a click opens: &do=click .cp-pick-model;wait 300;key Escape
  async function walk(orders) {
    const pause = ms => new Promise(done => setTimeout(done, ms));
    for (const order of orders.split(";")) {
      const [, what, rest] = /^\s*(\w+)\s*(.*)$/.exec(order) || [];
      if (what === "lose") { lose(rest); continue; }
      if (what === "away") { away(); await pause(900); continue; }
      if (what === "wait") { await pause(+rest); continue; }
      if (what === "key") { document.activeElement.dispatchEvent(new KeyboardEvent("keydown", {key: rest, bubbles: true, cancelable: true})); await pause(60); continue; }
      const [, to, words] = /^(.*?)(?:\s*=\s*(.*))?$/.exec(rest);
      let el;
      for (let tries = 0; tries < 60 && !(el = [...document.querySelectorAll(what === "press" ? "button,[role=button],[role=option],a" : to)]
        .find(e => e.getClientRects().length && (what !== "press" || e.textContent.trim() === rest || e.getAttribute("aria-label") === rest))); tries++) await pause(50);
      if (!el) { console.error("The showroom found nothing for: " + order); document.title = "missing: " + order; return; }
      if (what === "type") {
        el.focus();
        el.value = words;
        el.dispatchEvent(new Event("input", {bubbles: true}));
      } else el.dispatchEvent(new MouseEvent("click", {bubbles: true, cancelable: true})); // a drawn part has no click()
      await pause(60);
    }
  }
  globalThis.showroom = {show, play, connect, scenes: [...scenes.keys()], get scene() { return scene.id; }, get ended() { return ended; }};
  document.addEventListener("DOMContentLoaded", () => {
    if (!wish.has("bare")) build();
    if (first === wish.get("play")) play(first, true);
    // A browser that only takes a picture draws no frame unless somebody asks.
    if (wish.has("bare")) (function frame() { requestAnimationFrame(frame); })();
    if (wish.has("do")) walk(wish.get("do"));
  });
})();
