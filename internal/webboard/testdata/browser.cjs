// The page in a real browser: what only a layout engine and its clock can show.
// The Go test gives the path of the browser as the argument, and the Board's
// files, policy and one real frame on the standard input.
const assert = require('node:assert/strict');
const {spawn} = require('node:child_process');
const fs = require('node:fs');
const http = require('node:http');
const os = require('node:os');
const path = require('node:path');
const {after, before, test} = require('node:test');

const input = JSON.parse(fs.readFileSync(0, 'utf8'));
const base = JSON.stringify(input.frame);
let frame, streams = new Set(), posts = [], typedBars = true;

const board = http.createServer((q, r) => {
  const at = new URL(q.url, 'http://board').pathname;
  const reply = (type, body) => { r.writeHead(200, {'Content-Type': type, 'Content-Security-Policy': input.policy, 'Cache-Control': 'no-store'}); r.end(body); };
  if (input.files[at]) {
    const [name, type] = input.files[at];
    let body = fs.readFileSync(name);
    // An older browser knows no typed attr() and takes the other rule.
    if (at === '/app.css' && !typedBars) {
      const rule = '@supports (transform: scaleX(attr(';
      assert.ok(body.includes(rule));
      body = body.toString().replace(rule, '@supports (display: synthetic-unknown) and (transform: scaleX(attr(');
    }
    return reply(type, body);
  }
  if (at === '/api/events') {
    r.writeHead(200, {'Content-Type': 'text/event-stream', 'Cache-Control': 'no-store'});
    streams.add(r);
    r.on('close', () => streams.delete(r));
    return r.write(event());
  }
  let sent = '';
  q.on('data', part => { sent += part; }).on('end', () => {
    if (at === '/api/session') return reply('application/json', '{"session":"synthetic-session"}');
    if (at === '/api/board') return reply('application/json', JSON.stringify(frame));
    if (q.method === 'POST' && at === '/api/conversation') {
      const body = JSON.parse(sent), message = frame.conversation.queue.find(m => m.id === body.message);
      posts.push(body);
      return reply('application/json', JSON.stringify({status: 'done', text: 'Done.',
        ...(body.action === 'text' ? {message: message.text, revision: message.revision} : {})}));
    }
    if (q.method === 'POST' && at === '/api/act') {
      const body = JSON.parse(sent);
      posts.push(body);
      return reply('application/json', JSON.stringify(body.preview ? {status: 'preview', confirmation: {nonce: 'synthetic'}} : {status: 'started', text: 'Started.'}));
    }
    if (at === '/api/details') return reply('application/json', JSON.stringify({run: 'RUN-1', tasks: [{task: 'T1', title: 'The parser', state: 'merged', diffId: 'diff/T1'}]}));
    if (at === '/api/details/page') return reply('application/json', JSON.stringify({text: 'diff --git a/a.py b/a.py\n@@ -0,0 +1,60 @@\n' + '+a line\n'.repeat(60)}));
    reply('application/json', '{}');
  });
});
const event = () => 'event: board\ndata: ' + JSON.stringify(frame) + '\n\n';

let browser, profile, socket, session, count = 0, origin;
const waiting = new Map();
function command(method, params = {}, at = session) {
  return new Promise((resolve, reject) => {
    waiting.set(++count, {resolve, reject, method});
    socket.send(JSON.stringify({id: count, method, params, sessionId: at}));
  });
}
// run evaluates in the page and gives back the value.
async function run(code, ...args) {
  const text = typeof code === 'function' ? `(${code})(...${JSON.stringify(args)})` : code;
  const {result, exceptionDetails: failed} = await command('Runtime.evaluate', {expression: text, awaitPromise: true, returnByValue: true});
  if (failed) throw new Error(failed.exception?.description || failed.text);
  return result.value;
}
async function until(what, code, ...args) {
  for (const end = Date.now() + 10_000; Date.now() < end; await new Promise(resolve => setTimeout(resolve, 20))) {
    const value = await run(code, ...args).catch(() => null);
    if (value) return value;
  }
  assert.fail('waited too long for ' + what);
}
const size = (width, height, scale = 1) => command('Emulation.setDeviceMetricsOverride', {width, height, deviceScaleFactor: scale, mobile: false});
let theme = 'dark', calm = false;
const media = () => command('Emulation.setEmulatedMedia', {features: [
  {name: 'prefers-color-scheme', value: theme}, {name: 'prefers-reduced-motion', value: calm ? 'reduce' : 'no-preference'}]});

// open loads the page at a hash with a new link, as the owner does.
async function open(hash, change = () => {}) {
  frame = JSON.parse(base);
  change(frame);
  posts = [];
  await command('Page.navigate', {url: 'about:blank'});
  await command('Page.navigate', {url: origin + '/?t=synthetic-link' + hash});
  await until('the first frame', () => document.getElementById('t-limits')?.children.length && document.fonts.status === 'loaded');
}
// push sends the next frame of the open page.
function push(change) {
  change(frame);
  for (const r of streams) r.write(event());
}

before(async () => {
  await new Promise(resolve => board.listen(0, '127.0.0.1', resolve));
  origin = 'http://127.0.0.1:' + board.address().port;
  profile = fs.mkdtempSync(path.join(os.tmpdir(), 'synthetic-browser-'));
  browser = spawn(process.argv[2], ['--headless', '--remote-debugging-port=0', '--user-data-dir=' + profile, '--no-first-run',
    '--disable-gpu', '--disable-extensions', '--disable-background-networking', '--hide-scrollbars', 'about:blank'], {stdio: ['ignore', 'ignore', 'pipe']});
  const address = await new Promise((resolve, reject) => {
    let said = '';
    browser.stderr.on('data', part => {
      const found = /DevTools listening on (\S+)/.exec(said += part);
      if (found) resolve(found[1]);
    });
    browser.on('error', reject);
    browser.on('exit', code => reject(new Error('the browser ended with ' + code + ': ' + said.slice(-500))));
  });
  socket = new WebSocket(address);
  socket.onmessage = ({data}) => {
    const answer = JSON.parse(data), asked = waiting.get(answer.id);
    if (!asked) return;
    waiting.delete(answer.id);
    if (answer.error) asked.reject(new Error(asked.method + ': ' + answer.error.message));
    else asked.resolve(answer.result);
  };
  await new Promise((resolve, reject) => { socket.onopen = resolve; socket.onerror = reject; });
  const {targetId} = await command('Target.createTarget', {url: 'about:blank'});
  ({sessionId: session} = await command('Target.attachToTarget', {targetId, flatten: true}));
  await command('Page.enable');
  await media();
}, {timeout: 60_000});

after(async () => {
  socket?.close();
  if (browser && browser.exitCode === null) {
    const ended = new Promise(resolve => browser.on('exit', resolve));
    browser.removeAllListeners('exit').on('exit', () => {});
    browser.kill();
    await Promise.race([ended, new Promise(resolve => setTimeout(resolve, 3000))]);
  }
  for (const r of streams) r.end();
  board.close();
  if (profile) fs.rmSync(profile, {recursive: true, force: true, maxRetries: 5});
});

// click presses the middle of a button that stands still with nothing over it.
async function click(what, find, ...args) {
  const at = await until(what, `(async () => {
    const el = (${find})(...${JSON.stringify(args)});
    if (!el || el.disabled) return null;
    el.scrollIntoView({block: 'nearest'});
    const place = () => { const b = el.getBoundingClientRect(); return {x: b.x + b.width / 2, y: b.y + b.height / 2}; }, was = place();
    await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
    const now = place();
    return was.x === now.x && was.y === now.y && el.contains(document.elementFromPoint(now.x, now.y)) && now;
  })()`);
  for (const type of ['mousePressed', 'mouseReleased']) await command('Input.dispatchMouseEvent', {type, ...at, button: 'left', clickCount: 1});
}
// middle is the place of a button, and press a click there, whatever is there now.
const middle = text => run(text => {
  const b = [...document.querySelectorAll('#console-attention button')].find(el => el.textContent === text).getBoundingClientRect();
  return {x: b.x + Math.min(b.width / 2, 30), y: b.y + b.height / 2};
}, text);
const under = at => run(at => document.elementFromPoint(at.x, at.y)?.closest('button')?.textContent || '', at);
async function press(at, clickCount) {
  for (const type of ['mousePressed', 'mouseReleased']) await command('Input.dispatchMouseEvent', {type, ...at, button: 'left', clickCount});
}
const pause = ms => new Promise(resolve => setTimeout(resolve, ms));
const labelled = label => [...document.querySelectorAll('#console-shell button, #console-shell textarea')].find(el => el.getAttribute('aria-label') === label && el.checkVisibility());
const withText = text => [...document.querySelectorAll('#console-shell button')].find(el => el.textContent === text && el.checkVisibility());

// outside names what is drawn past the window's edges, or past a label's own
// box. A part that scrolls or shortens its text by design is left out.
const outside = under => {
  const found = [], width = document.documentElement.clientWidth;
  if (document.documentElement.scrollWidth > width) found.push('the page scrolls sideways: ' + document.documentElement.scrollWidth);
  for (const el of document.querySelectorAll(under + ', ' + under + ' *')) {
    if (!el.checkVisibility({visibilityProperty: true}) || el.closest('svg') || el.closest('.skip,.sr-only,.visually-hidden')) continue;
    let held = false;
    for (let up = el.parentElement; up; up = up.parentElement) held ||= up !== document.body && up !== document.documentElement && getComputedStyle(up).overflowX !== 'visible';
    const box = el.getBoundingClientRect(), name = el.tagName + '.' + el.className + ' ' + (el.textContent || '').trim().slice(0, 30);
    if (!held && box.width && (box.right > width + 1 || box.left < -1)) found.push(name + ' ' + Math.round(box.left) + '-' + Math.round(box.right));
    if (el.tagName === 'BUTTON' && getComputedStyle(el).textOverflow !== 'ellipsis' && el.scrollWidth > el.clientWidth + 1) found.push('cut: ' + name);
  }
  return found;
};

// contrast is the ratio of a part's colour to what is painted behind it.
const contrast = (selector, property) => {
  const paint = color => {
    const c = Object.assign(document.createElement('canvas'), {width: 1, height: 1}).getContext('2d', {willReadFrequently: true});
    c.fillStyle = color;
    c.fillRect(0, 0, 1, 1);
    return [...c.getImageData(0, 0, 1, 1).data];
  };
  const el = document.querySelector(selector), [from, pseudo] = property.split('::').reverse();
  let behind = property.startsWith('border') ? el.parentElement : el;
  while (paint(getComputedStyle(behind).backgroundColor)[3] < 255) behind = behind.parentElement;
  const light = ([r, g, b]) => [r, g, b].map(v => v / 255).map(v => v <= .04045 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4).reduce((sum, v, i) => sum + v * [.2126, .7152, .0722][i], 0);
  const [a, b] = [paint(getComputedStyle(el, pseudo && '::' + pseudo)[from]), paint(getComputedStyle(behind).backgroundColor)].map(light);
  return (Math.max(a, b) + .05) / (Math.min(a, b) + .05);
};

const box = selector => { const b = document.querySelector(selector)?.getBoundingClientRect(); return b && {left: b.left, right: b.right, top: b.top, bottom: b.bottom}; };
const ready = () => until('the composer', () => document.querySelector('#console-composer .cc-input')?.checkVisibility() && document.querySelector('#console-status .cs-item')
  && document.querySelector('#console-composer .console-delivery')?.checkVisibility());

async function openEditor() {
  await ready();
  await until('the editor', () => { const open = document.getElementById('console-edit-status'); if (open.hidden) return false; open.click(); return document.querySelector('.cs-editor')?.open; });
  await until('the editor to stand', () => !document.querySelector('.cs-editor').getAnimations().length);
}

test('one 760 px column holds the heading, the conversation and the composer', async () => {
  await size(1440, 900);
  await open('#console');
  await ready();
  const [heading, row] = [await run(box, '#console-lead'), await run(box, '#console-composer .cc-row')];
  assert.deepEqual([heading.left, heading.right, row.left, row.right], [360, 1080, 360, 1080]);
  assert.deepEqual(await run(outside, '#console-shell'), []);
});

for (const [width, height] of [[1440, 900], [390, 844]]) {
  test(`the status line editor fits a window of ${width}x${height} and keeps what became of a choice in view`, async () => {
    await size(width, height);
    await open('#console');
    await openEditor();
    const editor = await run(box, '.cs-editor');
    assert.ok(editor.left >= 0 && editor.right <= width && editor.top >= 0 && editor.bottom <= height, JSON.stringify(editor));
    assert.ok(await run(() => { const e = document.querySelector('.cs-editor'); return e.scrollWidth <= e.clientWidth; }), 'the editor scrolls sideways');
    assert.deepEqual(await run(outside, '.cs-editor'), []);
    for (const end of [0, 1e6]) {
      const save = await run(to => {
        document.querySelector('.cs-editor').scrollTop = to;
        const bar = document.querySelector('.cs-save'), b = bar.getBoundingClientRect();
        return {top: b.top, bottom: b.bottom, hit: bar.contains(document.elementFromPoint(b.x + b.width / 2, b.y + b.height / 2))};
      }, end);
      assert.ok(save.top >= 0 && save.bottom <= height && save.hit, JSON.stringify(save));
    }
  });
}

test('no view is wider than a phone', async () => {
  await size(390, 844);
  for (const hash of ['#console', '#home', '#work', '#architecture', '#memory', '#team', '#activity', '#settings', '#settings/report']) {
    await open(hash);
    await run(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    assert.deepEqual(await run(outside, 'body'), [], hash);
  }
});

test('the message box and its edge stand out in both themes', async () => {
  await size(1440, 900);
  for (theme of ['light', 'dark']) {
    await media();
    await open('#console');
    await ready();
    assert.equal(await run(() => document.documentElement.dataset.theme), theme);
    for (const [selector, property, least] of [['.cc-row', 'borderTopColor', 3], ['.cc-input', 'color', 4.5], ['.cc-input', 'placeholder::color', 4.5],
      ['.cc-submit', 'color', 4.5], ['.console-functions button', 'color', 4.5], ['.cc-item span', 'color', 4.5], ['.cc-item button', 'color', 4.5]]) {
      const ratio = await run(contrast, '#console-composer ' + selector, property);
      assert.ok(ratio >= least, `${theme} ${selector} ${property}: ${ratio}`);
    }
  }
});

for (const [name, width, height, scale] of [['320 px wide', 320, 640, 2], ['at 200 % zoom', 640, 450, 2]]) {
  test(`the message box is whole in a window ${name}`, async () => {
    await size(width, height, scale);
    await open('#console');
    await ready();
    assert.deepEqual(await run(outside, '#console-composer'), []);
    await run(() => { const input = document.querySelector('.cc-input'); input.focus(); document.execCommand('insertText', false, 'A longer message that needs several lines in a narrow window. '.repeat(3)); });
    assert.deepEqual(await run(outside, '#console-composer'), []);
    const [row, send] = [await run(box, '#console-composer .cc-row'), await run(box, '#console-composer .cc-submit')];
    assert.ok(row.top >= 0 && row.bottom <= height && send.left >= row.left && send.right <= row.right && send.bottom <= row.bottom + 1, JSON.stringify([row, send]));
  });
}

test('the messages that wait are changed with the mouse and the keyboard', async () => {
  for (const [width, height] of [[1440, 900], [390, 844]]) {
    await size(width, height);
    await open('#console');
    await ready();
    assert.ok(await run(() => { const list = document.querySelector('.console-delivery'); return list.scrollWidth <= list.clientWidth; }), 'the list scrolls sideways');
    const first = 'Look at the parser first and say what you would change.', second = 'Then run the tests of the package.';
    const sent = action => posts.find(p => p.action === action);
    await click('Send now', labelled, 'Send now: ' + first);
    await until('the answer', () => document.querySelector('.console-delivery .cc-feedback').textContent === 'Done.');
    assert.equal(sent('send-now').message, 'm1');
    push(f => { f.conversation.queue.shift(); });
    await until('two messages', () => document.querySelector('.console-delivery').innerText.includes('2 messages wait'));

    await click('Edit', labelled, 'Edit: ' + second);
    await until('the text to edit', text => document.activeElement.value === text, second);
    await command('Input.insertText', {text: ' Twice.'});
    await click('Save', withText, 'Save');
    await until('the end of the edit', () => ![...document.querySelectorAll('.console-delivery textarea')].length);
    assert.equal(sent('edit').message, 'm2');
    assert.match(sent('edit').text, /Twice\./);

    await click('Remove', labelled, 'Remove: ' + second);
    await click('Keep', labelled, 'Keep: ' + second);
    assert.equal(sent('remove'), undefined);
    await click('Remove', labelled, 'Remove: ' + second);
    await pause(600); // An answer that asks first takes no press at once.
    await click('Remove for good', labelled, 'Remove for good: ' + second);
    await until('the answer', () => document.querySelector('.console-delivery .cc-feedback').textContent === 'Done.');
    assert.equal(sent('remove').message, 'm2');
    assert.deepEqual(await run(outside, '#console-composer'), []);
  }
});

// The status line's motion, watched at a twentieth of its speed: the length
// that a style asks for stays the same.
const speed = playbackRate => command('Animation.setPlaybackRate', {playbackRate});
async function openLine(change = () => {}, gauges = true) {
  await open('#console', f => {
    const c = f.settingsActions.console;
    c.preference.layout = c.preference.layout.map(item => ({...item, enabled: ['mode', 'engine', 'limits', 'ctx'].includes(item.id)}));
    change(f);
  });
  await ready();
  if (gauges) await until('the gauges', () => document.querySelector('#console-status .cs-meter')?.checkVisibility());
  await run(() => {
    window.started = [];
    const animate = Element.prototype.animate;
    Element.prototype.animate = function (...args) { if (this.closest('.cs-line')) window.started.push('animate'); return animate.apply(this, args); };
    document.addEventListener('animationstart', e => { if (e.target.closest?.('.cs-line')) window.started.push(e.animationName); });
  });
}
const limits = used => f => {
  const l = f.console.status.limits;
  for (const key of ['full', 'medium', 'short']) l[key] = l[key].replace(/5h \d+% used/, '5h ' + used + '% used');
};
const shows = text => document.querySelector('#console-status .cs-item[data-id="limits"]').textContent.includes(text);
const still = () => !document.querySelector('.cs-line .cs-change') && !document.querySelector('.cs-line').getAnimations({subtree: true}).length;

test('an old reading fades out where the new one fades in, and the gauge fills beside them', async () => {
  await command('Animation.enable');
  await size(1440, 900);
  await openLine();
  await speed(.05);
  push(limits(60));
  await until('the change', () => document.querySelector('.cs-line .cs-change'));
  const middle = await until('its middle', () => {
    const layer = document.querySelector('.cs-line .cs-change'), now = layer.firstChild;
    const [out, into] = [getComputedStyle(layer, '::before'), getComputedStyle(now)];
    if (!(out.opacity > .1 && out.opacity < .9 && into.opacity > .1 && into.opacity < .9)) return null;
    const time = a => [a.effect.getTiming().duration, a.startTime];
    const fades = layer.getAnimations({subtree: true}).filter(a => /^cs-value/.test(a.animationName)).map(time);
    const fill = document.querySelector('.cs-line .cs-meter i').getAnimations().map(a => [a.effect.getTiming().duration, a.effect.getKeyframes().map(k => k.transform)]);
    return {before: out.content, after: now.textContent, place: out.position + ' ' + out.top + ' ' + out.left, fades, fill};
  });
  assert.match(middle.before, /58% left/);
  assert.match(middle.after, /40% left/);
  assert.equal(middle.place, 'absolute 0px 0px');
  assert.deepEqual(middle.fades.map(f => f[0]), [160, 160]);
  assert.equal(middle.fades[0][1], middle.fades[1][1], 'both fades start together');
  assert.deepEqual(middle.fill, [[400, ['scaleX(0.58)', 'scaleX(0.4)']]]);
  await speed(1);
  await until('the end', still);
});

test('a window that changes its size moves nothing on the status line twice', async () => {
  await size(1440, 900);
  await openLine();
  push(limits(60));
  await until('the new reading', shows, '40% left');
  await until('the end', still);
  const places = () => [...document.querySelectorAll('#console-status .cs-item')].filter(el => el.checkVisibility()).map(el => [el.dataset.id, el.getBoundingClientRect().left, el.getBoundingClientRect().right]);
  const at = await run(places), before = await run(() => started.length);
  assert.ok(before > 0);
  for (const width of [1300, 1100, 900, 700, 500, 390, 700, 1100, 1440]) {
    await size(width, 900);
    await until('the new width', width => innerWidth === width, width);
    await run(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    const now = await run(places);
    now.forEach(([id, left, right], i) => assert.ok(right <= width && (!i || left >= now[i-1][2] - .5), `${id} at ${width}: ${left}-${right}`));
    assert.ok(await run(still));
  }
  assert.deepEqual(await run(places), at);
  assert.equal(await run(() => started.length), before);
});

test('items change their places in a narrow window without covering each other', async () => {
  await size(390, 844);
  await openLine(f => { f.settingsActions.console.preference.layout.find(x => x.id === 'limits').enabled = false; f.settingsActions.console.preference.layout.find(x => x.id === 'tokens').enabled = true; }, false);
  const order = () => [...document.querySelectorAll('#console-status .cs-item')].filter(el => el.checkVisibility()).map(el => [el.dataset.id, el.getBoundingClientRect().left, el.getBoundingClientRect().right]);
  const first = await run(order);
  push(f => {
    const c = f.settingsActions.console;
    c.revision++;
    c.preference.layout = [...c.preference.layout].reverse();
  });
  await until('the new order', was => {
    const now = [...document.querySelectorAll('#console-status .cs-item')].map(el => el.dataset.id).join();
    return now !== was;
  }, first.map(x => x[0]).join());
  const now = await run(order);
  now.forEach(([id, left, right], i) => assert.ok(right <= 390 && (!i || left >= now[i-1][2] - .5), `${id}: ${left}-${right}`));
});

test('Reduce motion is followed while the page is open', async () => {
  await size(1440, 900);
  calm = false;
  await media();
  await openLine();
  calm = true;
  await media();
  const before = await run(() => started.length);
  push(limits(60));
  await until('the reading without motion', shows, '40% left');
  assert.ok(await run(still));
  assert.equal(await run(() => started.length), before);
  calm = false;
  await media();
  push(limits(70));
  await until('the reading with motion', shows, '30% left');
  await until('its motion', before => started.length > before, before);
});

test('a bar is as long with the typed attr() as in a browser without it', async () => {
  await size(1440, 900);
  const window5h = f => f.limits.find(l => l.provider === 'claude').rows.find(r => r.window === '5h' && !r.family);
  const bars = () => [...document.querySelectorAll('.bar')].filter(b => b.checkVisibility()).map(b => {
    const whole = b.getBoundingClientRect(), fill = b.firstElementChild.getBoundingClientRect();
    return [b.getAttribute('aria-label'), b.getAttribute('aria-valuenow'), Math.round(100 * fill.width / whole.width)];
  });
  const seen = {};
  for (typedBars of [true, false]) {
    await open('#team');
    // The Console stands in front of the older page that holds these bars.
    await run(() => { document.getElementById('board-shell').hidden = document.getElementById('s-team').hidden = false; });
    assert.equal(await run(() => getComputedStyle(document.querySelector('.bar')).getPropertyValue('--bar-fill') !== ''), typedBars);
    const read = async left => {
      await until('the bar', left => { const b = document.querySelector('#t-limits .bar'); return left < 0 ? b.getAttribute('aria-valuenow') !== '58' : b.getAttribute('aria-valuenow') === String(left); }, left);
      await until('the bars to stand', () => !document.getAnimations().some(a => a.effect.target.closest('.bar')));
      return run(bars);
    };
    const known = await read(58);
    push(f => { window5h(f).percentLeft = -1; });
    const absent = await read(-1);
    push(f => { window5h(f).percentLeft = 23; });
    const restored = await read(23);
    // The page takes a bar without a reading away, so one is emptied by hand.
    const width = value => run(value => {
      const bar = document.querySelector('#t-limits .bar'), fill = bar.firstElementChild;
      if (value === null) bar.removeAttribute('aria-valuenow'); else bar.setAttribute('aria-valuenow', value);
      fill.style.width = (value || 0) + '%';
      fill.getAnimations().forEach(a => a.finish());
      return Math.round(100 * fill.getBoundingClientRect().width / bar.getBoundingClientRect().width);
    }, value);
    const byHand = [await width('23'), await width(null), await width('23')];
    assert.deepEqual(byHand, [23, 0, 23]);
    seen[typedBars] = {known, absent, restored};
  }
  typedBars = true;
  assert.deepEqual(seen[true], seen[false]);
  const all = Object.values(seen[true]).flat();
  assert.ok(all.length > 20);
  for (const [name, value, drawn] of all) assert.ok(Math.abs(drawn - Number(value || 0)) <= 1, `${name}: ${value} is drawn as ${drawn}`);
});

// ---- an answer counts only when that button was meant.

const waits = (attention, change) => f => {
  f.console.mode = 'auto';
  f.console.attention = {remaining: 0, ...attention};
  delete f.console.quietResult;
  f.currentRunId = 'RUN-1';
  f.act = {...f.act, card: 'synthetic-card', tokens: {}};
  f.decision = f.paused = undefined;
  f.approvals = [];
  change(f);
};
const deliver = waits({kind: 'decision'}, f => {
  f.decision = {kind: 'delivery', title: 'Deliver to main', summary: '1 file changed', revision: 'd1',
    choices: [['allow', 'Deliver'], ['deny', 'Not now']].map(([value, label]) => ({id: 'from-you.decide', value, label}))};
  f.inbox = {...f.inbox, lines: ['Deliver to main'], open: ['']};
  f.act.tokens = {'choice:from-you.decide/allow': 'one', 'choice:from-you.decide/deny': 'two'};
});
const permission = waits({kind: 'approval'}, f => {
  f.approvals = [{id: 'A1', taskId: 'T2', awaiting: 'owner', status: 'requested', reason: 'The task asks for the network.', command: 'fetch'}];
  f.settingsActions.capabilities = [{op: 'task/approve-task', target: {kind: 'task', id: 'T2'}, runId: 'RUN-1', attemptId: 'a1', approvalId: 'A1', revision: 1, token: 'cap'}];
});

for (const [name, second] of [['the second click of a double-click', 2], ['a click right after the buttons moved', 1]]) {
  test(name + ' on Open diff delivers nothing', async () => {
    let covered = false; // Another button stood under the mouse at least once.
    for (const [width, height] of [[900, 640], [1440, 900], [390, 600]]) {
      await size(width, height);
      await open('#console', deliver);
      await until('Open diff', withText, 'Open diff');
      await pause(600);
      const at = await middle('Open diff');
      assert.equal(await under(at), 'Open diff');
      const stood = await middle('Deliver');
      await press(at, 1);
      await until('the diff', () => document.querySelector('.ca-diff').innerText.includes('a line'));
      const now = await under(at);
      covered ||= /diff|Deliver/.test(now);
      await press(at, second);
      await pause(100);
      assert.deepEqual(posts, [], `${width}x${height}: ${now || 'nothing'} was under the mouse`);
      assert.deepEqual(await middle('Deliver'), stood, 'the diff opens and closes above the answers');
      // Nor is Deliver itself, straight after something moved it.
      const lift = by => run(by => { document.querySelector('.ca-card').style.translate = by; }, by);
      await lift('0 -24px');
      await press(await middle('Deliver'), second);
      await pause(100);
      assert.deepEqual(posts, [], `${width}x${height}: Deliver had just moved`);
      await lift('');
      // The button keeps its place, so a separate click there closes the diff.
      if (second === 2) assert.ok(await run(() => document.querySelector('.ca-diff').innerText.includes('a line')), 'the diff closed again');
      await pause(600);
      await click('Deliver', withText, 'Deliver');
      await until('the answer', () => /Started|Marshal is on it/.test(document.querySelector('.ca-status').textContent));
      await pause(100);
      assert.deepEqual(posts.map(p => [p.choice, p.value, p.token]), [['from-you.decide', 'allow', 'one']]);
    }
    assert.ok(covered);
  });
}

// The button names its answer in full, so one press sends it.
test('a double-click on an answer sends it once', async () => {
  for (const [width, height] of [[1440, 900], [900, 640], [390, 600]]) {
    await size(width, height);
    await open('#console', permission);
    await until('Approve', withText, 'Approve');
    await pause(600);
    const at = await middle('Approve');
    await press(at, 1);
    await press(at, 2);
    await until('the answer', () => !document.querySelector('.ca-status').textContent.includes('Sending') && document.querySelector('.ca-status').textContent);
    await pause(200);
    assert.equal(posts.filter(p => !p.preview).length, 1, `${width}x${height}`);
    assert.equal(posts.find(p => !p.preview).op, 'task/approve-task');
  }
});

// The handle of the thinking bar stands on the chosen level, follows the
// pointer, and comes to rest on the nearest level.
test('the round handle of the thinking bar follows the hand and rests on a level', async () => {
  await size(1440, 900);
  await open('#console');
  await ready();
  await run(() => new Promise((resolve, reject) => {
    const script = document.createElement('script');
    script.src = '/console-level.js';
    script.onload = resolve;
    script.onerror = reject;
    document.head.append(script);
  }));
  await run(() => {
    const list = ['low', 'medium', 'high', 'max'].map(id => ({id, name: id})), chosen = [];
    const level = consoleLevel(() => list, o => chosen.push(o.id));
    window.bar = {element: level.element, chosen};
    level.element.style.cssText = 'position:fixed;z-index:99;left:100px;top:100px;width:320px';
    document.getElementById('console-shell').append(level.element);
    level.update(list, 1, true);
  });
  const look = () => run(() => {
    const at = el => { const b = el.getBoundingClientRect(); return b.x + b.width / 2; }, {element, chosen} = window.bar;
    const handle = at(element.querySelector('.cl-knob')), word = element.querySelector('.cl-word').getBoundingClientRect();
    return {handle, dots: [...element.querySelectorAll('.cl-dots i')].map(at), chosen: [...chosen], level: element.getAttribute('aria-valuetext'),
      clear: word.right < handle - 10 || word.left > handle + 10};
  });
  const near = (a, b, what) => assert.ok(Math.abs(a - b) <= 1, what + ': ' + a + ' and ' + b);
  await until('the bar', () => window.bar.element.querySelector('.cl-knob').getBoundingClientRect().x > 120);
  await pause(300);
  let now = await look();
  near(now.handle, now.dots[1], 'at rest');
  assert.ok(now.clear, 'the name lies under the handle');
  // A finger finds it a little above the bar too.
  assert.equal(await run(x => window.bar.element.contains(document.elementFromPoint(x, 96)), now.handle), true);
  const mouse = (type, x) => command('Input.dispatchMouseEvent', {type, x, y: 114, button: 'left', buttons: type === 'mouseReleased' ? 0 : 1, clickCount: 1});
  await mouse('mousePressed', now.handle);
  await mouse('mouseMoved', now.dots[3] - 25);
  await pause(250);
  now = await look();
  assert.ok(now.handle > now.dots[2] + 20 && now.handle < now.dots[3], 'it does not follow the hand: ' + JSON.stringify(now));
  assert.deepEqual(now.chosen, [], 'chosen before the hand lets go');
  await mouse('mouseReleased', now.dots[3] - 25);
  await pause(450);
  now = await look();
  near(now.handle, now.dots[3], 'let go');
  assert.deepEqual(now.chosen, ['max']);
  await run(() => window.bar.element.focus());
  for (const type of ['keyDown', 'keyUp']) await command('Input.dispatchKeyEvent', {type, key: 'ArrowLeft', code: 'ArrowLeft', windowsVirtualKeyCode: 37});
  await pause(400);
  now = await look();
  near(now.handle, now.dots[2], 'the arrow');
  assert.equal(now.level, 'high');
  assert.ok(now.clear, 'the name lies under the handle');
});

// The owner chooses in Settings how the sections stand. The rail holds them in
// sight, its M opens the rest, and the choice is there after a reload.
test('the sections stand as a menu or as a rail of icons, and the page remembers which', async () => {
  const opened = () => [...document.querySelectorAll('#console-nav button')].filter(b => b.checkVisibility({visibilityProperty: true})).map(b => b.dataset.section || b.dataset.tool || b.textContent);
  await size(1280, 800);
  await open('#console');
  await ready();
  await until('the menu', () => document.getElementById('console-nav').dataset.mode === 'sheet');
  try {
    await run(() => localStorage.setItem('marshal-board-sections', 'icons'));
    await open('#console');
    await ready();
    await until('the rail', () => document.getElementById('console-nav').dataset.mode === 'rail');
    const rail = await run(opened);
    assert.ok(['chat', 'tasks', 'architecture', 'team', 'settings', 'report'].every(id => rail.includes(id)), rail.join());
    const before = await run(() => document.querySelector('[data-section="tasks"]').getBoundingClientRect().toJSON());
    assert.ok(before.x >= 0 && before.right <= 60 && before.width >= 32);
    await run(() => document.querySelector('.cn-opener').click());
    await pause(250);
    assert.equal(await run(() => document.querySelector('.cn-opener').getAttribute('aria-expanded')), 'true');
    assert.deepEqual(await run(() => document.querySelector('[data-section="tasks"]').getBoundingClientRect().toJSON()), before, 'the rail stands still');
    const menu = await run(() => { const b = document.getElementById('console-menu').getBoundingClientRect(); return [b.x, b.y, b.right, b.bottom]; });
    assert.ok(menu[0] >= 60 && menu[1] >= 0 && menu[2] <= 1280 && menu[3] <= 800, menu.join());
    for (const type of ['keyDown', 'keyUp']) await command('Input.dispatchKeyEvent', {type, key: 'Escape', code: 'Escape', windowsVirtualKeyCode: 27});
    assert.equal(await run(() => document.querySelector('.cn-opener').getAttribute('aria-expanded')), 'false');
    // A phone has no room for it.
    await size(390, 800);
    await until('the menu on a phone', () => document.getElementById('console-nav').dataset.mode === 'sheet');
    await size(1280, 800);
    await until('the rail again', () => document.getElementById('console-nav').dataset.mode === 'rail');
  } finally {
    await run(() => localStorage.removeItem('marshal-board-sections'));
  }
});
