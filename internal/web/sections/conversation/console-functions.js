// The list of functions, opened from the message box. One instance per composer. Mount
// element beside the composer. Call update(state, connected) on every frame; state goes
// on to the composer. dismiss() closes the list.
function createConsoleFunctions(composer) {
  "use strict";

  function node(tag, text) {
    const el = document.createElement(tag);
    if (text) el.textContent = text;
    return el;
  }
  function button(label, action) {
    const el = node("button", label);
    el.type = "button";
    el.addEventListener("click", action);
    return el;
  }

  const element = node("div");
  element.className = "console-functions";
  const trigger = composer.element.querySelector(".cc-functions");
  const input = composer.element.querySelector(".cc-input");
  const submit = composer.element.querySelector(".cc-submit");
  const dialog = node("dialog");
  const header = node("div");
  const title = node("h2");
  const filter = node("input");
  filter.placeholder = "Find a function";
  filter.setAttribute("aria-label", filter.placeholder);
  const list = node("div");
  const close = button("×", dismiss);
  close.setAttribute("aria-label", "Close");
  header.append(title, filter, close);
  dialog.append(header, list);
  element.append(dialog);
  trigger.setAttribute("aria-haspopup", "dialog");
  trigger.setAttribute("aria-expanded", "false");
  trigger.setAttribute("aria-keyshortcuts", "Control+k Meta+k");
  trigger.setAttribute("aria-label", "Functions");
  trigger.setAttribute("data-hint", "Ctrl K / Cmd K in the message box");
  trigger.append(node("kbd", "Ctrl K"));

  let opener, panel, catalog, composing = false;

  function dismiss() {
    if (!dialog.open) return;
    dialog.close();
    (opener === input ? trigger : opener).setAttribute("aria-expanded", "false");
    composing = false;
    if (opener.isConnected && !opener.hidden && !opener.disabled) opener.focus();
    else composer.focus();
  }

  function render() {
    const active = document.activeElement;
    const query = filter.value.trim().toLowerCase().split(/\s+/);
    list.replaceChildren();
    function item(label, hint, action, extra = "", locked = false) {
      const words = [label, hint, extra].join(" ").toLowerCase();
      if (panel === "functions" && !query.every(part => words.includes(part))) return;
      const el = button(label, e => {
        // The second click of a double-click was meant for what was here before.
        if (!(e?.detail > 1) && dialog.open && list.contains(el)) action(el);
      });
      if (hint) el.append(node("code", hint));
      el.setAttribute("aria-label", [label, hint].filter(Boolean).join(" · "));
      if (locked) el.setAttribute("data-locked", "");
      list.append(el);
      return el;
    }
    if (panel === "functions") {
      if (catalog.streaming && catalog.stop && !submit.disabled && submit.getAttribute("aria-label") === "Stop reply") {
        item("Stop the answer", "Esc", () => {
          dismiss();
          if (!submit.disabled && submit.getAttribute("aria-label") === "Stop reply") submit.click();
        });
      }
      const tools = catalog.tools?.() || [];
      function tool([label, hint, run, extra, locked]) {
        item(label, hint, () => { dismiss(); run(); }, extra, locked);
      }
      const tasks = tools.find(([label]) => label === "Tasks");
      if (tasks) tool(tasks);
      for (const [label, control] of catalog.pickers?.() || []) {
        const now = (control.getAttribute?.("aria-label") || "").match(/^[^:]+: (.*)$/)?.[1] ?? control.textContent;
        item(label, now === label ? "" : now, () => {
          dismiss();
          if (!control.hidden && !control.disabled) control.click();
        });
      }
      for (const entry of tools) if (entry !== tasks) tool(entry);
      const drafts = composer.tools?.querySelector("button[aria-controls=cc-drafts]");
      if (drafts && !drafts.hidden) item("Drafts", drafts.textContent, () => { dismiss(); drafts.click(); });
      item("Keys", "", () => open("help"));
      if (!list.children.length) list.append(node("p", "No matching functions."));
    } else {
      list.append(node("p", "Ctrl K or Cmd K opens Functions. Use the arrow keys to move, Enter to choose and Esc to close."));
      list.append(node("p", "Enter sends a message. Shift Enter adds a line. Up in an empty box recalls earlier messages."));
    }
    if (active && active !== document.activeElement && dialog.open) {
      const same = Array.from(list.querySelectorAll("button")).find(b => b.textContent === active.textContent);
      (same || (filter.hidden ? close : filter)).focus();
    }
  }

  function open(next, source) {
    if (source) {
      if (dialog.open) return;
      opener = source;
      (source === input ? trigger : source).setAttribute("aria-expanded", "true");
    }
    panel = next;
    dialog.className = "cf-" + panel;
    title.textContent = {functions: "Functions", help: "Keys"}[panel];
    dialog.setAttribute("aria-label", title.textContent);
    title.hidden = panel === "functions";
    filter.hidden = !title.hidden;
    filter.value = "";
    render();
    if (!dialog.open) dialog.showModal();
    (filter.hidden ? list.querySelector("button") || close : filter).focus();
  }

  filter.addEventListener("input", render);
  dialog.addEventListener("compositionstart", () => { composing = true; });
  dialog.addEventListener("compositionend", () => { composing = false; });
  dialog.addEventListener("cancel", e => {
    e.preventDefault();
    if (!composing) dismiss();
  });
  dialog.addEventListener("keydown", e => {
    if (composing || e.isComposing || e.keyCode === 229 || e.defaultPrevented ||
        e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
    if (e.key === "Escape") {
      e.preventDefault();
      dismiss();
    } else if (e.key === "Enter" && (e.target === filter || e.repeat)) {
      e.preventDefault();
      if (!e.repeat) list.querySelector("button")?.click();
    } else if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      const items = [...list.querySelectorAll("button")];
      if (!filter.hidden) items.unshift(filter);
      const index = items.indexOf(e.target);
      const step = e.key === "ArrowUp" ? -1 : 1;
      if (items.length) items[(index + step + items.length) % items.length].focus();
    }
  });

  // connected tells whether the page has a frame of a Marshal that answers.
  function update(state, connected) {
    catalog = state;
    composer.update({
      ...state,
      functions: connected ? () => open("functions", document.activeElement === input ? input : trigger) : null
    });
    if (!dialog.open) return;
    if (connected) render();
    else dismiss();
  }
  return {element, update, dismiss};
}
