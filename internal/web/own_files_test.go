package web_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// shopWithOwnFiles is a map on which the part shop has files of its own beside the part in
// it. Inside, a box with the ID of the shop stands for these files.
func shopWithOwnFiles() web.Needs {
	needs := newOutside().needs()
	needs.Map = web.MapNeeds{Show: func(l web.MapLook) (web.Drawing, error) {
		d := web.Drawing{Revision: 1, Digest: "one", Accepted: true}
		switch l.Inside {
		case "":
			d.Parts = []web.MapBox{{ID: "shop", Name: "Shop", Does: "Sells things.", Inner: 1, Files: 5}, {ID: "store", Name: "Store", Files: 1}}
			d.Lines = []web.MapLine{{ID: "l1", From: "shop", To: "store", Label: "saves"}}
		case "shop":
			d.Parts = []web.MapBox{{ID: "price", Name: "Price", Files: 3}, {ID: "shop", Name: "Shop itself", Files: 2}}
			d.Lines = []web.MapLine{{ID: "l2", From: "shop", To: "price", Label: "asks"}}
		default:
			return d, errors.New("There is no such part.")
		}
		return d, nil
	}}
	return needs
}

// A part keeps its name and its place on the map, and inside it the box of its own files has
// a name of its own, a line to the part in it, and nothing more to open.
func TestOwnFilesInsideAPart(t *testing.T) {
	t.Parallel()
	_, p := openWith(t, shopWithOwnFiles())
	board := p.shows("places.map.state", "map")
	m := p.json("GET", "/api/architecture", nil)
	if at(m, "parts.shop.name") != "Shop" || at(m, "parts.shop.parent") != "" || at(m, "parts.shop.file_count") != 5.0 || at(m, "parts.price.parent") != "shop" {
		t.Errorf("the parts are %v", m["parts"])
	}
	b := mountMap(t, m, board)
	names := `slot.querySelectorAll(".ca-node").map(n => n.getAttribute("aria-label")).sort().join()`
	b.says(names, "Shop,Store")
	// Around it, its own insides are no neighbours of it.
	b.run(`slot.querySelectorAll(".ca-node").find(n => n.getAttribute("aria-label") === "Shop").dispatchEvent(new Event("pointerenter")); timers()`)
	b.says(`slot.querySelector(".ca-peek").textContent`, "1 part inside", "0 in, 1 out")
	b.run(`slot.querySelectorAll(".ca-node").find(n => n.getAttribute("aria-label") === "Shop").onclick()`)
	b.says(names, "Price,Shop itself")
	b.says(`slot.querySelectorAll(".ca-node").map(n => n.getAttribute("aria-description")).join("|")`, "|")
	b.says(`String(slot.querySelectorAll('[aria-label="Shop itself to Price"]').length > 0)`, "true")
	b.run(`slot.querySelectorAll(".ca-node").find(n => n.getAttribute("aria-label") === "Shop itself").onclick()`)
	b.says(`String(slot.querySelectorAll("button").some(n => n.getAttribute("aria-label")?.startsWith("Open Shop")))`, "false")
	b.says(`slot.textContent`, "Shop itself", "Files2")
	b.calm()
}

// What a drawing says at its end about what it left out stays beside the new map.
func TestLeftOutConnectionsAreTold(t *testing.T) {
	t.Parallel()
	const left = "I left out A to B because no import was found."
	for name, events := range map[string][]web.MapEvent{
		"as the last line":  {{Kind: web.MapProgress, Text: "Parts: 2."}, {Kind: web.MapProgress, Text: left}, {Kind: web.MapFinished}},
		"with the last one": {{Kind: web.MapProgress, Text: "Parts: 2."}, {Kind: web.MapFinished, Text: left}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			needs := shopWithOwnFiles()
			var revision kept[int]
			revision.set(1)
			show := needs.Map.Show
			needs.Map.Show = func(l web.MapLook) (web.Drawing, error) {
				d, err := show(l)
				d.Revision = revision.get()
				return d, err
			}
			needs.Map.CreateWith = func(context.Context, string, web.MapBuilder) <-chan web.MapEvent {
				revision.set(2)
				out := make(chan web.MapEvent, len(events))
				for _, e := range events {
					out <- e
				}
				close(out)
				return out
			}
			_, p := openWith(t, needs)
			p.shows("places.map.state", "map")
			p.says(p.do("map", "create", fields{"words": "Join A and B"}), "done")
			board := p.shows("places.map.drawing.state", "finished")
			b := mountMap(t, p.json("GET", "/api/architecture", nil), board)
			b.says(`slot.textContent`, left)
			b.run(`press(slot, "Close this line")`)
			b.last(`["saidseen"`)
			b.calm()
			p.says(p.do("map", "saidseen", nil), "done")
			p.shows("places.map.drawing", nil)
		})
	}
}

// The same map once more says what it left out, and no line from before the engine worked.
func TestSameMapSaysWhatItLeftOut(t *testing.T) {
	t.Parallel()
	const found, left = "Found 3 files. The engine divides them into parts.", "I left out A to B because no import was found."
	for name, last := range map[string]string{"nothing": found, "a connection": left} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			needs := shopWithOwnFiles()
			needs.Map.CreateWith = func(context.Context, string, web.MapBuilder) <-chan web.MapEvent {
				out := make(chan web.MapEvent, 4)
				out <- web.MapEvent{Kind: web.MapProgress, Text: found}
				out <- web.MapEvent{Kind: web.MapThinking, On: true}
				out <- web.MapEvent{Kind: web.MapProgress, Text: last}
				out <- web.MapEvent{Kind: web.MapFinished, Text: "It is the same map."}
				close(out)
				return out
			}
			_, p := openWith(t, needs)
			p.shows("places.map.state", "map")
			p.says(p.do("map", "create", fields{"words": "Join A and B"}), "done")
			board := p.shows("places.map.drawing.state", "same")
			b := mountMap(t, p.json("GET", "/api/architecture", nil), board)
			said := b.says(`slot.textContent`, "It is the same map.")
			if strings.Contains(said, found) || strings.Contains(said, left) != (last == left) {
				t.Errorf("the page says %s", said)
			}
		})
	}
}
