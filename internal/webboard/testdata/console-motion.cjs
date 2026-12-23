// Motion on the Console starts from a new key or a changed state, once, and
// never holds anything back. The page records each animation it would start.
"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const vm = require("node:vm");
const read = name => fs.readFileSync("page/" + name, "utf8");

function browser() {
  const log = [], observers = [];
  let calm = false;
  class Text {
    constructor(data) { this.data = data; }
    get textContent() { return this.data; }
    get nextSibling() { return after(this); }
    replaceData(start, length, value) { this.data = this.data.slice(0, start) + value + this.data.slice(start + length); }
    contains(n) { return n === this; }
    remove() { this.parentNode.children.splice(this.parentNode.children.indexOf(this), 1); this.parentNode = null; }
  }
  const after = n => n.parentNode.children[n.parentNode.children.indexOf(n) + 1] || null;
  class Element {
    constructor(tag) {
      Object.assign(this, {tag, children: [], attrs: {}, events: {}, style: {}, dataset: {}, className: "", hidden: false,
        value: "", scrollTop: 0, scrollHeight: 0, clientHeight: 0});
      this.ownerDocument = document;
      const names = () => this.className.split(" ").filter(Boolean);
      this.classList = {
        contains: c => names().includes(c),
        add: c => this.classList.toggle(c, true),
        toggle: (c, on) => { this.className = names().filter(n => n !== c).concat(on ? c : []).join(" "); }
      };
    }
    get textContent() { return this.children.map(c => c.textContent).join(""); }
    set textContent(s) { this.replaceChildren(...(s ? [new Text(s)] : [])); }
    get firstChild() { return this.children[0] || null; }
    get nextSibling() { return after(this); }
    get isConnected() { return document.body.contains(this); }
    setAttribute(k, v) { this.attrs[k] = v; }
    removeAttribute(k) { delete this.attrs[k]; }
    addEventListener(k, fn) { this.events[k] = fn; }
    contains(n) { return n === this || this.children.some(c => c.contains(n)); }
    append(...all) { for (const n of all) this.insertBefore(typeof n === "string" ? new Text(n) : n, null); }
    appendChild(n) { this.append(n); return n; }
    after(n) { this.parentNode.insertBefore(n, after(this)); }
    insertBefore(n, before) {
      if (n.parentNode) n.parentNode.children.splice(n.parentNode.children.indexOf(n), 1);
      this.children.splice(before ? this.children.indexOf(before) : this.children.length, 0, n);
      n.parentNode = this;
      return n;
    }
    replaceChildren(...all) { for (const c of this.children) c.parentNode = null; this.children = []; this.append(...all); }
    remove() {
      if (!this.parentNode) return;
      this.parentNode.children.splice(this.parentNode.children.indexOf(this), 1);
      this.parentNode = null;
    }
    cloneNode() {
      const copy = new Element(this.tag);
      Object.assign(copy, {className: this.className, hidden: this.hidden, attrs: {...this.attrs}, copyOf: this});
      for (const c of this.children) copy.append(c instanceof Text ? new Text(c.data) : c.cloneNode());
      return copy;
    }
    querySelectorAll(tag) { return this.children.flatMap(c => c instanceof Text ? [] : [...(c.tag === tag ? [c] : []), ...c.querySelectorAll(tag)]); }
    getClientRects() { return this.unseen ? [] : [{}]; }
    // One column per list, 10 high a row, and one list beside the other.
    getBoundingClientRect() {
      browserApi.measured++;
      return {left: 100 * (this.parentNode.parentNode?.parentNode?.children.indexOf(this.parentNode.parentNode) ?? 0),
        top: 10 * this.parentNode.children.indexOf(this), bottom: 0};
    }
    animate(frames, options) {
      const run = {el: this, frames, ...options, cancel() { run.cancelled = true; }};
      log.push(run);
      return run;
    }
    focus() { document.activeElement = this; }
    click() { (this.onclick || this.events.click)(); }
    scrollIntoView() {}
    matches() { return false; }
    all(cls) { return [...(this.classList.contains(cls) ? [this] : []), ...this.children.flatMap(c => c instanceof Text ? [] : c.all(cls))]; }
  }
  const document = {hidden: false, createElement: tag => new Element(tag), createTextNode: s => new Text(s), getSelection: () => null};
  document.body = document.activeElement = new Element("body");
  const browserApi = {document, Element, Text, observers, measured: 0,
    calm(on) { calm = on; },
    // take returns what started since the last call.
    take() { return log.splice(0); },
    context: vm.createContext({document, setTimeout() {}, clearTimeout() {}, setInterval() {}, clearInterval() {}, Date,
      matchMedia(q) { assert.equal(q, "(prefers-reduced-motion: reduce)"); return {get matches() { return calm; }}; },
      MutationObserver: class {
        constructor(cb) { this.cb = cb; this.targets = []; observers.push(this); }
        observe(el, options) { this.targets.push(el); this.options = options; }
      }}),
    load(name, ...globals) {
      vm.runInContext(read(name).replace(/^import .*console-engines\.js.*$/m, () => read("console-engines.js")).replace(/^export /gm, "") + ";Object.assign(globalThis, {" + globals.join() + "})", this.context);
    }};
  browserApi.context.window = browserApi.context;
  return browserApi;
}
const kind = run => run.pseudoElement ? "blink" : run.frames.transform ? run.frames.opacity ? "sink" : "slide" : "fade";
const kinds = runs => runs.map(r => kind(r) + " " + r.duration);
const title = run => run.el.all("cr-title").concat(run.el.all("ct-name")).map(n => n.textContent)[0];
const task = (id, state = "waiting") => ({id, title: id, state});
const many = n => Array.from({length: n}, (_, i) => task("T" + (i + 1)));

const flush = () => new Promise(resolve => setImmediate(resolve));
function runs(options = {}) {
  const b = browser();
  b.load("console-runs.js", "createConsoleRuns");
  const answers = [];
  const sheet = b.context.createConsoleRuns({evGet: options.details && (async () => ({ok: true, d: {scope: "R", tasks: options.details}})),
    onClose: () => answers.push("closed")});
  const host = new b.Element("div"), trigger = new b.Element("button");
  b.document.body.append(trigger, host);
  host.append(sheet.element);
  return Object.assign(b, {sheet, host, trigger, answers,
    show: (...tasks) => { sheet.update({top: {workMode: "manual"}, tasks}, {runId: "R"}); return b.take(); }});
}

test("runs sheet: opening is still, a new row fades, a changed state blinks, a repaint does nothing", () => {
  const b = runs();
  b.show(task("T1"), task("T2"));
  b.sheet.open(b.trigger);
  assert.deepEqual(b.take(), [], "the list a sheet opens with is not news");
  assert.deepEqual(b.show(task("T1"), task("T2")), []);
  assert.deepEqual(b.show({...task("T1"), note: "still going"}, task("T2")), [], "only the state blinks");
  let started = b.show(task("T1", "building"), task("T2"), task("T3"));
  assert.deepEqual(kinds(started), ["blink 300", "fade 180"]);
  assert.deepEqual(started.map(title), ["T1", "T3"]);
  assert.deepEqual(b.show(task("T1", "building"), task("T2"), task("T3")), []);
  b.show(task("T1", "building"));
  assert.deepEqual(b.show(task("T1", "building"), task("T2")), [], "a row that comes back was seen before");
  assert.equal(b.measured, 0, "without a new order nothing is measured");
  b.sheet.close();
  b.take();
  b.sheet.open(b.trigger);
  assert.deepEqual(b.take(), []);
});

test("runs sheet: earlier runs come back from a details read without motion", async () => {
  const b = runs({details: [{task: "old/T1", title: "Old", state: "merged"}]});
  b.show(task("T1"));
  b.sheet.open(b.trigger);
  await flush();
  assert.equal(b.sheet.element.all("cr-row").length, 2);
  assert.deepEqual(b.take(), []);
  assert.deepEqual(kinds(b.show(task("T1", "building"))), ["blink 300"]);
  await flush();
  assert.equal(b.sheet.element.all("cr-row").length, 2);
  assert.deepEqual(b.take(), []);
});

test("runs sheet: rows slide to a new order up to 20 of them", () => {
  for (const [n, slides] of [[2, 2], [20, 20], [21, 0]]) {
    const b = runs(), list = many(n);
    b.show(...list);
    b.sheet.open(b.trigger);
    b.take();
    const started = b.show(...list.slice(1), list[0]);
    assert.equal(started.length, slides, n + " rows");
    if (slides) {
      assert.ok(started.every(r => kind(r) === "slide" && r.duration === 180));
      const first = started.find(r => title(r) === "T1");
      assert.deepEqual([...first.frames.transform], [`translateY(${-10 * (n - 1)}px)`, "none"]);
      // The next move starts from where the row is, not beside a slide still under way.
      b.show(...list);
      assert.equal(first.cancelled, true);
    } else assert.equal(b.measured, 0);
  }
  const b = runs();
  b.show(...many(3));
  b.sheet.open(b.trigger);
  b.take();
  assert.deepEqual(kinds(b.show(task("T1"), task("T3"))), [], "a row that goes is not a new order");
});

test("runs sheet: it closes at once and a picture of it sinks away", () => {
  const b = runs();
  b.show(task("T1"));
  const open = () => { b.sheet.open(b.trigger); b.take(); };
  open();
  b.sheet.close();
  assert.equal(b.sheet.element.hidden, true);
  assert.equal(b.document.activeElement, b.trigger);
  assert.equal(b.trigger.attrs["aria-expanded"], "false");
  assert.deepEqual(b.answers, ["closed"]);
  const [leave, ...rest] = b.take(), picture = leave.el;
  assert.deepEqual([kinds([leave]), rest], [["sink 180"], []]);
  assert.equal(picture.copyOf, b.sheet.element);
  assert.ok(picture.inert && picture.attrs["aria-hidden"] === "true" && picture.classList.contains("cr-ghost"));
  assert.match(picture.textContent, /T1/);
  open();
  assert.equal(picture.parentNode, null, "opening again takes the picture away");
  assert.equal(b.sheet.element.hidden, false);
  b.sheet.escape();
  const [again] = b.take();
  again.onfinish();
  assert.deepEqual(b.host.children, [b.sheet.element]);
  open();
  b.sheet.update({top: {workMode: "manual"}, tasks: []}, {runId: "other"});
  assert.deepEqual(b.take(), [], "another run never shows the one before");
  open();
  b.sheet.sent();
  b.sheet.dispose();
  assert.deepEqual(b.host.children, []);
});

async function tasks(view = "tasks") {
  const b = browser();
  b.load("console-tasks.js", "createConsoleTasks");
  const root = new b.Element("main"), pane = b.context.createConsoleTasks(root, view);
  b.document.body.append(root);
  return Object.assign(b, {root, pane,
    show(list, details, run = "r1") { pane.update({top: {run: "Label", project: "p"}, tasks: list}, run, details); return b.take(); }});
}

test("tasks: a changed state blinks and its row slides to its new group", async () => {
  const b = await tasks();
  assert.deepEqual(b.show([task("T1"), task("T2")]), []);
  assert.deepEqual(b.show([task("T1"), task("T2")]), []);
  assert.deepEqual(b.show([{...task("T1"), note: "x"}, task("T2")]), []);
  const started = b.show([task("T1", "building"), task("T2")]);
  assert.deepEqual(kinds(started), ["blink 600", "slide 240", "slide 240"]);
  const [, moved, up] = started;
  assert.deepEqual([title(moved), moved.frames.transform[0]], ["T1", "translate(200px, 0px)"]);
  assert.deepEqual([title(up), up.frames.transform[0]], ["T2", "translate(0px, 10px)"]);
  assert.deepEqual(kinds(b.show([task("T1", "building"), task("T2"), task("T3")])), ["sink 240"]);
  assert.deepEqual(b.show([task("T1", "building"), task("T2"), task("T3")], undefined, "r2"), [], "another run starts still");
  b.show(many(41));
  assert.deepEqual(kinds(b.show([task("T1", "merged"), ...many(41).slice(1)])), ["blink 600"], "a long list jumps");
});

test("reviews: the first details are still, a later verdict is not", async () => {
  const b = await tasks("reviews");
  const review = (id, verdict) => ({task: id, title: id, verdict, base: "a", result: "b"});
  const list = [task("T1"), task("T2")], reply = (...all) => ({run: "r1", scope: "r1", tasks: all});
  assert.deepEqual(b.show(list), []);
  assert.deepEqual(b.show(list, reply(review("T1", "return"))), []);
  assert.deepEqual(kinds(b.show(list, reply(review("T1", "return"), review("T2", "accept")))), ["sink 240"]);
  assert.deepEqual(kinds(b.show(list, reply(review("T1", "accept"), review("T2", "accept")))), ["blink 600"]);
  b.show(list);
  assert.deepEqual(b.show(list, reply(review("T1", "accept"), review("T2", "accept"))), [], "the same reviews read again");
});

test("composer: only a message that joins the queue fades in", () => {
  const b = browser();
  b.load("console-composer.js", "createConsoleComposer");
  const composer = b.context.createConsoleComposer();
  const show = (...ids) => { composer.update({mode: "manual", queue: ids.map(id => ({id, text: "message " + id}))}); return b.take(); };
  assert.deepEqual(show("a"), []);
  assert.deepEqual(show("a"), []);
  const started = show("a", "b");
  assert.deepEqual(kinds(started), ["fade 120"]);
  assert.equal(started[0].el.textContent, "message b");
  assert.deepEqual(show("b"), []);
});

function thread() {
  const b = browser();
  b.load("console-thread.js", "createConsoleThread");
  const view = b.context.createConsoleThread();
  b.document.body.append(view.element);
  const list = view.element.all("ct-list")[0];
  const turns = blocks => [{id: "t", state: "running", prompt: "synthetic prompt",
    blocks: blocks.map(([kind, text, state], i) => ({id: String(i), kind, text, state}))}];
  return Object.assign(b, {view, list, body: () => list.all("ct-body").at(-1),
    show(...blocks) { view.update({available: true, turns: turns(blocks)}); return b.take(); },
    raw(snapshot) { view.update(snapshot); return b.take(); }});
}
const streaming = text => ["text", text, "streaming"];

test("reply: a new block and each new chunk fade in once, and end as one run of text", () => {
  const b = thread();
  assert.deepEqual(b.show(), [], "the conversation found on opening is history");
  let started = b.show(streaming("Hello"));
  assert.deepEqual(kinds(started), ["sink 280"], "a new row comes up into its place");
  assert.equal(started[0].el.tag, "li");
  const first = b.body().firstChild;
  started = b.show(streaming("Hello there"));
  assert.deepEqual(kinds(started), ["fade 120"]);
  assert.equal(started[0].el.textContent, " there", "the text already shown stays still");
  assert.equal(first.data, "Hello");
  assert.equal(b.body().textContent, "Hello there");
  started[0].onfinish();
  assert.deepEqual([b.body().children.length, b.body().firstChild, first.data], [1, first, "Hello there"]);
  assert.deepEqual(b.show(streaming("Hello there")), [], "a repaint");
  const [slow] = b.show(streaming("Hello there, again"));
  const [next] = b.show(["text", "Hello there, again and done", "complete"]);
  assert.equal(next.el.textContent, " and done");
  assert.equal(slow.onfinish, null, "the chunk before no longer ends this one");
  assert.deepEqual(b.show(["text", "Hello there, again and done", "complete"]), []);
  assert.equal(b.body().children.length, 1);
  assert.deepEqual(b.show(["text", "Hello THERE, again and done.", "complete"]), [], "a corrected answer is not a chunk");
});

test("reply: Markdown that takes shape later does not fade again", () => {
  const b = thread();
  b.show(streaming("See **bo"));
  assert.deepEqual(b.show(streaming("See **bold**")), []);
  assert.equal(b.body().textContent, "See bold");
  let started = b.show(streaming("See **bold** and\n\n- one\n- tw"));
  assert.equal(started.map(r => r.el.textContent).join(""), " and•one•tw");
  started = b.show(streaming("See **bold** and\n\n- one\n- two\n- `x"));
  assert.equal(started.map(r => r.el.textContent).join(""), "o•`x");
  b.show(streaming("See **bold** and\n\n- one\n- two\n- `x`"));
  assert.equal(b.body().textContent, "See bold and•one•two•x");
  // Code that stops being code gives its marks back; only the new character is new.
  started = b.show(streaming("See **bold** and\n\n- one\n- two\n- `x``"));
  assert.equal(started.map(r => r.el.textContent).join(""), "`");
});

test("reply: history, a gap and a lost connection bring nothing in with a fade", () => {
  const b = thread();
  const turns = [{id: "a", state: "complete", prompt: "one", blocks: [{id: "1", kind: "text", text: "two", state: "complete"}]}];
  const longer = [{...turns[0], blocks: [{...turns[0].blocks[0], text: "two three"}]}];
  assert.deepEqual(b.raw({available: false}), []);
  assert.deepEqual(b.raw({available: true, turns}), []);
  assert.deepEqual(b.raw({available: true, resync: true, turns}), []);
  assert.deepEqual(b.raw({available: true, turns: longer}), []);
  b.view.lost();
  assert.deepEqual(b.raw({available: true, turns: [...longer, {id: "b", state: "complete", prompt: "meanwhile"}]}), []);
  assert.deepEqual(kinds(b.raw({available: true, turns: [...longer, {id: "b", state: "complete", prompt: "meanwhile"},
    {id: "c", state: "queued", prompt: "queued"}]})), ["sink 370"], "a queued message joins the conversation");
});

test("reply: one caret and one ring move, and none when the connection is lost", () => {
  const b = thread();
  const lead = () => b.list.children.map((row, i) => row.classList.contains("ct-lead") ? i : 0).filter(Boolean);
  b.show(streaming("a"), ["tool_use", "one", "running"], ["tool_use", "two", "running"], streaming("b"));
  assert.deepEqual(lead(), [3, 4]);
  const button = b.list.all("ct-toggle")[1], icon = button.firstChild;
  assert.ok(icon.classList.contains("ct-icon") && icon.attrs["aria-hidden"] === "true");
  assert.ok(button.classList.contains("ct-active"));
  b.view.lost();
  assert.deepEqual(lead(), []);
  for (const [state, cls] of [["complete", "ct-ok"], ["failed", "ct-failed"], ["interrupted", ""], ["unknown", ""]]) {
    b.show(streaming("a"), ["tool_use", "one", "running"], ["tool_use", "two", state], ["text", "b", "complete"]);
    assert.deepEqual(lead(), [1, 2]);
    assert.equal(button.firstChild, icon, "the icon stays, so its layers can cross-fade");
    assert.deepEqual(["ct-ok", "ct-failed", "ct-active"].filter(c => button.classList.contains(c)), cls ? [cls] : [], state);
  }
});

test("a hidden page starts nothing and shows everything", () => {
  const b = runs();
  b.show(task("T1"), task("T2"));
  b.sheet.open(b.trigger);
  b.take();
  b.document.hidden = true;
  assert.deepEqual(b.show(task("T2"), task("T1", "building"), task("T3")), []);
  b.sheet.close();
  assert.deepEqual([b.take(), b.host.children.length], [[], 1]);
  const t = thread();
  t.show(streaming("a"));
  t.document.hidden = true;
  assert.deepEqual(t.show(streaming("a b"), ["tool_use", "one", "running"]), []);
  assert.equal(t.list.all("ct-body").at(-1).children.length, 1);
  assert.equal(t.list.all("ct-body").at(-1).textContent, "a b");
});

test("Reduce motion keeps short fades and drops movement", async () => {
  const b = runs();
  b.calm(true);
  b.show(task("T1"), task("T2"));
  b.sheet.open(b.trigger);
  b.take();
  assert.deepEqual(kinds(b.show(task("T2"), task("T1", "building"), task("T3"))), ["blink 150", "fade 150"]);
  b.sheet.close();
  assert.deepEqual([b.take(), b.host.children.length], [[], 1]);
  const chat = thread();
  chat.calm(true);
  chat.show();
  assert.deepEqual(kinds(chat.show(streaming("Hello"))), ["fade 120"]);
  const board = await tasks();
  board.calm(true);
  board.show([task("T1")]);
  assert.deepEqual(kinds(board.show([task("T1", "building"), task("T2")])), ["blink 150", "fade 150"]);
});

test("status line editor: it closes at once and a picture of it slides away", () => {
  const b = browser(), script = read("console-status.js");
  const code = script.slice(script.indexOf("  let ghost;"), script.indexOf("  update(options);"));
  const root = b.context.root = new b.Element("div"), editor = b.context.editor = new b.Element("dialog");
  b.document.body.append(root);
  root.append(editor);
  vm.runInContext(code, b.context);
  const [observer] = b.observers;
  assert.deepEqual([[...observer.targets], [...observer.options.attributeFilter]], [[editor], ["open"]]);
  const turn = open => { editor.open = open; observer.cb(); return b.take(); };
  assert.deepEqual(turn(true), []);
  editor.scrollTop = 40;
  editor.onscroll();
  editor.scrollTop = 0;
  const [leave] = turn(false), picture = leave.el;
  assert.equal(leave.duration, 180);
  assert.equal(picture.scrollTop, 40);
  assert.ok(picture.inert && picture.attrs["aria-hidden"] === "true" && !picture.open);
  assert.deepEqual(turn(true), []);
  assert.equal(picture.parentNode, null, "opening again takes the picture away");
  turn(false)[0].onfinish();
  assert.deepEqual(root.children, [editor]);
  root.unseen = true;
  turn(true);
  assert.deepEqual(turn(false), [], "leaving the Console is navigation");
  root.unseen = false;
  b.calm(true);
  turn(true);
  assert.deepEqual(turn(false), []);
});

const page = read("app.js");
function notices() {
  const b = browser(), start = page.indexOf("  // fadeNotices softens"), end = page.indexOf("  function live(state, text)");
  assert.ok(start > 0 && end > start);
  const board = new b.Element("div"), console = new b.Element("main"), alert = new b.Element("div"), copy = new b.Element("p");
  board.append(alert);
  console.append(copy);
  alert.attrs = {id: "offline", role: "alert"};
  copy.attrs = {id: "console-offline", role: "alert"};
  alert.textContent = copy.textContent = "Disconnected";
  alert.hidden = copy.hidden = true;
  b.context.$ = id => ({"offline": alert, "console-offline": copy})[id];
  vm.runInContext(page.slice(page.indexOf("  function calmMotion()"), page.indexOf("  function setText(")) +
    page.slice(start, end) + "fadeNotices();", b.context);
  const [observer] = b.observers;
  // turn sets hidden as the page does; the observer hears of it before the next paint.
  return Object.assign(b, {board, console, alert, copy, turn(...changes) {
    const records = changes.map(([target, hidden]) => {
      const oldValue = target.hidden ? "" : null;
      target.hidden = hidden;
      return {target, oldValue};
    });
    observer.cb(records);
    return b.take();
  }});
}

test("connection alert: it fades in and out, and its flag never waits", () => {
  const b = notices();
  b.board.unseen = true;
  let started = b.turn([b.alert, false], [b.copy, false]);
  assert.deepEqual(kinds(started), ["fade 180"], "only the alert on screen moves");
  assert.equal(started[0].el, b.copy);
  assert.deepEqual(b.turn([b.alert, false]), [], "the next try changes only the words");
  const [leave] = b.turn([b.alert, true], [b.copy, true]), picture = leave.el;
  assert.equal(b.copy.hidden, true);
  assert.deepEqual([picture.copyOf, picture.hidden, picture.inert], [b.copy, false, true]);
  assert.deepEqual(picture.attrs, {"aria-hidden": "true"}, "the picture is no second alert");
  assert.deepEqual([...leave.frames.opacity], [1, 0]);
  assert.deepEqual(b.turn([b.alert, true]), [], "every frame says so again");
  b.turn([b.alert, false], [b.copy, false]);
  assert.equal(picture.parentNode, null, "lost again: one alert, not two");
  const [last] = b.turn([b.alert, true], [b.copy, true]);
  last.onfinish();
  assert.equal(b.console.children.length, 1);
  b.turn([b.alert, false]);
  assert.deepEqual(b.turn([b.copy, false]), [], "opening the Console on a lost connection is navigation");
  b.calm(true);
  assert.deepEqual(kinds(b.turn([b.alert, true], [b.copy, true])), ["fade 150"]);
  b.document.hidden = true;
  assert.deepEqual(b.turn([b.alert, false], [b.copy, false]), []);
});

test("connection pill: it pulses only while the page tries again", () => {
  const pill = {}, at = page.indexOf("    var l = $(\"t-live\");");
  const code = page.slice(at, page.indexOf("    document.body.classList", at));
  const cls = (state, downAt, token, retrying) => {
    vm.runInNewContext(code, {$: () => pill, text: "", toneClass: t => "tone-" + t, state, downAt, token, retrying});
    return pill.className;
  };
  assert.equal(cls("live", 0, "t", false), "live tone-ok");
  assert.equal(cls("wait", 0, "t", false), "live tone-warn", "the first connection is not a lost one");
  assert.equal(cls("down", 5, "t", true), "live tone-bad live-retry");
  assert.equal(cls("wait", 5, "t", true), "live tone-warn live-retry");
  assert.equal(cls("down", 5, null, true), "live tone-bad", "an expired session does not try again");
  assert.equal(cls("down", 5, "t", false), "live tone-bad", "a Board this page cannot read is not a retry");
});

test("sections: a place arrives from its side of the rail, and the mark travels only to another place", () => {
  const b = browser();
  b.context.localStorage = {getItem: () => null, setItem() {}};
  b.context.ResizeObserver = class { observe() {} disconnect() {} };
  b.document.addEventListener = b.document.removeEventListener = () => {};
  // Rows stand one under the other, 40 high.
  let row = 0;
  const make = b.document.createElement;
  b.document.createElement = tag => {
    const el = make(tag);
    if (tag === "button") Object.assign(el, {offsetHeight: 40, offsetWidth: 200, offsetLeft: 8, offsetTop: 40 * row++});
    return el;
  };
  b.document.createElementNS = (_, tag) => make(tag);
  b.load("console-nav.js", "mountConsoleNav", "arrive");
  const shell = new b.Element("div"), root = new b.Element("nav"), pane = new b.Element("div"), away = new b.Element("div");
  shell.append(root);
  root.parentElement = shell;
  away.hidden = true;
  b.context.arrive([pane, away], "chat", "tasks");
  b.context.arrive([pane], "tasks", "chat");
  assert.deepEqual(b.take().map(run => [run.el === pane, run.frames[0].transform]), [[true, "translateY(14px)"], [true, "translateY(-14px)"]]);
  const nav = b.context.mountConsoleNav(root, {open() {}, sheet: () => false, narrow: () => false});
  nav.update(null, {current: "chat"});
  assert.deepEqual(b.take(), [], "the first place is only shown");
  nav.update(null, {current: "tasks"});
  assert.deepEqual(b.take().map(run => run.duration), [320, 420]);
  nav.update(null, {current: "tasks"});
  assert.deepEqual(b.take(), []);
  b.calm(true);
  nav.update(null, {current: "chat"});
  b.context.arrive([pane], "tasks", "chat");
  assert.deepEqual(b.take(), []);
});

test("workers' lanes: a new worker arrives and one that left fades, and nothing moves while it only works", () => {
  const b = browser();
  b.context.performance = {now: () => 0};
  b.Element.prototype.toggleAttribute = function (k, on) { on ? this.setAttribute(k, "") : this.removeAttribute(k); };
  b.Element.prototype.getAttribute = function (k) { return this.attrs[k] ?? null; };
  b.Element.prototype.getBoundingClientRect = () => ({top: 0});
  b.load("console-worker.js", "createLanes");
  const root = new b.Element("div");
  b.document.body.append(root);
  const lanes = b.context.createLanes(root), at = "2026-01-01T10:00:00Z";
  const frame = (doing, ...ids) => ({tasks: ids.map(id => task(id, "building")), lanes: {items: ids.map(id => ({name: "claude-" + id, task: id, doing, doingSince: at, signal: {state: "alive", at}}))}});
  lanes.update(frame("edit a.go", "T1"));
  assert.deepEqual(kinds(b.take()), ["sink 300", "slide 300"]);
  lanes.update(frame("edit a.go", "T1"));
  assert.deepEqual(b.take(), [], "the same work again is still");
  lanes.update(frame("run go test", "T1"));
  assert.deepEqual(kinds(b.take()), ["sink 220"], "only the new step comes in");
  lanes.update({tasks: [task("T1", "building")], lanes: {items: []}});
  assert.deepEqual(kinds(b.take()), ["fade 180"]);
  b.calm(true);
  lanes.update(frame("edit b.go", "T2"));
  assert.deepEqual(b.take(), []);
  b.calm(false);
  b.document.hidden = true;
  lanes.update(frame("edit c.go", "T3"));
  assert.deepEqual(b.take(), []);
});

test("endless motion needs a page in view and the system's consent", () => {
  assert.match(page, /if \(document\.hidden\) document\.documentElement\.dataset\.away = "";/);
  assert.match(page, /addEventListener\("visibilitychange", markAway\)/);
  for (const name of ["app.css", "console-thread.css", "console-runs.css", "console-worker.css", "console-tasks.css", "console-logs.css", "console-settings.css", "console-composer.css", "console-status.css"]) {
    const css = read(name);
    for (const m of css.matchAll(/^.*animation:[^;]*infinite.*$/gm)) {
      assert.match(m[0], /^\s*:root:not\(\[data-away\]\) /, name);
      const guard = css.lastIndexOf("@media", m.index);
      assert.match(css.slice(guard, m.index), /^@media \(prefers-reduced-motion:\s*no-preference\)/, name);
    }
  }
  assert.match(page, /behavior: calmMotion\(\) \? "auto" : "smooth"/);
});

test("every page file asks before it starts motion, and moves only what is cheap", () => {
  const files = fs.readdirSync("page").filter(name => name.endsWith(".js"));
  const known = {"app.js": 5, "console-composer.js": 1, "console-logs.js": 1, "console-nav.js": 3, "console-runs.js": 4, "console-settings.js": 1, "console-status.js": 2, "console-tasks.js": 3, "console-thread.js": 3, "console-worker.js": 1};
  for (const name of files) {
    const source = read(name);
    const starts = [...source.matchAll(/\.animate(?:\?\.)?\(/g)];
    // A new start of motion belongs in a behaviour test above, then here.
    assert.equal(starts.length, known[name] || 0, name + " starts motion in another number of places");
    assert.doesNotMatch(source, /new Animation\(/, name);
    // A view transition and a smooth scroll ask on their own line, or right above.
    const lines = source.split("\n");
    lines.forEach((line, i) => {
      if (/startViewTransition\(|["']smooth["']/.test(line)) assert.match(lines[i - 1] + line, /prefers-reduced-motion|calmMotion\(\)/, name + ": " + line);
    });
    if (starts.length) assert.match(source, /document\.hidden|ownerDocument\.hidden|matchMedia/, name);
    for (const {index} of starts) {
      const call = source.slice(index, source.indexOf(";", index));
      assert.doesNotMatch(call, /\b(?:width|height|top|left|right|bottom|margin|padding|inset)\s*:/, name + ": " + call);
      assert.doesNotMatch(call, /iterations/, name + ": " + call);
    }
  }
});
