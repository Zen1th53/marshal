// One instance per mounted thread. Call update(frame, {review, warning}) only
// with ordered authoritative Board frames. update(null) disconnects. destroy()
// retires the view. No queue or authority lives here.
//
// review = {card: frame.act.card, task, attemptId, details: DetailsReply} only when the
// controller knows which task this selection reviews. Never infer it from prose.
// warning = {reason, reading, suggestion} from the host guard, when available.
// Inject evGet(path), decide(choice, extra, label, shown) and optionally
// work(capability, payload, trigger, shown). The latter must use newWorkRequest
// and the existing preview/confirmation + receipt controller. Return the actual
// Result or journal receipt (including confirm), not a preview or HTTP success.
// Keep the promise open through receipt recovery. Return null only for
// cancellation before dispatch. No automatic resubmission.
//
// mountNotify(menu) adds the "Notify me" switch. Optional
// controller.reveal() brings the card's view to the front.
export function createAttention(root, controller) {
  const doc = root.ownerDocument;
  let current;
  let first, at = ""; // the card's own key, and the other waiting row in view
  let move = null;    // steps from the row in view to another one
  const notice = element("p", "ca-warning");
  notice.setAttribute("role", "status");
  const slot = element("div", "ca-slot");
  root.replaceChildren(notice, slot);

  function element(tag, cls, text) {
    const node = doc.createElement(tag);
    node.className = cls;
    if (text) node.textContent = text;
    return node;
  }

  function update(frame, {review, warning} = {}) {
    const projection = frame?.console;
    if (projection) front = show;
    notice.textContent = projection?.mode === "manual" && warning?.reason && warning.reading && warning.suggestion
      ? [warning.reason, warning.reading, warning.suggestion].join(" · ") : "";
    const attention = projection?.attention;
    if (!attention) {
      if (projection) arrived(doc, frame, null);
      current = move = null;
      at = "";
      slot.replaceChildren();
      return;
    }
    const primary = selection(frame, attention.kind, review, controller);
    arrived(doc, frame, primary);
    const rows = [primary.key, ...others(frame, attention, primary)];
    // Another card takes the first place, and the view goes back to it.
    if (first !== primary.key) at = "";
    first = primary.key;
    const place = at ? Math.max(0, rows.indexOf(at, 1)) : 0;
    if (!place) at = "";
    const model = place ? waitingRow(frame, at, controller) : primary;
    const count = rows.length > 1 ? place + 1 + " of " + rows.length : "";
    move = step => {
      const to = (place + step + rows.length) % rows.length;
      at = to ? rows[to] : "";
      update(frame, {review, warning});
    };
    // A token rotation alone is not resolution. Keep the same editor, selection
    // and scroll position. Invalidate a partially typed shortcut on rotation.
    if (current && current.identity === model.identity) {
      current.refresh(frame, count, model);
      return;
    }
    const inside = slot.contains(doc.activeElement);
    current = cardView(model, frame);
    current.refresh(frame, count, model);
    slot.replaceChildren(current.card);
    if (inside) current.card.focus({preventScroll: true});
  }

  function show() {
    controller.reveal?.();
    current?.card.focus();
  }

  function cardView(model, frame) {
    const card = element("section", "ca-card");
    card.tabIndex = 0;
    card.setAttribute("aria-label", model.title);
    const head = element("div", "ca-head");
    const count = element("span", "ca-count");
    const nav = element("div", "ca-nav");
    nav.setAttribute("role", "group");
    nav.setAttribute("aria-label", "What waits on you");
    const [back, onward] = [["Previous", "‹", -1], ["Next", "›", 1]].map(([label, sign, step]) => {
      const b = element("button", "", sign);
      b.type = "button";
      b.setAttribute("aria-label", label);
      b.onclick = () => { if (live() && go(step)) current.nav(step).focus(); };
      return b;
    });
    head.append(element("h2", "", model.title), nav);
    const facts = element("div", "ca-facts");
    for (const line of model.lines) if (line) facts.append(element("p", "", line));
    if (model.lines.length) facts.tabIndex = 0;
    const diff = element("div", "ca-diff");
    const actions = element("div", "ca-actions");
    const status = element("p", "ca-status");
    status.setAttribute("role", "status");
    card.append(head, facts, diff, actions, status);

    let armed, pending, locked, editor, page, loading, request = 0;
    const drafts = new Map();
    const readyAt = performance.now() + 400;
    const live = () => current?.card === card && card.isConnected && !card.closest("[hidden], [inert]");
    const message = text => { status.textContent = text; };
    function disarm() {
      if (armed) message("");
      armed = null;
    }
    // go shows another waiting row. It answers nothing. A request on its way
    // and a note being written keep their card.
    function go(step) {
      if (!nav.firstChild || pending) return false;
      if (editor?.input?.value) {
        message("Send or cancel your note first.");
        return false;
      }
      disarm();
      move(step);
      return true;
    }
    function disableActions(value) {
      for (const control of actions.children) {
        if (control.tagName !== "BUTTON") continue;
        if (value) control.setAttribute("aria-disabled", "true");
        else control.removeAttribute("aria-disabled");
      }
    }
    function refresh(next, remaining, updated) {
      if (armed?.name && frame.act.tokens[armed.name] !== next.act.tokens[armed.name]) disarm();
      // Same ordered action identities. Refresh expiring capability envelopes
      // without replacing a draft or transferring an armed key to a new token.
      model.actions.forEach((action, i) => {
        const cap = updated.actions[i].cap;
        if (cap && cap.token !== action.cap.token) {
          disarm();
          action.cap = cap;
          action.run = updated.actions[i].run;
        }
      });
      frame = next;
      count.textContent = remaining;
      if (!remaining) nav.replaceChildren();
      else if (!nav.firstChild) nav.append(back, count, onward);
    }
    function button(parent, label, run, primary = false) {
      const b = element("button", primary ? "ca-primary" : "", label);
      b.type = "button";
      b.onclick = () => {
        if (!live() || !card.contains(b) || pending || locked) return;
        disarm();
        run(b);
      };
      parent.append(b);
      return b;
    }

    // Only a new authoritative snapshot can replace this item. Even "done"
    // can be an intermediate prompt, and a queued command may still fail.
    async function send(action, trigger, extra = {}) {
      if (!live() || pending || locked || loading || performance.now() < readyAt) return;
      const shown = frame;
      const token = shown.act?.tokens[action.name];
      const label = trigger.textContent;
      pending = true;
      trigger.textContent = "Sending…";
      disableActions(true);
      message("Sending…");
      if (editor?.input) editor.input.readOnly = true;
      if (editor?.pick) editor.pick.disabled = true;
      let result;
      try {
        result = await action.run(shown, extra, trigger);
      } catch {
        // An interrupted transport says nothing about application.
      }
      if (current?.card !== card) return;
      pending = false;
      if (locked) return;
      trigger.textContent = label;
      disableActions(false);
      if (editor?.input) editor.input.readOnly = false;
      if (editor?.pick) editor.pick.disabled = false;
      if (result === null) { // Controller cancelled the preview before submission.
        message("");
        return;
      }
      if (result?.status === "refused" || result?.status === "stale") {
        message(result.text || result.result || "Review the current card and try again.");
        if (result.status === "stale") {
          locked = true;
          disableActions(true);
          controller.refresh?.();
        } else if (action.name && token === frame.act.tokens[action.name]) {
          // The controller refreshes spent tokens. Never replay this one.
          action.spent = token;
        }
        return;
      }
      if (result?.confirm && action.choice) {
        action.spent = token;
        openEditor(action, result.confirm);
        return;
      }
      if (result?.status === "applied" || result?.status === "done") {
        trigger.textContent = "Done";
        trigger.className = "ca-done";
        message(result.result || result.text || "Done.");
        if (action.dismiss || action.cap?.op === "run/plan.comment") {
          drafts.clear();
          editor = null;
          drawActions();
          actions.firstChild?.focus();
          return;
        }
        if (action.choice?.id === "inbox.inspect") {
          trigger.textContent = label;
          trigger.className = "";
          return;
        }
      } else {
        const waiting = ["sent", "queued", "started", "applying"].includes(result?.status);
        message(waiting ? "Waiting for the Board…" : "Outcome unknown. Check the Board before taking another action.");
      }
      locked = true;
      disableActions(true);
    }

    function openEditor(action, confirm) {
      disarm();
      actions.replaceChildren();
      const edit = action.choice?.id === "requirements.edit";
      const back = action.cap?.op === "task/return";
      const plan = action.cap?.op === "run/plan.comment";
      const prompt = confirm ? confirm.prompt || confirm.label :
        edit ? "New text" : plan ? "What should change in the plan?" : "What should change?";
      message(prompt);
      editor = {action, confirm};
      let pick, input;
      if (edit) {
        pick = editor.pick = element("select", "");
        pick.setAttribute("aria-label", "Requirement");
        for (const line of model.editable) {
          const option = element("option", "", [line.key, line.label].filter(Boolean).join(" · "));
          option.value = line.key;
          pick.append(option);
        }
        actions.append(pick);
      }
      if (!confirm || confirm.text) {
        input = editor.input = element("textarea", "");
        input.rows = plan ? 4 : 2;
        input.placeholder = prompt;
        input.setAttribute("aria-label", prompt);
        const key = () => pick ? pick.value : action.label + prompt;
        function restore() {
          const line = model.editable.find(l => l.key === pick?.value);
          input.value = drafts.get(key()) ?? (line && line.text !== "—" ? line.text : "");
        }
        if (pick) pick.onchange = restore;
        restore();
        input.oninput = () => drafts.set(key(), input.value);
        actions.append(input);
      }
      const submit = button(actions, confirm?.label || (back ? "Send back" : "Send the edit"), b => {
        const text = input?.value || "";
        submitAction(action, b, confirm ? {confirmed: true, text} :
          edit ? {line: pick.value, text} : back ? {reason: text} : {text});
      }, true);
      button(actions, "Cancel", cancel);
      (input || submit).focus();
    }

    function cancel() {
      const action = editor.action;
      if (editor.confirm && frame.act.tokens["choice:card/dismiss/"] && controller.dismiss) {
        return send({dismiss: true, run: shown => controller.dismiss(shown)}, actions.lastChild);
      }
      editor = null;
      message("");
      drawActions();
      action.button.focus();
    }
    function submitAction(action, b, extra) {
      if (action.spent && action.spent === frame.act.tokens[action.name]) {
        message("Waiting for a fresh Board action.");
        return;
      }
      return send(action, b, extra);
    }
    function choose(action) {
      if (loading || performance.now() < readyAt) return;
      if (action.edit) openEditor(action);
      else submitAction(action, action.button);
    }
    function drawActions() {
      actions.replaceChildren();
      if (model.diffId && !page) {
        button(actions, "Open diff", () => load([model.diffId]), true);
      }
      for (const action of model.actions) {
        action.button = button(actions, action.label, () => choose(action), !actions.firstChild);
      }
      if (page) button(actions, "Close diff", closeDiff);
    }

    function closeDiff() {
      request++;
      loading = false;
      page = null;
      diff.replaceChildren();
      message("");
      drawActions();
      actions.firstChild.focus();
    }
    async function load(history) {
      const id = ++request;
      loading = true;
      const focus = card.contains(doc.activeElement);
      diff.replaceChildren(element("p", "", "Loading diff…"));
      page = history;
      if (!editor) drawActions();
      if (focus) card.focus();
      let response;
      try {
        response = await controller.evGet("/api/details/page?id=" + encodeURIComponent(history.at(-1)));
      } catch { /* handled below */ }
      if (id !== request || current?.card !== card) return;
      loading = false;
      diff.replaceChildren();
      if (response?.code === 409) {
        locked = true;
        disableActions(true);
        message("The reviewed result changed. Review the updated card.");
        controller.refresh?.();
        return;
      }
      const data = response?.d;
      if (!response?.ok || typeof data?.text !== "string") {
        diff.append(element("p", "", "Diff unavailable."));
        button(diff, "Try again", () => load(history));
        return;
      }
      if (data.note) diff.append(element("p", "", data.note));
      if (data.text) {
        const files = data.text.split(/\n(?=diff --git )/);
        const picker = element("div", "ca-files");
        picker.setAttribute("role", "group");
        picker.setAttribute("aria-label", "Changed files");
        const code = element("pre", "ca-code");
        code.tabIndex = 0;
        const tabs = files.map((file, i) => {
          const name = /^diff --git .* b\/(.+)/.exec(file)?.[1] || "File " + (i + 1);
          return button(picker, name, () => select(i));
        });
        function select(i) {
          tabs.forEach((tab, n) => tab.setAttribute("aria-pressed", String(i === n)));
          code.setAttribute("aria-label", tabs[i].textContent);
          code.replaceChildren();
          // Bound the number of DOM nodes even for a multi-megabyte page.
          const text = files[i];
          if (text.length > 64000) code.textContent = text;
          else {
            let hunk = false;
            for (const line of text.split("\n")) {
              if (line.startsWith("@@")) hunk = true;
              const cls = !hunk ? "" : line.startsWith("+") ? "ca-add" : line.startsWith("-") ? "ca-del" : "";
              code.append(element("span", cls, line + "\n"));
            }
          }
          code.scrollTop = 0;
        }
        select(0);
        diff.append(picker, code);
        if (doc.activeElement === card) tabs[0].focus();
      } else if (!data.note) diff.append(element("p", "", "No diff was saved."));
      if (history.length > 1) button(diff, "Previous files", () => load(history.slice(0, -1)));
      if (data.next) button(diff, "Next files", () => load(history.concat(data.next)));
    }

    card.addEventListener("focusout", disarm);
    card.onkeydown = e => {
      if (e.defaultPrevented || !live()) return;
      // Keep legacy document shortcuts out of this card, including during
      // arming, loading and editing. Leave text entry and native file keys alone.
      if (e.key === "Enter" || /^[yn1-9]$/.test(e.key)) e.stopPropagation();
      if (e.key === "Enter" && actions.contains(e.target) && e.target.tagName === "BUTTON") e.preventDefault();
      if (e.key === "Escape" && !pending && !locked && (editor || page || armed)) {
        e.preventDefault();
        e.stopPropagation();
        if (armed) disarm();
        else if (editor) cancel();
        else closeDiff();
        return;
      }
      if (e.target === card && (e.key === "ArrowLeft" || e.key === "ArrowRight") && nav.firstChild &&
          !e.isComposing && !e.metaKey && !e.altKey && !e.shiftKey && !e.ctrlKey) {
        e.preventDefault();
        e.stopPropagation();
        if (go(e.key === "ArrowLeft" ? -1 : 1)) current.card.focus();
        return;
      }
      if (e.target !== card || doc.activeElement !== card || e.repeat || e.isComposing || e.metaKey || e.altKey || e.shiftKey || e.ctrlKey ||
          pending || locked || editor || loading || performance.now() < readyAt) {
        disarm();
        return;
      }
      const prior = armed;
      disarm();
      if (e.key === "Enter") {
        e.preventDefault();
        e.stopPropagation();
        if (prior) choose(prior);
        return;
      }
      const matches = model.actions.filter(a => a.key && a.key === e.key);
      if (matches.length !== 1) return;
      const action = matches[0];
      e.preventDefault();
      e.stopPropagation();
      if (/^[1-9]$/.test(e.key)) choose(action);
      else {
        armed = action;
        message("Enter to confirm “" + action.label + "”. Esc cancels.");
      }
    };
    drawActions();
    return {card, identity: model.identity, refresh, nav: step => step < 0 ? back : onward};
  }

  return {update, destroy() {
    if (front === show) front = null;
    current = move = null;
    root.replaceChildren();
  }};
}

// ---- browser notices. They outlive a card and its mount, so that a new
// chat, a reconnect or another project does not announce a card twice.

const notifyKey = "marshal-board-notify";
let front = null;  // shows the current card of the mounted view
let seen = null;   // the card this page showed or announced last
let note = null;   // the open notice
let control = null; // the menu's switch

function permission() {
  return typeof Notification === "undefined" ? "" : Notification.permission;
}
function wanted() {
  try { return localStorage.getItem(notifyKey) === "on"; } catch { return false; }
}
function want(on) {
  try {
    if (on) localStorage.setItem(notifyKey, "on");
    else localStorage.removeItem(notifyKey);
  } catch { /* Without storage it stays off. */ }
}

function closeNote() {
  note?.close();
  note = null;
}

// arrived follows every connected frame. A card that was on the screen, or
// was announced, is not new.
function arrived(doc, frame, model) {
  if (note && (!doc.hidden || model?.key !== seen)) closeNote();
  if (!model) {
    seen = null;
    return;
  }
  // An answered decision can still hold its place for a moment.
  if (!model.key || model.key === seen) return;
  seen = model.key;
  if (!doc.hidden || !wanted() || permission() !== "granted") return;
  const line = text => String(text || "").replace(/[\p{Cc}\p{Cf}\s]+/gu, " ").trim();
  const project = line(frame.top?.project), title = line(model.title);
  try {
    const mine = note = new Notification((project ? project + ": " : "") + "Marshal waits for your answer", {
      // A title is masked already. One with an address in it stays out.
      body: /:\/\//.test(title) ? "" : Array.from(title).slice(0, 120).join(""),
      // Two tabs of one Board show one notice.
      tag: "marshal-" + digest(model.key), silent: true
    });
    mine.onclick = () => {
      window.focus();
      mine.close();
      if (note === mine) note = null;
      front?.();
    };
  } catch { /* Some mobile browsers have no page notices. */ }
}

// A short name for the card. The key itself can hold the card's words.
function digest(text) {
  let h = 5381;
  for (let i = 0; i < text.length; i++) h = (Math.imul(h, 33) ^ text.charCodeAt(i)) >>> 0;
  return h.toString(36);
}

// mountNotify puts the switch above the menu's last entry. The browser is
// asked only when the owner turns it on, and never again after a refusal.
export function mountNotify(menu) {
  if (!menu || !permission() || control?.parentNode === menu) return;
  const doc = menu.ownerDocument;
  control = doc.createElement("button");
  control.type = "button";
  control.className = "ca-notify";
  control.setAttribute("role", "switch");
  let asking = false;
  function sync() {
    const blocked = permission() === "denied";
    control.setAttribute("aria-checked", String(wanted() && permission() === "granted"));
    if (blocked) control.setAttribute("aria-disabled", "true");
    else control.removeAttribute("aria-disabled");
    control.textContent = blocked ? "Notify me: blocked by the browser" : "Notify me";
  }
  control.onclick = async () => {
    if (asking) return;
    if (permission() === "denied") return sync();
    if (permission() === "granted") {
      want(!wanted());
      return sync();
    }
    asking = true;
    try {
      if (await Notification.requestPermission() === "granted") want(true);
    } catch { /* Not granted. */ } finally {
      asking = false;
      sync();
    }
  };
  // Another tab, or the browser's own settings, can change it.
  window.addEventListener("storage", sync);
  doc.addEventListener("visibilitychange", sync);
  sync();
  menu.insertBefore(control, menu.lastElementChild);
}

// others lists the waiting rows behind the card, in the Board's order. The
// Board counts what waits but does not say which row is the card's own. When
// the rows do not add up to its count, there is nothing safe to step through.
function others(f, attention, model) {
  const rows = (f.inbox?.lines || []).slice(), left = attention.remaining;
  if (!(left > 0) || new Set(rows).size !== rows.length || rows.some(row => !row)) return [];
  if (attention.kind === "inbox") rows.shift();
  else {
    const said = [f.nowLine?.fromYou, model.title, ...model.lines].filter(Boolean);
    const own = rows.filter(row => said.some(text => row === text || row.endsWith(" " + text)));
    if (own.length > 1) return [];
    if (own.length) {
      rows.splice(rows.indexOf(own[0]), 1);
      // The Board can count the card beside its own row.
      if (rows.length === left - 1) return rows;
    }
  }
  return rows.length === left ? rows : [];
}

// The terminal says what to type for the merge. Here it is a button, and
// without the action the sentence stands without the instruction.
function mergeOffer(f, words, runId, controller) {
  const typed = / · say “merge ([^”]+)” in chat/.exec(words);
  const task = (typed || /^(\S+) waits for your merge(?: ·|$)/.exec(words))?.[1];
  const caps = task && controller.work && f.act?.card ? (f.settingsActions?.capabilities || []).filter(c =>
    c.token && c.op === "manual/merge" && c.target.kind === "run" && c.taskId === task &&
    c.runId === c.target.id && (!runId || c.runId === runId)) : [];
  return {line: typed ? words.replace(typed[0], "") : words, task, cap: caps.length === 1 ? caps[0] : null};
}

// waitingRow is another row in the card's place: its words, and only the
// actions the Board offers for exactly that row. The card's review evidence
// and its answers belong to the card and are never shown here.
function waitingRow(f, line, controller) {
  const actions = [], offer = mergeOffer(f, line, "", controller);
  const id = f.inbox.open?.[f.inbox.lines.indexOf(line)], name = "choice:card/open/" + id;
  if (id && f.act?.tokens[name] && controller.openInbox) {
    actions.push({name, label: "Inspect request", run: shown => controller.openInbox(id, shown)});
  }
  if (offer.cap) {
    actions.push({cap: offer.cap, label: "Merge " + offer.task, edit: false,
      run: (shown, payload, trigger) => controller.work(offer.cap, payload, trigger, shown)});
  }
  const title = "Also waiting on you";
  const identity = JSON.stringify(["row", f.act?.card, line,
    actions.map(a => [a.name, a.label, a.cap && {...a.cap, token: undefined}])]);
  return {identity, title, lines: [offer.line], editable: [], actions};
}

// Project only the selected detail. In particular, a saved answer can still
// occupy frame.decision while attention points elsewhere.
function selection(f, kind, review, controller) {
  const d = kind === "decision" && !f.decision?.answerPending ? f.decision : null;
  const auto = f.console.mode === "auto";
  const actions = [], lines = [];
  const editable = (d?.lines || []).filter(l => l.key);
  const tokens = f.act?.tokens || {};
  const caps = controller.work && f.act?.card ? (f.settingsActions?.capabilities || []).filter(c => c.token) : [];
  let title = "Waiting on you", diffId, subject;

  function work(cap, label, edit, key) {
    actions.push({cap, label, edit, key: auto ? key : undefined,
      run: (shown, payload, trigger) => controller.work(cap,
        cap.approvalId ? {...payload, approvalId: cap.approvalId} : payload, trigger, shown)});
  }
  if (d) {
    title = d.title || title;
    lines.push(d.summary, d.corner, d.changedNote, d.selfApproval);
    for (const node of d.nodes || []) lines.push([node.name, node.sub, node.changed && "changed by this goal"].filter(Boolean).join(" · "));
    for (const l of d.lines || []) lines.push([l.label || l.key, l.text, l.note].filter(Boolean).join(" · "));
    if (d.plan) {
      lines.push([d.plan.id, "version " + d.plan.version].join(" · "));
      for (const task of d.plan.tasks || []) {
        lines.push([task.id, task.title].join(" · "));
        if (task.dependsOn?.length) lines.push("After " + task.dependsOn.join(", "));
        if (task.files?.length) lines.push(task.files.join(", "));
        for (const criterion of task.criteria || []) lines.push("Done when " + criterion);
        lines.push(...(task.checks || []));
      }
    }
    for (const c of d.choices || []) {
      const name = "choice:" + c.id + "/" + (c.value || "");
      const edit = c.id === "requirements.edit";
      if (!controller.decide || !f.act?.card || !d.revision || !tokens[name] || c.local ||
          c.id === "architecture.accept-without-diagram" || (edit && !editable.length)) continue;
      const owner = c.id === "from-you.decide" || c.id === "setting-raise.decide";
      if (!owner && c.id !== "delivery.show" && !lines.some(Boolean)) continue;
      let key;
      if (owner && auto) key = c.value === "allow" ? "y" : ["deny", "defer", "keep"].includes(c.value) ? "n" : undefined;
      if (d.kind === "ask" && /^[1-9]$/.test(c.key)) key = c.key;
      actions.push({choice: c, label: c.label, key, name, edit,
        run: (shown, extra) => controller.decide(c, extra, c.label, shown)});
    }
    const comment = caps.find(c => c.op === "run/plan.comment" && c.target.kind === "run");
    if (d.plan && comment) work(comment, "Request plan edits", true);
  } else if (kind === "pause" && f.paused) {
    const p = f.paused;
    title = p.title || title;
    lines.push(p.cause, p.resets, p.will, p.room, p.run);
    for (const task of p.tasks || []) lines.push([task.title, task.progress, task.kept].filter(Boolean).join(" · "));
    // Delegate pause confirmation (including safety stop) to its own controller.
    if (!f.decision && controller.pause && controller.cardButtons) {
      for (const b of controller.cardButtons(f)) {
        const op = {y: "continue", "⏎": "continue", w: "wait", d: "details", n: "accept-na", k: "drop-task", x: "stop"}[b.key];
        const name = "choice:pause/" + op + "/";
        if (op && tokens[name]) actions.push({name, label: b.label, run: shown => controller.pause(b, shown)});
      }
    }
  } else if (kind === "approval") {
    const a = (f.approvals || []).find(a => a.awaiting === "owner" && a.status === "requested" &&
      (!a.expiresAt || Date.parse(a.expiresAt) > Date.parse(f.now)));
    if (a) {
      subject = a.id;
      title = [a.taskId, "Approval"].filter(Boolean).join(" · ");
      lines.push(a.reason, a.destination, a.command, a.waiting?.label, a.expiresAt);
      const cap = caps.find(c => c.op === "task/approve-task" && c.approvalId === a.id && c.target.id === a.taskId);
      if (cap) work(cap, "Approve", false);
    }
  } else if (kind === "inbox") {
    subject = f.inbox?.open?.[0];
    const offer = mergeOffer(f, f.inbox?.lines?.[0] || f.inbox?.next || "", f.console.attention.runId, controller);
    lines.push(offer.line);
    if (offer.cap) work(offer.cap, "Merge " + offer.task, false);
    const name = "choice:card/open/" + subject;
    if (subject && tokens[name] && controller.openInbox) {
      actions.push({name, label: "Inspect request", run: shown => controller.openInbox(subject, shown)});
    }
  } else if (kind === "chat" || kind === "owner") {
    const words = kind === "chat" && f.nowLine?.chatPrompt || f.nowLine?.fromYou || f.waiting?.label || "";
    const offer = mergeOffer(f, words, f.console.attention.runId, controller);
    lines.push(offer.line);
    if (offer.cap) work(offer.cap, "Merge " + offer.task, false);
  }

  // An inspected request took the place of the card that was here.
  const back = "choice:card/primary/";
  if (f.inbox?.inspecting && tokens[back] && controller.openFirst) {
    actions.push({name: back, label: "Back to the first card", run: shown => controller.openFirst(shown)});
  }

  // What makes it another card for a notice: not its tokens, its review or
  // words that move while it waits, such as a title's "2 of 5".
  const about = d ? [d.kind, d.binding, d.revision || title] :
    kind === "pause" && f.paused ? [f.paused.kind, f.paused.binding || title] :
    subject ? [subject] : lines.some(Boolean) ? lines : null;
  const key = about && JSON.stringify([f.settingsActions?.projectId, kind, about]);

  const details = review?.card && review.card === f.act?.card && review.details;
  const task = details && details.tasks?.find(t => t.task === review.task);
  if (task) {
    lines.push([task.task, task.title, task.verdict].filter(Boolean).join(" · "),
      ...(task.reasons || []), ...(task.checks || []), ...(task.limits || []));
    if (controller.evGet) diffId = task.diffId;
    for (const c of caps) {
      if (!details.run || c.runId !== details.run || c.target.kind !== "task" || c.target.id !== task.task ||
          !review.attemptId || c.attemptId !== review.attemptId) continue;
      if (c.op === "task/accept") work(c, "Accept task", false, "y");
      if (c.op === "task/return") work(c, "Return", true, "n");
    }
  }
  const identity = JSON.stringify([kind, f.console.mode, f.act?.card, subject, d?.revision, d?.binding,
    d?.plan?.digest, title, lines, details?.scope, task?.result, diffId,
    actions.map(a => [a.name, a.label, a.key, a.cap && {...a.cap, token: undefined}])]);
  return {identity, key, title, lines: lines.filter(Boolean), editable, actions, diffId};
}
