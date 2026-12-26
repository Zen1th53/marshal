package web_test

import "testing"

func TestThinkingPill(t *testing.T) {
	b := newBrowser(t)
	b.script("console-particles.js", "console-level.js")
	b.run(`
	  matchMedia = () => ({matches:true});
	  ResizeObserver = class { constructor(measure) { this.observe = measure } };
	  const levels = [{id:"", name:"Default", isDefault:true}, {id:"low", name:"Low"}, {id:"top", name:"Very High"}];
	  const choices = [], level = consoleLevel(() => levels, o => choices.push(o.id));
	  const track = level.element, pill = track.querySelector(".cl-pill");
	  level.update(levels, 0, true);
	  const press = (target, type, clientX) => target.dispatchEvent(new Event(type, {bubbles:true, clientX}));
	  const clickStep = i => {
	    const dot = track.querySelector(".cl-dots").children[i];
	    press(dot, "pointerdown", parseFloat(dot.style.transform.split("(")[1]));
	    press(track, "pointerup");
	  };
	  clickStep(2);
	`)
	b.says(`choices.join(",") + "/" + pill.textContent`, "top/very high")
	b.says(`track.querySelector("[data-default]").hidden`, "false")
	b.run(`clickStep(0)`)
	b.says(`choices.join(",") + "/" + pill.textContent`, "top,/default")
	b.run(`press(pill, "pointerdown", 60); press(track, "pointermove", 410); press(track, "pointerup")`)
	b.says(`choices.join(",") + "/" + pill.textContent`, "top,,low/low")
	b.run(`track.dispatchEvent(new Event("keydown", {key:"Home"})); level.settle()`)
	b.says(`choices.join(",") + "/" + pill.textContent`, "top,,low,/default")
}

// Every model keeps its own particles in the Thinking bar: its colours in both themes and
// its motion. The level only makes them richer.
func TestParticlesOfEachModel(t *testing.T) {
	b := newBrowser(t)
	b.script("console-particles.js", "console-level.js")
	b.run(`
	  matchMedia = () => ({matches:true});
	  ResizeObserver = class { constructor(measure) { this.observe = measure } };
	  const levels = [{id:"low", name:"Low"}, {id:"high", name:"High"}, {id:"max", name:"Max"}];
	  const drawn = (model, theme, at) => {
	    document.documentElement.dataset.theme = theme;
	    const level = consoleLevel(() => levels, () => {});
	    level.look({model});
	    level.update(levels, at, true);
	    const layer = level.element.querySelector("canvas").marshalParticles.layers.find(l => !l.leaving);
	    return {kind: layer.c.kind, light: layer.light, points: layer.to[0], speed: layer.to[2], reach: layer.to[3],
	      colours: [7, 10, 13].map(n => layer.to.slice(n, n + 3).map(x => Math.round(x * 255)).join(" "))};
	  };
	  const models = ["claude-opus-5-5", "gpt-6-astra", "gemini-4-neon", "glm-5", "a model nobody knows"];
	  const distinct = list => new Set(list).size;
	`)
	for _, theme := range []string{"dark", "light"} {
		b.run(`globalThis.bars = models.map(m => drawn(m, "` + theme + `", 2))`)
		b.says(`bars.every(x => x.light === `+map[string]string{"dark": "false", "light": "true"}[theme]+`)`, "true")
		b.says(`"motions " + distinct(bars.map(x => x.kind))`, "motions 5")
		for _, n := range []string{"0", "1", "2"} {
			b.says(`"colours " + distinct(bars.map(x => x.colours[`+n+`]))`, "colours 5")
		}
		b.says(`"of one model " + Math.min(...bars.map(x => distinct(x.colours)))`, "of one model 3")
	}
	b.says(`"in the dark " + distinct(["claude-opus-5-5", "claude-sonnet-5", "claude-haiku-5"].map(m => drawn(m, "dark", 2).colours[0]))`, "in the dark 3")
	b.says(`models.every(m => { const low = drawn(m, "dark", 0), max = drawn(m, "dark", 2);
	  return max.points > low.points * 1.3 && max.speed > low.speed * 1.3 && max.reach > low.reach })`, "true")
}
