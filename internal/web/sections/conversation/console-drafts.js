// Unsent messages that were set aside. They stay in this browser, for one
// project, and are never sent to Marshal. The browser keeps them by the page's
// address, and a Marshal that starts again can have another port. Every text is written with
// textContent.
//
// box.text() is the whole message, box.fill(text) puts one into the message
// box, box.say(text) tells the owner something and box.focus() returns there.
const most = 20;

export function createConsoleDrafts(project, box) {
  "use strict";
  const key = "marshal-board-drafts-" + project;
  let open = false, removing = "", writable = false, opened = "";

  function make(tag, cls, text) {
    const el = document.createElement(tag);
    el.className = cls || "";
    if (text) el.textContent = text;
    return el;
  }
  function button(label, click) {
    const el = make("button", "cp-pick", label);
    el.type = "button";
    el.addEventListener("click", click);
    return el;
  }

  // Another tab of this project can have changed them, so they are read anew
  // each time. Newest first.
  function read() {
    try {
      const all = JSON.parse(localStorage.getItem(key) ?? "[]");
      if (Array.isArray(all) && all.every(d => d && typeof d.id === "string" && d.id && typeof d.text === "string")
          && new Set(all.map(d => d.id)).size === all.length) return all;
    } catch {}
    box.say("This browser could not read the drafts. They were left unchanged.");
    return null;
  }
  function write(all) {
    try {
      if (all.length) localStorage.setItem(key, JSON.stringify(all));
      else localStorage.removeItem(key);
      return true;
    } catch {
      box.say("This browser could not keep the draft.");
      return false;
    }
  }
  // Puts the message of the box in front of the others. False leaves it there.
  function put(text, others) {
    if (!others) return false;
    if (others.length >= most) {
      box.say("There are " + most + " drafts already. Use or delete one first.");
      return false;
    }
    return write([{id: Date.now() + "-" + Math.random().toString(36).slice(2), text}, ...others]);
  }

  const list = make("div", "cc-queue cc-drafts");
  list.id = "cc-drafts";
  list.hidden = true;
  list.setAttribute("role", "group");
  list.setAttribute("aria-label", "Drafts");
  const keep = button("Set aside", () => {
    const text = box.text();
    if (!text.trim() || !put(text, read())) return;
    box.fill("");
    box.say("Set aside in this browser.");
    draw();
    box.focus();
  });
  const show = button("", () => {
    open = !open;
    removing = "";
    draw();
    (open && list.querySelector("button") || show).focus();
  });
  show.setAttribute("aria-controls", list.id);

  // The message that is in the box changes places with the draft.
  function use(id) {
    const all = read();
    if (!all) return;
    const draft = all.find(d => d.id === id), rest = all.filter(d => d.id !== id), now = box.text();
    if (!draft) return draw();
    if (now.trim() ? !put(now, rest) : !write(rest)) return;
    open = false;
    box.fill(draft.text);
    box.say(now.trim() ? "The other message was set aside." : "");
    draw();
    box.focus();
  }
  function drop(id) {
    removing = "";
    const all = read();
    if (!all || !write(all.filter(d => d.id !== id))) return;
    draw();
    if (show.hidden) box.focus();
    else (list.querySelector("button") || show).focus();
  }

  function row(draft) {
    const el = make("div", "cc-item"), words = draft.text.replace(/\s+/g, " ").trim().slice(0, 200);
    const name = make("span", "", words);
    name.title = words;
    el.append(name);
    const named = (label, click) => {
      const b = button(label, click);
      b.setAttribute("aria-label", label + ": " + words.slice(0, 80));
      el.append(b);
      return b;
    };
    if (removing === draft.id) {
      named("Delete for good", () => drop(draft.id));
      named("Keep", () => { removing = ""; draw(); show.focus(); });
    } else {
      named("Use", () => use(draft.id)).disabled = !writable;
      named("Delete", () => { removing = draft.id; draw(); list.querySelector("[aria-label^='Delete for good']")?.focus(); });
    }
    return el;
  }

  function draw() {
    const all = read() || [];
    if (!all.length) open = false;
    keep.hidden = !box.text().trim();
    show.hidden = !all.length;
    const label = "Drafts (" + all.length + ")";
    if (show.textContent !== label) show.textContent = label;
    show.setAttribute("aria-expanded", String(open));
    const next = JSON.stringify([open, removing, writable, open && all]);
    if (next === opened) return;
    opened = next;
    list.hidden = !open;
    list.replaceChildren(...(open ? all.map(row) : []));
  }

  list.addEventListener("keydown", e => {
    if (e.key !== "Escape" || e.isComposing) return;
    e.preventDefault();
    open = false;
    draw();
    show.focus();
  });
  const elsewhere = e => { if (e.key === key || e.key === null) draw(); };
  window.addEventListener("storage", elsewhere);

  return {list, buttons: [keep, show], put: text => put(text, read()),
    update(canWrite) { writable = canWrite; draw(); },
    dispose() { window.removeEventListener("storage", elsewhere); }};
}
