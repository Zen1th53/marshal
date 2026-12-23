const fs = require('node:fs'), vm = require('node:vm'), assert = require('node:assert/strict');
const script = fs.readFileSync('page/app.js', 'utf8');
const requests = [];
const context = vm.createContext({
  SETTING_META: {},
  window: { addEventListener() {} },
  crypto: require('node:crypto').webcrypto,
  Uint8Array,
  auth: () => ({}),
  boardFetch: (path, options) => { requests.push(JSON.parse(options.body)); return Promise.resolve({ok:true, json:()=>Promise.resolve({status:'preview'})}); }
});
vm.runInContext(script.slice(script.indexOf('  function newWorkRequest('), script.indexOf('  function commandPanel(')), context);
vm.runInContext(script.slice(script.indexOf('  function newSettingRequest('), script.indexOf('  function rememberSetting(')), context);
vm.runInContext(script.slice(script.indexOf('  function settingPost('), script.indexOf('  function settingReceipt(')), context);
context.frame = {settingsActions:{projectId:'project', capabilities:[
  {op:'task/retry', target:{kind:'task',id:'selected'}, revision:3, runId:'run', attemptId:'attempt', token:'retry-token'},
  {op:'task/skip', target:{kind:'task',id:'selected'}, revision:3, runId:'run', attemptId:'attempt', token:'skip-token'},
  {op:'lane/restart', target:{kind:'lane',id:'pane'}, taskId:'selected', revision:3, runId:'run', attemptId:'pane-attempt', token:'lane-token'},
  {op:'task/retry', target:{kind:'task',id:'sibling'}, revision:3, runId:'run', attemptId:'sibling-attempt', token:'sibling-token'},
  {op:'run/stop', target:{kind:'run',id:'session'}, revision:0, runId:'session', attemptId:'board-work-control', token:'stop-token'},
  {op:'run/resume', target:{kind:'run',id:'session'}, revision:0, runId:'session', attemptId:'board-work-control', token:'continue-token'}
]}};
(async () => {
  const request = vm.runInContext('newWorkRequest(frame.settingsActions.capabilities[1], {reason:"scope change"})',context);
  assert.equal(request.op,'task/skip'); assert.equal(request.runId,'run'); assert.equal(request.attemptId,'attempt');
  assert.equal(request.target.id,'selected'); assert.equal(request.payload.reason,'scope change');
  context.body=request;
  await vm.runInContext('settingPost(body)',context);
  assert.equal(requests[0].token,'skip-token');
  request.attemptId='replacement';
  await assert.rejects(vm.runInContext('settingPost(body)',context));
  assert.equal(requests.length,1);
  // Board-wide controls keep the same session binding and each has its own token.
  context.body=vm.runInContext('newWorkRequest(frame.settingsActions.capabilities.at(-1), {})',context);
  assert.equal(context.body.target.kind,'run'); assert.equal(context.body.attemptId,'board-work-control');
  await vm.runInContext('settingPost(body)',context);
  assert.equal(requests[1].token,'continue-token'); assert.equal(requests[1].op,'run/resume');
  context.body.attemptId='changed-session';
  await assert.rejects(vm.runInContext('settingPost(body)',context));
  assert.equal(requests.length,2);

})().catch(error=>{console.error(error);process.exitCode=1;});

vm.runInContext(script.slice(script.indexOf('  function commandQuestion('), script.indexOf('  function closeCommandPreview(')), context);
context.frame.settings = {rows: [{key: 'crash-reports', help: 'Reports include the terminal and installed provider CLIs.'}]};
context.crashChoice = {op: 'team/crash-reports.choose', target: {kind: 'team', id: 'crash-reports'}, payload: {value: 'always'}};
assert.match(vm.runInContext('commandQuestion(crashChoice)', context), /terminal and installed provider CLIs/);
