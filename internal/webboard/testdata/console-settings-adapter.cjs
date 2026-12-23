// Drives the Console Settings adapter against a live Board server started by
// TestConsoleSettingsAdapter. The page side uses the Board's own functions,
// cut from app.js, so every change goes through the real preview,
// confirmation, commit and receipt endpoints.
// Protocol: the first stdin line is {base, token}; each {"step": …} written
// to stdout waits for "ok" on stdin while the Go test changes server state.
const assert = require('node:assert/strict');
const vm = require('node:vm');
const fs = require('node:fs');
const readline = require('node:readline');

const component = fs.readFileSync('page/console-settings.js', 'utf8');
const adapter = fs.readFileSync('page/console-settings-adapter.js', 'utf8');
const app = fs.readFileSync('page/app.js', 'utf8');
const dataURL = text => 'data:text/javascript;base64,' + Buffer.from(text).toString('base64');

const lines = readline.createInterface({input: process.stdin})[Symbol.asyncIterator]();
async function next() {
  const {value, done} = await lines.next();
  assert.ok(!done, 'Go side closed the pipe');
  return value;
}
async function step(name) {
  process.stdout.write(JSON.stringify({step: name}) + '\n');
  assert.equal(await next(), 'ok', name);
}

const doc = {createElement: tag => new Element(tag)};
class Element {
  constructor(tag) {
    this.tag = tag;
    this.ownerDocument = doc;
    this.dataset = {};
    this.attrs = {};
    this.children = [];
    this.text = '';
  }
  appendChild(node) { this.children.push(node); }
  replaceChildren() { this.children = []; }
  setAttribute(key, value) { this.attrs[key] = value; }
  get textContent() { return this.text + this.children.map(x => x.textContent).join(''); }
  set textContent(value) { this.text = value; this.replaceChildren(); }
  all() { return this.children.flatMap(x => [x, ...x.all()]); }
  contains(node) { return this.all().includes(node); }
  querySelectorAll(sel) {
    return this.all().filter(x => sel === '[data-focus]' ? x.dataset.focus :
      sel === '[role="status"]' ? x.attrs.role === 'status' : x.className === sel.slice(1));
  }
  querySelector(sel) { return this.querySelectorAll(sel)[0]; }
  focus() { doc.activeElement = this; this.onfocus?.(); }
}

function part(from, to) {
  const start = app.indexOf(from), end = app.indexOf(to, start + from.length);
  assert.ok(start >= 0 && end > start, 'app.js no longer has ' + from.trim());
  return app.slice(start, end);
}

async function run() {
  const config = JSON.parse(await next());
  const root = new Element('main');
  const find = id => root.all().find(x => x.dataset.focus === id);
  const status = () => root.querySelector('[role="status"]')?.textContent || '';
  const secrets = new Set([config.token]);
  const requests = [];
  let dropNextPreview = false, dropNextCommit = false, failReceipts = false, neverSent = false, slowReceipts = null, frozen = false, held = null;
  let project = null, ui;

  // The browser sends its own origin; Node does not, so add it here.
  async function pageFetch(path, options = {}) {
    const headers = {...options.headers, Origin: config.base, 'Sec-Fetch-Site': 'same-origin'};
    const body = options.body ? JSON.parse(options.body) : null;
    const sent = {path, body};
    requests.push(sent);
    const receipt = path.startsWith('/api/act/receipts/'), commit = path === '/api/act' && !body.preview;
    if (dropNextPreview && path === '/api/act' && body.preview) {
      dropNextPreview = false;
      throw new TypeError('Failed to fetch');
    }
    if ((receipt && failReceipts) || (commit && neverSent)) {
      neverSent = false;
      throw new TypeError('Failed to fetch');
    }
    let r = await fetch(config.base + path, {...options, headers});
    // A busy server has no frame yet; the page's stream would bring it.
    while (path === '/api/board' && r.status === 503) {
      await new Promise(resolve => setTimeout(resolve, 25));
      r = await fetch(config.base + path, {...options, headers});
    }
    sent.status = r.status;
    // A slow host: the server's own receipt, reported as not finished yet.
    if (slowReceipts?.length && (receipt || commit)) {
      const answer = await r.json(), state = slowReceipts.shift();
      return new Response(JSON.stringify({...answer, status: state, result: ''}), {status: r.status});
    }
    if (dropNextCommit && body && !body.preview && path === '/api/act') {
      dropNextCommit = false;
      await r.text();
      throw new TypeError('Failed to fetch');
    }
    return r;
  }
  const storage = new Map();
  const feedback = [];
  const context = vm.createContext({
    fetch: pageFetch, AbortSignal, crypto, Uint8Array, sessionStorage: {
      getItem: k => storage.has(k) ? storage.get(k) : null,
      setItem: (k, v) => storage.set(k, String(v)), removeItem: k => storage.delete(k)
    },
    token: config.token, frame: null, clearTimeout, settingReceiptTimer: null,
    $: () => ({replaceChildren() {}}), clear: node => node,
    feedback: (...args) => feedback.push(args), loseSession() { throw new Error('session lost'); },
    onFrame(text) {
      const f = JSON.parse(text);
      if (project && f.settingsActions) f.settingsActions.projectId = project;
      // The Board's settings snapshot trails the store for a moment.
      if (frozen && held) {
        f.settings = held.settings;
        for (const c of f.settingsActions?.capabilities || []) if (c.target.kind === 'setting') c.revision = held.settings.revision;
      } else held = f;
      context.frame = f;
      for (const c of f.settingsActions?.capabilities || []) if (c.token) secrets.add(c.token);
      ui?.update(f);
      return f;
    }
  });
  vm.runInContext([
    part('  function cap(s)', '\n'), '\n',
    part('  function auth()', '  var newLinkMessage'),
    part('  function boardFetch', '  // spendLink'),
    part('  var SETTING_GROUPS', '  function settingOption('),
    part('  function settingLockText', '  function buildSettingRow'),
    part('  var settingStorage =', '  var commandPreview'),
    part('  var memDraft = null;', '  function savedSetting()'),
    part('  function savedSetting()', '  function interruptedReceipts'),
    part('  function receiptMessage', '  function renderInterruptedReceipts'),
    part('  function forgetSetting', '  // followManualRequest'),
    part('  function refresh()', '  // act sends one action'),
    'var docsURL = "https://docs.invalid/";'
  ].join('\n'), context);

  // The host exactly as the shell builds it from the Board's own functions.
  const host = vm.runInContext(`({
    post: settingPost, receipt: settingReceipt, refresh: refresh, receiptMessage: receiptMessage,
    remember: function (body) {
      var submitted = sessionStorage.getItem(settingSubmitted);
      if (submitted && submitted !== body.requestId) throw new Error("An earlier action is still unresolved. Open All settings to finish it.");
      rememberSetting(body); sessionStorage.setItem(settingSubmitted, body.requestId);
    },
    forget: function (body) {
      var saved = null;
      try { saved = JSON.parse(sessionStorage.getItem(settingStorage)); } catch (e) { saved = null; }
      if (saved && saved.requestId === body.requestId) forgetSetting();
    },
    saved: savedSetting, mergeChoiceRows: mergeChoiceRows, settingMeta: settingMeta, lockText: settingLockText, docsURL: docsURL
  })`, context);

  const interrupted = [];
  host.interrupted = (body, receipt) => interrupted.push([body, receipt]);
  const source = adapter.replace('"./console-settings.js"', JSON.stringify(dataURL(component)));
  assert.notEqual(source, adapter, 'adapter no longer imports the component');
  const {mountConsoleSettingsAdapter} = await import(dataURL(source));
  ui = mountConsoleSettingsAdapter(root, host);
  const noSecrets = () => {
    for (const s of secrets) assert.ok(!root.textContent.includes(s), 'secret shown on the page');
    assert.doesNotMatch(root.textContent, /token=|\/api\//);
  };
  async function until(check, what) {
    for (let i = 0; i < 800; i++) {
      if (check()) return;
      await new Promise(resolve => setTimeout(resolve, 25));
    }
    assert.fail('timed out waiting for ' + what + '; status: ' + status() + '; last requests: ' +
      requests.slice(-8).map(r => r.path + ' ' + r.status).join(', '));
  }
  const settled = () => status() && !/Checking change/.test(status());
  async function apply(value) {
    const field = find('value');
    field.value = value;
    field.oninput();
    root.all().find(x => x.tag === 'form').onsubmit({preventDefault() {}});
    await until(settled, 'a result for ' + value);
    return status();
  }

  // Empty mount, then the first live frame. A 1.0.6 record has no Console
  // entry, so the backdrop reads on; the retained pages stay linked.
  assert.equal(root.children.length, 0);
  await context.refresh();
  assert.deepEqual(root.all().filter(x => x.tag === 'a').map(x => x.href),
    ['#memory', '#settings/report', '#settings', 'https://docs.invalid/']);
  assert.equal(find('row-console-display').textContent, 'Backdropon');
  assert.doesNotMatch(root.textContent, /Claude sign-in/);
  noSecrets();

  // A goal is running: the work mode shows its value and when it can change.
  find('row-work-mode').onclick();
  assert.match(root.textContent, /Work mode.*Locked · Work mode changes between goals\. Finish or close the current goal first\./);
  assert.ok(!find('option-0') && !find('value'));

  // Backdrop off through preview, confirmation, commit and receipt.
  find('row-console-display').onclick();
  assert.equal(find('option-0').attrs['aria-checked'], 'true');
  const before = requests.length;
  find('option-1').onclick();
  await until(settled, 'the backdrop receipt');
  assert.equal(status(), 'Console preferences saved.');
  const sent = requests.slice(before).filter(r => r.path === '/api/act').map(r => r.body);
  assert.equal(sent.length, 2);
  assert.equal(sent[0].preview, true);
  assert.ok(sent[1].confirmation && !sent[1].preview && sent[1].requestId === sent[0].requestId);
  assert.equal(JSON.parse(sent[1].payload.value).preference.hideDots, true);
  assert.equal(find('row-console-display').textContent, 'Backdropoff');
  assert.equal(storage.get('marshal-board-setting-request'), undefined, 'recovery record left behind');
  await step('backdrop-off');

  // The goal ends: the same row now offers both modes and saves through the store.
  await step('end-goal');
  await context.refresh();
  find('row-work-mode').onclick();
  assert.ok(find('option-1') && find('option-1').textContent.startsWith('manual'));
  find('option-1').onclick();
  await until(settled, 'the work mode receipt');
  assert.match(status(), /^Saved/);
  assert.equal(find('option-1').attrs['aria-checked'], 'true');

  // A lost preview leaves the draft editable and no change to reconcile.
  find('row-rework-limit').onclick();
  const beforePreview = requests.length;
  dropNextPreview = true;
  assert.equal(await apply('3'), 'The Board is not answering.');
  assert.equal(find('value').value, '3');
  assert.deepEqual(requests.slice(beforePreview).map(r => [r.path, r.body?.preview]), [['/api/act', true]]);
  assert.equal(storage.get('marshal-board-setting-request'), undefined);

  // A refused value: the page names the value and what the setting takes,
  // from the server's own help text. The value stays in the field.
  const vague = /changed or is locked|could not apply this change/;
  const refused = await apply('many');
  assert.match(refused, /^Marshal did not accept “many” for Rework attempts per task\. It is still 2\./, refused);
  assert.doesNotMatch(refused, vague);
  assert.equal(find('value').value, 'many');
  find('row-manual-build-minutes').onclick();
  for (const value of ['abc', '9999', '0']) {
    assert.equal(await apply(value),
      'Marshal did not accept “' + value + '” for Manual build timeout. The allowed range is 1 to 1440 minutes.');
  }
  noSecrets();

  // A second client changes the project settings. The stale request is
  // refused by the server, the page says so, and the editor asks for a reload.
  find('row-rework-limit').onclick();
  await step('second-client');
  const stale = await apply('4');
  assert.equal(stale, 'Not saved: settings changed elsewhere first. Rework attempts per task is now 5. Check it and apply again.');
  await until(() => find('reload'), 'the reload prompt');
  find('reload').onclick();

  // The saved value is on the page together with the answer, also while the
  // Board's frames still carry the old one; a later change stays possible.
  frozen = true;
  assert.match(await apply('3'), /^Saved/);
  assert.equal(find('row-rework-limit').textContent, 'Rework attempts per task3');
  assert.equal(find('value').value, '3');
  assert.match(root.textContent, /Current choice · 3/);
  assert.match(root.textContent, /Effective · 5/, 'the running value was invented');
  await context.refresh();
  assert.equal(find('row-rework-limit').textContent, 'Rework attempts per task3', 'an old frame brought the old value back');
  setTimeout(() => { frozen = false; }, 300);
  assert.match(await apply('4'), /^Saved/);
  assert.equal(find('row-rework-limit').textContent, 'Rework attempts per task4');
  assert.match(await apply('3'), /^Saved/);
  await step('rework-3');

  // The setting is locked while the page still offers it.
  find('row-work-mode').onclick();
  await step('lock-mode');
  find('option-0').onclick();
  await until(settled, 'the locked answer');
  assert.equal(status(), 'Not saved: Work mode is locked. Work mode changes between goals. Finish or close the current goal first.');
  await step('unlock-mode');
  await context.refresh();

  // The answer to the commit is lost: the adapter asks for the receipt once.
  find('row-console-display').onclick();
  dropNextCommit = true;
  find('option-0').onclick();
  await until(settled, 'the recovered receipt');
  assert.equal(status(), 'Console preferences saved.');
  assert.ok(requests.some(r => r.path.startsWith('/api/act/receipts/')));
  assert.equal(find('row-console-display').textContent, 'Backdropon');

  // No answer and no receipt: the outcome is unknown, so the record stays.
  // The next try looks the first change up and sends nothing of its own.
  const record = () => storage.get('marshal-board-setting-request');
  const commits = from => requests.slice(from).filter(r => r.path === '/api/act' && !r.body.preview).length;
  dropNextCommit = failReceipts = true;
  find('option-1').onclick();
  await until(settled, 'the unknown outcome');
  assert.match(status(), /outcome of this change is unknown/);
  assert.ok(record(), 'an unknown outcome was forgotten');
  failReceipts = false;
  await context.refresh(); // The Board's stream brings the next frame.
  let mark = requests.length;
  find('option-0').onclick();
  await until(() => /^Previous change/.test(status()), 'the earlier outcome');
  assert.match(status(), /^Previous change: Console preferences saved\./);
  assert.equal(commits(mark), 0);
  assert.equal(record(), undefined);
  assert.equal(find('row-console-display').textContent, 'Backdropoff');

  // A change that never reached the server is unknown until the server says
  // it has no receipt; then the next one goes through.
  neverSent = true;
  find('option-0').onclick();
  await until(settled, 'the undelivered change');
  assert.match(status(), /outcome of this change is unknown/);
  assert.ok(record());
  find('option-0').onclick();
  await until(() => status() === 'Console preferences saved.', 'the repeated change');
  assert.equal(find('row-console-display').textContent, 'Backdropon');
  assert.equal(record(), undefined);

  // Another action's unresolved record is never overwritten or dropped.
  const foreign = {requestId: 'f'.repeat(32), projectId: 'project', op: 'memory/edit', target: {kind: 'memory', id: 'project'}};
  storage.set('marshal-board-setting-request', JSON.stringify(foreign));
  storage.set('marshal-board-setting-request-submitted', foreign.requestId);
  mark = requests.length;
  find('option-1').onclick();
  await until(settled, 'the blocked change');
  assert.match(status(), /earlier action has no outcome yet\. Open All settings/);
  assert.equal(commits(mark), 0);
  assert.equal(JSON.parse(record()).requestId, foreign.requestId);
  storage.delete('marshal-board-setting-request');
  storage.delete('marshal-board-setting-request-submitted');

  // One of another project is kept for that project, and does not block.
  const elsewhere = {requestId: 'e'.repeat(32), projectId: 'another', op: 'settings/set', target: {kind: 'setting', id: 'reviews'}, payload: {key: 'reviews', value: 'on'}};
  storage.set('marshal-board-setting-request', JSON.stringify(elsewhere));
  storage.set('marshal-board-setting-request-submitted', elsewhere.requestId);
  find('option-1').onclick();
  await until(settled, 'the change beside another project');
  assert.equal(status(), 'Console preferences saved.');
  assert.deepEqual(interrupted.map(([body, receipt]) => [body.requestId, receipt.status]), [[elsewhere.requestId, 'interrupted']]);
  assert.equal(record(), undefined);

  // The value that is set answers a press with what the server says.
  mark = requests.length;
  find('option-1').onclick();
  await until(() => status() === 'Already set to off.', 'the checked value');
  assert.equal(commits(mark), 0);
  find('option-0').onclick();
  await until(settled, 'the change back');

  // The host takes its time: the receipt is followed to its end.
  slowReceipts = ['queued', 'applying'];
  find('option-1').onclick();
  await until(settled, 'the followed receipt');
  assert.equal(status(), 'Console preferences saved.');
  assert.equal(slowReceipts.length, 0);
  assert.equal(record(), undefined);

  // The Board moves to another project: the draft is dropped, and a change
  // whose project moved during the preview is not sent.
  find('row-rework-limit').onclick();
  find('value').value = '9';
  find('value').oninput();
  project = 'other';
  await context.refresh();
  assert.equal(find('row-rework-limit').attrs['aria-pressed'], 'false');
  find('row-rework-limit').onclick();
  assert.equal(find('value').value, '3');
  project = null;
  await context.refresh();
  find('row-console-display').onclick();
  mark = requests.length;
  find('option-0').onclick();
  project = 'other';
  await until(() => requests.slice(mark).some(r => r.path === '/api/board'), 'the refresh');
  await new Promise(resolve => setTimeout(resolve, 200));
  assert.equal(commits(mark), 0);
  assert.equal(record(), undefined);
  project = null;
  await context.refresh();
  find('row-console-display').onclick();

  // The project moves while a receipt is followed: the reads stop, and the
  // change is settled once its project is back.
  slowReceipts = Array(50).fill('applying');
  find('option-0').onclick();
  await until(() => slowReceipts.length < 50, 'the followed change');
  project = 'other';
  await context.refresh();
  await new Promise(resolve => setTimeout(resolve, 1100));
  mark = requests.length;
  await new Promise(resolve => setTimeout(resolve, 1300));
  assert.equal(requests.length, mark, 'receipt reads continued in another project');
  assert.ok(record());
  project = slowReceipts = null;
  await context.refresh();
  find('row-console-display').onclick();
  find('option-1').onclick();
  await until(() => /^Previous change/.test(status()), 'the change of the first project');
  assert.equal(record(), undefined);

  // Read-only and disconnected frames: no edit control, nothing thrown.
  const live = context.frame;
  ui.update({...live, settingsActions: undefined});
  assert.ok(!find('row-console-display') && !find('value'));
  find('row-rework-limit').onclick();
  assert.match(root.textContent, /Locked · Read only on this Board\./);
  const shown = root.textContent;
  ui.update(null);
  ui.update({});
  assert.equal(root.textContent, shown);
  ui.update({...live, settings: {...live.settings, rows: []}, settingsActions: undefined});
  assert.match(root.textContent, /No settings available\./);
  ui.update(live);
  noSecrets();

  // Disposal during a change: the preview may finish, nothing is committed.
  find('row-console-display').onclick();
  const count = requests.length;
  find('option-1').onclick();
  ui.dispose();
  assert.equal(root.children.length, 0);
  await new Promise(resolve => setTimeout(resolve, 300));
  assert.ok(requests.slice(count).every(r => r.body?.preview || r.path !== '/api/act'));
  ui.update(live);
  ui.dispose();
  assert.equal(root.children.length, 0);

  // Disposal while a receipt is followed: the reads stop, and the record
  // stays.
  ui = mountConsoleSettingsAdapter(root, host);
  await context.refresh();
  find('row-console-display').onclick();
  slowReceipts = Array(50).fill('applying');
  find('option-1').onclick();
  await until(() => slowReceipts.length < 50, 'the waiting receipt');
  ui.dispose();
  mark = requests.length;
  await new Promise(resolve => setTimeout(resolve, 1300));
  assert.equal(requests.length, mark, 'receipt reads continued after disposal');
  assert.ok(record());

  // The next visit settles that change first, then takes new ones.
  slowReceipts = null;
  ui = mountConsoleSettingsAdapter(root, host);
  await context.refresh();
  find('row-console-display').onclick();
  mark = requests.length;
  find('option-0').onclick();
  await until(settled, 'the change of the earlier visit');
  assert.match(status(), /^Previous change: Console preferences saved\./);
  assert.equal(commits(mark), 0);
  assert.equal(record(), undefined);
  find('option-0').onclick();
  await until(() => status() === 'Console preferences saved.', 'the new change');
  assert.equal(commits(mark), 1);
  ui.dispose();
  assert.deepEqual(feedback, []);
  await step('done');
}

run().then(() => process.exit(0), error => {
  console.error(error.stack || error.message);
  process.exit(1);
});
