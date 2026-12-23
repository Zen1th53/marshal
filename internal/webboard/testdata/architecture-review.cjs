const assert = require('node:assert/strict');
const fs = require('node:fs');
const test = require('node:test');
const vm = require('node:vm');

const script = fs.readFileSync('page/app.js', 'utf8');
const html = fs.readFileSync('page/index.html', 'utf8');
const address = `http://127.0.0.1:12345/?token=${'a'.repeat(64)}`;
const first = { key: '1111111111111111', readOnly: false };
const second = { key: '2222222222222222', readOnly: false };

function page({ hash = '#console', open = false, search = '', session = 'board-session', refusal } = {}) {
  const nodes = new Map(), requests = [], notices = [], replacements = [], removed = [], decoded = [];
  const frames = [], timers = new Map();
  let timerID = 0;
  const location = { hash, search, origin: 'http://127.0.0.1:1234' };
  const cloneFrame = () => {
    const attrs = new Map();
    return {
      attrs, messages: [],
      get contentWindow() { return this.win ||= { postMessage: (...args) => this.messages.push(args), focus() {} }; },
      setAttribute(key, value) { attrs.set(key, value); },
      removeAttribute(key) { attrs.delete(key); },
      addEventListener(event, fn) { assert.equal(event, 'load'); this.load = fn; },
      remove() { this.parentNode = null; },
    };
  };
  const node = id => {
    if (id === 'ar-review-frame') return frames.find(frame => frame.parentNode) || null;
    if (!nodes.has(id)) {
      const dot = { hidden: true };
      const attrs = new Map(), children = [];
      nodes.set(id, {
        attrs, children, hidden: true,
        addEventListener(event, fn) { this[event] = fn; },
        get firstChild() { return children[0]; },
        setAttribute(key, value) { attrs.set(key, value); },
        removeAttribute(key) { attrs.delete(key); },
        appendChild(child) { children.push(child); },
        querySelector() { return dot; },
      });
    }
    return nodes.get(id);
  };
  node('ar-review-template').content = { firstElementChild: { cloneNode: cloneFrame } };
  node('ar-review-viewport').classList = { set: new Set(), toggle(name, on) { this.set[on ? 'add' : 'delete'](name); } };
  node('ar-review-viewport').appendChild = function (frame) {
    assert.equal(frame.attrs.has('data-loading'), true);
    assert.equal(frame.attrs.has('src'), true);
    frame.parentNode = this;
    frames.push(frame);
  };
  const system = { matches: true, addEventListener(_, fn) { this.change = fn; } };
  const context = vm.createContext({
    consoleStatus: undefined, consoleFirst: undefined, disposeConsoleFirst() {}, disposeConsoleAuto() {}, disposeConsoleRuns() {}, commandPreview: null,
    $: node, location, URLSearchParams, performance,
    setTimeout: fn => { timers.set(++timerID, fn); return timerID; },
    clearTimeout: id => timers.delete(id),
    atob: input => { decoded.push(input); return atob(input); },
    window: { matchMedia: () => system, addEventListener(event, fn) { if (event === 'message') this.message = fn; if (event === 'keydown') this.keydown = fn; } },
    document: { documentElement: { dataset: {} }, querySelectorAll: () => [], addEventListener(event, fn) { (this.listeners ||= {})[event] = fn; }, body: { classList: { toggle(name, on) { (this.set ||= new Set())[on ? 'add' : 'delete'](name); } } } },
    history: { replaceState(_, __, url) {
      replacements.push(url);
      const next = new URL(url, 'http://127.0.0.1:1234');
      location.hash = next.hash;
      location.search = next.search;
    } },
    sessionStorage: { getItem: () => 'reloaded-session', setItem() {}, removeItem: key => removed.push(key) },
    fetch: async (path, options) => {
      if (path === '/api/board') return { status: 401 };
      assert.equal(path, '/api/session');
      assert.equal(options.headers.Authorization, 'Bearer fresh');
      return { ok: !refusal, json: async () => refusal || { session } };
    },
    feedback: (_, text) => notices.push(text), refresh: async () => {},
    toneClass: tone => tone, downAt: 0, lastOK: null, retryTimer: null,
    show: (id, on) => { node(id).hidden = !on; },
    setText: (id, text) => { node(id).textContent = text; },
    clear: el => { el.children.length = 0; return el; },
    button: (_, label, click) => ({ label, click }),
    decide() {},
    cap: text => text, chip() {}, retryTask: () => null,
    evGet: path => new Promise((resolve, reject) => requests.push({ path, resolve, reject })),
    frame: null, teamLimitsAsked: false, settingsRecovered: true, buildReceiptWaiting: false,
    // The rest of the page: here only the review is drawn.
    render(f) { context.renderReview(f); }, renderConsole() {}, updateConsoleAuto() {}, updateConsoleAttention() {},
  });
  for (const [start, end] of [
    ['  var tokenKey', '  var docsURL'],
    ['  var sigs', '  // ---- the frame'],
    ['  var themes =', '  function updateConsoleStatus('],
    ['  // ---- Architecture review frame', '  // ---- Memory'],
    ['  function live(', '  // ---- run details'],
  ]) {
    const from = script.indexOf(start), to = script.indexOf(end, from + start.length);
    assert.ok(from >= 0 && to > from, start);
    vm.runInContext(script.slice(from, to), context);
  }
  context.setupTheme();
  context.applyRoute(false);
  context.architectureOpen = open;
  const tick = () => new Promise(resolve => setImmediate(resolve));
  return {
    location, requests, notices, replacements, removed, decoded,
    runTimers() { for (const [id, fn] of [...timers]) { timers.delete(id); fn(); } },
    get frame() { return context.frame; },
    event(block) { context.onBlock(block); },
    offline: node('offline'), 
    panel: node('ar-review'), note: node('ar-review-note'), loading: node('ar-review-loading'), frames,
    get iframe() { return node('ar-review-frame'); },
    async spend() {
      let connected = false;
      context.spendLink(() => { connected = true; });
      await tick();
      return connected;
    },
    async answer(outcome) {
      assert.equal(requests.length, 1);
      const request = requests.shift();
      assert.equal(request.path, '/api/architecture/review');
      request.resolve(outcome);
      await tick();
    },
    async fail() { requests.shift().reject(new Error('disconnected')); await tick(); },
    async loseAuth() { await context.boardFetch('/api/board', { headers: context.auth() }); },
    async refuse(options) { return (await context.boardFetch('/api/board', options)).status; },
    get session() { return context.token; },
    // The Console opens its Architecture view once its parts are loaded.
    openView() { context.architectureOpen = true; if (context.frame) context.render(context.frame); },
    // Another section, by its address.
    closeView() { context.architectureOpen = false; context.location.hash = '#console/tasks'; context.applyRoute(false); },
    theme(choice) { context.consoleTheme.set(choice); },
    document: context.document, viewport: node('ar-review-viewport'), fullButton: node('ar-review-full'), body: context.document.body,
    fromFrame(message, source, origin = 'http://127.0.0.1:12345') { context.window.message({ source, origin, data: message }); },
    pressKey(key, extra = {}) { context.window.keydown({ key, target: { tagName: 'BODY' }, preventDefault() {}, ...extra }); },
    systemTheme(light) { system.matches = light; system.change(); },
    render(review, decision, chatAsked, stages = [], architecture) {
      context.frame = { review, decision, architecture, top: {}, nowLine: { chatAsked, fromYouArchitecture: !!decision && !chatAsked, architecturePending: !!review && !review.readOnly }, plan: { stages }, ready: { checks: [] }, requests: [] };
      if (decision) context.frame.act = { tokens: { 'choice:architecture.open/': 'choice-token' } };
      context.render(context.frame);
    },
  };
}

const ok = (review, url = address) => ({ ok: true, code: 200, d: { ...review, url } });

test('the review iframe is named, sandboxed and initially hidden', () => {
  const iframe = html.match(/<iframe\b[^>]*\bid="ar-review-frame"[^>]*>/)?.[0];
  assert.ok(iframe);
  assert.match(iframe, /\btitle="Architecture review: diagram, comments and Accept"/);
  assert.match(iframe, /\bsandbox="allow-scripts allow-same-origin allow-modals"/);
  assert.match(iframe, /\breferrerpolicy="no-referrer"/);
  assert.doesNotMatch(iframe, /\bsrc=/);
  assert.match(html, /id="ar-review-loading" role="status" hidden/);
  assert.match(html, /<template id="ar-review-template">\s*<iframe/);
  assert.match(html, /id="ar-review"[^>]* hidden>/);
  assert.doesNotMatch(html, /review-link|new tab/i);
});

test('a pending review loads only when Architecture is open', async () => {
  const p = page();
  p.render();
  assert.equal(p.panel.hidden, true);
  assert.equal(p.iframe, null);

  p.render(first);
  assert.equal(p.requests.length, 0);
  p.openView();
  p.render(first);
  await p.answer(ok(first));
  assert.equal(p.panel.hidden, false);
  assert.equal(p.iframe.attrs.get('src'), address + '&layout=classic&boardOrigin=http%3A%2F%2F127.0.0.1%3A1234');
  assert.equal(p.loading.hidden, false);
  assert.equal(p.iframe.attrs.has('data-loading'), true);
  p.iframe.load();
  assert.equal(p.loading.hidden, true);
  assert.equal(p.iframe.attrs.has('data-loading'), false);
  assert.equal(p.note.textContent, 'Review, comment and accept here.');

  p.closeView();
  assert.equal(p.iframe.attrs.has('src'), true, 'leaving the section keeps the frame');
  for (let i = 0; i < 10; i++) p.render(first);
  p.openView();
  assert.equal(p.requests.length, 0);
  assert.equal(p.frames.length, 1, 'a repaint or route change reinstated the iframe');

  p.render(second);
  const replacement = address.replace('12345', '23456');
  await p.answer(ok(second, replacement));
  assert.equal(p.iframe.attrs.get('src'), replacement + '&layout=classic&boardOrigin=http%3A%2F%2F127.0.0.1%3A1234');
  assert.equal(p.frames.length, 2);
  assert.equal(p.loading.hidden, false);
  assert.equal(p.iframe.attrs.has('data-loading'), true);
  p.render();
  assert.equal(p.iframe, null);
  assert.equal(p.loading.hidden, true);
  assert.equal(p.panel.hidden, true);
  assert.deepEqual(p.notices, ['The architecture review closed.']);
});

test('the endpoint response must be successful and match the frame key and review address', async () => {
  const p = page({ open: true });
  for (const result of [
    ok(first, address.replace('127.0.0.1', 'localhost')),
    ok(first, address.replace('127.0.0.1', 'example.com')),
    ok(first, address.replace('http:', 'https:')),
    ok(first, address.replace('/?', '/review?')),
    ok(first, address.replace('12345', '00')),
    ok(first, address.replace('12345', '65536')),
    ok(first, address.slice(0, -1)),
    ok(first, address + '&layout=classic'),
    ok(second),
    { ok: false, code: 404, d: {} },
  ]) {
    p.render(first);
    await p.answer(result);
    assert.equal(p.panel.hidden, true);
    assert.equal(p.iframe, null);
  }
  p.render(first);
  await p.fail();
  p.render(first);
  await p.answer(ok(first, address.replace('12345', '65535')));
  assert.equal(p.panel.hidden, false, 'a later frame can retry after failure');
});

test('Board auth loss unloads the iframe and invalidates outstanding lookups', async () => {
  const p = page({ open: true });
  p.render(first);
  await p.answer(ok(first));
  assert.equal(p.panel.hidden, false);
  await p.loseAuth();
  assert.equal(p.panel.hidden, true);
  assert.equal(p.iframe, null);
  assert.deepEqual(p.removed, ['marshal-board-session']);
  assert.match(p.offline.textContent, /expired/);
  p.closeView();
  p.openView();
  assert.equal(p.requests.length, 0);

  const inFlight = page({ open: true });
  inFlight.render(first);
  await inFlight.loseAuth();
  await inFlight.answer(ok(first));
  assert.equal(inFlight.iframe, null);
});

test('a replay disconnect keeps the last Board frame and explains recovery', async () => {
  const p = page();
  p.render();
  const last = p.frame;
  await p.loseAuth();
  p.event('event: board\ndata: {"v":1}');
  assert.equal(p.frame, last);
  assert.equal(p.offline.hidden, false);
  assert.match(p.offline.textContent, /session has expired.*get a new link.*Marshal’s own window/);
  assert.doesNotMatch(p.offline.textContent, /\/marshal|marshal board/, 'no command to type');
  assert.deepEqual(p.removed, ['marshal-board-session']);
});

test('an outstanding lookup cannot restore a superseded or closed review', async () => {
  const p = page({ open: true });
  p.render(first);
  const old = p.requests.shift();
  p.render(second);
  await p.answer(ok(second));
  old.resolve(ok(first));
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(p.frames.length, 1);

  p.render(first);
  p.render();
  await p.answer(ok(first));
  assert.equal(p.panel.hidden, true);
  assert.equal(p.iframe, null);
});

test('a removed iframe cannot end loading for its replacement', async () => {
  const p = page({ open: true });
  p.render(first);
  await p.answer(ok(first));
  const old = p.iframe;
  p.render(second);
  await p.answer(ok(second, address.replace('12345', '23456')));
  old.load();
  assert.equal(p.loading.hidden, false);
  assert.equal(p.iframe.attrs.has('data-loading'), true);
  p.iframe.load();
  assert.equal(p.loading.hidden, true);
});

test('a read-only review says so', async () => {
  const p = page();
  const readOnly = { ...first, readOnly: true };
  p.render(readOnly);
  p.openView();
  await p.answer(ok(readOnly));
  assert.equal(p.note.textContent, 'The accepted architecture, read only.');
});

test('a spent link explains how to get a new one without connecting', async () => {
  const p = page({ search: '?t=fresh', refusal: {
    code: 'link-already-used',
    text: 'For safety the page opened with this link was signed out. To get a new link, choose “open the Web Board” under Functions in Marshal’s own window.',
  } });
  assert.equal(await p.spend(), false);
  assert.equal(p.offline.hidden, false);
  assert.match(p.offline.textContent, /signed out.*To get a new link/);
  assert.equal(p.offline.textContent.split('To get a new link').length, 2, 'the way is said once');
  assert.doesNotMatch(p.offline.textContent, /\/marshal|marshal board/, 'no command to type');
});

test('the hosted handoff requires a successful link spend and yields to a Board review', async () => {
  const hash = '#architecture/r=' + Buffer.from(address).toString('base64url');
  for (const [search, refusal] of [['', undefined], ['?t=fresh', { text: 'Expired.' }]]) {
    const p = page({ hash, search, refusal });
    assert.equal(await p.spend(), !search);
    assert.deepEqual(p.decoded, [], 'a failed or absent spend must never decode the review address');
    p.render();
    assert.equal(p.panel.hidden, true);
  }
  const demo = page({ hash, search: '?t=fresh', session: 'fresh' });
  assert.equal(await demo.spend(), true);
  demo.render();
  assert.deepEqual(demo.decoded, [], 'a demo link does not spend a one-use secret');
  assert.equal(demo.panel.hidden, true);

  const p = page({ hash, search: '?t=fresh' });
  assert.deepEqual(p.replacements, ['/#console/architecture', '#console/architecture']);
  p.openView();
  p.render();
  assert.equal(p.panel.hidden, true, 'the handoff did not wait for the spend');
  assert.deepEqual(p.decoded, []);
  assert.equal(await p.spend(), true);
  p.render();
  assert.equal(p.iframe.attrs.get('src'), address + '&layout=classic&boardOrigin=http%3A%2F%2F127.0.0.1%3A1234');
  assert.equal(p.requests.length, 0);

  const expired = page({ hash, search: '?t=fresh' });
  await expired.spend();
  expired.openView();
  expired.render();
  await expired.loseAuth();
  expired.render();
  assert.equal(expired.iframe, null);

  const replacement = address.replace('12345', '23456');
  p.render(first);
  await p.answer(ok(first, replacement));
  assert.equal(p.iframe.attrs.get('src'), replacement + '&layout=classic&boardOrigin=http%3A%2F%2F127.0.0.1%3A1234');
  p.render();
  assert.equal(p.iframe, null, 'a superseded handoff must stay closed');

  const simultaneous = page({ hash, search: '?t=fresh' });
  await simultaneous.spend();
  simultaneous.openView();
  simultaneous.render(first);
  assert.equal(simultaneous.frames.length, 0, 'the frame review wins on first render');
  await simultaneous.answer(ok(first, replacement));
  assert.equal(simultaneous.iframe.attrs.get('src'), replacement + '&layout=classic&boardOrigin=http%3A%2F%2F127.0.0.1%3A1234');

  for (const url of [address.replace('127.0.0.1', 'example.com'), address.replace('12345', '00'), address.replace('12345', '65536')]) {
    const unsafe = page({ hash: '#architecture/r=' + Buffer.from(url).toString('base64url'), search: '?t=fresh' });
    await unsafe.spend();
    unsafe.openView();
    unsafe.render();
    assert.equal(unsafe.panel.hidden, true);
  }
});

test('one transient review lookup failure recovers on a quiet Board without a reload', async () => {
  const p = page({ open: true });
  p.render(first);
  await p.fail();
  p.runTimers();
  await new Promise(resolve => setImmediate(resolve));
  await p.answer(ok(first));
  assert.equal(p.iframe.attrs.get('src'), address + '&layout=classic&boardOrigin=http%3A%2F%2F127.0.0.1%3A1234');
});

test('a withdrawn revision says so, on load and live, instead of asking for the Accept', async () => {
  const note = 'Revision 2 was withdrawn when its run was closed. The next goal drafts a new one.';
  const live = page({ open: true });
  live.render(first, undefined, false, [], { revision: 2 });
  await live.answer(ok(first));
  assert.equal(live.note.textContent, 'Review, comment and accept here.');
  live.render(first, undefined, false, [], { revision: 2, withdrawn: note });
  assert.equal(live.note.textContent, note);
  const reload = page({ open: true });
  reload.render(first, undefined, false, [], { revision: 2, withdrawn: note });
  await reload.answer(ok(first));
  assert.equal(reload.note.textContent, note);
});

test('the embedded review follows the Board theme without reloading', async () => {
  const p = page({ open: true });
  p.render(first);
  await p.answer(ok(first));
  const frame = p.iframe;
  frame.load();
  p.theme('dark');
  p.theme('system');
  p.systemTheme(false);
  assert.equal(p.iframe, frame);
  // A choice is shown and then kept: the frame may hear of it twice.
  assert.deepEqual(frame.messages.filter(([message]) => message.type === 'marshal-board-theme').map(([message, origin]) => [message.theme, origin])
    .filter(([theme], i, all) => theme !== all[i - 1]?.[0]),
    ['light', 'dark', 'light', 'dark'].map(theme => [theme, 'http://127.0.0.1:12345']));
});

test('a revision becomes ready in the existing review frame', async () => {
  const p = page({ open: true });
  p.render(first, undefined, false, [{ name: 'arch', state: 'current', note: 'rev 1' }]);
  await p.answer(ok(first));
  const iframe = p.iframe;
  p.render(first, undefined, false, [{ name: 'arch', state: 'current', note: 'rev 2', reviewReady: true }]);
  assert.equal(p.iframe, iframe);
  assert.deepEqual(p.requests, []);
});

test('the review frame goes full screen over the page without reloading', async () => {
  const p = page({ open: true });
  p.render(first);
  await p.answer(ok(first));
  const frame = p.iframe;
  frame.load();
  const states = () => frame.messages.filter(([m]) => m.type === 'marshal-board-review-fullscreen-state').map(([m, origin]) => [m.on, origin]);
  assert.deepEqual(states(), [[false, 'http://127.0.0.1:12345']]);
  // The frame asks; only the frame we loaded is obeyed.
  p.fromFrame({ type: 'marshal-board-review-fullscreen', on: true }, { postMessage() {} });
  assert.equal(p.viewport.classList.set.has('full'), false);
  p.fromFrame({ type: 'marshal-board-review-fullscreen', on: true }, frame.contentWindow);
  assert.equal(p.viewport.classList.set.has('full'), true);
  assert.equal(p.body.classList.set.has('ar-full'), true);
  assert.match(html, /id="ar-review-exit-full"[^>]*>Exit full screen/);
  assert.equal(states().at(-1)[0], true);
  assert.equal(p.iframe, frame);
  // Esc leaves.
  p.pressKey('Escape');
  p.runTimers();
  assert.equal(p.viewport.classList.set.has('full'), false);
  assert.equal(p.body.classList.set.has('ar-full'), false);
  // Another section opens with the review expanded. Neither the mounted frame
  // nor a late browser transition may put it back over the page.
  p.fromFrame({ type: 'marshal-board-review-fullscreen', on: true }, frame.contentWindow);
  p.runTimers();
  assert.equal(p.body.classList.set.has('ar-full'), true);
  p.closeView();
  p.runTimers();
  assert.equal(p.body.classList.set.has('ar-full'), false);
  assert.equal(p.viewport.classList.set.has('full'), false);
  p.fromFrame({ type: 'marshal-board-review-fullscreen', on: true }, frame.contentWindow);
  p.runTimers();
  assert.equal(states().at(-1)[0], false);
  assert.equal(p.body.classList.set.has('ar-full'), false);
  p.document.fullscreenElement = p.viewport;
  p.document.exitFullscreen = async () => { p.document.fullscreenElement = null; };
  p.document.listeners.fullscreenchange();
  assert.equal(p.document.fullscreenElement, null);
  // The review stays mounted behind the section, where f belongs to the user.
  assert.equal(p.iframe, frame);
  p.pressKey('f', { preventDefault() { assert.fail('f was taken'); } });
  p.runTimers();
  assert.equal(states().at(-1)[0], false);
  assert.equal(p.body.classList.set.has('ar-full'), false);
  p.openView();
  assert.equal(p.iframe, frame);
  p.fromFrame({ type: 'marshal-board-review-fullscreen', on: true }, frame.contentWindow);
  p.runTimers();
  assert.equal(p.viewport.classList.set.has('full'), true);
  // A replacement frame is told the state when it loads.
  p.render(undefined);
  p.runTimers();
  assert.equal(p.viewport.classList.set.has('full'), false);
});

test('the page offers the Full screen control and covers all of itself', () => {
  assert.match(html, /<button id="ar-review-full"[^>]*>Full screen<\/button>/);
  const css = fs.readFileSync('page/app.css', 'utf8');
  assert.match(css, /\.ar-review-viewport\.full \{[^}]*position: fixed; inset: 0;[^}]*height: 100dvh !important/);
});

test('only a refusal of the session that is open now ends it', async () => {
  const p = page({ search: '?t=fresh' });
  assert.equal(await p.spend(), true);
  assert.equal(p.session, 'board-session');
  for (const [what, options] of [
    ['a late refusal of an earlier session', { headers: { Authorization: 'Bearer reloaded-session' } }],
    ['a request without a session', undefined],
    ['a request with other headers only', { headers: { Accept: 'application/json' } }]
  ]) {
    assert.equal(await p.refuse(options), 401, what);
    assert.equal(p.session, 'board-session', what);
    assert.deepEqual(p.removed, [], what);
    assert.notEqual(p.offline.hidden, false, what);
  }
  assert.equal(await p.refuse({ headers: { Authorization: 'Bearer board-session' } }), 401);
  assert.equal(p.session, null);
  assert.deepEqual(p.removed, ['marshal-board-session']);
  assert.equal(p.offline.hidden, false);
  assert.match(p.offline.textContent, /session has expired/);
});
