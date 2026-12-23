'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

class Element {
  constructor(tag) {
    this.tag = tag;
    this.children = [];
    this.attributes = {};
    this.text = '';
  }
  append(...children) { this.children.push(...children); }
  replaceChildren(...children) { this.children = children; }
  set textContent(text) { this.text = text; this.replaceChildren(); }
  get textContent() { return this.text + this.children.map(child => child.textContent).join(''); }
  set innerHTML(_) { assert.fail('HTML sink'); }
  setAttribute(name, value) { this.attributes[name] = value; }
  getAttribute(name) { return this.attributes[name]; }
  removeAttribute(name) { delete this.attributes[name]; }
  contains(node) { return this === node || this.children.some(child => child.contains(node)); }
  all(tag) { return (this.tag === tag ? [this] : []).concat(this.children.flatMap(child => child.all(tag))); }
  focus() { document.activeElement = this; }
}

const slot = new Element('div');
const outside = new Element('input');
const document = { createElement: tag => new Element(tag), activeElement: outside };
let selected;
const selection = {
  selectAllChildren(node) { selected = node; },
  toString() { return selected.textContent; }
};
const window = { getSelection: () => selection };
const navigator = {};
const timers = new Set();
function setTimeout(fn, delay) {
  assert.equal(delay, 1800);
  timers.add(fn);
  return fn;
}
function clearTimeout(fn) { timers.delete(fn); }
function expire() {
  assert.equal(timers.size, 1);
  const [fn] = timers;
  timers.delete(fn);
  fn();
}
vm.runInNewContext(fs.readFileSync(__dirname + '/../page/console-first.js', 'utf8'),
  { document, window, navigator, setTimeout, clearTimeout });

const verified = process.argv[2] ? JSON.parse(process.argv[2]) : {
  engines: [{ label: 'Claude', state: 'ready' }, { label: 'Antigravity', state: 'unknown' },
    { label: 'Codex', state: 'missing' }],
  guidance: { label: 'Codex', reason: 'codex was not found on PATH.', copyCommand: 'npm i -g @openai/codex' }
};
const { engines, guidance } = verified;
const buttons = () => slot.all('button');

async function test() {
  const render = window.MarshalConsoleFirst(slot);
  for (const input of [undefined, null, {}, { engines: [] }, { engines: [null, { label: ' ' }], guidance }]) {
    render(input);
    assert.ok(slot.hidden);
    assert.equal(slot.textContent, '');
  }
  render({ engines: [{ label: 'OpenCode (worker only)', state: 'ready' }] });
  assert.equal(slot.all('li')[0].textContent, '✓OpenCode (worker only)ready');
  assert.equal(buttons().length, 0);
  render({ engines: [{ label: '<img>', state: 'unexpected' }], copyCommand: guidance.copyCommand });
  assert.match(slot.textContent, /<img>unknown/);
  assert.equal(slot.all('img').length, 0);
  for (const input of [
    { engines }, { engines, guidance: { ...guidance, label: 'Claude' } },
    { engines, guidance: { ...guidance, label: 'Antigravity' } },
    { engines, guidance: { ...guidance, reason: '' } },
    { engines, guidance: { ...guidance, copyCommand: guidance.copyCommand + '\nother' } },
    { engines: [...engines, engines[2]], guidance }
  ]) {
    render(input);
    assert.equal(buttons().length, 0);
    assert.equal(slot.all('code').length, 0);
    assert.equal(slot.all('p').length, 0);
  }

  const command = 'example-tool setup <literal>';
  render({ engines, guidance: { ...guidance, copyCommand: command } });
  assert.equal(slot.all('code')[0].textContent, command);
  assert.equal(slot.all('literal').length, 0);
  render(verified);
  assert.equal(slot.hidden, false);
  assert.deepEqual(slot.all('li').map(row => row.textContent),
    ['✓Claudeready', '?Antigravityunknown', '×Codexmissing']);
  assert.equal(slot.all('p')[0].textContent, 'Codex is not installed on this computer.');
  assert.equal(slot.all('code')[0].textContent, 'npm i -g @openai/codex');
  assert.equal(buttons().length, 1);
  const [copy] = buttons();
  assert.equal(document.activeElement, outside);
  copy.focus();
  await copy.onclick();
  assert.equal(copy.textContent, 'Selected');
  assert.equal(selected, slot.all('code')[0]);
  expire();
  assert.equal(copy.textContent, 'Copy');
  const writes = [];
  navigator.clipboard = { writeText: async text => { writes.push(text); } };
  await copy.onclick();
  assert.deepEqual(writes, [guidance.copyCommand]);
  assert.equal(copy.textContent, 'Copied');
  render(JSON.parse(JSON.stringify(verified)));
  assert.equal(buttons()[0], copy);
  assert.equal(document.activeElement, copy);

  const [oldReset] = timers;
  await copy.onclick();
  oldReset();
  assert.equal(copy.textContent, 'Copied');
  expire();
  assert.equal(copy.textContent, 'Copy');
  await copy.onclick();
  const [obsolete] = timers;
  render({ engines });
  assert.equal(timers.size, 0);
  render(verified);
  const replacement = buttons()[0];
  replacement.focus();
  await replacement.onclick();
  obsolete();
  assert.equal(replacement.textContent, 'Copied');
  expire();
  assert.equal(replacement.textContent, 'Copy');

  let rejectCopy;
  navigator.clipboard.writeText = () => new Promise((_, reject) => { rejectCopy = reject; });
  const pending = replacement.onclick();
  selected = null;
  render({ engines });
  rejectCopy(new Error('denied'));
  await pending;
  assert.equal(selected, null);
  assert.equal(document.activeElement, slot.all('h2')[0]);
  render(null);
  assert.ok(slot.hidden);

  let calls = 0, rejectCheck;
  outside.focus();
  const update = window.MarshalConsoleFirst(slot, () => {
    calls++;
    return new Promise((_, reject) => { rejectCheck = reject; });
  });
  update(verified);
  assert.equal(calls, 0);
  const [trigger, check] = buttons();
  // Native buttons provide Tab order and Enter/Space activation without global keys.
  for (const button of [trigger, check]) {
    assert.equal(button.type, 'button');
    assert.equal(button.tabIndex, undefined);
    assert.equal(button.getAttribute('aria-live'), 'polite');
  }
  trigger.focus();
  const denied = trigger.onclick();
  rejectCopy(new Error('denied'));
  await denied;
  assert.equal(trigger.textContent, 'Selected');
  assert.equal(selected.textContent, guidance.copyCommand);
  assert.equal(document.activeElement, trigger);
  expire();
  assert.equal(trigger.textContent, 'Copy');
  check.focus();
  const checking = check.onclick();
  await check.onclick();
  assert.equal(calls, 1);
  update({ engines: [{ label: 'Codex', state: 'ready' }] });
  rejectCheck(new Error('stale'));
  await checking;
  assert.equal(buttons().length, 1);
  assert.equal(buttons()[0].textContent, 'Check again');
  assert.equal(document.activeElement, buttons()[0]);
  assert.doesNotMatch(slot.textContent, /missing|npm|failed/);
  const failed = buttons()[0].onclick();
  rejectCheck(new Error('private'));
  await failed;
  assert.equal(buttons()[0].textContent, 'Check failed. Try again');
  assert.equal(buttons()[0].getAttribute('aria-disabled'), undefined);

  const missing = [
    { label: 'Claude', state: 'missing', reason: 'Claude was not found on PATH.' },
    { label: 'Antigravity', state: 'missing', reason: "Antigravity (agy) isn't on PATH." },
    { label: 'OpenCode (worker only)', state: 'missing', reason: 'OpenCode was not found on PATH.' }
  ];
  // Marshal's PATH is a word for programmers: the page says what it means.
  const absent = row => row.label.replace(/ \(.*/, '') + ' is not installed on this computer.';
  update({ engines: [...missing, engines[2]], guidance });
  assert.deepEqual(slot.all('p').map(p => p.textContent),
    [...missing.map(absent), 'Codex is not installed on this computer.']);
  assert.deepEqual(slot.all('code').map(code => code.textContent), [guidance.copyCommand]);
  const oldCopy = buttons()[0];
  oldCopy.focus();
  let clipboardCalls = 0;
  navigator.clipboard.writeText = async () => { clipboardCalls++; };
  selected = null;
  for (const row of missing) {
    update({ engines: [row] });
    await oldCopy.onclick();
    assert.equal(clipboardCalls, 0);
    assert.equal(selected, null);
    assert.deepEqual(slot.all('p').map(p => p.textContent), [absent(row)]);
    assert.deepEqual(buttons().map(b => b.textContent), ['Check again']);
    assert.equal(document.activeElement, buttons()[0]);
    assert.equal(slot.all('code').length + slot.all('a').length, 0);
    assert.doesNotMatch(slot.textContent, /copy|how to install|npm|curl|http|PATH|\$ /i);
    const before = calls;
    const pendingCheck = buttons()[0].onclick();
    assert.equal(calls, before + 1);
    update({ engines: [{ ...row, state: 'unknown' }] });
    rejectCheck(new Error('stale'));
    await pendingCheck;
    assert.doesNotMatch(slot.textContent, /PATH|failed|missing/);
  }
  update({ engines: [{ ...missing[0], reason: 'invalid\nline' }] });
  assert.equal(slot.all('p').length, 0);
  update({ engines: [{ label: 'Claude', state: 'missing' }] });
  assert.equal(slot.all('p').length, 0);
  assert.deepEqual(buttons().map(b => b.textContent), ['Check again']);
  update(undefined);
  assert.equal(slot.textContent, '');
}

test().catch(error => { console.error(error); process.exitCode = 1; });
