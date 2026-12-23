// Run by TestConsoleLogsAdapter, which supplies real encoded frames on stdin.
// The page runs five hours ahead of UTC.
process.env.TZ = 'Asia/Samarkand';
const assert = require('node:assert/strict');
const test = require('node:test');
const fs = require('node:fs');
const vm = require('node:vm');
const read = path => fs.readFileSync(path, 'utf8');
const source = read('page/console-logs-adapter.js');
const load = text => import('data:text/javascript;base64,' + Buffer.from(text).toString('base64'));
const ready = Promise.all([load(read('page/console-logs.js').replace('import "./console-marks.js";', read('page/console-marks.js'))), load(source)]);
const input = JSON.parse(fs.readFileSync(0, 'utf8'));

// Every node is 10 high and the scrollport 20, so any line list overflows.
class Node {
  constructor(tag, doc) {
    this.tag = tag;
    this.ownerDocument = doc;
    this.children = [];
    this.attrs = {};
    this.events = {};
    this.className = this.value = this.text = '';
    this.y = 0;
    this.clientHeight = 20;
  }
  get textContent() { return this.text + this.children.map(n => n.textContent).join(''); }
  set textContent(value) { this.text = String(value); this.children = []; }
  setAttribute(name, value) { this.attrs[name] = String(value); }
  append(node) { node.parentNode = this; this.children.push(node); }
  replaceChildren(...nodes) {
    for (const child of [...this.children]) child.remove();
    nodes.forEach(n => this.append(n));
  }
  remove() {
    if (this.contains(this.ownerDocument.activeElement)) this.ownerDocument.activeElement = null;
    this.parentNode.children = this.parentNode.children.filter(n => n !== this);
    this.parentNode = null;
  }
  contains(node) { return !!node && (node === this || this.children.some(n => n.contains(node))); }
  addEventListener(event, fn) { this.events[event] = fn; }
  fire(event) { this.events[event](); }
  focus() { this.ownerDocument.activeElement = this; }
  all(name) {
    return this.children.flatMap(n => [...(n.tag === name || n.className.split(' ').includes(name) ? [n] : []), ...n.all(name)]);
  }
  querySelector(selector) {
    const [, name, value] = /^\[([a-z-]+)="([^"]*)"\]$/.exec(selector);
    const find = n => n.attrs[name] === value ? n : n.children.map(find).find(Boolean);
    return this.children.map(find).find(Boolean) || null;
  }
  get scrollHeight() { return 10 * this.all('cl-line').length; }
  get scrollTop() { return this.y; }
  set scrollTop(y) { this.y = Math.max(0, Math.min(y, this.scrollHeight - this.clientHeight)); }
  getBoundingClientRect() { return {top: 0, bottom: 10}; }
}

// The page's own stream reader hands each frame to the adapter.
const page = read('page/app.js');
const reader = page.slice(page.indexOf('  function onFrame('), page.indexOf('  // connect reads'));
assert.match(reader, /function onBlock\(/);
async function mount(view = {current: 'logs'}) {
  const [component, adapter] = await ready;
  const doc = {activeElement: null, createElement: tag => new Node(tag, doc)};
  const logs = doc.createElement('div'), nav = doc.createElement('div');
  const chat = doc.createElement('button');
  chat.setAttribute('aria-current', 'page');
  nav.append(chat);
  const t = {doc, logs, nav, chat, view, mounts: 0, detached: 0};
  const logsView = adapter.mountConsoleLogsView({logs, nav}, {
    mountConsoleLogs(host, frame, options) {
      t.mounts++;
      return component.mountConsoleLogs(host, frame, {...options, subscribe(update) {
        const detach = options.subscribe(update);
        return () => { t.detached++; detach(); };
      }});
    }
  });
  const context = vm.createContext({
    token: 'bearer', frame: null, frameAt: 0, lastOK: null, retry: 0, downAt: 0,
    performance: {now: () => 1000}, $: () => ({}), live() {},
    disconnected: why => { throw new Error(why); },
    render: f => logsView.update(f, t.view)
  });
  vm.runInContext(reader, context);
  t.context = context;
  t.block = (event, body) => context.onBlock('event: ' + event + '\ndata: ' + JSON.stringify(body));
  t.send = name => t.block('board', typeof name === 'string' ? input.frames[name] : name);
  t.show = current => { t.view = {current}; context.render(context.frame); };
  t.dispose = () => logsView.dispose();
  t.messages = () => logs.all('cl-message').map(n => n.textContent);
  return t;
}

test('Logs stay opt-in and hidden views do nothing', async () => {
  for (const [name, view] of [['simple', {current: 'logs'}], ['legacy', {current: 'logs'}],
    ['first', {current: 'chat'}], ['first', {current: 'logs', advanced: false}], ['first', {}]]) {
    const t = await mount(view);
    t.send(name);
    assert.equal(t.logs.hidden, true);
    assert.equal(t.mounts, 0);
  }
  const t = await mount({current: 'logs', advanced: true});
  t.send('simple');
  assert.equal(t.mounts, 1, 'a value the shell holds wins over the saved one');
});

test('real frames show all four sources, follow, and are not drawn twice', async () => {
  const t = await mount();
  t.send('first');
  assert.equal(t.logs.hidden, false);
  assert.deepEqual(t.messages(), ['read plan', 'worker-1 · quiet', '● running · build · started', 'event a', 'event b', 'event c']);
  assert.deepEqual(t.logs.all('cl-origin').map(n => n.textContent), ['tool', 'worker', 'run', 'event']);
  assert.equal(t.logs.all('cl-branch').length, 0, 'the frame names no branch for a line');
  const line = t.logs.all('cl-toggle')[0];
  // The page draws its last frame again on every tick and host reading, and
  // a reconnect sends an equal frame as a new object.
  t.context.render(t.context.frame);
  t.block('vitals', {cpuPct: 5});
  t.send('first');
  assert.equal(t.logs.all('cl-toggle')[0], line);
  const scroll = t.logs.all('cl-scroll')[0];
  assert.equal(scroll.scrollTop, scroll.scrollHeight - 20);
  t.send('grown');
  assert.equal(t.messages().at(-1), 'event e');
  assert.equal(scroll.scrollTop, scroll.scrollHeight - 20, 'live tail follows');
  assert.equal(t.mounts, 1);
});

test('lines from every source show one local clock, in the order they happened', async () => {
  const t = await mount();
  t.send('mixed');
  assert.deepEqual(t.messages(), ['note once', 'plan approved', 'read plan', 'worker-1 · quiet', 'read again', '? unknown · build · started', 'note twice ×2']);
  // Midnight has passed here but not in UTC, so the date must move as well.
  assert.deepEqual(t.logs.all('time').map(n => n.textContent), ['01:32:11', '01:32:13', '01:32:14', '01:32:15', '01:32:17', '01:32:18']);
  const lines = t.logs.all('cl-toggle').length;
  for (let n = 0; n < lines; n++) {
    t.logs.all('cl-toggle')[n].fire('click');
    const info = t.logs.all('pre')[0].textContent;
    assert.match(info, /^at +2026-01-02 01:32:1\d$/m);
    assert.doesNotMatch(info, /20:32|\d\dT\d\d|Z$|\+05/m);
    t.logs.all('cl-toggle')[n].fire('click');
  }
  t.logs.all('cl-toggle').at(-1).fire('click');
  assert.match(t.logs.all('pre')[0].textContent, /^first +2026-01-02 01:32:16$/m);
  const search = t.logs.all('input')[0];
  search.value = '01:32:12';
  search.fire('input');
  assert.deepEqual(t.messages(), ['plan approved'], 'the search finds the time on screen');
});

test('a paused tail and the search survive a reconnect of the same run', async () => {
  const t = await mount();
  t.send('first');
  const search = t.logs.all('input')[0], tail = t.logs.all('cl-tail')[0];
  search.value = 'event';
  search.fire('input');
  tail.fire('click');
  t.send('grown');
  assert.equal(t.messages().length, 3);
  assert.equal(tail.textContent, '↓ 2 new');
  tail.fire('click');
  assert.deepEqual(t.messages(), ['event a', 'event b', 'event c', 'event d', 'event e']);
  assert.equal(t.mounts, 1);
});

test('another run or project starts a new list and keeps the focus in it', async () => {
  const t = await mount();
  t.send('first');
  t.logs.all('input')[0].value = 'event';
  t.logs.all('input')[0].focus();
  t.send('otherRun');
  assert.equal(t.mounts, 2);
  assert.equal(t.detached, 1);
  assert.equal(t.logs.all('console-logs').length, 1);
  assert.equal(t.logs.all('input')[0].value, '');
  assert.equal(t.doc.activeElement, t.logs.all('cl-scroll')[0]);
  assert.ok(!t.messages().includes('event b'));
  t.send('otherProject');
  assert.equal(t.mounts, 3);
  // Two runs can share a title.
  const named = id => t.send({...input.frames.otherProject, currentRunId: id});
  named('run-7');
  assert.equal(t.mounts, 3, 'the same run once its identity is known');
  named('run-8');
  assert.equal(t.mounts, 4);
});

test('an empty run says so and fills when the first line arrives', async () => {
  const t = await mount();
  t.send('empty');
  assert.equal(t.logs.all('cl-empty')[0].textContent, 'No log lines.');
  t.send('first');
  assert.equal(t.messages().length, 6);
});

test('leaving detaches, moves the focus out, and returning shows what came meanwhile', async () => {
  const t = await mount();
  t.send('first');
  t.logs.all('cl-toggle')[0].focus();
  t.show('chat');
  assert.equal(t.logs.hidden, true);
  assert.equal(t.logs.children.length, 0);
  assert.equal(t.detached, 1);
  assert.equal(t.doc.activeElement, t.chat);
  t.send('grown');
  assert.equal(t.mounts, 1, 'no work while hidden');
  t.show('logs');
  assert.equal(t.mounts, 2);
  assert.equal(t.messages().at(-1), 'event e');
  t.dispose();
  t.dispose();
  assert.equal(t.detached, 2);
  assert.equal(t.logs.children.length, 0);
  t.send('first');
  assert.equal(t.mounts, 2);
});

test('no Board link or credential reaches the page or the search', async () => {
  const leak = /127\.0|localhost|sample|value|password|bearer/i;
  const check = (ok, what) => { if (!ok) assert.fail(what); };
  for (const [i, frame] of input.private.entries()) {
    const t = await mount();
    t.send(frame);
    const total = t.logs.all('cl-toggle').length;
    check(total >= 8, 'sample ' + i + ': lines are missing');
    for (let n = 0; n < total; n++) {
      t.logs.all('cl-toggle')[n].fire('click');
      check(!leak.test(t.logs.textContent), 'sample ' + i + ', line ' + n);
      t.logs.all('cl-toggle')[n].fire('click');
    }
    check(t.logs.textContent.includes('[redacted]'), 'sample ' + i + ': nothing was masked');
    check(t.logs.all('a').length === 0, 'sample ' + i + ': a link was drawn');
    const search = t.logs.all('input')[0];
    for (const text of ['sample', '127.0', 't=']) {
      search.value = text;
      search.fire('input');
      check(t.messages().length === 0, 'sample ' + i + ': the search finds masked text');
    }
  }
});

test('the adapter adds no source, timer, link or storage of its own', () => {
  assert.doesNotMatch(source, /innerHTML|fetch\(|location|window\.|addEventListener|setTimeout|setInterval|Storage|console\.|import |href|\?t=/);
});
