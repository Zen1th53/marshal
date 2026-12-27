package web_test

import (
	"context"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// The name of an area stays over its own frame, however long it is, and tells its whole name when
// it is pointed at.
func TestAreaNamesDoNotOverlap(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	const support, sees = "Support and delivery (build-release, packaging, platform, telemetry, tests)", "What the user sees and uses (cli, docs, output)"
	needs.Map = web.MapNeeds{Show: func(web.MapLook) (web.Drawing, error) {
		return web.Drawing{Revision: 1, Digest: "d", Accepted: true, Parts: []web.MapBox{{ID: "a", Name: "Package registries"}, {ID: "b", Name: "Command-line entry"}, {ID: "c", Name: "Metrics export"}, {ID: "d", Name: "Logs"}},
			Lines: []web.MapLine{{ID: "l1", From: "a", To: "b"}, {ID: "l2", From: "b", To: "c"}, {ID: "l3", From: "c", To: "d"}},
			Areas: []web.MapArea{{ID: "x", Name: support, Parts: []string{"a", "c"}}, {ID: "y", Name: sees, Parts: []string{"b", "d"}}}}, nil
	}, CreateWith: func(context.Context, string, web.MapBuilder) <-chan web.MapEvent { return nil }}
	_, p := openWith(t, needs)
	board := p.shows("places.map.state", "map")
	b := mountMap(t, p.json("GET", "/api/architecture", nil), board)
	// A letter of these names is 7 pixels wide in the middle.
	b.says(`slot.querySelectorAll(".ca-group").map(g => { const text = g.querySelector("text"), box = g.querySelector("rect"), end = n => Number(n.getAttribute("x")) + (n === text ? text.textContent.length * 7 : Number(n.getAttribute("width")));
	  return end(text) <= end(box) ? "inside" : text.textContent; }).join()`, "inside,inside,inside,inside")
	b.says(`slot.querySelectorAll(".ca-group text").map(n => n.textContent).join()`, "… 1/2", "… 2/2")
	b.says(`slot.querySelectorAll(".ca-group title").map(n => n.textContent).join()`, support, sees)
	b.calm()
}
