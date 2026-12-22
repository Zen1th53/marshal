const assert = require('node:assert/strict');
const fs = require('node:fs');
const test = require('node:test');

const source = fs.readFileSync('page/console-status.js', 'utf8');
const css = fs.readFileSync('page/console-status.css', 'utf8');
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
  if (hasClass(el, 'cs-short') && !ctx.phone) return 0;
  if (ctx.itemId === 'limits' && ctx.phone && (hasClass(el, 'cs-sk') || hasClass(el, 'cs-val'))) return 0;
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
  if (hasClass(el, 'cs-chip')) sum += ctx.phone ? 14 : 18;
  return sum;
}

function measureButton(el, phone, bars) {
  if (el.hidden) return 0;
  const itemId = el.dataset.id || '';
  const compact = el.dataset.compact === 'true';
  const narrow = el.dataset.narrow === 'true';
  const inner = measureNode(el, { phone, compact, narrow, itemId, bars, hasProvider: false });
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
    this.clientWidth = 1440;
    this.textContent = '';
    this.className = '';
    this.hidden = false;
  }
  append(...nodes) { this.children.push(...nodes); }
  replaceChildren(...nodes) { this.children = nodes; }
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
    let shown = 0;
    for (const child of this.children) {
      if (child.hidden) continue;
      total += measureButton(child, phone, this.dataset.bars !== 'false');
      if (hasClass(child, 'cs-item')) {
        if (shown > 0) total += 13;
        shown++;
      }
    }
    return total;
  }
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

test('narrowing drops the time first, never brings an item back and keeps every number', async () => {
  const frame = {
    console: { mode: 'manual', run: 'working', status: { tasks: { done: 2, total: 12 }, tokens: 68000, contextPct: 41 } },
    marshal: { provider: 'claude', model: 'opus', weeklyPct: 71, limit5hPct: 58 },
    top: { clock: '2026-01-01T12:01:00Z' }, limits: [{ provider: 'claude', plan: 'team' }],
    system: { cpuPct: 34, tempC: 55 }
  };
  for (const id of ['default', 'full']) {
    const layout = id === 'full' ? presets[3].Layout : preset('d', 'D', 'mode engine task limits host time'.split(' ')).Layout;
    const { line, shown, item } = await mount({ engine() {} }, { snapshot: frame, preference: { ...preference, layout },
      repository: { path: '~/work/project', branch: 'main', dirty: 3 } });
    let before = null, first = null;
    for (let width = 1600; width >= 120; width -= 1) {
      line.clientWidth = width;
      line.resize();
      const now = shown().filter(x => x !== 'alternate');
      if (before) {
        for (const x of now) assert.ok(before.includes(x), x + ' came back at ' + width);
        if (!first && now.length < before.length) first = before.filter(x => !now.includes(x));
      }
      assert.ok(line.scrollWidth <= width, 'overflow at ' + width);
      readable(line);
      before = now;
    }
    assert.deepEqual(first, ['time']);
    line.clientWidth = 1600;
    line.resize();
    assert.ok(shown().includes('time') && line.dataset.phone === 'false' && line.dataset.bars === 'true');
    assert.equal(find(item('limits'), el => hasClass(el, 'cs-val')).textContent, '5h 42% used · wk 29% used');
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
    assert.ok(cards[3].children[1].children.some(el => el.textContent === '12:01'));
    assert.ok(current.children.some(el => el.textContent === '12:01'));

    // Keep editor focus while advancing a minute via tick() with no new frame.
    const toggle = list.children[0].firstChild;
    toggle.focus();
    api.tick(new Date(2026, 0, 1, 12, 2));
    assert.equal(document.activeElement, toggle);
    assert.equal(item('time').attrs['aria-label'], 'Time · 12:02');
    assert.ok(cards[3].children[1].children.some(el => el.textContent === '12:02'));
    assert.ok(current.children.some(el => el.textContent === '12:02'));

    // Same frame redrawn with options.now advanced.
    api.update({ ...options, preference: { ...preference, layout: presets[3].Layout }, now: new Date(2026, 0, 1, 12, 3) });
    assert.equal(item('time').attrs['aria-label'], 'Time · 12:03');
    assert.ok(cards[3].children[1].children.some(el => el.textContent === '12:03'));

    // Existing page client clock (#t-clock) advances while frame stays frozen.
    const sharedClock = new Element('time');
    sharedClock.textContent = '12:04';
    byId.set('t-clock', sharedClock);
    const { now: _omit, ...withoutNow } = options;
    api.update({ ...withoutNow, preference: { ...preference, layout: presets[3].Layout } });
    assert.equal(item('time').attrs['aria-label'], 'Time · 12:04');
    assert.ok(cards[3].children[1].children.some(el => el.textContent === '12:04'));

    sharedClock.textContent = '12:05';
    api.tick();
    assert.equal(item('time').attrs['aria-label'], 'Time · 12:05');
    assert.ok(cards[3].children[1].children.some(el => el.textContent === '12:05'));
    assert.equal(timers, 0);
  } finally {
    global.setInterval = realSetInterval;
    global.setTimeout = realSetTimeout;
  }
});

test('quota percentages are unambiguous % used across exhausted, full, intermediate, stale and unknown states', async () => {
  const { api, options, cards, current, item } = await mount();
  cards[3].click();
  const previewTexts = () => current.children.map(el => el.textContent);
  const fullPref = { ...preference, layout: presets[3].Layout };

  // Exhausted weekly (0% remaining => 100% used, bad tone, full meter).
  assert.ok(previewTexts().includes('wk 100% used'));
  assert.equal(item('limits').attrs['aria-label'], 'Limits · wk 100% used');
  assert.ok(hasClass(item('limits'), 'cs-bad'));
  assert.equal(find(item('limits'), el => hasClass(el, 'cs-meter')).firstChild.style.width, '100%');

  // Full / unused weekly (100% remaining => 0% used, normal tone, empty meter).
  api.update({ ...options, preference: fullPref, snapshot: {
    ...snapshot, marshal: { ...snapshot.marshal, weeklyPct: 100, limit5hPct: -1 }
  } });
  assert.ok(previewTexts().includes('wk 0% used'));
  assert.equal(item('limits').attrs['aria-label'], 'Limits · wk 0% used');
  assert.ok(!hasClass(item('limits'), 'cs-warn') && !hasClass(item('limits'), 'cs-bad'));
  assert.equal(find(item('limits'), el => hasClass(el, 'cs-meter')).firstChild.style.width, '0%');

  // Intermediate both windows (independent utilization; tighter 5h triggers warn).
  api.update({ ...options, preference: fullPref, snapshot: {
    ...snapshot, marshal: { ...snapshot.marshal, limit5hPct: 20, weeklyPct: 38 }
  } });
  assert.ok(previewTexts().includes('5h 80% used · wk 62% used'));
  assert.equal(item('limits').attrs['aria-label'], 'Limits · 5h 80% used · wk 62% used');
  assert.ok(hasClass(item('limits'), 'cs-warn'));
  assert.equal(find(item('limits'), el => hasClass(el, 'cs-meter')).firstChild.style.width, '80%');

  // Single 5h window with unknown weekly does not fabricate weekly.
  api.update({ ...options, preference: fullPref, snapshot: {
    ...snapshot, marshal: { ...snapshot.marshal, limit5hPct: 62, weeklyPct: -1 }
  } });
  assert.ok(previewTexts().includes('5h 38% used'));
  assert.ok(!previewTexts().join().includes('wk'));
  assert.equal(item('limits').attrs['aria-label'], 'Limits · 5h 38% used');

  // Stale limits reading keeps explicit % used and stale qualifier.
  api.update({ ...options, preference: fullPref, snapshot: {
    ...snapshot,
    console: { ...snapshot.console, status: { ...snapshot.console.status, limitsStale: true } },
    marshal: { ...snapshot.marshal, limit5hPct: -1, weeklyPct: 40 }
  } });
  assert.ok(previewTexts().includes('wk 60% used stale'));
  assert.equal(item('limits').attrs['aria-label'], 'Limits · wk 60% used stale');
  assert.equal(item('limits').dataset.stale, 'true');

  // Unknown limits (-1, -1) omitted completely.
  api.update({ ...options, preference: fullPref, snapshot: {
    ...snapshot, marshal: { ...snapshot.marshal, limit5hPct: -1, weeklyPct: -1 }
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
    console: { mode: 'manual', run: 'working', status: { tasks: { done: 2, total: 4 }, tokens: 68000, contextPct: 35 } },
    marshal: { provider: 'engine-a', model: 'model-long-preview-identifier-build-0001-experimental', weeklyPct: 38, limit5hPct: -1 },
    top: { clock: '2026-01-01T12:01:00Z' },
    limits: [{ provider: 'engine-a', plan: 'team' }],
    system: { cpuPct: 34, tempC: 55 }
  };
  const repo = { path: '~/work/project', branch: 'main', dirty: 3 };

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
      assert.equal(find(eng, el => hasClass(el, 'cs-model')).textContent, longSnapshot.marshal.model);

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
      assert.equal(eng.attrs['aria-label'], 'Engine and model · engine-a ' + longSnapshot.marshal.model);

      eng.click();
      if (hasEngineCap) {
        assert.equal(engineCalls, 1);
      } else {
        assert.equal(engineCalls, 0);
        assert.equal(info.hidden, false);
        assert.match(info.textContent, /engine-a model-long-preview/);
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
      console: { mode: 'manual', run: 'working', status: { tasks: { done: 2, total: 4 }, tokens: 68000, contextPct: 35 } },
      marshal: { provider: 'engine-b', model: 'std', weeklyPct: 38, limit5hPct: -1 },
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
  assert.equal(gauge.firstChild.style.width, '35%');
  assert.equal(item('ctx').attrs['aria-label'], 'Context gauge · 35% used');

  // Quota meter (62% used).
  const meter = find(item('limits'), el => hasClass(el, 'cs-meter'));
  assert.equal(meter.attrs['aria-hidden'], 'true');
  assert.equal(meter.firstChild.style.width, '62%');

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
      console: { mode: 'manual', run: 'working', status: { tasks: { done: 2, total: 4, failed: 1 }, contextPct: 92, thermalGuard: true } },
      marshal: { provider: 'engine-b', model: 'std', weeklyPct: 9, limit5hPct: 16 },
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
    snapshot: { ...warning.snapshot, marshal: { ...warning.snapshot.marshal, limit5hPct: -1 } } });
  assert.deepEqual(shown(), ['mode', 'limits', 'host']);
  assert.ok(line.scrollWidth <= line.clientWidth);
  assert.equal(find(item('limits'), el => hasClass(el, 'cs-short')).textContent, 'wk 91% used');
  assert.ok(measureNode(find(item('limits'), el => hasClass(el, 'cs-short')), { phone: true, itemId: 'limits' }) > 0);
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

test('fit drops whole segments in order, keeps compact mode and alternate engine access', async () => {
  let calls = 0;
  const { api, root, line, shown, cards, list, info } = await mount({ engine: () => calls++ });
  cards[3].click();
  list.children[3].children[1].click();
  const order = shown();
  assert.equal(order[2], 'branch');

  // Verify progressive width reduction drops segments strictly in dropOrder.
  const dropSeq = ['time', 'tokens', 'plan', 'path', 'branch', 'ctx', 'task', 'limits', 'engine'];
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

  line.clientWidth = 1440;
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
  const values = () => current.children.map(el => el.textContent);
  assert.ok(values().includes('0') && values().includes('wk 100% used'));
  assert.ok(values().includes('2/4 ██░░') && values().includes('━━35%━━━━'));
  assert.ok(values().includes('cpu 12%') && !values().join().includes('°C'));
  api.update({ ...options, callbacks: {}, snapshot: { ...snapshot,
    console: { status: { thermalGuard: true, limitsStale: true } } } });
  assert.ok(values().includes('cpu 12% 55°C'));
  assert.ok(values().includes('wk 100% used stale'));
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
  const values = current.children.map(el => el.textContent);
  assert.ok(values.includes('active') && !values.includes('trial'));
  assert.ok(values.includes('test one (default)'));
  line.clientWidth = 1440;
  line.resize();
  assert.deepEqual(shown(), ids);
});

test('argumentless ticks sample the injected clock once for display, reset and freshness', async () => {
  const start = Date.parse('2026-01-01T12:00:55Z');
  const at = ms => new Date(start + ms).toISOString();
  const frame = {
    ...snapshot,
    marshal: { ...snapshot.marshal, weeklyResets: [{ at: at(5000), percentLeft: 100 }] },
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
    const label = (elapsed < 5000 ? 'wk 100% used' : 'wk 0% used') + (elapsed >= 15000 ? ' stale' : '');
    assert.equal(item('time').getAttribute('aria-label'), 'Time · ' + time);
    assert.equal(find(item('limits'), el => hasClass(el, 'cs-val')).textContent, label);
    assert.ok(current.children.some(part => part.textContent === label));
  }
  api.tick(at(0));
  assert.equal(calls, 1);
  assert.match(item('limits').getAttribute('aria-label'), /wk 100% used$/);
  api.update(options);
  assert.equal(calls, 2);
  assert.match(item('limits').getAttribute('aria-label'), /wk 0% used stale$/);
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
    assert.ok(preview.children.some(part => /stale/.test(part.textContent)));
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
    assert.ok(current.children.some(part => part.textContent ===
      done + '/' + total + ' ' + '█'.repeat(lit) + '░'.repeat(5 - lit)));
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

test('a frozen frame resets each known limit at its own deadline', async () => {
  const now = Date.parse('2026-01-01T12:01:00Z');
  const reset = seconds => new Date(now + seconds * 1000).toISOString();
  const { api, item, cards, current } = await mount({}, { now, snapshot: {
    ...snapshot, marshal: { provider: 'test', limit5hPct: 0, weeklyPct: 20,
      limit5hResets: [{ at: reset(5), percentLeft: 100 }],
      weeklyResets: [{ at: reset(15), percentLeft: 100 }] },
    limits: [{ provider: 'test', asOf: reset(0), rows: [
      { window: '5h', percentLeft: 0, resetsAt: reset(5) },
      { window: 'wk', percentLeft: 20, resetsAt: reset(15) },
      { window: '5h', percentLeft: 0, resetsAt: reset(45), otherModel: true }
    ] }]
  } });
  function check(five, week) {
    const label = '5h ' + five + '% used · wk ' + week + '% used';
    const el = item('limits');
    assert.equal(find(el, x => hasClass(x, 'cs-val')).textContent, label);
    assert.equal(el.attrs['aria-label'], 'Limits · ' + label);
    assert.equal(find(el, x => hasClass(x, 'cs-meter')).firstChild.style.width, Math.max(five, week) + '%');
    for (const preview of [current, cards[3].children[1]]) {
      assert.ok(preview.children.some(part => part.textContent === label));
    }
  }
  check(100, 80);
  api.tick(now + 5000);
  check(0, 80);
  api.tick(now + 15000);
  check(0, 0);
});

test('frozen planner usage ignores applicable worker buckets and equal percentages', async () => {
  const now = Date.parse('2026-01-01T12:01:00Z');
  const at = seconds => new Date(now + seconds * 1000).toISOString();
  const frame = {
    ...snapshot,
    marshal: { provider: 'test', model: 'planner', limit5hPct: 10, weeklyPct: 80,
      limit5hResets: [{ at: at(5), percentLeft: 100 }],
      weeklyResets: [{ at: at(15), percentLeft: 100 }] },
    limits: [{ provider: 'test', dispatch: true, asOf: at(0), rows: [
      { window: '5h', percentLeft: 10, resetsAt: at(5), otherModel: false },
      { window: '5h', percentLeft: 40, resetsAt: at(20), otherModel: false },
      { window: 'weekly', percentLeft: 80, resetsAt: at(15), otherModel: false },
      { window: 'weekly', percentLeft: 80, resetsAt: at(30), otherModel: false }
    ] }]
  };
  const { api, options, item, cards, current } = await mount({}, { snapshot: frame, now });
  const limits = item('limits');
  function check(five, week) {
    const label = '5h ' + five + '% used · wk ' + week + '% used';
    assert.equal(item('limits'), limits);
    assert.equal(find(limits, x => hasClass(x, 'cs-val')).textContent, label);
    assert.equal(find(limits, x => hasClass(x, 'cs-meter')).firstChild.style.width, Math.max(five, week) + '%');
    for (const preview of [current, cards[0].children[1], cards[3].children[1]]) {
      assert.ok(preview.children.some(part => part.textContent === label));
    }
  }
  check(90, 20);
  api.tick(now + 5000);
  check(0, 20);
  api.tick(now + 15000);
  check(0, 0);
  api.tick(now + 30000);
  check(0, 0);
  // Older frames cannot identify the planner by matching a percentage.
  api.update({ ...options, snapshot: { ...frame, marshal: { provider: 'test', limit5hPct: 10, weeklyPct: 80 } } });
  api.tick(now + 30000);
  check(90, 20);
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
  assert.match(menu.getAttribute('aria-label'), /two/);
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
