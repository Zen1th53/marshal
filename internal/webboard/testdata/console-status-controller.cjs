// TestConsoleStatusController supplies two temporary loopback Boards on stdin.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const { webcrypto } = require('node:crypto');
const [owner, visitor] = JSON.parse(fs.readFileSync(0, 'utf8'));
const read = name => fs.readFileSync('page/' + name, 'utf8');
const html = read('index.html');

async function page([address, session], hash = '#console') {
  const origin = 'http://' + address;
  const posts = [], receipts = [], storage = new Map([['marshal-board-session', session]]);
  const ids = new Map();
  class Element extends EventTarget {
    constructor(tag) {
      super();
      Object.assign(this, { tag, children: [], dataset: {}, attrs: {}, style: {}, className: '',
        hidden: false, textContent: '', clientWidth: 1440, classList: { toggle() {} } });
    }
    get scrollWidth() { return this.children.filter(c => !c.hidden).length * 98; }
    get firstChild() { return this.children[0]; }
    get isConnected() { return !!this.id || !!this.parentElement?.isConnected; }
    remove() { this.parentElement?.removeChild(this); }
    removeChild(el) { this.children.splice(this.children.indexOf(el), 1); el.parentElement = null; }
    insertBefore(el, before) {
      el.remove();
      this.children.splice(before ? this.children.indexOf(before) : this.children.length, 0, el);
      el.parentElement = this;
      return el;
    }
    appendChild(el) { return this.insertBefore(el); }
    append(...els) { for (const el of els) this.appendChild(el); }
    after(el) { this.parentElement.insertBefore(el, this.parentElement.children[this.parentElement.children.indexOf(this) + 1]); }
    replaceChildren(...els) { while (this.firstChild) this.removeChild(this.firstChild); this.append(...els); }
    contains(el) { return this === el || this.children.some(child => child.contains(el)); }
    closest(key) { return (key === '[id]' ? this.id : this.hidden) ? this : this.parentElement?.closest(key); }
    querySelector(key) {
      for (const child of this.children) {
        if (child.tag === key || '.' + child.className === key) return child;
        const match = child.querySelector(key);
        if (match) return match;
      }
    }
    setAttribute(key, value) { this.attrs[key] = String(value); }
    getAttribute(key) { return this.attrs[key]; }
    removeAttribute(key) { delete this.attrs[key]; }
    focus() { document.activeElement = this; this.onfocus?.(); }
    click() { if (!this.disabled && !this.hidden) { this.focus(); return this.onclick(); } }
    showModal() { this.open = true; }
    close() { this.open = false; this.onclose?.({target: this}); }
  }
  for (const [, tag, attrs, id] of html.matchAll(/<(\w+)([^>]*\bid="([^"]+)"[^>]*)>/g)) {
    ids.set(id, Object.assign(new Element(tag), { id, hidden: /\bhidden\b/.test(attrs) }));
  }
  const get = id => ids.get(id);
  const document = Object.assign(new EventTarget(), {
    getElementById: get, createElement: tag => new Element(tag), createElementNS: (_, tag) => new Element(tag),
    querySelectorAll: () => [], body: new Element('body'), documentElement: new Element('html')
  });
  const context = vm.createContext({
    document, location: { hash, search: '' }, window: Object.assign(new EventTarget(), { scrollTo() {} }),
    performance, crypto: webcrypto, setTimeout() {}, clearTimeout() {},
    ResizeObserver: class { constructor(fn) { this.observe = el => { el.resize = fn; }; } disconnect() {} },
    sessionStorage: { getItem: k => storage.get(k), setItem: (k, v) => storage.set(k, v), removeItem: k => storage.delete(k) },
    fetch: async (path, options) => {
      const body = options.body && JSON.parse(options.body);
      if (body) posts.push(body);
      if (path.startsWith('/api/act/receipts/')) receipts.push(path);
      if (context.deny && body?.preview) return { ok: false, status: 403, json: async () => ({text: 'Refused'}) };
      const send = () => fetch(origin + path, { ...options, headers: { ...options.headers, Origin: origin } });
      let response = await send();
      // A busy server has no frame yet; the page's stream would bring it.
      while (path === '/api/board' && response.status === 503) {
        await new Promise(resolve => setTimeout(resolve, 25));
        response = await send();
      }
      if (context.loseReply && body && !body.preview) throw new Error('Disconnected after dispatch');
      return response;
    }
  });
  // Load the actual modules in each tab's DOM realm. Limit Board paints to
  // the Console route while retaining the real preview, refresh and recovery.
  vm.runInContext(read('console-status.js').replace('export function', 'function'), context);
  vm.runInContext(read('console-status-controller.js').replace(/^import .*$/m, '').replace('export function', 'function'), context);
  vm.runInContext(read('app.js').replace('import("/console-status-controller.js")', 'Promise.resolve({mountStatus})')
    .replace(/\}\)\(\);\s*$/, `
      render = f => { if (route.name === "console") renderConsole(f); checkCommandPreview(); };
      globalThis.board = { refresh, applyRoute, get frame() { return frame; },
        get loading() { return statusLoading; }, tick: now => consoleStatus.tick(now),
        receive: f => onFrame(JSON.stringify(f)) };
    })();`), context);
  const board = context.board;
  board.applyRoute(false);
  await board.refresh();
  await board.loading;
  const root = get('console-status'), trigger = get('console-edit-status');
  return { board, context, document, get, trigger, root, posts, receipts,
    go(name) { context.location.hash = name; board.applyRoute(true); },
    open() {
      trigger.click();
      const dialog = root.querySelector('dialog');
      const [message, save, reload, keep] = dialog.querySelector('.cs-save').children;
      return { dialog, message, save, reload, keep, line: root.querySelector('.cs-line'),
        cards: dialog.querySelector('.cs-cards').children, list: dialog.querySelector('ol'),
        confirm: () => dialog.querySelector('.command-confirm')?.children[1] };
    }
  };
}

async function run() {
  const a = await page(owner, '#home');
  assert.equal(a.board.loading, undefined);
  a.go('#console');
  await a.board.loading;
  const first = a.open();
  assert.equal(first.cards.length, 4);
  assert.equal(a.document.activeElement, first.dialog.querySelector('.cs-close'));
  const b = await page(owner), second = b.open();
  second.cards[1].click();
  assert.equal(second.line.children[0].dataset.compact, 'true');
  await second.save.click();
  const stale = second.confirm();
  assert.ok(stale);
  first.cards[3].click();
  const time = first.line.children.find(el => el.dataset.id === 'time');
  a.board.tick(new Date(2026, 1, 2, 10, 11).getTime());
  assert.match(time.attrs['aria-label'], /10:11/);
  time.focus();
  const info = a.root.querySelector('.cs-info');
  assert.equal(info.hidden, false);
  time.onkeydown({ key: 'Escape' });
  assert.equal(info.hidden, true);
  first.line.clientWidth = 100;
  first.line.resize();
  assert.ok(time.hidden);
  first.line.clientWidth = 1440;
  first.line.resize();
  assert.equal(time.hidden, false);
  await first.save.click();
  assert.equal(a.document.activeElement, first.confirm());
  await first.confirm().click();
  assert.match(first.message.textContent, /saved/i);
  assert.equal(a.posts.length, 2);
  assert.equal(a.posts[0].requestId, a.posts[1].requestId);
  assert.equal(a.posts[0].payload.value, a.posts[1].payload.value);
  assert.ok(a.posts[1].confirmation);
  assert.equal(a.root.querySelector('dialog'), first.dialog);

  // The second tab's confirmation must be retired on its pre-submit refresh.
  await stale.click();
  assert.equal(b.posts.length, 1);
  assert.match(second.message.textContent, /changed elsewhere/);
  assert.equal(second.cards[1].attrs['aria-pressed'], 'true');
  second.keep.click();
  const rows = second.list.children;
  const disabled = rows[3];
  assert.equal(disabled.firstChild.attrs['aria-checked'], 'false');
  disabled.children[2].click();
  assert.equal(rows[4], disabled);
  assert.equal(b.document.activeElement, disabled.children[2]);
  disabled.ondragstart({ dataTransfer: { setData() {} } });
  rows[5].ondrop({ preventDefault() {} });
  assert.equal(rows[5], disabled);
  b.context.deny = true;
  await second.save.click();
  assert.match(second.message.textContent, /Could not preview/);
  assert.equal(rows[5], disabled);
  b.context.deny = false;
  b.context.loseReply = true;
  await second.save.click();
  await second.confirm().click();
  assert.equal(b.receipts.length, 1);
  assert.equal(b.posts.filter(p => !p.preview).length, 1);
  assert.match(second.message.textContent, /saved/i);
  second.dialog.close();
  assert.equal(b.document.activeElement, b.trigger);
  const reloaded = await page(owner);
  const saved = reloaded.board.frame.settingsActions.console.preference;
  assert.equal(saved.layout.length, 14);
  assert.equal(saved.layout[5].id, 'mode');
  assert.equal(saved.layout[5].enabled, false);
  assert.ok(saved.hideDots && saved.advanced);
  const opened = reloaded.open();
  opened.cards[0].click();
  await opened.save.click();
  opened.cards[1].click();
  assert.equal(opened.confirm(), undefined);
  reloaded.go('#work');
  assert.equal(opened.dialog.open, false);
  assert.equal(reloaded.get('console-shell').hidden, true);

  const ro = await page(visitor), local = ro.open();
  local.cards[3].click();
  await ro.board.refresh();
  assert.equal(local.cards[3].attrs['aria-pressed'], 'true');
  assert.equal(local.save.hidden, true);
  assert.equal(ro.posts.length, 0);
  local.reload.click();
  assert.equal(local.cards[0].attrs['aria-pressed'], 'true');
  local.cards[3].click();
  const f = ro.board.frame;
  const status = limits => ({ ...f, console: { ...f.console, status: { limits } } });
  ro.board.receive(status({ full: 'wk 100% used', medium: 'wk 100% used', short: 'wk 100% used' }));
  assert.match(local.line.children.find(el => el.dataset.id === 'limits').attrs['aria-label'], /100% used/);
  // Percentages alone are not drawn: the Board sends the text, or nothing.
  ro.board.receive({ ...status(undefined), marshal: { weeklyPct: 0, limit5hPct: 0 } });
  assert.ok(!local.line.children.some(el => el.dataset.id === 'limits'));
  ro.board.receive({ ...f, settingsActions: {} });
  assert.equal(ro.trigger.hidden, true);
  assert.equal(ro.root.children.length, 0);
}
run().catch(error => { console.error(error); process.exitCode = 1; });
