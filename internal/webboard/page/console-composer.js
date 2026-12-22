// Keep one instance per thread. The caller supplies only authorized callbacks
// for the current snapshot. Resolve a mutation with {accepted: true} only
// after reconciling its receipt. No retry or mutation of the supplied queue.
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
  let state = {}, busy = false, composing = false, generation = 0;
  const functions = button("Functions", () => state.functions?.());
  functions.className = "cc-functions";
  const submit = button("", () => stopping() ? invoke(state.stop) : send());
  submit.className = "cc-submit";
  row.append(input, functions, submit);
  element.append(queue, row, feedback, reason);

  function stopping() {
    return state.streaming && typeof state.stop === "function";
  }
  function fit() {
    input.style.height = "auto";
    input.style.height = Math.min(160, Math.max(44, input.scrollHeight)) + "px";
  }
  function controls() {
    const stop = stopping();
    functions.hidden = state.mode !== "manual" || !state.functions;
    submit.hidden = !stop && !state.send;
    submit.disabled = busy || (!stop && !input.value.trim());
    submit.textContent = stop ? "■" : "↑";
    submit.setAttribute("aria-label", stop ? "Stop reply" : "Send");
    functions.disabled = busy;
    input.readOnly = !state.send;
    const why = !state.send && state.reason || "";
    if (reason.textContent !== why) reason.textContent = why;
    reason.hidden = !why;
    for (const action of queue.querySelectorAll("button")) action.disabled = busy;
  }
  async function invoke(action, text) {
    if (busy || typeof action !== "function") return;
    busy = true;
    const sentAt = generation;
    feedback.textContent = "Waiting for confirmation…";
    controls();
    try {
      const result = await action(text);
      if (result?.accepted === true && text !== undefined && generation === sentAt) {
        clear();
      }
      feedback.textContent = result?.message ||
        (result?.accepted === true ? "Confirmed" : "Check the result before trying again.");
    } catch {
      feedback.textContent = "Could not confirm. Check the result before trying again.";
    } finally {
      busy = false;
      controls();
    }
  }
  function send() {
    if (!composing && input.value.trim()) return invoke(state.send, input.value);
  }
  input.addEventListener("compositionstart", () => { composing = true; });
  input.addEventListener("compositionend", () => { composing = false; });
  input.addEventListener("input", () => {
    generation++;
    fit();
    controls();
  });
  input.addEventListener("keydown", e => {
    if (composing || e.isComposing || e.keyCode === 229 || e.defaultPrevented) return;
    // A menu at the caret comes before sending.
    if (state.key?.(e)) return;
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k" && !functions.hidden) {
      e.preventDefault();
      if (!busy && !e.repeat) state.functions();
    } else if (e.key === "Enter" && !e.shiftKey && !e.altKey && !e.ctrlKey && !e.metaKey) {
      e.preventDefault();
      if (!e.repeat) send();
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
    input.placeholder = state.mode === "auto" ? "Add a note for Marshal" : "Message Marshal";
    input.setAttribute("aria-label", input.placeholder);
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
  }
  // Whoever keeps the draft hears that it is gone: a message, or a task
  // command that was carried out.
  function clear() {
    input.value = "";
    state.cleared?.();
    fit();
    controls();
  }
  // act carries out an action beside sending, under the same guard: one at a
  // time. With a text, a confirmed action clears the box.
  return {element, update, focus: () => input.focus(), fit, clear, act: invoke};
}
