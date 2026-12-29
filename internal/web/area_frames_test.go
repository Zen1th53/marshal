package web_test

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// overlaps is what a reader of the map cannot tell apart: frames that lie over each other or over
// a part that is not in them, parts of an area without a frame, names that leave their frame or lie
// under a part.
const overlaps = `(() => {
  const nodes = snapshot.layouts.architecture.nodes, of = snapshot.groups.architecture, out = [], num = (n, k) => Number(n.getAttribute(k));
  const frames = slot.querySelectorAll(".ca-group").map(g => { const r = g.querySelector("rect"), t = g.querySelector("text");
    return {name: t.textContent, area: g.getAttribute("aria-label").slice(5), x: num(r, "x"), y: num(r, "y"), width: num(r, "width"), height: num(r, "height"), text: {x: num(t, "x"), y: num(t, "y") - 12, width: t.textContent.length * 7, height: 14}}; });
  const over = (a, b) => a.x < b.x + b.width && b.x < a.x + a.width && a.y < b.y + b.height && b.y < a.y + a.height;
  const within = (a, b) => a.x >= b.x && a.y >= b.y && a.x + a.width <= b.x + b.width && a.y + a.height <= b.y + b.height;
  frames.forEach((f, i) => {
    for (const g of frames.slice(i + 1)) if (over(f, g)) out.push(f.name + " lies over " + g.name);
    for (const n of nodes) {
      const own = of.find(a => a.name === f.area).parts.includes(n.id);
      if (over(f, n) && !(own && within(n, f))) out.push(f.name + " cuts " + n.id);
      if (over(f.text, n)) out.push("the name " + f.name + " lies under " + n.id);
    }
    if (!within(f.text, f)) out.push("the name " + f.name + " leaves its frame");
  });
  for (const a of of) for (const id of a.parts) {
    const n = nodes.find(n => n.id === id), all = frames.filter(f => f.area === a.name && within(n, f)).length;
    if (all !== 1) out.push(id + " stands in " + all + " frames of " + a.name);
  }
  return out.join("\n");
})()`

func framesOn(t *testing.T, d web.Drawing, at map[string][4]float64) {
	t.Helper()
	d.Revision, d.Digest, d.Accepted = 1, "d", true
	needs := newOutside().needs()
	needs.Map = web.MapNeeds{Show: func(web.MapLook) (web.Drawing, error) { return d, nil }}
	_, p := openWith(t, needs)
	board := p.shows("places.map.state", "map")
	m := p.json("GET", "/api/architecture", nil)
	for _, n := range placed(m) {
		if r, there := at[n["id"].(string)]; there {
			n["x"], n["y"], n["width"], n["height"] = r[0], r[1], r[2]-r[0], r[3]-r[1]
		}
	}
	b := mountOn(t, m, board, 4000, 3000) // room enough for the layout as it is stored
	if n := int(b.run(`slot.querySelectorAll(".ca-group").length`).ToInteger()); n < len(d.Areas) {
		t.Errorf("%d frames for %d areas", n, len(d.Areas))
	}
	if wrong := b.run(overlaps).String(); wrong != "" {
		t.Error(wrong)
	}
	b.calm()
}

// placed are the parts of the first level, as they are placed.
func placed(m fields) (out []fields) {
	for _, n := range m["layouts"].(fields)["architecture"].(fields)["nodes"].([]any) {
		out = append(out, n.(fields))
	}
	return out
}

// The two maps on which one area lay over another, with their parts where they stood on the screen
// and in the order in which their areas were drawn.
func TestAreasDoNotLieOverEachOther(t *testing.T) {
	t.Parallel()
	type box struct {
		name string
		at   [4]float64 // left, top, right and bottom, in pixels of the screen
	}
	for name, one := range map[string]struct {
		zoom  float64
		parts []box
		areas map[string][]int
	}{
		"go-task": {0.45, []box{{"Test data and helpers", [4]float64{97, 460, 207, 492}}, {"Documentation website", [4]float64{97, 517, 207, 549}}, {"Command-line program", [4]float64{97, 574, 207, 644}},
			{"Settings and experiments", [4]float64{271, 490, 388, 522}}, {"Shell completion", [4]float64{271, 547, 388, 579}}, {"Build, release and CI", [4]float64{271, 653, 388, 685}},
			{"Shared helpers", [4]float64{452, 632, 528, 675}}, {"Task runner", [4]float64{593, 544, 660, 625}}, {"Terminal output and logs", [4]float64{725, 534, 841, 577}},
			{"Taskfile loading", [4]float64{725, 611, 841, 643}}, {"Taskfile data model", [4]float64{905, 577, 1005, 626}}},
			map[string][]int{"How a run works": {3, 7, 9, 10}, "Support and upkeep": {5, 6, 0}, "What the user touches": {2, 4, 8, 1}}},
		"lefthook": {0.32, []box{{"Documentation site", [4]float64{86, 538, 169, 561}}, {"Command line", [4]float64{86, 622, 169, 645}}, {"Build, CI and project settings", [4]float64{86, 663, 169, 686}},
			{"Command handlers", [4]float64{213, 586, 273, 636}}, {"Outside services", [4]float64{320, 658, 381, 682}}, {"Hook runner", [4]float64{427, 590, 474, 662}},
			{"Configuration", [4]float64{519, 555, 571, 582}}, {"Git access", [4]float64{617, 582, 664, 614}}, {"Tests", [4]float64{711, 640, 759, 694}},
			{"Terminal output and logs", [4]float64{805, 597, 887, 649}}, {"Packaging and publishing", [4]float64{805, 660, 887, 683}}, {"Shell and version helpers", [4]float64{933, 609, 1017, 655}}},
			map[string][]int{"Core behavior": {3, 6, 7, 5}, "Supporting code and project": {2, 4, 11, 8, 10}, "What the user sees and types": {0, 1, 9}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var d web.Drawing
			at := map[string][4]float64{}
			for i, b := range one.parts {
				id := fmt.Sprint("p", i)
				for k := range b.at {
					b.at[k] /= one.zoom
				}
				at[id] = b.at
			}
			for area, parts := range one.areas {
				a := web.MapArea{ID: area, Name: area}
				for _, i := range parts {
					a.Parts = append(a.Parts, fmt.Sprint("p", i))
					d.Parts = append(d.Parts, web.MapBox{ID: fmt.Sprint("p", i), Name: one.parts[i].name})
				}
				d.Areas = append(d.Areas, a)
			}
			slices.SortFunc(d.Areas, func(a, b web.MapArea) int { return strings.Compare(a.Name, b.Name) })
			framesOn(t, d, at)
		})
	}
}

// Two maps of real projects, drawn from their code, on every level that has areas.
func TestAreasOfRealMaps(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"task", "lefthook"} {
		text, err := os.ReadFile("testdata/maps/" + name + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var whole struct {
			Parts []struct{ ID, Name, Parent string }
			Lines [][2]string
			Areas []struct {
				Name  string
				Parts []string
			}
		}
		if err := json.Unmarshal(text, &whole); err != nil {
			t.Fatal(err)
		}
		parent := map[string]string{}
		levels := []string{}
		for _, p := range whole.Parts {
			parent[p.ID] = p.Parent
			if !slices.Contains(levels, p.Parent) {
				levels = append(levels, p.Parent)
			}
		}
		for _, level := range levels {
			t.Run(name+"/"+level, func(t *testing.T) {
				t.Parallel()
				on := func(id string) string { // the part of this level that holds id
					for ; id != "" && parent[id] != level; id = parent[id] {
					}
					return id
				}
				var d web.Drawing
				for _, p := range whole.Parts {
					if p.Parent == level {
						d.Parts = append(d.Parts, web.MapBox{ID: p.ID, Name: p.Name})
					}
				}
				seen := map[[2]string]bool{}
				for _, l := range whole.Lines {
					l = [2]string{on(l[0]), on(l[1])}
					if l[0] != "" && l[1] != "" && l[0] != l[1] && !seen[l] {
						seen[l] = true
						d.Lines = append(d.Lines, web.MapLine{ID: l[0] + ">" + l[1], From: l[0], To: l[1]})
					}
				}
				for _, a := range whole.Areas {
					one := web.MapArea{ID: a.Name, Name: a.Name}
					for _, id := range a.Parts {
						if parent[id] == level {
							one.Parts = append(one.Parts, id)
						}
					}
					if len(one.Parts) > 0 {
						d.Areas = append(d.Areas, one)
					}
				}
				framesOn(t, d, nil)
			})
		}
	}
}

// walkedMap is a map with the parts and areas of one on which two areas lay over each other. The
// layout of the page places them here.
func walkedMap() web.Drawing {
	d := web.Drawing{Revision: 1, Digest: "d", Accepted: true, Parts: []web.MapBox{{ID: "settings", Name: "Settings and experiments"}, {ID: "runner", Name: "Task runner"}, {ID: "loading", Name: "Taskfile loading"}, {ID: "model", Name: "Taskfile data model"},
		{ID: "build", Name: "Build, release and CI"}, {ID: "helpers", Name: "Shared helpers"}, {ID: "tests", Name: "Test data and helpers"},
		{ID: "command", Name: "Command-line program"}, {ID: "completion", Name: "Shell completion"}, {ID: "output", Name: "Terminal output and logs"}, {ID: "website", Name: "Documentation website"}},
		Areas: []web.MapArea{{ID: "run", Name: "How a run works", Parts: []string{"settings", "runner", "loading", "model"}}, {ID: "support", Name: "Support and upkeep", Parts: []string{"build", "helpers", "tests"}},
			{ID: "user", Name: "What the user touches", Parts: []string{"command", "completion", "output", "website"}}}}
	for _, l := range [][2]string{{"command", "settings"}, {"command", "completion"}, {"command", "runner"}, {"command", "output"}, {"command", "model"}, {"settings", "runner"}, {"settings", "helpers"}, {"settings", "output"},
		{"build", "helpers"}, {"helpers", "runner"}, {"helpers", "loading"}, {"runner", "output"}, {"runner", "model"}, {"output", "model"}, {"loading", "model"}} {
		d.Lines = append(d.Lines, web.MapLine{ID: l[0] + ">" + l[1], From: l[0], To: l[1]})
	}
	return d
}

func TestAreasOfAWalkedMap(t *testing.T) {
	t.Parallel()
	framesOn(t, walkedMap(), nil)
}
