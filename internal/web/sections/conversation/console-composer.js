// Keep one instance per thread. The caller supplies only authorized callbacks
// for the current snapshot. Resolve a mutation with {accepted: true} only
// after reconciling its receipt. No retry or mutation of the supplied queue.
//
// The value of the textarea is not always the whole message: a long paste is
// folded to one line there. Read the message with text() and set it with
// fill(text).
function createConsoleComposer() {
  "use strict";
  function make(tag, cls) {
    const el = document.createElement(tag);
    el.className = cls;
    return el;
  }
  function button(label, fn) {
    const el = make("button", "");
    el.type = "button";
    el.textContent = label;
    el.addEventListener("click", fn);
    return el;
  }

  const element = make("div", "console-compose");
  const queue = make("div", "cc-queue");
  const row = make("div", "cc-row");
  const input = make("textarea", "cc-input");
  input.rows = 1;
  const feedback = make("div", "cc-feedback");
  feedback.setAttribute("role", "status");
  // Why the box takes no text, while it takes none.
  const reason = make("div", "cc-reason");
  reason.hidden = true;
  // What only sometimes has something to offer: folded text and drafts.
  const tools = make("div", "cc-tools");
  let state = {}, busy = false, composing = false, generation = 0;
  const functions = button("Functions", () => state.functions?.());
  functions.className = "cc-functions";
  // Stop acts when the mouse goes down: while a reply is written the page moves,
  // and a press whose click gets lost would leave the reply running without a word.
  // The click after it does nothing, for the button can send by then.
  let halting = false, pressed = false;
  const submit = button("", event => {
    const after = pressed && event.detail !== 0; // a key's click has no press before it
    pressed = false;
    if (after) return;
    if (stopping()) halt(state.stop);
    else send();
  });
  submit.addEventListener("pointerdown", event => {
    pressed = event.button === 0 && event.pointerType !== "touch" && !submit.disabled && !!stopping();
    if (pressed) halt(state.stop);
  });
  submit.className = "cc-submit";
  // While a reply runs the square button stops it. What is written then has a
  // button of its own.
  const later = button("", () => send());
  later.className = "cc-later";
  later.hidden = true;
  const context = make("div", "cc-context");
  context.hidden = true;
  context.setAttribute("role", "meter");
  context.setAttribute("aria-label", "Context used");
  context.setAttribute("aria-valuemin", "0");
  context.setAttribute("aria-valuemax", "100");
  const unfold = button("Unfold", () => { fill(text()); input.focus(); });
  unfold.className = "cp-pick";
  unfold.setAttribute("aria-label", "Unfold: show the whole text");
  unfold.hidden = true;
  tools.append(unfold, later);
  row.append(input, functions, submit, context, tools);
  element.append(queue, row, feedback, reason);

  // Folded pastes.
  const foldLines = 4, foldLength = 800;
  const folds = new Map(); // the line in the box: the text behind it
  let folded = []; // the lines that the box shows now

  function places() {
    if (!folds.size) return [];
    return [...input.value.matchAll(/\[[^\[\]\n]*\]/g)].filter(m => folds.has(m[0]))
      .map(m => ({label: m[0], from: m.index, to: m.index + m[0].length}));
  }
  // In one pass, so that a pasted text which looks like a fold stays as it is.
  function text() {
    let out = "", at = 0;
    for (const p of places()) {
      out += input.value.slice(at, p.from) + folds.get(p.label);
      at = p.to;
    }
    return out + input.value.slice(at);
  }
  function fold(pasted, lines) {
    return keep(pasted, "Pasted " + (lines < foldLines ? pasted.length + " characters" : lines + " lines"));
  }
  function keep(behind, what) {
    let label = "[" + what + "]";
    for (let n = 2; folds.has(label) || input.value.includes(label); n++) label = "[" + what + ", no. " + n + "]";
    folds.set(label, behind);
    return label;
  }
  // A fold is one piece: no key or paste may change a part of it.
  function whole(key) {
    let from = input.selectionStart, to = input.selectionEnd;
    const caret = from === to;
    for (const p of places()) {
      const inside = from > p.from && from < p.to;
      if (caret && (inside || key === "Backspace" && from === p.to || key === "Delete" && from === p.from)) {
        if (key === "Backspace" || key === "Delete") [from, to] = [p.from, p.to];
        else from = to = p.to;
        break;
      }
      if (caret) continue;
      if (inside) from = p.from;
      if (to > p.from && to < p.to) to = p.to;
    }
    if (from !== input.selectionStart || to !== input.selectionEnd) input.setSelectionRange(from, to);
  }
  // A phone's keyboard names no key. What it cut off a fold takes the rest along.
  function mend() {
    const now = places();
    for (const label of folded) {
      if (now.some(p => p.label === label)) continue;
      const cut = input.value.indexOf(label.slice(0, -1));
      if (cut < 0 || now.some(p => p.from === cut)) continue;
      input.value = input.value.slice(0, cut) + input.value.slice(cut + label.length - 1);
      input.setSelectionRange(cut, cut);
    }
    folded = now.map(p => p.label);
    unfold.hidden = !folded.length;
  }
  function changed(recalled) {
    const event = new Event("input", {bubbles: true});
    event.recalled = recalled; // set by the page, so no menu opens for it
    input.dispatchEvent(event);
  }
  // Puts a message into the box, with the caret at its end.
  function fill(value, recalled = true) {
    folded = [];
    input.value = value;
    input.setSelectionRange(value.length, value.length);
    changed(recalled);
  }
  // Adds to what is already there. With a label the text stands behind it, in
  // one piece like a long paste, and the owner's words follow.
  function add(more, label) {
    const now = input.value.trimEnd(), name = String(label || "").replace(/[\[\]\s]+/g, " ").trim().slice(0, 80);
    if (name) more = keep(more.trimEnd(), name) + " ";
    fill(now ? now + "\n\n" + more : more);
  }

  input.addEventListener("paste", e => {
    if (e.defaultPrevented || input.readOnly) return;
    whole();
    const pasted = (e.clipboardData?.getData("text/plain") || "").replace(/\r\n?/g, "\n");
    const lines = pasted.replace(/\n$/, "").split("\n").length;
    if (lines < foldLines && pasted.length <= foldLength) return;
    e.preventDefault();
    const label = fold(pasted, lines);
    // This way the browser's own undo keeps working.
    if (document.execCommand?.("insertText", false, label)) return;
    const from = input.selectionStart, rest = input.value.slice(input.selectionEnd);
    input.value = input.value.slice(0, from) + label + rest;
    input.setSelectionRange(from + label.length, from + label.length);
    changed(false);
  });
  input.addEventListener("cut", () => whole());

  // Earlier messages, from an empty box: Up goes back, Down comes forward.
  let past = null; // {list, at, shown}
  function recall(back) {
    if (past && input.value !== past.shown) past = null;
    if (!past) {
      if (!back || input.value || input.readOnly) return false;
      const list = (state.earlier?.() || []).filter((t, i, all) => t.trim() && t !== all[i - 1]);
      if (!list.length) return false;
      past = {list, at: list.length, shown: ""};
    }
    past.at = Math.max(0, past.at + (back ? -1 : 1));
    past.shown = past.list[past.at] || "";
    fill(past.shown);
    if (past.at >= past.list.length) past = null;
    return true;
  }

  // Drafts that were set aside, once their part of the page is there.
  let drafts = null, draftsAsked = false;
  function askDrafts() {
    if (draftsAsked || !state.project) return;
    draftsAsked = true;
    import("/console-drafts.js").then(m => {
      if (gone) return;
      drafts = m.createConsoleDrafts(state.project, {text, fill, focus: () => input.focus(), say: t => { feedback.textContent = t; }});
      element.insertBefore(drafts.list, row);
      tools.append(...drafts.buttons);
      controls();
    }).catch(() => {}); // Without them the box works as before.
  }
  let gone = false;

  function stopping() {
    return state.streaming && typeof state.stop === "function";
  }
  function prompt() {
    const label = "Message Marshal";
    input.setAttribute("aria-label", label);
    input.placeholder = label;
  }
  function fit() {
    prompt();
    input.style.height = "auto";
    input.style.height = Math.min(142, Math.max(46, input.scrollHeight)) + "px";
  }
  function controls() {
    const stop = stopping();
    functions.hidden = state.mode !== "manual" || !state.functions;
    submit.hidden = !stop && !state.send;
    submit.disabled = stop ? halting : busy || !input.value.trim();
    later.hidden = !stop || !state.send || !state.later || !input.value.trim();
    later.disabled = busy;
    if (later.textContent !== (state.later || "")) later.textContent = state.later || "";
    drafts?.update(!!state.send);
    const sign = stop ? "■" : "↑";
    if (submit.textContent !== sign) submit.textContent = sign;
    submit.setAttribute("data-does", stop ? "stop" : "send");
    submit.setAttribute("aria-label", stop ? "Stop reply" : "Send");
    submit.setAttribute("aria-keyshortcuts", stop ? "Escape" : "Enter");
    functions.disabled = busy;
    input.readOnly = !state.send;
    const why = !state.send && state.reason || "";
    if (reason.textContent !== why) reason.textContent = why;
    reason.hidden = !why;
    for (const action of queue.querySelectorAll("button")) action.disabled = busy;
  }
  async function invoke(action, message) {
    if (busy || typeof action !== "function") return;
    busy = true;
    const sentAt = generation;
    feedback.textContent = message !== undefined ? "Sending…" : "Waiting for confirmation…";
    controls();
    try {
      const result = await action(message);
      if (result?.accepted === true && message !== undefined && generation === sentAt) {
        clear();
      }
      feedback.textContent = result?.accepted === true && result.message === "" ? "" : result?.message ||
        (result?.accepted === true ? "Confirmed" : "Check the result before trying again.");
    } catch {
      feedback.textContent = "Could not confirm. Check the result before trying again.";
    } finally {
      busy = false;
      controls();
    }
  }
  // Stopping waits for nothing else that is on its way, a message least of all.
  async function halt(action) {
    if (halting || typeof action !== "function") return;
    halting = true;
    feedback.textContent = "Stopping…";
    controls();
    let said = "Could not confirm. Check the result before trying again.";
    try {
      const result = await action();
      said = result?.message || "";
    } catch {}
    halting = false;
    feedback.textContent = said;
    controls();
  }
  function send() {
    const message = text();
    if (composing || !message.trim()) return;
    if (!busy) state.submitted?.(message);
    return invoke(state.send, message);
  }
  input.addEventListener("compositionstart", () => { composing = true; });
  input.addEventListener("compositionend", () => { composing = false; });
  input.addEventListener("input", () => {
    generation++;
    mend();
    fit();
    controls();
  });
  input.addEventListener("keydown", e => {
    if (composing || e.isComposing || e.keyCode === 229 || e.defaultPrevented) return;
    // A menu at the caret comes before sending.
    if (state.key?.(e)) return;
    if (!e.ctrlKey && !e.metaKey && e.key.length === 1 || e.key === "Enter" || e.key === "Backspace" || e.key === "Delete") whole(e.key);
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k" && !functions.hidden) {
      e.preventDefault();
      if (!busy && !e.repeat) state.functions();
    } else if (e.key === "Enter" && !e.shiftKey && !e.altKey && !e.ctrlKey && !e.metaKey) {
      e.preventDefault();
      if (!e.repeat) send();
    } else if ((e.key === "ArrowUp" || e.key === "ArrowDown") && !e.shiftKey && !e.altKey && !e.ctrlKey && !e.metaKey) {
      if (recall(e.key === "ArrowUp")) e.preventDefault();
    }
  });

  // A message that joins the queue fades in once. The queue is drawn anew on
  // every change, so the messages it already showed stay as they are.
  function appear(el) {
    if (!document.hidden && typeof el.animate === "function") el.animate({opacity: [0, 1]}, {duration: 120, easing: "ease-out"});
  }

  let queueKey, queued = null;
  function update(next) {
    state = next;
    const pct = state.contextPct;
    context.hidden = !Number.isFinite(pct) || pct < 0 || pct > 100;
    if (!context.hidden) {
      const size = state.contextWindow;
      const gauge = state.empty && Number.isSafeInteger(size) && size > 0;
      context.setAttribute("data-window", gauge ? (size % 1000 ? String(size) : size / 1000 + "K") : "");
      context.setAttribute("data-used", pct + "%");
      context.setAttribute("data-tone", pct >= 85 ? "full" : pct >= 60 ? "warn" : "");
      context.style.cssText = "--used:" + pct + "%";
      context.title = pct + "% of this conversation's room is used";
      context.setAttribute("aria-valuenow", String(pct));
      context.setAttribute("aria-valuetext", pct + "% used" + (gauge ? " of " + size + " tokens" : ""));
    }
    prompt();
    const items = state.queue || [];
    const key = JSON.stringify([!!state.edit, !!state.remove, items.map(x => [x.id, x.text])]);
    if (key !== queueKey) {
      queueKey = key;
      queue.replaceChildren();
      for (const item of items) {
        const chip = make("div", "cc-item");
        const name = make("span", "");
        name.textContent = item.text;
        chip.append(name);
        if (state.edit) chip.append(button("Edit", () => state.edit(item.id)));
        if (state.remove) chip.append(button("Remove", () => invoke(() => state.remove(item.id))));
        queue.append(chip);
        if (queued && !queued.has(item.id)) appear(chip);
      }
      queued = new Set(items.map(x => x.id));
    }
    controls();
    askDrafts();
  }
  // Whoever keeps the draft hears that it is gone: a message, or a task
  // command that was carried out.
  function clear() {
    input.value = "";
    folds.clear();
    mend();
    state.cleared?.();
    fit();
    controls();
  }
  // Puts what is written among the drafts, when it can.
  function aside() { return !!text().trim() && !!drafts?.put(text()); }
  // act carries out an action beside sending, under the same guard: one at a
  // time. With a text, a confirmed action clears the box. halt stops the reply,
  // whatever else is on its way.
  return {element, tools, update, focus: () => input.focus(), fit, clear, act: invoke, halt, text, fill, add, aside, say: words => { feedback.textContent = words; },
    dispose() { gone = true; drafts?.dispose(); }};
}
