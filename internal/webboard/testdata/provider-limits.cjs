const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

class Element {
  constructor(text = '') {
    this.textContent = text;
    this.children = [];
    this.hidden = false;
    this.attributes = {};
    this.classList = { contains: name => (this.className || '').split(' ').includes(name), toggle: (name, value) => { this[name] = value; } };
  }
  appendChild(child) { this.children.push(child); return child; }
  get firstChild() { return this.children[0]; }
  setAttribute(name, value) { this.attributes[name] = value; }
}
const header = new Element();
const others = {};
const start = Date.parse('2026-12-01T12:00:00Z');
let now = start;
const refreshNote = new Element();
let actions = 0;
const context = vm.createContext({
  boardNow: () => context.Date.now(),
  auth: () => ({}),
  setText: (id, value) => { assert.equal(id, 'team-refresh-note'); refreshNote.textContent = value; },
  boardFetch: async (url, opts) => {
    assert.equal(url, '/api/act');
    assert.equal(opts.body, '{"action":"refresh-limits"}');
    actions++;
    return { ok: true, json: async () => ({status: 'done', text: '~/.codex: throttled. Next read allowed Dec 1, 12:05.'}) };
  },
  Date: class extends Date { static now() { return now; } },
  $: id => id === 't-limits' || id === 'team-refresh-note' ? header : (others[id] ||= new Element()),
  clear: node => { node.children = []; return node; },
  changed: () => true,
  link: (_, text) => new Element(text),
  el: (_, className, text) => Object.assign(new Element(text), {className}),
  chip: (node, text) => { node.textContent = text; },
  when: iso => iso,
  toneClass: x => x,
  leftTone: () => '',
  newBar: (_, pct) => new Element('bar ' + pct),
  setBar: (bar, pct) => { bar.textContent = 'bar ' + pct; },
  cap: s => String(s || '').charAt(0).toUpperCase() + String(s || '').slice(1),
  document: { createTextNode: t => new Element(t) },
  kv: (list, label, value) => { list.appendChild(new Element(label)); list.appendChild(typeof value === 'string' ? new Element(value) : value); }
});
const js = fs.readFileSync('page/app.js', 'utf8');
vm.runInContext(js.slice(js.indexOf('  function webHint('), js.indexOf('  var taskTone')), context);
vm.runInContext(js.slice(js.indexOf('  // A window is named by its length'), js.indexOf('  function renderTeam(f)')), context);
const text = node => node.hidden ? '' : [node.textContent, ...node.children.map(text)].join(' ');
const at = seconds => new Date(start + seconds * 1000).toISOString();
assert.equal(context.percentLeftText(100 - 99.7), '0.3% left');
assert.equal(context.percentLeftText(0), '0% left');
assert.equal(context.percentLeftText(3), '3% left');
const nearReset = context.limitRows({rows: [{window: '5h', percentLeft: 0, resetsAt: at(115 * 60)}]}, 'codex');
context.tickLimits(start);
assert.match(text(nearReset), /0% left.*Resets in 2h$/);
const codex = {provider: 'codex', account: 'work', from: 'codex app-server', asOf: at(-1798), readAt: at(0), freshForSec: 1800, rows: [
  {label: 'Daily', percentLeft: 0, exactLeft: 0.9, resetsAt: at(4), durationSec: 86400},
  {label: 'Weekly', percentLeft: 27, exactLeft: 27.4, resetsAt: at(900)}
]};
const secondAccount = {provider: 'codex', account: 'personal', asOf: at(0), rows: [
  {label: 'Monthly', percentLeft: 3, exactLeft: 3.4, resetsAt: at(3000)}
]};
const opencode = {provider: 'opencode', rows: [{percentLeft: -1, source: 'no OpenCode Go limits'}]};
const claude = {provider: 'claude', rows: [{percentLeft: -1, source: 'sign in to Claude'}]};
const card = context.limitRows(codex, 'codex');
const facts = context.teamProviderFacts({provider: 'codex', facts: {installation: 'Yes', version: '1.2.3', signIn: 'No', verifiedAt: at(-1), verifiedTill: at(3)}}, [codex]);
context.renderHeaderLimits({limits: [codex, secondAccount, opencode, claude]});
assert.match(fs.readFileSync('page/index.html', 'utf8'), /<header[\s\S]*id="t-limits"[\s\S]*<\/header>/);
assert.match(text(card), /work.*codex app-server.*Daily.*0\.9% left.*bar 0\.9.*Resets in 4s.*updated 1798s ago.*Window 1d/);
assert.match(text(card), /Weekly.*27% left/);
assert.match(text(header), /codex work Daily 0\.9% left.*opencode no OpenCode Go limits/);
assert.match(text(facts), /Installed Yes · 1\.2\.3 Signed in No Limits readable Yes Verified Harness profile current/);
assert.match(text(context.limitRows(opencode, 'opencode')), /no OpenCode Go limits/);
assert.match(text(header), /claude sign in to Claude/);
assert.match(text(context.limitRows(claude, 'claude')), /sign in to Claude/);
const go = {...opencode, from: 'OpenCode Go', rows: [
  {window: '5h', percentLeft: 65, resetsAt: at(3600)},
  {window: 'weekly', percentLeft: 42, resetsAt: at(36000)}
]};
const goRows = context.limitRows(go, 'opencode');
context.tickLimits(start);
assert.match(text(goRows), /OpenCode Go.*65% left.*42% left/);

now += 2000;
context.tickLimits(now);
assert.match(text(card), /Stale.*Daily.*Resets in 2s.*updated 1800s ago/);
assert.match(text(header), /0\.9% left · Stale/);
assert.match(text(facts), /Limits readable Stale/);
now += 2000;
context.tickLimits(now);
assert.match(text(card), /Daily.*100% left.*bar 100.*not started/);
// Each Codex home has its own header cell (1b83cce3): the dispatch account's
// figure (the first here: neither is marked) stays its own, and the other
// account's window is shown in its own cell, never in the dispatch cell.
assert.match(text(header), /codex work Weekly 27% left/);
assert.match(text(header), /codex personal Monthly 3\.4% left/);
assert.doesNotMatch(text(header), /codex work[^·]*3\.4% left/);
assert.match(text(facts), /Harness profile expired/);

const failed = context.limitRows({...codex, asOf: at(0), err: 'Codex did not respond'}, 'codex');
context.tickLimits(start);
assert.match(text(failed), /Stale.*Limit read failed\. Codex did not respond.*0\.9% left/);
context.renderHeaderLimits({limits: [go]});
assert.match(text(header), /opencode 5h 65% · weekly 42% left/);
const legacy = context.limitRows({rows: [{window: '5h', percentLeft: 22, observedAt: at(-3), resetsAt: at(30)}]}, 'claude');
context.tickLimits(start);
assert.match(text(legacy), /5-hour window.*22% left.*Resets in 30s.*updated 3s ago/);

// The worker card keeps the dispatcher's tag and reason for a provider that
// is not usable: a sign-out or a missing CLI is never hidden.
const signedOut = context.teamWorkerCard({provider: 'agy', tag: 'not signed in', tagTone: 'warn', installed: true,
  reason: 'agy is not signed in: run agy once'},
  [{provider: 'agy', state: 'not signed in', reason: 'agy is not signed in: run agy once', rows: [{percentLeft: -1, source: 'not signed in'}]}]);
context.tickLimits(start);
assert.match(text(signedOut), /agy Worker.*Needs sign-in.*agy is not signed in: run agy once/);
const missing = context.teamWorkerCard({provider: 'opencode', tag: 'not installed', installed: false,
  reason: 'opencode is not installed: put its CLI on PATH, then press v'}, [{provider: 'opencode', state: 'not installed', rows: []}]);
context.tickLimits(start);
assert.match(text(missing), /opencode Worker.*Not installed.*put its CLI on PATH, then press v/);
// 0.9.3 "Providers check themselves when used": an unchecked provider is
// checked the first time a plan uses it, so its card asks nothing of you.
const unchecked = context.teamWorkerCard({provider: 'claude', tag: 'checked on first use', installed: true,
  reason: 'one model call, made by MARSHAL itself'}, [{provider: 'claude', state: 'unchecked', rows: []}]);
context.tickLimits(start);
assert.match(text(unchecked), /Checked when a plan first uses it/);
assert.doesNotMatch(text(unchecked), /\bv checks it|press v/);
const out = context.teamWorkerCard({provider: 'codex', tag: 'at limit', reason: 'codex has no quota left'},
  [{provider: 'codex', state: 'out', model: 'gpt-5.5', reason: 'codex has no quota left', rows: []}]);
assert.equal((text(out).match(/codex has no quota left/g) || []).length, 1, 'the reason is said once: ' + text(out));

// Every Codex home is its own account (0.9.0 "The Web lists every Codex
// account, as the terminal does"): the header has one cell per account, the
// dispatch account first and marked in use, each with its own title; the
// Team card shows the dispatch account first.
now = start;
const homeA = {provider: 'codex', account: '~/.codex-2', label: '~/.codex-2', plan: 'Team', email: 'dev…@example.com', asOf: at(0), rows: [
  {label: '5h', percentLeft: 12, exactLeft: 12, resetsAt: at(600)}
]};
const homeMain = {provider: 'codex', label: '~/.codex', plan: 'Plus', email: 'd…@example.com', dispatch: true, state: 'usable', asOf: at(0), rows: [
  {label: '5h', percentLeft: 42, exactLeft: 42, resetsAt: at(600)}
]};
context.renderHeaderLimits({limits: [homeA, homeMain]});
assert.match(text(header), /codex ~\/\.codex \(in use\) Plus 5h 42% left.*codex ~\/\.codex-2 Team 5h 12% left/);
const titles = header.children.map(cell => cell.title);
assert.equal(titles.length, 2, 'one cell per account: ' + titles);
assert.match(titles[0], /^~\/\.codex · Plus · 5h · 42% left/);
assert.match(titles[1], /^~\/\.codex-2 · Team · 5h · 12% left/);
const title = titles.join('\n');
assert.match(text(context.limitRows(homeA, 'codex')), /~\/\.codex-2 · Team/);
const team = context.teamWorkerCard({provider: 'codex', tag: 'ready'}, [homeA, homeMain]);
context.tickLimits(start);
assert.match(text(team), /Usable.*~\/\.codex \(in use\) · Plus.*42% left.*~\/\.codex-2 · Team.*12% left/);
assert.doesNotMatch(text(team) + title, /@example\.com/);

context.renderHeaderLimits({limits: [{...homeMain, rows: []}]});
assert.match(text(header), /codex ~\/\.codex \(in use\) Plus/);
// Somebody with one account reads the engine's name and nothing about folders.
const onlyHome = {...homeMain, label: '', account: 'default', onlyAccount: true};
context.renderHeaderLimits({limits: [onlyHome]});
const onlyTeam = context.teamWorkerCard({provider: 'codex', tag: 'ready'}, [onlyHome]);
const onlyClaude = context.limitRows({provider: 'claude', account: 'default', onlyAccount: true, rows: []}, 'claude');
context.tickLimits(start);
assert.match(text(header), /codex Plus 5h 42% left/);
assert.match(text(onlyTeam), /42% left/);
for (const shown of [text(header), header.children[0].title, text(onlyTeam), text(onlyClaude)]) {
  assert.doesNotMatch(shown, /default|\.codex|in use/, 'one account is named: ' + shown);
}

// The planner runs Gemini even when this account's other family is spent.
const agy = {provider: 'agy', dispatch: true, state: 'usable', model: 'gemini-4-neon', asOf: at(0), rows: [
  {label: 'Claude and GPT weekly', percentLeft: 0, resetsAt: at(600), otherModel: true},
  {label: 'Gemini weekly', percentLeft: 69, resetsAt: at(600), drives: true}
]};
context.renderHeaderLimits({limits: [agy]});
assert.match(text(header), /agy Gemini weekly 69% left/);
assert.doesNotMatch(text(header), /0% left/);
const agyTeam = context.teamWorkerCard({provider: 'agy', tag: 'in use'}, [agy]);
context.tickLimits(start);
assert.match(text(agyTeam), /Gemini weekly.*69% left/);
assert.doesNotMatch(text(agyTeam).split('Details')[0], /0% left/, 'the spent family is not on the card face');

// "Limits readable" is about the account workers run with: an extra home's
// fresh figures or failed read never speaks for it.
const unread = {provider: 'codex', label: '~/.codex', dispatch: true, rows: [{percentLeft: -1, source: 'not checked'}]};
const readable = context.teamProviderFacts({provider: 'codex'}, [homeA, unread]);
context.tickLimits(start);
assert.match(text(readable), /Limits readable Unknown/);
const extraFailed = context.teamProviderFacts({provider: 'codex'}, [{...homeA, rows: [], err: 'Codex did not respond'}, unread]);
context.tickLimits(start);
assert.match(text(extraFailed), /Limits readable Unknown/);
const dispatchFailed = context.teamProviderFacts({provider: 'codex'}, [homeA, {...unread, err: 'Codex did not respond'}]);
context.tickLimits(start);
assert.match(text(dispatchFailed), /Limits readable Read failed/);

vm.runInContext(js.slice(js.indexOf('  var teamLimitsAsked'), js.indexOf('  function render(f, ')), context);
context.refreshLimits(true).then(() => {
  assert.equal(actions, 1);
  assert.match(refreshNote.textContent, /~\/.codex: throttled\. Next read allowed Dec 1, 12:05/);
}).catch(err => { console.error(err); process.exitCode = 1; });
