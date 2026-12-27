// The card of the question that the open conversation asks. The shell mounts one
// in a slot that is inside an element with a stable id:
//
//   const attention = mountConsoleAttention(slot, {
//     send,     // one authenticated POST /api/act, resolves the Response
//     refresh,  // reads the next frame; the shell passes it to update
//     open      // opens the conversation
//   });
//   attention.update(frame);  // every accepted frame
//   attention.update(null);   // disconnected
//   attention.dispose();
//
// An answer spends the shown card's one-use token. Nothing is sent twice, and only
// the next frame replaces the card. No queue or authority lives here.
//
// The menu gets the "Notify me" switch.
import "./console-ask.js";
import "./console-reading.js"; // for the plan in a question, which console-ask.js shows

export function mountConsoleAttention(slot, board) {
  const doc = slot.ownerDocument;
  let frame = null, disposed = false;
  let sending = false; // an answer whose reply is open
  const host = doc.createElement("div"), root = doc.createElement("div");
  host.className = "console-attention-host";
  root.className = "ca-root";
  host.append(root);
  slot.append(host);
  mountNotify(doc.getElementById("console-menu"));
  const view = createAttention(root, {refresh: board.refresh, reveal, decide});

  // Another view can cover the conversation and its card.
  function reveal() {
    if (host.closest("[hidden]")) board.open();
  }

  const changed = {status: "stale", text: "The card changed. Look it over and choose the action again."};
  // One token, one request, the server's own answer.
  async function decide(choice, extra, shown) {
    if (disposed || !frame?.act) return {status: "refused", text: "Marshal is not connected yet. Try again in a moment."};
    if (shown.act.card !== frame.act.card) return changed;
    const token = frame.act.tokens["choice:" + choice.id + "/" + choice.value];
    if (!token) return {status: "refused", text: "This answer is not offered any more. Look at the card again."};
    // A reconnect can redraw the card while an earlier reply is open.
    if (sending) return {status: "refused", text: "Wait for the previous action to finish."};
    sending = true;
    let response, result;
    try {
      response = await board.send({action: "decide", choice: choice.id, value: choice.value, card: shown.act.card, ...extra, token});
      result = await response.json().catch(() => null);
      // The token is spent. Read the next one before the card is used again.
      await board.refresh();
      if (response.status === 409 && choice.value?.startsWith("ask:") && frame?.act?.card !== shown.act.card) {
        board.feedback?.("bad", "This question is no longer open.");
      }
    } finally {
      sending = false;
    }
    // The same card with a newer token can be tried again.
    if (response.status === 409) return {status: frame?.act?.card === shown.act.card ? "refused" : "stale", text: result?.text || changed.text};
    if (!response.ok) return {status: "refused", text: result?.text || "Marshal could not take this answer. Press again; if it stays so, reload this page."};
    if (!result) throw new Error("unreadable reply");
    return result;
  }

  return {
    update(next) {
      if (disposed) return;
      frame = next || null;
      view.update(frame);
    },
    dispose() {
      if (disposed) return;
      disposed = true;
      frame = null;
      view.destroy();
      host.remove();
    }
  };
}

function createAttention(root, controller) {
  const doc = root.ownerDocument;
  let current;
  let ticker = null, watch = null;
  let first = null, since = 0;   // the card's own key, and when its question came
  let rest = false, restSince;   // the other things that wait are in view, not the card
  let ghost = null;              // the picture of a card that has just left
  const slot = element("div", "ca-slot");
  // The place moves, not the card in it.
  const place = element("div", "ca-place");
  slot.append(place);
  root.replaceChildren(slot);
  let rising = null, leaving;
  function clearWait() {
    clearInterval(ticker);
    clearInterval(watch);
    ticker = watch = null;
    rest = false;
    restSince = undefined;
  }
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

  function update(frame, stepped = false) {
    const question = frame?.console?.attention && read(frame);
    if (frame) {
      front = show;
      arrived(doc, frame, question);
    }
    if (!question) {
      clearWait();
      if (frame) first = null;
      if (frame && current) leave();
      else if (!frame) vanish();
      current = null;
      place.replaceChildren();
      return;
    }
    const others = frame.console.attention.remaining;
    const fresh = question.key !== first;
    if (fresh) {
      // Another card takes the first place, and the view goes back to it.
      first = question.key;
      rest = false;
      // The question has waited since Marshal asked it, not since the page opened.
      since = performance.now() - Math.max(0, Date.parse(frame.now) - Date.parse(frame.decision.since) || 0);
    }
    // The heading of the page tells of one other thing. The card counts from two on.
    const many = others > 1;
    if (!many) {
      rest = false;
      restSince = undefined;
    } else restSince ??= performance.now();
    if (ticker == null) {
      ticker = setInterval(() => current?.tick(), 1000);
      watch = setInterval(() => { if (!doc.hidden) current?.steady(); }, 100);
    }
    const model = rest ? restRow(frame) : question;
    const count = !many ? "" : rest ? "Back to the first card" : others + 1 + " wait for you";
    // A token rotation alone is not another card. Keep the same editor,
    // selection and scroll position.
    if (current && current.identity === model.identity) {
      current.refresh(frame, count);
      return;
    }
    const inside = slot.contains(doc.activeElement);
    if (current && !stepped && (fresh || current.rest !== rest)) leave();
    current = cardView(model, frame, rest);
    current.refresh(frame, count);
    if (fresh && !doc.hidden) rise();
    place.replaceChildren(current.card);
    current.measure();
    if (inside) current.card.focus({preventScroll: true});
  }

  function show() {
    controller.reveal();
    current?.card.focus();
  }

  // cardView draws one card. From top to bottom: what is asked and why, a note
  // being written, what came of a press, and the answers.
  // The card stands on its answers and grows upward, so nothing that comes
  // later can move them: not a note or a reply.
  function cardView(model, frame, isRest) {
    const card = element("section", "ca-face ca-card");
    card.tabIndex = 0;
    card.setAttribute("aria-label", [model.title, model.asked?.command].filter(Boolean).join(" · "));
    if (model.actions.length > 1) card.setAttribute("data-list", "");
    const head = element("div", "ca-head");
    const count = element("button", "ca-count");
    count.type = "button";
    count.onclick = () => { if (live() && go()) current.sign.focus(); };
    const nav = element("div", "ca-pager");
    nav.setAttribute("role", "group");
    nav.setAttribute("aria-label", "What waits on you");
    const wait = element("span", "ca-wait");
    head.append(element("h2", "", model.title), wait, nav);
    function tick() {
      const seconds = Math.floor((performance.now() - (isRest ? restSince : since)) / 1000);
      const two = n => String(n).padStart(2, "0"), min = Math.floor(seconds / 60);
      const label = "waits " + (min < 60 ? min : Math.floor(min / 60) + ":" + two(min % 60)) + ":" + two(seconds % 60);
      if (wait.textContent !== label) wait.textContent = label;
    }
    const facts = element("div", "ca-facts");
    facts.tabIndex = 0;
    facts.onclick = () => measure(); // The whole line of a command can be longer.
    facts.append(...model.lines.map(line => element("p", "", line)), ...(model.asked ? consoleAsk.show(model.asked) : []));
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
      const room = card.closest(".console-scroll")?.clientHeight;
      card.toggleAttribute("data-tall", !!room && card.offsetHeight + 40 > room);
      const cut = facts.scrollHeight > facts.clientHeight + 1;
      if (open || cut === !!more.firstChild) return;
      more.replaceChildren(...(cut ? [all] : []));
    }
    const note = element("div", "ca-note");
    const status = element("p", "ca-status");
    status.setAttribute("role", "status");
    const actions = element("div", "ca-actions"), answers = element("div", "ca-answers");
    actions.append(answers);
    card.append(head, facts, more, note, status, actions);

    let pending, locked, editor;
    const drafts = new Map();
    const readyAt = performance.now() + 400;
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
      const column = slot.closest(".console-scroll");
      if (column) sizes.observe(column);
    }
    const live = () => current?.card === card && card.isConnected && !card.closest("[hidden], [inert]");
    const message = (text, same) => { status.textContent = text; status.className = same ? "ca-status ca-same" : "ca-status"; };
    // go turns between the card and the rest that waits. It answers nothing. A
    // request on its way and a note being written keep their card.
    function go() {
      if (!nav.firstChild || pending) return false;
      if (editor?.input.value) {
        message("Send or cancel your note first.");
        return false;
      }
      rest = !rest;
      update(frame, true);
      return true;
    }
    function disableActions(value) {
      for (const control of answers.children) {
        if (value) control.setAttribute("aria-disabled", "true");
        else control.removeAttribute("aria-disabled");
      }
    }
    function refresh(next, sign) {
      frame = next;
      tick();
      count.textContent = sign;
      if (!!sign !== !!nav.firstChild) nav.replaceChildren(...(sign ? [count] : []));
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

    // Only a new authoritative snapshot can replace this card.
    async function send(action, trigger, extra = {}) {
      if (!live() || pending || locked || performance.now() < readyAt) return;
      const shown = frame;
      const token = shown.act?.tokens[action.name];
      pending = true;
      press(trigger, "sending");
      disableActions(true);
      message("Sending…", true);
      if (editor) editor.input.readOnly = true;
      let result;
      try {
        result = await controller.decide(action.choice, extra, shown);
      } catch {
        // An interrupted transport says nothing about application.
      }
      if (current?.card !== card) return;
      pending = false;
      press(trigger);
      disableActions(false);
      if (editor) editor.input.readOnly = false;
      if (result?.status === "refused" || result?.status === "stale") {
        message(result.text || "Review the current card and try again.");
        if (result.status === "stale") {
          locked = true;
          disableActions(true);
          controller.refresh();
        } else if (token === frame.act.tokens[action.name]) {
          // The controller refreshes spent tokens. Never replay this one.
          action.spent = token;
        }
        return;
      }
      if (result?.status === "done") {
        press(trigger, "done");
        message(result.text || "Done.", /^done\.?$/i.test(result.text || "Done."));
      } else message("Nobody knows yet whether this was done. Reload this page before you choose again.");
      locked = true;
      disableActions(true);
    }

    function closeEditor() {
      const action = editor?.action;
      editor = null;
      note.replaceChildren();
      action?.button.setAttribute("aria-expanded", "false");
    }
    function openEditor(action) {
      if (editor?.action === action) return cancel();
      closeEditor();
      action.button.setAttribute("aria-expanded", "true");
      const prompt = action.plan ? "What should change in the plan?" : "Why not? Your words go with the answer.";
      message(prompt, true);
      const input = element("textarea", "");
      editor = {action, input};
      input.rows = 2;
      input.placeholder = prompt;
      input.setAttribute("aria-label", prompt);
      input.value = drafts.get(action) ?? "";
      input.oninput = () => drafts.set(action, input.value);
      const row = element("div", "ca-send");
      note.append(input, row);
      const submit = button(row, action.plan ? "Send this change" : action.why + ", with these words", b => {
        if (!input.value.trim()) {
          message(prompt);
          input.focus();
          return;
        }
        submitAction(action, b, {text: input.value});
      }, true);
      // As in the message box: Enter sends, and with Shift it is a new line.
      input.onkeydown = e => {
        if (e.key !== "Enter" || e.shiftKey || e.isComposing || e.repeat) return;
        e.preventDefault();
        submit.click();
      };
      button(row, "Cancel", cancel);
      input.focus();
    }
    function cancel() {
      const {action} = editor;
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
      if (action.why) openEditor(action);
      // A No beside the written words means them too.
      else if (action.choice.no && editor?.input.value.trim()) submitAction(action, action.button, {text: editor.input.value});
      else submitAction(action, action.button);
    }
    model.actions.forEach((action, i) => {
      action.button = button(answers, action.label, () => choose(action), !i && model.actions.length < 2);
      if (action.why) action.button.setAttribute("aria-expanded", "false");
      if (!action.key) return;
      action.button.setAttribute("data-key", action.key);
      action.button.setAttribute("data-hint", "On the card, " + action.key);
    });

    card.onkeydown = e => {
      if (e.defaultPrevented || !live()) return;
      // A held Enter that opened this card, or sent something, answers nothing.
      if (e.key === "Enter" && e.target.tagName === "BUTTON" && (e.repeat || performance.now() < readyAt)) e.preventDefault();
      if (e.key === "Escape" && !pending && !locked && editor) {
        e.preventDefault();
        e.stopPropagation();
        cancel();
        return;
      }
      if (e.target !== card || e.isComposing || e.metaKey || e.altKey || e.shiftKey || e.ctrlKey) return;
      if ((e.key === "ArrowLeft" || e.key === "ArrowRight") && nav.firstChild) {
        e.preventDefault();
        e.stopPropagation();
        if (go()) current.card.focus();
        return;
      }
      if (doc.activeElement !== card || e.repeat || pending || locked || editor || performance.now() < readyAt) return;
      const action = model.actions.find(a => a.key && a.key === e.key);
      if (!action) return;
      e.preventDefault();
      e.stopPropagation();
      choose(action);
    };
    return {card, rest: isRest, steady, tick, identity: model.identity, refresh, measure, sign: count};
  }

  return {update, destroy() {
    clearWait();
    if (front === show) front = null;
    current = null;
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
  if (model.key === seen) return;
  seen = model.key;
  if (!mayNotify(doc, "decision")) return;
  const line = text => String(text || "").replace(/[\p{Cc}\p{Cf}\s]+/gu, " ").trim();
  const project = line(frame.top?.project), title = line(model.noticeTitle);
  try {
    const mine = note = new Notification((project ? project + ": " : "") + "Marshal waits for your answer", {
      // A title is masked already. One with an address in it stays out.
      body: /:\/\//.test(title) ? "" : Array.from(title).slice(0, 120).join(""),
      // Two tabs of one page show one notice.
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
function mountNotify(menu) {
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

// restRow is what else waits: this card only says that it is there.
function restRow(f) {
  const lines = [f.decision.title, "Answer the first card. The next one then takes its place."];
  return {identity: JSON.stringify(["rest", f.act.card, lines]), title: "Everything that waits on you", lines, actions: []};
}

// read makes the card of the question.
function read(f) {
  const d = f.decision, question = d.lines[0];
  // The title says what is asked. The command or the changed lines stand under it.
  const asked = consoleAsk.read(question.text, question.plan), title = asked.lead;
  const lines = [d.summary, ...d.lines.slice(1).map(l => l.label + " · " + l.text)], actions = [];
  for (const c of d.choices) {
    const name = "choice:" + c.id + "/" + c.value, plan = !!question.plan;
    if (!f.act.tokens[name]) continue;
    const key = /^[1-9]$/.test(c.key) ? c.key : undefined;
    const label = /^[a-z]+(?:[ ,:]|$)/.test(c.label) ? c.label[0].toUpperCase() + c.label.slice(1) : c.label;
    // A change of a plan says nothing without its words.
    const onlyWords = d.words && c.onlyWords;
    if (!onlyWords) actions.push({choice: c, label, key, name});
    // A No can say why in the same step.
    if (d.words && c.no) actions.push({choice: c, label: onlyWords ? label : plan ? "Change it" : label + ", and say why", key: onlyWords ? key : undefined, name, why: label, plan});
  }
  const key = JSON.stringify([f.folder, d.revision]);
  return {key, identity: key, title, asked: title === question.text && !asked.plan ? null : asked, noticeTitle: d.title, lines, actions};
}
