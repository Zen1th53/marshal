// The Runs adapter against the page's own controller: app.js runs in a
// minimal DOM and its details reads go over loopback to a real Board server
// the Go test started.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const test = require('node:test');
const vm = require('node:vm');

const html = fs.readFileSync('page/index.html', 'utf8');
const script = fs.readFileSync('page/app.js', 'utf8');
const component = fs.readFileSync('page/console-runs.js', 'utf8');
const adapter = fs.readFileSync('page/console-runs-adapter.js', 'utf8');
const moduleReady = import('data:text/javascript;base64,' + Buffer.from(adapter).toString('base64'));

const [scenario, control, ...pairs] = process.argv.slice(2);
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
    get firstChild() { return this.children[0] || null; }
    get nextSibling() {
      const all = this.parentNode ? this.parentNode.children : [];
      return all[all.indexOf(this) + 1] || null;
    }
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
    matches(selector) { return selector === ':focus-visible' ? !!this.focusVisible : selector.startsWith('.') ? this.classList.contains(selector.slice(1)) : this.tag === selector; }
    querySelectorAll(selector) { return this.children.flatMap(c => [...(c.matches(selector) ? [c] : []), ...c.querySelectorAll(selector)]); }
    querySelector(selector) { return this.querySelectorAll(selector)[0] || null; }
    focus() { if (this.visible && !this.disabled) document.activeElement = this; }
    blur() {}
    scrollIntoView() { this.revealed = true; }
    click() {
      if (!this.visible || this.disabled) return;
      if (this.onclick) this.onclick();
      this.dispatch('click', {target: this});
    }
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
    getElementById: id => nodes.get(id), getSelection: () => null, querySelector: s => s === '.skip' ? skip : null, querySelectorAll: () => [],
    createElement: tag => new Element(tag), createElementNS: (_, tag) => new Element(tag),
    createTextNode(text) { const n = new Element('#text'); n.text = String(text); return n; }
  });
  const session = new Map([['marshal-board-session', server.token]]);
  const reads = [], timers = new Set();
  let hold = null;
  const fetchBoard = async (path, options = {}) => {
    if (path === '/api/events') return new Promise(() => {});
    const headers = {...options.headers, Origin: server.base, 'Sec-Fetch-Site': 'same-origin'};
    if (path.startsWith('/api/details')) reads.push(path);
    const reply = await fetch(server.base + path, {...options, headers});
    if (hold && path.startsWith('/api/details')) await hold.promise;
    return reply;
  };
  const context = vm.createContext({
    document, window, location: {hash: '#console', search: ''}, performance, Node: Element, TextEncoder,
    setInterval() {}, setTimeout(run) { const t = {run}; timers.add(t); return t; }, clearTimeout(t) { timers.delete(t); }, clearInterval() {},
    fetch: fetchBoard, console,
    sessionStorage: {getItem: k => session.get(k) ?? null, setItem: (k, v) => session.set(k, v), removeItem: k => session.delete(k)},
    localStorage: {getItem: () => null, setItem() {}}, crypto: require('node:crypto').webcrypto
  });
  vm.runInContext(component, context);
  // The page draws its classic sections with render. Here it draws only the
  // adapter, as the Console shell does.
  vm.runInContext(script.replace(/\}\)\(\);\s*$/, `
    render = function (f) { if (globalThis.drawConsole) globalThis.drawConsole(f, {downAt}); };
    globalThis.page = {evGet, refresh, disconnected, onFrame, frame: () => frame};
  })();`), context);
  const shell = nodes.get('console-shell'), host = new Element('section');
  const trigger = new Element('button'), composer = new Element('textarea');
  shell.hidden = false;
  shell.append(host, trigger, composer);
  // The page's own modules, as the browser would import them.
  const load = async file => {
    if (file === '/console-worker.js') return {watch() {}};
    const source = fs.readFileSync('page' + file, 'utf8'), names = [...source.matchAll(/^export (?:function|const) (\w+)/gm)].map(m => m[1]);
    return vm.runInContext('(() => {' + source.replace(/^export /gm, '') + ';return {' + names + '};})()', context);
  };
  return {page: context.page, load, context, document, host, trigger, composer, reads, timers,
    holdReads() { let release; hold = {promise: new Promise(r => { release = r; })}; return () => { hold = null; release(); }; }};
}

// until waits for what a loopback read brings.
async function until(check, what) {
  for (let i = 0; i < 400; i++) {
    if (check()) return;
    await new Promise(resolve => setTimeout(resolve, 5));
  }
  assert.fail('timed out: ' + what);
}
const settle = () => new Promise(resolve => setTimeout(resolve, 40));
const move = query => fetch(control + '/?' + query);

async function mount(server) {
  const p = page(server);
  await p.page.refresh();
  assert.ok(p.page.frame(), 'the page read the Board frame');
  const api = await moduleReady;
  const routes = [], closed = [];
  const view = api.mountConsoleRunsAdapter(p.host, {createConsoleRuns: parts => p.context.createConsoleRuns({...parts, load: p.load}), evGet: p.page.evGet,
    showTask: (hash, id) => routes.push([hash, id]), closed: () => closed.push(true)});
  p.context.drawConsole = (f, state) => view.update(f, state);
  view.update(p.page.frame());
  const sheet = p.host.children[0];
  const shown = node => node.visible ? node.text + ' ' + node.children.map(shown).join(' ') : '';
  const buttons = () => sheet.querySelectorAll('button').filter(b => b.visible);
  return {...p, api, view, sheet, routes, closed, text: () => shown(sheet),
    button: words => buttons().find(b => b.textContent.includes(words))};
}

const scenarios = {
  async manual() {
    const p = await mount(servers[0]);
    assert.equal(p.api.runFromFrame(p.page.frame()), 'run-a', 'the stop control names the session, not the run');
    assert.deepEqual(p.reads, [], 'nothing is read while the sheet is closed');
    assert.equal(await p.view.open(p.trigger, {task: 'T1'}), true);
    await until(() => p.text().includes('go test — not run'), 'details');
    assert.deepEqual(p.reads, ['/api/details?run=run-a']);
    assert.equal(p.sheet.getAttribute('aria-label'), 'Runs');
    for (const words of ['Build parser', 'build · finished · failed', 'build · running', 'Merge check not run', 'Parser plan', 'codex'])
      assert.ok(p.text().includes(words), words);
    assert.doesNotMatch(p.text(), /passed|\/private|Advanced/);

    // The reviewed diff, page by page.
    p.button('Open diff').click();
    await until(() => p.text().includes('first page'), 'first page');
    p.button('Next files').click();
    await until(() => p.text().includes('second page'), 'second page');
    assert.equal(p.button('Next files'), undefined);
    // A new result makes the pages stale: refused by the Board, not kept. The
    // newer changes are read at once, and the row says so.
    await move('commit=c2');
    p.button('Previous files').click();
    await until(() => /Newer changes took the place/.test(p.text()) && p.text().includes('first page'), 'the newer changes');
    assert.doesNotMatch(p.text(), /second page/);

    // An earlier run's task has its own address and only its own facts.
    p.button('First parser').click();
    assert.deepEqual(p.routes.at(-1), ['#work/old%2FT1', 'old/T1']);
    assert.ok(p.text().includes('Handle empty input') && p.text().includes('go vet — failed'));
    assert.ok(!p.text().includes('Parser plan'));
    p.button('First parser').click();
    assert.deepEqual(p.routes.at(-1), ['#work', '']);

    // Escape closes once and gives the focus back.
    assert.equal(p.view.escape(), true);
    assert.equal(p.view.escape(), false);
    assert.equal(p.document.activeElement, p.trigger);
    assert.equal(p.closed.length, 1);
    // The address opens the same task again.
    assert.equal(await p.view.open(p.trigger, {task: p.api.taskFromHash('#work/old%2FT1')}), true);
    await until(() => p.text().includes('Handle empty input'), 'deep link');
    p.view.dispose();
  },

  // No control names the run any more: the details do.
  async ended() {
    const p = await mount(servers[0]);
    assert.equal(p.api.runFromFrame(p.page.frame()), '');
    const opened = p.view.open(p.trigger, {task: 'T1'});
    p.view.outside(p.trigger); // the same press, bubbling
    assert.equal(await opened, true);
    await until(() => p.text().includes('go test — not run'), 'details');
    assert.deepEqual(p.reads, ['/api/details', '/api/details?run=run-a']);
    // Another run took over: opening again asks again, as one action.
    await move('run=run-b');
    assert.equal(await p.view.open(p.trigger, {task: 'T1'}), true);
    await until(() => p.reads.at(-1) === '/api/details?run=run-b' && p.text().includes('go test — not run'), 'the new run');
    assert.equal(p.closed.length, 0);
    // A press elsewhere before the answer means the owner moved on.
    p.view.close();
    const late = p.view.open(p.trigger);
    p.view.outside(p.composer);
    assert.equal(await late, false);
    assert.equal(p.sheet.hidden, true);
    p.view.dispose();
  },

  async auto() {
    const p = await mount(servers[0]);
    await p.view.open(p.trigger, {task: 'T1', keyboard: false});
    await until(() => p.text().includes('go test — not run'), 'details');
    assert.equal(p.sheet.getAttribute('aria-label'), 'Tasks');
    assert.doesNotMatch(p.text(), /Attempts|First parser/);
    // An accepted send folds it without taking the focus.
    p.composer.focus();
    p.view.sent();
    assert.equal(p.sheet.hidden, true);
    assert.equal(p.document.activeElement, p.composer);
    p.view.dispose();
  },

  async lifecycle() {
    const p = await mount(servers[0]);
    await p.view.open(p.trigger, {task: 'T1'});
    await until(() => p.text().includes('go test — not run'), 'details');

    // Lost stream: what was read stays. The same frame again reads nothing.
    p.page.disconnected('The Board closed the connection.');
    p.view.update(null, {downAt: 1});
    assert.ok(p.text().includes('go test — not run'));
    assert.match(p.text(), /Not up to date: the connection is lost\./);
    await p.page.refresh();
    await settle();
    assert.equal(p.reads.length, 1);
    // The run's controls going away does not close or empty the sheet.
    const quiet = JSON.parse(JSON.stringify(p.page.frame()));
    quiet.settingsActions.capabilities = [];
    p.view.update(quiet);
    assert.ok(p.text().includes('go test — not run'));
    // A changed task reads again.
    quiet.tasks[0].state = 'building';
    p.view.update(quiet);
    await until(() => p.reads.length === 2 && p.text().includes('go test — not run'), 'reread');
    // The Board moved to another run: its refusal is shown, nothing stale.
    await move('run=run-b');
    quiet.tasks[0].state = 'review';
    p.view.update(quiet);
    await until(() => p.text().includes('The run changed while its details were read'), 'refused details');
    assert.ok(!p.text().includes('go test — not run'));

    // Another project closes the sheet and leaves the focus where it is.
    p.composer.focus();
    const other = await (await fetch(servers[1].base + '/api/board', {headers: {Authorization: 'Bearer ' + servers[1].token}})).json();
    p.view.update(other);
    assert.equal(p.sheet.hidden, true);
    assert.equal(p.document.activeElement, p.composer);

    // Dispose with a read and the leave timer pending: nothing comes back.
    await move('run=run-a');
    const release = p.holdReads();
    await p.view.open(p.trigger, {task: 'T1', keyboard: false});
    p.sheet.dispatch('pointerleave', {pointerType: 'mouse', buttons: 0});
    assert.equal(p.timers.size > 0, true);
    const timers = p.timers.size, closed = p.closed.length, reads = p.reads.length;
    p.button('Build parser').focus();
    assert.equal(p.view.dispose(), true);
    assert.equal(p.timers.size, timers - 1, 'the leave timer is gone');
    release();
    await settle();
    assert.equal(p.host.children.length, 0);
    assert.equal(p.closed.length, closed);
    assert.equal(await p.view.open(p.trigger), false);
    p.view.update(p.page.frame());
    p.view.outside(p.composer);
    p.view.sent();
    p.view.close();
    assert.equal(p.view.escape(), false);
    assert.equal(p.view.dispose(), false);
    assert.equal(p.reads.length, reads);
  },

  async empty() {
    const p = await mount(servers[0]);
    assert.equal(await p.view.open(p.trigger), true);
    assert.ok(p.text().includes('Nothing was built here yet.'));
    assert.deepEqual(p.reads, ['/api/details'], 'no run, no run details');
    p.view.update(null);
    assert.equal(p.sheet.hidden, true);
    assert.equal(await p.view.open(p.trigger), false, 'nothing to show without a frame');
    p.view.dispose();
  }
};

test('Runs adapter · addresses', async () => {
  const {hashForTask, taskFromHash} = await moduleReady;
  for (const id of ['', 'T1', 'run-a/T1', 'a b/%2F?#']) assert.equal(taskFromHash(hashForTask(id)), id);
  assert.equal(taskFromHash('#work/run-a/T1'), 'run-a/T1');
  for (const hash of ['', '#home', '#workshop', '#work/%zz']) assert.equal(taskFromHash(hash), null);
});

// The adapter has no width logic: one tree serves every width, and the
// component's own rules adapt it. It adds no page-wide listeners.
test('Runs adapter · narrow layout and listeners', () => {
  assert.doesNotMatch(adapter, /innerWidth|matchMedia|addEventListener/);
  assert.match(fs.readFileSync('page/console-runs.css', 'utf8'), /@media[^{]*max-width/);
});

test('Runs adapter · ' + scenario, async () => {
  assert.ok(scenarios[scenario], 'unknown scenario ' + scenario);
  await scenarios[scenario]();
});
