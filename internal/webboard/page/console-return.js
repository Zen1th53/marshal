// One visit ends when this tab is hidden. Activity may keep arriving until
// the next visit, so the last frame received and the last one seen differ.
import {notifyActivity} from "./console-attention.js";

const byID = id => document.getElementById(id);
const summary = byID("console-return"), news = byID("console-news");
const inbox = byID("console-inbox");
let latest, visit, storageKey, version;
const failures = new Set();

function read(key) {
  try { return JSON.parse(localStorage.getItem(key)); } catch { return null; }
}
function save(key, value) {
  try { localStorage.setItem(key, JSON.stringify(value)); } catch { /* This tab still works. */ }
}

// The bar stands only with something to say: a version without words of what
// is new in it shows nothing.
function release(value, words) {
  if (!value || value + words === version) return;
  version = value + words;
  const key = "marshal-news-" + value;
  news.hidden = value === "dev" || !words || read(key) === true;
  if (news.hidden) return;
  const title = news.querySelector("strong");
  title.textContent = "New in " + value.replace(/^v/, "") + ":";
  const text = document.createElement("span");
  text.textContent = " " + words;
  news.querySelector("span").replaceChildren(title, text);
  news.querySelector("button").onclick = () => {
    news.hidden = true;
    save(key, true);
  };
}

function waitingCount(frame) {
  const attention = frame.console?.attention;
  if (Number.isInteger(attention?.remaining)) return attention.remaining + 1;
  // The Board omits remaining when requests may overlap.
  return attention ? null : frame.inbox?.count;
}

inbox.onclick = () => {
  const views = byID("console-views").querySelectorAll("button");
  Array.from(views).find(b => b.textContent === "Chat")?.click();
  const card = byID("console-attention").querySelector(".ca-card");
  // Without a card what waits is said above the message box.
  if (card) card.focus();
  else byID("console-lead").focus();
};
summary.querySelector("button").onclick = () => { summary.hidden = true; };

// Keep only a fingerprint in storage, never activity text or a task name.
// Frame times have second precision, so tie-break with the row itself.
function fingerprint(text) {
  let hash = 0;
  for (const ch of text) hash = Math.imul(31, hash) + ch.codePointAt(0) | 0;
  return hash.toString(36);
}

function snapshot(frame) {
  const rows = [];
  for (const e of frame.activity || []) {
    const match = /^(\S+)(?: build failed:|: check failed:| does not compile:)/.exec(e.text);
    const task = match && frame.tasks?.find(t => t.id === match[1]);
    if (!task && e.kind !== "merge" && e.kind !== "error") continue;
    const at = Date.parse(e.last || e.at);
    if (!Number.isFinite(at)) continue;
    const key = fingerprint([at, e.kind, e.text, e.count].join("|"));
    // Only a task's build failure is a failed task. A general error or a
    // paused run still merits an error notice.
    rows.push({key, at, kind: task ? "error" : e.kind, task: task && fingerprint(task.id)});
  }
  const failed = (frame.tasks || []).filter(t => t.state === "waiting" &&
    (t.note === "check failed · your call" || t.note === "does not compile · your call")).map(t => fingerprint(t.id));
  return {at: Date.parse(frame.now), failed, done: frame.console?.status?.tasks?.done ?? frame.plan?.done,
    waiting: waitingCount(frame), rows};
}

function fresh(row, before) {
  return Number.isFinite(before?.at) && row.at >= before.at &&
    !before.rows.some(old => old.key === row.key);
}

function revisit() {
  if (!latest || document.hidden) return;
  if (visit) {
    summary.hidden = true;
    const done = latest.done - visit.done, n = latest.waiting, parts = [];
    if (done > 0) parts.push(done + (done === 1 ? " task finished" : " tasks finished"));
    if (failures.size) parts.push(failures.size + (failures.size === 1 ? " task failed" : " tasks failed"));
    if (n) parts.push(n + (n === 1 ? " decision waits" : " decisions wait"));
    if (parts.length) {
      summary.querySelector("span").textContent = "While you were away: " + parts.join(", ") + ".";
      summary.hidden = false;
    }
  }
  failures.clear();
  visit = null;
  save(storageKey, latest);
}

document.addEventListener("visibilitychange", () => {
  if (document.hidden) visit = latest;
  else revisit();
});

// Called only with accepted frames. A first frame establishes a baseline
// for notifications, even when the tab starts in the background.
export function update(frame) {
  const next = snapshot(frame);
  const key = "marshal-visit-" + fingerprint(JSON.stringify([frame.top.project, frame.currentRunId || frame.top.run]));
  if (storageKey !== key) {
    storageKey = key;
    latest = null;
    failures.clear();
    summary.hidden = true;
    visit = read(key);
    if (!Array.isArray(visit?.rows)) visit = null;
  }
  release(frame.top.version, typeof frame.top.releaseNote === "string" ? frame.top.releaseNote.trim() : "");
  inbox.hidden = !next.waiting;
  inbox.querySelector("span").textContent = next.waiting || "";

  const notices = new Map();
  for (const task of next.failed) {
    if (visit && !visit.failed?.includes(task)) failures.add(task);
    if (document.hidden && latest && !latest.failed.includes(task)) notices.set("error", task);
  }
  for (const row of next.rows) {
    if (row.task && fresh(row, visit)) failures.add(row.task);
    if (document.hidden && fresh(row, latest)) notices.set(row.kind, row.key);
  }
  for (const [kind, id] of notices) {
    const done = kind === "merge";
    notifyActivity(done ? "done" : "error", key + id, done ? "Work finished." : "An error was reported. See Activity.");
  }
  latest = next;
  // What waited is told once; when it no longer does, the line goes.
  if (!summary.hidden && /decisions? waits?/.test(summary.querySelector("span").textContent)) {
    const text = summary.querySelector("span"), rest = text.textContent.replace(/(, )?\d+ decisions? waits?/,
      (_, comma) => next.waiting ? (comma || "") + next.waiting + (next.waiting === 1 ? " decision waits" : " decisions wait") : "");
    if (/: \.$/.test(rest)) summary.hidden = true;
    else if (rest !== text.textContent) text.textContent = rest;
  }
  if (!document.hidden) revisit();
  else if (!visit) visit = latest;
}
