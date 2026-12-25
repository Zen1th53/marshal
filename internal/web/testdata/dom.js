// A page without a browser: just enough of the DOM for the page's scripts to
// be mounted, drawn and pressed. It lays nothing out and draws nothing.
(() => {
  const global = globalThis;
  const camel = name => name.replace(/-([a-z])/g, (_, c) => c.toUpperCase());
  const dashed = name => name.replace(/[A-Z]/g, c => "-" + c.toLowerCase());
  class Emitter {
    constructor() { this.heard = {}; }
    addEventListener(type, f) { (this.heard[type] ||= []).push(f); }
    removeEventListener(type, f) { this.heard[type] = (this.heard[type] || []).filter(g => g !== f); }
    dispatchEvent(event) {
      event.target ||= this;
      for (let at = this; at && !event.stopped; at = event.bubbles ? at.parentNode : null) {
        event.currentTarget = at;
        at["on" + event.type]?.(event);
        for (const f of [...(at.heard[event.type] || [])]) f.call(at, event);
      }
      return !event.defaultPrevented;
    }
  }
  global.Event = class Event {
    constructor(type, more) { Object.assign(this, {type, detail: 1, defaultPrevented: false}, more); }
    preventDefault() { this.defaultPrevented = true; }
    stopPropagation() { this.stopped = true; }
  };
  global.CustomEvent = global.Event;
  class Node extends Emitter {
    constructor() { super(); this.parentNode = null; this.childNodes = []; }
    get isConnected() { let at = this; while (at.parentNode) at = at.parentNode; return at === global.document.documentElement; }
    get parentElement() { return this.parentNode; }
    get ownerDocument() { return global.document; }
    get nextSibling() { const all = this.parentNode?.childNodes || []; return all[all.indexOf(this) + 1] || null; }
    get previousSibling() { const all = this.parentNode?.childNodes || []; return all[all.indexOf(this) - 1] || null; }
    remove() {
      if (!this.parentNode) return;
      this.parentNode.childNodes = this.parentNode.childNodes.filter(n => n !== this);
      this.parentNode = null;
    }
    after(...more) { const next = this.nextSibling; for (const n of more) this.parentNode.insertBefore(n, next); }
    before(...more) { for (const n of more) this.parentNode.insertBefore(n, this); }
    replaceWith(...more) { this.before(...more); this.remove(); }
    contains(other) { for (let at = other; at; at = at.parentNode) if (at === this) return true; return false; }
  }
  class Text extends Node {
    constructor(data) { super(); this.data = String(data); }
    get textContent() { return this.data; }
    set textContent(v) { this.data = String(v); }
    replaceData(at, n, text) { this.data = this.data.slice(0, at) + text + this.data.slice(at + n); }
  }
  // A selector is read once and then only asked.
  const kept = new Map();
  const once = (key, make) => { if (!kept.has(key)) kept.set(key, make()); return kept.get(key); };
  const one = (el, simple) => once(simple, () => read(simple)).every(test => test(el));
  function read(simple) {
    const tests = [];
    let rest = simple;
    const take = re => { const m = re.exec(rest); if (m) rest = rest.slice(m[0].length); return m; };
    while (rest) {
      let m;
      if ((m = take(/^\*/))) continue;
      const [, name, sign, want] = (m = take(/^\[([\w-]+)(?:([\^$*]?)=['"]?([^'"\]]*)['"]?)?\]/)) || [];
      if (m) tests.push(el => {
        const v = el.getAttribute(name);
        return v !== null && (want === undefined || (sign === "^" ? v.startsWith(want) : sign === "$" ? v.endsWith(want) : sign === "*" ? v.includes(want) : v === want));
      });
      else if ((m = take(/^[a-z][\w-]*/i))) { const tag = m[0].toLowerCase(); tests.push(el => el.localName === tag); }
      else if ((m = take(/^#([\w-]+)/))) { const id = m[1]; tests.push(el => el.id === id); }
      else if ((m = take(/^\.([\w-]+)/))) { const c = m[1]; tests.push(el => (" " + el.className.replace(/\s/g, " ") + " ").includes(" " + c + " ")); }
      else if ((m = take(/^:not\(([^()]*)\)/))) { const all = m[1].split(",").map(x => x.trim()); tests.push(el => !all.some(x => one(el, x))); }
      else if ((m = take(/^:is\(([^()]*)\)/))) { const all = m[1].split(",").map(x => x.trim()); tests.push(el => all.some(x => one(el, x))); }
      else if ((m = take(/^:focus-visible|^:focus/))) tests.push(el => global.document.activeElement === el);
      else if ((m = take(/^:disabled/))) tests.push(el => !!el.disabled);
      else throw new Error("the page without a browser does not know the selector " + simple);
    }
    return tests;
  }
  function fits(el, selector) {
    const ways = once(" " + selector, () => selector.split(/,(?![^([]*[)\]])/).map(way => way.trim().replace(/\s*>\s*/g, " > ").split(/\s+(?![^([]*[)\]])/)));
    return ways.some(steps => {
      const climb = (at, i) => {
        if (i < 0) return true;
        if (steps[i] === ">") return !!at.parentNode && at.parentNode.localName !== undefined && one(at.parentNode, steps[i - 1]) && climb(at.parentNode, i - 2);
        for (let up = at.parentNode; up && up.localName; up = up.parentNode) if (one(up, steps[i]) && climb(up, i - 1)) return true;
        return false;
      };
      return one(el, steps[steps.length - 1]) && climb(el, steps.length - 2);
    });
  }
  const box = () => ({left: 0, top: 0, right: 800, bottom: 400, width: 800, height: 400, x: 0, y: 0});
  class Element extends Node {
    constructor(name) {
      super();
      this.localName = name.toLowerCase();
      this.tagName = name.toUpperCase();
      this.at = {};
      const el = this;
      this.style = new Proxy({setProperty(k, v) { this[k] = v; }, removeProperty(k) { delete this[k]; }}, {});
      this.dataset = new Proxy({}, {
        get: (_, k) => typeof k === "string" ? el.getAttribute("data-" + dashed(k)) ?? undefined : undefined,
        set: (_, k, v) => (el.setAttribute("data-" + dashed(k), v), true),
        deleteProperty: (_, k) => (el.removeAttribute("data-" + dashed(k)), true),
        has: (_, k) => el.hasAttribute("data-" + dashed(k))
      });
      this.classList = {
        list: () => el.className.split(/\s+/).filter(Boolean),
        contains: c => el.classList.list().includes(c),
        add: (...cs) => { el.className = [...new Set([...el.classList.list(), ...cs])].join(" "); },
        remove: (...cs) => { el.className = el.classList.list().filter(c => !cs.includes(c)).join(" "); },
        toggle: (c, on = !el.classList.contains(c)) => (el.classList[on ? "add" : "remove"](c), on)
      };
      Object.assign(this, {value: "", scrollTop: 0, scrollLeft: 0, scrollHeight: 400, clientHeight: 400, clientWidth: 800, scrollWidth: 800, offsetWidth: 800, offsetHeight: 40, offsetTop: 0, offsetLeft: 0, open: false, selectionStart: 0, selectionEnd: 0, tabIndex: -1, disabled: false});
    }
    get id() { return this.at.id || ""; } set id(v) { this.at.id = v; }
    get className() { return this.at.class || ""; } set className(v) { this.at.class = String(v); }
    get hidden() { return "hidden" in this.at; } set hidden(v) { if (v) this.at.hidden = ""; else delete this.at.hidden; }
    get title() { return this.at.title || ""; } set title(v) { this.at.title = String(v); }
    get children() { return this.childNodes.filter(n => n instanceof Element); }
    get firstChild() { return this.childNodes[0] || null; } get lastChild() { return this.childNodes[this.childNodes.length - 1] || null; }
    get firstElementChild() { return this.children[0] || null; } get lastElementChild() { return this.children[this.children.length - 1] || null; }
    get nextElementSibling() { const all = this.parentNode?.children || []; return all[all.indexOf(this) + 1] || null; }
    get textContent() { return this.childNodes.map(n => n.textContent).join(""); }
    set textContent(v) { this.replaceChildren(...(v === "" || v == null ? [] : [String(v)])); }
    get innerText() { return this.textContent; }
    getAttribute(k) { return k in this.at ? String(this.at[k]) : null; }
    setAttribute(k, v) { this.at[k] = String(v); if (k === "disabled") this.disabled = true; }
    removeAttribute(k) { delete this.at[k]; if (k === "disabled") this.disabled = false; }
    hasAttribute(k) { return k in this.at; }
    toggleAttribute(k, on = !this.hasAttribute(k)) { if (on) this.at[k] = ""; else delete this.at[k]; return on; }
    insertBefore(n, next) {
      if (!(n instanceof Node)) n = new Text(n);
      if (next && next.parentNode !== this) throw new Error("insertBefore: the next node is somewhere else");
      if (n === next) return n;
      n.remove();
      const i = next ? this.childNodes.indexOf(next) : this.childNodes.length;
      this.childNodes = [...this.childNodes.slice(0, i), n, ...this.childNodes.slice(i)];
      n.parentNode = this;
      return n;
    }
    appendChild(n) { return this.insertBefore(n, null); }
    removeChild(n) { n.remove(); return n; }
    append(...all) { for (const n of all) this.insertBefore(n, null); }
    prepend(...all) { const first = this.firstChild; for (const n of all) this.insertBefore(n, first); }
    replaceChildren(...all) { for (const n of [...this.childNodes]) n.remove(); this.append(...all); }
    walk(all = []) { for (const c of this.childNodes) if (c instanceof Element) { all.push(c); c.walk(all); } return all; }
    querySelectorAll(s) { return this.walk().filter(e => fits(e, s)); }
    querySelector(s) { return this.querySelectorAll(s)[0] || null; }
    matches(s) { return fits(this, s); }
    closest(s) { for (let at = this; at && at.localName; at = at.parentNode) if (fits(at, s)) return at; return null; }
    click() { if (!this.disabled) this.dispatchEvent(new Event("click", {bubbles: true, isTrusted: true})); }
    focus() { global.document.activeElement = this; }
    blur() { global.document.activeElement = global.document.body; }
    getBoundingClientRect() { return box(); }
    getClientRects() { return this.isConnected && !this.closest("[hidden]") ? [box()] : []; }
    checkVisibility() { return this.getClientRects().length > 0; }
    animate() { return {cancel() {}, finish() {}, finished: Promise.resolve()}; }
    getAnimations() { return []; }
    scrollIntoView() {} setPointerCapture() {} releasePointerCapture() {} setSelectionRange(a, b) { this.selectionStart = a; this.selectionEnd = b; } select() {}
    showModal() { this.open = true; } show() { this.open = true; } close() { this.open = false; this.dispatchEvent(new Event("close")); }
    getContext() { return new Proxy({}, {get: () => () => ({addColorStop() {}, data: []}), set: () => true}); }
    getTotalLength() { return 100; } getPointAtLength() { return {x: 0, y: 0}; } getBBox() { return box(); }
    createSVGPoint() { return {x: 0, y: 0, matrixTransform() { return this; }}; } getScreenCTM() { return null; }
    cloneNode() { const c = new Element(this.localName); Object.assign(c.at, this.at); if (this.childNodes.length) c.append(...this.childNodes.map(n => n instanceof Element ? n.cloneNode() : new Text(n.data))); return c; }
  }
  Object.assign(global, {Node, Element, HTMLElement: Element, Text, window: global});
  const page = new Emitter();
  global.document = Object.assign(page, {
    documentElement: new Element("html"), body: new Element("body"), head: new Element("head"), hidden: false, baseURI: "http://127.0.0.1/", fullscreenEnabled: false,
    createElement: n => new Element(n), createElementNS: (_, n) => new Element(n), createTextNode: t => new Text(t),
    createDocumentFragment: () => new Element("fragment"),
    getElementById: id => page.documentElement.querySelector("#" + id),
    querySelector: s => page.documentElement.querySelector(s), querySelectorAll: s => page.documentElement.querySelectorAll(s),
    contains: n => page.documentElement.contains(n), execCommand: () => false, hasFocus: () => true
  });
  page.documentElement.append(page.head, page.body);
  page.activeElement = page.body;
  const windowed = new Emitter();
  let ids = 0;
  const waiting = new Map();
  Object.assign(global, {
    innerWidth: 1200, innerHeight: 800, devicePixelRatio: 1,
    dispatchEvent: windowed.dispatchEvent.bind(windowed), addEventListener: windowed.addEventListener.bind(windowed), removeEventListener: windowed.removeEventListener.bind(windowed),
    setTimeout: (f, ms) => (waiting.set(++ids, f), ids), clearTimeout: id => waiting.delete(id),
    setInterval: () => ++ids, clearInterval: () => {},
    requestAnimationFrame: f => (waiting.set(++ids, f), ids), cancelAnimationFrame: id => waiting.delete(id),
    // timers runs everything that waits, once.
    timers() { const all = [...waiting.values()]; waiting.clear(); for (const f of all) f(1); },
    performance: {now: () => global.clock},
    matchMedia: () => ({matches: false, addEventListener() {}, removeEventListener() {}}),
    getComputedStyle: () => ({getPropertyValue: () => ""}),
    navigator: {clipboard: {writeText: async t => { global.copied = t; }}, platform: "", userAgent: ""},
    location: {hash: "", href: "http://127.0.0.1/", origin: "http://127.0.0.1"},
    localStorage: {getItem: () => null, setItem() {}, removeItem() {}}, sessionStorage: {getItem: () => null, setItem() {}, removeItem() {}},
    console: {error(...a) { global.complaints.push(a.map(x => x?.stack || String(x)).join(" ")); }, log() {}, warn() {}},
    complaints: [], clock: 0, crypto: {randomUUID: () => "00000000-0000-4000-8000-" + String(++ids).padStart(12, "0"), getRandomValues: all => all.map(() => ++ids % 256)}, Intl: Object.fromEntries(["DateTimeFormat", "NumberFormat", "RelativeTimeFormat"].map(n => [n, class { format(x) { return String(x); } formatToParts() { return []; } resolvedOptions() { return {}; } }])), ResizeObserver: class { observe() {} unobserve() {} disconnect() {} }, IntersectionObserver: class { observe() {} disconnect() {} },
    TextEncoder: class { encode(t) { return {length: unescape(encodeURIComponent(t)).length}; } }
  });
  if (!global.URLSearchParams) global.URLSearchParams = class {
    constructor(all = {}) { this.all = Object.entries(all); }
    set(k, v) { this.all = this.all.filter(([n]) => n !== k); this.all.push([k, v]); }
    toString() { return this.all.map(([k, v]) => encodeURIComponent(k) + "=" + encodeURIComponent(v)).join("&"); }
  };
  // press clicks the one button with these words, or this name.
  global.press = (root, words) => {
    const all = root.querySelectorAll("button").filter(b => !b.disabled && !b.closest("[hidden]") && (b.textContent.trim() === words || b.getAttribute("aria-label") === words));
    if (!all.length) throw new Error("no button " + JSON.stringify(words) + " among " + JSON.stringify(root.querySelectorAll("button").map(b => b.getAttribute("aria-label") || b.textContent)));
    all[0].click();
    return all[0];
  };
})();

// write puts the elements of a page into the document. It knows just what our
// own page is written in: tags, attributes, text and comments.
globalThis.write = html => {
  const single = ["meta", "link", "br", "input", "path", "circle"], stack = [document.documentElement];
  document.documentElement.replaceChildren();
  for (const [, , close, name, attributes, text] of html.matchAll(/(<!--[^]*?-->|<!doctype[^>]*>)|<(\/?)([\w-]+)((?:\s+[\w-]+(?:="[^"]*")?)*)\s*\/?>|([^<]+)/gi)) {
    if (text !== undefined) { if (text.trim()) stack.at(-1).append(text); continue; }
    if (name === undefined || name === "html") continue;
    if (close) { while (stack.length > 1 && stack.pop().localName !== name); continue; }
    const node = document.createElement(name);
    for (const [, key, value] of (attributes || "").matchAll(/([\w-]+)(?:="([^"]*)")?/g)) node.setAttribute(key, value ?? "");
    stack.at(-1).append(node);
    if (!single.includes(name)) stack.push(node);
  }
  document.head = document.querySelector("head");
  document.body = document.querySelector("body");
};
