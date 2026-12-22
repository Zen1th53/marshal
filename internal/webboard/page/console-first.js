(function () {
  "use strict";

  function element(tag, text) {
    const node = document.createElement(tag);
    if (text) node.textContent = text;
    return node;
  }

  function selectCommand(code, trigger) {
    // A permission prompt may have outlived the user's focus on the card.
    if (document.activeElement !== trigger && document.activeElement !== document.body) return false;
    const selection = window.getSelection();
    if (!selection) return false;
    selection.selectAllChildren(code);
    return selection.toString() === code.textContent;
  }

  // "One engine is missing.", with required programs named, not counted.
  function headline(rows) {
    const missing = rows.filter(row => row.state === "missing");
    const engines = missing.filter(row => !row.required).length;
    const parts = missing.filter(row => row.required).map(row => row.label);
    if (engines) parts.unshift(engines === 1 ? "One engine" : engines + " engines");
    if (!parts.length) return "";
    const last = parts.pop();
    return (parts.length ? parts.join(", ") + " and " + last : last) + (missing.length === 1 ? " is" : " are") + " missing.";
  }

  // Only the server's firstUse projection may supply guidance. Never derive
  // a command from an engine name, diagnostic or provider limit.
  function snapshot(firstUse) {
    if (!Array.isArray(firstUse?.engines)) return null;
    const rows = [];
    for (const entry of firstUse.engines) {
      if (typeof entry?.label !== "string" || !entry.label.trim()) continue;
      const state = ["ready", "missing"].includes(entry.state) ? entry.state : "unknown";
      const reason = state === "missing" && typeof entry.reason === "string" &&
        !/[\x00-\x1f\x7f-\x9f\u2028\u2029]/.test(entry.reason) ? entry.reason.trim() : "";
      const install = state === "missing" && typeof entry.install === "string" &&
        !/[\x00-\x1f\x7f-\x9f\u2028\u2029]/.test(entry.install) ? entry.install.trim() : "";
      rows.push({ label: entry.label, state, reason, install, required: entry.required === true });
    }
    if (!rows.length) return null;

    const g = firstUse.guidance;
    const matches = rows.filter(row => row.label === g?.label);
    if (matches.length === 1 && matches[0].state === "missing" &&
        typeof g.reason === "string" && g.reason.trim() &&
        typeof g.copyCommand === "string" && g.copyCommand.trim() &&
        !/[\x00-\x1f\x7f-\x9f\u2028\u2029]/.test(g.copyCommand)) {
      return { rows, reason: g.reason, command: g.copyCommand };
    }
    return { rows };
  }

  // Mount once in a dedicated slot. Call update(frame.firstUse) on each
  // snapshot and update(null) on exit. checkAgain requests a fresh snapshot;
  // its return value never establishes readiness.
  window.MarshalConsoleFirst = function (slot, checkAgain) {
    let previous;
    let generation = 0;
    const resets = new Map();
    function cancelFeedback(node) {
      for (const [button, timer] of resets) {
        if (node && button !== node) continue;
        clearTimeout(timer);
        resets.delete(button);
      }
    }

    return function update(firstUse) {
      const data = snapshot(firstUse);
      const key = JSON.stringify(data);
      if (key === previous) return;
      cancelFeedback();
      previous = key;
      const version = ++generation;
      const active = document.activeElement;
      const hadFocus = slot.contains(active);
      slot.hidden = !data;
      slot.replaceChildren();
      if (!data) return;

      const root = element("section");
      root.className = "console-first";
      const heading = headline(data.rows);
      if (heading) root.append(element("h1", heading));

      const card = element("div");
      const title = element("h2", (data.rows.some(row => row.required) ? "Programs" : "Engines") + " on this machine");
      title.tabIndex = -1;
      const list = element("ul");
      for (const row of data.rows) {
        const item = element("li");
        item.className = row.state;
        const icon = element("span", row.state === "ready" ? "✓" : row.state === "missing" ? "×" : "?");
        icon.setAttribute("aria-hidden", "true");
        item.append(icon, element("b", row.label), element("span", row.state));
        list.append(item);
      }
      card.append(title, list);
      // Keep focus while busy. A late reply belongs only to its own card.
      function button(label, action, onFailure) {
        const node = element("button", label);
        node.type = "button";
        node.setAttribute("aria-live", "polite");
        node.onclick = async function () {
          if (version !== generation || node.getAttribute("aria-disabled") === "true") return;
          if (copies.includes(node)) {
            cancelFeedback(node);
            node.textContent = label;
          }
          node.setAttribute("aria-disabled", "true");
          try {
            const feedback = await action(node);
            if (version === generation) node.textContent = feedback;
          } catch {
            if (version === generation) node.textContent = onFailure(node);
          } finally {
            node.removeAttribute("aria-disabled");
            if (copies.includes(node) && version === generation) {
              const timer = setTimeout(() => {
                if (version !== generation || resets.get(node) !== timer) return;
                node.textContent = label;
                resets.delete(node);
              }, 1800);
              resets.set(node, timer);
            }
          }
        };
        return node;
      }

      const copies = [];
      let check;
      // One command or link, exactly as the server sent it.
      function install(text, name) {
        const line = element("div");
        const code = element("code", text);
        const copy = button("Copy", async () => {
          await navigator.clipboard.writeText(text);
          return "Copied";
        }, node => selectCommand(code, node) ? "Selected" : "Select manually");
        copy.className = "first-copy";
        copy.title = "Copy for " + name;
        copies.push(copy);
        line.append(code, copy);
        card.append(line);
      }
      const never = "Marshal never installs anything itself. ";
      if (!data.command && data.rows.some(row => row.install)) card.append(element("p", never.trim()));
      for (const row of data.rows) {
        if (row.reason) card.append(element("p", row.reason));
        if (row.install) install(row.install, row.label);
      }
      if (data.command) {
        card.append(element("p", never + data.reason));
        install(data.command, firstUse.guidance.label);
      }

      if (typeof checkAgain === "function") {
        check = button("Check again", async node => {
          node.textContent = "Checking…";
          await checkAgain();
          return "Check again";
        }, () => "Check failed. Try again");
        card.append(check);
      }
      root.append(card);
      slot.append(root);
      if (hadFocus) {
        const same = active.className === "first-copy" &&
          (copies.find(node => node.title === active.title) || copies[0]);
        const target = same || check || title;
        target.focus({ preventScroll: true });
      }
    };
  };
})();
