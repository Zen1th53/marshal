// Run by TestConsoleArchitectureAdapter, which supplies real encoded frames
// and real architecture endpoint replies on stdin.
const assert = require('node:assert/strict');
const test = require('node:test');
const fs = require('node:fs');
const vm = require('node:vm');
const read = path => fs.readFileSync(path, 'utf8');
const source = read('page/console-architecture-adapter.js');
const load = text => import('data:text/javascript;base64,' + Buffer.from(text).toString('base64'));
const review = 'data:text/javascript;base64,' + Buffer.from(read('page/console-architecture-review.js')).toString('base64');
const ready = Promise.all([load(read('page/console-architecture.js').replace('./console-architecture-review.js', review)), load(source)]);
const input = JSON.parse(fs.readFileSync(0, 'utf8'));
const frame = name => JSON.parse(JSON.stringify(input.frames[name]));
const reply = name => ({ok: input.responses[name].code >= 200 && input.responses[name].code < 300,
  code: input.responses[name].code, d: input.responses[name].body || {}});

class Node {
  constructor(tag) {
    this.tag = tag;
    this.children = [];
    this.attrs = {};
    this.text = '';
    this.ownerDocument = document;
  }
  get textContent() { return this.text + this.children.map(n => n.textContent).join(''); }
  set textContent(value) { this.text = String(value); this.children = []; }
  get parentElement() { return this.parentNode || null; }
  get firstChild() { return this.children[0] || null; }
  get isConnected() { return this === document.body || !!this.parentNode?.isConnected; }
  remove() {
    if (!this.parentNode) return;
    this.parentNode.children = this.parentNode.children.filter(n => n !== this);
    this.parentNode = null;
    if (this.contains(document.activeElement)) document.activeElement = document.body;
  }
  append(...children) {
    for (const child of children) {
      child.remove();
      child.parentNode = this;
      this.children.push(child);
    }
  }
  appendChild(child) { this.append(child); return child; }
  removeChild(child) { child.remove(); return child; }
  after(child) {
    child.remove();
    child.parentNode = this.parentNode;
    this.parentNode.children.splice(this.parentNode.children.indexOf(this) + 1, 0, child);
  }
  closest(selector) {
    assert.equal(selector, '[id]');
    for (let n = this; n; n = n.parentNode) if (n.id) return n;
    return null;
  }
  replaceChildren(...children) {
    for (const child of [...this.children]) child.remove();
    this.append(...children);
  }
  setAttribute(name, value) { this.attrs[name] = String(value); }
  getAttribute(name) { return this.attrs[name] ?? null; }
  contains(node) { return !!node && (node === this || this.children.some(n => n.contains(node))); }
  querySelectorAll(tag) {
    return this.children.flatMap(n => [
      ...(tag === '*' || n.tag === tag || (tag === '[aria-label]' && n.attrs['aria-label']) ? [n] : []),
      ...n.querySelectorAll(tag)
    ]);
  }
  querySelector(selector) {
    if (/^[a-z0-9]+$/.test(selector)) return this.querySelectorAll(selector)[0] || null;
    const match = /^\[([a-z-]+)="([^"]*)"\]$/.exec(selector);
    assert.ok(match, selector);
    return this.querySelectorAll('*').find(n => n.attrs[match[1]] === match[2]) || null;
  }
  focus() {
    for (let n = this; n; n = n.parentNode) if (n.hidden) return;
    if (!['button', 'textarea', 'select'].includes(this.tag) && !('tabindex' in this.attrs)) return;
    document.activeElement = this;
    this.onfocus?.();
  }
  click() { return this.onclick?.({currentTarget: this}); }
  key(key) {
    let handled = false;
    this.onkeydown?.({key, stopPropagation() {}, preventDefault() { handled = true; }});
    return handled;
  }
  setPointerCapture(id) { this.captured = id; }
  getBoundingClientRect() { return {left: 0, top: 0, width: 390, height: 320}; }
}
global.document = {createElement: tag => new Node(tag), createElementNS: (_, tag) => new Node(tag),
  addEventListener() {}};
document.body = new Node('body');
const label = (root, name) => root.querySelectorAll('[aria-label]').find(n => n.attrs['aria-label'] === name);
const buttons = root => root.querySelectorAll('button');
const button = (root, text) => buttons(root).find(n => n.textContent === text);
// Revisions are chosen from the History list.
const pick = (root, name) => {
  if (!label(root, 'History list')) label(root, 'History').click();
  label(root, name).click();
};
// The drawing of a map, not the outline of an empty one.
const drawings = root => root.querySelectorAll('svg').filter(n => /^ca-canvas/.test(n.attrs.class));

// The page's own reader, request builder, confirmation, sender and receipt
// handling, run from the page source unchanged. Only the network answers and
// the parts of the page outside this view are supplied here.
const page = read('page/app.js');
function pageController(state) {
  const calls = {get: [], open: [], posts: [], feedback: [], accepted: []};
  const queue = [], stored = new Map(), elements = new Map();
  const $ = id => {
    if (!elements.has(id)) {
      const node = new Node('div');
      node.id = id;
      document.body.append(node);
      elements.set(id, node);
    }
    return elements.get(id);
  };
  const context = vm.createContext({
    $, document, crypto: globalThis.crypto, Uint8Array, SETTING_META: {}, sigs: {},
    window: {addEventListener() {}}, location: {hash: '#console'}, route: {name: 'console', task: ''},
    setTimeout() {}, clearTimeout() {}, changed: () => true, refresh: async () => {},
    feedback: (tone, text) => calls.feedback.push([tone, text]),
    auth: () => ({Authorization: 'Bearer fixture'}),
    sessionStorage: {getItem: k => stored.get(k) ?? null, setItem: (k, v) => stored.set(k, v), removeItem: k => stored.delete(k)},
    boardFetch(path, options) {
      assert.equal(options.headers.Authorization, 'Bearer fixture');
      if (path === '/api/act') {
        const body = JSON.parse(options.body);
        calls.posts.push(body);
        const [status, value] = body.preview ? [200, {status: 'preview', confirmation: {digest: 'preview'}}] : state.outcome(body);
        return Promise.resolve({ok: status < 400, status, json: async () => value});
      }
      if (path.startsWith('/api/act/receipts/')) return Promise.resolve({ok: false, status: 404});
      assert.match(path, /^\/api\/architecture(\?|$)/);
      calls.get.push(path);
      return new Promise((resolve, reject) => queue.push({path, reject, resolve: ({ok, code, d}) =>
        resolve({ok, status: code, json: async () => d})}));
    }
  });
  Object.defineProperty(context, 'frame', {get: () => state.frame});
  for (const [start, end] of [
    ['  function el(', '  function pad('],
    ['  var settingStorage', '  // ---- render'],
    ['  function evGet(', '  function drawDiffLines(']
  ]) {
    const from = page.indexOf(start), to = page.indexOf(end, from);
    assert.ok(from >= 0 && to > from, start);
    vm.runInContext(page.slice(from, to), context);
  }
  const controller = {
    get: context.evGet,
    open: Object.fromEntries(['chat', 'architecture', 'logs', 'tasks', 'reviews', 'limits', 'host', 'settings', 'security']
      .map(id => [id, () => calls.open.push(id)])),
    newSettingRequest: context.newSettingRequest,
    previewSetting: context.previewSetting,
    openAccepted(cap, button) { calls.accepted.push([cap, button]); }
  };
  return {controller, calls, queue, context};
}
const settle = () => new Promise(resolve => setImmediate(resolve));
async function answer(queue, name) {
  const next = queue.shift();
  assert.ok(next, 'no pending read');
  next.resolve(reply(name));
  await settle();
  return next.path;
}

function mount(component, adapter, state, change = c => c) {
  const nav = new Node('div'), map = new Node('div');
  document.body.replaceChildren(nav, map);
  document.activeElement = document.body;
  map.id = 'console-architecture';
  const {controller, calls, queue, context} = pageController(state);
  const mounted = adapter.mountConsoleArchitecture({nav, map}, component, change(controller));
  const update = (name, view) => {
    state.frame = typeof name === 'string' ? frame(name) : name;
    mounted.update(state.frame, view);
  };
  return {nav, map, console: mounted, calls, queue, update, context};
}

test('Advanced stays opt-in; Simple and older preferences read nothing', async () => {
  const [component, adapter] = await ready;
  const state = {};
  const t = mount(component, adapter, state);
  for (const name of ['simple', 'legacy']) {
    assert.equal(adapter.advancedPreference(frame(name)), false);
    t.update(name, {current: 'architecture'});
    assert.equal(t.nav.textContent, '');
    assert.equal(t.map.hidden, true);
    assert.equal(t.console.activate('architecture'), false);
  }
  assert.deepEqual(t.calls.get, []);
  assert.equal(adapter.advancedPreference(frame('advanced')), true);
  // A shell-held value wins over the saved one (read-only clients).
  t.update('simple', {advanced: true, current: 'chat'});
  assert.ok(button(t.nav, 'Chat'));
  t.update('advanced', {advanced: false, current: 'architecture'});
  assert.equal(t.nav.textContent, '');
  assert.deepEqual(t.calls.get, []);
});

test('navigation order, disabled Security and shortcut activation', async () => {
  const [component, adapter] = await ready;
  const state = {};
  const t = mount(component, adapter, state);
  t.update('advanced', {current: 'chat'});
  assert.deepEqual(buttons(t.nav).map(n => n.textContent),
    ['Chat', 'Architecture', 'Logs', 'Tasks', 'Reviews', 'Limits', 'Host', 'Settings']);
  assert.deepEqual([...adapter.ADVANCED_VIEWS], buttons(t.nav).map(n => n.textContent.toLowerCase()));
  assert.equal(adapter.ADVANCED_VIEWS.includes('security'), false);
  const disabled = label(t.nav, adapter.SECURITY_PLACEHOLDER.ariaLabel);
  assert.equal(disabled.tag, 'span');
  assert.equal(disabled.attrs.role, adapter.SECURITY_PLACEHOLDER.role);
  assert.equal(disabled.attrs['aria-disabled'], String(adapter.SECURITY_PLACEHOLDER.disabled));
  assert.equal(disabled.textContent, adapter.SECURITY_PLACEHOLDER.label + ' ' + adapter.SECURITY_PLACEHOLDER.badge);
  assert.ok(Object.isFrozen(adapter.SECURITY_PLACEHOLDER));
  assert.deepEqual(Object.keys(adapter.SECURITY_PLACEHOLDER).filter(k => /id|href|route|action|key|click/i.test(k)), []);
  disabled.click();
  disabled.focus();
  for (const id of ['security', 'Security', 'soon', '__proto__', 'toString']) assert.equal(t.console.activate(id), false);
  t.update('advanced', {current: 'chat', filter: 'sec'});
  assert.equal(t.nav.textContent, '');
  t.update('advanced', {current: 'chat'});
  assert.equal(t.console.activate('logs'), true);
  button(t.nav, 'Architecture').click();
  assert.deepEqual(t.calls.open, ['logs', 'architecture']);
  assert.deepEqual(t.calls.get, [], 'opening is the shell\'s; nothing is read until the view shows');
});

test('real workspace: one read, deep link, no redraw on equal frames', async () => {
  const [component, adapter] = await ready;
  const state = {};
  const t = mount(component, adapter, state);
  const live = reply('live').d;
  const [id, element] = Object.entries(live.records.elements).find(([, e]) => !e.tombstone && e.kind === 'block' && e.key === 'api');
  t.update('advanced', {current: 'chat'});
  assert.equal(t.console.deepLink('#arch-' + encodeURIComponent(id)), true, 'queued until the first read');
  t.update('advanced', {current: 'architecture'});
  assert.equal(t.map.hidden, false);
  assert.deepEqual(t.calls.get, ['/api/architecture']);
  assert.match(t.map.textContent, /Reading architecture/);
  await answer(t.queue, 'live');
  assert.doesNotMatch(t.map.textContent, /Reading architecture/);
  assert.equal(label(t.map, 'api').attrs['aria-pressed'], 'true');
  assert.ok(label(t.map, 'Component details').textContent.includes(live.parts.api.purpose));
  assert.ok(label(t.map, 'Select api'), 'phone list');
  const svg = t.map.querySelectorAll('svg')[0];
  label(t.map, 'Zoom in').click();
  const camera = svg.attrs.viewBox;
  const note = label(t.map, 'Owner note');
  note.value = 'Keep the API stateless';
  note.oninput();
  // A reconnect delivers an equal frame as a new object: nothing is redrawn
  // or read again, so the draft, the camera and focus stay.
  t.update('advanced', {current: 'architecture'});
  assert.equal(t.map.querySelectorAll('svg')[0], svg);
  assert.equal(svg.attrs.viewBox, camera);
  assert.equal(t.calls.get.length, 1);
  assert.equal(t.console.deepLink('#arch-missing'), false);
  assert.match(t.map.textContent, /This component is not in the diagram shown here\./);
  assert.equal(t.console.deepLink('#arch-' + encodeURIComponent(id)), true);
  assert.doesNotMatch(t.map.textContent, /not in the diagram/);
  for (const hash of ['#architecture/r=cHJpdmF0ZQ', '#architecture', '#arch-%E0', '#arch-', null]) {
    assert.equal(t.console.deepLink(hash), false, String(hash));
  }
});

test('revision choice, read-only history and stale replies', async () => {
  const [component, adapter] = await ready;
  const state = {};
  const t = mount(component, adapter, state);
  t.update('advanced', {current: 'architecture'});
  await answer(t.queue, 'live');
  pick(t.map, 'Before · revision 1');
  assert.equal(t.calls.get.at(-1), '/api/architecture?kind=THEN&revision=1');
  // A newly accepted revision does not replace the revision the owner picked.
  t.update('newAccepted', {current: 'architecture'});
  assert.equal(t.calls.get.length, 2);
  await answer(t.queue, 'history');
  assert.match(t.map.textContent, /This is revision 1\./);
  assert.equal(label(t.map, 'Owner note'), undefined);
  label(t.map, 'Back to now').click();
  pick(t.map, 'Before · revision 1');
  // The earlier read answers last and is dropped.
  const [first, second] = t.queue.splice(0);
  second.resolve(reply('history'));
  await settle();
  first.resolve(reply('live'));
  await settle();
  assert.match(t.map.textContent, /This is revision 1\./);
  // A failed read keeps the drawn revision and puts the choice back to it.
  label(t.map, 'Back to now').click();
  await answer(t.queue, 'failed');
  assert.match(t.map.textContent, /Could not load the architecture/);
  assert.match(t.map.textContent, /This is revision 1\./);
  const reads = t.calls.get.length;
  t.update('newAccepted', {current: 'architecture'});
  assert.equal(t.calls.get.length, reads, 'a failed read is not repeated on every frame');
  t.update('newAccepted', {current: 'chat'});
  t.update('newAccepted', {current: 'architecture'});
  assert.equal(t.calls.get.length, reads + 1, 'opening the view reads again');
  t.queue.shift().reject(new Error('offline'));
  await settle();
  assert.match(t.map.textContent, /Could not load the architecture/);
});

test('revision comparison and manual refresh use the architecture endpoint safely', async () => {
  const [component, adapter] = await ready;
  const t = mount(component, adapter, {});
  t.update('advanced', {current: 'architecture'});
  await answer(t.queue, 'live');
  // Explicit refresh reads /api/architecture and clears aria-busy on reply.
  label(t.map, 'Refresh diagram').click();
  assert.equal(label(t.map, 'Refresh diagram').attrs['aria-busy'], 'true');
  assert.equal(t.calls.get.at(-1), '/api/architecture');
  await answer(t.queue, 'live');
  assert.equal(label(t.map, 'Refresh diagram').attrs['aria-busy'], 'false');
  // Compare with a historical revision reads ?kind=THEN&revision=1 alongside Now.
  label(t.map, 'History').click();
  label(t.map, 'Compare with Before · revision 1').click();
  assert.equal(t.calls.get.at(-1), '/api/architecture?kind=THEN&revision=1');
  assert.match(t.map.textContent, /Reading Before · revision 1 to compare/);
  await answer(t.queue, 'history');
  assert.match(t.map.textContent, /Comparing now with Before · revision 1/);
  // The line about it stands under the toolbar, which stays where the pointer is; one button ends it.
  const order = [...t.map.querySelectorAll('[aria-label]')].map(e => e.getAttribute('aria-label'));
  assert.ok(order.indexOf('Stop comparing') > order.indexOf('History'));
  assert.equal(order.filter(name => name === 'Stop comparing').length, 1);
  label(t.map, 'Stop comparing').click();
  assert.doesNotMatch(t.map.textContent, /Comparing now with/);
});

test('a read that fails after leaving does not leave the wrong revision chosen', async () => {
  const [component, adapter] = await ready;
  const t = mount(component, adapter, {});
  t.update('advanced', {current: 'architecture'});
  await answer(t.queue, 'live');
  pick(t.map, 'Before · revision 1');
  t.update('advanced', {current: 'chat'});
  await answer(t.queue, 'failed');
  t.update('advanced', {current: 'architecture'});
  assert.equal(t.calls.get.at(-1), '/api/architecture');
  await answer(t.queue, 'live');
  assert.doesNotMatch(t.map.textContent, /This is revision 1\./);
});

test('owner note through the page\'s confirmation, sender and receipt', async () => {
  const [component, adapter] = await ready;
  for (const outcome of ['applied', 'queued', 'refused', 'typed', 'elsewhere']) {
    const state = {outcome: body => {
      if (outcome === 'refused') return [409, {text: 'The architecture changed.'}];
      if (outcome === 'typed') {
        note().value = 'a second note';
        note().oninput();
      }
      if (outcome === 'elsewhere') {
        note().value = 'a later edit';
        note().oninput();
        [...t.map.querySelectorAll('button')].find(b => /^Select (?!api$)/.test(b.attrs['aria-label'])).click();
      }
      return [200, {requestId: body.requestId, status: outcome === 'queued' ? 'queued' : 'applied'}];
    }};
    const t = mount(component, adapter, state);
    const note = () => label(t.map, 'Owner note');
    t.update('advanced', {current: 'architecture'});
    await answer(t.queue, 'live');
    label(t.map, 'Select api').click();
    const id = Object.values(reply('live').d.records.elements).find(e => e.key === 'api').id;
    note().value = 'Keep the API stateless';
    note().oninput();
    const trigger = label(t.map, 'Save note');
    trigger.click();
    await settle();
    const [preview] = t.calls.posts;
    assert.match(preview.requestId, /^[0-9a-f]{32}$/);
    assert.deepEqual([preview.preview, preview.op, preview.target, preview.revision, preview.projectId, preview.payload, preview.token],
      [true, 'architecture/note.add', {kind: 'architecture-element', id}, input.revision, 'tasklist', {text: 'Keep the API stateless'}, 'note-token']);
    assert.equal(trigger.parentNode, button(t.map, 'Confirm').parentNode.parentNode, 'confirmed beside the note');
    // An equal frame while the question is open keeps it.
    t.update('advanced', {current: 'architecture'});
    await button(t.map, 'Confirm').click();
    await settle();
    assert.equal(t.calls.posts.length, 2);
    assert.deepEqual(t.calls.posts[1].confirmation, {digest: 'preview'});
    assert.equal(button(t.map, 'Confirm'), undefined);
    if (outcome === 'elsewhere') label(t.map, 'Select api').click();
    assert.equal(note().value, {applied: '', typed: 'a second note', elsewhere: 'a later edit'}[outcome] ?? 'Keep the API stateless', outcome);
    assert.equal(t.calls.get.length, outcome === 'queued' || outcome === 'refused' ? 1 : 2, outcome);
  }
});

test('a note saved elsewhere and a first acceptance reload once', async () => {
  const [component, adapter] = await ready;
  const t = mount(component, adapter, {});
  t.update('advanced', {current: 'architecture'});
  await answer(t.queue, 'live');
  const moved = frame('advanced');
  for (const c of moved.settingsActions.capabilities) if (c.op === 'architecture/note.add') c.revision++;
  t.update(moved, {current: 'architecture'});
  t.update(moved, {current: 'architecture'});
  assert.equal(t.calls.get.length, 2);
  await answer(t.queue, 'live');
  t.update(moved, {current: 'architecture'});
  assert.equal(t.calls.get.length, 2, 'an older reply is not read in a loop');

  const first = mount(component, adapter, {});
  first.update('noCapability', {current: 'architecture'});
  await answer(first.queue, 'pending');
  first.update('simpleAccepted', {current: 'architecture'});
  assert.equal(first.calls.get.length, 2);
});

test('a link opened before its read fails does not move focus later', async () => {
  const [component, adapter] = await ready;
  const t = mount(component, adapter, {});
  const id = Object.values(reply('live').d.records.elements).find(e => e.key === 'api').id;
  t.update('advanced', {current: 'architecture'});
  assert.equal(t.console.deepLink('#arch-' + id), true);
  await answer(t.queue, 'failed');
  t.console.reload();
  await answer(t.queue, 'live');
  assert.equal(label(t.map, 'api').attrs['aria-pressed'], 'false');
  // Hidden: kept, then selected and focused when the view opens.
  t.update('advanced', {current: 'chat'});
  assert.equal(t.console.deepLink('#arch-' + id), true);
  t.update('advanced', {current: 'architecture'});
  await answer(t.queue, 'live');
  assert.equal(document.activeElement, label(t.map, 'api'));
});

test('nothing accepted, accepted map only, unavailable and expired reads', async () => {
  const [component, adapter] = await ready;
  const withoutOpener = c => ({...c, openAccepted: undefined});
  for (const [frameName, replyName, text, controllerChange] of [
    ['simpleAccepted', 'pending', /The accepted diagram is unavailable/, withoutOpener],
    ['acceptedFrame', 'pending', /The accepted diagram is unavailable/, withoutOpener],
    ['acceptedFrame', 'pending', /Use Show the accepted architecture map above/],
    ['noCapability', 'pending', /No project-wide architecture contract has been accepted yet/],
    ['advanced', 'failed', /Could not load the architecture/],
    ['advanced', 'expired', /This session has expired/]
  ]) {
    const state = {};
    const t = mount(component, adapter, state, controllerChange);
    t.update(frameName, {current: 'architecture'});
    await answer(t.queue, replyName);
    assert.match(t.map.textContent, text, frameName + ' ' + replyName);
    assert.equal(drawings(t.map).length, 0);
  }
  const state = {};
  const t = mount(component, adapter, state);
  t.update('advanced', {current: 'architecture'});
  await answer(t.queue, 'pending');
  label(t.map, 'Show the accepted architecture map (read only)').click();
  assert.equal(t.calls.accepted[0][0].op, 'team/architecture.open');
  assert.doesNotMatch(t.map.textContent, /No project-wide/, 'an accepted revision is never reported as missing');
});

test('read-only review, live review host, project replacement and focus return', async () => {
  const [component, adapter] = await ready;
  const state = {};
  const t = mount(component, adapter, state);
  const review = new Node('iframe');
  t.console.reviewHost.append(review);
  t.update('advanced', {current: 'architecture'});
  await answer(t.queue, 'live');
  assert.ok(t.map.contains(review));
  t.update('readOnly', {current: 'architecture'});
  label(t.map, 'Select web').click();
  assert.equal(label(t.map, 'Owner note'), undefined);
  t.update('advanced', {current: 'architecture'});
  if (!label(t.map, 'Owner note')) label(t.map, 'Select web').click();
  const draft = label(t.map, 'Owner note');
  draft.value = 'from the first project';
  draft.oninput();
  const node = label(t.map, 'web');
  node.focus();
  t.update('advanced', {current: 'chat'});
  assert.equal(t.map.hidden, true);
  assert.equal(document.activeElement, button(t.nav, 'Chat'), 'focus leaves the hidden view');
  t.update('advanced', {current: 'architecture'});
  assert.equal(document.activeElement, node, 'focus returns');
  assert.equal(t.calls.get.length, 2, 'opening the view reads again, like the page');
  await answer(t.queue, 'live');
  assert.equal(document.activeElement, node, 'an equal reply draws nothing');
  assert.equal(label(t.map, 'Owner note').value, 'from the first project');
  t.update('otherProject', {current: 'architecture'});
  assert.equal(t.calls.get.length, 3);
  assert.ok(t.map.contains(review), 'the review host survives the remount');
  await answer(t.queue, 'live');
  label(t.map, 'Select web').click();
  assert.equal(label(t.map, 'Owner note').value, '', 'no draft crosses projects');
  t.update('advanced', {current: 'architecture'});
  assert.equal(t.calls.get.length, 4, 'the first project reads again');
});

test('the page\'s row of controls reaches only the open review, by its own origin', async () => {
  const [component, adapter] = await ready;
  let ask;
  const t = mount({...component, architecture: (root, actions) => { ask = actions.review; return component.architecture(root, {...actions, review: undefined}); }}, adapter, {});
  const review = new Node('iframe'), said = [];
  review.reviewOrigin = 'http://127.0.0.1:43117';
  review.contentWindow = {postMessage: (data, origin) => said.push([data, origin])};
  t.console.reviewHost.append(review);
  t.console.reviewHost.querySelector = tag => t.console.reviewHost.children.find(n => n.tag === tag);
  t.update('advanced', {current: 'architecture'});
  await answer(t.queue, 'live');
  said.length = 0;
  ask('bar', true);
  assert.deepEqual(said.pop(), [{type: 'marshal-board-review-do', do: 'bar', value: true}, 'http://127.0.0.1:43117']);
  t.update('advanced', {current: 'architecture', accept: {version: 1, digest: 'd', revision: 1}});
  assert.equal(said.at(-1)[0].value, true, 'a review that loads later is told again');
  ask('zoom-in');
  assert.equal(said.at(-1)[0].do, 'zoom-in');
  assert.ok(said.every(([data]) => !/accept/.test(data.type)));
});

test('hidden views defer reads; dispose detaches and ignores late replies', async () => {
  const [component, adapter] = await ready;
  const state = {};
  const t = mount(component, adapter, state);
  t.update('advanced', {current: 'architecture'});
  await answer(t.queue, 'live');
  t.update('advanced', {current: 'logs'});
  t.update('newAccepted', {current: 'logs'});
  t.console.reload();
  assert.equal(t.calls.get.length, 1, 'no read while hidden');
  t.update('newAccepted', {current: 'architecture'});
  assert.equal(t.calls.get.length, 2, 'one read on return');
  t.console.dispose();
  await answer(t.queue, 'live');
  assert.equal(t.map.children.length, 0);
  assert.equal(t.nav.children.length, 0);
  t.update('advanced', {current: 'architecture'});
  t.console.reload();
  assert.equal(t.console.activate('chat'), false);
  assert.equal(t.console.deepLink('#arch-x'), false);
  assert.equal(t.calls.get.length, 2);
});

test('a place goes into the message box, or into the note of a running goal', async () => {
  const [component, adapter] = await ready;
  const order = [], fields = {};
  const visible = shown => Object.assign(new Node('textarea'), {value: '', getClientRects: () => shown() ? [1] : [], dispatchEvent: e => order.push(['note', e.type])});
  let manual = true;
  const box = new Node('div'), note = visible(() => !manual), auto = new Node('div');
  box.append(visible(() => manual));
  auto.append(note);
  box.dispatchEvent = event => order.push([event.type, event.detail]);
  Object.assign(fields, {'console-composer': box, 'console-auto-dock': auto});
  document.getElementById = id => fields[id] || null;
  try {
    const t = mount(component, adapter, {}, c => ({...c, open: {...c.open, chat: () => order.push(['chat'])}}));
    const ready = () => { const f = frame('advanced'); f.act = 'token'; return f; };
    const ask = () => label(t.map, 'Ask the Marshal about this: api');
    t.update(ready(), {current: 'architecture'});
    await answer(t.queue, 'live');
    label(t.map, 'Select api').click();
    assert.equal(ask(), undefined, 'the box takes no words yet');
    box.setAttribute('data-takes-draft', 'true');
    t.update(ready(), {current: 'architecture'});
    ask().click();
    assert.deepEqual(order.map(o => o[0]), ['chat', 'marshal-draft'], 'the conversation opens first: the box is hidden before');
    assert.equal(order[1][1].label, 'Architecture: api');
    assert.match(order[1][1].text, /^This place in the architecture \(revision \d+\):\n- part api/);
    assert.equal(note.value, '');
    order.length = 0;
    manual = false;
    note.value = 'Before that';
    ask().click();
    assert.deepEqual(order, [['chat'], ['note', 'input']]);
    assert.match(note.value, /^Before that\n\nThis place in the architecture/);
    assert.equal(document.activeElement, note);
    assert.deepEqual(t.calls.posts, [], 'nothing is sent by it');
  } finally {
    delete document.getElementById;
  }
});

test('the marks of the map are kept in this browser', async () => {
  const [component, adapter] = await ready;
  const kept = new Map([['marshal-board-architecture-layers', '{"access":true}']]);
  const was = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
  Object.defineProperty(globalThis, 'localStorage', {configurable: true, value: {getItem: k => kept.get(k) ?? null, setItem: (k, v) => kept.set(k, v)}});
  try {
    const t = mount(component, adapter, {});
    t.update('advanced', {current: 'architecture'});
    await answer(t.queue, 'live');
    assert.match(drawings(t.map)[0].attrs['data-layers'], /access/);
    label(t.map, 'Show all connections').click();
    const saved = JSON.parse(kept.get('marshal-board-architecture-layers'));
    assert.deepEqual([saved.edges, saved.access], [false, true]);
    // A browser that keeps nothing, or something broken, shows the usual marks.
    kept.set('marshal-board-architecture-layers', '{broken');
    const next = mount(component, adapter, {});
    next.update('advanced', {current: 'architecture'});
    await answer(next.queue, 'live');
    assert.equal(drawings(next.map)[0].attrs['data-edges'], 'all');
  } finally {
    if (was) Object.defineProperty(globalThis, 'localStorage', was); else delete globalThis.localStorage;
  }
});

test('the adapter keeps to its slots and the page\'s own transport', () => {
  // What it may do outside them, word for word and once each: keep how the map
  // looks, pass the page's keys on, and put words into the message box.
  let rest = source;
  for (const allowed of [
    'localStorage.getItem("marshal-board-architecture-layers")',
    'localStorage.setItem("marshal-board-architecture-layers", JSON.stringify(layers))',
    'page.addEventListener?.("keydown", onKey)', 'page.addEventListener?.("fullscreenchange", onScreen)',
    'note.dispatchEvent(new Event("input", {bubbles: true}))', 'box.dispatchEvent(new CustomEvent("marshal-draft"'
  ]) {
    assert.equal(rest.split(allowed).length, 2, allowed);
    rest = rest.replace(allowed, '');
  }
  assert.doesNotMatch(rest, /innerHTML|fetch\(|location\.|window\.|addEventListener|setTimeout|setInterval|Storage|console\.|import |\?t=|dispatchEvent/);
  assert.doesNotMatch(source, /#security|"security"/);
});
