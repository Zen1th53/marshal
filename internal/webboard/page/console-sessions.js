// The host supplies the order and the masked titles. A late answer from a
// closed picker must not redraw one opened on another conversation.
export function createConsoleSessions(parent, make, button, ask) {
  "use strict";
  const dialog = make("dialog", "cp-dialog");
  dialog.setAttribute("aria-label", "Conversations");
  const header = make("div", "cp-head"), list = make("div"), status = make("p", "cc-reason");
  status.setAttribute("role", "status");
  header.append(make("h2", "", "Conversations"), button("Close", close));
  dialog.append(header, status, list);
  parent.append(dialog);

  let current, generation = 0, busy = false;
  function close() {
    generation++;
    if (dialog.open) dialog.close();
    list.replaceChildren();
  }
  dialog.addEventListener("cancel", close);

  async function request(body) {
    if (busy || !dialog.open) return;
    const mine = ++generation;
    busy = true;
    status.textContent = "Waiting for Marshal…";
    for (const el of list.querySelectorAll("button, input")) el.disabled = true;
    let answer = await ask(body);
    if (generation !== mine) return;
    if (answer.status === "done" && body.action === "resume") {
      close();
      return;
    }
    if (answer.status === "done" && body.action !== "sessions") {
      answer = await ask({action: "sessions"});
      if (generation !== mine) return;
    }
    busy = false;
    if (answer.status !== "done") {
      for (const el of list.querySelectorAll("button, input")) el.disabled = false;
      status.textContent = answer.text || "Could not read conversations.";
      return;
    }
    const entries = answer.sessions || [];
    status.textContent = [...(answer.notes || []), ...(entries.length ? [] : ["No conversations yet."]),
      ...(answer.more ? ["Older conversations are not shown."] : [])].join(" ");
    list.replaceChildren(...entries.map(row));
    if (body.target) [...list.children].find(el => el.dataset.id === body.target)?.focus();
  }

  function row(entry) {
    const target = entry.id, box = make("div", "cc-item cc-tools");
    box.dataset.id = target;
    box.tabIndex = -1;
    const title = make("span", "", (entry.pinned ? "Pinned · " : "") + (entry.title || "Without a title"));
    title.title = title.textContent;
    const when = entry.updatedAt ? " · " + new Date(entry.updatedAt).toLocaleString() : "";
    box.append(title, make("span", "", entry.provider + when));
    if (target === current) box.append(make("span", "", "Current"));
    else if (entry.own) box.append(make("span", "", "Open it in the terminal with /sessions."));
    else box.append(button("Open", () => request({action: "resume", target})));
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
