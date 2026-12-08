const assert = require('node:assert/strict');
const fs = require('node:fs');
const test = require('node:test');
const vm = require('node:vm');

const script = fs.readFileSync('page/app.js', 'utf8');
const html = fs.readFileSync('page/index.html', 'utf8');
const address = `http://127.0.0.1:12345/?token=${'a'.repeat(64)}`;
const first = { key: '1111111111111111', readOnly: false };
const second = { key: '2222222222222222', readOnly: false };

function page({ hash = '#home', search = '', sessionOK = true, session = 'board-session' } = {}) {
  const nodes = new Map(), requests = [], notices = [], replacements = [], removed = [], decoded = [];
  const location = { hash, search };
  const node = id => {
    if (!nodes.has(id)) {
      const dot = { hidden: true };
      const attrs = new Map(), children = [];
      nodes.set(id, {
        attrs, children, hidden: true, writes: 0,
        get firstChild() { return children[0]; },
        setAttribute(key, value) { attrs.set(key, value); if (key === 'src') this.writes++; },
        removeAttribute(key) { attrs.delete(key); },
        appendChild(child) { children.push(child); },
        querySelector() { return dot; },
      });
    }
    return nodes.get(id);
  };
  const context = vm.createContext({
    $: node, location, URLSearchParams, performance,
    atob: input => { decoded.push(input); return atob(input); },
    document: { querySelectorAll: () => [], body: { classList: { toggle() {} } } },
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
      return { ok: sessionOK, json: async () => sessionOK ? { session } : { text: 'Expired.' } };
    },
    feedback: (_, text) => notices.push(text),
    toneClass: tone => tone, downAt: 0, lastOK: null,
    show: (id, on) => { node(id).hidden = !on; },
    setText: (id, text) => { node(id).textContent = text; },
    clear: el => { el.children.length = 0; return el; },
    button: (_, label, click) => ({ label, click }),
    decide() {},
    kv() {}, awLoad() {}, awRevision() {}, awShown: false, pending: false, teamCapabilities: () => [],
    cap: text => text, chip() {}, retryTask: () => null,
    evGet: path => new Promise((resolve, reject) => requests.push({ path, resolve, reject })),
    frame: null, teamLimitsAsked: false, settingsRecovered: true,
    renderHeaderLimits() {}, renderCard() {}, renderInbox() {}, renderHome() {}, renderWork() {}, renderMemory() {},
    renderTeam() {}, renderTeamActions() {}, renderActivity() {}, renderSettings() {}, renderRunControls() {}, renderManualPlanning() {},
    renderInterruptedReceipts() {}, checkCommandPreview() {},
  });
  for (const [start, end] of [
    ['  var tokenKey', '  var docsURL'],
    ['  function asksOwner(', '  // ---- small helpers'],
    ['  var sigs', '  // ---- the frame'],
    ['  function renderTop(', '  // ---- Home'],
    ['  // ---- Architecture review frame', '  // ---- Architecture ---'],
    ['  function renderArchitecture(', '  // ---- Team'],
    ['  function render(f)', '  function feedback('],
    ['  function live(', '  function onFrame('],
  ]) {
    const from = script.indexOf(start), to = script.indexOf(end, from + start.length);
    assert.ok(from >= 0 && to > from, start);
    vm.runInContext(script.slice(from, to), context);
  }
  context.applyRoute(false);
  const tick = () => new Promise(resolve => setImmediate(resolve));
  return {
    location, requests, notices, replacements, removed, decoded,
    offline: node('offline'),
    panel: node('ar-review'), iframe: node('ar-review-frame'), note: node('ar-review-note'),
    dot: node('n-architecture').querySelector('.dot'), acts: node('ar-acts'), empty: node('ar-note'),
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
    navigate(hash) { context.location.hash = hash; context.applyRoute(false); },
    render(review, decision, chatAsked) {
      context.frame = { review, decision, top: {}, nowLine: { chatAsked }, plan: { stages: [] }, ready: { checks: [] }, requests: [] };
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
  assert.match(html, /id="ar-review"[^>]* hidden>/);
  assert.match(html, /<h2 id="h-now" tabindex="-1">NOW architecture diagram<\/h2>/);
  assert.doesNotMatch(html, /review-link|new tab/i);
});

test('an unseen review draws a dot and only loads when Architecture is opened', async () => {
  const p = page();
  p.render();
  assert.equal(p.panel.hidden, true);
  assert.equal(p.iframe.attrs.has('src'), false);
  assert.equal(p.dot.hidden, true);

  p.render(first);
  assert.equal(p.requests.length, 0);
  assert.equal(p.dot.hidden, false);
  p.navigate('#architecture');
  p.render(first);
  await p.answer(ok(first));
  assert.equal(p.panel.hidden, false);
  assert.equal(p.iframe.attrs.get('src'), address + '&layout=roomy');
  assert.equal(p.note.textContent, 'Review, comment and accept here.');
  assert.equal(p.dot.hidden, true);

  p.navigate('#home');
  assert.equal(p.iframe.attrs.has('src'), true, 'leaving the section keeps the frame');
  for (let i = 0; i < 10; i++) p.render(first);
  p.navigate('#architecture');
  assert.equal(p.requests.length, 0);
  assert.equal(p.iframe.writes, 1, 'a repaint or route change rewrote src');

  p.render(second);
  const replacement = address.replace('12345', '23456');
  await p.answer(ok(second, replacement));
  assert.equal(p.iframe.attrs.get('src'), replacement + '&layout=roomy');
  assert.equal(p.iframe.writes, 2);
  p.render();
  assert.equal(p.iframe.attrs.has('src'), false);
  assert.equal(p.panel.hidden, true);
  assert.deepEqual(p.notices, ['The architecture review closed.']);
  assert.match(p.empty.textContent, /When the Marshal proposes a revision/);
});

test('review preparation and the nav dot follow the decision and live review', async () => {
  const p = page();
  const decision = { kind: 'architecture', choices: [{ id: 'architecture.open' }], nodes: [] };
  p.render(undefined, decision);
  assert.equal(p.dot.hidden, false);
  p.render(undefined, decision, true);
  assert.equal(p.dot.hidden, true, 'a chat question takes priority over a decision');
  p.navigate('#architecture');
  assert.equal(p.acts.firstChild.label, 'Show the review here');
  assert.equal(p.empty.textContent, 'The review opens in this section. Accept happens in it.');
  p.render(first, decision);
  assert.equal(p.acts.firstChild, undefined);
  assert.equal(p.empty.textContent, '');
  await p.answer(ok(first));
});

test('the endpoint response must be successful and match the frame key and review address', async () => {
  const p = page({ hash: '#architecture' });
  for (const result of [
    ok(first, address.replace('127.0.0.1', 'localhost')),
    ok(first, address.replace('127.0.0.1', 'example.com')),
    ok(first, address.replace('http:', 'https:')),
    ok(first, address.replace('/?', '/review?')),
    ok(first, address.replace('12345', '00')),
    ok(first, address.replace('12345', '65536')),
    ok(first, address.slice(0, -1)),
    ok(first, address + '&layout=roomy'),
    ok(second),
    { ok: false, code: 404, d: {} },
  ]) {
    p.render(first);
    await p.answer(result);
    assert.equal(p.panel.hidden, true);
    assert.equal(p.iframe.attrs.has('src'), false);
  }
  p.render(first);
  await p.fail();
  p.render(first);
  await p.answer(ok(first, address.replace('12345', '65535')));
  assert.equal(p.panel.hidden, false, 'a later frame can retry after failure');
});

test('Board auth loss unloads the iframe and invalidates outstanding lookups', async () => {
  const p = page({ hash: '#architecture' });
  p.render(first);
  await p.answer(ok(first));
  assert.equal(p.panel.hidden, false);
  await p.loseAuth();
  assert.equal(p.panel.hidden, true);
  assert.equal(p.iframe.attrs.has('src'), false);
  assert.deepEqual(p.removed, ['marshal-board-session']);
  assert.match(p.offline.textContent, /expired/);
  p.navigate('#home');
  p.navigate('#architecture');
  assert.equal(p.requests.length, 0);

  const inFlight = page({ hash: '#architecture' });
  inFlight.render(first);
  await inFlight.loseAuth();
  await inFlight.answer(ok(first));
  assert.equal(inFlight.iframe.attrs.has('src'), false);
});

test('an outstanding lookup cannot restore a superseded or closed review', async () => {
  const p = page({ hash: '#architecture' });
  p.render(first);
  const old = p.requests.shift();
  p.render(second);
  await p.answer(ok(second));
  old.resolve(ok(first));
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(p.iframe.writes, 1);

  p.render(first);
  p.render();
  await p.answer(ok(first));
  assert.equal(p.panel.hidden, true);
  assert.equal(p.iframe.attrs.has('src'), false);
});

test('a read-only review has a status but no needs-you dot', async () => {
  const p = page();
  const readOnly = { ...first, readOnly: true };
  p.render(readOnly);
  assert.equal(p.dot.hidden, true);
  p.navigate('#architecture');
  await p.answer(ok(readOnly));
  assert.equal(p.note.textContent, 'The accepted architecture, read only.');
});

test('the hosted handoff requires a successful link spend and yields to a Board review', async () => {
  const hash = '#architecture/r=' + Buffer.from(address).toString('base64url');
  for (const [search, sessionOK] of [['', true], ['?t=fresh', false]]) {
    const p = page({ hash, search, sessionOK });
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
  assert.deepEqual(p.replacements, ['/#architecture']);
  p.render();
  assert.equal(p.panel.hidden, true, 'the handoff did not wait for the spend');
  assert.deepEqual(p.decoded, []);
  assert.equal(await p.spend(), true);
  p.render();
  assert.equal(p.iframe.attrs.get('src'), address + '&layout=roomy');
  assert.equal(p.requests.length, 0);

  const expired = page({ hash, search: '?t=fresh' });
  await expired.spend();
  expired.render();
  await expired.loseAuth();
  expired.render();
  assert.equal(expired.iframe.attrs.has('src'), false);

  const replacement = address.replace('12345', '23456');
  p.render(first);
  await p.answer(ok(first, replacement));
  assert.equal(p.iframe.attrs.get('src'), replacement + '&layout=roomy');
  p.render();
  assert.equal(p.iframe.attrs.has('src'), false, 'a superseded handoff must stay closed');

  const simultaneous = page({ hash, search: '?t=fresh' });
  await simultaneous.spend();
  simultaneous.render(first);
  assert.equal(simultaneous.iframe.writes, 0, 'the frame review wins on first render');
  await simultaneous.answer(ok(first, replacement));
  assert.equal(simultaneous.iframe.attrs.get('src'), replacement + '&layout=roomy');

  for (const url of [address.replace('127.0.0.1', 'example.com'), address.replace('12345', '00'), address.replace('12345', '65536')]) {
    const unsafe = page({ hash: '#architecture/r=' + Buffer.from(url).toString('base64url'), search: '?t=fresh' });
    await unsafe.spend();
    unsafe.render();
    assert.equal(unsafe.panel.hidden, true);
  }
});
