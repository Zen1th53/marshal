// One instance per mounted thread. Call update(frame, {review, warning}) only
// with ordered authoritative Board frames. update(null) disconnects. destroy()
// retires the view. No queue or authority lives here.
//
// review = {card: frame.act.card, task, attemptId, details: DetailsReply} only when the
// controller knows which task this selection reviews. Never infer it from prose.
// For a delivery card it is {card, delivery: true, details} of the card's run.
// warning = {reason, reading, suggestion} from the host guard, when available.
// Without one its line names a core file that was changed outside Marshal.
// Inject evGet(path), decide(choice, extra, label, shown) and optionally
// work(capability, payload, trigger, shown). The latter must use newWorkRequest
// and the existing preview/confirmation + receipt controller. Return the actual
// Result or journal receipt (including confirm), not a preview or HTTP success.
// Keep the promise open through receipt recovery. Return null only for
// cancellation before dispatch. No automatic resubmission.
//
// mountNotify(menu) adds the "Notify me" switch. Optional
// controller.reveal() brings the card's view to the front.
import "./console-ask.js";
import "./console-reading.js";
import {diffView} from "./console-diff.js";
import {engineName} from "./console-engines.js";

// How long an answer that can be taken back offers that in its own place.
const undoFor = 6000;
// What an answer is, whatever its token and its place.
const actionID = a => a.name || (a.cap ? [a.cap.op, a.cap.target?.id, a.cap.taskId, a.cap.approvalId, a.cap.attemptId].join("/") : a.label);

export function createAttention(root, controller) {
  const doc = root.ownerDocument;
  let current;
  // The frame identifies requests but does not date every kind. Count only
  // the time this view has observed the same request in the queue.
  const observed = new Map();
  let ticker;
  function clearWait() {
    observed.clear();
    if (ticker != null) clearInterval(ticker);
    if (watch != null) clearInterval(watch);
    ticker = watch = null;
  }
  let first, at = ""; // the card's own key, and the other waiting row in view
  let move = null;    // steps from the row in view to another one
  let ghost = null;   // the picture of a card that has just left
  let last = null, aside; // what update was given last, and the end of an Undo
  const redraw = () => { if (last) update(...last); };
  const notice = element("p", "ca-warning");
  notice.setAttribute("role", "status");
  const slot = element("div", "ca-slot");
  // The place moves, not the card in it: a card can be drawn again while it
  // rises, when its evidence arrives.
  const place = element("div", "ca-place");
  slot.append(place);
  // An answer that is on its way holds no card any more. One line says so.
  const saved = element("p", "ca-saved");
  saved.setAttribute("role", "status");
  root.replaceChildren(notice, saved, slot);
  let rising = null, leaving, watch;
  place.addEventListener("animationend", e => { if (e.target === place) settle(); });
  function rise() {
    clearTimeout(rising);
    place.setAttribute("data-enter", "");
    rising = setTimeout(settle, 400); // Where nothing animates.
  }
  function settle() {
    clearTimeout(rising);
    rising = null;
    place.removeAttribute("data-enter");
  }

  function element(tag, cls, text) {
    const node = doc.createElement(tag);
    node.className = cls;
    if (text) node.textContent = text;
    return node;
  }

  // A gone card leaves as a picture: the card itself, its buttons and its open
  // question end at once, and the next card never waits for it.
  function leave() {
    const card = current?.card;
    vanish();
    if (!card?.isConnected || !card.offsetHeight || doc.hidden) return;
    ghost = card.cloneNode(true);
    ghost.className = "ca-face ca-ghost";
    ghost.removeAttribute("tabindex");
    ghost.setAttribute("aria-hidden", "true");
    ghost.setAttribute("inert", "");
    ghost.addEventListener("animationend", vanish);
    leaving = setTimeout(vanish, 150);
    slot.append(ghost);
  }
  function vanish() {
    clearTimeout(leaving);
    ghost?.remove();
    ghost = null;
  }

  function update(frame, {review, warning} = {}, stepped = false) {
    const projection = frame?.console;
    last = [frame, {review, warning}];
    if (projection) front = show;
    const said = notice.textContent;
    notice.textContent = projection?.mode === "manual" && warning?.reason && warning.reading && warning.suggestion
      ? [warning.reason, warning.reading, warning.suggestion].join(" · ") : projection?.status?.coreCopyNotice || "";
    if (notice.textContent !== said) current?.moved();
    const kept = projection && frame.decision?.answerPending ? "Your answer is saved. Marshal has not read it yet." : "";
    if (saved.textContent !== kept) saved.textContent = kept;
    const attention = projection?.attention;
    const primary = attention && selection(frame, attention.kind, review, controller);
    // A question asked in the conversation is read and answered there. It is
    // still announced.
    if (!attention || primary.said && !attention.remaining) {
      clearWait();
      if (projection) arrived(doc, frame, primary && !projection.quietResult ? primary : null);
      if (projection && current) leave();
      else if (!projection) vanish();
      current = move = null;
      if (projection) first = "";
      at = "";
      place.replaceChildren();
      return;
    }
    // Right after "Not now" the card stays a moment, with Undo in its place.
    const undone = primary.actions.find(a => a.name === "choice:delivery.show/");
    if (undone && current?.holding) return;
    if (current?.aside) {
      const left = current.aside.until - performance.now();
      if (undone && left > 0) {
        if (!current.aside.offered) aside = setTimeout(redraw, left);
        current.undo(undone, frame);
        return;
      }
      clearTimeout(aside);
      current.aside = null;
      current.identity = "";
    }
    // Its words, evidence and tokens can change while it waits. Only its key
    // makes it another card.
    const fresh = !!primary.key && primary.key !== first;
    arrived(doc, frame, frame.console.quietResult ? null : primary);
    const rows = [primary.key, ...others(frame, attention, primary)];
    // A new question behind a hand-in should be visible immediately.
    // Only change the viewed row. Inspecting it still takes an owner click.
    const incoming = ["owner", "inbox"].includes(attention.kind) && attention.resultId && rows.slice(1).find(line => {
      const id = frame.inbox.open?.[frame.inbox.lines.indexOf(line)];
      return !observed.has(line) && id && frame.act?.tokens?.["choice:card/open/" + id];
    });
    // The work goes on without an adapter, so its card does not hide a finished
    // order that can be merged. One press leads back to it.
    const merge = attention.kind === "decision" && frame.decision?.kind === "adapter" && rows.slice(1).find(line =>
      line !== unmatched && !observed.has(line) && mergeOffer(frame, line, "", controller).cap);
    for (const key of observed.keys()) if (!rows.includes(key)) observed.delete(key);
    // A question that Marshal dates has waited since then, not since the page opened.
    const waited = attention.kind === "decision" && Date.parse(frame.now) - Date.parse(frame.decision?.since);
    for (const key of rows) if (key && !observed.has(key)) observed.set(key, performance.now() - (key === primary.key && waited > 0 ? waited : 0));
    if (ticker == null && typeof setInterval === "function") {
      ticker = setInterval(() => current?.tick(), 1000);
      watch = setInterval(() => { if (!doc.hidden) current?.steady(); }, 100);
    }
    // Another card takes the first place, and the view goes back to it.
    if (first !== primary.key) at = "";
    if (!at && (incoming || merge) && (!current || current.idle())) at = incoming || merge;
    first = primary.key;
    const row = at ? Math.max(0, rows.indexOf(at, 1)) : 0;
    if (!row) at = "";
    const model = rows[row] === unmatched ? restRow(frame) : row ? waitingRow(frame, at, controller) : primary;
    const matched = rows[1] !== unmatched;
    const count = rows.length < 2 ? null : matched ?
      {text: rows.length + " wait for you · " + (row + 1) + " of " + rows.length, steps: true} :
      {text: row ? "Back to the first card" : attention.remaining + 1 + " wait for you"};
    move = (step, into) => {
      const to = (row + step + rows.length) % rows.length, line = rows[to];
      at = to ? line : "";
      update(frame, {review, warning}, true);
      // The sign itself goes further: where the Board can open that request,
      // its card and its answers come at once. Stepping only looks.
      const id = into && to && rowId(frame, line);
      if (id && frame.act?.tokens?.["choice:card/open/" + id]) controller.openInbox?.(id, frame);
    };
    // A token rotation alone is not resolution. Keep the same editor, selection
    // and scroll position. Invalidate a partially typed shortcut on rotation.
    if (current && current.identity === model.identity) {
      current.shown = rows[row];
      current.refresh(frame, count, model);
      return;
    }
    // The same request with more to show keeps its card and its buttons.
    if (current && !stepped && current.shown === rows[row] && current.adopt(frame, model)) {
      current.refresh(frame, count, model);
      return;
    }
    const inside = slot.contains(doc.activeElement);
    if (current && !stepped && current.shown !== rows[row]) leave();
    current?.close();
    current = cardView(model, frame);
    current.shown = rows[row];
    current.refresh(frame, count, model);
    if (fresh && !row && !doc.hidden) rise();
    place.replaceChildren(current.card);
    current.measure();
    if (inside) current.card.focus({preventScroll: true});
  }

  function show() {
    controller.reveal?.();
    current?.card.focus();
  }

  // cardView draws one card. From top to bottom: what waits and why, the
  // evidence, a note being written, what came of a press, and the answers.
  // The card stands on its answers and grows upward, so nothing that comes
  // later can move them: not the review, the diff, a note or a reply.
  function cardView(model, frame) {
    const card = element("section", "ca-face ca-card");
    card.tabIndex = 0;
    const title = element("h2", "");
    const head = element("div", "ca-head");
    const count = element("button", "ca-count");
    count.type = "button";
    count.onclick = () => { if (live() && go(1, true)) current.sign.focus(); };
    const nav = element("div", "ca-pager");
    nav.setAttribute("role", "group");
    nav.setAttribute("aria-label", "What waits on you");
    const [back, onward] = [["Previous", "‹", -1], ["Next", "›", 1]].map(([label, sign, step]) => {
      const b = element("button", "", sign);
      b.type = "button";
      b.setAttribute("aria-label", label);
      b.onclick = () => { if (live() && go(step)) current.nav(step).focus(); };
      return b;
    });
    const wait = element("span", "ca-wait");
    head.append(title, wait, nav);
    function tick() {
      const seconds = Math.floor((performance.now() - observed.get(current?.shown)) / 1000);
      const two = n => String(n).padStart(2, "0"), min = Math.floor(seconds / 60);
      const label = !model.quiet && !model.progress && seconds >= 0 ? "waits " + (min < 60 ? min : Math.floor(min / 60) + ":" + two(min % 60)) + ":" + two(seconds % 60) : "";
      if (wait.textContent !== label) wait.textContent = label;
    }
    const facts = element("div", "ca-facts");
    facts.onclick = () => measure(); // The whole line of a command can be longer.
    let told;
    function tell() {
      told = JSON.stringify([model.lines, model.command, model.copy, model.asked]);
      const edit = model.actions.find(a => a.edit && a.choice?.id === "requirements.edit");
      facts.replaceChildren(...model.lines.map(line => {
        const key = model.lineKeys?.get(line), name = key && line.split(" · ")[0];
        const words = box => {
          if (!name) return Object.assign(box, {textContent: line});
          box.append(element("b", "", name), element("span", "", line.slice(name.length)));
          return box;
        };
        if (!edit || !key) return words(element("p", model.heads?.has(line) ? "ca-item" : ""));
        // A line of the requirements is changed by a click on it.
        const row = words(element("button", "ca-line"));
        row.type = "button";
        row.setAttribute("data-hint", "Change this line");
        row.onclick = event => {
          if (event?.detail > 1 || !live() || pending || locked) return;
          disarm();
          openEditor(edit, null, key);
        };
        return row;
      }), ...(model.command ? [element("pre", "", model.command)] : []), ...(model.asked ? consoleAsk.show(model.asked) : []), ...(model.copy ? [copyBox(model.copy)] : []));
      if (model.lines.length || model.command || model.asked) facts.tabIndex = 0;
    }
    // What Marshal cannot do from here is given to take along, never to type.
    function copyBox(text) {
      const box = element("div", "ca-copy"), code = element("code", "", text);
      box.append(code);
      const take = button(box, "Copy", async () => {
        try {
          await navigator.clipboard.writeText(text);
          take.textContent = "Copied";
        } catch { // No clipboard on a page without a secure address.
          doc.getSelection?.()?.selectAllChildren(code);
          take.textContent = "Selected";
        }
      });
      take.setAttribute("aria-live", "polite");
      return box;
    }
    // Long facts are cut to keep the answers in view, and a button says so.
    const more = element("div", "ca-more");
    const all = element("button", "", "Show all");
    all.type = "button";
    all.setAttribute("aria-expanded", "false");
    let open = false;
    all.onclick = () => {
      open = !open;
      all.setAttribute("aria-expanded", String(open));
      all.textContent = open ? "Show less" : "Show all";
      facts.className = open ? "ca-facts ca-open" : "ca-facts";
      if (!open) measure();
    };
    function measure() {
      const cut = facts.scrollHeight > facts.clientHeight + 1;
      if (open || cut === !!more.firstChild) return;
      more.replaceChildren(...(cut ? [all] : []));
    }
    const diff = element("div", "ca-diff");
    const note = element("div", "ca-note");
    const status = element("p", "ca-status");
    status.setAttribute("role", "status");
    const actions = element("div", "ca-actions"), answers = element("div", "ca-answers"), tools = element("div", "ca-tools");
    actions.append(answers, tools);
    card.append(head, facts, more, diff, note, status, actions);

    let armed, pending, locked, refused, editor, page;
    const drafts = new Map();
    let readyAt = performance.now() + 400;
    // An answer takes a press only when its button has stood still for half a
    // second, the usual longest double-click. Keys name their answer and do
    // not wait for this.
    let steadyAt = readyAt, ground;
    const moved = () => { steadyAt = performance.now() + 500; };
    // Anything on the page can move the answers: a longer message, a waiting
    // one, a question of another view, the owner's own scrolling. So their place
    // itself is compared, ten times a second and again at the press. A card
    // that rises into its place is no such move, so no place counts until it
    // has arrived.
    function steady() {
      const now = rising === null ? actions.getBoundingClientRect?.() : null;
      if (!now) { ground = null; return; }
      if (ground && (Math.abs(ground.top - now.top) > 1 || Math.abs(ground.left - now.left) > 1)) moved();
      ground = {top: now.top, left: now.left};
    }
    if (typeof ResizeObserver === "function") {
      const sizes = new ResizeObserver(() => { measure(); steady(); });
      sizes.observe(facts);
      sizes.observe(card);
    }
    const live = () => current?.card === card && card.isConnected && !card.closest("[hidden], [inert]");
    const message = (text, same) => { status.textContent = text; status.className = same ? "ca-status ca-same" : "ca-status"; };
    function disarm() {
      if (armed) message("");
      armed = null;
    }
    // go shows another waiting row. It answers nothing. A request on its way
    // and a note being written keep their card.
    function go(step, into) {
      if (!nav.firstChild || pending) return false;
      if (editor?.input?.value) {
        message("Send or cancel your note first.");
        return false;
      }
      disarm();
      move(step, into);
      return true;
    }
    function disableActions(value) {
      for (const control of answers.children) {
        if (value) control.setAttribute("aria-disabled", "true");
        else control.removeAttribute("aria-disabled");
      }
    }
    // adopt takes later words and evidence of the same request into this
    // card. Every answer that stands keeps its place; a new one comes after.
    function adopt(next, updated) {
      const same = (a, b) => actionID(a) === actionID(b) && a.label === b.label;
      if (!model.key || model.key !== updated.key || locked || model.quiet !== updated.quiet ||
          model.actions.some((a, i) => !updated.actions[i] || !same(a, updated.actions[i])) ||
          model.result !== undefined && model.result !== updated.result ||
          model.diffs.length && JSON.stringify(model.diffs) !== JSON.stringify(updated.diffs)) return false;
      if (updated.moving !== model.moving) return false;
      updated.actions.forEach((a, i) => {
        const old = model.actions[i];
        if (old) updated.actions[i] = Object.assign(old, {run: a.run, cap: a.cap, choice: a.choice});
      });
      disarm();
      const words = told;
      model = updated;
      // Words that change under the pointer are read before they are answered.
      // What only comes after them, as the review does, changes no answer.
      draw();
      const now = JSON.parse(told)[0], was = JSON.parse(words)[0];
      if (was.some((line, i) => line !== now[i])) {
        moved();
        readyAt = performance.now() + 400;
      }
      current.identity = model.identity;
      return true;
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
      // The Board refused a click because the card's words had just moved, and
      // did nothing. This card stays in its place, so it takes answers again.
      if (refused !== undefined && refused !== next.act.card) {
        refused = undefined;
        locked = false;
        disableActions(false);
        message("The figures changed. Choose again.");
      }
      if (model !== updated && JSON.stringify([updated.lines, updated.command, updated.copy, updated.asked]) !== told) {
        Object.assign(model, {lines: updated.lines, command: updated.command, copy: updated.copy, asked: updated.asked, lineKeys: updated.lineKeys});
        tell();
        measure();
      }
      tick();
      count.textContent = remaining?.text || "";
      const shown = !remaining ? [] : remaining.steps ? [back, count, onward] : [count];
      if (nav.children.length !== shown.length) nav.replaceChildren(...shown);
    }
    function button(parent, label, run, primary = false) {
      const b = element("button", primary ? "ca-primary" : "", label);
      b.type = "button";
      const answer = parent === answers;
      // The press counts, not its release: pressing can itself move the card.
      let early = false;
      if (answer) b.addEventListener("pointerdown", e => { steady(); early = e.timeStamp < steadyAt; });
      b.onclick = e => {
        if (!live() || !card.contains(b) || pending || locked) return;
        // detail counts the clicks of a mouse or a finger. A key has none.
        if (e?.detail > 1) return;
        if (answer && e?.detail && early) return message("The buttons had just moved. Press again.");
        disarm();
        run(b);
      };
      parent.append(b);
      return b;
    }
    // The pressed button keeps its words and its place. It says what became
    // of the press by its look, and the line above says it in words.
    function press(trigger, state) {
      if (state) trigger.setAttribute("data-state", state);
      else trigger.removeAttribute("data-state");
    }

    // Only a new authoritative snapshot can replace this item. Even "done"
    // can be an intermediate prompt, and a queued command may still fail.
    async function send(action, trigger, extra = {}) {
      if (!live() || pending || locked || performance.now() < readyAt) return;
      const shown = frame;
      const token = shown.act?.tokens[action.name];
      pending = true;
      current.holding = action.choice?.value === "defer";
      press(trigger, "sending");
      disableActions(true);
      message("Sending…", true);
      if (editor?.input) editor.input.readOnly = true;
      let result;
      try {
        result = await action.run(shown, extra, trigger);
      } catch {
        // An interrupted transport says nothing about application.
      }
      if (current?.card !== card) return;
      pending = false;
      current.holding = false;
      if (locked) return;
      press(trigger);
      disableActions(false);
      if (editor?.input) editor.input.readOnly = false;
      if (result === null) { // Controller cancelled the preview before submission.
        message("");
        return;
      }
      if (result?.status === "refused" || result?.status === "stale") {
        message(result.text || result.result || "Review the current card and try again.");
        if (result.status === "stale") {
          locked = true;
          if (model.moving) refused = shown.act.card;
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
        press(trigger, "done");
        message(result.result || result.text || "Done.", /^done\.?$/i.test(result.result || result.text || "Done."));
        if (action.changes) message((result.result || result.text || "Sent to the Marshal.") + " Nothing is delivered until you choose Deliver.");
        if (action.dismiss || action.changes || action.cap?.op === "run/plan.comment") {
          drafts.clear();
          closeEditor();
          press(trigger);
          (action.button || answers.firstChild)?.focus();
          return;
        }
        // These only show something. The card still waits for its answer.
        if (action.stays || action.choice?.id === "inbox.inspect" || action.name === "choice:pause/details/") {
          press(trigger);
          return;
        }
        // A delivery that is set aside can be taken back.
        if (action.choice?.value === "defer") current.aside = {trigger, until: performance.now() + undoFor};
      } else {
        const waiting = ["sent", "queued", "started", "applying"].includes(result?.status);
        if (waiting) press(trigger, "sending");
        message(waiting ? "Marshal is on it…" : "Nobody knows yet whether this was done. Reload this page before you choose again.");
      }
      locked = true;
      disableActions(true);
      if (current.aside) redraw();
    }
    // undo turns the pressed button into the way back, as long as it is there.
    let way;
    function undo(back, next) {
      const {trigger, offered} = current.aside;
      frame = next;
      way = back;
      if (offered) return;
      current.aside.offered = true;
      press(trigger);
      if (trigger.offsetWidth) trigger.style.minWidth = trigger.offsetWidth + "px";
      trigger.textContent = "Undo";
      trigger.removeAttribute("aria-disabled");
      message("Set aside. It waits for you here.");
      trigger.onclick = async event => {
        if (event?.detail > 1 || pending || !live()) return;
        pending = true;
        press(trigger, "sending");
        let result;
        try { result = await way.run(frame, {}, trigger); } catch { /* The next frame shows the state. */ }
        pending = false;
        if (current?.card !== card) return;
        press(trigger);
        if (!["done", "started"].includes(result?.status)) message(result?.text || "It could not be brought back.");
      };
    }

    function closeEditor() {
      const action = editor?.action;
      editor = null;
      note.replaceChildren();
      action?.button?.setAttribute("aria-expanded", "false");
    }
    function openEditor(action, confirm, line) {
      disarm();
      if (editor && editor.action === action && !confirm && !line) return cancel();
      closeEditor();
      action.button?.setAttribute("aria-expanded", "true");
      const edit = action.choice?.id === "requirements.edit";
      const back = action.cap?.op === "task/return";
      const plan = action.cap?.op === "run/plan.comment";
      const reason = confirm?.text && /^Reason then Enter:\s*$/.test(confirm.prompt || "");
      const prompt = action.why && action.plan ? "What should change in the plan?" : action.why ? "Why not? Your words go with the answer." : confirm ? reason ? "Why not? Marshal reads your reason." : confirm.prompt || confirm.label :
        edit ? "New text" : plan ? "What should change in the plan?" :
          action.changes ? "What should change before delivery?" : "What should change?";
      message(prompt, !confirm || confirm.text);
      editor = {action, confirm};
      let input, chosen = line || (model.editable.find(l => !l.text || l.text === "—") || model.editable[0])?.key;
      if (edit) {
        const picks = element("div", "ca-picks");
        picks.setAttribute("role", "group");
        picks.setAttribute("aria-label", "Requirement");
        const all = model.editable.map(l => {
          const b = button(picks, l.label || l.key, () => {
            chosen = l.key;
            mark();
            restore();
            input.focus();
          });
          return [l.key, b];
        });
        const mark = () => all.forEach(([key, b]) => b.setAttribute("aria-pressed", String(key === chosen)));
        mark();
        note.append(picks);
      }
      const key = () => edit ? chosen : action.label + prompt;
      function restore() {
        const at = edit && model.editable.find(l => l.key === chosen);
        input.value = drafts.get(key()) ?? (at && at.text !== "—" ? at.text : "");
      }
      if (!confirm || confirm.text) {
        input = editor.input = element("textarea", "");
        input.rows = plan ? 4 : 2;
        input.placeholder = prompt;
        input.setAttribute("aria-label", prompt);
        if (action.changes) input.maxLength = (frame.act.sayMax || 2000) - notYet.length;
        restore();
        input.oninput = () => drafts.set(key(), input.value);
        note.append(input);
      }
      const row = element("div", "ca-send");
      note.append(row);
      const submit = button(row, (action.why && (action.plan ? "Send this change" : action.why + ", with these words") || (reason ? "Deny with this reason" : confirm?.label)) || (back ? "Send back" : action.changes ? "Send" : "Send the edit"), b => {
        const text = input?.value || "";
        if ((action.changes || action.why) && !text.trim()) {
          message(prompt);
          input.focus();
          return;
        }
        submitAction(action, b, confirm ? {confirmed: true, text} :
          edit ? {line: chosen, text} : back ? {reason: text} : {text});
      }, true);
      // As in the message box: Enter sends, and with Shift it is a new line.
      if (action.why) input.onkeydown = e => {
        if (e.key !== "Enter" || e.shiftKey || e.isComposing || e.repeat) return;
        e.preventDefault();
        submit.click();
      };
      button(row, "Cancel", cancel);
      (input || submit).focus();
    }

    function cancel() {
      const {action, confirm} = editor;
      if (confirm && frame.act.tokens["choice:card/dismiss/"] && controller.dismiss) {
        return send({dismiss: true, button: action.button, run: shown => controller.dismiss(shown)}, note.lastChild.lastChild);
      }
      closeEditor();
      message("");
      action.button.focus();
    }
    function submitAction(action, b, extra) {
      if (action.spent && action.spent === frame.act.tokens[action.name]) {
        message("Marshal still reads your last answer. Press again in a moment.");
        return;
      }
      return send(action, b, extra);
    }
    function choose(action) {
      if (performance.now() < readyAt) return;
      if (action.open) action.open();
      else if (action.edit) openEditor(action);
      // A No beside the written words means them too.
      else if (action.choice?.no && editor?.action.why && editor.input.value.trim()) submitAction(action, action.button, {text: editor.input.value});
      else submitAction(action, action.button);
    }
    // The way to the changes is no answer: it stands apart, at the end of the
    // row, and its place is kept from the start where a review is on its way.
    const kept = element("span", "ca-look");
    const look = element("button", "ca-look", "Open diff");
    look.type = "button";
    look.onclick = event => {
      if (event?.detail > 1 || !live() || pending || !model.diffs.length) return;
      disarm();
      if (page) closeDiff();
      else openDiff();
    };
    function closeDiff() {
      const inside = diff.contains(doc.activeElement);
      page?.close();
      page = null;
      look.textContent = "Open diff";
      look.setAttribute("aria-expanded", "false");
      if (inside) look.focus();
    }
    function openDiff() {
      const focus = card.contains(doc.activeElement);
      look.textContent = "Close diff";
      look.setAttribute("aria-expanded", "true");
      page = diffView({get: controller.evGet, sources: model.diffs, note: model.diffNote, doc,
        alive: () => live() && !pending,
        onStale() {
          locked = true;
          disableActions(true);
          message("The reviewed result changed. Review the updated card.");
          controller.refresh?.();
        },
        onLoad() {
          if (focus && live() && (doc.activeElement === card || doc.activeElement === look)) page?.focus();
        }});
      diff.replaceChildren(page.element);
      page.open(0);
    }
    function draw() {
      card.setAttribute("aria-label", [model.title, model.command || model.asked?.command].filter(Boolean).join(" · "));
      for (const [name, on] of [["data-compact", model.compact], ["data-result", model.quiet], ["data-list", model.list], ["data-planner", model.planner]]) {
        if (on) card.setAttribute(name, "");
        else card.removeAttribute(name);
      }
      if (title.textContent !== model.title) title.textContent = model.title;
      if (JSON.stringify([model.lines, model.command, model.copy, model.asked]) !== told) tell();
      model.actions.forEach((action, i) => {
        if (action.button) return;
        action.button = button(answers, action.label, () => choose(action), i === model.main && !model.list);
        if (action.edit) action.button.setAttribute("aria-expanded", "false");
        if (/^[1-9]$/.test(action.key || "")) action.button.setAttribute("data-key", action.key);
        if (action.key && model.actions.filter(a => a.key === action.key).length === 1) {
          const keys = action.key + (/^[1-9]$/.test(action.key) ? "" : " then Enter");
          action.button.setAttribute("data-hint", "On the card, " + keys);
        }
        if (pending || locked) action.button.setAttribute("aria-disabled", "true");
      });
      const way = model.diffs.length ? look : model.awaits ? kept : null;
      if (tools.firstChild !== way) tools.replaceChildren(...(way ? [way] : []));
      if (current?.card === card) measure();
    }

    card.addEventListener("focusout", disarm);
    card.onkeydown = e => {
      if (e.defaultPrevented || !live()) return;
      // Keep legacy document shortcuts out of this card, including during
      // arming, loading and editing. Leave text entry and native file keys alone.
      if (e.key === "Enter" || /^[yn1-9]$/.test(e.key)) e.stopPropagation();
      // A held Enter that opened this card, or sent something, answers nothing.
      if (e.key === "Enter" && e.target.tagName === "BUTTON" && (e.repeat || performance.now() < readyAt)) e.preventDefault();
      if (e.key === "Escape" && !pending && !locked && (editor || page || armed)) {
        e.preventDefault();
        e.stopPropagation();
        if (armed) disarm();
        else if (editor) cancel();
        else { closeDiff(); look.focus(); }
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
          pending || locked || editor || performance.now() < readyAt) {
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
    draw();
    return {card, moved, steady, tick, identity: model.identity, refresh, measure, adopt, undo, aside: null, close: () => page?.close(),
      idle: () => !pending && !editor && !armed && !page, sign: count, nav: step => step < 0 ? back : onward};
  }

  return {update, destroy() {
    clearWait();
    clearTimeout(aside);
    if (front === show) front = null;
    current = move = null;
    vanish();
    settle();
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

// Sound is an explicit opt-in. The browser and OS may still silence it.
function enabled(kind) {
  try {
    const value = localStorage.getItem(notifyKey + "-" + kind);
    return kind === "sound" ? value === "on" : value !== "off";
  } catch { return kind !== "sound"; }
}

function mayNotify(doc, kind) {
  return doc.hidden && wanted() && permission() === "granted" && enabled(kind);
}

// Activity notices never carry a task, command, link or error text.
export function notifyActivity(kind, key, message, place = "activity") {
  if (!mayNotify(document, kind)) return;
  try {
    const notice = new Notification("Marshal", {
      body: message, tag: "marshal-" + kind + "-" + digest(key), silent: !enabled("sound")
    });
    notice.onclick = () => {
      window.focus();
      notice.close();
      location.hash = "#console" + (place === "chat" ? "" : "/" + place);
    };
  } catch { /* Page notices are unavailable in some browsers. */ }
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
  if (!mayNotify(doc, "decision")) return;
  const line = text => String(text || "").replace(/[\p{Cc}\p{Cf}\s]+/gu, " ").trim();
  const project = line(frame.top?.project), title = line(model.noticeTitle);
  try {
    const mine = note = new Notification((project ? project + ": " : "") + "Marshal waits for your answer", {
      // A title is masked already. One with an address in it stays out.
      body: /:\/\//.test(title) ? "" : Array.from(title).slice(0, 120).join(""),
      // Two tabs of one Board show one notice.
      tag: "marshal-" + digest(model.key), silent: !enabled("sound")
    });
    mine.onclick = () => {
      window.focus();
      mine.close();
      if (note === mine) note = null;
      if (front) front();
      else location.hash = "#console";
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
  control.className = "ca-notify cv-switch";
  control.setAttribute("role", "switch");
  const words = doc.createElement("span");
  // The shared drawing of a switch stands before its words.
  const flip = () => {
    const i = doc.createElement("i");
    i.setAttribute("aria-hidden", "true");
    return i;
  };
  control.append(flip(), words);
  const options = menu.querySelector("#notice-options");
  const switches = options?.querySelectorAll("[data-notice]") || [];
  for (const button of switches) {
    button.classList.add("ca-notify");
    button.classList.add("cv-switch");
    if (button.firstElementChild?.tagName !== "I") button.insertBefore(flip(), button.firstChild);
    const kind = button.dataset.notice;
    button.onclick = () => {
      try { localStorage.setItem(notifyKey + "-" + kind, enabled(kind) ? "off" : "on"); }
      catch { /* Keep the stored choice. */ }
      sync();
    };
  }
  let asking = false;
  function sync() {
    const active = wanted() && permission() === "granted";
    if (options) options.hidden = !active;
    for (const button of switches) button.setAttribute("aria-checked", String(enabled(button.dataset.notice)));
    if (!active || !enabled("decision")) closeNote();
    const blocked = permission() === "denied";
    control.setAttribute("aria-checked", String(active));
    if (blocked) control.setAttribute("aria-disabled", "true");
    else control.removeAttribute("aria-disabled");
    words.textContent = blocked ? "Notify me: blocked by the browser" : "Notify me";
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
  menu.insertBefore(control, options || menu.lastElementChild);
}

// others lists the waiting rows behind the card, in the Board's order. The
// Board names the card's own row when it has one. When the rows do not add up
// to the Board's count, none of them is stepped to on its own: one row stands
// for the rest, so that the count is still seen and leads somewhere.
const unmatched = "\0rest";
function others(f, attention, model) {
  const rows = waitingRows(f, attention, model);
  return rows || (attention.remaining > 0 ? [unmatched] : []);
}

function waitingRows(f, attention, model) {
  const rows = (f.inbox?.lines || []).slice(), beside = f.inbox?.beside || [];
  // Cards without a line in the inbox come after those that have one.
  const all = rows.concat(beside), left = attention.remaining - beside.length;
  if (!(attention.remaining > 0) || left < 0 || new Set(all).size !== all.length || all.some(row => !row)) return null;
  const selected = attention.kind === "decision" && f.inbox.selected;
  if (selected && f.inbox.open?.includes(selected)) rows.splice(f.inbox.open.indexOf(selected), 1);
  else if (attention.kind === "inbox") rows.shift();
  else {
    const said = [f.nowLine?.fromYou, model.noticeTitle, model.title, ...model.lines].filter(Boolean);
    const own = rows.filter(row => said.some(text => row === text || row.endsWith(" " + text)));
    if (own.length > 1) return null;
    if (own.length) {
      rows.splice(rows.indexOf(own[0]), 1);
      // The Board can count the card beside its own row.
      if (rows.length === left - 1) return rows.concat(beside);
    }
  }
  return rows.length === left ? rows.concat(beside) : null;
}

// mergeOffer is the button for a hand-in that waits for its merge.
function mergeOffer(f, words, runId, controller) {
  const task = /^(\S+) waits for your merge(?: ·|$)/.exec(words)?.[1];
  const caps = task && controller.work && f.act?.card ? (f.settingsActions?.capabilities || []).filter(c =>
    c.token && c.op === "manual/merge" && c.target.kind === "run" && c.taskId === task &&
    c.runId === c.target.id && (!runId || c.runId === runId)) : [];
  return {line: words, task, cap: caps.length === 1 ? caps[0] : null};
}

// What a tool of the engine does, asked in plain words. Its file or command
// stands on a line of its own.
const toolAsk = {
  Write: "Let Marshal write this file?", Edit: "Let Marshal change this file?",
  MultiEdit: "Let Marshal change this file?", NotebookEdit: "Let Marshal change this notebook?",
  Read: "Let Marshal read this file?", Bash: "Let Marshal run this command?",
  WebFetch: "Let Marshal open this address?", WebSearch: "Let Marshal search the web for this?",
};

// runOffer is the button for a step that is the owner's to order: a build, or after the
// last merge the final check or the delivery. It is offered only when the Board offers
// exactly that step.
function runOffer(f, words, runId, controller) {
  // A build that was stopped, or not started yet, waits for the owner's order. The
  // words name the task; which task can be built is the Board's to say.
  if (/\bready to build\b|\bbuild it again\b|\bbuild ended without a result\b/i.test(words)) {
    const named = words.split(/[^\w.-]+/).map(w => w.replace(/\.$/, ""));
    const offers = controller.work && f.act?.card ? (f.settingsActions?.capabilities || []).filter(c =>
      c.token && c.op === "manual/build" && c.target.kind === "run" && c.taskId && named.includes(c.taskId) &&
      c.runId === c.target.id && (!runId || c.runId === runId)) : [];
    return offers.length === 1 ? {cap: offers[0], label: /build was interrupted/i.test(words) ? "Continue" : "Build " + offers[0].taskId} : null;
  }
  const step = /^every task is merged: (run the final check|close the run to deliver it)/.exec(words)?.[1];
  const op = step && (step.startsWith("run") ? "manual/check" : "manual/close");
  const caps = op && controller.work && f.act?.card ? (f.settingsActions?.capabilities || []).filter(c =>
    c.token && c.op === op && c.target.kind === "run" && c.runId === c.target.id && (!runId || c.runId === runId)) : [];
  return caps.length === 1 ? {cap: caps[0], label: op === "manual/check" ? "Run the final check" : "Deliver the run"} : null;
}

// checkOffer is a build whose check failed: what went wrong, and the ways on
// that the Board offers for exactly that task.
function checkOffer(f, words, runId, controller) {
  const failed = /^(\S+): check failed: ([^]*?) — not offered for merge\b/i.exec(words);
  if (!failed) return null;
  const task = failed[1], ways = [];
  const caps = controller.work && f.act?.card ? (f.settingsActions?.capabilities || []).filter(c =>
    c.token && (!runId || c.runId === runId)) : [];
  for (const [op, label] of [["manual/build", "Build again"], ["task/return", "Return"]]) {
    const own = caps.filter(c => c.op === op && (op === "task/return" ? c.target.kind === "task" && c.target.id === task :
      c.target.kind === "run" && c.runId === c.target.id && c.taskId === task));
    if (own.length === 1) ways.push({cap: own[0], label, edit: op === "task/return"});
  }
  return {title: "The check of " + task + " failed", ways,
    lines: [failed[2], ways.length ? "It is not merged. Build it again, or return it with a note." : "It is not merged."]};
}

// rowId is what opens the card of a waiting row, also of one without a line in
// the inbox.
function rowId(f, line) {
  const at = f.inbox?.lines?.indexOf(line) ?? -1;
  return at >= 0 ? f.inbox.open?.[at] : f.inbox?.besideOpen?.[f.inbox.beside?.indexOf(line)];
}

// waitingRow is another row in the card's place: its words, and only the
// actions the Board offers for exactly that row. The card's review evidence
// and its answers belong to the card and are never shown here.
function waitingRow(f, line, controller) {
  const actions = [], offer = mergeOffer(f, line, "", controller);
  const id = rowId(f, line), name = "choice:card/open/" + id;
  if (id && f.act?.tokens[name] && controller.openInbox) {
    actions.push({name, label: "Inspect request", run: shown => controller.openInbox(id, shown)});
  }
  if (offer.cap) {
    actions.push({cap: offer.cap, label: "Merge " + offer.task, edit: false,
      run: (shown, payload, trigger) => controller.work(offer.cap, payload, trigger, shown)});
  }
  const check = checkOffer(f, line, "", controller);
  for (const way of check?.ways || []) {
    actions.push({...way, run: (shown, payload, trigger) => controller.work(way.cap, payload, trigger, shown)});
  }
  if (check && controller.go) actions.push({label: "Open Tasks", open: () => controller.go("tasks")});
  const title = check ? check.title : "Also waiting on you", lines = check ? check.lines : [offer.line];
  if (f.inbox.beside?.includes(line) && !actions.length) lines.push("Answer the first card. This one then takes its place.");
  const identity = JSON.stringify(["row", f.act?.card, line,
    actions.map(a => [a.name, a.label, a.cap && {...a.cap, token: undefined}])]);
  return {identity, title, lines, editable: [], actions, diffs: []};
}

// restRow is all that waits when it cannot be told apart from the card.
function restRow(f) {
  const lines = [...new Set((f.inbox?.lines || []).filter(Boolean))];
  lines.push("Answer the first card. The next one then takes its place.");
  return {identity: JSON.stringify(["rest", f.act?.card, lines]), title: "Everything that waits on you",
    lines, editable: [], actions: [], diffs: []};
}

// The words before a reason sent from a delivery card.
const notYet = "Do not deliver this result yet. It needs changes first: ";

// A sentence begins with a capital, the name of a task or a file stays as it is.
const upper = text => /^[a-z]+(?:[ ,:]|$)/.test(text || "") ? text[0].toUpperCase() + text.slice(1) : text;

// Project only the selected detail. In particular, a saved answer can still
// occupy frame.decision while attention points elsewhere.
function selection(f, kind, review, controller) {
  const d = kind === "decision" && !f.decision?.answerPending ? f.decision : null;
  const actions = [], lines = [];
  const editable = (d?.lines || []).filter(l => l.key);
  const tokens = f.act?.tokens || {};
  const caps = controller.work && f.act?.card ? (f.settingsActions?.capabilities || []).filter(c => c.token) : [];
  let title = "Waiting on you", diffs = [], diffNote = "", subject, command = "", copy = "", asked = null, planner = false;
  const lineKeys = new Map(), heads = new Set();

  function work(cap, label, edit) {
    actions.push({cap, label, edit,
      run: (shown, payload, trigger) => controller.work(cap,
        cap.approvalId ? {...payload, approvalId: cap.approvalId} : payload, trigger, shown)});
  }
  function offerCheck(words) {
    const check = checkOffer(f, words, f.console.attention.runId, controller);
    if (!check) return false;
    title = check.title;
    lines.push(...check.lines);
    for (const way of check.ways) work(way.cap, way.label, way.edit);
    if (controller.go) actions.push({label: "Open Tasks", open: () => controller.go("tasks")});
    return true;
  }
  function offerHandIn(offer, line = offer.line) {
    const a = f.console.attention;
    if (!offer.line.startsWith("Not reviewed:")) {
      lines.push(line);
      if (offer.cap) {
        title = "Merge " + offer.task + "?";
        work(offer.cap, "Merge " + offer.task, false);
      }
      return;
    }
    title = offer.line;
    if (!a.runId || !a.attemptId || !a.taskId || !a.resultId) return;
    for (const [op, label] of [["manual/review", "Review again"], ["manual/merge", "Merge without a review"], ["task/return", "Return"]]) {
      const matches = caps.filter(c => c.op === op && c.runId === a.runId &&
        (op === "task/return" ? c.target.kind === "task" && c.target.id === a.taskId :
          c.target.kind === "run" && c.target.id === a.runId && c.taskId === a.taskId) &&
        (op === "manual/merge" || c.attemptId === a.attemptId));
      if (matches.length === 1) work(matches[0], label, op === "task/return");
    }
  }
  if (d) {
    title = d.title || title;
    // A command is read on a line of its own.
    command = d.kind === "inbox" && /^Allow command ([^]+)\?$/.exec(title)?.[1] || "";
    if (command) title = "Allow this command?";
    // The engine's own name of a tool is not a word for the owner.
    const tool = d.kind === "inbox" && /^Allow marshal-tool (\S+)(?: ([^]+))?\?$/.exec(title);
    if (tool) {
      title = toolAsk[tool[1]] || "Let Marshal use " + tool[1] + "?";
      command = tool[2] || "";
    }
    if (title === "Allow credential read?") {
      title = "Allow reading this file once? It holds secrets.";
      command = d.summary;
    }
    const question = d.kind === "ask" && d.title?.startsWith("Marshal asks · ") && d.lines?.[0];
    const inTitle = question?.text && !question.label && !question.key && !question.note;
    if (inTitle) {
      // The title says what is asked. The command or the changed lines stand under it.
      const ask = consoleAsk.read(question.text, question.plan);
      title = ask.lead;
      if (title !== question.text) asked = ask;
    }
    const helper = inTitle && d.summary === "your answer goes to the Marshal chat as your own message";
    // The corner names keys, or what the card says anyway.
    lines.push(helper || tool || command === d.summary ? "" : upper(d.summary), upper(d.changedNote), d.selfApproval);
    if (d.kind === "inbox" && d.choices?.length) lines.push("Answer with a button here. A yes or no in the conversation does not count.");
    for (const node of d.nodes || []) lines.push([node.name, node.sub, node.changed && "changed by this goal"].filter(Boolean).join(" · "));
    for (const l of d.lines || []) {
      if (inTitle && l === question) continue;
      // This text names the Accept itself, and a note can bring its own dot.
      const line = [l.label === "After Accept" ? "" : l.label || l.key, l.text?.replace(/^undo: /, "Undo: "), l.note?.replace(/^·\s*/, "")].filter(Boolean).join(" · ");
      lines.push(line);
      if (l.key) lineKeys.set(line, l.key);
    }
    if (d.plan) {
      lines.push([d.plan.id, "version " + d.plan.version].join(" · "));
      for (const task of d.plan.tasks || []) {
        const name = [task.id, task.title].join(" · ");
        lines.push(name);
        heads.add(name);
        if (task.dependsOn?.length) lines.push("After " + task.dependsOn.join(", "));
        if (task.files?.length) lines.push(task.files.join(", "));
        for (const criterion of task.criteria || []) lines.push("Done when " + criterion);
        lines.push(...(task.checks || []));
      }
    }
    for (const c of d.choices || []) {
      const name = "choice:" + c.id + "/" + (c.value || "");
      const edit = c.id === "requirements.edit";
      // This one only opens the tasks. It asks nothing of the Board.
      if (c.id === "next.details" && controller.go) {
        actions.push({label: "View the work", open: () => controller.go("tasks")});
        continue;
      }
      if (!controller.decide || !f.act?.card || !d.revision || !tokens[name] || c.local ||
          c.id === "architecture.accept-without-diagram" || (edit && !editable.length)) continue;
      const owner = c.id === "from-you.decide" || c.id === "setting-raise.decide";
      const seen = d.kind === "finished" && c.id === "finished.seen";
      const offer = d.kind === "limit-low" && c.id === "limit-low.continue";
      const wait = d.kind === "limit-low" && c.id === "limit-low.wait";
      if (c.id === "limit-low.continue" && (!offer || !c.value)) continue;
      if (!owner && !inTitle && !seen && !offer && !wait && c.id !== "delivery.show" && !lines.some(Boolean)) continue;
      // Only the Board names a continuation target. The click spends the
      // exact choice token and waits for its receipt like any other decision.
      const label = seen ? "Mark as seen" : offer ? "Continue on " + c.value :
        /^open in browser$/i.test(c.label) ? "Open the map" : upper(c.label.replace(/ in the Web Board$/, ""));
      const key = d.kind === "ask" && /^[1-9]$/.test(c.key) ? c.key : undefined;
      // A change of a plan says nothing without its words.
      const onlyWords = d.words && c.onlyWords, plan = !!question?.plan;
      if (!onlyWords) actions.push({choice: c, label, key, name, edit,
        run: (shown, extra) => controller.decide(c, extra, label, shown)});
      // A No can say why in the same step.
      if (d.words && c.no) {
        actions.push({choice: c, label: onlyWords ? label : plan ? "Change it" : label + ", and say why", key: onlyWords ? key : undefined, name: name + "#why", why: label, plan, edit: true,
          run: (shown, extra) => controller.decide(c, extra, label, shown)});
      }
    }
    const comment = caps.find(c => c.op === "run/plan.comment" && c.target.kind === "run");
    if (d.plan && comment) work(comment, "Request plan edits", true);
    // Merged work has no task to return, and the plan cannot be amended while
    // delivery waits. The Marshal takes the reason and proposes the change.
    // In Manual the reason goes to the chat like any other message.
    const intake = d.kind === "delivery" && ["run/goal.intake", "run/chat.send"].map(op =>
      caps.find(c => c.op === op && c.runId && c.runId === f.currentRunId)).find(Boolean);
    if (intake) {
      actions.push({cap: intake, label: "Ask for changes", edit: true, changes: true,
        run: (shown, payload, trigger) => controller.work(intake, {text: notYet + payload.text.trim()}, trigger, shown)});
    }
  } else if (kind === "pause" && f.paused) {
    const p = f.paused;
    title = (p.title || title).replace(/· (claude|codex|agy|antigravity|opencode)\b/, (_, id) => "· " + engineName(id));
    // The sign-in is the engine's own program, on the computer of Marshal.
    const signin = p.kind === "auth" && /^(\S+)( is not signed in for workers\.) To sign in, (?:run|start) (.+?)(?: \(or set \w+\))?(?: to sign in again)?\.$/.exec(p.cause || "");
    // The words that add the task for a refused final check are the owner's to
    // say in the chat. Here a button says them.
    const said = /^In chat, say “([^”]+)” to add a Final check fix task\./.exec(p.will || "");
    const chat = said && controller.work && caps.find(c => c.op === "run/chat.send" && c.runId && c.runId === f.currentRunId);
    const will = chat ? "Marshal can add a task to this run that fixes what the check found." : p.will?.replace(/ ?Press y to [^.]+\./, "");
    // The button is there, so no key is named. A cause can begin with a command.
    lines.push(signin ? engineName(signin[1]) + signin[2] : p.cause, upper(p.resets), upper(will), upper(p.room), p.run);
    for (const task of p.tasks || []) lines.push([task.title, task.progress, task.kept].filter(Boolean).join(" · "));
    if (signin) {
      lines.push("Sign in on the computer where Marshal runs.");
    }
    // Delegate pause confirmation (including safety stop) to its own controller.
    if (!f.decision && controller.pause && controller.cardButtons) {
      // The raw error is there to be read. It comes after every answer.
      const buttons = controller.cardButtons(f);
      const last = b => b.key === "d";
      const stop = p.actions?.some(a => a.key === "x") && !buttons.some(b => b.key === "x") && caps.find(c => c.op === "run/stop");
      for (const b of [...buttons.filter(b => !last(b)), ...buttons.filter(last)]) {
        if (last(b) && stop) work(stop, "Stop", false);
        if (b.section && controller.go) actions.push({label: b.label, open: () => controller.go(b.section)});
        const op = /^[1-4]$/.test(b.key) ? "check-" + b.key :
          {y: "continue", "⏎": "continue", w: "wait", d: "details", n: "accept-na", k: "drop-task", b: "keep", t: "change", x: "stop"}[b.key];
        const name = "choice:pause/" + op + "/";
        if (!op || !tokens[name]) continue;
        const move = p.kind === "quota" && op === "continue" && /^move to (\S+)$/i.exec(b.label);
        actions.push({name, label: move ? "Move to " + upper(move[1]) : b.label, run: shown => controller.pause(b, shown)});
      }
      const verify = signin && caps.find(c => c.op === "team/provider.verify" && c.target.id === signin[1]);
      if (verify) {
        actions.splice(1, 0, {cap: verify, label: "Check it again", stays: true,
          run: (shown, payload, trigger) => controller.work(verify, {provider: verify.target.id}, trigger, shown)});
      }
      if (chat) {
        actions.splice(1, 0, {cap: chat, label: "Add a fix task",
          run: (shown, payload, trigger) => controller.work(chat, {text: said[1]}, trigger, shown)});
      }
      if (stop && !buttons.some(last)) work(stop, "Stop", false);
    }
  } else if (kind === "approval") {
    const a = (f.approvals || []).find(a => a.awaiting === "owner" && a.status === "requested" &&
      (!a.expiresAt || Date.parse(a.expiresAt) > Date.parse(f.now)));
    if (a) {
      subject = a.id;
      title = a.taskId ? "The worker of " + a.taskId + " asks for your approval" : "A worker asks for your approval";
      lines.push(a.reason, a.destination, a.waiting?.label, a.expiresAt && "Ends at " + new Date(a.expiresAt).toTimeString().slice(0, 5));
      command = a.command || "";
      const cap = caps.find(c => c.op === "task/approve-task" && c.approvalId === a.id && c.target.id === a.taskId);
      if (cap) work(cap, "Approve", false);
      const no = caps.find(c => c.op === "task/deny-task" && c.approvalId === a.id && c.target.id === a.taskId);
      if (no) work(no, "Deny", false);
    }
  } else if (kind === "inbox") {
    subject = f.inbox?.open?.[0];
    const words = f.inbox?.lines?.[0] || f.inbox?.next || "";
    if (!offerCheck(words)) offerHandIn(mergeOffer(f, words, f.console.attention.runId, controller));
    const name = "choice:card/open/" + subject;
    if (subject && tokens[name] && controller.openInbox) {
      actions.push({name, label: "Inspect request", run: shown => controller.openInbox(subject, shown)});
    }
  } else if (kind === "chat" || kind === "owner") {
    const words = kind === "chat" && f.nowLine?.chatPrompt || f.nowLine?.fromYou || f.waiting?.label || "";
    // Who is the Marshal is chosen by one press.
    planner = /^(?:No engine is your Marshal yet|Choose which engine is your Marshal)\b/.test(words);
    if (planner) {
      title = "Which engine is your Marshal?";
      const offered = caps.filter(c => ["team/provider.choose", "team/provider.check"].includes(c.op));
      for (const c of offered) {
        const id = c.target.id;
        actions.push({cap: c, label: c.values?.[0] || engineName(id),
          run: (shown, payload, trigger) => controller.work(c, {provider: id}, trigger, shown)});
      }
      if (offered.length) lines.push("It talks with you, plans and gives out the work. You can change it later in Settings.");
      else {
        lines.push("None can be chosen yet. As soon as one engine is signed in, Marshal takes it.");
        if (controller.go) actions.push({label: "See the engines", open: () => controller.go("team")});
      }
    }
    // A conversation that did not open: try again, or begin a new one.
    const stuck = f.chat?.stage === "failed" && f.chat.error && words.includes(f.chat.error);
    if (stuck) {
      title = "The conversation did not open";
      for (const [op, label] of [["team/chat.retry", "Try again"], ["team/chat.new", "Begin a new conversation"]]) {
        const cap = caps.find(c => c.op === op);
        if (cap) work(cap, label, false);
      }
    }
    // The goal is saved and nothing runs: the owner says what comes next.
    const next = /^the next step is yours\b/i.test(words);
    if (next) {
      title = "What comes next?";
      for (const [op, label] of [["manual/plan", "Draft requirements and design"], ["manual/architecture", "Draw the architecture"], ["manual/tasks", "Prepare tasks"]]) {
        const cap = caps.find(c => c.op === op && c.target.kind === "goal");
        if (cap) work(cap, label, false);
      }
      lines.push(actions.length ? "The goal is saved. Choose a step, or write to the Marshal." : "The goal is saved. Write to the Marshal what to do.");
    }
    const offer = mergeOffer(f, words, f.console.attention.runId, controller);
    const step = runOffer(f, words, f.console.attention.runId, controller);
    // The card says what waits.
    if (!planner && !next && !offerCheck(words)) offerHandIn(offer, upper(offer.line));
    if (step) {
      title = step.label + "?";
      work(step.cap, step.label, false);
    }
  }

  // The first place is under the pointer that has just pressed the card before.
  // What cannot be undone never stands there.
  if (d?.kind === "old-workers") {
    const removes = a => a.choice?.id === "old-workers.remove";
    actions.sort((a, b) => removes(a) - removes(b));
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
  const link = f.console.attention;
  const handIn = link?.resultId && [link.runId, link.taskId, link.attemptId, link.resultId];
  const request = d ? about : handIn || about;
  const key = request && JSON.stringify([f.settingsActions?.projectId, kind, request]);

  const noticeTitle = d?.title || title;
  const details = review?.card && review.card === f.act?.card && review.details;
  if (details && review.delivery && ["delivery", "finished"].includes(d?.kind) && controller.evGet) {
    // Tasks of earlier runs carry their run's name before a "/".
    diffs = (details.tasks || []).filter(t => t.state === "merged" && t.diffId && !t.task.includes("/"))
      .map(t => ({id: t.diffId, label: [t.task, t.title].filter(Boolean).join(" · ")}));
    if (diffs.length) diffNote = diffs.length > 1 ? "Each task's own changes, as handed in." : "The task's changes, as handed in.";
  }
  const task = details && review.task && details.tasks?.find(t => t.task === review.task);
  if (task) {
    if ((kind === "owner" || kind === "inbox") && !/^(?:Not reviewed:|The check of )/.test(title)) title = task.title || task.task;
    const verdict = {accept: "The review accepted it.", return: "The review sent it back.", escalate: "The review leaves it to you."}[task.verdict] || task.verdict;
    const named = [task.title === title ? "" : task.title].filter(Boolean);
    const told = lines.some(line => line?.split(/\s/).includes(task.task));
    lines.push(!named.length && told ? "" : [task.task, ...named].join(" · "), verdict,
      ...(task.reasons || []), ...(task.checks || [])); // how much output was kept stands in Runs
    if (controller.evGet && task.diffId) diffs = [{id: task.diffId, label: task.task}];
    for (const c of caps) {
      if (!details.run || c.runId !== details.run || c.target.kind !== "task" || c.target.id !== task.task ||
          !review.attemptId || c.attemptId !== review.attemptId) continue;
      if (c.op === "task/accept") work(c, "Accept task", false);
      if (c.op === "task/return" && !actions.some(a => a.cap === c)) work(c, "Return", true);
    }
  }
  // Room and countdowns move while the question about a used-up Codex account
  // waits. They change in place, so that they never take a click away. Its
  // revision and its answers name the account. The Board's card ID follows the
  // words, so it moves with them.
  // An adapter that is being set up only tells how far it is.
  const progress = d?.kind === "adapter" && !d.choices?.length;
  const moving = d?.kind === "codex-account" || progress;
  const identity = JSON.stringify([kind, f.console.quietResult, f.console.mode,
    moving ? null : f.act?.card, subject, d?.revision, d?.binding,
    d?.plan?.digest, title, asked, moving ? null : lines, details?.scope, task?.result, diffs,
    actions.map(a => [a.name, a.label, a.key, a.cap && {...a.cap, token: undefined}])]);
  // A hand-in and a delivery are reviewed: their changes are on the way.
  const awaits = !diffs.length && !!controller.evGet && !f.console.quietResult && (!!link?.resultId || d?.kind === "delivery");
  const said = kind === "chat" && !!f.nowLine?.chatAsked && !f.nowLine.chatPrompt && !actions.length;
  return {identity, key, said, title, command, copy, asked, planner, lineKeys, heads, awaits, result: task?.result, list: (d?.kind === "ask" || planner) && actions.length > 1, noticeTitle, moving, progress: progress || d?.kind === "finished", main: 0, quiet: f.console.quietResult,
    compact: (!!task && !d && kind !== "approval") || ["architecture", "delivery", "finished"].includes(d?.kind),
    lines: lines.filter(Boolean), editable, actions, diffs, diffNote, delivery: d?.kind === "delivery"};
}
