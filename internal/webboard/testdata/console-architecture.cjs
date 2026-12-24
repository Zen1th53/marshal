const assert = require('node:assert/strict');
const test = require('node:test');
const fs = require('node:fs');
const fixture = require('./architecture-fixture.cjs');
const read = path => fs.readFileSync(path, 'utf8');
const source = read('page/console-architecture.js');
const css = read('page/console-architecture.css');
const module64 = text => 'data:text/javascript;base64,' + Buffer.from(text).toString('base64');
const ready = import(module64(source.replace('./console-architecture-review.js', module64(read('page/console-architecture-review.js')))));

class Node {
  constructor(tag) {
    this.tag = tag;
    this.children = [];
    this.attrs = {};
    this.text = '';
  }
  get textContent() { return this.text + this.children.map(n => n.textContent).join(''); }
  set textContent(value) { this.text = String(value); this.children = []; }
  append(...children) { this.children.push(...children); for (const n of children) n.parent = this; }
  replaceChildren(...children) { this.children = []; this.append(...children); }
  remove() { this.parent.children = this.parent.children.filter(n => n !== this); }
  setAttribute(name, value) { this.attrs[name] = String(value); }
  getAttribute(name) { return this.attrs[name] ?? null; }
  contains(node) { return node === this || this.children.some(n => n.contains(node)); }
  querySelectorAll(tag) {
    return this.children.flatMap(n => [
      ...(tag === '*' || n.tag === tag || (tag === '[aria-label]' && n.attrs['aria-label']) ? [n] : []),
      ...n.querySelectorAll(tag)
    ]);
  }
  focus() {
    if (!['button', 'textarea', 'select'].includes(this.tag) && !('tabindex' in this.attrs)) return;
    document.activeElement = this;
    this.onfocus?.();
  }
  click() { this.onclick?.({currentTarget: this}); }
  key(key, mods) {
    let handled = false;
    this.onkeydown?.({key, ...mods, stopPropagation() {}, preventDefault() { handled = true; }});
    return handled;
  }
  setPointerCapture(id) { this.captured = id; }
  getBoundingClientRect() { return {left: 0, top: 0, width: 390, height: 320}; }
}
global.document = {createElement: tag => new Node(tag), createElementNS: (_, tag) => new Node(tag)};
const label = (root, name) => root.querySelectorAll('[aria-label]').find(n => n.attrs['aria-label'] === name);
const buttons = root => root.querySelectorAll('button');
const button = (root, text) => buttons(root).find(n => n.textContent === text);

test('Advanced navigation, terminal counterparts', async () => {
  const {advancedNavigation} = await ready;
  const root = new Node('div');
  const terminal = read('../tui/board_keymap.go');
  const parity = {
    Chat: 'home.chat', Logs: 'Activity', Tasks: 'tasks', Reviews: 'fkey.review',
    Limits: 'home.ready', Host: 'view.host', Settings: 'formatSettingsView'
  };
  for (const [name, marker] of Object.entries(parity)) {
    assert.ok((name === 'Settings' ? read('../tui/settings_view.go') : terminal).includes(marker), name);
  }
  assert.match(terminal, /Keys: "o".*open in the browser.*ID: "arch.open"/);
  assert.match(read('../tui/architecture_board_link.go'), /return link \+ "#architecture"/);
  assert.match(terminal, /ID: "view.security"/);
  const names = ['Chat', 'Architecture', ...Object.keys(parity).slice(1)];
  const calls = [];
  const open = Object.fromEntries(names.map(name => [name.toLowerCase(), () => calls.push(name)]));
  open.security = () => assert.fail('disabled item dispatched');
  const nav = advancedNavigation(root, open);
  nav.update({advanced: false});
  assert.equal(root.textContent, '');
  assert.equal(nav.activate('architecture'), false);
  nav.update({advanced: true, current: 'architecture'});
  assert.deepEqual(buttons(root).map(n => n.textContent), names);
  assert.deepEqual(buttons(root).filter(n => n.tabIndex === 0), [button(root, 'Architecture')]);
  assert.equal(button(root, 'Architecture').attrs['aria-current'], 'page');
  const disabled = label(root, 'Security, unavailable, soon');
  assert.equal(disabled.tag, 'span');
  assert.equal(disabled.attrs['aria-disabled'], 'true');
  assert.equal(disabled.querySelectorAll('small')[0].textContent, 'soon');
  button(root, 'Chat').focus();
  for (const n of [disabled, ...disabled.children]) {
    assert.deepEqual(Object.keys(n.attrs).filter(k => /tabindex|href|data-|accesskey/.test(k)), []);
    assert.equal(n.tabIndex, undefined);
    n.focus();
    n.click();
    for (const key of ['Enter', ' ', 's']) assert.equal(n.key(key), false);
  }
  assert.equal(document.activeElement, button(root, 'Chat'));
  assert.equal(document.activeElement.key('End'), true);
  assert.equal(document.activeElement, button(root, 'Settings'));
  assert.equal(document.activeElement.key('ArrowRight'), false);
  document.activeElement.key('Home');
  document.activeElement.key('ArrowRight');
  assert.equal(document.activeElement, button(root, 'Architecture'));
  assert.equal(document.activeElement.key('ArrowLeft', {altKey: true}), false);
  assert.deepEqual(calls, []);
  for (const item of buttons(root)) item.click();
  assert.deepEqual(calls, names);
  for (const filter of ['', 'SEC', 'soon', 'security', 'host']) {
    nav.update({advanced: true, current: 'security', filter});
    for (const id of ['security', 'Security', 'soon', 's', '__proto__']) assert.equal(nav.activate(id), false);
    assert.equal(button(root, 'Security'), undefined);
    if (filter) assert.doesNotMatch(root.textContent, /Security|soon/);
    if (filter === 'host') assert.equal(nav.activate('chat'), false);
  }
  delete open.logs;
  nav.update({advanced: true});
  assert.equal(button(root, 'Logs'), undefined);
  nav.update({advanced: false});
  assert.equal(root.textContent, '');
  assert.deepEqual(calls, names);
});

const note = {op: 'architecture/note.add', target: {kind: 'architecture-element', id: 'p'}, revision: 3};
const accepted = {op: 'team/architecture.open', target: {kind: 'team'}, revision: 3};
const frame = {settingsActions: {capabilities: [note, accepted]}};
const snapshot = {...fixture, history: [{kind: 'THEN', revision: 2}], records: {
  revision: 3, elements: {p: {id: 'p', key: 'payments', changed_revision: 3}},
  notes: {one: {anchor: 'p', text: '<b>Review scope</b>'}}
}};

test('revision, accepted fallback, durable links, live review, drafts and read-only notes', async () => {
  const {architecture, advancedNavigation} = await ready;
  const root = new Node('div'), navRoot = new Node('div'), composer = new Node('textarea');
  composer.value = 'unfinished chat';
  const nav = advancedNavigation(navRoot, {
    chat() { root.hidden = true; composer.hidden = false; },
    architecture() { root.hidden = false; composer.hidden = true; }
  });
  nav.update({advanced: true});
  const calls = [];
  const page = architecture(root, {
    openAccepted: cap => calls.push(cap), revision: value => calls.push(value),
    previewNote: (cap, text) => calls.push([cap, text])
  });
  const review = new Node('iframe');
  page.reviewHost.append(review);
  page.update({architecture: {accepted: true}}, null);
  assert.equal(buttons(root).length, 0);
  assert.match(root.textContent, /unavailable/);
  page.update(frame, null);
  label(root, 'Show the accepted architecture map (read only)').click();
  assert.deepEqual(calls, [accepted]);
  page.update(frame, snapshot);
  assert.equal(page.select('missing'), false);
  assert.equal(page.select('p'), true);
  assert.equal(label(root, 'Inside services').attrs['aria-current'], 'page');
  const details = label(root, 'Component details');
  for (const text of ['Charges and refunds', 'services/payments/', 'Receives from', 'charge',
    'Sends to', 'receipt', 'Changed in revision', 'Owner note: <b>Review scope</b>']) assert.ok(details.textContent.includes(text), text);
  assert.equal(root.querySelectorAll('b').filter(n => n.textContent.includes('Review scope')).length, 0);
  assert.equal(root.querySelectorAll('g').filter(n => n.attrs.class === 'ca-edge ca-linked').length, 2);
  assert.equal(label(root, 'payments').attrs['data-change'], 'changed');
  const input = label(root, 'Owner note');
  input.value = 'unfinished note';
  input.oninput();
  nav.activate('chat');
  nav.activate('architecture');
  assert.equal(composer.value, 'unfinished chat');
  label(details, 'api').click();
  assert.equal(label(root, 'api').attrs['aria-pressed'], 'true');
  label(root, 'payments').key('Enter');
  assert.equal(label(root, 'Owner note').value, 'unfinished note');
  label(root, 'Save note').click();
  assert.deepEqual(calls.pop(), [note, 'unfinished note']);
  assert.equal(label(root, 'Before · revision 2'), undefined, 'the history opens on demand');
  label(root, 'History').click();
  label(root, 'Before · revision 2').click();
  assert.equal(calls.pop(), 'THEN:2');
  page.update(frame, {...snapshot, selected: snapshot.history[0], read_only: true});
  assert.match(root.textContent, /This is revision 2\./);
  assert.match(root.textContent, /nothing here can be changed/);
  assert.equal(label(root, 'Owner note'), undefined);
  label(root, 'Back to now').click();
  assert.equal(calls.pop(), '');
  for (const unavailable of [{}, {...frame, review: {readOnly: true}},
    {settingsActions: {capabilities: [{...note, revision: 4}]}}]) {
    page.update(unavailable, snapshot);
    assert.equal(label(root, 'Save note'), undefined);
    assert.match(root.textContent, /Owner note:/);
  }
  page.update(frame, snapshot);
  assert.equal(label(root, 'Owner note').value, 'unfinished note');
  page.clearDraft('p', "unfinished note");
  assert.equal(label(root, 'Owner note').value, '');
  assert.ok(root.contains(review));
  label(root, 'Close details').click();
  assert.equal(document.activeElement, label(root, 'payments'));
  label(root, 'All parts').click();
  assert.equal(label(root, 'Select payments'), undefined);
  label(root, 'services').click();
  label(root, 'Select ledger').click();
  assert.equal(label(root, 'ledger').attrs['aria-pressed'], 'true');
  label(root, 'ledger').key(' ');
  assert.equal(label(root, 'ledger').attrs['aria-pressed'], 'false');
  architecture(root).update(frame, snapshot);
  for (const name of ['History', 'Save note', 'Show the accepted architecture map (read only)']) assert.equal(label(root, name), undefined);
});

test('the full review is driven from the page, with one Accept on the screen', async () => {
  const {architecture} = await ready;
  const root = new Node('div'), asked = [], accepts = [];
  const page = architecture(root, {review: (what, value) => asked.push([what, value]), accept: () => accepts.push(1)});
  const {history, records, ...rest} = snapshot;
  const draft = {...rest, proposal: {revision: 4}};
  const live = {accept: {revision: 4, accepted: false}, review: {state: {}, rules: []}};
  const names = () => buttons(root).map(n => n.attrs['aria-label']);
  const last = () => asked.at(-1);
  page.update({review: {key: 'k'}}, draft, live);
  assert.deepEqual(last(), ['bar', false]);
  label(root, 'Full review').click();
  assert.equal(root.attrs['data-review'], 'full');
  assert.deepEqual(last(), ['bar', true]);
  assert.equal(names().filter(n => n === 'Accept revision 4').length, 1);
  label(root, 'Accept revision 4').click();
  assert.equal(accepts.length, 1);
  for (const [name, what] of [['Zoom in', 'zoom-in'], ['Zoom out', 'zoom-out'], ['Fit', 'fit'], ['History', 'history'], ['More about the drawing', 'more'], ['How to use the map', 'help']]) {
    label(root, name).click();
    assert.equal(last()[0], what);
  }
  const find = label(root, 'Find a part');
  find.value = 'ledger';
  find.oninput();
  label(root, 'Show ledger').click();
  assert.deepEqual(last(), ['show', 'ledger']);
  // What stops Accept stands above the review too, with its way out.
  page.update({review: {key: 'k'}}, draft, {...live, accept: {revision: 4, blocked: true, reason: 'an open question', fixLabel: 'Open it'}});
  assert.match(root.textContent, /Accept waits: an open question/);
  assert.ok(label(root, 'Open it'));
  label(root, 'Back to the map').click();
  assert.deepEqual(last(), ['bar', false]);
  // Once it is accepted nothing in the map is marked as new any more.
  const marked = () => label(root, 'payments').attrs['data-change'];
  const news = {...snapshot, proposal: {revision: 4}, changes: {p: 'new', payments: 'new'}};
  page.update({review: {key: 'k'}}, news, live);
  assert.equal(page.select('p'), true);
  assert.equal(marked(), 'new');
  page.update({review: {key: 'k'}}, news, {...live, accept: {revision: 4, accepted: true}});
  assert.equal(marked(), '');
  // A review the page cannot draw keeps its own row of controls.
  page.update({review: {key: 'k'}}, null, {...live, reviewOnly: true});
  assert.equal(root.attrs['data-review'], 'only');
  assert.deepEqual(last(), ['bar', false]);
});

test('follow a connection into a different diagram', async () => {
  const {architecture} = await ready;
  const root = new Node('div');
  const page = architecture(root);
  page.update({}, {...snapshot, connections: {...snapshot.connections, cross: {from: 'payments', to: 'web'}}});
  assert.equal(page.select('p'), true);
  label(label(root, 'Component details'), 'web').click();
  assert.equal(label(root, 'Inside experience').attrs['aria-current'], 'page');
  assert.equal(document.activeElement, label(root, 'web'));
  assert.equal(document.activeElement.attrs['aria-pressed'], 'true');
});

test('a line on the map opens what goes over it', async () => {
  const {architecture} = await ready;
  const root = new Node('div');
  const page = architecture(root);
  page.update(frame, snapshot);
  page.select('p');
  const line = name => root.querySelectorAll('g').find(n => n.attrs['aria-label'] === name);
  const details = () => label(root, 'Component details');
  assert.equal(line('api to payments').attrs.tabindex, '0', 'the lines of an open part are reached with Tab');
  const dots = () => root.querySelectorAll('circle').length, before = dots();
  assert.ok(before > 0);
  for (const g of root.querySelectorAll('g')) g.replaceChildren = () => assert.fail('a drawn line put in again plays its arrival again');
  line('api to payments').click();
  assert.ok(dots() > 0 && dots() <= before, 'the old dots go');
  assert.match(details().textContent, /api → payments/);
  assert.match(details().textContent, /charge/);
  assert.match(details().textContent, /Charge calls bypass the declared retry policy/);
  assert.equal(line('api to payments').attrs.class, 'ca-edge ca-linked');
  assert.equal(line('payments to ledger').attrs.class, 'ca-edge ca-dim');
  // Passing over the map changes nothing that is open, nor the target of a press.
  const target = line('api to payments').children[1];
  label(root, 'ledger').onpointerenter();
  label(root, 'ledger').onpointerleave();
  assert.equal(line('api to payments').children[1], target);
  assert.equal(line('api to payments').attrs.class, 'ca-edge ca-linked');
  page.update(frame, {...snapshot});
  assert.match(details().textContent, /api → payments/, 'a new reply keeps the connection open');
  const copied = [];
  Object.defineProperty(globalThis, 'navigator', {configurable: true, value: {clipboard: {writeText: text => { copied.push(text); return Promise.resolve(); }}}});
  root.baseURI = 'http://127.0.0.1:43117/?t=secret#console';
  page.select('p');
  label(root, 'Copy link').click();
  assert.deepEqual(copied, ['http://127.0.0.1:43117/#console/architecture/p'], 'the secret of the link is never copied');
  line('api to payments').click();
  label(details(), 'api').click();
  assert.equal(label(root, 'api').attrs['aria-pressed'], 'true');
  line('api to payments').key('Enter');
  label(root, 'Close details').click();
  assert.equal(document.activeElement, line('api to payments'));
  assert.doesNotMatch(details().textContent, /api → payments/);
});

test('the logic of the project is one press away, and only where there is one', async () => {
  const {architecture} = await ready;
  const root = new Node('div');
  const page = architecture(root);
  page.update(frame, snapshot);
  assert.equal(label(root, 'Logic'), undefined);
  const step = (id, x) => ({id, x, y: 40, width: 200, height: 90});
  const drawing = {width: 700, height: 200, nodes: [step('s1', 30), step('s2', 330)],
    edges: [{id: 't1', points: [[230, 85], [330, 85]], label_at: [280, 85], caption: 'card is valid'}]};
  const logic = {layouts: {charge: drawing, refund: {...drawing, edges: []}}, labels: {s1: 'Take the card', s2: 'Charge it'},
    ends: {t1: ['s1', 's2']}, kinds: {s1: 'step', s2: 'state'}, actors: {s1: 'Shopper', s2: 'Bank'}, sources: {charge: 'docs/charge.md'}, links: {payments: ['charge']}};
  page.update(frame, {...snapshot, logic});
  const before = buttons(root).filter(n => ['Parts', 'Logic'].includes(n.textContent)).length;
  assert.equal(before, 2);
  label(root, 'Logic').click();
  assert.equal(label(root, 'Logic').attrs['aria-pressed'], 'true');
  for (const name of ['Take the card', 'Charge it', 'Which logic']) assert.ok(label(root, name), name);
  assert.match(root.textContent, /card is valid/);
  label(root, 'Take the card').click();
  assert.match(label(root, 'Component details').textContent, /Leads to.*Charge it/);
  label(root, 'Which logic').click();
  label(root, 'refund').click();
  assert.doesNotMatch(root.textContent, /card is valid/);
  label(root, 'Parts').click();
  assert.equal(label(root, 'Take the card'), undefined);
  // A filter of the parts does not dim the steps, and pressing Logic moves nothing before it.
  page.update(frame, {...snapshot, logic});
  page.select('p');
  const first = () => buttons(root).map(n => n.attrs['aria-label']).slice(0, buttons(root).findIndex(n => n.textContent === 'Logic'));
  const standing = first();
  assert.ok(standing.includes('All parts'));
  label(root, 'Filters').click();
  label(root, 'Only changed places').click();
  assert.ok(root.querySelectorAll('g').some(n => /ca-dim/.test(n.attrs.class)));
  label(root, 'Logic').click();
  assert.ok(label(root, 'Take the card'));
  assert.equal(root.querySelectorAll('g').some(n => /ca-dim/.test(n.attrs.class)), false);
  assert.deepEqual(first(), standing);
  label(root, 'Parts').click();
  // From a part to how it works, and back by its link.
  page.select('p');
  label(label(root, 'Component details'), 'charge').click();
  assert.ok(label(root, 'Take the card'));
  assert.equal(page.select('p'), true);
  assert.equal(label(root, 'payments').attrs['aria-pressed'], 'true');
  // The logic tags are a mark of the same map, and lead to the drawing.
  const canvas = () => label(root, 'Architecture diagram. Arrow keys pan, plus and minus zoom, Home fits.');
  assert.doesNotMatch(canvas().attrs['data-layers'], /logic/, 'the first view stays calm');
  label(root, 'Show logic tags').click();
  assert.equal(label(root, 'Show logic tags').attrs['aria-pressed'], 'true');
  assert.match(canvas().attrs['data-layers'], /logic/);
  const badge = label(root, 'Open logic for payments');
  assert.ok(badge, 'a part with a logic drawing has its tag');
  badge.click();
  assert.equal(label(root, 'Logic').attrs['aria-pressed'], 'true');
  assert.ok(label(root, 'Take the card'));
});

test('filters, access letters, revision info, comparison, refresh, tests and review comments', async () => {
  const {architecture, proposalSnapshot} = await ready;
  const root = new Node('div');
  const calls = {reload: 0, compare: [], finding: [], comment: []};
  const page = architecture(root, {
    reload: () => calls.reload++,
    revision: () => {},
    compare: v => calls.compare.push(v),
    finding: (cap, value, text) => calls.finding.push([cap.target.id, value, text]),
    comment: (cap, text) => calls.comment.push(text)
  });
  const rich = {
    ...snapshot,
    baseline: {commit: 'abcdef1234567', dirty_digest: 'dirty99', build_tags: ['default']},
    coverage: [{scope: 'imports', status: 'observed', evidence: ['e1']}, {scope: 'runtime', status: 'unknown'}],
    evidence_refs: [{id: 'e1', source: 'archconform', digest: '1234567890abcdef'}],
    drift: {state: 'PARTIAL', commit: 'abcdef1', reason: 'No import violation found.', grouping: {parts: 4, largest_part: 'payments', largest_share: 30, crossing_share: 80, directory_uses: 5}, sync: 1},
    members: {'': ['block: payments', 'path: services/payments/pay.go'], services: ['block: payments', 'block: ledger']},
    parts: {
      ...snapshot.parts,
      payments: {kind: 'component', purpose: 'Charges and refunds', compiled: true, source_files: 2, files: ['services/payments/pay.go', 'services/payments/pay_test.go'], parent: 'services'}
    },
    connections: {
      ...snapshot.connections,
      'experience--services': {from: 'experience', to: 'services', carries: 'HTTPS', access: 'RX'},
      'api--payments': {from: 'api', to: 'payments', carries: 'charge', protocol: 'http', access: 'RW', origin: 'extracted', imports: 'Charge'},
      'payments--ledger': {from: 'payments', to: 'ledger', carries: 'receipt', protocol: 'sql', access: 'W', origin: 'planned'}
    },
    findings: {
      payments: [
        {id: 'f-err', kind: 'conformance', title: 'Direct DB write', severity: 'error', status: 'open', evidence: 'pay.go:10', source: 'check', provenance: [{task: 'T01', reviewer: 'codex', commit: 'abcdef1'}]},
        {id: 'f-info', kind: 'note', title: 'Retry note', severity: 'info', status: 'open', evidence: 'pay.go:20', source: 'review'},
        {id: 'f-fixed', kind: 'conformance', title: 'Old leak', severity: 'warning', status: 'fixed', evidence: 'fixed in commit 111', source: 'check'}
      ],
      'api--payments': [{id: 'f-edge', kind: 'mismatch', title: 'Missing timeout', severity: 'warning', status: 'open', evidence: 'api.go:5', source: 'review'}]
    },
    functions: {
      payments: [{id: 'fn1', title: 'Refund payment', status: 'partial'}],
      ledger: [{id: 'fn2', title: 'Post entry', status: 'works'}],
      '': [{id: 'fn3', title: 'Nightly reconciliation', status: 'unknown'}]
    }
  };
  const findingCap = {op: 'architecture/finding.status', target: {kind: 'architecture-element', id: 'f-err'}, revision: 3};
  const richFrame = {settingsActions: {capabilities: [note, accepted, findingCap]}};
  page.update(richFrame, rich);
  // Access letters appear on connection lines and in ? help legend.
  assert.ok(root.querySelectorAll('text').some(n => n.textContent === 'RX'), 'access letters drawn on top edge');
  label(root, 'How to use the map').click();
  assert.match(root.textContent, /R = read.*W = write.*X = execute/);
  // Refresh button calls actions.reload().
  label(root, 'Refresh diagram').click();
  assert.equal(calls.reload, 1);
  // Enter services area to inspect part-level badges and filters.
  label(root, 'services').click();
  assert.ok(root.querySelectorAll('text').some(n => n.textContent === 'RW'), 'access letters drawn on sub edge');
  // Filters: severity, status, kind, all connections, reset.
  label(root, 'Filters').click();
  label(root, 'Severity: Info').click();
  assert.equal(label(root, 'payments').attrs['aria-description'].includes('1 problem'), true);
  label(root, 'Status: fixed').click();
  label(root, 'Severity: All').click();
  assert.equal(label(root, 'payments').attrs['aria-description'].includes('1 problem'), true);
  label(root, 'Kind: Functions').click();
  assert.equal(label(root, 'payments').attrs['aria-description'].includes('1 function'), true);
  label(root, 'Reset filters').click();
  assert.equal(label(root, 'Reset filters'), undefined);
  // Part details separate files vs tests, show functions, provenance, access and closure.
  page.select('p');
  const details = () => label(root, 'Component details').textContent;
  assert.match(details(), /pay\.go/);
  assert.match(details(), /Tests.*pay_test\.go/);
  assert.match(details(), /Refund payment/);
  assert.match(details(), /Direct DB write/);
  assert.match(details(), /task T01/);
  assert.match(details(), /RW/);
  // Revision details panel: baseline, coverage, evidence, grouping, areas.
  label(root, 'Revision details').click();
  for (const text of ['abcdef1234567', 'imports', 'observed', 'archconform', 'Grouping quality', 'Nightly reconciliation', 'Whole contract']) {
    assert.ok(details().includes(text), text);
  }
  assert.match(details(), /no difference found/);
  assert.doesNotMatch(details(), /PARTIAL/);
  label(label(root, 'Component details'), 'services').click();
  assert.match(details(), /Members · 2/);
  // History comparison triggers actions.compare and renders Before vs After diff.
  label(root, 'History').click();
  label(root, 'Compare with Before · revision 2').click();
  assert.deepEqual(calls.compare, ['THEN:2']);
  const older = {...rich, parts: {ledger: snapshot.parts.ledger, oldpart: {kind: 'component', purpose: 'Legacy service'}}, connections: {}};
  page.update(richFrame, rich, {compare: {ref: 'THEN:2', phase: '', snapshot: older}});
  assert.match(root.textContent, /Comparing now with Before · revision 2/);
  assert.match(details(), /Added parts/);
  assert.match(details(), /Removed parts.*oldpart/);
  // Search hits findings and functions too.
  const find = label(root, 'Find a part');
  find.value = 'Refund payment';
  find.oninput();
  assert.ok(label(root, 'Show function Refund payment'));
  // Proposal snapshot carries builders, access, and review comments.
  const draftState = {
    revision: 4,
    architecture: {
      title: 'tasklist', purpose: 'Tasks',
      components: [{id: 'payments', responsibility: 'Pay', files: ['pay.go'], change: 'changed'}],
      connections: [{id: 'c1', source: 'payments', target: 'payments', label: 'self', access: 'R'}]
    },
    layouts: snapshot.layouts,
    builders: {payments: 'claude'},
    comments: [{id: 'c1', request_type: 'comment', target: {kind: 'component', id: 'payments'}, comment: 'Keep idempotent', status: 'answered', resolved: true, reply: 'Done'}]
  };
  const draftSnap = proposalSnapshot(draftState);
  const commentCap = {op: 'run/architecture.comment', target: {kind: 'run', id: 'r1'}, revision: 4};
  page.update({review: {key: 'k'}, settingsActions: {capabilities: [commentCap]}}, draftSnap, {accept: {revision: 4, accepted: false}, review: {state: draftState, rules: []}});
  label(root, 'payments').click();
  assert.match(details(), /Builder.*claude/);
  assert.match(details(), /Keep idempotent/);
  assert.match(details(), /Marshal: Done/);
  label(root, 'Comment on payments').click();
  assert.match(details(), /Comment on payments/);
});

test('bounded camera, pointer capture, keyboard, wheel anchor, Fit and hidden viewport', async () => {
  const {architecture} = await ready;
  const root = new Node('div');
  architecture(root).update({}, snapshot);
  const svg = root.querySelectorAll('svg').find(n => n.attrs.class?.includes('ca-canvas'));
  const box = () => svg.attrs.viewBox.split(' ').map(Number);
  assert.ok(Math.abs(390 / box()[2] - 0.58) < 0.001, 'names can be read when the map opens');
  label(root, 'Fit').click();
  const fit = box();
  assert.deepEqual(fit.slice(2), [848, 288], 'Fit shows all of it');
  label(root, 'Zoom in').click();
  assert.ok(box()[2] < fit[2]);
  label(root, 'Zoom out').click();
  assert.deepEqual(box(), fit);
  svg.key('+');
  svg.key('ArrowRight');
  assert.ok(box()[0] > fit[0]);
  label(root, 'Fit').click();
  assert.deepEqual(box(), fit);
  const pointer = {pointerId: 9, target: svg, button: 0, clientX: 260, clientY: 160};
  svg.onpointerdown(pointer);
  assert.equal(svg.captured, 9);
  svg.onpointermove({...pointer, clientX: 9000});
  const moved = box();
  assert.equal(moved[0] + moved[2] / 2, 0);
  svg.onpointercancel(pointer);
  svg.onpointermove(pointer);
  assert.deepEqual(box(), moved);
  svg.key('Home');
  const anchor = () => box()[0] + box()[2] * 260 / 390;
  const before = anchor();
  const wheel = {...pointer, deltaY: -1, preventDefault() {}};
  svg.onwheel(wheel);
  assert.deepEqual(box(), fit, 'the plain wheel scrolls the page');
  wheel.ctrlKey = true;
  svg.onwheel(wheel);
  assert.ok(box()[2] < fit[2]);
  assert.ok(Math.abs(anchor() - before) < 0.001);
  svg.getBoundingClientRect = () => ({width: 0, height: 0});
  svg.key('Home');
  svg.onwheel(wheel);
  svg.onpointerdown(pointer);
  assert.deepEqual(box(), fit);
});

const canvasOf = root => root.querySelectorAll('svg').find(n => /^ca-canvas/.test(n.attrs.class));
const lineOf = (root, name) => root.querySelectorAll('g').find(n => n.attrs['aria-label'] === name);
const logicOf = () => {
  const step = (id, x) => ({id, x, y: 40, width: 200, height: 90});
  return {layouts: {charge: {width: 700, height: 200, nodes: [step('s1', 30), step('s2', 330)], edges: [{id: 't1', points: [[230, 85], [330, 85]]}]}},
    labels: {s1: 'Take the card', s2: 'Charge it'}, ends: {t1: ['s1', 's2']}, kinds: {s1: 'step', s2: 'state'},
    actors: {s1: 'Shopper', s2: 'Bank'}, sources: {charge: 'docs/charge.md'}, links: {payments: ['charge']}};
};

test('every place of the map can be put before the Marshal, word for word what it is', async () => {
  const {architecture} = await ready;
  const root = new Node('div'), asked = [];
  const page = architecture(root, {ask: place => asked.push(place)});
  const asks = () => buttons(root).filter(n => /^Ask /.test(n.attrs['aria-label'] || ''));
  const press = name => { const item = label(root, name); assert.ok(item, name); item.click(); return asked.at(-1); };
  const data = {...snapshot, logic: logicOf()};
  page.update(frame, data, {canAsk: false});
  page.select('p');
  assert.equal(asks().length, 0, 'no button while the page takes no words');
  page.update(frame, data, {canAsk: true});
  let got = press('Ask the Marshal about this: payments');
  assert.equal(got.label, 'payments');
  assert.equal(got.text, 'This place in the architecture (revision 3):\n- part payments (in services): Charges and refunds\n  files: services/payments/\n');
  lineOf(root, 'api to payments').click();
  got = press('Ask the Marshal about this: api → payments');
  assert.match(got.text, /^- connection api → payments \(id api--payments\): carries charge$/m);
  assert.match(got.text, /files of api: services\/api\//);
  assert.match(got.text, /files of payments: services\/payments\//);
  got = press('Ask about this problem: Charge calls bypass the declared retry policy');
  assert.match(got.text, /problem “Charge calls bypass the declared retry policy” \(warning, open\) at the connection api → payments/);
  assert.match(got.text, /evidence: services\/api\/charge\.go:81/);
  // Several parts: Shift and a press, with the connections between them.
  label(root, 'Close details').click();
  for (const name of ['api', 'payments', 'ledger']) label(root, name).onclick({shiftKey: true});
  label(root, 'ledger').onclick({shiftKey: true});
  assert.deepEqual(['api', 'payments', 'ledger'].map(name => label(root, name).attrs['data-chosen']), ['true', 'true', 'false']);
  got = press('Ask the Marshal about this: 2 parts: api, payments');
  assert.match(got.text, /^These places in the architecture/);
  assert.match(got.text, /- part api .*[\s\S]*- part payments .*[\s\S]*- connection api → payments/);
  assert.doesNotMatch(got.text, /ledger/);
  // A step of the logic.
  label(root, 'Logic').click();
  label(root, 'Take the card').click();
  got = press('Ask the Marshal about this: Take the card');
  assert.match(got.text, /step “Take the card” \(id s1\) of the logic charge, done by Shopper; leads to Charge it\n  read from docs\/charge\.md/);
  assert.equal(asked.length, 5, 'only a press sends anything');
});

test('an area is picked with a frame, a drag moves the map and selects nothing', async () => {
  const {architecture} = await ready;
  const root = new Node('div');
  const page = architecture(root, {ask() {}});
  page.update(frame, snapshot, {canAsk: true});
  page.select('p');
  label(root, 'Close details').click();
  label(root, 'Fit').click();
  const svg = canvasOf(root), start = svg.attrs.viewBox;
  const at = (x, y, id = 1) => ({pointerId: id, target: svg, button: 0, clientX: x, clientY: y, type: 'pointerup'});
  label(root, 'Pick an area').click();
  assert.equal(label(root, 'Pick an area').attrs['aria-pressed'], 'true');
  svg.onpointerdown(at(2, 90));
  svg.onpointermove(at(230, 230));
  assert.equal(root.querySelectorAll('rect').filter(n => n.attrs.class === 'ca-frame').length, 1);
  assert.equal(svg.attrs.viewBox, start, 'drawing a frame does not move the map');
  svg.onpointerup(at(230, 230));
  assert.equal(root.querySelectorAll('rect').filter(n => n.attrs.class === 'ca-frame').length, 0);
  assert.equal(label(root, 'Pick an area').attrs['aria-pressed'], 'false');
  assert.match(label(root, 'Component details').textContent, /2 parts chosen/);
  svg.onclick({target: svg});
  assert.equal(label(root, 'api').attrs['data-chosen'], 'false', 'a press beside the parts clears');
  // From a part: under four pixels it is a press, over them a drag.
  const part = {...at(100, 100), target: label(root, 'api')};
  svg.onpointerdown(part);
  svg.onpointermove({...part, clientX: 102});
  assert.equal(svg.attrs.viewBox, start);
  svg.onpointermove({...part, clientX: 130});
  assert.notEqual(svg.attrs.viewBox, start);
  assert.equal(svg.captured, 1);
  svg.onpointerup(part);
  // Two fingers.
  label(root, 'Fit').click();
  svg.onpointerdown(at(100, 100, 1));
  svg.onpointerdown(at(200, 100, 2));
  svg.onpointermove(at(300, 100, 2));
  assert.ok(Math.abs(Number(svg.attrs.viewBox.split(' ')[2]) - Number(start.split(' ')[2]) / 2) < 0.01, 'twice as far apart is twice as large');
});

test('the marks are switched in one row, kept, and pointing at a part moves nothing', async t => {
  const {architecture} = await ready;
  t.mock.timers.enable({apis: ['setTimeout']});
  const root = new Node('div'), kept = [];
  const actions = {layers: {access: true, nonsense: true}, keepLayers: layers => kept.push(layers)};
  const data = {...snapshot, logic: logicOf(), connections: {...snapshot.connections, 'api--payments': {...snapshot.connections['api--payments'], access: 'RW'}}};
  const page = architecture(root, actions);
  page.update(frame, data);
  page.select('p');
  label(root, 'Close details').click();
  const on = () => canvasOf(root).attrs['data-layers'].split(' ');
  assert.ok(on().includes('access') && on().includes('edges'), 'as they were left');
  assert.equal(on().includes('logic'), false);
  label(root, 'Show access letters').click();
  assert.equal(kept.at(-1).access, false);
  assert.equal('nonsense' in kept.at(-1), false);
  assert.equal(on().includes('access'), false);
  label(root, 'Show all connections').click();
  assert.equal(canvasOf(root).attrs['data-edges'], 'linked');
  // The same marks in the next page.
  const again = new Node('div'), next = architecture(again, {layers: kept.at(-1)});
  next.update(frame, data);
  next.select('p');
  assert.equal(canvasOf(again).attrs['data-edges'], 'linked');
  // Pointing.
  const where = () => JSON.stringify([canvasOf(root).attrs.viewBox, ...root.querySelectorAll('g').map(n => [n.attrs.transform, n.attrs.style])]);
  const card = () => root.querySelectorAll('div').find(n => n.attrs.class === 'ca-peek');
  const before = where(), part = label(root, 'payments');
  part.onpointerenter({pointerType: 'mouse'});
  assert.equal(card().attrs['data-shown'], 'false', 'passing by shows nothing');
  t.mock.timers.tick(200);
  assert.equal(card().attrs['data-shown'], 'true');
  assert.match(card().textContent, /payments.*Charges and refunds/);
  assert.equal(root.querySelectorAll('g').filter(n => n.attrs.class === 'ca-edge ca-linked').length, 2);
  assert.equal(where(), before);
  assert.equal(part.attrs['aria-pressed'], 'false');
  part.onpointerleave();
  assert.equal(card().attrs['data-shown'], 'false');
  part.onpointerenter({pointerType: 'touch'});
  t.mock.timers.tick(200);
  assert.equal(card().attrs['data-shown'], 'false', 'a finger gets the details by its tap');
  // On a phone the details stand under the map in full height, also with a notice over it.
  for (const m of css.matchAll(/^.*:has\(\.ca-bands[^{}]*\.ca-grid \{ height:.*$/gm)) assert.match(m[0], /^@media \(min-width:901px\)/);
  assert.doesNotMatch(css, /\.ca-node[^{}]*(?::hover|\[data-lit="true"\])[^{}]*\{[^{}]*transform/);
});

test('full window, full screen, and Escape one step at a time', async () => {
  const {architecture} = await ready;
  const root = new Node('div'), screen = [];
  root.removeAttribute = name => { delete root.attrs[name]; };
  document.documentElement = {requestFullscreen: () => { screen.push('in'); document.fullscreenElement = document.documentElement; return Promise.resolve(); }};
  document.exitFullscreen = () => { screen.push('out'); document.fullscreenElement = null; return Promise.resolve(); };
  document.body = new Node('body');
  document.fullscreenEnabled = true;
  try {
    const page = architecture(root);
    page.update(frame, snapshot);
    page.select('p');
    const wide = () => root.attrs['data-wide'];
    const key = (name, target = root) => {
      let taken = false;
      page.keys({key: name, target, preventDefault() { taken = true; }, stopPropagation() {}});
      return taken;
    };
    label(root, 'Full window').click();
    assert.equal(wide(), 'window');
    assert.equal(label(root, 'Full window').attrs['aria-pressed'], 'true');
    page.update(frame, {...snapshot});
    assert.equal(wide(), 'window', 'a new reply keeps it');
    assert.equal(key('Escape', document.body), true);
    assert.equal(wide(), 'window', 'the open part closes first');
    assert.equal(label(root, 'payments').attrs['aria-pressed'], 'false');
    key('Escape', document.body);
    assert.equal(wide(), undefined);
    assert.equal(key('Escape', document.body), false, 'the page keeps its own Escape');
    assert.equal(key('f', document.body), false, 'and its own letters');
    assert.equal(key('f'), true);
    assert.equal(wide(), 'window');
    label(root, 'Full window').click();
    assert.equal(wide(), undefined);
    label(root, 'Full screen').click();
    assert.equal(wide(), 'screen');
    assert.deepEqual(screen, ['in']);
    // The browser takes the first Escape of a full screen and only says so.
    document.fullscreenElement = null;
    page.screenChanged();
    assert.equal(wide(), undefined);
    label(root, 'Full screen').click();
    page.leave();
    assert.deepEqual(screen, ['in', 'in', 'out'], 'leaving the view gives the screen back');
    assert.equal(wide(), undefined);
  } finally {
    for (const name of ['fullscreenEnabled', 'documentElement', 'exitFullscreen', 'fullscreenElement', 'body']) delete document[name];
  }
});

test('the map stands as it was left, and a link leads to a step of the logic', async () => {
  const {architecture} = await ready;
  const own = {settingsActions: {...frame.settingsActions, projectId: 'left-and-back'}};
  const first = new Node('div'), page = architecture(first);
  page.update(own, snapshot);
  page.select('p');
  label(first, 'Zoom in').click();
  const stood = canvasOf(first).attrs.viewBox;
  page.dispose();
  const second = new Node('div');
  architecture(second).update(own, snapshot);
  assert.equal(label(second, 'payments').attrs['aria-pressed'], 'true');
  assert.equal(canvasOf(second).attrs.viewBox, stood);
  const other = new Node('div');
  architecture(other).update({settingsActions: {...frame.settingsActions, projectId: 'another'}}, snapshot);
  assert.equal(lineOf(other, 'payments'), undefined, 'another project starts at its own beginning');
  // The steps of a logic drawing have no record of their own; their links open them all the same.
  const third = new Node('div'), drawn = architecture(third);
  drawn.update(frame, {...snapshot, logic: logicOf()});
  assert.equal(drawn.select('s2'), true);
  assert.equal(label(third, 'Logic').attrs['aria-pressed'], 'true');
  assert.equal(lineOf(third, 'Charge it').attrs['aria-pressed'], 'true');
  assert.equal(drawn.select('t1'), true);
  assert.match(label(third, 'Component details').textContent, /Take the card → Charge it/);
});

test('Console dark and light tokens, offline typography, phone targets and local scope', () => {
  const shell = read('page/app.css');
  assert.match(shell, /#console-shell\s*\{[^}]*--bg:#0b0d11[^}]*--accent:#41b8ee[^}]*--radius:6px; --radius-sm:4px/);
  assert.match(shell, /data-theme="light"\] #console-shell\s*\{[^}]*--bg:#f5f6f8[^}]*--accent:#09608f/);
  assert.match(shell, /--sans:-apple-system/);
  assert.match(shell, /--mono:ui-monospace/);
  for (const token of ['bg', 'text', 'accent', 'mono', 'sans', 'radius', 'radius-sm']) assert.ok(css.includes('var(--' + token + ')'));
  assert.match(css, /max-width:640px[\s\S]*\.ca-list \{ display:flex/);
  assert.match(css, /\.ca-grid \{ grid-template-columns:minmax\(0,1fr\)/);
  assert.match(css, /min-width:44px; min-height:44px/);
  assert.match(css, /:focus-visible \{ outline:2px solid/);
  assert.doesNotMatch(css, /@import|url\(|@font-face/);
  assert.doesNotMatch(source, /innerHTML|fetch\(|location\.|window\.|document\.addEventListener|Storage|console\.|#security|accesskey|dispatchEvent|\.activity|\.receipt|\.report/i);
});
