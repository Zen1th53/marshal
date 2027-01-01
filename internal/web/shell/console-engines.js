// The names people say for an engine and a model, and the mark in front of
// them. The working views draw every engine through engineMark.
const names = {claude: "Claude", codex: "Codex", agy: "Antigravity", antigravity: "Antigravity", opencode: "OpenCode"};
const letters = {claude: "C", codex: "X", agy: "A", antigravity: "A", opencode: "O"};

// A finished run keeps the name its engine had, not the id.
const idOf = engine => { const id = String(engine || "").toLowerCase().replace(/ (?:code|cli)$/, ""); return Object.keys(names).find(k => k === id || names[k].toLowerCase() === id) || ""; };

export const engineName = id => names[idOf(id)] || (id ? String(id)[0].toUpperCase() + String(id).slice(1) : "");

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
  if (/[A-Z ]/.test(id)) return id; // it is a name already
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

// lacking is why an engine cannot be used on this computer, in one line, and the
// one press that helps; null for an engine that can be. worker is its entry in the
// frame, can is what the frame lets one do with it. What nobody could find out is
// no reason.
export function lacking(worker, can = {}) {
  if (!worker) return null;
  const name = engineName(worker.provider), why = String(worker.reason || "").trim(), web = worker.button;
  const absent = worker.installed === false, out = worker.facts?.signIn === "not signed in", way = (worker.ways || [])[0];
  if (!worker.signing && !absent && !out && !why) return null;
  const line = worker.signing ? "Finish the sign-in to " + name + " in the browser page that has opened." :
    why ? why[0].toUpperCase() + why.slice(1) + (/[.!?]$/.test(why) ? "" : ".") :
      absent ? name + " is not installed on this computer." : "You are not signed in to " + name + ".";
  const act = worker.signing ? {name: "Stop the sign-in", action: "stop"} :
    absent && worker.canInstall ? {name: worker.checking ? "Installing…" : web?.title || "Install " + name, action: "install", off: !!worker.checking} :
    !absent && way && can.signin ? {name: way.name, action: "signin", fields: {way: way.id}} :
      web?.title && /^https?:\/\//.test(web.address || "") ? {name: web.title, address: web.address} :
        can.check ? {name: worker.checking ? "Looking…" : "Check it again", action: "check", off: !!worker.checking} : null;
  return {name, line, act, state: absent ? "not installed" : out ? "not signed in" : "cannot be used now"};
}

// Checks name the program, replies name its provider, and failed jobs
// keep only the vendor link. Team decides whether an install is available.
export function installation(workers, name, address) {
  const worker = workers?.find(w => w.canInstall && (address ? w.button?.address === address : engineName(w.provider) === engineName(name)));
  const lack = worker && lacking(worker);
  if (lack?.act?.action === "install") return {engine: worker.provider, line: lack.line, ...lack.act};
}
