// The Console shell owns both slots and passes the Board controller helpers.
// Call update(frame) on render, update(null) on disconnect and dispose() on
// teardown. A rotated command token does not identify a new chat launch.
// board.say(text) sends the owner's words while no chat launch is offered. board.draft(at[, text]) reads or keeps the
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
    old.cancelSend?.();
    old.cancelCheck?.();
    if (board.composer) board.composer.dispose();
    else old.composer.update({});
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
    board.composer?.mount(composer);
    const panel = document.createElement("div");
    panel.className = "command-confirm";
    const input = composer.element.querySelector("textarea");
    const session = {project, at, thread, composer, send, input};
    input.value = session.read = board.draft?.(at) || "";
    composer.fit();
    input.addEventListener("input", () => board.draft?.(session.at, composer.text()));

    function button(label, click) {
      const el = document.createElement("button");
      el.type = "button";
      el.textContent = label;
      el.onclick = click;
      return el;
    }

    function closePanel() {
      const restore = view === session && panel.contains(document.activeElement);
      panel.remove();
      if (restore) composer.focus();
    }

    function owns(body) {
      return view === session && board.savedSetting()?.requestId === body.requestId &&
        sessionStorage.getItem(board.settingSubmitted) === body.requestId;
    }

    // A lost reply can only trigger a read. Keep the composer invocation
    // pending so its edit generation still guards a later applied receipt.
    async function reconcile(body, receipt) {
      while (owns(body)) {
        if (receipt?.requestId === body.requestId &&
            ["applied", "refused", "interrupted"].includes(receipt.status)) {
          const accepted = receipt.status === "applied";
          if (receipt.status === "interrupted") board.saveInterruptedReceipt(body, {status: receipt.status});
          board.forgetSetting();
          board.refresh();
          // Marshal can take a message as a step of its own. No reply follows.
          const effects = receipt.effects;
          const replies = accepted && (!Array.isArray(effects) || effects.includes("owner-message") &&
            !effects.some(e => /^manual-request:/.test(e)));
          // The provider's part shows a message that waits, for as long as it waits.
          return {accepted, replies, message: accepted && receipt.code === "queued_for_chat" && !session.provider ?
            "Queued for chat." : accepted ? "" : // the message itself appears
             board.receiptMessage({status: receipt.status})};
        }
        const check = await new Promise(resolve => {
          session.cancelCheck = () => resolve(false);
          panel.replaceChildren("Outcome not confirmed. ", button("Check previous outcome", () => resolve(true)));
          composer.element.append(panel);
        });
        closePanel();
        session.cancelCheck = null;
        if (!check || !owns(body)) break;
        receipt = await board.settingReceipt(body).catch(() => null);
      }
      return {message: "Not sent: your last action has no answer yet. Send it again in a moment."};
    }

    async function say(draft) {
      const withdraw = thread.sent(draft);
      const result = await board.say(draft.trim());
      if (!result.replies) withdraw();
      if (result.accepted) delivered(project, draft.trim(), session.at);
      return result;
    }

    async function send(draft) {
      // A command of the provider, or a message with files.
      const own = session.provider && await session.provider.take(draft);
      if (own) {
        if (own.accepted) delivered(project, draft.trim(), session.at);
        return own;
      }
      if (view === session && !session.cap && session.say) return say(draft);
      if (view !== session || !session.cap || sessionStorage.getItem(board.settingSubmitted)) {
        return {message: "Not sent: your last action has no answer yet. Send it again in a moment."};
      }
      const body = board.newWorkRequest(session.cap, {text: draft.trim()});
      const current = () => view === session && session.cap && body.projectId === project &&
        composer.text() === draft && board.commandCapability(body) && !sessionStorage.getItem(board.settingSubmitted);
      if (!current()) return;
      let cancelled = false;
      session.cancelSend = () => { cancelled = true; };
      try {
        // The page may have been idle: send with what the Board offers now.
        await board.refresh();
        if (cancelled || !current()) return {message: "Message not sent."};
        board.rememberSetting(body);
        sessionStorage.setItem(board.settingSubmitted, body.requestId);
        session.cancelSend = null;
        // The message leaves the page here, so its reply is timed from here.
        const withdraw = thread.sent(draft);
        let unstarted;
        let receipt = await board.settingPost(body).catch(e => {
          if (e?.code === "not_started") unstarted = e;
          return null;
        });
        if (unstarted && owns(body)) {
          // The Board refused before it started anything, so nothing is open.
          board.forgetSetting();
          withdraw();
          return {message: "Not sent. " + unstarted.message + " Send it again."};
        }
        if (receipt?.requestId !== body.requestId && owns(body)) {
          receipt = await board.settingReceipt(body).catch(() => null);
        }
        const result = await reconcile(body, receipt);
        if (!result.replies) withdraw();
        if (result.accepted) delivered(project, body.payload.text, session.at);
        return result;
      } finally {
        session.cancelSend = null;
      }
    }

    // Never send an older text than the one in the box.
    input.addEventListener("input", () => session.cancelSend?.());
    input.addEventListener("compositionstart", () => session.cancelSend?.());
    return session;
  }

  // A message can start a new chat, or be taken after a reload. Then
  // another editor holds its text, which must not be sent a second time.
  function delivered(project, text, at = view?.project === project ? view.at : project) {
    if (board.draft?.(at).trim() === text) board.draft(at, "");
    if (view?.project === project && view.composer.text().trim() === text) view.composer.clear();
  }

  function closedReason(frame) {
    if (!frame) return "Not connected to Marshal. The page tries again by itself.";
    if (!frame.act) return "This page can only be read.";
    if (frame.conversation || frame.thread?.available || frame.marshal?.inUse || frame.marshal?.chatBound) return "Sending is unavailable for this conversation.";
    return "The conversation is closed.";
  }

  function update(frame) {
    if (disposed) return;
    const told = []; // what became of an unsent message
    const project = frame?.settingsActions?.projectId;
    const cap = project && board.composerCapabilities(frame).find(c =>
      c.op === "run/chat.send" && c.token && c.attemptId && c.runId && c.runId === c.target.id);
    const launch = cap && JSON.stringify([cap.runId, cap.attemptId]);
    // A restart can replace the conversation while neither
    // launch offers chat.send. Its receipts belong to the previous box.
    const conversation = frame?.conversation?.id;
    // Another engine chosen in this box goes on in the same box: its window
    // stays open for the thinking level, and Marshal's answer is shown there.
    // Its launch can come later than its conversation.
    // After a restart of Marshal another one can have the same number.
    const at = project && placeOf(project, frame), begun = view && view.at !== view.project;
    const other = !!(view && conversation && view.conversation && (view.conversation !== conversation || begun && view.at !== at));
    const relaunched = !!(view && launch && view.launch && view.launch !== launch);
    if (view && project && view.project === project && (other || relaunched) &&
        (view.provider?.follows?.(frame) || view.awaitsLaunch && !other)) {
      view.cancelSend?.();
      view.cancelCheck?.();
      view.awaitsLaunch = other && !relaunched;
    } else if (view && project && (view.project !== project || other || relaunched)) {
      // What was written stays with its conversation. One in which nothing was said is
      // not come back to, so its text goes to the drafts and not into the next one.
      const left = other && view.project === project && !begun;
      if (left && view.composer.aside()) {
        board.draft?.(view.at, "");
        told.push("What you had written was set aside. It stands under Drafts.");
      }
      if (left && view.provider?.leave?.()) told.push("The files that were not sent have to be attached again.");
      detach();
    }
    if (!view && project) view = create(project, at);
    if (!view) return;
    if (conversation && view.at !== at) move(at);
    if (launch) view.launch = launch;
    if (conversation) {
      view.conversation = conversation;
      view.known = true;
    }
    view.cap = cap;
    view.say = !cap && !!board.say && !!frame?.act?.tokens?.say;
    if (!cap) view.cancelSend?.();
    if (frame) {
      view.turns = frame.thread?.turns;
      view.thread.element.hidden = view.composer.element.hidden = !project;
      let thread = frame.thread || {available: false};
      // Nothing is wrong with a conversation that the first message begins.
      const begins = !frame.thread && !frame.conversation;
      if (frame.console?.mode && !thread.available && !thread.note && !frame.conversation) {
        const note = !frame.marshal?.provider ? "No engine is your Marshal yet. The conversation begins as soon as one is signed in." : cap || view.say ? "" : closedReason(frame);
        if (note) thread = {...thread, note};
      }
      if (project) view.thread.update(thread, begins || !frame.console?.mode && !frame.conversation);
    } else {
      view.thread.lost();
    }
    // run/stop controls work, not an individual reply. A reply is stopped by
    // the provider's part, which only a conversation of the host has. The
    // messages that wait are drawn above this box, with their own buttons.
    const mine = view; // an answer can come when another conversation is shown
    const state = {mode: frame?.console?.mode, send: (cap || view.say) && view.send,
      reason: closedReason(frame), cleared: () => board.draft?.(mine.at, ""), keeps: view.at.slice(view.project.length),
      project: view.project, earlier: () => earlier(view.project),
      submitted: text => said.set(view.project, [...(said.get(view.project) || []), text].slice(-100))};
    if (!view.provider && frame?.conversation && board.provider && typeof createConsoleProvider === "function") {
      view.provider = createConsoleProvider(view.composer, board.provider, view.thread.sent);
    }
    if (frame?.act) dockSlot.setAttribute("data-takes-draft", "true");
    else dockSlot.removeAttribute("data-takes-draft");
    view.provider?.update(frame, state);
    if (board.composer) board.composer.update(frame, state);
    else view.composer.update(state);
    if (told.length) view.composer.say(told.join(" "));
    if (coming && coming.to === conversation) takeDraft(coming);
  }

  // The same box goes on as another conversation: its first message was kept, another
  // engine answers in it, or the page hears only now which one it is.
  function move(at) {
    const text = view.composer.text(), from = view.at;
    view.at = at;
    if (!view.known && text === view.read) { // nobody has written in it
      view.read = board.draft?.(at) || "";
      if (view.read !== text) view.composer.fill(view.read);
      return;
    }
    board.draft?.(from, "");
    if (text) board.draft?.(at, text);
  }

  return {update, delivered, dispose() {
    disposed = true;
    detach();
    dockSlot.removeEventListener("marshal-draft", takeDraft);
  }};
}
