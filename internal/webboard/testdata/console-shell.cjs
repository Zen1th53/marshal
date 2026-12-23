const assert = require('node:assert/strict');
const fs = require('node:fs');
const test = require('node:test');
const vm = require('node:vm');

const html = fs.readFileSync('page/index.html', 'utf8');
const css = fs.readFileSync('page/app.css', 'utf8');
const script = fs.readFileSync('page/app.js', 'utf8');

function page(hash = '', theme, kept) {
  const document = new EventTarget();
  const system = new EventTarget();
  const window = Object.assign(new EventTarget(), { matchMedia: () => system, scrollTo() {} });
  const location = { hash, search: '' };
  const nodes = new Map();
  for (const [, attrs, id] of html.matchAll(/<\w+([^>]*\bid="([^"]+)"[^>]*)>/g)) {
    if (id === 'ar-review-frame') continue; // inside a template
    nodes.set(id, Object.assign(new EventTarget(), {
      hidden: /\bhidden\b/.test(attrs), dataset: {}, textContent: '', value: '',
      setAttribute() {}, focus() { document.activeElement = this; }
    }));
  }
  const get = id => nodes.get(id);
  Object.assign(document, {
    getElementById: get, documentElement: { dataset: {} }, querySelectorAll: () => [],
    querySelector: () => new EventTarget(), body: { classList: { toggle() {} } }
  });
  // A browser changes the address when the page asks it to.
  const history = kept && { state: null, replaceState(state, _, address) { this.state = state; location.hash = address.slice(address.indexOf('#')); } };
  const context = { ...(kept ? { history } : {}), fetch: async () => ({ ok: false }), document, window, location, performance, setTimeout() {}, clearTimeout() {}, setInterval() {},
    localStorage: { getItem: key => key === 'marshal-board-theme' ? theme : null } };
  vm.runInNewContext(script.replace(/\}\)\(\);\s*$/, 'Object.assign(globalThis, {renderConsole, renderTop}); })();'), context);
  document.dispatchEvent(new Event('DOMContentLoaded'));
  return { document, system, get, render: context.renderConsole, context,
    go(next) { location.hash = next; window.dispatchEvent(new Event('hashchange')); assert.equal(location.hash, next); }
  };
}

test('Console opens by default and hash navigation is reversible by keyboard', () => {
  const p = page();
  assert.equal(p.get('board-shell').hidden, true);
  assert.equal(p.get('console-shell').hidden, false);
  p.go('#home');
  assert.equal(p.get('s-home').hidden, false);
  assert.equal(p.get('console-shell').hidden, true);
  assert.match(html, /id="s-home"[^>]*>\s*<div[^>]*>.*href="#console"/);
  assert.doesNotMatch(html, /Back to Board/, 'the Console leads to no older page');
  p.go('#console');
  assert.equal(p.get('board-shell').hidden, true);
  assert.equal(p.get('console-shell').hidden, false);
  assert.equal(p.document.activeElement, p.get('console-lead'));
  for (const key of ['y', 'n', 'Enter', '?']) {
    assert.ok(p.document.dispatchEvent(Object.assign(new Event('keydown', { cancelable: true }), { key })));
  }
  p.go('#home');
  assert.equal(p.document.activeElement, p.get('main'));
  assert.equal(p.document.title, 'Marshal Board');
  for (const hash of ['#home', '#work', '#work/T%201', '#architecture', '#arch-node',
    '#architecture/r=review', '#team', '#activity', '#memory', '#settings', '#settings/report',
    '#console/extra', '#%63onsole', '#work/%ZZ']) {
    p.go('#console');
    p.go(hash);
    const section = hash.startsWith('#arch') ? 'architecture' :
      ['#console/extra', '#%63onsole', '#work/%ZZ'].includes(hash) ? 'home' : hash.slice(1).split('/')[0];
    assert.equal(p.get('s-' + section).hidden, false, hash);
    assert.equal(p.get('board-shell').hidden, false);
    assert.equal(p.get('console-shell').hidden, true);
  }
  p.go('');
  assert.equal(p.get('console-shell').hidden, false);
});

test('Direct entry follows the Board theme and shows only frame data', () => {
  const p = page('#console');
  assert.equal(p.get('console-shell').hidden, false);
  assert.match(p.get('console-offline').textContent, /Disconnected|Connection lost/);
  assert.equal(p.document.documentElement.dataset.theme, 'dark');
  p.system.matches = true;
  p.system.dispatchEvent(new Event('change'));
  assert.equal(p.document.documentElement.dataset.theme, 'light');
  for (const choice of ['light', 'dark']) {
    assert.equal(page('#console', choice).document.documentElement.dataset.theme, choice);
  }
  const f = { screen: 'ready', top: { state: 'Ready', project: '<text>' }, nowLine: {} };
  p.render(f);
  assert.equal(p.get('console-lead').textContent, 'Showing the last known state.');
  p.get('offline').hidden = true;
  p.render(f);
  assert.equal(p.get('console-project').textContent, '<text>');
  assert.equal(p.get('console-lead').textContent, 'What should Marshal build?');
  p.render({ ...f, marshalSays: { text: 'reply' } });
  assert.equal(p.get('console-lead').textContent, 'Nothing waits on you.');
  p.render({ ...f, screen: 'running', top: { state: 'Running' } });
  assert.equal(p.get('console-lead').textContent, 'Running.');
});

test('The heading is one sentence on what waits, else on what Marshal does', () => {
  const p = page('#console');
  const frame = { screen: 'running', top: { state: 'RUNNING', project: 'p' }, nowLine: {}, console: { run: 'working' } };
  p.render(frame);
  assert.equal(p.get('console-lead').textContent, 'Showing the last known state.');
  p.get('offline').hidden = true;
  const lead = (console, more = {}) => {
    p.render({ ...frame, ...more, top: { ...frame.top, ...more.top }, console });
    const text = p.get('console-lead').textContent;
    assert.match(text, /^[A-Z][^A-Z]{2,}.*\.$/, 'not a sentence: ' + text);
    return text;
  };
  assert.equal(lead({ run: 'ready' }, { top: { state: 'READY' } }), 'Nothing waits on you.');
  assert.equal(lead({ run: 'ready' }, { top: { state: 'READY' }, thread: { turns: [{ state: 'running' }] } }), 'Marshal is replying.');
  // An order that Marshal carried out stands below the answer that is still written, and is no answer itself.
  const ordered = { state: 'complete', engine: 'Marshal' };
  assert.equal(lead({ run: 'ready' }, { top: { state: 'READY' }, thread: { turns: [{ state: 'streaming', engine: 'claude' }, ordered] } }), 'Marshal is replying.');
  assert.notEqual(lead({ run: 'ready' }, { top: { state: 'READY' }, thread: { turns: [{ state: 'complete', engine: 'claude' }, { ...ordered, state: 'running' }] } }), 'Marshal is replying.');
  assert.equal(lead({ run: 'working' }), 'Marshal is working.');
  assert.equal(lead({ run: 'working' }, { top: { state: 'REVIEWING' } }), 'Marshal is reviewing.');
  // The run still says MERGING after a merge, while the next task builds.
  const building = { state: 'building' }, state = { state: 'MERGING' };
  assert.equal(lead({ run: 'working' }, { top: state, tasks: [{ state: 'review', note: 'merging' }, building] }), 'Marshal is merging.');
  assert.equal(lead({ run: 'working' }, { top: state, tasks: [{ state: 'merged' }] }), 'Marshal is merging.');
  assert.equal(lead({ run: 'working' }, { top: state, tasks: [{ state: 'merged' }, building] }), 'Marshal is working.');
  assert.equal(lead({ run: 'ready', attention: { kind: 'chat' } }, { top: { state: 'READY' }, nowLine: { chatPrompt: 'Allow?' } }), 'One question waits on you.');
  assert.equal(lead({ run: 'limit-paused' }), 'A limit has paused the run.');
  for (const run of ['planning', 'paused', 'blocked', 'failed', 'cancelled', 'not-delivered', 'done-checked', 'done-unchecked']) lead({ run });
  assert.equal(lead({ run: 'needs-you', attention: { kind: 'decision' } }, { decision: { kind: 'architecture' } }), 'The architecture waits on you.');
  assert.equal(lead({ run: 'needs-you', attention: { kind: 'decision', remaining: 1 } }, { decision: { kind: 'inbox' } }), 'More than one thing waits on you.');
  assert.equal(lead({ run: 'needs-you', attention: { kind: 'chat' } }, { nowLine: { chatPrompt: 'Keep it?' } }), 'One question waits on you.');
  // The frame still names the owner, but nothing waits.
  assert.equal(lead({ run: 'needs-you', attention: { kind: 'owner' } }, { nowLine: { fromYou: 'nothing' } }), 'Nothing waits on you.');
  lead({}, { top: { state: 'NOT RUNNING' } });
});

test('The browser tab names what waits, else whether Marshal works; the Board keeps its own title', () => {
  const p = page('#console'), title = () => p.document.title;
  assert.equal(title(), 'Disconnected · Marshal');
  p.get('offline').hidden = true;
  p.render(null);
  assert.equal(title(), 'Marshal');
  const frame = { screen: 'running', top: { state: 'BUILDING', project: 'p' }, nowLine: { fromYouOK: true }, console: { run: 'working' } };
  const show = (console, more) => { p.render({ ...frame, ...more, console }); return title(); };
  const attention = remaining => ({ run: 'working', attention: { kind: 'decision', remaining } });
  assert.equal(show(attention(1)), '2 need you · Marshal');
  assert.equal(show(attention(0)), '1 needs you · Marshal');
  assert.equal(show(attention()), 'Needs you · Marshal', 'an unknown count is not a number');
  // The frame can still name the owner when nothing waits.
  assert.equal(show({ run: 'needs-you', attention: { kind: 'owner', remaining: 0 } }, { nowLine: { fromYou: 'nothing' } }), 'Marshal');
  for (const run of ['working', 'planning']) assert.equal(show({ run }), 'Working · Marshal');
  for (const run of ['ready', 'paused', 'blocked', 'failed', 'done-checked']) assert.equal(show({ run }), 'Marshal');
  for (const [state, want] of [['running', 'Working · Marshal'], ['streaming', 'Working · Marshal'], ['queued', 'Marshal'], ['complete', 'Marshal']]) {
    assert.equal(show({ run: 'ready' }, { thread: { turns: [{ state: 'running' }, { state }] } }), want, state);
  }

  assert.equal(show({ run: 'ready' }, { thread: { turns: [{ state: 'running' }, { state: 'complete', engine: 'Marshal' }] } }), 'Working · Marshal', 'an order carried out meanwhile');

  // The whole top bar runs on both routes, and only the Board's names itself.
  for (const name of ['home', 'work', 'architecture', 'team', 'activity']) {
    Object.assign(p.get('n-' + name), { querySelector: () => ({}), removeAttribute() {} });
  }
  const top = f => p.context.renderTop({ ...f, screen: 'running', nowLine: { ...f.nowLine, fromYou: 'nothing' }, top: { ...f.top, version: '' }, ready: { checks: [] }, plan: {} });
  top({ ...frame, console: attention(2) });
  assert.equal(title(), '3 need you · Marshal');
  p.get('offline').hidden = false;
  p.render(frame);
  assert.equal(title(), 'Disconnected · Marshal', 'the last known state is not the state');
  p.get('offline').hidden = true;
  p.go('#home');
  top(frame);
  assert.equal(title(), 'Home · BUILDING · p · Marshal Board');
});

test('One menu holds what the footer row held; the column, Settings and Save layout keep their place', () => {
  assert.doesNotMatch(html, /console-dock/);
  const row = html.slice(html.indexOf('class="console-status-row"'), html.indexOf('</main>', html.indexOf('class="console-status-row"')));
  for (const id of ['console-status', 'console-open-runs', 'console-more', 'console-menu', 'console-project', 'console-advanced', 'console-edit-status']) {
    assert.ok(row.includes('id="' + id + '"'), id);
  }
  const p = page('#console'), menu = p.get('console-menu'), more = p.get('console-more');
  menu.contains = more.contains = () => false;
  assert.equal(menu.hidden, true);
  more.dispatchEvent(new Event('click'));
  assert.equal(menu.hidden, false);
  p.document.querySelector = () => null;
  p.document.dispatchEvent(Object.assign(new Event('keydown', { cancelable: true }), { key: 'Escape' }));
  assert.equal(menu.hidden, true);
  assert.equal(p.document.activeElement, more);
  more.dispatchEvent(new Event('click'));
  p.document.dispatchEvent(new Event('pointerdown'));
  assert.equal(menu.hidden, true);
  more.dispatchEvent(new Event('click'));
  p.go('#home');
  assert.equal(menu.hidden, true);

  const width = selector => new RegExp(selector.replace(/[.#]/g, '\\$&') + ' \\{[^}]*max-width:760px; margin:0 auto; padding[^}]*20px').test(css);
  for (const selector of ['#console-shell .console-column', '#console-composer', '#console-feedback']) assert.ok(width(selector), selector);
  assert.match(css, /:has\(#console-status \.cs-line\) \.console-functions > button\.cf-mode,\n#console-shell:has\(#console-status \.cs-line\) \.auto-mode,/);
  // The engine choice goes only while the status line really offers it.
  assert.match(css, /:has\(#console-status \.cs-line :is\(\.cs-item\[data-id="engine"\],\.cs-alternate\):not\(\[hidden\]\)\) \.console-functions > button\.cf-engine \{ display:none; \}/);
  const settings = fs.readFileSync('page/console-settings.css', 'utf8'), status = fs.readFileSync('page/console-status.css', 'utf8');
  // Settings stands in the frame that every section shares, at the same edge.
  assert.doesNotMatch(settings, /max-width: (?:9|1)\d{2,3}px;/);
  assert.match(fs.readFileSync('page/console-settings.js', 'utf8'), /"cv console-settings"/);
  assert.match(status, /\.cs-editor \.cs-save \{\s*position:sticky;/);
});

test('Console palette, offline assets, focus and narrow layout stay scoped', () => {
  const shell = css.slice(css.indexOf('#console-shell {'));
  assert.match(shell, /^#console-shell \{\s*--bg:#0b0d11;/);
  assert.match(shell, /\[data-theme="light"\] #console-shell \{\s*--bg:#f5f6f8;/);
  assert.match(shell, /--radius:6px; --radius-sm:4px/);
  assert.match(shell, /#console-shell :focus-visible \{ outline:2px solid var\(--accent\)/);
  assert.match(shell, /prefers-reduced-motion:reduce[\s\S]*transition:none/);
  assert.match(shell, /overflow-wrap:anywhere/);
  assert.match(shell, /#console-project \{[^}]*text-overflow:ellipsis/);
  assert.match(shell, /#console-shell a \{[^}]*min-height:44px/);
  assert.doesNotMatch(shell, /@import|url\(/);
  assert.doesNotMatch(html, /<(?:script|link|img)\b[^>]*(?:src|href)="(?:https?:)?\/\//);
});

test('Back and Forward over the plain address, and a refresh of it, come to the Console', () => {
  const p = page();
  const first = p.document.activeElement;
  assert.equal(first, undefined, 'opening the page takes no focus');
  // Home, Back to the plain address, Forward to Home, Back again.
  for (const [hash, shell, focus] of [['#home', 'board-shell', 'main'], ['', 'console-shell', 'console-lead'],
    ['#home', 'board-shell', 'main'], ['', 'console-shell', 'console-lead']]) {
    p.go(hash);
    for (const id of ['board-shell', 'console-shell']) assert.equal(p.get(id).hidden, id !== shell, hash + ' ' + id);
    assert.equal(p.document.activeElement, p.get(focus), hash || 'the plain address');
  }
  // A refresh keeps the address it was made on.
  for (const [hash, shell] of [['', 'console-shell'], ['#console', 'console-shell'], ['#work', 'board-shell']]) {
    const again = page(hash);
    assert.equal(again.get(shell).hidden, false, hash || 'the plain address');
    assert.equal(again.context.location.hash, hash, 'the page rewrote its address');
    assert.equal(again.document.activeElement, undefined);
  }
});

test('An address of the earlier pages opens the Console at once, on the first load and later', () => {
  for (const hash of ['#home', '#work', '#work/T%201', '#architecture', '#memory', '#team', '#activity', '#settings', '#settings/report', '#settings/report/T1', '#work/%ZZ']) {
    const p = page(hash, undefined, true);
    assert.equal(p.get('board-shell').hidden, true, hash);
    assert.equal(p.get('console-shell').hidden, false, hash);
  }
  const p = page('', undefined, true);
  p.context.location.hash = '#work';
  p.context.window.dispatchEvent(new Event('hashchange'));
  assert.equal(p.get('board-shell').hidden, true);
});

test('A notice of the project is shown once and the server hears of it once', () => {
  const p = page('#console'), sent = [];
  p.context.fetch = async (path, options) => { if (options?.body) sent.push([path, JSON.parse(options.body)]); return { ok: true, json: async () => ({}) }; };
  const parts = { span: {}, button: {} };
  p.get('console-notice').querySelector = tag => parts[tag];
  p.get('offline').hidden = true;
  const f = { screen: 'ready', top: { state: 'Ready' }, nowLine: {}, act: {}, projectNotice: { id: 'moved-1', text: 'This project goes on in Manual.' } };
  p.render({ ...f, act: undefined });
  assert.equal(p.get('console-notice').hidden, true, 'a page that only reads confirms nothing');
  p.render(f);
  p.render(f);
  p.render({ ...f, projectNotice: undefined });
  assert.equal(parts.span.textContent, 'This project goes on in Manual.');
  assert.equal(p.get('console-notice').hidden, false, 'it stays until it is dismissed');
  assert.deepEqual(sent, [['/api/act', { action: 'ack-project-notice', value: 'moved-1' }]]);
  parts.button.onclick();
  assert.equal(p.get('console-notice').hidden, true);
});
