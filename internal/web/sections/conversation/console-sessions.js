import {engineName} from "./console-engines.js";

// The host supplies the order and the masked titles. A late answer from a
// closed picker must not redraw one opened on another conversation.
// begin() is the press for a new conversation, or nothing while there is none.
export function createConsoleSessions(parent, make, button, ask, begin) {
  "use strict";
  const dialog = make("dialog", "cp-dialog");
  dialog.setAttribute("aria-label", "Conversations");
  dialog.dataset.kind = "talks";
  const header = make("div", "cp-head"), field = make("input", "cc-find"), list = make("div"), status = make("p", "cc-reason");
  status.setAttribute("role", "status");
  header.append(make("h2", "", "Conversations"), button("Close", close));
  field.type = "search";
  field.placeholder = "Find";
  field.setAttribute("aria-label", "Find in the conversations");
  field.addEventListener("input", () => {
    clearTimeout(wait);
    wait = setTimeout(find, 200);
  });
  dialog.append(header, field, status, list);
  parent.append(dialog);

  let current, here, generation = 0, busy = false, wait, search = null; // what ends the search that is on its way
  function close() {
    generation++;
    search?.abort();
    search = null;
    clearTimeout(wait);
    if (dialog.open) {
      dialog.close();
      // The keys belong to the message box again, Esc for a running reply too. On a
      // phone that would only bring up the keyboard.
      if (!matchMedia("(pointer: coarse)").matches) document.querySelector("#console-composer .cc-input")?.focus({preventScroll: true});
    }
    list.replaceChildren();
  }
  dialog.addEventListener("cancel", close);
  dialog.addEventListener("click", event => { if (event.target === dialog) close(); });

  const listed = () => ({action: "sessions", ...(field.value.trim() ? {text: field.value.trim()} : {})});
  // Newer words end the search for the older ones. Anything else that is on its way comes
  // to its end first.
  function find() {
    if (search) { search.abort(); search = null; busy = false; }
    if (busy) wait = setTimeout(find, 200);
    else request(listed());
  }

  async function request(body) {
    if (busy || !dialog.open) return;
    const mine = ++generation;
    busy = true;
    status.textContent = body.action === "take-up" ? "The engine is asked for it. This can take a minute." : "Waiting for Marshal…";
    for (const el of list.querySelectorAll("button, input")) el.disabled = true;
    const own = body.action === "sessions" && body.text ? new AbortController() : null;
    search = own;
    let answer = await ask(body, own?.signal);
    if (generation !== mine) return;
    search = null;
    if (answer.status === "done" && ["resume", "copy", "take-up"].includes(body.action)) {
      close();
      return;
    }
    if (answer.status === "done" && !["sessions", "elsewhere"].includes(body.action)) {
      answer = await ask(listed());
      if (generation !== mine) return;
    }
    busy = false;
    if (answer.status !== "done") {
      for (const el of list.querySelectorAll("button, input")) el.disabled = false;
      status.textContent = answer.text || "Could not read conversations.";
      return;
    }
    const entries = answer.sessions || [], outside = body.action === "elsewhere" && answer.others;
    status.textContent = [...(answer.notes || []), ...(entries.length ? [] : [field.value.trim() ? "Nothing found." : outside ? "No such conversations in this folder." : "No conversations yet."]),
      ...(answer.more ? ["Older conversations are not shown."] : [])].join(" ");
    const fresh = !outside && !field.value.trim() && begin?.();
    here = entries.find(entry => entry.id === current)?.provider;
    list.replaceChildren(...entries.map(row));
    if (fresh) {
      const box = make("div", "cc-talk"), press = button("New conversation", () => { close(); fresh(); });
      press.className = "cc-talk-open";
      box.append(words(make("span", "cc-talk-name", "Begin a new conversation"), make("span", "", "The earlier ones stay here.")), press);
      list.append(box);
    }
    if (answer.others) list.append(outside ? button("Back to Marshal's conversations", () => request(listed())) :
      button("Show those held without Marshal", () => request({action: "elsewhere"})));
    if (body.target) [...list.children].find(el => el.dataset.id === body.target)?.focus();
  }

  const when = at => at ? new Date(at).toLocaleString(undefined, {month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hourCycle: "h23"}) : "";
  function words(name, ...facts) {
    const el = make("div", "cc-talk-words"), line = make("div", "cc-talk-facts");
    line.append(...facts);
    el.append(name, line);
    return el;
  }

  function row(entry) {
    const target = entry.id, box = make("div", "cc-talk");
    box.dataset.id = target;
    box.tabIndex = -1;
    const name = entry.title || "Without a title", title = make("span", "cc-talk-name", name);
    title.title = name;
    const facts = [make("span", "", [engineName(entry.provider), when(entry.updatedAt)].filter(Boolean).join(" · "))];
    if (target === current) facts.push(make("span", "cc-talk-here", "Current"));
    if (entry.pinned) facts.push(make("span", "", "Pinned"));
    if (entry.note) facts.push(make("span", "", entry.note));
    if (entry.excerpt) facts.push(make("span", "", entry.excerpt));
    box.append(words(title, ...facts));
    if (!target) facts[0].textContent += entry.ask ? " · Only the engine can read it" : " · It opens only in that engine";
    if (entry.ask) {
      const take = button("Go on with " + engineName(entry.provider), () => request({action: "take-up", target: entry.ask}));
      take.className = "cc-talk-open";
      box.append(take);
    }
    if (target && target !== current) {
      // The whole row opens it.
      // One of another engine makes that engine the Marshal in the same press.
      const other = here && entry.provider !== here;
      const open = button(other ? "Open with " + engineName(entry.provider) : "Open", () => request({action: "resume", target}));
      if (other) open.title = engineName(entry.provider) + " becomes your Marshal.";
      open.className = "cc-talk-open";
      box.append(open);
    }
    if (entry.pin) box.append(button(entry.pinned ? "Unpin" : "Pin", () => request({action: "pin", target, value: entry.pinned ? "off" : "on"})));
    if (entry.copy) box.append(button("Copy", () => request({action: "copy", target})));
    if (!entry.readOnly) box.append(
      button("Rename", () => {
        const input = make("input", "cc-input");
        input.setAttribute("aria-label", "Conversation name");
        input.value = entry.title;
        const save = () => request({action: "rename", target, text: input.value.trim()});
        input.addEventListener("keydown", e => {
          if (e.key === "Enter" && !e.isComposing) save();
        });
        box.replaceChildren(input, button("Save", save), button("Cancel", () => box.replaceWith(row(entry))));
        input.select();
      }),
      button("Delete", () => {
        // It takes a press only when it has stood there for a moment, and Keep
        // stands where Delete was.
        const asked = Date.now(), keep = button("Keep", () => box.replaceWith(row(entry)));
        box.replaceChildren(words(title, make("span", "", "It cannot be brought back.")),
          button("Delete for good", () => { if (Date.now() - asked >= 500) request({action: "delete", target}); }), keep);
        keep.focus();
      }));
    return box;
  }

  return {close, open(id) {
    current = id;
    busy = false;
    field.value = "";
    dialog.showModal();
    request(listed());
  }};
}
