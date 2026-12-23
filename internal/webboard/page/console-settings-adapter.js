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
// A refusal names its cause from what the server publishes: the row's lock,
// the settings revision, or the row's own help with the allowed range.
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

const dotsKey = "console-display";

// The server has one code, and one sentence, for a stale, a locked and an
// invalid value; the frame tells them apart.
const unexplained = new Set(["stale_or_locked", "writer_refused"]);

// allowedRange reads "(1 to 1440 minutes)" from a setting's help.
function allowedRange(help) {
  const found = /\((\d+) to (\d+)( [a-z]+)?\)/.exec(help || "");
  return found && {low: Number(found[1]), high: Number(found[2]), text: found[1] + " to " + found[2] + (found[3] || "")};
}

function outside(range, value) {
  const text = String(value).trim().replace(/m$/i, "").trim().toLowerCase();
  if (text === "" || text === "default") return false;
  return !/^[+-]?\d+$/.test(text) || Number(text) < range.low || Number(text) > range.high;
}

function waiting(receipt) {
  return receipt?.status === "queued" || receipt?.status === "applying";
}

export function mountConsoleSettingsAdapter(root, host) {
  let frame = null, disposed = false, unresolved = null, timer = null, stopWaiting = null;
  // key → {value, revision, at}: changes the server applied that its frames
  // do not carry yet.
  const applied = new Map();

  // Rows keep the server's lock; only its wording comes from the Board's own
  // settingLockText (for the work mode: it changes between goals).
  function rows(source) {
    const merged = (host.mergeChoiceRows ? host.mergeChoiceRows(source) : source).map(row => {
      const saved = applied.get(row.key);
      if (!saved) return row;
      // What runs now stays the server's to say; only the choice is known.
      return {...row, value: saved.value, next: row.effectiveWords ? row.next : saved.value};
    });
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

  function settingsRevision(key) {
    return key === dotsKey ? frame?.settingsActions?.console?.revision : frame?.settings?.revision;
  }

  // Marked once here, so a frame older than the receipt cannot bring the
  // previous value back; a frame at that revision ends it.
  function dropApplied() {
    for (const [key, saved] of applied) {
      if (settingsRevision(key) >= saved.revision || Date.now() - saved.at > 30000) applied.delete(key);
    }
  }

  function shown() {
    const saved = applied.get(dotsKey);
    if (!saved) return frame;
    const actions = frame.settingsActions;
    return actions?.console ? {...frame, settingsActions: {...actions,
      console: {...actions.console, revision: saved.revision, preference: saved.value}}} : frame;
  }

  function rowOf(key) {
    return rows(frame?.settings?.rows || []).find(row => row.key === key);
  }

  // refusal returns the true sentence for a change the server did not take,
  // or "" when the frame does not tell. revision is the one it was based on.
  function refusal(key, value, revision) {
    if (key === dotsKey) return "";
    const row = rowOf(key);
    if (!row) return "";
    const label = host.settingMeta?.(row)?.label || key;
    if (row.lockedReason) return "Not saved: " + label + " is locked. " + row.lockedReason;
    const range = allowedRange(row.help);
    if (range && outside(range, value)) {
      return "Marshal did not accept “" + value + "” for " + label + ". The allowed range is " + range.text + ".";
    }
    if (settingsRevision(key) !== revision) {
      return "Not saved: settings changed elsewhere first. " + label + " is now " +
        (row.value || row.effective || "unknown") + ". Check it and apply again.";
    }
    return "";
  }

  // The frame can trail the refusal: read on for a moment before settling
  // for the plain fact that the value was refused.
  async function explain(key, value, revision) {
    for (let tries = 0; ; tries++) {
      if (!disposed) await host.refresh();
      open();
      const reason = refusal(key, value, revision);
      if (reason) return reason;
      if (tries === 2 || key === dotsKey) break;
      await pause();
      open();
    }
    const row = rowOf(key);
    if (!row) return "";
    const label = host.settingMeta?.(row)?.label || key;
    return "Marshal did not accept “" + value + "” for " + label + ". It is still " +
      (row.value || row.effective || "unknown") + ". " + (row.help || "");
  }

  function open() {
    if (disposed) throw new Error("Settings closed.");
  }

  function settle(body) {
    if (unresolved === body) unresolved = null;
    host.forget?.(body);
  }

  function settingName(body) {
    const key = body.payload?.key, row = rowOf(key);
    return key === dotsKey ? "Backdrop" : row && host.settingMeta?.(row)?.label || key;
  }

  // The server names a setting by its key. The page says its name.
  function named(key, text) {
    const row = key !== dotsKey && rowOf(key), label = row && host.settingMeta?.(row)?.label;
    return label && text ? text.replaceAll(key, label) : text;
  }

  // check reads the settings again and returns the value a row has now.
  async function check(key) {
    await host.refresh();
    return rowOf(key)?.value;
  }

  // An earlier change with an unknown outcome is answered before a new one,
  // also when it was sent before this visit to Settings.
  async function checkUnresolved() {
    const body = unresolved || host.saved?.();
    if (!body) return;
    if (host.interrupted && body.target?.kind === "setting" && body.projectId !== frame?.settingsActions?.projectId) {
      // Only its own project can answer. The page keeps it for the next visit there.
      host.interrupted(body, {status: "interrupted", result: "It is not known whether the change of " + settingName(body) + " was made."});
      settle(body);
      return;
    }
    let receipt;
    try { receipt = await host.receipt(body); } catch { throw new Error(unknownOutcome); }
    if (waiting(receipt)) throw new Error(message(receipt));
    if (!receipt && body.target?.kind !== "setting") {
      // The classic page offers to repeat or check it; it is not ours to drop.
      throw new Error("An earlier action has no outcome yet. Open All settings to finish it.");
    }
    if (receipt?.status === "interrupted") host.interrupted?.(body, receipt);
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
    const key = capability.target.id;
    capability = await caughtUp(capability, projectId);
    const body = {action: "cmd", requestId: newRequestId(), target: capability.target,
      op: capability.op, projectId, revision: capability.revision,
      payload: {key, value}};
    const base = key === dotsKey ? null : capability.revision;
    let preview;
    try {
      preview = await host.post({...body, preview: true, confirmation: undefined}, capability.token);
    } catch (error) {
      // settingPost uses a plain Error for a refusal. A failed fetch or
      // unreadable response has no server message and no pending commit.
      if (error?.name !== "Error") throw new Error("The Board is not answering.");
      await host.refresh();
      open();
      throw new Error(refusal(key, value, base) || named(key, error.message));
    }
    body.confirmation = preview.confirmation;
    open();
    await host.refresh();
    open();
    const fresh = currentCapability(body, projectId);
    if (!fresh) {
      throw new Error(refusal(key, value, base) || "This setting changed. Check the current value before trying again.");
    }
    host.remember?.(body);
    unresolved = body;
    const receipt = await follow(body, await commit(body, fresh.token));
    if (receipt.status === "interrupted") host.interrupted?.(body, receipt);
    settle(body);
    if (receipt.status === "refused" && unexplained.has(receipt.code)) {
      return {...receipt, result: await explain(key, value, base) || named(key, message(receipt))};
    }
    if (receipt.status === "applied" && receipt.revision && !disposed) {
      applied.set(key, {value: key === dotsKey ? JSON.parse(value).preference : value,
        revision: receipt.revision, at: Date.now()});
    }
    if (!disposed) {
      await host.refresh();
      paint();
    }
    return {...receipt, result: named(key, message(receipt))};
  }

  // A second change right after a saved one waits for the frame that carries
  // the first: this tab's own save is not somebody else's.
  async function caughtUp(capability, projectId) {
    const own = [...applied.values()].map(saved => saved.revision);
    if (!own.length) return capability;
    for (let tries = 0; applied.size && tries < 10; tries++) {
      if (tries) await pause();
      await host.refresh();
      open();
    }
    const next = (frame?.settingsActions?.capabilities || []).find(c => c.token && c.op === capability.op &&
      c.target?.kind === capability.target.kind && c.target?.id === capability.target.id);
    return next && frame.settingsActions.projectId === projectId && (own.includes(next.revision) || next.revision === capability.revision) ? next : capability;
  }

  function paint() {
    if (disposed || !frame) return;
    dropApplied();
    view.update(shown());
  }

  const view = mountConsoleSettings(root, {
    mergeChoiceRows: rows,
    settingMeta: host.settingMeta,
    docsURL: host.docsURL,
    editStatus: host.editStatus,
    evidence: host.evidence,
    claudeLimitsKey: host.claudeLimitsKey,
    submit, check
  });

  return {
    update(next) {
      // A frame without settings (disconnected, older server) leaves the
      // last one in place; the server's next frame replaces it.
      if (disposed || !next || typeof next !== "object" || !next.settings) return;
      if (frame?.settingsActions && next.settingsActions &&
          frame.settingsActions.projectId !== next.settingsActions.projectId) applied.clear();
      frame = next;
      paint();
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
