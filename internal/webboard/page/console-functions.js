// One instance per composer and thread. Mount element beside the composer,
// or move modeButton and engineButton into the corresponding status slots.
// Call update(frame, composerState, controller) on every Board snapshot.
// controller.work(cap, payload, originalLine) owns the existing work request,
// confirmation and receipt flow. controller.setting(cap, value) does the same
// for settings, the model and effort of the Marshal among them.
// Supply only authorized callbacks. As for createConsoleComposer, resolve
// with {accepted:true, message} only on confirmed delivery. Messages must be
// display-safe. Never treat completing a preview as completing the action.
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
  const modeButton = button("", () => open("mode", modeButton));
  const engineButton = button("", () => open("engine", engineButton));
  const trigger = composer.element.querySelector(".cc-functions");
  const input = composer.element.querySelector(".cc-input");
  const submit = composer.element.querySelector(".cc-submit");
  const feedback = node("div");
  feedback.setAttribute("role", "status");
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
  element.append(modeButton, engineButton, feedback, dialog);
  modeButton.className = "cf-mode";
  engineButton.className = "cf-engine";
  for (const el of [trigger, modeButton, engineButton]) {
    el.setAttribute("aria-haspopup", "dialog");
    el.setAttribute("aria-expanded", "false");
  }
  trigger.setAttribute("aria-keyshortcuts", "Control+k Meta+k");
  trigger.setAttribute("aria-label", "Functions");
  trigger.setAttribute("data-hint", "Ctrl K / Cmd K in the message box");
  trigger.append(node("kbd", "Ctrl K"));

  let mode, marshal, controller, choice, restartChoice, restartButton, modes, opener, panel, catalog;
  let saved = "", form;
  let autoLocked = "", autoSaid = false;
  let stop, commands = [], installed = [], busy = false, composing = false;
  const labels = {manual: "Manual", auto: "Auto"};

  // Match only the Board's advertised task operations. Never derive permission
  // from a task state, a visible worker or another operation on the same run.
  function taskCommands(caps) {
    const rows = [];
    const hints = new Map();
    for (const cap of caps) {
      if (!cap.runId || !cap.attemptId) continue;
      const returning = cap.op === "task/return";
      if (returning ? cap.target.kind !== "task" :
          cap.target.kind !== "run" || cap.target.id !== cap.runId) continue;
      const task = returning ? cap.target.id : cap.taskId;
      const step = {"manual/check": "check", "manual/close": "close"}[cap.op];
      if (step && !task) {
        const line = "/marshal " + step;
        hints.set(line, 1);
        rows.push({cap, task: "", target: "", verb: step, option: "", line, short: line});
        continue;
      }
      if (!task) continue;
      let verb, option = "";
      switch (cap.op) {
      case "manual/build": verb = "build"; break;
      case "manual/build.skip-tests": verb = "build"; option = "--skip-tests"; break;
      case "manual/build.from-scratch": verb = "build"; option = "--from-scratch"; break;
      case "manual/review": verb = "review"; break;
      case "manual/merge": verb = "merge"; break;
      case "task/return": verb = "return"; break;
      default: continue;
      }
      const target = cap.runId + "/" + task;
      const line = ["/marshal", verb, target, option].filter(Boolean).join(" ");
      const short = ["/marshal", verb, task, option].filter(Boolean).join(" ");
      hints.set(short, (hints.get(short) || 0) + 1);
      rows.push({cap, task, target, verb, option, line, short});
    }
    // Keep ambiguous targets qualified. Selection always stages the full line.
    for (const row of rows) row.hint = hints.get(row.short) === 1 ? row.short : row.line;
    return rows;
  }

  function send(text) {
    feedback.textContent = "";
    const match = /^\s*\/marshal\s+(build|review|merge|return|check|close)(?=\s|$)/i.exec(text);
    if (!match) return controller.send ? controller.send(text) : {message: "Chat is unavailable."};
    const verb = match[1].toLowerCase();
    const args = text.slice(match[0].length).trim();
    const target = args.split(/\s+/, 1)[0];
    const tail = args.slice(target.length).trim();
    const offered = commands.filter(row => row.verb === verb &&
      (row.target === target || row.task === target) &&
      (verb === "return" || row.option === tail));
    if (offered.length !== 1 && (verb === "check" || verb === "close") && controller.send) {
      // The step may not have a button now. Marshal answers the typed command itself.
      return controller.send(text);
    }
    if (offered.length !== 1) {
      return {message: "This task command is unavailable. Check the task and its options."};
    }
    if (verb === "return" && !tail) return {message: "Add a note explaining what to change."};
    return controller.work(offered[0].cap, verb === "return" ? {reason: tail} : {}, text);
  }

  function dismiss() {
    if (!dialog.open) return;
    dialog.close();
    (opener === input ? trigger : opener).setAttribute("aria-expanded", "false");
    composing = false;
    if (opener.isConnected && !opener.hidden && !opener.disabled) opener.focus();
    else composer.focus();
  }

  function pick(row) {
    dismiss();
    composer.focus();
    // Use the composer's own send path, including its draft generation and
    // pending guard. Never overwrite a draft or click a streaming Stop button.
    if (input.value && input.value !== row.line) {
      feedback.textContent = "Finish or clear your draft before choosing a task.";
      return;
    }
    input.value = row.line + (row.verb === "return" ? " " : "");
    input.dispatchEvent(new Event("input", {bubbles: true}));
    if (row.verb === "return") feedback.textContent = "Add a note explaining what to change.";
    else if (submit.getAttribute("aria-label") === "Send") submit.click();
    else feedback.textContent = "Command ready. Press Enter to send.";
  }

  async function change(action) {
    if (busy) return;
    busy = true;
    dismiss();
    feedback.textContent = "Waiting for confirmation…";
    try {
      const result = await action();
      feedback.textContent = result?.message ||
        (result?.accepted === true ? "Confirmed" : "Check the result before trying again.");
    } catch {
      feedback.textContent = "Could not confirm. Check the result before trying again.";
    } finally {
      busy = false;
    }
  }

  function insert(text) {
    dismiss();
    composer.focus();
    if (input.readOnly) return;
    if (input.value) {
      feedback.textContent = "Set aside or finish your draft first.";
      return;
    }
    composer.fill(text + (text === "@" || text === "/" ? "" : " "), false);
  }

  // The model and its effort are one choice and one request.
  function choiceForm() {
    const [model, effort] = ["Model", "Effort"].map((label, i) => {
      const field = node("input");
      field.value = saved.split(/\s+/)[i] || "default";
      field.setAttribute("aria-label", label);
      field.setAttribute("autocomplete", "off");
      field.setAttribute("spellcheck", "false");
      return field;
    });
    const wrong = node("p");
    wrong.setAttribute("role", "alert");
    form = node("form");
    for (const [label, field] of [["Model", model], ["Effort", effort]]) {
      const row = node("label", label);
      row.append(field);
      form.append(row);
    }
    const save = node("button", "Save model and effort");
    save.type = "submit";
    form.append(node("p", "Changes apply at the next start of the Marshal chat. The open chat keeps its model and effort. Type default for the usual one. An effort is minimal, low, medium, high, xhigh, max or ultra."), wrong, save);
    restartButton = node("button", "Save and restart chat now");
    restartButton.type = "submit";
    restartButton.hidden = !restartChoice;
    form.append(restartButton);
    form.addEventListener("submit", e => {
      e.preventDefault();
      const values = [model.value.trim(), effort.value.trim().toLowerCase()];
      if (values.some(v => !v || /\s/.test(v))) {
        wrong.textContent = "Give one model and one effort, each a name without spaces.";
        return;
      }
      const action = e.submitter === restartButton ? restartChoice : choice;
      if (action) change(() => controller.setting(action, values.join(" ")));
    });
    list.replaceChildren();
    list.append(form);
  }

  function render() {
    if (panel === "choice") {
      // What is being typed outlives a new snapshot.
      if (choice) {
        if (!form) choiceForm();
        restartButton.hidden = !restartChoice;
        return;
      }
      feedback.textContent = "The model and effort cannot be changed now.";
      dismiss();
      return;
    }
    const active = document.activeElement;
    const query = filter.value.trim().toLowerCase().split(/\s+/);
    list.replaceChildren();
    function item(label, hint, action, extra = "") {
      const words = [label, hint, extra].join(" ").toLowerCase();
      if (panel === "functions" && !query.every(part => words.includes(part))) return;
      const el = button(label, () => {
        if (dialog.open && list.contains(el)) action();
      });
      if (hint) el.append(node("code", hint));
      el.setAttribute("aria-label", [label, hint].filter(Boolean).join(" · "));
      list.append(el);
      return el;
    }
    // Auto stays in sight while it is locked, and choosing it only says why.
    function lockedAuto() {
      const said = node("p", autoSaid ? autoLocked : "");
      said.setAttribute("role", "status");
      const el = item("Auto", "Soon", () => {
        autoSaid = true;
        said.textContent = autoLocked;
      });
      const ns = "http://www.w3.org/2000/svg", lock = document.createElementNS(ns, "svg"), shape = document.createElementNS(ns, "path");
      lock.setAttribute("class", "lock-icon");
      lock.setAttribute("viewBox", "0 0 16 16");
      lock.setAttribute("aria-hidden", "true");
      shape.setAttribute("d", "M3.5 7.5h9v6h-9zM5.5 7.5V5a2.5 2.5 0 0 1 5 0v2.5");
      lock.append(shape);
      el.textContent = "";
      el.append(lock, node("span", "Auto"), node("code", "Soon"));
      el.className = "cf-locked";
      el.setAttribute("aria-disabled", "true");
      el.setAttribute("aria-label", "Auto · locked · Soon");
      list.append(said);
    }
    if (panel === "functions") {
      for (const row of commands) {
        const step = {check: "Run the final check", close: "Deliver the run"}[row.verb];
        if (step) {
          item(step, row.hint, () => pick(row), row.line);
          continue;
        }
        const name = row.verb[0].toUpperCase() + row.verb.slice(1);
        const detail = row.verb === "return" ? " with a note" :
          {"--skip-tests": " without tests", "--from-scratch": " from scratch"}[row.option] || "";
        const warning = row.cap.warning ? " · " + row.cap.warning : "";
        item(name + " task " + row.task + detail + warning, row.hint, () => pick(row), row.line);
      }
      if (catalog.streaming && catalog.stop && !submit.disabled && submit.getAttribute("aria-label") === "Stop reply") {
        item("Stop the answer", "Esc", () => {
          dismiss();
          if (!submit.disabled && submit.getAttribute("aria-label") === "Stop reply") submit.click();
        });
      }
      if (stop) {
        item("Stop running work", "/marshal stop", () => change(() => controller.work(stop, {})));
      }
      if (!modeButton.hidden) item("Work mode", modeButton.textContent, () => open("mode"));
      const tools = catalog.tools?.() || [];
      const primary = ["Runs", "Tasks", "Open diff", "Status line", "Advanced"];
      function tool([label, hint, run, extra]) {
        item(label, hint, () => { dismiss(); run(); }, extra);
      }
      for (const name of primary) {
        const entry = tools.find(([label]) => label === name);
        if (entry) tool(entry);
      }
      for (const [label, control] of catalog.pickers?.() || []) {
        const now = (control.getAttribute?.("aria-label") || "").match(/^[^:]+: (.*)$/)?.[1] ?? control.textContent;
        item(label, now === label ? "" : now, () => {
          dismiss();
          if (!control.hidden && !control.disabled) control.click();
        });
      }
      // The model's window holds every engine; this older one is for a page without it.
      if (!engineButton.hidden && !(catalog.pickers?.() || []).some(([label]) => label === "Model")) item("Engine and model", marshal.provider, () => open("engine"));
      for (const entry of tools) if (!primary.includes(entry[0])) tool(entry);
      const drafts = composer.tools?.querySelector("button[aria-controls=cc-drafts]");
      if (drafts && !drafts.hidden) item("Drafts", drafts.textContent, () => { dismiss(); drafts.click(); });
      if (!input.readOnly && catalog.commands) {
        item("Files of the project", "@", () => insert("@"));
        item("Commands", "/", () => insert("/"));
        for (const command of catalog.commands()) {
          const hint = [command.of, command.meaning, command.hint].filter(Boolean).join(" · ");
          item(command.text, hint, () => insert(command.text));
        }
      }
      item("Keys and commands", "Ctrl K / Cmd K", () => open("help"));
      if (query[0]) {
        for (const name of catalog.terminalCommands?.() || []) {
          if (query.every(part => ("/" + name).toLowerCase().includes(part))) {
            list.append(node("p", "/" + name + " · Terminal only"));
          }
        }
      }
      if (!list.children.length) list.append(node("p", "No matching functions."));
    } else if (panel === "engine") {
      // Worker installation and sign-in data do not authorize a switch.
      if (marshal.provider) list.append(node("p", marshal.provider + " · current"));
      for (const name of installed) list.append(node("p", name + " · installed"));
      list.append(node("p", "OpenCode · worker only"));
      if (marshal.provider) {
        list.append(node("h3", "Model"));
        if (marshal.model) list.append(node("p", marshal.model + (marshal.modelDefault ? " (default)" : "")));
        else if (marshal.modelDefault) list.append(node("p", "Default model (name unknown)"));
        if (choice) item("Change model and effort", "", () => open("choice"));
        else if (marshal.provider.toLowerCase() === "agy") list.append(node("p", "agy offers no model choice."));
      }
    } else if (panel === "mode") {
      if (mode) list.append(node("p", labels[mode] + " · current"));
      if (!modes && !autoLocked) list.append(node("p", "You can change mode at the next goal."));
      else for (const value of modes?.values || []) {
        if (value !== mode && (value === "manual" || value === "auto")) {
          item(labels[value], value === "auto" ? "plans, builds and checks by itself" : "you lead, step by step", () => change(() => controller.setting(modes, value)));
        }
      }
      if (autoLocked) lockedAuto();
    } else {
      list.append(node("p", "Ctrl K or Cmd K opens Functions. Use the arrow keys to move, Enter to choose and Esc to close."));
      list.append(node("p", "Enter sends a message. Shift Enter adds a line. Up in an empty box recalls earlier messages."));
      if (catalog.commands) list.append(node("p", "Type / for commands or @ for files. Tab accepts a suggestion. Esc closes the list."));
      for (const row of commands) list.append(node("p", row.line + (row.verb === "return" ? " <note>" : "")));
    }
    if (active && active !== document.activeElement && dialog.open) {
      const same = Array.from(list.querySelectorAll("button")).find(b => b.textContent === active.textContent);
      (same || (filter.hidden ? close : filter)).focus();
    }
  }

  function open(next, source) {
    if (busy || (source && dialog.open)) return;
    if (source) {
      opener = source;
      (source === input ? trigger : source).setAttribute("aria-expanded", "true");
    }
    panel = next;
    form = null;
    autoSaid = false;
    dialog.className = "cf-" + panel;
    title.textContent = {functions: "Functions", engine: "Engine", choice: "Model and effort", mode: "Work mode", help: "Keys and commands"}[panel];
    dialog.setAttribute("aria-label", title.textContent);
    title.hidden = panel === "functions";
    filter.hidden = !title.hidden;
    filter.value = "";
    render();
    if (!dialog.open) dialog.showModal();
    (filter.hidden ? list.querySelector("input") || list.querySelector("button") || close : filter).focus();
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
    } else if (panel === "choice") {
      // Enter saves the form. The arrows stay in the text.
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

  function update(frame, state, actions = {}) {
    catalog = state;
    catalog.refreshCommands = () => {
      if (dialog.open && panel === "functions" && catalog === state) render();
    };
    controller = {...actions, send: state.send};
    autoLocked = frame.top?.autoLocked || "";
    mode = frame.top?.chooseWorkMode ? "" : frame.top?.workMode?.toLowerCase();
    const caps = frame.settingsActions?.capabilities || [];
    const setting = key => caps.find(c => c.op === "settings/set" &&
      c.target.kind === "setting" && c.target.id === key);
    commands = mode === "manual" && actions.work ? taskCommands(caps) : [];
    // Auto has its own Stop button. In Manual it is offered while a worker works.
    stop = mode === "manual" && actions.work && frame.tasks?.some(t => t.state === "building" || t.state === "review") &&
      caps.find(c => c.op === "run/stop" && c.target.kind === "run" && c.token);
    modes = actions.setting && setting("work-mode");
    // top.run is a display title, including the last completed run. The
    // writer withdraws work-mode while a goal or run is active.
    const locked = key => frame.settings?.rows?.some(r => r.key === key && r.lockedReason);
    if (!modes?.values?.length || locked("work-mode")) modes = null;
    modeButton.textContent = labels[mode] || "Choose mode";
    modeButton.hidden = !labels[mode] && !modes;
    marshal = frame.marshal || {};
    const provider = marshal.provider?.trim().toLowerCase();
    if (provider === "opencode") marshal = {};
    installed = (frame.workers || []).filter(w => w.installed)
      .map(w => w.provider.toLowerCase())
      .filter(name => name !== provider && ["claude", "codex", "agy"].includes(name));
    choice = (provider === "codex" || provider === "claude") && actions.setting &&
      !locked("marshal-model") && !locked("marshal-effort") && setting("marshal-choice");
    restartChoice = choice && setting("marshal-choice-restart");
    saved = frame.settings?.rows?.find(r => r.key === "marshal-choice")?.value || "";
    engineButton.hidden = !provider && !frame.workers?.length;
    engineButton.textContent = marshal.provider || "Engine";
    if (marshal.model) engineButton.append(node("span", " " + marshal.model));
    const manual = mode === "manual";
    composer.update({
      ...state, mode, contextPct: state.contextPct ?? frame.console?.status?.contextPct,
      functions: manual ? () => open("functions", document.activeElement === input ? input : trigger) : null,
      send: state.send || commands.length ? send : null
    });
    if (dialog.open) {
      if ((opener === trigger || opener === input) && !manual ||
          panel === "engine" && engineButton.hidden || panel === "mode" && modeButton.hidden) dismiss();
      else render();
    }
  }
  return {element, modeButton, engineButton, update, dismiss};
}
