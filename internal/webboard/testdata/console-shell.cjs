const assert = require('node:assert/strict');
const fs = require('node:fs');
const test = require('node:test');
const vm = require('node:vm');

const html = fs.readFileSync('page/index.html', 'utf8');
const css = fs.readFileSync('page/app.css', 'utf8');
const script = fs.readFileSync('page/app.js', 'utf8');

function page(hash = '', theme) {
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
  const context = { fetch: async () => ({ ok: false }), document, window, location, performance, setTimeout() {}, clearTimeout() {}, setInterval() {},
    localStorage: { getItem: key => key === 'marshal-board-theme' ? theme : null } };
  vm.runInNewContext(script.replace(/\}\)\(\);\s*$/, 'globalThis.renderConsole = renderConsole; })();'), context);
  document.dispatchEvent(new Event('DOMContentLoaded'));
  return { document, system, get, render: context.renderConsole,
    go(next) { location.hash = next; window.dispatchEvent(new Event('hashchange')); assert.equal(location.hash, next); }
  };
}

test('Console is explicit, local to the hash and reversible by keyboard', () => {
  const p = page();
  assert.equal(p.get('s-home').hidden, false);
  assert.equal(p.get('console-shell').hidden, true);
  assert.match(html, /id="s-home"[^>]*>\s*<div[^>]*>.*href="#console"/);
  assert.match(html, /id="console-shell"[\s\S]*<a href="#home">Back to Board<\/a>/);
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
  for (const hash of ['', '#home', '#work', '#work/T%201', '#architecture', '#arch-node',
    '#architecture/r=review', '#team', '#activity', '#memory', '#settings', '#settings/report',
    '#console/extra', '#%63onsole', '#work/%ZZ']) {
    p.go('#console');
    p.go(hash);
    const section = hash.startsWith('#arch') ? 'architecture' :
      ['', '#console/extra', '#%63onsole', '#work/%ZZ'].includes(hash) ? 'home' : hash.slice(1).split('/')[0];
    assert.equal(p.get('s-' + section).hidden, false, hash);
    assert.equal(p.get('board-shell').hidden, false);
    assert.equal(p.get('console-shell').hidden, true);
  }
});

test('Direct entry follows the Board theme and shows only frame data', () => {
  const p = page('#console');
  assert.equal(p.get('console-shell').hidden, false);
  assert.match(p.get('console-offline').textContent, /Disconnected/);
  assert.equal(p.document.documentElement.dataset.theme, 'dark');
  p.system.matches = true;
  p.system.dispatchEvent(new Event('change'));
  assert.equal(p.document.documentElement.dataset.theme, 'light');
  for (const choice of ['light', 'dark']) {
    assert.equal(page('#console', choice).document.documentElement.dataset.theme, choice);
  }
  const f = { screen: 'ready', top: { state: 'Ready', project: '<text>' }, nowLine: {} };
  p.render(f);
  assert.equal(p.get('console-dots').hidden, true);
  p.get('offline').hidden = true;
  p.render(f);
  assert.equal(p.get('console-project').textContent, '<text>');
  assert.equal(p.get('console-lead').textContent, 'Ready');
  assert.equal(p.get('console-dots').hidden, false);
  f.settingsActions = { console: { preference: { hideDots: true } } };
  p.render(f);
  assert.equal(p.get('console-dots').hidden, true);
  delete f.settingsActions.console.preference.hideDots;
  p.render(f);
  assert.equal(p.get('console-dots').hidden, false);
  p.render({ ...f, marshalSays: { text: 'reply' } });
  assert.equal(p.get('console-dots').hidden, true);
  p.render({ ...f, screen: 'running', top: { state: 'Running' } });
  assert.equal(p.get('console-lead').textContent, 'Running');
  assert.equal(p.get('console-dots').hidden, true);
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
