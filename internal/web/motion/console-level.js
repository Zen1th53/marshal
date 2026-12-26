// The slider of the thinking levels, filled by the particles of the model that
// thinks: a further step is more of the bar, denser, stronger and faster.
//
//   const level = consoleLevel(() => list, option => ...);
//   level.look({model, provider, activity})     whose particles they are
//   level.update(list, currentIndex, usable)    options are {id, name, isDefault}
//   level.settle()                              sends what the keys chose last
//
// A pill names the chosen level at the end of the particles.
// It follows the hand, with a soft pull to each step. A choice goes out when the
// pointer lets go, or when the keys rest. Without the drawing it is a plain bar.
globalThis.consoleLevel = function (options, choose) {
  "use strict";
  const make = (tag, cls) => { const el = document.createElement(tag); el.className = cls; return el; };
  const inset = 14;    // how far a dot stands before its step's end
  const still = globalThis.matchMedia?.("(prefers-reduced-motion: reduce)");
  const element = make("div", "cl-track"), clip = make("div", "cl-clip"), fill = make("div", "cl-fill"), dots = make("div", "cl-dots"), pill = make("div", "cl-pill"), word = make("span", "cl-word");
  let levels = [], count = 0, at = -1, held = null, usable = false, timer = null, first = 0;
  let model = {}, dust = null, width = 0, pos = 0, goal = 0, grab = 0, grip = false, frame = 0, last = 0, glide = null;
  element.setAttribute("role", "slider");
  element.setAttribute("aria-label", "Thinking level");
  element.setAttribute("aria-valuemin", "1");
  element.setAttribute("data-choice", "level");
  element.tabIndex = 0;
  clip.append(fill);
  pill.setAttribute("aria-hidden", "true");
  pill.append(word);
  element.append(clip, pill, dots);

  const share = i => count > 1 ? Math.max(0, i) / (count - 1) : 1;
  const end = p => first + p * (width - first);
  const theme = () => document.documentElement?.dataset?.theme === "light" ? "light" : "dark";

  function paint() {
    const particles = globalThis.MarshalParticles, now = held ?? at;
    if (!particles || !width || now < 0) return follow();
    // A preview of the level, so the particles move as they do at work.
    const look = {...model, activity: "working", theme: theme(), level: {index: now, count}, parts: count, fill: end(pos) / width};
    if (dust) dust.set(look);
    else dust = particles.create(fill, look);
    follow();
  }
  function follow() {
    pill.hidden = !width || (held ?? at) < 0;
    pill.style.maxWidth = `${Math.max(0, end(pos) - 8)}px`;
    pill.style.transform = `translateX(${end(pos) - 4}px) translateX(-100%)`;
    [...dots.children].forEach((dot, i) => { dot.hidden = share(i) <= pos && !dot.hasAttribute("data-default"); });
    if (!dust) return;
    const part = end(pos) / width;
    dust.set({fill: part});
    // The end follows the hand at once. Everything else changes softly.
    for (const layer of dust.canvas?.marshalParticles?.layers || []) { layer.now[16] = part; layer.rate[16] = 0; }
  }
  function tick(time) {
    const gap = Math.max(0, Math.min(.05, (time - last) / 1000 || .016));
    last = time;
    if (grip) {
      glide = null;
      pos += (goal - pos) * (1 - Math.exp(-gap / .022));
      if (Math.abs(goal - pos) < .0004) pos = goal;
    } else {
      // Let go: 260 ms to the level, quick at first and soft at its end.
      if (glide?.to !== goal) glide = {from: pos, to: goal, start: time - gap * 1000};
      const part = Math.min(1, (time - glide.start) / 260);
      pos = part < 1 ? glide.from + (goal - glide.from) * (1 - (1 - part) ** 4) : goal;
      if (part === 1) glide = null;
    }
    follow();
    frame = pos !== goal && element.isConnected ? requestAnimationFrame(tick) : 0;
  }
  function move() {
    if (still?.matches || !width || typeof requestAnimationFrame !== "function") { pos = goal; follow(); }
    else if (!frame) { last = performance.now(); frame = requestAnimationFrame(tick); }
  }
  function say() {
    const now = held ?? at, o = levels[now], text = o ? o.name || o.id : "not known";
    const label = text.toLowerCase();
    if (word.textContent !== label) word.textContent = label;
    element.setAttribute("aria-valuenow", String(now + 1));
    element.setAttribute("aria-valuetext", text);
  }
  function stand() {
    [...dots.children].forEach((dot, i) => { dot.style.transform = `translateX(${end(share(i)) - inset}px)`; });
  }
  function draw() {
    say();
    if (!grip) goal = share(held ?? at);
    paint();
    move();
  }
  function update(list, current, can) {
    usable = can;
    levels = list;
    if (list.length !== count) {
      count = list.length;
      element.setAttribute("aria-valuemax", String(count));
      dots.replaceChildren(...list.map(() => make("i", "")));
      stand();
    }
    [...dots.children].forEach((dot, i) => {
      dot.toggleAttribute("data-default", !!list[i].isDefault);
    });
    element.setAttribute("aria-disabled", String(!can));
    at = current;
    draw();
  }
  function pick() {
    clearTimeout(timer);
    timer = null;
    const o = options()[held], same = held === at;
    if (o && !same) at = held;
    held = null;
    if (o && !same) choose(o);
    draw();
  }

  const place = e => e.clientX - element.getBoundingClientRect().left;
  function drag(e) {
    const p = Math.min(1, Math.max(0, (place(e) + grab - first) / (width - first))), steps = count - 1;
    const near = Math.round(p * steps), off = (p * steps - near) * 2;
    held = Math.max(0, near);
    goal = steps ? (near + Math.sign(off) * Math.abs(off) ** 1.5 / 2) / steps : 1;
    draw();
  }
  function release(back) {
    if (!grip) return;
    grip = false;
    element.removeAttribute("data-held");
    if (back) { held = null; draw(); } else pick();
  }
  element.addEventListener("pointerdown", e => {
    if (!usable || e.button || !count) return;
    clearTimeout(timer);
    timer = null;
    measure();
    element.setPointerCapture?.(e.pointerId);
    element.setAttribute("data-held", "");
    grip = true;
    const x = place(e);
    grab = pill.contains(e.target) ? end(pos) - x : inset;
    drag(e);
  });
  element.addEventListener("pointermove", e => { if (grip) drag(e); });
  element.addEventListener("pointerup", () => release());
  element.addEventListener("pointercancel", () => release(true));
  // The keys move it at once. The choice goes out when they rest.
  element.addEventListener("keydown", e => {
    if (!usable || e.altKey || e.ctrlKey || e.metaKey) return;
    const now = held ?? at;
    const to = {ArrowRight: now + 1, ArrowUp: now + 1, ArrowLeft: now - 1, ArrowDown: now - 1, Home: 0, End: count - 1}[e.key];
    if (e.key === "Enter" && held !== null) pick();
    if (to === undefined) return;
    e.preventDefault();
    held = Math.max(0, Math.min(count - 1, to));
    draw();
    clearTimeout(timer);
    timer = setTimeout(pick, 500);
  });
  const settle = () => { if (timer) pick(); };
  element.addEventListener("blur", settle);

  function measure() {
    const now = element.clientWidth || 0;
    if (!now || now === width) return;
    const fresh = !width;
    width = now;
    first = Math.min(100, width * .55);
    if (fresh) pos = goal;
    stand();
    paint();
  }
  if (typeof ResizeObserver === "function") new ResizeObserver(measure).observe(element);
  return {element, update, settle, look(next) {
    const same = JSON.stringify(next) === JSON.stringify(model);
    model = next;
    if (!same && count) paint();
  }, theme: () => { if (count) paint(); }};
};
