// One instance per composer and thread. Mount element beside the composer.
// Call update(frame, composerState, controller) on every Board snapshot.
// controller.press(cap, payload, button) carries out what one press asked for;
// the page's own line says how it went.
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
  element.append(feedback, dialog);
  trigger.setAttribute("aria-haspopup", "dialog");
  trigger.setAttribute("aria-expanded", "false");
  trigger.setAttribute("aria-keyshortcuts", "Control+k Meta+k");
  trigger.setAttribute("aria-label", "Functions");
  trigger.setAttribute("data-hint", "Ctrl K / Cmd K in the message box");
  trigger.append(node("kbd", "Ctrl K"));

  let mode, controller, opener, panel, catalog;
  let stop, commands = [], steps = [], asking = null, composing = false;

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
        rows.push({cap, task: "", verb: step, detail: ""});
        continue;
      }
      if (!task) continue;
      const [verb, detail] = {
        "manual/build": ["build", ""], "manual/build.skip-tests": ["build", " without tests"],
        "manual/build.from-scratch": ["build", " from scratch"], "manual/review": ["review", ""],
        "manual/merge": ["merge", ""], "task/return": ["return", " with a note"]
      }[cap.op] || [];
      if (verb) rows.push({cap, task, verb, detail});
    }
    return rows;
  }

  // The steps before the first task, in the order in which they come.
  const planning = [
    ["manual/goal", "Save as the goal"], ["manual/plan", "Draft requirements and design"],
    ["manual/architecture", "Draw the architecture"], ["manual/tasks", "Prepare tasks"],
    ["manual/tasks.import", "Import the prepared tasks"], ["manual/approve", "Approve plan"],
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
    return row.verb[0].toUpperCase() + row.verb.slice(1) + " task " + row.task + row.detail;
  }

  function send(text) {
    feedback.textContent = "";
    return controller.send ? controller.send(text) : {message: "Chat is unavailable."};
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
      // The goal comes from the owner, the other steps from Marshal.
      for (const {cap, name} of controller.press ? steps : []) {
        item(name, "", el => cap.op === "manual/goal" ?
          ask(cap, {title: name, label: "What do you want built?", go: "Save as the goal", key: "text"}) :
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
      const tools = catalog.tools?.() || [];
      const primary = ["Runs", "Tasks", "Open diff", "Status line"];
      function tool([label, hint, run, extra, locked]) {
        item(label, hint, () => { dismiss(); run(); }, extra, locked);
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
    if (source && dialog.open) return;
    if (source) {
      opener = source;
      (source === input ? trigger : source).setAttribute("aria-expanded", "true");
    }
    panel = next;
    if (panel !== "ask") asking = null;
    dialog.className = "cf-" + panel;
    title.textContent = {functions: "Functions", ask: asking?.title, help: "Keys"}[panel];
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
    controller = {...actions, send: state.send};
    mode = frame.top?.workMode?.toLowerCase();
    const caps = frame.settingsActions?.capabilities || [];
    commands = mode === "manual" && actions.press ? taskCommands(caps) : [];
    steps = mode === "manual" ? planningSteps(caps) : [];
    // It is offered while a worker works.
    stop = mode === "manual" && actions.press && frame.tasks?.some(t => t.state === "building" || t.state === "review") &&
      caps.find(c => c.op === "run/stop" && c.target.kind === "run" && c.token);
    const manual = mode === "manual";
    composer.update({
      ...state, mode, contextPct: state.contextPct ?? frame.console?.status?.contextPct,
      functions: manual ? () => open("functions", document.activeElement === input ? input : trigger) : null,
      send: state.send ? send : null
    });
    if (dialog.open) {
      if (panel === "ask") render();
      else if ((opener === trigger || opener === input) && !manual) dismiss();
      else render();
    }
  }
  return {element, update, dismiss};
}
