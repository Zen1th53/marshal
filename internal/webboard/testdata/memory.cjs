// The Memory tab binds each command to the record's revision and digest,
// keeps memory capabilities out of the settings controls and sends the
// command under the memory capability's own token.
const fs = require('node:fs'), vm = require('node:vm'), assert = require('node:assert/strict');
const script = fs.readFileSync('page/app.js', 'utf8');
const requests = [];
const context = vm.createContext({
  crypto: require('node:crypto').webcrypto, Uint8Array, TextEncoder,
  auth: () => ({}),
  boardFetch: (path, options) => { requests.push(JSON.parse(options.body)); return Promise.resolve({ok: true, json: () => Promise.resolve({status: 'preview'})}); },
  cap: s => { s = String(s || ''); return s.charAt(0).toUpperCase() + s.slice(1); },
  plural: (n, one, many) => n + ' ' + (n === 1 ? one : many || one + 's'),
});
const cut = (from, to) => script.slice(script.indexOf(from), script.indexOf(to));
vm.runInContext(cut('  function settingCapability(', '  function rememberSetting('), context);
vm.runInContext(cut('  function settingPost(', '  function settingReceipt('), context);
vm.runInContext(cut('  var memCategories', '  function memLoad('), context);
vm.runInContext(cut('  // memoryRequest is', '  function memForm('), context);
vm.runInContext(cut('  function memSummary(', '  // memAfterReceipt'), context);
context.frame = {settingsActions: {projectId: 'project', capabilities: [
  {op: 'memory/confirm', target: {kind: 'memory', id: 'project'}, revision: 0, token: 'confirm-token'},
  {op: 'memory/edit', target: {kind: 'memory', id: 'project'}, revision: 0, token: 'edit-token'},
  {op: 'settings/set', target: {kind: 'setting', id: 'rework-limit'}, revision: 2, token: 'set-token'},
]}};
const rec = {id: 'MEM-0a1b', title: 'Use tabs', revision: 7, contentDigest: 'd'.repeat(64), category: 'decision'};
context.rec = rec;
(async () => {
  assert.equal(vm.runInContext('settingCapability(frame, "project")', context), undefined);
  assert.equal(vm.runInContext('settingCapability(frame, "rework-limit").op', context), 'settings/set');
  assert.equal(vm.runInContext('memCapability("memory/edit").token', context), 'edit-token');
  assert.equal(vm.runInContext('memCapability("memory/reject")', context), undefined);
  const body = vm.runInContext('memoryRequest(memCapability("memory/confirm"), rec, {category: "", reason: "agreed"})', context);
  assert.equal(body.op, 'memory/confirm'); assert.equal(body.revision, 0);
  assert.deepEqual(JSON.parse(JSON.stringify(body.target)), {kind: 'memory', id: 'project'});
  assert.deepEqual(JSON.parse(JSON.stringify(body.payload)), {key: 'MEM-0a1b', memoryRevision: 7, memoryDigest: 'd'.repeat(64), reason: 'agreed'});
  assert.match(vm.runInContext('memSummary(b)', Object.assign(context, {b: body})), /^Confirm MEM-0a1b · reason: agreed$/);
  context.body = body;
  await vm.runInContext('settingPost(body)', context);
  assert.equal(requests[0].token, 'confirm-token'); assert.equal(requests[0].payload.key, 'MEM-0a1b');
  const edit = vm.runInContext('memoryRequest(memCapability("memory/edit"), rec, {title: "Use tabs", body: "é".repeat(3), category: "preference"})', context);
  assert.equal(edit.payload.category, 'preference'); assert.equal(edit.payload.body, 'ééé');
  assert.equal(vm.runInContext('memBytes("ééé")', context), 6);
  assert.match(vm.runInContext('memSummary(e)', Object.assign(context, {e: edit})), /6 bytes of text/);
  // Browser storage keeps the request's identity, never the owner's draft.
  const stored = {};
  context.settingStorage = 'marshal-setting';
  context.sessionStorage = {setItem: (k, v) => { stored[k] = v; }, getItem: k => stored[k] || null, removeItem: k => { delete stored[k]; }};
  vm.runInContext(cut('  // memDraft is the whole', '  function settingPost('), context);
  context.edit = Object.assign(edit, {requestId: 'req-1', payload: Object.assign({}, edit.payload, {reason: 'secret plan'})});
  vm.runInContext('rememberSetting(edit)', context);
  const kept = JSON.parse(stored['marshal-setting']);
  assert.equal(kept.requestId, 'req-1'); assert.equal(kept.payload.key, 'MEM-0a1b'); assert.equal(kept.payload.memoryRevision, 7);
  assert.equal(kept.payload.body, undefined); assert.equal(kept.payload.title, undefined); assert.equal(kept.payload.reason, undefined);
  assert.equal(vm.runInContext('memDraft.payload.body', context), 'ééé');
  assert.equal(vm.runInContext('memStatus({lifecycle: "durable", authority: "agent"}).text', context), 'Awaiting your confirmation');
  assert.equal(vm.runInContext('memStatus({lifecycle: "verified", authority: "operator"}).text', context), 'Confirmed by you');
  assert.equal(vm.runInContext('memStatus({lifecycle: "candidate", authority: "agent"}).text', context), 'Proposed');
})().catch(error => { console.error(error); process.exitCode = 1; });
