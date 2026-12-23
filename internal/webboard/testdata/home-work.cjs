const assert = require('node:assert/strict');
const fs = require('node:fs');
const test = require('node:test');
const vm = require('node:vm');

const html = fs.readFileSync('page/index.html', 'utf8');
const css = fs.readFileSync('page/app.css', 'utf8');
const script = fs.readFileSync('page/app.js', 'utf8');
const sayMax = Number(process.argv[2]);
const modelFixture = JSON.parse(process.argv[3]);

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

function page(hash = '#home', arg = {}) {
  const fetch = typeof arg === 'function' ? arg : undefined;
  const { light = false, storage = new Map(), readMemory, search = '', network } = typeof arg === 'function' ? {} : arg;
  const document = eventTarget();
  const system = { ...eventTarget(), matches: light };
  const window = { ...eventTarget(), matchMedia: () => system, scrollTo() {} };
  const location = { hash, search };
  class Element {
    constructor(tag, attrs = '') {
      Object.assign(this, eventTarget());
      this.tag = tag;
      this.attrs = new Map();
      this.children = [];
      this.dataset = {};
      this.hidden = /\bhidden\b/.test(attrs);
      this.className = '';
      this.classList = { toggle() {}, contains: name => (this.className || '').split(' ').includes(name) };
      this.value = '';
      this.text = '';
      const maxlength = /\bmaxlength="(\d+)"/.exec(attrs);
      this.maxLength = maxlength ? Number(maxlength[1]) : -1;
    }
    get textContent() { return this.text + this.children.map(n => n.textContent).join(''); }
    set textContent(text) { this.text = text; this.children = []; }
    get firstChild() { return this.children[0]; }
    get options() { return this.children; }
    appendChild(child) { child.parentNode = this; this.children.push(child); return child; }
    removeChild(child) { this.children.splice(this.children.indexOf(child), 1); }
    remove() { this.parentNode.removeChild(this); }
    replaceChildren() { this.children = []; this.text = ''; }
    insertBefore(child, sibling) {
      if (this.children.includes(child)) this.removeChild(child);
      this.children.splice(sibling ? this.children.indexOf(sibling) : this.children.length, 0, child);
    }
    querySelector(selector) { return this.children.find(child => child.className.split(' ').includes(selector.slice(1))); }
    setAttribute(key, value) { this.attrs.set(key, value); }
    removeAttribute(key) { this.attrs.delete(key); }
    focus() { document.activeElement = this; }
    scrollIntoView(options) { this.scrollOptions = options; }
  }
  const nodes = new Map();
  const documentMarkup = html.replace(/(<template\b[^>]*>)[\s\S]*?(<\/template>)/g, '$1$2');
  for (const [, tag, attrs, id] of documentMarkup.matchAll(/<(\w+)([^>]*\bid="([^"]+)"[^>]*)>/g)) {
    if (!nodes.has(id)) nodes.set(id, new Element(tag, attrs));
  }
  new Element('div').appendChild(nodes.get('drawer'));
  for (const page of ['home', 'work', 'architecture', 'team', 'activity', 'memory']) {
    const dot = new Element('span', 'hidden');
    dot.className = 'dot';
    nodes.get('n-' + page).appendChild(dot);
  }
  const skip = new Element('a');
  Object.assign(document, {
    documentElement: new Element('html'), body: new Element('body'), getElementById: id => nodes.get(id),
    querySelector: selector => selector === '.skip' ? skip : undefined,
    querySelectorAll: () => [], createElement: tag => new Element(tag), createElementNS: (_, tag) => new Element(tag),
    createTextNode(text) { const node = new Element('#text'); node.textContent = text; return node; }
  });
  const session = arg.session || new Map(fetch ? [['marshal-board-session', 'test-session']] : []);
  const sessionStorage = {
    getItem: key => session.get(key) ?? null,
    setItem: (key, value) => session.set(key, value),
    removeItem: key => session.delete(key)
  };
  const read = (path, options) => {
    if (path === '/api/events') return new Promise(() => {});
    if (network) return network(path, options);
    if (path === '/api/report/results') return Promise.resolve({ok: true, json: async () => ({results: []})});
    return fetch(path, options);
  };
  const previews = [];
  const context = vm.createContext({
    document, window, location, performance, previews, readMemory, Node: Element, TextEncoder, URLSearchParams, setInterval() {}, setTimeout() {}, clearTimeout() {},
    fetch: read, sessionStorage, IntersectionObserver: arg.IntersectionObserver,
    localStorage: { getItem: key => storage.get(key), setItem: (key, value) => storage.set(key, value) },
    crypto: require('node:crypto').webcrypto
  });
  vm.runInContext(script.replace(/\}\)\(\);\s*$/, `
    previewSetting = (...args) => globalThis.previews.push(args);
    if (globalThis.readMemory) {
      const read = evGet;
      evGet = path => path.startsWith('/api/memory') ? globalThis.readMemory(path) : read(path);
    }
    globalThis.board = { showReceipt(body, r) { refresh = () => {}; showSettingReceipt(body, r); }, renderHome, renderSummary, renderWork, renderInbox, renderFilters, renderTasks, renderDrawer, renderArchitecture,
      renderRunControls, renderManualPlanning, renderWorkControls, humaneWindow, windowTitle, headerWords, providerHealth, laneWords, workerLabel, dayName, kindWords, memStatus, renderActivity, renderTeam, marshalModelWords, renderSettings, memLoad, memOpen, renderTop, renderReview, renderPlan, showQueuedChatFeedback, settingLockText, settingRowsWithApplied, limitStanding, tightestLimit, memBare, ownerWaitingWords, plainText, renderHeaderLimits, tickLimits,
      setFrame(value) { frame = value; },
      routeSettings(value, send) { frame = value; render = renderSettings; postBoardStatus = send; applyRoute(true); },
      routeDrawer(value) { frame = value; render = renderDrawer; applyRoute(true); } };
  })();`), context);
  document.dispatch('DOMContentLoaded');
  return { ...context.board, location, document, window, skip, system, previews, get: document.getElementById };
}

function firstRunFrame() {
  return { screen: 'ready', top: {}, nowLine: {}, plan: { stages: [] }, ready: { checks: [] },
    tasks: [], lanes: { items: [] }, activity: [], workers: [] };
}

test('Theme follows system changes, and the Settings row can persist or clear an override', () => {
  const storage = new Map();
  const p = page('#home', { light: true, storage });
  const pick = choice => p.get('theme-set-' + choice).dispatch('click');
  assert.doesNotMatch(html, /<select id="theme">|class="theme-picker"|id="theme-(system|light|dark)"/, 'the header has no theme control');
  assert.match(html, /id="theme-row"/);
  for (const choice of ['system', 'dark', 'light']) {
    assert.match(html, new RegExp('<button id="theme-set-' + choice + '" type="button" data-theme-choice="' + choice + '"'), 'Settings has the choice');
  }
  const applied = p => p.document.documentElement.dataset.theme;
  assert.equal(applied(p), 'light');
  p.system.matches = false;
  p.system.dispatch('change');
  assert.equal(applied(p), 'dark');

  pick('light');
  assert.equal(applied(p), 'light');
  p.system.dispatch('change');
  assert.equal(applied(p), 'light');
  assert.equal(applied(page('#settings', { storage })), 'light', 'override survives reload');

  pick('dark');
  p.system.matches = true;
  p.system.dispatch('change');
  assert.equal(applied(p), 'dark');
  assert.equal(applied(page('#home', { light: true, storage })), 'dark');

  pick('system');
  assert.equal(applied(p), 'light');
  assert.equal(applied(page('#home', { storage })), 'dark');
});

test('a stale task deep link keeps the drawer named and the heading focused', () => {
  const p = page('#work/missing-task');
  const f = firstRunFrame();
  f.screen = 'run';
  p.routeDrawer(f);
  assert.match(html, /id="drawer"[^>]*aria-labelledby="dr-title"/);
  assert.equal(p.get('drawer').hidden, false);
  assert.equal(p.get('dr-title').textContent, 'missing-task');
  assert.equal(p.get('dr-title').attrs.get('tabindex'), '-1');
  assert.equal(p.document.activeElement, p.get('dr-title'));
  assert.match(p.get('dr-state').textContent, /not on the Board/);
});

test('a link to a task of an earlier run opens that task', () => {
  const p = page('#work/run-1%2FT1');
  const f = firstRunFrame();
  f.screen = 'run';
  p.routeDrawer(f);
  assert.equal(p.get('dr-title').textContent, 'run-1/T1');
});

test('Home puts the last Marshal message and reply in one card ahead of Run details', () => {
  const card = html.match(/<section id="conversation"[^>]*>([\s\S]*?)<\/section>/);
  assert.ok(card);
  assert.match(card[1], /id="marshal-says"[\s\S]*?for="say-text"/);
  assert.ok(card.index + card[0].length < html.indexOf('id="evidence"'));
  const p = page();
  const frame = firstRunFrame();
  frame.screen = 'run';
  frame.top.run = 'Example';
  p.renderHome(frame);
  assert.equal(p.get('marshal-says').hidden, true, 'no empty reply area on a running board');
  frame.nowLine.chatAsked = true;
  p.renderHome(frame);
  assert.equal(p.get('marshal-says').hidden, false);
  assert.match(p.get('says-meta').textContent, /Reply/);
});

test('a locked Auto stays in sight on Home and only answers why', () => {
  const p = page();
  const frame = firstRunFrame();
  const sentence = 'Auto is locked for now.';
  frame.top = { chooseWorkMode: true, autoLocked: sentence };
  frame.settingsActions = { projectId: 'fixture', capabilities: [{ op: 'settings/set', revision: 3, token: 'one', values: ['manual'],
    target: { kind: 'setting', id: 'work-mode' } }] };
  p.setFrame(frame);
  p.renderHome(frame);
  const options = p.get('work-mode-options');
  assert.match(options.children[0].textContent, /Manual/);
  const auto = options.children[1];
  assert.match(auto.textContent, /Auto.*Soon/);
  assert.equal(auto.getAttribute('aria-disabled'), 'true');
  assert.doesNotMatch(options.textContent, /locked for now/);
  auto.onclick();
  assert.match(options.textContent, /locked for now/, 'the answer is beside the choice');
  assert.equal(p.previews.length, 0, 'nothing is sent');
  options.children[0].onclick();
  assert.equal(p.previews[0][0].payload.value, 'manual');
  assert.equal(p.settingLockText({ key: 'work-mode' }, sentence), sentence);
  assert.equal(p.settingLockText({ key: 'work-mode' }, 'work mode is locked'),
    'Work mode changes between goals. Finish or close the current goal first.');
  assert.doesNotMatch(p.settingLockText({ key: 'review-provider' }, 'choose the work mode first'), /Auto/);
});

test('Auto and Manual use the existing settings preview from Home and survive a token refresh', () => {
  for (const mode of ['auto', 'manual']) {
    const p = page();
    const frame = firstRunFrame();
    const choice = { op: 'settings/set', revision: 3, token: 'before', values: ['auto', 'manual'],
      target: { kind: 'setting', id: 'work-mode' } };
    frame.top.chooseWorkMode = true;
    frame.settingsActions = { projectId: 'fixture', capabilities: [choice] };
    p.setFrame(frame);
    p.renderHome(frame);
    const options = p.get('work-mode-options');
    const button = options.children[choice.values.indexOf(mode)];
    assert.match(button.textContent, mode === 'auto' ? /Auto/ : /Manual/);
    choice.token = 'after';
    p.renderHome(frame);
    assert.equal(options.children[choice.values.indexOf(mode)], button);
    button.onclick();
    const [[request, trigger]] = p.previews;
    assert.equal(request.op, 'settings/set');
    assert.equal(request.revision, 3);
    assert.equal(request.projectId, 'fixture');
    assert.equal(request.payload.key, 'work-mode');
    assert.equal(request.payload.value, mode);
    assert.equal(trigger, button);
    assert.equal(p.location.hash, '#home');
  }
});

test('Memory places the record beside the list and exposes it when selected on a phone', async () => {
  const start = html.indexOf('class="memory-grid"');
  assert.ok(start >= 0);
  assert.match(html.slice(start), /id="mem-list"[\s\S]*?id="mem-detail"[\s\S]*?id="mem-title" tabindex="-1"/);
  assert.match(css, /\.memory-grid\s*\{[^}]*grid-template-columns:\s*minmax\(0,[^)]+\)\s+minmax\(0,[^)]+\)/);
  assert.match(css, /@media \(max-width:\s*1000px\)\s*\{\s*\.memory-grid\s*\{[^}]*grid-template-columns:\s*minmax\(0,\s*1fr\)\s*;/);
  const title = '<Repo text>';
  const p = page('#memory', {
    readMemory: async () => ({ ok: true, d: { id: 'MEM-1', title, body: 'Keep the tests.' } })
  });
  p.system.matches = true;
  await p.memOpen('MEM-1', true);
  assert.equal(p.get('mem-detail').hidden, false);
  assert.equal(p.get('mem-title').textContent, title);
  assert.equal(p.document.activeElement, p.get('mem-title'));
  assert.equal(p.get('mem-detail').scrollOptions.block, 'start');
});

test('Memory shows compact status chips and clears the nav badge when the queue empties', async () => {
  const counts = { confirmed: 12, awaiting_confirmation: 2, candidates: 3, mandatory: { percent: 19 } };
  const p = page('#memory', { readMemory: async () => ({ ok: true, d: { counts } }) });
  const nav = p.get('n-memory');
  assert.equal(nav.querySelector('.dot').hidden, true, 'no badge before the first list read');
  await p.memLoad(false);
  assert.deepEqual(p.get('mem-counts').children.map(chip => chip.textContent),
    ['12 confirmed', '2 awaiting confirmation', '3 proposed', '~19% of plan memory limit']);
  assert.equal(p.get('n-memory-count').textContent, '2');
  assert.equal(nav.querySelector('.dot').hidden, false);
  assert.match(nav.attrs.get('aria-label'), /2 records awaiting confirmation/);
  counts.awaiting_confirmation = 0;
  await p.memLoad(false);
  assert.equal(nav.querySelector('.dot').hidden, true);
  assert.equal(nav.attrs.has('aria-label'), false);
});

test('A late Memory response cannot replace the record reopened since that request', async () => {
  const reads = [];
  const p = page('#memory', { readMemory: () => new Promise(resolve => reads.push(resolve)) });
  const first = p.memOpen('MEM-1', true);
  const second = p.memOpen('MEM-2', true);
  const latest = p.memOpen('MEM-1', true);
  reads[2]({ ok: true, d: { id: 'MEM-1', title: 'New version' } });
  await latest;
  reads[1]({ ok: true, d: { id: 'MEM-2', title: 'Other record' } });
  reads[0]({ ok: true, d: { id: 'MEM-1', title: 'Old version' } });
  await Promise.all([first, second]);
  assert.equal(p.get('mem-title').textContent, 'New version');
});

test('Planner failure replaces the drafting message on Home and Work', () => {
  const p = page();
  const frame = firstRunFrame();
  frame.screen = 'planning';
  p.get('la-rows').closest = () => ({ hidden: false });
  frame.chat = { stage: 'provider error', error: 'Error: Region not enabled. Select Global.' };
  p.renderHome(frame);
  p.renderWork(frame);
  for (const id of ['home-empty', 'work-empty']) {
    assert.equal(p.get(id).hidden, false);
    assert.match(p.get(id).textContent, /Planning blocked.*Select Global.*sign in to the planner.*send the goal again/i);
  }
});

test('A matching receipt removes stale recovery controls while the action runs', () => {
  const body = { requestId: 'merge-1', op: 'manual/merge', target: { kind: 'task' } };
  const session = new Map([['marshal-board-setting-request', JSON.stringify(body)]]);
  const p = page('#home', { session });
  const panel = p.get('command-recovery');
  panel.appendChild(p.document.createElement('button'));
  p.showReceipt({ ...body, requestId: 'other' }, { status: 'applying' });
  assert.equal(panel.children.length, 1);
  p.showReceipt(body, { status: 'applying' });
  assert.equal(panel.children.length, 0);
  assert.ok(session.has('marshal-board-setting-request'));
});

test('Work says merged work waits on the integration branch until the run is delivered', () => {
  const p = page();
  const frame = firstRunFrame();
  frame.screen = 'run';
  frame.top.run = 'RUN-1';
  p.get('la-rows').closest = () => ({ hidden: false });
  frame.tasks = [{ id: 'T1', title: 'One', state: 'merged', files: '', writer: '', reviewer: '', note: '' }, { id: 'T2', title: 'Two', state: 'review', files: '', writer: '', reviewer: '', note: 'merging' }];
  frame.plan.stages = [{ name: 'Build', state: 'current', note: '' }];
  // The empty-lane line counts the task rows, as Home does, not the lanes.
  frame.top.reviewing = 0;
  p.renderWork(frame);
  assert.equal(p.get('la-empty').textContent, 'No worker is building · 1 reviewing');
  frame.tasks[1].state = 'building';
  p.renderWork(frame);
  assert.equal(p.get('la-empty').textContent, '1 building · 0 reviewing');
  frame.tasks[1].state = 'merged';
  frame.top.reviewing = 1;
  p.renderWork(frame);
  assert.equal(p.get('la-empty').textContent, 'No worker is running.');
  frame.tasks[1].state = 'building';
  assert.equal(p.get('work-merged-note').hidden, false);
  assert.doesNotMatch(p.get('work-merged-note').textContent, /until you deliver/);
  frame.top.workMode = 'manual';
  frame.nowLine.deliveryBranch = 'main';
  p.renderWork(frame);
  assert.equal(p.get('work-merged-note').textContent, "Merged work sits on this run's integration branch. It is delivered to main when the run's last task is merged.");
  frame.top.workMode = 'auto';
  p.renderWork(frame);
  assert.match(p.get('work-merged-note').textContent, /Delivery to main waits for the run's final check\./);
  frame.paused = { kind: 'final_check', tasks: [] };
  p.renderWork(frame);
  assert.match(p.get('work-merged-note').textContent, /Review delivery decision/);
  assert.doesNotMatch(p.get('work-merged-note').textContent, /waits for/);
  delete frame.paused;
  frame.top.finalization = 'delivery_ready';
  p.renderWork(frame);
  assert.equal(p.get('work-merged-note').children.at(-1).href, '#home');
  frame.top.finalization = 'delivering';
  p.renderWork(frame);
  assert.doesNotMatch(p.get('work-merged-note').textContent, /Review delivery decision/);
  delete frame.top.finalization;
  frame.tasks = [{ id: 'T2', title: 'Two', state: 'building', files: '', writer: '', reviewer: '', note: '' }];
  p.renderWork(frame);
  assert.equal(p.get('work-merged-note').hidden, true);
  frame.tasks = [{ id: 'T1', title: 'One', state: 'merged', files: '', writer: '', reviewer: '', note: '' }];
  frame.lastRun = true;
  p.renderWork(frame);
  assert.equal(p.get('work-merged-note').hidden, true);
});

test('Home renders one earlier-run summary and Work labels the last run read-only', () => {
  const p = page();
  const frame = firstRunFrame();
  p.get('la-rows').closest = () => ({ hidden: false });
  frame.lastRun = true;
  frame.nowLine.manualDelivered = true;
  frame.nowLine.work = 'Last run: 1 of 1 tasks merged · delivered to main';
  frame.nowLine.earlierRuns = '3 earlier runs · 3 tasks merged';
  p.renderHome(frame);
  assert.equal(p.get('earlier-runs').hidden, false);
  assert.equal(p.get('earlier-runs').textContent, frame.nowLine.earlierRuns);
  p.renderWork(frame);
  assert.equal(p.get('work-sum').textContent, frame.nowLine.work + ' · read-only');
  delete frame.nowLine.earlierRuns;
  p.renderHome(frame);
  assert.equal(p.get('earlier-runs').hidden, true);
});

test('Home hides empty first-run panels and reports live workers for an active run', () => {
  const p = page();
  const frame = firstRunFrame();
  frame.ready.checks = [{ mark: 'ok', label: 'Provider', text: 'Codex is ready.' }];
  p.renderHome(frame);
  for (const id of ['marshal-says', 'evidence', 'home-latest']) {
    assert.equal(p.get(id).hidden, true, id);
  }
  assert.equal(p.get('home-empty').hidden, false, 'a project with no run says what to do');
  assert.match(p.get('home-empty').textContent, /No run yetDescribe the goal in “Tell the Marshal” on Home/);

  frame.system = { mcpFailed: true };
  p.renderHome(frame);
  assert.equal(p.get('evidence').hidden, false, 'setup failure details remain available');
  frame.system.mcpFailed = false;
  frame.top.chooseWorkMode = true;
  frame.workers = [{ provider: 'codex', installed: true, firstRun: 'Sign in to Codex.' }];
  frame.marshalSays = { text: 'What should I build?' };
  frame.activity = [{ tone: 'ok', kind: 'started', text: 'Marshal opened.' }];
  p.renderHome(frame);
  assert.match(p.get('home-empty').textContent, /Sign in to Codex/);
  assert.equal(p.get('home-empty').hidden, false);
  assert.equal(p.get('marshal-says').hidden, false);
  assert.equal(p.get('home-latest').hidden, false);
  assert.equal(p.get('evidence').hidden, false, 'conversation details remain available');

  frame.top.chooseWorkMode = false;
  frame.screen = 'run';
  frame.top.run = 'Example';
  frame.plan.active = 3;
  frame.top.workers = 2;
  frame.top.reviewing = 1;
  p.renderHome(frame);
  assert.match(p.get('nums').textContent, /2 building · 1 reviewing/);
  assert.equal(p.get('evidence').hidden, false);
  assert.equal(p.get('home-empty').hidden, true);
  frame.top.workers = 1;
  p.renderHome(frame);
  assert.match(p.get('nums').textContent, /1 building · 1 reviewing/);
  frame.top.workers = 0;
  frame.top.reviewing = 3;
  p.renderHome(frame);
  assert.match(p.get('nums').textContent, /0 building · 3 reviewing/);
  // The terminal header's built and check-failed counts.
  frame.top.built = 2;
  p.renderHome(frame);
  assert.match(p.get('nums').textContent, /2 built · waiting for you/);
  frame.top.failed = 1;
  p.renderHome(frame);
  assert.match(p.get('nums').textContent, /2 built · 1 failed its check · your call/);
  frame.top.built = 0;
  frame.top.failed = 2;
  p.renderHome(frame);
  assert.match(p.get('nums').textContent, /2 failed their check · your call/);
  assert.doesNotMatch(p.get('nums').textContent, /built/);
});

test('The Marshal model is marked (default) as in the terminal', () => {
  const p = page();
  assert.equal(p.marshalModelWords('GPT-6.2-Sol', false), 'GPT-6.2-Sol');
  assert.equal(p.marshalModelWords('GPT-6.2-Sol', true), 'GPT-6.2-Sol (default)');
  assert.equal(p.marshalModelWords('', true), 'Codex default (model unknown)');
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

test('Home and Work count the same task rows even when lanes lag behind', () => {
  const p = page();
  const f = firstRunFrame();
  f.screen = 'run';
  f.top = { run: 'Example', workers: 3, reviewing: 0 };
  f.tasks = [{ id: 'T1', state: 'building', note: 'rework 1' }, { id: 'T2', state: 'review' }];
  p.renderHome(f);
  p.renderFilters(f);
  assert.match(p.get('nums').textContent, /1 building · 1 reviewing/);
  assert.equal(p.get('fact-work-sub').textContent, '1 building · 1 reviewing');
  assert.equal(p.get('filters').children[1].textContent, 'Building1');
  assert.equal(p.get('filters').children[2].textContent, 'In review1');
  f.nowLine.work = '3 building · 0 reviewing · 2 queued';
  p.renderHome(f);
  assert.equal(p.get('fact-work').textContent, '1 building');
  assert.equal(p.get('fact-work-sub').textContent, '1 reviewing · 2 queued');
  assert.match(p.get('now').textContent, /1 building · 1 reviewing · 2 queued/);
  f.nowLine.work = '1 building · 1 reviewing · 1 interrupted · 2 queued';
  p.renderHome(f);
  assert.equal(p.get('fact-work-sub').textContent, '1 reviewing · 1 interrupted · 2 queued');
});

test('Home never says none running beside a task in review, and keeps queued and stuck', () => {
  const p = page();
  const f = firstRunFrame();
  f.screen = 'run';
  f.top = { run: 'Example', workers: 0, reviewing: 0 };
  // An accepted task waiting for its merge is a review row.
  f.tasks = [{ id: 'T1', state: 'merged' }, { id: 'T2', state: 'review', note: 'merging' }];
  f.nowLine.work = 'none running';
  p.renderHome(f);
  p.renderFilters(f);
  assert.equal(p.get('fact-work').textContent, '0 building');
  assert.equal(p.get('fact-work-sub').textContent, '1 reviewing');
  assert.doesNotMatch(p.get('now').textContent, /none running/);
  assert.match(p.get('nums').textContent, /0 building · 1 reviewing/);
  assert.equal(p.get('filters').children[2].textContent, 'In review1');
  f.nowLine.work = 'Current run · none running · 1 of 1 merged in other runs (1)';
  p.renderHome(f);
  assert.doesNotMatch(p.get('now').textContent, /none running/);
  assert.match(p.get('now').textContent, /1 of 1 merged in other runs/);
  f.nowLine.work = '2 queued · 1 stuck';
  p.renderHome(f);
  assert.equal(p.get('fact-work-sub').textContent, '1 reviewing · 2 queued · 1 stuck');
  // A sentence about the whole run is kept as the terminal says it.
  f.tasks = [{ id: 'T1', state: 'merged' }, { id: 'T2', state: 'merged' }];
  f.nowLine.work = 'all 2 merged';
  p.renderHome(f);
  assert.equal(p.get('fact-work').textContent, 'all 2 merged');
  f.nowLine.work = '1 building · 0 reviewing';
  p.renderHome(f);
  assert.equal(p.get('fact-work').textContent, 'none running');
});

test('Sent back counts tasks on Home and Work, not historical returns', () => {
  const p = page();
  const f = firstRunFrame();
  f.screen = 'run';
  f.top = { run: 'Example', workers: 1, reviewing: 0 };
  // One task sent back twice: two return events, one task.
  f.plan.reworked = 2;
  f.plan.title = 'Example';
  f.tasks = [{ id: 'T1', state: 'building', returns: 2 }, { id: 'T2', state: 'merged' }];
  p.renderHome(f);
  p.renderFilters(f);
  p.renderPlan(f);
  assert.match(p.get('nums').textContent, /1 sent back/);
  assert.doesNotMatch(p.get('nums').textContent, /2 sent back/);
  assert.match(p.get('pl-stats').textContent, /^1 sent back|· 1 sent back/);
  assert.equal(p.get('filters').children[3].textContent, 'Sent back1');
});

test('The Sent back card names only the tasks that still need rework', () => {
  const p = page();
  const f = { lanes: { items: [] }, workers: [], tasks: [
    { id: 'order-1', state: 'merged', returns: 1 }, { id: 'order-2', state: 'waiting', note: 'built', returns: 1 },
    { id: 'order-3', state: 'waiting', note: 'accepted', returns: 2 }, { id: 'order-4', state: 'review', returns: 1 },
    { id: 'order-5', state: 'waiting', note: 'rework 1 queued', returns: 1 }, { id: 'order-6', state: 'dropped', returns: 1 },
    { id: 'order-7', state: 'building', returns: 1 }] };
  p.renderSummary(f, 'run');
  const back = () => p.get('sum-cards').children[1].textContent;
  assert.equal(back(), 'Sent back2order-5, order-7 need rework');
  f.tasks = f.tasks.slice(0, 4);
  p.renderSummary(f, 'run');
  assert.equal(back(), 'Sent back0no task was sent back');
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
  // Sent back describes history and can overlap the current state.
  assert.equal(count(pill('All')), pills.slice(1).filter(b => b !== pill('Sent back')).reduce((sum, b) => sum + count(b), 0));
  assert.equal(count(pill('Building')), 2);
  assert.equal(count(pill('In review')), 2);
  assert.equal(count(pill('Cancelled')), 1);
  for (const [label, expected] of [['Building', ['T0', 'T1']], ['In review', ['T4', 'T5']], ['Cancelled', ['T6']], ['Sent back', ['T1']], ['Other', ['T7']]]) {
    pill(label).dispatch('click');
    p.renderTasks(frame);
    const ids = p.get('task-rows').children.map(row => row.firstChild.children[1].textContent);
    assert.deepEqual(ids, expected, label);
  }
  tasks.pop();
  p.renderFilters(frame);
  p.renderTasks(frame);
  assert.equal(p.get('task-rows').children.length, tasks.length);
});

function capabilities(kind, id, ...ops) {
  return { inbox: {}, settingsActions: { capabilities: ops.map(op => ({ op, target: { kind, id } })) } };
}

test('Run controls stay on Home and Work and make delivery a primary action', () => {
  const p = page();
  const frame = capabilities('run', 'run', 'run/close', 'run/stop', 'run/resume');
  const controls = p.get('run-controls');
  p.renderRunControls(frame);
  assert.equal(controls.hidden, false);
  assert.equal(controls.children.find(b => b.text === 'Approve delivery').className, 'primary');
  assert.ok(controls.children.find(b => b.text === 'Stop'));
  assert.ok(controls.children.find(b => b.text === 'Continue'));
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
  const [goal, save] = p.get('home-goal').children;
  assert.equal(goal.tag, 'textarea');
  assert.equal(goal.maxLength, sayMax);
  assert.equal(save.textContent, 'Save goal');
  assert.match(html, new RegExp(`<textarea id="say-text"[^>]*maxlength="${sayMax}"`));
});

test('Console preserves the Manual goal only while its binding survives', () => {
  const p = page('#home');
  const f = capabilities('project', 'example', 'manual/goal');
  const cap = f.settingsActions.capabilities[0];
  Object.assign(cap, { revision: 1, attemptId: 'one' });
  f.settingsActions.projectId = 'first';
  function visit(hash) {
    p.location.hash = hash;
    p.window.dispatch('hashchange');
    p.renderManualPlanning(f);
    assert.equal(p.get('home-goal').hidden, hash !== '#home');
  }
  visit('#home');
  const goal = () => p.get('home-goal').firstChild;
  goal().value = 'unfinished goal';
  visit('#console');
  visit('#home');
  assert.equal(goal().value, 'unfinished goal');
  for (const change of [
    () => cap.revision++,
    () => { cap.attemptId = 'two'; },
    () => { cap.target.id = 'another'; },
    () => { f.settingsActions.projectId = 'second'; },
    () => { f.settingsActions.capabilities = []; }
  ]) {
    goal().value = 'discard on binding change';
    visit('#console');
    change();
    p.renderManualPlanning(f);
    f.settingsActions.capabilities = [cap];
    visit('#home');
    assert.equal(goal().value, '');
  }
});

test('The goal box and Save goal live on Home only; Work has the planning step', () => {
  const p = page('#work');
  p.renderManualPlanning(capabilities('project', 'example', 'manual/goal', 'manual/plan'));
  const labels = () => p.get('manual-planning-controls').children.map(c => c.tag + ':' + (c.textContent || c.placeholder || ''));
  assert.deepEqual(labels(), ['button:Draft requirements and design']);
  const h = page('#home');
  h.renderManualPlanning(capabilities('project', 'example', 'manual/goal', 'manual/plan'));
  assert.equal(p.get('home-goal').hidden, true);
  assert.equal(h.get('manual-planning-controls').hidden, true);
  assert.deepEqual(h.get('home-goal').children.map(c => c.tag), ['textarea', 'button']);
  assert.match(css, /#home-goal textarea \{[^}]*field-sizing: content/, 'goal box grows with its content');
});

test('Task actions merge identical effects and keep provider changes available on queued tasks', () => {
  const p = page('#work/T1');
  const box = p.get('dr-acts');
  p.renderWorkControls(capabilities('task', 'T1', 'task/retry.debug', 'task/retry', 'task/model.set', 'task/reassign'), 'T1', box);
  const labels = () => box.children.map(row => row.children.find(child => child.tag === 'button').textContent);
  assert.deepEqual(labels(), ['Retry in a fresh session', 'Reassign worker']);
  assert.equal(box.children[1].firstChild.placeholder, 'Provider [model] [effort]');
  box.textContent = '';
  p.renderWorkControls(capabilities('task', 'T2', 'task/model.set'), 'T2', box);
  assert.deepEqual(labels(), ['Change task provider']);
});

const response = (d, status = 200) => ({ ok: status === 200, status, json: async () => d });
const settle = () => new Promise(resolve => setImmediate(resolve));

function taskFrame() {
  const f = firstRunFrame();
  f.top.run = 'Example';
  f.tasks = [
    { id: 'T1', title: 'Add settings', state: 'review', note: 'rework 1' },
    { id: 'T2', title: 'Add tests', state: 'queued' }
  ];
  return f;
}

test('Opening a task loads its review, with a safe, bounded and pageable diff', async () => {
  const requests = [];
  const diff = ['diff --git a/file b/file', '--- a/file', '+++ b/file', '@@ -1 +1 @@',
    '--- before', '+<img src=x onerror=alert(1)>', ...Array(150).fill(' unchanged'), '+last'];
  const p = page('#work', async (path, options) => {
    requests.push(path);
    assert.equal(options.headers.Authorization, 'Bearer test-session');
    assert.equal(options.credentials, 'omit');
    if (path === '/api/details?run=run%2F1') return response({ tasks: [
      { task: 'T2', reasons: ['Wrong task'] },
      { task: 'T1', verdict: 'return', reasons: ['<b>Missing coverage</b>'], checks: ['go test — failed'],
        changed: ['file.go'], diffId: 'signed first' }
    ] });
    if (path === '/api/details/page?id=signed%20first') return response({ text: diff.join('\n'), next: 'signed next' });
    assert.equal(path, '/api/details/page?id=signed%20next');
    return response({ text: '+next file' });
  });
  const f = taskFrame();
  f.settingsActions = capabilities('task', 'T1', 'task/return').settingsActions;
  f.settingsActions.capabilities[0].runId = 'run/1';
  p.renderDrawer(f);
  assert.deepEqual(requests, []);
  p.location.hash = '#work/T1';
  p.window.dispatch('hashchange');
  p.renderDrawer(f);
  assert.equal(p.get('dr-evidence-status').textContent, 'Loading review details…');
  await settle();
  assert.deepEqual(requests, ['/api/details?run=run%2F1', '/api/details/page?id=signed%20first']);
  const evidence = p.get('dr-evidence-body');
  assert.match(evidence.textContent, /Sent back.*<b>Missing coverage<\/b>.*go test — failed.*file\.go/);
  assert.doesNotMatch(evidence.textContent, /Wrong task|last/);
  assert.doesNotMatch(p.get('dr-facts').textContent, /terminal Board/);
  assert.doesNotMatch(html, /Raw error text, MCP failure details and worker evidence/);
  const diffBody = evidence.children.find(n => n.className === 'dr-diff').children.at(-1);
  const pre = diffBody.children.find(n => n.tag === 'pre');
  assert.deepEqual(pre.children.slice(0, 6).map(n => n.className), [
    'diff-meta', 'diff-meta', 'diff-meta', 'diff-meta', 'diff-removed', 'diff-added'
  ]);
  assert.equal(pre.children[5].textContent.trimEnd(), diff[5]);
  diffBody.children.find(n => n.textContent === 'Show all').dispatch('click');
  assert.equal(pre.textContent, diff.join('\n'));
  p.renderDrawer(f);
  assert.equal(pre.textContent, diff.join('\n'), 'an unchanged frame keeps the expanded diff');
  diffBody.children.find(n => n.textContent === 'Next files').dispatch('click');
  await settle();
  assert.equal(diffBody.children.find(n => n.tag === 'pre').textContent, '+next file');
  assert.equal(requests.length, 3);
});

test('Missing review details are quiet and a late response cannot fill another drawer', async () => {
  let finishFirst;
  let calls = 0;
  const p = page('#work/T1', path => {
    assert.equal(path, '/api/details');
    calls++;
    if (calls === 1) return new Promise(resolve => { finishFirst = resolve; });
    if (calls === 2) return Promise.resolve(response({ tasks: [{ task: 'T2', scope: ['future.go'] }] }));
    return Promise.resolve(response({ text: 'Internal details' }, 404));
  });
  const f = taskFrame();
  p.renderDrawer(f);
  p.location.hash = '#work/T2';
  p.window.dispatch('hashchange');
  p.renderDrawer(f);
  await settle();
  finishFirst(response({ tasks: [{ task: 'T1', verdict: 'accept', diffId: 'old diff' }] }));
  await settle();
  assert.equal(calls, 2);
  assert.equal(p.get('dr-evidence-status').textContent, 'No review details yet.');
  assert.equal(p.get('dr-evidence-body').textContent, '');
  p.location.hash = '#work';
  p.window.dispatch('hashchange');
  p.renderDrawer(f);
  assert.equal(p.get('dr-evidence').hidden, true);
  p.location.hash = '#work/T2';
  p.window.dispatch('hashchange');
  p.renderDrawer(f);
  await settle();
  assert.equal(p.get('dr-evidence-status').textContent, 'Review details are unavailable.');
});

test('The architecture proposal offers to show the review above the empty NOW diagram', async () => {
  const p = page('#architecture', async () => response({}, 204));
  const f = firstRunFrame();
  f.requests = [];
  f.decision = { kind: 'architecture', title: 'Revision 1', nodes: [], lines: [],
    choices: [{ id: 'architecture.open', label: 'Open architecture review' }] };
  f.act = { tokens: { 'choice:architecture.open/': 'named-token' } };
  p.renderArchitecture(f);
  await settle();
  assert.equal(p.get('aw-toolbar').hidden, true);
  assert.equal(p.get('aw-help').hidden, true);
  assert.equal(p.get('aw-notice').textContent, 'No project-wide architecture contract has been accepted yet.');
  const [open] = p.get('ar-acts').children;
  assert.equal(open.textContent, 'Show the review here');
  assert.equal(open.className, 'primary');
  assert.ok(html.indexOf('id="ar-acts"') < html.indexOf('id="aw-toolbar"'));
});

test('Settings show recorded tokens and the session label, and no budget', () => {
  const p = page('#settings');
  p.renderSettings({
    v: 1, top: { workMode: 'auto' }, ready: { checks: [], defaults: [], sessionLabel: 'AUTO' },
    plan: { tokens: 42 }, settings: { revision: 1, rows: [
      { key: 'rework-limit', effective: '2', value: '2', units: 'attempts',
        scope: 'project', source: 'project', applies: 'next run' },
    ] },
  });
  const facts = p.get('set-facts').textContent;
  assert.doesNotMatch(facts, /Budget/);
  const rows = p.get('settings-controls').textContent;
  assert.match(rows, /Rework attempts per task/);
  assert.doesNotMatch(rows, /Tokens per plan|Cost per plan|Time per plan/);
  assert.match(facts, /Tokens this run42/);
  assert.match(facts, /Session labelAUTO/);
});

test('A task in two states shows two chips, and the run controls sit in the progress panel', () => {
  const p = page('#work');
  const frame = { tasks: [
    { id: 'T1', title: 'One', state: 'building', note: 'rework 1' },
    { id: 'T2', title: 'Two', state: 'building' }
  ], lanes: { items: [] } };
  p.renderTasks(frame);
  const chips = row => row.children[2].firstChild.children.map(c => c.textContent);
  const rows = p.get('task-rows').children;
  assert.deepEqual(chips(rows[0]), ['sent back 1×', 'building']);
  assert.deepEqual(chips(rows[1]), ['building']);
  assert.equal(rows[0].children.length, 3, 'task, worker and state: the title leads and the id is small');
  assert.equal(rows[0].firstChild.firstChild.textContent, 'One');
  assert.equal(rows[0].firstChild.children[1].className, 't-id');
  const panel = html.indexOf('id="home-progress"');
  assert.ok(panel > 0);
  assert.ok(html.indexOf('id="run-controls"') > panel);
  assert.ok(html.indexOf('id="run-controls"') < html.indexOf('id="conversation"'));
});

test('Home follows the terminal owner turn during planning', () => {
  const p = page();
  const f = firstRunFrame();
  f.screen = 'planning';
  f.top.state = 'YOUR TURN';
  f.nowLine = { fromYou: 'the architecture is ready for you to accept', fromYouOK: false };
  p.renderHome(f);
  assert.match(p.get('home-empty').textContent, /Your turn/);
  assert.doesNotMatch(p.get('home-empty').textContent, /is planning/);
});

test('Plan replies keep their line breaks and the task status can wrap beside Close', () => {
  assert.match(css, /\.feedback\s*\{[^}]*white-space:\s*pre-wrap/);
  assert.match(css, /\.drstate\s+\.chip\s*\{[^}]*white-space:\s*normal/);
  assert.doesNotMatch(css, /\.workgrid\.open\s*\{[^}]*minmax\(0, 5fr\)/);
  assert.match(html, /id="pl-spark-empty"[^>]*>No merges in the last hour/);
});

test('An open architecture review still needs Accept after it has been viewed and the decision card disappears', () => {
  const p = page('#architecture', () => Promise.resolve({ok: false}));
  const f = firstRunFrame();
  // 42322fee (0.9.14): the server picks the From you line (applyFromYou);
  // an architecture that waits for Accept is that line, and the page shows it.
  f.nowLine = { fromYou: 'Accept the architecture', fromYouOK: false, fromYouArchitecture: true, architecturePending: true };
  f.review = { key: 'draft-review', readOnly: false };
  p.renderReview(f);
  p.renderTop(f);
  assert.equal(p.get('n-architecture').querySelector('.dot').hidden, false);
  assert.match(p.get('you').textContent, /Accept/);
  f.nowLine = { fromYou: 'nothing', fromYouOK: true, fromYouArchitecture: false, architecturePending: false };
  p.renderTop(f);
  assert.equal(p.get('n-architecture').querySelector('.dot').hidden, true);
});

test('Home shows the terminal prompt and a queued reply explains the wait', () => {
  const p = page();
  const f = firstRunFrame();
  const prompt = "Claude is asking a question in the terminal chat. Answer it there.";
  f.nowLine = { fromYou: prompt, fromYouOK: false, chatPrompt: prompt };
  p.renderHome(f);
  p.showQueuedChatFeedback(f);
  assert.match(p.get('home-empty').textContent, /Answer it there/);
  assert.match(p.get('feedback').textContent, /Queued until the chat is ready.*Answer it there/);
  p.showQueuedChatFeedback({ nowLine: {} });
  assert.doesNotMatch(p.get('feedback').textContent, /Answer it there/);
});

test('The header gives timestamped runs a readable label and uses the page wording for the next step', () => {
  const p = page();
  const f = firstRunFrame();
  f.top.run = 'RUN-1796746513340787000';
  f.nowLine = { fromYou: 'the next step is yours: /marshal plan, /marshal architecture or /marshal tasks', fromYouOK: false };
  p.renderTop(f);
  assert.match(p.get('t-run').textContent, /Run from/);
  assert.doesNotMatch(p.get('t-run').textContent, /1796746513340787000/);
  assert.equal(p.get('you').textContent, 'Choose the next step above');
});

test('A zero-only merge chart displays the empty state', () => {
  const p = page();
  const f = firstRunFrame();
  f.plan = { ...f.plan, title: '1 task', throughput: Array(12).fill(0) };
  p.renderPlan(f);
  assert.equal(p.get('pl-spark-fig').hidden, true);
  assert.equal(p.get('pl-spark-empty').hidden, false);
});

test('Queued chat feedback clears after the live queue drains', () => {
  const p = page();
  p.showQueuedChatFeedback({ nowLine: { chatQueued: true } });
  assert.match(p.get('feedback').textContent, /queued/i);
  p.showQueuedChatFeedback({ nowLine: { chatQueued: false } });
  assert.equal(p.get('feedback').hidden, true);
});

test('An empty Architecture page offers a project draft without a goal', async () => {
  const p = page('#architecture', async () => response({}, 204));
  const f = firstRunFrame();
  f.requests = [];
  f.settingsActions = {projectId: 'project', capabilities: [
    {op: 'manual/architecture', target: {kind: 'project', id: 'project'}, revision: 0, attemptId: 'binding'},
  ]};
  p.setFrame(f);
  p.renderArchitecture(f);
  await settle();
  const draft = p.get('ar-acts').children.find(b => b.textContent === 'Draft the architecture from the code');
  assert.ok(draft);
  draft.dispatch('click');
  assert.deepEqual(Object.keys(p.previews[0][0].payload), []);
});

test('Settings acknowledges visible crash drops once across visits and stale frames', async () => {
  let visible;
  const readMemory = async () => ({ ok: true, d: { results: [] } });
  const p = page('#home', { readMemory, IntersectionObserver: class {
    constructor(callback) { visible = () => callback([{ isIntersecting: true }], this); }
    observe() {}
    disconnect() {}
  } });
  const f = firstRunFrame();
  const row = { key: 'crash-reports', value: 'always', scope: 'user', notDelivered: 'MR-AAAAAAAA' };
  f.ready.defaults = [];
  f.settings = { rows: [row] };
  const sent = [];
  const serverDrops = new Set([row.notDelivered]);
  function visit(hash) {
    p.location.hash = hash;
    p.routeSettings(f, async body => {
      sent.push(body.action + ' ' + body.value);
      if (body.action === 'ack-crash-drops') serverDrops.delete(body.value);
      return { ok: true };
    });
    return p.get('settings-controls').textContent;
  }
  assert.doesNotMatch(visit('#home'), /not delivered/);
  assert.match(visit('#settings'), /not delivered .*MR-AAAAAAAA/);
  const stale = visible;
  visit('#home');
  stale();
  assert.deepEqual(sent, []);
  assert.match(visit('#settings'), /not delivered .*MR-AAAAAAAA/);
  visible();
  await settle();
  row.notDelivered = [...serverDrops].join(' ');
  assert.match(visit('#settings'), /MR-AAAAAAAA/, 'keep the notice readable during this visit');
  visit('#home');
  row.notDelivered = 'MR-AAAAAAAA';
  assert.doesNotMatch(visit('#settings'), /not delivered/);
  serverDrops.add('MR-BBBBBBBB');
  row.notDelivered += ' MR-BBBBBBBB';
  const next = visit('#settings');
  assert.doesNotMatch(next, /MR-AAAAAAAA/);
  assert.match(next, /not delivered .*MR-BBBBBBBB/);
  visible();
  await settle();
  visit('#home');
  assert.doesNotMatch(visit('#settings'), /not delivered/);
  assert.deepEqual(sent, ['ack-crash-drops MR-AAAAAAAA', 'ack-crash-drops MR-BBBBBBBB']);
  row.notDelivered = [...serverDrops].join(' ');
  const fresh = page('#settings', { readMemory });
  fresh.routeSettings(f, async body => { sent.push(body.value); return { ok: true }; });
  assert.doesNotMatch(fresh.get('settings-controls').textContent, /not delivered/);
  assert.equal(sent.length, 2);
});

test('Settings retries interrupted acknowledgements without repeating the notice after reload', async () => {
  const session = new Map();
  const readMemory = async () => ({ ok: true, d: { results: [] } });
  const f = firstRunFrame();
  f.ready.defaults = [];
  f.settings = { rows: [{ key: 'crash-reports', value: 'always', notDelivered: 'MR-AAAAAAAA' }] };
  const first = page('#settings', { session, readMemory });
  first.routeSettings(f, async () => ({ ok: false }));
  assert.match(first.get('settings-controls').textContent, /not delivered .*MR-AAAAAAAA/);
  await settle();
  const next = page('#settings', { session, readMemory });
  const sent = [];
  next.routeSettings(f, async body => { sent.push(body.value); return { ok: true }; });
  assert.doesNotMatch(next.get('settings-controls').textContent, /not delivered/);
  await settle();
  assert.deepEqual(sent, ['MR-AAAAAAAA']);
  assert.equal(session.get('marshal-crash-drops'), '');
});

test('Settings group the keys, name them in words, stage a choice and apply it from one bar', () => {
  const p = page('#settings');
  const f = firstRunFrame();
  f.v = 1; f.plan = {}; f.system = {}; f.ready = { checks: [], defaults: [] };
  const row = (key, value, extra = {}) => ({ key, value, effective: value, scope: 'project', source: 'project', applies: 'next run', ...extra });
  f.settings = { revision: 4, rows: [
    row('work-mode', 'auto', { applies: 'between goals' }),
    row('control', 'free'),
    row('codex-enabled', 'on', { applies: 'next admission' }),
    row('final-provider', 'any'),
    row('final-model', 'required', { lockedReason: 'canonical completion requires the independent verifier' }),
    row('rework-limit', '2', { units: 'attempts' }),
    row('mystery-key', 'x'),
  ] };
  const cap = (key, values) => ({ op: 'settings/set', revision: 4, token: 't-' + key, values, target: { kind: 'setting', id: key } });
  f.settingsActions = { projectId: 'fixture', capabilities: [cap('work-mode', ['auto', 'manual']), cap('control', ['free', 'strict']),
    cap('codex-enabled', ['on', 'off']), cap('final-provider', ['any', 'codex', 'claude', 'opencode', 'agy']), cap('rework-limit')] };
  p.setFrame(f);
  p.renderSettings(f);
  const text = p.get('settings-controls').textContent;
  for (const heading of ['Work mode and control', 'Providers and workers', 'Review and checks', 'Limits', 'Advanced'])
    assert.match(text, new RegExp(heading));
  assert.match(text, /Work modeWho moves a goal/, 'a human label, then its meaning');
  assert.match(text, /work-mode/, 'the raw key stays, small');
  assert.match(text, /required Locked.*[Cc]anonical completion requires/, 'a locked row says why');
  assert.match(text, /Mystery key/, 'an unknown key is still shown, under Advanced');
  assert.match(p.get('set-nav').textContent, /Work mode and controlProviders and workers/);
  assert.equal(p.get('set-bar').hidden, true, 'no bar while nothing changed');
  assert.equal(html.includes('Preview change'), false);

  // Choose Manual: the row says changed, the bar counts it, nothing is sent yet.
  const find = (node, pred) => pred(node) ? node : node.children.map(c => find(c, pred)).find(Boolean);
  const workMode = find(p.get('settings-controls'), n => n.dataset && n.dataset.key === 'work-mode');
  const manual = find(workMode, n => n.tag === 'button' && n.textContent === 'Manual');
  manual.onclick();
  assert.match(workMode.textContent, /Changed.*Auto → Manual\. Applies between goals\./);
  assert.equal(p.get('set-bar').hidden, false);
  assert.equal(p.get('set-bar-count').textContent, '1 change');
  assert.equal(p.previews.length, 0, 'choosing alone never calls the server');
  assert.equal(p.get('set-bar-review').hidden, false);
  p.get('set-bar-review').onclick();
  assert.equal(p.get('set-bar-apply').hidden, false);
  assert.equal(p.get('set-bar-apply').textContent, 'Apply 1 change');
  assert.match(p.get('set-bar-list').textContent, /Work mode Auto → Manual/);

  // A second change, then Discard returns every row to its saved value.
  const sw = find(find(p.get('settings-controls'), n => n.dataset && n.dataset.key === 'codex-enabled'), n => n.attrs && n.attrs.get('role') === 'switch');
  sw.onclick();
  assert.equal(p.get('set-bar-count').textContent, '2 changes');
  p.get('set-bar-discard').onclick();
  assert.equal(p.get('set-bar').hidden, true);
  assert.doesNotMatch(p.get('settings-controls').textContent, /Changed/);
});

test('Settings without a writer are read-only, and no rows yet shows a waiting state', () => {
  const p = page('#settings');
  const f = firstRunFrame();
  f.v = 1; f.plan = {}; f.system = {}; f.ready = { checks: [], defaults: [] };
  f.settings = { revision: 0, rows: [] };
  p.setFrame(f);
  p.renderSettings(f);
  assert.equal(p.get('set-loading').hidden, false);
  f.settings = { revision: 1, rows: [{ key: 'control', value: 'free', effective: 'free', scope: 'project', source: 'project', applies: 'next run' }] };
  p.renderSettings(f);
  assert.equal(p.get('set-loading').hidden, true);
  assert.equal(p.get('set-readonly').hidden, false);
  assert.match(p.get('settings-controls').textContent, /ControlHow Marshal controls[\s\S]*Free Locked Read only on the Web Board/);
});

test('Settings show an outside edit until the server changes its source', () => {
  const p = page('#settings');
  const f = firstRunFrame();
  f.v = 1; f.plan = {}; f.system = {}; f.ready = { checks: [], defaults: [] };
  const source = 'changed outside Marshal; set it again to confirm it';
  const row = { key: 'notifications', value: 'on', scope: 'project file', source };
  f.settings = { revision: 1, rows: [row] };
  p.setFrame(f);
  p.renderSettings(f);
  const controls = p.get('settings-controls');
  assert.ok(controls.textContent.includes(source));
  assert.equal(p.get('set-readonly').hidden, false);
  assert.equal(p.get('set-bar').hidden, true);
  row.source = 'project file or default';
  p.renderSettings(f);
  assert.doesNotMatch(controls.textContent, /changed outside Marshal/);
  row.source = 'runtime default · pinned: you set this value';
  p.renderSettings(f);
  assert.match(controls.textContent, / · pinned: you set this value/);
  assert.equal(p.previews.length, 0);
});

test('Marshal model field matches the catalogue in default Manual mode', () => {
  const find = (node, pred) => pred(node) ? node : node.children.map(c => find(c, pred)).find(Boolean);
  for (const [mode, frame] of Object.entries(modelFixture.frames)) {
    const p = page('#settings');
    p.setFrame(frame);
    p.renderSettings(frame);
    const controls = p.get('settings-controls');
    const input = find(controls, n => n.tag === 'input');
    const alert = find(controls, n => n.attrs.get('role') === 'alert');
    const enter = value => { input.value = value; input.oninput(); };

    if (mode !== 'manual' || modelFixture.edition !== 'default') {
      enter('opus[1m]');
      assert.equal(alert.textContent, '');
      assert.equal(p.get('set-bar-count').textContent, '1 change');
      continue;
    }
    for (const [value, message] of Object.entries(modelFixture.messages)) {
      enter('other-model');
      enter(value);
      // The page refuses exactly what the catalogue's pair rule refuses.
      const invalid = !!message;
      assert.equal(!!alert.textContent, invalid, JSON.stringify(value));
      assert.equal(input.attrs.get('aria-invalid'), invalid ? 'true' : undefined, JSON.stringify(value));
      assert.equal(p.get('set-bar-count').textContent, invalid ? '0 changes' : '1 change', JSON.stringify(value));
    }
    enter('provider default');
    p.get('set-bar-review').onclick();
    assert.match(p.get('set-bar-list').textContent, /saved-model · effort high → default · effort high/);
  }
});

test('Settings omit a model invalidated while another change is saving', { skip: modelFixture.edition !== 'default' }, async () => {
  const frame = structuredClone(modelFixture.frames.manual);
  const actions = frame.settingsActions;
  actions.projectId = 'fixture';
  actions.capabilities.push({
    op: 'settings/set', target: { kind: 'setting', id: 'codex-enabled' }, values: ['on', 'off']
  });
  frame.settings.rows.push({ key: 'codex-enabled', value: 'on' });
  const requests = [];
  let startSave, finishSave;
  const saving = new Promise(resolve => { startSave = resolve; });
  const saved = new Promise(resolve => { finishSave = resolve; });
  const p = page('#settings', async (path, options) => {
    if (path === '/api/board') return { ok: true, text: async () => JSON.stringify(frame) };
    assert.equal(path, '/api/act');
    const body = JSON.parse(options.body);
    requests.push(body);
    if (body.preview) return response({ confirmation: 'confirmed' });
    startSave();
    await saved;
    return response({ status: 'applied', requestId: body.requestId });
  });
  const find = (node, pred) => pred(node) ? node : node.children.map(c => find(c, pred)).find(Boolean);
  const control = pred => find(p.get('settings-controls'), pred);
  const modelInput = () => control(n => n.tag === 'input');
  const enter = value => { const input = modelInput(); input.value = value; input.oninput(); };
  p.setFrame(frame);
  p.renderSettings(frame);
  control(n => n.attrs.get('role') === 'switch').onclick();
  enter('other-model');
  p.get('set-bar-review').onclick();
  assert.equal(p.get('set-bar-apply').textContent, 'Apply 2 changes');
  const apply = p.get('set-bar-apply').onclick();
  await Promise.race([saving, apply.then(() => { throw new Error('The first save did not start'); })]);
  enter('two words');
  finishSave();
  await apply;

  assert.deepEqual(requests.map(r => [r.preview === true, r.payload]), [
    [true, { key: 'codex-enabled', value: 'off' }],
    [false, { key: 'codex-enabled', value: 'off' }]
  ]);
  assert.equal(p.get('set-bar-status').textContent, 'Saved 1 change.');
  assert.equal(modelInput().value, 'two words');
  assert.equal(modelInput().attrs.get('aria-invalid'), 'true');
  assert.equal(control(n => n.attrs.get('role') === 'alert').textContent, 'Choose a model and an effort together, each one name; nothing was staged.');
});

test('A model made invalid during its own preview is not submitted', { skip: modelFixture.edition !== 'default' }, async () => {
  const frame = structuredClone(modelFixture.frames.manual);
  frame.settingsActions.projectId = 'fixture';
  const requests = [];
  let startPreview, finishPreview;
  const previewing = new Promise(resolve => { startPreview = resolve; });
  const previewed = new Promise(resolve => { finishPreview = resolve; });
  const p = page('#settings', async (path, options) => {
    if (path === '/api/board') return { ok: true, text: async () => JSON.stringify(frame) };
    assert.equal(path, '/api/act');
    const body = JSON.parse(options.body);
    requests.push(body);
    if (body.preview) { startPreview(); await previewed; return response({ confirmation: 'confirmed' }); }
    return response({ status: 'applied', requestId: body.requestId });
  });
  const find = (node, pred) => pred(node) ? node : node.children.map(c => find(c, pred)).find(Boolean);
  const control = pred => find(p.get('settings-controls'), pred);
  const modelInput = () => control(n => n.tag === 'input');
  const enter = value => { const input = modelInput(); input.value = value; input.oninput(); };
  p.setFrame(frame);
  p.renderSettings(frame);
  enter('other-model');
  p.get('set-bar-review').onclick();
  const apply = p.get('set-bar-apply').onclick();
  await Promise.race([previewing, apply.then(() => { throw new Error('The preview did not start'); })]);
  enter('two words');
  finishPreview();
  await apply;

  assert.deepEqual(requests.map(r => r.preview === true), [true]);
  assert.equal(modelInput().value, 'two words');
  assert.equal(modelInput().attrs.get('aria-invalid'), 'true');
  assert.equal(control(n => n.attrs.get('role') === 'alert').textContent, 'Choose a model and an effort together, each one name; nothing was staged.');
  assert.equal(frame.settings.rows[0].value, 'saved-model');
});

test('Limit windows read 5h, weekly or 30d and never a count of minutes', () => {
  const p = page();
  assert.equal(p.humaneWindow('43200m'), '30d');
  assert.equal(p.humaneWindow('300m'), '5h');
  assert.equal(p.humaneWindow('10080m'), 'weekly');
  assert.equal(p.humaneWindow('wk'), 'weekly');
  assert.equal(p.humaneWindow('45m'), '45m');
  assert.equal(p.windowTitle('43200m'), '30-day window');
  assert.equal(p.windowTitle('5h'), '5-hour window');
  const now = Date.parse('2026-12-01T12:00:00Z');
  const row = (window, percentLeft) => ({ window, percentLeft, resetsAt: '2026-12-02T12:00:00Z' });
  const main = { rows: [row('5h', 58), row('weekly', 71), row('43200m', 90)] };
  const best = { row: main.rows[0], pct: 58 };
  const words = p.headerWords(main, best, false, now);
  assert.equal(words, '5h 58% · weekly 71% · 30d 90% left');
  assert.doesNotMatch(words, /\d{4,}m/);
});

test('Work names the worker in words and keeps the task title first', () => {
  const p = page('#work');
  assert.equal(p.laneWords('claude-1', 'claude'), 'claude · worker 1');
  assert.equal(p.laneWords('odd', 'claude'), 'odd');
  assert.equal(p.workerLabel({ writer: 'agy' }, null), 'agy');
  const frame = { tasks: [{ id: 'T03', title: 'link to a shared list', state: 'building', writer: 'claude' }, { id: 'T04', title: 'queued thing', state: 'waiting' }],
    lanes: { items: [{ name: 'claude-1', provider: 'claude', task: 'T03 link to a shared list', step: 'edit', elapsedSec: 5, signal: {} }] } };
  p.renderTasks(frame);
  const rows = p.get('task-rows').children;
  assert.equal(rows[0].firstChild.firstChild.textContent, 'link to a shared list');
  assert.equal(rows[0].children[1].textContent, 'by claude · worker 1');
  assert.doesNotMatch(rows[0].firstChild.firstChild.textContent, /claude-1/);
  assert.equal(rows[1].children[1].textContent, 'Not assigned yet');
  frame.tasks[0].model = 'sonnet-5.5';
  frame.tasks[0].effort = 'high';
  p.renderTasks(frame);
  assert.equal(p.get('task-rows').children[0].children[1].textContent, 'by claude · worker 1 · sonnet-5.5 · high effort');
});

test('Memory says what its states mean in words and explains an empty memory', async () => {
  assert.equal(page().memStatus({ lifecycle: 'candidate' }).text, 'Proposed');
  assert.equal(page().memStatus({ lifecycle: 'durable', authority: 'operator' }).text, 'Confirmed by you');
  assert.equal(page().memStatus({ lifecycle: 'durable', authority: 'agent' }).text, 'Awaiting your confirmation');
  assert.equal(page().memStatus({ lifecycle: 'rejected' }).text, 'Rejected');
  const p = page('#memory', { readMemory: async () => ({ ok: true, d: { entries: [], counts: { healthy: true, total: 0 } } }) });
  await p.memLoad(false);
  const empty = p.get('mem-empty');
  assert.equal(empty.hidden, false);
  assert.match(empty.textContent, /No memory yetMemory is what Marshal keeps about this project/);
  assert.match(empty.textContent, /confirm or reject it/);
});

test('Memory opens the first record on a wide screen and leaves a phone on the list', async () => {
  const reads = [];
  const entries = [{ id: 'MEM-1', title: 'One', lifecycle: 'durable', authority: 'operator' }, { id: 'MEM-2', title: 'Two' }];
  const read = wide => async path => { reads.push(path); return path.startsWith('/api/memory/record') ? { ok: true, d: { id: 'MEM-1', title: 'One' } } : { ok: true, d: { entries, counts: { healthy: true, total: 2 } } }; };
  const wide = page('#memory', { readMemory: read(true) });
  wide.window.matchMedia = query => ({ matches: /min-width: 1001px/.test(query) });
  await wide.memLoad(false);
  await new Promise(resolve => setImmediate(resolve));
  assert.ok(reads.some(path => path.includes('id=MEM-1')), 'the first record is read at once');
  reads.length = 0;
  const phone = page('#memory', { readMemory: read(false) });
  phone.window.matchMedia = () => ({ matches: false });
  await phone.memLoad(false);
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(reads.some(path => path.startsWith('/api/memory/record')), false, 'a phone starts on the list');
});

test('Activity names its kinds in words and groups by day', () => {
  const p = page('#activity');
  assert.equal(p.kindWords('arch'), 'Architecture');
  assert.equal(p.kindWords('signal'), 'Warning');
  assert.equal(p.kindWords('error'), 'Problem');
  assert.equal(p.kindWords('mystery'), 'Mystery');
  const now = new Date();
  assert.equal(p.dayName(now.toISOString()), 'Today');
  assert.equal(p.dayName(new Date(now.getTime() - 86400000).toISOString()), 'Yesterday');
  assert.equal(p.dayName(''), 'Earlier');
  const f = firstRunFrame();
  p.get('rq-rows').closest = () => ({ hidden: false });
  f.requests = []; f.chat = {}; f.steps = { items: [], model: '' };
  f.activity = [{ at: now.toISOString(), kind: 'arch', text: 'rev 1 accepted', tone: 'ok', count: 1 }];
  p.renderActivity(f);
  const group = p.get('act-groups').children[0];
  assert.equal(group.children[0].textContent, 'Today');
  assert.match(group.children[1].textContent, /Architecture/);
});

test('A team card leads with one plain health line', () => {
  const p = page('#team');
  const now = Date.parse('2026-12-01T12:00:00Z');
  const ok = { provider: 'claude', installed: true, signedIn: true };
  const ready = p.providerHealth(ok, [{ state: 'usable', rows: [{ window: '5h', percentLeft: 40, resetsAt: '2026-12-01T15:00:00Z' }] }], null, now);
  assert.equal(ready.text + '/' + ready.tone, 'Ready/ok');
  assert.equal(p.providerHealth({ installed: false }, [], null, now).text, 'Not installed');
  assert.equal(p.providerHealth({ installed: true, tag: 'not signed in' }, [], null, now).text, 'Needs sign-in');
  const out = p.providerHealth(ok, [{ state: 'out', rows: [{ window: '5h', percentLeft: 0, resetsAt: '2026-12-01T15:00:00Z' }] }], null, now);
  assert.equal(out.tone, 'bad');
  assert.match(out.text, /^Limit reached · resets at /);
});

test('Stop and Continue preview the same Board-session target', () => {
  const p = page('#work');
  const frame = capabilities('run', 'session', 'run/stop', 'run/resume');
  frame.settingsActions.capabilities.forEach(c => {
    c.runId = 'session';
    c.attemptId = 'board-work-control';
  });
  p.setFrame(frame);
  p.renderRunControls(frame);
  const [stop, resume] = p.get('run-controls').children;
  assert.equal(stop.text, 'Stop');
  assert.equal(resume.text, 'Continue');
  stop.onclick();
  resume.onclick();
  assert.deepEqual(p.previews.map(([req]) => req.op), ['run/stop', 'run/resume']);
  for (const [req] of p.previews) {
    assert.equal(req.runId, 'session');
    assert.equal(req.attemptId, 'board-work-control');
    assert.equal(req.target.id, 'session');
  }
});

test('The header folds to a phone summary and the theme choice lives in Settings only', () => {
  assert.match(html, /id="limits-toggle"[^>]*aria-expanded="false"[^>]*aria-controls="t-limits"/);
  assert.match(html, /id="theme-row"/);
  assert.doesNotMatch(html, /id="setsec-appearance"/);
  assert.match(html, /id="aw-help-btn"[^>]*aria-label="How to use the diagram"/);
  assert.match(html, /id="ar-review-full" class="ghost strong"/);
});

test('A locked setting row says why, and where it can be changed', () => {
  const p = page('#settings');
  assert.match(p.settingLockText({ key: 'rework-limit' }, 'fixed at 15 minutes in this edition'), /^Fixed at 15 minutes in this edition\.$/);
  assert.doesNotMatch(p.settingLockText({ key: 'x', source: 'edition policy' }, 'fixed runtime policy'), /terminal/);
  assert.match(p.settingLockText({ key: 'web-auto-open', source: 'launch environment' }, ''), /launch configuration/);
  assert.match(p.settingLockText({ key: 'work-mode' }, ''), /between goals/);
  assert.match(p.settingLockText({ key: 'display-theme', scope: 'user' }, ''), /Read only on the Web Board/);
  assert.doesNotMatch(p.settingLockText({ key: 'k' }, ''), /cannot change this right now/);
});

test('A value the server confirmed shows at once and never flashes back to the old one', () => {
  const p = page('#settings');
  const applied = { 'rework-limit': { value: '4', at: 1000 } };
  const old = [{ key: 'rework-limit', value: '2', effective: '2', next: '2' }, { key: 'control', value: 'free' }];
  const shown = p.settingRowsWithApplied(old, applied, 2000);
  assert.equal(shown[0].value, '4'); assert.equal(shown[0].effective, '4'); assert.equal(shown[1].value, 'free');
  assert.equal(old[0].value, '2', 'the frame is not edited');
  assert.ok(applied['rework-limit'], 'kept until a frame holds it');
  const next = p.settingRowsWithApplied([{ key: 'rework-limit', value: '4' }], applied, 3000);
  assert.equal(next[0].value, '4'); assert.equal(applied['rework-limit'], undefined);
  const stuck = { a: { value: '9', at: 0 } };
  assert.equal(p.settingRowsWithApplied([{ key: 'a', value: '1' }], stuck, 31000)[0].value, '1', 'an override never outlives 30 s');
});

test('One window picks the header figure, the phone summary and the Team badge', () => {
  const p = page('#team');
  const now = Date.parse('2026-12-01T12:00:00Z'), later = '2026-12-02T12:00:00Z';
  const quota = (rows, extra) => Object.assign({ provider: 'codex', asOf: '2026-12-01T11:59:00Z', freshForSec: 1800, rows }, extra);
  const full = quota([{ window: '5h', percentLeft: 100, resetsAt: later }, { window: 'weekly', percentLeft: 0, resetsAt: later }]);
  for (const stale of [false, true]) {
    const q = Object.assign({}, full, stale ? { stale: true } : {});
    const st = p.limitStanding(q, now);
    assert.equal(st.best.pct, 0, 'the weekly 0% is the tightest window, stale or not');
    assert.equal(st.limited, true);
    assert.equal(st.stale, stale);
    const health = p.providerHealth({ installed: true, signedIn: true }, [q], null, now);
    assert.match(health.text, /^Limit reached · resets at /); assert.equal(health.tone, 'bad');
  }
  const ok = quota([{ window: '5h', percentLeft: 58, resetsAt: later }, { window: 'weekly', percentLeft: 71, resetsAt: later }]);
  assert.equal(p.limitStanding(ok, now).best.pct, 58);
  assert.equal(p.limitStanding(ok, now).limited, false);
  assert.equal(p.providerHealth({ installed: true, signedIn: true }, [ok], null, now).text, 'Ready');
  const stale = Object.assign({}, ok, { stale: true });
  assert.equal(p.limitStanding(stale, now).stale, true);
  assert.match(p.headerWords(stale, p.limitStanding(stale, now).best, true, now), /5h 58% · weekly 71% left/, 'a stale reading keeps every window');
  assert.match(p.providerHealth({ installed: true, signedIn: true }, [stale], null, now).text, /stale/);
  // A 0% window whose reset time has passed no longer gates work.
  const passed = quota([{ window: '5h', percentLeft: 80, resetsAt: later }, { window: 'weekly', percentLeft: 0, resetsAt: '2026-12-01T11:00:00Z' }]);
  assert.equal(p.limitStanding(passed, now).limited, false);
});

test('Work waits in words for the owner: the Accept of the architecture, not a plan being written', () => {
  const p = page('#work');
  const f = firstRunFrame();
  f.nowLine = { architecturePending: true, fromYouArchitecture: true, fromYouOK: false, fromYou: 'Accept the architecture' };
  f.decision = null; f.paused = null; f.chat = {};
  assert.match(p.ownerWaitingWords(f), /Accept the architecture/);
  f.nowLine = { fromYouOK: false, fromYou: 'Your turn: tell the Marshal the goal' };
  assert.match(p.ownerWaitingWords(f), /waits for you/);
  f.nowLine = { fromYouOK: true, fromYou: 'nothing' };
  assert.equal(p.ownerWaitingWords(f), '');
});

test('Memory shows its search as soon as there is one record', () => {
  const p = page('#memory');
  assert.equal(p.memBare({ healthy: true, total: 0 }, []), true);
  assert.equal(p.memBare({ healthy: true, total: 1 }, []), false);
  assert.equal(p.memBare({ healthy: true, total: 0 }, [{ id: 'MEM-1' }]), false, 'a listed record wins over stale counts');
  assert.equal(p.memBare(null, []), false);
});

test('Activity says the provider command in a sentence', () => {
  const p = page('#activity');
  // 0.9.2 "Marshal picks the planner itself from the signed-in providers".
  assert.equal(p.plainText('Choose your planner: run `/provider use <name>`.'), 'Marshal chooses the planner once a provider is signed in.');
  assert.equal(p.plainText('No engine is your Marshal yet. Marshal takes the first one it finds signed in; `/marshal model <name>` chooses one yourself.'), 'Marshal chooses the planner once a provider is signed in.');
  assert.doesNotMatch(p.plainText('Choose another planner with `/provider use <name>`.'), /<name>/);
});

test('An older Settings receipt cannot override the current work mode', () => {
  const p = page('#settings');
  const applied = { 'work-mode': { value: 'auto', revision: 2, at: 1000 } };
  const rows = [{ key: 'work-mode', value: 'manual', effective: 'manual', next: 'manual' }];
  assert.equal(p.settingRowsWithApplied(rows, applied, 2000, 3)[0].value, 'manual');
  assert.equal(applied['work-mode'], undefined);
  applied['work-mode'] = { value: 'auto', revision: 4, at: 2000 };
  rows[0].lockedReason = 'goal active';
  assert.equal(p.settingRowsWithApplied(rows, applied, 3000, 3)[0].effective, 'manual');
});

test('The current run keeps its mixed counts while an earlier run is merged', () => {
  const p = page();
  const f = firstRunFrame();
  f.screen = 'run';
  f.top = { run: 'Example', workers: 5, reviewing: 5 };
  f.tasks = [{ id: 'T1', state: 'building' }, { id: 'T2', state: 'review' }, { id: 'T3', state: 'review' }];
  const work = (sentence, now) => {
    f.nowLine.work = sentence;
    p.renderHome(f);
    assert.ok(p.get('now').textContent.includes(now), p.get('now').textContent);
  };
  const tail = ' · 2 of 5 merged in other runs (1)';
  // The rows are the truth for what is active; the rest is kept.
  work('Current run · 3 building · 0 reviewing · 1 interrupted · 2 queued · 1 stuck' + tail,
    'Current run · 1 building · 2 reviewing · 1 interrupted · 2 queued · 1 stuck' + tail);
  work('Current run · 1 interrupted' + tail, 'Current run · 1 building · 2 reviewing · 1 interrupted' + tail);
  f.tasks = [{ id: 'T1', state: 'merged' }];
  work('Current run · 1 building · 0 reviewing · 1 interrupted' + tail, 'Current run · 1 interrupted' + tail);
  work('Current run · 1 building · 0 reviewing' + tail, 'Current run · none running' + tail);
});

// reportPage opens the page on its report form with a network that counts how
// often the list of earlier reports is read. The link is opened by hand.
function reportPage(arg) {
  const reply = d => ({ ok: true, status: 200, json: async () => d });
  const results = [], sent = [];
  let open;
  const p = page('#settings/report', { ...arg, network(path, options = {}) {
    if (path === '/api/session') return new Promise(resolve => { open = () => resolve(reply({ session: 'synthetic-session' })); });
    if (path === '/api/report/preview') return Promise.resolve(reply({ id: 'MR-ABCDEFGH', token: 'synthetic-preview', text: 'Scrubbed preview', body: '{}' }));
    if (path === '/api/report/send') {
      sent.push(JSON.parse(options.body).token);
      return Promise.resolve(reply({ state: 'sent', line: 'The report was sent.' }));
    }
    if (path !== '/api/report/results') return Promise.resolve(reply({}));
    results.push(options.headers.Authorization);
    return Promise.resolve(reply({ results: sent.map(() => ({ line: 'MR-ABCDEFGH was sent' })) }));
  } });
  return { ...p, results, sent, open: () => open(), settle: () => new Promise(resolve => setImmediate(resolve)) };
}

test('The report page reads the earlier reports once with a fresh link', async () => {
  const p = reportPage({ search: '?t=synthetic-link' });
  await p.settle();
  assert.deepEqual(p.results, [], 'nothing is read before the link is opened');
  p.open();
  await p.settle();
  assert.deepEqual(p.results, ['Bearer synthetic-session']);
});

test('The report page reads the earlier reports once with a saved session', async () => {
  const p = reportPage({ session: new Map([['marshal-board-session', 'saved-session']]) });
  await p.settle();
  assert.deepEqual(p.results, ['Bearer saved-session']);
});

test('The report page reads the earlier reports once when the address changes while it connects', async () => {
  const p = reportPage({ search: '?t=synthetic-link' });
  p.location.hash = '#settings/report/MR-ABCDEFGH';
  p.window.dispatch('hashchange');
  await p.settle();
  assert.deepEqual(p.results, []);
  p.open();
  await p.settle();
  assert.deepEqual(p.results, ['Bearer synthetic-session']);
  assert.match(p.get('problem-about').textContent, /MR-ABCDEFGH/);
});

test('The report page reads the earlier reports again after Submit', async () => {
  const p = reportPage({ session: new Map([['marshal-board-session', 'saved-session']]) });
  await p.settle();
  assert.equal(p.get('problem-results').children.length, 0);
  p.get('problem-summary').value = 'Summary';
  p.get('problem-preview').onclick();
  await p.settle();
  assert.equal(p.results.length, 1, 'a preview reads nothing again');
  p.get('problem-submit').onclick();
  await p.settle();
  assert.deepEqual(p.sent, ['synthetic-preview']);
  assert.equal(p.results.length, 2);
  assert.equal(p.get('problem-results').textContent, 'MR-ABCDEFGH was sent');
});
