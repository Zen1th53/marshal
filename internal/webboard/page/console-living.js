// The living drawing of a model: which one it is, how hard it thinks, and
// whether it works now. One function for each place that shows it, so that a
// drawing can be exchanged here and nowhere else:
//   consoleLiving.level(el, look)    the filled part of the thinking level
//   consoleLiving.model(el, look)    the mark in front of a model's name
//   consoleLiving.working(el)        beside "Working" while the Marshal's turn runs
//   consoleLiving.worker(el, look)   the mark of a worker's row
//   consoleLiving.marshal(look)      says which model the Marshal is now
// look is {model, provider, level, activity}: always what is really so. level is
// a name or {index, count}; activity is idle, working, waiting or failed. Without
// a drawing the place keeps its plain look: the element stays empty.
globalThis.consoleLiving = (() => {
  "use strict";
  const drawn = new Map();
  let sweeping = null, marshal = {};
  function draw(el, look) {
    const particles = globalThis.MarshalParticles;
    if (!particles || !el) return;
    const now = {...look, theme: document.documentElement.dataset.theme === "light" ? "light" : "dark"};
    const said = JSON.stringify(now), known = drawn.get(el);
    if (known) {
      if (known.said !== said) known.drawing.set(now);
      known.said = said;
    } else {
      drawn.set(el, {said, drawing: particles.create(el, now)});
      el.setAttribute("data-living", "");
    }
    // A row that is gone gives its drawing back.
    sweeping ??= setTimeout(() => {
      sweeping = null;
      for (const [old, {drawing}] of drawn) {
        if (old.isConnected) continue;
        drawing.destroy();
        drawn.delete(old);
      }
    }, 1000);
  }
  return Object.freeze({
    level: draw,
    model: (el, look) => draw(el, {activity: "idle", ...look}),
    working: el => draw(el, {...marshal, activity: "working"}),
    marshal: look => { marshal = look; },
    worker: draw
  });
})();
