'use strict';
// The Architecture section with a real review behind it. The test's server
// takes what the page sends; see console_architecture_review_test.go.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const test = require('node:test');
const read = path => fs.readFileSync(path, 'utf8');
const url = text => 'data:text/javascript;base64,' + Buffer.from(text).toString('base64');
const ready = Promise.all([import(url(read('page/console-architecture.js').replace('./console-architecture-review.js', url(read('page/console-architecture-review.js'))))),
  import(url(read('page/console-architecture-adapter.js')))]);
const input = JSON.parse(fs.readFileSync(0, 'utf8'));
// The adapter tests' own small page.
const adapterTest = read('testdata/console-architecture-adapter.cjs');
const Node = new Function('assert', adapterTest.slice(adapterTest.indexOf('class Node {'), adapterTest.indexOf('const label =')) + '\nreturn Node;')(assert);
const known = Node.prototype.querySelector;
Node.prototype.querySelector = function (selector) {
  if (!/^\.ca-talk-form /.test(selector)) return known.call(this, selector);
  return this.querySelectorAll('*').find(n => n.attrs.class === 'ca-talk-form')?.querySelectorAll('textarea')[0] || null;
};
const all = root => root.querySelectorAll('*');
const label = (root, name) => all(root).find(n => n.attrs['aria-label'] === name);
const until = async (what, why) => {
  for (let i = 0; i < 400; i++) {
    const got = await what();
    if (got) return got;
    await new Promise(r => setTimeout(r, 10));
  }
  assert.fail('never came: ' + why);
};
const ask = async (base, method, path, body) => {
  const r = await fetch(base + path, {method, headers: {Authorization: 'Bearer ' + input.token}, body: body && JSON.stringify(body)});
  return {ok: r.ok, code: r.status, d: await r.json()};
};

// Asks the Board itself where it passes the review on, else the review. With
// door false always the Board, which must not pass it on.
// Each has its own project: the map remembers where its reader stood.
let projects = 0;
async function page(opened, {door = true, readOnly = false, lose = 0} = {}) {
  const base = opened.review;
  const [component, adapter] = await ready;
  const nav = new Node('div'), map = new Node('div'), sent = [], reads = [], pressed = [];
  map.id = 'console-architecture';
  document.body.replaceChildren(nav, map);
  // As the page's own reader and sender do it.
  const board = async (method, path, body) => {
    const r = await fetch(opened.board + path, {method, headers: {Authorization: 'Bearer secret', Origin: opened.board, ...(body ? {'Content-Type': 'application/json'} : {})}, body: body && JSON.stringify(body)});
    return {ok: r.ok, code: r.status, d: await r.json().catch(() => ({})) || {}};
  };
  const controller = {
    open: {architecture() {}}, newSettingRequest() {}, previewSetting() {},
    review: {accept: event => pressed.push(event), unblock() {}},
    async get(path) {
      reads.push(path);
      if (path.includes('/builders') && lose-- > 0) throw Error('offline');
      if (opened.passes || !door) return board('GET', path);
      const at = new URL(path, 'http://board');
      if (at.pathname === '/api/architecture') return {ok: true, code: 204, d: {}};
      const state = await ask(base, 'GET', '/api/review');
      if (at.pathname === '/api/architecture/review') return {ok: true, code: 200, d: {key: opened.key, rules: [], state: state.d}};
      if (at.searchParams.get('key') !== opened.key) return {ok: false, code: 404, d: {error: 'No architecture review is open.'}};
      at.searchParams.delete('key');
      return ask(base, 'GET', '/api/' + at.pathname.split('/').at(-1) + at.search);
    },
    async reviewAct(path, body) {
      assert.equal(path, '/api/architecture/review/act?key=' + opened.key);
      sent.push(body);
      if (opened.passes) return board('POST', path, body);
      return ask(base, 'POST', '/api/review', body);
    }
  };
  const mounted = adapter.mountConsoleArchitecture({nav, map}, component, controller);
  const frame = {v: 1, top: {project: 'sample'}, act: {tokens: {}}, review: {key: opened.key, readOnly},
    settingsActions: {projectId: 'sample-' + ++projects, capabilities: [], console: {preference: {advanced: true}}}};
  mounted.update(frame, {advanced: true, current: 'architecture'});
  const press = (name, trusted = true) => {
    const node = label(map, name);
    assert.ok(node, 'no control ' + name + ' among ' + all(map).map(n => n.attrs['aria-label']).filter(Boolean).join(' | '));
    assert.ok(!node.disabled, name + ' is disabled');
    return node.onclick({currentTarget: node, isTrusted: trusted, stopPropagation() {}, preventDefault() {}});
  };
  const write = (name, text) => { const node = label(map, name); assert.ok(node, 'no field ' + name); node.value = text; node.oninput(); return node; };
  const server = async () => (await ask(base, 'GET', '/api/review')).d;
  await until(() => label(map, 'Accept revision 2') || readOnly && label(map, 'Select tasks') || !door && reads.length > 2, 'the review');
  return {map, press, write, sent, reads, pressed, server, mounted, controller, says: text => until(() => map.textContent.includes(text), text), has: name => until(() => label(map, name), name),
    accept: () => label(map, 'Accept revision 2')};
}

test('a request on a part: sent, answered, withdrawn, sent again, and an answer to a question', async () => {
  const p = await page(input.drafts[0]);
  p.press('Select tasks');
  await p.has('Comment on tasks');
  p.press('Comment on tasks');
  assert.ok(label(p.map, 'Ask for the change on tasks').disabled, 'nothing to send yet');
  p.write('Write to the Marshal about tasks', 'x'.repeat(5001));
  assert.ok(label(p.map, 'Send as a comment on tasks').disabled, 'too long to send');
  p.write('Write to the Marshal about tasks', 'wait for me');
  assert.ok(p.accept().disabled, 'words that were not sent hold the Accept back');
  p.press('Send as a comment on tasks');
  await p.has('Withdraw the request on tasks');
  assert.deepEqual(Object.keys(p.sent[0]).sort(), ['action', 'comment', 'digest', 'language', 'protocol_version', 'request_type', 'revision', 'target', 'ui_digest']);
  assert.ok(p.accept().disabled, 'a request that is read holds the Accept back');
  p.press('Withdraw the request on tasks');
  await p.has('Send the withdrawn request again');
  await until(async () => (await p.server()).comments[0].withdrawn, 'the withdrawal');
  await until(() => !p.accept().disabled, 'the Accept after the withdrawal');

  p.write('Write to the Marshal about tasks', 'unclear to you?');
  p.press('Ask for the change on tasks');
  await p.says('Which day?');
  p.write('Your answer about tasks', 'Every day.');
  p.press('Send the answer about tasks');
  await until(() => p.sent.length === 4 && !label(p.map, 'Your answer about tasks'), 'the answer');
  const [, , asked, answer] = p.sent, state = await p.server();
  assert.equal(answer.followup_to, state.comments.find(c => c.comment === asked.comment).id);
  assert.equal(answer.request_type, 'change');
  await until(() => !p.accept().disabled, 'the Accept after the answer');
  p.mounted.dispose?.();
});

test('a failed request keeps its words and goes again; a change that is drawn', async () => {
  const p = await page(input.drafts[1]);
  p.press('Select store');
  await p.has('Comment on store');
  p.press('Comment on store');
  p.write('Write to the Marshal about store', 'break it');
  p.press('Send as a comment on store');
  const again = await p.has('Send the request on store again');
  assert.ok(again && label(p.map, 'Write to the Marshal about store').value === 'break it');
  p.press('Send the request on store again');
  await until(async () => (await p.server()).comments[0].superseded_by, 'the retry');
  assert.equal(p.sent[1].action, 'retry');
  await p.has('Withdraw the request on store');
  await until(() => label(p.map, 'Send the request on store again'), 'the second failure');
  p.press('Withdraw the request on store');
  await until(() => !p.accept().disabled, 'the Accept');
  p.write('Write to the Marshal about store', 'draw it as one file');
  p.press('Ask for the change on store');
  await p.says('Save everything in one file.');
  await until(() => label(p.map, 'Accept revision 2') || label(p.map, 'Accept revision 3'), 'the new draft');
  p.mounted.dispose?.();
});

test('who builds a part, the design, the earlier revision, the code; the Accept sends what was seen', async () => {
  const p = await page(input.drafts[2]);
  p.press('Select tasks');
  await p.has('codex for tasks');
  assert.ok(label(p.map, 'opencode for tasks').disabled);
  p.press('codex for tasks');
  await until(() => label(p.map, 'codex for tasks')?.attrs['aria-checked'] === 'true', 'the builder');
  assert.deepEqual((await p.server()).builders, {tasks: 'codex'});
  p.press('Design');
  await p.says('Whose morning is it?');
  p.press('History');
  p.press('Revision 1');
  await p.has('Back to now');
  assert.ok(!label(p.map, 'Accept revision 2') || p.accept().disabled, 'an earlier revision is not accepted');
  assert.ok(!label(p.map, 'Select internal-reminders'), 'the new part was not there');
  p.press('Back to now');
  await p.has('Select internal-reminders');

  p.press('Select tasks');
  p.press('Draw tasks from its code');
  await p.has('Select due');
  assert.ok(p.accept().disabled, 'a drawing of the code is not what is accepted');
  p.press('Select due');
  p.press('Comment on due');
  p.write('Write to the Marshal about due', 'Why two files?');
  p.press('Send as a comment on due');
  await p.says('The answer.');
  assert.deepEqual(p.sent.at(-1).derived.items, [{path: 'internal/tasks/due'}]);
  assert.equal(p.sent.at(-1).target.id, 'tasks');
  p.press('Open the files of due');
  await p.has('Select parse.go');
  p.press('Back to the map');
  await p.has('Select internal-reminders');

  await until(() => !p.accept().disabled, 'the Accept');
  const before = p.sent.length;
  p.press('Accept revision 2', false);
  assert.equal(p.sent.length, before, 'only the owner\'s own press accepts');
  const state = await p.server(), design = (await ask(input.drafts[2].review, 'GET', '/api/design')).d.digest;
  p.press('Accept revision 2');
  await until(() => p.map.textContent.includes('Accepted'), 'the acceptance');
  assert.equal(p.sent.at(-1).action, 'approve');
  assert.equal(p.sent.at(-1).builders_digest, state.builders_digest);
  assert.equal(p.sent.at(-1).design_digest, design);
  assert.equal((await p.server()).approved, true);

  // An accepted draft is opened again only after the owner said so.
  p.press('Select store');
  await p.has('Comment on store');
  p.press('Comment on store');
  p.write('Write to the Marshal about store', 'keep a copy');
  p.press('Ask for the change on store');
  await p.has('Send and open the draft again');
  assert.equal((await p.server()).approved, true);
  p.press('Send and open the draft again');
  await until(async () => (await p.server()).comments.some(c => c.comment === 'keep a copy'), 'the request');
  await until(() => !!p.accept(), 'the draft again');
  assert.equal((await p.server()).approved, false);
  p.mounted.dispose?.();
});

test('a first read that is lost is asked again', async () => {
  const p = await page(input.drafts[4], {lose: 1});
  p.press('Select tasks');
  await p.has('Comment on tasks');
  assert.equal(label(p.map, 'Full review'), undefined);
  p.mounted.dispose?.();
});

test('a request on a connection, and one on a framed area with its answer', async () => {
  const p = await page(input.drafts[5]);
  p.press('tasks to store');
  await p.has('Comment on tasks → store');
  p.press('Comment on tasks → store');
  p.write('Write to the Marshal about tasks → store', 'why both ways?');
  p.press('Send as a comment on tasks → store');
  await p.says('The answer.');
  const [asked] = (await p.server()).comments;
  assert.deepEqual([asked.target.kind, asked.status], ['connection', 'answered']);
  p.mounted.dispose?.();

  const [component] = await ready, state = await p.server(), [name, layout] = Object.entries(state.layouts)[0];
  const desk = component.openReviewDesk({get: p.controller.get, post: p.controller.reviewAct, changed() {}});
  desk.follow({key: input.drafts[5].key}, true);
  await until(() => desk.door && desk.state, 'the review');
  const area = {target: {kind: 'area', diagram_id: name, layout_version: layout.version, rect: {x: 10, y: 10, width: layout.width / 2, height: layout.height / 2}}};
  desk.write(area, 'unclear to you?');
  assert.equal(await desk.submit(area, 'comment'), true, desk.draftOf(area).error);
  await until(() => desk.answerable(desk.latest(area)), 'the question about the area');
  desk.write(area, 'All of it.');
  assert.equal(await desk.submit(area, 'comment'), true, desk.draftOf(area).error);
  await until(() => desk.latest(area).status === 'answered', 'the answer about the area');
  assert.equal(p.sent.at(-1).followup_to, desk.threadOf(area)[0].id);
  assert.deepEqual(desk.threadOf(area).map(c => c.target.kind), ['area', 'area']);
  desk.dispose();
});

test('without the Board passing it on the old way stays', {skip: input.drafts[3].passes && 'this Board passes it on'}, async () => {
  const p = await page(input.drafts[3], {door: false});
  await p.has('Full review');
  p.press('Select tasks');
  for (const name of ['Comment on tasks', 'codex for tasks', 'Draw tasks from its code', 'Design']) assert.equal(label(p.map, name), undefined, name);
  assert.equal(p.sent.length, 0);
  p.mounted.dispose?.();
});

test('the accepted architecture is read, never asked or accepted', async () => {
  const p = await page(input.readOnly, {readOnly: true});
  await until(() => label(p.map, 'Design'), 'the design');
  p.press('Design');
  await p.says('Whose morning is it?');
  p.press('Select tasks');
  await p.has('Draw tasks from its code');
  assert.equal(label(p.map, 'Comment on tasks'), undefined);
  assert.equal(p.accept(), undefined);
  for (const n of all(p.map).filter(n => n.attrs.role === 'radio')) assert.ok(n.disabled || n.attrs['aria-checked'] === 'true');
  p.mounted.dispose?.();
});
