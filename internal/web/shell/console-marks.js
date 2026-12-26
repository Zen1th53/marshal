// The one table of marks: the same shape and word for the same state in every
// view. It is loaded as a plain script and by import "./console-marks.js" from modules, so it exports
// nothing and may run twice. Read consoleMarks when drawing, not when loading.
//   consoleMarks.failed          {glyph: "▲", word: "failed"}
//   consoleMarks.of("streaming") the mark for a state in Marshal's own words
// A state it does not know is unknown, never done.
globalThis.consoleMarks = (() => {
  "use strict";
  const mark = (glyph, word) => Object.freeze({glyph, word});
  const table = {
    queued: mark("○", "queued"),
    running: mark("●", "running"),
    done: mark("✓", "done"),
    failed: mark("▲", "failed"),
    declined: mark("–", "declined"),
    needsYou: mark("!", "needs you"),
    stopped: mark("■", "stopped"),
    interrupted: mark("■", "interrupted"),
    unknown: mark("?", "unknown")
  };
  const states = new Map([
    ["queued", "queued"], ["todo", "queued"], ["pending", "queued"], ["waiting", "queued"],
    ["running", "running"], ["streaming", "running"], ["current", "running"], ["working", "running"],
    ["done", "done"], ["complete", "done"], ["completed", "done"],
    ["failed", "failed"], ["declined", "declined"], ["refused", "failed"], ["timed out", "failed"],
    ["needs you", "needsYou"], ["needs-you", "needsYou"],
    ["stopped", "stopped"], ["stopped by owner", "stopped"], ["cancelled", "stopped"], ["canceled", "stopped"],
    ["interrupted", "interrupted"]
  ]);
  const of = state => table[states.get(String(state ?? "").trim().toLowerCase()) || "unknown"];
  return Object.freeze({...table, of});
})();
