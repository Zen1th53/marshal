// Mount once in the Auto slot. Call update(frame, {stale: !!downAt, pending})
// on every frame and connectivity change. goal may supply a known goal for
// this run (plan.title becomes a task summary after acceptance).
// Controllers own confirmation, receipts and binding checks. work(cap, payload,
// button, shown) opens previewSetting(newWorkRequest(cap, payload), button).
// send(text, button, shown) uses the shared composer command path. Return true
// only on acceptance, false on refusal, void for an open preview. decide and
// runPausedCard use the Board signatures. mode opens the settings preview.
// draft(key, text) keeps an unsent note of the goal named by key; without text it
// returns the kept one, or "".
// Omit callbacks owned by the surrounding attention card to avoid duplicates.
import "./console-marks.js";

const phases = [
  ["Plan", ["goal", "reqs", "design"]],
  ["Architecture", ["arch"]],
  ["Build", ["tasks", "build"]],
  ["Review", ["review"]],
  ["Deliver", ["merge"]]
];

const headlines = new Map([
  ["planning", "Marshal is planning."], ["working", "Marshal is working."],
  ["needs-you", "Marshal needs you."], ["paused", "Marshal is paused."],
  ["limit-paused", "A limit has paused the run."], ["blocked", "The run is blocked."],
  ["failed", "The run failed."], ["cancelled", "The run was cancelled."],
  ["not-delivered", "Closed without delivery."], ["done-checked", "Done, checked."],
  ["done-unchecked", "Done, unchecked."]
]);

function progress(stages) {
  const result = [];
  let active = false;
  for (const [label, names] of phases) {
    const rows = stages.filter(s => names.includes(s.name));
    if (!rows.length) continue;
    // Work can already be queued while architecture still needs review.
    // Highlight only the first open stage, without ticking the later one.
    const current = !active && rows.find(s => s.state === "current");
    if (current) active = true;
    const skipped = rows.some(s => s.state === "skipped");
    const state = current ? "current" : skipped ? "skipped" :
      rows.every(s => s.state === "done") ? "done" :
      rows.some(s => s.state === "todo" || s.state === "current") ? "todo" : "unknown";
    result.push({label, state, note: current?.note, skipped});
  }
  return result;
}

// Older frames can carry a goal as the title. Ignore placeholders and counts.
function goalLine(plan) {
  if (plan.goal) return plan.goal;
  if (plan.title === "your goal" || /^(?:this run: )?\d+ tasks?(?: across \d+ runs| · .* this session)?$/.test(plan.title)) return "";
  return plan.title || "";
}

// Keep the newest short updates. Internal instructions and links belong
// neither in the summary nor in an abbreviated version of it.
function recent(frame) {
  const lines = [];
  for (const event of frame.activity || []) {
    // A long detail is the rest of a long line; the logs show it.
    const detail = /[\r\n]|^.{141}/.test(event.detail || "") ? "" : event.detail;
    const text = [event.text, detail].filter(Boolean).join(" · ").trim();
    if (!text || text.length > 140 || /[\r\n]|Told the Marshal:|\.marshal\/|\/\/|token\s*=|localhost|127\.0\.0\.1/i.test(text)) continue;
    if (!lines.includes(text)) lines.push(text);
    if (lines.length === 3) break;
  }
  return lines;
}

export function mountConsoleAuto(root, controller = {}) {
  const doc = root.ownerDocument;
  function element(tag, name, text) {
    const node = doc.createElement(tag);
    if (name) node.className = name;
    if (text) node.textContent = text;
    return node;
  }
  const view = element("section", "console-auto");
  view.setAttribute("aria-label", "Auto goal");
  const lead = element("h2");
  lead.tabIndex = -1;
  const title = element("h3");
  const stages = element("ol");
  stages.setAttribute("aria-label", "Goal progress");
  const row = element("div", "auto-row");
  const now = element("p");
  now.setAttribute("role", "status");
  const controls = element("div", "auto-actions");
  row.append(now, controls);
  const log = element("ul");
  log.setAttribute("aria-label", "Recent activity");
  const card = element("section", "auto-card");
  const rework = element("div", "auto-rework");
  // This field stands in for the page's message box as long as the view
  // shows: for notes during a goal, then for the next goal.
  const note = element("div", "auto-note");
  const input = element("textarea");
  input.rows = 1;
  const mode = element("div", "auto-mode");
  const feedback = element("p", "auto-feedback");
  feedback.setAttribute("role", "status");
  view.append(lead, title, stages, row, log, card, rework, mode, feedback);
  const dock = controller.dock || view;
  dock.append(note);
  note.hidden = true;
  const contains = node => root.contains(node) || (dock.contains(note) && note.contains(node));
  root.replaceChildren(view);
  view.hidden = true;

  let generation = 0, busy, identity, signature, send, unavailable, editor;
  const reasons = new Map();
  function lock(value) {
    for (const button of view.querySelectorAll("button")) button.disabled = value;
    if (send) send.disabled = value;
  }
  function action(parent, label, invoke) {
    const button = element("button", "", label);
    const version = generation;
    button.type = "button";
    button.onclick = async () => {
      if (busy || button.disabled || generation !== version || !contains(button)) return;
      const request = {};
      busy = request;
      lock(true);
      feedback.textContent = label + "…";
      try {
        const ok = await invoke(button);
        if (busy !== request || generation !== version) return;
        feedback.textContent = ok === false ? "Request refused." : ok === true ? "Request accepted." : "";
      } catch {
        if (busy === request && generation === version) feedback.textContent = "Request failed. Check the latest status before retrying.";
      } finally {
        if (busy === request) {
          busy = null;
          lock(unavailable);
        }
      }
    };
    parent.append(button);
    return button;
  }
  const keep = () => controller.draft?.(identity, input.value);
  input.oninput = keep;
  input.onkeydown = event => {
    if (event.key !== "Enter" || event.shiftKey || event.isComposing || event.defaultPrevented) return;
    event.preventDefault();
    if (!event.repeat) send?.click();
  };

  function update(f, {stale = false, pending = false, goal = ""} = {}) {
    const run = f?.console?.run;
    if (f?.console?.mode !== "auto" || f.top?.chooseWorkMode || run === "ready") {
      generation++;
      send?.remove();
      signature = identity = busy = send = null;
      input.value = "";
      note.hidden = view.hidden = true;
      reasons.clear();
      lock(true);
      return;
    }
    const plan = f.plan || {}, n = f.nowLine || {}, d = f.decision, p = f.paused;
    const caps = f.settingsActions?.capabilities || [];
    const tokens = f.act?.tokens || {};
    const result = (f.lastRun && run !== "planning") || ["done-checked", "done-unchecked", "cancelled", "not-delivered"].includes(run);
    const steps = progress(plan.stages || []);
    const events = recent(f);
    const key = JSON.stringify([f.settingsActions?.projectId, f.top?.run, goal || (!f.top?.run && plan.title)]);
    unavailable = pending || stale;
    const about = goal || goalLine(plan);
    const building = run === "working" && !f.console.attention && f.tasks?.some(t => t.state === "building");
    const next = JSON.stringify([key, result, stale, pending, f.console, about, building, steps, events, n,
      f.waiting?.label, f.inbox?.inspecting, d, p, f.act, caps, f.top?.finalization]);
    if (signature === next) return;
    const focus = doc.activeElement;
    const focused = contains(focus);
    const focusedSend = focus === send;
    if (key !== identity) {
      input.value = controller.draft?.(key) || "";
      reasons.clear();
      identity = key;
      editor = {};
      busy = null;
    }
    signature = next;
    generation++;
    view.hidden = false;
    feedback.textContent = "";
    const attention = f.console.attention?.kind;
    const answering = attention === "decision" && d?.answerPending;
    const decision = attention === "decision" && d && !answering;
    const paused = attention === "pause" && p;
    // The page drops an attention whose own words say that nothing waits.
    const idle = run === "needs-you" && !attention;
    // "What next?" belongs to a closed run, so its result is the headline.
    const heading = decision && d.kind === "next" && result ? headlines.get(run) :
      decision && d.kind === "architecture" ? "The architecture waits on you." :
      decision && d.kind === "delivery" ? "The result waits on you." :
      answering && !result ? "Your saved answer is waiting for delivery." :
      decision ? "Marshal needs you." : building ? "Marshal is building." :
      idle ? "Nothing waits on you." : headlines.get(run);
    lead.textContent = stale ? "Showing the last known state." : heading || "Run status unknown.";
    stages.replaceChildren();
    stages.hidden = !steps.length;
    for (const step of steps) {
      const li = element("li", step.state, step.label);
      if (step.state === "current") li.setAttribute("aria-current", "step");
      // Skipped is not a state of work, so it has no mark.
      const mark = consoleMarks.of(step.state);
      const status = step.skipped ? "skipped" :
        [mark.glyph + " " + mark.word, step.state === "current" && step.note].filter(Boolean).join(" · ");
      li.setAttribute("title", status);
      li.append(element("small", "", status));
      stages.append(li);
    }
    const settled = result || run === "failed";
    title.textContent = about;
    title.hidden = !title.textContent;
    // When a finished decision gives way to the inbox, fromYou still
    // describes the old decision. The card already shows the next request.
    const replaced = attention === "inbox" && plan.stages?.some(s => s.state === "done" &&
      ((s.name === "reqs" && d?.kind === "requirements") || (s.name === "arch" && d?.kind === "architecture")));
    // While Marshal plans no worker runs, so what it does itself is the news, such as
    // a refused plan. Its time is left out: this line is read out when it changes.
    const planning = run === "planning" && !f.tasks?.length;
    const marshal = (n.marshal || "").replace(/ · (?:\d+[dhms] ?)+(?= · |$)/, "");
    const doing = marshal && marshal[0].toUpperCase() + marshal.slice(1);
    const line = replaced ? "" : decision && d.kind === "architecture" ? "Waiting for you to approve the architecture." :
      (settled || answering ? n.work : paused ? p.cause : attention ? n.fromYou : idle ? "" : f.waiting?.label) ||
      (planning ? doing || n.work : n.work || doing);
    if (now.textContent !== line) now.textContent = line;
    log.replaceChildren(...events.map(text => element("li", "", text)));
    log.hidden = !events.length;
    controls.replaceChildren();
    card.replaceChildren();
    rework.replaceChildren();
    const writable = !stale && !result && !f.inbox?.inspecting;
    const runCap = op => caps.find(c => c.target.kind === "run" && c.op === op && c.token);
    function work(parent, cap, label, payload = () => ({})) {
      if (writable && controller.work && cap) {
        action(parent, label, button => controller.work(cap, payload(), button, f));
      }
    }
    if (!attention && !d && !p && ["working", "planning"].includes(run)) work(controls, runCap("run/stop"), "Stop");
    if (writable && !decision && ["paused", "limit-paused"].includes(run)) {
      if (paused && !d) {
        const resume = p.actions?.find(a => a.key === "y" || a.key === "⏎");
        if (resume && controller.runPausedCard && tokens["choice:pause/continue/"]) {
          action(controls, resume.label, () => controller.runPausedCard(f, resume.label));
        }
      } else if (!attention && !p && !d && run === "paused") work(controls, runCap("run/resume"), "Continue");
    }

    if (decision || paused || (!attention && settled && (n.verificationNext || stale))) {
      const subject = decision ? d : paused ? p : null;
      card.append(element("h3", "", subject?.title || (result ? "Last result" : "Run details")));
      const details = decision ? [d.summary, d.changedNote, d.selfApproval,
        ...(d.lines || []).map(l => [l.label, l.text, l.note].filter(Boolean).join(" · "))] :
        paused ? [p.will, p.room, p.resets, ...(p.tasks || []).map(t =>
          [t.title, t.progress, t.kept].filter(Boolean).join(" · "))] : [stale && headlines.get(run), n.verificationNext];
      for (const text of details) if (text) card.append(element("p", "", text));
      if (writable && decision && controller.decide && f.act?.card) {
        const buttons = element("div", "auto-actions");
        for (const choice of d.choices || []) {
          const supported = (d.kind === "delivery" && ["from-you.decide", "delivery.show"].includes(choice.id)) ||
            (d.kind === "inbox" && choice.id === "inbox.return") ||
            (d.kind === "architecture" && choice.id === "architecture.open") ||
            choice.id === "requirements.confirm" || (d.resume && choice.id === "from-you.decide");
          if (supported && !choice.local && tokens["choice:" + choice.id + "/" + (choice.value || "")]) {
            action(buttons, choice.label, () => controller.decide(choice, null, null, f));
          }
        }
        if (buttons.childElementCount) card.append(buttons);
      }
    }
    if (!d && !p && !attention && runCap("run/close") && writable && controller.work) {
      card.append(element("h3", "", "Approve delivery?"));
      work(card, runCap("run/close"), "Approve delivery");
    }
    card.hidden = !card.childElementCount;

    // A return belongs to the exact hand-in. Deferring delivery is a
    // different choice and never creates a task action.
    const offered = new Set();
    if (writable && controller.work && !attention && !d && !p) {
      for (const cap of caps) {
        if (cap.op !== "task/return" || cap.target.kind !== "task" || !cap.token) continue;
        const id = JSON.stringify([cap.runId, cap.target.id, cap.attemptId, cap.revision]);
        offered.add(id);
        let reason = reasons.get(id);
        if (!reason) {
          reason = element("input");
          reason.placeholder = "Reason for returning " + cap.target.id;
          reason.setAttribute("aria-label", reason.placeholder);
          reasons.set(id, reason);
        }
        const group = element("div", "auto-return");
        group.append(reason);
        work(group, cap, "Return " + cap.target.id, () => ({reason: reason.value}));
        rework.append(group);
      }
    }
    for (const id of reasons.keys()) if (!offered.has(id)) reasons.delete(id);

    const canSend = !stale && (result || writable) && controller.send && (tokens.say || runCap("run/chat.send"));
    note.hidden = !canSend;
    input.placeholder = result ? "Tell Marshal the next goal" : "Add a note for Marshal";
    input.setAttribute("aria-label", input.placeholder);
    input.disabled = !canSend || pending;
    send?.remove();
    send = null;
    if (canSend) {
      if (!note.contains(input)) note.append(input);
      const draftOwner = editor;
      send = action(note, "Send", async button => {
        const draft = input.value;
        const ok = await controller.send(draft, button, f);
        if (ok === true && draftOwner === editor && input.value === draft) {
          input.value = "";
          keep();
        }
        return ok;
      });
      send.setAttribute("aria-label", "Send");
    }
    const setting = caps.find(c => c.target.kind === "setting" && c.target.id === "work-mode" &&
      c.op === "settings/set" && c.token);
    const choose = result && !stale && controller.mode && setting;
    mode.replaceChildren(element("strong", "", "Auto"),
      element("span", "", choose ? "Choose the mode for the next goal." : "Change mode at the next goal."));
    if (choose) {
      for (const value of setting.values || []) {
        if (value === "manual") action(mode, "Manual", button => controller.mode(setting, value, button, f));
      }
    }
    lock(unavailable || !!busy);
    if (focused && focus === input && input.disabled) {
      lead.focus({preventScroll: true});
    } else if (focused && contains(focus) && doc.activeElement !== focus && !focus.disabled) {
      focus.focus({preventScroll: true});
    } else if (focused && !contains(focus)) {
      const replacement = focusedSend ? send :
        Array.from(view.querySelectorAll("button")).find(b => b.textContent === focus.textContent);
      (replacement && !replacement.disabled ? replacement : lead).focus({preventScroll: true});
    }
  }

  return {update, destroy() { update(null); note.remove(); view.remove(); }};
}
