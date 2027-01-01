// Create one view per session. Mount element in a height-constrained slot
// before calling update(snapshot). On session change call dispose() and
// discard the view; it releases the resize listener or observer.
// The shell gives the server's bounded, masked turns, never provider records:
//   {turns: [{id, state, prompt, cut, advice,
//     blocks: [{id, kind: "text" | "tool_use" | "note" | "thought" | "added", state, text}]}]}
// {earlier: n} says that the first n turns are history that was asked for: a
// row of theirs that comes in is not news, so it is neither read out nor faded.
// Journal times survive reload. For turns without them call sent(text) as
// the message leaves, and the function it returns if it was not taken.
// {atOnce} on a turn says that its text is not written out, but shown as it comes.
// writeAll() shows at once what is still being written out.
// Call lost() when the connection drops to stop the live clocks.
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

  const blocks = consoleReading;

  // A fade says that something is new. It is short enough for Reduce motion,
  // and none starts on a page nobody sees.
  function moves(el) { return !document.hidden && typeof el.animate === "function"; }
  function appear(el) { return el.animate({opacity: [0, 1]}, {duration: 120, easing: "ease-out"}); }
  // A new row comes up into its place. The owner's own words come from the
  // message box, so they travel further.
  function arrive(el, far) {
    if (matchMedia("(prefers-reduced-motion: reduce)").matches) return appear(el);
    return el.animate({opacity: [0, 1], transform: [`translateY(${far ? 40 : 8}px)`, "none"]},
      {duration: far ? 370 : 280, easing: "cubic-bezier(.16,1,.3,1)"});
  }

  function size(tree) {
    return tree.reduce((n, piece) => n + (piece.children ? size(piece.children) : piece.text.length), 0);
  }

  // The first n letters of a tree. What they are part of is whole from the start, so no
  // sign that only shapes the words is ever seen. A row of a table comes in one piece,
  // and the mark of an item together with its first words.
  function start(tree, n) {
    const out = [];
    for (const piece of tree) {
      if (n <= 0) break;
      const long = size([piece]);
      if (long <= n || piece.tag === "tr") out.push(piece);
      else if (!piece.children) out.push({...piece, text: piece.text.slice(0, between(piece.text, n))});
      else {
        const children = piece.tag !== "li" || n > size(piece.children.slice(0, 1)) ? start(piece.children, n) : [];
        if (children.length) out.push({...piece, children});
      }
      n -= long;
    }
    return out;
  }
  // The first place from n on where a text can be cut without breaking a letter.
  function between(text, n) {
    while (n < text.length && (/[\p{M}\u200d\udc00-\udfff]/u.test(text[n]) || text[n - 1] === "\u200d")) n++;
    return n;
  }
  // How many letters at the end are signs whose other half has not come yet, as in
  // "[the pa". They wait for it as long as they may.
  const half = /(?:\[[^\]\n]*(?:\](?:\([^()\n]*)?)?|\*\*(?=\S|$)[^*\n]*\*?|\*|`+[^`\n]*|(?<=^|\n)(?:[ \t]*(?:[-+*]|\d{1,9}[.)]?|#{1,6}|~+)[ \t]*|\|[^\n]*(?:\n[|:\- \t]*)?))$/;
  function unfinished(text, tree) {
    let last = tree.at(-1);
    while (last?.children) last = last.children.at(-1);
    const signs = last && (last.tag === "pre" ? /\n[ \t]*[`~]+$/ : half).exec(text)?.[0];
    return signs && last.text.endsWith(signs) ? signs.length : 0;
  }

  // Engines can send a reply in blocks. A block of more letters than small is written out
  // while the next one is on its way, in the time between the last two, and no letter
  // waits longer than longest. Smaller pieces are there at once.
  const small = 80, shortest = 100, longest = 250;
  const writers = new Set(); // what ends the writing of each reply that is being written out
  function writeAll() { for (const end of [...writers]) end(); }

  function leads(el, to) {
    if (el.getAttribute("href") === to) return;
    el.setAttribute("href", to);
    el.target = "_blank";
    el.rel = "noopener noreferrer";
  }
  // The path stands in the title, so that it can be read before it is copied.
  function copies(el) {
    el.type = "button";
    el.addEventListener("click", async () => {
      let done = "Path copied";
      try { await navigator.clipboard.writeText(el.title); } catch { done = "Not copied"; }
      el.setAttribute("data-said", done);
      live.textContent = done;
      setTimeout(() => el.removeAttribute("data-said"), 1600);
    });
  }

  // paint writes a tree into el, keeping the nodes of the unchanged start.
  // Text from the character at news.from on is new. It waits in a span beside
  // the text it belongs to, noted in news.fresh, until settle joins the two.
  function paint(el, parts, next, news) {
    next.forEach((piece, i) => {
      let part = parts[i];
      if (!part || part.tag !== piece.tag || !part.parts !== !piece.children) {
        for (const old of parts.splice(i)) old.node.remove();
        part = {tag: piece.tag, parts: piece.children && []};
        if (!part.parts) part.node = part.content = document.createTextNode("");
        if (piece.tag) {
          part.node = node(piece.tag, piece.cls);
          if (piece.copy) copies(part.node);
          if (part.content) part.node.append(part.content);
        }
        el.append(part.node);
        parts.push(part);
      }
      if (piece.tag && part.node.className !== piece.cls) part.node.className = piece.cls;
      if (piece.to) leads(part.node, piece.to);
      if (piece.copy && part.node.title !== piece.copy) part.node.title = piece.copy;
      if (part.parts) return paint(part.node, part.parts, piece.children, news);
      const old = Math.max(0, Math.min(piece.text.length, news.from - news.at));
      news.at += piece.text.length;
      write(part.content, piece.text.slice(0, old));
      if (old === piece.text.length) return;
      const span = node("span", "", piece.text.slice(old));
      part.content.parentNode.insertBefore(span, part.content.nextSibling);
      news.fresh.push({content: part.content, span});
    });
    for (const old of parts.splice(next.length)) old.node.remove();
  }

  const turnsUI = typeof createConsoleThreadTurn === "function" ?
    createConsoleThreadTurn(node, label, onResize, (id, turn) => createConsoleThread.readOutput?.(id, turn),
      () => createConsoleThread.now?.() ?? Date.now()) : null;

  // Two models can answer one message.
  const two = globalThis.consolePair?.thread(node, label, () => {
    const press = createConsoleThread.two;
    return press && ((button, body) => {
      if (body.action === "stop") writeAll();
      return press(button, body);
    });
  });

  function outcome(state, kind) {
    if (state === "stopped") return "Stopped";
    if (state === "interrupted") return "Interrupted";
    if (state === "complete") return "Complete";
    if (kind !== "text" && state === "failed") return "Failed";
    // The user said No to it, so nothing went wrong.
    if (kind === "tool_use" && state === "declined") return "Declined";
    // The reply is on its way, also while its text comes or a card is open.
    if (kind === "prompt" && state === "streaming") return "Running";
    if (kind !== "text" && state === "running") return "Running";
    if (kind === "text" && state === "streaming") return "Streaming";
    return kind === "tool_use" ? "Outcome unavailable" : "Unavailable";
  }

  function message(kind) {
    const row = node("li", "ct-message ct-" + kind);
    const who = node("span", "ct-who", kind === "prompt" ? "you" : "marshal");
    const named = who.firstChild;
    const status = node("span", "ct-state");
    const body = node(kind === "prompt" ? "p" : "div", "ct-body");
    const parts = [];
    let shown = "", content, length = 0, fresh = [], fading = null;
    // While it is written out: the letters that can be seen, and by when how many must be.
    let tree = [], seen = 0, due = [], frame = 0, drawn = 0, came = -Infinity;
    function end() {
      seen = length;
      show();
      stop();
    }
    function show() { paint(body, parts, start(tree, Math.floor(seen)), {from: length, at: 0, fresh}); }
    function stop() {
      due = [];
      cancelAnimationFrame(frame);
      writers.delete(end);
    }
    function onward() {
      // As with a new frame: nothing moves between the press on a button and its release.
      if (!createConsoleThread.held?.()) {
        advance(performance.now());
        steady([...rows.values()], show);
      }
      if (due.length) frame = requestAnimationFrame(onward);
      else stop();
    }
    function advance(now) {
      let to = seen;
      for (const d of due) {
        if (now >= d.by) to = Math.max(to, d.to);
        else if (!d.signs) to = Math.max(to, seen + (d.to - seen) * (now - drawn) / (d.by - drawn));
      }
      due = due.filter(d => d.to > to);
      seen = to;
      drawn = now;
    }
    // Takes the text that has come. False: it is not written out, but there at once.
    function writes(text) {
      const more = text.length - shown.length;
      if (!text.startsWith(shown) || !moves(body) || matchMedia("(prefers-reduced-motion: reduce)").matches) return false;
      if (!due.length && more <= small) return false;
      if (!more) return true;
      const now = performance.now(), pace = Math.min(longest, Math.max(shortest, 1.2 * (now - came)));
      if (!due.length) {
        seen = length;
        drawn = now - 16; // the first letters are there with the row
        cancelAnimationFrame(frame);
        frame = requestAnimationFrame(onward);
        writers.add(end);
      }
      tree = blocks(text);
      length = size(tree);
      // Signs that became a link or bold words take less room than before.
      seen = Math.min(seen, length);
      const whole = length - unfinished(text, tree);
      const add = (to, by) => due.push({to, by, signs: to > whole});
      for (const d of due.splice(0)) add(Math.min(d.to, length), d.by);
      add(whole, now + pace);
      if (length > whole) add(length, now + longest);
      advance(now);
      show();
      return true;
    }
    // Text that has faded in joins the node before it, so a selection and the
    // next chunk find one run of text.
    function settle() {
      for (const {content, span} of fresh) {
        write(content, content.data + span.textContent);
        span.remove();
      }
      fresh = [];
      if (fading) fading.onfinish = null;
      fading = null;
    }
    if (kind === "prompt") {
      content = document.createTextNode("");
      body.append(content);
    }
    who.append(status);
    row.append(who, body);
    const extras = turnsUI?.message(who, kind, () => shown);
    return { row, stop, text() { return shown; }, render(text, state, grows, data, smooth) {
      settle();
      if (content) write(content, text);
      else if (!smooth || !writes(text)) {
        stop();
        // Only what was added at the end is new. Markdown can redraw what
        // stood before it, and that stays still.
        const tree = blocks(text), total = size(tree);
        const from = grows && moves(body) && text.startsWith(shown) ? Math.max(length, total - (text.length - shown.length)) : total;
        paint(body, parts, tree, {from, at: 0, fresh});
        length = total;
        for (const {span} of fresh) fading = appear(span);
        if (fading) fading.onfinish = settle;
      }
      if (text !== shown) came = performance.now();
      shown = text;
      if (kind === "text") write(named, data?.voice ? "" : "marshal");
      extras?.(data, body);
      const item = turnsUI?.outcome(state);
      label(status, item?.glyph ? item.glyph + " " + item.word : state);
      // The working line says it for the eye.
      status.classList.toggle("ct-complete", state === "Complete" || kind === "prompt" && state === "Running");
      row.classList.toggle("ct-streaming", state === "Streaming");
    }};
  }

  function tool() {
    const row = node("li", "ct-tool");
    const button = node("button", "ct-toggle");
    button.type = "button";
    // A turning ring, then a check or a cross. The words beside it say the same.
    const icon = node("span", "ct-icon");
    icon.setAttribute("aria-hidden", "true");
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
      extras?.toggle();
      onResize();
    });
    button.append(icon, name, status);
    row.append(button, detail);
    const extras = turnsUI?.tool(icon, detail, status);
    let seen = false;
    return { row, text() { return nameText.data; }, render(text, state, grows, data) {
      write(nameText, text);
      if (!extras) write(statusText, state);
      const name = data?.text;
      // The whole line of a command can be read here; any other name is the plain one.
      write(detailName, /^Run /.test(name) ? name : text);
      write(detailState, extras ? turnsUI.outcome(state).word : state);
      const timer = extras?.render(data, state);
      if (timer) toolClocks.push(timer);
      // Only a tool that was seen at work ends with a movement.
      if (state === "Running") seen = true;
      button.classList.toggle("ct-done", seen && state !== "Running");
      button.classList.toggle("ct-ok", state === "Complete");
      button.classList.toggle("ct-failed", state === "Failed");
      button.classList.toggle("ct-active", state === "Running");
    }};
  }

  function clock() {
    const row = node("li", "ct-time");
    const content = document.createTextNode("");
    const run = node("span", "ct-run"), time = node("span", "ct-clock"), said = node("span", "ct-said");
    // The same words for the eye: a turning ring, the clock, and a light that passes over the word.
    const sweep = node("span", "ct-sweep"), light = node("span", "ct-light"), word = node("b", ""), below = document.createTextNode("Working");
    word.textContent = "Working";
    sweep.append(below);
    light.append(word);
    sweep.append(light);
    run.append(node("i", "ct-spin"), time, node("i", "ct-rule"), sweep);
    run.setAttribute("aria-hidden", "true");
    said.append(content);
    row.append(run, said);
    const clockText = document.createTextNode("");
    time.append(clockText);
    // now is what a running reply does, and for how long.
    return { row, text() { return content.data; }, render(text, state, grows, now) {
      write(content, text);
      write(clockText, now?.time || "");
      if (now?.does && below.data !== now.does) { write(below, now.does); word.textContent = now.does; }
    }};
  }

  function installing() {
    const row = node("li", "ct-time ct-help"), said = node("span", "ct-said"), press = node("button", "ct-open");
    press.type = "button";
    said.setAttribute("role", "status");
    row.append(said, press);
    return {row, text: () => row.textContent, render(text, state, grows, data) {
      label(said, text);
      label(press, data.name);
      press.disabled = data.off;
      press.onclick = () => createConsoleThread.team?.(press, "install", {engine: data.engine});
    }};
  }

  // A Web address that helps against a failure.
  function help() {
    const row = node("li", "ct-time ct-help");
    const open = node("a", "ct-open");
    open.target = "_blank";
    open.rel = "noopener noreferrer";
    row.append(open);
    return {row, text: () => open.textContent, render(text, state, grows, address) {
      label(open, text);
      if (open.getAttribute("href") !== address) open.setAttribute("href", address);
    }};
  }

  // A sign-in that helps against the failure: started here, finished in the page of
  // the engine that opens in the browser.
  function signing() {
    const row = node("li", "ct-time ct-help ct-signin"), said = node("span", "ct-said"), press = node("button", "ct-open");
    let of;
    press.type = "button";
    said.setAttribute("role", "status");
    press.addEventListener("click", event => {
      if (!(event?.detail > 1)) createConsoleThread.team?.(press, of.state === "running" ? "stop" : "signinto", {engine: of.engine, account: of.account});
    });
    row.append(said, press);
    return {row, text: () => row.textContent, render(text, state, grows, data) {
      of = data;
      const name = globalThis.consoleNames?.engineName(of.engine) || of.engine;
      label(said, {running: "Finish the sign-in in the browser page that has opened.", done: "You are signed in to " + name + (of.beside ? ". It answers again from your next message on." : ". Send your message again."), failed: of.why}[of.state] || "");
      said.hidden = !said.textContent;
      label(press, of.state === "running" ? "Stop the sign-in" : of.state === "failed" ? "Try the sign-in again" : "Sign in to " + name);
      press.hidden = of.state === "done" || !createConsoleThread.team;
    }};
  }

  // The engine's own list of what it wants to do. It is open while the reply runs and
  // folds at its end, unless the reader has pressed it.
  function plan() {
    const row = node("li", "ct-tool ct-plan"), top = node("button", "ct-toggle"), name = node("span", "ct-name"), done = node("span", "ct-result"), list = node("ul", "ct-plan-list");
    let pressed = null, runs = false, drawn = "";
    top.type = "button";
    const fold = () => {
      list.hidden = !(pressed ?? runs);
      top.setAttribute("aria-expanded", String(!list.hidden));
    };
    top.addEventListener("click", () => { pressed = list.hidden; fold(); onResize(); });
    top.append(name, done);
    row.append(top, list);
    return {row, text: () => row.textContent, render(text, state, grows, data) {
      const {steps, live} = data, now = steps.find(s => s.state === "started");
      runs = live;
      label(name, now ? "To do · " + now.text : "To do");
      label(done, text);
      fold();
      const key = JSON.stringify(steps);
      if (key === drawn) return;
      drawn = key;
      list.replaceChildren(...steps.map(s => {
        const li = node("li", "ct-plan-" + s.state), mark = node("span", "ct-plan-mark", {done: "✓", started: "●"}[s.state] || "○");
        mark.setAttribute("aria-hidden", "true");
        li.append(mark, node("span", "", s.text), node("span", "ct-hidden", {done: ", done", started: ", under way"}[s.state] || ", not done"));
        return li;
      }));
    }};
  }

  // What the engine tells of its thoughts: one line, and a press shows them.
  function thought() {
    const row = node("li", "ct-tool ct-thought"), top = node("button", "ct-toggle"), name = node("span", "ct-name"), words = node("div", "ct-detail");
    const content = document.createTextNode("");
    top.type = "button";
    words.hidden = true;
    words.append(content);
    top.setAttribute("aria-expanded", "false");
    top.addEventListener("click", () => {
      words.hidden = !words.hidden;
      top.setAttribute("aria-expanded", String(!words.hidden));
      onResize();
    });
    top.append(name);
    row.append(top, words);
    // While it thinks, the line that it is at stands there without a press.
    const latest = text => text.split("\n").map(line => line.replace(/\*\*|^[#>\s-]+/g, "").trim()).filter(Boolean).at(-1);
    return {row, text: () => content.data, render(text, state) {
      const at = state === "Running" && latest(text);
      label(name, state !== "Running" ? "Its thoughts" : at ? "Thinking · " + at : "Thinking");
      write(content, text);
    }};
  }

  // The way from what went wrong to a report of it.
  function telling() {
    const row = node("li", "ct-time ct-help");
    const open = node("button", "ct-open");
    let why = "";
    open.type = "button";
    open.addEventListener("click", event => { if (!(event?.detail > 1)) createConsoleThread.report?.(why); });
    row.append(open);
    return {row, text: () => open.textContent, render(text, state, grows, said) { label(open, text); why = said; }};
  }

  function duration(ms) {
    const seconds = Math.max(0, Math.floor(ms / 1000));
    const pad = n => String(n).padStart(2, "0");
    const hours = Math.floor(seconds / 3600);
    return (hours ? hours + ":" : "") + pad(Math.floor(seconds / 60) % 60) + ":" + pad(seconds % 60);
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
  // The rows glide inside this frame, so a glide never changes the scroll length.
  const frame = node("div", "ct-frame");
  frame.append(list);
  viewport.append(frame);
  const jump = node("button", "ct-jump", "Jump to latest");
  jump.type = "button";
  jump.hidden = true;
  const live = node("div", "ct-live");
  live.setAttribute("role", "status");
  live.setAttribute("aria-live", "polite");
  live.setAttribute("aria-atomic", "true");
  element.append(notice, viewport, jump, live);

  let find, pendingFind, disposed = false;
  if (turnsUI) {
    import("./console-thread-find.js").then(({mountThreadFind}) => {
      if (disposed) return;
      find = mountThreadFind({element, viewport, node, label, turn: turnsUI, jump(delta) {
        viewport.scrollTop += delta;
        following = atEnd() && viewport.scrollHeight > viewport.clientHeight && delta > 0;
        stand();
        syncJump();
      }});
      if (pendingFind) find.update(pendingFind.snapshot, pendingFind.next);
      pendingFind = null;
      onResize();
    }).catch(() => {
      if (!disposed) element.insertBefore(node("div", "ct-notice", "Conversation search unavailable. Reload to retry."), viewport);
    });
  }

  let following = true;
  let lastTop = 0, long = 0, high = 0; // where the view stood last, and the sizes then

  function stand() {
    [lastTop, long, high] = [viewport.scrollTop, viewport.scrollHeight, viewport.clientHeight];
  }

  function atEnd() {
    return viewport.scrollHeight - viewport.clientHeight - viewport.scrollTop <= 1;
  }

  function syncJump() {
    const latest = atEnd();
    if (latest && document.activeElement === jump) viewport.focus({preventScroll: true});
    jump.hidden = latest;
    find?.scroll();
  }

  function pin() {
    viewport.scrollTop = viewport.scrollHeight;
    stand();
    syncJump();
  }

  // A manual scroll can move the viewport before its scroll event is
  // delivered. Reconcile intent from the position itself, so an update in
  // between never pins the view back to the end. The browser moves the view up too, when
  // more room or fewer words leave less to scroll, and what comes next can take that room
  // again: the page does so when it leaves its beginning. So a view that moved while the
  // sizes changed is not one that the reader moved.
  function track() {
    const top = viewport.scrollTop;
    if (atEnd()) {
      if (top > lastTop) following = true;
    } else if (top < lastTop && viewport.scrollHeight === long && viewport.clientHeight === high) {
      following = false;
    }
    stand();
  }

  // Runs draw and keeps what the reader sees in its place: the end, or the first row of
  // views that is in view.
  function steady(views, draw) {
    track();
    // Anchor to a surviving row before changing heights or evicting history.
    const follow = following;
    let anchor, top, fraction = 0;
    if (!follow) {
      const edge = viewport.getBoundingClientRect().top;
      // Prefer the voice under the pointer or keyboard focus when both are visible.
      const reading = pairs.size && list.querySelector(".ct-split .ct-column:focus-within, .ct-split .ct-column:hover");
      for (const view of views) {
        if (!list.contains(view.row)) continue;
        const rect = view.row.getBoundingClientRect();
        if (rect.bottom > edge) {
          if (anchor && (!reading.contains(view.row) || rect.top > edge + 8)) continue;
          anchor = view.row;
          top = rect.top - edge;
          // When two columns fold, the same passage may be fewer lines down.
          fraction = top < 0 && rect.height && anchor.closest(".ct-split") ? -top / rect.height : 0;
          if (!reading || !anchor.closest(".ct-split") || reading.contains(anchor)) break;
        }
      }
    }
    draw();
    if (follow) return pin();
    if (anchor) {
      const rect = anchor.getBoundingClientRect();
      if (fraction && !anchor.closest(".ct-split")) top = -fraction * rect.height;
      viewport.scrollTop += rect.top - viewport.getBoundingClientRect().top - top;
    }
    stand();
    syncJump();
  }

  function onScroll() {
    track();
    syncJump();
  }

  // A card or a taller message box takes room from the conversation, or gives it
  // back. The rows glide by that much instead of jumping.
  let room = 0, glide = null;
  function slide(by) {
    if (Math.abs(by) < 12 || !moves(list) || matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    glide?.cancel();
    glide = list.animate({transform: [`translateY(${by}px)`, "none"]}, {duration: 320, easing: "cubic-bezier(.16,1,.3,1)"});
  }

  function onResize() {
    if (!viewport.clientHeight) return;
    dockQuestion(asking);
    if (following) {
      pin();
      if (room && list.offsetHeight >= Math.max(room, viewport.clientHeight)) slide(room - viewport.clientHeight);
    } else {
      stand();
      syncJump();
    }
    room = viewport.clientHeight;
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
    dockQuestion();
    disposed = true;
    writeAll();
    pendingFind = null;
    toolClocks = [];
    if (observer) observer.disconnect();
    if (resizeTarget) resizeTarget.removeEventListener("resize", onResize);
    observer = resizeTarget = null;
    running = [];
    tick();
  }

  // The clock of each turn sent from this page: {at} its send time, {took}
  // once its end was seen, {lost} while an end could pass unseen.
  const clocks = new Map();
  let outgoing = [];  // sent, and not in the conversation yet
  let known = null;   // the turns shown last, or null when that is unknown
  let running = [];   // the clocks on screen that still move
  let ticker = null;
  let toolClocks = [];

  // The chat takes line breaks and other controls as spaces.
  function plain(text) {
    return text.replace(/[\p{Cc}\p{Cf}\s]+/gu, " ").trim();
  }

  function sent(text) {
    // Whoever writes wants to see what comes of it, however far up they have read.
    following = true;
    if (viewport.clientHeight) pin();
    const mark = {text: plain(text), at: Date.now()};
    // The same words again, with the first still not here: whichever turn
    // comes could be either, so neither gets a time.
    if (outgoing.some(m => m.text === mark.text)) {
      outgoing = outgoing.filter(m => m.text !== mark.text);
      return () => {};
    }
    outgoing.push(mark);
    return () => { outgoing = outgoing.filter(m => m !== mark); };
  }

  function lost() {
    writeAll();
    for (const c of [...outgoing, ...clocks.values()]) c.lost = true;
    whole = false;
    lead([]);
    toolClocks = [];
    if (!running.length) return tick();
    for (const {key, view} of running) {
      view.row.remove();
      rows.delete(key);
    }
    running = [];
    tick();
    onResize();
  }

  function tick() {
    for (const {view, at, suffix, does, turn} of running) {
      const waited = (createConsoleThread.now?.() ?? Date.now()) - Date.parse(turn.silentSince);
      if (waited >= 20000 && (!turn.waits || turn.waits === "Waiting")) {
        const name = turn.engine === "claude" ? "Claude Code" : globalThis.consoleNames?.engineName(turn.engine) || "The engine";
        const status = turn.waits ? "Waiting for the usage limit to reset." : turn.processAlive === false ? "The engine has stopped." :
          (turn.processAlive ? "The engine is still running. " : "") + "The engine or the network may be slow.";
        const line = name + (turn.heard ? " has said nothing for " : " has not answered for ") + duration(waited) + ". " + status;
        view.render(line, "Running", false, {does: line});
        continue;
      }
      const time = duration(Date.now() - at) + (suffix || "");
      view.render(does + " " + time, "Running", false, {does, time});
    }
    for (const update of toolClocks) update();
    const active = running.length || toolClocks.length;
    if (active && ticker === null) ticker = setInterval(tick, 1000);
    else if (!active && ticker !== null) {
      clearInterval(ticker);
      ticker = null;
    }
  }

  function replying(turn) {
    return turn.state === "running" || turn.state === "streaming";
  }

  // Bind each new turn to the message that started it. Messages before that
  // one never became a turn. A turn with other words is somebody else's, and
  // then the order is no longer known.
  function match(turns, earlier) {
    // Without an earlier view, only the last turn can be the new one.
    const fresh = known ? turns.slice(earlier).filter(t => !known.has(t.id)) :
      turns.slice(-1).filter(t => !clocks.has(t.id) && replying(t));
    for (const turn of fresh) {
      if (!outgoing.length) break;
      const words = plain(turn.prompt || "");
      const i = outgoing.findIndex(m => m.text === words);
      if (i >= 0) clocks.set(turn.id, outgoing[i]);
      outgoing = i >= 0 ? outgoing.slice(i + 1) : [];
    }
    known = new Set(turns.map(t => t.id));
    for (const id of clocks.keys()) if (!known.has(id)) clocks.delete(id);
  }

  // The time under a turn, or null. An end that passed unseen has no time.
  function timing(turn) {
    const c = clocks.get(turn.id);
    if (!c) return null;
    if (c.took === undefined) {
      if (replying(turn)) {
        c.lost = false;
        return {state: "Running", at: c.at, text: "Working " + duration(Date.now() - c.at)};
      }
      if (c.lost || !["complete", "failed", "interrupted"].includes(turn.state)) {
        clocks.delete(turn.id);
        return null;
      }
      c.took = Date.now() - c.at;
    }
    return {state: "", text: "Took " + (c.took < 1000 ? "less than a second" : duration(c.took))};
  }

  // Each voice has its own last text and last tool still at work.
  let leading = [];
  function lead(next) {
    for (const row of leading) row.classList.toggle("ct-lead", false);
    for (const row of next) row.classList.toggle("ct-lead", true);
    leading = next;
  }

  const rows = new Map();
  // Whether the rows on screen are a whole conversation. Only then is what
  // comes next new, and not history.
  let whole = false;
  const spoken = new Map();
  // Rows whose state the live region currently describes.
  let voiced = new Map();
  let wasBusy = false;

  function remember(key, state) {
    spoken.delete(key);
    spoken.set(key, state);
    if (spoken.size > 512) spoken.delete(spoken.keys().next().value);
  }

  // The words of a reply as they are read out: without the signs that only shape them.
  function aloud(text) {
    return String(text || "").replace(/^ {0,3}(?:#{1,6} |```.*$)/gm, "").replace(/\*\*(?=\S)([^*]+?)\*\*/g, "$1")
      .replace(/\[([^\[\]\n]+)\]\([^()\s]+\)/g, "$1").replace(/`+([^`\n]+)`+/g, "$1");
  }

  function announcement(kind, text, state, who = "Marshal") {
    if (kind === "text") {
      if (state === "Streaming") return "";
      text = aloud(text);
      if (state === "Complete") return who + ": " + (text || "Complete");
      return text ? who + ", " + state + ": " + text : who + ": " + state;
    }
    if (kind === "note") return text;
    if (kind === "tool_use") return "Tool " + text + ": " + state;
    if (state === "Failed" || state === "Interrupted" || state.startsWith("Cut off") || state === "Stopped by you" || state === "Unavailable") {
      return "Prompt: " + state;
    }
    return "";
  }

  // Keep the same lists, rows and writers when the last voice finishes.
  const pairs = new Map();
  const attention = document.getElementById("console-attention");
  const home = attention?.parentNode;
  // The question stands in the column of the lead when that is beside the other one, as in
  // the style of the two. In a narrow window it would be above the longer column, out of
  // sight, so there it stays below both, over the message box.
  let asking;
  const beside = () => !(frame.offsetWidth < 640);
  function dockQuestion(host) {
    asking = host;
    host = host && beside() ? host : home;
    if (!attention || !host || attention.parentNode === host) return;
    const focused = attention.contains(document.activeElement) && document.activeElement;
    host.append(attention); // in its home it is the last one too
    if (focused) focused.focus({preventScroll: true});
  }

  function update(snapshot, workers) {
    const next = new Map();
    toolClocks = [];
    let lane;
    const put = (key, item) => next.set(key, {...item, lane});
    function add(turn, id, kind, text, state, past, data) {
      // A reply whose whole text was withheld has nothing to show. Its
      // block completing says nothing about the turn.
      if (kind === "text" && state === "complete" && !text) return;
      const key = JSON.stringify([turn.id, id, kind]);
      const view = rows.get(key) || (kind === "note" ? turnsUI.note() :
        kind === "tool_use" ? tool() : message(kind));
      const smooth = !past && replying(turn) && !turn.atOnce;
      put(key, {view, kind, text, past, data, smooth, state: state === "interrupted" && turn.cut || outcome(state, kind)});
    }
    function reply(turn, past, role) {
      if (role && two) {
        const key = JSON.stringify([turn.id, null, "voice"]);
        put(key, {view: rows.get(key) || two.name(), kind: "voice", text: two.nameOf(turn), state: "", past, data: {role, runs: replying(turn), name: two.modelOf(turn)}});
      }
      for (const block of turn.blocks || []) {
        if (block.inLine) continue; // it stands beside the clock
        if (turnsUI && ["note", "tool_use"].includes(block.kind)) {
          const data = past && block.hasOutput ? {...block, earlierTurn: turn.id} : block;
          add(turn, block.id, block.kind, turnsUI.summary(block), block.state, past, data);
          if (block.quiet) add(turn, block.id + "/quiet", "note", block.quiet, "complete", past, {kind: "note"});
        } else if (block.kind === "thought") {
          const key = JSON.stringify([turn.id, block.id, "thought"]);
          put(key, {view: rows.get(key) || thought(), kind: "thought", text: block.text, state: block.state === "running" && replying(turn) ? "Running" : "", past});
        } else if (block.kind === "added") {
          // The user's own words, as those that began the turn.
          add(turn, block.id, "prompt", block.text, "complete", past, {startedAt: block.at, added: true});
        } else if (block.kind === "text" || block.kind === "tool_use") {
          add(turn, block.id, block.kind, block.text, block.state, past, role ? {...block, voice: two?.nameOf(turn)} : block);
        }
      }
      if (turn.steps?.length) {
        const key = JSON.stringify([turn.id, null, "plan"]), done = turn.steps.filter(s => s.state === "done").length;
        put(key, {view: rows.get(key) || plan(), kind: "plan", text: done + " of " + turn.steps.length + " done", state: "", past, data: {steps: turn.steps, live: replying(turn)}});
      }
      // Why a reply ended early, and what helps, in the server's own words.
      const advice = turn.advice ?? (turn.state === "failed" && "The engine stopped before it was done.");
      if (advice) {
        const key = JSON.stringify([turn.id, null, "cut"]);
        put(key, {view: rows.get(key) || clock(), kind: "time", text: advice, state: ""});
      }
      if (turn.signIn) {
        const key = JSON.stringify([turn.id, null, "signin"]);
        put(key, {view: rows.get(key) || signing(), kind: "time", text: turn.signIn.state || "", state: "", data: turn.signIn});
      }
      const install = turn.missing && globalThis.consoleNames?.installation?.(workers, turn.engine);
      if (install && createConsoleThread.team) {
        const key = JSON.stringify([turn.id, null, "install"]);
        put(key, {view: rows.get(key) || installing(), kind: "time", text: install.line, state: "", data: install});
      } else if (turn.button) {
        const key = JSON.stringify([turn.id, null, "help"]);
        put(key, {view: rows.get(key) || help(), kind: "time", text: turn.button.title, state: "", data: turn.button.address});
      }
      if (turn.state === "failed" && !turn.limited && createConsoleThread.report) {
        const key = JSON.stringify([turn.id, null, "report"]);
        put(key, {view: rows.get(key) || telling(), kind: "time", text: "Report this", state: "", data: turn.failure || advice});
      }
      const local = timing(turn);
      const time = turnsUI ? turnsUI.footer(turn, local) : local;
      if (time) {
        const key = JSON.stringify([turn.id, null, "time"]);
        const view = rows.get(key) || clock();
        put(key, {view, kind: "time", text: time.text || "", state: time.state});
        if (time.state) running.push({key, view, turn, at: time.at, suffix: role ? "" : time.suffix, does: turn.waits || turn.does || "Working"});
      }
      const presses = two?.below(turn) || [];
      if (presses.length) {
        const key = JSON.stringify([turn.id, null, "presses"]);
        put(key, {view: rows.get(key) || two.presses(), kind: "time", text: "", state: "", data: presses});
      }
    }
    function remarks(turn, past) {
      turn.after?.forEach((line, i) => add(turn, "after/" + i, "note", line, "complete", past, {kind: "note"}));
    }
    running = [];
    match(snapshot.turns, snapshot.earlier || 0);
    for (const [at, turn] of snapshot.turns.entries()) {
      const past = at < (snapshot.earlier || 0);
      // A turn with neither words nor a moment was not begun by the user here.
      if (turn.prompt || turn.about || turn.startedAt) add(turn, null, "prompt", turn.prompt, turn.state, past, turn);
      else if (turn.withheld && turnsUI) add(turn, "withheld", "note", turnsUI.noLongerTold, "complete", past, {kind: "note"});
      if (!turn.second || !two) {
        if (!turn.absent) reply(turn, past);
        if (turn.second) reply(turn.second, past);
        remarks(turn, past);
        continue;
      }
      const pair = pairs.get(turn.id) || two.columns();
      pairs.set(turn.id, pair);
      pair.split = !turn.absent && (replying(turn) || replying(turn.second));
      if (!turn.absent) {
        lane = pair.lead;
        reply(turn, past, "lead");
      }
      lane = pair.second;
      reply(turn.second, past, "second");
      lane = null;
      remarks(turn, past);
    }

    steady([...next.values()].map(({view}) => view), () => draw(snapshot, next));
  }

  function draw(snapshot, next) {
    label(notice, snapshot.note || "");

    for (const [key, {row, stop}] of rows) {
      if (next.has(key)) continue;
      if (row.contains(document.activeElement)) viewport.focus({preventScroll: true});
      row.remove();
      rows.delete(key);
      stop?.();
    }
    const cursors = new Map(), used = new Set(), active = new Map();
    function place(host, row) {
      const cursor = cursors.has(host) ? cursors.get(host) : host.firstChild;
      if (cursor !== row) host.insertBefore(row, cursor);
      cursors.set(host, row.nextSibling);
    }
    let questionHost;
    const announcements = [];
    const announced = new Map();
    let busy = false;
    for (const [key, {view, kind, text, state, past, data, smooth, lane}] of next) {
      if (state === "Streaming" || state === "Running") busy = true;
      const existed = rows.has(key);
      const prevText = existed ? view.text() : "";
      const prevSpoken = spoken.get(key);
      if (kind !== "time" || !state) view.render(text, state, whole && existed, data, whole && smooth);
      if (kind === "time") {
        view.row.classList.toggle("ct-working", !!state);
      }
      if (whole && !existed && !past && moves(view.row)) arrive(view.row, kind === "prompt");
      const host = lane?.list || list;
      if (lane && !used.has(lane.pair)) {
        const pair = lane.pair;
        used.add(pair);
        pair.row.classList.toggle("ct-split", pair.split);
        pair.lead.box.hidden = lane !== pair.lead;
        if (pair.split) questionHost = pair.lead.box;
        place(list, pair.row);
      }
      if (kind === "voice" && lane) lane.button = view.button;
      if (kind === "time" && state && lane?.button && lane.button.parentNode !== view.row) view.row.append(lane.button);
      if (!active.has(host)) active.set(host, {});
      if (state === "Streaming") active.get(host).caret = view.row;
      if (state === "Running" && kind === "tool_use") active.get(host).ring = view.row;
      place(host, view.row);
      rows.set(key, view);
      const msg = announcement(kind, text, state, data?.voice);
      if (msg && past && !existed) remember(key, state);
      else if (msg) {
        if (prevSpoken !== state || (existed && kind !== "prompt" && prevText !== text)) {
          announcements.push(msg);
          announced.set(key, state);
          remember(key, state);
        }
      } else if (state === "Streaming" || (kind === "prompt" && state === "Running")) {
        spoken.delete(key);
      }
    }
    tick();
    dockQuestion(questionHost);
    for (const [id, pair] of pairs) {
      if (used.has(pair)) continue;
      pair.row.remove();
      pairs.delete(id);
    }
    lead([...active.values()].flatMap(one => Object.values(one)));
    whole = true;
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
      // such as by a disconnect. Replays leave it untouched.
      for (const [key, state] of voiced) {
        if (next.get(key)?.state !== state) {
          if (live.textContent) live.textContent = "";
          voiced = new Map();
          break;
        }
      }
    }
    if (find) find.update(snapshot, next);
    else if (turnsUI && !disposed) pendingFind = {snapshot, next};
  }

  return {element, update, sent, lost, writeAll, dispose};
}
