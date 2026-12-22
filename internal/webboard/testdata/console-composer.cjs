"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

class Element {
  constructor(tag) {
    this.tag = tag;
    this.value = "";
    this.style = {};
    this.events = {};
    this.attrs = {};
    this.children = [];
    this.scrollHeight = 44;
  }
  set innerHTML(_) { assert.fail("unexpected HTML rendering"); }
  append(...els) { this.children.push(...els); }
  replaceChildren() { this.children = []; }
  setAttribute(k,v) { this.attrs[k] = v; }
  addEventListener(k,fn) { this.events[k] = fn; }
  querySelectorAll(tag) {
    return this.children.flatMap(c => c.tag === tag ? [c] : c.querySelectorAll(tag));
  }
  type(value) { this.value = value; this.events.input(); }
  key(key, extra = {}) {
    let prevented = false;
    this.events.keydown({key, preventDefault() { prevented = true; }, ...extra});
    return prevented;
  }
}
const document = {createElement: tag => new Element(tag)};
const create = vm.runInNewContext(fs.readFileSync("page/console-composer.js", "utf8") +
  "\ncreateConsoleComposer", {document});
const tick = () => new Promise(resolve => setImmediate(resolve));

async function check() {
  const c = create();
  const [queue, row, note] = c.element.children;
  const [input, functions, send] = row.children;
  let release, opens = 0;
  const requests = [];
  const manual = {
    mode:"manual",
    functions: () => opens++,
    send: text => new Promise(resolve => { requests.push(text); release = resolve; })
  };
  c.update(manual);
  assert.equal(send.disabled, true);
  input.key("Enter");
  assert.equal(requests.length, 0);
  assert.equal(input.key("k",{ctrlKey:true}), true);
  assert.equal(opens, 1);
  input.type("確認");
  input.events.compositionstart();
  assert.equal(input.key("Enter"), false);
  input.events.compositionend();
  assert.equal(input.key("Enter",{isComposing:true}), false);
  assert.equal(input.key("Enter",{shiftKey:true}), false);
  input.key("Enter",{repeat:true});
  assert.equal(requests.length, 0);
  input.key("Enter");
  input.key("Enter");
  send.events.click();
  assert.deepEqual(requests, ["確認"]);
  assert.equal(send.disabled,true);
  input.type("next");
  input.selectionStart = 2;
  c.update({...manual, streaming:true});
  assert.equal(input.selectionStart, 2);
  release({accepted:true});
  await tick();
  assert.equal(input.value,"next");
  const other = create();
  other.update(manual);
  assert.equal(other.element.children[1].children[0].value,"");
  let stops = 0;
  c.update({...manual, streaming:true, stop: () => { stops++; return {accepted:true}; }});
  assert.equal(send.attrs["aria-label"], "Stop reply");
  await send.events.click();
  assert.equal(stops,1);
  assert.equal(input.value,"next");
  c.update({...manual, mode:"auto", send: async () => { throw Error("private detail"); }});
  assert.equal(functions.hidden,true);
  assert.equal(input.key("k",{ctrlKey:true}),false);
  await send.events.click();
  assert.equal(input.value,"next");
  assert.match(note.textContent,/Could not confirm/);
  assert.doesNotMatch(note.textContent,/private detail/);
  c.update({...manual, send: async () => ({accepted:true})});
  await send.events.click();
  assert.equal(input.value,"");
  let removed, edited;
  const queued = {...manual, queue:[{id:"q",text:"<b>unit</b>"}],
    edit:id=>{edited=id;}, remove:id=>{removed=id;return {accepted:true};}};
  c.update(queued);
  const chip = queue.children[0];
  c.update({...queued});
  assert.equal(queue.children[0],chip);
  assert.equal(chip.children[0].textContent,"<b>unit</b>");
  chip.children[1].events.click();
  await chip.children[2].events.click();
  assert.equal(edited,"q");
  assert.equal(removed,"q");
  assert.equal(queue.children.length,1);
  c.update({mode:"manual"});
  assert.equal(queue.children.length,0);
  assert.equal(input.readOnly,true);
  assert.equal(send.hidden,true);
  assert.equal(functions.hidden,true);
}
check().catch(err => { console.error(err); process.exitCode=1; });
