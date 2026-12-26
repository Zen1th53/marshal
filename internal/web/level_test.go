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
