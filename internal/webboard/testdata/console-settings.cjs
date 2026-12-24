const assert = require('node:assert/strict');
const vm = require('node:vm');
const fs = require('node:fs');
const source = fs.readFileSync('page/console-settings.js', 'utf8').replace(/^import .*$/m, () => fs.readFileSync('page/console-engines.js', 'utf8').replace(/^export /gm, ''));
const css = fs.readFileSync('page/console-settings.css', 'utf8');
const catalogue = process.argv.includes('--catalogue');
const fixture = catalogue ? JSON.parse(fs.readFileSync(0, 'utf8')) : {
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
    this.style = {};
    this.children = [];
    this.text = '';
  }
  appendChild(node) { this.children.push(node); }
  replaceChildren() { this.children = []; }
  setAttribute(key, value) { this.attrs[key] = value; }
  getAttribute(key) { return this.attrs[key] ?? null; }
  get textContent() { return this.text + this.children.map(x => x.textContent).join(''); }
  set textContent(value) { this.text = value; this.replaceChildren(); }
  all() { return this.children.flatMap(x => [x, ...x.all()]); }
  contains(node) { return node === this || this.all().includes(node); }
  querySelectorAll(sel) {
    return this.all().filter(x => sel === '[data-focus]' ? x.dataset.focus :
      sel === '[role="status"]' ? x.attrs.role === 'status' : x.className === sel.slice(1));
  }
  querySelector(sel) { return this.querySelectorAll(sel)[0]; }
  focus() { doc.activeElement = this; this.onfocus?.(); }
}

const root = new Element('main');
const find = id => root.all().find(x => x.dataset.focus === id);
const cell = id => root.all().find(x => x.dataset.key === id);
const inside = (id, cls) => cell(id).all().find(x => x.className === cls);
const choice = (id, name) => cell(id).all().find(x => x.attrs.role === 'radio' && x.textContent.startsWith(name));
const checked = id => cell(id).all().filter(x => x.attrs.role === 'radio' && x.attrs['aria-checked'] === 'true').map(x => x.textContent).join();
const status = () => root.querySelector('[role="status"]').textContent;
const key = (node, key) => node.onkeydown({key, preventDefault() {}, stopPropagation() {}});
const flush = () => new Promise(resolve => setImmediate(resolve));
const cap = (id, values) => ({op: 'settings/set', target: {kind: 'setting', id},
  revision: 9, values, token: 'opaque-authority'});
const claude = 'fixture-permission';
const frame = {
  settings: {rows: [fixture.timeout,
    {key: 'policy', value: 'required', source: 'edition policy', scope: 'build', lockedReason: 'Fixed policy'},
    {key: claude, value: 'on', ownerOnly: true, scope: 'user'},
    {key: 'review-provider', value: 'codex', scope: 'project', source: 'project'},
    {key: 'work-mode', value: 'manual', scope: 'project'},
    {key: 'jobs', value: '1', source: 'project', scope: 'project'}]},
  settingsActions: {projectId: 'project', capabilities: [
    cap('manual-build-minutes'), cap('policy'), cap(claude, ['on', 'off']), cap('review-provider', ['any', 'claude', 'codex']),
    cap('work-mode', ['auto', 'manual']), cap('jobs', ['1', '2']), {op: 'memory/edit', target: {kind: 'memory', id: 'project'}}
  ]}
};
const setRow = (id, value) => { frame.settings.rows = frame.settings.rows.map(r => r.key === id ? {...r, value} : r); };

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
  find('row-jobs').onclick();
  find('jobs:pin').onclick();
  await flush();
  choice('jobs', '1').onclick(); // The value in use: nothing to send.
  await flush();
  show('changed outside Marshal; set it again to confirm it · pinned: you set this value');
  assert.ok(!find('jobs:pin'));
  assert.match(inside('jobs', 'cs-note').textContent, /Changed outside Marshal\. Press the value to keep it\./);
  choice('jobs', '1').onclick();
  await flush();
  show('saved', 'marshal-choice');
  find('row-marshal-choice').onclick();
  show('saved · model: pinned: you set this value', 'marshal-choice');
  assert.ok(find('marshal-choice:pin'), 'the effort is not pinned yet');
  show('saved · model: pinned: you set this value · effort: pinned: you set this value', 'marshal-choice');
  assert.ok(!find('marshal-choice:pin'));
  assert.match(cell('read-claude-limits').textContent, /sign-in token only to show limits/);
  find('read-claude-limits:switch').onclick();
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
      reason: 'Two slots available.', age: '1 minute ago'} : null,
    submit: async (action, value, project) => {
      calls.push({action, value, project});
      if (value === '0') return {status: 'refused', result: fixture.reason};
      if (value === 'bad') throw new Error('Refused ?token=private-marker');
      return {status: 'applied', result: 'Saved'};
    }
  });
  ui.update(frame);

  // No way out to a page with the old look. The chosen few stand open, the
  // rest waits behind "More settings".
  assert.deepEqual(root.all().filter(x => x.tag === 'a'), []);
  assert.ok(root.querySelector('.cs-few').contains(cell('review-provider')));
  assert.ok(root.querySelector('.cs-rest').contains(cell('jobs')) && root.querySelector('.cs-rest').hidden);
  assert.match(find('more').textContent, /^More settings\d+$/);
  find('more').onclick();
  assert.equal(root.querySelector('.cs-rest').hidden, false);
  assert.doesNotMatch(root.textContent, /opaque-authority|memory\/edit/);

  // The arrows only move along the choices; a press sends, once.
  assert.equal(checked('review-provider'), 'XCodex');
  const last = find('review-provider:option-2'), first = find('review-provider:option-0');
  assert.equal(last.tabIndex, 0);
  assert.equal(first.tabIndex, -1);
  key(last, 'ArrowRight');
  assert.equal(doc.activeElement, first);
  assert.equal(calls.length, 0);
  first.onclick();
  first.onclick();
  await flush();
  assert.equal(calls.length, 1);
  assert.equal(calls[0].action, frame.settingsActions.capabilities[3]);
  assert.deepEqual([calls[0].value, calls[0].project], ['any', 'project']);
  setRow('review-provider', 'any');
  ui.update(frame);
  assert.equal(find('review-provider:option-0'), first, 'the pressed button was drawn anew');
  assert.equal(checked('review-provider'), 'Any');
  // Undo sends what was there before.
  find('review-provider:undo').onclick();
  await flush();
  assert.equal(calls.at(-1).value, 'codex');

  // Auto is drawn and says it is not there yet.
  const count = calls.length;
  find('work-mode:option-0').onclick();
  await flush();
  assert.match(status(), /Auto is locked in this version/);
  assert.equal(calls.length, count);

  find('row-policy').onclick();
  assert.match(cell('policy').textContent, /Locked · Fixed policy.*edition policy.*this build/);
  assert.ok(!cell('policy').all().some(x => /:(option|value|switch)/.test(x.dataset.focus)));
  find('row-jobs').onclick();
  assert.equal(find('row-policy').attrs['aria-expanded'], 'false');
  assert.match(cell('jobs').textContent, /Two slots available\..*1 minute ago/);
  assert.equal(choice('jobs', '2').title, 'Marshal’s pick');
  assert.doesNotMatch(cell('jobs').textContent, /Marshal’s pick|Marshal would choose/);
  assert.equal(checked('jobs'), '1');
  choice('jobs', '2').onclick();
  await flush();
  assert.equal(calls.at(-1).value, '');
  assert.match(cell(claude).textContent, /Claude sign-in token only to show limits.*read-only/);
  assert.equal(find(claude + ':switch').attrs['aria-checked'], 'true');
  find(claude + ':switch').onclick();
  await flush();
  assert.equal(calls.at(-1).action.target.id, claude);
  assert.equal(calls.at(-1).value, 'off');

  // The page has no rule for a written value: 15m and 0 reach the controller
  // unchanged. Go supplies the actual verdicts.
  const minutes = 'manual-build-minutes';
  find('row-' + minutes).onclick();
  async function apply(value) {
    const field = find(minutes + ':value');
    assert.equal(field.type, 'text');
    field.value = value;
    field.oninput();
    cell(minutes).all().find(x => x.tag === 'form').onsubmit({preventDefault() {}});
    await flush();
    assert.equal(calls.at(-1).value, value);
    return status();
  }
  assert.equal(await apply('15m'), 'Saved');
  assert.equal(await apply('0'), fixture.reason);
  const input = find(minutes + ':value');
  const rotated = {...frame.settingsActions.capabilities[0], token: 'rotated'};
  frame.settingsActions.capabilities[0] = rotated;
  ui.update(frame);
  assert.equal(find(minutes + ':value'), input);
  assert.equal(input.value, '0');
  assert.equal(await apply('bad'), 'Refused [hidden]');
  assert.equal(calls.at(-1).action, rotated);
  assert.ok(!root.textContent.includes('private-marker'));
  const before = calls.length;
  frame.settingsActions.capabilities[0].revision++;
  ui.update(frame);
  assert.ok(find(minutes + ':reload') && !find(minutes + ':apply'));
  assert.equal(calls.length, before);

  // The search looks behind "More settings" too.
  const search = find('find');
  search.value = 'policy';
  search.oninput();
  assert.deepEqual(root.all().filter(x => x.dataset.key && !x.hidden).map(x => x.dataset.key), ['policy']);
  search.value = '';
  search.oninput();

  frame.settingsActions = {};
  frame.settings.rows = [fixture.timeout];
  ui.update(frame);
  assert.ok(!find(minutes + ':value') && !cell('jobs') && !cell(claude));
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
  // A value that cannot be changed is shown with its true reason.
  const value = id => inside(id, 'cs-still').children[0].textContent;
  const said = id => cell(id).textContent;
  for (const row of availability) {
    if (!row.lockedReason) continue;
    assert.equal(value(row.key), row.value || row.effective || 'Unknown', row.key);
    assert.ok(said(row.key).includes('Locked · ' + row.lockedReason), row.key);
  }
  // A Board that only shows says so once, and speaks of engines by name.
  const other = new Element('main'), still = mountConsoleSettings(other, {});
  still.update({settings: {rows: [{key: 'failover-order', value: '', effective: 'codex,agy', lockedReason: 'Fixed'},
    {key: 'codex-worker-choice', value: 'gpt-6.2-sol medium', lockedReason: 'Fixed'}], engines: {codex: {model: {options: [{id: 'gpt-6.2-sol'}]}}}}});
  assert.match(other.textContent, /Read only here\..*Codex, then Antigravity.*GPT 6\.2 Sol · thinking medium/);
  still.destroy();

  // The facts of a row and the catalogue's words name engines and models as people do.
  const facts = mountConsoleSettings(other, {submit: async () => ({}), settingMeta: row => row.key === 'agy-limit' ? {label: 'Antigravity (agy) workers at once', help: 'For Claude and agy workers.'} : null});
  facts.update({top: {autoLocked: 'Auto comes back soon.'}, settings: {rows: [{key: 'failover-order', value: '', effective: 'codex,agy', next: 'agy,codex'},
    {key: 'claude-worker-choice', value: 'opus-5.6 medium', effective: 'opus-5.6 · effort medium'}, {key: 'agy-limit', value: '0'}, {key: 'work-mode', value: 'manual'}]},
    settingsActions: {projectId: 'project', capabilities: [cap('failover-order'), cap('claude-worker-choice'), cap('agy-limit'), cap('work-mode', ['manual'])]}});
  const row = id => other.all().find(x => x.dataset.key === id);
  const press = id => other.all().find(x => x.dataset.focus === id).onclick();
  press('row-failover-order');
  assert.match(row('failover-order').textContent, /NowCodex, then Antigravity.*NextAntigravity, then Codex/);
  press('row-claude-worker-choice');
  assert.match(row('claude-worker-choice').textContent, /NowOpus 5\.6 · thinking medium/);
  assert.doesNotMatch(other.textContent, /\bagy\b|codex,|failover-order|opus-5/);
  // The server offers only Manual while Auto is locked; Auto stays drawn with its lock.
  assert.match(row('work-mode').textContent, /AutoSoonManual/);
  press('work-mode:option-0');
  assert.match(row('work-mode').textContent, /Auto comes back soon\./);
  facts.destroy();

  // Whatever is pressed, the buttons stand where they stood.
  const savedPairs = [];
  const steady = mountConsoleSettings(other, {submit: async (_, value) => {
    savedPairs.push(value);
    return {status: 'applied'};
  }});
  const names = id => other.all().filter(x => x.dataset.focus?.startsWith(id + ':option-')).map(x => x.children.at(-1).textContent);
  const ranks = () => other.all().filter(x => x.className === 'cs-rank').map(x => x.textContent).join('');
  const showWith = (order, cap_, model) => steady.update({settings: {rows: [{key: 'failover-order', value: order, effective: order},
    {key: 'global-cap', value: cap_, effective: cap_ === '0' ? 12 : Number(cap_)}, {key: 'claude-worker-choice', value: model}],
    engines: {claude: {model: {options: [{id: 'opus'}, {id: 'haiku'}]}}}},
    settingsActions: {projectId: 'project', capabilities: [cap('failover-order'), cap('global-cap'), cap('claude-worker-choice')]}});
  showWith('codex,claude,agy', '0', 'sonnet medium');
  const fold = other.all().find(x => x.dataset.focus === 'claude-worker-choice:fold');
  assert.equal(row('claude-worker-choice').hidden, true);
  fold.onclick();
  assert.equal(row('claude-worker-choice').hidden, false);
  assert.match(fold.textContent, /Sonnet · thinking medium/);
  press('claude-worker-choice:list-0');
  const list = row('claude-worker-choice').querySelector('.cs-options cs-list');
  assert.equal(list.hidden, false);
  assert.equal(doc.activeElement.attrs['aria-checked'], 'true');
  key(row('claude-worker-choice').querySelector('.cs-group'), 'Escape');
  assert.equal(list.hidden, true);
  assert.equal(doc.activeElement.dataset.focus, 'claude-worker-choice:list-0');
  press('claude-worker-choice:list-0');
  press('claude-worker-choice:option-1');
  assert.equal(list.hidden, true);
  press('claude-worker-choice:list-1');
  press('claude-worker-choice:option-5');
  await flush();
  assert.deepEqual(savedPairs, ['opus default'], 'thinking keeps the model that is still saving');
  const before_ = ['failover-order', 'global-cap', 'claude-worker-choice'].map(names);
  assert.deepEqual(before_[0], ['Codex', 'Claude', 'Antigravity']);
  assert.equal(ranks(), '123');
  assert.match(other.textContent, /Automatic is 12 now\./);
  // With a number that Marshal chose, that one is in force: one figure, one sentence.
  steady.update({settings: {rows: [{key: 'global-cap', value: '0', effective: 12, pick: '2', pickReason: '2 workers: 4 processors and 5.7 GiB of free memory allow this many.'}]},
    settingsActions: {projectId: 'project', capabilities: [cap('global-cap')]}});
  assert.match(row('global-cap').textContent, /Automatic is 2 now\./);
  assert.doesNotMatch(row('global-cap').textContent, /12 now|2 — 2 workers/);
  showWith('codex,claude,agy', '0', 'sonnet medium');
  showWith('agy,codex,claude', '2', 'opus medium');
  assert.deepEqual(['failover-order', 'global-cap', 'claude-worker-choice'].map(names), before_);
  assert.equal(ranks(), '231');
  steady.destroy();

  // The adapter's row says what is installed. Its buttons are orders: none
  // stands as chosen, and none can be taken back by sending the version.
  const orders = [], adapters = doc.createElement('main'), id = 'codex-adapter-version';
  const own = mountConsoleSettings(adapters, {submit: async (_, value) => { orders.push(value); return {status: 'applied', result: 'Marshal is getting the Codex adapter.'}; }});
  own.update({settings: {revision: 1, rows: [{key: id, value: 'not installed', effective: 'not installed', next: 'not installed', scope: 'user', source: 'folder'}]},
    settingsActions: {projectId: 'project', capabilities: [{op: 'settings/set', token: 'synthetic', target: {kind: 'setting', id}, values: ['Download']}]}});
  const has = name => adapters.all().find(x => x.dataset.focus === id + ':' + name);
  assert.match(adapters.textContent, /Not installed/);
  assert.equal(has('Download').attrs.role, undefined);
  has('Download').onclick();
  await flush();
  assert.deepEqual(orders, ['Download']);
  assert.match(adapters.textContent, /Marshal is getting the Codex adapter/);
  assert.ok(!has('undo') && !has('write') && !has('clear'));
  own.destroy();
  assert.match(said('reading'), /Waiting for a reading\./);
  assert.match(value('missing'), /Nothing set/);
  assert.match(said('unexplained'), /not available.*No reason provided\./);
  assert.match(said('redacted'), /Missing \[hidden\]/);
  for (const id of ['zero', 'effective-zero', 'string-zero']) assert.equal(value(id), '0', id);
  find('row-effective-zero').onclick();
  assert.match(inside('effective-zero', 'cs-detail').textContent, /Now0/);
  find('row-redacted').onclick();
  assert.equal(find('row-redacted').attrs['aria-expanded'], 'true');
  assert.ok(!find('redacted:value'));
  assert.doesNotMatch(root.textContent, /private-marker|opaque-authority/);
  find('missing:write').onclick();
  assert.ok(find('missing:value'));
  assert.equal(calls.length, before);

  // The changes of the settings stand behind "More settings", the newest first,
  // and the page says whose link it is.
  const changed = {...frame, v: 7, settings: {rows: [{key: 'review-provider', value: 'codex', scope: 'project'}, {key: 'claude-worker-choice', value: 'sonnet high', scope: 'project'}], changes: [
    {key: 'marshal-model', old: 'opus-5.5', new: 'opus-5.6', actor: 'owner', at: '2026-11-30T10:00:00Z', revision: 1},
    {key: 'claude-worker-effort', old: '', new: 'high', actor: 'owner', at: '2026-11-29T10:00:00Z', revision: 1},
    {key: 'review-provider', old: 'claude', new: 'codex', actor: 'owner', at: '2026-12-01T10:00:00Z', revision: 1},
    {key: 'console-display', old: 'a', new: 'b', actor: 'owner', at: '2026-12-02T10:00:00Z', revision: 2},
    {key: 'jobs', old: '', new: '2', actor: 'marshal', at: '2026-12-03T10:00:00Z', revision: 3}]}};
  ui.update(changed);
  const lines = root.all().filter(x => x.tag === 'li').map(x => x.textContent);
  assert.equal(lines.length, 4);
  assert.match(lines[2], /Opus 5\.5 → Opus 5\.6you/);
  assert.match(lines[3], /, thinkingDefault → Highyou/);
  assert.match(lines[0], /^jobsnothing → 2Marshal · Dec 3, /);
  assert.match(lines[1], /^Review engineClaude → Codexyou · Dec 1, /);
  assert.match(root.querySelector('.cs-foot').textContent, /this computer only.*keep it private.*Page format 7/);
  ui.update({settings: {rows: [{key: 'allowed', value: '', empty: true, scope: 'project'}]}});
  assert.match(cell('allowed').textContent, /Nothing set/);
  assert.doesNotMatch(cell('allowed').textContent, /Unknown|No value reported/);

  // What Marshal may send is chosen by one press, and only where the server offers it.
  ui.destroy();
  const chosen = [], offer = (op, values, token) => ({op, target: {kind: 'team', id: op}, values, token});
  const sender = mountConsoleSettings(root, {choose: async (c, value) => { chosen.push([c.token, value]); }});
  const ask = token => ({ready: {checks: [1], telemetryAsk: true}, settings: {rows: [{key: 'crash-reports', value: 'ask', scope: 'user'}, {key: 'jobs', value: '1'}]},
    settingsActions: {projectId: 'project', capabilities: [offer('team/crash-reports.choose', ['always', 'never', 'ask'], token), offer('team/telemetry.choose', ['keep', 'off'], token)]}});
  sender.update(ask('t1'));
  assert.ok(!cell('crash-reports'), 'the choice takes the place of the line that only shows it');
  const lit = () => root.all().filter(x => x.dataset.focus?.startsWith('team/') && x.attrs['aria-pressed'] === 'true').map(x => x.textContent);
  assert.deepEqual(lit(), ['Ask me'], 'nobody has answered the counts yet');
  sender.update(ask('t2'));
  await find('team/telemetry.choose:off').onclick();
  await find('team/crash-reports.choose:ask').onclick();
  assert.deepEqual(chosen, [['t2', 'off']], 'the newest offer is used, and what is chosen is not sent again');
  sender.update({...ask('t3'), ready: {checks: [1]}});
  assert.deepEqual(lit(), ['Ask me', 'Send nothing']);
  sender.destroy();

  let current = 'menu';
  const nav = mountConsoleSettings(root, {sections: {current: () => current, choose: value => { current = value; }}});
  nav.update(frame);
  assert.equal(find('sections:menu').attrs['aria-pressed'], 'true');
  find('sections:icons').onclick();
  assert.equal(current, 'icons');
  assert.equal(find('sections:icons').attrs['aria-pressed'], 'true');
  assert.equal(find('find').hidden, true);
  find('more').onclick();
  assert.equal(find('find').hidden, false);
  assert.equal(doc.activeElement, find('find'));
  nav.destroy();

  assert.doesNotMatch(source, /fetch\(|localStorage|sessionStorage|innerHTML|\/api\/report|validSettingText/);
  // Colours come from the page's tokens, in both themes.
  assert.doesNotMatch(css, /#[0-9a-f]{3,8}\b|rgba?\(|url\(|@import|@font-face/i);
  assert.match(css, /@media \(max-width: \d+px\)[\s\S]*grid-template-columns: minmax\(0, 1fr\)/);
  assert.match(fs.readFileSync('page/console-tasks.css', 'utf8'), /#console-shell \.cv :focus-visible/); // the frame that Settings stands in
  assert.equal(root.children.length, 0);
  await ownerActions(mountConsoleSettings);
}

run().catch(error => { console.error(error.stack); process.exitCode = 1; });
