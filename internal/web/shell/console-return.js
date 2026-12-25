// One visit ends when this tab is hidden. Activity may keep arriving until
// the next visit, so the last frame received and the last one seen differ.
import {notifyActivity} from "./console-attention.js";

const byID = id => document.getElementById(id);
const summary = byID("console-return"), news = byID("console-news");
const inbox = byID("console-inbox");
let latest, visit, storageKey, version;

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

// Everything that waits for the user, as the list on the first page has it.
const allWaiting = frame => (frame.console?.attention ? 1 : 0) + (frame.waits || []).length;
const waitWords = n => n + (n === 1 ? " thing waits" : " things wait") + " for you";

// What holds a worker up: the question of the open conversation and those of other places.
const waitingCount = frame => (frame.console?.attention ? 1 : 0) + (frame.waits || []).filter(w => w.blocks).length;

inbox.onclick = () => {
  const views = byID("console-views").querySelectorAll("button");
  Array.from(views).find(b => b.textContent === "Chat")?.click();
  const card = byID("console-attention").querySelector(".ca-card") || byID("console-waits").querySelector("button");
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

// What came to its end by itself, and what the journal calls an error. The end
// of a job is told by the job: its line in the journal is not a second one.
const told = ["plan", "build", "review", "map", "design", "check"];
function snapshot(frame) {
  const rows = [];
  for (const e of frame.ended || []) rows.push({key: fingerprint([e.kind, e.id, e.at].join("|")), at: Date.parse(e.at), state: e.state, kind: e.kind});
  for (const e of frame.activity || []) {
    if (e.tone === "bad" && !told.includes(e.kind)) rows.push({key: fingerprint([e.at, e.kind, e.text].join("|")), at: Date.parse(e.last || e.at), state: "error", kind: e.kind});
  }
  return {at: Date.parse(frame.now), waiting: waitingCount(frame), all: allWaiting(frame), asks: (frame.waits || []).filter(w => w.blocks).map(w => fingerprint([w.place, w.id, w.text].join("|"))),
    rows: rows.filter(r => Number.isFinite(r.at))};
}

const fresh = (row, before) => Number.isFinite(before?.at) && row.at >= before.at && !before.rows.some(old => old.key === row.key);

function count(rows, state, kinds, one, many) {
  const n = rows.filter(r => r.state === state && kinds.includes(r.kind)).length;
  return n ? n + " " + (n === 1 ? one : many) + (state === "done" ? " finished" : " failed") : "";
}

function revisit() {
  if (!latest || document.hidden) return;
  if (visit) {
    summary.hidden = true;
    const since = latest.rows.filter(row => fresh(row, visit)), n = latest.all, parts = [];
    for (const state of ["done", "failed"]) {
      parts.push(count(since, state, ["reply"], "reply", "replies"), count(since, state, ["build"], "task", "tasks"), count(since, state, ["plan"], "plan", "plans"), count(since, state, ["review"], "review", "reviews"), count(since, state, ["design"], "design", "designs"), count(since, state, ["check"], "run of the tests", "runs of the tests"));
    }
    const errors = since.filter(r => r.state === "error").length;
    parts.push(errors && errors + (errors === 1 ? " error" : " errors"), n && waitWords(n));
    const words = parts.filter(Boolean);
    // What only waits is no news: the page shows it, with its buttons.
    if (words.length > (n ? 1 : 0)) {
      summary.querySelector("span").textContent = "While you were away: " + words.join(", ") + ".";
      summary.hidden = false;
    }
  }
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
    summary.hidden = true;
    visit = read(key);
    if (!Array.isArray(visit?.rows)) visit = null;
  }
  release(frame.top.version, typeof frame.top.releaseNote === "string" ? frame.top.releaseNote.trim() : "");
  inbox.hidden = !next.waiting;
  inbox.querySelector("span").textContent = next.waiting || "";

  if (document.hidden && latest) {
    const now = next.rows.filter(row => fresh(row, latest)), places = {reply: "chat", build: "tasks", plan: "tasks", review: "reviews", design: "tasks", check: "tasks"};
    const words = {reply: "A reply", build: "A task", plan: "A plan", review: "A review", design: "A design", check: "A run of the tests"};
    for (const row of now) {
      if (row.state === "done") notifyActivity("done", key + row.key, (words[row.kind] || "Work") + " is finished.", places[row.kind]);
      else notifyActivity("error", key + row.key, row.state === "failed" ? (words[row.kind] || "Work") + " failed." : "An error was reported. See Activity.", places[row.kind]);
    }
    next.asks.forEach((ask, i) => {
      if (!latest.asks?.includes(ask)) notifyActivity("decision", key + ask, "A question waits for your answer.", frame.waits.filter(w => w.blocks)[i].place);
    });
  }
  latest = next;
  // What waited is told once; when it no longer does, the line goes.
  if (!summary.hidden && /things? waits? for you/.test(summary.querySelector("span").textContent)) {
    const text = summary.querySelector("span"), rest = text.textContent.replace(/(, )?\d+ things? waits? for you/,
      (_, comma) => next.all ? (comma || "") + waitWords(next.all) : "");
    if (/: \.$/.test(rest)) summary.hidden = true;
    else if (rest !== text.textContent) text.textContent = rest;
  }
  if (!document.hidden) revisit();
  else if (!visit) visit = latest;
}
