// Report a problem: summary as text nodes, full text only when opened,
// Download saves exactly the report's bytes.
const fs = require('node:fs'), vm = require('node:vm'), assert = require('node:assert/strict');
const script = fs.readFileSync('page/app.js', 'utf8');
const html = fs.readFileSync('page/index.html', 'utf8');
const slice = (from, to) => {
  const a = script.indexOf(from), b = script.indexOf(to, a);
  assert.ok(a >= 0 && b > a, 'app.js slice ' + from);
  return script.slice(a, b);
};

class Text { constructor(v) { this.nodeType = 3; this.data = String(v); } get textContent() { return this.data; } }
class Node {
  constructor(tag) { this.tagName = tag; this.children = []; this.hidden = false; this.open = false; this.disabled = false; this.className = ''; this.listeners = {}; this.attrs = {}; this.clicked = 0; }
  get firstChild() { return this.children[0] || null; }
  appendChild(c) { this.children.push(c); c.parent = this; return c; }
  removeChild(c) { this.children = this.children.filter(x => x !== c); return c; }
  remove() { if (this.parent) this.parent.removeChild(this); }
  set textContent(v) { this.children = v === '' ? [] : [new Text(v)]; }
  get textContent() { return this.children.map(c => c.textContent).join(''); }
  set innerHTML(v) { throw new Error('innerHTML must not be used'); }
  setAttribute(k, v) { this.attrs[k] = v; }
  addEventListener(type, fn) { this.listeners[type] = fn; }
  click() { this.clicked++; }
}

const ids = ['report-build', 'report-download', 'report-notice', 'report-summary', 'report-full', 'report-text', 'report-check-box', 'report-check', 'report-issue'];
const elements = {};
for (const id of ids) {
  assert.ok(html.includes('id="' + id + '"'), 'index.html lacks #' + id);
  elements[id] = new Node(id);
}
elements['report-download'].hidden = true;
elements['report-summary'].hidden = true;
elements['report-full'].hidden = true;
elements['report-check-box'].hidden = true;

const anchors = [], blobs = [], revoked = [];
let answer = null;
const requests = [];
const body = new Node('body');
const context = vm.createContext({
  Node,
  document: { createElement: tag => { const n = new Node(tag); if (tag === 'a') anchors.push(n); return n; }, body },
  Blob: class { constructor(parts, opts) { this.parts = parts; this.type = opts.type; blobs.push(this); } },
  URL: { createObjectURL: b => 'blob:test/' + blobs.indexOf(b), revokeObjectURL: u => revoked.push(u) },
  setTimeout: fn => fn(),
  $: id => { assert.ok(elements[id], 'unknown element ' + id); return elements[id]; },
  evGet: path => { requests.push(path); return Promise.resolve(answer); },
});
vm.runInContext(slice('  function el(', '  function toneClass('), context);
vm.runInContext(slice('  function kv(', '  // Sections are rebuilt'), context);
vm.runInContext(slice('  // ---- Report a problem: share it yourself', '  var settingStorage'), context);

const hostile = '<img src=x onerror=alert(1)>';
const text = '# Marshal problem report MR-ABCDEFGH\n\n' + hostile + '\n';
const flush = () => new Promise(r => setImmediate(r));

(async () => {
  // A successful build shows the summary, keeps the text folded.
  const issue = 'https://github.com/Zen1th53/marshal/issues/new?template=bug_report.yml';
  answer = { ok: true, code: 200, d: { id: 'MR-ABCDEFGH', fileName: 'marshal-report-MR-ABCDEFGH.md', public: true, issue, text, check: ['line 12 may hold a name: ' + hostile],
    summary: [{ name: 'Report id', value: 'MR-ABCDEFGH' }, { name: 'Failure', value: hostile }] } };
  elements['report-build'].onclick();
  assert.equal(elements['report-build'].disabled, true);
  await flush();
  assert.deepEqual(requests, ['/api/report']);
  assert.equal(elements['report-build'].disabled, false);
  const dl = elements['report-summary'];
  assert.equal(dl.hidden, false);
  assert.deepEqual(dl.children.map(c => c.tagName), ['dt', 'dd', 'dt', 'dd']);
  assert.equal(dl.children[3].textContent, hostile, 'summary values are text');
  assert.ok(dl.children[3].children[0] instanceof Text);
  assert.equal(elements['report-check-box'].hidden, false);
  assert.equal(elements['report-check'].children.length, 1);
  assert.equal(elements['report-check'].children[0].textContent, 'line 12 may hold a name: ' + hostile);
  assert.ok(elements['report-check'].children[0].children[0] instanceof Text);
  assert.equal(elements['report-download'].hidden, false);
  assert.equal(elements['report-full'].hidden, false);
  assert.equal(elements['report-text'].firstChild, null, 'the full text is not in the page before it is opened');
  assert.match(elements['report-notice'].textContent, /prefilled GitHub issue/);
  assert.equal(elements['report-issue'].hidden, false, 'the prefilled issue stays as the second option');
  assert.equal(elements['report-issue'].href, issue);

  // Opening shows the exact text as one text node.
  elements['report-full'].open = true;
  elements['report-full'].listeners.toggle();
  assert.equal(elements['report-text'].textContent, text);
  assert.ok(elements['report-text'].children[0] instanceof Text);

  // Download saves exactly those bytes under the report's file name.
  elements['report-download'].onclick();
  assert.equal(blobs.length, 1);
  assert.equal(blobs[0].parts.length, 1);
  assert.equal(blobs[0].parts[0], text);
  assert.match(blobs[0].type, /^text\/markdown/);
  assert.equal(anchors.length, 1);
  assert.equal(anchors[0].download, 'marshal-report-MR-ABCDEFGH.md');
  assert.equal(anchors[0].href, 'blob:test/0');
  assert.equal(anchors[0].clicked, 1);
  assert.equal(body.children.length, 0, 'the download link is removed');
  assert.deepEqual(revoked, ['blob:test/0']);
  assert.match(elements['report-notice'].textContent, /Marshal sent nothing/);

  // A governed build names the administrator, not GitHub; nothing to
  // check hides the list.
  answer = { ok: true, code: 200, d: Object.assign({}, answer.d, { public: false, issue: '', check: [] }) };
  elements['report-build'].onclick();
  await flush();
  assert.equal(elements['report-issue'].hidden, true);
  assert.match(elements['report-notice'].textContent, /administrator/);
  assert.doesNotMatch(elements['report-notice'].textContent, /github/);
  assert.equal(elements['report-full'].open, false, 'a new report starts folded');
  assert.equal(elements['report-text'].firstChild, null);
  assert.equal(elements['report-check-box'].hidden, true);

  // A refusal hides the old report and says why.
  answer = { ok: false, code: 429, d: { status: 'refused', text: 'A report is being built; try again in a moment.' } };
  elements['report-build'].onclick();
  await flush();
  assert.equal(elements['report-download'].hidden, true);
  assert.equal(elements['report-summary'].hidden, true);
  assert.equal(elements['report-full'].hidden, true);
  assert.equal(elements['report-check-box'].hidden, true);
  assert.equal(elements['report-notice'].textContent, 'A report is being built; try again in a moment.');
  elements['report-download'].onclick();
  assert.equal(blobs.length, 1, 'no download without a report');
})().catch(error => { console.error(error); process.exitCode = 1; });
