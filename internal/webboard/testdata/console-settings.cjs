const assert = require('node:assert/strict');
const vm = require('node:vm');
const fs = require('node:fs');
const source = fs.readFileSync('page/console-settings.js', 'utf8');
const css = fs.readFileSync('page/console-settings.css', 'utf8');
const catalogue = process.argv.includes('--catalogue');
const fixture = catalogue ? JSON.parse(fs.readFileSync(0, 'utf8')) : {
  console: {revision: 4, preference: {version: 1, advanced: true,
    layout: [{id: 'time', enabled: true}, {id: 'mode', enabled: false}]}},
  timeout: {key: 'manual-build-minutes', value: '30', scope: 'project', source: 'project'},
  reason: 'manual-build-minutes needs a number of minutes from 1 to 1440 (24 hours), or default'
};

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

const root = new Element('main');
const find = id => root.all().find(x => x.dataset.focus === id);
const key = (node, key) => node.onkeydown({key, preventDefault() {}, stopPropagation() {}});
const flush = () => new Promise(resolve => setImmediate(resolve));
const settle = () => new Promise(resolve => setTimeout(resolve, 80));
const cap = (id, values) => ({op: 'settings/set', target: {kind: 'setting', id},
  revision: 9, values, token: 'opaque-authority'});
const claude = 'fixture-permission';
const frame = {
  settings: {rows: [fixture.timeout,
    {key: 'policy', value: 'required', source: 'edition policy', scope: 'build', lockedReason: 'Fixed policy'},
    {key: claude, value: 'on', ownerOnly: true, scope: 'user'},
    {key: 'jobs', value: '1', source: 'project', scope: 'project'}]},
  settingsActions: {projectId: 'project', console: fixture.console, capabilities: [
    cap('console-display'), cap('manual-build-minutes'), cap('policy'), cap(claude, ['on', 'off']),
    cap('jobs', ['1', '2']), {op: 'memory/edit', target: {kind: 'memory', id: 'project'}}
  ]}
};

// Follow the actual hash links into the retained controller. Opening the
// form and previewing it must never invoke its separate Submit handler.
async function retainedPages() {
  const app = fs.readFileSync('page/app.js', 'utf8');
  const part = (from, to) => {
    const start = app.indexOf(from), end = app.indexOf(to, start);
    assert.ok(start >= 0 && end > start);
    return app.slice(start, end);
  };
  const fields = new Map(), posts = [];
  function field(id) {
    if (!fields.has(id)) fields.set(id, {value: '', addEventListener() {}, focus() {}, scrollIntoView() {}});
    return fields.get(id);
  }
  const context = vm.createContext({
    location: {}, sections: ['memory', 'settings'], $: field, auth: () => ({}),
    show: (id, on) => { field(id).hidden = !on; },
    setText: (id, text) => { field(id).textContent = text; },
    clear: node => node, evGet: async () => ({ok: true, d: {results: []}}),
    setTimeout: callback => callback(),
    boardFetch: async path => {
      posts.push(path);
      return {ok: true, json: async () => ({token: 'opaque-preview', text: 'Scrubbed preview', body: 'Summary'})};
    }
  });
  vm.runInContext(part('  function readRoute()', '  function applyRoute(') +
    part('  var problemState =', '  window.addEventListener("hashchange", problemRoute)'), context);
  context.location.hash = find('#memory').href;
  assert.equal(context.readRoute().name, 'memory');
  context.location.hash = find('#settings/report').href;
  assert.equal(context.readRoute().name, 'settings');
  context.problemRoute();
  assert.equal(field('problem-submit').hidden, true);
  assert.equal(posts.length, 0);
  field('problem-summary').value = 'Summary';
  field('problem-preview').onclick();
  await flush();
  assert.equal(field('problem-text').textContent, 'Scrubbed preview');
  assert.deepEqual(posts, ['/api/report/preview']);
  context.location.hash = find('#settings').href;
  assert.equal(context.readRoute().name, 'settings');
}

// The Claude switch, the pin and a value changed outside Marshal.
async function ownerActions(mount) {
  const sent = [];
  const page = mount(root, {submit: async (action, value) => { sent.push([action.target.id, value]); return {status: 'applied'}; }});
  const show = (source, key = 'jobs') => page.update({settings: {rows: [
    {key, value: '1', source}, {key: 'read-claude-limits', value: 'on', source: 'user default', ownerOnly: true}]},
    settingsActions: {projectId: 'project', capabilities: [cap(key, ['1', '2']), cap('read-claude-limits', ['on', 'off']),
      cap('setting-pin', ['jobs', 'marshal-choice'])]}});
  show('project');
  assert.doesNotMatch(root.textContent, /outside Marshal/i);
  find('pin').onclick();
  await flush();
  find('option-0').onclick(); // The value in use: nothing to send.
  show('changed outside Marshal; set it again to confirm it · pinned: you set this value');
  assert.ok(!find('pin'));
  assert.match(find('row-jobs').textContent, /Changed outside Marshal/);
  assert.match(root.querySelector('.cs-detail').textContent, /Changed outside Marshal; set it again to confirm it\./);
  find('option-0').onclick();
  await flush();
  show('saved', 'marshal-choice');
  find('row-marshal-choice').onclick();
  show('saved · model: pinned: you set this value', 'marshal-choice');
  assert.ok(find('pin'), 'the effort is not pinned yet');
  show('saved · model: pinned: you set this value · effort: pinned: you set this value', 'marshal-choice');
  assert.ok(!find('pin'));
  find('row-read-claude-limits').onclick();
  assert.match(root.querySelector('.cs-detail').textContent, /sign-in token only to show limits/);
  find('option-1').onclick();
  await flush();
  assert.deepEqual(sent, [['setting-pin', 'jobs'], ['jobs', '1'], ['read-claude-limits', 'off']]);
  page.destroy();
}

async function run() {
  const {mountConsoleSettings} = await import('data:text/javascript;base64,' + Buffer.from(source).toString('base64'));
  const calls = [];
  const ui = mountConsoleSettings(root, {
    claudeLimitsKey: claude,
    evidence: row => row.key === 'reading' ? {reason: 'Waiting for a reading.'} :
      row.key === 'jobs' ? {pick: '2', overridden: true, restoreValue: '',
      reason: 'Two slots available.', age: '1 minute ago', previews: {'2': 'Two parallel jobs'}} : null,
    submit: async (action, value, project) => {
      calls.push({action, value, project});
      if (value === '0') return {status: 'refused', result: fixture.reason};
      if (value === 'bad') throw new Error('Refused ?token=private-marker');
      return {status: 'applied', result: 'Saved'};
    }
  });
  ui.update(frame);
  assert.deepEqual(root.all().filter(x => x.tag === 'a').map(x => x.href), ['#memory', '#settings/report', '#settings']);
  // Backdrop stands last and the linked pages stand under the list.
  assert.equal(root.all().filter(x => x.dataset.focus?.startsWith('row-')).at(-1), find('row-console-display'));
  assert.ok(root.all().indexOf(find('#memory')) > root.all().indexOf(root.querySelector('.cs-detail')));
  find('row-console-display').onclick();
  await retainedPages();
  assert.equal(calls.length, 0);
  assert.doesNotMatch(root.textContent, /opaque-authority|memory\/edit/);
  assert.equal(find('option-0').attrs['aria-checked'], 'true');
  assert.match(find('option-0').textContent, /Marshal’s pick/);
  assert.equal(find('option-0').tabIndex, 0);
  assert.equal(find('option-1').tabIndex, -1);
  find('option-1').onpointerenter({pointerType: 'touch'});
  await settle();
  assert.equal(root.querySelector('.cs-preview').textContent, '');
  key(find('option-0'), 'ArrowRight');
  assert.equal(doc.activeElement, find('option-1'));
  await settle();
  assert.match(root.querySelector('.cs-preview').textContent, /Plain background/);
  key(doc.activeElement, 'Escape');
  assert.equal(root.querySelector('.cs-preview').textContent, '');
  assert.equal(calls.length, 0);
  const original = JSON.stringify(fixture.console.preference);
  find('option-1').onclick();
  find('option-1').onclick();
  await flush();
  assert.equal(calls.length, 1);
  const edit = calls[0];
  assert.equal(edit.action, frame.settingsActions.capabilities[0]);
  assert.equal(edit.project, 'project');
  assert.equal(JSON.stringify(fixture.console.preference), original);
  const saved = JSON.parse(edit.value);
  assert.deepEqual(saved, {revision: fixture.console.revision, preference: {...fixture.console.preference, hideDots: true}});
  frame.settingsActions.console = {...saved, revision: saved.revision + 1};
  ui.update(frame);
  assert.equal(doc.activeElement, find('option-1'));
  assert.equal(find('option-1').attrs['aria-checked'], 'true');
  find('option-0').onclick();
  await flush();
  assert.deepEqual(JSON.parse(calls.at(-1).value), {revision: saved.revision + 1,
    preference: {...fixture.console.preference, hideDots: false}});

  find('row-policy').onclick();
  assert.match(root.textContent, /edition policy.*build.*Locked · Fixed policy/);
  assert.ok(!find('option-0') && !find('value'));
  find('row-jobs').onclick();
  assert.match(root.textContent, /You chose 1.*Two slots available.*1 minute ago.*Two parallel jobs/);
  find('option-1').onclick();
  await flush();
  assert.equal(calls.at(-1).value, '');
  find('row-' + claude).onclick();
  assert.match(root.textContent, /Claude sign-in token only to show limits.*read-only/);
  find('option-1').onclick();
  await flush();
  assert.equal(calls.at(-1).action.target.id, claude);
  assert.equal(calls.at(-1).value, 'off');

  // The previous digit-only browser rule rejected 15m and allowed 0.
  // Both must reach the controller unchanged. Go supplies the actual verdicts.
  const oldDigits = /^\d+$/;
  assert.equal(oldDigits.test('15m'), false);
  assert.equal(oldDigits.test('0'), true);
  find('row-manual-build-minutes').onclick();
  async function apply(value) {
    const field = find('value');
    assert.equal(field.type, 'text');
    field.value = value;
    field.oninput();
    root.all().find(x => x.tag === 'form').onsubmit({preventDefault() {}});
    await flush();
    assert.equal(calls.at(-1).value, value);
    return root.querySelector('[role="status"]').textContent;
  }
  assert.equal(await apply('15m'), 'Saved');
  assert.equal(await apply('0'), fixture.reason);
  const input = find('value');
  const rotated = {...frame.settingsActions.capabilities[1], token: 'rotated'};
  frame.settingsActions.capabilities[1] = rotated;
  ui.update(frame);
  assert.equal(find('value'), input);
  assert.equal(find('value').value, '0');
  assert.equal(await apply('bad'), 'Refused [hidden]');
  assert.equal(calls.at(-1).action, rotated);
  assert.ok(!root.textContent.includes('private-marker'));
  const count = calls.length;
  frame.settingsActions.capabilities[1].revision++;
  ui.update(frame);
  assert.ok(find('reload') && !find('apply'));
  assert.equal(calls.length, count);
  frame.settingsActions = {};
  frame.settings.rows = [fixture.timeout];
  ui.update(frame);
  assert.ok(!find('value') && !find('row-console-display') && !find('row-' + claude));
  // Check the list before opening any of the affected settings.
  const availability = catalogue ? fixture.availability : [
    {key: 'worker-stall-minutes', lockedReason: 'Not used in this edition.'},
    {key: 'failover-order', value: 'not available', lockedReason: 'Not configurable in this edition.'},
    {key: 'infra-failover-streak', effective: 'not available', lockedReason: 'Not available in this edition.'},
    {key: 'infra-cooldown-seconds', value: 'not available', lockedReason: 'Not available in this edition.'}
  ];
  const rows = [...availability,
    {key: 'reading', value: 'Unknown'},
    {key: 'missing', help: 'General instructions'},
    {key: 'unexplained', value: 'not available'},
    {key: 'redacted', effective: 'Unknown', lockedReason: 'Missing ?token=private-marker'},
    {key: 'zero', value: 0, effective: '15'},
    {key: 'effective-zero', value: '', effective: 0, next: '0'},
    {key: 'string-zero', value: '0', lockedReason: 'Fixed'}];
  ui.update({settings: {rows}, settingsActions: {capabilities: [cap('missing'), cap('redacted')]}});
  const reason = id => find('row-' + id).querySelector('.cs-reason')?.textContent;
  const value = id => find('row-' + id).children.find(child => child.tag === 'code').textContent;
  for (const id of ['worker-stall-minutes', 'failover-order', 'infra-failover-streak', 'infra-cooldown-seconds']) {
    const row = availability.find(row => row.key === id);
    assert.ok(row, id);
    if (row.lockedReason) {
      assert.equal(value(id), id === 'worker-stall-minutes' ? 'Unknown' : 'not available');
      assert.equal(reason(id), row.lockedReason);
    } else {
      assert.equal(value(id), row.value || row.effective);
      assert.equal(reason(id), undefined);
    }
  }
  assert.equal(reason('reading'), 'Waiting for a reading.');
  assert.equal(reason('missing'), 'No value reported.');
  assert.equal(reason('unexplained'), 'No reason provided.');
  assert.equal(reason('redacted'), 'Missing [hidden]');
  for (const id of ['zero', 'effective-zero', 'string-zero']) {
    assert.equal(value(id), '0');
    assert.equal(reason(id), undefined);
  }
  find('row-effective-zero').onclick();
  assert.match(root.querySelector('.cs-detail').textContent, /Current choice · 0.*Effective · 0 \/ Next · 0/);
  find('row-redacted').onclick();
  assert.equal(find('row-redacted').attrs['aria-pressed'], 'true');
  assert.ok(!find('value'));
  assert.doesNotMatch(root.textContent, /private-marker|opaque-authority/);
  find('row-missing').onclick();
  assert.ok(find('value'));
  assert.equal(calls.length, count);
  assert.match(css, /\.cs-nav \.cs-reason\s*\{[^}]*white-space: normal;[^}]*overflow-wrap: anywhere;/);
  assert.doesNotMatch(source, /fetch\(|localStorage|sessionStorage|innerHTML|\/api\/report|validSettingText/);
  assert.match(css, /#0b0d11[\s\S]*#41b8ee/);
  assert.match(css, /data-theme="light"[\s\S]*#f5f6f8[\s\S]*#09608f/);
  assert.match(css, /@media \(max-width: 760px\)[\s\S]*grid-template-columns: minmax\(0, 1fr\)/);
  for (const rule of ['min-height: 44px', ':focus-visible', 'border-radius: 6px',
    'border-radius: 4px', '-apple-system', 'ui-monospace']) assert.ok(css.includes(rule));
  assert.doesNotMatch(css, /url\(|@import|@font-face/);
  ui.destroy();
  assert.equal(root.children.length, 0);
  await ownerActions(mountConsoleSettings);
  if (catalogue) process.stdout.write(edit.value);
}

run().catch(error => { console.error(error.message); process.exitCode = 1; });
