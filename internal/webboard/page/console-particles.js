// Which particles a model has, and how strong it is. Data and one lookup, no drawing.
// Classic script: it adds MarshalCharacters to the page (works from file:// and under
// script-src 'self').
(function (root) {
  "use strict";

  // The families. kind names a motion in particles.js. Colours are Marshal's own:
  // dark = light added on black, light = ink on paper. [body, bright, second]
  // `size` is how many ribbons, threads, hairs or lines a family has: [weakest, strongest].
  const FAMILIES = {
    silk: {
      title: "Silk", says: "a few wide, slow ribbons that fold over themselves",
      dark: ["#e2520a", "#ff9226", "#2468e0"], light: ["#d4550c", "#9c3400", "#1f55c4"],
      size: [1, 4], speed: .8, still: 11,
    },
    threads: {
      title: "Threads", says: "many taut, fast threads that cross in knots",
      dark: ["#1b8fc4", "#b4f1ff", "#5a62e8"], light: ["#0b6f9e", "#063f66", "#3d45c9"],
      size: [6, 22], speed: 2.1, still: 5,
    },
    braid: {
      title: "Braid", says: "three strands of fine hair that twist round each other, part and join",
      dark: ["#1c9a5c", "#86f0b4", "#1696ac"], light: ["#14744a", "#04482c", "#0a6f86"],
      size: [9, 24], speed: 1.2, still: 8,
    },
    lattice: {
      title: "Lattice", says: "an open net that bends like a sail",
      dark: ["#9a3fe0", "#f39bff", "#e0457f"], light: ["#7a2cc0", "#54118f", "#b82a64"],
      size: [5, 13], speed: .9, still: 7,
    },
    drift: {
      title: "Drift", says: "loose dust without a shape",
      dark: ["#8b919c", "#e6e9ee", "#a39a8c"], light: ["#6a7079", "#3d424a", "#7a7060"],
      size: [1, 1], speed: .6, still: 4,
    },
  };

  // The first rule whose pattern is in the name decides. strength is within the family,
  // 0..1, and follows the product's own order where it has one
  // (antigravity/models.go familyStrength, providers/strength.go).
  // The order of sol, terra, nova and luna is an assumption: the product does not rank them.
  const RULES = [
    // second: every n-th ribbon has the family's second colour.
    [/\bfable\b/, "silk", 1, "Fable", {second: 4}],
    [/\bopus\b/, "silk", .86, "Opus"],
    [/\bsonnet\b/, "silk", .62, "Sonnet", {body: "#d8641a", bright: "#ffab66"}],
    [/\bhaiku\b/, "silk", .36, "Haiku", {body: "#d0794a", bright: "#ffc3a0"}],
    [/\bclaude\b/, "silk", .7, "Claude"],
    [/\bgpt\b.*\b(mini|nano)\b/, "threads", .32, "GPT mini"],
    [/\bgpt\b.*\bastra\b/, "threads", 1, "GPT Astra", {second: 4}],
    [/\bgpt\b.*\bpro\b/, "threads", .95, "GPT Pro"],
    [/\bgpt\b.*\b(sol|cyber)\b/, "threads", .84, "GPT Sol", {second: 8}],
    [/\bgpt\b.*\bterra\b/, "threads", .66, "GPT Terra"],
    [/\bgpt\b.*\b(nova|luna)\b/, "threads", .5, "GPT Luna"],
    [/\b(gpt|codex|o[134])\b/, "threads", .7, "GPT"],
    [/\bgemini\b.*\bflash\b/, "braid", .46, "Gemini Flash"],
    [/\bgemini\b.*\bhydrogen\b/, "braid", .5, "Gemini Hydrogen"],
    [/\bgemini\b.*\b(argon|pro)\b/, "braid", .72, "Gemini Argon"],
    [/\bgemini\b.*\bcarbon\b/, "braid", .86, "Gemini Carbon"],
    // As in the product: a Gemini family it does not know is the newest, so the strongest.
    [/\bgemini\b.*\b[a-z]{4,}\b/, "braid", 1, "Gemini Neon", {second: 3}],
    [/\b(gemini|antigravity)\b/, "braid", .7, "Gemini"],
    [/\b(opencode|deepseek|kimi|glm|qwen\d*|nemotron|minimax|grok|llama|mistral|devstral)\b/, "lattice", .8, "OpenCode", {second: 4}],
  ];
  // The product's words for a small model. They thin a model whose rule has no size of its own.
  const SMALL = /\b(free|flash|mini|lite|light|nano|small|micro|fast|economy|turbo|air|instant|compact|distill)\b/;

  const LEVELS = {none: 0, minimal: .04, low: .12, medium: .36, high: .6, xhigh: .82, max: 1, ultra: 1};
  const LEVEL_WORD = /[-_ (](minimal|low|medium|xhigh|high|max|ultra)\)?$/;

  // level: a name; a number 0..1; or {index, count} for a provider with names of its own.
  // Nothing: the level in the model's name (gemini-4-neon-high), else the middle.
  function levelOf(level, model) {
    if (level && typeof level === "object")
      return level.count > 1 ? LEVELS.low + (1 - LEVELS.low) * level.index / (level.count - 1) : LEVELS.high;
    if (typeof level === "number" && level >= 0) return Math.min(1, level);
    const name = String(level || "").toLowerCase();
    if (name in LEVELS) return LEVELS[name];
    const inName = LEVEL_WORD.exec(String(model || "").toLowerCase());
    return inName ? LEVELS[inName[1]] : .5;
  }

  function seedOf(text) {
    let h = 2166136261;
    for (let i = 0; i < text.length; i++) h = Math.imul(h ^ text.charCodeAt(i), 16777619);
    return (h >>> 0) % 1000 / 1000;
  }

  // provider helps only where the model's name says nothing.
  const BY_PROVIDER = {claude: "claude", codex: "codex", antigravity: "gemini", opencode: "opencode"};

  function character(model, provider) {
    const words = text => String(text || "").toLowerCase().replace(LEVEL_WORD, "").replace(/[^a-z0-9.]+/g, " ").trim();
    const name = words(model);
    const find = text => RULES.find(rule => rule[0].test(text));
    const rule = find(name) || find(BY_PROVIDER[words(provider)] || "");
    const [, kind, given, title, own = {}] = rule || [null, "drift", .55, "Unknown model"];
    const strength = kind === "lattice" && SMALL.test(name) ? .5 : given;
    const family = FAMILIES[kind];
    const [least, most] = family.size;
    const dark = [own.body || family.dark[0], own.bright || family.dark[1], family.dark[2]];
    return {
      kind, title, strength, known: !!rule, family: family.title, says: family.says,
      dark, light: family.light, second: own.second || 0,
      count: Math.round(least + (most - least) * Math.max(0, (strength - .3) / .7)),
      speed: family.speed, still: family.still,
      // Two OpenCode models or two unknown ones differ a little; the shape stays the family's.
      seed: seedOf(kind === "lattice" || kind === "drift" ? name : title),
    };
  }

  root.MarshalCharacters = {character, levelOf, FAMILIES, RULES, LEVELS, names: ["low", "medium", "high", "xhigh", "max"]};
})(globalThis);

// Marshal's living particles: the drawing of WHICH model thinks and HOW HARD.
//
//   const p = MarshalParticles.create(element, {model, level, activity, theme});
//   p.set({level: "max"});  p.destroy();
//
// Needs characters.js first. Classic script, no library, nothing injected.
//
// A point has no life of its own. Its place is a function of its numbers and the time,
// so ribbons are exact, nothing drifts apart, and the graphics card does the work.
// All drawings share ONE WebGL context (a page may have only about 16) and are copied
// into plain 2D canvases. Without WebGL2 the same motions are computed here, with
// fewer points.
(function (root) {
  "use strict";
  const {character, levelOf} = root.MarshalCharacters;

  // ---------- the motions ----------
  // Each function is read twice: as JavaScript, and as the text of a shader ("let" becomes
  // "float"). So: only numbers with a decimal point, only the names below, and results
  // in X (along), Y (across, about -.5...5), Z (depth, -1..1), B (brightness).
  //   l place along the drawing   v place across, -1..1   k which ribbon   K how many
  //   s a random number of the point   T slow time of the shape   F time of the flow   q seed
  const {sin, cos, abs, pow, exp, floor, ceil, sqrt, min, max} = Math;
  const fract = x => x - floor(x), mod = (a, b) => a - b * floor(a / b), mix = (a, b, t) => a + (b - a) * t;
  let X = 0, Y = 0, Z = 0, B = 0;

  const MOTIONS = {
    // A cloth: sin() of the place across folds it, and points crowd where it turns.
    silk(l, v, k, K, s, T, F, q) {
      let o = k * 2.4 + q * 6.0;
      let c = 0.15 * sin(l * 1.25 + o + T * 0.23) + 0.075 * sin(l * 2.9 - o * 1.7 - T * 0.19) + 0.03 * sin(l * 5.3 + o * 2.0 + T * 0.31);
      let turn = l * 1.9 + o * 1.3 + T * 0.21 + 1.1 * sin(l * 1.3 - T * 0.16 + o);
      let w = 0.012 + 0.2 * pow(0.5 + 0.5 * sin(turn), 1.6);
      let fold = v * 2.5 + 1.9 * sin(l * 1.7 - T * 0.27 + o);
      let y = sin(fold) + 0.5 * sin(v * 4.6 + l * 2.6 + T * 0.24 + o);
      X = l + 0.55 * cos(fold) * w;
      Y = c + w * y;
      Z = cos(fold);
      B = 0.6 + 0.2 * Z + 0.34 * pow(1.0 - w * 4.6, 4.0) + 0.3 * pow(abs(sin(fold)), 12.0);
    },
    // Taut strings between moving knots, with bright beads racing along them.
    threads(l, v, k, K, s, T, F, q) {
      let j = (k + 0.5) / K * 2.0 - 1.0;
      let side = floor(s * 2.0) * 2.0 - 1.0;
      let p = l * 1.3 + 0.8 * sin(l * 0.61 - T * 0.13 + q * 9.0) + side * (0.9 + T * 0.33) + q * 6.0;
      let open = sin(p) + 0.22 * sin(p * 2.0 + T * 0.4);
      X = l;
      Y = 0.36 * j * open + 0.055 * side * sin(l * 0.9 - T * 0.3) + v * 0.0035;
      Z = side * cos(p) * 0.7;
      let bead = fract(l * 0.55 - F * 0.42 + fract(k * 0.618 + side * 0.3) );
      B = 0.34 + 0.25 * (1.0 - abs(open)) + 0.8 * pow(bead, 5.0);
    },
    // Three strands of fine hair, plaited: they swing round each other, part and join.
    // The twist is uneven along the way, so no piece of it repeats.
    braid(l, v, k, K, s, T, F, q) {
      let n = q * 6.0;
      let strand = mod(k, 3.0);
      let hair = (floor(k / 3.0) + 0.5) / max(1.0, ceil(K / 3.0)) * 2.0 - 1.0;
      let p = l * 2.5 + 0.95 * sin(l * 0.83 + T * 0.15 + n) + 0.7 * sin(l * 0.37 - T * 0.11 + n * 1.7) - F * 0.34 + strand * 2.0944;
      let open = 0.5 + 0.5 * sin(l * 0.71 - T * 0.19 + strand * 1.3 + n * 0.6);
      let turn = p + hair * (0.12 + 0.5 * open) + v * 0.05;
      X = l + 0.05 * cos(turn);
      Y = (0.13 + 0.2 * open) * sin(turn) + 0.07 * sin(l * 0.93 + T * 0.21 + n) + 0.05 * hair * open * cos(p * 0.5) + v * 0.006;
      Z = cos(turn);
      B = 0.42 + 0.34 * Z + 0.5 * pow(0.5 + 0.5 * sin(l * 1.1 - F * 1.3 + strand * 2.4 + hair * 0.8), 9.0);
    },
    // A net in the wind: half of the points run along it, half across.
    lattice(l, v, k, K, s, T, F, q) {
      let across = floor(s * 2.0);
      let step = 0.62 / K;
      let row = (k + 0.5) / K * 2.0 - 1.0;
      let a = mix(l, (floor(l / step) + 0.5) * step, across);
      let b = mix(row, v, across);
      let n = q * 6.0;
      let h = sin(a * 1.9 + b * 1.1 - T * 0.55 + n) + 0.55 * sin(a * 3.1 - b * 2.3 + T * 0.43);
      X = a + 0.10 * b + 0.05 * h;
      Y = 0.27 * b * (0.86 + 0.24 * sin(a * 1.2 + T * 0.3 + n)) + 0.115 * h;
      Z = 0.62 * h;
      B = 0.42 + 0.2 * h + 0.42 * pow(0.5 + 0.5 * sin(a * 2.4 + b * 1.4 - F * 1.6), 8.0);
    },
    // Dust in still air: no edge, no line.
    drift(l, v, k, K, s, T, F, q) {
      let n = q * 6.0 + s * 6.2832;
      let y = v * (0.55 + 0.45 * s);
      X = l + 0.12 * sin(T * 0.3 + n + y * 3.0);
      Y = 0.34 * y * (0.62 + 0.38 * sin(l * 1.6 + T * 0.2)) + 0.07 * sin(l * 2.2 + T * 0.27 + y * 2.0) + 0.03 * sin(T * 0.6 + n * 3.0);
      Z = sin(n + T * 0.25);
      B = 0.55 + 0.4 * Z;
    },
  };
  const ORDER = Object.keys(MOTIONS);

  // ---------- strength ----------
  // The model's strength and the thinking level make one number; the look follows from it.
  function lookOf(options) {
    const c = character(options.model, options.provider), level = levelOf(options.level, options.model);
    const power = c.strength * (.26 + .74 * level);
    const act = ACTIVITY[options.activity] || ACTIVITY.idle;
    const tint = (hex, sat, light) => {
      const n = parseInt(hex.slice(1), 16), rgb = [n >> 16 & 255, n >> 8 & 255, n & 255].map(x => x / 255);
      const grey = rgb[0] * .3 + rgb[1] * .59 + rgb[2] * .11, pale = light ? .35 + grey * .5 : grey * .9 + .1;
      return rgb.map(x => pale + (x - pale) * sat);
    };
    const light = options.theme === "light", sat = (.46 + .54 * min(1, power * 1.2)) * act.colour;
    const colours = (light ? c.light : c.dark).map(hex => tint(hex, sat, light));
    return {
      c, light, power,
      // Everything here is a number that moves softly to its new value.
      to: [
        (.12 + .88 * pow(power, 1.3)) * act.points,      // 0 share of the points
        (.74 + .26 * power) * act.bright,                   // 1 brightness
        c.speed * (.35 + .9 * power) * act.speed,         // 2 speed
        (.66 + .34 * power) * act.reach,                  // 3 how far it spreads
        act.gather, act.dust, act.breath,                 // 4 5 6
        ...colours[0], ...colours[1], ...colours[2],      // 7..15
        options.fill === undefined ? 2 : options.fill,    // 16 how much of the width is filled
      ],
    };
  }
  const ACTIVITY = {
    idle:    {points: .78, bright: .9, speed: .16, reach: .9, gather: 0, dust: 1, breath: 1, colour: .9},
    working: {points: 1, bright: 1, speed: 1, reach: 1, gather: 0, dust: 1, breath: 0, colour: 1},
    waiting: {points: .85, bright: 1, speed: .12, reach: .8, gather: .62, dust: .6, breath: .6, colour: 1},
    failed:  {points: .5, bright: .85, speed: .05, reach: 1, gather: 0, dust: 4, breath: 0, colour: .3},
  };
  const VALUES = 17, SETTLE = 13;   // a critically damped spring: 90% after about 300 ms

  // ---------- the points ----------
  // An even sequence, not chance: any first part of it covers the ribbon evenly, so a
  // stronger level only adds points between those that are there.
  const MOST = 480000;
  let points = null;
  function pointData() {
    if (points) return points;
    points = new Uint16Array(MOST * 8);
    let r = 1234567;
    const rnd = () => (r = Math.imul(r, 1664525) + 1013904223 >>> 0) / 4294967296;
    for (let i = 0, o = 0; i < MOST; i++) {
      const g = sqrt(-2 * Math.log(1 - rnd())), a = rnd() * 6.2832, unit = x => 65535 * min(1, max(0, x));
      points[o++] = 65535 * fract(.5 + i * .8191725134);  // along
      points[o++] = 65535 * fract(.5 + i * .6710436067);  // across
      points[o++] = 65535 * fract(.5 + i * .5497004779);  // which ribbon
      points[o++] = 65535 * rnd();
      points[o++] = unit(.5 + g * cos(a) / 8);            // two bell curves, for dust
      points[o++] = unit(.5 + g * sin(a) / 8);
      points[o++] = 65535 * rnd();
      points[o++] = 65535 * rnd();
    }
    return points;
  }

  const AMOUNT = {silk: 1.6, threads: .95, braid: 1, lattice: .9, drift: .6};
  const SHINE = {silk: 1.2, threads: 1.65, braid: 1.3, lattice: 1.6, drift: 1.9};
  const TIGHT = {silk: .5, threads: .34, braid: .85, lattice: .5, drift: .62};   // how much of the shape a small square shows

  // How the drawing lies in its box, in units of the box's height.
  function layout(kind, w, h, dpr) {
    const aspect = w / h, wide = min(1, max(0, (aspect - 1.6) / 2)), small = h < 60 * dpr && aspect < 1.6;
    let stretch = aspect > 1.6 ? pow(aspect / 1.6, .42) : 1;
    // A square or a large field shows the ribbons rising; a strip has them lying.
    let angle = -.52 * (1 - wide), scale = h * (aspect < .8 ? max(aspect / .8, .6) : 1);
    if (small) { stretch = TIGHT[kind] || 1; scale *= 1.04; }
    let length = (w * abs(cos(angle)) + h * abs(sin(angle))) / (scale * stretch) + (small ? .1 : .5);
    const area = w * h, count = min(MOST, 3.6 * pow(area, .86) * AMOUNT[kind] * (1 + 1.6 * exp(-area / 9000 / dpr)));
    // Few points on much room shine more, many on little room less.
    const gain = min(1.3, max(.62, 1.15 * sqrt(.27 * AMOUNT[kind] * area / count)));
    return {stretch, angle, scale, length, count, gain: gain * SHINE[kind] * (small ? 2.1 : area < 60000 * dpr ? 1.25 : 1), side: min(small ? .16 * w : .12 * w, 46 * dpr), top: small ? .14 * h : .1 * h};
  }

  // Lines closer than about three pixels would melt into a haze: a low box shows fewer.
  const linesIn = (item, c) => c.kind === "threads" ? min(c.count, max(4, Math.round(item.cssH / 5)))
    : c.kind === "lattice" ? min(c.count, max(4, Math.round(item.cssH / 5.5))) : c.count;

  // ---------- WebGL ----------
  let gl = null, sheet = null, programs = null, tried = false;
  const VERTEX = `#version 300 es
precision highp float; precision highp int;
layout(location=0) in vec4 p; layout(location=1) in vec4 r;
uniform vec2 box, rim; uniform float gain; uniform vec4 lay; uniform float K, N, T, F, q, dpr, second, light;
uniform float d[17];
out vec4 ink; out float size;
float X, Y, Z, B;
void motion(float l, float v, float k, float K, float s, float T, float F, float q) {
BODY
}
void main() {
  gl_Position = vec4(3.0); gl_PointSize = 1.0; ink = vec4(0.0); size = 1.0;
  float rank = float(gl_VertexID) / N;
  float seen = clamp((d[0] - rank) * 14.0 + 0.0, 0.0, 1.0);
  if (seen <= 0.0) return;
  float k = floor(p.z * K * 0.99999), v = p.y * 2.0 - 1.0;
  float a = fract(p.x + F * 0.05 * (0.8 + 0.4 * r.w));
  motion((a - 0.5) * lay.w, v * (1.0 - d[4] * 0.75), k, K, p.w, T, F, q);
  vec2 bell = (r.xy - 0.5) * 8.0;
  float far = pow(r.z, 9.0);
  Y *= d[3] * (1.0 + 0.05 * d[6] * sin(T * 1.4)) * (1.0 - 0.35 * d[4]);
  Y = 0.43 * tanh(Y / 0.43);   // near the border it bends back instead of being cut
  vec2 at = vec2(X * lay.x, Y) + bell * (0.0022 + 0.05 * far * d[5] + 0.012 * max(0.0, d[5] - 1.0));
  float c = cos(lay.y), n = sin(lay.y);
  at = vec2(at.x * c - at.y * n, at.x * n + at.y * c) * lay.z;
  float side = (at.x + box.x * 0.5) / box.x, soft = min(0.16, 26.0 * dpr / box.x);
  float front = d[16] - side;
  float rag = front / soft - r.z * r.z * 1.6;
  at.y += bell.y * lay.z * 0.05 * (1.0 - smoothstep(0.0, 2.2, front / soft));
  float alpha = seen * (d[16] > 1.5 ? 1.0 : smoothstep(-0.3, 0.5, rag));
  // The drawing has no border: it ends in dust.
  vec2 rest = (box * 0.5 - abs(at)) / rim;
  alpha *= smoothstep(0.0, 1.0, rest.x - r.z * 0.5) * smoothstep(0.0, 1.0, rest.y - r.w * 0.4);
  float b = clamp(B, 0.05, 1.5);
  // Every n-th ribbon has the second colour.
  float other = second > 0.5 ? step(second - 1.5, mod(k, second)) : 0.0;
  vec3 body = mix(vec3(d[7], d[8], d[9]), vec3(d[13], d[14], d[15]), other);
  vec3 tone = mix(body, mix(vec3(d[10], d[11], d[12]), body, other * 0.8), smoothstep(0.55, 1.35, b));
  size = max(1.0, dpr * (0.56 + 0.26 * smoothstep(0.7, 1.4, b) + 0.4 * step(0.992, r.w)));
  // One point in seventy is a wide, faint one: together they are the light around a ribbon.
  float halo = light < 0.5 ? step(0.986, fract(r.w * 61.0)) : 0.0;
  alpha *= gain * d[1] * (0.2 + 0.62 * b) * (1.0 - 0.35 * far);
  ink = light > 0.5 ? vec4(tone, 1.0) * min(1.0, alpha * 0.95) : vec4(tone, 0.7) * min(1.0, alpha) * mix(1.0, 0.14, halo);
  size = mix(size, min(9.0 * dpr, box.y * 0.3), halo);
  gl_PointSize = size + 1.0;
  gl_Position = vec4(at.x / box.x * 2.0, -at.y / box.y * 2.0, 0.0, 1.0);
}`;
  const FRAGMENT = `#version 300 es
precision mediump float;
in vec4 ink; in float size; out vec4 o;
void main() {
  float away = length(gl_PointCoord - 0.5) * (size + 1.0);
  float edge = clamp(size * 0.5 + 0.5 - away, 0.0, 1.0), inner = 1.0 - min(1.0, away * 2.0 / size);
  o = ink * (size > 4.5 ? inner * inner * 2.0 : edge);
}`;
  function openGL() {
    if (tried) return gl;
    tried = true;
    if (typeof document === "undefined" || api.forceCanvas) return null;
    sheet = document.createElement("canvas");
    gl = sheet.getContext("webgl2", {alpha: true, antialias: false, depth: false, stencil: false, premultipliedAlpha: true});
    if (!gl) return null;
    sheet.addEventListener("webglcontextlost", e => { e.preventDefault(); gl = programs = null; });
    sheet.addEventListener("webglcontextrestored", () => { tried = false; for (const i of all) i.stale = true; wake(); });
    try { build(); } catch (problem) { console.warn("Particles: " + problem.message); gl = programs = null; }
    return gl;
  }
  function build() {
    const shader = (type, text) => {
      const s = gl.createShader(type);
      gl.shaderSource(s, text);
      gl.compileShader(s);
      if (!gl.getShaderParameter(s, gl.COMPILE_STATUS)) throw Error(gl.getShaderInfoLog(s) || "shader");
      return s;
    };
    const fragment = shader(gl.FRAGMENT_SHADER, FRAGMENT);
    programs = {};
    for (const kind of ORDER) {
      const text = MOTIONS[kind].toString();
      const body = text.slice(text.indexOf("{") + 1, text.lastIndexOf("}")).replace(/\blet\b/g, "float");
      const program = gl.createProgram();
      gl.attachShader(program, shader(gl.VERTEX_SHADER, VERTEX.replace("BODY", () => body)));
      gl.attachShader(program, fragment);
      gl.linkProgram(program);
      if (!gl.getProgramParameter(program, gl.LINK_STATUS)) throw Error(gl.getProgramInfoLog(program) || "link");
      const at = {};
      for (const name of ["rim", "gain", "box", "lay", "K", "N", "T", "F", "q", "dpr", "second", "light", "d"]) at[name] = gl.getUniformLocation(program, name);
      programs[kind] = {program, at};
    }
    gl.bindBuffer(gl.ARRAY_BUFFER, gl.createBuffer());
    gl.bufferData(gl.ARRAY_BUFFER, pointData(), gl.STATIC_DRAW);
    gl.enableVertexAttribArray(0);
    gl.enableVertexAttribArray(1);
    gl.vertexAttribPointer(0, 4, gl.UNSIGNED_SHORT, true, 16, 0);
    gl.vertexAttribPointer(1, 4, gl.UNSIGNED_SHORT, true, 16, 8);
    // Points add up, but only as far as their own bright colour: a dense core turns amber,
    // never white or yellow. On paper the same sum is ink.
    gl.enable(gl.BLEND);
    gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA);
    gl.enable(gl.SCISSOR_TEST);
    gl.clearColor(0, 0, 0, 0);
  }

  // Many small drawings go onto one sheet and are copied from it together.
  const SHEET = 4096;
  function drawAll(list) {
    if (!openGL()) return list.forEach(drawPlain);
    let batch = [], x = 0, y = 0, row = 0, w = 0;
    const flush = () => {
      if (!batch.length) return;
      if (sheet.width < w || sheet.height < y + row) {
        sheet.width = max(sheet.width, w);
        sheet.height = max(sheet.height, y + row);
      }
      for (const [item, left, top] of batch) paintGL(item, left, sheet.height - top - item.h);
      for (const [item, left, top] of batch) {
        item.pen.clearRect(0, 0, item.w, item.h);
        item.pen.drawImage(sheet, left, top, item.w, item.h, 0, 0, item.w, item.h);
      }
      batch = []; x = y = row = w = 0;
    };
    for (const item of list) {
      if (x && x + item.w > SHEET) { x = 0; y += row; row = 0; }
      if (y && y + item.h > SHEET) flush();
      batch.push([item, x, y]);
      x += item.w; row = max(row, item.h); w = max(w, x);
    }
    flush();
  }
  function paintGL(item, left, bottom) {
    gl.viewport(left, bottom, item.w, item.h);
    gl.scissor(left, bottom, item.w, item.h);
    gl.clear(gl.COLOR_BUFFER_BIT);
    for (const layer of item.layers) {
      const {program, at} = programs[layer.c.kind], lay = item.lay[layer.c.kind], d = layer.now, total = lay.count * quality;
      gl.useProgram(program);
      gl.uniform2f(at.box, item.w, item.h); gl.uniform2f(at.rim, lay.side, lay.top); gl.uniform1f(at.gain, lay.gain / sqrt(quality));
      gl.uniform4f(at.lay, lay.stretch, lay.angle, lay.scale, lay.length);
      gl.uniform1f(at.K, linesIn(item, layer.c)); gl.uniform1f(at.N, total);
      gl.uniform1f(at.T, layer.T); gl.uniform1f(at.F, layer.F);
      gl.uniform1f(at.q, layer.c.seed); gl.uniform1f(at.dpr, item.dpr);
      gl.uniform1f(at.second, layer.c.second); gl.uniform1f(at.light, layer.light ? 1 : 0);
      gl.uniform1fv(at.d, d);
      gl.drawArrays(gl.POINTS, 0, Math.ceil(min(1, max(0, d[0])) * total));
    }
  }

  // ---------- without WebGL ----------
  // The same places, one device pixel each, at most 14000 of them.
  function drawPlain(item) {
    const {w, h, dpr} = item, data = pointData(), pixels = item.pixels ||= item.pen.createImageData(w, h);
    const out = pixels.data;
    out.fill(0);
    for (const layer of item.layers) {
      const d = layer.now, c = layer.c, move = MOTIONS[c.kind], K = linesIn(item, c), lay = item.lay[c.kind], full = lay.count;
      const total = min(full, api.plainMost), many = min(1, d[0]) * total, gain = lay.gain * sqrt(full / total) * 1.3;
      const co = cos(lay.angle), si = sin(lay.angle), soft = min(.16, 26 * dpr / w);
      for (let i = 0; i < many; i++) {
        const o = i * 8, U = 1 / 65535, k = floor(data[o + 2] * U * K * .99999), rz = data[o + 6] * U, far = pow(rz, 9);
        const a = fract(data[o] * U + layer.F * .05 * (.8 + .4 * data[o + 7] * U));
        move((a - .5) * lay.length, (data[o + 1] * U * 2 - 1) * (1 - d[4] * .75), k, K, data[o + 3] * U, layer.T, layer.F, c.seed);
        const wide = .0022 + .05 * far * d[5] + .012 * max(0, d[5] - 1);
        const x = X * lay.stretch + (data[o + 4] * U - .5) * 8 * wide;
        const y = .43 * Math.tanh(Y * d[3] * (1 + .05 * d[6] * sin(layer.T * 1.4)) * (1 - .35 * d[4]) / .43) + (data[o + 5] * U - .5) * 8 * wide;
        const px = floor((x * co - y * si) * lay.scale + w / 2), py = floor((x * si + y * co) * lay.scale + h / 2);
        if (px < 0 || py < 0 || px >= w || py >= h) continue;
        if (d[16] <= 1.5 && (d[16] - px / w) / soft < rz * rz * 1.6) continue;
        const inX = (w / 2 - abs(px - w / 2)) / lay.side, inY = (h / 2 - abs(py - h / 2)) / lay.top;
        if (inX < .5 + rz * .5 || inY < .5 + rz * .4) continue;
        const b = min(1.5, max(.05, B)), t = min(1, max(0, (b - .55) / .8)), other = c.second && k % c.second === c.second - 1 ? 1 : 0;
        const alpha = min(1, gain * d[1] * (.22 + .62 * b)), at = 4 * (py * w + px), base = other ? 13 : 7;
        const keep = layer.light ? out[at + 3] / 255 : 0;
        for (let n = 0; n < 3; n++) {
          const tone = 255 * mix(d[base + n], d[10 + n], t * (other ? .35 : 1));
          out[at + n] = layer.light ? tone : min(255, max(out[at + n], tone));
        }
        out[at + 3] = min(255, layer.light ? 255 * (keep + alpha * (1 - keep)) : out[at + 3] + 255 * alpha);
      }
    }
    item.pen.putImageData(pixels, 0, 0);
  }

  // ---------- one clock for all ----------
  const all = new Set();
  let ticking = 0, last = 0, odd = false;
  const still = root.matchMedia ? root.matchMedia("(prefers-reduced-motion: reduce)") : {matches: false};
  still.addEventListener?.("change", () => { for (const i of all) i.stale = true; wake(); });
  if (root.document) document.addEventListener("visibilitychange", wake);

  // A machine that cannot keep up gets fewer, brighter points; all drawings alike, so
  // levels stay comparable. If fewer points do not help, the screen itself is slow (a
  // power-saving mode) and the points come back.
  let quality = 1, frames = 0, spent = 0, before = 0, tries = 0;
  function pace(gap) {
    if (gap > .2) { frames = spent = 0; return; }
    spent += gap;
    if (++frames < 60) return;
    const mean = spent / frames;
    frames = spent = 0;
    if (before && mean > before * .9) { quality = 1; tries = 9; }
    before = 0;
    if (mean > .021 && tries < 3) { tries++; before = mean; quality *= .6; }
  }

  // The clock runs only while something is on screen and moves.
  function wake() {
    if (ticking || document.hidden) return;
    for (const i of all) if (i.shown && (i.stale || !still.matches)) {
      last = 0;
      ticking = requestAnimationFrame(tick);
      return;
    }
  }
  function tick(now) {
    ticking = 0;
    if (document.hidden) return;
    const real = last ? (now - last) / 1000 : 0, gap = last ? min(.05, real) : 1 / 60, list = [];
    if (real) pace(real);
    last = now;
    odd = !odd;
    let more = false;
    for (const item of all) {
      if (!item.shown) continue;
      const calm = still.matches;
      if (calm && !item.stale) continue;
      item.owed += gap;
      more ||= !calm;
      // Quiet states move so slowly that every second frame is enough.
      if (item.quiet && odd && !item.stale && !item.moving) continue;
      if (measure(item)) { advance(item, item.owed, calm); list.push(item); }
      item.owed = 0;
      item.stale = false;
    }
    if (list.length) {
      const from = performance.now();
      drawAll(list);
      api.last = {ms: performance.now() - from, drawings: list.length};
      api.onframe?.(api.last);
    }
    if (more) { const keep = last; wake(); last = keep; }
  }
  function measure(item) {
    const dpr = min(3, root.devicePixelRatio || 1), w = Math.round(item.cssW * dpr), h = Math.round(item.cssH * dpr);
    if (!w || !h) return false;
    if (w !== item.w || h !== item.h || dpr !== item.dpr) {
      if (w !== item.w || h !== item.h) { item.canvas.width = item.w = w; item.canvas.height = item.h = h; }
      item.dpr = dpr;
      item.pixels = null;
      item.lay = {};
      for (const kind of ORDER) item.lay[kind] = layout(kind, w, h, dpr);
    }
    return true;
  }
  function advance(item, dt, calm) {
    item.moving = false;
    for (const layer of [...item.layers]) {
      const {now, to, rate} = layer;
      for (let i = 0; i < VALUES; i++) {
        if (calm) { now[i] = to[i]; rate[i] = 0; continue; }
        // The exact step of the spring, so a slow frame cannot make it swing.
        const away = now[i] - to[i], push = rate[i] + SETTLE * away, fade = exp(-SETTLE * dt);
        now[i] = to[i] + (away + push * dt) * fade;
        rate[i] = (rate[i] - SETTLE * push * dt) * fade;
        if (abs(now[i] - to[i]) > .004) item.moving = true;
      }
      if (calm) { layer.T = layer.c.still; layer.F = layer.c.still; }
      else { layer.T += dt * (.35 + .65 * now[2]); layer.F += dt * now[2]; }
      // After hours the numbers lose their fine digits: grow a fresh one instead.
      if (layer.T > 20000 && !layer.leaving) {
        layer.leaving = true;
        layer.to = [0, ...to.slice(1)];
        const fresh = Float32Array.from(to);
        fresh[0] = 0;
        item.layers.push({...layer, leaving: false, to, now: fresh, rate: new Float32Array(VALUES), T: layer.c.still, F: layer.c.still});
      }
      if (layer.leaving && now[0] < .004) item.layers.splice(item.layers.indexOf(layer), 1);
    }
  }

  const seen = root.IntersectionObserver && new IntersectionObserver(entries => {
    for (const e of entries) { const i = e.target.marshalParticles; if (i) { i.shown = e.isIntersecting; i.stale = true; } }
    wake();
  }, {rootMargin: "40px"});
  const sized = root.ResizeObserver && new ResizeObserver(entries => {
    for (const e of entries) {
      const i = e.target.marshalParticles;
      if (i) { i.cssW = e.contentRect.width; i.cssH = e.contentRect.height; i.stale = true; }
    }
    wake();
  });

  // options: model, level (a name, 0..1, or {index, count}), activity (idle, working,
  // waiting, failed: always what really happens), theme (dark, light), provider (only
  // helps for a name nobody knows), fill (0..1 of the width; leave out for all of it).
  function create(target, options = {}) {
    const own = target.tagName !== "CANVAS";
    const canvas = own ? document.createElement("canvas") : target;
    if (own) {
      Object.assign(canvas.style, {position: "absolute", inset: "0", width: "100%", height: "100%", display: "block", pointerEvents: "none"});
      canvas.setAttribute("aria-hidden", "true");
      target.prepend(canvas);
    }
    const item = {canvas, pen: canvas.getContext("2d"), layers: [], shown: !seen, stale: true, owed: 0,
      cssW: canvas.clientWidth, cssH: canvas.clientHeight, w: 0, h: 0, dpr: 0, quiet: false, moving: false};
    let given = {activity: "idle", theme: "dark", ...options};

    function apply() {
      const look = lookOf(given);
      let layer = item.layers.find(l => !l.leaving);
      // Another shape, or ink instead of light, cannot turn into this one: the old
      // thins out while the new one grows.
      if (!layer || layer.c.kind !== look.c.kind || layer.c.count !== look.c.count || layer.c.seed !== look.c.seed || layer.light !== look.light) {
        if (layer) { layer.leaving = true; layer.to[0] = 0; }
        if (layer && layer.light !== look.light) item.layers = [];
        const now = Float32Array.from(look.to);
        now[0] = 0;
        // Each drawing starts elsewhere in the motion, so equal rows do not move as one.
        const start = look.c.still + (still.matches ? 0 : item.layers.length || !layer ? 0 : layer.T - look.c.still);
        item.layers.push(layer = {c: look.c, light: look.light, now, rate: new Float32Array(VALUES), T: start, F: start});
      }
      layer.c = look.c;
      layer.to = look.to;
      item.quiet = given.activity !== "working";
      item.stale = true;
      wake();
    }
    canvas.marshalParticles = item;
    all.add(item);
    apply();
    sized?.observe(canvas);
    seen?.observe(canvas);
    return {
      canvas,
      set(change) { given = {...given, ...change}; apply(); },
      destroy() {
        seen?.unobserve(canvas);
        sized?.unobserve(canvas);
        all.delete(item);
        delete canvas.marshalParticles;
        if (own) canvas.remove();
      },
    };
  }

  const api = root.MarshalParticles = {create, lookOf, plainMost: 14000, forceCanvas: false, last: null, onframe: null,
    // For measuring: draws everything on screen n times and waits for the graphics card.
    measure(n = 1) {
      const list = [...all].filter(i => i.shown && measure(i)), px = new Uint8Array(4), from = performance.now();
      for (let j = 0; j < n; j++) { for (const i of list) advance(i, 1 / 60, false); drawAll(list); }
      if (gl) gl.readPixels(0, 0, 1, 1, gl.RGBA, gl.UNSIGNED_BYTE, px);
      return (performance.now() - from) / n;
    },
    get quality() { return quality; },
    get clockRuns() { return !!ticking; },
    get usesGL() { return !!gl; }};
})(globalThis);

// The control of the thinking level: the model's particles fill the chosen part.
// Same contract as thinkingBar(options, choose) in console-provider.js, plus look().
//   const c = MarshalLevelControl(() => list, option => ...);
//   c.look({model, provider, theme, activity}); c.update(list, currentIndex, usable);
(function (root) {
  "use strict";
  root.MarshalLevelControl = function (options, choose) {
    const make = (tag, cls) => { const el = document.createElement(tag); el.className = cls; return el; };
    const element = make("div", "pl"), room = make("div", "pl-room"), stops = make("div", "pl-stops"), word = make("span", "pl-word");
    let count = 0, at = -1, held = null, usable = false, timer = null, model = {}, particles = null;
    element.setAttribute("role", "slider");
    element.setAttribute("aria-label", "Thinking level");
    element.setAttribute("aria-valuemin", "1");
    element.setAttribute("data-choice", "level");
    element.tabIndex = 0;
    element.append(room, stops, word);

    // The name always stands behind the particles' end, so the last stop leaves room for it
    // (.pl-room ends 68px before the right edge).
    const place = i => (i + 1) / count * (1 - 68 / Math.max(200, element.clientWidth || 280));
    function draw() {
      const now = held ?? at, o = options()[now], text = o ? o.name || o.id : "not known", end = o ? place(now) : 0;
      word.textContent = text;
      word.style.left = `calc(${100 * end}% + 9px)`;
      const width = element.clientWidth || 280, covered = end + (word.offsetWidth + 16) / width;
      [...stops.children].forEach((stop, i) => {
        stop.style.left = 100 * place(i) + "%";
        stop.hidden = place(i) <= covered;
      });
      element.setAttribute("aria-valuenow", String(now + 1));
      element.setAttribute("aria-valuetext", text);
      const look = {...model, level: o ? (o.id in root.MarshalCharacters.LEVELS ? o.id : {index: now, count}) : undefined, fill: o ? (now + 1) / count : 0};
      if (particles) particles.set(look); else particles = root.MarshalParticles.create(room, look);
    }
    function update(list, current, can) {
      usable = can;
      if (list.length !== count) {
        count = list.length;
        element.setAttribute("aria-valuemax", String(count));
        stops.replaceChildren(...list.map(() => make("i", "")));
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
    function near(e) {
      const box = element.getBoundingClientRect(), x = (e.clientX - box.left) / box.width;
      let best = 0;
      for (let i = 1; i < count; i++) if (Math.abs(place(i) - x) < Math.abs(place(best) - x)) best = i;
      return best;
    }
    element.addEventListener("pointerdown", e => {
      if (!usable || e.button) return;
      clearTimeout(timer);
      timer = null;
      element.setPointerCapture?.(e.pointerId);
      held = near(e);
      draw();
    });
    element.addEventListener("pointermove", e => {
      if (held === null || timer || !element.hasPointerCapture?.(e.pointerId)) return;
      const next = near(e);
      if (next !== held) { held = next; draw(); }
    });
    element.addEventListener("pointerup", () => { if (held !== null && !timer) pick(); });
    element.addEventListener("pointercancel", () => { held = null; draw(); });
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
    const sized = root.ResizeObserver && new ResizeObserver(() => { if (count) draw(); });
    sized?.observe(element);
    return {element, update, settle,
      look(next) { model = next; if (count) draw(); },
      destroy() { settle(); sized?.disconnect(); particles?.destroy(); particles = null; }};
  };
})(globalThis);
