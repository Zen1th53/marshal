"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const read = name => fs.readFileSync("page/" + name, "utf8");
const settle = (ms = 0) => new Promise(resolve => setTimeout(resolve, ms));

class Element {
  constructor(tag) { Object.assign(this, {tag, children: [], attrs: {}, events: {}, style: {}, own: "", value: "", className: "", selectionStart: 0, selectionEnd: 0, scrollHeight: 44}); }
  set innerHTML(_) { assert.fail("used HTML rendering"); }
  get textContent() { return this.own + this.children.map(c => c.textContent).join(" "); }
  set textContent(v) { this.own = v; this.children = []; }
  get parentElement() { return this.parent; }
  getAttribute(k) { return this.attrs[k] ?? null; }
  setAttribute(k, v) { this.attrs[k] = String(v); }
  removeAttribute(k) { delete this.attrs[k]; }
  addEventListener(k, fn) { (this.events[k] ||= []).push(fn); }
  dispatchEvent(e) { this.fire(e.type, e); }
  fire(type, extra = {}) {
    const e = {type, target: this, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }};
    for (const k of Object.keys(extra)) if (k !== "isTrusted") e[k] = extra[k];
    for (let el = this; el; el = el.parent) for (const fn of el.events[type] || []) fn(e);
    return e;
  }
  append(...nodes) { for (const n of nodes) { n.parent = this; this.children.push(n); } }
  replaceChildren(...nodes) { this.children = []; this.append(...nodes); }
  insertBefore(n, at) { n.parent = this; this.children.splice(this.children.indexOf(at), 0, n); }
  after(...nodes) { const at = this.parent.children; for (const n of nodes) n.parent = this.parent; at.splice(at.indexOf(this) + 1, 0, ...nodes); }
  focus() { document.activeElement = this; }
  contains(n) { for (; n; n = n.parent) if (n === this) return true; return false; }
  setSelectionRange(a, b) { this.selectionStart = a; this.selectionEnd = b; }
  showModal() { this.open = true; }
  close() { this.open = false; }
  all() { return this.children.flatMap(c => [c, ...c.all()]); }
  matches(s) { return s === "[role=listbox]" ? this.attrs.role === "listbox" : s[0] === "." ? this.className.split(" ").includes(s.slice(1)) : this.tag === s; }
  querySelectorAll(s) { return this.all().filter(e => e.matches(s)); }
  querySelector(s) { return this.querySelectorAll(s)[0] || null; }
}
Element.prototype.getContext = () => ({drawImage() {}});
const document = {createElement: tag => new Element(tag), activeElement: null};

function setup(answer, saved) {
  const posts = [], uploads = [], sent = [], made = {}; // made.hold delays a picture
  const env = vm.createContext({document, setTimeout, clearTimeout, Event: class { constructor(type) { this.type = type; } }});
  vm.runInContext("document.addEventListener = () => {};" + read("console-particles.js") + `
    MarshalParticles.create = (el, look) => ({set() {}, destroy() {}});` + read("console-level.js") + read("console-composer.js") + read("console-provider.js"), env);
  const composer = env.createConsoleComposer(), kept = [];
  if (saved) {
    env.createConsoleProvider.pictureStore = () => ({load: async () => saved, save: files => { kept.push(files); }});
    env.createImageBitmap = async () => ({width: 960, height: 480, close() {}});
  }
  let ids = 0;
  const ui = env.createConsoleProvider(composer, {
    post: async body => { posts.push(body); return answer(body); },
    picture: async (conversation, request, file) => { uploads.push({conversation, request, file}); await made.hold; return {status: "done", picture: "pic-" + uploads.length}; },
    id: () => "id-" + ++ids, again: async () => {}
  }, text => { sent.push(text); return () => sent.pop(); });
  const input = composer.element.querySelector("textarea"), plain = [];
  const show = (facts, more = {}) => {
    const frame = {act: {}, console: {mode: "manual"}, conversation: {id: "chat-1", queue: [], facts}, ...more};
    composer.update(ui.update(frame, {mode: "manual", send: async draft => await ui.take(draft) || (plain.push(draft), {accepted: true})}));
  };
  return Object.assign(made, {kept, composer, ui, input, posts, uploads, sent, plain, show,
    menu: composer.element.querySelector(".cp-menu"), dialog: composer.element.querySelector("dialog"),
    text: () => composer.element.textContent,
    type(v) { input.focus(); input.value = v; input.setSelectionRange(v.length, v.length); input.fire("input"); },
    key(name, extra) { return (document.activeElement || input).fire("keydown", {key: name, ...extra}); },
    button: name => composer.element.querySelectorAll("button").find(b => b.textContent.startsWith(name))});
}

const place = {folder: "shop", branch: "main", names: ["status", "goal", "marshal"], commands: [
  {line: "/goal", hint: "<sentence>", meaning: "Say what this project should reach"},
  {line: "/marshal build", hint: "<task>", meaning: "Build a task", manual: true}]};
const evil = '<img src=x onerror="alert(1)">';
const full = () => ({generation: 1, provider: "claude", cliVersion: "2.1.0", account: "o***@e***", plan: "Max", signedIn: true,
  commands: [{name: "compact", description: evil, kind: "command"}, {name: "status", description: "Its own", kind: "command"}, {name: "goal", description: "", kind: "skill"}],
  model: {current: "big", chosenBy: "default", options: [{id: "big", name: "Big " + evil}, {id: "small", name: "Small"}]},
  level: {current: "high", chosenBy: "default", options: [{id: "high", name: "high"}]},
  mode: {current: "ask", chosenBy: "default", options: [{id: "ask", name: "Ask"}, {id: "free", name: "Free", forbidden: "It never asks."}]},
  context: {used: 50000, size: 200000}, usage: null, can: {steer: false, stop: true, pictures: true, permission: true},
  helpers: null, toolServers: [], todo: null, turn: null, signals: {warnings: [{rule: "message-files", reason: "The message went out without a.txt"}]}});
const none = () => ({...full(), commands: [], model: {current: "", options: []}, level: {current: "", options: []}, mode: {current: "", options: []},
  context: null, can: {steer: false, stop: false, pictures: false, permission: false}, turn: {id: "turn-1", state: "running"}, signals: {warnings: null}});

(async () => {
  // Everything is known; keyboard only.
  let release;
  const p = setup(body => body.action === "here" ? {status: "done", place} :
    body.action === "files" ? new Promise(resolve => { const files = body.text === "a" ? ["old.txt"] : ["docs/a b.md"]; body.text === "a" ? release = () => resolve({status: "done", files}) : resolve({status: "done", files}); }) :
    body.action === "model" ? body.value === "small" ? {status: "done", current: "small"} : {status: "refused", text: "Not now."} :
    {status: "done", text: "Sent as a command."});
  p.show(full());
  await settle();
  assert.match(p.text(), /Claude 2\.1\.0\s+context 25%\s+shop\s+main\s+Max\s+o\*\*\*@e\*\*\*/);
  assert.match(p.text(), /The message went out without a\.txt/);
  p.show({...full(), connection: "ACP 0.119.2"});
  assert.match(p.text(), /ACP 0\.119\.2/);
  p.show(full());

  p.type("/");
  const rows = () => p.menu.children.map(r => r.children[0].textContent);
  assert.deepEqual(rows(), ["/goal <sentence>", "/marshal build <task>", "/compact", "/claude:status", "/claude:goal"]);
  assert.equal(p.menu.attrs.role, "listbox");
  assert.equal(p.input.attrs["aria-activedescendant"], "cp-row-0");
  p.key("ArrowDown"); p.key("ArrowDown");
  assert.deepEqual(p.menu.children.map(r => r.attrs["aria-selected"]), ["false", "false", "true", "false", "false"]);
  assert.ok(p.menu.children[2].textContent.includes(evil), "a description is text");
  p.key("Enter", {isComposing: true});
  assert.equal(p.input.value, "/");
  p.key("Enter");
  assert.equal(p.input.value, "/compact ");
  assert.equal(p.plain.length, 0);
  p.key("Enter");
  await settle();
  assert.deepEqual([p.posts.at(-1).action, p.posts.at(-1).value, p.sent.at(-1), p.input.value], ["command", "compact", "/compact", ""]);

  // A bare name is Marshal's; the provider's has its own spelling.
  p.type("/goal ship it"); p.key("Enter"); await settle();
  assert.deepEqual(p.plain, ["/goal ship it"]);
  p.type("/claude:goal ship it"); p.key("Enter"); await settle();
  assert.deepEqual([p.posts.at(-1).value, p.posts.at(-1).text], ["goal", "ship it"]);
  p.type("/status "); p.key("Enter"); await settle();
  assert.match(p.text(), /\/claude:status/);
  p.type("/claude:nothing "); p.key("Enter"); await settle();
  assert.match(p.text(), /Claude has no command \/nothing/);
  assert.equal(p.plain.length, 1);

  // Only the newest search counts, and none after the menu is closed. One
  // runs at a time.
  p.type("read @a"); await settle(80);
  assert.match(p.text(), /Searching/);
  p.type("read @ab"); await settle(80);
  assert.equal(p.posts.filter(b => b.action === "files").length, 1);
  release(); await settle(80);
  assert.deepEqual(rows(), ["docs/a b.md"]);
  p.key("Tab");
  assert.equal(p.input.value, 'read @"docs/a b.md" ');
  const before = p.posts.length;
  p.type("read @x"); p.key("Escape"); await settle(80);
  assert.equal(p.posts.length, before);

  // A pick needs Enter, shows what the provider says, and a rule stays a rule.
  p.type("");
  p.button("Model").fire("click");
  assert.ok(p.dialog.open && p.dialog.textContent.includes("Big " + evil));
  p.key("ArrowDown"); p.key("Escape");
  assert.equal(p.posts.length, before);
  assert.equal(p.dialog.open, false);
  p.button("Model").fire("click"); p.key("ArrowDown"); p.key("Enter");
  assert.match(p.text(), /Model:\s+setting…/);
  assert.equal(p.dialog.open, true, "the window stays for the thinking level");
  await settle();
  assert.match(p.text(), /Model:\s+setting…/);
  p.show({...full(), model: {...full().model, current: "small", chosenBy: "owner"}});
  assert.match(p.text(), /Model:\s+Small/);
  assert.equal(p.dialog.open, true);
  assert.equal(p.dialog.querySelector(".cp-list-model").children[1].attrs["aria-selected"], "true", "the tick moves to it");
  p.key("Escape");
  assert.equal(p.dialog.open, false);
  p.button("Model").fire("click"); p.key("ArrowUp"); p.key("Enter"); await settle();
  assert.match(p.text(), /Model:\s+Small.*Model not changed\. Not now\./s);
  const asked = p.posts.length;
  p.button("Mode:").fire("click"); p.key("ArrowDown"); p.key("Enter"); await settle();
  assert.match(p.dialog.textContent, /Not available: It never asks/);
  assert.equal(p.posts.length, asked);
  p.key("Escape");

  // Pictures: what does not fit is named, the rest goes with the message.
  const picture = (name, size = 2048, type = "image/png") => ({name, size, type});
  p.input.fire("paste", {clipboardData: {files: [picture("big.png", 11 << 20), picture("a.svg", 10, "image/svg+xml"), ...Array.from({length: 9}, (_, i) => picture(i + ".png"))], getData: () => ""}});
  assert.match(p.text(), /big\.png is larger than 10 MB.*a\.svg is not a PNG.*8\.png is one too many/s);
  p.type("look"); p.key("Enter"); await settle(20);
  assert.equal(p.uploads.length, 8);
  assert.deepEqual([p.posts.at(-1).action, p.posts.at(-1).pictures.length, p.posts.at(-1).text], ["send", 8, "look"]);
  assert.equal(p.composer.element.querySelector(".cp-pictures").children.length, 0);

  // Pictures come back after a reload, small and by name, until they are sent.
  const back = setup(body => body.action === "here" ? {status: "done", place} : {status: "done", text: "Sent."}, [picture("shot.png")]);
  back.show(full());
  await settle(20);
  const chip = back.composer.element.querySelector(".cp-pictures");
  assert.match(chip.textContent, /shot\.png · 2 KB/);
  const small = chip.querySelector("canvas");
  assert.deepEqual([small.width, small.height, small.attrs["aria-hidden"]], [96, 48, "true"]);
  back.type("look"); back.key("Enter"); await settle(20);
  assert.equal(back.uploads.length, 1);
  assert.equal(back.kept.at(-1).length, 0);

  // Esc stops the running turn and no other.
  p.show({...full(), turn: {id: "turn-9", state: "running"}});
  p.type("keep me"); p.key("Escape"); await settle();
  assert.deepEqual([p.posts.at(-1).action, p.posts.at(-1).turn, p.input.value], ["stop", "turn-9", "keep me"]);

  // A long paste is one line in the box and goes out whole, past the Board's limit.
  const w = setup(body => body.action === "here" ? {status: "done", place} : {status: "done", text: "Sent."});
  const more = {act: {sayMax: 2000}};
  w.show({...full(), todo: [{step: "Read", state: "done"}, {step: "Write the parser test", state: "running"}, {step: "Ship", state: "pending"}],
    helpers: [{name: "a", state: "running", kind: "agent"}, {name: "b", state: "running", kind: "agent"}, {name: "c", state: "running", kind: "background"}, {name: "d", state: "done", kind: "agent"}]}, more);
  await settle();
  assert.match(w.composer.element.querySelector(".cp-doing").textContent, /^\s*1 of 3 · Write the parser test 2 sub-agents 1 background command still running$/);
  const pasted = Array.from({length: 214}, (_, i) => "line " + i + " $& [Pasted 214 lines]").join("\r\n");
  w.type("Look: ");
  w.input.fire("paste", {clipboardData: {files: [], getData: () => pasted}});
  assert.equal(w.input.value, "Look: [Pasted 214 lines]");
  w.key("Enter"); await settle();
  const whole = "Look: " + pasted.replace(/\r/g, "");
  assert.deepEqual([w.posts.at(-1).action, w.posts.at(-1).text, w.posts.at(-1).pictures, w.input.value, w.plain.length], ["send", whole, undefined, "", 0]);
  // Backspace takes a fold as one piece.
  w.type("");
  w.input.fire("paste", {clipboardData: {files: [], getData: () => pasted}});
  w.key("Backspace");
  assert.deepEqual([w.input.selectionStart, w.input.selectionEnd], [0, w.input.value.length]);
  // A mistyped command is held once. The second time it goes as it is.
  w.type("/statsu"); w.key("Enter"); await settle();
  assert.match(w.text(), /no \/statsu\. Did you mean \/status\?/);
  assert.deepEqual([w.plain.length, w.input.value], [0, "/statsu"]);
  w.key("Enter"); await settle();
  assert.deepEqual(w.plain, ["/statsu"]);
  w.type("/usr/bin/env is missing"); w.key("Enter"); await settle();
  assert.equal(w.plain.length, 2);
  // Up in an empty box brings earlier messages, Down comes back.
  w.composer.update({mode: "manual", send: async () => ({accepted: true}), earlier: () => ["first", "/second", "/second"]});
  assert.ok(w.key("ArrowUp").defaultPrevented);
  assert.equal(w.input.value, "/second");
  assert.ok(w.menu.hidden, "no menu opens for an earlier message");
  w.key("ArrowUp"); w.key("ArrowUp");
  assert.equal(w.input.value, "first");
  w.key("ArrowDown"); w.key("ArrowDown");
  assert.equal(w.input.value, "");
  w.type("mine");
  assert.equal(w.key("ArrowUp").defaultPrevented, false);
  w.composer.add("given back");
  assert.equal(w.input.value, "mine\n\ngiven back");

  // Nothing is offered: each function says so, and nothing is sent.
  const n = setup(() => ({status: "done", place}));
  n.show(none()); await settle();
  const quiet = n.posts.length;
  for (const [name, line] of [["Model", "models"], ["Thinking level", "thinking levels"], ["Mode:", "modes"]]) {
    n.button(name).fire("click");
    assert.match(n.dialog.textContent, new RegExp("Claude does not offer a choice of " + line));
    n.key("Escape");
  }
  // A mode that holds since the start is named although nothing can be chosen.
  n.show({...none(), keptMode: "read-only"});
  assert.match(n.button("Mode:").textContent, /read-only/);
  n.button("Mode:").fire("click");
  assert.match(n.dialog.textContent, /read-only is in force, chosen by you/);
  n.key("Escape");
  n.button("Add a picture").fire("click");
  assert.match(n.text(), /Claude does not offer pictures/);
  n.type("x"); n.key("Escape"); await settle();
  assert.match(n.text(), /does not offer to stop a turn/);
  assert.equal(n.posts.length, quiet);

  // Without Marshal's own names, a bare name of the provider goes nowhere.
  const h = setup(body => { if (body.action === "here") throw new Error("offline"); return {status: "done", text: "Sent as a command."}; });
  h.show(full()); await settle();
  h.type("/goal ship it"); h.key("Enter"); await settle();
  assert.match(h.text(), /Marshal's own commands are not known yet/);
  assert.deepEqual([h.posts.filter(b => b.action !== "here").length, h.plain.length, h.input.value], [0, 0, "/goal ship it"]);
  h.type("/claude:goal ship it"); h.key("Enter"); await settle();
  assert.equal(h.posts.at(-1).value, "goal");


  // One action at a time: Esc in the moment a send is confirmed stops nothing.
  const other = facts => ({conversation: {id: "chat-2", queue: [], facts}});
  let confirmSend;
  const e = setup(body => body.action === "here" ? {status: "done", place} :
    body.action === "command" ? new Promise(resolve => { confirmSend = () => resolve({status: "done", text: "Sent as a command."}); }) : {status: "done"});
  e.show({...full(), turn: {id: "turn-1", state: "running"}}); await settle();
  e.type("/compact "); e.key("Enter"); await settle();
  assert.equal(e.posts.at(-1).action, "command");
  e.key("Escape"); await settle();
  assert.equal(e.posts.filter(b => b.action === "stop").length, 0);
  confirmSend(); await settle();
  e.key("Escape"); await settle();
  assert.equal(e.posts.filter(b => b.action === "stop").length, 1);

  // The page moves to another conversation while a pick is on its way.
  let answerPick;
  const s = setup(body => body.action === "here" ? {status: "done", place} : new Promise(resolve => { answerPick = resolve; }));
  s.show(full()); await settle();
  s.button("Model").fire("click"); s.key("ArrowDown"); s.key("Enter"); await settle();
  assert.match(s.text(), /Model:\s+setting…/);
  s.show(full(), other(full())); await settle();
  assert.doesNotMatch(s.text(), /setting…/, "the other conversation has no pick on its way");
  answerPick({status: "refused", text: "Not now."}); await settle();
  assert.doesNotMatch(s.text(), /setting…|not changed|Not now/, "the late answer is not this conversation's");
  assert.equal(s.button("Model").disabled, false);
  assert.equal(s.posts.find(b => b.action === "model").conversation, "chat-1");

  // What an engine offered when it talked is what can be chosen there.
  const again = setup(() => ({status: "done", place}));
  again.show(full(), {settings: {engines: {codex: {model: {options: [{id: "raw", name: "Raw"}]}}}, talked: {codex: {model: {options: [{id: "own", name: "Its own"}]}}}}});
  await settle();
  again.button("Model").fire("click");
  again.dialog.querySelector(".cp-makers").children.find(b => /Codex/.test(b.textContent)).fire("click");
  assert.match(again.dialog.textContent, /Its own/);
  assert.doesNotMatch(again.dialog.textContent, /Raw/);

  // A model of another engine: Marshal answers while the new conversation has
  // said nothing yet. The window stays open and shows what Marshal said.
  let answerEngine;
  const v = setup(body => body.action === "here" ? {status: "done", place} : new Promise(resolve => { answerEngine = resolve; }));
  const lists = {settings: {engines: {codex: {model: {options: [{id: "sol", name: "Sol"}]}}}}};
  v.show(full(), lists); await settle();
  v.button("Model").fire("click");
  v.dialog.querySelector(".cp-makers").children.find(b => /Codex/.test(b.textContent)).fire("click");
  v.key("ArrowDown"); v.key("Enter"); await settle();
  assert.deepEqual([v.posts.at(-1).value, v.posts.at(-1).provider], ["sol", "codex"]);
  v.show(null, {...lists, marshal: {provider: "codex"}}); await settle();
  v.show(null, {...lists, conversation: {id: "chat-2"}, marshal: {provider: "claude"}}); await settle();
  assert.equal(v.dialog.open, true, "the new conversation comes before its facts");
  answerEngine({status: "done", current: "luna", text: "Codex is your Marshal now, but it does not offer Sol here."}); await settle();
  v.show(null, {...lists, ...other({...full(), provider: "codex", generation: 9})}); await settle();
  assert.equal(v.dialog.open, true, "the window stays for the thinking level");
  assert.match(v.dialog.textContent, /does not offer Sol here/);
  assert.doesNotMatch(v.text(), /setting…/);

  // An engine that does not say its level: no bar to move, its levels as words.
  const mute = setup(body => ({status: "done", current: body.value}));
  const unsaid = current => ({...full(), level: {current, options: [{id: "low", name: "low"}, {id: "high", name: "high"}]}});
  mute.show(unsaid("")); await settle();
  mute.button("Model").fire("click");
  assert.equal(mute.dialog.querySelector(".cl-track"), null);
  assert.match(mute.dialog.textContent, /Not known\. Choose:/);
  mute.dialog.querySelectorAll(".cp-level")[1].fire("click"); await settle();
  assert.deepEqual([mute.posts.at(-1).action, mute.posts.at(-1).value], ["level", "high"]);
  mute.show(unsaid("high")); await settle();
  assert.ok(mute.dialog.querySelector(".cl-track"), "the bar stands there once the level is known");
  assert.equal(mute.dialog.querySelector(".cp-level"), null);

  // Before the first conversation has facts the Settings know the models, and
  // another engine's thinking levels only show.
  const early = setup(body => ({status: "done", current: body.value}));
  const known = {settings: {engines: {claude: {model: {options: [{id: "opus", name: "Opus"}]}},
    codex: {model: {options: [{id: "sol", name: "Sol"}]}, level: {options: [{id: "deep", name: "Deep"}]}}}}, marshal: {provider: "claude"}};
  early.show(null, known); await settle();
  early.button("Model").fire("click");
  assert.match(early.dialog.textContent, /Opus/);
  early.dialog.querySelector(".cp-makers").children.find(b => /Codex/.test(b.textContent)).fire("click");
  assert.match(early.dialog.textContent, /Sol/);
  assert.doesNotMatch(early.dialog.textContent, /of Claude Code are not known/);
  early.key("ArrowDown"); early.key("Enter"); await settle();
  assert.deepEqual([early.posts.at(-1).value, early.posts.at(-1).provider], ["sol", "codex"]);

  // The same for a picture: the message goes to neither conversation.
  const g = setup(() => ({status: "done", place}));
  g.show(full()); await settle();
  const drop = (types, files) => g.input.fire("drop", {dataTransfer: {types, files}});
  assert.equal(drop(["text/plain"], []).defaultPrevented, false, "dropped text stays the browser's");
  assert.equal(g.input.fire("dragover", {dataTransfer: {types: ["Files"]}}).defaultPrevented, true);
  assert.equal(drop(["Files"], [picture("dropped.png"), picture("notes.txt", 10, "text/plain")]).defaultPrevented, true);
  const chips = () => g.composer.element.querySelector(".cp-pictures").children;
  assert.match(chips()[0].textContent, /^dropped\.png · 2 KB/);
  assert.equal(chips().length, 1);
  assert.match(g.text(), /Left out: notes\.txt is not a PNG/);
  let arrived;
  g.hold = new Promise(resolve => { arrived = resolve; });
  g.type("look"); g.key("Enter"); await settle();
  assert.equal(g.uploads[0].conversation, "chat-1");
  g.show(full(), other(full()));
  arrived(); await settle(20);
  assert.equal(g.posts.filter(b => b.action === "send").length, 0);
  assert.match(g.text(), /Another conversation is open now\. The message was not sent\./);
  assert.equal(chips().length, 1, "the picture is still there");
  // Nothing is known: never a zero, never "not offered".
  const u = setup(() => { throw new Error("offline"); });
  u.show(null, {marshal: {provider: "Codex"}}); await settle();
  assert.match(u.text(), /Codex version \?\s+context \?\s+folder \?\s+branch \?/);
  assert.doesNotMatch(u.text(), /plan \?|to choose from|not offered/);
  u.button("Model").fire("click");
  assert.match(u.dialog.textContent, /models of Codex are not known yet/);
  u.key("Escape");
  u.composer.element.querySelector(".cp-facts").fire("click");
  assert.doesNotMatch(u.dialog.textContent, /does not offer|\b0\b/);
  // A chat that the host does not keep has none of this.
  u.composer.update(u.ui.update({act: {}, console: {mode: "manual"}}, {mode: "manual", send: async () => ({accepted: true})}));
  assert.equal(u.composer.element.querySelector(".cp-bar").hidden, true);
  u.ui.update(null, {});

  // OpenCode builds and reviews: its place in the window says so and chooses nothing.
  const o = setup(() => ({status: "done", place}));
  o.show(full(), {settings: {engines: {opencode: {model: {options: [{id: "kimi", name: "Kimi"}]}}}}});
  await settle();
  o.button("Model").fire("click");
  const maker = o.dialog.querySelectorAll("button").find(b => b.attrs["aria-label"]?.startsWith("OpenCode"));
  assert.equal(maker.attrs["aria-label"], "OpenCode, workers and reviews only");
  const postedBefore = o.posts.length;
  maker.fire("click"); await settle();
  assert.match(o.dialog.textContent, /OpenCode: workers and reviews only\. Another engine leads this conversation\./);
  assert.doesNotMatch(o.dialog.textContent, /Kimi/);
  const seek = o.dialog.querySelectorAll("input")[0];
  seek.value = "kimi"; seek.fire("input");
  assert.doesNotMatch(o.dialog.textContent, /Kimi/, "a search offers no model that cannot be chosen");
  assert.equal(o.posts.length, postedBefore);
})().catch(err => { console.error(err); process.exitCode = 1; });
