// The slider of the thinking levels, filled by the particles of the model that
// thinks: a further step is more of the bar, denser, stronger and faster.
//
//   const level = consoleLevel(() => list, option => ...);
//   level.look({model, provider, activity})     whose particles they are
//   level.update(list, currentIndex, usable)    options are {id, name}
//   level.settle()                              sends what the keys chose last
//
// A round handle stands on the level that is chosen, at the end of the particles.
// It follows the hand, with a soft pull to each step. A choice goes out when the
// pointer lets go, or when the keys rest. Without the drawing it is a plain bar.
globalThis.consoleLevel = function (options, choose) {
  "use strict";
  const make = (tag, cls) => { const el = document.createElement(tag); el.className = cls; return el; };
  const first = 100, inset = 14;    // the end of the first step, and how far a dot stands before its step's end
  const still = globalThis.matchMedia?.("(prefers-reduced-motion: reduce)");
  const element = make("div", "cl-track"), clip = make("div", "cl-clip"), fill = make("div", "cl-fill"), dots = make("div", "cl-dots"), name = make("div", "cl-name"), knob = make("div", "cl-knob");
  let count = 0, at = -1, held = null, usable = false, timer = null, word = null;
  let model = {}, dust = null, width = 0, pos = 0, goal = 0, grab = 0, grip = false, frame = 0, last = 0, glide = null;
  element.setAttribute("role", "slider");
  element.setAttribute("aria-label", "Thinking level");
  element.setAttribute("aria-valuemin", "1");
  element.setAttribute("data-choice", "level");
  element.tabIndex = 0;
  clip.append(fill, dots);
  knob.setAttribute("aria-hidden", "true");
  element.append(clip, name, knob);

  const share = i => count > 1 ? Math.max(0, i) / (count - 1) : 1;
  const end = p => first + p * (width - first);
  const theme = () => document.documentElement?.dataset?.theme === "light" ? "light" : "dark";

  function paint() {
    const particles = globalThis.MarshalParticles, now = held ?? at;
    if (!particles || !width || now < 0) return;
    // A preview of the level, so the particles move as they do at work.
    const look = {...model, activity: "working", theme: theme(), level: {index: now, count}, parts: count, fill: end(pos) / width};
    if (dust) dust.set(look);
    else dust = particles.create(fill, look);
    follow();
  }
  // The name steps aside where the handle would stand on it.
  function handle() {
    knob.hidden = !width || (held ?? at) < 0;
    if (knob.hidden) return;
    const x = end(pos) - inset, off = x - width / 2, room = (word?.offsetWidth || 0) / 2 + 18;
    knob.style.transform = `translateX(${x}px)`;
    name.style.transform = `translateX(${Math.abs(off) < room ? off - (off < 0 ? -room : room) : 0}px)`;
  }
  function follow() {
    handle();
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
    const now = held ?? at, o = options()[now], text = o ? o.name || o.id : "not known";
    if (word?.textContent !== text) {
      const next = make("span", word && !document.hidden ? "cl-word cl-turn" : "cl-word");
      next.textContent = text;
      name.replaceChildren(next);
      word = next;
    }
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
    if (list.length !== count) {
      count = list.length;
      element.setAttribute("aria-valuemax", String(count));
      dots.replaceChildren(...list.map(() => make("i", "")));
      stand();
    }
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
    const ends = end(pos), x = place(e);
    grab = Math.abs(ends - inset - x) <= 18 ? ends - x : inset;    // took the end, or pressed elsewhere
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
