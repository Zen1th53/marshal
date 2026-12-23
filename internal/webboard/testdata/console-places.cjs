// Memory, Activity, Team and Report, mounted from their own files in a small page.
const assert = require('node:assert/strict');
const test = require('node:test');
const fs = require('node:fs');

class Node {
  constructor(tag) {
    Object.assign(this, {tag, nodes: [], attrs: {}, dataset: {}, parentNode: null, hidden: false, disabled: false, value: '', onclick: null, handlers: {}});
    this.style = {setProperty() {}};
    this.classList = {
      add: c => { this.className = [...new Set([...this.names(), c])].join(' '); },
      contains: c => this.names().includes(c)
    };
  }
  names() { return (this.attrs.class || '').split(' ').filter(Boolean); }
  get className() { return this.attrs.class || ''; }
  set className(v) { this.attrs.class = v; }
  get children() { return this.nodes.filter(n => n instanceof Node); }
  get firstChild() { return this.nodes[0] || null; }
  get lastChild() { return this.nodes.at(-1) || null; }
  get firstElementChild() { return this.children[0] || null; }
  get nextElementSibling() { const all = this.parentNode?.children || []; return all[all.indexOf(this) + 1] || null; }
  get isConnected() { return this === slot || !!this.parentNode?.isConnected; }
  get textContent() { return this.nodes.map(n => n instanceof Node ? n.textContent : n).join(''); }
  set textContent(v) { this.nodes = [String(v)]; }
  put(at, list) {
    for (const n of list) if (n instanceof Node) n.remove();
    this.nodes.splice(at < 0 ? this.nodes.length : at, 0, ...list.map(n => n instanceof Node ? n : String(n)));
    for (const n of list) if (n instanceof Node) n.parentNode = this;
  }
  append(...list) { this.put(-1, list); }
  replaceChildren(...list) { for (const n of this.children) n.parentNode = null; this.nodes = []; this.append(...list); }
  insertBefore(node, before) { node.remove(); this.put(before ? this.nodes.indexOf(before) : -1, [node]); }
  before(...list) { this.parentNode.put(this.parentNode.nodes.indexOf(this), list); }
  after(...list) { this.parentNode.put(this.parentNode.nodes.indexOf(this) + 1, list); }
  remove() { const p = this.parentNode; if (p) { p.nodes.splice(p.nodes.indexOf(this), 1); this.parentNode = null; } }
  setAttribute(k, v) { this.attrs[k] = String(v); if (k.startsWith('data-')) this.dataset[k.slice(5)] = String(v); }
  getAttribute(k) { return this.attrs[k] ?? null; }
  removeAttribute(k) { delete this.attrs[k]; }
  contains(n) { return n === this || this.children.some(c => c.contains(n)); }
  all() { return this.children.flatMap(n => [n, ...n.all()]); }
  matches(sel) {
    const [, tag, cls, key, value] = /^(\w+)?(?:\.([\w-]+))?(?:\[data-(\w+)="([^"]*)"\])?(?::hover)?$/.exec(sel) || [];
    return !/:hover/.test(sel) && (tag || cls || key) && (!tag || this.tag === tag) && (!cls || this.names().includes(cls)) && (!key || this.dataset[key] === value);
  }
  querySelectorAll(sel) { const last = sel.split(' ').at(-1); return this.all().filter(n => n.matches(last)); }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
  addEventListener(name, f) { this.handlers[name] = f; }
  focus() { document.activeElement = this; }
  click() { if (!this.disabled) return this.onclick?.({currentTarget: this, detail: 1}); }
}
let slot;
const copied = [];
Object.assign(globalThis, {
  document: {createElement: t => new Node(t), createElementNS: (_, t) => new Node(t), createTextNode: t => t, activeElement: null},
  matchMedia: () => ({matches: true}), location: {origin: 'http://127.0.0.1:43117', search: '?t=secret'}
});
Object.defineProperty(globalThis, 'navigator', {configurable: true, value: {clipboard: {writeText: async text => { copied.push(text); }}}});

const urls = {};
function url(name) {
  return urls[name] ||= 'data:text/javascript;base64,' + Buffer.from(fs.readFileSync('page/' + name, 'utf8')
    .replace(/from "\.\/([\w-]+\.js)"/g, (_, other) => 'from "' + url(other) + '"')).toString('base64');
}
const settle = async () => { for (let i = 0; i < 6; i++) await new Promise(setImmediate); };
const named = name => slot.all().find(n => n.getAttribute('aria-label') === name);
const words = text => slot.all().filter(n => n.tag === 'button').find(n => n.textContent === text);

async function open(name, frame, answers = {}, caps = []) {
  slot = new Node('div');
  const asked = [], acts = [], board = {
    now: () => Date.parse('2026-01-02T10:00:00Z'), frame: () => frame, capabilities: () => caps, show() {}, feedback() {}, refresh() {},
    get: async path => { asked.push(path); return Object.entries(answers).find(([k]) => path.startsWith(k))?.[1] || {ok: false, code: 404, d: {}}; },
    post: async () => ({ok: false, code: 404, d: {}}),
    teamPayload: () => ({}), workRequest: cap => ({requestId: 'r' + (acts.length + 1), op: cap.op}), settingRequest: () => ({}),
    act: async body => { acts.push(body.op); }
  };
  const view = (await import(url(name))).mountConsoleView(slot, board);
  view.update?.(frame, {now: board.now(), offline: false});
  await settle();
  return {view, asked, acts, update: next => view.update(next, {now: board.now(), offline: false})};
}

test('Team answers how to sign in inside the engine\'s own row', async () => {
  const cap = {op: 'team/provider.signin.start', target: {kind: 'team', id: 'codex'}};
  const frame = {marshal: {provider: 'claude'}, tasks: [], limits: [], lanes: {items: []}, ready: {}, chat: {},
    workers: [{provider: 'codex', installed: true, signedIn: false}, {provider: 'claude', installed: true, signedIn: true}]};
  const t = await open('console-team.js', frame, {'/api/act/receipts/r1': {ok: true, d: {status: 'applied', result: 'To sign in, type  codex login  in a terminal in this folder.'}}}, [cap]);
  const button = words('Show how to sign in');
  assert.equal(button.getAttribute('aria-expanded'), 'false');
  const row = button.parentNode.children.map(n => n.textContent);
  button.click();
  button.click(); // the second press of a double click finds it busy
  await settle();
  assert.deepEqual(t.acts, ['team/provider.signin.start']);
  const box = button.parentNode.parentNode;
  assert.equal(box.querySelector('code').textContent, 'codex login');
  assert.equal(slot.querySelectorAll('.tv-how').length, 1);
  assert.deepEqual(button.parentNode.children.map(n => n.textContent), row, 'the buttons keep their places');
  assert.equal(button.getAttribute('aria-expanded'), 'true');
  assert.equal(button.parentNode.nextElementSibling, box.querySelector('.tv-how'), 'the answer opens under the button, which stays where it was pressed');
  t.update({...frame});
  assert.equal(slot.querySelectorAll('.tv-how').length, 1, 'a new frame keeps the answer');
  await named('Copy the command for Codex').click();
  assert.equal(copied.pop(), 'codex login');
  t.update({...frame, workers: frame.workers.map(w => ({...w, signedIn: false, facts: {signIn: 'Unknown'}}))});
  assert.match(slot.textContent, /Not checked yet/);
  assert.doesNotMatch(slot.textContent, /Needs you to sign in/);
  t.update({...frame, workers: frame.workers.map(w => ({...w, signedIn: true}))});
  assert.equal(slot.querySelector('.tv-how'), null, 'signed in, the answer is over');
});

test('Activity names the place where the engine is chosen, never a command', async () => {
  const {plain} = await import(url('console-activity.js'));
  for (const said of ['No engine is your Marshal yet. Marshal takes the first one that is signed in; `/marshal model <name>` chooses one yourself.', 'Choose your planner: run `/provider use <name>`.']) {
    assert.match(plain(said), /Choose one in Settings, under The Marshal\./);
    assert.doesNotMatch(plain(said), /\/(marshal|provider)/);
  }
});

test('Memory opens the ones a card speaks of, and gives one its address', async () => {
  const record = {id: 'MEM-1', title: 'Keep titles short', body: 'Short titles.', category: 'decision', lifecycle: 'candidate', authority: 'agent', revision: 1, actions: []};
  const list = {entries: [record], counts: {total: 14, candidates: 12, awaiting_confirmation: 2, confirmed: 0, healthy: true}};
  const t = await open('console-memory.js', {}, {'/api/memory/record': {ok: true, d: record}, '/api/memory?': {ok: true, d: list}});
  assert.match(t.asked.at(-1), /view=active/);
  t.view.open('proposed');
  await settle();
  assert.match(t.asked.at(-1), /view=candidate/);
  assert.equal(slot.all().find(n => n.dataset.id === 'candidate')?.getAttribute('aria-pressed'), 'true');
  t.view.open('something else');
  t.view.open('MEM-1');
  await settle();
  assert.equal(t.asked.at(-1), '/api/memory/record?id=MEM-1');
  await named('Copy link to Keep titles short').click();
  assert.equal(copied.pop(), 'http://127.0.0.1:43117/#console/memory/MEM-1');
});

test('one search field and one switch, drawn by the shared rules', () => {
  const read = name => fs.readFileSync('page/' + name, 'utf8');
  for (const name of ['console-memory.js', 'console-architecture.js']) assert.match(read(name), /"cv-find"|class: "cv-find"/, name);
  assert.match(read('console-report.js'), /pl-plain cv-switch/);
  assert.doesNotMatch(read('console-report.css'), /rp-tick/);
});
