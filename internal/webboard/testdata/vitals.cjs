// Exercise the shipped stream reader: a "vitals" event replaces the host
// gauges of the frame on screen and draws it again, without moving the
// frame's own time; a "board" event is still a whole frame.
const fs = require('node:fs'), vm = require('node:vm'), assert = require('node:assert/strict');
const script = fs.readFileSync(process.argv[2] || 'page/app.js', 'utf8');
const start = script.indexOf('  function onFrame('), end = script.indexOf('  // connect reads', start);
assert.ok(start > 0 && end > start, 'the stream reader is in app.js');
const rendered = [];
const context = vm.createContext({
  token: 'bearer', frame: null, frameAt: 0, lastOK: null, retry: 0, downAt: 0,
  performance: { now: () => 1000 },
  $: () => ({ hidden: false }),
  live: () => {}, disconnected: why => { throw new Error(why); },
  render: f => rendered.push(JSON.parse(JSON.stringify(f.system))),
});
vm.runInContext(script.slice(start, end), context);
const run = code => vm.runInContext(code, context);

run('onBlock("event: vitals\\ndata: {\\"cpuPct\\":9}")');
assert.equal(context.frame, null, 'vitals before a frame are dropped');
assert.equal(rendered.length, 0);

const frame = { v: 1, system: { cpuPct: 10, memPct: 20, diskPct: 30, tempC: 40, lowDisk: true, mcpFailed: false, updateAvailable: 'v9' } };
run('onBlock(' + JSON.stringify('id: 1\nevent: board\ndata: ' + JSON.stringify(frame)) + ')');
assert.equal(rendered.length, 1);
assert.equal(context.frameAt, 1000);

context.performance.now = () => 6000;
run('onBlock(' + JSON.stringify('event: vitals\ndata: ' + JSON.stringify({ cpuPct: 77, memPct: 55, diskPct: 31, tempC: 61 })) + ')');
assert.equal(rendered.length, 2, 'vitals draw the frame again');
assert.deepEqual(rendered[1], { cpuPct: 77, memPct: 55, diskPct: 31, tempC: 61, lowDisk: true, mcpFailed: false, updateAvailable: 'v9' });
assert.equal(context.frameAt, 1000, 'vitals do not move the frame time');
assert.ok(run('lastOK instanceof Date'), 'a live stream event keeps the page current');

run('onBlock("event: vitals\\ndata: not json")');
run('onBlock("event: vitals\\ndata: {\\"cpuPct\\":\\"x\\"}")');
assert.equal(rendered.length, 3, 'a bad gauge is not drawn');
assert.equal(rendered[2].cpuPct, 77);
