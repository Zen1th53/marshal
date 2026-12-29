package web_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// largeOn is the page with the large map, on a screen that leaves the drawing wide and high pixels.
func largeOn(t *testing.T, accepted bool, wide, high int) *browser {
	t.Helper()
	needs := newOutside().needs()
	needs.Map = web.MapNeeds{Show: largeMap(t, accepted), Accept: func(int, string) error { return nil },
		Point: func(context.Context, web.Selection, string) (web.Pointed, error) { return web.Pointed{}, nil }}
	_, p := openWith(t, needs)
	board := p.shows("places.map.state", "map")
	return mountOn(t, p.json("GET", "/api/architecture", nil), board, wide, high)
}

// On the first level one line joins two parts and tells how many connections it stands for. None
// of these is lost, and inside a part each is drawn on its own.
func TestOneLineBetweenTwoParts(t *testing.T) {
	t.Parallel()
	b := largeOn(t, false, 1000, 555)
	b.says(`(() => {
	  const edges = snapshot.layouts.architecture.edges, held = edges.flatMap(e => e.holds || [e.id]);
	  const pairs = new Set(held.map(id => [snapshot.connections[id].from, snapshot.connections[id].to].sort().join()));
	  return [edges.length, pairs.size, new Set(held).size, held.length, slot.querySelectorAll(".ca-edge").length].join();
	})()`, "52,52,298,298,52")
	b.run(`slot.querySelectorAll(".ca-node").find(n => n.getAttribute("aria-label") === "Site builder").onclick()`)
	b.says(`String(slot.querySelectorAll(".ca-edge").length === snapshot.layouts["sub:site-builder"].edges.length && !snapshot.layouts["sub:site-builder"].edges.some(e => e.holds))`, "true")
	b.calm()
}

// What a line stands for is told beside the map when it is pressed, and goes to the chat as the
// two parts and the real lines, never as the one that is only drawn.
func TestALineTellsWhatItHolds(t *testing.T) {
	t.Parallel()
	b := largeOn(t, false, 1000, 555)
	b.run(`globalThis.edge = snapshot.layouts.architecture.edges.find(e => e.holds?.length > 5 && e.both);
	  globalThis.names = edge.ends.map(id => snapshot.parts[id].name);
	  slot.querySelectorAll(".ca-edge").find(g => g.getAttribute("aria-label").startsWith(names.join(" and "))).onclick()`)
	b.says(`String(slot.querySelector(".ca-inside h2").textContent === names.join(" ↔ ") && slot.querySelector(".ca-inside").textContent.includes(edge.holds.length + " connections"))`, "true")
	b.says(`String(slot.querySelectorAll(".ca-inside .ca-row").length === edge.holds.length + 2)`, "true")
	b.run(`slot.querySelector(".ca-inside .ca-ask").click()`)
	b.last(`"point"`, `"kind":"area"`)
	b.says(`String(JSON.stringify(JSON.parse(sent.at(-1))[1].lines) === JSON.stringify(edge.holds) && JSON.stringify(JSON.parse(sent.at(-1))[1].parts) === JSON.stringify(edge.ends))`, "true")
	// One of them, found by its address, is told on its own, and its line is the lit one.
	b.run(`map.deepLink("#arch-" + encodeURIComponent(edge.holds[2]))`)
	b.says(`slot.querySelector(".ca-inside").textContent`, "Read from the code")
	b.says(`String(slot.querySelectorAll(".ca-linked").length)`, "1")
	b.calm()
}

// The first sight of a large map can be read on every screen: no name of a part or of an area is
// small or cut, everything stands on the drawing, and nothing lies on anything else. A name of an
// area lies over the lines, and a press on it chooses the area.
func TestTheFirstSightCanBeRead(t *testing.T) {
	t.Parallel()
	for _, room := range [][2]int{{1000, 630}, {2100, 1300}, {362, 700}} {
		b := largeOn(t, false, room[0], room[1])
		b.run(`globalThis.canvas = slot.querySelector(".ca-canvas"); globalThis.seen = canvas.getAttribute("viewBox").split(" ").map(Number);
		  globalThis.box = r => ["x", "y", "width", "height"].map(k => Number(r.getAttribute(k)));
		  globalThis.areas = canvas.querySelectorAll(".ca-group").map(g => ({g, at: box(g.querySelector("rect"))}));
		  globalThis.apart = (a, b) => a[0] + a[2] <= b[0] || b[0] + b[2] <= a[0] || a[1] + a[3] <= b[1] || b[1] + b[3] <= a[1];`)
		b.says(`areas.map(a => a.g.querySelector("text").textContent).sort().join()`, "Behind the scenes,Building the site,What comes out,What goes in,What people use directly")
		b.says(`areas.every((a, i) => areas.every((b, j) => i === j || apart(a.at, b.at))) + ""`, "true")
		scale := fmt.Sprintf(`Math.min(%d / seen[2], %d / seen[3])`, room[0], room[1])
		if room[0] > 700 {
			b.says(`(18 * `+scale+` >= 12) + ""`, "true") // the size of the letters of an area
			b.says(`areas.every(a => a.at[0] >= seen[0] && a.at[1] >= seen[1] && a.at[0] + a.at[2] <= seen[0] + seen[2] && a.at[1] + a.at[3] <= seen[1] + seen[3]) + ""`, "true")
		}
		// What is drawn later lies over what was drawn before.
		b.says(`(() => { const all = [...canvas.querySelectorAll(".ca-edge, .ca-group")], first = all.findIndex(n => n.classList.contains("ca-group")); return all.slice(first).every(n => n.classList.contains("ca-group")) && first === 52; })() + ""`, "true")
		b.run(`areas.find(a => a.g.getAttribute("aria-label") === "Area What goes in").g.onclick()`)
		b.says(`slot.querySelector(".ca-inside h2").textContent`, "What goes in")
		b.calm()
	}
}

// A room that is a little larger does not move what the reader has seen; a much wider one is used.
func TestAnArrangementStays(t *testing.T) {
	t.Parallel()
	b := largeOn(t, false, 1000, 630)
	where := `slot.querySelectorAll(".ca-group rect").map(r => r.getAttribute("x") + "," + r.getAttribute("y")).join()`
	b.run(`globalThis.before = ` + where + `; globalThis.room = (width, height) => { Element.prototype.getBoundingClientRect = () => ({left: 0, top: 0, right: width, bottom: height, width, height}); press(slot, "How to use the map"); press(slot, "How to use the map"); }`)
	b.run(`room(1030, 640)`)
	b.says(`String(`+where+` === before)`, "true")
	b.run(`room(2000, 560)`)
	b.says(`String(`+where+` === before)`, "false")
	b.calm()
}
