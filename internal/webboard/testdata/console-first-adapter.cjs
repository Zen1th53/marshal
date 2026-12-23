// Drives the first-use adapter against a live Board server started by
// TestConsoleFirstAdapter, through the Board's own request code cut from
// app.js. Protocol: the first stdin line is {base, token, verified}; each
// {"step": …} written to stdout waits for "ok" while the server's Board changes.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const readline = require('node:readline');
const vm = require('node:vm');

const read = name => fs.readFileSync('page/' + name, 'utf8');
const app = read('app.js');
const dataURL = text => 'data:text/javascript;base64,' + Buffer.from(text).toString('base64');

const lines = readline.createInterface({input: process.stdin})[Symbol.asyncIterator]();
async function next() {
  const {value, done} = await lines.next();
  assert.ok(!done, 'Go side closed the pipe');
  return value;
}

class Element {
  constructor(tag) {
    this.tag = tag;
    this.ownerDocument = document;
    this.children = [];
    this.attributes = {};
    this.text = '';
  }
  append(...children) { this.children.push(...children); }
  replaceChildren(...children) { this.children = children; }
  set textContent(text) { this.text = text; this.replaceChildren(); }
  get textContent() { return this.text + this.children.map(x => x.textContent).join(''); }
  set innerHTML(_) { assert.fail('HTML sink'); }
  setAttribute(name, value) { this.attributes[name] = value; }
  getAttribute(name) { return this.attributes[name]; }
  removeAttribute(name) { delete this.attributes[name]; }
  contains(node) { return this === node || this.children.some(x => x.contains(node)); }
  all(tag) { return (this.tag === tag ? [this] : []).concat(this.children.flatMap(x => x.all(tag))); }
  focus() { document.activeElement = this; }
}
const document = {createElement: tag => new Element(tag), activeElement: null};

function part(from, to) {
  const start = app.indexOf(from), end = app.indexOf(to, start + from.length);
  assert.ok(start >= 0 && end > start, 'app.js no longer has ' + from.trim());
  return app.slice(start, end);
}

async function run() {
  const config = JSON.parse(await next());
  const requests = [], timers = new Set(), writes = [];
  const slot = new Element('div'), composer = new Element('textarea');
  composer.focus();
  let ui, shown, view = {};

  const context = vm.createContext({
    token: config.token, loseSession() { throw new Error('session lost'); },
    async fetch(path, options) {
      requests.push(path);
      let r = await fetch(config.base + path, options);
      // A busy server has no frame yet; the page's stream would bring it.
      while (r.status === 503) {
        await new Promise(resolve => setTimeout(resolve, 25));
        r = await fetch(config.base + path, options);
      }
      return r;
    },
    onFrame(text) { context.frame = JSON.parse(text); shown = ui.update(context.frame, view); }
  });
  vm.runInContext([
    part('  function auth()', '  var newLinkMessage'),
    part('  function boardFetch', '  // spendLink'),
    part('  function refresh()', '  // act sends one action')
  ].join('\n'), context);

  // The card is a page script: give it the page's globals.
  Object.assign(globalThis, {document, window: globalThis,
    getSelection: () => null,
    cardTimers: {setTimeout: fn => { timers.add(fn); return fn; }, clearTimeout: fn => timers.delete(fn),
      setInterval: () => assert.fail('the card must not poll')}});
  // Only the page scripts get the counted timers; Node's own fetch keeps its.
  const counted = 'const {setTimeout, clearTimeout, setInterval} = globalThis.cardTimers;\n';
  Object.defineProperty(globalThis, 'navigator', {configurable: true,
    value: {clipboard: {writeText: async text => { writes.push(text); }}}});
  const source = read('console-first-adapter.js');
  const linked = source.replace('"./console-first.js"', JSON.stringify(dataURL(counted + read('console-first.js'))));
  assert.notEqual(linked, source, 'the adapter no longer imports the card');
  const {mountConsoleFirstAdapter} = await import(dataURL(counted + linked));

  let left = 0;
  const host = {leaveFocus() { left++; composer.focus(); }};
  ui = mountConsoleFirstAdapter(slot, host);
  const rows = () => slot.all('li').map(x => x.textContent);
  const hidden = why => {
    assert.equal(shown, false, why);
    assert.ok(slot.hidden, why);
    assert.equal(slot.textContent, '', why);
  };
  async function board(name) {
    process.stdout.write(JSON.stringify({step: name}) + '\n');
    assert.equal(await next(), 'ok', name);
    const before = requests.length;
    await context.refresh();
    assert.deepEqual(requests.slice(before), ['/api/board'], 'one frame read, nothing else');
    assert.doesNotMatch(slot.textContent, /private|token=/);
  }

  // Nothing is claimed before the first frame, without readiness data, while
  // the engines are still being checked, or when none is missing.
  assert.ok(slot.hidden);
  await board('no-data');
  assert.equal(context.frame.firstUse, undefined);
  hidden('no data');
  await board('checking');
  assert.equal(context.frame.firstUse.engines[0].state, 'unknown');
  hidden('still checking');
  await board('all-ready');
  hidden('nothing missing');

  // Only OpenCode is there: it is named as a worker, never as the Marshal.
  await board('only-opencode');
  assert.equal(shown, true);
  assert.equal(slot.all('h1')[0].textContent, '2 engines are missing.');
  assert.deepEqual(rows(), ['×Claudemissing', '×Codexmissing', '?Antigravitynot signed in', '✓OpenCode (worker only)ready']);
  // Each missing engine has its reason and Marshal's own install text. The
  // host offers no check, so there is no such button.
  const known = {Claude: 'https://code.claude.com/docs/en/setup', Codex: 'npm i -g @openai/codex'};
  // An address is opened by one press; only a command is there to copy.
  assert.deepEqual(slot.all('code').map(x => x.textContent), [known.Codex]);
  assert.deepEqual(slot.all('a').map(x => [x.textContent, x.href, x.target, x.rel]),
    [['How to install Claude', known.Claude, '_blank', 'noopener noreferrer']]);
  assert.doesNotMatch(slot.textContent, /never installs|PATH/);
  assert.deepEqual(slot.all('button').map(x => x.textContent), ['Copy']);
  const [second] = slot.all('button');
  await second.onclick();
  assert.deepEqual(writes.splice(0), [known.Codex]);
  assert.equal(second.textContent, 'Copied');
  assert.equal(timers.size, 1);
  assert.equal(document.activeElement, composer, 'the card took the focus');

  // The owner installed Claude: the next frame replaces the rows in place.
  await board('installed');
  assert.equal(slot.all('h1')[0].textContent, 'One engine is missing.');
  assert.equal(rows()[0], '✓Claudeready');
  const card = slot.children[0];
  await context.refresh();
  assert.equal(slot.children[0], card, 'an equal frame rebuilt the card');

  // A lost connection hides rows that may be out of date; the reconnect
  // brings one card back. Leaving the Console hides it too.
  const live = context.frame;
  shown = ui.update(live, {downAt: 1});
  hidden('disconnected');
  shown = ui.update(live, {active: false});
  hidden('another page');
  for (const broken of [null, undefined, {}, {v: 1, screen: 'ready'}, {...live, firstUse: {engines: 'x'}}]) {
    shown = ui.update(broken);
    hidden('no usable frame');
  }
  shown = ui.update(live);
  assert.equal(shown, true);
  assert.equal(slot.children.length, 1);

  // Everything the Console's empty screen gives way to replaces the card.
  for (const change of [{decision: {}}, {paused: {}}, {marshalSays: {text: 'Hello'}},
    {nowLine: {chatPrompt: 'x'}}, {nowLine: {chatStartup: 'x'}}, {nowLine: {chatQueued: true}},
    {top: {...live.top, inbox: 1}}, {screen: 'planning'}]) {
    shown = ui.update({...live, ...change});
    hidden(JSON.stringify(change));
  }
  await board('running');
  hidden('a run is on screen');
  await board('finished');
  hidden('the project has a result');

  // With a verified command the card shows that one command and its reason;
  // copying writes exactly it, and another project starts a clean card.
  await board('installed');
  const verified = {...context.frame, firstUse: config.verified};
  shown = ui.update(verified);
  const command = config.verified.guidance.copyCommand;
  assert.deepEqual(slot.all('code').map(x => x.textContent), [command]);
  assert.equal(slot.all('p')[0].textContent,
    config.verified.guidance.reason.replace(/^.*\bPATH\b.*$/, 'Codex is not installed on this computer.'));
  assert.doesNotMatch(slot.textContent, /sudo/);
  let [copy] = slot.all('button');
  copy.focus();
  await copy.onclick();
  assert.deepEqual(writes, [command]);
  assert.equal(copy.textContent, 'Copied');
  assert.equal(timers.size, 1);
  shown = ui.update({...verified, top: {...verified.top, project: 'third'}});
  assert.equal(timers.size, 0);
  assert.equal(slot.all('button')[0].textContent, 'Copy');
  assert.equal(left, 1, 'focus was not handed over with the old card');

  // The next live frame has its own install text.
  await board('other-project');
  assert.deepEqual(slot.all('code').map(x => x.textContent), [known.Codex]);

  // The notice that a program is missing does not hide the card. Another
  // waiting item does. Required programs are named, not counted as engines.
  const notice = {...live, top: {...live.top, inbox: 1}, inbox: {setup: true}};
  assert.equal(ui.update(notice), true);
  assert.equal(ui.update({...notice, top: {...live.top, inbox: 2}}), false);
  const headline = (...engines) => {
    ui.update({...live, firstUse: {engines}});
    return [slot.all('h1')[0].textContent, slot.all('h2')[0].textContent];
  };
  const missing = label => ({label, state: 'missing'}), curl = {...missing('curl'), required: true};
  assert.deepEqual(headline(curl), ['curl is missing.', 'Programs on this machine']);
  assert.deepEqual(headline(missing('A'), curl), ['One engine and curl are missing.', 'Programs on this machine']);
  assert.deepEqual(headline(missing('A'), missing('B'), missing('C'), {...curl, label: 'Git'}, curl),
    ['3 engines, Git and curl are missing.', 'Programs on this machine']);
  assert.deepEqual(headline(missing('A'), missing('B')), ['2 engines are missing.', 'Engines on this machine']);

  // Disposal with the focus inside and a timer running leaves nothing.
  ui.update(verified);
  [copy] = slot.all('button');
  copy.focus();
  await copy.onclick();
  assert.equal(timers.size, 1);
  ui.dispose();
  assert.equal(timers.size, 0);
  assert.equal(left, 2);
  assert.equal(document.activeElement, composer);
  shown = ui.update(verified);
  hidden('disposed');
  ui.dispose();

  // When the host can look again, one press asks once and nothing repeats.
  let checks = 0, answer;
  ui = mountConsoleFirstAdapter(slot, {recheck: () => { checks++; return new Promise((_, reject) => { answer = reject; }); }});
  ui.update(live);
  assert.equal(checks, 0);
  const check = slot.all('button').find(b => b.textContent === 'Check again');
  assert.equal(check.textContent, 'Check again');
  const pressed = check.onclick();
  await check.onclick();
  assert.equal(checks, 1);
  assert.equal(check.textContent, 'Checking…');
  answer(new Error('private'));
  await pressed;
  assert.equal(check.textContent, 'Check failed. Try again');
  assert.equal(timers.size, 0);
  assert.equal(checks, 1);
  ui.dispose();
  assert.equal(slot.textContent, '');

  // Continuing dismisses only the optional guidance for this project.
  ui = mountConsoleFirstAdapter(slot);
  assert.equal(ui.update(live), true);
  slot.all('button').find(b => b.className === 'first-continue').onclick();
  assert.equal(ui.update(live), false);
  assert.equal(ui.update(notice), true);
  assert.ok(!slot.all('button').some(b => b.className === 'first-continue'));
  ui.dispose();

  // Phones: the panel uses the full width and the buttons stay easy to hit.
  const css = read('console-first.css');
  assert.match(css, /@media \(max-width: 640px\) \{\s*\.console-first > div \{ margin-left: 0; \}/);
  assert.match(css, /max-width: 719px\) \{\s*\.console-first button \{ min-height: 44px; \}/);
}

run().then(() => process.exit(0), error => {
  console.error(error.stack || error.message);
  process.exit(1);
});
