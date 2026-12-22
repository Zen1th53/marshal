const assert = require('node:assert/strict');
const fs = require('node:fs');
const test = require('node:test');
const source = fs.readFileSync('page/console-auto.js', 'utf8').replace('import "./console-marks.js";', fs.readFileSync('page/console-marks.js', 'utf8'));
const css = fs.readFileSync('page/console-auto.css', 'utf8');
const moduleReady = import('data:text/javascript;base64,' + Buffer.from(source).toString('base64'));

// Minimal DOM, including focus loss when an ancestor is removed.
class Node {
  constructor(doc, tag) {
    this.ownerDocument = doc;
    this.tag = tag;
    this.children = [];
    this.attributes = {};
    this.text = this.value = '';
  }
  setAttribute(key, value) { this.attributes[key] = value; }
  get childElementCount() { return this.children.length; }
  get textContent() { return this.text + this.children.map(c => c.textContent).join(''); }
  set textContent(value) { this.replaceChildren(); this.text = value; }
  get visible() { return !this.hidden && (!this.parent || this.parent.visible); }
  contains(node) { return this === node || this.children.some(c => c.contains(node)); }
  append(...nodes) {
    for (const node of nodes) {
      node.remove();
      this.children.push(node);
      node.parent = this;
    }
  }
  replaceChildren(...nodes) {
    for (const node of [...this.children]) node.remove();
    this.text = '';
    this.append(...nodes);
  }
  remove() {
    if (!this.parent) return;
    if (this.contains(this.ownerDocument.activeElement)) this.ownerDocument.activeElement = null;
    this.parent.children.splice(this.parent.children.indexOf(this), 1);
    this.parent = null;
  }
  querySelectorAll(tag) {
    return this.children.flatMap(c => [ ...(c.tag === tag ? [c] : []), ...c.querySelectorAll(tag) ]);
  }
  click() { if (this.visible && !this.disabled) return this.onclick(); }
  focus() { if (this.visible && !this.disabled) this.ownerDocument.activeElement = this; }
}

async function page(controller) {
  const doc = {createElement(tag) { return new Node(doc, tag); }};
  const root = doc.createElement('main');
  const component = (await moduleReady).mountConsoleAuto(root, controller);
  const all = tag => root.querySelectorAll(tag).filter(n => n.visible);
  const button = name => all('button').find(b => b.textContent === name);
  return {...component, doc, root, all, button, first: tag => all(tag)[0]};
}

function cap(op, kind = 'run', id = 'session') {
  return {op, target: {kind, id}, runId: id, token: 'fixture', revision: 5, attemptId: 'attempt'};
}
function frame(run = 'working', ...caps) {
  return {
    top: {run: 'run', workMode: 'auto'}, console: {mode: 'auto', run},
    plan: {title: 'Build the parser'}, nowLine: {work: 'Building the parser.'},
    settingsActions: {capabilities: caps}
  };
}

if (process.argv[2]) test('auto-progress-dark · encoded Board golden', async () => {
  const f = JSON.parse(process.argv[2]);
  const p = await page();
  p.update(f, {goal: 'Build the parser'});
  assert.equal(p.first('h2').textContent, 'Marshal is working.');
  assert.equal(p.first('h3').textContent, 'Build the parser');
  const steps = p.first('ol').children;
  assert.deepEqual(steps.map(s => s.textContent), [
    'Plan✓ done', 'Architecture✓ done', 'Build● running · 1/3', 'Review○ queued', 'Deliver○ queued'
  ]);
  assert.equal(steps[2].attributes['aria-current'], 'step');
  assert.equal(p.first('p').textContent, 'Building the parser.');
  assert.equal(p.first('ul').children[0].textContent, 'T1 accepted · check not run');
  assert.equal(p.all('button').length, 0);
});

test('Stop uses the displayed preview once, stale controls expire, pause and resume follow frames', async () => {
  const calls = [];
  let finish;
  const p = await page({
    work(c, payload, button, shown) {
      calls.push([c, payload, shown]);
      return new Promise(resolve => { finish = resolve; });
    },
    runPausedCard(shown, label) { calls.push([shown, label]); }
  });
  const stop = cap('run/stop'), resume = cap('run/resume');
  const f = frame('working', stop, resume);
  p.update(f);
  assert.ok(!p.button('Continue'));
  const first = p.button('Stop');
  const request = first.click();
  first.click();
  p.update({...f, nowLine: {work: 'Reviewing.'}});
  p.button('Stop').click();
  assert.deepEqual(calls, [[stop, {}, f]]);
  p.update(f, {stale: true});
  finish(true);
  await request;
  await first.onclick();
  assert.equal(calls.length, 1);
  assert.equal(p.all('button').length, 0);
  assert.match(p.first('h2').textContent, /last known/);
  const paused = frame('paused', stop, resume);
  paused.console.attention = {kind: 'pause'};
  paused.paused = {kind: 'final_check', cause: 'The check failed.', actions: [{key: 'y', label: 'Retry delivery'}]};
  p.update(paused);
  assert.equal(p.all('button').length, 0);
  paused.act = {card: 'pause', tokens: {'choice:pause/continue/': 'fixture'}};
  p.update(paused);
  await p.button('Retry delivery').click();
  assert.deepEqual(calls[1], [paused, 'Retry delivery']);
  p.update(frame('paused', stop, resume));
  const continuing = p.button('Continue').click();
  assert.equal(calls[2][0], resume);
  finish(true);
  await continuing;
  p.update(f);
  assert.ok(p.button('Stop') && !p.button('Continue'));
});

test('keyboard note keeps drafts, focus and commands, with local refusal and no implicit approval', async () => {
  const sent = [];
  const p = await page({send(text) { sent.push(text); return sent.length > 1; }});
  const f = frame();
  f.act = {tokens: {say: 'fixture'}};
  p.update(f);
  const input = p.first('textarea');
  assert.equal(input.attributes['aria-label'], 'Add a note for Marshal');
  input.focus();
  input.value = '/marshal stop #2';
  p.update({...f, activity: [{text: 'Review starts'}]});
  assert.equal(p.doc.activeElement, input);
  const enter = extra => input.onkeydown({key: 'Enter', preventDefault() {}, ...extra});
  enter({shiftKey: true});
  enter({isComposing: true});
  enter({repeat: true});
  assert.deepEqual(sent, []);
  enter();
  await new Promise(resolve => setImmediate(resolve));
  assert.deepEqual(sent, ['/marshal stop #2']);
  assert.match(p.root.textContent, /Request refused/);
  assert.equal(input.value, sent[0]);
  await p.button('Send').click();
  assert.equal(input.value, '');
  input.value = 'Keep this local';
  p.update(f, {stale: true});
  assert.equal(p.first('textarea'), undefined);
  p.update(f);
  assert.equal(input.value, 'Keep this local');
  p.update({...f, console: {mode: 'manual'}});
  assert.equal(p.all('section').length, 0);
  assert.equal(input.value, '');
  p.update(f);
  assert.deepEqual(p.all('button').map(b => b.textContent), ['Send']);
  p.destroy();
  assert.equal(p.root.childElementCount, 0);
});

test('auto-architecture-dark · review opens only through its current choice', async () => {
  const calls = [];
  const p = await page({decide(...args) { calls.push(args); }});
  const f = frame('needs-you');
  const open = {id: 'architecture.open', label: 'Open architecture'};
  f.console.attention = {kind: 'decision'};
  f.decision = {kind: 'architecture', title: 'Review the architecture', summary: 'Add a parser.',
    choices: [open, {id: 'architecture.accept-without-diagram', label: 'Accept'}]};
  f.act = {card: 'review', tokens: {'choice:architecture.open/': 'fixture',
    'choice:architecture.accept-without-diagram/': 'fixture'}};
  p.update(f);
  assert.equal(p.first('h2').textContent, 'The architecture waits on you.');
  assert.deepEqual(p.all('button').map(b => b.textContent), [open.label]);
  p.button(open.label).focus();
  const shown = {...f, activity: [{text: 'Draft ready'}]};
  p.update(shown);
  assert.equal(p.doc.activeElement, p.button(open.label));
  await p.button(open.label).click();
  assert.deepEqual(calls[0], [open, null, null, shown]);
  p.update(f, {pending: true});
  assert.ok(p.button(open.label).disabled);
  p.update({...f, console: {mode: 'manual'}});
  assert.equal(p.all('button').length, 0);
});

test('auto-low-light · limit pause and failed check golden, no fallback action or leaked log link', async () => {
  const p = await page({work() { assert.fail(); }});
  const f = frame('limit-paused', cap('run/resume'));
  f.console.attention = {kind: 'pause'};
  f.paused = {kind: 'quota', title: 'Limit reached', cause: 'Waiting for capacity.', actions: []};
  f.activity = [{text: 'Open https://example.invalid/'}, {text: 'Review', detail: 'token=fixture'},
    {text: 'A'}, {text: 'B'}, {text: 'C'}, {text: 'D'}];
  p.update(f);
  assert.equal(p.first('h2').textContent, 'A limit has paused the run.');
  assert.equal(p.first('p').textContent, f.paused.cause);
  assert.equal(p.first('ul').textContent, 'ABC');
  assert.equal(p.all('button').length, 0);
  const failed = frame('failed');
  failed.nowLine.work = 'Build failed.';
  failed.activity = [{text: 'Check failed', detail: 'The parser still rejects empty input.'}];
  p.update(failed);
  assert.equal(p.first('h2').textContent, 'The run failed.');
  assert.match(p.root.textContent, /still rejects empty input/);
  assert.doesNotMatch(p.root.textContent, /passed|Done/);
});

test('delivery and return keep their own bindings, skipped checks neither pass nor block', async () => {
  const calls = [];
  const p = await page({decide(...args) { calls.push(args); }, work(...args) { calls.push(args); }});
  const f = frame('needs-you', cap('run/close'));
  f.console.attention = {kind: 'decision'};
  const choice = {id: 'from-you.decide', value: 'allow', label: 'Deliver'};
  f.decision = {kind: 'delivery', title: 'Deliver to main', revision: 'one',
    changedNote: 'Some integrated tests were not run.', choices: [choice, {...choice, value: 'defer', label: 'Not now'}]};
  f.act = {card: 'one', tokens: {'choice:from-you.decide/allow': 'fixture'}};
  f.plan.stages = [{name: 'review', state: 'skipped'}, {name: 'merge', state: 'current'}];
  p.update(f);
  assert.match(p.root.textContent, /skipped/);
  assert.match(p.root.textContent, /not run/);
  assert.doesNotMatch(p.root.textContent, /passed|checked/);
  assert.deepEqual(p.all('button').map(b => b.textContent), ['Deliver']);
  const old = p.button('Deliver');
  await old.click();
  assert.deepEqual(calls[0], [choice, null, null, f]);
  p.update({...f, decision: {...f.decision, answerPending: true}});
  await old.onclick();
  assert.equal(calls.length, 1);
  const task = cap('task/return', 'task', 'T2');
  p.update(frame('working', task));
  p.first('input').value = 'Cover empty input';
  await p.button('Return T2').click();
  assert.equal(calls[1][0], task);
  assert.deepEqual(calls[1][1], {reason: 'Cover empty input'});
  const close = cap('run/close');
  p.update(frame('working', close));
  await p.button('Approve delivery').click();
  assert.equal(calls[2][0], close);
});

test('auto-done-dark · final state golden and next-goal mode choice', async () => {
  const mode = {...cap('settings/set', 'setting', 'work-mode'), values: ['auto', 'manual']};
  const p = await page({mode() {}, work() {}});
  const f = frame('working', mode, cap('run/stop'));
  p.update(f);
  assert.match(p.root.textContent, /Change mode at the next goal/);
  assert.ok(!p.button('Manual'));
  f.lastRun = true;
  for (const [run, title] of [['done-unchecked', 'Done, unchecked.'], ['done-checked', 'Done, checked.'],
    ['cancelled', 'The run was cancelled.'], ['not-delivered', 'Closed without delivery.']]) {
    f.console.run = run;
    f.nowLine.work = 'Last run';
    p.update(f);
    assert.equal(p.first('h2').textContent, title);
    assert.equal(p.first('p').textContent, 'Last run');
    assert.ok(!p.button('Stop') && p.button('Manual'));
  }
});

test('phone and theme CSS contract, system fonts and visible keyboard focus', () => {
  assert.match(css, /max-width: 640px[^]*grid-auto-flow: row/);
  assert.match(css, /max-width: 640px[^]*button \{ min-height: 44px/);
  assert.match(css, /overflow-wrap: anywhere/);
  assert.ok(css.lastIndexOf('.console-auto [hidden]') > css.lastIndexOf('display: flex'));
  assert.match(css, /:focus-visible \{ outline: 2px solid/);
  for (const theme of ['light', 'dark']) assert.ok(css.includes('[data-theme="' + theme + '"] .console-auto'));
  for (const value of ['#0b0d11', '#f5f6f8', '#41b8ee', '#09608f', 'border-radius: 6px',
    'border-radius: 4px', '-apple-system', 'ui-monospace']) assert.ok(css.includes(value), value);
  assert.doesNotMatch(css, /@import|@font-face|url\(|animation:/);
  assert.doesNotMatch(source, /innerHTML|fetch\(|localStorage|setInterval|setTimeout|window\./);
});
