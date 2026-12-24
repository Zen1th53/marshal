// The names people say for an engine and a model, and the mark in front of
// them. The working views draw every engine through engineMark.
const names = {claude: "Claude", codex: "Codex", agy: "Antigravity", opencode: "OpenCode"};
const letters = {claude: "C", codex: "X", agy: "A", opencode: "O"};

// A finished run keeps the name its engine had, not the id.
const idOf = engine => { const id = String(engine || "").toLowerCase(); return Object.keys(names).find(k => k === id || names[k].toLowerCase() === id) || ""; };

export const engineName = id => names[idOf(id)] || id || "";

// The name each engine gives its model. It is the one name of the model in
// every view, from the moment the list is there.
const given = new Map();
export function learnModels(...lists) {
  for (const model of lists.flat()) if (model?.id && model.name) given.set(model.id, model.name);
}

// "claude-opus-5-6" and "opus-5.6" are "Opus 5.6"; "gpt-6.2-sol" is "6.2 Sol", as
// Codex itself writes it.
export function modelName(id) {
  if (!id) return "";
  if (given.has(id)) return given.get(id);
  return id.replace(/^(?:claude-|gpt-|opencode\/)/, "").replace(/-(\d+)-(\d+)(?=-|$)/, "-$1.$2")
    .split("-").map(w => w.charAt(0).toUpperCase() + w.slice(1)).join(" ");
}

export const levelName = id => ({xhigh: "extra high"})[id] || id || "";

// engineMark draws the mark into el: the letter of the engine, as in the model
// window.
export function engineMark(el, {provider} = {}) {
  el.className = "cv-engine";
  el.setAttribute("aria-hidden", "true");
  el.textContent = letters[idOf(provider)] || "?";
}
