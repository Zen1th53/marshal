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
  named(text) { return all(this, 'button').find(b => b.children[0]?.textContent === text); }
  press(key = 'Enter') {
    assert.equal(this.tag, 'button');
    assert.equal(this.type, 'button');
    assert.ok(!this.hidden && ['Enter', ' '].includes(key));
    this.focus();
    this.fire('click');
  }
  get height() {
    if (this.className === 'cl-day') return 20;
    if (this.className === 'cl-toggle') return 30;
    if (this.className === 'cl-more') return 60;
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
  assert.equal(v.all('time').at(-1).textContent, '12:01:00');
  assert.equal(v.all('cl-line').filter(n => n.attrs['data-level'] === 'warn').length, 2);
  assert.equal(v.one('cv-says').textContent.replace(/ since.*/, ''), '2 warnings in 4 lines');
  assert.deepEqual(v.all('cv-filter').map(n => n.textContent), ['All4', 'Builds1', 'Workers1', 'Marshal1', 'Events1', 'Every line', 'Warnings2', 'Errors0']);
  v.all('cl-toggle')[3].press();
  assert.match(v.one('cl-more').textContent, /Events · from 12:00:00 to 12:01:00 · 2026-01-01$/);
  assert.doesNotMatch(v.host.textContent, /sample-value|person@|0001-/);
  v.host.named('Workers').press();
  assert.deepEqual(messages(v), ['worker-1 · quiet']);
  assert.equal(v.host.named('Workers').attrs['aria-pressed'], 'true');
  v.host.named('Builds').press();
  v.update({ ...f, steps: { items: [{ at: at(62), kind: 'check', text: 'check plan' }] },
    lanes: { items: [{ name: 'worker-1', task: 'T2', signal: { at: at(61), state: 'live' } }] } });
  assert.deepEqual(messages(v), ['● running · build · started']);
  v.host.named('All').press();
  assert.deepEqual(messages(v).slice(-2), ['worker-1 · live', 'check plan']);
});

test('source, level and search work together, each with one press', async () => {
  const rows = ['info', 'error', 'warn', 'debug', 'warn'].map((level, i) => ({
    source: i === 4 ? 'worker' : 'tool', task: i === 3 ? 'T2' : 'T1',
    branch: i < 2 ? 'topic' : 'fix', at: at(i), level, text: 'item ' + i, detail: 'Lint <b>'
  }));
  const v = await mount(rows.reverse(), { project });
  const query = v.one('input');
  v.host.named('Warnings').press();
  query.value = 'LINT';
  query.fire('input');
  assert.deepEqual(messages(v), ['item 1', 'item 2', 'item 4']);
  v.host.named('Marshal').press(' ');
  assert.deepEqual(messages(v), ['item 1', 'item 2']);
  v.host.named('Errors').press();
  assert.deepEqual(messages(v), ['item 1']);
  v.one('cl-toggle').press();
  assert.equal(v.one('cl-detail').textContent, 'Lint <b>');
  assert.equal(v.all('b').length, 0);
  query.value = 'missing';
  query.fire('input');
  assert.match(v.one('cv-none').textContent, /^No line fits\./);
});

test('what a worker did is a line of the worker, not an event', async () => {
  const { logRows } = await moduleReady;
  const activity = ['order-1 started on claude sonnet medium', 'The worker for task order-1 exited; its hand-in is being checked.',
    'Task order-1 was handed in and waits for review; it is not complete yet.', 'order-1 handed in for review', 'Build finished: order-1 changed greeting.txt.',
    'order-1 merged', 'You started: merge order-1.'].map((text, i) => ({at: '2026-01-01T00:00:0' + i + 'Z', kind: 'note', text}));
  assert.deepEqual(logRows({activity}).map(r => r.source).sort(), ['event', 'event', 'worker', 'worker', 'worker', 'worker', 'worker']);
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
  v.all('cl-toggle').at(-1).press();
  assert.match(v.one('cl-more').textContent, /T1 · topic/);
  v.update({ ...f, activity: [{ ...event, text: 'other words' }] });
  assert.equal(messages(v).at(-1), 'other words');
  assert.equal(v.all('cl-more').length, 1, 'the open line stays open');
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
  assert.equal(tail.textContent, '2 new lines');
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
  const line = () => v.all('cl-toggle').find(n => n.textContent.endsWith('line 11'));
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
  assert.equal(tail.textContent, '1 new line');
  scroll.scrollTop = scroll.scrollHeight;
  scroll.fire('scroll');
  assert.equal(tail.attrs['aria-pressed'], 'true');
  v.update(frame(500));
  assert.equal(v.doc.activeElement, scroll);
  assert.equal(v.all('cl-more').length, 0);
  assert.equal(scroll.scrollTop, scroll.scrollHeight - 100);
});

test('mask before search and expansion, omit private fields and unsupported controls', async () => {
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
  assert.ok(v.one('cl-tail').hidden);
  assert.equal(v.all('a').length, 0);
  for (let i = 0; i < rows.length; i++) {
    v.all('cl-toggle')[i].press();
    assert.match(v.one('cl-more').textContent, /Not shown here/);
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
  for (const token of ['mono', 'sans', 'warn', 'bad']) assert.ok(css.includes('var(--' + token + ')'), token);
  // The search field is the page’s own, the same in every section.
  assert.match(read('console-logs.js'), /"input", "cv-find"/);
  assert.doesNotMatch(css, /#[0-9a-f]{3,8}[;} ]/, 'colours come from the tokens');
  assert.match(css, /pointer:coarse\)[^@]*min-height:44px/);
  assert.match(css, /prefers-reduced-motion:no-preference/);
  assert.match(read('console-tasks.css'), /\.cv :focus-visible[^}]*outline:2px solid var\(--accent\)/);
  assert.doesNotMatch(css + source, /@import|@font-face|url\(|innerHTML|outerHTML|insertAdjacentHTML|fetch\(|setInterval|setTimeout|localStorage|window\./);
});
