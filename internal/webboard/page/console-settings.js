// Mount once per Settings visit. Pass mergeChoiceRows and settingMeta from the
// Board, then call update(frame) on repaint and destroy() on route exit.
// submit(capability, value, projectId) runs the existing preview, confirmation
// and receipt flow for that exact snapshot. Return the receipt, never a link.
// Optional evidence(row) supplies only published facts, never inferred picks.
// The retained router owns Memory, report preview, explicit Send and Back.
const displayKey = "console-display";
const claudeLimitsKey = "read-claude-limits";
const pinKey = "setting-pin";
// What an owner changes most stands on top: who builds, who reviews, how many
// at once, the checks, what may run without a question, and the work mode.
// Each place takes the first of its keys that this edition lets the owner set.
const firstKeys = [
  ["failover-order", "codex-worker-choice", "claude-worker-choice", "agy-worker-choice", "opencode-worker-choice"],
  ["review-provider"],
  ["global-cap"],
  ["worker-test-command"],
  ["worker-allow-commands"],
  ["work-mode"]
];

function hasValue(value) {
  return value != null && String(value).trim() !== "";
}

// What Marshal would choose has lines of its own beside the source.
function sourceText(row) {
  return row.pick ? String(row.source || "").replace(/ · Marshal would .*$/, "") : row.source;
}

function settingsRows(frame, host) {
  const actions = frame.settingsActions || {};
  const source = frame.settings?.rows || [];
  const listed = (host.mergeChoiceRows ? host.mergeChoiceRows(source) : source)
    .filter(row => row.key !== displayKey);
  const first = firstKeys.map(keys => keys.map(key => listed.find(row => row.key === key && row.scope !== "build"))
    .find(Boolean)).filter(Boolean);
  const rows = first.concat(listed.filter(row => !first.includes(row)));
  const display = actions.console;
  if (display?.preference) {
    rows.push({
      key: displayKey, value: display.preference.hideDots ? "off" : "on",
      scope: "user", source: "Console preferences", ownerOnly: true,
      help: "Show faint dots in empty space on the welcome screen."
    });
  }
  return rows.map(row => {
    const dots = row.key === displayKey;
    const claude = row.key === (host.claudeLimitsKey || claudeLimitsKey);
    const cap = actions.capabilities?.find(c => c.op === "settings/set" &&
      c.target.kind === "setting" && c.target.id === row.key);
    // Marshal may change these by itself until the owner pins the value.
    // A model and its effort are one row, and each half has its own pin.
    const source = String(row.source || "");
    const pinned = /-choice$/.test(row.key) ? /model: pinned: /.test(source) && /effort: pinned: /.test(source) : /pinned: /.test(source);
    const pin = pinned ? null : actions.capabilities?.find(c =>
      c.op === "settings/set" && c.target.kind === "setting" && c.target.id === pinKey &&
      c.token && host.submit && c.values?.includes(row.key));
    const outside = /changed outside Marshal[^·]*/.exec(source)?.[0].trim() || "";
    const meta = dots ? {label: "Backdrop"} : host.settingMeta?.(row);
    const facts = dots ? {pick: "on", overridden: row.value === "off"} : host.evidence?.(row) ||
      (row.pick ? {pick: row.pick, why: row.pickReason, observed: true} : {});
    const values = dots ? ["on", "off"] : cap?.values || [];
    const writable = cap?.token && host.submit && (!claude || values.length);
    const lock = row.lockedReason || (writable ? "" : "Read only on this Board." +
      (outside ? " Confirm it in the terminal: /marshal settings " + row.key + " <value>" : ""));
    const value = hasValue(row.value) ? row.value : row.effective;
    const current = hasValue(value) ? value : "Unknown";
    // The Board's read-only fallback explains editing, not a missing value.
    let reason = "";
    if (/^(unknown|not available)$/i.test(String(current).trim())) {
      reason = row.lockedReason?.trim() || facts.reason?.trim() ||
        (hasValue(value) ? "No reason provided." : "No value reported.");
    }
    const restart = row.key === "marshal-choice" && actions.capabilities?.find(c =>
      c.op === "settings/set" && c.target.kind === "setting" && c.target.id === "marshal-choice-restart" && c.token);
    return {row, cap, restart, pin, outside, lock, facts, values, dots, claude, current, reason, label: meta?.label || row.key,
      help: (row.key === "marshal-choice" || row.key === "global-cap" || /^(claude|codex|agy|opencode)-limit$/.test(row.key)) && meta?.help || facts.reason || row.help || meta?.help, project: actions.projectId,
      display: dots ? display : null};
  });
}

// Only Board display text belongs here. Never render a capability, request,
// confirmation, raw transport exception or authenticated link.
function visible(value) {
  return String(value ?? "").replace(/\S*token(?:=|%3d)\S*/gi, "[hidden]");
}

export function mountConsoleSettings(root, host) {
  const doc = root.ownerDocument;
  let items = [], selected, pending, draft, feedback, asking, timer, signature, disposed = false;

  function add(parent, tag, text, cls) {
    const node = doc.createElement(tag);
    if (cls) node.className = cls;
    if (text != null) node.textContent = visible(text);
    parent.appendChild(node);
    return node;
  }

  function button(parent, label, id, click) {
    const b = add(parent, "button", label);
    b.type = "button";
    b.dataset.focus = id;
    b.onclick = click;
    return b;
  }

  function notify(message) {
    feedback = {key: selected, message};
    root.querySelector('[role="status"]').textContent = visible(message);
  }

  async function submit(item, value, pin, restart) {
    if (disposed || !items.includes(item) || !pin && item.lock || item.row.key !== selected) return;
    if (pending) {
      notify("Wait for the previous change to finish.");
      return;
    }
    if (item.dots) {
      const {revision, preference} = item.display;
      value = JSON.stringify({revision, preference: {...preference, hideDots: value === "off"}});
    }
    const request = pending = {key: selected, draft};
    notify("Checking change…");
    try {
      const receipt = await host.submit(pin ? item.pin : restart ? item.restart : item.cap, value, item.project);
      if (disposed || pending !== request) return;
      if (receipt?.status === "applied" && selected === request.key && draft === request.draft) draft = null;
      feedback = {key: request.key, message: receipt?.result || receipt?.text ||
        (receipt?.status === "applied" ? "Applied." : "Check the receipt before trying again.")};
    } catch (error) {
      if (!disposed && pending === request) {
        feedback = {key: request.key, message: error?.message || "Could not check the change."};
      }
    } finally {
      if (!disposed && pending === request) {
        pending = null;
        render();
      }
    }
  }

  // A press on the value that is set changes nothing. It reads the settings
  // again and says so, for instance after a change with an unknown outcome.
  async function recheck(item, value) {
    const key = item.row.key;
    if (disposed || pending || key !== selected) return;
    notify("Checking…");
    let now;
    try { now = await host.check?.(key); } catch { now = null; }
    if (disposed || pending || key !== selected) return;
    notify(now === null ? "Could not check the current value." :
      now === undefined || now === value ? "Already set to " + value + "." : "It is now " + now + ".");
  }

  function cards(panel, item) {
    const {row, values, facts, dots, claude} = item;
    const group = add(panel, "div", null, "cs-options");
    group.setAttribute("role", "radiogroup");
    group.setAttribute("aria-label", item.label);
    const preview = add(panel, "p", "", "cs-preview");
    const reset = () => { clearTimeout(timer); preview.textContent = ""; };
    const choices = values.map((value, index) => {
      const checked = value === row.value;
      const pick = value === facts.pick;
      const sample = dots ? (value === "on" ? "Dotted background" : "Plain background") :
        claude ? (value === "off" ? "Stop reading the token for limits" : "Read limits only") :
        facts.previews?.[value] || [value, row.units, row.applies].filter(Boolean).join(" · ");
      const b = button(group, null, "option-" + index, () => {
        reset();
        // A value changed outside Marshal is confirmed by setting it again.
        if (!checked && item.cap?.warning) {
          asking = {key: row.key, value};
          render("confirm");
        } else if (!checked || item.outside || (pick && facts.overridden && facts.restoreValue !== undefined)) {
          submit(item, pick && facts.restoreValue !== undefined ? facts.restoreValue : value);
        } else recheck(item, value);
      });
      b.setAttribute("role", "radio");
      b.setAttribute("aria-checked", String(checked));
      b.tabIndex = checked || (index === 0 && !values.includes(row.value)) ? 0 : -1;
      const title = add(b, "span", value);
      if (pick) add(title, "small", "Marshal’s pick");
      if (checked) add(title, "b", "✓").setAttribute("aria-hidden", "true");
      add(b, "code", sample, dots && value === "on" ? "cs-dots" : "");
      const peek = () => {
        reset();
        timer = setTimeout(() => { preview.textContent = visible("Preview · " + sample); }, 60);
      };
      b.onpointerenter = event => { if (event.pointerType === "mouse") peek(); };
      b.onfocus = () => {
        for (const choice of choices) choice.tabIndex = choice === b ? 0 : -1;
        peek();
      };
      b.onkeydown = event => {
        const last = values.length - 1;
        const next = {ArrowLeft: index - 1, ArrowUp: index - 1, ArrowDown: index + 1,
          ArrowRight: index + 1, Home: 0, End: last}[event.key];
        if (event.key === "Escape") reset();
        else if (typeof next === "number") {
          const target = choices[(next + values.length) % values.length];
          target.focus();
        } else return; // Native button Enter and Space activate the choice.
        event.preventDefault();
        event.stopPropagation();
      };
      return b;
    });
    if (asking?.key === row.key && values.includes(asking.value) && asking.value !== row.value) {
      const {value} = asking, actions = add(panel, "div");
      const done = go => { asking = null; render("option-" + values.indexOf(value)); if (go) submit(item, value); };
      button(actions, "Change to " + value, "confirm", () => done(true));
      button(actions, "Keep " + item.current, "keep", () => done(false));
    }
    group.onpointerleave = reset;
    group.onfocusout = event => {
      reset();
      if (!group.contains(event.relatedTarget)) {
        const index = Math.max(0, values.indexOf(row.value));
        choices.forEach((choice, i) => { choice.tabIndex = i === index ? 0 : -1; });
      }
    };
  }

  function editor(panel, item) {
    const form = add(panel, "form");
    const field = add(form, "input");
    field.type = "text";
    field.dataset.focus = "value";
    field.setAttribute("aria-label", item.label);
    field.value = draft?.value ?? visible(item.row.value);
    field.oninput = () => {
      draft = {value: field.value, revision: draft?.revision ?? item.cap.revision};
    };
    const stale = draft && draft.revision !== item.cap.revision;
    if (stale) {
      add(panel, "p", "Settings changed. Reload the current value before editing again.");
      button(form, "Reload", "reload", () => { draft = null; render("value"); });
    } else {
      button(form, "Apply", "apply").type = "submit";
      if (item.restart) button(form, "Save and restart chat now", "restart", () => submit(item, field.value, false, true));
    }
    form.onsubmit = event => {
      event.preventDefault();
      if (!stale && draft) submit(item, field.value);
    };
  }

  // The pages beside Settings: one quiet row under the list.
  function related(parent) {
    const links = add(parent, "nav", null, "cs-links");
    links.setAttribute("aria-label", "Related pages");
    for (const [name, hash] of [["Memory", "#memory"], ["Report a problem", "#settings/report"], ["All settings", "#settings"]]) {
      const link = add(links, "a", name);
      link.href = hash;
      link.dataset.focus = hash;
    }
    if (host.docsURL) {
      const docs = add(links, "a", "Documentation");
      docs.href = host.docsURL;
      docs.target = "_blank";
      docs.rel = "noopener noreferrer";
      docs.dataset.focus = "docs";
    }
  }

  function render(focus) {
    clearTimeout(timer);
    const active = doc.activeElement;
    if (!focus && root.contains(active)) focus = active.dataset.focus;
    const scroll = root.scrollTop;
    const move = focus === "detail" && active?.dataset.focus !== "detail";
    const top = root.querySelector(".cs-nav")?.scrollTop || 0;
    const caret = active?.selectionStart;
    root.replaceChildren();
    const view = add(root, "section", null, "console-settings");
    add(view, "h1", "Settings");
    const item = items.find(x => x.row.key === selected) || items[0];
    if (!item) { add(view, "p", "No settings available."); related(view); return; }
    selected = item.row.key;
    const wrap = add(view, "div", null, "cs-wrap");
    const nav = add(wrap, "div", null, "cs-nav");
    nav.setAttribute("role", "group");
    nav.setAttribute("aria-label", "Settings");
    for (const entry of items) {
      const id = entry.row.key;
      const b = button(nav, entry.label, "row-" + id, () => {
        if (entry !== item) {
          selected = id;
          draft = asking = null;
          render("detail");
        }
      });
      b.setAttribute("aria-pressed", String(entry === item));
      add(b, "code", entry.current);
      if (entry.reason) add(b, "span", entry.reason, "cs-reason");
      if (entry.outside) add(b, "span", "Changed outside Marshal", "cs-reason");
    }
    if (host.editStatus) button(nav, "Status line", "status-line", host.editStatus);
    nav.scrollTop = top;
    const panel = add(wrap, "section", null, "cs-detail");
    const {row, label, facts, lock, current} = item;
    const heading = add(panel, "h2", label);
    heading.tabIndex = -1;
    heading.dataset.focus = "detail";
    const lead = facts.overridden ? "You chose " + current + "." :
      facts.observed ? "Current choice · " + current + "." + (facts.pick === current ? " Marshal would choose the same." : "") :
      facts.pick === current ? "Marshal chose " + current + "." : "Current choice · " + current;
    add(panel, "p", [lead, facts.pick && facts.pick !== current ? "Marshal’s pick · " + facts.pick : "",
      item.help].filter(Boolean).join(" "));
    if (facts.why) add(panel, "p", "Why · " + facts.why);
    if (item.claude) add(panel, "p", "Marshal reads your Claude sign-in token only to show limits. Access is read-only.");
    add(panel, "p", ["Source · " + (sourceText(row) || "Unknown"), "Scope · " + (row.scope || "Unknown"),
      facts.age, row.applies, row.ownerOnly && "Owner only"].filter(Boolean).join(" / "), "cs-meta");
    if (hasValue(row.effective) || hasValue(row.next)) add(panel, "p", [
      hasValue(row.effective) && "Effective · " + row.effective,
      hasValue(row.next) && "Next · " + row.next].filter(Boolean).join(" / "));
    if (item.outside) add(panel, "p", item.outside.replace(/^c/, "C").replace(/[.]?$/, "."), "cs-reason");
    if (item.cap?.warning) add(panel, "p", item.cap.warning);
    if (lock) add(panel, "p", "Locked · " + lock);
    else if (item.values.length) cards(panel, item);
    else editor(panel, item);
    if (item.pin) {
      button(panel, "Pin this value", "pin", () => submit(item, item.row.key, true));
      add(panel, "p", "Marshal will not change a pinned setting by itself.");
    }
    const status = add(panel, "p", feedback?.key === selected ? feedback.message : "");
    status.setAttribute("role", "status");
    related(wrap);
    const target = Array.from(view.querySelectorAll("[data-focus]")).find(el => el.dataset.focus === focus);
    target?.focus({preventScroll: !move});
    if (caret != null && target?.setSelectionRange) target.setSelectionRange(caret, caret);
    if (!move) root.scrollTop = scroll;
  }

  return {
    update(frame) {
      if (disposed) return;
      const previous = items.find(x => x.row.key === selected);
      const updated = settingsRows(frame, host);
      // Passive frames can rotate the command token during typing. Refresh
      // authority without replacing the input, caret or keyboard preview.
      const layout = JSON.stringify(updated.map(({cap, pin, restart, ...rest}) => [rest, restart?.attemptId, cap?.revision, cap?.warning, pin?.revision]));
      if (layout === signature) {
        updated.forEach((entry, i) => { items[i].cap = entry.cap; items[i].restart = entry.restart; items[i].pin = entry.pin; });
        return;
      }
      signature = layout;
      items = updated;
      const next = items.find(x => x.row.key === selected);
      if (previous?.project !== items[0]?.project) {
        selected = undefined;
        draft = feedback = pending = asking = null;
      }
      if (!next || next.lock || next.values.length) draft = null;
      render();
    },
    destroy() {
      disposed = true;
      clearTimeout(timer);
      root.replaceChildren();
    }
  };
}
