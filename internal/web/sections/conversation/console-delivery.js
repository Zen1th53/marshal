// What the owner can do with messages of the conversation that are not settled,
// and its earlier parts. It draws beside the thread element: the way to earlier
// messages above it, and below it one card for a message that may not have
// arrived and the messages that wait. Every text is written with textContent.
//
// host.post(body) sends to the Board's server and resolves with its answer.
// host.id() gives a new ID, host.again() waits before a lost answer is asked
// for again, and host.redraw() paints the last frame anew. host.begin() is the
// press for a new conversation, where the Board offers one now.
//
// update(frame) draws and returns the frame whose thread has the earlier turns
// that were loaded; lost() is for a dropped connection.
function createConsoleDelivery(thread, host) {
  "use strict";
  const beginning = "The conversation begins here.";
  const pastLimit = 400; // turns kept beside the live ones

  function make(tag, cls, text) {
    const el = document.createElement(tag);
    el.className = cls || "";
    if (text) el.textContent = text;
    return el;
  }
  function button(label, click) {
    const el = make("button", "", label);
    el.type = "button";
    // The second click of a double-click is no second answer.
    el.addEventListener("click", event => { if (!(event?.detail > 1)) click(event); });
    return el;
  }

  const above = make("div", "console-compose console-earlier");
  const older = button("Load earlier messages", () => earlier());
  const start = make("span", "cc-reason");
  start.setAttribute("role", "status");
  above.append(older, start);
  const below = make("div", "console-compose console-delivery");
  const card = make("div", ""), list = make("div", "");
  const said = make("div", "cc-feedback");
  said.setAttribute("role", "status");
  below.append(card, list, said);
  thread.before(above);
  thread.after(below);

  let conversation = "", owner = false, online = false, busy = false, disposed = false;
  let past = [], live = [], shown = [], loading = false, begins = "";
  let now = "Send now"; // what sending a waiting message at once means
  let queue = null, limit = null, drawn = "", editing = null, whole = "";

  // One press is one request. A lost answer is asked for again under the same
  // ID, so that it never becomes a second action.
  async function ask(body) {
    const request = {conversation, request: host.id(), ...body};
    for (let tries = 0; ; tries++) {
      const answer = await host.post(request).catch(() => null);
      if (answer?.status === "done" || answer?.status === "refused") return answer;
      if (disposed || tries === 20) return {status: "refused", text: "Not known whether this was done. Look at the conversation before you try again."};
      await host.again();
    }
  }

  // What a press came to is read once, and then it goes by itself. Words that can
  // be copied stay.
  let fading;
  function fade(after = 12000) {
    clearTimeout(fading);
    fading = setTimeout(() => { if (!busy && !going && !editing?.gone && !said.querySelector("textarea")) said.textContent = ""; }, after);
  }

  async function act(body) {
    if (busy || !online) return null;
    busy = true;
    said.textContent = "Waiting for Marshal…";
    draw(true);
    const from = conversation;
    const answer = await ask(body);
    busy = false;
    if (disposed) return null;
    if (from === conversation) said.textContent = answer.text || "";
    fade();
    draw(true);
    return from === conversation ? answer : null;
  }

  // A new conversation with what was said before a message, which comes back into
  // the box. The page can show the new one before this answer is here.
  let going = false;
  async function goBack(turn) {
    if (!owner || !online || going) return;
    going = true;
    said.textContent = "Waiting for Marshal…";
    const answer = await ask({action: "copy", target: conversation, turn});
    going = false;
    if (disposed) return;
    if (answer.status === "done" && answer.message) {
      draftBox()?.dispatchEvent(new CustomEvent("marshal-draft", {detail: {text: answer.message}}));
      given = {text: answer.message, to: answer.opened};
    }
    host.told?.(answer.status === "done", answer.text || "");
    said.textContent = "";
  }

  // The message that going back put into the box belongs to the conversation it began.
  // A new one without a word begins with an empty box, unless the user wrote in it.
  let given = null;
  function takeBack(id, turns) {
    if (!given || id === given.to || turns?.length) return;
    draftBox()?.dispatchEvent(new CustomEvent("marshal-draft", {detail: {back: given.text}}));
    given = null;
  }

  let sessions;
  async function openSessions() {
    if (!owner || !online || disposed) return;
    const from = conversation;
    try {
      const {createConsoleSessions} = await import("./console-sessions.js");
      if (disposed || !online || !owner || from !== conversation) return;
      sessions ||= createConsoleSessions(above, make, button, ask, host.begin);
      sessions.open(from);
    } catch {
      start.textContent = "Conversations could not be loaded. Try again.";
    }
  }

  function draftBox() {
    const el = document.getElementById?.("console-composer");
    return el?.getAttribute("data-takes-draft") === "true" ? el : null;
  }

  // The composer updates after delivery, including when a connection returns.
  const dock = document.getElementById?.("console-composer");
  const observer = dock && typeof MutationObserver !== "undefined" ? new MutationObserver(() => draw(false)) : null;
  observer?.observe(dock, {attributes: true, attributeFilter: ["data-takes-draft"]});

  async function pull(message) {
    const box = draftBox();
    if (!box || !owner || message.fromMarshal) return;
    // The frame can be shortened or masked. Only the editor's exact text
    // for the revision that was clicked may go back into the composer.
    const read = await act({action: "text", message: message.id});
    if (read?.status !== "done") return;
    if (!owner || draftBox() !== box || !read.message?.trim() || read.revision !== message.revision) {
      said.textContent = "The box or message changed. Try again.";
      return;
    }
    // The words are in the box, and in its saved draft, before the message
    // leaves the list. Whatever happens to the answer, they are never nowhere.
    box.dispatchEvent(new CustomEvent("marshal-draft", {detail: {text: read.message}}));
    const answer = await act({action: "remove", message: message.id, revision: read.revision});
    if (!answer) return;
    if (answer.status !== "done") {
      said.textContent = [answer.text, "The message box has a copy of it."].filter(Boolean).join(" ");
    } else if (draftBox() === box) {
      said.textContent = "Back in the message box.";
    } else {
      said.textContent = "Removed. The box is unavailable. Copy your message here.";
      const copy = make("textarea", "cc-input");
      copy.readOnly = true;
      copy.value = read.message;
      said.append(copy);
    }
    fade();
  }

  function move(first, second) {
    return act({action: "move", message: first.id, revision: first.revision,
      next: second.id, nextRevision: second.revision});
  }

  async function edit(message) {
    const answer = await act({action: "text", message: message.id});
    if (answer?.status !== "done") return;
    said.textContent = "";
    editing = {id: message.id, revision: answer.revision, input: make("textarea", "cc-input")};
    editing.input.value = answer.message;
    editing.input.setAttribute("aria-label", "Edit the waiting message");
    editing.input.addEventListener("keydown", e => {
      if (e.key !== "Escape" || e.isComposing) return;
      e.preventDefault();
      stopEditing();
    });
    draw(true);
    editing.input.focus();
  }

  function stopEditing() {
    if (editing?.gone) said.textContent = "";
    editing = null;
    draw(true);
  }

  async function save() {
    const mine = editing;
    const answer = await act({action: "edit", message: mine.id, revision: mine.revision, text: mine.input.value});
    // A refused text stays in its box.
    if (answer?.status === "done" && editing === mine) editing = null;
    draw(true);
  }

  function row(message, previous, next) {
    const box = make("div", "cc-item cc-tools");
    const text = message.text.replace(/\s+/g, " ").trim();
    const label = message.fromMarshal ? "Marshal's note: " : message.state === "refused" ? "Refused by the provider: " : message.held ? "Held: " : "";
    // A long message is cut after a few lines. A press shows the rest of it.
    const long = (label + text).length > 160;
    const name = make(long ? "button" : "span", "cc-words", label + text);
    if (long) {
      name.type = "button";
      name.setAttribute("aria-expanded", String(whole === message.id));
      name.addEventListener("click", () => { whole = whole === message.id ? "" : message.id; draw(true); });
    }
    box.append(name);
    if (!owner) return box;
    const named = (what, click) => {
      const el = button(what, click);
      el.setAttribute("aria-label", what + ": " + text.slice(0, 80));
      box.append(el);
    };
    if (previous) named("Move up", () => move(previous, message));
    if (next) named("Move down", () => move(message, next));
    if (!message.fromMarshal && draftBox()) named("Pull back", () => pull(message));
    if (!message.fromMarshal) named("Edit", () => edit(message));
    if (!message.fromMarshal && message.state === "intent") {
      named(now, () => act({action: "send-now", message: message.id, revision: message.revision}));
    }
    named("Remove", () => remove(message));
    return box;
  }

  // The first press counts: a message that still waits for a second one could go out
  // meanwhile. Afterwards one press brings it back.
  async function remove(message) {
    const answer = await act({action: "remove", message: message.id, revision: message.revision});
    if (answer?.status !== "done") return;
    said.textContent = "Removed. ";
    const back = button("Bring it back", () => bringBack(message));
    said.append(back);
    back.focus();
    fade(30000);
  }
  async function bringBack(message) {
    const box = draftBox(), answer = await act({action: "bring-back", message: message.id});
    if (answer?.status !== "done" || !answer.message) return;
    if (box) box.dispatchEvent(new CustomEvent("marshal-draft", {detail: {text: answer.message}}));
    said.textContent = box ? answer.text || "Back in the message box." : "";
    if (!box) {
      const copy = make("textarea", "cc-input");
      copy.readOnly = true;
      copy.value = answer.message;
      said.append("The box is unavailable. Copy your message here.", copy);
    }
    fade();
  }

  function when(at) {
    const today = at.toDateString() === new Date().toDateString();
    return at.toLocaleString([], {...(today ? {} : {month: "short", day: "numeric"}), hour: "2-digit", minute: "2-digit", hourCycle: "h23"});
  }

  function draw(force) {
    const messages = queue || [];
    const reset = new Date(limit?.until || NaN), passed = reset <= Date.now();
    const key = JSON.stringify([conversation, owner, messages, now, limit, passed, !!draftBox()]);
    if (key === drawn && !force) return;
    const had = below.contains(document.activeElement) && document.activeElement.getAttribute("aria-label");
    drawn = key;

    const lost = messages.find(m => m.state === "uncertain" && !m.fromMarshal);
    const face = [];
    if (lost) {
      const box = make("div", "command-confirm");
      box.setAttribute("role", "group");
      box.setAttribute("aria-label", "Send this message again?");
      box.append(make("strong", "", "Send this message again?"), make("p", "", lost.text),
        make("p", "cc-reason", lost.onlySecond ? "Marshal was closed before the second model was done. The lead has answered. Sent again, the message goes only to the second." :
          "Marshal was closed before the reply was done. The engine can have done a part of it already."));
      if (owner) {
        const answer = (what, body) => {
          const el = button(what, () => act({message: lost.id, ...body}));
          el.setAttribute("aria-label", what);
          box.append(el);
        };
        answer("Leave it", {action: "arrived"});
        answer("Send again", {action: "send-again", newId: host.id()});
      }
      face.push(box);
    }
    card.replaceChildren(...face);

    const waits = messages.filter(m => m.state === "intent" || m.state === "refused");
    if (editing && !waits.some(m => m.id === editing.id) && !editing.gone) {
      editing.gone = true;
      said.textContent = "This message does not wait any more. Your text is still in the box.";
    }
    const rows = [], held = waits.filter(m => m.held);
    const refused = waits.filter(m => m.state === "refused").length, still = waits.length - refused;
    const counts = [still && (still === 1 ? "1 message waits" : still + " messages wait"),
      refused && (still ? refused : refused === 1 ? "1 message" : refused + " messages") + (refused === 1 ? " was" : " were") + " refused"];
    if (waits.length) rows.push(make("div", "cc-reason", counts.filter(Boolean).join(", ")));
    if (limit && waits.some(m => m.state === "intent" && !m.held)) {
      rows.push(make("div", "cc-reason", isNaN(reset)
        ? "The provider's limit is reached, and it did not say when it resets. What waits stays here until you send it."
        : passed ? "The provider's limit was due to reset at " + when(reset) + ". What waits goes out by itself shortly."
        : "The provider's limit is reached. What waits goes out by itself after the reset at " +
          when(reset) + "."));
    }
    if (held.length && owner) {
      const box = make("div", "cc-item");
      box.append(make("span", "", "What is held goes out when you let it go on."));
      const go = button("Let them go on", () => act({action: "continue", held: held.map(m => m.id)}));
      go.setAttribute("aria-label", "Let the held messages go on");
      box.append(go);
      rows.push(box);
    }
    for (const [i, message] of waits.entries()) {
      if (editing?.id !== message.id) rows.push(row(message, waits[i-1], waits[i+1]));
    }
    if (editing) {
      const box = make("div", "cc-row");
      const keep = button("Save", save), leave = button("Cancel", stopEditing);
      keep.disabled = !!editing.gone;
      box.append(editing.input, keep, leave);
      rows.push(box);
    }
    list.replaceChildren(...rows);
    for (const el of below.querySelectorAll("button")) el.disabled = el.disabled || busy || !online;
    if (had) [...below.querySelectorAll("button"), ...below.querySelectorAll("textarea")].find(el => el.getAttribute("aria-label") === had)?.focus();
  }

  async function earlier() {
    const oldest = shown[0]?.id;
    if (loading || !online || !oldest) return;
    loading = true;
    start.textContent = "Loading…";
    older.disabled = true;
    const from = conversation;
    const answer = await ask({action: "earlier", turn: oldest});
    loading = false;
    if (disposed) return;
    older.disabled = false;
    start.textContent = "";
    if (from !== conversation) return;
    if (answer.status !== "done") {
      start.textContent = answer.text;
      return;
    }
    if (shown[0]?.id !== oldest) return; // the window moved; press again
    past = [...(answer.turns || []), ...past];
    if (!answer.more) begins = answer.cut ? "Cut here: earlier history is not kept." : beginning;
    host.redraw();
  }

  // What leaves the live window joins the loaded part, so there is no gap
  // between the two. After a jump the loaded part does not fit any more.
  function join(turns) {
    if (past.length && turns.length) {
      const at = live.findIndex(t => t.id === turns[0].id), back = past.findIndex(t => t.id === turns[0].id);
      if (at >= 0) past = [...past, ...live.slice(0, at)];
      else if (back >= 0) past = past.slice(0, back);
      else past = [];
      if (!past.length && at < 0) begins = "";
      if (at > 0 && past.length > pastLimit) {
        past = past.slice(-pastLimit);
        begins = "";
      }
    } else if (live.length && turns.length && turns[0].id !== live[0].id) begins = "";
    live = turns;
    shown = [...past, ...turns];
  }

  function update(frame) {
    const talk = frame.conversation;
    if ((talk?.id || "") !== conversation) {
      sessions?.close();
      conversation = talk?.id || "";
      if (conversation) takeBack(conversation, frame.thread?.turns);
      past = []; live = []; shown = [];
      begins = said.textContent = start.textContent = "";
      editing = null;
    }
    online = true;
    owner = !!frame.act;
    if (!owner) sessions?.close();
    older.disabled = loading;
    queue = talk?.queue || null;
    limit = talk?.limit || null;
    now = talk?.sendNow || "Send now";
    above.hidden = below.hidden = !talk;
    if (!talk) return frame;
    draw(false);
    for (const el of below.querySelectorAll("button")) if (!busy && !editing?.gone) el.disabled = false;
    if (!frame.thread?.available || frame.thread.resync) {
      older.hidden = true;
      above.hidden = !owner;
      return frame;
    }
    join(frame.thread.turns || []);
    older.hidden = !!begins || !(frame.thread.truncated || talk.oldest > 1 || past.length);
    if (!begins && past.length >= pastLimit) {
      older.hidden = true;
      start.textContent = "No more earlier messages can be shown at once.";
    } else if (begins && !loading) start.textContent = begins;
    // What the button brings is not left out.
    const more = owner && !older.hidden;
    if (!past.length) return more ? {...frame, thread: {...frame.thread, more}} : frame;
    // With every part loaded nothing is left out in front. A turn with as many
    // parts as the Board sends can still be shortened.
    const whole = begins === beginning && !live.some(t => t.blocks?.length >= 16);
    return {...frame, thread: {...frame.thread, turns: shown, more, earlier: past.length, truncated: frame.thread.truncated && !whole}};
  }

  function lost() {
    online = false;
    sessions?.close();
    for (const el of [older, ...below.querySelectorAll("button")]) el.disabled = true;
  }

  return {update, lost, goBack, openSessions, hasSessions: () => owner && online, dispose() {
    disposed = true;
    clearTimeout(fading);
    observer?.disconnect();
    sessions?.close();
    above.remove();
    below.remove();
  }};
}
