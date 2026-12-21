// Create one view per session. Mount element in a height-constrained slot
// before calling update(snapshot). Discard the view on session change.
// The wire adapter supplies ordered, bounded, display-safe vm.Thread snapshots
// after validation and secret masking, never provider records or deltas:
//   {available, resync, truncated, turns: [{id, state, prompt,
//     blocks: [{id, kind: "text" | "tool_use", state, text}]}]}
// Keys are opaque strings (encode uint64 block IDs losslessly). On a gap
// supply the projected prefix with resync until an authoritative rebuild.
function createConsoleThread() {
  "use strict";

  function node(tag, className, text) {
    const el = document.createElement(tag);
    el.className = className;
    if (text) el.textContent = text;
    return el;
  }

  function label(el, text) {
    if (el.textContent !== text) el.textContent = text;
  }

  // Keep selection endpoints in the unchanged prefix, even when a final
  // answer corrects the last few characters of a stream.
  function write(el, text) {
    const old = el.data;
    if (old === text) return;
    let i = 0;
    while (i < old.length && old[i] === text[i]) i++;
    el.replaceData(i, old.length - i, text.slice(i));
  }

  function outcome(state, kind, gap) {
    if (state === "interrupted") return "Interrupted";
    if (state === "complete") return "Complete";
    if (kind !== "text" && state === "failed") return "Failed";
    if (kind === "prompt" && state === "refused") return "Refused";
    if (!gap) {
      if (kind === "prompt" && state === "queued") return "Queued";
      if (kind !== "text" && state === "running") return "Running";
      if (kind === "text" && state === "streaming") return "Streaming";
    }
    return kind === "tool_use" ? "Outcome unavailable" : "Unavailable";
  }

  function message(kind) {
    const row = node("li", "ct-message ct-" + kind);
    const who = node("span", "ct-who", kind === "prompt" ? "you" : "marshal");
    const status = node("span", "ct-state");
    status.setAttribute("role", "status");
    const body = node("p", "ct-body");
    const content = document.createTextNode("");
    body.append(content);
    who.append(status);
    row.append(who, body);
    return { row, render(text, state) {
      write(content, text);
      label(status, state);
      status.classList.toggle("ct-complete", state === "Complete");
      row.classList.toggle("ct-streaming", state === "Streaming");
    }};
  }

  function tool() {
    const row = node("li", "ct-tool");
    const button = node("button", "ct-toggle");
    button.type = "button";
    const name = node("span", "ct-name");
    const status = node("span", "ct-result");
    status.setAttribute("role", "status");
    const detail = node("div", "ct-detail");
    detail.hidden = true;
    button.setAttribute("aria-expanded", "false");
    button.addEventListener("click", () => {
      detail.hidden = !detail.hidden;
      button.setAttribute("aria-expanded", String(!detail.hidden));
      checkScroll();
    });
    button.append(name, status);
    row.append(button, detail);
    return { row, render(text, state) {
      label(name, text);
      label(status, state);
      label(detail, "Tool\n" + text + "\nOutcome\n" + state);
      button.classList.toggle("ct-ok", state === "Complete");
      button.classList.toggle("ct-active", state === "Running");
    }};
  }

  const element = node("div", "console-thread");
  const notice = node("div", "ct-notice");
  notice.setAttribute("role", "status");
  const viewport = node("div", "ct-viewport");
  viewport.tabIndex = 0;
  viewport.setAttribute("role", "region");
  viewport.setAttribute("aria-label", "Conversation");
  const list = node("ol", "ct-list");
  viewport.append(list);
  const jump = node("button", "ct-jump", "Jump to latest");
  jump.type = "button";
  jump.hidden = true;
  element.append(notice, viewport, jump);

  function atEnd() {
    return viewport.scrollHeight - viewport.clientHeight - viewport.scrollTop <= 1;
  }

  function checkScroll() {
    const latest = atEnd();
    if (latest && document.activeElement === jump) viewport.focus({preventScroll: true});
    jump.hidden = latest;
  }

  viewport.addEventListener("scroll", checkScroll);
  jump.addEventListener("click", () => {
    viewport.scrollTop = viewport.scrollHeight;
    checkScroll();
  });

  const rows = new Map();
  function update(snapshot) {
    const next = new Map();
    function add(turn, id, kind, text, state) {
      const key = JSON.stringify([turn, id, kind]);
      const view = rows.get(key) || (kind === "tool_use" ? tool() : message(kind));
      next.set(key, {view, text, state: outcome(state, kind, snapshot.resync)});
    }
    if (snapshot.available) {
      for (const turn of snapshot.turns) {
        add(turn.id, null, "prompt", turn.prompt, turn.state);
        for (const block of turn.blocks || []) {
          if (block.kind === "text" || block.kind === "tool_use") {
            add(turn.id, block.id, block.kind, block.text, block.state);
          }
        }
      }
    }

    // Anchor to a surviving row before changing heights or evicting history.
    const follow = atEnd();
    let anchor, top;
    if (!follow) {
      const edge = viewport.getBoundingClientRect().top;
      for (const {view} of next.values()) {
        if (view.row.parentNode !== list) continue;
        const rect = view.row.getBoundingClientRect();
        if (rect.bottom > edge) {
          anchor = view.row;
          top = rect.top - edge;
          break;
        }
      }
    }

    const warnings = [];
    if (snapshot.resync) warnings.push("Conversation has a gap. Updates unavailable.");
    else if (!snapshot.available) warnings.push("Conversation unavailable.");
    if (snapshot.truncated) warnings.push("Some content was omitted.");
    label(notice, warnings.join(" "));

    for (const [key, {row}] of rows) {
      if (next.has(key)) continue;
      if (row.contains(document.activeElement)) viewport.focus({preventScroll: true});
      row.remove();
      rows.delete(key);
    }
    let cursor = list.firstChild;
    for (const [key, {view, text, state}] of next) {
      view.render(text, state);
      if (cursor !== view.row) list.insertBefore(view.row, cursor);
      cursor = view.row.nextSibling;
      rows.set(key, view);
    }
    if (follow) viewport.scrollTop = viewport.scrollHeight;
    else if (anchor) {
      viewport.scrollTop += anchor.getBoundingClientRect().top - viewport.getBoundingClientRect().top - top;
    }
    checkScroll();
  }

  return {element, update};
}
