const assert = require('node:assert/strict');
const fs = require('node:fs');
const test = require('node:test');

const source = fs.readFileSync('page/console-engines.js', 'utf8').replace(/^export /gm, '') +
  fs.readFileSync('page/console-status.js', 'utf8').replace(/^import .*$/m, '');
const css = fs.readFileSync('page/console-status.css', 'utf8');
const moduleReady = import('data:text/javascript;base64,' + Buffer.from(source).toString('base64'));
const ids = 'mode engine path branch plan task ctx tokens limits resets rate turn host time'.split(' ');

function preset(ID, Name, on) {
  const order = on.concat(ids.filter(id => !on.includes(id)));
  return { ID, Name, Suggested: ID === 'default', Layout: order.map(id => ({ id, enabled: on.includes(id) })) };
}

const presets = [
  preset('default', 'Default', 'mode engine path branch plan task limits rate host'.split(' ')),
  preset('lean', 'Lean', ['engine', 'branch', 'ctx']),
  preset('repo', 'Repository', ['path', 'branch', 'engine', 'ctx', 'tokens']),
  preset('full', 'Everything', ids)
];
const preference = { version: 1, advanced: true, layout: presets[0].Layout };

// The Board's limits and resets as it writes them; used is null for a window
// it does not know. Texts with a reset time come from the case itself.
function limitsWire(used5h, usedWk, stale) {
  const mark = stale ? ' stale' : '';
  const parts = [['5h', used5h], ['wk', usedWk]].filter(([, used]) => used !== null)
    .map(([name, used]) => name + ' ' + used + '% used');
  const short = used5h !== null && !(usedWk > used5h) ? parts[0] : parts.at(-1);
  return { full: parts.join(' · ') + mark, medium: parts.join(' · ') + mark, short: short + mark, ...(stale && { stale }) };
}
const oneAccount = {
  limits: { full: '5h 42% used (1h05m) · wk 80% used (2d3h)', medium: '5h 42% used · wk 80% used', short: 'wk 80% used',
    timed: true, reset5h: '2026-03-02T14:05:00Z', resetWk: '2026-03-04T16:00:00Z' },
  resets: { full: 'resets 2d3h (Mar 4 16:00)', medium: 'resets 2d3h', short: 'resets 2d3h', at: '2026-03-04T16:00:00Z' }
};
const roomTexts = { full: 'room 1/3 ?1 · next dev…@example.com 1h05m (14:05)', medium: 'room 1/3 ?1 · next dev…@example.com 1h05m', short: 'next 1h05m' };
// The service sends "N% used"; the line says what is left.
const left = words => words.replace(/(\d+)% used/g, (_, used) => 100 - used + '% left');
const severalAccounts = { limits: oneAccount.limits, resets: { ...roomTexts, tone: 'warn',
  besideLimits: { ...roomTexts, tone: 'warn' }, at: '2026-03-02T14:05:00Z' } };
const sentAt = '2026-03-02T13:00:00Z';

const snapshot = {
  console: { mode: 'manual', run: 'working', status: { tasks: { done: 2, total: 4 }, tokens: 812, rate: 42, contextPct: 35,
    turn: { startedAt: '2026-01-01T12:00:00Z', endedAt: '2026-01-01T12:00:09Z', firstWords: 'first words 1.2s' },
    limits: limitsWire(null, 100), resets: { full: 'resets soon', medium: 'resets soon', short: 'resets soon' } } },
  marshal: { provider: 'test', model: 'one' },
  top: { clock: '2026-01-01T12:01:00Z' },
  limits: [{ provider: 'test', plan: 'trial' }],
  system: { cpuPct: 12, tempC: 55 }
};
const repository = { path: '<folder>', branch: 'topic', dirty: 0 };

function classesOf(el) {
  const raw = el.className || el.attrs.class || '';
  return raw ? raw.split(/\s+/).filter(Boolean) : [];
}

function hasClass(el, name) {
  return classesOf(el).includes(name);
}

function findAll(root, pred, out = []) {
  for (const child of root.children) {
    if (pred(child)) out.push(child);
    findAll(child, pred, out);
  }
  return out;
}

function find(root, pred) {
  return findAll(root, pred)[0] || null;
}

// Content-aware width model mirroring console-status.css at desktop (>640px) and phone (<=640px).
function measureNode(el, ctx) {
  if (el.hidden) return 0;
  if (hasClass(el, 'cs-other') && (ctx.phone || ctx.compact)) return 0;
  if (hasClass(el, 'cs-swap') && (ctx.narrow || (!ctx.phone && !ctx.compact))) return 0;
  if (hasClass(el, 'cs-model') && ctx.phone && ctx.hasProvider) return 0;
  if (hasClass(el, 'cs-chevron')) return ctx.phone ? 0 : 12;
  if (hasClass(el, 'cs-workers') && ctx.workers === false) return 0;
  if (ctx.itemId === 'limits' && hasClass(el, 'cs-sk')) return 0;
  if (hasClass(el, 'cs-viz') && ctx.bars === false) return 0;
  if (hasClass(el, 'cs-gauge')) return 44;
  if (hasClass(el, 'cs-meter')) return 36;
  if (hasClass(el, 'cs-ticks')) {
    const n = el.children.length;
    return n * 7 + Math.max(0, n - 1) * 2;
  }
  if (hasClass(el, 'cs-bars')) return 20;
  if (hasClass(el, 'cs-thermo')) return 10;
  if (hasClass(el, 'cs-ic')) return 13;
  if (el.children.length === 0) {
    return Math.ceil((el.textContent || '').length * 7.5);
  }
  const hasProvider = ctx.hasProvider || el.children.some(child => hasClass(child, 'cs-provider'));
  const nextCtx = { ...ctx, hasProvider };
  let sum = 0;
  let visibleParts = 0;
  for (const child of el.children) {
    const w = measureNode(child, nextCtx);
    if (w > 0) {
      sum += w;
      visibleParts++;
    }
  }
  const gap = hasClass(el, 'cs-chip') && ctx.itemId === 'path' ? 0 : 6;
  if (visibleParts > 1) sum += (visibleParts - 1) * gap;
  return sum;
}

function measureButton(el, phone, bars, workers) {
  if (el.hidden) return 0;
  const itemId = el.dataset.id || '';
  const compact = el.dataset.compact === 'true';
  const narrow = el.dataset.narrow === 'true';
  const inner = measureNode(el, { phone, compact, narrow, itemId, bars, workers, hasProvider: false });
  const pad = itemId === 'mode' ? (narrow ? 8 : 24) : (phone ? 16 : 24);
  return Math.max(44, inner + pad);
}

class Element {
  constructor(tag = 'div') {
    this.tagName = tag;
    this.children = [];
    this.dataset = {};
    this.attrs = {};
    this.style = {};
    this.clientWidth = 1800;
    this.textContent = '';
    this.className = '';
    this.hidden = false;
  }
  append(...nodes) {
    for (const node of nodes) node.parentElement = this;
    this.children.push(...nodes);
  }
  replaceWith(node) {
    const siblings = this.parentElement.children;
    siblings[siblings.indexOf(this)] = node;
    node.parentElement = this.parentElement;
  }
  replaceChildren(...nodes) { this.children = nodes; }
  addEventListener(type, handler) { (this.listeners ||= {})[type] = handler; }
  removeChild(node) { this.children.splice(this.children.indexOf(node), 1); }
  removeAttribute(key) { delete this.attrs[key]; }
  insertBefore(node, before) {
    this.children = this.children.filter(child => child !== node);
    this.children.splice(before ? this.children.indexOf(before) : this.children.length, 0, node);
  }
  get firstChild() { return this.children[0]; }
  get scrollWidth() {
    const phone = this.dataset.phone === 'true';
    let total = 0;
    for (const child of this.children) {
      if (child.hidden) continue;
      total += measureButton(child, phone, this.dataset.bars !== 'false', this.dataset.workers !== 'false');
    }
    return total;
  }
  querySelector(key) { return find(this, el => hasClass(el, key.slice(1))); }
  setAttribute(key, val) {
    this.attrs[key] = String(val);
    if (key === 'class') this.className = String(val);
  }
  getAttribute(key) { return this.attrs[key] ?? null; }
  contains(target) { return target === this || this.children.some(child => child.contains(target)); }
  focus() { document.activeElement = this; this.onfocus?.(); }
  click() { if (!this.disabled) { this.focus(); this.onclick(); } }
  showModal() { this.open = true; }
  close() { this.open = false; }
}

const byId = new Map();
const keyListeners = new Set();
test.afterEach(() => keyListeners.clear());
global.document = {
  documentElement: new Element('html'),
  addEventListener(type, handler, capture) {
    if (type === 'keydown' && capture) keyListeners.add(handler);
  },
  removeEventListener(type, handler, capture) {
    if (type === 'keydown' && capture) keyListeners.delete(handler);
  },
  createElement: tag => new Element(tag),
  createElementNS: (_ns, tag) => new Element(tag),
  getElementById: id => byId.get(id) || null
};
global.ResizeObserver = class {
  constructor(callback) { this.callback = callback; }
  observe(line) { this.line = line; line.resize = this.callback; }
  disconnect() { delete this.line.resize; }
};

async function mount(callbacks = {}, extra = {}) {
  byId.clear();
  const { renderStatus } = await moduleReady;
  const root = new Element();
  const options = { snapshot, presets, preference, repository, callbacks, ...extra };
  const api = renderStatus(root, options);
  const [dock, editor] = root.children;
  const [line, info] = dock.children;
  const [header, cards, heading, current, list] = editor.children;
  const shown = () => line.children.filter(el => !el.hidden).map(el => el.dataset.id || 'alternate');
  const item = id => line.children.find(el => el.dataset.id === id);
  return { root, api, options, line, info, editor, header, cards: cards.children, heading, current, list, shown, item };
}

// What a part of the line, or of an example, says in words.
const text = el => (el.textContent || '') + el.children.map(text).filter(Boolean).join(' ');
const value = el => el.querySelector('.cs-val').textContent;

// Every item on the line shows a number or a word, whatever its width.
function readable(line) {
  const ctx = { phone: line.dataset.phone === 'true', bars: line.dataset.bars !== 'false' };
  for (const el of line.children) {
    if (el.hidden || !hasClass(el, 'cs-item')) continue;
    const itemId = el.dataset.id;
    const words = findAll(el, n => n.children.length === 0 && /[A-Za-z0-9]/.test(n.textContent) &&
      measureNode(n, { ...ctx, itemId }) > 0);
    const values = itemId === 'task' || itemId === 'ctx' || itemId === 'limits' ? words.filter(n => /\d/.test(n.textContent)) : words;
    assert.ok(values.length, itemId + ' shows only a drawing at ' + line.clientWidth);
  }
}

test('equal frames keep status children and a changed reading updates only its segment', async () => {
  const { api, options, line, item } = await mount({}, { preference: { ...preference, layout: presets[3].Layout } });
  const before = line.children.filter(el => el.dataset.id).map(el => [el.dataset.id, [...el.children]]);
  const status = { ...snapshot.console.status };
  const refresh = () => api.update({ ...options, snapshot: { ...snapshot, console: { ...snapshot.console, status } } });
  refresh();
  for (const [id, children] of before) children.forEach((child, i) => assert.equal(item(id).children[i], child, id));
  status.tokens++;
  refresh();
  for (const [id, children] of before) {
    if (id === 'tokens') assert.notEqual(item(id).firstChild, children[0]);
    else children.forEach((child, i) => assert.equal(item(id).children[i], child, id));
  }
});

test('only a changed reading moves, never the clock or reduced motion', async t => {
  let reduce = false;
  globalThis.matchMedia = () => ({ matches: reduce });
  t.after(() => { delete globalThis.matchMedia; });
  const { api, options, line, item } = await mount({}, { preference: { ...preference, layout: presets[3].Layout } });
  const update = pct => api.update({ ...options, now: new Date(2026, 0, 1, 12, pct),
    snapshot: { ...snapshot, console: { ...snapshot.console, status: { ...snapshot.console.status, contextPct: pct } } } });
  const changed = () => line.children.filter(el => el.dataset.changed).map(el => el.dataset.id);
  assert.deepEqual(changed(), []);
  update(36);
  assert.deepEqual(changed(), ['ctx']);
  const text = item('ctx').querySelector('.cs-val');
  text.onanimationend();
  update(36);
  assert.deepEqual(changed(), []);
  reduce = true;
  update(37);
  assert.deepEqual(changed(), []);
});

test('narrowing drops the speed, then the time, never brings an item back and keeps every number', async () => {
  const frame = {
    console: { mode: 'manual', run: 'working', status: { tasks: { done: 2, total: 12 }, tokens: 68000, contextPct: 41, rate: 38,
      limits: limitsWire(42, 29) } },
    marshal: { provider: 'claude', model: 'opus' },
    top: { clock: '2026-01-01T12:01:00Z' }, limits: [{ provider: 'claude', plan: 'team' }],
    system: { cpuPct: 34, tempC: 55 }
  };
  for (const id of ['default', 'full']) {
    const layout = id === 'full' ? presets[3].Layout : preset('d', 'D', 'mode engine task limits host time'.split(' ')).Layout;
    const { line, shown, item } = await mount({ engine() {} }, { snapshot: frame, preference: { ...preference, layout },
      repository: { path: '~/work/project', branch: 'main', dirty: 3 } });
    let before = null;
    const gone = [];
    for (let width = 2000; width >= 120; width -= 1) {
      line.clientWidth = width;
      line.resize();
      const now = shown().filter(x => x !== 'alternate');
      if (before) {
        for (const x of now) assert.ok(before.includes(x), x + ' came back at ' + width);
        gone.push(...before.filter(x => !now.includes(x)));
      }
      assert.ok(line.scrollWidth <= width, 'overflow at ' + width);
      readable(line);
      before = now;
    }
    assert.deepEqual(gone.slice(0, 2), id === 'full' ? ['rate', 'time'] : ['time', 'task']);
    line.clientWidth = 2000;
    line.resize();
    assert.ok(shown().includes('time') && line.dataset.phone === 'false' && line.dataset.bars === 'true');
    assert.equal(find(item('limits'), el => hasClass(el, 'cs-val')).textContent, '5h 58% left · wk 71% left');
  }
});

test('the mode says when it can change and opens the choice only between goals', async () => {
  const cap = { op: 'settings/set', target: { kind: 'setting', id: 'work-mode' }, token: 'one-use', values: ['auto', 'manual'] };
  const row = { key: 'work-mode', value: 'manual' };
  const between = { ...snapshot, settings: { rows: [row] }, settingsActions: { capabilities: [cap] } };
  const during = { ...snapshot, settings: { rows: [{ ...row, lockedReason: 'work mode is locked' }] }, settingsActions: { capabilities: [] } };
  const opened = [];
  let answer;
  const { api, options, item, info } = await mount({ mode: el => { opened.push(el); return answer; } }, { snapshot: between });
  const label = () => item('mode').getAttribute('aria-label');
  assert.equal(label(), 'Manual. You can change the mode now; it stays fixed once a goal starts.');
  assert.doesNotMatch(label(), /fixed for this goal/);
  assert.equal(item('mode').getAttribute('aria-haspopup'), 'dialog');
  item('mode').click();
  assert.deepEqual(opened, [item('mode')]);
  assert.equal(info.hidden, true);
  // Without a menu to open, the sentence still answers.
  answer = false;
  item('mode').click();
  assert.equal(info.textContent, label());
  assert.equal(info.hidden, false);
  opened.length = 0;
  api.update({ ...options, snapshot: during });
  assert.equal(label(), 'Manual is fixed for this goal. Finish or close it to choose a mode for the next goal.');
  assert.equal(item('mode').getAttribute('aria-haspopup'), null);
  item('mode').click();
  assert.equal(opened.length, 0);
  assert.equal(info.textContent, label());
  // A read-only page knows neither.
  api.update({ ...options, snapshot });
  assert.equal(label(), 'Manual. The mode is fixed during a goal and can change between goals.');
  api.update({ ...options, snapshot: { ...between, console: { status: {} } } });
  assert.equal(label(), 'Choose Auto or Manual');
});

test('a locked Auto stays in the switch with Soon and answers in place', async () => {
  const sentence = 'Auto is locked for now.';
  const opened = [];
  const { item, info } = await mount({ mode: el => opened.push(el) },
    { snapshot: { ...snapshot, top: { ...snapshot.top, autoLocked: sentence } } });
  const other = find(item('mode'), el => hasClass(el, 'cs-other'));
  assert.equal(other.textContent, 'Auto');
  assert.equal(find(other, el => hasClass(el, 'cs-soon')).textContent, 'Soon');
  assert.ok(find(other, el => hasClass(el, 'cs-lock')), 'the lock is drawn');
  assert.equal(find(item('mode'), el => hasClass(el, 'cs-active')).textContent, 'Manual');
  assert.equal(find(item('mode'), el => hasClass(el, 'cs-swap')), null, 'there is nothing to switch to');
  item('mode').click();
  assert.equal(opened.length, 0);
  assert.equal(info.textContent, 'Manual. ' + sentence);
  assert.equal(info.hidden, false);
});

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
  for (const card of cards) assert.ok(card.children[1].children.some(el => text(el).includes('Two')));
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
  assert.equal(list.children.length, 14);
  list.children[13].ondrop({ preventDefault() {} });
  assert.equal(list.children[13], row);
  assert.equal(row.children[2].disabled, true);
  assert.deepEqual(next.layout[13], { id: 'path', enabled: false });
  assert.equal(next.version, 1);
  assert.equal(next.advanced, true);
  assert.equal(JSON.stringify(presets), original);
});

test('idle clock advances without another frame or polling loop, updating line and Everything preview', async () => {
  const realSetInterval = global.setInterval;
  const realSetTimeout = global.setTimeout;
  let timers = 0;
  global.setInterval = () => { timers++; throw new Error('unexpected setInterval'); };
  global.setTimeout = () => { timers++; throw new Error('unexpected setTimeout'); };
  try {
    const { api, options, cards, current, list, item } = await mount({}, {
      now: new Date(2026, 0, 1, 12, 1)
    });
    api.open();
    cards[3].click();
    assert.equal(item('time').attrs['aria-label'], 'Time · 12:01');
    assert.ok(cards[3].children[1].children.some(el => text(el).includes('12:01')));
    assert.ok(current.children.some(el => text(el).includes('12:01')));

    // Keep editor focus while advancing a minute via tick() with no new frame.
    const toggle = list.children[0].firstChild;
    toggle.focus();
    api.tick(new Date(2026, 0, 1, 12, 2));
    assert.equal(document.activeElement, toggle);
    assert.equal(item('time').attrs['aria-label'], 'Time · 12:02');
    assert.ok(cards[3].children[1].children.some(el => text(el).includes('12:02')));
    assert.ok(current.children.some(el => text(el).includes('12:02')));

    // Same frame redrawn with options.now advanced.
    api.update({ ...options, preference: { ...preference, layout: presets[3].Layout }, now: new Date(2026, 0, 1, 12, 3) });
    assert.equal(item('time').attrs['aria-label'], 'Time · 12:03');
    assert.ok(cards[3].children[1].children.some(el => text(el).includes('12:03')));

    // Existing page client clock (#t-clock) advances while frame stays frozen.
    const sharedClock = new Element('time');
    sharedClock.textContent = '12:04';
    byId.set('t-clock', sharedClock);
    const { now: _omit, ...withoutNow } = options;
    api.update({ ...withoutNow, preference: { ...preference, layout: presets[3].Layout } });
    assert.equal(item('time').attrs['aria-label'], 'Time · 12:04');
    assert.ok(cards[3].children[1].children.some(el => text(el).includes('12:04')));

    sharedClock.textContent = '12:05';
    api.tick();
    assert.equal(item('time').attrs['aria-label'], 'Time · 12:05');
    assert.ok(cards[3].children[1].children.some(el => text(el).includes('12:05')));
    assert.equal(timers, 0);
  } finally {
    global.setInterval = realSetInterval;
    global.setTimeout = realSetTimeout;
  }
});

test('quota percentages are unambiguous % used across exhausted, full, intermediate, stale and unknown states', async () => {
  const { api, options, cards, current, item } = await mount();
  cards[3].click();
  const previewTexts = () => findAll(current, el => hasClass(el, 'cs-val')).map(text);
  const fullPref = { ...preference, layout: presets[3].Layout };

  // Exhausted weekly (0% remaining => 0% left, bad tone, full meter).
  assert.ok(previewTexts().includes('wk 0% left'));
  assert.equal(item('limits').attrs['aria-label'], 'Limits · wk 0% left');
  assert.ok(hasClass(item('limits'), 'cs-bad'));
  assert.equal(find(item('limits'), el => hasClass(el, 'cs-meter')).firstChild.style.transform, 'scaleX(0)');

  // Full / unused weekly (100% remaining => 100% left, normal tone, empty meter).
  api.update({ ...options, preference: fullPref, snapshot: {
    ...snapshot, console: { ...snapshot.console, status: { ...snapshot.console.status, limits: limitsWire(null, 0) } }
  } });
  assert.ok(previewTexts().includes('wk 100% left'));
  assert.equal(item('limits').attrs['aria-label'], 'Limits · wk 100% left');
  assert.ok(!hasClass(item('limits'), 'cs-warn') && !hasClass(item('limits'), 'cs-bad'));
  assert.equal(find(item('limits'), el => hasClass(el, 'cs-meter')).firstChild.style.transform, 'scaleX(1)');

  // Intermediate both windows (independent utilization; tighter 5h triggers warn).
  api.update({ ...options, preference: fullPref, snapshot: {
    ...snapshot, console: { ...snapshot.console, status: { ...snapshot.console.status, limits: limitsWire(80, 62) } }
  } });
  assert.ok(previewTexts().includes('5h 20% left · wk 38% left'));
  assert.equal(item('limits').attrs['aria-label'], 'Limits · 5h 20% left · wk 38% left');
  assert.ok(hasClass(item('limits'), 'cs-warn'));
  assert.equal(find(item('limits'), el => hasClass(el, 'cs-meter')).firstChild.style.transform, 'scaleX(0.2)');

  // Single 5h window with unknown weekly does not fabricate weekly.
  api.update({ ...options, preference: fullPref, snapshot: {
    ...snapshot, console: { ...snapshot.console, status: { ...snapshot.console.status, limits: limitsWire(38, null) } }
  } });
  assert.ok(previewTexts().includes('5h 62% left'));
  assert.ok(!previewTexts().join().includes('wk'));
  assert.equal(item('limits').attrs['aria-label'], 'Limits · 5h 62% left');

  // Stale limits reading keeps explicit % used and stale qualifier.
  api.update({ ...options, preference: fullPref, snapshot: {
    ...snapshot,
    console: { ...snapshot.console, status: { ...snapshot.console.status, limits: limitsWire(null, 60, true) } }
  } });
  assert.ok(previewTexts().includes('wk 40% left stale'));
  assert.equal(item('limits').attrs['aria-label'], 'Limits · wk 40% left stale');
  assert.equal(item('limits').dataset.stale, 'true');

  // Unknown limits omitted completely.
  api.update({ ...options, preference: fullPref, snapshot: {
    ...snapshot, console: { ...snapshot.console, status: { ...snapshot.console.status, limits: undefined } }
  } });
  assert.equal(item('limits'), undefined);
  assert.ok(!previewTexts().some(t => t.includes('wk') || t.includes('5h')));
});

test('phone layout collapses model, gauge and stat details before dropping whole segments, restoring when wide again', async () => {
  assert.match(css, /\[data-theme="light"\]\s+#console-shell/);
  assert.match(css, /@media\s*\(max-width:640px\)/);
  // The hint opens over the composer and must not take its clicks.
  assert.match(css, /\.cs-info \{[^}]*pointer-events:none/);
  assert.match(css, /\.cs-provider\s*\+\s*\.cs-model/);
  // Bars go before numbers; no rule hides a task or CPU number.
  assert.match(css, /\.cs-line\[data-bars="false"\] \.cs-viz \{ display:none; \}/);
  assert.doesNotMatch(css, /data-id="(?:task|host|ctx)"\][^,{]*\.cs-(?:val|cpu-val)[^{]*\{ display:none/);

  const longSnapshot = {
    console: { mode: 'manual', run: 'working', status: { tasks: { done: 2, total: 4 }, tokens: 68000, contextPct: 35,
      limits: limitsWire(null, 62) } },
    marshal: { provider: 'engine-a', model: 'model-long-preview-identifier-build-0001-experimental' },
    top: { clock: '2026-01-01T12:01:00Z' },
    limits: [{ provider: 'engine-a', plan: 'team' }],
    system: { cpuPct: 34, tempC: 55 }
  };
  const repo = { path: '~/work/project', branch: 'main', dirty: 3 };
  const longModel = 'Model Long Preview Identifier Build 0001 Experimental';

  for (const theme of ['dark', 'light']) {
    document.documentElement.setAttribute('data-theme', theme);
    for (const hasEngineCap of [true, false]) {
      let engineCalls = 0;
      const callbacks = hasEngineCap ? { engine: () => engineCalls++ } : {};
      const { api, line, info, cards, list, shown, item } = await mount(callbacks, {
        snapshot: longSnapshot, repository: repo
      });
      line.clientWidth = 2200;
      cards[3].click();
      // Reorder branch earlier to verify user order restoration after resize.
      list.children[3].children[1].click();
      const desktopOrder = shown();
      assert.equal(desktopOrder[2], 'branch');
      assert.equal(line.dataset.phone, 'false');

      const eng = item('engine');
      const chevron = find(eng, el => hasClass(el, 'cs-chevron'));
      assert.equal(eng.getAttribute('aria-haspopup'), hasEngineCap ? 'menu' : null);
      assert.equal(Boolean(chevron), hasEngineCap);
      if (chevron) {
        assert.equal(chevron.getAttribute('aria-hidden'), 'true');
        assert.equal(measureNode(chevron, { phone: false }), 12);
      }
      assert.equal(find(eng, el => hasClass(el, 'cs-provider')).textContent, 'engine-a');
      assert.equal(find(eng, el => hasClass(el, 'cs-model')).textContent, longModel);

      // Shrink to 390px phone width: model collapses so engine and higher-priority segments survive.
      line.clientWidth = 390;
      line.resize();
      assert.equal(line.dataset.phone, 'true');
      assert.equal(item('mode').dataset.compact, 'true');
      assert.ok(line.scrollWidth <= 390);
      const phoneShown = shown();
      if (chevron) {
        assert.equal(measureNode(chevron, { phone: true }), 0);
        assert.equal(eng.getAttribute('aria-haspopup'), 'menu');
        assert.match(css, /\.cs-line\[data-phone="true"\] \.cs-chevron[^{]*\{ display:none; \}/);
      }
      assert.ok(phoneShown.includes('engine'), `${theme}/${hasEngineCap}: engine should stay visible at 390px`);
      assert.ok(!phoneShown.includes('alternate'), `${theme}/${hasEngineCap}: alternate unnecessary while engine fits`);
      assert.ok(phoneShown.includes('host') && !phoneShown.includes('task') && !phoneShown.includes('time'),
        `${theme}/${hasEngineCap}: segments drop by priority, got ${phoneShown}`);
      readable(line);
      assert.equal(eng.attrs['aria-label'], 'Engine and model · engine-a ' + longModel);

      eng.click();
      if (hasEngineCap) {
        assert.equal(engineCalls, 1);
      } else {
        assert.equal(engineCalls, 0);
        assert.equal(info.hidden, false);
        assert.match(info.textContent, /engine-a Model Long Preview/);
      }

      // Extreme narrow width drops engine: alternate only appears when engine capability is authorized.
      line.clientWidth = 110;
      line.resize();
      assert.ok(!shown().includes('engine'));
      assert.equal(shown().includes('alternate'), hasEngineCap);
      assert.equal(line.children.at(-1).getAttribute('aria-haspopup'), hasEngineCap ? 'menu' : null);
      assert.ok(line.scrollWidth <= line.clientWidth);
      if (hasEngineCap) {
        line.children.at(-1).click();
        assert.equal(engineCalls, 2);
      }

      // Restore the desktop width: full user order and desktop state return.
      line.clientWidth = 2200;
      line.resize();
      assert.equal(line.dataset.phone, 'false');
      assert.equal(item('mode').dataset.compact, 'false');
      assert.deepEqual(shown(), desktopOrder);
      api.destroy();
    }
  }
});

test('approved visual indicators render for populated and warning states without fabricating CPU history', async () => {
  const { api, options, cards, line, item, shown } = await mount({}, {
    repository: { path: '~/work/project', branch: 'main', dirty: 3 },
    snapshot: {
      console: { mode: 'manual', run: 'working', status: { tasks: { done: 2, total: 4 }, tokens: 68000, contextPct: 35,
        limits: limitsWire(null, 62) } },
      marshal: { provider: 'engine-b', model: 'std' },
      top: { clock: '2026-01-01T12:01:00Z' },
      limits: [{ provider: 'engine-b', plan: 'pro' }],
      system: { cpuPct: 35, tempC: 55 }
    }
  });
  cards[3].click();
  const fullPref = { ...preference, layout: presets[3].Layout };

  // Branch icon + dirty count, account icon, path leaf.
  const branchEl = item('branch');
  assert.ok(find(branchEl, el => el.tagName === 'svg' && hasClass(el, 'cs-br-ic') && el.attrs['aria-hidden'] === 'true'));
  assert.equal(find(branchEl, el => hasClass(el, 'cs-dirty')).textContent, '?3');
  assert.ok(find(item('plan'), el => el.tagName === 'svg' && hasClass(el, 'cs-acct-ic') && el.attrs['aria-hidden'] === 'true'));
  assert.equal(find(item('path'), el => hasClass(el, 'cs-leaf')).textContent, 'project');

  // Task progress ticks (4 ticks, 2 lit for 2/4).
  const ticks = find(item('task'), el => hasClass(el, 'cs-ticks'));
  assert.equal(ticks.attrs['aria-hidden'], 'true');
  assert.equal(ticks.children.length, 4);
  assert.equal(ticks.children.filter(el => hasClass(el, 'cs-on')).length, 2);

  // Context gauge (35%).
  const gauge = find(item('ctx'), el => hasClass(el, 'cs-gauge'));
  assert.equal(gauge.attrs['aria-hidden'], 'true');
  assert.equal(gauge.firstChild.style.transform, 'scaleX(0.35)');
  assert.equal(item('ctx').attrs['aria-label'], 'Context gauge · 35% used');

  // Quota meter (38% left).
  const meter = find(item('limits'), el => hasClass(el, 'cs-meter'));
  assert.equal(meter.attrs['aria-hidden'], 'true');
  assert.equal(meter.firstChild.style.transform, 'scaleX(0.38)');

  // CPU level bars purely from observed single reading (35% => 2 of 5 lit, no thermometer).
  const bars = find(item('host'), el => hasClass(el, 'cs-bars'));
  assert.equal(bars.attrs['aria-hidden'], 'true');
  assert.equal(bars.dataset.value, '35');
  assert.equal(bars.children.length, 5);
  assert.equal(bars.children.filter(el => hasClass(el, 'cs-on')).length, 2);
  assert.equal(find(item('host'), el => hasClass(el, 'cs-thermo')), null);

  // Warning & bad states: failed task, high context, high limits, high CPU, thermal guard with temp.
  const warning = {
    ...options,
    preference: fullPref,
    repository: { path: '~/work/project', branch: 'main', dirty: 0 },
    snapshot: {
      console: { mode: 'manual', run: 'working', status: { tasks: { done: 2, total: 4, failed: 1 }, contextPct: 92, thermalGuard: true,
        limits: limitsWire(84, 91) } },
      marshal: { provider: 'engine-b', model: 'std' },
      top: { clock: '2026-01-01T12:01:00Z' },
      limits: [{ provider: 'engine-b', plan: 'pro' }],
      system: { cpuPct: 82, tempC: 87 }
    }
  };
  api.update(warning);
  assert.equal(find(item('branch'), el => hasClass(el, 'cs-dirty')), null);
  assert.ok(hasClass(item('task'), 'cs-warn'));
  assert.match(item('task').attrs['aria-label'], /1 failed/);
  assert.ok(hasClass(item('ctx'), 'cs-bad'));
  assert.ok(hasClass(find(item('ctx'), el => hasClass(el, 'cs-gauge')), 'cs-bad'));
  assert.ok(hasClass(item('limits'), 'cs-bad'));
  assert.ok(hasClass(find(item('limits'), el => hasClass(el, 'cs-meter')), 'cs-bad'));
  assert.ok(hasClass(item('host'), 'cs-warn'));
  const hotBars = find(item('host'), el => hasClass(el, 'cs-bars'));
  assert.ok(hasClass(hotBars, 'cs-warn'));
  assert.equal(hotBars.children.filter(el => hasClass(el, 'cs-on')).length, 5);
  assert.ok(find(item('host'), el => el.tagName === 'svg' && hasClass(el, 'cs-thermo')));
  assert.equal(find(item('host'), el => hasClass(el, 'cs-temp-val')).textContent, '87°C');

  // Both windows overflow. Restore the dropped segment when space returns.
  line.clientWidth = 390;
  line.resize();
  assert.deepEqual(shown(), ['mode', 'engine', 'host']);
  assert.ok(line.scrollWidth <= line.clientWidth);
  line.clientWidth = 1440;
  line.resize();
  assert.ok(shown().includes('limits'));
  line.clientWidth = 390;
  api.update({ ...warning, preference: { ...preference,
    layout: preset('custom', 'Custom', ['mode', 'limits', 'host']).Layout },
    snapshot: { ...warning.snapshot, console: { ...warning.snapshot.console,
      status: { ...warning.snapshot.console.status, limits: limitsWire(null, 91) } } } });
  assert.deepEqual(shown(), ['mode', 'limits', 'host']);
  assert.ok(line.scrollWidth <= line.clientWidth);
  assert.equal(value(item('limits')), 'wk 9% left');
  assert.ok(measureNode(find(item('host'), el => hasClass(el, 'cs-temp-val')), { phone: true, itemId: 'host' }) > 0);

  // Thermal guard without temperature or CPU shows thermometer + Thermal guard, no bars or invented °C.
  api.update({
    ...options,
    preference: fullPref,
    snapshot: {
      console: { mode: 'manual', status: { thermalGuard: true } },
      system: { cpuPct: -1, tempC: -1 }
    }
  });
  assert.equal(find(item('host'), el => hasClass(el, 'cs-bars')), null);
  assert.ok(find(item('host'), el => el.tagName === 'svg' && hasClass(el, 'cs-thermo')));
  assert.equal(find(item('host'), el => hasClass(el, 'cs-temp-val')).textContent, 'Thermal guard');
  assert.ok(!item('host').attrs['aria-label'].includes('°C'));
});

test('the engine keeps its name while there is room and a sign stands in its place without it', async () => {
  const { api, line, shown, item } = await mount({ engine() {} }, { preference: { ...preference,
    layout: preset('lean', 'Lean', ['mode', 'engine']).Layout } });
  const names = new Set();
  for (let width = 400; width >= 40; width--) {
    line.clientWidth = width;
    line.resize();
    assert.equal(shown().includes('alternate'), !shown().includes('engine'), `one of the two at ${width}`);
    if (shown().includes('alternate')) names.add(line.children.at(-1).textContent);
    else names.add(find(item('engine'), el => hasClass(el, 'cs-provider')).textContent);
  }
  assert.deepEqual([...names], [snapshot.marshal.provider, '⚙'], 'the name first, the sign only without room for it');
  api.destroy();
});

test('fit drops whole segments in order, keeps compact mode and alternate engine access', async () => {
  let calls = 0;
  const { api, root, line, shown, cards, list, info } = await mount({ engine: () => calls++ });
  cards[3].click();
  list.children[3].children[1].click();
  const order = shown();
  assert.equal(order[2], 'branch');

  // Verify progressive width reduction drops segments strictly in dropOrder.
  const dropSeq = ['rate', 'time', 'turn', 'tokens', 'plan', 'path', 'branch', 'ctx', 'task', 'resets', 'limits', 'engine'];
  let prev = order.slice();
  for (const id of dropSeq) {
    // Shrink just enough below current scrollWidth until this segment drops.
    let w = line.scrollWidth - 1;
    while (w > 44) {
      line.clientWidth = w;
      line.resize();
      if (!shown().includes(id)) break;
      w -= 5;
    }
    assert.ok(!shown().includes(id), `expected ${id} to drop`);
    assert.ok(line.scrollWidth <= line.clientWidth);
    const removed = prev.filter(x => !shown().includes(x));
    for (const r of removed) {
      assert.ok(dropSeq.indexOf(r) <= dropSeq.indexOf(id) || r === 'host',
        `unexpected early drop of ${r} before ${id}`);
    }
    prev = shown();
  }

  line.clientWidth = 1800;
  line.resize();
  assert.deepEqual(shown(), order);
  list.children[0].firstChild.click();
  list.children[1].firstChild.click();
  assert.equal(line.firstChild.dataset.compact, 'true');
  line.firstChild.click();
  assert.match(info.textContent, /fixed during a goal.*between goals/);
  assert.ok(!shown().includes('engine'));
  assert.ok(!shown().includes('alternate'));
  const remaining = order.filter(id => id !== 'engine');
  assert.deepEqual(shown(), remaining);
  api.switchEngine(new Element('button'));
  assert.equal(calls, 1);
  assert.deepEqual(shown(), remaining);
  list.children[1].firstChild.click();
  assert.deepEqual(shown(), order);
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
  const values = () => findAll(current, el => hasClass(el, 'cs-val') || hasClass(el, 'cs-workers')).map(text);
  assert.ok(values().includes('812 tok') && values().includes('42 t/s') && values().includes('wk 0% left'));
  assert.ok(values().includes('2/4') && values().includes('35%'));
  assert.ok(text(current).includes('cpu 12%') && !text(current).includes('°C'));
  api.update({ ...options, callbacks: {}, snapshot: { ...snapshot,
    console: { status: { thermalGuard: true, limits: limitsWire(null, 100, true) } } } });
  assert.match(text(current), /12%.*55°C/);
  assert.ok(values().includes('wk 0% left stale'));
  line.children[1].click();
  assert.equal(calls, 1);
  api.update({ ...options, callbacks: {}, repository: undefined, snapshot: {
    console: { run: 'working', status: {} }, system: { cpuPct: -1, tempC: -1 } } });
  assert.deepEqual(shown(), ['mode']);
  assert.equal(text(current), 'Mode');
});

test('last host drops without a switch capability and data refresh preserves editor focus', async () => {
  const { api, options, line, shown, cards, list, current } = await mount();
  api.open();
  cards[3].click();
  line.clientWidth = 80;
  line.resize();
  assert.deepEqual(shown(), ['mode']);
  const toggle = list.children[3].firstChild;
  toggle.focus();
  api.update({ ...options, preference: { ...preference, layout: presets[3].Layout }, snapshot: {
    ...snapshot, marshal: { ...snapshot.marshal, modelDefault: true },
    limits: [...snapshot.limits, { provider: 'test', dispatch: true, plan: 'active' }]
  } });
  assert.equal(document.activeElement, toggle);
  const values = text(current);
  assert.ok(values.includes('active') && !values.includes('trial'));
  assert.ok(values.includes('test One (default)'));
  line.clientWidth = 1800;
  line.resize();
  assert.deepEqual(shown(), ids);
});

test('argumentless ticks sample the injected clock once for display, reset and freshness', async () => {
  const start = Date.parse('2026-01-01T12:00:55Z');
  const at = ms => new Date(start + ms).toISOString();
  const frame = {
    ...snapshot,
    now: at(0),
    console: { ...snapshot.console, status: { limits: { ...limitsWire(null, 100), full: 'wk 100% used · resets <1m (12:01)',
      timed: true, resetWk: at(5000) } } },
    limits: [{ provider: 'test', asOf: at(0), freshForSec: 15 }]
  };
  let elapsed = 0, calls = 0;
  const { api, options, item, current } = await mount({}, {
    snapshot: frame, preference: { ...preference, layout: presets[3].Layout },
    now: () => { calls++; return at(elapsed); }
  });
  assert.equal(calls, 1);
  for (const offset of [4999, 5000, 5001, 14999, 15000, 15001]) {
    elapsed = offset;
    calls = 0;
    api.tick();
    assert.equal(calls, 1);
    const time = elapsed < 5000 ? '12:00' : '12:01';
    const label = (elapsed < 5000 ? 'wk 0% left · resets <1m (12:01)' : 'wk reset · awaiting reading') + (elapsed >= 15000 ? ' stale' : '');
    assert.equal(item('time').getAttribute('aria-label'), 'Time · ' + time);
    assert.equal(find(item('limits'), el => hasClass(el, 'cs-val')).textContent, label);
    assert.ok(current.children.some(part => text(part).includes(label)));
  }
  api.tick(at(0));
  assert.equal(calls, 1);
  assert.match(item('limits').getAttribute('aria-label'), /wk 0% left · resets <1m \(12:01\)$/);
  api.update(options);
  assert.equal(calls, 2);
  assert.match(item('limits').getAttribute('aria-label'), /wk reset · awaiting reading stale$/);
  api.destroy();
});

test('quota ages during the same clock minute without a new frame', async () => {
  const asOf = '2026-01-01T12:01:00Z';
  const now = Date.parse(asOf);
  const { api, item, cards, current } = await mount({}, { now,
    snapshot: { ...snapshot, limits: [{ provider: 'test', asOf, freshForSec: 15 }] } });
  api.tick(now + 14999);
  assert.doesNotMatch(item('limits').attrs['aria-label'], /stale/);
  api.tick(now + 15000);
  assert.equal(item('limits').dataset.stale, 'true');
  assert.match(item('limits').attrs['aria-label'], /stale/);
  assert.match(find(item('limits'), el => hasClass(el, 'cs-val')).textContent, /stale/);
  for (const preview of [current, cards[3].children[1]]) {
    assert.ok(preview.children.some(part => /stale/.test(text(part))));
  }
});

test('phone task ticks and previews reserve full bars for completed work', async () => {
  for (const [done, total, lit] of [[9, 10, 4], [10, 10, 5], [999, 1000, 4]]) {
    const { line, item, current } = await mount({}, { snapshot: {
      console: { mode: 'auto', status: { tasks: { done, total } } } } });
    line.clientWidth = 390;
    line.resize();
    assert.equal(item('task').hidden, false);
    const ticks = find(item('task'), el => hasClass(el, 'cs-ticks'));
    assert.equal(ticks.children.filter(el => hasClass(el, 'cs-on')).length, lit);
    const example = find(current, el => hasClass(el, 'cs-ticks'));
    assert.equal(example.children.filter(el => hasClass(el, 'cs-on')).length, lit);
    assert.ok(text(current).includes(done + '/' + total));
  }
});

test('open chats only show CPU during work or thermal pressure', async () => {
  for (const run of ['ready', 'done', 'working']) {
    for (const thermalGuard of [false, true]) {
      const { shown } = await mount({}, { snapshot: { ...snapshot,
        marshal: { inUse: true }, console: { run, status: { thermalGuard } } } });
      assert.equal(shown().includes('host'), thermalGuard || run === 'working');
    }
  }
});

test('both modes keep authorized keyboard access within 110 pixels', async () => {
  // The narrow selector must include the full phone selector plus the
  // extra state attribute, otherwise the swap glyph wins the cascade.
  const phone = '#console-shell .cs-line[data-phone="true"] .cs-item[data-id="mode"]';
  assert.ok(css.includes(phone + ' .cs-swap { display:inline; }'));
  assert.ok(css.includes(phone + '[data-narrow="true"] .cs-swap { display:none; }'));
  for (const mode of ['auto', 'manual']) {
    for (const authorized of [true, false]) {
      let calls = 0;
      const { line, shown } = await mount(authorized ? { engine: () => calls++ } : {},
        { snapshot: { ...snapshot, console: { mode } } });
      line.clientWidth = 110;
      line.resize();
      assert.deepEqual(shown(), authorized ? ['mode', 'alternate'] : ['mode']);
      assert.ok(line.scrollWidth <= line.clientWidth);
      if (authorized) {
        const button = line.children.at(-1);
        assert.equal(button.tagName, 'button');
        assert.equal(button.type, 'button');
        assert.equal(button.attrs['aria-label'], 'Switch engine');
        button.focus();
        assert.equal(document.activeElement, button);
        button.click();
        assert.equal(calls, 1);
      }
    }
  }
});

test('a frozen frame takes back each figure at its own reset and never invents a fresh one', async () => {
  const now = Date.parse('2026-01-01T12:01:00Z');
  const at = seconds => new Date(now + seconds * 1000).toISOString();
  const { api, item, cards, current } = await mount({}, { now, snapshot: { ...snapshot, now: at(0),
    console: { mode: 'manual', status: { limits: { ...limitsWire(100, 80), full: '5h 100% used (<1m) · wk 80% used (<1m)',
      timed: true, reset5h: at(5), resetWk: at(15) } } },
    // A worker model's own bucket is not the Marshal's.
    limits: [{ provider: 'test', asOf: at(0), rows: [{ window: '5h', percentLeft: 0, resetsAt: at(45), otherModel: true }] }]
  } });
  const limits = item('limits');
  function check(label, peak) {
    assert.equal(item('limits'), limits);
    assert.equal(value(limits), label);
    assert.equal(limits.attrs['aria-label'], 'Limits · ' + label);
    const meter = limits.querySelector('.cs-meter');
    assert.equal(meter && meter.firstChild.style.transform, peak);
    for (const preview of [current, cards[0].children[1], cards[3].children[1]]) {
      assert.ok(preview.children.some(part => text(part).includes(label)));
    }
  }
  check('5h 0% left (<1m) · wk 20% left (<1m)', 'scaleX(0)');
  assert.ok(hasClass(limits, 'cs-bad'));
  api.tick(now + 5000);
  check('5h reset · awaiting reading · wk 20% left (<1m)', 'scaleX(0.2)');
  assert.ok(hasClass(limits, 'cs-warn'));
  api.tick(now + 15000);
  check('5h reset · awaiting reading · wk reset · awaiting reading', null);
  assert.ok(!hasClass(limits, 'cs-warn') && !hasClass(limits, 'cs-bad'));
});

const everything = { ...preference, layout: presets[3].Layout };
const only = (...on) => ({ ...preference, layout: preset('c', 'C', on).Layout });
const statusFrame = (status, extra = {}) => ({ now: sentAt, console: { mode: 'manual', run: 'working', status },
  marshal: { provider: 'codex', model: 'one' }, limits: [{ provider: 'codex', asOf: sentAt }], ...extra });

test('countdowns move with the clock while the Board sends nothing', async () => {
  const start = Date.parse(sentAt), minute = 60000;
  for (const [name, status, moved] of [
    ['one account', oneAccount, {
      0: ['5h 58% left (1h05m) · wk 20% left (2d3h)', 'resets 2d3h (Mar 4 16:00)'],
      1: ['5h 58% left (1h04m) · wk 20% left (2d2h)', 'resets 2d2h (Mar 4 16:00)'],
      5: ['5h 58% left (1h) · wk 20% left (2d2h)', 'resets 2d2h (Mar 4 16:00)'],
      53: ['5h 58% left (12m) · wk 20% left (2d2h)', 'resets 2d2h (Mar 4 16:00)']
    }],
    ['several accounts', severalAccounts, {
      0: ['5h 58% left (1h05m) · wk 20% left (2d3h)', roomTexts.full],
      1: ['5h 58% left (1h04m) · wk 20% left (2d2h)', roomTexts.full.replace('1h05m', '1h04m')],
      64: ['5h 58% left (1m) · wk 20% left (2d1h)', roomTexts.full.replace('1h05m', '1m')]
    }],
    ['one window', { limits: { full: '5h 42% used · resets 1h05m (14:05)', medium: '5h 42% used', short: '5h 42% used',
      timed: true, reset5h: oneAccount.limits.reset5h } }, {
      0: ['5h 58% left · resets 1h05m (14:05)'],
      35: ['5h 58% left · resets 30m (14:05)']
    }],
    // The 5-hour window moves on to what the weekly one still shows.
    ['neighbours', { limits: { full: '5h 42% used (2h05m) · wk 80% used (2h04m)', medium: '5h 42% used · wk 80% used', short: 'wk 80% used',
      timed: true, reset5h: '2026-03-02T15:05:00Z', resetWk: '2026-03-02T15:04:59Z' } }, {
      0: ['5h 58% left (2h05m) · wk 20% left (2h04m)'],
      1: ['5h 58% left (2h04m) · wk 20% left (2h03m)']
    }],
    ['the same time', { limits: { full: '5h 42% used (2h) · wk 80% used (2h)', medium: '5h 42% used · wk 80% used', short: 'wk 80% used',
      timed: true, reset5h: '2026-03-02T15:00:59Z', resetWk: '2026-03-02T15:00:00Z' } }, {
      0: ['5h 58% left (2h) · wk 20% left (2h)'],
      0.5: ['5h 58% left (2h) · wk 20% left (1h59m)']
    }]
  ]) {
    const { api, options, item } = await mount({}, { snapshot: statusFrame(status, { limits: [{ provider: 'codex', asOf: sentAt, freshForSec: 1e6 }] }),
      preference: everything, now: start });
    for (const [after, [limits, resets]] of Object.entries(moved)) {
      api.tick(start + after * minute);
      assert.equal(value(item('limits')), limits, name + ' after ' + after);
      assert.equal(item('limits').attrs['aria-label'], 'Limits · ' + limits);
      if (resets) assert.ok(item('resets').attrs['aria-label'].startsWith('Who resets next · ' + resets), item('resets').attrs['aria-label']);
    }
    // A new frame with its own time is not moved twice.
    api.update({ ...options, now: start });
    assert.equal(value(item('limits')), moved[0][0]);
    api.destroy();
  }
});

test('a passed reset or an old reading ends the resets element until the next frame', async () => {
  const start = Date.parse(sentAt);
  const { api, options, item, line } = await mount({}, { snapshot: statusFrame(oneAccount), preference: only('mode', 'resets'), now: start });
  assert.equal(value(item('resets')), 'resets 2d3h (Mar 4 16:00)');
  api.tick(start + 1800e3); // the reading is 30 minutes old
  assert.equal(item('resets'), undefined);
  api.update({ ...options, snapshot: statusFrame(severalAccounts), now: start + 1800e3 });
  assert.equal(value(item('resets')), roomTexts.full.replace('1h05m', '35m'));
  assert.ok(hasClass(item('resets'), 'cs-warn'));
  api.tick(Date.parse('2026-03-02T14:05:00Z'));
  assert.equal(item('resets'), undefined);
  assert.ok(line.scrollWidth <= line.clientWidth);
});

test('one account: no reset time stands twice on the line, at any width', async () => {
  for (const [name, status] of [['one', oneAccount], ['several', severalAccounts]]) {
    for (const pref of [everything, only('mode', 'engine', 'path', 'limits', 'resets', 'host'), only('mode', 'resets', 'limits')]) {
      const { line, item, shown, current } = await mount({ engine() {} }, { now: Date.parse(sentAt), preference: pref,
        snapshot: statusFrame({ ...status, rate: 42, tokens: 12345, tasks: { done: 2, total: 4 } }, { system: { cpuPct: 20 } }) });
      assert.equal(current.children.some(el => /^resets /.test(el.textContent)), false, 'the preview repeats the time');
      let before = null;
      const tiers = [];
      for (let width = 2200; width >= 120; width -= 1) {
        line.clientWidth = width;
        line.resize();
        assert.ok(line.scrollWidth <= width, 'overflow at ' + width);
        readable(line);
        const now = shown();
        for (const x of now) assert.ok(!before || before.includes(x) || x === 'resets' && name === 'one' || x === 'alternate', x + ' came back at ' + width);
        before = now;
        const limits = now.includes('limits') ? value(item('limits')) : '', resets = now.includes('resets') ? value(item('resets')) : '';
        if (limits && limits !== tiers.at(-1)) tiers.push(limits);
        if (name === 'one') {
          assert.ok(((limits + ' ' + resets).match(/2d3h/g) || []).length <= 1, limits + ' ' + resets);
          assert.ok(!/room|next|codex/i.test(limits + resets));
          if (limits === left(status.limits.full)) assert.equal(resets, '');
        }
      }
      // It shortens before it goes; a tier is only passed over when the next one is needed.
      assert.equal(tiers[0], left(status.limits.full));
      assert.equal(tiers.at(-1), left(status.limits.short));
      assert.deepEqual(tiers, [left(status.limits.full), left(status.limits.medium), left(status.limits.short)].filter(t => tiers.includes(t)));
    }
  }
});

test('a phone line is short and a desktop line is full', async () => {
  const { line, item, shown } = await mount({}, { now: Date.parse(sentAt), preference: only('mode', 'engine', 'limits', 'host'),
    snapshot: statusFrame(oneAccount, { system: { cpuPct: 20 } }) });
  line.clientWidth = 1440;
  line.resize();
  assert.equal(value(item('limits')), left(oneAccount.limits.full));
  line.clientWidth = 390;
  line.resize();
  assert.equal(value(item('limits')), 'wk 20% left');
  assert.deepEqual(shown(), ['mode', 'engine', 'limits', 'host']);
  assert.ok(line.scrollWidth <= 390);
  // What the short text leaves out is one touch away.
  assert.equal(item('limits').attrs['aria-label'], 'Limits · ' + left(oneAccount.limits.full));

  const full = await mount({}, { now: Date.parse(sentAt), snapshot: statusFrame({ ...oneAccount, rate: 42, tasks: { done: 2, total: 4 } },
    { marshal: { provider: 'codex', model: 'gpt-6.2-sol', effort: 'medium' }, system: { cpuPct: 20 },
      limits: [{ provider: 'codex', plan: 'Plus', asOf: sentAt }] }),
    repository: { path: '~/work/project', branch: 'main', dirty: 3 } });
  full.line.clientWidth = 1440;
  full.line.resize();
  assert.equal(value(full.item('limits')), left(oneAccount.limits.full));
  assert.deepEqual(full.shown(), 'mode engine path branch plan task limits rate host'.split(' '));
  // A smaller window loses the times and the long words, not the second limit.
  full.line.clientWidth = 800;
  full.line.resize();
  assert.equal(value(full.item('limits')), left(oneAccount.limits.medium));
  assert.equal(full.line.dataset.phone, 'true');
  full.line.clientWidth = 1600;
  full.line.resize();
  assert.deepEqual(full.shown(), 'mode engine path branch plan task limits rate host'.split(' '));
});

test('several accounts are listed by name, one account never is', async () => {
  const start = Date.parse(sentAt), clock = at => {
    const d = new Date(at);
    return String(d.getHours()).padStart(2, '0') + ':' + String(d.getMinutes()).padStart(2, '0');
  };
  const one = await mount({}, { now: start, preference: only('resets'), snapshot: statusFrame(oneAccount,
    { limits: [{ provider: 'codex', label: '~/.codex', asOf: sentAt, room: { state: 'room' } }] }) });
  assert.equal(one.item('resets').attrs['aria-label'], 'Who resets next · resets 2d3h (Mar 4 16:00)');

  const back = '2026-03-02T14:05:00Z', later = '2026-03-08T14:05:00Z';
  const limits = [
    { provider: 'claude', room: { state: 'room' } },
    { provider: 'codex', label: '~/.codex', asOf: sentAt, room: { state: 'room', name: 'Codex 1' } },
    { provider: 'codex', label: '~/.codex-2', room: { state: 'limited', returnsAt: back, resetsNext: true, name: 'dev…@example.com' } },
    { provider: 'codex', label: '~/.codex-3', room: { state: 'limited', returnsAt: later, name: 'Codex 3' } },
    { provider: 'codex', label: '~/.codex-4', room: { state: 'limited', name: 'Codex 4' } },
    { provider: 'codex', label: '~/.codex-5', room: { state: 'unknown', name: 'Codex 5' } }
  ];
  const { api, item, info } = await mount({}, { now: start, preference: only('resets'), snapshot: statusFrame(severalAccounts, { limits }) });
  item('resets').click();
  assert.equal(info.textContent, [
    'Who resets next · ' + roomTexts.full,
    'Codex 1 · has room now',
    'dev…@example.com · limit reached · back ' + clock(back) + ' (1h05m)',
    'Codex 3 · limit reached · back Mar 8 ' + clock(later) + ' (6d1h)',
    'Codex 4 · limit reached',
    'Codex 5 · unknown'
  ].join('\n'));
  assert.doesNotMatch(info.textContent, /\.codex|claude/);
  assert.match(css, /\.cs-info \{[^}]*white-space:pre-line/);
  api.tick(start + 60000);
  assert.match(info.textContent, /back \d\d:\d\d \(1h04m\)/);
});

test('speed, context, effort and workers show what was measured and hide otherwise', async () => {
  const { api, options, item, line } = await mount({}, { now: Date.parse(sentAt), preference: everything, snapshot: statusFrame({}) });
  const show = (status, extra) => api.update({ ...options, snapshot: statusFrame(status, extra) });
  for (const id of ['rate', 'tokens', 'ctx', 'limits', 'resets', 'task']) assert.equal(item(id), undefined, id);

  for (const [rate, text] of [[42, '42 t/s'], [0, '<1 t/s']]) {
    show({ rate });
    assert.equal(value(item('rate')), text);
    assert.equal(item('rate').attrs['aria-label'],
      'Model speed (t/s) · ' + text + '. Output tokens per second of model time, over the last 10 replies.');
  }
  for (const [tokens, text] of [[812, '812 tok'], [1000, '1k tok'], [12345, '12.3k tok'], [82000, '82k tok'], [999949, '999.9k tok'], [999950, '1M tok'], [1234567, '1.2M tok']]) {
    show({ tokens });
    assert.equal(value(item('tokens')), text);
    assert.equal(item('tokens').attrs['aria-label'], 'Tokens in context · ' + text);
  }
  show({ tokens: 0 });
  assert.equal(item('tokens'), undefined);

  // The window is on the hint only when the provider reports one.
  show({ contextPct: 41 }, { marshal: { provider: 'codex', contextUsed: 82000, contextWindow: 200000 } });
  assert.equal(item('ctx').attrs['aria-label'], 'Context gauge · 41% used · 82k of 200k tokens');
  show({ contextPct: 41 }, { marshal: { provider: 'codex', contextUsed: 82000, contextWindow: 0 } });
  assert.equal(item('ctx').attrs['aria-label'], 'Context gauge · 41% used');

  show({}, { marshal: { provider: 'claude', model: 'opus-4.7', effort: 'high' } });
  assert.equal(item('engine').attrs['aria-label'], 'Engine and model · Claude Opus 4.7 · high');
  assert.equal(item('engine').querySelector('.cs-model').textContent, 'Opus 4.7 · high');
  show({}, { marshal: { provider: 'codex', model: 'gpt-6.2-sol', connection: 'direct' } });
  assert.equal(item('engine').querySelector('.cs-model').textContent, 'GPT 6.2 Sol · direct');
  show({}, { marshal: { provider: 'claude', effort: 'high' } });
  assert.equal(item('engine').attrs['aria-label'], 'Engine and model · Claude');

  const tasks = { done: 2, total: 4, failed: 1 };
  for (const [workers, max, text] of [[3, 12, 'workers 3/12'], [0, 12, ''], [3, undefined, ''], [undefined, 12, '']]) {
    show({ tasks }, { top: { workers }, lanes: { max } });
    assert.equal(item('task').querySelector('.cs-workers')?.textContent || '', text && '· ' + text);
    assert.equal(item('task').attrs['aria-label'], 'Task progress · 2/4, 1 failed' + (text && ', ' + text));
  }
  show({ tasks }, { top: { workers: 3 }, lanes: { max: 12 } });
  line.clientWidth = 200;
  line.resize();
  assert.equal(line.dataset.workers, 'false');
  assert.match(css, /\.cs-line\[data-workers="false"\] \.cs-workers \{ display:none; \}/);
  assert.equal(value(item('task')), '2/4');
});

test('the editor names all thirteen rows and a layout saved before the two new ones looks the same', async () => {
  const older = 'mode engine path branch plan task ctx tokens limits host time'.split(' ');
  const saved = older.filter(id => id !== 'ctx').map(id => ({ id, enabled: true }));
  saved.splice(6, 0, { id: 'ctx', enabled: false });
  const snap = statusFrame({ ...oneAccount, rate: 42, tokens: 12345, tasks: { done: 2, total: 4 } }, { system: { cpuPct: 20 } });
  const seen = [];
  for (const layout of [saved, [...saved, { id: 'resets', enabled: false }, { id: 'rate', enabled: false }]]) {
    const { line, shown, list } = await mount({}, { now: Date.parse(sentAt), snapshot: snap, preference: { ...preference, layout } });
    line.clientWidth = 2200;
    line.resize();
    seen.push(shown().map(id => id + ' ' + line.children.find(el => el.dataset.id === id).attrs['aria-label']));
    if (layout.length < 14) continue;
    assert.equal(list.children.length, 14);
    const names = Object.fromEntries(list.children.map((row, i) => [layout[i].id, row.firstChild.textContent]));
    assert.deepEqual([names.rate, names.resets, names.tokens], ['Model speed (t/s)', 'Who resets next', 'Tokens in context']);
    for (const row of list.children) {
      assert.ok(row.firstChild.textContent);
      assert.doesNotMatch(row.children[1].attrs['aria-label'] + row.children[2].attrs['aria-label'], /undefined/);
    }
  }
  assert.deepEqual(seen[0], seen[1]);
});

test('the frames the Board really sends', { skip: !process.env.STATUS_FRAMES }, async () => {
  const [one, several] = JSON.parse(process.env.STATUS_FRAMES);
  const start = Date.parse(one.now);
  const { api, options, item, current } = await mount({}, { snapshot: one, preference: everything, now: start });
  assert.equal(value(item('limits')), left(one.console.status.limits.full));
  assert.equal(item('resets').hidden, true);
  const words = text(current).replace(/ +/g, ' ');
  for (const part of ['Codex One · high', '2/4 · workers 3/12', '82k tok', '42 t/s']) assert.ok(words.includes(part), part + ' in ' + words);
  assert.equal(item('ctx').attrs['aria-label'], 'Context gauge · 41% used · 82k of 200k tokens');
  assert.equal(item('resets').attrs['aria-label'].includes('\n'), false);
  api.tick(start + 60000);
  assert.equal(value(item('limits')), '5h 58% left (1h04m) · wk 20% left (2d2h)');

  api.update({ ...options, snapshot: several });
  assert.equal(item('resets').hidden, false);
  assert.equal(value(item('resets')), 'room 1/3 ?1 · next dev…@example.com 1h05m (14:05)');
  const lines = item('resets').attrs['aria-label'].split('\n').slice(1);
  assert.equal(lines.length, 3);
  assert.match(lines[1], /^dev…@example\.com · limit reached · back .*\d\d:\d\d \(1h05m\)$/);
  assert.doesNotMatch(lines.join(), /whole\.address|\.codex/);
  api.tick(start + 60000);
  assert.equal(value(item('resets')), 'room 1/3 ?1 · next dev…@example.com 1h04m (14:05)');
});

test('hover Escape leaves composer input alone and releases the listener on dismissal and destroy', async () => {
  const { api, options, item, info } = await mount({}, { now: '2026-01-01T12:01:00Z' });
  const composer = new Element('textarea');
  composer.focus();
  const keys = [];
  composer.onkeydown = event => keys.push(event.key);
  function press(key, isComposing = false) {
    const event = { key, target: composer, isComposing };
    for (const listener of keyListeners) listener(event);
    composer.onkeydown(event);
  }
  const engine = item('engine');
  assert.equal(keyListeners.size, 0);
  engine.onmouseenter();
  assert.equal(keyListeners.size, 1);
  assert.equal(info.hidden, false);
  press('a');
  press('Escape', true);
  assert.equal(info.hidden, false);
  press('Escape');
  assert.deepEqual(keys, ['a', 'Escape', 'Escape']);
  assert.equal(info.hidden, true);
  assert.equal(keyListeners.size, 0);
  api.update(options);
  api.tick('2026-01-01T12:02:00Z');
  assert.equal(info.hidden, true);
  assert.equal(document.activeElement, composer);
  engine.onmouseenter();
  assert.equal(keyListeners.size, 1);
  engine.onmouseleave();
  assert.equal(keyListeners.size, 0);
  engine.onmouseenter();
  assert.equal(info.hidden, false);
  api.destroy();
  assert.equal(keyListeners.size, 0);
  assert.equal(document.activeElement, composer);
});

test('dismissal and action anchors survive refresh and clock ticks', async () => {
  let menu, panel;
  const { api, options, item, line, info } = await mount({
    engine: el => { menu = el; }, details: { limits: el => { panel = el; } }
  }, { now: '2026-01-01T12:01:00Z' });
  const mode = item('mode');
  mode.focus();
  assert.equal(info.hidden, false);
  mode.onkeydown({ key: 'Escape' });
  api.update(options);
  assert.equal(info.hidden, true);
  api.tick('2026-01-01T12:02:00Z');
  assert.equal(document.activeElement, mode);
  assert.equal(info.hidden, true);
  mode.click();
  assert.equal(info.hidden, false);

  item('engine').click();
  api.update({ ...options, snapshot: { ...snapshot, marshal: { ...snapshot.marshal, model: 'two' } } });
  api.tick('2026-01-01T12:03:00Z');
  assert.equal(menu, item('engine'));
  assert.equal(document.activeElement, menu);
  assert.match(menu.getAttribute('aria-label'), /Two/);
  assert.equal(info.hidden, true);
  item('limits').click();
  api.update(options);
  api.tick('2026-01-01T12:04:00Z');
  assert.equal(panel, item('limits'));
  assert.equal(document.activeElement, panel);
  assert.equal(info.hidden, true);

  line.clientWidth = 110;
  line.resize();
  const alternate = line.children.at(-1);
  alternate.click();
  api.update(options);
  api.tick('2026-01-01T12:05:00Z');
  assert.equal(menu, alternate);
  assert.equal(document.activeElement, alternate);
  assert.equal(alternate.hidden, false);
  api.update({ ...options, callbacks: {} });
  assert.equal(alternate.hidden, true);
  assert.equal(document.activeElement, item('mode'));
  assert.equal(alternate.getAttribute('aria-haspopup'), null);
  line.clientWidth = 1440;
  line.resize();
  assert.equal(item('engine').getAttribute('aria-haspopup'), null);
  assert.equal(find(item('engine'), el => hasClass(el, 'cs-chevron')), null);
  item('engine').click();
  assert.equal(menu, alternate);
  assert.equal(info.hidden, false);
});

test('the turn time counts by the page, stands still at the end and gives up the first words first', async () => {
  const frame = turn => ({ ...snapshot, now: sentAt, console: { ...snapshot.console, status: { turn } } });
  const running = { startedAt: '2026-03-02T12:59:55Z' };
  // The clock of this device is an hour ahead of the Board's.
  const start = Date.parse(sentAt) + 3600e3;
  const { api, options, item, line } = await mount({}, { now: start, preference: only('mode', 'turn'), snapshot: frame(running) });
  assert.equal(value(item('turn')), '5s');
  api.tick(start + 60e3);
  assert.equal(value(item('turn')), '1m 05s');
  // The milliseconds of the Board's time count, as in the terminal.
  api.update({ ...options, preference: only('mode', 'turn'), now: start, snapshot: { ...frame(running), now: '2026-03-02T13:00:00.900Z' } });
  api.tick(start + 200);
  assert.equal(value(item('turn')), '6s');
  api.update({ ...options, preference: only('mode', 'turn'), now: start, snapshot: frame(running) });
  api.update({ ...options, preference: only('mode', 'turn'), lost: start + 70e3, now: start + 90e3, snapshot: options.snapshot });
  api.tick(start + 300e3);
  assert.equal(value(item('turn')), '1m 15s', 'the connection was lost');
  const ended = { ...running, endedAt: '2026-03-02T14:01:58Z', firstWords: 'first words 3.2s' };
  api.update({ ...options, preference: only('mode', 'turn'), now: start + 120e3, snapshot: { ...frame(ended), now: '2026-03-02T14:02:00Z' } });
  api.tick(start + 900e3);
  assert.equal(value(item('turn')), '1h 02m 03s · first words 3.2s');
  assert.equal(item('turn').attrs['aria-label'], 'Turn time · 1h 02m 03s · first words 3.2s');
  line.clientWidth = line.scrollWidth - 1;
  line.resize();
  assert.equal(value(item('turn')), '1h 02m 03s');
  api.update({ ...options, preference: only('mode', 'turn'), now: start, snapshot: frame(undefined) });
  assert.equal(item('turn'), undefined);
});

test('the branch, the last answer and the full workers come from the frame', async () => {
  const status = { tasks: { done: 2, total: 4 }, tokens: 16584, answer: 'in 4k · cache 32k · out 6.2k',
    repository: { branch: 'main', dirty: 3, added: 120, removed: 14, pullRequest: 707 } };
  const frame = { ...statusFrame(status), top: { workers: 4 }, lanes: { max: 4 } };
  const { item, line } = await mount({}, { snapshot: frame, repository: undefined, preference: only('mode', 'branch', 'task', 'tokens') });
  const label = id => item(id).attrs['aria-label'];
  assert.equal(label('branch'), 'Branch · main · 3 changed files · lines +120 −14 since the last commit · open pull request #707');
  assert.equal(label('tokens'), 'Tokens in context · 16.6k tok\nLast answer · in 4k · cache 32k · out 6.2k');
  assert.ok(find(item('task'), el => hasClass(el, 'cs-full')));
  line.clientWidth = line.scrollWidth - 1;
  line.resize();
  assert.equal(item('branch').hidden, false);
});

// A mounted line whose limits and context readings the test moves.
async function moving(t, on, status) {
  document.hidden = false;
  t.after(() => { delete document.hidden; document.activeElement = null; });
  const preference = only('mode', ...on);
  const wrap = next => ({ ...statusFrame(next), limits: [] });
  const mounted = await mount({}, { preference, snapshot: wrap(status), now: Date.parse(sentAt) });
  return { ...mounted, set(next, extra = {}) {
    mounted.api.update({ ...mounted.options, preference, snapshot: wrap(next), ...extra });
  } };
}
const layers = el => findAll(el, n => hasClass(n, 'cs-change'));

test('a refresh with new callbacks paints nothing again and the click uses the newest one', async () => {
  const calls = [];
  const callbacks = name => ({ engine: () => calls.push(name), details: { ctx: () => calls.push(name + ' ctx') } });
  const { api, options, line, item } = await mount(callbacks('first'), { preference: { ...preference, layout: presets[3].Layout } });
  const before = line.children.map(el => [el, ...el.children]);
  for (const name of ['second', 'third']) api.update({ ...options, callbacks: callbacks(name) });
  assert.equal(line.children.length, before.length);
  line.children.forEach((el, i) => [el, ...el.children].forEach((n, k) => assert.equal(n, before[i][k], el.dataset.id)));
  assert.ok(!line.children.some(el => el.dataset.changed));
  item('engine').click();
  item('ctx').click();
  assert.deepEqual(calls, ['third', 'third ctx']);
});

test('a label can change alone: the text stays, nothing moves and an open hint follows', async t => {
  const { set, item, info } = await moving(t, ['tokens'], { tokens: 812, answer: 'out 1k' });
  const text = item('tokens').querySelector('.cs-val');
  item('tokens').onmouseenter();
  set({ tokens: 812, answer: 'out 2k' });
  assert.equal(item('tokens').querySelector('.cs-val'), text);
  assert.equal(item('tokens').dataset.changed, undefined);
  assert.equal(item('tokens').attrs['aria-label'], 'Tokens in context · 812 tok\nLast answer · out 2k');
  assert.equal(info.textContent, item('tokens').attrs['aria-label']);
});

test('the focused segment keeps the focus through a new value and a new order on a narrow line', async t => {
  const { api, options, set, item, line, shown } = await moving(t, ['ctx', 'tokens'], { contextPct: 35, tokens: 812 });
  const ctx = item('ctx');
  ctx.focus();
  set({ contextPct: 36, tokens: 812 });
  assert.equal(item('ctx'), ctx);
  assert.equal(document.activeElement, ctx);
  line.clientWidth = line.scrollWidth - 1;
  api.update({ ...options, preference: only('mode', 'tokens', 'ctx'), snapshot: statusFrame({ contextPct: 36, tokens: 812 }) });
  assert.deepEqual(line.children.filter(el => el.dataset.id).map(el => el.dataset.id), ['mode', 'tokens', 'ctx']);
  assert.equal(item('ctx'), ctx, 'a move keeps the element');
  assert.ok(line.scrollWidth <= line.clientWidth, 'it fits');
  assert.ok(shown().includes(document.activeElement.dataset.id), 'the focus is on something that is shown');
  assert.equal(document.activeElement, ctx.hidden ? item('mode') : ctx);
});

test('fast changes leave one layer with the last two values, and an old fade ends nothing', async t => {
  const { set, item } = await moving(t, ['ctx'], { contextPct: 35 });
  set({ contextPct: 36 });
  const first = item('ctx').querySelector('.cs-val');
  set({ contextPct: 37 });
  set({ contextPct: 38 });
  assert.equal(layers(item('ctx')).length, 1);
  assert.equal(layers(item('ctx'))[0].dataset.before, '37%');
  assert.equal(value(item('ctx')), '38%');
  first.onanimationend();
  assert.equal(item('ctx').dataset.changed, 'true', 'the fade of a replaced value is not this one');
  assert.equal(layers(item('ctx')).length, 1);
  item('ctx').querySelector('.cs-val').onanimationend();
  assert.equal(layers(item('ctx')).length, 0);
  assert.equal(item('ctx').dataset.changed, undefined);
  assert.equal(value(item('ctx')), '38%');
});

test('a hidden tab shows the new value without motion and starts none when it comes back', async t => {
  const { set, item } = await moving(t, ['ctx'], { contextPct: 35 });
  document.hidden = true;
  set({ contextPct: 60 });
  assert.equal(value(item('ctx')), '60%');
  assert.equal(layers(item('ctx')).length, 0);
  document.hidden = false;
  set({ contextPct: 60 });
  assert.equal(layers(item('ctx')).length, 0);
});

test('a cancelled fade leaves the new value as an ended one does', async t => {
  const { set, item } = await moving(t, ['ctx'], { contextPct: 35 });
  set({ contextPct: 36 });
  item('ctx').querySelector('.cs-val').listeners.animationcancel();
  assert.equal(layers(item('ctx')).length, 0);
  assert.equal(item('ctx').dataset.changed, undefined);
  assert.equal(value(item('ctx')), '36%');
});

test('limits fade over each warning level in both directions, and an unknown one is not a movement', async t => {
  const limits = (used, stale) => ({ limits: limitsWire(null, used, stale) });
  const { set, item } = await moving(t, ['limits'], limits(50));
  const tone = () => ['warn', 'bad'].find(name => hasClass(item('limits'), 'cs-' + name)) || '';
  const levels = [];
  for (let used = 0; used <= 100; used++) {
    set(limits(used));
    if (levels.at(-1)?.tone !== tone()) levels.push({ used, tone: tone() });
  }
  assert.deepEqual(levels.map(l => l.tone), ['', 'warn', 'bad']);
  const [, warn, bad] = levels.map(l => l.used);
  for (const [from, to, crossed] of [
    [warn - 1, warn, true], [warn, warn - 1, true], [bad - 1, bad, true], [bad, bad - 1, true],
    [warn - 2, warn - 1, false], [warn + 1, warn, false], [bad, bad + 1, false]
  ]) {
    set(limits(from));
    set(limits(to));
    assert.equal(item('limits').dataset.changed, 'true', from + ' to ' + to);
    assert.equal(item('limits').dataset.crossed, crossed ? 'true' : undefined, from + ' to ' + to);
    item('limits').querySelector('.cs-val').onanimationend();
    assert.equal(item('limits').dataset.crossed, undefined);
  }

  // Stale: the same figure with the word, and no crossing.
  set(limits(warn));
  set(limits(warn, true));
  assert.equal(value(item('limits')), 'wk ' + (100 - warn) + '% left stale');
  assert.equal(item('limits').dataset.stale, 'true');
  assert.equal(item('limits').dataset.crossed, undefined);

  // Unknown: the figure is gone, without a bar and without a fade to nothing.
  set({ limits: { ...limitsWire(null, bad), resetWk: sentAt } });
  assert.equal(value(item('limits')), 'wk reset · awaiting reading');
  assert.equal(item('limits').querySelector('.cs-meter'), null);
  assert.equal(layers(item('limits')).length, 0);
  set(limits(5));
  assert.equal(layers(item('limits')).length, 0, 'the first figure after an unknown one');
  set({});
  assert.equal(item('limits'), undefined);
});
