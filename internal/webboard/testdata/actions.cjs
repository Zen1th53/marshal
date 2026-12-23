const fs = require('node:fs'), vm = require('node:vm'), assert = require('node:assert/strict');
const source = fs.readFileSync('page/app.js', 'utf8');

function board() {
  const elements = new Map(), stored = new Map(), posts = [], reads = [], receipts = new Map();
  class Element {
    constructor(tag, id = '') {
      this.tag = tag; this.id = id; this.children = []; this.listeners = {};
      this.hidden = false; this.disabled = false; this.value = ''; this.textContent = '';
      if (id) elements.set(id, this);
    }
    get firstChild() { return this.children[0]; }
    get isConnected() { return this === root || !!this.parentNode?.isConnected; }
    get parentElement() { return this.parentNode; }
    get nextSibling() { return this.parentNode?.children[this.parentNode.children.indexOf(this) + 1]; }
    appendChild(child) { return this.insertBefore(child, null); }
    insertBefore(child, next) {
      child.remove();
      this.children.splice(next ? this.children.indexOf(next) : this.children.length, 0, child);
      child.parentNode = this;
      return child;
    }
    after(child) { this.parentNode.insertBefore(child, this.nextSibling); }
    removeChild(child) { this.children.splice(this.children.indexOf(child), 1); child.parentNode = null; }
    remove() { this.parentNode?.removeChild(this); }
    replaceChild(child, old) { this.insertBefore(child, old); this.removeChild(old); }
    cloneNode() { return new Element(this.tag, this.id); }
    querySelector(selector) { return $(this.id + selector); }
    closest(selector) {
      for (let node = this; node; node = node.parentNode) {
        if (selector === '[id]' && node.id || selector === '[hidden]' && node.hidden) return node;
      }
      return null;
    }
    setAttribute() {}
    addEventListener(name, fn) { this.listeners[name] = fn; }
    click() { return (this.onclick || this.listeners.click)?.(); }
    focus() {}
  }
  const root = new Element('div', 'root');
  const $ = id => elements.get(id) || root.appendChild(new Element('div', id));
  for (const id of ['command-receipts', 'command-recovery', 'run-confirm']) $(id);
  const response = (status, value) => ({status, ok: status < 400, json: async () => value});
  const context = vm.createContext({
    $, window: {addEventListener() {}}, SETTING_META: {}, document: {addEventListener() {}, createElement: tag => new Element(tag)}, crypto: require('node:crypto').webcrypto, Uint8Array,
    auth: () => ({Authorization: 'Bearer fixture'}),
    sessionStorage: {getItem: key => stored.get(key) ?? null, setItem: (key, value) => stored.set(key, value), removeItem: key => stored.delete(key)},
    boardFetch: async (path, options) => {
      assert.equal(options.headers.Authorization, 'Bearer fixture');
      if (path.startsWith('/api/act/receipts/')) {
        const id = path.split('/').at(-1);
        reads.push(id);
        return context.readReceipt(id);
      }
      assert.equal(path, '/api/act');
      const body = JSON.parse(options.body);
      posts.push(body);
      return context.reply(body);
    },
    readReceipt: id => receipts.has(id) ? response(200, receipts.get(id)) : response(404),
    reply: body => body.preview ? response(200, {status: 'preview', confirmation: {digest: 'preview-digest'}}) :
      response(200, {requestId: body.requestId, status: 'applied', result: 'Done'}),
    refresh: async () => {},
    render: () => {},
    changed: () => true,
    cap: value => value.charAt(0).toUpperCase() + value.slice(1),

    sigs: {}, location: {hash: '#console'}, clearTimeout: () => {},
    setTimeout: (fn, ms) => { if (ms === 4000) context.fade = fn; else context.poll = fn; },
  });
  const slices = [
    ['  function el(', '  function show('],
    ['  var conversation, ', '  // sayFromConsole'],
    ['  var terminalOnly', '  function button('],
    ['  var settingStorage', '  // ---- render'],
    ['  function postBoardStatus(', '  function refreshLimits('],
    ['  var boardFailureSequence', '  // refresh reads'],
    ['  // act sends', '  function tick('],
  ];
  for (const [start, end] of slices) {
    const from = source.indexOf(start), to = source.indexOf(end, from);
    assert.ok(from >= 0 && to > from, start);
    vm.runInContext(source.slice(from, to), context);
  }
  const run = code => vm.runInContext(code, context);
  context.frame = {inbox: {}, nowLine: {}, act: {card: 'card-1', sayMax: 2000, tokens: {say: 'say-token'}},
    settingsActions: {projectId: 'project', capabilities: []}, keys: [], tasks: [], lanes: {items: []}, top: {workers: 0, reviewing: 0}};
  const flush = () => new Promise(resolve => setImmediate(resolve));
  function visibleText(node = root) {
    return node.hidden ? '' : [node.textContent, ...node.children.map(visibleText)].join(' ');
  }
  function findButton(title, node = root) {
    if (node.hidden) return;
    if (node.tag === 'button' && node.textContent === title) return node;
    for (const child of node.children) {
      const found = findButton(title, child);
      if (found) return found;
    }
  }
  return {context, $, posts, reads, receipts, run, flush, response, visibleText, findButton};
}

const cap = (op, kind, id, fields = {}) => ({op, target: {kind, id}, revision: 3, token: op + '-token', ...fields});

const cases = {

  async A02() {
    const {context, posts, run} = board();
    for (const op of ['manual/build', 'manual/review', 'manual/merge', 'task/approve-task']) {
      const approval = op === 'task/approve-task';
      const target = approval ? ['task', 'export'] : ['run', 'run'];
      const base = {runId: 'run', attemptId: 'second', taskId: 'export', approvalId: approval ? 'approval-2' : ''};
      const first = cap(op, ...target, {...base, attemptId: 'first', token: 'first-token'});
      context.frame.settingsActions.capabilities = [
        first,
        cap(op, ...target, {...base, revision: 2}),
        cap(op, ...target, {...base, runId: 'other-run'}),
        ...(approval ? [cap(op, ...target, {...base, approvalId: 'approval-1'})] : []),
        cap(op, ...target, {...base, token: 'second-token'}),
      ];
      await run('settingPost(newWorkRequest(frame.settingsActions.capabilities[0], frame.settingsActions.capabilities[0].approvalId ? {approvalId: "approval-2"} : {}))');
      assert.equal(posts.at(-1).token, 'first-token');
      await run('settingPost(newWorkRequest(frame.settingsActions.capabilities.at(-1), frame.settingsActions.capabilities.at(-1).approvalId ? {approvalId: "approval-2"} : {}))');
      assert.equal(posts.at(-1).token, 'second-token');
    }
  },
  async A03() {
    const {context, posts, reads, receipts, run, flush, response, visibleText, findButton} = board();
    context.frame.settingsActions.capabilities = [
      cap('lane/restart', 'lane', 'worker', {runId: 'run', attemptId: 'pane'}),
      cap('settings/set', 'setting', 'rework-limit'),
    ];
    const restart = run('newWorkRequest(frame.settingsActions.capabilities[0], {})');
    const interrupted = {requestId: restart.requestId, status: 'interrupted', result: 'The worker may have restarted.'};
    receipts.set(restart.requestId, interrupted);
    context.sessionStorage.setItem('marshal-board-setting-request', JSON.stringify(restart));
    context.sessionStorage.setItem('marshal-board-setting-request-submitted', restart.requestId);
    await run('recoverSetting()'); await flush();
    assert.equal(context.sessionStorage.getItem('marshal-board-setting-request-submitted'), null, 'interrupted receipt kept the lock');
    assert.match(visibleText(), /The worker may have restarted/);
    run('previewSetting(newSettingRequest(frame.settingsActions.capabilities[1], "3"))');
    await flush();
    assert.equal(posts.length, 1, 'another action could not preview');
    findButton('Confirm').click(); await flush();
    assert.equal(posts.length, 2, 'another action could not submit');
    assert.match(visibleText(), /The worker may have restarted/);
    findButton('Check previous outcome').click(); await flush();
    assert.equal(reads.at(-1), restart.requestId);
    assert.equal(posts.length, 2, 'checking the receipt replayed a request');
  },
  async finishedRunReceiptSurvivesFailedRead() {
    const {context, $, reads, response, flush, run} = board();
    const body = {requestId: 'next-goal', op: 'manual/goal', target: {kind: 'project'}};
    context.frame.top = {state: 'DONE'};
    context.sessionStorage.setItem('marshal-board-setting-request', JSON.stringify(body));
    context.sessionStorage.setItem('marshal-board-setting-request-submitted', body.requestId);
    let refreshed = 0;
    context.refresh = async () => { refreshed++; };
    await context.showSettingReceipt(body, {requestId: body.requestId, status: 'applying'});
    context.readReceipt = () => response(503);
    const firstPoll = context.poll;
    await firstPoll(); await flush();
    assert.notEqual(context.poll, firstPoll, 'a transient receipt failure stopped polling');
    context.readReceipt = () => response(200, {requestId: body.requestId, status: 'applied', result: 'Goal saved.'});
    await context.poll(); await flush();
    assert.equal(reads.length, 2);
    assert.equal($('feedback').textContent, 'Goal saved.');
    assert.equal(run('savedSetting()'), null);
    assert.equal(refreshed, 2, 'the final outcome did not refresh the frame');
  },
  async confirmationFadesAndErrorStays() {
    const {run, $} = await board();
    run('feedback("ok", "Goal saved.")');
    assert.equal($('feedback').hidden, false);
    run('fade()');
    assert.equal($('feedback').hidden, true, 'a confirmation stayed on the page');
    run('feedback("bad", "Could not save.")');
    assert.equal($('feedback').hidden, true);
    assert.equal($('command-failure').hidden, false);
    assert.equal($('command-failure').textContent, 'Could not save.', 'an error faded by itself');
    // A newer message replaces a confirmation that has not faded yet.
    run('feedback("ok", "One.")'); run('feedback("ok", "Two.")'); run('fade()');
    assert.equal($('feedback').hidden, true);
  },
  async matchingReceiptRemovesRecovery() {
    const {context, $} = board();
    const body = {requestId: 'merge-1', op: 'manual/merge', target: {kind: 'task'}};
    context.sessionStorage.setItem('marshal-board-setting-request', JSON.stringify(body));
    $('command-recovery').appendChild(context.document.createElement('button'));
    context.showSettingReceipt({...body, requestId: 'other'}, {status: 'applying'});
    assert.equal($('command-recovery').children.length, 1);
    context.showSettingReceipt(body, {status: 'applying'});
    assert.equal($('command-recovery').children.length, 0);
    assert.ok(context.sessionStorage.getItem('marshal-board-setting-request'));
  },
  // Browser storage keeps what a request is for, never the owner's words.
  async memoryDraftStaysInThePage() {
    const {context, run} = board();
    context.body = {requestId: 'req-1', op: 'memory/edit', target: {kind: 'memory', id: 'project'},
      payload: {key: 'MEM-1', memoryRevision: 7, memoryDigest: 'digest', title: 'Title', body: 'Text', reason: 'Why'}};
    run('rememberSetting(body)');
    const kept = JSON.parse(context.sessionStorage.getItem('marshal-board-setting-request'));
    assert.deepEqual(kept.payload, {key: 'MEM-1', memoryRevision: 7, memoryDigest: 'digest'});
    assert.equal(run('memDraft.payload.body'), 'Text');
  },
  async newPreviewDoesNotLookUpAnUnsentReceipt() {
    const {context, reads, posts} = board();
    context.frame.settingsActions.capabilities = [cap('manual/plan', 'goal', 'goal')];
    await context.previewSetting(context.newWorkRequest(context.frame.settingsActions.capabilities[0], {}));
    assert.equal(reads.length, 0);
    assert.equal(posts.length, 1);
    assert.equal(posts[0].preview, true);
  },
  async manualReview() {
    const {$, context} = board();
    const body = {requestId: 'manual-review', op: 'manual/architecture', target: {kind: 'run'}};
    const receipt = {code: 'manual-architecture-ready', link: 'legacy-review-link'};
    await context.showSettingReceipt(body, {...receipt, status: 'queued'});
    assert.equal(context.location.hash, '#console');
    await context.showSettingReceipt(body, {...receipt, status: 'applied'});
    assert.equal(context.location.hash, '#console/architecture');
    assert.equal($('run-confirm').firstChild, undefined);
  },
  // The server spends a token at the preview, so what is sent at once needs the next one.
  async onePressReadsTheNextToken() {
    for (const send of ['doNow(body, {})', 'sendCommandNow(body, {})', 'openAccepted(offered, {})']) {
      const {context, posts, run, response} = board();
      vm.runInContext(source.slice(source.indexOf('  function doNow('), source.indexOf('  // A preview that could not')), context);
      const offered = cap('team/architecture.open', 'team', 'architecture'), spent = new Set();
      let at = 0;
      context.refresh = async () => { context.frame.settingsActions.capabilities = [{...offered, token: 'token-' + ++at}]; };
      await context.refresh();
      context.offered = offered;
      context.body = {requestId: 'one-press', projectId: 'project', op: offered.op, target: offered.target, revision: 3, payload: {}};
      const answer = context.reply;
      context.reply = body => {
        if (spent.has(body.token)) return response(409, {text: 'This action token was already used.', code: 'not_started'});
        spent.add(body.token);
        return answer(body);
      };
      await run(send);
      assert.deepEqual(posts.map(p => !!p.preview), [true, false], send);
      assert.notEqual(posts[0].token, posts[1].token, send);
      assert.equal(posts[1].confirmation.digest, 'preview-digest', send);
    }
  },
};
(async () => {
  for (const name of process.argv[2] ? [process.argv[2]] : Object.keys(cases)) await cases[name]();
})().catch(error => { console.error(error); process.exitCode = 1; });
