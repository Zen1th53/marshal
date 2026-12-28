// The input is the server's masked thread, including any earlier pages.
// Keep disclosure and copy feedback with the keyed row across frame updates.
// Every time in a turn is the host's. hostNow() is the host's clock, which this
// device's own can differ from.
function createConsoleThreadTurn(node, label, resize, readOutput, hostNow) {
  "use strict";
  hostNow ||= () => Date.now();

  const valid = n => Number.isSafeInteger(n) && n >= 0;
  const pad = n => String(n).padStart(2, "0");

  function clock(at) {
    const d = new Date(at);
    return at && Number.isFinite(d.getTime()) ? pad(d.getHours()) + ":" + pad(d.getMinutes()) : "";
  }

  function elapsed(ms) {
    if (ms < 1000) return ms + " ms";
    if (ms < 10000) return +(ms / 1000).toFixed(1) + " s";
    const s = Math.floor(ms / 1000);
    return s < 60 ? s + " s" : Math.floor(s / 60) + "m " + pad(s % 60) + "s";
  }

  // The line under a reply: its clock while it runs, then what it took.
  function footer(turn, local) {
    const start = Date.parse(turn.startedAt), end = Date.parse(turn.finishedAt);
    // A reply that was cut short says so where the reader is: at its end.
    const parts = turn.cut ? [turn.cut] : [];
    const live = !turn.finishedAt && ["running", "streaming"].includes(turn.state);
    const at = live ? (Number.isFinite(start) ? start + Date.now() - hostNow() : local?.at) : undefined;
    // Of two that speak in turn each one has its own time; 0 is one that nobody told.
    const took = turn.tookMs ?? end - start;
    if (valid(took) && turn.tookMs !== 0) parts.push("Took " + elapsed(took));
    else if (turn.tookMs === undefined && !local?.state && local?.text) parts.push(local.text);
    if (clock(turn.finishedAt)) parts.push("finished " + clock(turn.finishedAt));
    for (const [tokens, way] of [[turn.inputTokens, " in"], [turn.outputTokens, " out"]]) {
      if (valid(tokens)) parts.push((tokens >= 1000 ? +(tokens / 1000).toFixed(1) + "k" : tokens) + way);
    }
    if (turn.rate > 0) parts.push(turn.rate + " tokens/s");
    const names = globalThis.consoleNames;
    const model = [names ? names.engineName(turn.engine) : turn.engine, names ? names.modelName(turn.model) : turn.model].filter(Boolean).join(" / ");
    if (model) parts.push(model);
    const text = parts.join(" · ");
    // The host's clock is known to the second.
    if (Number.isFinite(at) && at <= Date.now() + 1000) return {at, state: "Running", suffix: text ? " · " + text : ""};
    return text ? {text, state: ""} : null;
  }

  function summary(b) {
    const detail = b.text || "";
    if (b.kind === "tool_use") return globalThis.consoleAsk?.title(detail) || detail;
    if (b.command && globalThis.consoleAsk) return detail.replace(b.command, () => consoleAsk.bare(b.command));
    return b.note !== "retry" || /^(?:Retrying|Codex )/.test(detail) ? detail : detail ? "Retrying · " + detail : "Retrying";
  }

  function note() {
    const row = node("li", "ct-time ct-note");
    return {row, text: () => row.textContent, render(text, state, grows, data) {
      label(row, text);
      // The lines over and below what one of two models says to the other.
      row.classList.toggle("ct-exchange", data?.exchange === "heading");
      row.classList.toggle("ct-outcome", data?.exchange === "outcome");
    }};
  }

  function copyButton(title, content) {
    const button = node("button", "ct-copy", title);
    button.type = "button";
    const result = node("span", "ct-copied");
    result.setAttribute("role", "status");
    let timer;
    button.addEventListener("click", async () => {
      const {text, count} = content();
      if (!text) return;
      try {
        await navigator.clipboard.writeText(text);
        label(result, count ? "Copied " + count + " loaded turn" + (count === 1 ? "" : "s") : "Copied");
      } catch {
        label(result, "Could not copy");
      }
      clearTimeout(timer);
      timer = setTimeout(() => label(result, ""), 3500);
    });
    return {button, result};
  }

  function transcript(turns) {
    const lines = [];
    for (const turn of turns) {
      if (turn.prompt) lines.push("You: " + turn.prompt + (turn.about ? " (about " + turn.about + ")" : ""));
      for (const one of [turn, turn.second]) {
        if (!one) continue;
        const who = turn.second && globalThis.consolePair?.nameOf(one) || "Marshal";
        for (const b of one.blocks || []) {
          if (b.kind === "added") lines.push("You added: " + b.text);
          else if (b.kind === "text" && b.text) lines.push(who + ": " + b.text);
          else if (["note", "tool_use"].includes(b.kind)) lines.push(summary(b));
        }
        if (one.cut) lines.push(one.cut, ...(one.advice ? [one.advice] : []));
      }
    }
    return {text: lines.join("\n\n"), count: turns.length};
  }

  function outcome(state) {
    // Keep specific explanations such as a mode change or the owner's Stop intact.
    if (state.startsWith("Cut off") || state === "Stopped by you") return {word: state};
    return globalThis.consoleMarks?.of?.(state) || {word: state};
  }

  // Beside what the user said before a Forget. Only the user still sees it.
  const noLongerTold = "This part is no longer told to engines.";

  function message(who, kind, text) {
    if (kind === "prompt") {
      const time = node("span", "ct-start");
      who.append(time);
      // What was pointed at on the map stands with the message that took it along.
      const about = node("span", "ct-about"), withheld = node("span", "ct-withheld", noLongerTold);
      let of;
      const back = node("button", "ct-copy ct-again", "Begin anew from here");
      back.type = "button";
      back.title = "A new conversation with what was said before this message. This one stays.";
      back.addEventListener("click", event => { if (!(event?.detail > 1)) createConsoleThread.goBack?.(of.id); });
      who.append(back);
      return (turn, body) => {
        of = turn;
        back.hidden = !!turn.added || !!turn.old || !createConsoleThread.goBack;
        label(time, [turn.added && "added to the running reply", clock(turn.startedAt)].filter(Boolean).join(" "));
        label(about, turn.about ? "About " + turn.about : "");
        if (turn.about && about.parentNode !== body.parentNode) body.after(about);
        else if (!turn.about) about.remove();
        if (!turn.withheld) withheld.remove();
        else if (!withheld.parentNode) body.parentNode.append(withheld);
      };
    }
    const {button, result} = copyButton("Copy", () => ({text: text()}));
    button.setAttribute("aria-label", "Copy reply");
    who.append(button, result);
    return () => { button.hidden = !text(); };
  }

  function tool(icon, detail, status) {
    const output = node("div", "ct-output");
    detail.append(output);
    let current, requested = false, failed = false;
    async function load() {
      if (requested || detail.hidden || !current?.hasOutput) return;
      requested = true;
      label(output, "Loading output…");
      try {
        const {text, cut, change} = await readOutput(current.id, current.earlierTurn);
        if (typeof text !== "string") throw new Error();
        const changed = change && globalThis.consoleAsk?.changed(change);
        label(output, (cut || current.outputCut ? "Earlier output omitted.\n" : "") + (changed ? text : text || change));
        if (changed) output.append(...changed);
      } catch {
        label(output, "Output unavailable. Reopen to try again.");
        failed = true;
      }
      resize();
    }
    function toggle() {
      if (failed) requested = failed = false;
      load();
    }
    function render(block, state) {
      if (block.change && !current?.change) requested = false; // it came after the output
      current = block;
      const item = outcome(state);
      icon.className = item.glyph ? "ct-symbol" : "ct-icon";
      label(icon, item.glyph || "");
      const start = Date.parse(block.at);
      const live = state === "Running" && !valid(block.tookMs) && Number.isFinite(start);
      function update() {
        const ms = live ? hostNow() - start : block.tookMs;
        label(status, [item.word, valid(ms) && (live || ms) ? elapsed(ms) : ""].filter(Boolean).join(" · "));
      }
      update();
      load();
      return live ? update : null;
    }
    return {toggle, render};
  }

  return {noLongerTold, footer, summary, note, message, tool, copyButton, transcript, outcome};
}

// The page's reader supplies the session header. Keep opaque row keys intact.
async function readConsoleToolOutput(evGet, conversation, block, turn) {
  if (!conversation || !block) throw new Error("Missing output key");
  const query = new URLSearchParams({conversation, block});
  if (turn) query.set("turn", turn);
  const {ok, d} = await evGet("/api/conversation/output?" + query);
  if (!ok || d?.status === "refused" || typeof d?.text !== "string") throw new Error("Output unavailable");
  return d;
}
