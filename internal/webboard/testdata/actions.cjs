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
  const composer = $('composer');
  composer.appendChild(new Element('textarea', 'say-text'));
  composer.appendChild(new Element('button', 'say-send'));
  const toolbar = $('controls');
  $('drawer').hidden = true;
  $('drawer').appendChild(new Element('div', 'work-confirm'));
  for (const id of ['command-receipts', 'command-recovery', 'run-confirm', 'team-confirm', 'settings-confirm']) $(id);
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
    changed: () => true, asksOwner: () => false, renderPlanPreview: () => {},
    cap: value => value.charAt(0).toUpperCase() + value.slice(1),

    sigs: {}, location: {hash: '#home'}, route: {name: 'home', task: ''}, clearTimeout: () => {},
    setTimeout: (fn, ms) => { if (ms === 4000) context.fade = fn; else context.poll = fn; },
  });
  const slices = [
    ['  function el(', '  function toneClass('],
    ['  var conversation, ', '  // sayFromConsole'],
    ['  var terminalOnly', '  // renderEdit'],
    ['  function reviewTaskCapability(', '  function modelChoiceNotice('],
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
  return {context, $, posts, reads, receipts, run, flush, response, visibleText, findButton, toolbar, composer};
}

const cap = (op, kind, id, fields = {}) => ({op, target: {kind, id}, revision: 3, token: op + '-token', ...fields});

const cases = {
  async nextDetails() {
    const {context, $, posts, run} = board();
    context.frame.decision = {kind: 'next', summary: 'Run done', choices: [
      {id: 'next.details', key: 'd', label: 'view work', local: true},
    ]};
    run('renderButtons(frame)');
    await $('primary').click();
    assert.equal(context.location.hash, '#work');
    assert.equal(posts.length, 0);
  },

  async B01() {
    for (const field of ['card', 'revision', 'digest']) {
      for (const duringRequest of [true, false]) {
        const {context, run, $, posts, response} = board();
        const {frame} = context;
        frame.act.tokens['choice:plan.approve/'] = 'approve-token';
        frame.decision = {kind: 'plan', revision: 'rev-1', plan: {digest: 'digest-1'}, summary: 'A plan',
          choices: [{id: 'plan.approve', label: 'Approve'}], nodes: [], lines: []};
        context.render = f => run('renderCard(frame)');
        context.reply = async () => {
          if (duringRequest) change();
          return response(200, {status: 'done', confirm: {label: 'Send the reply', prompt: 'Send this reply?'}});
        };
        function change() {
          if (field === 'card') frame.act.card = 'card-2';
          if (field === 'revision') frame.decision.revision = 'rev-2';
          if (field === 'digest') frame.decision.plan.digest = 'digest-2';
          context.render(frame);
        }
        await run('decide(frame.decision.choices[0])');
        if (!duringRequest) {
          const confirm = $('primary');
          change();
          await confirm.click();
        }
        assert.equal(run('confirmStep'), null, `${field} change kept the old prompt`);
        assert.equal(posts.filter(p => p.action === 'decide').length, 1, `${field} change allowed a second decision`);
        assert.equal(posts.at(-1).action, 'report-card-refusal');
        await new Promise(resolve => setImmediate(resolve));
        assert.match($('command-failure').textContent, /choose.*again/i);
      }
    }
    const {context, run, $, posts, response, visibleText} = board();
    context.frame.act.tokens['choice:plan.approve/'] = 'old-token';
    context.frame.decision = {kind: 'plan', revision: 'rev-1', plan: {digest: 'digest-1'}, summary: 'A plan',
      choices: [{id: 'plan.approve', label: 'Approve'}], nodes: [], lines: []};
    context.render = () => run('renderCard(frame)');
    context.reply = () => response(200, posts.length === 1 ?
      {status: 'done', confirm: {label: 'Send the reply', prompt: 'Send this reply?'}} : {status: 'done'});
    await run('decide(frame.decision.choices[0])');
    assert.match(visibleText($('card-confirm-prompt')), /Send this reply\?/);
    context.frame.act.tokens['choice:plan.approve/'] = 'fresh-token';
    await $('primary').click();
    assert.deepEqual(posts[1], {...posts[0], token: 'fresh-token', confirmed: true, text: ''});
  },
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
  async A05() {
    const {context, $, run, flush, visibleText, findButton, toolbar, posts} = board();
    context.route = {name: 'work', task: ''};
    $('drawer').hidden = false;
    context.frame.tasks.push({id: 'export', title: 'Export data'});
    context.frame.settingsActions.capabilities = [cap('task/retry', 'task', 'export', {runId: 'run', attemptId: 'export-attempt'})];
    context.renderWorkControls(context.frame, 'export', toolbar);
    toolbar.firstChild.firstChild.onclick();
    await flush();
    assert.match(visibleText(), /Retry task export in a fresh session\?/);
    const confirm = findButton('Confirm', toolbar);
    assert.ok(confirm, 'Retry failed to show the confirmation in the task drawer');
    context.refresh = async () => { context.frame.settingsActions.capabilities[0].attemptId = 'new-attempt'; };
    await confirm.click();
    assert.equal(posts.length, 1, 'an old preview submitted after the attempt changed');
    assert.equal(findButton('Confirm'), undefined);
    assert.equal(context.sessionStorage.getItem('marshal-board-setting-request-submitted'), null);
  },
  async B03() {
    for (const typed of [false, true]) {
      const {$, context, run, flush, response} = board();
      let reply;
      context.reply = () => new Promise(resolve => { reply = resolve; });
      $('say-text').value = '  Send this  ';
      run('send()');
      if (typed) $('say-text').value = 'Next message';
      reply(response(200, {status: 'sent'}));
      await flush();
      assert.equal($('say-text').value, typed ? 'Next message' : '');
    }
  },
  async C03() {
    for (const typed of [false, true]) {
      const {$, context, composer, posts, receipts, run, flush, response, visibleText, findButton} = board();
      $('say-scope').value = 'run/chat.send';
      context.frame.settingsActions.capabilities = [cap('run/chat.send', 'run', 'run', {runId: 'run', attemptId: 'chat'})];
      $('say-text').value = '  <b>Send this</b>  ';
      run('send()'); await flush();
      assert.match(visibleText(composer), /Send this message to the Marshal\?/);
      assert.match(visibleText(composer), /<b>Send this<\/b>/);
      assert.doesNotMatch(visibleText(), /run\/chat\.send|\{"text"/);
      findButton('Cancel', composer).click();
      assert.equal(posts.length, 1, 'cancel sent a message');
      assert.equal($('say-text').value, '  <b>Send this</b>  ');
      assert.equal(findButton('Confirm', composer), undefined, 'cancel left the confirmation open');
      run('send()'); await flush();
      context.reply = body => response(200, {requestId: body.requestId, status: 'queued'});
      findButton('Confirm', composer).click(); await flush();
      assert.equal($('say-text').value, '  <b>Send this</b>  ', 'queued is not yet sent');
      const sent = posts.at(-1);
      assert.equal(sent.payload.text, '<b>Send this</b>');
      if (typed) $('say-text').value = 'Next message';
      receipts.set(sent.requestId, {requestId: sent.requestId, status: 'applied', result: 'Sent'});
      context.poll(); await flush();
      assert.equal($('say-text').value, typed ? 'Next message' : '');
    }
  },
  async C04() {
    for (const scope of ['run/chat.send', 'run/plan.comment']) {
      const {$, context, run, flush, posts} = board();
      context.frame.settingsActions.capabilities = [cap(scope, 'run', 'run', {runId: 'run', attemptId: 'context'})];
      $('say-scope').value = scope;
      $('say-text').value = '/goal cancel confirm';
      run('send()'); await flush();
      assert.equal(posts.length, 1);
      if (scope === 'run/chat.send') {
        assert.equal(posts[0].action, 'say');
        assert.equal(posts[0].text, '/goal cancel confirm');
      } else {
        assert.equal(posts[0].op, 'run/plan.comment');
        assert.equal(posts[0].payload.text, '/goal cancel confirm');
        assert.equal(posts[0].preview, true);
      }
    }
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
  async newPreviewDoesNotLookUpAnUnsentReceipt() {
    const {context, reads, posts} = board();
    context.frame.settingsActions.capabilities = [cap('manual/plan', 'goal', 'goal')];
    await context.previewSetting(context.newWorkRequest(context.frame.settingsActions.capabilities[0], {}));
    assert.equal(reads.length, 0);
    assert.equal(posts.length, 1);
    assert.equal(posts[0].preview, true);
  },
  async stoppedReviewIsOfferedAgain() {
    const {context, posts, flush, visibleText, findButton, toolbar} = board();
    const task = {id: 'order-1', reviewWait: {description: 'review stopped: Marshal was closed while it ran', runId: 'run', again: true}};
    context.renderReviewWaitActions(context.frame, task, toolbar);
    assert.match(visibleText(toolbar), /Review it again: \/marshal review order-1/);
    assert.doesNotMatch(visibleText(toolbar), /provider/);
    toolbar.children.slice().forEach(child => child.remove());
    context.frame.settingsActions.capabilities = [
      cap('manual/review', 'run', 'run', {runId: 'run', attemptId: 'order-2', taskId: 'order-2'}),
      cap('manual/review', 'run', 'run', {runId: 'run', attemptId: 'order-1', taskId: 'order-1'}),
    ];
    context.renderReviewWaitActions(context.frame, task, toolbar);
    findButton('Review again', toolbar).click(); await flush();
    assert.equal(posts.length, 1);
    assert.equal(posts[0].op, 'manual/review');
    assert.equal(posts[0].attemptId, 'order-1');
    // A provider that could not take the review keeps its own answer.
    toolbar.children.slice().forEach(child => child.remove());
    context.renderReviewWaitActions(context.frame, {id: 'order-1', reviewWait: {runId: 'run'}}, toolbar);
    assert.match(visibleText(toolbar), /No other enabled review provider has room/);
  },
  async manualReview() {
    const {$, context} = board();
    const body = {requestId: 'manual-review', op: 'manual/architecture', target: {kind: 'run'}};
    const receipt = {code: 'manual-architecture-ready', link: 'legacy-review-link'};
    await context.showSettingReceipt(body, {...receipt, status: 'queued'});
    assert.equal(context.location.hash, '#home');
    await context.showSettingReceipt(body, {...receipt, status: 'applied'});
    assert.equal(context.location.hash, '#architecture');
    assert.equal($('run-confirm').firstChild, undefined);
  },
  // The server spends a token at the preview, so what is sent at once needs the next one.
  async onePressReadsTheNextToken() {
    for (const send of ['doNow(body, {})', 'sendCommandNow(body, {})', 'openAccepted(offered, {})']) {
      const {context, posts, run, response} = board();
      vm.runInContext(source.slice(source.indexOf('  function doNow('), source.indexOf('  function previewTask(')), context);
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
