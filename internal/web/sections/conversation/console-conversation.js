// The shell owns both slots. Call update(frame) on render, update(null) on disconnect
// and dispose() on teardown. board.say(text) sends the user's words. board.draft(at[, text]) reads or keeps the
// unsent text of a place: the project and the kept conversation, or the project alone for a
// conversation in which nothing was said yet. board.provider reaches the provider's own functions
// for createConsoleProvider.
function mountConsoleConversation(historySlot, dockSlot, board) {
  "use strict";
  let view, disposed = false;
  const said = new Map(); // by project, what was sent from this page

  // Another part of the page gives a message back for editing.
  // It is added to the box; what is there stays. One for a conversation that the page does
  // not show yet waits for it.
  let coming = null;
  function takeDraft(e) {
    const text = e.detail?.text, to = e.detail?.to;
    if (!view || typeof text !== "string" || !text.trim()) return;
    if (to && view.conversation !== to) {
      coming = {to, detail: e.detail};
      return;
    }
    if (e === coming) coming = null;
    view.composer.add(text, e.detail.label);
    view.composer.focus();
  }
  dockSlot.addEventListener("marshal-draft", takeDraft);

  function detach() {
    if (!view) return;
    const old = view;
    view = null;
    board.composer.dispose();
    old.provider?.dispose();
    old.thread.dispose();
    old.thread.element.remove();
    old.composer.dispose();
    old.composer.element.remove();
    dockSlot.removeAttribute("data-takes-draft");
  }

  // The messages before, oldest first. The page shows a prompt masked and cut at
  // 4096 bytes. Such a one is left out: sent again it would be another message.
  // What this page sent itself is known word for word.
  function earlier(project) {
    const own = said.get(project) || [], plain = text => text.replace(/\s+/g, " ").trim(), out = [];
    let next = 0;
    for (const turn of view?.turns || []) {
      const prompt = turn.prompt || "", at = own.findIndex((text, i) => i >= next && plain(text) === plain(prompt));
      if (at >= 0) {
        out.push(...own.slice(next, at + 1));
        next = at + 1;
      } else if (prompt.trim() && !/\[redacted\]|\[REDACTED secret\]/.test(prompt) && new Blob([prompt]).size < 4090) out.push(prompt);
    }
    return out.concat(own.slice(next));
  }

  const placeOf = (project, frame) => project + (frame?.conversation?.kept ? " " + frame.conversation.kept : "");

  function create(project, at) {
    const thread = createConsoleThread(), composer = createConsoleComposer();
    historySlot.append(thread.element);
    dockSlot.append(composer.element);
    board.composer.mount(composer);
    const input = composer.element.querySelector("textarea");
    const session = {project, at, thread, composer, send};
    input.value = session.read = board.draft(at) || "";
    composer.fit();
    input.addEventListener("input", () => board.draft(session.at, composer.text()));

    async function say(draft) {
      const withdraw = thread.sent(draft);
      const result = await board.say(draft.trim());
      if (result.accepted) delivered(project, draft.trim(), session.at);
      else withdraw();
      return result;
    }

    async function send(draft) {
      // A command of the provider, or a message with files.
      const own = session.provider && await session.provider.take(draft);
      if (own) {
        if (own.accepted) delivered(project, draft.trim(), session.at);
        return own;
      }
      if (!session.provider && view === session && session.say) return say(draft);
      return {message: "Not sent: your last action has no answer yet. Send it again in a moment."};
    }
    return session;
  }

  // A message can start a new chat, or be taken after a reload. Then
  // another editor holds its text, which must not be sent a second time.
  function delivered(project, text, at = view?.project === project ? view.at : project) {
    if (board.draft(at).trim() === text) board.draft(at, "");
    if (view?.at === at && view.composer.text().trim() === text) view.composer.clear();
  }

  function update(frame) {
    if (disposed) return;
    const told = []; // what became of an unsent message
    const project = frame?.folder;
    const conversation = frame?.conversation?.id;
    // Another engine chosen in this box goes on in the same box: its window
    // stays open for the thinking level, and Marshal's answer is shown there.
    // After a restart of Marshal another one can have the same number.
    const at = project && placeOf(project, frame), begun = view && view.at !== view.project;
    const other = !!(view && conversation && view.conversation && (view.conversation !== conversation || begun && view.at !== at));
    const goesOn = other && view.project === project && view.provider?.follows(frame);
    const typing = !!view?.composer.element.contains(document.activeElement);
    if (view && project && !goesOn && (view.project !== project || other)) {
      // What was written stays with its conversation. One in which nothing was said is
      // not come back to, so its text goes to the drafts and not into the next one.
      const left = other && view.project === project && !begun;
      if (left && view.composer.aside()) {
        board.draft(view.at, "");
        told.push("What you had written was set aside. It stands under Drafts.");
      }
      if (left && view.provider?.leave()) told.push("The files that were not sent have to be attached again.");
      detach();
    }
    if (!view && project) {
      view = create(project, at);
      if (typing) view.composer.focus();
    }
    if (!view) return;
    if (conversation && view.at !== at) move(at);
    if (conversation) {
      view.conversation = conversation;
      view.known = true;
    }
    view.say = !!frame?.act?.tokens?.say;
    if (frame) {
      view.turns = frame.thread?.turns;
      view.thread.element.hidden = view.composer.element.hidden = !project;
      if (project) view.thread.update(frame.thread, frame.workers);
    } else {
      view.thread.lost();
    }
    const mine = view; // an answer can come when another conversation is shown
    const state = {send: view.say && view.send,
      reason: frame ? "Sending is unavailable for this conversation." : "Not connected to Marshal. The page tries again by itself.", cleared: () => board.draft(mine.at, ""), keeps: view.at.slice(view.project.length),
      project: view.project, earlier: () => earlier(view.project),
      submitted: text => said.set(view.project, [...(said.get(view.project) || []), text].slice(-100))};
    // The shell loads createConsoleProvider after this script. Until it is there the
    // conversation is shown without it; the shell updates again when it came.
    if (!view.provider && frame?.conversation && typeof createConsoleProvider === "function") {
      view.provider = createConsoleProvider(view.composer, board.provider, view.thread.sent);
    }
    if (frame?.act) dockSlot.setAttribute("data-takes-draft", "true");
    else dockSlot.removeAttribute("data-takes-draft");
    view.provider?.update(frame, state);
    const stop = state.stop;
    if (stop) state.stop = () => {
      mine.thread.writeAll();
      return stop();
    };
    board.composer.update(frame, state);
    if (told.length) view.composer.say(told.join(" "));
    if (coming && coming.to === conversation) takeDraft(coming);
  }

  // The same box goes on as another conversation: its first message was kept, another
  // engine answers in it, or the page hears only now which one it is.
  function move(at) {
    const text = view.composer.text(), from = view.at;
    view.at = at;
    if (!view.known && text === view.read) { // nobody has written in it
      view.read = board.draft(at) || "";
      if (view.read !== text) view.composer.fill(view.read);
      return;
    }
    board.draft(from, "");
    if (text) board.draft(at, text);
  }

  return {update, delivered, dispose() {
    disposed = true;
    detach();
    dockSlot.removeEventListener("marshal-draft", takeDraft);
  }};
}
