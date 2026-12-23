// The Auto adapter against the page's own controller: app.js runs in a
// minimal DOM, its requests go over loopback to real Board servers the Go
// test started, and the Go test checks what each server received.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const test = require('node:test');
const vm = require('node:vm');

const html = fs.readFileSync('page/index.html', 'utf8');
const script = fs.readFileSync('page/app.js', 'utf8');
const component = fs.readFileSync('page/console-auto.js', 'utf8').replace('import "./console-marks.js";', fs.readFileSync('page/console-marks.js', 'utf8'));
const adapter = fs.readFileSync('page/console-auto-adapter.js', 'utf8');
const dataURL = source => 'data:text/javascript;base64,' + Buffer.from(source).toString('base64');
assert.match(adapter, /from "\.\/console-auto\.js";/);
const moduleReady = import(dataURL(adapter.replace('"./console-auto.js"', JSON.stringify(dataURL(component)))));

const [scenario, ...pairs] = process.argv.slice(2);
const servers = [];
for (let i = 0; i < pairs.length; i += 2) servers.push({base: 'http://' + pairs[i], token: pairs[i + 1]});

let listeners = 0;
function eventTarget() {
  const map = new Map();
  return {
    addEventListener(name, listener) {
      listeners++;
      if (!map.has(name)) map.set(name, []);
      map.get(name).push(listener);
    },
    removeEventListener(name, listener) {
      const list = map.get(name) || [];
      if (list.includes(listener)) { listeners--; list.splice(list.indexOf(listener), 1); }
    },
    dispatch(name, event = {}) { for (const l of map.get(name) || []) l(event); }
  };
}

function page(server) {
  const document = eventTarget();
  const window = {...eventTarget(), matchMedia: () => ({...eventTarget(), matches: false}), scrollTo() {}};
  class Element {
    constructor(tag, attrs = '') {
      Object.assign(this, eventTarget());
      this.ownerDocument = document;
      this.tagName = tag.toUpperCase();
      this.tag = tag.toLowerCase();
      this.attrs = new Map();
      this.children = [];
      this.dataset = {};
      this.style = {};
      this.hidden = /\bhidden\b/.test(attrs);
      this.className = '';
      this.classList = {toggle() {}, add() {}, remove() {}, contains: name => this.className.split(' ').includes(name)};
      this.value = '';
      this.text = '';
    }
    get parentElement() { return this.parentNode || null; }
    get firstChild() { return this.children[0]; }
    get childElementCount() { return this.children.length; }
    get options() { return this.children; }
    get isConnected() { return this.root ? true : !!this.parentNode && this.parentNode.isConnected; }
    get visible() { return !this.hidden && (!this.parentNode || this.parentNode.visible); }
    get textContent() { return this.text + this.children.map(n => n.textContent).join(''); }
    set textContent(text) { this.replaceChildren(); this.text = String(text); }
    get id() { return this.attrs.get('id') || ''; }
    getClientRects() { return this.visible ? [{}] : []; }
    setAttribute(key, value) { this.attrs.set(key, String(value)); }
    getAttribute(key) { return this.attrs.has(key) ? this.attrs.get(key) : null; }
    removeAttribute(key) { this.attrs.delete(key); }
    contains(node) { return this === node || this.children.some(c => c.contains(node)); }
    appendChild(child) { this.append(child); return child; }
    append(...nodes) {
      for (const node of nodes) {
        if (node.parentNode) node.remove();
        node.parentNode = this;
        this.children.push(node);
      }
    }
    insertBefore(child, sibling) {
      if (child.parentNode) child.remove();
      child.parentNode = this;
      const at = sibling ? this.children.indexOf(sibling) : -1;
      this.children.splice(at < 0 ? this.children.length : at, 0, child);
      return child;
    }
    after(node) { this.parentNode.insertBefore(node, this.parentNode.children[this.parentNode.children.indexOf(this) + 1]); }
    removeChild(child) { child.remove(); return child; }
    replaceChildren(...nodes) {
      for (const node of [...this.children]) node.remove();
      this.text = '';
      this.append(...nodes);
    }
    remove() {
      const parent = this.parentNode;
      if (!parent) return;
      if (this.contains(document.activeElement)) document.activeElement = null;
      parent.children.splice(parent.children.indexOf(this), 1);
      this.parentNode = null;
    }
    closest(selector) {
      for (let n = this; n; n = n.parentNode) if (selector === '[id]' ? n.id : n.tag === selector) return n;
      return null;
    }
    matches(selector) { return selector.startsWith('.') ? this.classList.contains(selector.slice(1)) : this.tag === selector; }
    querySelectorAll(selector) { return this.children.flatMap(c => [...(c.matches(selector) ? [c] : []), ...c.querySelectorAll(selector)]); }
    querySelector(selector) { return this.querySelectorAll(selector)[0] || null; }
    focus() { if (this.visible && !this.disabled) document.activeElement = this; }
    blur() {}
    scrollIntoView() {}
    click() { if (this.visible && !this.disabled && this.onclick) return this.onclick(); }
  }
  const nodes = new Map();
  const markup = html.replace(/(<template\b[^>]*>)[\s\S]*?(<\/template>)/g, '$1$2');
  for (const [, tag, attrs, id] of markup.matchAll(/<(\w+)([^>]*\bid="([^"]+)"[^>]*)>/g)) {
    if (nodes.has(id)) continue;
    const node = new Element(tag, attrs);
    node.setAttribute('id', id);
    node.root = true;
    nodes.set(id, node);
  }
  const skip = new Element('a');
  Object.assign(document, {
    documentElement: new Element('html'), body: new Element('body'), activeElement: null,
    getElementById: id => nodes.get(id), querySelector: s => s === '.skip' ? skip : null, querySelectorAll: () => [],
    createElement: tag => new Element(tag), createElementNS: (_, tag) => new Element(tag),
    createTextNode(text) { const n = new Element('#text'); n.text = String(text); return n; }
  });
  const session = new Map([['marshal-board-session', server.token]]);
  const requests = [];
  const fetchBoard = (path, options = {}) => {
    if (path === '/api/events') return new Promise(() => {});
    if (options.body) requests.push({path, body: JSON.parse(options.body)});
    const headers = {...options.headers, Origin: server.base, 'Sec-Fetch-Site': 'same-origin'};
    return fetch(server.base + path, {...options, headers});
  };
  const context = vm.createContext({
    document, window, location: {hash: '#console', search: ''}, performance, Node: Element, TextEncoder,
    setInterval() {}, setTimeout() { return 0; }, clearTimeout() {}, fetch: fetchBoard, console,
    sessionStorage: {getItem: k => session.get(k) ?? null, setItem: (k, v) => session.set(k, v), removeItem: k => session.delete(k)},
    localStorage: {getItem: () => null, setItem() {}}, crypto: require('node:crypto').webcrypto
  });
  // The page draws its classic sections with render. Here it draws only the
  // adapter, then restores an open confirmation, as the Console shell does.
  vm.runInContext(script.replace(/\}\)\(\);\s*$/, `
    render = function (f) {
      if (globalThis.drawConsole) globalThis.drawConsole(f, {downAt, pending});
      checkCommandPreview();
    };
    Object.assign(globalThis, {disconnected, onFrame});
    globalThis.board = {previewSetting, newWorkRequest, newSettingRequest, decide, runPausedCard, act, feedback,
      refresh, frame: () => frame, pending: () => pending, feedbackText: () => $("feedback").textContent,
      failureText: () => $("command-failure").textContent};
  })();`), context);
  const host = new Element('section');
  host.setAttribute('id', 'console-auto-slot');
  // The page is on #console: its shell is shown.
  nodes.get('console-shell').hidden = false;
  nodes.get('console-shell').append(host);
  const hashes = [];
  context.board.navigate = hash => hashes.push(hash);
  return {board: context.board, context, document, host, requests, hashes, Element};
}

async function frameFrom(server) {
  const r = await fetch(server.base + '/api/board', {headers: {Authorization: 'Bearer ' + server.token}});
  assert.equal(r.status, 200);
  return r.json();
}

async function mount(server) {
  const p = page(server);
  await p.board.refresh();
  assert.ok(p.board.frame(), 'the page read the Board frame');
  const {mountConsoleAutoAdapter} = await moduleReady;
  const unmounted = listeners;
  const view = mountConsoleAutoAdapter(p.host, p.board);
  const visible = tag => p.host.querySelectorAll(tag).filter(n => n.visible);
  const show = (state = {}) => view.update(p.board.frame(), state);
  p.context.drawConsole = (f, state) => view.update(f, state);
  show();
  return {...p, view, show, visible, unmounted,
    button: name => visible('button').find(b => b.textContent === name),
    text: () => visible('section')[0]?.textContent || ''};
}

// confirm presses the page's own confirmation that previewSetting placed
// next to the pressed control (or after the host when it was redrawn).
async function confirm(p) {
  const button = p.host.parentNode.querySelectorAll('button').find(b => b.textContent === 'Confirm');
  assert.ok(button, 'the confirmation preview is shown: ' + p.board.feedbackText());
  const near = p.host.contains(button) || p.host.parentNode.children[p.host.parentNode.children.indexOf(p.host) + 1].contains(button);
  assert.ok(near, 'the preview stays in or right after the Auto view');
  await button.onclick();
}

const scenarios = {
  async working() {
    const p = await mount(servers[0]);
    const section = p.visible('section')[0];
    assert.equal(section.querySelector('h2').textContent, 'Marshal is working.');
    assert.equal(section.querySelector('h3').textContent, 'Build the parser');
    assert.deepEqual(p.visible('li').filter(li => li.parentNode.tag === 'ol').map(li => li.textContent),
      ['Plan✓ done', 'Architecture✓ done', 'Build● running · 1/3', 'Review○ queued', 'Deliver○ queued']);
    assert.equal(p.host.querySelector('p').textContent, 'Building the parser.');
    assert.ok(p.text().includes('T1 accepted · check not run'));
    assert.equal(p.button('Continue'), undefined, 'a running goal offers Stop, not Continue');

    // Stop: the Board's preview, then its confirmation and receipt.
    await p.button('Stop').click();
    const preview = p.requests.at(-1).body;
    assert.equal(preview.op, 'run/stop');
    assert.equal(preview.preview, true);
    assert.equal(preview.runId, 'run');
    // A live frame redraws Stop itself; its confirmation stays available.
    const busy = JSON.parse(JSON.stringify(p.board.frame()));
    busy.activity.unshift({text: 'T1 rebuilt'});
    p.context.onFrame(JSON.stringify(busy));
    await confirm(p);
    assert.equal(p.requests.at(-1).body.op, 'run/stop');
    assert.equal(p.requests.at(-1).body.preview, undefined);
    assert.match(p.board.feedbackText(), /./, 'the receipt is reported');
    p.show();

    // A note goes as the offered chat command and clears after the receipt.
    const box = p.visible('textarea')[0];
    box.value = 'please also parse YAML';
    const pressed = p.button('Send');
    await pressed.click();
    assert.equal(p.requests.at(-1).body.op, 'run/chat.send');
    assert.equal(p.requests.at(-1).body.payload.text, 'please also parse YAML');
    // A live frame redraws the controls while the confirmation is open.
    const later = JSON.parse(JSON.stringify(p.board.frame()));
    later.activity.unshift({text: 'T2 started'});
    p.context.onFrame(JSON.stringify(later));
    assert.ok(p.text().includes('T2 started'));
    assert.notEqual(p.button('Send'), pressed, 'Send was redrawn');
    assert.equal(p.document.activeElement.textContent, 'Confirm', 'typing Enter still confirms');
    await confirm(p);
    assert.equal(box.value, '', 'the applied note leaves the editor');
    p.show();

    // A typed command keeps the composer's rule: it goes as a message.
    box.value = '/goal parse YAML too';
    await p.button('Send').click();
    const say = p.requests.at(-1);
    assert.equal(say.path, '/api/act');
    assert.equal(say.body.action, 'say');
    assert.equal(say.body.text, '/goal parse YAML too');
    assert.equal(box.value, '', 'an accepted message leaves the editor');

    // Too long: refused on the page, nothing sent.
    const before = p.requests.length;
    box.value = 'x'.repeat(p.board.frame().act.sayMax + 1);
    await p.button('Send').click();
    assert.equal(p.requests.length, before);
    assert.match(p.board.failureText(), /Too long/);
    assert.equal(box.value.length, p.board.frame().act.sayMax + 1, 'the draft is kept');
    p.view.dispose();
  },

  async decision() {
    const p = await mount(servers[0]);
    assert.equal(p.visible('h2')[0].textContent, 'Marshal needs you.');
    assert.ok(p.text().includes('Three requirements for the parser.'));
    assert.equal(p.button('Stop'), undefined, 'a waiting card replaces Stop');
    await p.button('Confirm requirements').click();
    const sent = p.requests.at(-1).body;
    assert.equal(sent.action, 'decide');
    assert.equal(sent.choice, 'requirements.confirm');
    assert.equal(sent.cardRevision, 'req-1');
    p.view.dispose();
  },

  async architecture() {
    const p = await mount(servers[0]);
    // A review this page already holds opens in place; nothing is sent.
    const held = JSON.parse(JSON.stringify(p.board.frame()));
    held.review = {key: 'review-1', readOnly: false};
    p.context.onFrame(JSON.stringify(held));
    await p.button('Open review').click();
    assert.deepEqual(p.hashes, ['#console/architecture']);
    assert.equal(p.requests.length, 0);
    // A read-only one does not count: the Board is asked for the review.
    held.review.readOnly = true;
    held.activity.unshift({text: 'Review withdrawn'});
    p.context.onFrame(JSON.stringify(held));
    await p.button('Open review').click();
    assert.equal(p.requests.length, 1);
    assert.equal(p.requests[0].body.choice, 'architecture.open');
    assert.equal(p.context.location.hash, '#architecture', 'the page follows the accepted request');
    p.view.dispose();
  },

  async delivery() {
    const p = await mount(servers[0]);
    assert.equal(p.visible('h2')[0].textContent, 'The result waits on you.');
    assert.equal(p.button('Return T1'), undefined, 'the delivery card offers no task return');
    await p.button('Not now').click();
    assert.equal(p.requests.at(-1).body.value, 'defer');
    await p.button('Deliver').click();
    assert.equal(p.requests.at(-1).body.value, 'allow');
    p.view.dispose();
  },

  async handin() {
    const p = await mount(servers[0]);
    const reason = p.visible('input')[0];
    reason.value = 'Handle empty input';
    await p.button('Return T1').click();
    assert.equal(p.requests.at(-1).body.preview, true);
    await confirm(p);
    assert.equal(p.requests.at(-1).body.payload.reason, 'Handle empty input');
    await p.button('Approve delivery').click();
    assert.equal(p.requests.at(-1).body.op, 'run/close');
    await confirm(p);
    p.view.dispose();
  },

  async failed() {
    const p = await mount(servers[0]);
    assert.equal(p.visible('h2')[0].textContent, 'The run failed.');
    assert.equal(p.button('Stop'), undefined);
    assert.doesNotMatch(p.text(), /Done, |passed|accepted\./);
    p.view.dispose();
  },

  async inbox() {
    const p = await mount(servers[0]);
    assert.equal(p.button('Allow once'), undefined, 'other answers stay on the Home card');
    await p.button('Return with a reason').click();
    assert.equal(p.requests.at(-1).body.choice, 'inbox.return');
    assert.deepEqual(p.hashes, ['#home'], 'the reason is asked on the Home card');
    assert.ok(!p.text().includes('Request accepted.'), 'a question is not an acceptance');
    p.view.dispose();
  },

  async refused() {
    const p = await mount(servers[0]);
    await p.button('Return with a reason').click();
    assert.deepEqual(p.hashes, [], 'a refusal stays here');
    assert.equal(p.board.failureText(), 'That request is no longer pending.');
    p.view.dispose();
  },

  async empty() {
    for (const server of servers) {
      const p = await mount(server);
      assert.equal(p.visible('section').length, 0, 'no goal, no Auto view');
      p.view.update(null, {});
      assert.equal(p.visible('section').length, 0);
      assert.equal(p.view.dispose(), false);
    }
  },

  async paused() {
    const p = await mount(servers[0]);
    assert.equal(p.visible('h2')[0].textContent, 'Marshal is paused.');
    assert.equal(p.host.querySelector('p').textContent, 'Stopped by the owner.');
    await p.button('continue').click();
    const sent = p.requests.at(-1).body;
    assert.equal(sent.choice, 'pause/continue');
    p.show();
    p.view.dispose();
  },

  async done() {
    const p = await mount(servers[0]);
    assert.equal(p.visible('h2')[0].textContent, 'Done, unchecked.');
    const stages = p.visible('li').filter(li => li.parentNode.tag === 'ol').map(li => li.textContent);
    assert.deepEqual(stages, ['Plan✓ done', 'Architecture✓ done', 'Build✓ done', 'Reviewskipped', 'Deliver✓ done']);
    assert.ok(p.text().includes('Run the parser checks before relying on it.'));
    assert.equal(p.button('Stop'), undefined);
    assert.equal(p.visible('textarea').length, 1, 'the next goal has a field');
    // The mode changes only through the settings preview, after the result.
    await p.button('Manual').click();
    const sent = p.requests.at(-1).body;
    assert.equal(sent.op, 'settings/set');
    assert.equal(sent.preview, true);
    assert.deepEqual(sent.payload, {key: 'work-mode', value: 'manual'});
    p.view.dispose();
  },

  // With and without the "What next?" card: a closed run binds no chat, so
  // the goal goes as Home's own message does.
  async next() {
    for (const server of servers) {
      const p = await mount(server);
      assert.equal(p.visible('h2')[0].textContent, 'Done, unchecked.');
      assert.doesNotMatch(p.text(), /needs you/);
      const box = p.visible('textarea')[0];
      assert.ok(box, 'no field for the next goal');
      assert.equal(box.placeholder, 'Tell Marshal the next goal');
      box.value = 'Add a --version flag';
      await p.button('Send').click();
      const sent = p.requests.at(-1).body;
      assert.deepEqual([sent.action, sent.text], ['say', 'Add a --version flag']);
      assert.equal(box.value, '');
      p.view.dispose();
    }
  },

  async lifecycle() {
    const p = await mount(servers[0]);
    const box = p.visible('textarea')[0];
    box.value = 'keep this draft';

    // Lost stream: last known state, nothing can be pressed, draft kept.
    p.context.disconnected('The Board closed the connection.');
    p.show({downAt: 1});
    assert.equal(p.visible('h2')[0].textContent, 'Showing the last known state.');
    assert.ok(p.visible('button').every(b => b.disabled));
    const sent = p.requests.length;
    await p.visible('button')[0]?.click();
    assert.equal(p.requests.length, sent);
    // Reconnected: controls back, same draft.
    await p.board.refresh();
    assert.equal(p.visible('h2')[0].textContent, 'Marshal is working.');
    assert.equal(p.button('Stop').disabled, false);
    assert.equal(box.value, 'keep this draft');
    // While the page sends another action nothing else can be pressed.
    p.show({pending: true});
    assert.ok(p.visible('button').every(b => b.disabled));
    assert.equal(p.visible('textarea')[0].disabled, true);
    p.show();

    // Another project replaces the view: its draft does not carry over.
    p.view.update(await frameFrom(servers[1]), {});
    assert.equal(p.visible('textarea')[0].value, '');
    // Manual: the Auto view stays out of the way.
    p.view.update(await frameFrom(servers[2]), {});
    assert.equal(p.visible('section').length, 0);

    // Dispose: focus is reported, the view is gone, old buttons are inert.
    p.show();
    const stop = p.button('Stop');
    stop.focus();
    assert.equal(p.view.dispose(), true);
    assert.equal(p.host.children.length, 0);
    await stop.onclick();
    p.view.update(p.board.frame(), {});
    assert.equal(p.host.children.length, 0);
    assert.equal(p.view.dispose(), false);
    assert.equal(p.requests.length, sent);
    assert.equal(listeners, p.unmounted, 'no listener outlives the view');
  }
};

// The page composer and this adapter must read the same words as commands.
test('Auto adapter · typed commands', () => {
  const rule = source => source.match(/typedCommand = (\/.*\/i)/)[1];
  assert.equal(rule(adapter), rule(script));
});

// The adapter has no width logic: one tree serves every width, and the
// component's own rules adapt it.
test('Auto adapter · narrow layout comes from the component', () => {
  assert.doesNotMatch(adapter, /innerWidth|matchMedia/);
  assert.match(fs.readFileSync('page/console-auto.css', 'utf8'), /@(media|container)[^{]*max-width/);
});

test('Auto adapter · ' + scenario, async () => {
  assert.ok(scenarios[scenario], 'unknown scenario ' + scenario);
  await scenarios[scenario]();
});
