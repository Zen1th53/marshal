const assert = require('node:assert/strict');
const fs = require('node:fs');
const test = require('node:test');

const source = fs.readFileSync('page/console-status.js', 'utf8');
const moduleReady = import('data:text/javascript;base64,' + Buffer.from(source).toString('base64'));
const ids = 'mode engine path branch plan task ctx tokens limits host time'.split(' ');
function preset(ID, Name, on) {
  const order = on.concat(ids.filter(id => !on.includes(id)));
  return { ID, Name, Suggested: ID === 'default', Layout: order.map(id => ({ id, enabled: on.includes(id) })) };
}
const presets = [
  preset('default', 'Default', 'mode engine path branch plan task limits host'.split(' ')),
  preset('lean', 'Lean', ['engine', 'branch', 'ctx']),
  preset('repo', 'Repository', ['path', 'branch', 'engine', 'ctx', 'tokens']),
  preset('full', 'Everything', ids)
];
const preference = { version: 1, advanced: true, layout: presets[0].Layout };
const snapshot = {
  console: { mode: 'manual', run: 'working', status: { tasks: { done: 2, total: 4 }, tokens: 0, contextPct: 35 } },
  marshal: { provider: 'test', model: 'one', weeklyPct: 0, limit5hPct: -1 },
  top: { clock: '2026-01-01T12:01:00Z' }, limits: [{ provider: 'test', plan: 'trial' }],
  system: { cpuPct: 12, tempC: 55 }
};
const repository = { path: '<folder>', branch: 'topic', dirty: 0 };

// Deterministic widths let us exercise every breakpoint without a browser.
class Element {
  children = [];
  dataset = {};
  attrs = {};
  clientWidth = 1440;
  textContent = '';
  hidden = false;
  append(...nodes) { this.children.push(...nodes); }
  replaceChildren(...nodes) { this.children = nodes; }
  insertBefore(node, before) {
    this.children = this.children.filter(child => child !== node);
    this.children.splice(before ? this.children.indexOf(before) : this.children.length, 0, node);
  }
  get firstChild() { return this.children[0]; }
  get scrollWidth() { return this.children.filter(child => !child.hidden).length * 100; }
  setAttribute(key, val) { this.attrs[key] = val; }
  contains(target) { return target === this || this.children.some(child => child.contains(target)); }
  focus() { document.activeElement = this; this.onfocus?.(); }
  click() { if (!this.disabled) { this.focus(); this.onclick(); } }
  showModal() { this.open = true; }
  close() { this.open = false; }
}
global.document = { createElement: () => new Element() };
global.ResizeObserver = class {
  constructor(callback) { this.callback = callback; }
  observe(line) { this.line = line; line.resize = this.callback; }
  disconnect() { delete this.line.resize; }
};

async function mount(callbacks = {}) {
  const { renderStatus } = await moduleReady;
  const root = new Element();
  const options = { snapshot, presets, preference, repository, callbacks };
  const api = renderStatus(root, options);
  const [dock, editor] = root.children;
  const [line, info] = dock.children;
  const [header, cards, heading, current, list] = editor.children;
  const shown = () => line.children.filter(el => !el.hidden).map(el => el.dataset.id || 'alternate');
  return { root, api, options, line, info, editor, header, cards: cards.children, heading, current, list, shown };
}

test('standalone assets, four live layouts and no implicit activation', async () => {
  const html = fs.readFileSync('page/index.html', 'utf8');
  assert.match(html, /href="\/console-status.css"/);
  assert.doesNotMatch(html, /src="\/console-status.js"/);
  const { api, options, editor, header, cards, shown, current } = await mount();
  assert.ok(!editor.open);
  api.open();
  assert.equal(document.activeElement, header.children[1]);
  assert.equal(cards.length, 4);
  for (const [i, card] of cards.entries()) {
    card.click();
    assert.equal(card.firstChild.textContent, presets[i].Name);
    assert.equal(card.attrs['aria-pressed'], 'true');
    assert.equal(cards.filter(c => c.attrs['aria-pressed'] === 'true').length, 1);
    assert.equal(document.activeElement, card);
    const on = presets[i].Layout.filter(item => item.enabled).map(item => item.id);
    assert.deepEqual(shown(), on.includes('mode') ? on : ['mode', ...on]);
    assert.equal(current.children.length, on.length);
  }
  api.update({ ...options, snapshot: { ...snapshot, marshal: { model: 'two' } } });
  for (const card of cards) assert.ok(card.children[1].children.some(el => el.textContent === 'two'));
  header.children[1].click();
  assert.equal(editor.open, false);
});

test('local toggle, focused move, boundaries and drag preserve the complete preference', async () => {
  let next;
  const { cards, list, heading, shown } = await mount({ change: value => { next = value; } });
  const original = JSON.stringify(presets);
  cards[3].click();
  const row = list.children[2];
  row.firstChild.click();
  assert.equal(row.firstChild.attrs['aria-checked'], 'false');
  assert.equal(heading.firstChild.hidden, false);
  assert.ok(!shown().includes('path'));
  assert.equal(document.activeElement, row.firstChild);
  row.children[1].click();
  assert.equal(document.activeElement, row.children[1]);
  row.children[1].click();
  assert.equal(document.activeElement, row.firstChild);
  assert.equal(row.children[1].disabled, true);
  row.children[2].click();
  assert.equal(list.children[1], row);
  row.ondragstart({ dataTransfer: { setData() {} } });
  list.children[10].ondrop({ preventDefault() {} });
  assert.equal(list.children[10], row);
  assert.equal(row.children[2].disabled, true);
  assert.deepEqual(next.layout[10], { id: 'path', enabled: false });
  assert.equal(next.version, 1);
  assert.equal(next.advanced, true);
  assert.equal(JSON.stringify(presets), original);
});

test('fit drops whole segments and restores user order, including compact and alternate access', async () => {
  let calls = 0;
  const { api, root, line, shown, cards, list, info } = await mount({ engine: () => calls++ });
  cards[3].click();
  list.children[3].children[1].click();
  const order = shown();
  assert.equal(order[2], 'branch');
  const kept = order.slice();
  for (const id of ['time', 'tokens', 'plan', 'path', 'branch', 'ctx', 'task', 'limits', 'engine']) {
    line.clientWidth = (kept.length - 1) * 100;
    line.resize();
    kept.splice(kept.indexOf(id), 1);
    assert.deepEqual(shown(), id === 'engine' ? ['mode', 'alternate'] : kept);
    assert.ok(line.scrollWidth <= line.clientWidth);
  }
  line.clientWidth = 1440;
  line.resize();
  assert.deepEqual(shown(), order);
  list.children[0].firstChild.click();
  list.children[1].firstChild.click();
  assert.equal(line.firstChild.dataset.compact, 'true');
  line.firstChild.click();
  assert.match(info.textContent, /fixed.*next goal/);
  assert.ok(!shown().includes('engine'));
  line.children.at(-1).click();
  assert.equal(calls, 1);
  api.destroy();
  assert.equal(root.children.length, 0);
  assert.ok(!line.resize);
});

test('unknown readings, stale limits, thermal relevance and revoked capabilities', async () => {
  let calls = 0;
  const { api, options, cards, shown, current, line } = await mount({ engine: () => calls++ });
  cards[3].click();
  line.children[1].click();
  assert.equal(calls, 1);
  const values = () => current.children.map(el => el.textContent);
  assert.ok(values().includes('0') && values().includes('wk 0%'));
  assert.ok(values().includes('2/4 ███░░') && values().includes('━━35%━━━━'));
  assert.ok(values().includes('cpu 12%') && !values().join().includes('°C'));
  api.update({ ...options, callbacks: {}, snapshot: { ...snapshot,
    console: { status: { thermalGuard: true, limitsStale: true } } } });
  assert.ok(values().includes('cpu 12% 55°C'));
  assert.ok(values().includes('wk 0% stale'));
  line.children[1].click();
  assert.equal(calls, 1);
  api.update({ ...options, callbacks: {}, repository: undefined, snapshot: {
    console: { run: 'working', status: {} }, system: { cpuPct: -1, tempC: -1 } } });
  assert.deepEqual(shown(), ['mode']);
  assert.deepEqual(values(), ['Mode']);
});

test('last host drops without a switch capability and data refresh preserves editor focus', async () => {
  const { api, options, line, shown, cards, list, current } = await mount();
  api.open();
  cards[3].click();
  line.clientWidth = 100;
  line.resize();
  assert.deepEqual(shown(), ['mode']);
  const toggle = list.children[3].firstChild;
  toggle.focus();
  api.update({ ...options, preference: { ...preference, layout: presets[3].Layout }, snapshot: {
    ...snapshot, marshal: { ...snapshot.marshal, modelDefault: true },
    limits: [...snapshot.limits, { provider: 'test', dispatch: true, plan: 'active' }]
  } });
  assert.equal(document.activeElement, toggle);
  const values = current.children.map(el => el.textContent);
  assert.ok(values.includes('active') && !values.includes('trial'));
  assert.ok(values.includes('test one (default)'));
  line.clientWidth = 1440;
  line.resize();
  assert.deepEqual(shown(), ids);
});
