// The living drawing of a model: which one it is, how hard it thinks, and
// whether it works now. One function for each place that shows it, so that a
// drawing can be exchanged here and nowhere else:
//   consoleLiving.control(control, look)  the thinking level in the model window
//   consoleLiving.model(el, look)    the mark in front of a model's name
//   consoleLiving.working(el)        beside "Working" while the Marshal's turn runs
//   consoleLiving.worker(el, look)   the strip of a worker's row
//   consoleLiving.marshal(look)      says which model the Marshal is now
// look is {model, provider, level, activity}: always what is really so. level is
// a name or {index, count}; activity is idle, working, waiting or failed. Without
// a drawing the place keeps its plain look: the element stays empty.
globalThis.consoleLiving = (() => {
  "use strict";
  const drawn = new Map();
  let sweeping = null, marshal = {}, level = null;
  const theme = () => document.documentElement?.dataset?.theme === "light" ? "light" : "dark";
  function draw(el, look) {
    const particles = globalThis.MarshalParticles;
    if (!particles || !el) return;
    const said = JSON.stringify(look), known = drawn.get(el);
    if (known) {
      if (known.said !== said) known.drawing.set(look);
      known.said = said;
    } else {
      drawn.set(el, {said, drawing: particles.create(el, {...look, theme: theme()})});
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
  // Light on a dark page, ink on a light one.
  if (typeof MutationObserver === "function") new MutationObserver(() => {
    for (const {drawing} of drawn.values()) drawing.set({theme: theme()});
    if (level) level.control.look({...level.look, theme: theme()});
  }).observe(document.documentElement, {attributes: true, attributeFilter: ["data-theme"]});
  return Object.freeze({
    control(control, look) {
      const said = JSON.stringify(look);
      if (level?.control === control && level.said === said) return;
      level = {control, look, said};
      control.look({...look, theme: theme()});
    },
    model: (el, look) => draw(el, {activity: "idle", ...look}),
    working: el => draw(el, {...marshal, activity: "working"}),
    marshal: look => { marshal = look; },
    worker: draw
  });
})();
