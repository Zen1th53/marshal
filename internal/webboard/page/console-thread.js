// Create one view per session. Mount element in a height-constrained slot
// before calling update(snapshot). On session change call dispose() and
// discard the view; it releases the resize listener or observer.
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

  // pieces splits a reply at its inline code. Fenced blocks, longer runs of
  // backticks and an unmatched one stay as written.
  function pieces(text) {
    const out = [];
    let from = 0;
    const plain = to => { if (to > from) out.push({text: text.slice(from, to)}); };
    for (const m of text.matchAll(/```[^]*?(?:```|$)|(?<!`)`(?!`)([^`\n]+)`(?!`)/g)) {
      if (m[1] === undefined) continue;
      plain(m.index);
      out.push({code: true, text: m[1]});
      from = m.index + m[0].length;
    }
    plain(text.length);
    return out;
  }

  // reply writes a reply into el, keeping the nodes of the unchanged start.
  function reply(el, parts, text) {
    const next = pieces(text);
    next.forEach((piece, i) => {
      let part = parts[i];
      if (!part || part.code !== !!piece.code) {
        for (const old of parts.splice(i)) old.node.remove();
        const content = document.createTextNode("");
        part = {code: !!piece.code, content, node: content};
        if (part.code) {
          part.node = node("code", "ct-code");
          part.node.append(content);
        }
        el.append(part.node);
        parts.push(part);
      }
      write(part.content, piece.text);
    });
    for (const old of parts.splice(next.length)) old.node.remove();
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
    const body = node("p", "ct-body");
    const parts = [];
    let shown = "", content;
    if (kind === "prompt") {
      content = document.createTextNode("");
      body.append(content);
    }
    who.append(status);
    row.append(who, body);
    return { row, text() { return shown; }, render(text, state) {
      shown = text;
      if (content) write(content, text);
      else reply(body, parts, text);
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
    const nameText = document.createTextNode("");
    name.append(nameText);
    const status = node("span", "ct-result");
    const statusText = document.createTextNode("");
    status.append(statusText);
    const detail = node("div", "ct-detail");
    detail.hidden = true;
    const detailName = document.createTextNode("");
    const detailState = document.createTextNode("");
    detail.append(
      document.createTextNode("Tool\n"),
      detailName,
      document.createTextNode("\nOutcome\n"),
      detailState
    );
    button.setAttribute("aria-expanded", "false");
    button.addEventListener("click", () => {
      detail.hidden = !detail.hidden;
      button.setAttribute("aria-expanded", String(!detail.hidden));
      onResize();
    });
    button.append(name, status);
    row.append(button, detail);
    return { row, text() { return nameText.data; }, render(text, state) {
      write(nameText, text);
      write(statusText, state);
      write(detailName, text);
      write(detailState, state);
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
  list.setAttribute("role", "log");
  list.setAttribute("aria-label", "Conversation");
  // Keep log role and busy state on the list while routing announcements
  // through one persistent live region to avoid duplicate or missed reads.
  list.setAttribute("aria-live", "off");
  list.setAttribute("aria-busy", "false");
  viewport.append(list);
  const jump = node("button", "ct-jump", "Jump to latest");
  jump.type = "button";
  jump.hidden = true;
  const live = node("div", "ct-live");
  live.setAttribute("role", "status");
  live.setAttribute("aria-live", "polite");
  live.setAttribute("aria-atomic", "true");
  element.append(notice, viewport, jump, live);

  let following = true;
  let lastTop = 0;

  function atEnd() {
    return viewport.scrollHeight - viewport.clientHeight - viewport.scrollTop <= 1;
  }

  function syncJump() {
    const latest = atEnd();
    if (latest && document.activeElement === jump) viewport.focus({preventScroll: true});
    jump.hidden = latest;
  }

  function pin() {
    viewport.scrollTop = viewport.scrollHeight;
    lastTop = viewport.scrollTop;
    syncJump();
  }

  // A manual scroll can move the viewport before its scroll event is
  // delivered. Reconcile intent from the position itself, so an update in
  // between never pins the view back to the end.
  function track() {
    const top = viewport.scrollTop;
    if (atEnd()) {
      if (top > lastTop) following = true;
    } else if (top < lastTop) {
      following = false;
    }
    lastTop = top;
  }

  function onScroll() {
    track();
    syncJump();
  }

  function onResize() {
    if (!viewport.clientHeight) return;
    if (following) {
      pin();
    } else {
      lastTop = viewport.scrollTop;
      syncJump();
    }
  }

  viewport.addEventListener("scroll", onScroll);
  jump.addEventListener("click", () => {
    following = true;
    pin();
  });
  let observer = null;
  let resizeTarget = null;
  if (typeof ResizeObserver === "function") {
    observer = new ResizeObserver(onResize);
    observer.observe(viewport);
    observer.observe(list);
  } else if (typeof window !== "undefined" && typeof window.addEventListener === "function") {
    resizeTarget = window;
    resizeTarget.addEventListener("resize", onResize);
  }

  function dispose() {
    if (observer) observer.disconnect();
    if (resizeTarget) resizeTarget.removeEventListener("resize", onResize);
    observer = resizeTarget = null;
  }

  const rows = new Map();
  const spoken = new Map();
  // Rows whose state the live region currently describes.
  let voiced = new Map();
  let wasBusy = false;

  function remember(key, state) {
    spoken.delete(key);
    spoken.set(key, state);
    if (spoken.size > 512) spoken.delete(spoken.keys().next().value);
  }

  function announcement(kind, text, state, resync) {
    if (kind === "text") {
      if (state === "Streaming") return "";
      if (state === "Unavailable" && resync) return "";
      if (state === "Complete") return text ? "Marshal: " + text : "Marshal: Complete";
      return text ? "Marshal, " + state + ": " + text : "Marshal: " + state;
    }
    if (kind === "tool_use") {
      if (state === "Outcome unavailable" && resync) return "";
      return "Tool " + text + ": " + state;
    }
    if (state === "Failed" || state === "Refused" || state === "Interrupted" || (state === "Unavailable" && !resync)) {
      return "Prompt: " + state;
    }
    return "";
  }

  function update(snapshot) {
    const next = new Map();
    function add(turn, id, kind, text, state) {
      // A reply whose whole text was withheld has nothing to show. Its
      // block completing says nothing about the turn.
      if (kind === "text" && state === "complete" && !text) return;
      const key = JSON.stringify([turn, id, kind]);
      const view = rows.get(key) || (kind === "tool_use" ? tool() : message(kind));
      next.set(key, {view, kind, text, state: outcome(state, kind, snapshot.resync)});
    }
    if (snapshot.available) {
      for (const turn of snapshot.turns || []) {
        add(turn.id, null, "prompt", turn.prompt, turn.state);
        for (const block of turn.blocks || []) {
          if (block.kind === "text" || block.kind === "tool_use") {
            add(turn.id, block.id, block.kind, block.text, block.state);
          }
        }
      }
    }

    track();
    if (!snapshot.available) following = true;
    // Anchor to a surviving row before changing heights or evicting history.
    const follow = following;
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
    const announcements = [];
    const announced = new Map();
    let busy = false;
    for (const [key, {view, kind, text, state}] of next) {
      if (state === "Streaming" || state === "Running" || state === "Queued") busy = true;
      const existed = rows.has(key);
      const prevText = existed ? view.text() : "";
      const prevSpoken = spoken.get(key);
      view.render(text, state);
      if (cursor !== view.row) list.insertBefore(view.row, cursor);
      cursor = view.row.nextSibling;
      rows.set(key, view);
      const msg = announcement(kind, text, state, snapshot.resync);
      if (msg) {
        if (prevSpoken !== state || (existed && kind !== "prompt" && prevText !== text)) {
          announcements.push(msg);
          announced.set(key, state);
          remember(key, state);
        }
      } else if (state === "Streaming" || state === "Queued" || (kind === "prompt" && state === "Running")) {
        spoken.delete(key);
      }
    }
    if (busy !== wasBusy) {
      wasBusy = busy;
      list.setAttribute("aria-busy", String(busy));
    }
    if (announcements.length) {
      const text = announcements.join(". ");
      live.textContent = live.textContent === text ? text + "\u00A0" : text;
      voiced = announced;
    } else {
      // Clear a statement whose row was removed or silently invalidated,
      // such as by a gap or disconnect. Replays leave it untouched.
      for (const [key, state] of voiced) {
        if (next.get(key)?.state !== state) {
          if (live.textContent) live.textContent = "";
          voiced = new Map();
          break;
        }
      }
    }
    if (follow) {
      pin();
    } else {
      if (anchor) {
        viewport.scrollTop += anchor.getBoundingClientRect().top - viewport.getBoundingClientRect().top - top;
      }
      lastTop = viewport.scrollTop;
      syncJump();
    }
  }

  return {element, update, dispose};
}
