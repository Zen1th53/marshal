// The Console shell owns both slots and passes the Board controller helpers.
// Call update(frame) on render, update(null) on disconnect and dispose() on
// teardown. A rotated command token does not identify a new chat launch.
function mountConsoleConversation(historySlot, dockSlot, board) {
  "use strict";
  let view, disposed = false;

  function detach() {
    if (!view) return;
    const old = view;
    view = null;
    old.cancelPreview?.();
    old.cancelCheck?.();
    if (board.composer) board.composer.dispose();
    else old.composer.update({});
    old.thread.dispose();
    old.thread.element.remove();
    old.composer.element.remove();
  }

  function create(project) {
    const thread = createConsoleThread(), composer = createConsoleComposer();
    historySlot.append(thread.element);
    dockSlot.append(composer.element);
    board.composer?.mount(composer);
    const panel = document.createElement("div");
    panel.className = "command-confirm";
    const input = composer.element.querySelector("textarea");
    const session = {project, thread, composer, send};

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
          return {accepted, replies, message: accepted && receipt.code === "queued_for_chat" ?
            "Queued for chat." : board.receiptMessage({status: receipt.status})};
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
      return {message: "Check the previous action on the Board."};
    }

    async function send(draft) {
      if (view !== session || !session.cap || sessionStorage.getItem(board.settingSubmitted)) {
        return {message: "Check the previous action on the Board."};
      }
      const body = board.newWorkRequest(session.cap, {text: draft.trim()});
      const current = () => view === session && session.cap && body.projectId === project &&
        input.value === draft && board.commandCapability(body) && !sessionStorage.getItem(board.settingSubmitted);
      if (!current()) return;
      let cancelled = false;
      session.cancelPreview = () => { cancelled = true; };
      try {
        await board.refresh();
        if (cancelled || !current()) return;
        const preview = await board.settingPost({...body, preview: true});
        if (cancelled || !current() || preview?.status !== "preview" || !preview.confirmation) return;
        body.confirmation = preview.confirmation;
        const confirmed = await new Promise(resolve => {
          session.cancelPreview = () => resolve(false);
          panel.replaceChildren(board.commandQuestion(body), button("Confirm", () => resolve(true)),
            button("Cancel", () => resolve(false)));
          composer.element.append(panel);
        });
        closePanel();
        if (!confirmed || !current()) return {message: "Message not sent."};
        session.cancelPreview = () => { cancelled = true; };
        // Preview spent its token. Revalidate the same binding after refresh.
        await board.refresh();
        if (cancelled || !current()) return {message: "Message not sent."};
        board.rememberSetting(body);
        sessionStorage.setItem(board.settingSubmitted, body.requestId);
        session.cancelPreview = null;
        // The message leaves the page here, so its reply is timed from here.
        const withdraw = thread.sent(draft);
        let receipt = await board.settingPost(body).catch(() => null);
        if (receipt?.requestId !== body.requestId && owns(body)) {
          receipt = await board.settingReceipt(body).catch(() => null);
        }
        const result = await reconcile(body, receipt);
        if (!result.replies) withdraw();
        return result;
      } finally {
        session.cancelPreview = null;
      }
    }

    // Never confirm an older preview against an edited textarea.
    input.addEventListener("input", () => session.cancelPreview?.());
    input.addEventListener("compositionstart", () => session.cancelPreview?.());
    return session;
  }

  function update(frame) {
    if (disposed) return;
    const project = frame?.settingsActions?.projectId;
    const cap = project && board.composerCapabilities(frame).find(c =>
      c.op === "run/chat.send" && c.token && c.attemptId && c.runId && c.runId === c.target.id);
    const launch = cap && JSON.stringify([cap.runId, cap.attemptId]);
    if (view && project && (view.project !== project || (launch && view.launch && view.launch !== launch))) detach();
    if (!view && project) view = create(project);
    if (!view) return;
    if (launch) view.launch = launch;
    view.cap = cap;
    if (!cap) view.cancelPreview?.();
    if (frame) {
      view.thread.element.hidden = view.composer.element.hidden = !project;
      if (project) view.thread.update(frame.thread || {available: false});
    } else {
      view.thread.lost();
    }
    // run/stop controls work, not an individual reply. There is no queue
    // mutation capability. Streaming and queued turns come from Thread only.
    const state = {mode: frame?.console?.mode, send: cap && view.send};
    if (board.composer) board.composer.update(frame, state);
    else view.composer.update(state);
  }

  return {update, dispose() { disposed = true; detach(); }};
}
