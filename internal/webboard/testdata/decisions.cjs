// Every typed choice of a decision card is drawn and sent by its own id.
const fs = require('node:fs'), vm = require('node:vm'), assert = require('node:assert/strict');
const script = fs.readFileSync(process.argv[2] || 'page/app.js', 'utf8');
const sent = [];
const context = vm.createContext({ document: { addEventListener() {} }, terminalOnly: { c: 1, 7: 1, e: 1, q: 1, esc: 1 }, cap: s => s, act: (body, label) => { sent.push(body); return Promise.resolve(); } });
vm.runInContext(script.slice(script.indexOf('  function cardButtons('), script.indexOf('  function screenKey(')), context);

vm.runInContext(script.slice(script.indexOf('  var armedSafetyStop'), script.indexOf('  function button(')), context);
const ask = { kind: 'ask', revision: 'ask:1', actions: [], choices: ['a', 'b', 'c', 'd', 'e'].map((k, i) => ({ id: 'card.choose', value: 'ask:' + i, key: k, label: 'option ' + i, local: false })) };
context.frame = { decision: ask };
let buttons = vm.runInContext('cardButtons(frame)', context);
assert.equal(buttons.length, 5, 'an ask choice was dropped');
assert.ok(buttons.every(b => !b.local), 'an ask choice became local');

const change = { kind: 'change', revision: 'change:r:1', actions: [], choices: [{ id: 'change.apply', value: '', key: '⏎', label: 'apply this change' }, { id: 'change.keep', value: '', key: 'k', label: 'keep the current goal' }] };
context.frame = { decision: change };
buttons = vm.runInContext('cardButtons(frame)', context);
assert.equal(buttons[1].choice.id, 'change.keep');
assert.equal(buttons[1].local, false, 'keep the current goal became the local comment button');
vm.runInContext('decide(cardButtons(frame)[1].choice)', context);
assert.equal(sent[0].action, 'decide');
assert.equal(sent[0].choice, 'change.keep');
assert.equal(sent[0].cardRevision, 'change:r:1');

const inbox = { kind: 'inbox', revision: 'inbox:A-1', actions: [], choices: [
  { id: 'inbox.decide', value: 'allow', key: 'a', label: 'allow' }, { id: 'inbox.decide', value: 'deny', key: 'd', label: 'deny' },
  { id: 'inbox.inspect', value: '', key: '⏎', label: 'inspect the request' }, { id: 'inbox.return', value: '', key: 'r', label: 'return with a reason' }] };
context.frame = { decision: inbox };
assert.deepEqual(Array.from(vm.runInContext('cardButtons(frame)', context), b => b.label), ['allow', 'deny', 'inspect the request', 'return with a reason']);

const plan = { kind: 'plan', revision: 'plan:r:p:D1', plan: { digest: 'D1', tasks: [] }, actions: [], choices: [
  { id: 'from-you.decide', value: 'allow', key: '⏎/y', label: 'Approve the plan' }, { id: 'from-you.decide', value: 'deny', key: 'n', label: 'Not now' }] };
context.frame = { decision: plan };
buttons = vm.runInContext('cardButtons(frame)', context);
assert.equal(buttons.length, 2, 'the plan card lost a button');
assert.ok(buttons.every(b => !b.local), 'a plan choice became local');
vm.runInContext('decide(cardButtons(frame)[0].choice)', context);
assert.equal(sent[1].planDigest, 'D1', 'the approval does not carry the plan digest');

// Recovery stays on the paused card. Stop lives in the toolbar.
context.frame = { paused: { actions: [{ key: '⏎', label: 'retry' }, { key: 'w', label: 'wait' }, { key: 'd', label: 'raw error' }, { key: 'x', label: 'stop the run' }] } };
assert.equal(vm.runInContext('cardButtons(frame)', context).length, 3, 'the paused card still carries a second Stop');

async function architectureChoice() {
  // Use the real action handler and a legacy linked response to make sure
  // the Board still navigates without looking up or creating a link element.
  const choice = { id: 'architecture.open', key: 'a', label: 'Show the review here' };
  Object.assign(context, {
    frame: { decision: { kind: 'architecture', revision: 'arch:1', choices: [choice] }, act: { card: 'proposal', tokens: { 'choice:architecture.open/': 'token' } } },
    location: { hash: '#home' }, route: { name: 'home' },
    auth: () => ({}), feedback() {}, render() {}, refresh: async () => {},
    $: id => assert.fail('the action touched a page element: ' + id),
  });
  vm.runInContext(script.slice(script.indexOf('  function act(body'), script.indexOf('  function send()')), context);
  for (const status of [409, 200]) {
    context.boardFetch = async (path, options) => {
      assert.equal(path, '/api/act');
      assert.equal(JSON.parse(options.body).choice, 'architecture.open');
      return { status, json: async () => ({ status: 'started', link: 'legacy-review-link' }) };
    };
    assert.equal(await vm.runInContext('decide(cardButtons(frame)[0].choice)', context), status === 200);
    assert.equal(context.location.hash, status === 200 ? '#architecture' : '#home');
  }
}
architectureChoice().catch(error => { console.error(error); process.exitCode = 1; });
