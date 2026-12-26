package web_test

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// An engine that draws the map as it was leaves a sentence, and the next one that
// brings a revision takes it away. An area whose parts lie apart is drawn all the same.
func TestAMapThatCameOutTheSame(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	revision := make(chan int, 1)
	revision <- 1
	needs.Map = web.MapNeeds{
		Show: func(web.MapLook) (web.Drawing, error) {
			n := <-revision
			revision <- n
			return web.Drawing{Revision: n, Digest: "d", Accepted: true, Parts: []web.MapBox{{ID: "a", Name: "Start"}, {ID: "b", Name: "Prices"}, {ID: "c", Name: "Page"}},
				Lines: []web.MapLine{{ID: "l1", From: "a", To: "b"}, {ID: "l2", From: "b", To: "c"}},
				Areas: []web.MapArea{{ID: "x", Name: "What the visitor sees", Parts: []string{"a", "c"}}, {ID: "y", Name: "Money", Parts: []string{"b"}}}}, nil
		},
		CreateWith: func(_ context.Context, words string, _ web.MapBuilder) <-chan web.MapEvent {
			if words == "new" {
				revision <- 1 + <-revision
			}
			out := make(chan web.MapEvent, 1)
			done := web.MapEvent{Kind: web.MapFinished}
			if words == "told" {
				done.Text = "Played drew the same map again. Revision 1 stays accepted."
			}
			out <- done
			close(out)
			return out
		},
	}
	_, p := openWith(t, needs)
	p.shows("places.map.state", "map")
	p.says(p.do("map", "create", fields{"words": "same"}), "done")
	b := mountMap(t, p.json("GET", "/api/architecture", nil), p.shows("places.map.drawing.state", "same"))
	b.says(`slot.textContent`, "drew the same map", "Revision 1 stays.")
	b.says(`slot.querySelectorAll(".ca-group").map(g => g.getAttribute("aria-label")).join()`, "Area What the visitor sees,Area What the visitor sees,Area Money")
	b.says(`slot.querySelectorAll(".ca-group text").map(n => n.textContent).join()`, "What the visitor sees 1/2,What the visitor sees 2/2,Money")
	// No frame of an area holds a part of something else.
	b.says(`slot.querySelectorAll(".ca-group").filter(g => { const r = g.querySelector("rect"), at = n => Number(r.getAttribute(n));
		return snapshot.layouts.architecture.nodes.filter(n => n.x < at("x") + at("width") && n.x + n.width > at("x") && n.y < at("y") + at("height") && n.y + n.height > at("y")).length !== 1; }).length`, "0")
	b.calm()

	// What the drawing itself says of it goes before the words of the page.
	p.says(p.do("map", "create", fields{"words": "told"}), "done")
	// The words come with the end of the drawing, that it is the same map after a look at it.
	p.shows("places.map.drawing.said", "Played drew the same map again. Revision 1 stays accepted.")
	b = mountMap(t, p.json("GET", "/api/architecture", nil), p.shows("places.map.drawing.state", "same"))
	b.says(`slot.textContent`, "Played drew the same map again. Revision 1 stays accepted.")
	b.calm()

	p.says(p.do("map", "create", fields{"words": "new"}), "done")
	if board := p.shows("places.map.drawing", nil); at(p.json("GET", "/api/architecture", nil), "revision") != 2.0 {
		t.Errorf("the new revision is not there: %v", at(board, "places.map"))
	}
}

// Every time of day on the page is told in 24 hours.
func TestTimesAreToldInOneWay(t *testing.T) {
	t.Parallel()
	for name, text := range newBrowser(t).files {
		for _, m := range regexp.MustCompile(`toLocale(?:Time)?String\([^\n]*?\bhour: "[^\n]*`).FindAllString(text, -1) {
			if !strings.Contains(m, `hourCycle: "h23"`) {
				t.Errorf("%s tells a time with AM and PM: %s", name, m)
			}
		}
	}
}

// Why there are no limits is said as it is known; only a long reason stands below.
func TestLimitsSayWhyThereAreNone(t *testing.T) {
	t.Parallel()
	const long = "The sign-in of this engine has ended, so its limits can be read again only after a new one."
	b := newBrowser(t)
	b.module("made", "console-health-adapter.js")
	b.run(`globalThis.slot = document.createElement("div"); document.body.append(slot);
		globalThis.say = err => { const pane = made.mountConsoleHealth(slot, "limits", {press() {}}); pane.update({places: {limits: {ready: true}}, limits: [{provider: "codex", readAt: "2026-01-02T10:00:00Z", err, rows: []}]}, Date.parse("2026-01-02T10:00:10Z")); const said = slot.textContent; pane.dispose(); slot.replaceChildren(); return said; }`)
	if said := b.says(`say("Codex has not told its limits yet.")`, "Codex has not told its limits yet"); strings.Contains(said, "could not be read") || strings.Contains(said, "has not said") {
		t.Errorf("it says %s", said)
	}
	b.says(`say("`+long+`")`, "No figures now", long)
	if said := b.says(`say("Antigravity does not tell its limits.")`, "Antigravity does not tell its limits"); strings.Contains(said, "read ") || strings.Contains(said, "has not said") {
		t.Errorf("it says %s", said)
	}
	b.says(`say("")`, "It has not said what is left.")
	b.calm()
}

// The menu of the page does not open under the list of conversations.
func TestTheMenuTakesTheFrontPlace(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.module("nav", "console-nav.js")
	b.run(`{ const shell = document.createElement("div"), root = document.createElement("div"), menu = document.createElement("div"); globalThis.list = document.createElement("dialog");
		shell.append(root, menu, list); document.body.append(shell); list.showModal();
		nav.mountConsoleNav(root, {open() {}, sheet: () => false, menu}); root.querySelector(".cn-opener").onclick(); }`)
	b.says(`list.open`, "false")
	b.calm()
}

// Beside a wide page Runs and the theme are one press away under the M. In a narrow window
// and in the row of icons they stand in their places among the others.
func TestRunsAndThemeInOnePress(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.module("nav", "console-nav.js")
	b.run(`{ const shell = document.createElement("div"), root = document.createElement("div"), menu = document.createElement("div");
		shell.append(root, menu); document.body.append(shell); globalThis.root = root; globalThis.pressed = [];
		let sheet = true;
		const made = nav.mountConsoleNav(root, {open: (...a) => pressed.push(a[0]), sheet: () => sheet, menu, theme: () => pressed.push("theme")});
		globalThis.lay = (width, form) => { shell.offsetWidth = width; sheet = form; made.layout(); };
		globalThis.quick = () => root.querySelector(".cn-quick").children.map(n => n.id || n.dataset.section || n.textContent).length; }`)
	b.says(`(lay(800, true), quick())`, "0")
	b.says(`(lay(1200, true), quick())`, "2")
	b.run(`for (const n of root.querySelector(".cn-quick").children) n.click()`)
	b.says(`pressed.length + " " + pressed.includes("theme") + " " + root.querySelector(".cn-opener").getAttribute("aria-expanded")`, "2 true false")
	b.says(`(lay(1200, false), quick())`, "0")
	b.says(`root.querySelectorAll("#console-look").length`, "1")
	b.calm()
}
