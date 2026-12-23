process.env.TZ = 'UTC';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const test = require('node:test');
const read = name => fs.readFileSync('page/' + name, 'utf8');
const source = read('console-logs.js').replace('import "./console-marks.js";', read('console-marks.js'));
const moduleReady = import('data:text/javascript;base64,' + Buffer.from(source).toString('base64'));

// Model native buttons and a clamped scrollport. Fixed heights make jumps
// during expansion and eviction observable without a browser dependency.
class Element {
  constructor(tag, doc) {
    this.tag = tag;
    this.ownerDocument = doc;
    this.children = [];
    this.attrs = {};
    this.events = {};
    this.className = this.value = this.text = '';
    this.y = 0;
    this.clientHeight = 100;
  }
  setAttribute(name, value) { this.attrs[name] = value; }
  append(node) { node.parentNode = this; this.children.push(node); }
  replaceChildren(node) { this.children = []; this.append(node); }
  remove() { this.parentNode.children = this.parentNode.children.filter(n => n !== this); }
  set textContent(text) { this.children = []; this.text = text; }
  get textContent() { return this.text + this.children.map(n => n.textContent).join(''); }
  addEventListener(event, fn) { this.events[event] = fn; }
  fire(event) { this.events[event](); }
  focus() { this.ownerDocument.activeElement = this; }
  press(key = 'Enter') {
    assert.equal(this.tag, 'button');
    assert.equal(this.type, 'button');
    assert.ok(!this.hidden && ['Enter', ' '].includes(key));
    this.focus();
    this.fire('click');
  }
  get height() {
    if (this.className === 'cl-header') return 20;
    if (this.className === 'cl-toggle') return 30;
    if (this.tag === 'pre') return 60;
    return this.children.reduce((sum, child) => sum + child.height, 0);
  }
  get scrollHeight() { return this.height; }
  get scrollTop() { return Math.min(this.y, Math.max(0, this.height - this.clientHeight)); }
  set scrollTop(y) { this.y = Math.max(0, y); this.y = this.scrollTop; }
  getBoundingClientRect() {
    let top = 0;
    for (let n = this; n.className !== 'cl-scroll'; n = n.parentNode) {
      for (const sibling of n.parentNode.children) {
        if (sibling === n) break;
        top += sibling.height;
      }
      if (n.parentNode.className === 'cl-scroll') top -= n.parentNode.scrollTop;
    }
    return { top, bottom: top + this.height };
  }
}

function all(root, name) {
  const found = root.tag === name || root.className.split(' ').includes(name) ? [root] : [];
  return found.concat(root.children.flatMap(child => all(child, name)));
}

async function mount(frame, opts = {}) {
  const { mountConsoleLogs } = await moduleReady;
  const doc = { createElement: tag => new Element(tag, doc) };
  const host = doc.createElement('main');
  const view = { host, doc, all: name => all(host, name), detached: 0 };
  view.one = name => view.all(name)[0];
  view.destroy = mountConsoleLogs(host, frame, {
    subscribe(update) {
      view.update = update;
      return () => { view.detached++; };
    },
    ...opts
  });
  return view;
}

const at = n => new Date(Date.UTC(2026, 0, 1, 12, 0, n)).toISOString();
const frame = end => ({ activity: Array.from({ length: end }, (_, i) =>
  ({ at: at(end - i), text: 'line ' + (end - i), kind: 'note', tone: 'info' })) });
const messages = v => v.all('cl-message').map(n => n.textContent);
const project = rows => rows;

test('wire frame uses each source, folded counts, and only observed metadata', async () => {
  const f = process.env.CONSOLE_LOGS_FRAME ? JSON.parse(process.env.CONSOLE_LOGS_FRAME) : {
    activity: [{ at: at(0), last: at(60), kind: 'note', text: 'retry', count: 2, tone: 'warn' }],
    lanes: { items: [{ name: 'worker-1', task: 'T2', signal: { at: at(0), state: 'quiet' } }] },
    steps: { items: [{ at: at(0), kind: 'read', text: 'read plan' }] },
    tasks: [{ id: 'T1', manualAttempts: [{ started: at(0), stage: 'build', phase: 'started' }] }]
  };
  const v = await mount(f);
  assert.deepEqual(messages(v), ['read plan', 'worker-1 · quiet', '● running · build · started', 'retry ×2']);
  assert.deepEqual(v.all('cl-origin').map(n => n.textContent), ['tool', 'worker', 'run', 'event']);
  assert.equal(v.all('cl-branch').length, 0);
  assert.equal(v.all('time').at(-1).textContent, '12:01:00');
  assert.equal(v.all('cl-warn').length, 2);
  v.all('cl-toggle')[3].press();
  assert.match(v.one('pre').textContent, /first +2026/);
  assert.doesNotMatch(v.host.textContent, /sample-value|person@|0001-/);
  v.all('cl-source')[1].press();
  assert.ok(!v.host.textContent.includes('worker-1'));
  v.all('cl-source')[2].press();
  assert.ok(!v.host.textContent.includes('read plan'));
  v.update({ ...f, steps: { items: [{ at: at(62), kind: 'check', text: 'check plan' }] },
    lanes: { items: [{ name: 'worker-1', task: 'T2', signal: { at: at(61), state: 'live' } }] } });
  assert.deepEqual(messages(v), ['● running · build · started', 'retry ×2']);
  v.all('cl-source')[1].press();
  v.all('cl-source')[2].press();
  assert.deepEqual(messages(v).slice(-2), ['worker-1 · live', 'check plan']);
});

test('group consecutive lines only, search fields and combine minimum level with source', async () => {
  const rows = ['info', 'error', 'warn', 'debug', 'warn'].map((level, i) => ({
    source: i === 4 ? 'worker' : 'tool', task: i === 3 ? 'T2' : 'T1',
    branch: i < 2 ? 'topic' : 'fix', at: at(i), level, text: 'item ' + i, detail: 'Lint <b>'
  }));
  const v = await mount(rows.reverse(), { project });
  assert.equal(v.all('cl-block').length, 4);
  assert.equal(v.all('cl-branch').length, 4);
  const level = v.one('select'), query = v.one('input');
  level.value = 'warn';
  level.fire('change');
  query.value = 'LINT';
  query.fire('input');
  assert.deepEqual(messages(v), ['item 1', 'item 2', 'item 4']);
  v.all('cl-source')[1].press(' ');
  assert.deepEqual(messages(v), ['item 1', 'item 2']);
  level.value = 'error';
  level.fire('change');
  assert.deepEqual(messages(v), ['item 1']);
  v.one('cl-toggle').press();
  assert.match(v.one('pre').textContent, /Lint <b>/);
  assert.equal(v.all('b').length, 0);
  query.value = 'missing';
  query.fire('input');
  assert.equal(v.one('cl-empty').textContent, 'No lines match.');
});

test('every source has a level, and an event keeps its own identity, task and branch', async () => {
  const event = { id: 'e1', at: at(9), kind: 'note', text: 'first words', tone: 'info', task: 'T1', branch: 'topic' };
  const attempt = outcome => ({ started: at(0), finished: at(1), stage: 'build', outcome });
  const f = {
    activity: [event],
    lanes: { items: ['live', 'quiet', 'stale', 'unverifiable', 'exited'].map((state, i) => ({ name: 'w' + i, signal: { at: at(2), state } })) },
    steps: { items: [{ at: at(3), kind: 'read', text: 'read plan' }] },
    tasks: [{ id: 'T1', manualAttempts: ['done', 'failed', 'interrupted', 'review returned'].map(attempt) }]
  };
  const { logRows } = await moduleReady;
  const got = source => logRows(f).filter(r => r.source === source).map(r => r.level);
  assert.deepEqual(got('run'), ['info', 'error', 'warn', 'warn']);
  assert.deepEqual(got('worker'), ['info', 'warn', 'error', 'warn', 'info']);
  assert.deepEqual(got('tool'), ['info']);
  const tones = ['bad', 'warn', 'info', 'ok', 'muted', ''].map(tone => ({ at: at(1), text: 'a', tone })).reverse();
  assert.deepEqual(logRows({ activity: tones }).map(r => r.level), ['error', 'warn', 'info', 'info', 'info', 'info']);
  const v = await mount(f);
  assert.match(v.all('cl-branch').at(-1).textContent, /topic/);
  v.all('cl-toggle').at(-1).press();
  v.update({ ...f, activity: [{ ...event, text: 'other words' }] });
  assert.equal(messages(v).at(-1), 'other words');
  assert.equal(v.all('pre').length, 1, 'the open line stays open');
});

test('pause freezes rows, resume follows latest snapshot and destroy rejects late frames', async () => {
  let calls = 0;
  const { logRows } = await moduleReady;
  const v = await mount(frame(5), { project(f) { calls++; return logRows(f); } });
  const scroll = v.one('cl-scroll'), tail = v.one('cl-tail');
  assert.equal(scroll.scrollTop, scroll.scrollHeight - 100);
  const before = v.one('cl-toggle');
  v.update(frame(5));
  assert.equal(v.one('cl-toggle'), before);
  tail.press(' ');
  v.update(frame(6));
  v.update(frame(7));
  assert.equal(messages(v).length, 5);
  assert.equal(tail.textContent, '↓ 2 new');
  tail.press();
  assert.equal(messages(v).length, 7);
  assert.equal(scroll.scrollTop, scroll.scrollHeight - 100);
  v.destroy();
  v.destroy();
  v.update(frame(8));
  assert.equal(calls, 4);
  assert.equal(v.detached, 1);
  assert.equal(v.host.children.length, 0);
});

test('anchor and keyboard focus survive expansion, updates and eviction, end re-pins', async () => {
  const v = await mount(frame(240));
  const scroll = v.one('cl-scroll'), tail = v.one('cl-tail');
  scroll.scrollTop = 325;
  scroll.fire('scroll');
  assert.equal(tail.attrs['aria-pressed'], 'false');
  const line = () => v.all('cl-toggle').find(n => n.textContent === 'infoline 11');
  const y = line().getBoundingClientRect().top;
  v.one('cl-toggle').press();
  assert.equal(line().getBoundingClientRect().top, y);
  line().press();
  v.update(frame(241));
  assert.equal(messages(v).length, 240);
  assert.equal(messages(v)[0], 'line 2');
  assert.equal(line().getBoundingClientRect().top, y);
  assert.equal(v.doc.activeElement, line());
  assert.equal(line().attrs['aria-expanded'], 'true');
  assert.equal(tail.textContent, '↓ 1 new');
  scroll.scrollTop = scroll.scrollHeight;
  scroll.fire('scroll');
  assert.equal(tail.attrs['aria-pressed'], 'true');
  v.update(frame(500));
  assert.equal(v.doc.activeElement, scroll);
  assert.equal(v.all('pre').length, 0);
  assert.equal(scroll.scrollTop, scroll.scrollHeight - 100);
});

test('mask before search, chips and expansion, omit private fields and unsupported controls', async () => {
  const { SocketAddress } = require('node:net');
  const loopback = new SocketAddress({ family: 'ipv4' }).address;
  assert.match(loopback, /^127\./);
  const link = `http://${loopback}:1/?t=sample-value`;
  const rows = [link, link.replace('?t=', '?token='), link.replace('127', '12\n│ 7'),
    link.split('?')[0], 'localhost:1', 'name@example.invalid',
    '--password sample-value', 'Bearer sample-value', '/home/example/hidden', 'token=sample-value'];
  const v = await mount(rows.map((value, i) => ({
    source: 'event', kind: value, task: value, branch: value, text: value, detail: value,
    at: at(i), raw: 'hidden', link, requestId: 'hidden'
  })), { project, subscribe: undefined });
  assert.ok(v.one('cl-tail').hidden && v.one('cl-level').hidden);
  assert.equal(v.all('cl-source').filter(n => !n.hidden).length, 1);
  assert.equal(v.all('a').length, 0);
  for (let i = 0; i < rows.length; i++) {
    v.all('cl-toggle')[i].press();
    assert.match(v.one('pre').textContent, /redacted/);
    assert.doesNotMatch(v.host.textContent, /127\.0|localhost|sample-value|example|hidden|token=|\?t=/);
  }
  const query = v.one('input');
  query.value = 'sample-value';
  query.fire('input');
  assert.equal(messages(v).length, 0);
});

test('Console dark and light tokens, narrow targets, visible focus and offline assets', () => {
  const css = read('console-logs.css'), shell = read('app.css');
  assert.match(shell, /#console-shell\s*\{[^}]*--bg:#0b0d11[^}]*--radius:6px; --radius-sm:4px/);
  assert.match(shell, /\[data-theme="light"\] #console-shell\s*\{[^}]*--bg:#f5f6f8/);
  assert.match(shell, /--sans:-apple-system/);
  assert.match(shell, /--mono:ui-monospace/);
  assert.match(css, /--log-ground:#07090c/);
  assert.match(css, /\[data-theme="light"\][^{]+\{ --log-ground:#fff/);
  for (const token of ['radius', 'radius-sm', 'mono', 'sans', 'warn', 'bad', 'accent']) {
    assert.ok(css.includes('var(--' + token + ')'));
  }
  assert.match(css, /max-width:640px[\s\S]*min-height:44px; min-width:44px/);
  assert.match(css, /\.cl-header[^}]*flex-wrap:wrap/);
  assert.match(css, /\.cl-line pre[^}]*overflow-wrap:anywhere/);
  assert.match(css, /:focus-visible[^}]*outline:2px solid var\(--accent\)/);
  assert.doesNotMatch(css + source, /@import|@font-face|url\(|innerHTML|outerHTML|insertAdjacentHTML|fetch\(|setInterval|setTimeout|localStorage|window\./);
});
