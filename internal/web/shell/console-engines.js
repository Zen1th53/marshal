// The names people say for an engine and a model, and the mark in front of
// them. The working views draw every engine through engineMark.
const names = {claude: "Claude", codex: "Codex", agy: "Antigravity", opencode: "OpenCode"};
const letters = {claude: "C", codex: "X", agy: "A", opencode: "O"};

export const engineName = id => names[id] || id || "";

// The name each engine gives its model. It is the one name of the model in
// every view, from the moment the list is there.
const given = new Map();
export function learnModels(...lists) {
  for (const model of lists.flat()) if (model?.id && model.name) given.set(model.id, model.name);
}

// "claude-opus-5-6" and "opus-5.6" are "Opus 5.6"; "gpt-6.2-sol" is "GPT 6.2 Sol".
export function modelName(id) {
  if (!id) return "";
  if (given.has(id)) return given.get(id);
  return id.replace(/^(?:claude-|opencode\/)/, "").replace(/-(\d+)-(\d+)(?=-|$)/, "-$1.$2").replace(/^gpt\b/, "GPT")
    .split("-").map(w => w.charAt(0).toUpperCase() + w.slice(1)).join(" ");
}

export const levelName = id => ({xhigh: "extra high"})[id] || id || "";

// engineMark draws the mark into el: the letter of the engine, as in the model
// window.
export function engineMark(el, {provider} = {}) {
  el.className = "cv-engine";
  el.setAttribute("aria-hidden", "true");
  el.textContent = letters[provider] || "?";
}
