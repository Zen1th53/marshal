// The living drawing of the model that thinks, in the thinking bar of the model window:
//   consoleLiving.control(control, look)
// look is {model, provider, activity}: always what is really so. When the page turns
// light or dark the drawing follows: light on a dark page, ink on a light one.
globalThis.consoleLiving = (() => {
  "use strict";
  let level = null;
  if (typeof MutationObserver === "function") new MutationObserver(() => level?.theme())
    .observe(document.documentElement, {attributes: true, attributeFilter: ["data-theme"]});
  return Object.freeze({control(control, look) { (level = control).look(look); }});
})();
