// The input is the Board's masked thread, including any earlier pages.
// Keep disclosure and copy feedback with the keyed row across frame updates.
function createConsoleThreadTurn(node, label, resize, readOutput, mark) {
  "use strict";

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

  function footer(turn, local, gap) {
    const start = Date.parse(turn.startedAt), end = Date.parse(turn.finishedAt);
    const parts = [];
    const live = !gap && !turn.finishedAt && ["running", "streaming"].includes(turn.state);
    const at = live ? (Number.isFinite(start) ? start : local?.at) : undefined;
    if (valid(end - start)) parts.push("Took " + elapsed(end - start));
    else if (!local?.state && local?.text) parts.push(local.text);
    if (clock(turn.finishedAt)) parts.push("finished " + clock(turn.finishedAt));
    const tokens = turn.outputTokens, ms = turn.modelMs;
    if (valid(tokens)) parts.push((tokens >= 1000 ? +(tokens / 1000).toFixed(1) + "k" : tokens) + " out");
    if (valid(turn.firstWordsMs)) parts.push("first words " + elapsed(turn.firstWordsMs));
    if (valid(tokens) && valid(ms) && ms && !/^codex$/i.test(turn.engine)) {
      parts.push(Math.round(tokens * 1000 / ms) + " tok/s");
    }
    const model = [turn.engine, turn.model].filter(Boolean).join(" / ");
    if (model) parts.push(model);
    const text = parts.join(" · ");
    if (Number.isFinite(at) && at <= Date.now()) return {at, state: "Running", suffix: text ? " · " + text : ""};
    return text ? {text, state: ""} : null;
  }

  function summary(b) {
    const detail = b.kind === "tool_group" ? b.text || b.detail || "" : b.detail || b.text || "";
    if (b.kind === "tool_group") {
      if (/^explored\b/i.test(detail)) return detail;
      return "Explored" + (detail ? ": " + detail : valid(b.count) ? " · " + b.count + " calls" : "");
    }
    if (b.kind !== "note") return detail;
    const title = {model: "Model changed", warning: "Warning", retry: "Retrying", compacted: "Context compacted"}[b.note];
    if (!title || !detail || detail.startsWith(title) || detail.startsWith("Codex ")) return detail || title || "";
    return title + " · " + detail;
  }

  function note() {
    const row = node("li", "ct-time ct-note");
    return {row, text: () => row.textContent, render(text) { label(row, text); }};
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
      if (turn.prompt) lines.push("You: " + turn.prompt);
      for (const b of turn.blocks || []) {
        if (b.kind === "text" && b.text) lines.push("Marshal: " + b.text);
        else if (["note", "tool_group", "tool_use"].includes(b.kind)) lines.push(summary(b));
      }
    }
    return {text: lines.join("\n\n"), count: turns.length};
  }

  function outcome(state) {
    const key = {Complete: "done", Failed: "failed", Running: "running", Streaming: "running",
      Interrupted: "interrupted", Queued: "queued", Stopped: "stopped"}[state];
    return mark(key || "unknown");
  }

  function message(who, kind, text) {
    if (kind === "prompt") {
      const time = node("span", "ct-start");
      who.append(time);
      return turn => label(time, clock(turn.startedAt));
    }
    const {button, result} = copyButton("Copy", () => ({text: text()}));
    button.setAttribute("aria-label", "Copy reply");
    who.append(button, result);
    return () => { button.hidden = !text(); };
  }

  function tool(button, icon, detail, status) {
    const output = node("div", "ct-output");
    detail.append(output);
    let current, requested = false, failed = false;
    async function load() {
      if (requested || detail.hidden || !current?.hasOutput) return;
      requested = true;
      label(output, "Loading output…");
      try {
        const text = await readOutput(current.id);
        if (typeof text !== "string") throw new Error();
        label(output, (current.outputCut ? "Earlier output omitted.\n" : "") + text);
      } catch {
        label(output, "Output unavailable. Reopen to try again.");
        failed = true;
      }
      resize();
    }
    button.addEventListener("click", () => {
      if (failed) requested = failed = false;
      load();
    });
    return (block, state) => {
      current = block;
      const item = outcome(state);
      label(icon, item.glyph);
      const start = Date.parse(block.at);
      const live = state === "Running" && !valid(block.tookMs) && Number.isFinite(start);
      function update() {
        const ms = live ? Date.now() - start : block.tookMs;
        label(status, [item.word, valid(ms) ? elapsed(ms) : ""].filter(Boolean).join(" · "));
      }
      update();
      load();
      return live ? update : null;
    };
  }

  return {footer, summary, note, message, tool, copyButton, transcript, outcome};
}
