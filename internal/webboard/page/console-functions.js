// One instance per composer and thread. Mount element beside the composer,
// or move modeButton into the status line.
// Call update(frame, composerState, controller) on every Board snapshot.
// controller.press(cap, payload, button) carries out what one press asked for,
// and controller.choose(cap, value, button) one setting; the page's own line
// says how it went. controller.work(cap, payload, originalLine) stages a task
// command that was typed into the message box.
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
  element.append(modeButton, feedback, dialog);
  modeButton.className = "cf-mode";
  for (const el of [trigger, modeButton]) {
    el.setAttribute("aria-haspopup", "dialog");
    el.setAttribute("aria-expanded", "false");
  }
  trigger.setAttribute("aria-keyshortcuts", "Control+k Meta+k");
  trigger.setAttribute("aria-label", "Functions");
  trigger.setAttribute("data-hint", "Ctrl K / Cmd K in the message box");
  trigger.append(node("kbd", "Ctrl K"));

  let mode, controller, modes, opener, panel, catalog;
  let autoLocked = "", autoSaid = false;
  let stop, commands = [], steps = [], asking = null, composing = false;
  const labels = {manual: "Manual", auto: "Auto"};

  // Match only the Board's advertised task operations. Never derive permission
  // from a task state, a visible worker or another operation on the same run.
  function taskCommands(caps) {
    const rows = [];
    for (const cap of caps) {
      if (!cap.runId || !cap.attemptId) continue;
      const returning = cap.op === "task/return";
      if (returning ? cap.target.kind !== "task" :
          cap.target.kind !== "run" || cap.target.id !== cap.runId) continue;
      const task = returning ? cap.target.id : cap.taskId;
      const step = {"manual/check": "check", "manual/close": "close"}[cap.op];
      if (step && !task) {
        rows.push({cap, task: "", target: "", verb: step, option: ""});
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
      rows.push({cap, task, target, verb, option});
    }
    return rows;
  }

  // The steps before the first task, in the order in which they come.
  const planning = [
    ["manual/goal", "Save the goal"], ["manual/plan", "Write the requirements and the design"],
    ["manual/architecture", "Draw the architecture"], ["manual/tasks", "Prepare the tasks"],
    ["manual/tasks.import", "Import the published tasks"], ["manual/approve", "Approve the plan"],
    ["manual/use-plan", "Use the approved plan"]
  ];
  function planningSteps(caps) {
    return planning.flatMap(([op, name]) => {
      const cap = caps.find(c => c.op === op && c.attemptId && (op === "manual/approve" ?
        c.runId && c.target.kind === "run" && c.target.id === c.runId :
        c.target.kind === "goal" || c.target.kind === "project"));
      return cap ? [{cap, name}] : [];
    });
  }

  function rowName(row) {
    const step = {check: "Run the final check", close: "Deliver the run"}[row.verb];
    if (step) return step;
    const detail = {"--skip-tests": " without tests", "--from-scratch": " from scratch"}[row.option] || "";
    return row.verb[0].toUpperCase() + row.verb.slice(1) + " task " + row.task + (row.verb === "return" ? " with a note" : detail);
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
    asking = null;
    if (opener.isConnected && !opener.hidden && !opener.disabled) opener.focus();
    else composer.focus();
  }

  // The list goes away under the pointer. What a double-click hits then, on the
  // page below, was never meant.
  function guard() {
    const stray = e => {
      if (!(e.detail > 1)) return;
      e.preventDefault();
      e.stopPropagation();
    };
    document.addEventListener("click", stray, true);
    setTimeout(() => document.removeEventListener("click", stray, true), 500);
  }

  // One press does it. The page's own line says what came of it.
  function press(run) {
    guard();
    dismiss();
    feedback.textContent = "";
    run();
  }
  const same = (a, b) => ["op", "runId", "attemptId", "taskId"].every(k => a[k] === b[k]) &&
    a.target.kind === b.target.kind && a.target.id === b.target.id;

  // Two steps need words of the owner first. They are written here, so the
  // message box and what is in it stay as they are.
  function ask(cap, texts) {
    asking = {cap, ...texts};
    open("ask");
  }
  function askForm() {
    const field = node("textarea");
    field.rows = 4;
    field.maxLength = 2000;
    field.setAttribute("aria-label", asking.label);
    field.placeholder = asking.label;
    const gone = node("p");
    gone.setAttribute("role", "status");
    const go = button(asking.go, e => {
      if (e?.detail > 1) return;
      const text = field.value.trim();
      if (!text) { field.focus(); return; }
      const now = asking && offered().find(cap => same(cap, asking.cap));
      if (!now) return;
      const payload = {[asking.key]: text};
      press(() => controller.press(now, payload, go));
    });
    go.className = "cf-go";
    asking.draw = () => {
      const can = offered().some(cap => same(cap, asking.cap));
      go.disabled = !can;
      gone.textContent = can ? "" : "This step cannot be done now. Your words stay here.";
    };
    field.addEventListener("keydown", e => {
      if (e.key !== "Enter" || e.shiftKey || composing || e.isComposing || e.keyCode === 229) return;
      e.preventDefault();
      if (!e.repeat && !go.disabled) go.click();
    });
    list.replaceChildren();
    list.append(field, gone, go);
  }
  function offered() { return [...commands, ...steps].map(row => row.cap); }

  function addFile() {
    dismiss();
    composer.focus();
    if (input.readOnly) return;
    if (input.value) feedback.textContent = "Set aside or finish your draft first.";
    else composer.fill("@", false);
  }

  function render() {
    if (panel === "ask") {
      // What is being typed outlives a new snapshot.
      if (!asking.draw) askForm();
      asking.draw();
      return;
    }
    const active = document.activeElement;
    const query = filter.value.trim().toLowerCase().split(/\s+/);
    list.replaceChildren();
    function item(label, hint, action, extra = "") {
      const words = [label, hint, extra].join(" ").toLowerCase();
      if (panel === "functions" && !query.every(part => words.includes(part))) return;
      const el = button(label, e => {
        // The second click of a double-click was meant for what was here before.
        if (!(e?.detail > 1) && dialog.open && list.contains(el)) action(el);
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
      // The goal comes from the owner, the other steps from Marshal.
      for (const {cap, name} of controller.press ? steps : []) {
        item(name, "", el => cap.op === "manual/goal" ?
          ask(cap, {title: name, label: "What do you want built?", go: "Save the goal", key: "text"}) :
          press(() => controller.press(cap, {}, el)));
      }
      const names = controller.press ? commands.map(rowName) : [];
      names.forEach((name, i) => {
        const row = commands[i], warning = row.cap.warning ? " · " + row.cap.warning : "";
        // Two runs can have a task of one name.
        const run = names.indexOf(name) !== names.lastIndexOf(name) ? row.cap.runId : "";
        item(name + warning, run, el => row.verb === "return" ?
          ask(row.cap, {title: "Return task " + row.task, label: "What should change?", go: "Return the task", key: "reason"}) :
          press(() => controller.press(row.cap, {}, el)));
      });
      if (catalog.streaming && catalog.stop && !submit.disabled && submit.getAttribute("aria-label") === "Stop reply") {
        item("Stop the answer", "Esc", () => {
          dismiss();
          if (!submit.disabled && submit.getAttribute("aria-label") === "Stop reply") submit.click();
        });
      }
      if (stop) {
        item("Stop running work", "", el => press(() => controller.press(stop, {}, el)));
      }
      // With Auto locked nothing is left to choose, once a mode is chosen.
      if (!modeButton.hidden && !(autoLocked && mode)) item("Work mode", modeButton.textContent, () => open("mode"));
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
      for (const entry of tools) if (!primary.includes(entry[0])) tool(entry);
      const drafts = composer.tools?.querySelector("button[aria-controls=cc-drafts]");
      if (drafts && !drafts.hidden) item("Drafts", drafts.textContent, () => { dismiss(); drafts.click(); });
      if (!input.readOnly && catalog.commands) item("Files of the project", "", addFile);
      item("Keys", "", () => open("help"));
      if (!list.children.length) list.append(node("p", "No matching functions."));
    } else if (panel === "mode") {
      if (mode) list.append(node("p", labels[mode] + " · current"));
      if (!modes && !autoLocked) list.append(node("p", "You can change mode at the next goal."));
      else for (const value of modes?.values || []) {
        if (value !== mode && (value === "manual" || value === "auto")) {
          item(labels[value], value === "auto" ? "plans, builds and checks by itself" : "you lead, step by step", el => press(() => controller.choose(modes, value, el)));
        }
      }
      if (autoLocked) lockedAuto();
    } else {
      list.append(node("p", "Ctrl K or Cmd K opens Functions. Use the arrow keys to move, Enter to choose and Esc to close."));
      list.append(node("p", "Enter sends a message. Shift Enter adds a line. Up in an empty box recalls earlier messages."));
      if (catalog.commands) list.append(node("p", "@ lists the files of the project. Tab accepts a suggestion. Esc closes the list."));
    }
    if (active && active !== document.activeElement && dialog.open) {
      const same = Array.from(list.querySelectorAll("button")).find(b => b.textContent === active.textContent);
      (same || (filter.hidden ? close : filter)).focus();
    }
  }

  function open(next, source) {
    if (source && dialog.open) return;
    if (source) {
      opener = source;
      (source === input ? trigger : source).setAttribute("aria-expanded", "true");
    }
    panel = next;
    if (panel !== "ask") asking = null;
    autoSaid = false;
    dialog.className = "cf-" + panel;
    title.textContent = {functions: "Functions", ask: asking?.title, mode: "Work mode", help: "Keys"}[panel];
    dialog.setAttribute("aria-label", title.textContent);
    title.hidden = panel === "functions";
    filter.hidden = !title.hidden;
    filter.value = "";
    render();
    if (!dialog.open) dialog.showModal();
    (filter.hidden ? list.querySelector("textarea") || list.querySelector("button") || close : filter).focus();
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
    } else if (panel === "ask") {
      // The keys belong to the text.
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
    steps = mode === "manual" ? planningSteps(caps) : [];
    // Auto has its own Stop button. In Manual it is offered while a worker works.
    stop = mode === "manual" && actions.press && frame.tasks?.some(t => t.state === "building" || t.state === "review") &&
      caps.find(c => c.op === "run/stop" && c.target.kind === "run" && c.token);
    modes = actions.choose && setting("work-mode");
    // top.run is a display title, including the last completed run. The
    // writer withdraws work-mode while a goal or run is active.
    const locked = key => frame.settings?.rows?.some(r => r.key === key && r.lockedReason);
    if (!modes?.values?.length || locked("work-mode")) modes = null;
    modeButton.textContent = labels[mode] || "Choose mode";
    modeButton.hidden = !labels[mode] && !modes;
    const manual = mode === "manual";
    composer.update({
      ...state, mode, contextPct: state.contextPct ?? frame.console?.status?.contextPct,
      functions: manual ? () => open("functions", document.activeElement === input ? input : trigger) : null,
      send: state.send || commands.length ? send : null
    });
    if (dialog.open) {
      if (panel === "ask") render();
      else if ((opener === trigger || opener === input) && !manual || panel === "mode" && modeButton.hidden) dismiss();
      else render();
    }
  }
  return {element, modeButton, update, dismiss};
}
