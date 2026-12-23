// The names people say for an engine and a model, and the mark in front of
// them. The working views draw every engine through engineMark.
const names = {claude: "Claude", codex: "Codex", agy: "Antigravity", opencode: "OpenCode"};
const letters = {claude: "C", codex: "X", agy: "A", opencode: "O"};

export const engineName = id => names[id] || id || "";

// "claude-opus-5-6" and "opus-5.6" are "Opus 5.6"; "gpt-6.2-sol" is "GPT 6.2 Sol".
export function modelName(id) {
  if (!id) return "";
  return id.replace(/^(?:claude-|opencode\/)/, "").replace(/-(\d+)-(\d+)(?=-|$)/, "-$1.$2").replace(/^gpt\b/, "GPT")
    .split("-").map(w => w.charAt(0).toUpperCase() + w.slice(1)).join(" ");
}

export const levelName = id => ({xhigh: "extra high"})[id] || id || "";

// engineMark draws the mark into el: the living one where the page has it, the
// letter of the engine where it has not.
export function engineMark(el, {provider, model, level, activity = "idle"} = {}) {
  el.className = "cv-engine";
  el.setAttribute("aria-hidden", "true");
  if (!el.firstChild) el.textContent = letters[provider] || "?";
  const look = {provider, model: model || "", level: level || "", activity};
  wanted.set(el, look);
  living(el, look, 12);
}
// The living marks may arrive after the view. The letter stands until then.
const wanted = new WeakMap();
function living(el, look, tries) {
  if (wanted.get(el) !== look) return;
  if (globalThis.MarshalParticles || !tries) return globalThis.consoleLiving?.worker(el, look); // TEMP W4A: model() is gone
  setTimeout(living, 400, el, look, tries - 1).unref?.();
}
