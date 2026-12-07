const assert = require('node:assert/strict');
const fs = require('node:fs');
const test = require('node:test');
const vm = require('node:vm');

const html = fs.readFileSync('page/index.html', 'utf8');
const css = fs.readFileSync('page/app.css', 'utf8');
const script = fs.readFileSync('page/app.js', 'utf8');
const sayMax = Number(process.argv[2]);

function eventTarget() {
  const listeners = new Map();
  return {
    addEventListener(name, listener) {
      if (!listeners.has(name)) listeners.set(name, []);
      listeners.get(name).push(listener);
    },
    dispatch(name, event = {}) {
      for (const listener of listeners.get(name) || []) listener(event);
    }
  };
}

function page(hash = '#home') {
  const document = eventTarget();
  const window = { ...eventTarget(), scrollTo() {} };
  const location = { hash, search: '' };
  class Element {
    constructor(tag, attrs = '') {
      Object.assign(this, eventTarget());
      this.tag = tag;
      this.attrs = new Map();
      this.children = [];
      this.dataset = {};
      this.hidden = /\bhidden\b/.test(attrs);
      this.className = '';
      this.classList = { toggle() {} };
      this.value = '';
      this.text = '';
      const maxlength = /\bmaxlength="(\d+)"/.exec(attrs);
      this.maxLength = maxlength ? Number(maxlength[1]) : -1;
    }
    get textContent() { return this.text + this.children.map(n => n.textContent).join(''); }
    set textContent(text) { this.text = text; this.children = []; }
    get firstChild() { return this.children[0]; }
    get options() { return this.children; }
    appendChild(child) { this.children.push(child); return child; }
    removeChild(child) { this.children.splice(this.children.indexOf(child), 1); }
    insertBefore(child, sibling) {
      if (this.children.includes(child)) this.removeChild(child);
      this.children.splice(sibling ? this.children.indexOf(sibling) : this.children.length, 0, child);
    }
    querySelector(selector) { return this.children.find(child => child.className.split(' ').includes(selector.slice(1))); }
    setAttribute(key, value) { this.attrs.set(key, value); }
    removeAttribute(key) { this.attrs.delete(key); }
    focus() { document.activeElement = this; }
  }
  const nodes = new Map();
  for (const [, tag, attrs, id] of html.matchAll(/<(\w+)([^>]*\bid="([^"]+)"[^>]*)>/g)) {
    if (!nodes.has(id)) nodes.set(id, new Element(tag, attrs));
  }
  const skip = new Element('a');
  Object.assign(document, {
    body: new Element('body'), getElementById: id => nodes.get(id),
    querySelector: selector => selector === '.skip' ? skip : undefined,
    querySelectorAll: () => [], createElement: tag => new Element(tag),
    createTextNode(text) { const node = new Element('#text'); node.textContent = text; return node; }
  });
  const context = vm.createContext({ document, window, location, performance, setInterval() {}, setTimeout() {} });
  vm.runInContext(script.replace(/\}\)\(\);\s*$/, `
    globalThis.board = { renderHome, renderInbox, renderFilters, renderTasks,
      renderRunControls, renderManualPlanning, renderWorkControls };
  })();`), context);
  document.dispatch('DOMContentLoaded');
  return { ...context.board, location, document, window, skip, get: document.getElementById };
}

function firstRunFrame() {
  return { screen: 'ready', top: {}, nowLine: {}, plan: { stages: [] }, ready: { checks: [] },
    tasks: [], lanes: { items: [] }, activity: [], workers: [] };
}

test('Home hides empty first-run panels and gives a plain execution summary for an active run', () => {
  const p = page();
  const frame = firstRunFrame();
  frame.ready.checks = [{ mark: 'ok', label: 'Provider', text: 'Codex is ready.' }];
  frame.mode = { edition: 'unknown', effectiveTier: 'unknown', entitlement: 'unknown' };
  p.renderHome(frame);
  for (const id of ['execution-mode', 'home-empty', 'marshal-says', 'evidence', 'home-latest']) {
    assert.equal(p.get(id).hidden, true, id);
  }

  frame.system = { mcpFailed: true };
  p.renderHome(frame);
  assert.equal(p.get('evidence').hidden, false, 'setup failure details remain available');
  frame.system.mcpFailed = false;
  frame.ready.checks = [{ mark: 'bad', label: 'Provider', text: 'Sign in to Codex.' }];
  frame.marshalSays = { text: 'What should I build?' };
  frame.activity = [{ tone: 'ok', kind: 'started', text: 'Marshal opened.' }];
  p.renderHome(frame);
  assert.match(p.get('home-empty').textContent, /Sign in to Codex/);
  assert.equal(p.get('home-empty').hidden, false);
  assert.equal(p.get('marshal-says').hidden, false);
  assert.equal(p.get('home-latest').hidden, false);
  assert.equal(p.get('evidence').hidden, false, 'conversation details remain available');

  frame.screen = 'run';
  frame.top.run = 'Example';
  frame.mode = { effectiveTier: 'ultra', effectiveCap: 3, reasons: ['internal diagnostic'] };
  p.renderHome(frame);
  assert.equal(p.get('execution-mode').textContent, 'Up to 3 workers at a time.');
  assert.equal(p.get('execution-mode').hidden, false);
  assert.equal(p.get('evidence').hidden, false);
  assert.equal(p.get('home-empty').hidden, true);
  frame.mode = { effectiveTier: 'standard' };
  p.renderHome(frame);
  assert.equal(p.get('execution-mode').textContent, 'One worker at a time.');
  frame.mode = {};
  p.renderHome(frame);
  assert.equal(p.get('execution-mode').hidden, true);
  assert.equal(p.get('execution-mode').textContent, '');
});

test('Inbox follows displayed content, even without a count', () => {
  const p = page();
  const f = { nowLine: { fromYouOK: false } };
  p.renderInbox(f);
  assert.equal(p.get('inbox').hidden, true);
  for (const content of [
    { inbox: { lines: ['Check the new plan'] } },
    { inbox: { lines: [], next: 'Check the new plan' } },
    { waiting: { label: 'Waiting for approval' } },
    { approvals: [{ id: 'one', status: 'requested', actions: [] }] }
  ]) {
    p.renderInbox({ ...f, ...content });
    assert.equal(p.get('inbox').hidden, false);
    p.renderInbox(f);
    assert.equal(p.get('inbox').hidden, true);
  }
});

test('Work filters count all task states and select the corresponding rows', () => {
  const p = page('#work');
  const tasks = [
    { state: 'building' }, { state: 'building', note: 'rework 1' }, { state: 'waiting' },
    { state: 'merged' }, { state: 'review' }, { state: 'review', note: 'merging' }, { state: 'cancelled' },
    { state: 'unknown' }
  ].map((task, i) => ({ ...task, id: 'T' + i, title: 'Task ' + i }));
  const frame = { tasks, lanes: { items: [] } };
  p.renderFilters(frame);
  const pills = p.get('filters').children;
  const pill = label => pills.find(b => b.text === label);
  const count = pill => Number(pill.firstChild.textContent);
  assert.equal(count(pill('All')), pills.slice(1).reduce((sum, b) => sum + count(b), 0));
  assert.equal(count(pill('In review')), 2);
  assert.equal(count(pill('Cancelled')), 1);
  for (const [label, expected] of [['In review', ['T4', 'T5']], ['Cancelled', ['T6']], ['Sent back', ['T1']], ['Other', ['T7']]]) {
    pill(label).dispatch('click');
    p.renderTasks(frame);
    const ids = p.get('task-rows').children.map(row => row.firstChild.textContent);
    assert.deepEqual(ids, expected, label);
  }
  tasks.pop();
  p.renderFilters(frame);
  p.renderTasks(frame);
  assert.equal(p.get('task-rows').children.length, tasks.length);
});

function capabilities(kind, id, ...ops) {
  return { settingsActions: { capabilities: ops.map(op => ({ op, target: { kind, id } })) } };
}

test('Run controls stay on Home and Work and make delivery a primary action', () => {
  const p = page();
  const frame = capabilities('run', 'run', 'run/close', 'run/stop');
  const controls = p.get('run-controls');
  p.renderRunControls(frame);
  assert.equal(controls.hidden, false);
  assert.equal(controls.children.find(b => b.text === 'Approve delivery').className, 'primary');
  assert.match(controls.children.find(b => b.text === 'Stop the run').className, /\bdanger\b/);
  for (const [hash, hidden] of [['#settings', true], ['#work', false], ['#activity', true], ['#home', false]]) {
    p.location.hash = hash;
    p.window.dispatch('hashchange');
    p.renderRunControls(frame);
    assert.equal(controls.hidden, hidden, hash);
  }
});

test('Manual controls share run controls spacing on wide and narrow screens', () => {
  for (const rule of css.matchAll(/([^{}]+)\{[^{}]*\bmargin(?:-inline)?:var\(--space-4\)(?: var\(--space-5\) 0)?;\s*\}/g)) {
    if (rule[1].includes('#run-controls')) assert.match(rule[1], /#manual-planning-controls:not\(\[hidden\]\)/);
  }
  assert.equal([...css.matchAll(/#manual-planning-controls:not\(\[hidden\]\)/g)].length, 2);
});

test('Activating the skip link focuses main and preserves a Work deep link', () => {
  const p = page('#work/T%201');
  assert.match(html, /<a class="skip" href="#main">/);
  assert.match(html, /<main id="main" tabindex="-1">/);
  let cancelled = false;
  p.skip.dispatch('click', { preventDefault() { cancelled = true; } });
  assert.equal(cancelled, true, 'the default fragment navigation is cancelled');
  assert.equal(p.document.activeElement, p.get('main'));
  assert.equal(p.location.hash, '#work/T%201');
  assert.equal(p.get('s-work').hidden, false);
});

test('A malformed deep link opens Home and allows navigation afterwards', () => {
  const p = page('#work/%ZZ');
  assert.equal(p.get('s-home').hidden, false);
  assert.equal(p.get('s-work').hidden, true);
  assert.equal(p.get('offline').hidden, false, 'connection initialization ran');
  p.location.hash = '#work';
  p.window.dispatch('hashchange');
  assert.equal(p.get('s-work').hidden, false);
});

test('Manual goal input and chat composer match the server limit', () => {
  const p = page();
  p.renderManualPlanning(capabilities('project', 'example', 'manual/goal'));
  const [goal, save] = p.get('manual-planning-controls').children;
  assert.equal(goal.tag, 'textarea');
  assert.equal(goal.maxLength, sayMax);
  assert.equal(save.textContent, 'Save goal');
  assert.match(html, new RegExp(`<textarea id="say-text"[^>]*maxlength="${sayMax}"`));
});

test('Task actions merge identical effects and keep provider changes available on queued tasks', () => {
  const p = page('#work/T1');
  const box = p.get('dr-acts');
  p.renderWorkControls(capabilities('task', 'T1', 'task/retry.debug', 'task/retry', 'task/model.set', 'task/reassign'), 'T1', box);
  const labels = () => box.children.map(row => row.children.find(child => child.tag === 'button').textContent);
  assert.deepEqual(labels(), ['Retry in a fresh session', 'Change task provider']);
  assert.equal(box.children[1].firstChild.placeholder, 'Provider');
  box.textContent = '';
  p.renderWorkControls(capabilities('task', 'T2', 'task/model.set'), 'T2', box);
  assert.deepEqual(labels(), ['Change task provider']);
});
