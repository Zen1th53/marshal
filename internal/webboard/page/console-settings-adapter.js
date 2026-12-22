// Console Settings adapter. It binds the Settings component to the Board's
// settings frame and to the Board's existing command flow, and adds no rule
// of its own: every value goes to the server unchanged and the server's
// answer is what the page shows.
//
// The shell mounts it once per Settings visit, calls update(frame) on every
// Board frame (also the one a refresh() fetched) and dispose() when the route
// is left. The host supplies the Board's existing functions:
//   post(body, token)   settingPost: one POST /api/act, throws the server text
//   receipt(body)       settingReceipt: GET /api/act/receipts/<requestId>
//   refresh()           refresh: fetch the next frame; update(frame) runs first
//   mergeChoiceRows, settingMeta, lockText (settingLockText), receiptMessage
//   remember(body), forget(body)   the Board's reload recovery; remember
//                       throws when another change is still unresolved, and
//                       then nothing is sent
//   saved()             the remembered body or null (savedSetting), so a change
//                       left behind by an earlier visit is settled too
//   docsURL, editStatus, evidence, claudeLimitsKey   optional pass-through
// A change runs the same steps as the classic page: preview, confirmation,
// a fresh token from the next frame, commit, then the receipt. A change whose
// outcome is unknown stays remembered, and is looked up before another one.
import {mountConsoleSettings} from "./console-settings.js";

function newRequestId() {
  const bytes = new Uint8Array(16);
  globalThis.crypto.getRandomValues(bytes);
  return Array.from(bytes, b => b.toString(16).padStart(2, "0")).join("");
}

function sameCapability(a, b) {
  return a.op === b.op && a.target?.kind === b.target?.kind &&
    a.target?.id === b.target?.id && a.revision === b.revision;
}

const unknownOutcome = "The outcome of this change is unknown. Try again to check it first.";

function waiting(receipt) {
  return receipt?.status === "queued" || receipt?.status === "applying";
}

export function mountConsoleSettingsAdapter(root, host) {
  let frame = null, disposed = false, unresolved = null, timer = null, stopWaiting = null;

  // Rows keep the server's lock; only its wording comes from the Board's own
  // settingLockText (for the work mode: it changes between goals).
  function rows(source) {
    const merged = host.mergeChoiceRows ? host.mergeChoiceRows(source) : source;
    if (!host.lockText) return merged;
    return merged.map(row => row.lockedReason ?
      {...row, lockedReason: host.lockText(row, row.lockedReason)} : row);
  }

  function currentCapability(probe, projectId) {
    const actions = frame?.settingsActions;
    if (!actions || actions.projectId !== projectId) return null;
    return (actions.capabilities || []).find(c => c.token && sameCapability(c, probe)) || null;
  }

  function message(receipt) {
    return host.receiptMessage ? host.receiptMessage(receipt) : receipt.result;
  }

  function open() {
    if (disposed) throw new Error("Settings closed.");
  }

  function settle(body) {
    if (unresolved === body) unresolved = null;
    host.forget?.(body);
  }

  // An earlier change with an unknown outcome is answered before a new one,
  // also when it was sent before this visit to Settings.
  async function checkUnresolved() {
    const body = unresolved || host.saved?.();
    if (!body) return;
    let receipt;
    try { receipt = await host.receipt(body); } catch { throw new Error(unknownOutcome); }
    if (waiting(receipt)) throw new Error(message(receipt));
    if (!receipt && body.target?.kind !== "setting") {
      // The classic page offers to repeat or check it; it is not ours to drop.
      throw new Error("An earlier action has no outcome yet. Open All settings to finish it.");
    }
    settle(body);
    if (!receipt) return; // This project's server never took it.
    if (!disposed) await host.refresh();
    throw new Error("Previous change: " + message(receipt) + " Check the current value before trying again.");
  }

  function pause() {
    return new Promise((resolve, reject) => {
      stopWaiting = () => reject(new Error("Settings closed."));
      timer = setTimeout(resolve, 1000);
    });
  }

  // The server took the change but has not finished it: read its receipt
  // until it has, like the classic page. Leaving Settings or the project
  // stops the reads; the change stays remembered.
  async function follow(body, receipt) {
    while (waiting(receipt)) {
      open();
      await pause();
      if (frame?.settingsActions && frame.settingsActions.projectId !== body.projectId) throw new Error(unknownOutcome);
      try {
        receipt = await host.receipt(body) || receipt;
      } catch (error) {
        if (error?.status === 401 || error?.status === 409) throw new Error(unknownOutcome);
      }
    }
    return receipt;
  }

  async function commit(body, token) {
    try {
      return await host.post(body, token);
    } catch (error) {
      // The answer may be lost after the server took the request.
      let receipt;
      try { receipt = await host.receipt(body); } catch { throw new Error(unknownOutcome); }
      if (receipt) return receipt;
      // settingPost throws a plain Error only for an answer from the server.
      if (error?.name !== "Error") throw new Error(unknownOutcome);
      settle(body);
      throw error;
    }
  }

  async function submit(capability, value, projectId) {
    open();
    await checkUnresolved();
    open();
    if (frame?.settingsActions?.projectId !== projectId) {
      throw new Error("The project changed. Check Settings again.");
    }
    const body = {action: "cmd", requestId: newRequestId(), target: capability.target,
      op: capability.op, projectId, revision: capability.revision,
      payload: {key: capability.target.id, value}};
    let preview;
    try {
      preview = await host.post({...body, preview: true, confirmation: undefined}, capability.token);
    } catch (error) {
      // settingPost uses a plain Error for a refusal. A failed fetch or
      // unreadable response has no server message and no pending commit.
      if (error?.name === "Error") throw error;
      throw new Error("The Board is not answering.");
    }
    body.confirmation = preview.confirmation;
    open();
    await host.refresh();
    open();
    const fresh = currentCapability(body, projectId);
    if (!fresh) throw new Error("This setting changed. Check the current value before trying again.");
    host.remember?.(body);
    unresolved = body;
    const receipt = await follow(body, await commit(body, fresh.token));
    settle(body);
    if (!disposed) await host.refresh();
    return {...receipt, result: message(receipt)};
  }

  const view = mountConsoleSettings(root, {
    mergeChoiceRows: rows,
    settingMeta: host.settingMeta,
    docsURL: host.docsURL,
    editStatus: host.editStatus,
    evidence: host.evidence,
    claudeLimitsKey: host.claudeLimitsKey,
    submit
  });

  return {
    update(next) {
      // A frame without settings (disconnected, older server) leaves the
      // last one in place; the server's next frame replaces it.
      if (disposed || !next || typeof next !== "object" || !next.settings) return;
      frame = next;
      view.update(next);
    },
    dispose() {
      if (disposed) return;
      disposed = true;
      frame = null;
      clearTimeout(timer);
      stopWaiting?.();
      view.destroy();
    }
  };
}
