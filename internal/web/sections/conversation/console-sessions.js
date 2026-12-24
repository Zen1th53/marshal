import {engineName} from "./console-engines.js";

// The host supplies the order and the masked titles. A late answer from a
// closed picker must not redraw one opened on another conversation.
// begin() is the press for a new conversation, or nothing while there is none.
export function createConsoleSessions(parent, make, button, ask, begin) {
  "use strict";
  const dialog = make("dialog", "cp-dialog");
  dialog.setAttribute("aria-label", "Conversations");
  dialog.dataset.kind = "talks";
  const header = make("div", "cp-head"), list = make("div"), status = make("p", "cc-reason");
  status.setAttribute("role", "status");
  header.append(make("h2", "", "Conversations"), button("Close", close));
  dialog.append(header, status, list);
  parent.append(dialog);

  let current, here, generation = 0, busy = false;
  function close() {
    generation++;
    if (dialog.open) dialog.close();
    list.replaceChildren();
  }
  dialog.addEventListener("cancel", close);
  dialog.addEventListener("click", event => { if (event.target === dialog) close(); });

  async function request(body) {
    if (busy || !dialog.open) return;
    const mine = ++generation;
    busy = true;
    status.textContent = "Waiting for Marshal…";
    for (const el of list.querySelectorAll("button, input")) el.disabled = true;
    let answer = await ask(body);
    if (generation !== mine) return;
    if (answer.status === "done" && (body.action === "resume" || body.action === "back")) {
      close();
      return;
    }
    if (answer.status === "done" && body.action !== "sessions" && body.action !== "messages") {
      answer = await ask({action: "sessions"});
      if (generation !== mine) return;
    }
    busy = false;
    if (answer.status !== "done") {
      for (const el of list.querySelectorAll("button, input")) el.disabled = false;
      status.textContent = answer.text || "Could not read conversations.";
      return;
    }
    if (body.action === "messages") {
      const past = answer.past || [];
      status.textContent = past.length ? "Choose a message to go on from before it. Files stay as they are, and the longer conversation stays in the list." :
        "This conversation has no message to go back to.";
      list.replaceChildren(button("All conversations", () => request({action: "sessions"})), ...past.map(message => {
        const box = make("div", "cc-talk"), text = make("span", "cc-talk-name", message.text);
        text.title = message.text;
        const back = button("Go back to before", () => request({action: "back", target: body.target, message: message.id}));
        back.setAttribute("aria-label", "Go back to before: " + message.text.slice(0, 80));
        back.className = "cc-talk-open";
        box.append(words(text, make("span", "", when(message.at))), back);
        return box;
      }));
      list.querySelector("button")?.focus();
      return;
    }
    const entries = answer.sessions || [];
    status.textContent = [...(answer.notes || []), ...(entries.length ? [] : ["No conversations yet."]),
      ...(answer.more ? ["Older conversations are not shown."] : [])].join(" ");
    const fresh = begin?.();
    here = entries.find(entry => entry.id === current)?.provider;
    list.replaceChildren(...entries.map(row));
    if (fresh) {
      const box = make("div", "cc-talk"), press = button("New conversation", () => { close(); fresh(); });
      press.className = "cc-talk-open";
      box.append(words(make("span", "cc-talk-name", "Begin a new conversation"), make("span", "", "The earlier ones stay here.")), press);
      list.append(box);
    }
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
    const title = make("span", "cc-talk-name", (entry.pinned ? "Pinned · " : "") + (entry.title || "Without a title"));
    title.title = title.textContent;
    const facts = [make("span", "", [engineName(entry.provider), when(entry.updatedAt)].filter(Boolean).join(" · "))];
    if (target === current) facts.push(make("span", "cc-talk-here", "Current"));
    else if (entry.own) facts.push(make("span", "", "Marshal’s own. It opens in Marshal’s window on the computer."));
    box.append(words(title, ...facts));
    if (target === current) {
      if (entry.back) box.append(button("Go back…", () => request({action: "messages", target})));
    }
    else if (!entry.own) {
      // The whole row opens it.
      // One of another engine makes that engine the Marshal in the same press.
      const other = here && entry.provider !== here;
      const open = button(other ? "Open with " + engineName(entry.provider) : "Open", () => request({action: "resume", target}));
      if (other) open.title = engineName(entry.provider) + " becomes your Marshal.";
      open.className = "cc-talk-open";
      box.append(open);
    }
    const action = entry.pinned ? "unpin" : "pin";
    box.append(button(entry.pinned ? "Unpin" : "Pin", () => request({action, target})),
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
      }));
    return box;
  }

  return {close, open(id) {
    current = id;
    busy = false;
    dialog.showModal();
    request({action: "sessions"});
  }};
}
