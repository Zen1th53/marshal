package web_test

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// An earlier map is opened, compared with and returned to, and several parts are
// changed together, each with one press.
func TestMapHistory(t *testing.T) {
	layout := func(ids ...string) fields {
		nodes := []any{}
		for i, id := range ids {
			nodes = append(nodes, fields{"id": id, "x": 200 * i, "y": 0, "width": 150, "height": 60})
		}
		return fields{"architecture": fields{"nodes": nodes, "edges": []any{}, "width": 600, "height": 200}}
	}
	part := func(name string) fields { return fields{"name": name, "purpose": "Does it", "parent": ""} }
	now := fields{"title": "", "layouts": layout("shop", "store"), "groups": fields{}, "connections": fields{}, "revision": 2, "digest": "two", "accepted": true,
		"parts":     fields{"shop": part("Shop"), "store": part("Store")},
		"functions": fields{"store": []any{fields{"id": "f", "title": "Keeps an order", "status": "partial"}}},
		"revisions": []any{fields{"number": 2, "accepted": true, "why": "Second"}, web.MapRevision{Number: 1, Accepted: true, Why: "First", Engine: "Claude", Model: "Opus"}}}
	can := fields{"earlier": true, "restore": true, "create": true, "point": true, "conform": true}
	b := mountMap(t, now, fields{"places": fields{"map": fields{"ready": true, "state": "map", "can": can}}})
	b.run(`found = {status: "done", map: {title: "", layouts: {architecture: {nodes: [{id: "shop", x: 0, y: 0, width: 150, height: 60}, {id: "till", x: 200, y: 0, width: 150, height: 60}], edges: [], width: 600, height: 200}}, groups: {}, connections: {}, revision: 1, digest: "one", accepted: true,
	  parts: {shop: {name: "Shop", purpose: "Did it", parent: ""}, till: {name: "Till", purpose: "Takes money", parent: ""}}}};
	  press(slot, "Earlier revisions")`)
	b.says(`slot.textContent`, "Drawn by Claude · Opus")
	b.run(`press(slot, "Compare with revision 1")`)
	b.says(`asked.at(-1)`, "what=revision&number=1")
	b.says(`slot.textContent`, "Comparing now with", "1 added part, 1 changed part, 1 removed part", "Till", "Takes money")
	b.run(`press(slot, "Stop comparing"); press(slot, "Earlier revisions"); press(slot, "Open revision 1")`)
	b.says(`slot.textContent`, "you are looking back", "Till")
	b.says(`[...slot.querySelectorAll("button")].some(n => ["Change the map", "Compare with the code"].includes(n.textContent)) + ""`, "false")
	b.run(`press(slot, "Return to this map")`)
	b.last(`"restore",{"revision":1}`)
	b.says(`slot.textContent`, "Revision 2 is accepted", "Store")

	b.run(`slot.querySelectorAll(".ca-node").find(e => e.getAttribute("aria-label") === "Store").onclick()`)
	b.says(`slot.textContent`, "Keeps an order", "partial")
	b.run(`press(slot, "Close details"); for (const name of ["Store", "Shop"]) slot.querySelectorAll(".ca-node").find(e => e.getAttribute("aria-label") === name).onclick({shiftKey: true});
	  press(slot, "Ask for a change of these parts"); const words = slot.querySelector("textarea"); words.value += "Join them."; words.oninput(); press(slot, "Draw it anew")`)
	b.last(`"create"`, "Store, Shop: Join them.")
	b.calm()
}
